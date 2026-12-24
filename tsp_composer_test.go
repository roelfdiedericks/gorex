package main

import (
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A marker in the terminal's input queue makes both positive and negative
// byte assertions deterministic. None of the generated inputs contains NUL.
type tspFieldConn struct {
	recConn
	written chan struct{}
	closed  chan struct{}
}

func (c *tspFieldConn) Read([]byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *tspFieldConn) Close() error {
	close(c.closed)
	return nil
}

func (c *tspFieldConn) Write(b []byte) (int, error) {
	if len(b) == 1 && b[0] == 0 {
		c.written <- struct{}{}
		return 1, nil
	}
	return c.recConn.Write(b)
}

type tspFieldFixture struct {
	a             *App
	p             *Pane
	sf            *rex.Surface
	key           tspViewKey
	term          *terminal.Terminal
	conn          *tspFieldConn
	tt            *ui.Tester
	events        func() []map[string]any
	selectNext    *[2]int
	anchor, caret int
}

func tspTestField(t *testing.T, kind string, props map[string]any, composer bool) *tspFieldFixture {
	t.Helper()
	a := &App{eff: builtin, tspFieldBare: composer, hostLabel: "test"}
	p := &Pane{stream: new(rex.Stream)}
	conn := &tspFieldConn{written: make(chan struct{}, 1), closed: make(chan struct{})}
	term, err := terminal.New(terminal.Options{Conn: conn, OnPasteStatus: func(pr terminal.PasteProgress) {
		a.post(func() { a.tspPasteStatus(p, pr.Status) })
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	term.Feed([]byte("\x1b[?2004h"))
	p.term = term
	n := &rex.TSPNode{ID: "input", Kind: kind, Props: props}
	sf := &rex.Surface{ID: "screen", Image: 7, Root: n}
	v := &tspFieldFixture{a: a, p: p, sf: sf, key: tspViewKey{sf.ID, sf.Image, n.ID}, term: term, conn: conn, events: tspTestEvents(a, p, sf)}
	if kind == "picker" {
		v.key.node += "#query"
	}
	k := &colors{}
	v.tt = ui.NewTester(func(c *ui.Context) {
		a.services = c.Services()
		ui.Column(c).Fill().Children(func() {
			field := sf.Root
			if kind == "picker" {
				field = &rex.TSPNode{ID: v.key.node, Kind: "input", Props: map[string]any{"text": field.Props["query"]}}
			}
			el := a.tspField(c, c.Key("field"), k, nil, p, sf, field, kind == "editor").AutoFocus()
			if pos := v.selectNext; pos != nil {
				el.SetTextSelection(pos[0], pos[1])
				v.selectNext = nil
			}
			v.anchor, v.caret = el.TextAnchorCaret()
		})
	}, 420, 180)
	v.tt.Frame()
	return v
}

func (v *tspFieldFixture) selectRange(anchor, caret int) {
	v.selectNext = &[2]int{anchor, caret}
	v.tt.Frame()
}

func (v *tspFieldFixture) echo(text string, cursor int) {
	n := v.sf.Root
	n.Props["text"], n.Props["cursor"] = text, float64(cursor)
	n.Rev++
	v.p.sweepTSPViews()
	v.tt.Frame()
}

func (v *tspFieldFixture) take(t *testing.T) string {
	t.Helper()
	v.term.Send([]byte{0})
	select {
	case <-v.conn.written:
	case <-time.After(3 * time.Second):
		t.Fatal("terminal input queue stalled")
	}
	v.a.runPosted()
	v.conn.mu.Lock()
	defer v.conn.mu.Unlock()
	s := string(v.conn.out)
	v.conn.out = nil
	return s
}

func (v *tspFieldFixture) expect(t *testing.T, want string) {
	t.Helper()
	if got := v.take(t); got != want {
		t.Fatalf("wrong terminal output: got %d bytes, wanted %d", len(got), len(want))
	}
}

// A touch reader can change panes and scroll a transcript without
// typing into either the raw terminal or the draft.
func TestTSPComposerTouchFocus(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": ""}, true)
	a, p, sf := v.a, v.p, v.sf
	tab := &Tab{Focus: p}
	a.tabs = []*Tab{tab}
	input := sf.Root
	dock := &rex.TSPNode{ID: "dock", Kind: "col", Children: []*rex.TSPNode{input}}
	sf.Root = &rex.TSPNode{ID: "root", Kind: "col", Children: []*rex.TSPNode{dock}}
	v.events = tspTestEvents(a, p, sf)
	var raw, field bool
	tt := ui.NewTester(func(c *ui.Context) {
		a.frame++
		a.services = c.Services()
		host := ui.Column(c).Fill()
		host.Children(func() {
			tv := terminal.View(c, p.term).FillWidth().Height(100)
			a.terminalFocus(tab, p, host, tv, true)
			raw = tv.Focused()
			field = a.tspField(c, c.Key("draft"), colorsOf(c), tab, p, sf, input, true).Focused()
		})
	}, 420, 180)
	checkReading := func() {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if raw || field {
			t.Fatalf("reading activated a keyboard: terminal=%t composer=%t", raw, field)
		}
	}
	checkReading()
	tt.ClickAt(35, 108)
	tt.Type("a")
	if got := v.events(); len(got) != 1 || got[0]["ev"] != "edit" || got[0]["text"] != "a" {
		t.Fatalf("touch missed the composer: %v", got)
	}
	a.surfacePressed(tab, p)
	checkReading()
	sf.Root = &rex.TSPNode{ID: "root", Kind: "col", Children: []*rex.TSPNode{dock}}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	p.surfaces = p.mirror.List()
	checkReading()
	v.expect(t, "")
}

// A close and reopen between draws can leave the same number of surfaces
// and the same field ID. The mirror can also lead the new terminal anchor.
func TestTSPComposerReplacementFocus(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": ""}, true)
	a, p := v.a, v.p
	first := v.sf
	next := &rex.Surface{ID: first.ID, Image: first.Image + 1, Root: &rex.TSPNode{
		ID: first.Root.ID, Kind: "editor", Props: map[string]any{"text": ""},
	}}
	install := func(surfaces ...*rex.Surface) {
		p.mirror.Reset(&rex.SurfaceSet{Surfaces: surfaces})
		p.surfaces = p.mirror.List()
		p.sweepTSPViews()
	}
	focus := func(sf *rex.Surface) {
		a.queueTSPHints(p, []rex.SurfaceHint{{Op: "focus", SF: sf.ID, Image: sf.Image, ID: sf.Root.ID}})
	}
	var mounted []*rex.Surface
	var other string
	tt := ui.NewTester(func(c *ui.Context) {
		a.services = c.Services()
		host := ui.Column(c).Fill()
		host.Children(func() {
			ui.TextInput(c.Key("elsewhere"), &other).Label("Elsewhere").FillWidth().AutoFocus()
			// This terminal has not received either placement yet.
			a.surfaces(c, colorsOf(c), nil, p, host)
			for _, sf := range mounted {
				a.tspField(c, c.Key(sf.Image), colorsOf(c), nil, p, sf, sf.Root, true)
			}
		})
	}, 580, 260)
	focus(first)
	mounted = []*rex.Surface{first}
	tt.Frame()
	tt.Frame()
	if !p.composerFocused {
		t.Fatal("initial composer never acquired focus")
	}
	install(first, next)
	focus(next)
	for range tspHintFrames + 1 {
		tt.Frame() // same field id in the old image must not consume focus
	}
	install(next)
	mounted = []*rex.Surface{next}
	tt.Frame()
	tt.Type("z")
	got := v.events()
	if len(got) != 1 || got[0]["ev"] != "edit" || got[0]["text"] != "z" || first.Root.Props["text"] != "" {
		t.Fatalf("typing missed the replacement composer: %v", got)
	}
	if err := tt.Click("Elsewhere"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("x")
	if other != "x" || len(v.events()) != 1 {
		t.Fatal("an already applied focus op stole the next keystroke")
	}
	focus(next)
	next.Root = &rex.TSPNode{ID: next.Root.ID, Kind: "editor", Props: map[string]any{"text": ""}}
	install(next)
	tt.Frame()
	tt.Type("y")
	if other != "xy" || len(v.events()) != 1 {
		t.Fatal("a replacement node inherited the removed field's focus request")
	}
}

func TestTSPComposerCompletion(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": "look at @src/"}, true)
	overlay := &rex.TSPNode{ID: "complete", Kind: "overlay", Props: map[string]any{
		"role": "omp.autocomplete", "anchor": map[string]any{"caret": v.sf.Root.ID},
	}}
	layer := &rex.TSPNode{ID: "layer", Kind: "col", Children: []*rex.TSPNode{overlay}}
	v.sf.Root.Children = []*rex.TSPNode{layer}
	v.tt.Frame()
	v.tt.Key(0, ui.KeyEnter)
	v.expect(t, "\r")
	if len(v.events()) != 0 {
		t.Fatal("accepting a completion also edited or submitted the draft")
	}
	overlay.Props["hidden"] = true
	v.tt.Frame()
	v.tt.Key(0, ui.KeyEnter)
	v.expect(t, "")
	if got := v.events(); len(got) != 1 || got[0]["ev"] != "edit" || got[0]["text"] != "\n" {
		t.Fatal("a hidden completion still captured Enter")
	}
}

func TestTSPComposerMode(t *testing.T) {
	props := map[string]any{"text": "rename the flow budget test", "anchor": 7.0, "cursor": 18.0, "mode": "VISUAL"}
	v := tspTestField(t, "editor", props, true)
	selection := func(anchor, caret int) {
		t.Helper()
		if v.anchor != anchor || v.caret != caret {
			t.Fatalf("selection %d→%d, want %d→%d", v.anchor, v.caret, anchor, caret)
		}
	}
	selection(7, 18)
	if !v.tt.HasText("VISUAL") {
		t.Fatal("no visible mode label")
	}
	v.tt.TypeKey(0, ui.KeyH, "h")
	v.tt.Type("漢")
	v.tt.Key(0, ui.KeyLeft)
	v.tt.Key(0, ui.KeyBackspace)
	v.expect(t, "h漢\x1b[D\x7f")
	selection(7, 18)
	v.tt.SetClipboard(strings.Repeat("x", 2))
	v.tt.Command("paste")
	v.expect(t, "\x1b[200~xx\x1b[201~")
	selection(7, 18)
	props["anchor"] = 21.0
	v.tt.Frame()
	selection(21, 18)
	props["anchor"] = 5.0
	v.echo("a\U00010437bcd", 2) // cursor inside a surrogate pair
	selection(4, 1)
	delete(props, "anchor")
	v.tt.Frame()
	selection(1, 1)
	props["mode"] = "REPLACE"
	v.tt.Frame()
	v.tt.Compose("候", 1)
	v.expect(t, "")
	v.tt.Type("候補")
	v.expect(t, "候補")
	selection(1, 1)
	delete(props, "mode")
	v.tt.Frame()
	if v.tt.HasText("REPLACE") {
		t.Fatal("badge remained in insert mode")
	}
	v.selectRange(4, 1)
	props["placeholder"] = "updated"
	v.tt.Frame()
	selection(4, 1)
	if len(v.events()) != 0 || v.p.fields[v.key].text != props["text"] {
		t.Fatal("program input, selection or echo generated a native edit")
	}
}

func TestTSPComposerMouseSelection(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": "insert mode draft"}, true)
	r, active := v.tt.TextCaret()
	if !active {
		t.Fatal("insert mode did not activate the native text input")
	}
	y := r.Y + r.H/2
	v.tt.Press(1, y)
	v.tt.Move(380, y)
	v.tt.Release(380, y)
	anchor, caret := v.anchor, v.caret
	v.sf.Root.Props["placeholder"] = "new title"
	v.tt.Frame()
	if anchor == caret || anchor != v.anchor || caret != v.caret || len(v.events()) != 0 {
		t.Fatal("unrelated frame lost a mouse selection or reported it as an edit")
	}
	v.expect(t, "")
}

// Read the generated offer back as a program would. This checks the bytes
// before any CRLF conversion or protected-text detection by the recipient.
func TestTSPComposerPasteBoundaries(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{}, true)
	v.term.Feed([]byte("\x1b[?5522h"))
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	mime := enc("text/plain")
	for _, tc := range []struct{ name, clip string }{
		{"short", "q"},
		{"ten LF", strings.Repeat("x\n", 9) + "z"},
		{"eleven LF", strings.Repeat("x\n", 10) + "z"},
		{"ten CRLF", strings.Repeat("x\r\n", 9) + "z"},
		{"eleven CRLF", strings.Repeat("x\r\n", 10) + "z"},
		{"1000 UTF16", strings.Repeat("\U00010437", 500)},
		{"1001 UTF16", strings.Repeat("\U00010437", 500) + "z"},
		{"ten CRLF 1000 UTF16", strings.Repeat("\U00010437\r\n", 9) + strings.Repeat("z", 964)},
		{"eleven LF 1001 UTF16", strings.Repeat("\U00010437\n", 10) + strings.Repeat("z", 971)},
		{"protected shape", "postgresql://fixture:" + strings.Repeat("x", 12) + "@example.invalid/local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v.tt.SetClipboard(tc.clip)
			v.tt.Key(ui.Cmd, ui.KeyV)
			offer := v.take(t)
			_, after, found := strings.Cut(offer, ":pw=")
			pw, _, end := strings.Cut(after, "\x1b")
			if !found || !end || pw == "" || strings.Count(offer, enc("text/plain\n")) != 1 {
				t.Fatal("expected one text offer")
			}
			v.term.Feed([]byte("\x1b]5522;type=read:pw=" + pw + ":name=" + enc("Paste event") + ";" + mime + "\x1b\\"))
			reply := v.take(t)
			if strings.Count(reply, "status=DATA:") != 1 || !strings.Contains(reply, "status=DATA:mime="+mime+";"+enc(tc.clip)+"\x1b\\") {
				t.Fatal("offered text was altered or sent more than once")
			}
			v.tt.Frame()
			v.expect(t, "")
			if len(v.events()) != 0 || v.p.fields[v.key].text != "" {
				t.Fatal("paste also edited the native composer")
			}
		})
	}
}

func TestTSPComposerPastePosition(t *testing.T) {
	const draft = "a\U00010437b\ncd界e"
	for _, tc := range []struct {
		name                    string
		anchor, caret, from, to int
		after                   string
	}{
		{"reverse multiline", 6, 1, 1, 7, "a界e"},
		{"moved caret", 2, 2, 3, 3, draft},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := tspTestField(t, "editor", map[string]any{"text": draft}, true)
			v.selectRange(tc.anchor, tc.caret)
			clip := strings.Repeat("x\n", 10) + "\U00010437"
			v.tt.SetClipboard(clip)
			v.tt.Command("paste")
			v.expect(t, "")
			got := v.events()
			if len(got) != 1 || got[0]["sf"] != v.sf.ID || got[0]["id"] != v.key.node || got[0]["ev"] != "edit" ||
				got[0]["from"] != tc.from || got[0]["to"] != tc.to || got[0]["cursor"] != tc.from || got[0]["len"] != 9 || got[0]["text"] != "" {
				t.Fatal("wrong UTF-16 selection edit")
			}
			v.tt.SetClipboard("changed")
			v.tt.Advance(time.Second)
			v.tt.Frame()
			v.expect(t, "")
			v.echo(tc.after, tc.from)
			v.expect(t, "\x1b[200~"+clip+"\x1b[201~")
			v.echo(tc.after, tc.from)
			v.expect(t, "")
			if len(v.events()) != 1 || v.p.fields[v.key].text != tc.after || v.anchor != v.caret || v.caret != min(tc.anchor, tc.caret) {
				t.Fatal("duplicate edit, lost position or pasted into native widget")
			}
		})
	}
}

func TestTSPComposerPasteAfterTyping(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{}, true)
	first, release := make(chan struct{}), make(chan struct{})
	send := v.p.tspOut.send
	v.p.tspOut.send = func(x any) error {
		if x.(map[string]any)["text"] == "a" {
			close(first)
			<-release
		}
		return send(x)
	}
	v.tt.Type("a")
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("first edit never reached the ordered sender")
	}
	v.tt.Type("\U00010437")
	v.selectRange(0, 2)
	v.tt.SetClipboard(strings.Repeat("k", 1001))
	v.tt.Key(ui.Cmd, ui.KeyV)
	close(release)
	if got := v.events(); len(got) != 2 || got[0]["len"] != 0 || got[0]["cursor"] != 1 || got[1]["len"] != 1 || got[1]["cursor"] != 3 {
		t.Fatal("pending typing did not arrive first in UTF-16 order")
	}
	v.echo("", 0) // same as the eventual deletion, but not its echo
	v.echo("a", 1)
	v.expect(t, "")
	v.echo("a\U00010437", 3)
	if got := v.events(); len(got) != 3 || got[2]["len"] != 3 || got[2]["from"] != 0 || got[2]["to"] != 3 || got[2]["text"] != "" {
		t.Fatal("selection edit overtook typing or used a stale base")
	}
	v.expect(t, "")
	v.echo("", 0)
	v.expect(t, "\x1b[200~"+strings.Repeat("k", 1001)+"\x1b[201~")
}

func TestTSPComposerPasteAborted(t *testing.T) {
	for _, reason := range []string{"timeout", "failure", "cursor", "conflict", "typing", "mode", "hidden", "closed", "no listen", "detached", "replaced"} {
		t.Run(reason, func(t *testing.T) {
			v := tspTestField(t, "editor", map[string]any{"text": "abc"}, true)
			v.selectRange(2, 1)
			if reason == "failure" {
				v.p.tspOut.send = func(any) error { return errors.New("refused") }
			}
			v.tt.SetClipboard(strings.Repeat("x", 17))
			v.tt.Command("paste")
			v.events()
			switch reason {
			case "timeout":
				v.tt.Advance(tspPasteWait + time.Millisecond)
			case "failure":
				v.tt.Frame()
			case "cursor":
				v.echo("ac", 2)
			case "conflict":
				v.echo("other", 1)
			case "typing":
				v.tt.Type("d")
				v.events()
			case "mode":
				v.sf.Root.Props["mode"] = "VISUAL"
			case "hidden":
				v.sf.Root.Props["hidden"] = true
			case "closed":
				v.p.surfaces[0].Closed = true
			case "no listen":
				v.p.surfaces[0].NoListen = true
			case "detached":
				v.p.stream = new(rex.Stream)
			case "replaced":
				v.sf.Root = &rex.TSPNode{ID: v.key.node, Kind: "editor", Props: map[string]any{}}
				v.p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{v.sf}})
			}
			if reason == "timeout" || reason == "failure" {
				if v.p.fields[v.key].text != "abc" || v.anchor != 2 || v.caret != 1 || len(v.a.toastQueue) == 0 {
					t.Fatal("lost the original draft, selection or error feedback")
				}
			}
			v.echo("ac", 1)
			v.tt.Frame()
			v.expect(t, "")
			if v.p.tspPaste != nil {
				t.Fatal("stale paste survived cancellation")
			}
			if (reason == "failure" || reason == "timeout") && v.p.fields[v.key].text != "abc" {
				t.Fatal("late reply erased a recovered draft")
			}
		})
	}
}

func TestTSPComposerPasteEarlyEcho(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": "abc"}, true)
	started, release := make(chan struct{}), make(chan struct{})
	v.p.tspOut.send = func(any) error {
		close(started)
		<-release
		return errors.New("not delivered")
	}
	v.selectRange(2, 1)
	v.tt.SetClipboard(strings.Repeat("k", 4))
	v.tt.Command("paste")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no selection edit to acknowledge")
	}
	// A matching frame can arrive before the write result. It is
	// insufficient evidence if the program never got our edit.
	v.echo("ac", 1)
	before := v.take(t)
	close(release)
	v.events()
	v.tt.Frame()
	v.expect(t, "")
	if before != "" || v.p.fields[v.key].text != "abc" || v.p.tspPaste != nil {
		t.Fatal("early reply bypassed delivery failure or lost the selected draft")
	}
}

func TestTSPComposerInactivePaste(t *testing.T) {
	for _, reason := range []string{"closed", "no listen", "replaced", "detached", "readonly", "sheet"} {
		t.Run(reason, func(t *testing.T) {
			v := tspTestField(t, "editor", map[string]any{"text": "a"}, true)
			switch reason {
			case "closed":
				v.p.surfaces[0].Closed = true
			case "no listen":
				v.p.surfaces[0].NoListen = true
			case "replaced":
				other := *v.sf
				other.Root = &rex.TSPNode{ID: v.key.node, Kind: "editor"}
				v.p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{&other}})
			case "detached":
				v.p.stream = new(rex.Stream)
			case "readonly":
				v.sf.Root.Props["readonly"] = true
			case "sheet":
				v.p.surfaces = append(v.p.surfaces, rex.Surface{ID: "other", Mode: "screen"})
			}
			v.tt.SetClipboard(strings.Repeat("k", 3))
			v.tt.Command("paste")
			v.tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte{1}))))
			v.tt.Command("paste")
			v.expect(t, "")
			if len(v.events()) != 0 || v.p.fields[v.key].text != "a" || v.p.tspPaste != nil {
				t.Fatal("an inactive field received clipboard input")
			}
		})
	}
}

func TestTSPComposerPasteNotTaken(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": "abc"}, true)
	v.term.Feed([]byte("\x1b[?5522h"))
	v.selectRange(2, 1)
	v.tt.SetClipboard(strings.Repeat("x", 3))
	v.tt.Command("paste")
	v.events()
	v.echo("ac", 1)
	if !strings.Contains(v.take(t), ":pw=") {
		t.Fatal("missing offer")
	}
	// Drive the terminal's five-second refusal notification directly.
	v.a.tspPasteStatus(v.p, terminal.PasteNotTaken)
	v.tt.Frame()
	if v.p.tspPaste != nil || v.p.fields[v.key].text != "abc" || v.anchor != 2 || v.caret != 1 {
		t.Fatal("refused paste did not restore the selected draft")
	}
	v.expect(t, "")
	if len(v.events()) != 1 {
		t.Fatal("refusal wrote a compensating edit")
	}
	v.tt.Type("d")
	if got := v.events(); len(got) != 2 || got[1]["from"] != 1 || got[1]["to"] != 1 || got[1]["len"] != 2 || got[1]["text"] != "d" {
		t.Fatal("new typing after refusal used the wrong program base")
	}
}

func TestTSPFieldAttachmentPaste(t *testing.T) {
	v := tspTestField(t, "editor", map[string]any{"text": "abc"}, true)
	v.selectRange(0, 2)
	v.tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte{1, 2, 3}))))
	v.tt.Command("paste")
	v.expect(t, "\x1b[200~\x1b[201~")
	if len(v.events()) != 0 || v.p.fields[v.key].text != "abc" || v.anchor != 0 || v.caret != 2 {
		t.Fatal("image paste replaced a native selection")
	}
}
