package main

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A picker is either a dialog, a compact list at the composer, or a
// completion at the caret. Only the first two take the editor's keys.
// The program owns the catalogue, the selected row and all actions.
type pickerView struct {
	a  *App
	k  *colors
	t  *Tab
	p  *Pane
	sf *rex.Surface
	n  *rex.TSPNode

	fit                pickerFit
	data               *pickerData
	confirm            *tspConfirm
	inline, snug, rail bool
	search             string
	scopeW, listW      float32
	columns            []pickerColumn
}

func (v *pickerView) send(ev map[string]any) {
	key := tspViewKey{v.sf.ID, v.sf.Image, v.n.ID}
	if !v.p.tspLive(key, v.n) || v.p.tspConfirms[key] != v.confirm {
		return
	}
	if cf := v.confirm; cf != nil {
		act, _ := ev["act"].(string)
		if len(ev) != 2 || ev["ev"] != "action" || !cf.take(v.p, v.n, act) {
			return
		}
	} else if v.n.Props["confirm"] != nil {
		return
	}
	v.a.surfacePressed(v.t, v.p)
	v.a.tspDispatch(v.p, v.sf, v.n, ev)
}

func (v *pickerView) act(action, value string) {
	ev := map[string]any{"ev": "action", "act": action}
	if value != "" {
		ev["value"] = value
	}
	v.send(ev)
}

func (a *App) tspPicker(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode, host ui.Rect) {
	pr := n.Props
	inline := pr["modal"] == false
	if inline && (a.tab() != t || t.Focus != p) {
		return
	}
	v := pickerView{a: a, k: k, t: t, p: p, sf: sf, n: n, inline: inline, snug: pr["density"] == "snug"}
	v.confirm = p.tspConfirmFor(sf, n)
	if !inline {
		back := ui.Box(c.Key("tsp-back-" + n.ID)).Absolute().Fill().Background(k.backdrop)
		if back.Clicked() {
			v.act("close", "")
		}
	}
	sheet := ui.Column(c.Key("tsp-picker-" + n.ID)).Absolute().Font(a.tspLook().font).Clip()
	if inline {
		sheet.KeepFocus()
	}
	v.data = ui.Local(sheet, "catalogue", func() pickerData { return pickerData{} })
	if v.data == nil {
		return
	}
	v.data.update(n)
	size, _ := pr["size"].(string)
	preview, _ := pr["preview"].(string)
	if len(n.Children) == 0 {
		preview = "none"
	}
	v.search, _ = pr["search"].(string)
	at, _ := pr["anchor"].(map[string]any)
	fieldID, _ := at["caret"].(string)
	var composer, caret ui.Rect
	if size == "md" && (pr["anchor"] == "composer" || fieldID != "") && tspDocked(sf) {
		composer = p.tspCard
		if fieldID != "" && v.search != "bar" {
			if field, ok := a.overlayAnchor(p, at); ok {
				caret = v.caret(field.r, fieldID)
			}
		}
	}
	if v.search == "bar" && (v.confirm != nil || composer.W <= 0 || host.W < narrowWidth) {
		v.search = "head"
	}
	v.fit = fitPicker(host, composer, caret, size, v.height(), v.search == "bar", pr["flow"] == "up", preview == "aside")
	r := v.fit.sheet
	if size == "screen" {
		sheet.Background(k.panel)
	} else {
		floatingPanel(c, k, sheet, v.fit.anchored)
	}
	sheet.Left(r.X).Top(r.Y).Width(r.W).Height(r.H)
	mode := v.fit.preview(preview)
	scopes, _ := pr["scopes"].([]any)
	if v.confirm == nil && len(scopes) > 0 && v.search != "bar" {
		v.rail = pr["scopeStyle"] == "rail" || r.W < 760
		if v.rail {
			v.scopeW = 48
		} else {
			v.scopeW = 222
		}
	}
	var sideW float32
	if mode == "side" {
		sideW = min(384, r.W*0.31)
	}
	v.listW = r.W - v.scopeW - sideW
	v.columns = pickerColumns(pr, v.listW, a.tspText(1))
	wasOverlay := a.tspInOverlay
	a.tspInOverlay = true
	defer func() { a.tspInOverlay = wasOverlay }()
	if v.confirm != nil {
		v.confirmKeys(c, sheet)
	}
	sheet.Children(func() {
		if v.search != "list" && v.search != "bar" && v.search != "none" {
			v.header(c, false)
		}
		mid := ui.Row(c.Key("mid")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch)
		mid.Children(func() {
			if v.scopeW != 0 {
				v.scopes(c, scopes)
			}
			main := ui.Column(c.Key("main")).Grow(1).MinHeight(0).MinWidth(0)
			main.Children(func() {
				if v.search == "list" {
					v.header(c, true)
				}
				if tabs, _ := pr["tabs"].([]any); v.confirm == nil && len(tabs) > 0 {
					v.tabs(c, tabs)
				}
				v.list(c)
				if mode == "below" {
					v.preview(c, ui.Scroll(c.Key("below")).FillWidth().HeightPercent(36).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder))
				}
			})
			if mode == "side" {
				v.preview(c, ui.Scroll(c.Key("side")).Width(sideW).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(k.panelBorder))
			}
		})
		if v.confirm != nil {
			return
		}
		act := v.act
		if st, ok := pr["strip"].(map[string]any); ok {
			items, _ := st["items"].([]any)
			selected, _ := st["selected"].(string)
			row := ui.Row(c.Key("strip")).Gap(6).AlignItems(ui.Center).FillWidth().Wrap().Padding(8, 18).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder)
			row.Children(func() {
				if l := st["label"]; l != nil {
					a.tspRich(c, k, l, 12, false).TextColor(k.textMuted)
				}
				for i, it := range items {
					it, _ := it.(map[string]any)
					id, _ := it["id"].(string)
					on, _ := it["on"].(bool)
					chip := ui.Button(c.Key(fmt.Sprintf("strip%d", i)), tspPlain(it["label"], fmt.Sprint(it["label"]))).Shrink(0)
					if on || id == selected {
						chip.Selected(true)
					}
					if chip.Clicked() {
						act("strip", fmt.Sprint(i))
					}
				}
			})
		}
		if level, ok := pr["level"].(map[string]any); ok {
			a.tspPickerLevel(c, k, level, act)
		}
		if actions, _ := pr["actions"].([]any); len(actions) > 0 {
			var start, end, primary []any
			for _, ac := range actions {
				m, _ := ac.(map[string]any)
				switch {
				case m["head"] == true:
					continue
				case m["primary"] == true:
					primary = append(primary, ac)
				case m["end"] == true:
					end = append(end, ac)
				default:
					start = append(start, ac)
				}
			}
			if len(start)+len(end)+len(primary) > 0 {
				bar := ui.Row(c.Key("bar")).Gap(6).Wrap().AlignItems(ui.Center).FillWidth().Shrink(0).
					Padding(9, 16).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder)
				bar.Children(func() {
					a.tspActions(c.Key("start"), k, p, sf, n, start)
					ui.Box(c).Grow(1)
					a.tspActions(c.Key("end"), k, p, sf, n, end)
					a.tspActions(c.Key("primary"), k, p, sf, n, primary)
				})
			}
		}
	})
	if v.fit.bar.W > 0 {
		v.scopeBar(c, scopes)
	}
	if r := v.fit.aside; r.W > 0 {
		card := ui.Scroll(c.Key("aside-" + n.ID)).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).Font(a.tspLook().font)
		v.preview(c, floatingPanel(c, k, card, true).Clip())
		if card.Pressed() {
			a.surfacePressed(t, p)
		}
	}
	if sheet.Pressed() {
		a.surfacePressed(t, p)
	}
	if v.confirm == nil && sheet.Shortcut(0, ui.KeyEscape) && !a.tspConfirmKey(p, 0, ui.KeyEscape) {
		a.surfacePressed(t, p)
		p.term.SendKey(0, ui.KeyEscape, "")
	}
}

func (v *pickerView) preview(c *ui.Context, pane ui.Element) {
	if v.confirm != nil {
		pane.Disabled(true).DimDisabled(false)
	}
	pane.Children(func() {
		ui.Column(c).Gap(v.a.tspGap(9)).FillWidth().Padding(15, 16).Children(func() {
			for _, ch := range v.n.Children {
				el := v.a.tspNode(c, v.k, v.t, v.p, v.sf, ch)
				if v.fit.aside.W > 0 && ch.Kind == "chart" && ch.Props["kind"] == "scatter" {
					// Fill the detached card below its title. Other previews
					// leave room for the model's details under the chart.
					el.Height(max(160, v.fit.aside.H-30-v.a.tspText(24)-v.a.tspGap(9)))
				}
			}
		})
	})
}

func (v *pickerView) caret(r ui.Rect, id string) ui.Rect {
	f := v.p.fields[tspViewKey{v.sf.ID, v.sf.Image, id}]
	if f == nil {
		return r
	}
	font := ui.Font{Family: v.a.tspLook().font, Size: v.a.tspMsg(14)}
	pos := ui.ShapeText(f.text, font, r.W).Caret(runesToUTF16(f.text, f.caretRunes))
	pos.X += r.X
	pos.Y += r.Y
	return pos
}

// Medium sheets hug short lists. The list scrolls in the space left by
// the actual header and footer, including a wrapped action bar.
func (v *pickerView) height() float32 {
	pr := v.n.Props
	if pr["size"] != "md" {
		return 760
	}
	rowH, groupH := float32(35), float32(29)
	if v.snug {
		rowH, groupH = 30, 26
	}
	if pr["layout"] == "cards" {
		rowH += 18
	}
	h := float32(12) + float32(max(v.data.count, 1))*rowH + float32(len(v.data.order)-v.data.count)*groupH
	if v.search != "bar" && v.search != "none" {
		if v.search == "list" {
			h += 38
		} else {
			h += 50
		}
	}
	if (pr["preview"] == "below" || pr["preview"] == "side") && len(v.n.Children) > 0 {
		h += 190
	}
	if v.confirm != nil {
		// Leave room for a wrapped question and the buttons on a narrow row.
		return h + 64
	}
	if pr["level"] != nil {
		h += 44
	}
	for _, key := range []string{"tabs", "strip"} {
		if pr[key] != nil {
			h += 44
		}
	}
	actions, _ := pr["actions"].([]any)
	for _, raw := range actions {
		ac, _ := raw.(map[string]any)
		if ac["head"] != true {
			h += 50
			break
		}
	}
	return h
}

// tspPickerOrder is the program's order, or the catalogue's if omitted.
func tspPickerOrder(pr map[string]any) []any {
	if order, ok := pr["order"].([]any); ok {
		return order
	}
	items, _ := pr["items"].([]any)
	out := make([]any, 0, len(items))
	for _, it := range items {
		if m, _ := it.(map[string]any); m != nil {
			if id, _ := m["id"].(string); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

// Index the catalogue once per revision. In particular, a running level
// animation does not rebuild an index of every model each frame.
type pickerData struct {
	node     *rex.TSPNode
	rev      uint64
	items    map[string]map[string]any
	order    []any
	current  map[string]bool
	count    int
	selected string
	indexAt  int
	list     ui.ListState
}

func (d *pickerData) update(n *rex.TSPNode) {
	if d.node == n && d.rev == n.Rev {
		return
	}
	pr := n.Props
	d.node, d.rev = n, n.Rev
	all, _ := pr["items"].([]any)
	if d.items == nil {
		d.items = make(map[string]map[string]any, len(all))
		d.current = make(map[string]bool)
	} else {
		clear(d.items)
		clear(d.current)
	}
	for _, raw := range all {
		it, _ := raw.(map[string]any)
		if id, _ := it["id"].(string); id != "" {
			d.items[id] = it
		}
	}
	cur, _ := pr["current"].([]any)
	for _, raw := range cur {
		if id, ok := raw.(string); ok {
			d.current[id] = true
		}
	}
	d.order = tspPickerOrder(pr)
	d.count = 0
	selected, _ := pr["selected"].(string)
	d.list.FollowEnd = pr["flow"] == "up"
	for i, raw := range d.order {
		if id, ok := raw.(string); ok {
			d.count++
			if id == selected && (selected != d.selected || d.index(i) != d.indexAt) {
				d.indexAt = d.index(i)
				d.list.ScrollIntoView(d.indexAt)
			}
		}
	}
	d.selected = selected
}

func (d *pickerData) index(i int) int {
	if d.list.FollowEnd {
		return len(d.order) - 1 - i
	}
	return i
}

func (v *pickerView) list(c *ui.Context) {
	pr, a, k, d := v.n.Props, v.a, v.k, v.data
	if cf := v.confirm; cf != nil {
		if cf.stale {
			v.confirmRow(c.Key(cf))
			return
		}
		if !cf.revealed {
			d.list.ScrollIntoView(d.indexAt)
			cf.revealed = true
		}
		first, last := d.list.Visible()
		cf.visible = first <= d.indexAt && d.indexAt <= last
	}
	layout, _ := pr["layout"].(string)
	hits, _ := pr["hits"].(map[string]any)
	switch pr["state"] {
	case "loading":
		ui.Row(c).Padding(6, 14).Gap(6).AlignItems(ui.Center).Children(func() {
			activityDot(c, k.busy, 8)
			ui.Text(c, "Loading…").FontSize(a.tspText(12)).TextColor(k.textMuted)
		})
	case "error":
		a.tspRich(c, k, pr["message"], 12, false).TextColor(k.attention).Padding(6, 14)
	}
	if d.count == 0 {
		if pr["state"] != "loading" {
			empty := pr["empty"]
			if empty == nil {
				empty = "No matches"
			}
			a.tspRich(c, k, empty, 13, false).TextColor(k.textMuted).Padding(10, 16)
		}
		return
	}
	_, grouped := d.order[0].(map[string]any)
	if !grouped && !v.snug {
		for _, col := range v.columns {
			if col.head != "" {
				v.group(c, nil, true)
				break
			}
		}
	}
	list := ui.List(c.Key("list"), &d.list, len(d.order)).FillWidth().Grow(1).MinHeight(0).Padding(5, 10)
	list.Rows(func(r ui.ListRow) {
		i := d.index(r.Index)
		item := d.order[i]
		if g, ok := item.(map[string]any); ok {
			v.group(r.Context, g, i == 0 && !v.snug)
			return
		}
		id, _ := item.(string)
		if cf := v.confirm; cf != nil && id == cf.target {
			v.confirmRow(r.Context.Key(cf))
			return
		}
		it := d.items[id]
		if it == nil {
			return
		}
		itemHits, _ := hits[id].([]any)
		if itemHits == nil {
			itemHits, _ = it["hits"].([]any)
		}
		row := v.row(r.Context.Key(id), it, layout, itemHits, id == d.selected, d.current[id])
		if v.confirm != nil {
			row.Disabled(true)
			return
		}
		if count := row.Clicks(); count > 0 && (it["disabled"] == nil || it["disabled"] == false) {
			ev := "select"
			if count > 1 || id == d.selected {
				ev = "activate"
			}
			v.send(map[string]any{"ev": ev, "item": id})
		}
	})
}

func (v *pickerView) row(c *ui.Context, it map[string]any, layout string, hits []any, selected, current bool) ui.Element {
	a, k := v.a, v.k
	depth, _ := it["depth"].(float64)
	height := float32(35)
	if v.snug {
		height = 30
	}
	row := ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().MinHeight(height).
		Padding(4, 10, 4, 12+float32(depth)*14).Radius(8).Unselectable()
	choiceHighlight(c, k, row, selected)
	if d := it["disabled"]; d != nil && d != false {
		row.Opacity(0.5)
		if why, ok := d.(string); ok {
			row.Tooltip(why)
		}
	} else if title, _ := it["title"].(string); title != "" {
		row.Tooltip(title)
	}
	row.Children(func() {
		if open, ok := it["open"].(bool); ok {
			chevron := ui.Icon(c, icon("chevron-down")).Size(12, 12).TextColor(k.textMuted).Shrink(0)
			if !open {
				chevron.Rotate(-90)
			}
		}
		if layout == "timeline" {
			v.timeline(c, it)
		} else {
			v.lead(c, it, 18)
		}
		text := ui.Column(c).Gap(1).Grow(1).MinWidth(0)
		text.Children(func() {
			// Let surplus chips wrap outside the visible line rather
			// than cutting a role name in half beside the fact columns.
			line := ui.Row(c).Gap(5).AlignItems(ui.Center).MinWidth(0).Clip().Wrap().MaxHeight(a.tspText(22))
			line.Children(func() {
				mono, _ := it["mono"].(bool)
				// The name keeps its width and the description takes what is
				// left, as Tern's .pk-label and .pk-detail.
				label := a.tspPickerLabel(c, k, it["label"], mono, hits).SingleLine().Ellipsis("…").Shrink(0).MaxWidthPercent(100)
				if tone, _ := it["tone"].(string); tone != "" {
					if col, ok := a.spanColor(k, tone); ok {
						label.TextColor(col)
					}
				}
				if d := it["detail"]; d != nil && layout != "cards" {
					a.tspRich(c, k, d, 12, false).TextColor(k.textMuted).SingleLine().Grow(1).Basis(0).MinWidth(0)
				}
				a.tspChips(c, k, it["badges"])
				if chips, _ := it["chips"].([]any); len(chips) > 0 {
					for i, ch := range chips {
						ch, _ := ch.(map[string]any)
						t, _ := ch["text"].(string)
						on, _ := ch["on"].(bool)
						// An outlined pill, its dot in the chip's tone, on
						// one line, as Tern's.
						chip := ui.Row(c.Key(fmt.Sprintf("rc%d", i))).Gap(4).AlignItems(ui.Center).Padding(1, 5).Radius(10).Border(1, k.panelBorder).Shrink(0)
						chip.Children(func() {
							if dot, _ := ch["dot"].(string); dot != "" {
								col := k.textMuted
								if dc, ok := a.spanColor(k, dot); ok {
									col = dc
								}
								ui.Box(c).Size(5, 5).Radius(3).Background(col).Shrink(0)
							}
							label := ui.Text(c, t).FontSize(a.tspText(11)).SingleLine().TextColor(k.textMuted)
							if on {
								label.TextColor(k.busy)
							}
						})
					}
				}
			})
			if d := it["detail"]; d != nil && layout == "cards" {
				a.tspRich(c, k, d, 12, false).TextColor(k.textMuted)
			}
		})
		facts, _ := it["facts"].(map[string]any)
		for _, col := range v.columns {
			id, format := col.id, col.format
			cell := ui.Box(c.Key("fact-" + id)).Width(col.width).AlignItems(ui.End).Shrink(0).Clip()
			cell.Children(func() {
				v := facts[id]
				switch v := v.(type) {
				case float64:
					if format == "bar" {
						track := ui.Box(c).Height(5).Radius(3).Background(k.track).Width(48).Clip()
						track.Children(func() {
							ui.Box(c).WidthPercent(float32(max(0, min(1, v)) * 100)).Height(5).Background(k.busy)
						})
						return
					}
					s := compactNum(v)
					if format == "price" {
						s = fmt.Sprintf("$%.2f", v)
					} else if format == "elapsed" || format == "time" {
						s = elapsedText(v / 1000)
					}
					ui.Text(c, s).FontSize(a.tspText(11)).TextColor(k.textMuted)
				case nil:
				default:
					t := a.tspRich(c, k, v, 12, false).SingleLine()
					if format != "text" {
						t.TextColor(k.textMuted)
					}
				}
			})
		}
		if len(v.data.current) > 0 {
			tick := ui.Box(c).Size(12, 12).Shrink(0)
			if current {
				tick.Children(func() { ui.Icon(c, icon("check")).Size(12, 12).TextColor(k.busy) })
			}
		}
	})
	return row
}

// Use the sheet font for picker names. For an identifier the path up to
// the last slash is secondary. Search hits are UTF-16 ranges.
func (a *App) tspPickerLabel(c *ui.Context, k *colors, v any, mono bool, hits []any) ui.Element {
	s, ok := v.(string)
	if !ok {
		return a.tspRich(c, k, v, 13, false)
	}
	cut := 0
	if mono {
		cut = strings.LastIndexByte(s, '/') + 1
	}
	size := a.tspText(13.5)
	if len(hits) == 0 {
		if cut == 0 {
			return ui.Text(c, s).FontSize(size).TextColor(k.text)
		}
		return ui.RichText(c, ui.Span{Text: s[:cut], Color: k.textMuted, Size: size},
			ui.Span{Text: s[cut:], Color: k.text, Size: size})
	}
	cut = utf16Len(s[:cut])
	marked := make([]bool, utf16Len(s))
	for _, h := range hits {
		r, _ := h.([]any)
		if len(r) != 2 {
			continue
		}
		from, _ := r[0].(float64)
		to, _ := r[1].(float64)
		for i := max(0, int(from)); i < min(len(marked), int(to)); i++ {
			marked[i] = true
		}
	}
	var spans []ui.Span
	units := utf16.Encode([]rune(s))
	start := 0
	style := func(i int) (bool, bool) { return marked[i], i < cut }
	for i := 1; i <= len(units); i++ {
		if i < len(units) {
			m0, d0 := style(start)
			m1, d1 := style(i)
			if m0 == m1 && d0 == d1 {
				continue
			}
		}
		m, dim := style(start)
		sp := ui.Span{Text: string(utf16.Decode(units[start:i])), Size: size, Color: k.text}
		if dim {
			sp.Color = k.textMuted
		}
		if m {
			sp.Background, sp.Color = k.busy.Alpha(0.3), k.text
		}
		spans = append(spans, sp)
		start = i
	}
	if len(spans) == 0 {
		return ui.Text(c, "").FontSize(a.tspText(13))
	}
	return ui.RichText(c, spans...)
}

// compactNum keeps numeric facts short in a picker's columns.
func compactNum(v float64) string {
	trim := func(f float64, unit string) string {
		s := strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", f), "0"), ".")
		return s + unit
	}
	switch a := max(v, -v); {
	case a >= 1e9:
		return trim(v/1e9, "B")
	case a >= 1e6:
		return trim(v/1e6, "M")
	case a >= 1e4:
		return trim(v/1e3, "K")
	}
	return trim(v, "")
}
