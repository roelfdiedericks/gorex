//go:build darwin || linux || windows

package rex

import (
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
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
	h := newTestHub()
	sid := "00000000abcd"
	pane := PaneOf(sid)
	if SessionOfPane(0xabcd) != sid || pane != "43981" {
		t.Fatalf("PaneOf(%q) = %q", sid, pane)
	}
	if got := kindOf(t, h.op(json.RawMessage(`{"op":"open","owner":43981}`))); got != "no_window" {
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
	json.Unmarshal(h.op(json.RawMessage(`{"op":"open","owner":43981}`)), &opened)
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
	json.Unmarshal(h.op(b), &state)
	if state.OK.Op != "state" || state.OK.Block != opened.OK.Block || blockOps.Load() != 0 {
		t.Fatalf("state reached the other window %d times, answered %+v", blockOps.Load(), state.OK)
	}

	// blocks asks every window and joins their lists.
	var blocks struct {
		OK struct {
			Blocks []json.RawMessage `json:"blocks"`
		} `json:"ok"`
	}
	json.Unmarshal(h.op(json.RawMessage(`{"op":"blocks"}`)), &blocks)
	if len(blocks.OK.Blocks) != 1 {
		t.Fatalf("blocks = %d, want the one window's 1", len(blocks.OK.Blocks))
	}

	// An unknown block is not found.
	if got := kindOf(t, h.op(json.RawMessage(`{"op":"state","block":999}`))); got != "not_found" {
		t.Fatalf("state of an unknown block = %s, want not_found", got)
	}

	// The window going takes its blocks with it.
	h.dropControl(shows)
	h.s.events.remove(shows)
	if got := kindOf(t, h.op(b)); got != "not_found" {
		t.Fatalf("state after the window went = %s, want not_found", got)
	}
	h.s.events.remove(other)
	if got := kindOf(t, h.op(json.RawMessage(`{"op":"state"}`))); got != "no_window" {
		t.Fatalf("a window op without windows = %s, want no_window", got)
	}
}

// A window that goes while it is asked counts as a skip, and the op does
// not wait for it.
func TestBrowserWindowGoesWhileAsked(t *testing.T) {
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
	if got := kindOf(t, h.op(json.RawMessage(`{"op":"open","owner":1}`))); got != "no_window" {
		t.Fatalf("open = %s, want no_window", got)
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
	if got := kindOf(t, h.op(json.RawMessage(`{"op":"open","owner":1}`))); got != "no_window" {
		t.Fatalf("open = %s, want no_window", got)
	}
}
