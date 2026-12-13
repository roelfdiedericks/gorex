package main

// Tabs of the user's Chrome as browser panes (CHROME.md). When omp's
// browser is My Chrome, a page a program opens is a tab of the Chrome
// profile Settings › Browser names, which the window reaches through
// GoRex's extension and the hub Chrome starts for it (internal/chromehub).
// The ops of web_ops.go drive the tab over its DevTools, as they drive a
// WebView2 page. The pane is a stand-in: a picture of the tab, which only
// the shown tab of a Chrome window gives, and buttons.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/chromehub"
	"gorex/internal/rex"
)

// chromeLink is the window's connection to the hub of a Chrome profile,
// and the tabs it opened there.
type chromeLink struct {
	dir  string
	conn *chromehub.Conn
	mu   sync.Mutex
	tabs map[int]*chromeTab
}

// event passes an event of the hub's to its tab.
func (l *chromeLink) event(e chromehub.Event) {
	l.mu.Lock()
	if e.Event == "active" {
		for _, t := range l.tabs {
			t.setActive(e.WindowID, e.TabID)
		}
		l.mu.Unlock()
		return
	}
	t := l.tabs[e.TabID]
	if e.Event == "removed" {
		delete(l.tabs, e.TabID)
	}
	l.mu.Unlock()
	if t != nil {
		t.event(e)
	}
}

// lost ends the link's tabs: Chrome closed the profile, or quit.
func (l *chromeLink) lost() {
	l.mu.Lock()
	tabs := l.tabs
	l.tabs = map[int]*chromeTab{}
	l.mu.Unlock()
	for _, t := range tabs {
		t.gone("Chrome closed this profile, or quit.")
	}
}

// chromeTab is a tab of Chrome as a browser pane's page (webPage).
type chromeTab struct {
	mu       sync.Mutex
	link     *chromeLink
	id, win  int
	active   bool
	ua       string
	handlers map[string][]*func(json.RawMessage)
	// onTab and onGone are the pane's: the tab's address, title or
	// loading changed; the tab closed, or Chrome's debugger left it.
	onTab  func(e chromehub.Event)
	onGone func(why string)
}

func newChromeTab() *chromeTab {
	return &chromeTab{handlers: map[string][]*func(json.RawMessage){}}
}

// open opens the tab in the host's tab group of link's profile.
func (t *chromeTab) open(link *chromeLink, group string) error {
	raw, err := link.conn.Call("createTab", map[string]any{"url": "about:blank", "group": group}, 30*time.Second)
	if err != nil {
		return err
	}
	var r struct {
		TabID    int `json:"tabId"`
		WindowID int `json:"windowId"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.TabID == 0 {
		return errors.New("Chrome did not say which tab it opened")
	}
	t.mu.Lock()
	t.link, t.id, t.win, t.active = link, r.TabID, r.WindowID, true
	t.mu.Unlock()
	link.mu.Lock()
	link.tabs[r.TabID] = t
	link.mu.Unlock()
	return nil
}

func (t *chromeTab) setActive(win, tab int) {
	t.mu.Lock()
	if t.win == win {
		t.active = t.id == tab
	}
	t.mu.Unlock()
}

// shown tells whether the tab is the one its Chrome window shows: only
// that tab gives pictures.
func (t *chromeTab) shown() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.active
}

func (t *chromeTab) event(e chromehub.Event) {
	t.mu.Lock()
	onTab := t.onTab
	var fns []func(json.RawMessage)
	for _, fn := range t.handlers[e.Event] {
		fns = append(fns, *fn)
	}
	t.mu.Unlock()
	switch e.Event {
	case "tab":
		if onTab != nil {
			onTab(e)
		}
	case "removed":
		t.gone("The tab was closed in Chrome.")
	case "detached":
		why := "Chrome's debugger left this tab (" + e.Reason + ")."
		if e.Reason == "canceled_by_user" {
			why = "Chrome stopped GoRex from driving this tab."
		}
		t.gone(why)
	default:
		for _, fn := range fns {
			fn(e.Params)
		}
	}
}

func (t *chromeTab) gone(why string) {
	t.mu.Lock()
	onGone := t.onGone
	t.link = nil
	t.mu.Unlock()
	if onGone != nil {
		onGone(why)
	}
}

// call makes a request of the hub about the tab, waiting up to timeout.
func (t *chromeTab) call(op string, fields map[string]any, timeout time.Duration) (json.RawMessage, error) {
	t.mu.Lock()
	link, id := t.link, t.id
	t.mu.Unlock()
	if link == nil {
		return nil, errors.New("the Chrome tab is not open")
	}
	if fields == nil {
		fields = map[string]any{}
	}
	fields["tabId"] = id
	return link.conn.Call(op, fields, timeout)
}

// devtoolsWithin calls a DevTools method of the tab, waiting up to
// timeout.
func (t *chromeTab) devtoolsWithin(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	res, err := t.call("send", map[string]any{"method": method, "params": params}, timeout)
	if err != nil && strings.Contains(err.Error(), "Cannot attach to this target") {
		return nil, errors.New("the tab shows a page of Chrome's own, such as a certificate warning, which GoRex can't drive")
	}
	return res, err
}

func (t *chromeTab) DevTools(method string, params any) (json.RawMessage, error) {
	return t.devtoolsWithin(method, params, 2*time.Minute)
}

func (t *chromeTab) OnDevToolsEvent(name string, fn func(params json.RawMessage)) (off func()) {
	p := &fn
	t.mu.Lock()
	t.handlers[name] = append(t.handlers[name], p)
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		t.handlers[name] = slices.DeleteFunc(t.handlers[name], func(q *func(json.RawMessage)) bool { return q == p })
		t.mu.Unlock()
	}
}

func (t *chromeTab) LoadURL(rawURL string) error {
	raw, err := t.DevTools("Page.navigate", map[string]any{"url": rawURL})
	if err != nil {
		return err
	}
	var r struct {
		ErrorText string `json:"errorText"`
	}
	json.Unmarshal(raw, &r)
	if r.ErrorText != "" && r.ErrorText != "net::ERR_ABORTED" {
		return errors.New(r.ErrorText)
	}
	return nil
}

// The page's own buttons run on the main thread: they ask and go on.
func (t *chromeTab) Reload()    { go t.DevTools("Page.reload", nil) }
func (t *chromeTab) Stop()      { go t.DevTools("Page.stopLoading", nil) }
func (t *chromeTab) GoBack()    { go t.goHistory(-1) }
func (t *chromeTab) GoForward() { go t.goHistory(1) }

// history is the tab's history and where in it the tab is.
func (t *chromeTab) history() (current int, ids []int) {
	var r struct {
		Current int `json:"currentIndex"`
		Entries []struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	raw, err := t.DevTools("Page.getNavigationHistory", nil)
	if err != nil || json.Unmarshal(raw, &r) != nil {
		return 0, nil
	}
	for _, e := range r.Entries {
		ids = append(ids, e.ID)
	}
	return r.Current, ids
}

func (t *chromeTab) goHistory(step int) {
	cur, ids := t.history()
	if i := cur + step; i >= 0 && i < len(ids) {
		t.DevTools("Page.navigateToHistoryEntry", map[string]any{"entryId": ids[i]})
	}
}

func (t *chromeTab) CanGoBack() bool {
	cur, ids := t.history()
	return len(ids) > 0 && cur > 0
}

func (t *chromeTab) CanGoForward() bool {
	cur, ids := t.history()
	return cur < len(ids)-1
}

// SetUserAgent sets the tab's user agent, Chrome's own for "".
func (t *chromeTab) SetUserAgent(ua string) {
	if ua == "" {
		t.mu.Lock()
		ua = t.ua
		t.mu.Unlock()
	}
	if ua != "" {
		t.DevTools("Emulation.setUserAgentOverride", map[string]any{"userAgent": ua})
	}
}

// chromePane is a browser pane's stand-in for its Chrome tab.
type chromePane struct {
	tab     *chromeTab
	profile string // the Chrome profile's name
	group   string // the host's tab group
	// status says what the pane waits for, or why the tab went (gone);
	// pic is the last picture of the tab, taken at picAt. Main thread.
	status string
	gone   bool
	pic    *ui.Bitmap
	picAt  time.Time
	// drawn is when the pane was last drawn, picked when it was last
	// asked to bring its tab to the front of its window, and fps how many
	// pictures a second the live view takes (Settings › Browser).
	drawn  atomic.Int64
	picked time.Time
	fps    atomic.Int32
	wake   chan struct{}
	stop   chan struct{}
	once   sync.Once
	// input are the user's mouse and keys for the tab, sent in order;
	// view the tab's viewport in CSS pixels, which the picture shows.
	input   chan map[string]any
	viewMu  sync.Mutex
	viewW   float64
	viewH   float64
	buttons int
	// live is the live view's picture, for its size in input callbacks.
	live ui.Handle
}

// wakeUp asks for a new picture soon.
func (cp *chromePane) wakeUp() {
	select {
	case cp.wake <- struct{}{}:
	default:
	}
}

// close stops the pictures and closes the tab.
func (cp *chromePane) close() {
	cp.once.Do(func() {
		close(cp.stop)
		go cp.tab.call("closeTab", nil, 10*time.Second)
	})
}

// chromeErr is why the window can't open a page in Chrome: kind is a
// state of chromehub.Check, name the profile's name, dir its folder.
type chromeErr struct {
	kind, name, dir, msg string
}

func (e *chromeErr) Error() string { return e.msg }

// chromeLinkFor is the window's link to the hub of the Chrome profile
// named name, which it connects to if it has none yet. GoRex never picks
// another profile: when there is no such profile, or no hub runs for it,
// it tells why.
func (a *App) chromeLinkFor(name string) (*chromeLink, error) {
	if name == "" {
		return nil, &chromeErr{kind: chromehub.StateUnset, msg: "Pick the Chrome profile omp's pages open in, in Settings › Browser."}
	}
	ps, err := chromehub.Profiles()
	if err != nil {
		return nil, &chromeErr{kind: chromehub.StateMissing, name: name, msg: "GoRex can't read Chrome's profiles on this PC: " + err.Error()}
	}
	dir, err := chromehub.ProfileNamed(ps, name)
	switch {
	case errors.Is(err, chromehub.ErrTwoProfiles):
		return nil, &chromeErr{kind: chromehub.StateTwo, name: name, msg: fmt.Sprintf("This PC has two Chrome profiles named %q. Rename one of them in Chrome.", name)}
	case err != nil:
		return nil, &chromeErr{kind: chromehub.StateMissing, name: name, msg: fmt.Sprintf("The Chrome profile %q doesn't exist on this PC.", name)}
	}
	a.chromeMu.Lock()
	defer a.chromeMu.Unlock()
	if l := a.chromeLinks[dir]; l != nil {
		select {
		case <-l.conn.Done():
		default:
			return l, nil
		}
	}
	l := &chromeLink{dir: dir, tabs: map[int]*chromeTab{}}
	conn, err := chromehub.Dial(dir, l.event)
	if errors.Is(err, chromehub.ErrNotRunning) {
		return nil, chromeNotReady(name, dir)
	}
	if err != nil {
		return nil, err
	}
	l.conn = conn
	if a.chromeLinks == nil {
		a.chromeLinks = map[string]*chromeLink{}
	}
	a.chromeLinks[dir] = l
	go func() {
		<-conn.Done()
		l.lost()
	}()
	return l, nil
}

// chromeNotReady tells why no hub serves the profile named name.
func chromeNotReady(name, dir string) error {
	exe, _ := os.Executable()
	s := chromehub.Check(name, exe)
	e := &chromeErr{kind: s.State, name: name, dir: dir}
	switch s.State {
	case chromehub.StateNotSetUp:
		e.msg = fmt.Sprintf("GoRex isn't set up in the Chrome profile %q yet. Set it up in Settings › Browser.", name)
	case chromehub.StateOther:
		e.msg = fmt.Sprintf("Chrome starts the GoRex in %s. Choose Use this GoRex in Settings › Browser.", s.Registered)
	case chromehub.StateNotLoaded:
		e.msg = fmt.Sprintf("GoRex's extension isn't loaded in the Chrome profile %q. Settings › Browser says how to load it.", name)
	case chromehub.StateOff:
		e.msg = fmt.Sprintf("GoRex's extension is switched off in the Chrome profile %q. Turn it on in chrome://extensions.", name)
	default:
		e.kind = chromehub.StateNotOpen
		e.msg = fmt.Sprintf("The Chrome profile %q isn't open. Open it, then try again.", name)
	}
	return e
}

// chromeOpen opens a page for a program as a tab of Chrome, with a
// stand-in pane beside the session's pane, as webOpen opens a browser
// pane. On the main thread.
func (a *App) chromeOpen(client *rex.Client, call rex.BrowserCall, owner *Pane, rawURL string, below bool) {
	reply := func(answer json.RawMessage) {
		go client.BrowserAnswer(rex.BrowserAnswer{Req: call.Req, Answer: answer})
	}
	name, group := a.eff.Browser.ChromeProfile, a.hostName()
	tab := newChromeTab()
	cp := &chromePane{tab: tab, profile: name, group: group, status: "Opening the page in Chrome…",
		wake: make(chan struct{}, 1), stop: make(chan struct{}), input: make(chan map[string]any, 256)}
	cp.fps.Store(int32(a.eff.Browser.LivePictures))
	w := &webPane{page: tab, chrome: cp, ready: make(chan struct{}), address: shownAddress(rawURL), url: rawURL,
		contexts: map[int]webContext{}, frames: map[string]string{}, frameURL: map[string]string{},
		block: call.Block, owner: call.SID, driven: true, policy: "default"}
	p := &Pane{ID: a.id(), Kind: paneWeb, web: w}
	a.splitWith(owner, p, below)
	go func() {
		link, err := a.chromeLinkFor(name)
		if err == nil {
			err = tab.open(link, group)
		}
		if err != nil {
			close(w.ready)
			reply(rex.BrowserError("failed", err.Error()))
			a.update(func() {
				if !p.closed {
					a.closePane(p)
				}
				a.chromeTrouble(err)
			})
			return
		}
		a.watchChrome(p)
		a.setUpWeb(w)
		var ua struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		if w.devtools("Runtime.evaluate", map[string]any{"expression": "navigator.userAgent", "returnByValue": true}, &ua) == nil {
			tab.mu.Lock()
			tab.ua = ua.Result.Value
			tab.mu.Unlock()
		}
		w.mu.Lock()
		gone := w.gone
		w.mu.Unlock()
		if gone {
			// The pane closed while the tab opened.
			tab.call("closeTab", nil, 10*time.Second)
			reply(rex.BrowserError("not_found", "the browser pane closed"))
			return
		}
		a.update(func() { cp.status = "" })
		if err := tab.LoadURL(rawURL); err != nil {
			reply(rex.BrowserError("failed", err.Error()))
			return
		}
		reply(rex.BrowserOK(map[string]any{"block": call.Block, "url": rawURL}))
		a.chromePictures(p)
	}()
}

// watchChrome follows the tab's navigations, loads, title and downloads,
// and its end, as watchWeb follows a WebView2 page's.
func (a *App) watchChrome(p *Pane) {
	w, cp := p.web, p.web.chrome
	tab := cp.tab
	downloads := map[string]int{}
	w.offs = append(w.offs,
		tab.OnDevToolsEvent("Page.frameNavigated", func(raw json.RawMessage) {
			var e struct {
				Frame struct {
					ParentID    string `json:"parentId"`
					URL         string `json:"url"`
					Fragment    string `json:"urlFragment"`
					Unreachable string `json:"unreachableUrl"`
				} `json:"frame"`
			}
			if json.Unmarshal(raw, &e) != nil || e.Frame.ParentID != "" {
				return
			}
			u := e.Frame.URL + e.Frame.Fragment
			if e.Frame.Unreachable != "" {
				u = e.Frame.Unreachable
			}
			w.mu.Lock()
			w.url, w.loading, w.dialog = u, true, false
			clear(w.frames)
			w.push("committed", map[string]any{"url": u})
			if e.Frame.Unreachable != "" {
				w.loading = false
				w.push("failed", map[string]any{"url": u, "message": "the page did not load"})
			}
			w.mu.Unlock()
			a.update(func() {
				if !w.typing {
					w.address = shownAddress(u)
				}
			})
			cp.wakeUp()
		}),
		tab.OnDevToolsEvent("Page.loadEventFired", func(json.RawMessage) {
			w.mu.Lock()
			w.loading = false
			w.push("loaded", map[string]any{"url": w.url})
			w.mu.Unlock()
			cp.wakeUp()
			a.update(func() {})
		}),
		tab.OnDevToolsEvent("Page.downloadWillBegin", func(raw json.RawMessage) {
			var e struct {
				GUID string `json:"guid"`
				URL  string `json:"url"`
				Name string `json:"suggestedFilename"`
			}
			if json.Unmarshal(raw, &e) != nil {
				return
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.downloadDir == "" {
				return
			}
			w.downloads++
			downloads[e.GUID] = w.downloads
			w.push("download", map[string]any{"id": w.downloads, "url": e.URL, "path": filepath.Join(w.downloadDir, filepath.Base(e.Name)), "state": "started"})
		}),
		tab.OnDevToolsEvent("Page.downloadProgress", func(raw json.RawMessage) {
			var e struct {
				GUID  string `json:"guid"`
				State string `json:"state"`
			}
			if json.Unmarshal(raw, &e) != nil || e.State == "inProgress" {
				return
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			id, ok := downloads[e.GUID]
			if !ok {
				return
			}
			delete(downloads, e.GUID)
			fields := map[string]any{"id": id, "state": "finished"}
			if e.State != "completed" {
				fields["state"], fields["error"] = "failed", "the download was "+e.State
			}
			w.push("download", fields)
		}),
	)
	tab.mu.Lock()
	tab.onTab = func(e chromehub.Event) {
		if e.Title == "" {
			return
		}
		w.mu.Lock()
		changed := e.Title != w.title
		if changed {
			w.title = e.Title
			w.push("title", map[string]any{"title": e.Title})
		}
		w.mu.Unlock()
		if changed {
			a.update(func() { a.changed() })
		}
	}
	tab.onGone = func(why string) {
		a.update(func() {
			cp.status, cp.gone = why, true
			if why == "The tab was closed in Chrome." && !p.closed {
				a.closePane(p)
			}
		})
	}
	tab.mu.Unlock()
}

// chromeDownloads has the tab's downloads go to dir, Chrome's choice for
// "".
func (w *webPane) chromeDownloads(dir string) error {
	params := map[string]any{"behavior": "default"}
	if dir != "" {
		params = map[string]any{"behavior": "allow", "downloadPath": dir}
	}
	if err := w.devtools("Page.setDownloadBehavior", params, nil); err != nil {
		return webFailed("Chrome refused to save downloads in %s: %v", dir, err)
	}
	return nil
}

// chromePictures is the live view: it takes pictures of the tab while its
// pane shows, fps a second, but only while the tab is the one its Chrome
// window shows, as Chrome gives no pictures of others. It also sends the
// user's input to the tab, in order.
func (a *App) chromePictures(p *Pane) {
	cp := p.web.chrome
	go cp.sendInput()
	var measured time.Time
	for {
		fps := min(max(int(cp.fps.Load()), 1), 24)
		start := time.Now()
		if time.Since(time.Unix(0, cp.drawn.Load())) < 1500*time.Millisecond && cp.tab.shown() {
			if time.Since(measured) > time.Second {
				measured = time.Now()
				cp.measure()
			}
			if bm := cp.picture(); bm != nil {
				a.update(func() { cp.pic, cp.picAt = bm, time.Now() })
			}
		} else {
			fps = 2
		}
		select {
		case <-cp.stop:
			return
		case <-cp.wake:
		case <-time.After(time.Second/time.Duration(fps) - time.Since(start)):
		}
	}
}

// picture is a picture of the tab's viewport, nil when Chrome gives none.
func (cp *chromePane) picture() *ui.Bitmap {
	raw, err := cp.tab.devtoolsWithin("Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 70, "optimizeForSpeed": true}, 10*time.Second)
	if err != nil {
		return nil
	}
	var r struct {
		Data string `json:"data"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return nil
	}
	bm, err := ui.DecodeBitmapScaled(b, 1600)
	if err != nil {
		return nil
	}
	return bm
}

// measure finds the size of the tab's viewport in CSS pixels, which the
// pane's mouse positions are scaled to.
func (cp *chromePane) measure() {
	raw, err := cp.tab.devtoolsWithin("Page.getLayoutMetrics", nil, 10*time.Second)
	if err != nil {
		return
	}
	var m layout
	if json.Unmarshal(raw, &m) != nil || m.Viewport.ClientWidth <= 0 {
		return
	}
	cp.viewMu.Lock()
	cp.viewW, cp.viewH = m.Viewport.ClientWidth, m.Viewport.ClientHeight
	cp.viewMu.Unlock()
}

// sendInput sends the user's input to the tab, in the order it came,
// until the pane closes.
func (cp *chromePane) sendInput() {
	for {
		select {
		case <-cp.stop:
			return
		case ev := <-cp.input:
			method := ev["method"].(string)
			delete(ev, "method")
			cp.tab.devtoolsWithin(method, ev, 10*time.Second)
			if ev["type"] != "mouseMoved" {
				cp.wakeUp()
			}
		}
	}
}

// queue queues a DevTools input call for the tab; input beyond what the
// queue holds is dropped rather than held up.
func (cp *chromePane) queue(method string, params map[string]any) {
	params["method"] = method
	select {
	case cp.input <- params:
	default:
	}
}

// chromeInput passes the user's input on the live view, w by h DIPs, to
// the tab: the mouse at the same place of its viewport, the wheel, keys,
// text and edit commands. On the main thread.
func (cp *chromePane) chromeInput(ev ui.InputEvent, w, h float32) bool {
	if cp.gone || w <= 0 || h <= 0 {
		return false
	}
	cp.viewMu.Lock()
	vw, vh := cp.viewW, cp.viewH
	cp.viewMu.Unlock()
	if vw <= 0 {
		return false
	}
	x, y := float64(ev.X)/float64(w)*vw, float64(ev.Y)/float64(h)*vh
	mods := 0
	if ev.Mods&ui.Alt != 0 {
		mods |= 1
	}
	if ev.Mods&ui.Ctrl != 0 {
		mods |= 2
	}
	if ev.Mods&ui.Super != 0 {
		mods |= 4
	}
	if ev.Mods&ui.Shift != 0 {
		mods |= 8
	}
	button := map[int]string{0: "left", 1: "right", 2: "middle"}[ev.Button]
	bit := map[int]int{0: 1, 1: 2, 2: 4}[ev.Button]
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputPointerUp:
		typ := "mousePressed"
		if ev.Kind == ui.InputPointerDown {
			cp.buttons |= bit
		} else {
			typ = "mouseReleased"
			cp.buttons &^= bit
			if ev.Canceled {
				return true
			}
		}
		cp.queue("Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": button,
			"buttons": cp.buttons, "clickCount": max(ev.Clicks, 1), "modifiers": mods})
		return true
	case ui.InputPointerMove:
		cp.queue("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y, "button": "none",
			"buttons": cp.buttons, "modifiers": mods})
		return true
	case ui.InputScroll:
		cp.queue("Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y,
			"deltaX": float64(ev.DX) / float64(w) * vw, "deltaY": float64(ev.DY) / float64(h) * vh, "modifiers": mods})
		return true
	case ui.InputText:
		cp.queue("Input.insertText", map[string]any{"text": ev.Text})
		return true
	case ui.InputCommand:
		switch ev.Text {
		case "copy", "cut", "paste", "selectAll", "undo", "redo":
			cp.queue("Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "commands": []string{ev.Text}})
			cp.queue("Input.dispatchKeyEvent", map[string]any{"type": "keyUp"})
			return true
		}
		return false
	case ui.InputKeyDown, ui.InputKeyUp:
		key, code, typing := domKey(ev.Key)
		if key == "" || typing && mods&(1|2|4) == 0 {
			// What a key types comes as InputText.
			return false
		}
		vk := virtualKey(key, code)
		params := map[string]any{"type": "keyUp", "key": key, "code": code, "modifiers": mods,
			"windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk}
		if ev.Kind == ui.InputKeyDown {
			params["type"], params["autoRepeat"] = "rawKeyDown", ev.Repeat
			if key == "Enter" && mods&(1|2|4) == 0 {
				params["type"], params["text"], params["unmodifiedText"] = "keyDown", "\r", "\r"
			}
			if mods&(2|4) != 0 {
				// The edit shortcuts do what they do in Chrome.
				if cmd := map[string]string{"a": "selectAll", "c": "copy", "v": "paste", "x": "cut", "z": "undo", "y": "redo"}[key]; cmd != "" {
					params["commands"] = []string{cmd}
				}
			}
		}
		cp.queue("Input.dispatchKeyEvent", params)
		return true
	}
	return false
}

// domKey is the DOM's name of a key and of its place, and whether it
// types text: "" for a key GoRex does not pass on.
func domKey(k ui.Key) (key, code string, typing bool) {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		c := string(rune('a' + int(k-ui.KeyA)))
		return c, "Key" + strings.ToUpper(c), true
	case k >= ui.Key0 && k <= ui.Key0+9:
		c := string(rune('0' + int(k-ui.Key0)))
		return c, "Digit" + c, true
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		f := fmt.Sprintf("F%d", int(k-ui.KeyF1)+1)
		return f, f, false
	}
	switch k {
	case ui.KeySpace:
		return " ", "Space", true
	case ui.KeyEnter:
		return "Enter", "Enter", false
	case ui.KeyEscape:
		return "Escape", "Escape", false
	case ui.KeyBackspace:
		return "Backspace", "Backspace", false
	case ui.KeyTab:
		return "Tab", "Tab", false
	case ui.KeyDelete:
		return "Delete", "Delete", false
	case ui.KeyInsert:
		return "Insert", "Insert", false
	case ui.KeyHome:
		return "Home", "Home", false
	case ui.KeyEnd:
		return "End", "End", false
	case ui.KeyPageUp:
		return "PageUp", "PageUp", false
	case ui.KeyPageDown:
		return "PageDown", "PageDown", false
	case ui.KeyLeft:
		return "ArrowLeft", "ArrowLeft", false
	case ui.KeyRight:
		return "ArrowRight", "ArrowRight", false
	case ui.KeyUp:
		return "ArrowUp", "ArrowUp", false
	case ui.KeyDown:
		return "ArrowDown", "ArrowDown", false
	}
	return "", "", false
}

// chromeBody draws a Chrome tab's stand-in: the last picture of the tab,
// what it waits for or why the tab went, and the buttons.
func (a *App) chromeBody(c *ui.Context, t *Tab, p *Pane) {
	k := a.k
	w, cp := p.web, p.web.chrome
	cp.drawn.Store(time.Now().UnixNano())
	cp.fps.Store(int32(a.eff.Browser.LivePictures))
	p.drawn = a.frame
	focused := t.Focus == p && a.tab() == t
	if focused && !cp.gone && !cp.tab.shown() && time.Since(cp.picked) > 2*time.Second {
		// The pane in use brings its tab to the front of its Chrome
		// window, so that its picture is current.
		cp.picked = time.Now()
		go func() {
			if _, err := cp.tab.call("select", nil, 10*time.Second); err == nil {
				cp.wakeUp()
			}
		}()
	}
	body := ui.Column(c.Key("chrome")).Grow(1).FillWidth().MinHeight(0).Gap(8)
	if body.PressedInside() && t.Focus != p {
		t.setFocus(p)
	}
	body.Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
			if cp.pic != nil && !cp.gone {
				// The live view: the mouse and keys on it go to the tab.
				bw, bh := cp.pic.Size()
				img := ui.Image(c.Key("live"), cp.pic).MaxWidthPercent(100).MaxHeightPercent(100).AspectRatio(float32(bw) / float32(max(bh, 1))).
					Radius(6).Focusable().FocusRing(false).Cursor(ui.CursorDefault).Bind(&cp.live).
					HandleInput(func(ev ui.InputEvent) bool {
						if ev.Kind == ui.InputPointerDown && t.Focus != p {
							t.setFocus(p)
						}
						b := cp.live.Bounds(c)
						return cp.chromeInput(ev, b.W, b.H)
					})
				if a.focusReq == p && a.tab() == t {
					img.Focus()
					a.focusReq = nil
				}
				return
			}
			if a.focusReq == p && a.tab() == t {
				a.focusReq = nil
			}
			msg := cp.status
			if msg == "" {
				msg = "The picture of the tab shows here while the tab is the one its Chrome window shows."
			}
			ui.Text(c, msg).FontSize(13).TextColor(k.textMuted).MaxWidth(420)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 4, 0, 4).Children(func() {
			caption := fmt.Sprintf("Live view of Chrome profile %q, tab group %q", cp.profile, cp.group)
			if cp.pic != nil && !cp.gone && !cp.tab.shown() {
				caption = "Picture from " + cp.picAt.Format("15:04:05") + ". Select this pane to bring the tab to the front of its Chrome window."
			}
			ui.Text(c, caption).FontSize(11.5).TextColor(k.textFaint).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			if !cp.gone && textButton(c, k, "Show in Chrome").Tooltip("Bring the tab's Chrome window to the front").Clicked() {
				go cp.tab.call("show", nil, 10*time.Second)
			}
			if browserPanes && textButton(c, k, "Open in a GoRex pane").Tooltip("Open this address in a GoRex browser pane, without your Chrome logins").Clicked() {
				w.mu.Lock()
				u := w.url
				w.mu.Unlock()
				a.later(c, func() { a.openWebBeside(p, u) })
			}
			if textButton(c, k, "Close tab").Clicked() {
				a.later(c, func() { a.closePane(p) })
			}
		})
	})
}

// chromeTrouble tells the user why a page could not open in Chrome, and
// offers what helps: once a window for a missing profile, which it offers
// to create. On the main thread.
func (a *App) chromeTrouble(err error) {
	var ce *chromeErr
	if !errors.As(err, &ce) {
		a.toast(ui.Toast{Title: "Can't open the page in Chrome", Description: err.Error(), Type: "error"})
		return
	}
	if a.chromeAsked == nil {
		a.chromeAsked = map[string]bool{}
	}
	key := ce.kind + "\x00" + ce.name
	switch ce.kind {
	case chromehub.StateMissing:
		if a.chromeAsked[key] {
			return
		}
		a.chromeAsked[key] = true
		switch a.ask("Chrome profile not found", ce.msg+"\n\nGoRex opens omp's pages only in the profile chosen in Settings › Browser.",
			"Create it…", "Pick another profile…", "Not now") {
		case 0:
			a.newChromeProfile(ce.name, "")
		case 1:
			a.openBrowserSettings()
		}
	case chromehub.StateTwo:
		if !a.chromeAsked[key] {
			a.chromeAsked[key] = true
			a.ask("Two Chrome profiles", ce.msg, "OK")
		}
	case chromehub.StateNotOpen:
		dir := ce.dir
		a.toast(ui.Toast{Title: "Can't open the page in Chrome", Description: ce.msg, Type: "error", Timeout: 10 * time.Second,
			Action: "Open it", OnAction: func() { chromehub.Launch(dir) }})
	default:
		a.toast(ui.Toast{Title: "Can't open the page in Chrome", Description: ce.msg, Type: "error", Timeout: 10 * time.Second,
			Action: "Settings", OnAction: a.openBrowserSettings})
	}
}

// openBrowserSettings opens Settings › Browser for this window.
func (a *App) openBrowserSettings() {
	a.settings.page = scopeHost + "/Browser"
	a.openSettings()
}

// newChromeProfile starts Chrome with a new profile, in a folder GoRex
// names, which Chrome creates. With want, the user is to give the profile
// that name; otherwise the setting of scope takes the name Chrome gives
// it. Once the profile is there, GoRex sets itself up in it.
func (a *App) newChromeProfile(want, scope string) {
	dir := "GoRex"
	for i := 2; chromehub.ProfileExists(dir); i++ {
		dir = fmt.Sprintf("GoRex %d", i)
	}
	if err := chromehub.Launch(dir); err != nil {
		a.toast(ui.Toast{Title: "Can't start Chrome", Description: err.Error(), Type: "error"})
		return
	}
	if want != "" {
		a.toast(ui.Toast{Title: "Name the new Chrome profile", Type: "info", Timeout: time.Minute,
			Description: fmt.Sprintf("In the new Chrome window, name the profile %q: click the profile icon, then Edit.", want)})
	}
	exe, _ := os.Executable()
	go func() {
		deadline := time.Now().Add(10 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			ps, err := chromehub.Profiles()
			if err != nil {
				continue
			}
			name := ""
			for _, pr := range ps {
				if pr.Dir == dir {
					name = pr.Name
				}
			}
			if name == "" || want != "" && name != want {
				continue
			}
			err = chromehub.SetUp(dir, exe)
			a.update(func() {
				a.chromeAt = time.Time{}
				if err != nil {
					a.toast(ui.Toast{Title: "Can't set up GoRex in Chrome", Description: err.Error(), Type: "error"})
					return
				}
				if want == "" {
					layer := &a.defaults
					if scope == scopeHost {
						layer = &a.host
					}
					layer.Browser.ChromeProfile = name
					a.settingsChanged(scope == scopeHost)
				}
				a.toast(ui.Toast{Title: fmt.Sprintf("Chrome made the profile %q", name), Type: "info", Timeout: 20 * time.Second,
					Description: "Load GoRex's extension in it to finish: Settings › Browser says how."})
				a.openBrowserSettings()
			})
			return
		}
	}()
}

// chromeProfileControl picks the Chrome profile omp's pages open in, and
// tells how far GoRex is set up in it, with the next step's buttons.
func (a *App) chromeProfileControl(c *ui.Context, k *colors, scope string, target *reflect.Value, eff reflect.Value, changed func()) {
	name := eff.String()
	if (time.Since(a.chromeAt) > 2*time.Second || a.chromeSetup.Name != name) && !a.chromeLooking {
		a.chromeLooking = true
		exe, _ := os.Executable()
		go func() {
			s := chromehub.Check(name, exe)
			ps, _ := chromehub.Profiles()
			var names []string
			for _, p := range ps {
				if !slices.Contains(names, p.Name) {
					names = append(names, p.Name)
				}
			}
			a.update(func() { a.chromeSetup, a.chromeNames, a.chromeAt, a.chromeLooking = s, names, time.Now(), false })
		}()
	}
	recheck := func(err error, what string) {
		a.update(func() {
			a.chromeAt = time.Time{}
			if err != nil {
				a.toast(ui.Toast{Title: "Can't " + what, Description: err.Error(), Type: "error"})
			}
		})
	}
	exe, _ := os.Executable()
	s := a.chromeSetup
	ui.Column(c).Gap(6).AlignItems(ui.End).MaxWidth(300).Children(func() {
		const none = "None"
		options := append([]string{none}, a.chromeNames...)
		if name != "" && !slices.Contains(options, name) {
			options = append(options, name)
		}
		choice := name
		if choice == "" {
			choice = none
		}
		if ui.Select(c, &choice, options).MinWidth(180).Changed() {
			if choice == none {
				choice = ""
			}
			target.SetString(choice)
			changed()
			a.chromeAt = time.Time{}
		}
		if textButton(c, k, "New Chrome profile for GoRex…").Tooltip("Start Chrome with a new profile, and set GoRex up in it").Clicked() {
			a.newChromeProfile("", scope)
		}
		if s.Name != name {
			return
		}
		say := func(text string) { ui.Text(c, text).FontSize(11).TextColor(k.textFaint).MaxWidth(300) }
		buttons := func(fn func()) { ui.Row(c).Gap(6).AlignItems(ui.Center).Children(fn) }
		copyText := func(label, text string) {
			if textButton(c, k, label).Clicked() {
				a.services.WriteClipboard(text)
				a.toast(ui.Toast{Title: "Copied", Description: text, Type: "info"})
			}
		}
		switch s.State {
		case chromehub.StateUnset:
			say("Pick the Chrome profile omp's pages open in.")
		case chromehub.StateMissing:
			say(fmt.Sprintf("This PC has no Chrome profile named %q. GoRex doesn't use another profile instead.", name))
			buttons(func() {
				if textButton(c, k, "Create it…").Clicked() {
					a.newChromeProfile(name, scope)
				}
			})
		case chromehub.StateTwo:
			say(fmt.Sprintf("This PC has two Chrome profiles named %q. Rename one of them in Chrome.", name))
		case chromehub.StateNotSetUp:
			say("GoRex isn't set up in this Chrome profile yet.")
			buttons(func() {
				if textButton(c, k, "Set up Chrome…").Clicked() {
					dir := s.Dir
					go func() {
						err := chromehub.SetUp(dir, exe)
						if err == nil {
							chromehub.Launch(dir)
						}
						recheck(err, "set up GoRex in Chrome")
					}()
				}
			})
		case chromehub.StateOther:
			say("Chrome uses the GoRex in " + s.Registered + ".")
			buttons(func() {
				if textButton(c, k, "Use this GoRex").Clicked() {
					go func() { recheck(chromehub.Register(exe), "set up GoRex in Chrome") }()
				}
			})
		case chromehub.StateNotLoaded:
			say("Load GoRex's extension in this profile: open chrome://extensions in it, turn on Developer mode, click Load unpacked and pick this folder:")
			ui.Text(c, s.Folder).FontSize(11).TextColor(k.textMuted).MaxWidth(300)
			buttons(func() {
				copyText("Copy folder path", s.Folder)
				copyText("Copy chrome://extensions", "chrome://extensions")
			})
			buttons(func() {
				if textButton(c, k, "Open the profile").Clicked() {
					dir := s.Dir
					go func() { recheck(chromehub.Launch(dir), "start Chrome") }()
				}
			})
		case chromehub.StateOff:
			say("GoRex's extension is switched off in this profile. Turn it on in chrome://extensions.")
			buttons(func() { copyText("Copy chrome://extensions", "chrome://extensions") })
		case chromehub.StateNotOpen:
			say(fmt.Sprintf("The Chrome profile %q isn't open.", name))
			buttons(func() {
				if textButton(c, k, "Open it").Clicked() {
					dir := s.Dir
					go func() { recheck(chromehub.Launch(dir), "start Chrome") }()
				}
			})
		case chromehub.StateReady:
			say(fmt.Sprintf("Connected to the Chrome profile %q.", name))
		}
	})
}
