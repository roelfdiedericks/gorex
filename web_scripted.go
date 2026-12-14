package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/image/draw"
)

// Scripted browser panes: where the engine's page has no DevTools
// protocol (WKWebView, WebKitGTK, Android's WebView), the window answers
// the programs' ops with MyGo's page API and JavaScript it runs in the
// page (BROWSERPANES.md). There is no isolated world, so the programs'
// scripts run in the page's own; the top frame is the only one reached;
// input is made-up DOM events; dialogs are answered at once by the
// program's policy; and what the engine can't do (file choosers, media
// emulation, pictures beyond the viewport) answers "unsupported".

// scriptedPages tells whether browser panes are scripted: everywhere but
// Windows, and on Windows too with GOREX_SCRIPTED_PANES set, to try them.
var scriptedPages = runtime.GOOS != "windows" || os.Getenv("GOREX_SCRIPTED_PANES") != ""

//go:embed assets/web/preload.js
var scriptedPreload string

//go:embed assets/web/input.js
var scriptedInputJS string

// scriptedEngine is what a scripted pane needs of its page, which a
// mygo.Page is.
type scriptedEngine interface {
	EvalContext(ctx context.Context, code string) (any, error)
	PrintToPDF(opts mygo.PDFOptions) ([]byte, error)
	SetContentRules(rules ...*mygo.ContentRules)
}

// scriptedCookies are the engine's cookies, which mygo.Cookies are.
type scriptedCookies interface {
	List(f mygo.CookieFilter) ([]mygo.Cookie, error)
	Set(c mygo.Cookie) error
	Delete(c mygo.Cookie) error
}

// scriptedPage is what a scripted pane keeps of its page.
type scriptedPage struct {
	engine  scriptedEngine
	cookies scriptedCookies
	// capture is a PNG of the view at device pixels; compile makes the
	// rules that limit what the page loads (mygo.CompileContentRules).
	capture func() ([]byte, error)
	compile func(id, rules string) (*mygo.ContentRules, error)
	// moved tells the window the page changed its address itself.
	moved func(url string)
	// drain makes one taker of the page's queue at a time, which keeps
	// the order of its events.
	drain sync.Mutex
	mu    sync.Mutex
	// scripts is the program's scripts as one script for each new
	// document; rules the id of the pane's content rules.
	scripts string
	rules   string
}

// scriptedRulesID numbers the panes' content rules.
var scriptedRulesID atomic.Int64

// scriptedTimeout is how long the window waits on the page for what it
// does there itself, rather than for a program's eval.
const scriptedTimeout = 5 * time.Second

// eval runs code, the body of an async function, in the page.
func (sp *scriptedPage) eval(timeout time.Duration, code string) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return sp.engine.EvalContext(ctx, code)
}

// newScriptedPage is the scripted side of a pane's page.
func newScriptedPage(view *mygo.WebView) *scriptedPage {
	return &scriptedPage{engine: view.Page(), cookies: mygo.Cookies, capture: view.CapturePage, compile: mygo.CompileContentRules}
}

// scriptedStart gives a new document the policy for dialogs and the
// program's scripts, once.
func (w *webPane) scriptedStart() {
	sp := w.scripted
	w.mu.Lock()
	policy := w.policy
	w.mu.Unlock()
	sp.mu.Lock()
	scripts := sp.scripts
	sp.mu.Unlock()
	p, _ := json.Marshal(policy)
	sp.eval(scriptedTimeout, "const g = window.__gorexPage;\nif (g) { if (g.ran) return; g.ran = true; g.policy = "+string(p)+"; }\n"+scripts)
}

// scriptedPolicy tells the page how dialogs are answered now.
func (w *webPane) scriptedPolicy() {
	w.mu.Lock()
	p, _ := json.Marshal(w.policy)
	w.mu.Unlock()
	w.scripted.eval(scriptedTimeout, "const g = window.__gorexPage; if (g) g.policy = "+string(p)+";")
}

// scriptedTake takes what the page queued for the program into its
// events.
func (w *webPane) scriptedTake() {
	sp := w.scripted
	sp.drain.Lock()
	defer sp.drain.Unlock()
	v, err := sp.eval(scriptedTimeout, "const g = window.__gorexPage; return g ? g.take() : [];")
	if err != nil {
		return
	}
	items, _ := v.([]any)
	var moved string
	w.mu.Lock()
	for _, it := range items {
		m, _ := it.(map[string]any)
		str := func(k string) string { s, _ := m[k].(string); return s }
		switch str("h") {
		case "stencil":
			w.push("message", map[string]any{"world": "page", "body": str("b")})
		case "url":
			w.url, moved = str("url"), str("url")
			w.push("url", map[string]any{"url": w.url})
		case "dialog":
			w.push("dialog", map[string]any{"kind": str("kind"), "message": str("message"), "default": str("default"), "handled": str("handled")})
		}
	}
	w.mu.Unlock()
	if moved != "" && sp.moved != nil {
		sp.moved(moved)
	}
}

// scriptedWatch takes the page's queue as it fills, until the pane
// closes: often while a program drives it, now and then for the user's.
func (w *webPane) scriptedWatch() {
	for {
		w.mu.Lock()
		gone, driven := w.gone, w.driven
		w.mu.Unlock()
		if gone {
			return
		}
		w.scriptedTake()
		if driven {
			time.Sleep(250 * time.Millisecond)
		} else {
			time.Sleep(time.Second)
		}
	}
}

// scriptedOp does the ops that differ in a scripted pane; ok tells it
// did. The rest are done as with DevTools, through the page's own API.
func (w *webPane) scriptedOp(name string, raw json.RawMessage, shown bool) (v any, err error, ok bool) {
	sp := w.scripted
	switch name {
	case "events":
		w.scriptedTake()
		return w.opEvents(raw), nil, true
	case "state":
		v, err := w.scriptedState(shown)
		return v, err, true
	case "eval":
		v, err := w.scriptedEval(raw)
		return v, err, true
	case "scripts":
		return nil, w.scriptedScripts(raw), true
	case "dialogs":
		policy, err := dialogPolicy(raw)
		if err != nil {
			return nil, err, true
		}
		w.mu.Lock()
		w.policy = policy
		w.mu.Unlock()
		w.scriptedPolicy()
		return nil, nil, true
	case "input":
		return nil, w.scriptedInput(raw), true
	case "capture":
		v, err := w.scriptedCapture(raw)
		return v, err, true
	case "pdf":
		b, err := sp.engine.PrintToPDF(mygo.PDFOptions{Background: true})
		if err != nil {
			return nil, engineErr(err), true
		}
		return map[string]any{"data": base64.StdEncoding.EncodeToString(b), "mime": "application/pdf"}, nil, true
	case "cookies":
		v, err := w.scriptedCookies()
		return v, err, true
	case "setCookie":
		return nil, w.scriptedSetCookie(raw), true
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
		return nil, engineErr(sp.cookies.Delete(mygo.Cookie{Name: o.Name, Domain: o.Domain, Path: o.Path})), true
	case "edit":
		var o struct {
			Action string `json:"action"`
		}
		json.Unmarshal(raw, &o)
		switch o.Action {
		case "copy", "cut", "paste", "selectAll", "undo", "redo":
		default:
			return nil, &webErr{"invalid", "edit takes copy, cut, paste, selectAll, undo or redo"}, true
		}
		a, _ := json.Marshal(o.Action)
		done, err := sp.eval(scriptedTimeout, "return document.execCommand("+string(a)+", false);")
		if err != nil {
			return nil, err, true
		}
		if done != true {
			return nil, webFailed("the page did not %s", o.Action), true
		}
		return nil, nil, true
	case "files":
		return nil, &webErr{"unsupported", "this browser pane can't answer a page's file chooser"}, true
	case "allow":
		var o struct {
			Hosts []string `json:"hosts"`
		}
		json.Unmarshal(raw, &o)
		w.mu.Lock()
		w.allow = o.Hosts
		w.mu.Unlock()
		w.scriptedRules(o.Hosts)
		return nil, nil, true
	case "media", "appearance":
		var o struct {
			Value string `json:"value"`
		}
		json.Unmarshal(raw, &o)
		if o.Value != "" {
			return nil, &webErr{"unsupported", "this browser pane can't emulate " + name}, true
		}
		return nil, nil, true
	case "release":
		return nil, w.scriptedRelease(), true
	}
	return nil, nil, false
}

// engineErr is the engine's error, "unsupported" when it has no such
// thing.
func engineErr(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return &webErr{"unsupported", err.Error()}
	}
	return err
}

func (w *webPane) scriptedState(shown bool) (any, error) {
	v, err := w.scripted.eval(scriptedTimeout, "return [innerWidth, innerHeight];")
	if err != nil {
		return nil, err
	}
	size, _ := v.([]any)
	var width, height float64
	if len(size) == 2 {
		width, _ = size[0].(float64)
		height, _ = size[1].(float64)
	}
	back, forward := w.page.CanGoBack(), w.page.CanGoForward()
	w.mu.Lock()
	defer w.mu.Unlock()
	return map[string]any{"url": w.url, "title": w.title, "shown": shown, "width": width, "height": height,
		"loading": w.loading, "back": back, "forward": forward, "responsive": true}, nil
}

// scriptedEval calls a function in the page's top frame, awaiting the
// promise it returns. The isolated world is the page's own here.
func (w *webPane) scriptedEval(raw json.RawMessage) (any, error) {
	var o struct {
		Function string            `json:"function"`
		Args     []json.RawMessage `json:"args"`
		World    string            `json:"world"`
		Frame    string            `json:"frame"`
	}
	if err := json.Unmarshal(raw, &o); err != nil || o.Function == "" {
		return nil, &webErr{"invalid", "eval needs a function"}
	}
	if o.World != "" && o.World != "page" && o.World != "isolated" {
		return nil, &webErr{"invalid", "eval's world is page or isolated"}
	}
	if o.Frame != "" {
		return nil, &webErr{"unsupported", "this browser pane reaches only the page's top frame"}
	}
	if o.Args == nil {
		o.Args = []json.RawMessage{}
	}
	args, _ := json.Marshal(o.Args)
	// No timeout of the window's: the program's call has its own.
	v, err := w.scripted.engine.EvalContext(context.Background(),
		"const __gorexValue = await ("+o.Function+"\n).apply(undefined, "+string(args)+");\n"+
			"return __gorexValue === undefined ? { undefined: true } : { value: __gorexValue };")
	var ee *mygo.EvalError
	if errors.As(err, &ee) {
		return nil, &webErr{"js", ee.Message}
	}
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]any)
	if m["undefined"] == true {
		return map[string]any{}, nil
	}
	return map[string]any{"value": m["value"]}, nil
}

// scriptedScript is a program's script as it runs in each new document:
// at its start, or once its DOM is ready, in the top frame. One that
// throws stops none after it.
func scriptedScript(src, at string) string {
	if at == "end" {
		src = "const run = function () {\n" + src + "\n}; if (document.readyState === \"loading\") document.addEventListener(\"DOMContentLoaded\", run, { once: true }); else run();"
	}
	return "try { (function () {\n" + src + "\n})(); } catch (e) { console.error(e); }\n"
}

// scriptedScripts puts the program's scripts in place of those before.
// The page has no way to run them before its own: GoRex runs them in
// each document as it learns of it, from the next one on.
func (w *webPane) scriptedScripts(raw json.RawMessage) error {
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
	var b strings.Builder
	for _, s := range o.Scripts {
		b.WriteString(scriptedScript(s.Source, s.At))
	}
	w.scripted.mu.Lock()
	w.scripted.scripts = b.String()
	w.scripted.mu.Unlock()
	if len(o.Scripts) > 0 {
		w.mu.Lock()
		w.driven = true
		w.mu.Unlock()
	}
	return nil
}

// inputEvent is an event of the input op.
type inputEvent struct {
	Type   string   `json:"type"`
	Action string   `json:"action,omitempty"`
	X      float64  `json:"x"`
	Y      float64  `json:"y"`
	Button string   `json:"button,omitempty"`
	Clicks *int     `json:"clicks,omitempty"`
	DX     float64  `json:"dx"`
	DY     float64  `json:"dy"`
	Key    string   `json:"key,omitempty"`
	Code   string   `json:"code,omitempty"`
	Text   string   `json:"text,omitempty"`
	Mods   []string `json:"mods,omitempty"`
}

// scriptedInput makes the input's events in the page.
func (w *webPane) scriptedInput(raw json.RawMessage) error {
	var o struct {
		Events []inputEvent `json:"events"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return &webErr{"invalid", "input needs a list of events"}
	}
	for _, e := range o.Events {
		switch {
		case e.Type == "mouse" && e.Action != "move" && e.Action != "down" && e.Action != "up":
			return &webErr{"invalid", "a mouse event's action is move, down or up"}
		case e.Type == "key" && e.Action != "down" && e.Action != "up":
			return &webErr{"invalid", "a key event's action is down or up"}
		case e.Type != "mouse" && e.Type != "wheel" && e.Type != "key" && e.Type != "text":
			return &webErr{"invalid", "an input event is mouse, wheel, key or text"}
		}
	}
	events, _ := json.Marshal(o.Events)
	_, err := w.scripted.eval(scriptedTimeout, "return ("+scriptedInputJS+")("+string(events)+");")
	var ee *mygo.EvalError
	if errors.As(err, &ee) {
		return &webErr{"js", ee.Message}
	}
	return err
}

// scriptedCapture takes a picture of the viewport or a rectangle of it,
// at scale image pixels per CSS pixel. The engine pictures only what
// shows.
func (w *webPane) scriptedCapture(raw json.RawMessage) (any, error) {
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
	if o.Full {
		return nil, &webErr{"unsupported", "this browser pane pictures only the part of the page that shows"}
	}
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
	v, err := w.scripted.eval(scriptedTimeout, "return innerWidth;")
	if err != nil {
		return nil, err
	}
	cssWidth, _ := v.(float64)
	shot, err := w.scripted.capture()
	if err != nil {
		return nil, engineErr(err)
	}
	img, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		return nil, webFailed("the engine's picture: %v", err)
	}
	b := img.Bounds()
	// The picture's pixels per CSS pixel: the device's, as the view is
	// the viewport.
	ratio := 1.0
	if cssWidth > 0 {
		ratio = float64(b.Dx()) / cssWidth
	}
	src := b
	if r := o.Rect; r != nil {
		src = image.Rect(b.Min.X+int(r.X*ratio), b.Min.Y+int(r.Y*ratio), b.Min.X+int((r.X+r.Width)*ratio), b.Min.Y+int((r.Y+r.Height)*ratio)).Intersect(b)
		if src.Empty() {
			return nil, &webErr{"invalid", "capture's rect is outside the viewport"}
		}
	}
	width := max(1, int(float64(src.Dx())/ratio*o.Scale+0.5))
	height := max(1, int(float64(src.Dy())/ratio*o.Scale+0.5))
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	if width == src.Dx() && height == src.Dy() {
		draw.Copy(out, image.Point{}, img, src, draw.Src, nil)
	} else {
		draw.CatmullRom.Scale(out, out.Bounds(), img, src, draw.Src, nil)
	}
	var buf bytes.Buffer
	if format == "jpeg" {
		q := 80
		if o.Quality != nil {
			q = min(max(*o.Quality, 1), 100)
		}
		err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: q})
	} else {
		err = png.Encode(&buf, out)
	}
	if err != nil {
		return nil, webFailed("%v", err)
	}
	return map[string]any{"data": base64.StdEncoding.EncodeToString(buf.Bytes()), "mime": "image/" + format, "width": width, "height": height}, nil
}

// scriptedCookies lists the cookies the page's URL sends.
func (w *webPane) scriptedCookies() (any, error) {
	w.mu.Lock()
	u := w.url
	w.mu.Unlock()
	list, err := w.scripted.cookies.List(mygo.CookieFilter{URL: u})
	if err != nil {
		return nil, engineErr(err)
	}
	cookies := []map[string]any{}
	for _, c := range list {
		ck := map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path, "httpOnly": c.HTTPOnly, "secure": c.Secure}
		if !c.Expires.IsZero() {
			ck["expires"] = float64(c.Expires.UnixMilli()) / 1000
		}
		if c.SameSite != "" {
			ck["sameSite"] = map[mygo.CookieSameSite]string{mygo.CookieSameSiteLax: "Lax", mygo.CookieSameSiteStrict: "Strict", mygo.CookieSameSiteNone: "None"}[c.SameSite]
		}
		cookies = append(cookies, ck)
	}
	return map[string]any{"cookies": cookies}, nil
}

// scriptedSetCookie sets a cookie of a domain.
func (w *webPane) scriptedSetCookie(raw json.RawMessage) error {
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
	ck := mygo.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, HTTPOnly: c.HTTPOnly, Secure: c.Secure}
	if ck.Path == "" {
		ck.Path = "/"
	}
	if c.Expires != nil {
		ck.Expires = time.UnixMilli(int64(*c.Expires * 1000))
	}
	if c.SameSite != nil {
		ck.SameSite = mygo.CookieSameSite(strings.ToLower(*c.SameSite))
	}
	return engineErr(w.scripted.cookies.Set(ck))
}

// ruleHost is a host as a content rule's pattern takes it: letters,
// digits, dots and dashes.
var ruleHost = regexp.MustCompile(`^[a-z0-9.-]+$`)

// allowRules are the content rules that let a page load only from hosts
// and their subdomains, and from URLs without a host.
func allowRules(hosts []string) string {
	rules := []map[string]any{
		{"trigger": map[string]any{"url-filter": "^https?://"}, "action": map[string]any{"type": "block"}},
		{"trigger": map[string]any{"url-filter": "^wss?://"}, "action": map[string]any{"type": "block"}},
	}
	for _, h := range hosts {
		h = strings.TrimPrefix(strings.ToLower(h), "*.")
		if !ruleHost.MatchString(h) {
			continue
		}
		pattern := `^[a-z]+://([^/:]*\.)?` + strings.ReplaceAll(h, ".", `\.`) + `[:/]`
		rules = append(rules, map[string]any{"trigger": map[string]any{"url-filter": pattern}, "action": map[string]any{"type": "ignore-previous-rules"}})
	}
	b, _ := json.Marshal(rules)
	return string(b)
}

// scriptedRules limits what the page loads to hosts, nil for anything:
// the navigations GoRex stops itself (OnWillNavigate), the rest the
// engine's content rules stop, where it has them.
func (w *webPane) scriptedRules(hosts []string) {
	sp := w.scripted
	if hosts == nil {
		sp.engine.SetContentRules()
		return
	}
	sp.mu.Lock()
	if sp.rules == "" {
		sp.rules = fmt.Sprintf("gorex-allow-%d", scriptedRulesID.Add(1))
	}
	id := sp.rules
	sp.mu.Unlock()
	if sp.compile == nil {
		return
	}
	rules, err := sp.compile(id, allowRules(hosts))
	if err != nil {
		return // the navigations are still stopped
	}
	sp.engine.SetContentRules(rules)
}

// scriptedRelease hands the page back to the user, as release does.
func (w *webPane) scriptedRelease() error {
	w.mu.Lock()
	w.driven, w.owner, w.policy, w.dialog = false, "", "", false
	allow := w.allow != nil
	w.allow, w.files, w.downloadDir, w.insecure, w.media, w.scheme = nil, nil, "", false, "", ""
	w.mu.Unlock()
	w.scripted.mu.Lock()
	w.scripted.scripts = ""
	w.scripted.mu.Unlock()
	if allow {
		w.scriptedRules(nil)
	}
	w.scriptedPolicy()
	w.page.SetUserAgent("")
	return nil
}
