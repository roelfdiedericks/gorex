package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

// fakeEngine answers the page's evals with answer, by the code it runs.
type fakeEngine struct {
	answer func(code string) (any, error)
	evals  int
	rules  []*mygo.ContentRules
	pdfErr error
}

func (f *fakeEngine) EvalContext(_ context.Context, code string) (any, error) {
	f.evals++
	if f.answer == nil {
		return nil, nil
	}
	return f.answer(code)
}

func (f *fakeEngine) PrintToPDF(mygo.PDFOptions) ([]byte, error) {
	if f.pdfErr != nil {
		return nil, f.pdfErr
	}
	return []byte("%PDF"), nil
}

func (f *fakeEngine) SetContentRules(rules ...*mygo.ContentRules) { f.rules = rules }

// fakePage is the page's own API, which a scripted pane uses as a
// WebView2 pane does.
type fakePage struct{ loaded []string }

func (p *fakePage) DevTools(string, any) (json.RawMessage, error) { return nil, errors.ErrUnsupported }
func (p *fakePage) OnDevToolsEvent(string, func(json.RawMessage)) func() {
	return func() {}
}
func (p *fakePage) LoadURL(u string) error { p.loaded = append(p.loaded, u); return nil }
func (p *fakePage) Reload()                {}
func (p *fakePage) Stop()                  {}
func (p *fakePage) GoBack()                {}
func (p *fakePage) GoForward()             {}
func (p *fakePage) CanGoBack() bool        { return false }
func (p *fakePage) CanGoForward() bool     { return false }
func (p *fakePage) SetUserAgent(string)    {}

// scriptedPane is a driven scripted pane on a fake page.
func scriptedPane(e *fakeEngine) (*webPane, *fakePage) {
	page := &fakePage{}
	w := &webPane{page: page, ready: make(chan struct{}), driven: true, policy: "default",
		scripted: &scriptedPage{engine: e}}
	close(w.ready)
	return w, page
}

// kindOf is the protocol's kind of an op's error, "" for none.
func kindOf(err error) string {
	var we *webErr
	if errors.As(err, &we) {
		return we.kind
	}
	if err != nil {
		return "?"
	}
	return ""
}

// eval answers a program's function with its value, none for undefined,
// a js error for an exception, and unsupported for a frame it can't
// reach.
func TestScriptedEval(t *testing.T) {
	e := &fakeEngine{}
	w, _ := scriptedPane(e)
	call := func(answer any, err error, op string) (any, error) {
		e.answer = func(string) (any, error) { return answer, err }
		return w.op("eval", json.RawMessage(op), true)
	}
	v, err := call(map[string]any{"value": "Example Domain"}, nil, `{"function":"function () { return document.title; }","world":"isolated"}`)
	if err != nil || v.(map[string]any)["value"] != "Example Domain" {
		t.Errorf("a value: %v, %v", v, err)
	}
	v, err = call(map[string]any{"value": nil}, nil, `{"function":"function () { return null; }"}`)
	if m, _ := v.(map[string]any); err != nil || len(m) != 1 || m["value"] != nil {
		t.Errorf("null: %v, %v; want a value of null", v, err)
	}
	v, err = call(map[string]any{"undefined": true}, nil, `{"function":"function () {}"}`)
	if m, _ := v.(map[string]any); err != nil || len(m) != 0 {
		t.Errorf("undefined: %v, %v; want no value", v, err)
	}
	if _, err = call(nil, &mygo.EvalError{Message: "TypeError: x is not a function"}, `{"function":"function () { x(); }"}`); kindOf(err) != "js" || !strings.Contains(err.Error(), "x is not a function") {
		t.Errorf("an exception: %v", err)
	}
	evals := e.evals
	if _, err = call(nil, nil, `{"function":"function () {}","frame":"0"}`); kindOf(err) != "unsupported" || e.evals != evals {
		t.Errorf("a child frame: %v, %d evals", err, e.evals-evals)
	}
	if _, err = call(nil, nil, `{"function":"function () {}","world":"other"}`); kindOf(err) != "invalid" {
		t.Errorf("another world: %v", err)
	}
}

// events gives the program what the page queued: its messages, the
// address it changed itself, and the dialogs answered for the program.
func TestScriptedEvents(t *testing.T) {
	e := &fakeEngine{}
	w, _ := scriptedPane(e)
	var moved string
	w.scripted.moved = func(u string) { moved = u }
	e.answer = func(code string) (any, error) {
		if !strings.Contains(code, "take()") {
			return nil, nil
		}
		return []any{
			map[string]any{"h": "stencil", "b": `{"omp":"tern","kind":"console"}`},
			map[string]any{"h": "url", "url": "https://example.com/#two"},
			map[string]any{"h": "dialog", "kind": "confirm", "message": "Sure?", "default": "", "handled": "dismissed"},
			map[string]any{"h": "dropped", "n": 3.0},
		}, nil
	}
	v, err := w.op("events", json.RawMessage(`{"after":0}`), true)
	if err != nil {
		t.Fatal(err)
	}
	events := v.(map[string]any)["events"].([]webEvent)
	if len(events) != 3 {
		t.Fatalf("events %v, want 3", events)
	}
	if m := events[0]; m["type"] != "message" || m["world"] != "page" || m["body"] != `{"omp":"tern","kind":"console"}` {
		t.Errorf("message %v", m)
	}
	if m := events[1]; m["type"] != "url" || m["url"] != "https://example.com/#two" || w.url != "https://example.com/#two" || moved != w.url {
		t.Errorf("url %v, pane at %q, window told %q", m, w.url, moved)
	}
	if m := events[2]; m["type"] != "dialog" || m["kind"] != "confirm" || m["message"] != "Sure?" || m["handled"] != "dismissed" {
		t.Errorf("dialog %v", m)
	}
}

// capture pictures the viewport, or a rectangle of it in CSS pixels, at
// the scale asked for, from the engine's picture at device pixels.
func TestScriptedCapture(t *testing.T) {
	// 200×100 device pixels of a viewport 100 CSS pixels wide: red at
	// the left, blue at the right.
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := range 100 {
		for x := range 200 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 100 {
				c = color.RGBA{0, 0, 255, 255}
			}
			img.Set(x, y, c)
		}
	}
	var shot bytes.Buffer
	png.Encode(&shot, img)
	e := &fakeEngine{answer: func(string) (any, error) { return 100.0, nil }}
	w, _ := scriptedPane(e)
	w.scripted.capture = func() ([]byte, error) { return shot.Bytes(), nil }
	picture := func(op string) (image.Image, map[string]any) {
		t.Helper()
		v, err := w.op("capture", json.RawMessage(op), true)
		if err != nil {
			t.Fatalf("capture %s: %v", op, err)
		}
		m := v.(map[string]any)
		b, _ := base64.StdEncoding.DecodeString(m["data"].(string))
		got, _, err := image.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("capture %s: %v", op, err)
		}
		return got, m
	}
	got, m := picture(`{}`)
	if b := got.Bounds(); b.Dx() != 100 || b.Dy() != 50 || m["width"] != 100 || m["mime"] != "image/png" {
		t.Errorf("the viewport at scale 1: %v, %v", b, m)
	}
	got, m = picture(`{"rect":{"x":60,"y":10,"width":20,"height":20},"scale":2,"format":"jpeg"}`)
	if b := got.Bounds(); b.Dx() != 40 || b.Dy() != 40 || m["mime"] != "image/jpeg" {
		t.Errorf("a rectangle at scale 2: %v, %v", b, m)
	}
	if r, _, b, _ := got.At(20, 20).RGBA(); b < 0xc000 || r > 0x4000 {
		t.Errorf("the rectangle right of the middle is not blue: %v", got.At(20, 20))
	}
	if _, err := w.op("capture", json.RawMessage(`{"full":true}`), true); kindOf(err) != "unsupported" {
		t.Errorf("the whole page: %v", err)
	}
}

// What the engine has no way to do answers unsupported, which omp reports
// rather than retrying.
func TestScriptedUnsupported(t *testing.T) {
	e := &fakeEngine{pdfErr: errors.ErrUnsupported}
	w, _ := scriptedPane(e)
	for _, c := range []struct{ op, raw string }{
		{"files", `{"paths":["/tmp/a.txt"]}`},
		{"media", `{"value":"print"}`},
		{"appearance", `{"value":"dark"}`},
		{"pdf", `{}`},
	} {
		if _, err := w.op(c.op, json.RawMessage(c.raw), true); kindOf(err) != "unsupported" {
			t.Errorf("%s %s: %v, want unsupported", c.op, c.raw, err)
		}
	}
	if _, err := w.op("media", json.RawMessage(`{"value":""}`), true); err != nil {
		t.Errorf("no media emulation, as there is none: %v", err)
	}
}

// input refuses what isn't an event before it reaches the page.
func TestScriptedInputInvalid(t *testing.T) {
	e := &fakeEngine{}
	w, _ := scriptedPane(e)
	for _, raw := range []string{
		`{"events":[{"type":"mouse","action":"press","x":1,"y":1}]}`,
		`{"events":[{"type":"key","action":"tap","key":"a"}]}`,
		`{"events":[{"type":"touch"}]}`,
	} {
		if _, err := w.op("input", json.RawMessage(raw), true); kindOf(err) != "invalid" {
			t.Errorf("%s: %v, want invalid", raw, err)
		}
	}
	if e.evals != 0 {
		t.Errorf("%d evals for input refused", e.evals)
	}
	if _, err := w.op("input", json.RawMessage(`{"events":[{"type":"mouse","action":"down","x":1,"y":1},{"type":"text","text":"hi"}]}`), true); err != nil || e.evals != 1 {
		t.Errorf("good input: %v, %d evals", err, e.evals)
	}
}

// The content rules of allow let through what allowedURL allows, which
// stops the navigations: the hosts, their subdomains, and URLs without a
// host. The rules' patterns are WebKit's, which these are as Go reads
// them.
func TestAllowRules(t *testing.T) {
	hosts := []string{"example.com", "*.docs.dev"}
	var rules []struct {
		Trigger struct {
			Filter string `json:"url-filter"`
		} `json:"trigger"`
		Action struct {
			Type string `json:"type"`
		} `json:"action"`
	}
	if err := json.Unmarshal([]byte(allowRules(hosts)), &rules); err != nil {
		t.Fatal(err)
	}
	blocked := func(u string) bool {
		b := false
		for _, r := range rules {
			if regexp.MustCompile("(?i)" + r.Trigger.Filter).MatchString(u) {
				b = r.Action.Type == "block"
			}
		}
		return b
	}
	for _, u := range []string{
		"https://example.com/a", "https://www.example.com/", "https://notexample.com/", "https://example.com.evil.net/",
		"https://api.docs.dev/x", "https://docs.dev/", "http://other.org/", "wss://example.com:8443/socket", "wss://other.org/",
		"data:text/html,hi", "about:blank", "blob:https://other.org/1",
	} {
		if blocked(u) == allowedURL(hosts, u) {
			t.Errorf("%s: blocked %v, but allowedURL says %v", u, blocked(u), allowedURL(hosts, u))
		}
	}
}
