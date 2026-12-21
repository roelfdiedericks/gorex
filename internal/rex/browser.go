//go:build darwin || linux || windows

package rex

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"sync"
)

// browserListener accepts the browser socket's connections: a socket
// file, or a named pipe on Windows.
type browserListener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
}

// maxBrowserFrame caps a frame, as Tern does.
const maxBrowserFrame = 256 << 20

// browserHub routes the ops of the browser socket to the windows. An op
// waits for its window as long as it takes, as in Tern: the program
// times its ops out itself, and a window that goes, or a program that
// leaves, ends the wait.
type browserHub struct {
	s         *Server
	mu        sync.Mutex
	nextReq   int64
	nextBlock int64
	pending   map[int64]*browserWait
	// blocks are the windows' pages, by the control connection of the
	// window that has each.
	blocks map[int64]*control
	// holds counts the programs' connections that hold each block: whose
	// ops named it, or opened it, and did not close or release it.
	holds map[int64]int
}

// browserWait is an op waiting for its answers: asked are the windows
// asked, which skips or a window that goes count off; merge collects
// the lists of blocks, for the op that asks every window; by is the
// window that answered. gone answers the op when a window it asked
// went and none answered (left).
type browserWait struct {
	done   chan json.RawMessage
	asked  map[*control]bool
	merge  bool
	blocks []json.RawMessage
	by     *control
	gone   json.RawMessage
	left   bool
}

func newBrowserHub(s *Server) *browserHub {
	return &browserHub{s: s, pending: map[int64]*browserWait{}, blocks: map[int64]*control{}, holds: map[int64]int{}}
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
// for a slow page not to hold up the others. When the program leaves,
// its ops still waiting end, and the blocks it held go back to the user.
func (h *browserHub) conn(conn io.ReadWriteCloser) {
	ctx, cancel := context.WithCancel(context.Background())
	var ops sync.WaitGroup
	held := map[int64]bool{}
	defer func() {
		conn.Close()
		cancel()
		ops.Wait()
		h.letGo(held)
	}()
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
		ops.Add(1)
		go func() {
			defer ops.Done()
			answer := h.op(ctx, op)
			h.hold(held, op, answer)
			send(map[string]any{"id": id, "browser": answer})
		}()
	}
}

// hold notes in held, the blocks a connection holds, what op did: an
// open that made a block, or an op that named one, holds it; a close
// or release of it that succeeded lets it go.
func (h *browserHub) hold(held map[int64]bool, raw, answer json.RawMessage) {
	var o browserOp
	json.Unmarshal(raw, &o)
	var block int64
	switch {
	case o.Op == "open" && answerOK(answer):
		var a struct {
			OK struct {
				Block int64 `json:"block"`
			} `json:"ok"`
		}
		json.Unmarshal(answer, &a)
		block = a.OK.Block
	case o.Block != nil:
		block = *o.Block
	}
	if block == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if (o.Op == "close" || o.Op == "release") && answerOK(answer) {
		if held[block] {
			delete(held, block)
			h.unhold(block)
		}
		return
	}
	if _, ok := h.blocks[block]; ok && !held[block] {
		held[block] = true
		h.holds[block]++
	}
}

// unhold counts a connection off block's holders, and tells whether
// none is left. h.mu is held.
func (h *browserHub) unhold(block int64) bool {
	if h.holds[block]--; h.holds[block] > 0 {
		return false
	}
	delete(h.holds, block)
	return true
}

// letGo hands the blocks held, of a connection that went, back to the
// user, those no other connection holds: a release of each, as Tern
// sends, so a program that died leaves no page driven.
func (h *browserHub) letGo(held map[int64]bool) {
	var free []int64
	h.mu.Lock()
	for block := range held {
		if h.unhold(block) {
			free = append(free, block)
		}
	}
	h.mu.Unlock()
	for _, block := range free {
		raw, _ := json.Marshal(map[string]any{"op": "release", "block": block})
		h.op(context.Background(), raw)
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

// op routes an op to its window and returns the window's answer, or an
// error when ctx ends first.
func (h *browserHub) op(ctx context.Context, raw json.RawMessage) json.RawMessage {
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
		gone := BrowserError("failed", "the GoRex window closed before the page opened")
		answer, c := h.ask(ctx, BrowserCall{SID: sid, Block: block, Op: raw}, h.controls(), false, gone)
		if c != nil && answerOK(answer) {
			h.mu.Lock()
			h.blocks[block] = c
			h.mu.Unlock()
		}
		return answer
	case o.Op == "blocks":
		answer, _ := h.ask(ctx, BrowserCall{Op: raw}, h.controls(), true, nil)
		return answer
	case o.Block != nil:
		h.mu.Lock()
		c := h.blocks[*o.Block]
		h.mu.Unlock()
		if c == nil {
			return BrowserError("not_found", fmt.Sprintf("there is no browser block %d", *o.Block))
		}
		gone := BrowserError("window_closed", "the GoRex window showing the browser closed")
		answer, _ := h.ask(ctx, BrowserCall{Block: *o.Block, Op: raw}, []*control{c}, false, gone)
		return answer
	default:
		// An op of the window's, as clipboard: one window answers it.
		cs := h.controls()
		if len(cs) > 1 {
			cs = cs[:1]
		}
		gone := BrowserError("window_closed", "the GoRex window closed")
		answer, _ := h.ask(ctx, BrowserCall{Op: raw}, cs, false, gone)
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
// gone is the answer when a window asked went and none answered.
func (h *browserHub) ask(ctx context.Context, call BrowserCall, cs []*control, merge bool, gone json.RawMessage) (json.RawMessage, *control) {
	if len(cs) == 0 {
		return BrowserError("no_window", "no GoRex window is connected to this session's server"), nil
	}
	w := &browserWait{done: make(chan json.RawMessage, 1), asked: map[*control]bool{}, merge: merge, gone: gone}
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
	case <-ctx.Done():
		h.mu.Lock()
		delete(h.pending, call.Req)
		h.mu.Unlock()
		return BrowserError("failed", "the program's connection closed"), nil
	}
}

// answer takes window c's answer to a call.
func (h *browserHub) answer(c *control, a BrowserAnswer) { h.settle(c, a, false) }

// settle counts window c off a call it was asked: its answer, a skip,
// or, left, the window going.
func (h *browserHub) settle(c *control, a BrowserAnswer, left bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.pending[a.Req]
	if w == nil || !w.asked[c] {
		return
	}
	delete(w.asked, c)
	switch {
	case a.Skip:
		w.left = w.left || left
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
	if w.left && w.gone != nil {
		// A window that might have answered went, as Tern's window that
		// closes: omp does not take its own browser for it.
		w.done <- w.gone
		return
	}
	w.done <- BrowserError("no_window", "no GoRex window shows this session")
}

// dropControl forgets the blocks of a window that went, and counts it
// off the calls it was asked, which fail with their gone answers.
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
		h.settle(c, BrowserAnswer{Req: req, Skip: true}, true)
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
