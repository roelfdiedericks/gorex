//go:build darwin || linux

package rex

import (
	"io"
	"net"
	"os"
)

// unixListener is the browser socket on macOS and Linux: a socket file
// beside the server's, which only its user may open.
type unixListener struct{ ln net.Listener }

func listenBrowser(dir string) (browserListener, string, error) {
	path := sockPath(dir, "browser.sock")
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, "", err
	}
	os.Chmod(path, 0o600)
	return unixListener{ln}, path, nil
}

func (l unixListener) Accept() (io.ReadWriteCloser, error) { return l.ln.Accept() }

func (l unixListener) Close() error { return l.ln.Close() }
