package main

import (
	"cmp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// A paragraph has three coordinate systems. SelectedTexts counts runes,
// TextLayout counts UTF-16 units, and the parser and editor use source bytes.
// Keep one run per literal stretch or indivisible replacement, not a copy of
// the document indexed by character. Hidden syntax is a gap between runs.
type tspDocRun struct {
	tspDocRange
	first, units int
	literal      bool
}

type tspDocLink struct {
	from, to    int // span indices
	dest, title string
	code        string // resolved anew as the host answers file lookups
	note        int
}

type tspDocText struct {
	tspDocRange
	kind     parser.Kind
	raw      string
	rev      uint32
	notes    bool
	base     ui.Span
	spans    []ui.Span
	links    []tspDocLink
	objects  map[int]markdown.InlineObject
	runs     []tspDocRun
	n, units int
	width    float32 // measured table cell

	shape  ui.TextShape
	layout *ui.TextLayout
	paint  []tspDocPaint
}

func (t *tspDocText) run(s string, start, end int, literal bool) {
	if s == "" {
		return
	}
	t.runs = append(t.runs, tspDocRun{tspDocRange{start, end}, t.n, t.units, literal})
	for _, r := range s {
		t.n++
		t.units++
		if r > 0xffff {
			t.units++
		}
	}
}

// At a shared visual edge use the left character for a selection's end,
// and the right one for its start. Thus selecting x in **x** quotes x,
// while a selection extending across it includes the intervening markup.
func (t *tspDocText) offset(src string, at int, end, units bool) int {
	n := t.n
	if units {
		n = t.units
	}
	if at >= n {
		return t.runs[len(t.runs)-1].end
	}
	if at <= 0 {
		return t.runs[0].start
	}
	k := sort.Search(len(t.runs), func(i int) bool {
		x := t.runs[i].first
		if units {
			x = t.runs[i].units
		}
		return x > at || end && x == at
	})
	r := t.runs[k-1]
	if units {
		at -= r.units
	} else {
		at -= r.first
	}
	if !r.literal {
		if end {
			return r.end
		}
		return r.start
	}
	s := src[r.start:r.end]
	if units {
		at = utf16ToRunes(s, at)
	}
	return r.start + runeByte(s, at)
}

// unitsAt is the inverse, snapping outwards for a partial entity or escape.
func (t *tspDocText) unitsAt(src string, pos int, end bool) int {
	i := sort.Search(len(t.runs), func(i int) bool { return t.runs[i].end > pos })
	if i == len(t.runs) {
		return t.units
	}
	r := t.runs[i]
	if pos <= r.start {
		return r.units
	}
	if r.literal {
		return r.units + utf16Len(src[r.start:pos])
	}
	if !end {
		return r.units
	}
	if i+1 < len(t.runs) {
		return t.runs[i+1].units
	}
	return t.units
}

// aligned walks the parser's bounded source interval, never searching the
// document for a rendered string. Text can combine many escapes and entities.
// Code instead keeps those literal and turns each line ending into one space.
func (t *tspDocText) aligned(d *parser.Document, block int, in parser.Inline) {
	src, s, a, z := d.Source(), in.Text, in.Start, in.End
	code := in.Kind == parser.Code
	cell := d.Block(block).Kind == parser.TableCell
	if code {
		for a < z && src[a] == '`' && src[z-1] == '`' {
			a++
			z--
		}
		if a < z && strings.Trim(s, " ") != "" && strings.IndexByte(" \r\n", src[a]) >= 0 && strings.IndexByte(" \r\n", src[z-1]) >= 0 {
			a = tspDocAfterBreak(d, block, a)
		}
	}
	if src[a:z] == s {
		t.run(s, a, z, true)
		return
	}
	start := a
	for a < z && len(s) > 0 {
		n, size := 0, 0
		switch {
		case src[a] == '\\' && a+1 < z && src[a+1] == s[0] && (cell && s[0] == '|' || !code && tspDocEscapable(s[0])):
			n, size = 2, 1
		case !code && src[a] == '&':
			if bytes, lit := parser.Entity(src[a:z]); bytes > 0 && strings.HasPrefix(s, lit) {
				n, size = bytes, len(lit)
			}
		case code && (src[a] == '\r' || src[a] == '\n'):
			n, size = tspDocAfterBreak(d, block, a)-a, 1
		}
		if n == 0 && src[a] == s[0] {
			a++
			s = s[1:]
			continue
		}
		t.run(src[start:a], start, a, true)
		if n == 0 {
			// A replacement such as a NUL normalized by the parser.
			_, n = utf8.DecodeRuneInString(src[a:z])
			_, size = utf8.DecodeRuneInString(s)
		}
		t.run(s[:size], a, a+n, false)
		a, s = a+n, s[size:]
		start = a
	}
	t.run(src[start:a], start, a, true)
	t.run(s, a, z, false)
}

func tspDocEscapable(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// A continuation of a quoted/list paragraph starts after its marker and
// indentation. A space removed at the start of a code span advances by one.
func tspDocAfterBreak(d *parser.Document, i, at int) int {
	if d.Source()[at] == ' ' {
		return at + 1
	}
	n := d.LineCount(i)
	k := sort.Search(n, func(k int) bool { _, start := d.Line(i, k); return start > at })
	if k == n {
		return at + 1
	}
	_, start := d.Line(i, k)
	return start
}

type tspDocReader struct {
	source string
	doc    *parser.Document
	blocks []*tspDocText
	ids    map[uint64]*tspDocText
	widths []float32
	window ui.Theme
	custom markdown.Theme
	theme  markdown.Theme
	down   tspDocHit
	click  tspDocHit
}

type tspDocHit struct {
	id uint64
	ui.Point
	clicks int
}

// Observe, don't handle: a handler on the paragraph would break native
// selection, including drags through links and into other blocks.
func (r *tspDocReader) observe(id uint64) func(ui.InputEvent) {
	return func(ev ui.InputEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			r.down = tspDocHit{id, ui.Point{X: ev.X, Y: ev.Y}, ev.Clicks}
		case ui.InputPointerUp:
			h := r.down
			r.down = tspDocHit{}
			dx, dy := ev.X-h.X, ev.Y-h.Y
			if !ev.Canceled && h.id == id && dx*dx+dy*dy <= 9 {
				r.click = h
			}
		}
	}
}

// The view still owns parsing, spacing, lists, quotes and navigation. Its
// Block hook supplies the exact document used for this frame. Only leaves
// need their own text IDs. Frame data never goes into the reader cache.
type tspDocFrame struct {
	*tspDocReader
	opts    *markdown.Options
	code    map[string]func(*ui.Context, *markdown.CodeBlockView)
	marks   []tspDocMark
	top     float32
	caret   int
	note    int
	numbers map[int]int
	changed bool
}

func (r *tspDocReader) draw(c *ui.Context, opts *markdown.Options, source string, marks []tspDocMark) (selection tspDocRange, caret int) {
	for i := range marks {
		marks[i].y, marks[i].clicked = -1, false
	}
	r.resolve(c, opts.Theme)
	root := ui.Column(c.Key(r)).Selectable().FillWidth()
	f := tspDocFrame{
		tspDocReader: r, opts: opts, code: opts.Code, marks: marks, top: root.LayoutBounds().Y,
		caret: -1, changed: source != r.source,
	}
	if f.changed {
		r.down, r.click = tspDocHit{}, tspDocHit{}
		r.source = source
		if source == "" {
			clear(r.blocks)
		}
	}
	if r.ids == nil {
		r.ids = make(map[uint64]*tspDocText)
	}
	clear(r.ids)
	block, code, share := opts.Block, opts.CodeBlock, opts.ShareSelection
	opts.Block, opts.Code, opts.CodeBlock, opts.ShareSelection = f.block, nil, f.codeBlock, true
	root.Children(func() { markdown.View(c, source, opts) })
	opts.Block, opts.Code, opts.CodeBlock, opts.ShareSelection = block, f.code, code, share
	r.click = tspDocHit{}
	root.CopyData(r.copyData)
	if !root.Selecting() && !f.changed {
		selection = r.selection(root.SelectedTexts())
	}
	copyMarkdown := func() {
		if s := r.selection(root.SelectedTexts()); s.end > s.start {
			md := []byte(source[s.start:s.end])
			c.Services().WriteClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, md), transfer.Bytes(transfer.Markdown, md))))
		}
	}
	root.ContextMenu(func(m *ui.Menu) {
		m.EditItems()
		if m.Item("Copy as Markdown").Chosen() {
			copyMarkdown()
		}
	})
	if root.FocusWithin() && root.Shortcut(ui.Cmd|ui.Shift, ui.KeyC) {
		copyMarkdown()
	}
	return selection, f.caret
}

func (r *tspDocReader) selection(parts []ui.SelectedText) (out tspDocRange) {
	for _, p := range parts {
		t := r.ids[p.ID]
		if t == nil || p.Start >= p.End || p.End > t.n {
			continue
		}
		a := t.offset(r.source, p.Start, false, false)
		z := t.offset(r.source, p.End, true, false)
		if out.end == 0 || a < out.start {
			out.start = a
		}
		out.end = max(out.end, z)
	}
	return out
}

func (r *tspDocReader) copyData(parts []ui.SelectedText) transfer.Data {
	var plain strings.Builder
	var prev *tspDocText
	for i, p := range parts {
		t := r.ids[p.ID]
		if i > 0 {
			switch {
			case t != nil && prev != nil && t.kind == parser.TableCell && prev.kind == parser.TableCell && prev.end <= t.start && !strings.ContainsAny(r.source[prev.end:t.start], "\r\n"):
				plain.WriteByte('\t')
			case t != nil && (t.kind == parser.TableCell || t == prev):
				plain.WriteByte('\n')
			default:
				plain.WriteString("\n\n")
			}
		}
		prev = t
		text := p.Text[runeByte(p.Text, p.Start):runeByte(p.Text, p.End)]
		if t == nil || len(t.objects) == 0 {
			plain.WriteString(text)
			continue
		}
		at := p.Start
		for _, ch := range text {
			if _, found := t.objects[at]; found {
				plain.WriteString(r.source[t.offset(r.source, at, false, false):t.offset(r.source, at+1, true, false)])
			} else {
				plain.WriteRune(ch)
			}
			at++
		}
	}
	s := r.selection(parts)
	md := r.source[s.start:s.end]
	d := parser.New(r.doc.Extensions())
	d.Set(md)
	return transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(plain.String())), transfer.Bytes(transfer.Markdown, []byte(md)), transfer.Bytes(transfer.HTML, []byte(`<meta charset="utf-8">`+d.HTML()))))
}

// Resolve the fields used by our leaves against the same defaults as View.
func (r *tspDocReader) resolve(c *ui.Context, custom *markdown.Theme) {
	var th markdown.Theme
	if custom != nil {
		th = *custom
	}
	if r.theme.FontSize != 0 && r.window == *c.Theme() && r.custom == th {
		return
	}
	r.window, r.custom = *c.Theme(), th
	d := markdown.DefaultTheme(&r.window)
	th.Font, th.CodeFont = cmp.Or(th.Font, d.Font), cmp.Or(th.CodeFont, d.CodeFont)
	th.FontSize, th.LineHeight = cmp.Or(th.FontSize, d.FontSize), cmp.Or(th.LineHeight, d.LineHeight)
	th.Text, th.Muted, th.Link = cmp.Or(th.Text, d.Text), cmp.Or(th.Muted, d.Muted), cmp.Or(th.Link, d.Link)
	th.Strong, th.StrongWeight = cmp.Or(th.Strong, th.Text), cmp.Or(th.StrongWeight, d.StrongWeight)
	th.Code, th.CodeBackground = cmp.Or(th.Code, th.Text), cmp.Or(th.CodeBackground, d.CodeBackground)
	th.CodeSize, th.CodeLineHeight = cmp.Or(th.CodeSize, d.CodeSize), cmp.Or(th.CodeLineHeight, d.CodeLineHeight)
	th.InlineCodeSize = cmp.Or(th.InlineCodeSize, th.CodeSize)
	th.CodeBlockBackground, th.CodeBlockBorder = cmp.Or(th.CodeBlockBackground, d.CodeBlockBackground), cmp.Or(th.CodeBlockBorder, d.CodeBlockBorder)
	th.CodeBlockRadius, th.CodeBlockPadding = cmp.Or(th.CodeBlockRadius, d.CodeBlockRadius), cmp.Or(th.CodeBlockPadding, d.CodeBlockPadding)
	th.CodeColors = cmp.Or(th.CodeColors, d.CodeColors)
	th.TableBorder, th.TableHeader = cmp.Or(th.TableBorder, d.TableBorder), cmp.Or(th.TableHeader, d.TableHeader)
	th.TableCellPadding, th.TableMaxColumn = cmp.Or(th.TableCellPadding, d.TableCellPadding), cmp.Or(th.TableMaxColumn, d.TableMaxColumn)
	th.Mark, th.Rule = cmp.Or(th.Mark, d.Mark), cmp.Or(th.Rule, d.Rule)
	for i, h := range d.Headings {
		x := &th.Headings[i]
		x.Weight, x.Size = cmp.Or(x.Weight, h.Weight), cmp.Or(x.Size, h.Size)
		if i == 5 {
			x.Color = cmp.Or(x.Color, th.Muted)
		} else {
			x.Color = cmp.Or(x.Color, th.Text)
		}
	}
	r.theme = th
	clear(r.blocks)
}

func (f *tspDocFrame) block(c *ui.Context, d *parser.Document, i int) bool {
	if f.doc != d {
		f.doc = d
		f.changed = true
		clear(f.blocks)
	}
	if len(f.blocks) > d.Len() {
		clear(f.blocks[d.Len():])
		f.blocks = f.blocks[:d.Len()]
	}
	if len(f.blocks) < d.Len() {
		f.blocks = append(f.blocks, make([]*tspDocText, d.Len()-len(f.blocks))...)
	}
	b := d.Block(i)
	switch b.Kind {
	case parser.Paragraph, parser.Heading:
		t := f.paragraph(i)
		el := f.show(c, t, ui.Start, true)
		if b.Kind == parser.Heading {
			el.Role(ui.RoleHeading).Level(b.Level)
			if f.theme.Headings[b.Level-1].Rule {
				el.BorderWidth(0, 0, 1, 0).BorderColor(f.theme.Rule).PaddingBottom(f.theme.FontSize * 0.3)
			}
		}
		if i == f.note {
			el.ScrollIntoView()
		}
	case parser.Table:
		f.table(c, i)
	case parser.MathBlock:
		if f.opts.Math == nil {
			f.show(c, f.lines(i), ui.Start, true)
		} else {
			f.object(c, b, func() { f.opts.Math(c, strings.TrimRight(d.Lines(i), "\n")) })
		}
	case parser.HTMLBlock:
		f.show(c, f.lines(i), ui.Start, true)
	case parser.ThematicBreak:
		f.object(c, b, func() { ui.Box(c).Height(1).Background(f.theme.Rule) })
	default:
		return false
	}
	return true
}

func (f *tspDocFrame) paragraph(i int) *tspDocText {
	d, th := f.doc, &f.theme
	b := d.Block(i)
	in := d.Inlines(i) // sets Revision, including changes to reference definitions
	base := ui.Span{Font: th.Font, Size: th.FontSize}
	if b.Kind == parser.Heading {
		h := th.Headings[b.Level-1]
		base.Size, base.Weight, base.Color = base.Size*h.Size, h.Weight, h.Color
	} else if b.Kind == parser.TableCell && d.Block(b.Parent).Header {
		base.Weight = th.StrongWeight
	} else if d.Block(b.Parent).Kind == parser.FootnoteDefinition {
		base.Size *= 0.875
	}
	if t := f.blocks[i]; t != nil && t.kind == b.Kind && t.rev == b.Revision() && t.base == base && !(f.changed && t.notes) {
		if !f.changed || t.raw == d.Source()[b.Start:b.End] {
			t.move(b.Start)
			return t
		}
	}
	t := &tspDocText{tspDocRange: tspDocRange{b.Start, b.End}, kind: b.Kind, raw: d.Source()[b.Start:b.End], rev: b.Revision(), base: base}
	f.blocks[i] = t
	var tags map[string]int
	var build func(int, int, ui.Span, bool)
	build = func(from, to int, style ui.Span, link bool) {
		for j := from; j < to; j = in[j].Next {
			n := in[j]
			sp := style
			switch n.Kind {
			case parser.Strong, parser.Emphasis, parser.Strikethrough, parser.Link:
				switch n.Kind {
				case parser.Strong:
					sp.Weight = th.StrongWeight
					if !link && sp.Color.A == 0 && th.Strong != th.Text {
						sp.Color = th.Strong
					}
				case parser.Emphasis:
					sp.Italic = true
				case parser.Strikethrough:
					sp.Strikethrough = true
				case parser.Link:
					sp.Color, sp.Weight = th.Link, max(sp.Weight, th.LinkWeight)
				}
				first := len(t.spans)
				build(j+1, n.Next, sp, link || n.Kind == parser.Link)
				if n.Kind == parser.Link && !link && len(t.spans) > first {
					t.links = append(t.links, tspDocLink{from: first, to: len(t.spans), dest: n.Dest, title: n.Title})
				}
				continue
			case parser.HTML:
				name, _, _ := strings.Cut(strings.ToLower(strings.Trim(n.Text, "<>/ \t\n")), " ")
				switch name {
				case "br":
					n.Text = "\n"
				case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del", "code", "kbd", "samp", "sub", "sup", "small", "mark":
					if tags == nil {
						tags = make(map[string]int)
					}
					if strings.HasPrefix(n.Text, "</") {
						tags[name] = max(0, tags[name]-1)
					} else if !strings.HasSuffix(n.Text, "/>") {
						tags[name]++
					}
					continue
				}
			}
			if tags != nil {
				if tags["strong"]+tags["b"] > 0 {
					sp.Weight = th.StrongWeight
				}
				sp.Italic = sp.Italic || tags["i"]+tags["em"] > 0
				sp.Strikethrough = sp.Strikethrough || tags["s"]+tags["strike"]+tags["del"] > 0
				sp.Underline = tags["u"]+tags["ins"] > 0
				if tags["sub"]+tags["sup"]+tags["small"] > 0 {
					sp.Size *= 0.75
				}
			}
			if n.Kind == parser.Code || tags["code"]+tags["kbd"]+tags["samp"] > 0 {
				sp.Font, sp.Size = th.CodeFont, sp.Size*th.InlineCodeSize
				sp.Background, sp.Radius = th.CodeBackground, max(3, sp.Size/4)
				if !link {
					sp.Color = th.Code
				}
			}
			if tags["mark"] > 0 {
				sp.Background = th.Mark
			}
			sp.Text = n.Text
			switch n.Kind {
			case parser.SoftBreak:
				sp.Text = " "
			case parser.LineBreak:
				sp.Text = "\n"
			case parser.Code:
				if !link {
					t.links = append(t.links, tspDocLink{from: len(t.spans), to: len(t.spans) + 1, code: sp.Text})
				}
			case parser.Image:
				sp.Text, sp.Color = "["+cmp.Or(parser.PlainText(in[j+1:n.Next]), "image")+"]", th.Muted
			case parser.Math:
				sp.Font, sp.Color = th.CodeFont, th.Muted
				if f.opts.InlineMath != nil {
					if obj, ok := f.opts.InlineMath(n.Text, sp.Size); ok && obj.Width > 0 {
						if t.objects == nil {
							t.objects = make(map[int]markdown.InlineObject)
						}
						t.objects[t.n] = obj
						sp = ui.Span{Text: "\ufffc", Size: sp.Size, ObjectWidth: obj.Width, ObjectHeight: obj.Height, ObjectDescent: obj.Depth}
					}
				}
			case parser.FootnoteRef:
				sp.Size, sp.Color = sp.Size*0.75, th.Link
				if ref, ok := d.Footnote(n.Text); ok {
					t.notes = true
					if f.numbers == nil {
						f.numbers = make(map[int]int)
						for k := 1; k < d.Len(); k++ {
							if d.Block(k).Kind == parser.FootnoteDefinition {
								if first, ok := d.Footnote(d.Block(k).Label()); ok && first == k {
									f.numbers[k] = len(f.numbers) + 1
								}
							}
						}
					}
					sp.Text = "[" + strconv.Itoa(f.numbers[ref]) + "]"
					if !link {
						t.links = append(t.links, tspDocLink{from: len(t.spans), to: len(t.spans) + 1, note: ref + 1})
					}
				}
			}
			t.spans = append(t.spans, sp)
			if n.Kind == parser.Text || n.Kind == parser.Code || n.Kind == parser.Mention || n.Kind == parser.Reference {
				t.aligned(d, i, n)
			} else {
				t.run(sp.Text, n.Start, n.End, d.Source()[n.Start:n.End] == sp.Text)
			}
		}
	}
	build(0, len(in), base, false)
	return t
}

// An edit earlier in the document shifts the offsets of an unchanged
// paragraph, but its line breaks, glyphs and hit geometry still apply.
func (t *tspDocText) move(start int) {
	if delta := start - t.start; delta != 0 {
		t.start, t.end = start, t.end+delta
		for j := range t.runs {
			t.runs[j].start += delta
			t.runs[j].end += delta
		}
		t.paint = nil
	}
}

// Each link remains a native inline child. The flattened spans, including
// inline formula metrics, are also exactly what we hand to the shaper.
func (f *tspDocFrame) show(c *ui.Context, t *tspDocText, align ui.Align, wrap bool) ui.Element {
	var el ui.Element
	if len(t.links) == 0 {
		el = ui.RichText(c, t.spans...)
	} else {
		el = ui.RichText(c).Children(func() {
			at := 0
			for _, l := range t.links {
				if l.code != "" {
					if f.opts.CodeLink == nil {
						continue
					}
					dest, ok := f.opts.CodeLink(l.code)
					if !ok || dest == "" {
						continue
					}
					l.dest = dest
				}
				if at < l.from {
					ui.RichText(c, t.spans[at:l.from]...)
				}
				link := ui.Link(c, "", "").TextColor(f.theme.Link)
				link.Children(func() { ui.RichText(c, t.spans[l.from:l.to]...) })
				if link.Clicked() {
					if l.note > 0 {
						f.note = l.note
					} else if f.opts.OnLink != nil {
						f.opts.OnLink(l.dest)
					}
				}
				if l.dest != "" && !strings.HasPrefix(l.dest, "#") {
					if menu := f.opts.LinkMenu; menu != nil {
						link.ContextMenu(func(m *ui.Menu) { menu(m, l.dest) })
					}
					link.Tooltip(cmp.Or(l.title, l.dest))
				}
				at = l.to
			}
			if at < len(t.spans) {
				ui.RichText(c, t.spans[at:]...)
			}
		})
	}
	if len(t.objects) > 0 {
		el.DrawObjects(func(p *ui.Painter, at int, box ui.Rect) {
			if draw := t.objects[at].Draw; draw != nil {
				draw(p, box)
			}
		})
	}
	el.TextAlign(align).PreserveSpaces()
	if !wrap {
		el.NoWrap()
	}
	id := el.ID()
	f.ids[id] = t
	el.ObserveInput(f.observe(id))
	double := f.click.id == id && f.click.clicks == 2
	if len(t.runs) == 0 || len(f.marks) == 0 && !double {
		return el
	}
	bounds := el.LayoutBounds()
	if bounds.W <= 0 || bounds.H <= 0 {
		if f.changed {
			c.Invalidate()
		}
		return el
	}
	shape := ui.TextShape{Width: bounds.W, Align: align, Direction: c.Direction()}
	font := ui.Font{Family: f.theme.Font, Size: f.theme.FontSize, LineHeight: f.theme.LineHeight}
	if t.kind == parser.CodeBlock {
		shape.Direction = ui.LeftToRight
		font.Family, font.Size, font.LineHeight = t.base.Font, t.base.Size, f.theme.CodeLineHeight
	}
	if !wrap {
		shape.Width = 0
	}
	// Shape lazily: an unmarked paragraph normally only needs the UI's
	// own layout, and a plain selection needs no geometry at all.
	layout := func() *ui.TextLayout {
		if t.layout == nil || t.shape != shape {
			t.layout = ui.ShapeRichTextWith(t.spans, font, shape)
			t.shape = shape
			t.paint = nil
		}
		return t.layout
	}
	if double {
		f.caret = t.offset(f.source, layout().IndexAt(f.click.Point), false, true)
	}
	count := 0
	for i := range f.marks {
		m := &f.marks[i]
		if !m.overlaps(t.tspDocRange) {
			continue
		}
		if count == 0 {
			layout()
		}
		if count == len(t.paint) {
			t.paint = append(t.paint, tspDocPaint{})
		}
		h := &t.paint[count]
		if h.quote != m.tspDocRange {
			h.quote = m.tspDocRange
			a, z := t.unitsAt(f.source, m.start, false), t.unitsAt(f.source, m.end, true)
			h.rects = nil
			if z > a {
				h.rects = t.layout.SelectionRects(ui.TextInputRange{Start: a, End: z})
			}
		}
		h.color = f.markColor(m)
		for _, rect := range h.rects {
			f.anchor(m, id, rect, bounds.Y)
		}
		count++
	}
	if count > 0 {
		paint := t.paint[:count]
		el.DrawOver(func(p *ui.Painter, box ui.Rect) {
			if box.W != bounds.W || box.Y != bounds.Y {
				p.AnimationFrame()
			}
			for _, h := range paint {
				if h.color.A > 0 {
					for _, rect := range h.rects {
						rect.X, rect.Y = box.X+rect.X, box.Y+rect.Y
						p.Fill(rect, h.color, 2)
					}
				}
			}
		})
	}
	return el
}

type tspDocPaint struct {
	quote tspDocRange
	rects []ui.Rect
	color ui.Color
}

func (m *tspDocMark) overlaps(block tspDocRange) bool {
	return m.end > m.start && m.start >= 0 && m.start < block.end && m.end > block.start
}

func (f *tspDocFrame) markColor(m *tspDocMark) ui.Color {
	if m.bubble {
		return ui.Color{}
	}
	if m.active {
		return f.theme.Link.Alpha(0.3)
	}
	return f.theme.Link.Alpha(0.15)
}

func (f *tspDocFrame) anchor(m *tspDocMark, id uint64, rect ui.Rect, top float32) {
	if y := top - f.top + rect.Y; m.y < 0 || y < m.y {
		m.y = y
	}
	if !m.bubble && f.click.id == id && f.click.clicks == 1 && rect.Contains(f.click.X, f.click.Y) {
		m.clicked = true
		f.click = tspDocHit{}
	}
}

// A diagram or display formula is one object. Its quote covers its source
// fence, including the language and delimiters; it has no text to search.
func (f *tspDocFrame) object(c *ui.Context, b *parser.Block, draw func()) {
	box := ui.Column(c).Children(draw)
	id := box.ID()
	box.ObserveInput(f.observe(id))
	if f.click.id == id && f.click.clicks == 2 {
		f.caret = b.Start
	}
	bounds := box.LayoutBounds()
	for i := range f.marks {
		m := &f.marks[i]
		if !m.overlaps(tspDocRange{b.Start, b.End}) {
			continue
		}
		if bounds.H <= 0 {
			if f.changed {
				c.Invalidate()
			}
			continue
		}
		f.anchor(m, id, ui.Rect{W: bounds.W, H: bounds.H}, bounds.Y)
		if !m.bubble {
			color := f.markColor(m)
			box.DrawOver(func(p *ui.Painter, rect ui.Rect) { p.Fill(rect, color, 2) })
		}
	}
}

func (f *tspDocFrame) codeBlock(c *ui.Context, b *markdown.CodeBlockView) {
	if draw := f.code[b.Language]; draw != nil {
		f.object(c, f.doc.Block(b.Index), func() { draw(c, b) })
		return
	}
	th := &f.theme
	pad := th.FontSize * th.CodeBlockPadding
	box := ui.Column(c).Direction(ui.LeftToRight).Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip()
	box.Role(ui.RoleGroup).Label("Code " + b.Language).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Padding(th.FontSize*0.35, th.FontSize*0.4, 0, pad).Children(func() {
			ui.Text(c, b.Language).FontSize(th.FontSize * 0.8).TextColor(th.Muted).Unselectable()
			ui.Spacer(c)
			b.CopyButton(c)
		})
		wrap := f.opts.WrapCode
		outer := ui.ScrollHorizontal
		if wrap {
			outer = ui.Column
		}
		outer(c).Font(th.CodeFont).FontSize(th.FontSize * th.CodeSize).LineHeight(th.CodeLineHeight).Children(func() {
			col := ui.Column(c).Padding(th.FontSize*0.25, pad, pad, pad)
			if !wrap {
				col.Shrink(0)
			}
			col.Children(func() { f.show(c, f.lines(b.Index), ui.Start, wrap) })
		})
	})
}

// Line supplies source positions even inside nested lists and quotes.
// A newline between displayed lines spans the original line end and any
// stripped prefix. Token boundaries do not split the source mapping.
func (f *tspDocFrame) lines(i int) *tspDocText {
	d, th := f.doc, &f.theme
	b := d.Block(i)
	if t := f.blocks[i]; t != nil && t.kind == b.Kind && (!f.changed || t.raw == d.Source()[b.Start:b.End]) {
		t.move(b.Start)
		return t
	}
	base := ui.Span{Font: th.CodeFont, Size: th.FontSize * th.CodeSize, Color: th.Muted}
	t := &tspDocText{tspDocRange: tspDocRange{b.Start, b.End}, kind: b.Kind, raw: d.Source()[b.Start:b.End], base: base}
	f.blocks[i] = t
	var tok editor.Tokenizer
	if b.Kind == parser.CodeBlock {
		base.Color = th.CodeColors.Text
		if lang := b.Language(); lang != "" {
			if l := editor.LanguageNamed(lang); l != nil {
				tok = l.Tokenizer
			}
		}
	}
	var state uint64
	var tokens []editor.Token
	prev := 0
	for k := range d.LineCount(i) {
		line, at := d.Line(i, k)
		pad := 0
		for pad < len(line) && line[pad] == ' ' && !strings.HasPrefix(d.Source()[at:], line[pad:]) {
			pad++
		}
		if k > 0 {
			t.spans = append(t.spans, ui.Span{Text: "\n"})
			t.run("\n", prev, at, false)
		}
		t.run(line[:pad], at, at, false)
		prev = at + len(line) - pad
		t.run(line[pad:], at, prev, true)
		first := 0
		if tok != nil {
			tokens, state = tok.Tokenize(line, state, tokens[:0])
			for _, token := range tokens {
				end := min(len(line), token.End)
				if end > first {
					sp := base
					sp.Text, sp.Color = line[first:end], th.CodeColors.TokenColor(token.Kind)
					style := th.CodeColors.Tokens[token.Kind]
					if style.Bold {
						sp.Weight = 600
					}
					sp.Italic = style.Italic
					t.spans = append(t.spans, sp)
					first = end
				}
			}
		}
		if first < len(line) {
			sp := base
			sp.Text = line[first:]
			t.spans = append(t.spans, sp)
		}
	}
	return t
}

// Table cells aren't passed individually to Options.Block. Keep the native
// table's sizing and horizontal scroll, with one mapped paragraph per cell.
func (f *tspDocFrame) table(c *ui.Context, i int) {
	d, th := f.doc, &f.theme
	align := d.Block(i).Align
	px, py := th.TableCellPadding[0]*th.FontSize, th.TableCellPadding[1]*th.FontSize
	if len(f.widths) < len(align) {
		f.widths = make([]float32, len(align))
	}
	widths := f.widths[:len(align)]
	clear(widths)
	for row := range d.Children(i) {
		col := 0
		for cell := range d.Children(row) {
			t := f.paragraph(cell)
			if t.width == 0 {
				t.width, _ = c.MeasureText(0, t.spans...)
			}
			widths[col] = max(widths[col], min(t.width, th.TableMaxColumn*th.FontSize)+2*px+1)
			col++
		}
	}
	ui.ScrollHorizontal(c).Children(func() {
		ui.Column(c).Role(ui.RoleTable).Shrink(0).Border(1, th.TableBorder).Radius(th.FontSize * 0.3).Clip().Children(func() {
			n := 0
			for row := range d.Children(i) {
				el := ui.Row(c).Role(ui.RoleRow).AlignItems(ui.Stretch)
				role := ui.RoleCell
				if d.Block(row).Header {
					role = ui.RoleColumnHeader
					el.Background(th.TableHeader)
				} else {
					el.BorderWidth(1, 0, 0, 0).BorderColor(th.TableBorder)
					if n%2 == 1 {
						el.Background(th.TableStripe)
					}
				}
				el.Children(func() {
					col := 0
					for cell := range d.Children(row) {
						box := ui.Column(c).Role(role).Width(widths[col]).Padding(py, px)
						if col > 0 {
							box.BorderWidth(0, 0, 0, 1).BorderColor(th.TableBorder)
						}
						a := ui.Start
						switch align[col] {
						case parser.AlignRight:
							a = ui.End
						case parser.AlignCenter:
							a = ui.Center
						}
						box.Children(func() { f.show(c, f.blocks[cell], a, true) })
						col++
					}
				})
				n++
			}
		})
	})
}
