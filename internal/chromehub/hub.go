package chromehub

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
	"strings"
	"sync"
)

// Main runs the hub for the extension that started GoRex as its native
// messaging host, origin being the extension's chrome-extension://
// address, until Chrome closes the extension's port. It returns the
// process's exit code.
func Main(origin string) int {
	os.MkdirAll(Dir(), 0o755)
	if f, err := os.OpenFile(filepath.Join(Dir(), "hub.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		if st, err := f.Stat(); err == nil && st.Size() > 1<<20 {
			f.Truncate(0)
		}
		log.SetOutput(f)
	}
	log.SetPrefix(fmt.Sprintf("[hub %d] ", os.Getpid()))
	if id := strings.TrimSuffix(strings.TrimPrefix(origin, "chrome-extension://"), "/"); id != ExtensionID {
		log.Printf("started by %s, which is not GoRex's extension", origin)
		return 1
	}
	h := newHub(os.Stdin, os.Stdout)
	if err := h.run(listenSocket); err != nil {
		log.Print(err)
		return 1
	}
	return 0
}

// listenSocket listens on the socket of the hub of profile, in place of
// one a hub before left.
func listenSocket(profile string) (net.Listener, error) {
	p := SocketPath(profile)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.Remove(p)
	return net.Listen("unix", p)
}

// hub routes the windows' requests to the extension, and the extension's
// answers and events back. A tab belongs to the window that opened it:
// only that window may use it, its events go to that window alone, and
// it closes when the window goes.
type hub struct {
	in    io.Reader
	out   io.Writer
	outMu sync.Mutex

	mu      sync.Mutex
	profile string
	next    int64
	pending map[int64]pending
	owner   map[int]*window
	windows map[*window]bool
}

// pending is a request the hub sent the extension for a window, nil for
// the hub's own, under the window's id.
type pending struct {
	w     *window
	id    json.RawMessage
	op    string
	tabID int
}

// window is a GoRex window's connection to the hub.
type window struct {
	conn net.Conn
	mu   sync.Mutex
}

func (w *window) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	w.write(b)
}

func (w *window) write(b []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.Write(append(b, '\n'))
}

func newHub(in io.Reader, out io.Writer) *hub {
	return &hub{in: in, out: out, pending: map[int64]pending{}, owner: map[int]*window{}, windows: map[*window]bool{}}
}

// fromExtension is a message of the extension's: its hello, an answer to
// a request (ID), or an event.
type fromExtension struct {
	Hello   string          `json:"hello"`
	Profile string          `json:"profile"`
	Build   string          `json:"build"`
	ID      *int64          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *string         `json:"error"`
	Event   string          `json:"event"`
	TabID   int             `json:"tabId"`
}

// run serves the extension until its port closes, and the windows on the
// socket listen gives for its profile.
func (h *hub) run(listen func(profile string) (net.Listener, error)) error {
	b, err := readFrame(h.in)
	if err != nil {
		return fmt.Errorf("no hello from the extension: %w", err)
	}
	var hello fromExtension
	if json.Unmarshal(b, &hello) != nil || hello.Hello != "gorex" || hello.Profile == "" {
		return fmt.Errorf("the extension's hello names no profile: %s", b)
	}
	h.profile = hello.Profile
	log.Printf("profile %q, extension build %s", hello.Profile, hello.Build)
	if hello.Build != Build() {
		// The copy is another GoRex's: this one's files, and the
		// extension reloads into them, starting a new hub.
		if _, err := WriteExtension(hello.Profile); err != nil {
			return fmt.Errorf("can't update the extension's files: %w", err)
		}
		log.Printf("updated the extension to build %s; it reloads", Build())
		h.toExtension(map[string]any{"op": "reload"}, pending{})
		io.Copy(io.Discard, h.in)
		return nil
	}
	ln, err := listen(hello.Profile)
	if err != nil {
		return err
	}
	defer ln.Close()
	go h.accept(ln)
	for {
		b, err := readFrame(h.in)
		if err != nil {
			log.Printf("the extension's port closed: %v", err)
			h.mu.Lock()
			for w := range h.windows {
				w.conn.Close()
			}
			h.mu.Unlock()
			return nil
		}
		h.fromExtension(b)
	}
}

func (h *hub) accept(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		w := &window{conn: c}
		h.mu.Lock()
		h.windows[w] = true
		h.mu.Unlock()
		go h.serve(w)
	}
}

// fromExtension routes a message of the extension's.
func (h *hub) fromExtension(b []byte) {
	var m fromExtension
	if json.Unmarshal(b, &m) != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if m.ID != nil {
		p, ok := h.pending[*m.ID]
		if !ok {
			return
		}
		delete(h.pending, *m.ID)
		if m.Error == nil {
			switch p.op {
			case "createTab":
				var r struct {
					TabID int `json:"tabId"`
				}
				json.Unmarshal(m.Result, &r)
				if p.w == nil || !h.windows[p.w] {
					// The window went while the tab opened.
					h.toExtensionLocked(map[string]any{"op": "closeTab", "tabId": r.TabID}, pending{op: "closeTab"})
					return
				}
				h.owner[r.TabID] = p.w
			case "closeTab":
				delete(h.owner, p.tabID)
			}
		}
		if p.w == nil {
			return
		}
		if m.Error != nil {
			p.w.send(map[string]any{"id": p.id, "error": *m.Error})
		} else {
			p.w.send(map[string]any{"id": p.id, "result": m.Result})
		}
		return
	}
	switch m.Event {
	case "":
	case "active":
		// Which tab a Chrome window shows: every window keeps track of
		// whether its tabs are the shown ones.
		for w := range h.windows {
			w.write(b)
		}
	default:
		w := h.owner[m.TabID]
		if m.Event == "removed" {
			delete(h.owner, m.TabID)
		}
		if w != nil {
			w.write(b)
		}
	}
}

// fromWindow is a request of a window's.
type fromWindow struct {
	ID      json.RawMessage `json:"id"`
	Op      string          `json:"op"`
	TabID   int             `json:"tabId"`
	Version int             `json:"version"`
}

// serve takes a window's requests until it goes, then closes its tabs.
func (h *hub) serve(w *window) {
	sc := bufio.NewScanner(w.conn)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var m fromWindow
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if err := h.request(w, m, line); err != nil {
			w.send(map[string]any{"id": m.ID, "error": err.Error()})
		}
	}
	w.conn.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.windows, w)
	for tab, o := range h.owner {
		if o == w {
			delete(h.owner, tab)
			h.toExtensionLocked(map[string]any{"op": "closeTab", "tabId": tab}, pending{op: "closeTab", tabID: tab})
		}
	}
}

// request passes a window's request to the extension, but hello, which
// the hub answers.
func (h *hub) request(w *window, m fromWindow, line []byte) error {
	switch m.Op {
	case "hello":
		if m.Version != Version {
			exe, _ := os.Executable()
			return fmt.Errorf("Chrome uses the GoRex in %s, which speaks another version of GoRex's protocol. Set up Chrome again from this GoRex.", exe)
		}
		w.send(map[string]any{"id": m.ID, "result": map[string]any{"version": Version, "profile": h.profile, "build": Build()}})
		return nil
	case "createTab":
	case "send", "closeTab", "select", "show":
		h.mu.Lock()
		o := h.owner[m.TabID]
		h.mu.Unlock()
		if o != w {
			return fmt.Errorf("tab %d is not this window's", m.TabID)
		}
	default:
		return errors.New("the hub does not know the request " + m.Op)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return err
	}
	h.toExtension(fields, pending{w: w, id: m.ID, op: m.Op, tabID: m.TabID})
	return nil
}

func (h *hub) toExtension(fields any, p pending) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.toExtensionLocked(fields, p)
}

// toExtensionLocked sends a request under the hub's own id, which the
// answer comes back with; h.mu is held.
func (h *hub) toExtensionLocked(fields any, p pending) {
	h.next++
	id := h.next
	var b []byte
	switch f := fields.(type) {
	case map[string]json.RawMessage:
		f["id"] = json.RawMessage(fmt.Sprint(id))
		b, _ = json.Marshal(f)
	case map[string]any:
		f["id"] = id
		b, _ = json.Marshal(f)
	}
	h.pending[id] = p
	h.outMu.Lock()
	defer h.outMu.Unlock()
	if err := writeFrames(h.out, b, id); err != nil {
		log.Printf("writing to the extension: %v", err)
	}
}
