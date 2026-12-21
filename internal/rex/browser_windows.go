package rex

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows the browser socket is a named pipe, which is what node's and
// bun's net.connect open for a path there: one per server directory, so
// per user, refusing clients on other machines, and open to this user's
// account only, as Tern's pipe is.

// browserPipe is the pipe of the server of directory dir.
func browserPipe(dir string) string {
	h := fnv.New64a()
	h.Write([]byte(strings.ToLower(dir)))
	return fmt.Sprintf(`\\.\pipe\gorex-browser-%x`, h.Sum64())
}

// pipeListener accepts a named pipe's clients, an instance each.
type pipeListener struct {
	path  string
	sa    *windows.SecurityAttributes
	quit  windows.Handle // set by Close
	once  sync.Once
	first bool
}

func listenBrowser(dir string) (browserListener, string, error) {
	sa, err := userOnly()
	if err != nil {
		return nil, "", err
	}
	quit, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, "", err
	}
	l := &pipeListener{path: browserPipe(dir), sa: sa, quit: quit, first: true}
	return l, l.path, nil
}

// userOnly is the security of an object only this process's user may
// open: full access for the user's account, for no one else.
func userOnly() (*windows.SecurityAttributes, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + u.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}, nil
}

func (l *pipeListener) Accept() (io.ReadWriteCloser, error) {
	name, err := windows.UTF16PtrFromString(l.path)
	if err != nil {
		return nil, err
	}
	mode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if l.first {
		// No one else's pipe of the name: a server that finds one gives
		// it up.
		mode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	h, err := windows.CreateNamedPipe(name, mode,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		windows.PIPE_UNLIMITED_INSTANCES, 64<<10, 64<<10, 0, l.sa)
	if err != nil {
		return nil, err
	}
	l.first = false
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	defer windows.CloseHandle(ev)
	ov := windows.Overlapped{HEvent: ev}
	err = windows.ConnectNamedPipe(h, &ov)
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		i, werr := windows.WaitForMultipleObjects([]windows.Handle{ev, l.quit}, false, windows.INFINITE)
		if werr != nil || i != windows.WAIT_OBJECT_0 {
			windows.CancelIoEx(h, &ov)
			var n uint32
			windows.GetOverlappedResult(h, &ov, &n, true)
			windows.CloseHandle(h)
			return nil, errors.New("rex: the browser pipe closed")
		}
		var n uint32
		err = windows.GetOverlappedResult(h, &ov, &n, false)
	}
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		windows.CloseHandle(h)
		return nil, err
	}
	// The runtime does a handle's overlapped I/O itself (Go 1.25), which
	// lets a read and a write of the pipe run at once.
	return os.NewFile(uintptr(h), l.path), nil
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { windows.SetEvent(l.quit) })
	return nil
}
