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
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

// omp's browser relay: the server its Chrome extension starts on the
// user's computer, which omp drives Chrome through over loopback TCP.
// A bridge can forward it to the host: when the window turns the forward
// on, it listens on a loopback port there, tells omp of it as the relay
// tells of itself (an endpoint file), and carries each connection back
// over the ssh link, where the window connects it to the relay on the
// user's computer (remote.Link).
//
// Streams the bridge opens to the window start with a line, a
// RelayStream: the control stream first, over which the window turns the
// forward on and off and tells when it has the focus, then one per
// connection.

// RelayStream is the first line of a stream the bridge opens.
type RelayStream struct {
	Relay string `json:"relay"` // RelayControl or RelayConn
}

const (
	RelayControl = "control"
	RelayConn    = "conn"
	// RelayOn and RelayOff are what the window sends on the control
	// stream to start and stop the forward.
	RelayOn  = "on\n"
	RelayOff = "off\n"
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

// serveRelay serves the relay's control stream to the client of sess
// until done, and the forward while the client has it on.
func serveRelay(sess *yamux.Session, done <-chan struct{}) {
	ctl, err := openRelayStream(sess, RelayControl)
	if err != nil {
		return
	}
	var (
		mu    sync.Mutex
		fwd   *relayForward
		ended bool
	)
	go func() {
		<-done
		ctl.Close()
		mu.Lock()
		ended = true
		fwd.stop()
		fwd = nil
		mu.Unlock()
	}()
	go func() {
		r := bufio.NewReader(ctl)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			mu.Lock()
			switch line {
			case RelayOn:
				if fwd == nil && !ended {
					fwd = startRelayForward(sess)
				}
			case RelayOff:
				fwd.stop()
				fwd = nil
			case RelayFocus:
				// The window used last is the one whose Chrome omp
				// takes: the newest endpoint file.
				fwd.touch()
			}
			mu.Unlock()
		}
	}()
}

// relayForward is a loopback port of the host forwarded to the client,
// and its endpoint file.
type relayForward struct {
	ln   net.Listener
	file string
}

// startRelayForward listens on a loopback port and tells omp of it: nil,
// logged, when it can't.
func startRelayForward(sess *yamux.Session) *relayForward {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("relay: %v", err)
		return nil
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
		return nil
	}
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
	return &relayForward{ln: ln, file: file}
}

// stop ends the forward and removes its endpoint file; nothing for nil.
func (f *relayForward) stop() {
	if f == nil {
		return
	}
	f.ln.Close()
	os.Remove(f.file)
}

// touch makes the endpoint file the newest; nothing for nil.
func (f *relayForward) touch() {
	if f == nil {
		return
	}
	now := time.Now()
	os.Chtimes(f.file, now, now)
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
