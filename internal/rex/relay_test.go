//go:build darwin || linux || windows

package rex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func relayHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PI_CONFIG_DIR", "")
	return home
}

// The relay omp would use is the newest endpoint whose process runs.
func TestLocalRelay(t *testing.T) {
	relayHome(t)
	if _, err := LocalRelay(); err == nil {
		t.Fatal("a relay without endpoints")
	}
	dir, _ := RelayEndpoints()
	os.MkdirAll(dir, 0o700)
	touch := func(name string, at time.Time) {
		p := filepath.Join(dir, name)
		os.WriteFile(p, nil, 0o600)
		os.Chtimes(p, at, at)
	}
	now := time.Now()
	touch(fmt.Sprintf("%d-%d", os.Getpid(), 4001), now.Add(-time.Hour))
	touch(fmt.Sprintf("%d-%d", os.Getpid(), 4002), now.Add(-time.Minute))
	// Newer, but of a process that is gone, and not an endpoint at all.
	touch("999999999-4003", now)
	touch("notes.txt", now)
	if addr, err := LocalRelay(); err != nil || addr != "127.0.0.1:4002" {
		t.Fatalf("LocalRelay = %q, %v; want the newest live one, 127.0.0.1:4002", addr, err)
	}
}

// A bridge with relay listens on the host's loopback, tells omp of it in
// an endpoint file, opens its control stream first and a stream for each
// connection, which carries the bytes both ways; focus makes its file
// the newest, and the file goes with the bridge.
func TestServeRelay(t *testing.T) {
	relayHome(t)
	c1, c2 := net.Pipe()
	host, err := yamux.Server(c1, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, err := yamux.Client(c2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	done := make(chan struct{})
	serveRelay(host, done)

	dir, _ := RelayEndpoints()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("endpoint files: %v", entries)
	}
	pid, port, ok := endpointName(entries[0].Name())
	if !ok || pid != os.Getpid() {
		t.Fatalf("endpoint file %q", entries[0].Name())
	}
	file := filepath.Join(dir, entries[0].Name())

	accept := func() (net.Conn, *bufio.Reader, string) {
		st, err := client.Accept()
		if err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(st)
		line, _ := br.ReadBytes('\n')
		var head RelayStream
		json.Unmarshal(line, &head)
		return st, br, head.Relay
	}
	ctl, _, kind := accept()
	if kind != RelayControl {
		t.Fatalf("first stream = %q, want the control stream", kind)
	}

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st, br, kind := accept()
	if kind != RelayConn {
		t.Fatalf("stream = %q, want a connection", kind)
	}
	conn.Write([]byte("GET /json/version"))
	got := make([]byte, len("GET /json/version"))
	if _, err := io.ReadFull(br, got); err != nil || string(got) != "GET /json/version" {
		t.Fatalf("the window got %q, %v", got, err)
	}
	st.Write([]byte("200 OK"))
	back := make([]byte, len("200 OK"))
	if _, err := io.ReadFull(conn, back); err != nil || string(back) != "200 OK" {
		t.Fatalf("omp got %q, %v", back, err)
	}

	old := time.Now().Add(-time.Hour)
	os.Chtimes(file, old, old)
	ctl.Write([]byte(RelayFocus))
	deadline := time.Now().Add(5 * time.Second)
	for {
		info, err := os.Stat(file)
		if err == nil && info.ModTime().After(old.Add(time.Minute)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("focus did not make the endpoint the newest")
		}
		time.Sleep(20 * time.Millisecond)
	}

	close(done)
	for {
		if _, err := os.Stat(file); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the endpoint file outlived the bridge")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
