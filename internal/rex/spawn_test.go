package rex

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// echoTTY is a Spawner's session that says its command, then echoes what
// is typed.
type echoTTY struct {
	r      *io.PipeReader
	w      *io.PipeWriter
	mu     sync.Mutex
	cols   int
	killed bool
	done   chan struct{}
	once   sync.Once
}

func (e *echoTTY) Read(b []byte) (int, error)  { return e.r.Read(b) }
func (e *echoTTY) Write(b []byte) (int, error) { return e.w.Write(b) }
func (e *echoTTY) Close() error                { e.Kill(); return nil }
func (e *echoTTY) Wait() int                   { <-e.done; return 7 }
func (e *echoTTY) Resize(cols, rows int) error {
	e.mu.Lock()
	e.cols = cols
	e.mu.Unlock()
	return nil
}
func (e *echoTTY) Kill() {
	e.once.Do(func() {
		e.mu.Lock()
		e.killed = true
		e.mu.Unlock()
		e.w.Close()
		close(e.done)
	})
}

// A server of another directory than the process's runs in the process
// with InProcess, keeping its documents there, and runs its sessions'
// commands in what the Spawner gives: what it prints shows, what is
// typed reaches it, and so do the terminal's size and the session's end.
func TestSpawnerInProcess(t *testing.T) {
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = ""
	}
	dir, err := os.MkdirTemp(base, "rex")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var tty *echoTTY
	InProcess = true
	Spawner = func(argv []string, cols, rows int) (TTY, error) {
		r, w := io.Pipe()
		tty = &echoTTY{r: r, w: w, cols: cols, done: make(chan struct{})}
		go w.Write([]byte(strings.Join(argv, " ") + "\r\n"))
		return tty, nil
	}
	defer func() { InProcess, Spawner = false, nil }()
	c, err := Connect(LocalDialer(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Shutdown()
	info, err := c.Create(CreateOptions{Command: []string{"ssh", "--", "host"}, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	s := c.Stream(info.ID, 80, 24)
	read := func(want string) {
		t.Helper()
		var out bytes.Buffer
		buf := make([]byte, 4096)
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(out.String(), want) && time.Now().Before(deadline) {
			n, err := s.Read(buf)
			out.Write(buf[:n])
			if err != nil {
				break
			}
		}
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the session shows %q, not %q", out.String(), want)
		}
	}
	read("ssh -- host")
	s.Write([]byte("typed"))
	read("typed")
	s.ResizePixels(100, 30, 0, 0)
	deadline := time.Now().Add(3 * time.Second)
	for {
		tty.mu.Lock()
		cols := tty.cols
		tty.mu.Unlock()
		if cols == 100 || time.Now().After(deadline) {
			if cols != 100 {
				t.Errorf("the spawned terminal is %d columns, not 100", cols)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := c.Set("layout", []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "layout.json")); err != nil || string(b) != `{"v":1}` {
		t.Errorf("the server's document on disk: %q %v", b, err)
	}
	if err := c.Kill(info.ID); err != nil {
		t.Fatal(err)
	}
	tty.mu.Lock()
	killed := tty.killed
	tty.mu.Unlock()
	if !killed {
		t.Error("killing the session did not end its command")
	}
}
