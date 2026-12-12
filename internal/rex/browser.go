//go:build darwin || linux || windows

package rex

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"sync"
	"time"
)

// browserListener accepts the browser socket's connections: a socket
// file, or a named pipe on Windows.
type browserListener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
}

// maxBrowserFrame caps a frame, as Tern does.
const maxBrowserFrame = 256 << 20

// browserTimeout is how long an op waits for its window's answer.
const browserTimeout = 2 * time.Minute

// browserHub routes the ops of the browser socket to the windows.
type browserHub struct {
	s         *Server
	mu        sync.Mutex
	nextReq   int64
	nextBlock int64
	pending   map[int64]*browserWait
	// blocks are the windows' pages, by the control connection of the
	// window that has each.
	blocks map[int64]*control
}

// browserWait is an op waiting for its answers: asked are the windows
// asked, which skips or a window that goes count off; merge collects
// the lists of blocks, for the op that asks every window; by is the
// window that answered.
type browserWait struct {
	done   chan json.RawMessage
	asked  map[*control]bool
	merge  bool
	blocks []json.RawMessage
	by     *control
}

func newBrowserHub(s *Server) *browserHub {
	return &browserHub{s: s, pending: map[int64]*browserWait{}, blocks: map[int64]*control{}}
}

// serve accepts the browser socket's connections until the server quits.
func (h *browserHub) serve(ln browserListener) {
	go func() {
		<-h.s.quit
		ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-h.s.quit:
				return
			default:
			}
			log.Printf("rex: browser socket: %v", err)
			return
		}
		go h.conn(conn)
	}
}

// conn serves a program's connection: each request is answered aside,
// for a slow page not to hold up the others.
func (h *browserHub) conn(conn io.ReadWriteCloser) {
	defer conn.Close()
	var wmu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		defer wmu.Unlock()
		writeBrowserFrame(conn, b)
	}
	for {
		frame, err := readBrowserFrame(conn)
		if err != nil {
			return
		}
		var msg map[string]json.RawMessage
		if json.Unmarshal(frame, &msg) != nil {
			return
		}
		if _, ok := msg["hello"]; ok {
			send(map[string]any{"welcome": map[string]any{"ops": []string{"browser"}}})
			continue
		}
		var id int64
		if json.Unmarshal(msg["id"], &id) != nil {
			continue
		}
		op, ok := msg["browser"]
		if !ok {
			// A kind of request this server does not answer, as fork.
			for kind := range msg {
				if kind != "id" {
					send(map[string]any{"id": id, kind: BrowserError("unsupported", "GoRex does not answer "+kind)})
					break
				}
			}
			continue
		}
		go func() { send(map[string]any{"id": id, "browser": h.op(op)}) }()
	}
}

// readBrowserFrame reads a frame's JSON.
func readBrowserFrame(r io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(head[:])
	if n > maxBrowserFrame {
		return nil, fmt.Errorf("rex: a %d-byte browser frame", n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

// writeBrowserFrame writes b as a frame.
func writeBrowserFrame(w io.Writer, b []byte) error {
	frame := make([]byte, 4+len(b))
	binary.LittleEndian.PutUint32(frame, uint32(len(b)))
	copy(frame[4:], b)
	_, err := w.Write(frame)
	return err
}

// browserOp is what the hub reads of an op to route it.
type browserOp struct {
	Op    string `json:"op"`
	Block *int64 `json:"block"`
	Owner *int64 `json:"owner"`
}

// op routes an op to its window and returns the window's answer.
func (h *browserHub) op(raw json.RawMessage) json.RawMessage {
	var o browserOp
	if err := json.Unmarshal(raw, &o); err != nil || o.Op == "" {
		return BrowserError("invalid", "a browser op needs an op")
	}
	switch {
	case o.Op == "open":
		if o.Owner == nil {
			return BrowserError("invalid", "open needs the owner pane (TERN_PANE)")
		}
		sid := SessionOfPane(*o.Owner)
		h.mu.Lock()
		h.nextBlock++
		block := h.nextBlock
		h.mu.Unlock()
		answer, c := h.ask(BrowserCall{SID: sid, Block: block, Op: raw}, h.controls(), false)
		if c != nil && answerOK(answer) {
			h.mu.Lock()
			h.blocks[block] = c
			h.mu.Unlock()
		}
		return answer
	case o.Op == "blocks":
		answer, _ := h.ask(BrowserCall{Op: raw}, h.controls(), true)
		return answer
	case o.Block != nil:
		h.mu.Lock()
		c := h.blocks[*o.Block]
		h.mu.Unlock()
		if c == nil {
			return BrowserError("not_found", fmt.Sprintf("there is no browser block %d", *o.Block))
		}
		answer, by := h.ask(BrowserCall{Block: *o.Block, Op: raw}, []*control{c}, false)
		if by == nil && !answerOK(answer) && errorKind(answer) == "no_window" {
			// Its window went while it asked.
			return BrowserError("not_found", fmt.Sprintf("browser block %d closed with its window", *o.Block))
		}
		return answer
	default:
		// An op of the window's, as clipboard: one window answers it.
		cs := h.controls()
		if len(cs) > 1 {
			cs = cs[:1]
		}
		answer, _ := h.ask(BrowserCall{Op: raw}, cs, false)
		return answer
	}
}

// errorKind is the kind of a failed answer.
func errorKind(answer json.RawMessage) string {
	var a struct {
		Error struct {
			Kind string `json:"kind"`
		} `json:"error"`
	}
	json.Unmarshal(answer, &a)
	return a.Error.Kind
}

// answerOK tells whether answer succeeded.
func answerOK(answer json.RawMessage) bool {
	var a struct {
		OK json.RawMessage `json:"ok"`
	}
	return json.Unmarshal(answer, &a) == nil && a.OK != nil
}

// controls are the windows connected now.
func (h *browserHub) controls() []*control {
	e := h.s.events
	e.mu.Lock()
	defer e.mu.Unlock()
	cs := make([]*control, 0, len(e.conns))
	for c := range e.conns {
		if c.windows {
			cs = append(cs, c)
		}
	}
	return cs
}

// ask passes call to the windows cs and waits for the first answer that
// is not a skip, which it returns with the window that gave it; with
// merge, for blocks, it waits for every window and joins their lists.
func (h *browserHub) ask(call BrowserCall, cs []*control, merge bool) (json.RawMessage, *control) {
	if len(cs) == 0 {
		return BrowserError("no_window", "no GoRex window is connected to this session's server"), nil
	}
	w := &browserWait{done: make(chan json.RawMessage, 1), asked: map[*control]bool{}, merge: merge}
	for _, c := range cs {
		w.asked[c] = true
	}
	h.mu.Lock()
	h.nextReq++
	call.Req = h.nextReq
	h.pending[call.Req] = w
	h.mu.Unlock()
	data, _ := json.Marshal(call)
	for _, c := range cs {
		c.reply(Response{Event: "browser", Data: data})
	}
	select {
	case answer := <-w.done:
		h.mu.Lock()
		defer h.mu.Unlock()
		return answer, w.by
	case <-time.After(browserTimeout):
		h.mu.Lock()
		delete(h.pending, call.Req)
		h.mu.Unlock()
		return BrowserError("unresponsive", "the GoRex window did not answer in time"), nil
	}
}

// answer takes window c's answer to a call.
func (h *browserHub) answer(c *control, a BrowserAnswer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.pending[a.Req]
	if w == nil || !w.asked[c] {
		return
	}
	delete(w.asked, c)
	switch {
	case a.Skip:
	case w.merge:
		var ok struct {
			OK struct {
				Blocks []json.RawMessage `json:"blocks"`
			} `json:"ok"`
		}
		if json.Unmarshal(a.Answer, &ok) == nil {
			w.blocks = append(w.blocks, ok.OK.Blocks...)
		}
	default:
		delete(h.pending, a.Req)
		w.by = c
		w.done <- a.Answer
		return
	}
	if len(w.asked) > 0 {
		return
	}
	delete(h.pending, a.Req)
	if w.merge {
		if w.blocks == nil {
			w.blocks = []json.RawMessage{}
		}
		w.done <- BrowserOK(map[string]any{"blocks": w.blocks})
		return
	}
	w.done <- BrowserError("no_window", "no GoRex window shows this session")
}

// dropControl forgets the blocks of a window that went, and counts it
// off the calls it was asked.
func (h *browserHub) dropControl(c *control) {
	h.mu.Lock()
	for b, bc := range h.blocks {
		if bc == c {
			delete(h.blocks, b)
		}
	}
	var reqs []int64
	for req, w := range h.pending {
		if w.asked[c] {
			reqs = append(reqs, req)
		}
	}
	h.mu.Unlock()
	for _, req := range reqs {
		h.answer(c, BrowserAnswer{Req: req, Skip: true})
	}
}

// newBlock gives a page that window c opened for the user a block.
func (h *browserHub) newBlock(c *control) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextBlock++
	h.blocks[h.nextBlock] = c
	return h.nextBlock
}
