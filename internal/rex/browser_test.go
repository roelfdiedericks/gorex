//go:build darwin || linux || windows

package rex

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testWindow is a window's control connection that answers the calls it
// gets with answer, which returns nil to skip.
func testWindow(h *browserHub, answer func(BrowserCall) json.RawMessage) *control {
	c := &control{windows: true}
	c.reply = func(res Response) {
		if res.Event != "browser" {
			return
		}
		var call BrowserCall
		json.Unmarshal(res.Data, &call)
		go func() {
			a := answer(call)
			h.answer(c, BrowserAnswer{Req: call.Req, Skip: a == nil, Answer: a})
		}()
	}
	h.s.events.add(c)
	return c
}

func newTestHub() *browserHub {
	return newBrowserHub(&Server{events: newEvents(), quit: make(chan struct{})})
}

func kindOf(t *testing.T, answer json.RawMessage) string {
	t.Helper()
	if answerOK(answer) {
		return "ok"
	}
	return errorKind(answer)
}

func TestBrowserRouting(t *testing.T) {
	ctx := context.Background()
	h := newTestHub()
	sid := "00000000abcd"
	pane := PaneOf(sid)
	if SessionOfPane(0xabcd) != sid || pane != "43981" {
		t.Fatalf("PaneOf(%q) = %q", sid, pane)
	}
	if got := kindOf(t, h.op(ctx, json.RawMessage(`{"op":"open","owner":43981}`))); got != "no_window" {
		t.Fatalf("open without a window = %s, want no_window", got)
	}

	// A window that does not show the session skips; the one that does
	// opens the page, and gets the ops on it.
	var blockOps atomic.Int32 // ops on a block that reached the other window
	other := testWindow(h, func(call BrowserCall) json.RawMessage {
		if call.Block != 0 && !strings.Contains(string(call.Op), `"open"`) {
			blockOps.Add(1)
		}
		return nil
	})
	shows := testWindow(h, func(call BrowserCall) json.RawMessage {
		var op browserOp
		json.Unmarshal(call.Op, &op)
		if op.Op == "open" {
			if call.SID != sid || call.Block == 0 {
				t.Errorf("open call = %+v", call)
			}
			return BrowserOK(map[string]any{"block": call.Block, "url": "about:blank"})
		}
		if op.Op == "blocks" {
			return BrowserOK(map[string]any{"blocks": []map[string]any{{"block": 1}}})
		}
		return BrowserOK(map[string]any{"op": op.Op, "block": call.Block})
	})
	var opened struct {
		OK struct {
			Block int64 `json:"block"`
		} `json:"ok"`
	}
	json.Unmarshal(h.op(ctx, json.RawMessage(`{"op":"open","owner":43981}`)), &opened)
	if opened.OK.Block == 0 {
		t.Fatal("open got no block")
	}
	var state struct {
		OK struct {
			Op    string `json:"op"`
			Block int64  `json:"block"`
		} `json:"ok"`
	}
	b, _ := json.Marshal(map[string]any{"op": "state", "block": opened.OK.Block})
	json.Unmarshal(h.op(ctx, b), &state)
	if state.OK.Op != "state" || state.OK.Block != opened.OK.Block || blockOps.Load() != 0 {
		t.Fatalf("state reached the other window %d times, answered %+v", blockOps.Load(), state.OK)
	}

	// blocks asks every window and joins their lists.
	var blocks struct {
		OK struct {
			Blocks []json.RawMessage `json:"blocks"`
		} `json:"ok"`
	}
	json.Unmarshal(h.op(ctx, json.RawMessage(`{"op":"blocks"}`)), &blocks)
	if len(blocks.OK.Blocks) != 1 {
		t.Fatalf("blocks = %d, want the one window's 1", len(blocks.OK.Blocks))
	}

	// An unknown block is not found.
	if got := kindOf(t, h.op(ctx, json.RawMessage(`{"op":"state","block":999}`))); got != "not_found" {
		t.Fatalf("state of an unknown block = %s, want not_found", got)
	}

	// The window going takes its blocks with it.
	h.dropControl(shows)
	h.s.events.remove(shows)
	if got := kindOf(t, h.op(ctx, b)); got != "not_found" {
		t.Fatalf("state after the window went = %s, want not_found", got)
	}
	h.s.events.remove(other)
	if got := kindOf(t, h.op(ctx, json.RawMessage(`{"op":"state"}`))); got != "no_window" {
		t.Fatalf("a window op without windows = %s, want no_window", got)
	}
}

// A window that goes while it is asked ends the op, as Tern answers: an
// open fails, an op on the window's page is window_closed. omp takes its
// own browser for neither.
func TestBrowserWindowGoesWhileAsked(t *testing.T) {
	ctx := context.Background()
	h := newTestHub()
	c := &control{windows: true}
	c.reply = func(res Response) {
		if res.Event == "browser" {
			go func() {
				h.dropControl(c)
				h.s.events.remove(c)
			}()
		}
	}
	h.s.events.add(c)
	if got := kindOf(t, h.op(ctx, json.RawMessage(`{"op":"open","owner":1}`))); got != "failed" {
		t.Fatalf("open = %s, want failed", got)
	}

	// A window that opens the page, and goes as an op on it comes.
	d := &control{windows: true}
	d.reply = func(res Response) {
		var call BrowserCall
		json.Unmarshal(res.Data, &call)
		go func() {
			if strings.Contains(string(call.Op), `"open"`) {
				h.answer(d, BrowserAnswer{Req: call.Req, Answer: BrowserOK(map[string]any{"block": call.Block})})
				return
			}
			h.dropControl(d)
			h.s.events.remove(d)
		}()
	}
	h.s.events.add(d)
	block := openBlock(t, h, ctx)
	b, _ := json.Marshal(map[string]any{"op": "state", "block": block})
	if got := kindOf(t, h.op(ctx, b)); got != "window_closed" {
		t.Fatalf("state as the window went = %s, want window_closed", got)
	}
}

// openBlock opens a page for pane 1 and returns its block.
func openBlock(t *testing.T, h *browserHub, ctx context.Context) int64 {
	t.Helper()
	var opened struct {
		OK struct {
			Block int64 `json:"block"`
		} `json:"ok"`
	}
	answer := h.op(ctx, json.RawMessage(`{"op":"open","owner":1}`))
	if json.Unmarshal(answer, &opened); opened.OK.Block == 0 {
		t.Fatalf("open = %s", answer)
	}
	return opened.OK.Block
}

// testConn is a program's connection to h, and the end of h's serving it.
type testConn struct {
	t    *testing.T
	c    net.Conn
	done chan struct{}
	id   int
}

func dialHub(t *testing.T, h *browserHub) *testConn {
	client, server := net.Pipe()
	tc := &testConn{t: t, c: client, done: make(chan struct{})}
	go func() {
		h.conn(server)
		close(tc.done)
	}()
	return tc
}

// do sends op and returns its answer.
func (tc *testConn) do(op map[string]any) json.RawMessage {
	tc.t.Helper()
	tc.id++
	b, _ := json.Marshal(map[string]any{"id": tc.id, "browser": op})
	if err := writeBrowserFrame(tc.c, b); err != nil {
		tc.t.Fatal(err)
	}
	f, err := readBrowserFrame(tc.c)
	if err != nil {
		tc.t.Fatal(err)
	}
	var m map[string]json.RawMessage
	json.Unmarshal(f, &m)
	return m["browser"]
}

// leave closes the connection and waits for h to be done with it.
func (tc *testConn) leave() {
	tc.t.Helper()
	tc.c.Close()
	select {
	case <-tc.done:
	case <-time.After(5 * time.Second):
		tc.t.Fatal("the hub still serves a connection that closed")
	}
}

// A program that leaves hands the blocks it held back to the user, as
// Tern does: a release of each that no other program holds, and none of
// a block it closed.
func TestBrowserReleaseOnLeave(t *testing.T) {
	h := newTestHub()
	released := make(chan int64, 8)
	testWindow(h, func(call BrowserCall) json.RawMessage {
		var op browserOp
		json.Unmarshal(call.Op, &op)
		switch op.Op {
		case "open":
			return BrowserOK(map[string]any{"block": call.Block})
		case "release":
			released <- call.Block
		}
		return BrowserOK(map[string]any{})
	})
	a, b := dialHub(t, h), dialHub(t, h)
	var opened struct {
		OK struct {
			Block int64 `json:"block"`
		} `json:"ok"`
	}
	json.Unmarshal(a.do(map[string]any{"op": "open", "owner": 1}), &opened)
	kept := opened.OK.Block
	json.Unmarshal(a.do(map[string]any{"op": "open", "owner": 1}), &opened)
	closed := opened.OK.Block
	if kept == 0 || closed == 0 {
		t.Fatal("open got no block")
	}
	if got := kindOf(t, a.do(map[string]any{"op": "close", "block": closed})); got != "ok" {
		t.Fatalf("close = %s", got)
	}
	// Another program drives the first page too.
	if got := kindOf(t, b.do(map[string]any{"op": "state", "block": kept})); got != "ok" {
		t.Fatalf("state = %s", got)
	}

	a.leave()
	if len(released) != 0 {
		t.Fatalf("released block %d while another program held it", <-released)
	}
	b.leave()
	if n := len(released); n != 1 {
		t.Fatalf("released %d blocks, want block %d alone", n, kept)
	}
	if got := <-released; got != kept {
		t.Fatalf("released block %d, want %d", got, kept)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.holds) != 0 {
		t.Fatalf("holds = %v after every program left", h.holds)
	}
}

// A program that leaves ends its ops still waiting for a window, which
// the hub then forgets: an op has no time limit of the hub's own.
func TestBrowserLeaveEndsWaits(t *testing.T) {
	h := newTestHub()
	stop := make(chan struct{})
	defer close(stop)
	asked := make(chan struct{}, 1)
	testWindow(h, func(BrowserCall) json.RawMessage {
		asked <- struct{}{}
		<-stop
		return nil
	})
	tc := dialHub(t, h)
	b, _ := json.Marshal(map[string]any{"id": 1, "browser": map[string]any{"op": "open", "owner": 1}})
	if err := writeBrowserFrame(tc.c, b); err != nil {
		t.Fatal(err)
	}
	<-asked
	tc.leave()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.pending) != 0 {
		t.Fatalf("%d ops still wait after their program left", len(h.pending))
	}
}

// The socket greets, frames answers by id, and refuses kinds it does
// not serve.
func TestBrowserSocket(t *testing.T) {
	h := newTestHub()
	testWindow(h, func(call BrowserCall) json.RawMessage { return BrowserOK(map[string]any{"text": "hi"}) })
	client, server := net.Pipe()
	defer client.Close()
	go h.conn(server)
	send := func(v any) map[string]json.RawMessage {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := writeBrowserFrame(client, b); err != nil {
			t.Fatal(err)
		}
		f, err := readBrowserFrame(client)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(f, &m); err != nil {
			t.Fatalf("answer %q: %v", f, err)
		}
		return m
	}
	if w := send(map[string]any{"hello": map[string]any{}}); string(w["welcome"]) != `{"ops":["browser"]}` {
		t.Fatalf("welcome = %s", w["welcome"])
	}
	if a := send(map[string]any{"id": 7, "browser": map[string]any{"op": "clipboard"}}); string(a["id"]) != "7" || !answerOK(a["browser"]) {
		t.Fatalf("clipboard answer = %v", a)
	}
	if a := send(map[string]any{"id": 8, "fork": map[string]any{"block": 1}}); errorKind(a["fork"]) != "unsupported" {
		t.Fatalf("fork answer = %s", a["fork"])
	}
}

// An open that every window skips, none showing the session, finds no
// window, which has omp use its own browser.
func TestBrowserOpenSkipped(t *testing.T) {
	h := newTestHub()
	testWindow(h, func(BrowserCall) json.RawMessage { return nil })
	testWindow(h, func(BrowserCall) json.RawMessage { return nil })
	if got := kindOf(t, h.op(context.Background(), json.RawMessage(`{"op":"open","owner":1}`))); got != "no_window" {
		t.Fatalf("open = %s, want no_window", got)
	}
}
