//go:build darwin || linux || windows

package rex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/yamux"
)

// omp's browser relay: the server its Chrome extension starts on the
// user's computer, which omp drives Chrome through over loopback TCP.
// A bridge started with relay forwards it to the host: it listens on a
// loopback port there, tells omp of it as the relay tells of itself (an
// endpoint file), and carries each connection back over the ssh link,
// where the window connects it to the relay on the user's computer
// (remote.Link).
//
// Streams the bridge opens to the window start with a line, a
// RelayStream: the control stream first, which the window tells over
// when it has the focus, then one per connection.

// RelayStream is the first line of a stream the bridge opens.
type RelayStream struct {
	Relay string `json:"relay"` // RelayControl or RelayConn
}

const (
	RelayControl = "control"
	RelayConn    = "conn"
	// RelayFocus is what the window sends on the control stream when it
	// gets the focus: the host's omp takes the relay of the window used
	// last.
	RelayFocus = "focus\n"
)

// RelayEndpoints is the folder where omp finds the relays it can use,
// ~/.omp/browser-relay/endpoints, each a file named <pid>-<port> while
// process pid serves one on 127.0.0.1:<port>.
func RelayEndpoints() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	root := os.Getenv("PI_CONFIG_DIR")
	if root == "" {
		root = ".omp"
	}
	return filepath.Join(home, root, "browser-relay", "endpoints"), nil
}

// LocalRelay is the address of the relay omp would use on this computer:
// that of the newest endpoint file whose process runs.
func LocalRelay() (string, error) {
	dir, err := RelayEndpoints()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", errNoRelay
	}
	best, bestAt := "", time.Time{}
	for _, e := range entries {
		pid, port, ok := endpointName(e.Name())
		if !ok {
			continue
		}
		if _, _, _, alive := procIdentity(pid); !alive {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestAt) {
			best, bestAt = net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), info.ModTime()
		}
	}
	if best == "" {
		return "", errNoRelay
	}
	return best, nil
}

var errNoRelay = errors.New("omp's browser relay is not running here: Chrome with omp's extension is not open")

// endpointName reads an endpoint file's name, <pid>-<port>.
func endpointName(name string) (pid, port int, ok bool) {
	a, b, found := strings.Cut(name, "-")
	if !found {
		return 0, 0, false
	}
	pid, err1 := strconv.Atoi(a)
	port, err2 := strconv.Atoi(b)
	return pid, port, err1 == nil && err2 == nil && pid > 0 && port > 0 && port < 65536
}

// serveRelay forwards a loopback port of the host to the client of sess,
// until done: it returns at once when it can't, which it logs.
func serveRelay(sess *yamux.Session, done <-chan struct{}) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("relay: %v", err)
		return
	}
	port := ln.Addr().(*net.TCPAddr).Port
	dir, err := RelayEndpoints()
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	file := filepath.Join(dir, fmt.Sprintf("%d-%d", os.Getpid(), port))
	if err == nil {
		err = os.WriteFile(file, nil, 0o600)
	}
	if err != nil {
		log.Printf("relay: %v", err)
		ln.Close()
		return
	}
	ctl, err := openRelayStream(sess, RelayControl)
	if err != nil {
		ln.Close()
		os.Remove(file)
		return
	}
	go func() {
		<-done
		ln.Close()
		ctl.Close()
		os.Remove(file)
	}()
	go func() {
		// The window used last is the one whose Chrome omp takes: the
		// newest endpoint file.
		r := bufio.NewReader(ctl)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line == RelayFocus {
				now := time.Now()
				os.Chtimes(file, now, now)
			}
		}
	}()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				st, err := openRelayStream(sess, RelayConn)
				if err != nil {
					conn.Close()
					return
				}
				go func() {
					io.Copy(st, conn)
					st.Close()
				}()
				io.Copy(conn, st)
				conn.Close()
			}()
		}
	}()
}

// openRelayStream opens a stream to the client, of kind.
func openRelayStream(sess *yamux.Session, kind string) (net.Conn, error) {
	st, err := sess.Open()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(RelayStream{Relay: kind})
	if _, err := st.Write(append(b, '\n')); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}
