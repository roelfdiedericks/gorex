package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"gorex/internal/rex"
)

func TestTSPDiffPatches(t *testing.T) {
	var n rex.TSPNode
	if err := json.Unmarshal([]byte(`{"id":"d","k":"diff","p":{"hunks":[
		{"oldStart":12,"newStart":13,"lines":[" first","-before","+after","+extra"," last"]},
		{"oldStart":55,"newStart":57,"lines":["-old","\\ No newline at end of file","+new","\\ No newline at end of file"]}
	]}}`), &n); err != nil {
		t.Fatal(err)
	}
	files, ok := tspDiffPatches(&n)
	if !ok || len(files) != 1 || len(files[0].Hunks) != 2 {
		t.Fatalf("structured patch: %+v", files)
	}
	a, b := files[0].Hunks[0], files[0].Hunks[1]
	if a.OldStart != 12 || a.NewStart != 13 || a.OldLines != 3 || a.NewLines != 4 ||
		b.OldStart != 55 || b.NewStart != 57 || b.OldLines != 1 || b.NewLines != 1 || len(b.Lines) != 4 {
		t.Fatalf("wrong source locations or counts: %+v", files)
	}
	var d editor.DiffState
	d.SetPatch(files[0])
	if d.Old.String() != "first\nbefore\nlast\nold" || d.New.String() != "first\nafter\nextra\nlast\nnew" {
		t.Fatalf("old %q, new %q", d.Old.String(), d.New.String())
	}

	for _, tc := range []struct {
		text    string
		old, nw int
	}{
		{"-a\n-b\n+c\n context\n", 3, 2},
		{"+first\n+second", 0, 2},
		{"-only\n\\ No newline at end of file", 1, 0},
		{"@@ -0,0 +1,2 @@\r\n+new\r\n+\r\n", 0, 2},
		{"@@ -12,2 +11,0 @@\n-gone\n-forever", 2, 0},
	} {
		n.Props = map[string]any{"text": tc.text}
		files, ok := tspDiffPatches(&n)
		if !ok || len(files) != 1 || len(files[0].Hunks) != 1 {
			t.Fatalf("%q: %+v", tc.text, files)
		}
		h := files[0].Hunks[0]
		if h.OldLines != tc.old || h.NewLines != tc.nw || !strings.HasPrefix(tc.text, "@@") && (h.OldStart != 1 || h.NewStart != 1) {
			t.Errorf("%q: %+v", tc.text, h)
		}
	}
}

func TestTSPDiffInvalid(t *testing.T) {
	for _, text := range []string{
		"", "no diff here", "-before\nafter", "\\ No newline at end of file\n+x",
		"@@ -1 +1 @@\n-before\n", "@@ -1 +1 @@\n-before\n+after\n+extra",
		"@@ -1 +1 @@\n-before\n+after\n@@", "@@ -1,2 +1,2 @@\n one\n",
		"@@ -0 +1 @@\n bad", "@@ --4 +1 @@\n bad", "@@ -1 +1 @@\n good\n@@ -5 +5 @@\n-bad",
		"--- a/test\n+++ b/test\n", "--- a/test\n+++ b/test\n@@ -1 +1 @@\n ok\n--- a/other\n+++ b/other\n",
	} {
		if files, ok := tspDiffPatches(&rex.TSPNode{Props: map[string]any{"text": text}}); ok || len(files) != 0 {
			t.Errorf("showed a partial or fabricated patch for %q: %+v", text, files)
		}
	}
	for _, raw := range []string{
		`{"oldStart":1.5,"newStart":1,"lines":["+a"]}`,
		`{"oldStart":1,"lines":["+a"]}`,
		`{"oldStart":1,"newStart":1,"lines":["-a",false]}`,
		`{"oldStart":1,"newStart":1,"lines":["-a\n+b"]}`,
		`{"oldStart":1,"newStart":1,"lines":["+a","\\ bad"]}`,
	} {
		n := rex.TSPNode{}
		if err := json.Unmarshal([]byte(`{"hunks":[{"oldStart":1,"newStart":1,"lines":["+valid"]},`+raw+`]}`), &n.Props); err != nil {
			t.Fatal(err)
		}
		if files, ok := tspDiffPatches(&n); ok || len(files) != 0 {
			t.Errorf("ignored invalid hunk %s: %+v", raw, files)
		}
	}
}

type tspDiffTest struct {
	a     App
	p     Pane
	n     rex.TSPNode
	tt    *ui.Tester
	width float32
	paint []tspDiffPaint
}

type tspDiffPaint struct {
	y      float32
	layout editor.DiffLayout
	old    float64
	nw     float64
}

func newTSPDiffTest(text string, width float32) *tspDiffTest {
	x := &tspDiffTest{width: width, n: rex.TSPNode{ID: "d", Kind: "diff", Props: map[string]any{"text": text}}}
	x.a.eff = builtin
	x.a.eff.Editor.DiffLayout = "split"
	x.a.eff.Editor.DiffInline = "characters"
	sf := &rex.Surface{ID: "s", Image: 7}
	x.tt = ui.NewTester(func(c *ui.Context) {
		x.a.drawn++
		ui.Column(c).Width(x.width).Gap(0).Children(func() {
			x.a.tspDiffBlock(c, c.Key(x.n.ID), colorsOf(c), &x.p, sf, &x.n).Label("patch")
			// Tester.Frame settles invalidations internally. Observe each
			// paint after the viewer, not just the last settled geometry.
			ui.Box(c).FillWidth().Draw(func(_ *ui.Painter, r ui.Rect) {
				if v := x.p.tspDiffs[tspViewKey{"s", 7, "d"}]; len(v.files) != 0 {
					d := &v.files[0].diff
					x.paint = append(x.paint, tspDiffPaint{r.Y, d.Layout, d.LineTop(editor.DiffOld, 0), d.LineTop(editor.DiffNew, 0)})
				}
			}).Children(func() { ui.Text(c, "after patch") })
		})
	}, 1250, 1100)
	return x
}

func (x *tspDiffTest) draw() *tspDiffView {
	x.paint = x.paint[:0]
	x.n.Rev++
	x.tt.Frame()
	return x.p.tspDiffs[tspViewKey{"s", 7, "d"}]
}

func TestTSPDiffStreamAndResize(t *testing.T) {
	const partial = "@@ -1 +1 @@\n-before"
	x := newTSPDiffTest(partial, 1100)
	x.n.Props["stream"] = true
	if v := x.draw(); len(v.files) != 0 || !x.tt.HasText(partial) {
		t.Fatalf("unfinished patch not readable as supplied: %q", x.tt.Texts())
	}
	x.n.Props["text"] = partial + "\n+\treturn next(value)"
	x.n.Props["path"] = "sample.go"
	x.n.Props["lang"] = "rust"
	d := &x.draw().files[0].diff
	if d.Layout != editor.DiffUnified || d.New.Language() != editor.LanguageNamed("rust") || d.New.String() != "\treturn next(value)" {
		t.Fatalf("streamed layout %v, language %v, text %q", d.Layout, d.New.Language(), d.New.String())
	}
	old, nw := d.Old, d.New
	check := func(want editor.DiffLayout) {
		t.Helper()
		d := &x.draw().files[0].diff
		if d.Layout != want || d.Old != old || d.New != nw {
			t.Fatalf("width %v, props %+v: layout %v, want %v, replaced buffers: %v", x.width, x.n.Props, d.Layout, want, d.Old != old || d.New != nw)
		}
	}
	delete(x.n.Props, "stream")
	check(editor.DiffSplit)
	x.width = 235
	check(editor.DiffUnified)
	x.width = 1100
	check(editor.DiffSplit)
	x.a.eff.Editor.DiffLayout = "unified"
	check(editor.DiffUnified)
	x.width, x.n.Props["stream"], x.n.Props["mode"] = 235, true, "split"
	check(editor.DiffSplit)
	x.width, x.n.Props["mode"] = 1100, "unified"
	x.a.eff.Editor.DiffLayout = "split"
	delete(x.n.Props, "stream")
	delete(x.n.Props, "lang")
	check(editor.DiffUnified)
	if d.New.Language() != editor.LanguageFor("sample.go") {
		t.Error("removing lang did not restore the path's grammar")
	}
}

func TestTSPDiffStreamFrames(t *testing.T) {
	x := newTSPDiffTest("", 520)
	x.n.Props["stream"] = true
	x.n.Props["mode"] = "split"
	hunks := func(lines ...any) {
		x.n.Props["hunks"] = []any{map[string]any{"oldStart": 21., "newStart": 21., "lines": lines}}
	}
	x.n.Props["hunks"] = []any{}
	if v := x.draw(); len(v.files) != 0 || x.tt.HasText("[]") {
		t.Fatalf("empty preview showed %q", x.tt.Texts())
	}
	long := strings.Repeat("return value; ", 8)
	hunks("-old", "+"+long)
	f := x.draw().files[0]
	d := &f.diff
	d.SplitPercent = 42
	x.tt.Frame()
	x.tt.Frame()
	old, nw := d.Old, d.New
	hunks("-old", "+"+long+"more", "+second")
	if got := x.draw().files[0]; got != f || d.SplitPercent != 42 || d.Old != old || d.New != nw || d.New.String() != long+"more\nsecond" {
		t.Fatalf("lost viewer or text on append: split %v, new %q", d.SplitPercent, d.New.String())
	}
	footer, ok := x.tt.Find("after patch")
	if !ok || len(x.paint) == 0 || x.tt.FramePending() {
		t.Fatalf("append did not settle: %+v", x.paint)
	}
	for _, frame := range x.paint {
		if frame.y != footer.Y {
			t.Fatalf("append measured at a provisional width: %+v", x.paint)
		}
	}
	// A transient malformed frame must show what was received rather
	// than leave the old preview visible or accept a partial patch.
	hunks("+present", false)
	if v := x.draw(); len(v.files) != 0 || !x.tt.HasText(`"lines":["+present",false]`) {
		t.Fatalf("malformed preview: %q", x.tt.Texts())
	}
	hunks("-old", "+rewritten")
	if got := x.draw().files[0]; got != f || d.SplitPercent != 42 || d.New.String() != "rewritten" {
		t.Fatal("a rewritten preview lost its divider or retained stale content")
	}
	delete(x.n.Props, "mode")
	if x.draw().files[0].diff.Layout != editor.DiffUnified {
		t.Fatal("auto split before completion")
	}
	x.n.Props["hunks"] = []any{}
	if v := x.draw(); len(v.files) != 0 || x.tt.HasText("[]") {
		t.Fatalf("empty delta retained the previous result: %q", x.tt.Texts())
	}
	hunks("-old", "+done")
	delete(x.n.Props, "stream")
	if x.draw().files[0] != f || len(x.paint) == 0 || x.paint[0].layout != editor.DiffSplit {
		t.Fatalf("lost viewer or split on completion: %+v", x.paint)
	}
}

func TestTSPDiffStreamSelection(t *testing.T) {
	long := strings.Repeat("abcdefghij", 16)
	x := newTSPDiffTest("-"+long+"\n+"+long+"!\n tail", 520)
	x.n.Props["stream"], x.n.Props["mode"], x.n.Props["wrap"] = true, "split", false
	d := &x.draw().files[0].diff
	box, _ := x.tt.Find("patch")
	y := box.Y + float32(d.LineTop(editor.DiffNew, 0)) + 7
	x.tt.Scroll(box.X+box.W*0.75, y, 300, 0)
	x.tt.Frame()
	x.tt.Press(box.X+100, y)
	x.tt.Move(box.X+155, y)
	x.tt.Release(box.X+155, y)
	x.tt.Frame()
	pos := d.CursorPos()
	x.tt.Key(ui.Cmd, ui.KeyC)
	want := x.tt.Clipboard()
	if pos.Col < 24 || want == "" || len(want) >= len(long) {
		t.Fatalf("no scrolled selection: %+v, %q", pos, want)
	}
	x.n.Props["text"] = "-" + long + "\n+" + long + "!!\n+added\n tail"
	updated := &x.draw().files[0].diff
	x.tt.SetClipboard("")
	x.tt.Key(ui.Cmd, ui.KeyC)
	if updated.CursorPos() != pos || x.tt.Clipboard() != want || updated.New.Line(1) != "added" {
		t.Fatalf("append lost selection: %+v, copied %q", updated.CursorPos(), x.tt.Clipboard())
	}
	x.tt.ClickAt(box.X+155, y)
	x.tt.Frame()
	if updated.CursorPos() != pos {
		t.Fatalf("append scrolled the selected text away: caret %+v, want %+v", updated.CursorPos(), pos)
	}
}

func TestTSPDiffStreamPatchBeatsSimilarity(t *testing.T) {
	x := newTSPDiffTest("-kept\n+other", 640)
	x.n.Props["mode"] = "split"
	x.n.Props["stream"] = true
	x.draw()
	// A fresh comparison would treat the last line as context. The
	// program explicitly supplied a replacement, not a pure insertion.
	x.n.Props["text"] = "-kept\n+other\n+kept"
	d := &x.draw().files[0].diff
	if plus, minus := d.Stats(); plus != 2 || minus != 1 || d.LineTop(editor.DiffOld, 0) != d.LineTop(editor.DiffNew, 0) {
		t.Fatalf("append rematched the supplied patch: +%d -%d", plus, minus)
	}
}

func TestTSPDiffFallbackCopy(t *testing.T) {
	const broken = "@@ -1 +1 @@\n-before\n+after\n+unexpected"
	x := newTSPDiffTest(broken, 640)
	x.draw()
	box, ok := x.tt.Find(broken)
	if !ok {
		t.Fatalf("raw patch not shown: %q", x.tt.Texts())
	}
	x.tt.Press(box.X+1, box.Y+5)
	x.tt.Move(box.X+box.W-1, box.Y+box.H-5)
	x.tt.Release(box.X+box.W-1, box.Y+box.H-5)
	x.tt.Frame()
	x.tt.Key(ui.Cmd, ui.KeyC)
	if got := x.tt.Clipboard(); got != broken {
		t.Fatalf("copied %q instead of the whole raw patch", got)
	}
}

func TestTSPDiffAutoTabs(t *testing.T) {
	// Measure the boundary with spaces. A tab reaches the next column
	// stop (not one character or a fixed number of spaces after x).
	x := newTSPDiffTest("-a\n+x"+strings.Repeat(" ", 31)+"b", 800)
	need := x.draw().files[0].need
	x.n.Props["text"] = "-a\n+x"+strings.Repeat("\t", 8)+"b"
	x.width = 2*need - 2
	if d := &x.draw().files[0].diff; d.Layout != editor.DiffUnified {
		t.Fatal("auto split with a tabbed line wider than a side")
	}
	x.width = 2*need + 4
	if d := &x.draw().files[0].diff; d.Layout != editor.DiffSplit {
		t.Fatal("auto kept a fitting tabbed line unified")
	}
}

func TestTSPDiffEmptySide(t *testing.T) {
	for _, tc := range []struct {
		text string
		side editor.DiffSide
	}{
		{"@@ -0,0 +1,2 @@\n+first\n+last", editor.DiffNew},
		{"@@ -1,2 +0,0 @@\n-first\n-last", editor.DiffOld},
	} {
		x := newTSPDiffTest(tc.text, 640)
		x.n.Props["mode"] = "split"
		d := &x.draw().files[0].diff
		first, last := d.LineTop(tc.side, 0), d.LineTop(tc.side, 1)
		if first <= 0 || first >= last || last >= d.ViewportHeight() || d.LineTop(editor.DiffNew, d.New.LineCount()) != d.LineTop(editor.DiffOld, d.Old.LineCount()) {
			t.Errorf("%q: line tops %v, %v in height %v", tc.text, first, last, d.ViewportHeight())
		}
	}
}

func TestTSPDiffAdjacentEmptySides(t *testing.T) {
	x := newTSPDiffTest("@@ -1,1 +1,1 @@\n ctx\n@@ -10,1 +10,0 @@\n-drop()\n@@ -20,0 +20,1 @@\n+add()", 900)
	for _, mode := range []string{"split", "unified"} {
		x.n.Props["mode"] = mode
		x.draw()
		prev, prevOK := x.tt.Find("⋯ 8 unchanged lines")
		next, nextOK := x.tt.Find("⋯ 9 unchanged lines")
		// The deletion belongs between the separators, with a full line
		// of its own, not behind or above either one.
		if !prevOK || !nextOK || next.Y-prev.Y < 32+14 {
			t.Errorf("%s: no room for deletion between %+v and %+v", mode, prev, next)
		}
	}
}

func TestTSPDiffHunkLabels(t *testing.T) {
	// The three file positions and hunk lengths of omp-tool-edit-split.
	x := newTSPDiffTest("@@ -38,3 +38,5 @@ fn head_spans\n first\n-old\n+new\n+extra\n+more\n last\n"+
		"@@ -96,3 +98,3 @@ fn frame\n match\n-inline\n+Frame::Inline\n end\n"+
		"@@ -211,2 +213,3 @@ impl Kind\n settle\n+timer.stop();\n done", 900)
	x.n.Props["mode"] = "split"
	f := x.draw().files[0]
	h := f.patch.Hunks
	if len(h) != 3 || h[0].OldStart != 38 || h[0].NewStart != 38 || h[0].Section != "fn head_spans" {
		t.Fatalf("first hunk: %+v", h)
	}
	labels := strings.Join(x.tt.Texts(), "\n")
	if strings.Contains(labels, "@@") || !strings.Contains(labels, "55 unchanged lines") || !strings.Contains(labels, "112 unchanged lines") {
		t.Fatalf("hunk labels: %q", labels)
	}
	if added, deleted := f.diff.Stats(); added != 5 || deleted != 2 {
		t.Fatalf("+%d -%d: last hunk missing or miscounted", added, deleted)
	}
}

func TestTSPDiffMultipleFiles(t *testing.T) {
	const first = "diff --git a/a.go b/a.go\nindex 110..120 100644\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-a\n+b\n"
	const next = "--- a/b.rs\n+++ b/b.rs\n@@ -1 +1 @@\n-x\n+"
	x := newTSPDiffTest(first+next+"y", 700)
	files := x.draw().files
	if len(files) != 2 || files[0].diff.New.Language() != editor.LanguageNamed("go") || files[1].diff.New.Language() != editor.LanguageNamed("rust") {
		t.Fatalf("files not shown in their own languages: %v", x.tt.Texts())
	}
	keep := files[0].diff.New
	x.n.Props["text"] = first + next + "z"
	files = x.draw().files
	if files[0].diff.New != keep || files[1].diff.New.String() != "z" {
		t.Fatal("a change to the second file reset the first or left the old text visible")
	}
}

func TestTSPDiffSplitWrapAndScroll(t *testing.T) {
	long := strings.Repeat("abcde", 24)
	x := newTSPDiffTest("-"+long+"\n+"+long+"x\n+extra\n tail", 520)
	x.n.Props["mode"] = "split"
	d := &x.draw().files[0].diff
	check := func() float64 {
		t.Helper()
		total := d.LineTop(editor.DiffNew, d.New.LineCount())
		footer, ok := x.tt.Find("after patch")
		if !ok || total <= 0 || d.LineTop(editor.DiffOld, d.Old.LineCount()) != total ||
			d.ViewportHeight() < total || float64(footer.Y) < total || d.ScrollY() != 0 {
			t.Fatalf("height %v, viewport %v, scroll %v, footer %+v", total, d.ViewportHeight(), d.ScrollY(), footer)
		}
		if a, b := d.LineTop(editor.DiffOld, 1), d.LineTop(editor.DiffNew, 2); a != b || b <= d.LineTop(editor.DiffNew, 1) {
			t.Fatalf("tail not aligned below unpaired addition: %v and %v", a, b)
		}
		return total
	}
	wrapped := check()
	x.width = 1000
	x.draw()
	if wide := check(); wide >= wrapped {
		t.Fatalf("wider split did not reflow: %v vs %v", wide, wrapped)
	}
	x.width, x.n.Props["wrap"] = 520, false
	x.draw()
	if flat := check(); flat >= wrapped {
		t.Fatalf("wrap:false still wraps: %v vs %v", flat, wrapped)
	}
	// Scroll over the new half. The same x on the old half should now
	// hit text far past the start, even with the full height fitted.
	box, _ := x.tt.Find("patch")
	y := box.Y + float32(d.LineTop(editor.DiffNew, 0)) + 7
	x.tt.Scroll(box.X+box.W*0.75, y, 300, 0)
	x.tt.Frame()
	x.tt.ClickAt(box.X+100, y)
	x.tt.Frame()
	if pos := d.CursorPos(); d.ActiveSide() != editor.DiffOld || pos.Line != 0 || pos.Col < 24 {
		t.Fatalf("scroll on right did not move left: side %v, caret %+v", d.ActiveSide(), pos)
	}
}

func TestTSPDiffPairedEmphasis(t *testing.T) {
	const old, next = `return format("旧", red, total)`, `return format("新", blue, total)`
	for _, body := range []string{
		"-" + old + "\n+" + next + "\n+" + old,
		"-" + old + "\n-" + next + "\n+" + next,
	} {
		// A second change has an exact match below the first pair and
		// triggers realignment. Neither change may lose its emphasis.
		x := newTSPDiffTest(body+"\n context\n-oldName(1)\n+newName(2)\n+oldName(1)\n tail", 820)
		x.n.Props["mode"], x.n.Props["lang"] = "split", "go"
		x.a.eff.Editor.DiffInline = "words"
		check := func(b *editor.Buffer, line int, kind editor.TokenKind, want string) {
			t.Helper()
			lang := b.Language()
			if lang == nil || lang.Highlighter == nil {
				t.Fatalf("no positional emphasis on %q", b.Line(line))
			}
			h := lang.Highlighter(b.Snapshot(), func() {})
			h.Highlight(line, time.Second)
			s := b.Line(line)
			tokens, _ := h.Tokens(line, s, nil)
			var got []string
			keyword := false
			start := 0
			for _, tok := range tokens {
				if tok.Kind == kind {
					got = append(got, s[start:tok.End])
				}
				if tok.Kind == editor.TokenKeyword && s[start:tok.End] == "return" {
					keyword = true
				}
				start = tok.End
			}
			if strings.Join(got, "|") != want || line == 0 && !keyword {
				t.Errorf("emphasis on %q: %q, want %q, tokens %+v", s, got, want, tokens)
			}
		}
		d := &x.draw().files[0].diff
		check(d.Old, 0, editor.TokenDeleted, "旧|red")
		check(d.New, 0, editor.TokenInserted, "新|blue")
		check(d.Old, 1, editor.TokenDeleted, "")
		check(d.New, 1, editor.TokenInserted, "")
		last := d.New.LineCount() - 3
		check(d.New, last, editor.TokenInserted, "newName(2")
		check(d.New, last+1, editor.TokenInserted, "")
		x.a.eff.Editor.DiffInline = "characters"
		x.width = 365
		x.draw()
		check(d.New, last, editor.TokenInserted, "new|2")
		if d.LineTop(editor.DiffOld, d.Old.LineCount()-2) != d.LineTop(editor.DiffNew, last) {
			t.Fatal("wrap or character highlighting displaced the shorter side")
		}
		x.a.eff.Editor.DiffInline = "off"
		x.draw()
		if d.New.Language() != editor.LanguageNamed("go") || d.Inline != editor.DiffInlineNone {
			t.Fatal("turning emphasis off did not restore the source grammar")
		}
		x.a.eff.Editor.DiffInline = "words"
		x.n.Props["mode"] = "unified"
		x.draw()
		if d.New.Language() != editor.LanguageNamed("go") || d.Inline != editor.DiffInlineWordAlt {
			t.Fatal("unified view did not return to native highlighting")
		}
		x.n.Props["mode"] = "split"
		x.draw()
		check(d.New, last, editor.TokenInserted, "newName(2")
	}
}

func TestTSPDiffPositionalPairing(t *testing.T) {
	// The last row matches exactly: a similarity alignment would push
	// the one-line side down instead of leaving the last slot empty.
	for _, body := range []string{"-return x\n+unrelated\n+return x", "-unrelated\n-return x\n+return x"} {
		x := newTSPDiffTest("", 640)
		x.n.Props["text"], x.n.Props["mode"] = body+"\n tail", "split"
		x.draw()
		if len(x.paint) == 0 {
			t.Fatalf("%q: no diff painted", body)
		}
		for _, frame := range x.paint {
			if frame.layout != editor.DiffSplit || frame.old != frame.nw {
				t.Fatalf("%q: first pair moved: %+v", body, x.paint)
			}
		}
		x.n.Props["mode"] = "unified"
		if d := &x.draw().files[0].diff; d.Inline != editor.DiffInlineChar {
			t.Error("positional split suppressed inline emphasis in unified view")
		}
	}
}
