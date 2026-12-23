package main

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Keep the terminal's runs whole. Index the newlines as they arrive so a
// moving preview only splits the runs it shows, not the log above them.
type tspOutputView struct {
	node   *rex.TSPNode
	seen   uint64
	scroll ui.ScrollState

	text     string
	base     ui.Span
	palette  [16]ui.Color
	bg       ui.Color
	state    ansiState
	consumed int
	plain    bool
	runs     []ui.Span
	breaks   []tspOutputBreak
	count    int // through the last non-empty line
	offset   int // line number of the first line in a rolling log

	from, to int
	window   []ui.Span
	lines    [][]ui.Span
}

type tspOutputBreak struct{ run, at int }

// A rolling sink can remove a prefix and append in the same frame. Match
// the retained suffix, not the new position of each visible line. When
// there is no such overlap the replacement gets fresh paragraph keys.
func (v *tspOutputView) shift(text string) int {
	old := v.text
	if end := strings.LastIndexByte(old, '\n'); end >= 0 {
		start := strings.LastIndexByte(old[:end], '\n') + 1
		if at := strings.Index(text, old[start:]); at >= 0 && at <= start {
			cut := start - at
			if (cut == 0 || old[cut-1] == '\n') && strings.HasPrefix(text, old[cut:]) {
				return strings.Count(old[:cut], "\n")
			}
		}
	}
	return len(v.breaks) + 1
}

func (v *tspOutputView) update(text string, base ui.Span, pal *[16]ui.Color, bg ui.Color) {
	same := v.count != 0 && base == v.base && bg == v.bg && *pal == v.palette
	if same && v.text == text {
		return
	}
	appendOnly := strings.HasPrefix(text, v.text)
	if !appendOnly {
		v.offset += v.shift(text)
	}
	if !same || !appendOnly {
		v.base, v.palette, v.bg = base, *pal, bg
		v.state, v.consumed, v.plain = ansiState{cur: base}, 0, true
		v.runs, v.breaks, v.count = nil, nil, 1
	}
	v.text, v.window, v.lines = text, nil, nil
	v.from, v.to = -1, -1
	suffix := text[v.consumed:]
	// Bash usually sends plain text. One span can point straight into the
	// current payload; don't retain every previous version via substrings.
	first, start := len(v.runs), 0
	if v.plain && !strings.ContainsAny(suffix, "\r\x1b") {
		if len(v.runs) == 0 {
			v.runs = []ui.Span{base}
		}
		first, start = 0, v.consumed
		v.runs[0].Text, v.consumed = text, len(text)
	} else {
		v.plain = false
		var used int
		v.runs, used = v.state.append(v.runs, suffix, base, pal, bg)
		v.consumed += used
	}
	for i := first; i < len(v.runs); i++ {
		s := v.runs[i].Text
		for start < len(s) {
			n := strings.IndexByte(s[start:], '\n')
			if n != 0 {
				v.count = len(v.breaks) + 1
			}
			if n < 0 {
				break
			}
			v.breaks = append(v.breaks, tspOutputBreak{i, start + n})
			start += n + 1
		}
		start = 0
	}
}

// spans returns [from,to), without either surrounding newline. Expanded
// output stays a single selectable paragraph, even with many thousands
// of lines. Only a clipped window needs to change the boundary runs.
func (v *tspOutputView) spans(from, to int) []ui.Span {
	if from == v.from && to == v.to {
		return v.window
	}
	v.from, v.to, v.lines = from, to, nil
	first, start, last, end := 0, 0, len(v.runs), -1
	if from > 0 {
		b := v.breaks[from-1]
		first, start = b.run, b.at+1
		if start == len(v.runs[first].Text) {
			first, start = first+1, 0
		}
	}
	if to <= len(v.breaks) {
		b := v.breaks[to-1]
		last, end = b.run+1, b.at
		if end == 0 {
			last, end = last-1, -1
		}
	}
	v.window = v.runs[first:last]
	if start != 0 || end >= 0 {
		v.window = append([]ui.Span(nil), v.window...)
		if end >= 0 {
			sp := &v.window[len(v.window)-1]
			sp.Text = sp.Text[:end]
		}
		v.window[0].Text = v.window[0].Text[start:]
	}
	return v.window
}

func (a *App) tspANSI(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode, text string) ui.Element {
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if p.tspOutputs == nil {
		p.tspOutputs = make(map[tspViewKey]*tspOutputView)
	}
	v := p.tspOutputs[id]
	if v == nil || v.node != n {
		v = &tspOutputView{node: n}
		p.tspOutputs[id] = v
	}
	v.seen = a.drawn
	look, size := a.tspLook(), a.tspCode(12)
	v.update(text, ui.Span{Font: look.mono, Size: size, Color: k.text}, &a.ansiPalette().Palette, k.bgLow)

	open := p.tspMore(sf, n)
	follow, _ := n.Props["follow"].(bool)
	pv, previewed := n.Props["preview"].(map[string]any)
	l, byLines := pv["lines"].(float64)
	lt, byTail := pv["tail"].(float64)
	if !previewed && a.tspInToolCommand {
		previewed, l, byLines, follow = true, 10, true, true
	}
	limit, tail := v.count, false
	switch {
	case byLines && l >= 0 && l < float64(v.count):
		limit, tail = int(l), follow
	case byTail && lt >= 0 && lt < float64(v.count):
		limit, tail = int(lt), true
	}
	more := limit < v.count
	pill := func() {
		label, turn := "Expand", float32(0)
		if open {
			label, turn = "Collapse", 180
		}
		ui.Row(c.Key("more-row")).FillWidth().Justify(ui.Center).Margin(0, 0, 4, 0).Children(func() {
			btn := ui.Row(c.Key("more")).Gap(4).AlignItems(ui.Center).Padding(2, 6, 2, 9).Radius(10).
				Background(k.bgLow).Border(1, k.cardBorder).Cursor(ui.CursorPointer).Unselectable()
			ink := k.textMuted
			if btn.Hovered() {
				ink = k.text
			}
			btn.Children(func() {
				ui.Text(c, label).FontSize(a.tspText(11)).TextColor(ink)
				ui.Icon(c, icon("chevron-down")).Size(11, 11).TextColor(ink).Rotate(turn)
			})
			if btn.Clicked() {
				a.toggleTSPMore(c, p, sf, n)
			}
		})
	}
	body := func() {
		if more && tail {
			pill()
		}
		if !previewed || open {
			a.selectable(ui.RichText(c.Key("output"), v.spans(0, v.count)...).FontFeatures(look.monoFeatures...).NoWrap())
		} else if limit > 0 {
			// Use the same keys before and after crossing the preview limit.
			// The faded edge is still the same selectable line.
			from := 0
			if tail {
				from = v.count - limit
			}
			spans := v.spans(from, from+limit)
			if v.lines == nil {
				v.lines = ansiLines(spans)
			}
			a.selectable(ui.Column(c.Key("preview")).FillWidth().MinWidth(0)).Children(func() {
				for i, line := range v.lines {
					el := ui.RichText(c.Key(v.offset+from+i), line...).Font(look.mono).FontSize(size).
						FontFeatures(look.monoFeatures...).NoWrap().FixedLineHeight(size * 1.5).Height(size * 1.5).Shrink(0)
					if i == 0 && tail && limit > 1 {
						el.Opacity(0.35)
					}
				}
			})
		}
		if more && !tail {
			pill()
		}
	}
	fill, edge := k.bgLow, k.bgLow
	if a.tspInOverlay {
		fill, edge = k.text.Alpha(0.04), k.panelBorder
	}
	py, px, radius, border := float32(10), float32(14), float32(6), float32(1)
	if a.tspInRun {
		fill, edge, py, px, radius, border = ui.Transparent, ui.Transparent, 0, 0, 0, 0
	}
	block := ui.Column(key).Radius(radius).Background(fill).Border(border, edge).FillWidth().Clip()
	bound, _ := n.Props["max"].(map[string]any)
	if _, ok := bound["h"]; ok && !previewed {
		if follow && v.scroll.Y >= v.scroll.MaxY-1 {
			v.scroll.Y = math.MaxFloat32
		}
		return block.Padding(py, px*6/14, py, px).Children(func() {
			ui.Scroll(c).TrackScroll(&v.scroll).FillWidth().MinHeight(0).Shrink(1).Children(func() {
				ui.Column(c).Padding(0, 14, 0, 0).Children(body)
			})
		})
	}
	return block.Padding(py, px).Children(body)
}
