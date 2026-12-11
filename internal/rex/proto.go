// Package rex is GoRex's session server and its client.
//
// The server owns the pseudo-terminals: shells keep running when the app
// quits, and the next launch attaches to them again. Each session's
// terminal is the server's, which programs write to and which answers
// them; windows show it through frames (terminal.Mirror). The app talks
// to the server over a Unix socket: a control connection of JSON lines
// (requests and their responses), and one connection per attached
// session, which carries frames to the window and what is typed back.
package rex

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// ProtocolVersion changes whenever the wire protocol does.
const ProtocolVersion = 10

// Version is the version of GoRex this server is, as 0.1.26, which its
// hello tells: the app sets it to its own, and the servers it copies to
// hosts have it linked in (tools/remotepayload). A client replaces a
// server of an older version only (Older).
var Version string

// Older reports whether version a of GoRex is older than b, by their
// numbers, major, minor and patch: "" is older than any, as a server from
// before servers told theirs, and what follows a "-" counts for nothing,
// so a development build is as new as its version.
func Older(a, b string) bool {
	pa, okA := versionNumbers(a)
	pb, okB := versionNumbers(b)
	if !okB {
		return false
	}
	if !okA {
		return true
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

// versionNumbers parses "X.Y.Z", with anything after a "-" left out.
func versionNumbers(v string) ([3]int, bool) {
	var n [3]int
	v, _, _ = strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

// BridgeReady starts the line a bridge prints before it multiplexes its
// standard input and output; the rest of the line is its executable.
const BridgeReady = "GOREX-BRIDGE "

// Request is a line of the control connection, from the client.
type Request struct {
	ID     int64          `json:"id"`
	Op     string         `json:"op"`
	SID    string         `json:"sid,omitempty"`
	Cols   int            `json:"cols,omitempty"`
	Rows   int            `json:"rows,omitempty"`
	Create *CreateOptions `json:"create,omitempty"`
	// Serial is what serialSet changes a serial port's session to.
	Serial *SerialOptions `json:"serial,omitempty"`
	// CellWidth and CellHeight are the size of the window's cells in
	// pixels, for resize and attach: the session's terminal answers
	// programs in them, and its pseudo-terminal reports the screen in
	// them. Zero when unknown.
	CellWidth  int `json:"cellWidth,omitempty"`
	CellHeight int `json:"cellHeight,omitempty"`
	// Theme is the window's colors, for theme: the session's terminal
	// answers programs that ask the colors with them.
	Theme *terminal.Theme `json:"theme,omitempty"`
	// Reduce tells, for motion, that the window asks for reduced
	// motion, which the session's programs are told.
	Reduce bool `json:"reduce,omitempty"`
	// Event is a TSP event of a window, for tspEvent: what the user did
	// on a surface, which the session's program gets. Surface names a
	// surface for tspSize, which Rows measures, and Dock the rows of the
	// dock pinned under it.
	Event   json.RawMessage `json:"event,omitempty"`
	Surface string          `json:"surface,omitempty"`
	Dock    int             `json:"dock,omitempty"`
	// Key names a document of the app's, for get and set, which keeps
	// Value; the server stores it and does not read it.
	Key   string          `json:"key,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	// Path is a file of the host's for stat, readDir, readFile,
	// writeFile and the file operations (mkdir, createFile, rename, copy,
	// trash, delete); Data what writeFile writes, and To where rename and
	// copy put Path. Max caps what readFile reads, 0 for no cap;
	// IfModTime, when set, has writeFile refuse a file modified since
	// then.
	Path      string    `json:"path,omitempty"`
	To        string    `json:"to,omitempty"`
	Data      []byte    `json:"data,omitempty"`
	Max       int64     `json:"max,omitempty"`
	IfModTime time.Time `json:"ifModTime,omitzero"`
	// Rev is the git revision readGitFile reads Path at, a commit-ish or
	// :0 for the index; Max caps it as it does readFile. Blob, when set,
	// is the object id the client has of it: the same one answers
	// Unchanged, without the bytes.
	Rev  string `json:"rev,omitempty"`
	Blob string `json:"blob,omitempty"`
}

// FileInfo describes a file of the host's, as stat and readDir report.
type FileInfo struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Mode    uint32    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	Dir     bool      `json:"dir,omitempty"`
}

// FileData is a file's bytes as readFile answers, with the modification
// time they were read at; writeFile answers the time it wrote.
type FileData struct {
	Data    []byte    `json:"data,omitempty"`
	ModTime time.Time `json:"modTime"`
}

// GitFileData is a file's bytes at a revision as readGitFile answers,
// with the object id of the blob they are; Unchanged, without the
// bytes, when that is the Blob asked with.
type GitFileData struct {
	Data      []byte `json:"data,omitempty"`
	Blob      string `json:"blob"`
	Unchanged bool   `json:"unchanged,omitempty"`
}

// ErrTooLarge is readFile's error for a file over the cap asked.
const ErrTooLarge = "too large"

// ErrChanged is writeFile's error for a file modified since IfModTime.
const ErrChanged = "changed on disk"

// Response answers the Request with the same ID. An ID of 0 is an event
// the server sends on its own: Event names it, "changed" with Path for a
// watched directory whose entries or their contents changed, "sessions"
// for a session created, ended, or whose program, directory, title,
// size or status changed, "bell" with Path the session whose program
// rang it, and "notify" with Path the session and Data a Notice.
type Response struct {
	ID    int64           `json:"id"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Event string          `json:"event,omitempty"`
	Path  string          `json:"path,omitempty"`
}

// Notice is a desktop notification a session's program sent (OSC 9, OSC
// 777), for the windows to show.
type Notice struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

// Event is what the server told on its own: see Response.
type Event struct {
	Event string
	Path  string
	Data  json.RawMessage
}

// GitStatus is the answer to gitStatus: the repository Path is in, and
// the files git sees as changed, relative to Root with "/".
type GitStatus struct {
	Root  string      `json:"root,omitempty"`
	Files []GitChange `json:"files,omitempty"`
	// Truncated tells that the list stopped at maxGitFiles.
	Truncated bool `json:"truncated,omitempty"`
}

// GitChange is a file's status: one of M (modified), A (added), D
// (deleted), R (renamed), U (untracked), C (conflict), I (ignored).
type GitChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// CreateOptions start a session.
type CreateOptions struct {
	// Command runs instead of the user's login shell; Login starts it as a
	// login shell too, as the user's shell is, with "-" before its name.
	Command []string `json:"command,omitempty"`
	Login   bool     `json:"login,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	Env     []string `json:"env,omitempty"`
	Cols    int      `json:"cols,omitempty"`
	Rows    int      `json:"rows,omitempty"`
	// Scrollback is about how many lines of output the session keeps
	// above its screen, for the windows that attach to it: the server's
	// default when zero.
	Scrollback int `json:"scrollback,omitempty"`
	// ImageLimit is the most bytes the images of the Kitty graphics
	// protocol take, as terminal.Options.ImageLimit: its default when
	// zero, none when negative.
	ImageLimit int64 `json:"imageLimit,omitempty"`
	// Identity is the terminal the session's programs are told they run
	// in, by TERM_PROGRAM: "ghostty", or GoRex's own otherwise.
	Identity string `json:"identity,omitempty"`
	// TSP has the session answer programs that speak the Tern Surface
	// Protocol, whose surfaces the windows then draw.
	TSP bool `json:"tsp,omitempty"`
	// Serial, when set, has the session talk to a serial port instead
	// of running a program.
	Serial *SerialOptions `json:"serial,omitempty"`
	// Resume, when set, has the session bring back a program by its
	// resume command, which a session of the server before this one
	// reported (resume.go): in the shell, after its startup files, or as
	// the session's first process.
	Resume *ResumeCommand `json:"resume,omitempty"`
}

// SerialOptions are a serial port's, for a session of one: the path it
// was chosen at and its adapter's USB IDs and serial number, by which it
// is found again after it was unplugged; its speed and framing (data
// bits, parity N, E, O, M or S, stop bits 1, 1.5 or 2); and what typing
// sends: Enter CR, or "crlf" or "lf"; Backspace DEL, or "bs" for BS; and
// Echo has what is typed show, for devices that echo nothing. Name is the
// host's, which another host's session that finds the port open here
// tells.
type SerialOptions struct {
	Path      string `json:"path"`
	VID       string `json:"vid,omitempty"`
	PID       string `json:"pid,omitempty"`
	Serial    string `json:"serial,omitempty"`
	Baud      int    `json:"baud"`
	DataBits  int    `json:"dataBits"`
	Parity    string `json:"parity"`
	StopBits  string `json:"stopBits"`
	Enter     string `json:"enter,omitempty"`
	Backspace string `json:"backspace,omitempty"`
	Echo      bool   `json:"echo,omitempty"`
	Name      string `json:"name,omitempty"`
}

// SessionInfo describes a session and what runs in it now.
type SessionInfo struct {
	ID      string    `json:"id"`
	PID     int       `json:"pid"`
	Shell   string    `json:"shell"`
	Created time.Time `json:"created"`
	// Program is the name of the program in the foreground, and Args its
	// arguments; Idle tells that it is the shell itself, at its prompt.
	Program string   `json:"program"`
	Args    []string `json:"args,omitempty"`
	Idle    bool     `json:"idle"`
	// Dir is the working directory of the program in the foreground.
	Dir string `json:"dir"`
	// Title is the last title a program set (OSC 0, OSC 2).
	Title      string    `json:"title,omitempty"`
	LastOutput time.Time `json:"lastOutput"`
	LastInput  time.Time `json:"lastInput"`
	Output     uint64    `json:"output"`
	Bells      int       `json:"bells"`
	Exited     bool      `json:"exited"`
	ExitCode   int       `json:"exitCode"`
	Attached   int       `json:"attached"`
	Cols       int       `json:"cols"`
	Rows       int       `json:"rows"`
	// Status is what its programs say they are doing, by the Program
	// Status Protocol (OSC 7501) or OSC 9;4 progress; nil when none says.
	Status *ProgramStatus `json:"status,omitempty"`
	// Port is the path of a serial session's port, PortHost the name of
	// its host, and PortState how it is: "open", "waiting" for it to be
	// plugged in, "released", "busy" in another host's session, which
	// Enter takes it from, or "failed" to open.
	Port      string `json:"port,omitempty"`
	PortHost  string `json:"portHost,omitempty"`
	PortState string `json:"portState,omitempty"`
}

// Hello is the server's answer to "hello".
type Hello struct {
	Version int       `json:"version"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	Host    HostInfo  `json:"host"`
	// Exe is the server's executable, and ExeTime when it was modified
	// last as the server started: a client tells by them a server another
	// build of GoRex started.
	Exe     string    `json:"exe,omitempty"`
	ExeTime time.Time `json:"exeTime,omitzero"`
	// GoRex is the server's version of GoRex (Version), "" for a server
	// from before servers told it.
	GoRex string `json:"gorex,omitempty"`
}

// HostInfo describes the machine the server runs on.
type HostInfo struct {
	Name   string `json:"name"`
	Model  string `json:"model"`
	Chip   string `json:"chip"`
	Memory uint64 `json:"memory"`
	OS     string `json:"os"`
	User   string `json:"user"`
	Home   string `json:"home"`
	// Portable tells a machine with a battery, as a laptop, where the
	// model does not.
	Portable bool `json:"portable,omitempty"`
	// GOOS is the server's runtime.GOOS.
	GOOS string `json:"goos,omitempty"`
}

// Attach is the first line of a connection attaching to a session, with
// the size the window's pane fits, the window's colors and whether it
// asks for reduced motion, as for resize, theme and motion.
type Attach struct {
	Op         string          `json:"op"` // "attach"
	SID        string          `json:"sid"`
	Cols       int             `json:"cols"`
	Rows       int             `json:"rows"`
	CellWidth  int             `json:"cellWidth,omitempty"`
	CellHeight int             `json:"cellHeight,omitempty"`
	Theme      *terminal.Theme `json:"theme,omitempty"`
	Reduce     bool            `json:"reduce,omitempty"`
}

// What the server sends an attached connection, after its answer: a
// message at a time, a byte of its kind, the length of what follows (4
// bytes, big-endian) and that. The connection sends the server what is
// typed, as is.
const (
	// msgFrame is a frame of the session's screen (terminal.Mirror),
	// which brings the window's terminal to what the session shows.
	msgFrame = 'F'
	// msgSize is the session's size, cols and rows (2 bytes each,
	// big-endian), which the window's terminal takes before the frames
	// that follow.
	msgSize = 'S'
	// msgSurface is the session's surfaces of the Tern Surface Protocol
	// whole, as JSON (SurfaceSet), when the window attaches and when it
	// lags too far for msgSurfaceUpdates.
	msgSurface = 'T'
	// msgSurfaceUpdates is what changed in the surfaces since the
	// version the window has, as JSON ([]SurfaceUpdate).
	msgSurfaceUpdates = 'U'
	// msgBlob is a blob of a program's, an image its surfaces show, once
	// for each window: its id (64 hex digits), the length of its mime
	// type (a byte), the mime type and its bytes.
	msgBlob = 'B'
)

// SurfaceSet is a session's surfaces whole, at a version of them, which
// the updates after it follow (SurfaceUpdate).
type SurfaceSet struct {
	V        uint64     `json:"v"`
	Surfaces []*Surface `json:"surfaces"`
}

// Dir returns the directory of the server's socket, log and state.
func Dir() string {
	if d := os.Getenv("GOREX_DIR"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "GoRex")
}

// SocketPath returns the path of the socket of the server whose directory
// is dir: in dir, unless that is too long a path for a socket, then in
// the temporary directory.
func SocketPath(dir string) string { return sockPath(dir, "server.sock") }

// sockPath returns the path of the socket name in dir, or, when that is
// too long a path for a socket, one in the temporary directory of a hash
// of it.
func sockPath(dir, name string) string {
	p := filepath.Join(dir, name)
	if len(p) < 100 {
		return p
	}
	h := fnv.New32a()
	h.Write([]byte(p))
	tmp := fmt.Sprintf("gorex-%x.sock", h.Sum32())
	if uid := os.Getuid(); uid >= 0 { // Windows has none, and a temporary directory per user
		tmp = fmt.Sprintf("gorex-%d-%x.sock", uid, h.Sum32())
	}
	return filepath.Join(os.TempDir(), tmp)
}
