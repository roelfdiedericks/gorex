package main

import (
	"encoding/json"
	"log"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Browser panes: a web page in a pane of a tab, beside the terminals,
// which the user browses and the sessions' programs drive, as omp drives
// Tern's browser blocks. The server passes the programs' ops to the
// window (rex.BrowserCall, web_ops.go), which does them over the page's
// DevTools protocol where the engine has it (WebView2), and otherwise
// with MyGo's page API and JavaScript in the page (web_scripted.go).

// browserPanes tells whether the window has browser panes: on Windows,
// with DevTools, and on Android, scripted (web_scripted.go).
var browserPanes = runtime.GOOS == "windows" || runtime.GOOS == "android"

// ompChrome tells whether omp's pages open in Chrome on this PC, through
// GoRex's extension (web_chrome.go), rather than in GoRex's browser panes
// (Settings › Browser): where the window runs on a computer with Chrome,
// not a phone.
func (a *App) ompChrome() bool { return localSessions && a.eff.Browser.Omp == "chrome" }

// webPage is the page of a browser pane, which the ops drive: a WebView2
// page of GoRex's own, or a tab of the user's Chrome (chromeTab).
type webPage interface {
	DevTools(method string, params any) (json.RawMessage, error)
	OnDevToolsEvent(name string, fn func(params json.RawMessage)) (off func())
	LoadURL(rawURL string) error
	Reload()
	Stop()
	GoBack()
	GoForward()
	CanGoBack() bool
	CanGoForward() bool
	SetUserAgent(ua string)
}

// webWorld is the isolated world of the programs' scripts.
const webWorld = "gorex-stencil"

// webBinding is the function the pages' webkit.messageHandlers post
// through (webShim).
const webBinding = "__gorexStencil"

// webShim gives a world WebKit's message handlers, which omp's scripts
// post to as they do in Tern: stencil, whose messages are "message"
// events, and stencilFrame, which tells a frame's path.
const webShim = `(() => {
	const send = globalThis.` + webBinding + `;
	if (typeof send !== "function" || (globalThis.webkit && globalThis.webkit.messageHandlers && globalThis.webkit.messageHandlers.stencil)) return;
	const handler = (h) => Object.freeze({ postMessage(body) { send(JSON.stringify({ h, b: typeof body === "string" ? body : JSON.stringify(body) })); } });
	const handlers = Object.freeze({ stencil: handler("stencil"), stencilFrame: handler("stencilFrame") });
	Object.defineProperty(globalThis, "webkit", { value: Object.freeze({ messageHandlers: handlers }), configurable: true });
})();`

// maxWebEvents is how many events a page keeps for its program to read.
const maxWebEvents = 2000

// webPane is a browser pane's page and what its program set of it. A
// pane of a Chrome tab has no view, but chrome, its stand-in.
type webPane struct {
	view   *mygo.WebView
	page   webPage
	chrome *chromePane
	// scripted is set for a page without DevTools (web_scripted.go).
	scripted *scriptedPage
	// address is the address field, and typing that the user edits it:
	// the page's URL does not replace it then. focusAddress asks the
	// field to take the focus.
	address      string
	typing       bool
	focusAddress bool
	// ready is closed once the page's DevTools are set up.
	ready chan struct{}
	offs  []func()

	mu sync.Mutex // the rest: MyGo's events and the ops write it
	// block is the server's number of the page, 0 until it gives one;
	// owner the session whose program opened it, "" for the user's;
	// driven tells that a program drives it.
	block  int64
	owner  string
	driven bool
	gone   bool
	url    string
	title  string
	// loading tells that the page loads.
	loading bool
	events  []webEvent
	seq     int64
	// contexts are the page's JavaScript worlds, by execution context;
	// frames the frames' ids by the paths their scripts told, frameURL
	// their URLs by id, and mainFrame the top frame's id.
	contexts  map[int]webContext
	frames    map[string]string
	frameURL  map[string]string
	mainFrame string
	// scripts are the program's scripts' ids; policy how dialogs are
	// answered ("" for the user, as the engine shows them; "default",
	// "accept" or "dismiss"), and dialog the one held for the program.
	scripts []string
	policy  string
	dialog  bool
	// dialogCh closes when the page holds a dialog for the program,
	// which stops the calls it blocks waiting (devtoolsPast).
	dialogCh chan struct{}
	// allow are the hosts the page may load from, nil for any;
	// files the paths for the next file chooser; downloadDir where
	// downloads go, "" for the engine's choice; insecure that bad
	// certificates load.
	allow       []string
	files       []string
	downloadDir string
	downloads   int
	insecure    bool
	media       string
	scheme      string
	buttons     int
}

// webEvent is an event for the program, as Tern's browser ops report.
type webEvent map[string]any

// webContext is a JavaScript world of a frame.
type webContext struct {
	frame string
	world string // "page", "isolated", or "" for another's
}

// push adds an event of kind typ with fields; w.mu is held.
func (w *webPane) push(typ string, fields map[string]any) {
	w.seq++
	e := webEvent{"seq": w.seq, "type": typ}
	for k, v := range fields {
		e[k] = v
	}
	w.events = append(w.events, e)
	if len(w.events) > maxWebEvents {
		w.events = w.events[len(w.events)-maxWebEvents:]
	}
}

// event adds an event under w.mu.
func (w *webPane) event(typ string, fields map[string]any) {
	w.mu.Lock()
	w.push(typ, fields)
	w.mu.Unlock()
}

// newWebPane makes a browser pane on rawURL, which loads once the page's
// DevTools are set up. It returns nil, with a toast, when the web view
// can't be made.
func (a *App) newWebPane(rawURL string) *Pane {
	if a.win == nil {
		return nil
	}
	opts := mygo.WebViewOptions{BackgroundColor: hexOf(a.k.bgBottom)}
	if scriptedPages {
		opts.Page.PreloadScript = scriptedPreload
	}
	view, err := a.win.NewWebView(opts)
	if err != nil {
		log.Printf("browser: %v", err)
		a.toast(ui.Toast{Title: "Can't open a browser pane", Description: err.Error(), Type: "error"})
		return nil
	}
	w := &webPane{view: view, page: view.Page(), ready: make(chan struct{}), address: shownAddress(rawURL), url: rawURL,
		contexts: map[int]webContext{}, frames: map[string]string{}, frameURL: map[string]string{}}
	p := &Pane{ID: a.id(), Kind: paneWeb, web: w}
	if scriptedPages {
		w.scripted = newScriptedPage(view)
		w.scripted.moved = func(u string) {
			a.update(func() {
				if !w.typing {
					w.address = shownAddress(u)
				}
			})
		}
		close(w.ready)
		go w.scriptedWatch()
	}
	a.watchWeb(p)
	go func() {
		if w.scripted == nil {
			a.setUpWeb(w)
		}
		if rawURL != "" {
			w.page.LoadURL(rawURL)
		}
	}()
	return p
}

// watchWeb follows the page's navigations, title and downloads.
func (a *App) watchWeb(p *Pane) {
	w, page := p.web, p.web.view.Page()
	redraw := func() { a.update(func() {}) }
	w.offs = append(w.offs,
		page.OnDidNavigate(func(u string) {
			w.mu.Lock()
			w.url, w.loading = u, true
			w.dialog = false
			clear(w.frames)
			w.push("committed", map[string]any{"url": u})
			w.mu.Unlock()
			if w.scripted != nil {
				go w.scriptedStart()
			}
			a.update(func() {
				if !w.typing {
					w.address = shownAddress(u)
				}
			})
		}),
		page.OnDidFinishLoad(func() {
			w.mu.Lock()
			w.loading = false
			w.push("loaded", map[string]any{"url": w.url})
			w.mu.Unlock()
			redraw()
		}),
		page.OnDidFailLoad(func(err *mygo.LoadError) {
			w.mu.Lock()
			w.loading = false
			w.push("failed", map[string]any{"url": err.URL, "message": err.Description})
			w.mu.Unlock()
			redraw()
		}),
		page.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			w.mu.Lock()
			w.title = e.Title
			w.push("title", map[string]any{"title": e.Title})
			w.mu.Unlock()
			a.update(func() { a.changed() })
		}),
		page.OnWillDownload(func(e *mygo.DownloadEvent) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.downloadDir == "" {
				return
			}
			e.Path = filepath.Join(w.downloadDir, filepath.Base(e.SuggestedName))
			w.downloads++
			w.push("download", map[string]any{"id": w.downloads, "url": e.URL, "path": e.Path, "state": "started"})
		}),
		page.OnDownloadDone(func(d *mygo.Download) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.downloadDir == "" {
				return
			}
			fields := map[string]any{"id": w.downloads, "url": d.URL, "path": d.Path, "state": "finished"}
			if d.Err != nil {
				fields["state"], fields["error"] = "failed", d.Err.Error()
			}
			w.push("download", fields)
		}),
	)
	if w.scripted != nil {
		// Without DevTools no request can be stopped, but a navigation
		// can.
		w.offs = append(w.offs, page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if !allowedURL(w.allow, e.URL) {
				w.push("blocked", map[string]any{"url": e.URL})
				e.PreventDefault()
			}
		}))
	}
	// A new window's page opens in the pane, and a bad certificate loads
	// when the program said it may.
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if u := req.URL; u != "" {
			go page.LoadURL(u)
		}
		return nil
	})
	page.SetCertificateErrorHandler(func(mygo.CertificateError) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.insecure
	})
}

// devtools calls a DevTools method of the page and decodes its result
// into out, unless nil.
func (w *webPane) devtools(method string, params any, out any) error {
	res, err := w.page.DevTools(method, params)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(res, out)
	}
	return nil
}

// devtoolsPast is devtools that stops waiting once the page holds a
// dialog for the program: a call the dialog blocks (an eval, the click
// that opened it) ends only when the program answers it. It tells
// whether a dialog stopped it.
func (w *webPane) devtoolsPast(method string, params any, out any) (bool, error) {
	w.mu.Lock()
	if w.dialog {
		// It would run once the program answers the dialog.
		w.mu.Unlock()
		return true, nil
	}
	held := w.dialogCh
	if held == nil {
		held = make(chan struct{})
		w.dialogCh = held
	}
	w.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- w.devtools(method, params, out) }()
	select {
	case err := <-done:
		return false, err
	case <-held:
		return true, nil
	}
}

// setUpWeb sets up the page's DevTools: the events the ops follow, and
// WebKit's message handlers in each world. Off the main thread.
func (a *App) setUpWeb(w *webPane) {
	defer close(w.ready)
	// The listeners end with the web view.
	on := func(name string, fn func(params json.RawMessage)) { w.page.OnDevToolsEvent(name, fn) }
	on("Runtime.executionContextCreated", func(raw json.RawMessage) {
		var e struct {
			Context struct {
				ID      int    `json:"id"`
				Name    string `json:"name"`
				AuxData struct {
					IsDefault bool   `json:"isDefault"`
					FrameID   string `json:"frameId"`
				} `json:"auxData"`
			} `json:"context"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		world := ""
		switch {
		case e.Context.AuxData.IsDefault:
			world = "page"
		case e.Context.Name == webWorld:
			world = "isolated"
		}
		w.mu.Lock()
		w.contexts[e.Context.ID] = webContext{frame: e.Context.AuxData.FrameID, world: world}
		w.mu.Unlock()
	})
	on("Runtime.executionContextDestroyed", func(raw json.RawMessage) {
		var e struct {
			ID int `json:"executionContextId"`
		}
		if json.Unmarshal(raw, &e) == nil {
			w.mu.Lock()
			delete(w.contexts, e.ID)
			w.mu.Unlock()
		}
	})
	on("Runtime.executionContextsCleared", func(json.RawMessage) {
		w.mu.Lock()
		clear(w.contexts)
		w.mu.Unlock()
	})
	on("Runtime.bindingCalled", func(raw json.RawMessage) {
		var e struct {
			Name    string `json:"name"`
			Payload string `json:"payload"`
			Context int    `json:"executionContextId"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Name != webBinding {
			return
		}
		var m struct {
			H string `json:"h"`
			B string `json:"b"`
		}
		if json.Unmarshal([]byte(e.Payload), &m) != nil {
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		ctx := w.contexts[e.Context]
		switch m.H {
		case "stencil":
			w.push("message", map[string]any{"world": ctx.world, "body": m.B})
		case "stencilFrame":
			if ctx.world != "isolated" || ctx.frame == "" {
				return
			}
			var path string
			if json.Unmarshal([]byte(m.B), &path) != nil {
				path = m.B
			}
			w.frames[path] = ctx.frame
			w.push("frame", map[string]any{"name": path, "url": w.frameURL[ctx.frame]})
		}
	})
	on("Page.frameNavigated", func(raw json.RawMessage) {
		var e struct {
			Frame struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
				Fragment string `json:"urlFragment"`
			} `json:"frame"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		w.mu.Lock()
		if e.Frame.ParentID == "" {
			w.mainFrame = e.Frame.ID
			clear(w.frameURL)
		}
		w.frameURL[e.Frame.ID] = e.Frame.URL + e.Frame.Fragment
		w.mu.Unlock()
	})
	on("Page.navigatedWithinDocument", func(raw json.RawMessage) {
		var e struct {
			FrameID string `json:"frameId"`
			URL     string `json:"url"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		w.mu.Lock()
		main := e.FrameID == w.mainFrame
		if main {
			w.url = e.URL
			w.push("url", map[string]any{"url": e.URL})
		}
		w.mu.Unlock()
		if main {
			a.update(func() {
				if !w.typing {
					w.address = shownAddress(e.URL)
				}
			})
		}
	})
	on("Page.javascriptDialogOpening", func(raw json.RawMessage) {
		var e struct {
			Type          string `json:"type"`
			Message       string `json:"message"`
			DefaultPrompt string `json:"defaultPrompt"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.policy == "" {
			return // the user's: the engine shows it
		}
		kind := e.Type
		if kind == "beforeunload" {
			kind = "confirm"
		}
		accept := w.policy == "accept" || w.policy == "default" && (e.Type == "alert" || e.Type == "beforeunload")
		hold := w.policy == "default" && !accept
		fields := map[string]any{"kind": kind, "message": e.Message, "default": e.DefaultPrompt, "handled": nil}
		if hold {
			w.dialog = true
			if w.dialogCh != nil {
				close(w.dialogCh)
				w.dialogCh = nil
			}
			w.push("dialog", fields)
			return
		}
		fields["handled"] = map[bool]string{true: "accepted", false: "dismissed"}[accept]
		w.push("dialog", fields)
		go w.devtools("Page.handleJavaScriptDialog", map[string]any{"accept": accept}, nil)
	})
	on("Page.javascriptDialogClosed", func(json.RawMessage) {
		w.mu.Lock()
		w.dialog = false
		w.mu.Unlock()
	})
	on("Page.fileChooserOpened", func(raw json.RawMessage) {
		var e struct {
			Node int `json:"backendNodeId"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		w.mu.Lock()
		files := w.files
		w.files = nil
		w.push("chooser", map[string]any{})
		w.mu.Unlock()
		go func() {
			if files != nil {
				w.devtools("DOM.setFileInputFiles", map[string]any{"files": files, "backendNodeId": e.Node}, nil)
			}
			w.devtools("Page.setInterceptFileChooserDialog", map[string]any{"enabled": false}, nil)
		}()
	})
	on("Fetch.requestPaused", func(raw json.RawMessage) {
		var e struct {
			ID      string `json:"requestId"`
			Request struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(raw, &e) != nil {
			return
		}
		w.mu.Lock()
		ok := allowedURL(w.allow, e.Request.URL)
		if !ok {
			w.push("blocked", map[string]any{"url": e.Request.URL})
		}
		w.mu.Unlock()
		go func() {
			if ok {
				w.devtools("Fetch.continueRequest", map[string]any{"requestId": e.ID}, nil)
			} else {
				w.devtools("Fetch.failRequest", map[string]any{"requestId": e.ID, "errorReason": "BlockedByClient"}, nil)
			}
		}()
	})
	on("Page.frameStartedLoading", func(raw json.RawMessage) { w.setLoading(raw, true) })
	on("Page.frameStoppedLoading", func(raw json.RawMessage) { w.setLoading(raw, false) })
	for _, step := range []struct {
		method string
		params any
	}{
		{"Page.enable", nil},
		{"Runtime.addBinding", map[string]any{"name": webBinding}},
		{"Runtime.addBinding", map[string]any{"name": webBinding, "executionContextName": webWorld}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": webShim, "runImmediately": true}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": webShim, "worldName": webWorld, "runImmediately": true}},
		{"Runtime.enable", nil},
	} {
		if err := w.devtools(step.method, step.params, nil); err != nil {
			log.Printf("browser: %s: %v", step.method, err)
		}
	}
	// The document there is already has no handlers yet.
	w.devtools("Runtime.evaluate", map[string]any{"expression": webShim}, nil)
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if w.devtools("Page.getFrameTree", nil, &tree) == nil {
		w.mu.Lock()
		w.mainFrame = tree.FrameTree.Frame.ID
		w.frameURL[w.mainFrame] = tree.FrameTree.Frame.URL
		w.mu.Unlock()
	}
}

// setLoading follows the top frame's loading.
func (w *webPane) setLoading(raw json.RawMessage, loading bool) {
	var e struct {
		FrameID string `json:"frameId"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return
	}
	w.mu.Lock()
	if e.FrameID == w.mainFrame {
		w.loading = loading
	}
	w.mu.Unlock()
}

// allowedURL tells whether a page limited to hosts may load u: any URL
// without a host (data:, about:, blob:), and those of the hosts and
// their subdomains.
func allowedURL(hosts []string, u string) bool {
	if hosts == nil {
		return true
	}
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	host := strings.ToLower(pu.Hostname())
	if host == "" {
		return true
	}
	for _, h := range hosts {
		h = strings.TrimPrefix(strings.ToLower(h), "*.")
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// dropWeb ends a browser pane's page.
func (a *App) dropWeb(p *Pane) {
	w := p.web
	if w == nil {
		return
	}
	w.mu.Lock()
	w.gone = true
	w.mu.Unlock()
	for _, off := range w.offs {
		off()
	}
	w.offs = nil
	if w.chrome != nil {
		w.chrome.close()
		return
	}
	if !w.view.IsDestroyed() {
		w.view.Destroy()
	}
}

// webAddress is the URL the address field's text means: itself with a
// scheme, http for this machine and addresses with a port, else https.
func webAddress(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if strings.Contains(text, "://") || strings.HasPrefix(text, "about:") || strings.HasPrefix(text, "data:") {
		return text
	}
	host, _, _ := strings.Cut(text, "/")
	if h, _, _ := strings.Cut(host, ":"); h == "localhost" || h == "127.0.0.1" || strings.Contains(host, ":") {
		return "http://" + text
	}
	return "https://" + text
}

// openWebBeside opens rawURL in a browser pane right of pane p, or on a
// phone's narrow window as webSplit places it.
func (a *App) openWebBeside(p *Pane, rawURL string) *Pane {
	if p == nil || p.Tab == nil || !browserPanes {
		return nil
	}
	np := a.newWebPane(rawURL)
	if np == nil {
		return nil
	}
	a.webSplit(p, np, false)
	a.registerWeb(np)
	return np
}

// webSplit puts browser pane p beside old, right of it or below it. A
// window as narrow as a phone's has no room for both side by side: the
// page goes below and fills the tab, zoomed, and Unzoom in its header
// shows the two again.
func (a *App) webSplit(old, p *Pane, below bool) {
	w, _ := a.win.ContentSize()
	phone := w > 0 && w < narrowWidth
	a.splitWith(old, p, below || phone)
	if phone {
		p.Tab.Zoom = p
	}
}

// openBrowserPane opens an empty browser pane beside the focused pane,
// its address field ready for the user to type.
func (a *App) openBrowserPane() {
	t := a.tab()
	if t == nil {
		return
	}
	if np := a.openWebBeside(t.treeFocus(), "about:blank"); np != nil {
		np.web.address, np.web.focusAddress = "", true
		a.focusReq = nil
	}
}

// shownAddress is what the address field shows of a page's URL: nothing
// for an empty page.
func shownAddress(u string) string {
	if u == "about:blank" {
		return ""
	}
	return u
}

// withoutWebs is a saved tree without its browser panes, for a window
// that has none; nil when nothing is left.
func withoutWebs(s *savedNode) *savedNode {
	if s == nil || s.Web != "" {
		return nil
	}
	if s.A == nil || s.B == nil {
		return s
	}
	a, b := withoutWebs(s.A), withoutWebs(s.B)
	if a == nil || b == nil {
		if a == nil {
			return b
		}
		return a
	}
	s.A, s.B = a, b
	return s
}

// registerWeb asks the server for the block of a page the user opened,
// for the programs to see it.
func (a *App) registerWeb(p *Pane) {
	c := a.client
	if c == nil {
		return
	}
	go func() {
		block, err := c.BrowserBlock()
		if err != nil {
			return
		}
		p.web.mu.Lock()
		if p.web.block == 0 {
			p.web.block = block
		}
		p.web.mu.Unlock()
	}()
}

// webLabel is how a browser pane names itself: the page's title, and
// its host.
func (w *webPane) label() (name, detail string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	name = w.title
	if u, err := url.Parse(w.url); err == nil && u.Host != "" {
		detail = u.Host
	}
	if name == "" {
		name, detail = detail, ""
		if name == "" {
			name = "Browser"
		}
	}
	return name, detail
}

// webHeader draws a browser pane's header: Back, Forward and Reload, the
// address field, the mark of a program driving it, and Close.
func (a *App) webHeader(c *ui.Context, k *colors, t *Tab, p *Pane, focused, hovered bool) {
	w := p.web
	page := w.page
	w.mu.Lock()
	driven, owner, loading := w.driven, w.owner, w.loading
	w.mu.Unlock()
	h := ui.Row(c).Height(headerH).Padding(0, 8, 0, 8).Gap(4).AlignItems(ui.Center).MinWidth(0)
	a.dragHandle(c, h, p)
	h.Children(func() {
		if iconButton(c, k, "arrow-left", "Back", 24, 15).Tooltip("Back").Clicked() {
			page.GoBack()
		}
		if iconButton(c, k, "arrow-right", "Forward", 24, 15).Tooltip("Forward").Clicked() {
			page.GoForward()
		}
		reload := "Reload"
		if loading {
			reload = "Stop"
		}
		if iconButton(c, k, map[bool]string{true: "x", false: "rotate-ccw"}[loading], reload, 24, 15).Tooltip(reload).Clicked() {
			if loading {
				page.Stop()
			} else {
				page.Reload()
			}
		}
		in := ui.TextInput(c.Key("address"), &w.address).Grow(1).MinWidth(0).FontSize(12).Placeholder("Type an address")
		if w.focusAddress {
			in.Focus()
			w.focusAddress = false
		}
		w.typing = in.Focused()
		if in.Submitted() {
			if u := webAddress(w.address); u != "" {
				w.address = u
				go page.LoadURL(u)
				if w.view != nil {
					w.view.Focus()
				}
			}
		}
		if w.chrome != nil {
			ui.Row(c).Gap(4).Padding(2, 7, 2, 6).Radius(9).Background(k.pressed).AlignItems(ui.Center).
				Tooltip("This page is a tab of Chrome's profile " + w.chrome.profile + ", in the tab group " + w.chrome.group).Children(func() {
				ui.Icon(c, icon("globe")).Size(13, 13).TextColor(k.text)
				ui.Text(c, "In Chrome").FontSize(11.5).FontWeight(600).TextColor(k.text).SingleLine()
			})
		}
		if driven {
			name, tip := "Driven", "A program is driving this page"
			for _, q := range a.allPanes() {
				if q.SID == owner && owner != "" {
					name = programOf(q.info.Program).Name
					tip = name + " is driving this page"
					break
				}
			}
			ui.Row(c).Gap(4).Padding(2, 7, 2, 6).Radius(9).Background(k.pressed).AlignItems(ui.Center).
				Tooltip(tip).Children(func() {
				ui.Icon(c, icon("bot")).Size(13, 13).TextColor(k.text)
				ui.Text(c, name).FontSize(11.5).FontWeight(600).TextColor(k.text).SingleLine()
			})
		}
		show := focused || hovered
		ui.Row(c).Gap(1).AlignItems(ui.Center).Opacity(map[bool]float32{true: 1, false: 0}[show]).Children(func() {
			if !show {
				return
			}
			zoom, label := "maximize-2", "Zoom"
			if t.Zoom == p {
				zoom, label = "minimize-2", "Unzoom"
			}
			if iconButton(c, k, zoom, "Zoom", 26, 16).Tooltip(tip(label, &cmdZoom)).Clicked() {
				t.setFocus(p)
				a.toggleZoom()
			}
			if iconButton(c, k, "x", "Close Pane", 26, 17).Tooltip(tip("Close Pane", &cmdClosePane)).Clicked() {
				a.later(c, func() { a.closePane(p) })
			}
		})
	})
}

// webBody draws a browser pane's page.
func (a *App) webBody(c *ui.Context, t *Tab, p *Pane) {
	w := p.web
	if w.chrome != nil {
		a.chromeBody(c, t, p)
		return
	}
	v := ui.WebView(c.Key("web"), w.view).Grow(1).FillWidth().MinHeight(0)
	if a.focusReq == p && a.tab() == t && !w.typing {
		w.view.Focus()
		a.focusReq = nil
	}
	// A press on the page goes to the engine; the element only sees it
	// went down inside.
	if v.PressedInside() && t.Focus != p {
		t.setFocus(p)
	}
	p.drawn = a.frame
}

// allPanes is every pane of the window's tabs.
func (a *App) allPanes() []*Pane {
	var ps []*Pane
	for _, t := range a.tabs {
		ps = append(ps, t.panes()...)
	}
	return ps
}

// webPaneOf is the browser pane of block, nil when the window has none.
func (a *App) webPaneOf(block int64) *Pane {
	for _, p := range a.allPanes() {
		if p.Kind == paneWeb && !p.closed {
			p.web.mu.Lock()
			b := p.web.block
			p.web.mu.Unlock()
			if b == block {
				return p
			}
		}
	}
	return nil
}

// webStartTimeout is how long open waits for a page's DevTools.
const webStartTimeout = 20 * time.Second

// rexBlock is a block as the blocks op lists it; shown tells whether the
// pane showed in the last frame.
func (w *webPane) rexBlock(shown bool) map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return map[string]any{"block": w.block, "url": w.url, "title": w.title, "owner": nil, "shown": shown, "driven": w.driven}
}
