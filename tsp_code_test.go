package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func tspCodeNode(t *testing.T, text, props string) *rex.TSPNode {
	t.Helper()
	n := &rex.TSPNode{ID: "snippet", Kind: "code"}
	if err := json.Unmarshal([]byte(props), &n.Props); err != nil {
		t.Fatal(err)
	}
	n.Props["text"] = text
	return n
}

func TestTSPCodeGrep(t *testing.T) {
	for _, tc := range []struct {
		text, props string
		numbers     []int
	}{
		{"    let kind\n    match\nfn target", `{"numbers":true,"nums":[58,59,173],"marks":[{"line":58,"tone":"accent"},{"line":59,"tone":"accent"},{"line":173,"tone":"accent"}]}`, []int{58, 59, 173}},
		{"pub use\n    parse", `{"numbers":true,"nums":[31,88],"marks":[{"line":31},{"line":88}]}`, []int{31, 88}},
	} {
		lines := tspCodeLines(tspCodeNode(t, tc.text, tc.props), tc.text)
		if len(lines) != len(tc.numbers) {
			t.Fatalf("%q: got %d lines", tc.text, len(lines))
		}
		for i, l := range lines {
			if l.number != tc.numbers[i] || l.gap || !l.hit() || len(l.mark.ranges) != 0 {
				t.Errorf("Grep row %d: %+v", i, l)
			}
		}
	}
}

func TestTSPCodeNumbering(t *testing.T) {
	const text = "α\n\nend\n"
	for _, nums := range []string{`[1,3]`, `[1,3,5,5]`, `[1,3,5,2]`, `[1,3,5,7.5]`, `[1,3,5,"7"]`, `[-1,3,5,7]`, `[1,3,5,1e90]`} {
		n := tspCodeNode(t, text, `{"start":21,"preview":{"lines":1},"nums":`+nums+`,"marks":[{"line":23}]}`)
		lines := tspCodeLines(n, text)
		if len(lines) != 4 {
			t.Fatalf("%s: lost blank lines: %+v", nums, lines)
		}
		for i, want := range []string{"α", "", "end", ""} {
			l := lines[i]
			if l.number != 21+i || l.gap || (l.mark != nil) != (i == 2) || text[l.start:l.end] != want {
				t.Errorf("%s: line %d: %+v", nums, i, l)
			}
		}
	}
}

func TestTSPCodeMarks(t *testing.T) {
	const text = "/* start\né𐐀 end */\nreturn\nnext"
	n := tspCodeNode(t, text, `{"numbers":true,"nums":[10,12,50,80],"marks":[
		{"line":10,"heat":0.85},
		{"line":12,"ranges":[[3,6],[2,4],[2,6],[2,6],[0,0],[6,99],[7.5,8],[-1,1],[7],[0,1]]},
		{"line":50,"tone":"error","heat":1,"wash":[-1,0.47,1.5]},
		{"line":80,"wash":[0,0]}, {"line":1}, {"line":10.2}
	]}`)
	a := &App{eff: builtin, k: &lightColors}
	var v tspCodeView
	v.update(a, n, text, "go", "")
	for i, l := range v.lines {
		if l.mark == nil || l.gap != (i > 0) {
			t.Fatalf("row %d: missing mark or wrong gap: %+v", i, l)
		}
	}
	if m := v.lines[0].mark; m.tone != "" || !slices.Equal(m.wash, []float32{0.9}) {
		t.Errorf("heat only: %+v", m)
	}
	if m := v.lines[2].mark; m.tone != "error" || !slices.Equal(m.wash, []float32{0, 0.5, 1}) {
		t.Errorf("wash overrides heat: %+v", m)
	}
	if m := v.lines[3].mark; m.tone != "" || len(m.wash) != 0 {
		t.Errorf("zero wash: %+v", m)
	}
	// The range is on the continuation of a multiline comment, in bytes,
	// not code points, and must keep the comment's syntax on both sides.
	d := tspCodeDraw{a: a, k: a.k, v: &v, tokens: v.tokens}
	first, next := v.lines[0], v.lines[1]
	d.spans(first.start, first.end, nil, a.k.busy)
	sp := d.spans(next.start, next.end, next.mark.ranges, a.k.busy)
	if len(sp) != 3 || sp[0].Text != "é" || sp[1].Text != "𐐀" || sp[2].Text != " end */" {
		t.Fatalf("bad range split: %+v", sp)
	}
	for i, s := range sp {
		if s.Color != a.syntaxColor(a.k, "comment") || (s.Background != ui.Transparent) != (i == 1) {
			t.Errorf("comment piece %q: %+v", s.Text, s)
		}
	}
}

func tspCodeTester(t *testing.T, n *rex.TSPNode, width int) *ui.Tester {
	t.Helper()
	a, p := &App{eff: builtin}, &Pane{}
	sf := &rex.Surface{ID: "read", Image: 2, Root: n}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspCodeBlock(c, c.Key(n.ID), colorsOf(c), p, sf, n, n.Props["text"].(string))
	}, width, 500)
	tt.Frame()
	return tt
}

func TestTSPCodePreview(t *testing.T) {
	n := tspCodeNode(t, "one\ntwo\nthree", `{"numbers":true,"nums":[58,59,173],"preview":{"lines":2}}`)
	tt := tspCodeTester(t, n, 360)
	if !tt.HasText("58") || !tt.HasText("59") || tt.HasText("173") || tt.HasText("three") {
		t.Fatalf("preview renumbered or leaked hidden source: %q", tt.Texts())
	}
	// The gap before the third line consumes one drawn line too.
	if err := tt.Click("2 more lines"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("173") || !tt.HasText("…") || !tt.HasText("three") {
		t.Fatalf("expanded source: %q", tt.Texts())
	}
	n.Props["nums"] = []any{58.0, 59.0, 59.0}
	n.Rev++
	tt.Frame()
	if !tt.HasText("three") || tt.HasText("…") || tt.HasText("58") {
		t.Fatalf("bad late number did not invalidate the open source: %q", tt.Texts())
	}
	if err := tt.Click("Show less"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("three") || !tt.HasText("1 more line") {
		t.Fatalf("folded source: %q", tt.Texts())
	}
}

func TestTSPCodeWrappedCopy(t *testing.T) {
	const first = "    let result = compute_something_really_long(alpha, beta, gamma, delta, epsilon, zeta, eta, theta);"
	const last = "    return result"
	const src = first + "\n\n" + last
	n := tspCodeNode(t, src, `{"lang":"rust","wrap":true,"numbers":true,"nums":[58,59,173],"marks":[{"line":58,"ranges":[[8,14]]}]}`)
	tt := tspCodeTester(t, n, 260)
	box := func(label string) ui.Rect {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q in %q", label, tt.Texts())
		}
		return r
	}
	start, end := box(first), box(last)
	num, blank, gap, final := box("58"), box("59"), box("…"), box("173")
	if start.H < 2*num.H || start.Y != num.Y || start.X <= num.X || start.X+start.W > 260.5 ||
		blank.Y < start.Y+start.H-0.5 || gap.Y <= blank.Y || end.Y <= gap.Y || end.Y != final.Y || start.X != end.X {
		t.Fatalf("wrap, blank line or gap misplaced: start=%+v number=%+v blank=%+v gap=%+v final=%+v end=%+v", start, num, blank, gap, final, end)
	}
	tt.Press(start.X+0.5, start.Y+num.H/2)
	tt.Move(end.X+end.W-1, end.Y+end.H/2)
	tt.Release(end.X+end.W-1, end.Y+end.H/2)
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != src {
		t.Errorf("wrapped selection copied %q, want %q", got, src)
	}
}

func TestTSPCodeHorizontal(t *testing.T) {
	const prefix = "0123456789abcdef"
	const first = prefix + " first line that exceeds the entire width of the code block"
	const last = prefix + " second line, also much longer than the entire available width"
	const src = first + "\n" + last
	tt := tspCodeTester(t, tspCodeNode(t, src, `{"numbers":true,"start":34}`), 220)
	a, ok1 := tt.Find(first)
	b, ok2 := tt.Find(last)
	n, ok3 := tt.Find("34")
	m, ok4 := tt.Find("35")
	if !ok1 || !ok2 || !ok3 || !ok4 || n.Y != a.Y || m.Y != b.Y || a.X != b.X || n.X >= a.X {
		t.Fatalf("gutter and source rows differ: %+v %+v %+v %+v", a, b, n, m)
	}
	// Find reports the clipped rectangle, not the source's origin. At
	// the same viewport x both lines must expose the same later column.
	drag := func() string {
		tt.Press(a.X+12, a.Y+a.H/2)
		tt.Move(b.X+12, b.Y+b.H/2)
		tt.Release(b.X+12, b.Y+b.H/2)
		tt.Key(ui.Cmd, ui.KeyC)
		return tt.Clipboard()
	}
	before := drag()
	tt.Advance(time.Second) // a new drag, not a double-click selecting words
	tt.Scroll(a.X+12, a.Y+a.H/2, 50, 0)
	tt.Frame()
	after := drag()
	fixed, _ := tt.Find("34")
	start, end, ok := strings.Cut(after, "\n")
	if fixed.X != n.X || before == after || !ok || !strings.HasPrefix(prefix, end) || end+start != first {
		t.Errorf("horizontal scroll must move both rows and not the gutter: %q -> %q; %v -> %v", before, after, n, fixed)
	}
	tt.ClickAt(a.X+12, a.Y+a.H/2)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != src {
		t.Errorf("scrolled copy: %q", got)
	}
}

func TestTSPCodeStreamingCPP(t *testing.T) {
	src := strings.Repeat(tspCPPLine, 1050) + "/* open\ncontinu"
	n := tspCodeNode(t, src, `{"path":"motion.cpp","numbers":true,"wrap":true}`)
	a := &App{}
	var v tspCodeView
	v.update(a, n, src, "", "motion.cpp")
	for _, step := range []string{"ation", " */\n", "ret", "urn 2;", "\n\n", "auto x = 3;"} {
		src += step
		n.Rev++
		v.update(a, n, src, "", "motion.cpp")
		var full tspCodeView
		full.update(a, n, src, "", "motion.cpp")
		if !slices.Equal(v.lines, full.lines) || !slices.Equal(v.tokens, full.tokens) {
			t.Fatalf("append %q changed lexing or line breaks", step)
		}
		if step == "ation" && (len(v.tokens) == 0 || v.tokens[len(v.tokens)-1].class != "comment") {
			t.Fatal("lost multiline comment in a file over 64 KiB")
		}
	}
	// A non-prefix edit must not reuse an obsolete multiline state.
	n.Rev++
	v.update(a, n, "return 3;", "", "motion.cpp")
	if v.count != 1 || v.tokens[0].class != "kw" {
		t.Fatalf("edit retained the old file: %d lines, %v", v.count, v.tokens)
	}
}

func TestTSPCodePageSelection(t *testing.T) {
	for _, props := range []string{`{"path":"motion.cpp"}`, `{"path":"motion.cpp","numbers":true,"wrap":true}`} {
		src := strings.Repeat("int value;\n", tspCodePageLines-1) + "int first;\nint next;\nint last;"
		n := tspCodeNode(t, src, props)
		tt := tspCodeTester(t, n, 420)
		r, ok := tt.Find("int next;\nint last;")
		if !ok {
			r, ok = tt.Find("int next;")
		}
		if !ok {
			t.Fatalf("source after page break missing: %v", tt.Texts())
		}
		tt.Press(r.X+0.5, r.Y-9)
		tt.Move(r.X+40, r.Y+9)
		tt.Release(r.X+40, r.Y+9)
		tt.Key(ui.Cmd, ui.KeyC)
		before := tt.Clipboard()
		if !strings.HasPrefix(before, "int first;\nint") {
			t.Fatalf("copy across page break: %q", before)
		}
		n.Props["text"] = src + "\nint extra;"
		n.Rev++
		tt.Frame()
		tt.SetClipboard("cleared")
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != before {
			t.Fatalf("stream changed an existing selection: %q -> %q", before, got)
		}
	}
}

func TestTSPCodeLongLines(t *testing.T) {
	prefix := strings.Repeat("a", tspCodeLineBytes-1)
	line := prefix + "𐐀 hidden suffix"
	src := line + "\nkeep\n" + line
	for _, props := range []string{`{}`, `{"numbers":true,"start":7}`} {
		tt := tspCodeTester(t, tspCodeNode(t, src, props), 400)
		for _, s := range tt.Texts() {
			if !utf8.ValidString(s) || strings.Contains(s, "hidden suffix") {
				t.Fatalf("%s: invalid or unclipped line", props)
			}
		}
		visible := prefix + "…"
		if props == `{}` {
			visible += "\nkeep\n" + prefix + "…"
		}
		r, ok := tt.Find(visible)
		if !ok {
			t.Fatalf("%s: no rune-safe elision", props)
		}
		tt.ClickAt(r.X+5, r.Y+6)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != src {
			t.Errorf("%s: copied %d bytes, want the original %d", props, len(got), len(src))
		}
		if err := tt.Click("Show full lines"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("𐐀 hidden suffix") {
			t.Errorf("%s: expanding did not restore source", props)
		}
	}
}
