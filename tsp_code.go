package main

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

const tspCodeLineBytes = 4096

type tspCodeRange struct{ start, end int }

type tspCodeMark struct {
	tone   string
	wash   []float32
	ranges []tspCodeRange // absolute source bytes, sorted and disjoint
}

type tspCodeLine struct {
	start, end int // source bytes, excluding the newline
	number     int
	gap        bool // a gap row precedes this line
	mark       *tspCodeMark
}

func tspCodeCount(v any) (int, bool) {
	n, ok := v.(float64)
	if !ok || n < 0 || n >= float64(math.MaxInt) || float64(int(n)) != n {
		return 0, false
	}
	return int(n), true
}

// Number the entire source before applying a preview. Even a bad number
// beyond the preview invalidates the whole list, including its first row.
func tspCodeLines(n *rex.TSPNode, text string) []tspCodeLine {
	count := strings.Count(text, "\n") + 1
	start, ok := tspCodeCount(n.Props["start"])
	if !ok || start > math.MaxInt-(count-1) {
		start = 1
	}
	lines := make([]tspCodeLine, count)
	nums, _ := n.Props["nums"].([]any)
	each := len(nums) == count
	if each {
		for i, num := range nums {
			x, ok := tspCodeCount(num)
			if !ok || i > 0 && x <= lines[i-1].number {
				each = false
				break
			}
			lines[i].number = x
		}
	}
	pos := 0
	for i := range lines {
		l := &lines[i]
		if !each {
			l.number = start + i
		}
		l.start, l.end = pos, len(text)
		if i+1 < count {
			l.end = pos + strings.IndexByte(text[pos:], '\n')
		}
		pos = l.end + 1
	}
	marks, _ := n.Props["marks"].([]any)
	for _, raw := range marks {
		m, _ := raw.(map[string]any)
		num, ok := tspCodeCount(m["line"])
		if !ok {
			continue
		}
		i := sort.Search(count, func(i int) bool { return lines[i].number >= num })
		if i < count && lines[i].number == num {
			l := &lines[i]
			l.mark = tspCodeMarkFor(m, text[l.start:l.end], l.start)
		}
	}
	if each {
		for i := 1; i < count; i++ {
			prev, cur := &lines[i-1], &lines[i]
			cur.gap = cur.number != prev.number+1 && !(prev.hit() && cur.hit())
		}
	}
	return lines
}

func (l *tspCodeLine) hit() bool { return l.mark != nil && l.mark.tone == "accent" }

func tspCodeMarkFor(m map[string]any, line string, base int) *tspCodeMark {
	tone, toned := m["tone"].(string)
	heat, heated := m["heat"].(float64)
	scores, _ := m["wash"].([]any)
	if !elTones[tone] && (toned || !heated && len(scores) == 0) {
		tone = "accent"
	}
	mark := &tspCodeMark{tone: tone}
	level := func(x float64) float32 { return float32(math.Round(min(1, max(0, x))*10)) / 10 }
	if len(scores) != 0 {
		mark.wash = make([]float32, len(scores))
		for i, raw := range scores {
			x, _ := raw.(float64)
			mark.wash[i] = level(x)
		}
		if slices.Max(mark.wash) == 0 {
			mark.wash = nil
		}
	} else if h := level(heat); h > 0 {
		mark.wash = []float32{h}
	}
	// Tern's optional search ranges are bytes within this line. omp's
	// ordinary Grep marks have none: don't infer a range from the query.
	ranges, _ := m["ranges"].([]any)
	for _, raw := range ranges {
		pair, _ := raw.([]any)
		if len(pair) != 2 {
			continue
		}
		a, aok := tspCodeCount(pair[0])
		b, bok := tspCodeCount(pair[1])
		if !aok || !bok || b <= a || b > len(line) || !utf8.RuneStart(line[a]) || b < len(line) && !utf8.RuneStart(line[b]) {
			continue
		}
		mark.ranges = append(mark.ranges, tspCodeRange{base + a, base + b})
	}
	slices.SortFunc(mark.ranges, func(a, b tspCodeRange) int { return a.start - b.start })
	merged := mark.ranges[:0]
	for _, r := range mark.ranges {
		if n := len(merged); n > 0 && merged[n-1].end >= r.start {
			merged[n-1].end = max(merged[n-1].end, r.end)
		} else {
			merged = append(merged, r)
		}
	}
	mark.ranges = merged
	return mark
}

// Keep byte positions rather than substrings of old snapshots. An append
// changes just the unfinished source line and its lexer checkpoint.
type tspCodeView struct {
	node         *rex.TSPNode
	seen, rev    uint64
	text         string
	lines        []tspCodeLine
	decorated    bool
	simple       bool
	syntax       tspLexer
	tokens       []tspToken
	pages        []tspCodePage
	layout       tspCodeLayout
	cuts         []tspCodeRange
	count, limit int
	previewEnd   int
	matches      bool
	full         bool
	measuring    bool
	clamped      bool
	spans        []ui.Span
	offsets      map[uint64]int
}

func (v *tspCodeView) update(a *App, n *rex.TSPNode, text, lang, path string) {
	if v.node == n && v.rev == n.Rev && v.text == text {
		v.seen = a.drawn
		return
	}
	pv, _ := n.Props["preview"].(map[string]any)
	limit, _ := tspCodeCount(pv["lines"])
	marks, _ := n.Props["marks"].([]any)
	nums, _ := n.Props["nums"].([]any)
	simple := len(marks) == 0 && len(nums) == 0 && n.Props["start"] == nil
	decorated := n.Props["numbers"] == true || len(marks) > 0 || len(nums) > 0
	if n.Props["role"] == "omp.jobs.command" {
		lang, path = "", ""
	}
	first := 0
	if simple && v.simple && v.node == n && v.decorated == decorated && v.limit == limit &&
		v.syntax.lang == lang && v.syntax.path == path && strings.HasPrefix(text, v.text) {
		v.text, v.rev, v.seen = text, n.Rev, a.drawn
		first = len(v.lines) - 1
		start := v.lines[first].start
		v.lines, v.count = v.lines[:first], first
		if n := len(v.cuts); n > 0 && v.cuts[n-1].start >= start {
			v.cuts = v.cuts[:n-1]
		}
		for line := range strings.SplitSeq(text[start:], "\n") {
			end := start + len(line)
			v.lines = append(v.lines, tspCodeLine{start: start, end: end, number: v.count + 1})
			v.addLine(start, end)
			start = end + 1
		}
	} else {
		*v = tspCodeView{
			node: n, rev: n.Rev, seen: a.drawn, text: text, full: v.node == n && v.full,
			simple: simple, decorated: decorated, limit: limit, syntax: tspLexer{lang: lang, path: path},
			lines: tspCodeLines(n, text),
		}
		for i := range v.lines {
			l := &v.lines[i]
			if l.gap {
				v.count++
			}
			v.matches = v.matches || l.hit()
			v.addLine(l.start, l.end)
		}
	}
	if lang != "" || path != "" {
		v.tokenize(first)
	}
}

func (v *tspCodeView) addLine(start, end int) {
	v.count++
	if v.count == v.limit {
		v.previewEnd = end
	}
	if end-start > tspCodeLineBytes {
		at := start + tspCodeLineBytes
		for !utf8.RuneStart(v.text[at]) {
			at--
		}
		v.cuts = append(v.cuts, tspCodeRange{at, end})
	}
}

// Walk the same drawn rows in both columns. A gap takes a preview line
// but has no selectable paragraph of its own.
func (v *tspCodeView) rows(count int, draw func(int, *tspCodeLine, bool)) {
	for i := range v.lines {
		l := &v.lines[i]
		if l.gap {
			draw(2*i-1, l, true)
			count--
			if count == 0 {
				break
			}
		}
		draw(2*i, l, false)
		count--
		if count == 0 {
			break
		}
	}
}

// MyGo joins paragraphs with a newline. Only an elided paragraph needs a
// different copy: crossing its ellipsis includes the entire hidden suffix.
func (v *tspCodeView) copyData(parts []ui.SelectedText) transfer.Data {
	if len(parts) == 0 {
		return transfer.Data{}
	}
	offset := func(p ui.SelectedText, at int) int {
		base := v.offsets[p.ID]
		pos := base + runeByte(p.Text, at)
		for _, cut := range v.cuts {
			if cut.start >= pos {
				break
			}
			if cut.start >= base {
				pos += cut.end - cut.start - len("…")
			}
		}
		return pos
	}
	first, last := parts[0], parts[len(parts)-1]
	return transfer.TextData(v.text[offset(first, first.Start):offset(last, last.End)])
}

// The lexer, range and elision cursors move only forward, across lines.
// Paint is resolved each frame, so palette and font changes don't re-lex.
type tspCodeDraw struct {
	a         *App
	k         *colors
	v         *tspCodeView
	tokens    []tspToken
	cuts      []tspCodeRange
	inks      map[string]ui.Color
	size, h   float32
	gutter    float32
	numbers   bool
	wrap      bool
	shortened bool
}

func (d *tspCodeDraw) spans(start, end int, ranges []tspCodeRange, tint ui.Color) []ui.Span {
	v := d.v
	// Whole pages can be outside the viewport.
	for len(d.cuts) > 0 && d.cuts[0].end <= start {
		d.cuts = d.cuts[1:]
	}
	if len(d.tokens) > 0 && d.tokens[0].end <= start {
		i := sort.Search(len(d.tokens), func(i int) bool { return d.tokens[i].end > start })
		d.tokens = d.tokens[i:]
	}
	if len(d.tokens) == 0 && len(ranges) == 0 && (len(d.cuts) == 0 || d.cuts[0].start >= end) {
		return nil
	}
	from := len(v.spans)
	for pos := start; pos < end; {
		to := end
		if len(d.cuts) > 0 {
			cut := d.cuts[0]
			if pos == cut.start {
				v.spans = append(v.spans, ui.Span{Text: "…", Color: d.k.textMuted})
				d.cuts = d.cuts[1:]
				d.shortened = true
				pos = cut.end
				continue
			}
			to = min(to, cut.start)
		}
		for len(d.tokens) > 0 && d.tokens[0].end <= pos {
			d.tokens = d.tokens[1:]
		}
		ink, bg := d.k.text, ui.Transparent
		if len(d.tokens) > 0 {
			tok := d.tokens[0]
			to = min(to, tok.end)
			if tok.class != "" {
				var ok bool
				if ink, ok = d.inks[tok.class]; !ok {
					if d.inks == nil {
						d.inks = make(map[string]ui.Color)
					}
					ink = d.a.syntaxColor(d.k, tok.class)
					d.inks[tok.class] = ink
				}
			}
		}
		for len(ranges) != 0 && ranges[0].end <= pos {
			ranges = ranges[1:]
		}
		if len(ranges) != 0 {
			if r := ranges[0]; pos < r.start {
				to = min(to, r.start)
			} else {
				to, bg = min(to, r.end), tint.Alpha(0.32)
			}
		}
		v.spans = append(v.spans, ui.Span{Text: v.text[pos:to], Color: ink, Background: bg})
		pos = to
	}
	return v.spans[from:]
}

func (d *tspCodeDraw) text(c *ui.Context, l *tspCodeLine) {
	var ranges []tspCodeRange
	tint := d.k.busy
	if m := l.mark; m != nil {
		ranges = m.ranges
		if len(ranges) != 0 && m.tone != "" {
			tint = d.tone(m.tone)
		}
	}
	var el ui.Element
	if spans := d.spans(l.start, l.end, ranges, tint); len(spans) > 0 {
		el = ui.RichText(c, spans...)
	} else {
		el = ui.Text(c, d.v.text[l.start:l.end])
	}
	look := d.a.tspLook()
	el.Font(look.mono).FontSize(d.size).FontFeatures(look.monoFeatures...).TextColor(d.k.text).PreserveSpaces()
	if d.v.matches && (l.mark == nil || l.mark.tone == "") {
		el.Opacity(0.68)
	}
	if d.wrap {
		el.MinWidth(0).Shrink(0)
		if d.v.decorated {
			el.Grow(1).Shrink(1)
		}
	} else {
		el.NoWrap().Shrink(0)
		if d.v.decorated {
			el.Height(d.h)
		}
	}
	el.FixedLineHeight(d.h)
	d.a.tspHold(el)
	if len(d.v.cuts) != 0 && !d.v.full {
		d.v.offsets[el.ID()] = l.start
	}
}

func (d *tspCodeDraw) tone(name string) ui.Color {
	if col, ok := d.a.spanColor(d.k, name); ok {
		return col
	}
	return elTone(d.k, name)
}

// Draw the wash behind the row, not inside its scroller. Each gradient
// holds at most 32 stops; adjoining pieces share their boundary score.
func tspCodeWash(pt *ui.Painter, r ui.Rect, ink ui.Color, scores []float32) {
	if len(scores) == 1 {
		pt.Fill(r, ink.Alpha(0.28*scores[0]), 0)
		return
	}
	var stops [32]ui.GradientStop
	for i := 0; i+1 < len(scores); {
		n := min(len(stops), len(scores)-i)
		for j, s := range scores[i : i+n] {
			stops[j] = ui.GradientStop{At: float32(j) / float32(n-1), Color: ink.Alpha(0.28 * s)}
		}
		box := r
		box.X += r.W * float32(i) / float32(len(scores)-1)
		box.W *= float32(n-1) / float32(len(scores)-1)
		pt.FillGradient(box, ui.LinearGradient{Angle: 90, Stops: stops[:n]}, 0)
		i += n - 1
	}
}

func (d *tspCodeDraw) row(c *ui.Context, l *tspCodeLine, gap bool) {
	row := ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Start).Shrink(0)
	if gap || !d.wrap {
		row.Height(d.h).Unselectable()
	} else {
		row.MinHeight(d.h)
	}
	color := d.k.textMuted
	label := ""
	if gap {
		label = "…"
	} else {
		if d.numbers {
			label = strconv.Itoa(l.number)
		}
		if m := l.mark; m != nil {
			if m.tone != "" {
				color = d.tone(m.tone)
			}
			if len(m.wash) == 0 && m.tone != "" && m.tone != "accent" {
				row.Background(color.Alpha(0.10))
			}
			warm := d.k.attention
			row.Draw(func(pt *ui.Painter, r ui.Rect) {
				if len(m.wash) > 0 {
					tspCodeWash(pt, r, warm, m.wash)
				}
				if m.tone != "" {
					r.W = 2
					pt.Fill(r, color, 0)
				}
			})
		}
	}
	row.Children(func() {
		if label != "" {
			ui.Text(c, label).Font(d.a.tspLook().mono).FontSize(d.size).FixedLineHeight(d.h).
				NoWrap().TextAlign(ui.End).TextColor(color).Width(d.gutter-8).Margin(0, 8, 0, 0).Shrink(0).Unselectable()
		} else if d.wrap {
			ui.Box(c).Width(d.gutter).Shrink(0).Unselectable()
		}
		if !gap && d.wrap {
			d.text(c, l)
		}
	})
}

// Bound the amount of source MyGo has to shape again when a token arrives.
// A page ends at a hard newline; line breaking, selection and copying across
// the boundary are the same as within one page.
const tspCodePageLines = 16

type tspCodeLayout struct {
	width, gutter, line float32
	style               int
	wrap, full          bool
}

type tspCodePage struct {
	drawn uint64
	h, w  float32
	stale bool
}

func (d *tspCodeDraw) pages(c *ui.Context, scope ui.Element, count int) {
	v, cu := d.v, &d.a.tspCull
	b := scope.LayoutBounds()
	// An unwrapped column is as wide as its longest measured line.
	// Discovering a wider line cannot invalidate any earlier page.
	width := float32(0)
	if d.wrap {
		width = b.W
		if width == 0 {
			width = v.layout.width
		}
	}
	layout := tspCodeLayout{width, d.gutter, d.h, d.a.tspGen, d.wrap, v.full}
	if layout != v.layout {
		// Do not discard every height on resize. The visible pages
		// rewrap immediately; remeasure the rest a few at a time.
		v.layout = layout
		for i := range v.pages {
			v.pages[i].stale = true
			v.pages[i].drawn = 0
		}
	}
	// The active selection needs the whole source, including for Select
	// All. Only sealed pages may stand in for their text; the last page
	// is always measured, even when the user is far above the stream.
	cull := cu.on && count > 2*tspCodePageLines && !scope.FocusWithin() && !scope.Selecting()
	// Before a block has a position, either edge can show: the start
	// of a tool preview, or the tail of a running call. Reserve one
	// row per hard line in between, then measure the wrapping in the
	// same bounded passes as a resize. Never cache this as final.
	cold := b.H == 0 || len(v.pages) == 0
	screen := (cu.bottom - cu.top) / 3
	y := b.Y + cu.originNow - cu.origin
	for first := 0; first < count; first += tspCodePageLines {
		last := min(first+tspCodePageLines, count)
		i := first / tspCodePageLines
		if i == len(v.pages) {
			v.pages = append(v.pages, tspCodePage{})
		}
		pg := &v.pages[i]
		page := ui.Column(c.Key(i)).Shrink(0)
		if d.wrap {
			page.FillWidth().MinWidth(0)
		}
		if last < count {
			if prev := page.LayoutBounds(); prev.H > 0 && pg.drawn != 0 && pg.drawn+1 == d.a.drawn {
				pg.h, pg.w, pg.stale = prev.H, prev.W, false
			}
			if pg.h == 0 {
				pg.h, pg.stale = float32(last-first)*d.h, true
			}
			far := y+pg.h < cu.top || y > cu.bottom
			if cold {
				far = float32(min(first, count-last))*d.h >= screen
			}
			if cull && far {
				if pg.stale {
					cu.pending++
					cu.stale++
				}
				if !pg.stale || cu.pages >= 2 || cold || cu.settle && !cu.stable {
					page.Height(pg.h).Unselectable()
					if !d.wrap && pg.w > 0 {
						page.Width(pg.w)
					}
					y += pg.h
					continue
				}
				cu.pages++
			}
			pg.drawn = d.a.drawn
		}
		page.Children(func() {
			if !v.decorated {
				d.text(c, &tspCodeLine{start: v.lines[first].start, end: v.lines[last-1].end})
				return
			}
			for j := first; j < last; j++ {
				d.row(c.Key(j), &v.lines[j], false)
			}
		})
		y += pg.h
	}
}

// With wrapping the gutter belongs to the row, whose height the source
// determines. Otherwise fixed-height gutters and washes fill the block,
// with one horizontal scroller over their right-hand side.
func (d *tspCodeDraw) body(c *ui.Context, count int) ui.Element {
	v := d.v
	col := ui.Column(c).FillWidth().MinWidth(0).Shrink(0)
	selectable := func(scope ui.Element) {
		d.a.selectable(scope)
		if !v.full && len(v.cuts) > 0 {
			if v.offsets == nil {
				v.offsets = make(map[uint64]int)
			} else {
				clear(v.offsets)
			}
			scope.CopyData(v.copyData)
		}
	}
	if d.wrap {
		selectable(col)
	}
	col.Children(func() {
		if v.decorated {
			if d.numbers {
				last := strconv.Itoa(v.lines[min(count, len(v.lines))-1].number)
				// Growing a number from 99 to 100 must not rewrap the
				// entire file. Reserve four digits for continuous source.
				if v.simple && len(last) < 4 {
					last = "0000"
				}
				w, _ := c.MeasureText(0, ui.Span{Text: last, Font: d.a.tspLook().mono, Size: d.size})
				d.gutter = w + 14
			} else if v.count > len(v.lines) {
				d.gutter = d.size + 8
			} else {
				d.gutter = 8
			}
			if !d.wrap || !v.simple {
				v.rows(count, func(key int, l *tspCodeLine, gap bool) {
					d.row(c.Key(key), l, gap)
				})
			}
		}
		if d.wrap {
			if !v.decorated || v.simple {
				d.pages(c, col, count)
			}
			return
		}
		scroll := ui.ScrollHorizontal(c.Key("source"))
		if !v.decorated {
			scroll.FillWidth()
		} else {
			scroll.Absolute().Top(0).Bottom(0).Left(d.gutter).Right(0)
		}
		scroll.Children(func() {
			text := ui.Column(c).Shrink(0)
			selectable(text)
			text.Children(func() {
				if !v.decorated {
					d.pages(c, text, count)
					return
				}
				v.rows(count, func(key int, l *tspCodeLine, gap bool) {
					if gap {
						ui.Box(c.Key(key)).Height(d.h).Shrink(0).Unselectable()
					} else {
						d.text(c.Key(key), l)
					}
				})
			})
		})
	})
	return col
}

func (a *App) tspCodeBlock(c *ui.Context, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode, text string) ui.Element {
	lang, _ := n.Props["lang"].(string)
	path, _ := n.Props["path"].(string)
	wrap, _ := n.Props["wrap"].(bool)
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if p.tspCodes == nil {
		p.tspCodes = make(map[tspViewKey]*tspCodeView)
	}
	v := p.tspCodes[id]
	if v == nil {
		v = &tspCodeView{}
		p.tspCodes[id] = v
	}
	v.update(a, n, text, lang, path)
	clear(v.spans)
	v.spans = v.spans[:0]
	size := a.tspCode(12)
	d := tspCodeDraw{a: a, k: k, v: v, tokens: v.tokens, size: size, h: float32(math.Ceil(float64(size * 1.5))), numbers: n.Props["numbers"] == true, wrap: wrap}
	if !v.full {
		d.cuts = v.cuts
	}
	open := p.tspMore(sf, n)
	limit, count := v.limit, v.count
	if a.tspToolOpen {
		limit = 0
	}
	if limit > 0 && !open {
		count = min(limit, count)
	}
	// A segment of a run shares its frame; a sheet uses a roomier fill.
	fill, edge, py, px := k.bgLow, k.cardBorder, float32(8), float32(10)
	radius, border := float32(6), float32(1)
	switch {
	case a.tspInRun:
		fill, edge, py, px, radius, border = ui.Transparent, ui.Transparent, 0, 0, 0, 0
		lang, path = "", ""
	case a.tspInOverlay:
		fill, edge, py, px = k.text.Alpha(0.04), k.panelBorder, 10, 14
	}
	if n.Props["role"] == "omp.jobs.command" {
		lang, path = "", ""
	}
	block := ui.Column(key).Radius(radius).Background(fill).Border(border, edge).FillWidth().MinWidth(0).Clip()
	block.Children(func() {
		if lang != "" || path != "" {
			label := path
			if label == "" {
				label = lang
			}
			ui.Text(c, label).FontSize(a.tspText(11)).TextColor(k.textMuted).Padding(4, px, 0, px).Unselectable()
		}
		more := v.count - limit
		ui.Column(c.Key("body")).FillWidth().MinWidth(0).Padding(py, px).Children(func() {
			clip := ui.Column(c).FillWidth().MinWidth(0)
			if wrap && limit > 0 && !open {
				clip.MaxHeight(float32(limit) * d.h).Clip()
			}
			clip.Children(func() {
				body := d.body(c, count)
				if wrap && limit > 0 {
					// Wrapped continuations count too. Lines not mounted yet
					// account for at least one drawn line apiece.
					h := body.LayoutBounds().H
					if h == 0 && !v.measuring {
						c.Invalidate()
					}
					v.measuring = h == 0
					more += max(0, int(math.Round(float64(h/d.h)))-count)
					if v.clamped != (more > 0) {
						v.clamped = more > 0
						a.tspResized(p, sf, n.ID)
						c.Invalidate()
					}
				}
			})
		})
		button := func(key, label string) bool {
			btn := ui.Text(c.Key(key), label).FontSize(a.tspText(11)).TextColor(k.textMuted).Padding(2, 10, 6, 10).Cursor(ui.CursorPointer).Unselectable()
			if btn.Hovered() {
				btn.TextColor(k.text)
			}
			return btn.Clicked()
		}
		if d.shortened || len(v.cuts) > 0 && (v.full || count == v.count || v.cuts[0].start < v.previewEnd) {
			label := "Show full lines"
			if v.full {
				label = "Shorten long lines"
			}
			if button("long", label) {
				v.full = !v.full
				a.tspResized(p, sf, n.ID)
				c.Invalidate()
			}
		}
		if limit > 0 && more > 0 {
			label := "1 more line"
			if open {
				label = "Show less"
			} else if more > 1 {
				label = fmt.Sprintf("%d more lines", more)
			}
			if button("more", label) {
				a.toggleTSPMore(c, p, sf, n)
			}
		}
	})
	return block
}
