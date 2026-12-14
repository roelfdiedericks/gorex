package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"gorex/internal/rex"
)

// The browser ops of Tern's protocol, which the sessions' programs send
// through the server's browser socket (rex.BrowserCall): the window
// finds the pane, then does the op over the page's DevTools protocol off
// the main thread, and answers the server.

// webErr is an op's failure, of one of the protocol's kinds.
type webErr struct{ kind, message string }

func (e *webErr) Error() string { return e.message }

func webFailed(format string, args ...any) error {
	return &webErr{"failed", fmt.Sprintf(format, args...)}
}

// browserCall takes a call of the server's, on the main thread.
func (a *App) browserCall(client *rex.Client, call rex.BrowserCall) {
	reply := func(answer json.RawMessage) {
		go client.BrowserAnswer(rex.BrowserAnswer{Req: call.Req, Answer: answer})
	}
	var op struct {
		Op string `json:"op"`
	}
	json.Unmarshal(call.Op, &op)
	switch {
	case op.Op == "open":
		a.webOpen(client, call)
	case op.Op == "blocks":
		var blocks []map[string]any
		for _, p := range a.allPanes() {
			if p.Kind == paneWeb && !p.closed {
				if b := p.web.rexBlock(a.webShown(p)); b["block"] != int64(0) {
					blocks = append(blocks, b)
				}
			}
		}
		if blocks == nil {
			blocks = []map[string]any{}
		}
		reply(rex.BrowserOK(map[string]any{"blocks": blocks}))
	case op.Op == "clipboard":
		var o struct {
			Text *string `json:"text"`
		}
		json.Unmarshal(call.Op, &o)
		if o.Text != nil {
			a.services.WriteClipboard(*o.Text)
			reply(rex.BrowserOK(nil))
			return
		}
		reply(rex.BrowserOK(map[string]any{"text": a.services.ReadClipboard()}))
	case call.Block != 0:
		p := a.webPaneOf(call.Block)
		if p == nil {
			reply(rex.BrowserError("not_found", fmt.Sprintf("there is no browser block %d", call.Block)))
			return
		}
		if op.Op == "close" {
			a.closePane(p)
			reply(rex.BrowserOK(nil))
			return
		}
		shown := a.webShown(p)
		go func() {
			v, err := p.web.op(op.Op, call.Op, shown)
			var oe *webErr
			switch {
			case errors.As(err, &oe):
				reply(rex.BrowserError(oe.kind, oe.message))
			case err != nil:
				reply(rex.BrowserError("failed", err.Error()))
			default:
				reply(rex.BrowserOK(v))
			}
			if op.Op == "release" || op.Op == "scripts" {
				a.update(func() {})
			}
		}()
	default:
		reply(rex.BrowserError("unsupported", "GoRex does not answer browser op "+op.Op))
	}
}

// webShown tells whether a browser pane showed in the last frame.
func (a *App) webShown(p *Pane) bool { return p.drawn == a.frame && a.tab() == p.Tab }

// webOpen opens a page for a program, docked beside the pane of the
// session it runs in: right of it, or below it for how "below". The
// page takes the focus, as a docked block does in Tern. It is a tab of
// the user's Chrome when omp's browser is My Chrome (chromeOpen). A
// window that does not show the session, or has no browser of its own
// to open it in, lets another answer.
func (a *App) webOpen(client *rex.Client, call rex.BrowserCall) {
	reply := func(answer json.RawMessage) {
		go client.BrowserAnswer(rex.BrowserAnswer{Req: call.Req, Answer: answer})
	}
	var owner *Pane
	for _, p := range a.allPanes() {
		if p.SID == call.SID && !p.closed && p.Kind == paneTerminal {
			if owner == nil || p.Tab == a.tab() && p.Tab.Focus == p {
				owner = p
			}
		}
	}
	if owner == nil || !browserPanes && !a.ompChrome() {
		go client.BrowserAnswer(rex.BrowserAnswer{Req: call.Req, Skip: true})
		return
	}
	var o struct {
		URL string `json:"url"`
		How string `json:"how"`
	}
	json.Unmarshal(call.Op, &o)
	if o.URL == "" {
		o.URL = "about:blank"
	}
	if a.ompChrome() {
		a.chromeOpen(client, call, owner, o.URL, o.How == "below")
		return
	}
	p := a.newWebPane("")
	if p == nil {
		reply(rex.BrowserError("failed", "the browser pane could not be made"))
		return
	}
	w := p.web
	w.mu.Lock()
	w.block, w.owner, w.driven, w.policy = call.Block, call.SID, true, "default"
	w.mu.Unlock()
	a.splitWith(owner, p, o.How == "below")
	go func() {
		select {
		case <-w.ready:
		case <-time.After(webStartTimeout):
			reply(rex.BrowserError("unresponsive", "the browser pane's page did not start"))
			return
		}
		if err := w.page.LoadURL(o.URL); err != nil {
			reply(rex.BrowserError("failed", err.Error()))
			return
		}
		reply(rex.BrowserOK(map[string]any{"block": call.Block, "url": o.URL}))
	}()
}

// op does a block's op, off the main thread.
func (w *webPane) op(name string, raw json.RawMessage, shown bool) (any, error) {
	w.mu.Lock()
	gone := w.gone
	w.mu.Unlock()
	if gone {
		return nil, &webErr{"not_found", "the browser pane closed"}
	}
	select {
	case <-w.ready:
	case <-time.After(webStartTimeout):
		return nil, &webErr{"unresponsive", "the browser pane's page did not start"}
	}
	if w.scripted != nil {
		if v, err, ok := w.scriptedOp(name, raw, shown); ok {
			return v, err
		}
	}
	switch name {
	case "events":
		return w.opEvents(raw), nil
	case "state":
		return w.opState(shown)
	case "eval":
		return w.opEval(raw)
	case "goto":
		var o struct {
			URL string `json:"url"`
		}
		json.Unmarshal(raw, &o)
		w.mu.Lock()
		ok := allowedURL(w.allow, o.URL)
		if !ok {
			w.push("blocked", map[string]any{"url": o.URL})
		}
		w.mu.Unlock()
		if ok {
			if err := w.page.LoadURL(o.URL); err != nil {
				return nil, &webErr{"invalid", err.Error()}
			}
		}
		return nil, nil
	case "nav":
		var o struct {
			Go string `json:"go"`
		}
		json.Unmarshal(raw, &o)
		switch o.Go {
		case "back":
			w.page.GoBack()
		case "forward":
			w.page.GoForward()
		case "reload":
			w.page.Reload()
		case "stop":
			w.page.Stop()
		default:
			return nil, &webErr{"invalid", "nav goes back, forward, reload or stop"}
		}
		return nil, nil
	case "scripts":
		return nil, w.opScripts(raw)
	case "dialogs":
		policy, err := dialogPolicy(raw)
		if err != nil {
			return nil, err
		}
		w.mu.Lock()
		w.policy = policy
		w.mu.Unlock()
		return nil, nil
	case "dialog":
		var o struct {
			Accept bool   `json:"accept"`
			Text   string `json:"text"`
		}
		json.Unmarshal(raw, &o)
		w.mu.Lock()
		held := w.dialog
		w.dialog = false
		w.mu.Unlock()
		if !held {
			return nil, webFailed("no dialog is waiting for an answer")
		}
		return nil, w.devtools("Page.handleJavaScriptDialog", map[string]any{"accept": o.Accept, "promptText": o.Text}, nil)
	case "input":
		return nil, w.opInput(raw)
	case "capture":
		return w.opCapture(raw)
	case "pdf":
		var r struct {
			Data string `json:"data"`
		}
		if err := w.devtools("Page.printToPDF", map[string]any{"printBackground": true}, &r); err != nil {
			return nil, err
		}
		return map[string]any{"data": r.Data, "mime": "application/pdf"}, nil
	case "cookies":
		return w.opCookies()
	case "setCookie":
		return nil, w.opSetCookie(raw)
	case "deleteCookie":
		var o struct {
			Name   string `json:"name"`
			Domain string `json:"domain"`
			Path   string `json:"path"`
		}
		json.Unmarshal(raw, &o)
		if o.Path == "" {
			o.Path = "/"
		}
		return nil, w.devtools("Network.deleteCookies", map[string]any{"name": o.Name, "domain": o.Domain, "path": o.Path}, nil)
	case "edit":
		var o struct {
			Action string `json:"action"`
		}
		json.Unmarshal(raw, &o)
		switch o.Action {
		case "copy", "cut", "paste", "selectAll", "undo", "redo":
		default:
			return nil, &webErr{"invalid", "edit takes copy, cut, paste, selectAll, undo or redo"}
		}
		if err := w.devtools("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "commands": []string{o.Action}}, nil); err != nil {
			return nil, err
		}
		return nil, w.devtools("Input.dispatchKeyEvent", map[string]any{"type": "keyUp"}, nil)
	case "files":
		var o struct {
			Paths []string `json:"paths"`
		}
		json.Unmarshal(raw, &o)
		w.mu.Lock()
		w.files = o.Paths
		w.mu.Unlock()
		return nil, w.devtools("Page.setInterceptFileChooserDialog", map[string]any{"enabled": o.Paths != nil}, nil)
	case "downloads":
		var o struct {
			Dir string `json:"dir"`
		}
		json.Unmarshal(raw, &o)
		if o.Dir != "" {
			if err := os.MkdirAll(o.Dir, 0o755); err != nil {
				return nil, webFailed("%v", err)
			}
		}
		w.mu.Lock()
		w.downloadDir = o.Dir
		w.mu.Unlock()
		if w.chrome != nil {
			return nil, w.chromeDownloads(o.Dir)
		}
		return nil, nil
	case "allow":
		var o struct {
			Hosts []string `json:"hosts"`
		}
		json.Unmarshal(raw, &o)
		w.mu.Lock()
		w.allow = o.Hosts
		w.mu.Unlock()
		if o.Hosts == nil {
			return nil, w.devtools("Fetch.disable", nil, nil)
		}
		return nil, w.devtools("Fetch.enable", map[string]any{"patterns": []map[string]any{{"urlPattern": "*"}}}, nil)
	case "insecure":
		var o struct {
			Value bool `json:"value"`
		}
		json.Unmarshal(raw, &o)
		if w.chrome != nil && o.Value {
			return nil, webFailed("Chrome doesn't let GoRex skip certificate warnings. Open such pages in a GoRex browser pane.")
		}
		w.mu.Lock()
		w.insecure = o.Value
		w.mu.Unlock()
		return nil, nil
	case "agent":
		var o struct {
			Value string `json:"value"`
		}
		json.Unmarshal(raw, &o)
		w.page.SetUserAgent(o.Value)
		return nil, nil
	case "media", "appearance":
		var o struct {
			Value string `json:"value"`
		}
		json.Unmarshal(raw, &o)
		if name == "appearance" && o.Value != "" && o.Value != "dark" && o.Value != "light" {
			return nil, &webErr{"invalid", "appearance is dark, light or null"}
		}
		w.mu.Lock()
		if name == "media" {
			w.media = o.Value
		} else {
			w.scheme = o.Value
		}
		params := map[string]any{"media": w.media, "features": []map[string]string{{"name": "prefers-color-scheme", "value": w.scheme}}}
		w.mu.Unlock()
		return nil, w.devtools("Emulation.setEmulatedMedia", params, nil)
	case "viewport":
		return nil, webFailed("a browser pane lays its page out at the pane's size")
	case "release":
		return nil, w.release()
	}
	return nil, &webErr{"unsupported", "GoRex does not answer browser op " + name}
}

// dialogPolicy is the policy of a dialogs op: "" leaves dialogs to the
// user.
func dialogPolicy(raw json.RawMessage) (string, error) {
	var o struct {
		Policy string `json:"policy"`
		Report *bool  `json:"report"`
	}
	json.Unmarshal(raw, &o)
	switch {
	case o.Policy != "":
	case o.Report != nil && !*o.Report:
	default:
		o.Policy = "default"
	}
	if o.Policy != "" && o.Policy != "default" && o.Policy != "accept" && o.Policy != "dismiss" {
		return "", &webErr{"invalid", "dialogs takes the policy default, accept or dismiss"}
	}
	return o.Policy, nil
}

// opEvents answers events: those after "after", the last one's number,
// and how many after it the page no longer has.
func (w *webPane) opEvents(raw json.RawMessage) map[string]any {
	var o struct {
		After int64 `json:"after"`
	}
	json.Unmarshal(raw, &o)
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []webEvent{}
	dropped := int64(0)
	if len(w.events) > 0 {
		if first := w.events[0]["seq"].(int64); first > o.After+1 {
			dropped = first - o.After - 1
		}
	}
	for _, e := range w.events {
		if e["seq"].(int64) > o.After {
			out = append(out, e)
		}
	}
	return map[string]any{"events": out, "next": w.seq, "dropped": dropped}
}

// layout is what Page.getLayoutMetrics tells, in CSS pixels.
type layout struct {
	Viewport struct {
		PageX        float64 `json:"pageX"`
		PageY        float64 `json:"pageY"`
		ClientWidth  float64 `json:"clientWidth"`
		ClientHeight float64 `json:"clientHeight"`
	} `json:"cssLayoutViewport"`
	Content struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"cssContentSize"`
}

func (w *webPane) opState(shown bool) (any, error) {
	var m layout
	if err := w.devtools("Page.getLayoutMetrics", nil, &m); err != nil {
		return nil, err
	}
	back, forward := w.page.CanGoBack(), w.page.CanGoForward()
	w.mu.Lock()
	defer w.mu.Unlock()
	return map[string]any{"url": w.url, "title": w.title, "shown": shown, "width": m.Viewport.ClientWidth, "height": m.Viewport.ClientHeight,
		"loading": w.loading, "back": back, "forward": forward, "responsive": true}, nil
}

// context is the execution context of world ("page" or "isolated") in
// the frame of path frame, "" for the top one: the isolated world is
// made where the document has none yet.
func (w *webPane) context(frame, world string) (int, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		fid := w.mainFrame
		if frame != "" {
			fid = w.frames[frame]
		}
		ctx := 0
		for id, c := range w.contexts {
			if c.frame == fid && c.world == world {
				ctx = id
				break
			}
		}
		w.mu.Unlock()
		switch {
		case frame != "" && fid == "":
			return 0, &webErr{"not_found", "there is no frame " + frame}
		case ctx != 0:
			return ctx, nil
		case world == "isolated" && fid != "":
			var r struct {
				ID int `json:"executionContextId"`
			}
			if err := w.devtools("Page.createIsolatedWorld", map[string]any{"frameId": fid, "worldName": webWorld}, &r); err == nil && r.ID != 0 {
				w.devtools("Runtime.evaluate", map[string]any{"expression": webShim, "contextId": r.ID}, nil)
				w.mu.Lock()
				w.contexts[r.ID] = webContext{frame: fid, world: "isolated"}
				w.mu.Unlock()
				return r.ID, nil
			}
		}
		if time.Now().After(deadline) {
			return 0, webFailed("the page has no JavaScript world to run in yet")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// opEval calls a function in a world of a frame, awaiting the promise it
// returns: its value, none for undefined; an exception is a js error.
func (w *webPane) opEval(raw json.RawMessage) (any, error) {
	var o struct {
		Function string            `json:"function"`
		Args     []json.RawMessage `json:"args"`
		World    string            `json:"world"`
		Frame    string            `json:"frame"`
	}
	if err := json.Unmarshal(raw, &o); err != nil || o.Function == "" {
		return nil, &webErr{"invalid", "eval needs a function"}
	}
	if o.World == "" {
		o.World = "page"
	}
	if o.World != "page" && o.World != "isolated" {
		return nil, &webErr{"invalid", "eval's world is page or isolated"}
	}
	args := make([]map[string]any, len(o.Args))
	for i, a := range o.Args {
		args[i] = map[string]any{"value": a}
	}
	var r struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	var err error
	for try := 0; try < 2; try++ {
		var ctx int
		if ctx, err = w.context(o.Frame, o.World); err != nil {
			return nil, err
		}
		var stopped bool
		stopped, err = w.devtoolsPast("Runtime.callFunctionOn", map[string]any{
			"functionDeclaration": o.Function, "executionContextId": ctx, "arguments": args,
			"awaitPromise": true, "returnByValue": true, "userGesture": true,
		}, &r)
		if stopped {
			return nil, webFailed("a dialog of the page waits for an answer")
		}
		if err == nil || !strings.Contains(err.Error(), "context") {
			break
		}
		// The document went with its world: forget it, and find the
		// new document's.
		w.mu.Lock()
		delete(w.contexts, ctx)
		w.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	if e := r.Exception; e != nil {
		msg := e.Text
		if e.Exception != nil && e.Exception.Description != "" {
			msg = e.Exception.Description
		}
		return nil, &webErr{"js", msg}
	}
	if r.Result.Type == "undefined" {
		return map[string]any{}, nil
	}
	value := r.Result.Value
	if value == nil {
		value = json.RawMessage("null")
	}
	return map[string]any{"value": value}, nil
}

// opScripts puts the program's scripts in place of those before, for the
// documents the page loads from now on: in the page's world or the
// isolated one, the top frame's or every frame's, at the document's
// start or once its DOM is ready.
func (w *webPane) opScripts(raw json.RawMessage) error {
	var o struct {
		Scripts []struct {
			Source string `json:"source"`
			World  string `json:"world"`
			Frames string `json:"frames"`
			At     string `json:"at"`
		} `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return &webErr{"invalid", "scripts needs a list of scripts"}
	}
	w.mu.Lock()
	old := w.scripts
	w.scripts = nil
	w.mu.Unlock()
	for _, id := range old {
		w.devtools("Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": id}, nil)
	}
	var ids []string
	for _, s := range o.Scripts {
		src := s.Source
		if s.At == "end" {
			src = "(function () { const run = function () {\n" + src + "\n}; if (document.readyState === \"loading\") document.addEventListener(\"DOMContentLoaded\", run, { once: true }); else run(); })();"
		}
		if s.Frames != "all" {
			src = "if (window === window.top) {\n" + src + "\n}"
		}
		params := map[string]any{"source": src}
		if s.World == "isolated" {
			params["worldName"] = webWorld
		}
		var r struct {
			ID string `json:"identifier"`
		}
		if err := w.devtools("Page.addScriptToEvaluateOnNewDocument", params, &r); err != nil {
			return err
		}
		ids = append(ids, r.ID)
	}
	w.mu.Lock()
	w.scripts = ids
	if len(ids) > 0 {
		// A program that gives the page scripts drives it, as one that
		// takes over a user's page does.
		w.driven = true
	}
	w.mu.Unlock()
	return nil
}

// release hands the page back to the user: the program's scripts, rules
// and settings go.
func (w *webPane) release() error {
	w.mu.Lock()
	w.driven, w.owner, w.policy, w.dialog = false, "", "", false
	allow := w.allow != nil
	w.allow, w.files, w.downloadDir, w.insecure, w.media, w.scheme = nil, nil, "", false, "", ""
	w.mu.Unlock()
	if err := w.opScripts(json.RawMessage(`{"scripts":[]}`)); err != nil {
		return err
	}
	if allow {
		w.devtools("Fetch.disable", nil, nil)
	}
	w.devtools("Page.setInterceptFileChooserDialog", map[string]any{"enabled": false}, nil)
	w.devtools("Emulation.setEmulatedMedia", map[string]any{"media": "", "features": []map[string]string{}}, nil)
	w.page.SetUserAgent("")
	if w.chrome != nil {
		w.chromeDownloads("")
	}
	return nil
}

// opInput sends trusted input: mouse, wheel, key and text events, at CSS
// pixels of the viewport.
func (w *webPane) opInput(raw json.RawMessage) error {
	var o struct {
		Events []struct {
			Type   string   `json:"type"`
			Action string   `json:"action"`
			X      float64  `json:"x"`
			Y      float64  `json:"y"`
			Button string   `json:"button"`
			Clicks *int     `json:"clicks"`
			DX     float64  `json:"dx"`
			DY     float64  `json:"dy"`
			Key    string   `json:"key"`
			Code   string   `json:"code"`
			Text   string   `json:"text"`
			Mods   []string `json:"mods"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return &webErr{"invalid", "input needs a list of events"}
	}
	for _, e := range o.Events {
		mods := modifierMask(e.Mods)
		stopped := false
		var err error
		switch e.Type {
		case "mouse":
			button := e.Button
			if button == "" {
				button = "left"
			}
			bit := map[string]int{"left": 1, "right": 2, "middle": 4}[button]
			clicks := 1
			if e.Action == "move" {
				clicks = 0
			}
			if e.Clicks != nil {
				clicks = min(max(*e.Clicks, 0), 16)
			}
			params := map[string]any{"x": e.X, "y": e.Y, "modifiers": mods, "clickCount": clicks}
			w.mu.Lock()
			switch e.Action {
			case "move":
				params["type"], params["button"] = "mouseMoved", "none"
			case "down":
				params["type"], params["button"] = "mousePressed", button
				w.buttons |= bit
			case "up":
				params["type"], params["button"] = "mouseReleased", button
				w.buttons &^= bit
			default:
				w.mu.Unlock()
				return &webErr{"invalid", "a mouse event's action is move, down or up"}
			}
			params["buttons"] = w.buttons
			w.mu.Unlock()
			stopped, err = w.devtoolsPast("Input.dispatchMouseEvent", params, nil)
		case "wheel":
			err = w.devtools("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": e.X, "y": e.Y, "deltaX": e.DX, "deltaY": e.DY, "modifiers": mods}, nil)
		case "key":
			text := e.Text
			typ := "keyUp"
			if e.Action == "down" {
				// A key types what it is, as a keyboard's does, unless
				// Control, Alt or Meta make it a shortcut.
				switch {
				case text != "":
				case e.Key == "Enter":
					text = "\r"
				case utf8.RuneCountInString(e.Key) == 1 && mods&(1|2|4) == 0:
					text = e.Key
				}
				typ = "rawKeyDown"
				if text != "" {
					typ = "keyDown"
				}
			} else if e.Action != "up" {
				return &webErr{"invalid", "a key event's action is down or up"}
			}
			vk := virtualKey(e.Key, e.Code)
			params := map[string]any{"type": typ, "key": e.Key, "code": e.Code, "modifiers": mods, "windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk}
			if typ == "keyDown" {
				params["text"], params["unmodifiedText"] = text, text
			}
			stopped, err = w.devtoolsPast("Input.dispatchKeyEvent", params, nil)
		case "text":
			stopped, err = w.devtoolsPast("Input.insertText", map[string]any{"text": e.Text}, nil)
		default:
			return &webErr{"invalid", "an input event is mouse, wheel, key or text"}
		}
		if err != nil {
			return err
		}
		if stopped {
			// The input opened a dialog, which the program answers next;
			// what follows would wait for it.
			return nil
		}
	}
	return nil
}

// modifierMask is DevTools' bits of the modifiers Tern names.
func modifierMask(mods []string) int {
	m := 0
	for _, s := range mods {
		switch strings.ToLower(s) {
		case "alt", "option":
			m |= 1
		case "ctrl", "control":
			m |= 2
		case "meta", "cmd", "command":
			m |= 4
		case "shift":
			m |= 8
		}
	}
	return m
}

// virtualKey is the Windows virtual key of a key, which Chromium needs to
// act on keys that type nothing (Backspace, arrows, Tab).
func virtualKey(key, code string) int {
	named := map[string]int{
		"Backspace": 8, "Tab": 9, "Enter": 13, "Shift": 16, "Control": 17, "Alt": 18, "Pause": 19, "CapsLock": 20,
		"Escape": 27, " ": 32, "PageUp": 33, "PageDown": 34, "End": 35, "Home": 36,
		"ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Insert": 45, "Delete": 46,
		"Meta": 91, "ContextMenu": 93,
		";": 186, "=": 187, ",": 188, "-": 189, ".": 190, "/": 191, "`": 192, "[": 219, "\\": 220, "]": 221, "'": 222,
	}
	codes := map[string]int{
		"Space": 32, "Semicolon": 186, "Equal": 187, "Comma": 188, "Minus": 189, "Period": 190, "Slash": 191,
		"Backquote": 192, "BracketLeft": 219, "Backslash": 220, "BracketRight": 221, "Quote": 222,
	}
	switch {
	case strings.HasPrefix(code, "Key") && len(code) == 4:
		return int(code[3])
	case strings.HasPrefix(code, "Digit") && len(code) == 6:
		return int(code[5])
	case strings.HasPrefix(code, "Numpad") && len(code) == 7 && code[6] >= '0' && code[6] <= '9':
		return 0x60 + int(code[6]-'0')
	case codes[code] != 0:
		return codes[code]
	case named[key] != 0:
		return named[key]
	case len(key) == 1 && key[0] >= 'a' && key[0] <= 'z':
		return int(key[0] - 'a' + 'A')
	case len(key) == 1 && (key[0] >= 'A' && key[0] <= 'Z' || key[0] >= '0' && key[0] <= '9'):
		return int(key[0])
	case len(key) >= 2 && key[0] == 'F':
		var n int
		if _, err := fmt.Sscanf(key[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
			return 111 + n
		}
	}
	return 0
}

// opCapture takes a picture of the viewport, a rectangle of it, or the
// whole page, at scale image pixels per CSS pixel.
func (w *webPane) opCapture(raw json.RawMessage) (any, error) {
	var o struct {
		Scale   float64 `json:"scale"`
		Format  string  `json:"format"`
		Quality *int    `json:"quality"`
		Rect    *struct {
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"rect"`
		Full bool `json:"full"`
	}
	json.Unmarshal(raw, &o)
	if o.Scale <= 0 {
		o.Scale = 1
	}
	format := "png"
	switch o.Format {
	case "", "png":
	case "jpeg", "jpg":
		format = "jpeg"
	default:
		return nil, &webErr{"invalid", "capture's format is png or jpeg"}
	}
	var m layout
	if err := w.devtools("Page.getLayoutMetrics", nil, &m); err != nil {
		return nil, err
	}
	var dpr struct {
		Result struct {
			Value float64 `json:"value"`
		} `json:"result"`
	}
	w.devtools("Runtime.evaluate", map[string]any{"expression": "window.devicePixelRatio", "returnByValue": true}, &dpr)
	ratio := dpr.Result.Value
	if ratio <= 0 {
		ratio = 1
	}
	v := m.Viewport
	clip := map[string]any{"x": v.PageX, "y": v.PageY, "width": v.ClientWidth, "height": v.ClientHeight, "scale": o.Scale / ratio}
	switch {
	case o.Full:
		clip["x"], clip["y"], clip["width"], clip["height"] = 0, 0, m.Content.Width, m.Content.Height
	case o.Rect != nil:
		clip["x"], clip["y"], clip["width"], clip["height"] = v.PageX+o.Rect.X, v.PageY+o.Rect.Y, o.Rect.Width, o.Rect.Height
	}
	params := map[string]any{"format": format, "clip": clip, "captureBeyondViewport": o.Full}
	if format == "jpeg" {
		q := 80
		if o.Quality != nil {
			q = min(max(*o.Quality, 1), 100)
		}
		params["quality"] = q
	}
	var r struct {
		Data string `json:"data"`
	}
	if err := w.devtools("Page.captureScreenshot", params, &r); err != nil {
		return nil, err
	}
	out := map[string]any{"data": r.Data, "mime": "image/" + format}
	if b, err := base64.StdEncoding.DecodeString(r.Data); err == nil {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
			out["width"], out["height"] = cfg.Width, cfg.Height
		}
	}
	return out, nil
}

// opCookies lists the cookies the page's URL sends.
func (w *webPane) opCookies() (any, error) {
	w.mu.Lock()
	u := w.url
	w.mu.Unlock()
	var r struct {
		Cookies []struct {
			Name     string  `json:"name"`
			Value    string  `json:"value"`
			Domain   string  `json:"domain"`
			Path     string  `json:"path"`
			Expires  float64 `json:"expires"`
			HTTPOnly bool    `json:"httpOnly"`
			Secure   bool    `json:"secure"`
			Session  bool    `json:"session"`
			SameSite string  `json:"sameSite"`
		} `json:"cookies"`
	}
	params := map[string]any{}
	if u != "" {
		params["urls"] = []string{u}
	}
	if err := w.devtools("Network.getCookies", params, &r); err != nil {
		return nil, err
	}
	cookies := []map[string]any{}
	for _, c := range r.Cookies {
		ck := map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path, "httpOnly": c.HTTPOnly, "secure": c.Secure}
		if !c.Session && c.Expires > 0 {
			ck["expires"] = c.Expires
		}
		if c.SameSite != "" {
			ck["sameSite"] = c.SameSite
		}
		cookies = append(cookies, ck)
	}
	return map[string]any{"cookies": cookies}, nil
}

// opSetCookie sets a cookie of a domain.
func (w *webPane) opSetCookie(raw json.RawMessage) error {
	var o struct {
		Cookie struct {
			Name     string   `json:"name"`
			Value    string   `json:"value"`
			Domain   string   `json:"domain"`
			Path     string   `json:"path"`
			Expires  *float64 `json:"expires"`
			HTTPOnly bool     `json:"httpOnly"`
			Secure   bool     `json:"secure"`
			SameSite *string  `json:"sameSite"`
		} `json:"cookie"`
	}
	if err := json.Unmarshal(raw, &o); err != nil || o.Cookie.Name == "" || o.Cookie.Domain == "" {
		return &webErr{"invalid", "setCookie needs a cookie with a name, a value and a domain"}
	}
	c := o.Cookie
	if c.Path == "" {
		c.Path = "/"
	}
	params := map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path, "httpOnly": c.HTTPOnly, "secure": c.Secure}
	if c.Expires != nil {
		params["expires"] = *c.Expires
	}
	if c.SameSite != nil && *c.SameSite != "" {
		params["sameSite"] = *c.SameSite
	}
	var r struct {
		Success bool `json:"success"`
	}
	if err := w.devtools("Network.setCookie", params, &r); err != nil {
		return err
	}
	if !r.Success {
		return webFailed("the page refused the cookie %s", c.Name)
	}
	return nil
}
