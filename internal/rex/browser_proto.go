package rex

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// The browser socket: the sessions' programs drive web pages in the
// windows through it, as omp does in Tern. It speaks Tern's JSON script
// protocol, which omp finds by TERN_PANE_SOCKET, the socket, and
// TERN_PANE, the pane of the session that runs it: frames of a u32
// little-endian length then a JSON object, a greeting {"hello":{}}
// answered {"welcome":{"ops":["browser"]}}, then requests
// {"id":N,"browser":{"op":…}} answered {"id":N,"browser":ANSWER}, ANSWER
// being {"ok":…} or {"error":{"kind","message"}}.
//
// The server does none of the browsing: it passes each op to a window
// (a "browser" event, a BrowserCall) and the window's answer back
// (browserAnswer). An op that opens a page goes to the windows that show
// the session the program runs in; one on a page goes to the window that
// has the page, its block. Blocks are the server's numbers, for every
// window's pages to have their own.

// Environment variables a session's program finds the browser socket by.
const (
	BrowserSocketEnv = "TERN_PANE_SOCKET"
	BrowserPaneEnv   = "TERN_PANE"
)

// BrowserCall is an op the server passes to the windows, the Data of a
// "browser" event: Req is the server's number for the answer, SID the
// session of the program that asks, Block the page the op is on, 0 for
// none, and Op the request, as the program sent it. For open, Block is
// the number the server gives the new page.
type BrowserCall struct {
	Req   int64           `json:"req"`
	SID   string          `json:"sid"`
	Block int64           `json:"block,omitempty"`
	Op    json.RawMessage `json:"op"`
}

// BrowserAnswer is a window's answer to a BrowserCall, the Value of a
// browserAnswer request: Skip when the call is not for it (an open for a
// session it does not show), otherwise Answer, the protocol's
// {"ok":…} or {"error":…}.
type BrowserAnswer struct {
	Req    int64           `json:"req"`
	Skip   bool            `json:"skip,omitempty"`
	Answer json.RawMessage `json:"answer,omitempty"`
}

// BrowserError is an answer of the protocol's that failed.
func BrowserError(kind, message string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"kind": kind, "message": message}})
	return b
}

// BrowserOK is an answer of the protocol's that succeeded with v.
func BrowserOK(v any) json.RawMessage {
	if v == nil {
		v = map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"ok": v})
	if err != nil {
		return BrowserError("failed", err.Error())
	}
	return b
}

// PaneOf is the TERN_PANE of session sid: its id, which is hex, in
// decimal, which omp asks for. SessionOfPane undoes it.
func PaneOf(sid string) string {
	n, err := strconv.ParseUint(sid, 16, 64)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

// SessionOfPane is the session whose TERN_PANE pane is.
func SessionOfPane(pane int64) string { return fmt.Sprintf("%012x", pane) }
