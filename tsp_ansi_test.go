package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A program's output keeps its colors and styles as runs: the palette's
// 16, the 256 and true color, bold, italic, underline, reverse; a reset
// goes back to the base style; other escapes are dropped.
func TestANSISpans(t *testing.T) {
	var pal [16]ui.Color
	for i := range pal {
		pal[i] = ui.Color{R: uint8(i), A: 255}
	}
	fg := ui.Color{R: 200, G: 200, B: 200, A: 255}
	bg := ui.Color{R: 10, G: 10, B: 10, A: 255}
	base := ui.Span{Size: 12, Color: fg}
	got := ansiSpans("a\x1b[1;31mred\x1b[0m b\x1b[38;5;196mx\x1b[38;2;1;2;3my\x1b[3;4mz\x1b[7mr\x1b[0m\x1b]8;;http://x\x07link\x1b]8;;\x1b\\\x1b[2Kend\r", base, &pal, bg)
	want := []ui.Span{
		{Text: "a", Size: 12, Color: fg},
		{Text: "red", Size: 12, Color: pal[1], Weight: 700},
		{Text: " b", Size: 12, Color: fg},
		{Text: "x", Size: 12, Color: ui.Color{R: 255, A: 255}},
		{Text: "y", Size: 12, Color: ui.Color{R: 1, G: 2, B: 3, A: 255}},
		{Text: "z", Size: 12, Color: ui.Color{R: 1, G: 2, B: 3, A: 255}, Italic: true, Underline: true},
		{Text: "r", Size: 12, Color: bg, Background: ui.Color{R: 1, G: 2, B: 3, A: 255}, Italic: true, Underline: true},
		{Text: "linkend", Size: 12, Color: fg},
	}
	if len(got) != len(want) {
		t.Fatalf("%d runs %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("run %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	// Lines split at the newlines inside runs.
	lines := ansiLines(ansiSpans("one\x1b[32mtwo\nthree\x1b[0m\n", base, &pal, bg))
	if len(lines) != 3 || len(lines[0]) != 2 || lines[1][0].Text != "three" || lines[1][0].Color != pal[2] || len(lines[2]) != 0 {
		t.Errorf("lines %+v", lines)
	}
}

func TestANSIStream(t *testing.T) {
	var v tspOutputView
	base := ui.Span{Font: "mono", Size: 12, Color: ui.Color{A: 255}}
	var pal [16]ui.Color
	pal[1] = ui.Color{R: 120, A: 255}
	source := ""
	write := func(chunk string) {
		source += chunk
		v.update(source, base, &pal, ui.Transparent)
	}
	write("start\n\n")
	write("second\n\x1b[3")
	write("1mred\n\x1b]8;;http://example.org\x1b")
	write("\\still red\x1b[0")
	write("m normal\n\n")
	lines := ansiLines(v.spans(v.count-2, v.count))
	if len(lines) != 2 || len(lines[0]) != 1 || len(lines[1]) != 2 ||
		lines[0][0].Text != "red" || lines[0][0].Color != pal[1] ||
		lines[1][0].Text != "still red" || lines[1][0].Color != pal[1] ||
		lines[1][1].Text != " normal" || lines[1][1].Color != base.Color {
		t.Fatalf("lost inherited style or leaked a partial escape: %+v", lines)
	}
	pal[1].R = 220
	write("")
	if got := v.spans(3, 4)[0].Color; got != pal[1] {
		t.Errorf("stale palette: %v", got)
	}
	write("end")
	var all strings.Builder
	for _, sp := range v.spans(0, v.count) {
		all.WriteString(sp.Text)
	}
	if got := all.String(); got != "start\n\nsecond\nred\nstill red normal\n\nend" {
		t.Errorf("expanded output %q", got)
	}
}

func TestANSITailSelection(t *testing.T) {
	a, p := &App{eff: builtin}, &Pane{}
	n := &rex.TSPNode{ID: "out", Kind: "ansi", Props: map[string]any{
		"follow": true, "preview": map[string]any{"lines": 3.0},
	}}
	sf := &rex.Surface{ID: "bash", Image: 1, Root: n}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	text := "one\ntwo\nthree"
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspANSI(c, c.Key(n.ID), colorsOf(c), p, sf, n, text)
	}, 400, 400)
	tt.Frame()
	r, ok := tt.Find("three")
	if !ok {
		t.Fatalf("missing last line: %q", tt.Texts())
	}
	tt.Press(r.X+0.5, r.Y+r.H/2)
	tt.Move(r.X+r.W-1, r.Y+r.H/2)
	tt.Release(r.X+r.W-1, r.Y+r.H/2)
	text += "\nfour\n"
	n.Rev++
	tt.Frame()
	if tt.HasText("one") || !tt.HasText("two") || !tt.HasText("Expand") || !tt.HasText("four") {
		t.Fatalf("preview after overflow: %q", tt.Texts())
	}
	// The sink also trims a line off the head, and the selection is now
	// on the faded line. It must still copy the originally selected text.
	text = "two\nthree\nfour\nfive\n"
	n.Rev++
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "three" {
		t.Errorf("tail append lost selection: %q", got)
	}
	if err := tt.Click("Expand"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("two\nthree\nfour\nfive") {
		t.Errorf("expanded rolling output: %q", tt.Texts())
	}
}

func TestANSIPreviewCopy(t *testing.T) {
	a, p := &App{eff: builtin}, &Pane{}
	n := &rex.TSPNode{ID: "out", Kind: "ansi", Props: map[string]any{}}
	sf := &rex.Surface{ID: "jobs", Image: 7, Root: n}
	text := "first\n\x1b[31mred\x1b[0m\n\nlast\n\n"
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspANSI(c, c.Key(n.ID), colorsOf(c), p, sf, n, text)
	}, 300, 300)
	for _, tc := range []struct{ prop, want string }{
		{"lines", "first\nred\n"},
		{"tail", "red\n\nlast"},
	} {
		n.Props["preview"] = map[string]any{tc.prop: 3.0}
		n.Rev++
		tt.Frame()
		r, ok := tt.Find("red")
		if !ok {
			t.Fatalf("missing colored line in %q", tt.Texts())
		}
		tt.ClickAt(r.X+2, r.Y+r.H/2)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != tc.want {
			t.Errorf("%s preview copied %q, want %q", tc.prop, got, tc.want)
		}
	}
}

func TestANSIBoundedFollow(t *testing.T) {
	a, p := &App{eff: builtin}, &Pane{}
	n := &rex.TSPNode{ID: "out", Kind: "ansi", Props: map[string]any{
		"follow": true, "max": map[string]any{"h": 100.0},
	}}
	sf := &rex.Surface{ID: "log", Image: 1, Root: n}
	text := strings.Repeat("log line\n", 30)
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspANSI(c, c.Key(n.ID), colorsOf(c), p, sf, n, text).MaxHeight(100)
	}, 360, 240)
	tt.Frame()
	scroll := &p.tspOutputs[tspViewKey{sf.ID, sf.Image, n.ID}].scroll
	if scroll.MaxY <= 0 || scroll.Y != scroll.MaxY {
		t.Fatalf("did not open at end: %v of %v", scroll.Y, scroll.MaxY)
	}
	tt.Scroll(50, 50, 0, -40)
	y, end := scroll.Y, scroll.MaxY
	text += "new line\n"
	n.Rev++
	tt.Frame()
	if y >= end || scroll.Y != y || scroll.MaxY <= end {
		t.Fatalf("scrolled-back log moved: %v/%v -> %v/%v", y, end, scroll.Y, scroll.MaxY)
	}
	tt.Scroll(50, 50, 0, 1000)
	text += "back at tail\n"
	n.Rev++
	tt.Frame()
	if scroll.Y != scroll.MaxY {
		t.Errorf("follow did not resume: %v of %v", scroll.Y, scroll.MaxY)
	}
}
