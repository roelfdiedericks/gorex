package rex

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// Client is a control connection to the server.
type Client struct {
	conn net.Conn
	dial Dialer

	wmu     sync.Mutex
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan Response
	err     error
	closed  chan struct{}
	// Events are what the server tells on its own: watched directories
	// that changed, sessions that changed, bells and notifications. The
	// channel is buffered; events a slow reader leaves are dropped, and a
	// reader drains it.
	Events chan Event
}

// Dialer opens a connection to the server.
type Dialer func() (net.Conn, error)

// EnsureServer makes sure the local server of directory dir runs,
// starting one in the background when none does.
func EnsureServer(dir string) error {
	conn, err := net.Dial("unix", SocketPath(dir))
	if err != nil {
		if err := Spawn(dir); err != nil {
			return fmt.Errorf("rex: starting the server: %w", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			time.Sleep(30 * time.Millisecond)
			conn, err = net.Dial("unix", SocketPath(dir))
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("rex: connecting to the server: %w", err)
			}
		}
	}
	conn.Close()
	return nil
}

// LocalDialer dials the local server of directory dir, starting one when
// none runs.
func LocalDialer(dir string) Dialer {
	return func() (net.Conn, error) {
		conn, err := net.Dial("unix", SocketPath(dir))
		if err == nil {
			return conn, nil
		}
		if err := EnsureServer(dir); err != nil {
			return nil, err
		}
		return net.Dial("unix", SocketPath(dir))
	}
}

// Connect opens a control connection through dial, which also opens the
// connections of the client's streams.
func Connect(dial Dialer) (*Client, error) {
	conn, err := dial()
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, dial: dial, pending: map[int64]chan Response{}, closed: make(chan struct{}), Events: make(chan Event, 256)}
	go c.read()
	return c, nil
}

// Executable returns the path of the running executable and when it was
// modified last.
func Executable() (string, time.Time) {
	exe, err := selfPath()
	if err != nil {
		return "", time.Time{}
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	st, err := os.Stat(exe)
	if err != nil {
		return exe, time.Time{}
	}
	return exe, st.ModTime()
}

// selfPath is the path of the running executable. Run by a dynamic
// loader, as gcompat runs a glibc program on musl (Alpine, Home
// Assistant's ssh add-on: ld-musl-x86_64.so.1 gorex …), the process's
// executable is the loader: then it is the program the loader runs, its
// first argument, as the shell started it.
func selfPath() (string, error) {
	exe, err := os.Executable()
	if err != nil || !dynamicLoader(filepath.Base(exe)) {
		return exe, err
	}
	arg := os.Args[0]
	if !strings.Contains(arg, "/") {
		if arg, err = exec.LookPath(arg); err != nil {
			return exe, nil
		}
	}
	if abs, err := filepath.Abs(arg); err == nil {
		arg = abs
	}
	if st, err := os.Stat(arg); err != nil || !st.Mode().IsRegular() || dynamicLoader(filepath.Base(arg)) {
		return exe, nil
	}
	return arg, nil
}

// dynamicLoader tells the file name of a dynamic loader:
// ld-linux-x86-64.so.2, ld-musl-x86_64.so.1.
func dynamicLoader(name string) bool {
	return strings.HasPrefix(name, "ld-") && strings.Contains(name, ".so")
}

// libraryBeside has the terminal load the libghostty-vt beside the
// program when a dynamic loader runs it (selfPath): the terminal looks
// for it beside the process's executable, which is then the loader.
func libraryBeside() {
	exe, err := os.Executable()
	if err != nil || !dynamicLoader(filepath.Base(exe)) || os.Getenv("MYGO_GHOSTTY_VT") != "" {
		return
	}
	self, err := selfPath()
	if err != nil || self == exe {
		return
	}
	p := filepath.Join(filepath.Dir(self), "libghostty-vt.so")
	if _, err := os.Stat(p); err == nil {
		os.Setenv("MYGO_GHOSTTY_VT", p)
	}
}

// Restart shuts the server down, ending its sessions, and connects to a
// new one: one that answers with a process ID other than pid.
func (c *Client) Restart(pid int) (*Client, error) {
	c.Shutdown()
	c.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		nc, err := Connect(c.dial)
		if err != nil {
			continue
		}
		if h, err := nc.Hello(); err == nil && h.PID != pid {
			return nc, nil
		}
		nc.Close()
	}
	return nil, errors.New("rex: the server did not restart")
}

// ErrNoUpgrade is Upgrade's error when the server can't upgrade in place,
// as on Windows, or as an older server can't: Restart replaces it then.
var ErrNoUpgrade = errors.New("rex: the server cannot upgrade in place")

// Upgrade has the server h describes replace itself in place with exe,
// keeping its sessions, and connects to the new server: one that started
// after it, from exe.
func (c *Client) Upgrade(h Hello, exe string) (*Client, error) {
	if err := c.call(Request{Op: "upgrade", Path: exe}, nil); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoUpgrade, err)
	}
	c.Close()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		nc, err := Connect(c.dial)
		if err != nil {
			continue
		}
		if nh, err := nc.Hello(); err == nil && nh.Exe == exe && nh.Started.After(h.Started) {
			return nc, nil
		}
		nc.Close()
	}
	return nil, errors.New("rex: the server did not upgrade")
}

// Closed is closed once the connection to the server is lost.
func (c *Client) Closed() <-chan struct{} { return c.closed }

func (c *Client) read() {
	r := bufio.NewReaderSize(c.conn, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			c.mu.Lock()
			c.err = err
			for id, ch := range c.pending {
				ch <- Response{ID: id, Error: "connection to the server lost"}
				delete(c.pending, id)
			}
			c.mu.Unlock()
			close(c.closed)
			return
		}
		var res Response
		if json.Unmarshal(line, &res) != nil {
			continue
		}
		if res.ID == 0 {
			select {
			case c.Events <- Event{Event: res.Event, Path: res.Path, Data: res.Data}:
			default:
			}
			continue
		}
		c.mu.Lock()
		ch := c.pending[res.ID]
		delete(c.pending, res.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- res
		}
	}
}

// call sends a request and decodes the response's data into out.
func (c *Client) call(req Request, out any) error {
	ch := make(chan Response, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return errors.New("rex: connection to the server lost")
	}
	c.nextID++
	req.ID = c.nextID
	c.pending[req.ID] = ch
	c.mu.Unlock()
	b, err := json.Marshal(req)
	if err == nil {
		c.wmu.Lock()
		_, err = c.conn.Write(append(b, '\n'))
		c.wmu.Unlock()
	}
	if err != nil {
		c.mu.Lock()
		delete(c.pending, req.ID)
		c.mu.Unlock()
		return err
	}
	var res Response
	select {
	case res = <-ch:
	case <-time.After(15 * time.Second):
		c.mu.Lock()
		delete(c.pending, req.ID)
		c.mu.Unlock()
		return fmt.Errorf("rex: %s timed out", req.Op)
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	if out != nil && len(res.Data) > 0 {
		return json.Unmarshal(res.Data, out)
	}
	return nil
}

func (c *Client) Hello() (h Hello, err error) {
	err = c.call(Request{Op: "hello"}, &h)
	return
}

func (c *Client) List() (s []SessionInfo, err error) {
	err = c.call(Request{Op: "list"}, &s)
	return
}

func (c *Client) Create(o CreateOptions) (s SessionInfo, err error) {
	err = c.call(Request{Op: "create", Create: &o}, &s)
	return
}

func (c *Client) Kill(sid string) error { return c.call(Request{Op: "kill", SID: sid}, nil) }

// SerialBreak sends a break on the serial port of session sid.
func (c *Client) SerialBreak(sid string) error {
	return c.call(Request{Op: "serialBreak", SID: sid}, nil)
}

// SerialRelease closes the serial port of session sid, which keeps its
// screen; Enter typed there opens the port again.
func (c *Client) SerialRelease(sid string) error {
	return c.call(Request{Op: "serialRelease", SID: sid}, nil)
}

// SerialSet changes the serial port of session sid to o, as its host's
// settings changed: another port, speed or framing, or what typing sends.
func (c *Client) SerialSet(sid string, o SerialOptions) error {
	return c.call(Request{Op: "serialSet", SID: sid, Serial: &o}, nil)
}

// Resize tells the session the size of its screen in cells, and of a cell
// in pixels when cellWidth and cellHeight are not zero.
func (c *Client) Resize(sid string, cols, rows, cellWidth, cellHeight int) error {
	return c.call(Request{Op: "resize", SID: sid, Cols: cols, Rows: rows, CellWidth: cellWidth, CellHeight: cellHeight}, nil)
}

// Get returns a document the app keeps with the server, nil for none.
func (c *Client) Get(key string) (json.RawMessage, error) {
	var v json.RawMessage
	err := c.call(Request{Op: "get", Key: key}, &v)
	return v, err
}

// Set keeps a document with the server, which writes it to disk.
func (c *Client) Set(key string, v json.RawMessage) error {
	return c.call(Request{Op: "set", Key: key, Value: v}, nil)
}

// TakeResume returns the resume commands that the programs of sids, the
// sessions of the server before this one, reported, which the server
// then forgets; none from a server that keeps none.
func (c *Client) TakeResume(sids []string) (map[string]ResumeCommand, error) {
	v, err := json.Marshal(sids)
	if err != nil {
		return nil, err
	}
	var out map[string]ResumeCommand
	err = c.call(Request{Op: "takeResume", Value: v}, &out)
	return out, err
}

// Stat describes a file of the host's.
func (c *Client) Stat(path string) (fi FileInfo, err error) {
	err = c.call(Request{Op: "stat", Path: path}, &fi)
	return
}

// ReadDir lists a directory of the host's, by name.
func (c *Client) ReadDir(path string) (fis []FileInfo, err error) {
	err = c.call(Request{Op: "readDir", Path: path}, &fis)
	return
}

// ReadFile reads a file of the host's, of at most max bytes (0 for no
// cap): its bytes and the time they were modified.
func (c *Client) ReadFile(path string, max int64) (fd FileData, err error) {
	err = c.call(Request{Op: "readFile", Path: path, Max: max}, &fd)
	return
}

// ReadGitFile reads a file of the host's as git has it at rev, a
// commit-ish or :0 for the index, of at most max bytes (0 for no cap):
// its bytes and their blob's id, or Unchanged alone when that is blob,
// the id the client has ("" for none).
func (c *Client) ReadGitFile(path, rev, blob string, max int64) (fd GitFileData, err error) {
	err = c.call(Request{Op: "readGitFile", Path: path, Rev: rev, Blob: blob, Max: max}, &fd)
	return
}

// WriteFile writes a file of the host's, refusing one modified since
// ifModTime when that is set, and tells the time written.
func (c *Client) WriteFile(path string, data []byte, ifModTime time.Time) (time.Time, error) {
	var fd FileData
	err := c.call(Request{Op: "writeFile", Path: path, Data: data, IfModTime: ifModTime}, &fd)
	return fd.ModTime, err
}

// Mkdir makes a folder of the host's, and CreateFile an empty file; both
// refuse a name that exists.
func (c *Client) Mkdir(path string) error { return c.call(Request{Op: "mkdir", Path: path}, nil) }

func (c *Client) CreateFile(path string) error {
	return c.call(Request{Op: "createFile", Path: path}, nil)
}

// Rename moves a file or folder of the host's to to, and Copy copies it
// there, with all inside a folder; both refuse a to that exists.
func (c *Client) Rename(path, to string) error {
	return c.call(Request{Op: "rename", Path: path, To: to}, nil)
}

func (c *Client) Copy(path, to string) error {
	return c.call(Request{Op: "copy", Path: path, To: to}, nil)
}

// Trash moves a file or folder of the host's to its trash, failing with
// ErrNoTrash where the host has none for it; Delete deletes it for good.
func (c *Client) Trash(path string) error { return c.call(Request{Op: "trash", Path: path}, nil) }

func (c *Client) Delete(path string) error { return c.call(Request{Op: "delete", Path: path}, nil) }

// Watch has the server tell of changes in a directory, as "changed"
// events; Unwatch stops that.
func (c *Client) Watch(path string) error { return c.call(Request{Op: "watch", Path: path}, nil) }

func (c *Client) Unwatch(path string) error { return c.call(Request{Op: "unwatch", Path: path}, nil) }

// GitStatus asks what git sees changed in the repository a directory is
// in; an empty status without git or a repository.
func (c *Client) GitStatus(path string) (st GitStatus, err error) {
	err = c.call(Request{Op: "gitStatus", Path: path}, &st)
	return
}

// BrowserWindow tells the server that this connection is a window's,
// which takes the browser ops of the sessions' programs: "browser"
// events, each a BrowserCall, which BrowserAnswer answers.
func (c *Client) BrowserWindow() error { return c.call(Request{Op: "browserWindow"}, nil) }

// BrowserAnswer answers a BrowserCall.
func (c *Client) BrowserAnswer(a BrowserAnswer) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return c.call(Request{Op: "browserAnswer", Value: b}, nil)
}

// BrowserBlock gives a page the window opened for the user a block, the
// number the sessions' programs know it by.
func (c *Client) BrowserBlock() (block int64, err error) {
	err = c.call(Request{Op: "browserBlock"}, &block)
	return
}

func (c *Client) Shutdown() error { return c.call(Request{Op: "shutdown"}, nil) }

func (c *Client) Close() error { return c.conn.Close() }

// Stream is a session attached to, for the Conn of a terminal that sets
// ResizeByConn: the server's frames are the terminal's output, and the
// session's size, which the server tells before the frames drawn at it,
// goes to OnSize, for the terminal to take. It attaches once it knows the
// size the terminal's view fits, from the first ResizePixels, or after a
// moment at the size it had last.
type Stream struct {
	c        *Client
	sid      string
	attachMu sync.Mutex // one attach at a time
	mu       sync.Mutex
	cond     *sync.Cond
	conn     net.Conn
	r        *bufio.Reader
	err      error
	closed   bool
	// fit is the size the terminal's view fits, theme its colors and
	// reduce whether the window asks for reduced motion; sent, sentTheme
	// and sentReduce are what the server was told last.
	fit, sent          fit
	theme, sentTheme   *terminal.Theme
	reduce, sentReduce bool
	// cols and rows are the session's size, as the server told it last,
	// zero before; onSize takes it.
	cols, rows int
	onSize     func(cols, rows int)
	// onSurfaces takes the session's surfaces (OnSurfaces).
	onSurfaces func(*SurfaceSet, []SurfaceUpdate)
	// onBlob takes the programs' blobs (OnBlob).
	onBlob func(id, mime string, data []byte)
	// left is what is left to read of the frame being read, by the
	// terminal's reading goroutine alone.
	left int
	// Odd from the size message until the reader has consumed the
	// entire replacement frame. Only Read advances it.
	resizeFrame atomic.Uint64

	// OnData, when set, is called with the size of the frames read, from
	// the reading goroutine.
	OnData func(n int)
}

// fit is a size a terminal's view fits: cells, and a cell in pixels,
// zero when unknown.
type fit struct{ cols, rows, cellWidth, cellHeight int }

// errFraming is a stream's error for what the server never sends.
var errFraming = errors.New("rex: bad frame")

// Stream returns a stream of the session sid, which attaches lazily.
func (c *Client) Stream(sid string, cols, rows int) *Stream {
	s := &Stream{c: c, sid: sid, fit: fit{cols: cols, rows: rows}}
	s.cond = sync.NewCond(&s.mu)
	time.AfterFunc(400*time.Millisecond, func() {
		s.attach()
		s.sync()
	})
	return s
}

// attach attaches to the session at the terminal's size, once.
func (s *Stream) attach() {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	s.mu.Lock()
	if s.conn != nil || s.err != nil || s.closed {
		s.mu.Unlock()
		return
	}
	f, theme, reduce := s.fit, s.theme, s.reduce
	s.mu.Unlock()
	conn, err := s.c.dial()
	if err == nil {
		b, _ := json.Marshal(Attach{Op: "attach", SID: s.sid, Cols: f.cols, Rows: f.rows, CellWidth: f.cellWidth, CellHeight: f.cellHeight, Theme: theme, Reduce: reduce})
		if _, err = conn.Write(append(b, '\n')); err == nil {
			err = readOK(conn)
		}
		if err != nil {
			conn.Close()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		if err == nil {
			conn.Close()
		}
		return
	}
	if err != nil {
		s.err = err
	} else {
		s.conn, s.r, s.sent, s.sentTheme, s.sentReduce = conn, bufio.NewReaderSize(conn, 64<<10), f, theme, reduce
	}
	s.cond.Broadcast()
}

// sync tells the server the terminal's size and colors and the window's
// motion, once attached, when it was told others.
func (s *Stream) sync() error {
	s.mu.Lock()
	if s.conn == nil {
		s.mu.Unlock()
		return nil
	}
	f, theme, reduce := s.fit, s.theme, s.reduce
	resize, retheme, remotion := f != s.sent, theme != s.sentTheme, reduce != s.sentReduce
	s.sent, s.sentTheme, s.sentReduce = f, theme, reduce
	s.mu.Unlock()
	if retheme {
		if err := s.c.call(Request{Op: "theme", SID: s.sid, Theme: theme}, nil); err != nil {
			return err
		}
	}
	if remotion {
		if err := s.c.call(Request{Op: "motion", SID: s.sid, Reduce: reduce}, nil); err != nil {
			return err
		}
	}
	if resize {
		return s.c.Resize(s.sid, f.cols, f.rows, f.cellWidth, f.cellHeight)
	}
	return nil
}

// readOK reads the server's answer to an attach, a byte at a time so as
// to read nothing past it.
func readOK(conn net.Conn) error {
	line, err := readLine(conn)
	if err != nil {
		return err
	}
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &res); err != nil {
		return err
	}
	if !res.OK {
		return errors.New(res.Error)
	}
	return nil
}

// readLine reads a line of the server's, a byte at a time so as to read
// nothing past it, without its newline.
func readLine(conn net.Conn) ([]byte, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		if _, err := conn.Read(b); err != nil {
			return nil, err
		}
		if b[0] == '\n' {
			return line, nil
		}
		line = append(line, b[0])
		if len(line) > 4096 {
			return nil, errors.New("rex: bad answer")
		}
	}
}

func (s *Stream) wait() (net.Conn, *bufio.Reader, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.conn == nil && s.err == nil && !s.closed {
		s.cond.Wait()
	}
	if s.closed {
		return nil, nil, io.EOF
	}
	return s.conn, s.r, s.err
}

// ResizeFrame identifies the last complete grid and whether the terminal
// is still replacing its scrollback and image placements after a resize.
func (s *Stream) ResizeFrame() (generation uint64, loading bool) {
	n := s.resizeFrame.Load()
	return n / 2, n&1 != 0
}

// Read reads the frames, and gives OnSize the session's size where the
// server tells it.
func (s *Stream) Read(p []byte) (int, error) {
	// The last chunk returned by Read has been fed to the terminal
	// only when it comes back for more, not when left reaches zero.
	if s.left == 0 && s.resizeFrame.Load()&1 != 0 {
		s.resizeFrame.Add(1)
	}
	_, r, err := s.wait()
	if err != nil {
		return 0, err
	}
	for s.left == 0 {
		var h [5]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint32(h[1:]))
		switch h[0] {
		case msgFrame:
			s.left = n
		case msgSize:
			var b [4]byte
			if n != len(b) {
				return 0, errFraming
			}
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return 0, err
			}
			cols, rows := int(binary.BigEndian.Uint16(b[:2])), int(binary.BigEndian.Uint16(b[2:]))
			s.resizeFrame.Or(1)
			s.mu.Lock()
			s.cols, s.rows = cols, rows
			onSize := s.onSize
			s.mu.Unlock()
			if onSize != nil {
				onSize(cols, rows)
			}
		case msgSurface, msgSurfaceUpdates:
			if n > 64<<20 {
				return 0, errFraming
			}
			b := make([]byte, n)
			if _, err := io.ReadFull(r, b); err != nil {
				return 0, err
			}
			var set *SurfaceSet
			var updates []SurfaceUpdate
			if h[0] == msgSurface {
				set = &SurfaceSet{}
				if err := json.Unmarshal(b, set); err != nil {
					return 0, errFraming
				}
			} else if err := json.Unmarshal(b, &updates); err != nil {
				return 0, errFraming
			}
			s.mu.Lock()
			onSurfaces := s.onSurfaces
			s.mu.Unlock()
			if onSurfaces != nil {
				onSurfaces(set, updates)
			}
		case msgBlob:
			if n < 65 || n > 32<<20 {
				return 0, errFraming
			}
			b := make([]byte, n)
			if _, err := io.ReadFull(r, b); err != nil {
				return 0, err
			}
			ml := int(b[64])
			if 65+ml > n {
				return 0, errFraming
			}
			s.mu.Lock()
			onBlob := s.onBlob
			s.mu.Unlock()
			if onBlob != nil {
				onBlob(string(b[:64]), string(b[65:65+ml]), b[65+ml:])
			}
		default:
			return 0, errFraming
		}
	}
	n, err := r.Read(p[:min(len(p), s.left)])
	s.left -= n
	if n > 0 && s.OnData != nil {
		s.OnData(n)
	}
	return n, err
}

func (s *Stream) Write(p []byte) (int, error) {
	conn, _, err := s.wait()
	if err != nil {
		return 0, err
	}
	return conn.Write(p)
}

// OnSize has the terminal take the session's size, where the server
// tells it, and now when it told one already: the terminal's Resize.
func (s *Stream) OnSize(f func(cols, rows int)) {
	s.mu.Lock()
	s.onSize = f
	cols, rows := s.cols, s.rows
	s.mu.Unlock()
	if cols > 0 && rows > 0 {
		f(cols, rows)
	}
}

// OnSurfaces has f take the session's surfaces of the Tern Surface
// Protocol, as the server sends them, from the reading goroutine: all of
// them (set) as the stream attaches, and what changed (updates) after
// that, which a SurfaceMirror applies.
func (s *Stream) OnSurfaces(f func(set *SurfaceSet, updates []SurfaceUpdate)) {
	s.mu.Lock()
	s.onSurfaces = f
	s.mu.Unlock()
}

// OnBlob gives f the blobs of the session's programs, images their
// surfaces show by id, each once.
func (s *Stream) OnBlob(f func(id, mime string, data []byte)) {
	s.mu.Lock()
	s.onBlob = f
	s.mu.Unlock()
}

// TSPEvent sends the session's program an event of a surface: what the
// user did on it in the terminal.
func (s *Stream) TSPEvent(ev any) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return s.c.call(Request{Op: "tspEvent", SID: s.sid, Event: b}, nil)
}

// TSPSize tells the session the rows a surface of its program's needs,
// as the window laid it out, and those of the dock pinned under it.
func (s *Stream) TSPSize(sf string, rows, dock int) error {
	return s.c.call(Request{Op: "tspSize", SID: s.sid, Surface: sf, Rows: rows, Dock: dock}, nil)
}

// ResizePixels tells the session the size the terminal's view fits, in
// cells and its cells in pixels, attaching first: the server's terminal
// answers programs in them. The view tells it (Options.ResizeByConn).
func (s *Stream) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	s.mu.Lock()
	s.fit = fit{cols, rows, cellWidth, cellHeight}
	s.mu.Unlock()
	s.attach()
	return s.sync()
}

// UseTheme tells the session the terminal's colors, which the server's
// terminal answers programs that ask with, once attached.
func (s *Stream) UseTheme(theme *terminal.Theme) error {
	s.mu.Lock()
	s.theme = theme
	s.mu.Unlock()
	return s.sync()
}

// UseMotion tells the session whether the window asks for reduced
// motion, which its programs are told, once attached.
func (s *Stream) UseMotion(reduce bool) error {
	s.mu.Lock()
	s.reduce = reduce
	s.mu.Unlock()
	return s.sync()
}

// Clear has the server clear the session's screen, as the user asked in
// the terminal (Options.OnClear).
func (s *Stream) Clear() error {
	return s.c.call(Request{Op: "clear", SID: s.sid}, nil)
}

// Claim gives the session the size the terminal's view fits again, when
// the session has another, as the window in use does when another window
// gave the session its own.
func (s *Stream) Claim() error {
	s.mu.Lock()
	f := s.fit
	if s.conn == nil || f.cols <= 0 || f.rows <= 0 || f.cols == s.cols && f.rows == s.rows {
		s.mu.Unlock()
		return nil
	}
	// The server says the size next; until then, the stream does not
	// ask again.
	s.cols, s.rows, s.sent = f.cols, f.rows, f
	s.mu.Unlock()
	return s.c.Resize(s.sid, f.cols, f.rows, f.cellWidth, f.cellHeight)
}

// Close detaches; the session goes on.
func (s *Stream) Close() error {
	s.mu.Lock()
	s.closed = true
	conn := s.conn
	s.cond.Broadcast()
	s.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}
