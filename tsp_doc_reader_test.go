package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Select a rendered run and check both directions: a note made on it
// quotes the original Markdown, and that quote highlights the same run.
func TestTSPDocInlineSource(t *testing.T) {
	for _, tc := range []struct {
		source, prefix, selected, quote string
	}{
		{"**same** [*same*](https://example.org) same", "same ", "same", "same"},
		{"**same** [*same*](https://example.org) same", "sa", "me same s", "me** [*same*](https://example.org) s"},
		{"# 𐐀 x\\*y &amp; ` z `", "𐐀 x", "*", `\*`},
		{"# 𐐀 x\\*y &amp; ` z `", "𐐀 x*y ", "&", "&amp;"},
		{"# 𐐀 x\\*y &amp; ` z `", "𐐀 x*y & ", "z", "z"},
		{"a&#x1F600;&amp;b", "a", "\U0001f600&", "&#x1F600;&amp;"},
		{"a&#x1F600;&amp;b", "a\U0001f600&", "b", "b"},
		{"a\r\nb  \nc", "a", " b\nc", "\r\nb  \nc"},
		{"> `a\r\n> β`", "a ", "β", "β"},
		{"`` a`b ``", "a", "`b", "`b"},
		{"<b>alpha</b><br>omega", "alpha", "\nome", "<br>ome"},
		{"a | b\n---|---\nx\\|y | z", "x", "|y", `\|y`},
	} {
		d := parser.Parse(tc.source)
		r := tspDocReader{doc: d, blocks: make([]*tspDocText, d.Len())}
		f := tspDocFrame{tspDocReader: &r, opts: &markdown.Options{}}
		var para *tspDocText
		for i := 1; i < d.Len(); i++ {
			switch d.Block(i).Kind {
			case parser.Paragraph, parser.Heading, parser.TableCell:
				p := f.paragraph(i)
				var rendered strings.Builder
				for _, span := range p.spans {
					rendered.WriteString(span.Text)
				}
				if strings.HasPrefix(rendered.String(), tc.prefix+tc.selected) {
					para = p
				}
			}
		}
		if para == nil {
			t.Fatalf("%q: no rendered %q", tc.source, tc.prefix+tc.selected)
		}
		a := para.offset(tc.source, utf8.RuneCountInString(tc.prefix), false, false)
		z := para.offset(tc.source, utf8.RuneCountInString(tc.prefix+tc.selected), true, false)
		if got := tc.source[a:z]; got != tc.quote {
			t.Errorf("%q selecting %q: got %q, want %q", tc.source, tc.selected, got, tc.quote)
		}
		if tc.selected == "same" && a != strings.Index(tc.source, "[*")+2 {
			t.Errorf("selected wrong occurrence of %q at %d", tc.selected, a)
		}
		if para.unitsAt(tc.source, a, false) != utf16Len(tc.prefix) || para.unitsAt(tc.source, z, true) != utf16Len(tc.prefix+tc.selected) {
			t.Errorf("%q: highlight of %q does not cover the selection", tc.source, tc.quote)
		}
	}
}

func TestTSPDocReaderSelection(t *testing.T) {
	const src = "**first**\n\n_βlast_"
	marks := []tspDocMark{{tspDocRange: tspDocRange{2, 7}}, {tspDocRange: tspDocRange{12, len(src) - 1}, bubble: true}}
	var reader tspDocReader
	var selection tspDocRange
	tt := ui.NewTester(func(c *ui.Context) {
		selection, _ = reader.draw(c, &markdown.Options{}, src, marks)
	}, 460, 220)
	tt.Frame()
	if marks[0].y < 0 || marks[1].y <= marks[0].y {
		t.Fatalf("quote and bubble positions: %+v", marks)
	}
	tt.Press(1, marks[0].y+8)
	tt.Move(180, marks[1].y+8)
	tt.Release(180, marks[1].y+8)
	tt.Frame()
	if got := src[selection.start:selection.end]; got != "first**\n\n_βlast" {
		t.Fatalf("selection across blocks: %q (%+v)", got, selection)
	}
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "first\n\nβlast" {
		t.Errorf("plain copy: %q", got)
	}
}

func TestTSPDocReaderGeometry(t *testing.T) {
	src := "𐐀 **second** " + strings.Repeat("words ", 8) + "**second**"
	start := strings.LastIndex(src, "second")
	marks := []tspDocMark{{tspDocRange: tspDocRange{start, start + 6}}, {tspDocRange: tspDocRange{-1, -1}}}
	var reader tspDocReader
	width := float32(440)
	caret, clicks := -1, 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(width).Children(func() {
			_, hit := reader.draw(c, &markdown.Options{}, src, marks)
			if hit >= 0 {
				caret = hit
			}
			if marks[0].clicked {
				clicks++
			}
		})
	}, 480, 300)
	tt.Frame()
	y := marks[0].y
	width = 124
	tt.Frame()
	tt.Frame()
	if y < 0 || marks[0].y <= y || marks[1].y >= 0 {
		t.Fatalf("narrow layout: wide y %v, marks %+v", y, marks)
	}
	// The left edge of the last marked word is after a non-BMP rune and
	// multiple hidden delimiters. A hit must not edit the first match.
	box := reader.blocks[1].paint[0].rects[0]
	x, y := box.X+1, marks[0].y+box.H/2
	tt.ClickAt(x, y)
	if clicks != 1 || caret != -1 {
		t.Fatalf("single click gave %d highlight clicks and caret %d", clicks, caret)
	}
	tt.ClickAt(x, y)
	if caret != start {
		t.Fatalf("double click gave caret %d, want byte %d", caret, start)
	}
}

func TestTSPDocReaderDiagram(t *testing.T) {
	const src = "repeated\n\n```chart\nrepeated\n```"
	start := strings.LastIndex(src, "repeated")
	marks := []tspDocMark{{tspDocRange: tspDocRange{0, 8}}, {tspDocRange: tspDocRange{start, start + 8}}}
	var r tspDocReader
	opts := markdown.Options{Code: map[string]func(*ui.Context, *markdown.CodeBlockView){
		"chart": func(c *ui.Context, b *markdown.CodeBlockView) {
			ui.Box(c).Height(48).Background(c.Theme().Accent)
		},
	}}
	caret := -1
	tt := ui.NewTester(func(c *ui.Context) {
		if _, hit := r.draw(c, &opts, src, marks); hit >= 0 {
			caret = hit
		}
	}, 320, 160)
	tt.Frame()
	if marks[0].y < 0 || marks[1].y <= marks[0].y {
		t.Fatalf("diagram mapped to prose instead of fence: %+v", marks)
	}
	tt.ClickAt(10, marks[1].y+12)
	tt.ClickAt(10, marks[1].y+12)
	if caret != strings.Index(src, "```") {
		t.Fatalf("diagram caret %d is not at its opening fence", caret)
	}
}

func TestTSPDocReaderFence(t *testing.T) {
	const src = "> ```go\r\n> var a = 1\r\n> var b = 2\r\n> ```"
	var r tspDocReader
	tt := ui.NewTester(func(c *ui.Context) {
		r.draw(c, &markdown.Options{}, src, nil)
	}, 420, 200)
	tt.Frame()
	p := r.blocks[2]
	a := p.offset(src, len("var a = "), false, false)
	z := p.offset(src, len("var a = 1\nvar b"), true, false)
	if got := src[a:z]; got != "1\r\n> var b" {
		t.Errorf("quote spanning code lines: %q", got)
	}
}
