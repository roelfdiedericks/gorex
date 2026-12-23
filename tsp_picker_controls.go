package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

type pickerColumn struct {
	id, format, head string
	width            float32
	priority         float64
}

// Keep the name readable before spending space on secondary facts. Header
// and cells use the same widths, including the current-item check at the end.
func pickerColumns(pr map[string]any, width, scale float32) []pickerColumn {
	raw, _ := pr["columns"].([]any)
	if len(raw) == 0 {
		return nil
	}
	room := width - 72 - min(390*scale, width*0.65)
	cols := make([]pickerColumn, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		var col pickerColumn
		col.id, _ = m["id"].(string)
		col.format, _ = m["format"].(string)
		col.head, _ = m["head"].(string)
		col.priority, _ = m["priority"].(float64)
		ch, _ := m["min"].(float64)
		col.width = max(48, float32(ch)*7.3) * scale
		if col.format == "price" || col.format == "time" || col.format == "elapsed" {
			col.width = max(col.width, 66*scale)
		}
		cols = append(cols, col)
		room -= col.width + 8
	}
	for room < 0 && len(cols) > 0 {
		least := len(cols) - 1
		for i, col := range cols {
			if col.priority < cols[least].priority {
				least = i
			}
		}
		room += cols[least].width + 8
		cols = slices.Delete(cols, least, least+1)
	}
	return cols
}

func (v *pickerView) columnHeads(c *ui.Context) {
	for _, col := range v.columns {
		ui.Text(c.Key("head-"+col.id), col.head).FontSize(v.a.tspText(11)).TextColor(v.k.textMuted).
			Width(col.width).TextAlign(ui.End).SingleLine().Shrink(0)
	}
	if len(v.data.current) > 0 {
		ui.Box(c).Width(12).Shrink(0)
	}
}

func (v *pickerView) group(c *ui.Context, g map[string]any, heads bool) {
	h := float32(29)
	if v.snug {
		h = 26
	}
	row := ui.Row(c).FillWidth().Gap(8).MinHeight(h).Padding(0, 10, 0, 12).AlignItems(ui.Center).Shrink(0)
	if g == nil {
		row.Padding(0, 20)
	}
	row.Children(func() {
		if g != nil {
			v.a.tspRich(c, v.k, g["label"], 12, false).SingleLine().TextColor(v.k.textMuted)
			if count, ok := g["count"].(float64); ok {
				ui.Text(c, fmt.Sprint(int(count))).FontSize(v.a.tspText(11)).TextColor(v.k.textMuted)
			}
		}
		ui.Box(c).Grow(1)
		if heads {
			v.columnHeads(c)
		}
	})
}

func (v *pickerView) header(c *ui.Context, inList bool) {
	a, k, pr := v.a, v.k, v.n.Props
	head := ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Height(50).Gap(12).Padding(0, 18).
		Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder)
	if inList {
		head.Height(38).Gap(8).Padding(0, 20, 0, 14)
	}
	head.Children(func() {
		title, _ := pr["title"].(string)
		if name, _ := pr["icon"].(string); !inList && name != "" {
			a.tspIcon(c, k, name).Size(16, 16).TextColor(k.textMuted)
		} else if inList && title == "" {
			ui.Icon(c, icon("search")).Size(14, 14).TextColor(k.textMuted).Shrink(0)
		}
		if title != "" {
			ui.Text(c, title).FontSize(a.tspText(14)).FontWeight(650).TextColor(k.text).SingleLine().Ellipsis("…").MaxWidthPercent(55)
		}
		if sub := pr["subtitle"]; sub != nil {
			a.tspRich(c, k, sub, 12, false).TextColor(k.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
		}
		if query, ok := pr["query"].(string); ok {
			if title != "" {
				ui.Box(c).Size(1, 22).Background(k.panelBorder)
			}
			if v.confirm != nil {
				if query == "" {
					query, _ = pr["placeholder"].(string)
				}
				ui.Text(c, query).FontSize(a.tspText(13.5)).TextColor(k.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			} else if v.inline {
				v.query(c, query)
			} else {
				field := &rex.TSPNode{ID: v.n.ID + "#query", Kind: "input", Props: map[string]any{
					"text": query, "placeholder": pr["placeholder"], "cursor": pr["cursor"], "level": pr["level"],
				}}
				ui.Box(c.Key("search")).Grow(1).Basis(0).MinWidth(0).Children(func() {
					a.tspField(c, c.Key("query"), k, v.t, v.p, v.sf, field, false).AutoFocus().
						Border(0, ui.Transparent).Background(ui.Transparent).FocusRing(false).Padding(0).FontSize(a.tspText(13.5))
				})
			}
		} else {
			ui.Box(c).Grow(1)
		}
		if inList {
			v.columnHeads(c)
			if v.scopeW == 0 {
				v.headActions(c)
			}
		} else {
			shown := v.data.count
			count := fmt.Sprint(shown)
			if total, ok := pr["total"].(float64); ok && int(total) != shown {
				count = fmt.Sprintf("%d of %d", shown, int(total))
			}
			noun, _ := pr["noun"].(string)
			ui.Text(c, count).FontSize(a.tspText(12)).TextColor(k.textMuted).Tooltip(strings.TrimSpace(count + " " + noun)).Shrink(0)
			v.headActions(c)
		}
	})
}

func (v *pickerView) headActions(c *ui.Context) {
	if v.confirm != nil {
		return
	}
	actions, _ := v.n.Props["actions"].([]any)
	for _, raw := range actions {
		m, _ := raw.(map[string]any)
		if m["head"] != true {
			continue
		}
		id, _ := m["id"].(string)
		label, _ := m["label"].(string)
		name, _ := m["icon"].(string)
		btn := ui.Box(c.Key("action-"+id)).Size(30, 30).Radius(7).Center().Role(ui.RoleButton).Label(label).Shrink(0)
		tip := label
		if keys, _ := m["keys"].([]any); len(keys) > 0 {
			tip += "  " + tspPlain(keys, "")
		}
		if pickerEnabled(btn, m, tip) {
			choiceHighlight(c, v.k, btn, m["on"] == true)
			if btn.Clicked() {
				v.act(id, "")
			}
		}
		btn.Children(func() {
			if name != "" {
				v.a.tspIcon(c, v.k, name).Size(16, 16)
			} else {
				ui.Text(c, tspMarkInitials(label)).TextColor(v.k.text)
			}
		})
	}
}

func pickerEnabled(el ui.Element, item map[string]any, tip string) bool {
	disabled := item["disabled"] != nil && item["disabled"] != false
	if disabled {
		el.Opacity(0.45).Disabled(true)
		if why, ok := item["disabled"].(string); ok {
			tip = why
		}
	} else {
		el.Cursor(ui.CursorPointer)
	}
	if tip != "" {
		el.Tooltip(tip)
	}
	return !disabled
}

// A bar mirrors the draft, never a second editable field. The program
// supplies the completion suffix; it isn't part of what the user typed.
func (v *pickerView) query(c *ui.Context, query string) {
	pr, k := v.n.Props, v.k
	pre, post := query, ""
	if pos, ok := pr["cursor"].(float64); ok {
		pre, post = tspSplitAt(query, int(pos))
	}
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Clip().AlignItems(ui.Center).Children(func() {
		text := func(s string, col ui.Color) {
			if s != "" {
				ui.Text(c, s).FontSize(v.a.tspText(13)).TextColor(col).SingleLine()
			}
		}
		text(pre, k.text)
		ui.Box(c).Size(1.5, 16).Shrink(0).Background(k.busy)
		text(post, k.text)
		if suffix, _ := pr["completion"].(string); suffix != "" {
			text(suffix, k.textFaint)
		} else if query != "" && v.search == "bar" {
			it := v.data.items[v.data.selected]
			label, _ := it["label"].(string)
			if label != "" && label != query {
				text("   "+label, k.textFaint)
			}
		} else if query == "" {
			ph, _ := pr["placeholder"].(string)
			text(ph, k.textMuted)
		}
	})
}

func (v *pickerView) scopeBar(c *ui.Context, scopes []any) {
	r, k := v.fit.bar, v.k
	bar := ui.Row(c.Key("scope-bar-" + v.n.ID)).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).Gap(6).AlignItems(ui.Center)
	bar.Children(func() {
		pr := v.n.Props
		var active map[string]any
		for _, raw := range scopes {
			sc, _ := raw.(map[string]any)
			if sc["id"] == pr["scope"] {
				active = sc
				break
			}
		}
		q, _ := pr["query"].(string)
		pill := floatingPanel(c, k, ui.Row(c.Key("query-pill")), true).Height(r.H).Grow(1).MinWidth(130).
			Radius(r.H/2).AlignItems(ui.Center).Padding(0, 13).Gap(8)
		pill.Children(func() {
			lead := active
			if lead == nil {
				lead = v.data.items[v.data.selected]
			}
			if !v.lead(c, lead, 17) {
				ui.Icon(c, icon("search")).Size(15, 15).TextColor(k.textMuted)
			}
			v.query(c, q)
			item := v.data.items[v.data.selected]
			facts, _ := item["facts"].(map[string]any)
			for i := len(v.columns) - 1; i >= 0; i-- {
				if fact := facts[v.columns[i].id]; fact != nil && v.columns[i].format == "text" {
					v.a.tspRich(c, k, fact, 11.5, false).TextColor(k.textMuted).SingleLine().MaxWidthPercent(30).Ellipsis("…")
					return
				}
			}
			if count, ok := active["count"].(float64); ok {
				ui.Text(c, fmt.Sprint(int(count))).FontSize(11).TextColor(k.textMuted)
			}
		})
		if pill.Clicked() && active != nil {
			id, _ := active["id"].(string)
			v.act("scope", id)
		}
		// Typing gives the draft the full bar. Clearing the query
		// brings the other scopes back, without leaving the editor.
		if q != "" || len(scopes) == 0 {
			return
		}
		width := min(r.W-136, float32(len(scopes))*44)
		if active != nil {
			width = min(width, float32(len(scopes)-1)*44)
		}
		ui.ScrollHorizontal(c.Key("buttons")).Width(width).Height(r.H).Scrollbars(false).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				for _, raw := range scopes {
					sc, _ := raw.(map[string]any)
					if sc["id"] != pr["scope"] {
						v.scope(c, sc, true)
					}
				}
			})
		})
	})
	if bar.Pressed() {
		v.a.surfacePressed(v.t, v.p)
	}
}

func (v *pickerView) scopes(c *ui.Context, scopes []any) {
	k := v.k
	bar := ui.Column(c.Key("scopes")).Width(v.scopeW).Shrink(0).
		BorderWidth(0, 1, 0, 0).BorderColor(k.panelBorder).Background(k.text.Alpha(0.015))
	bar.Children(func() {
		if v.search == "list" {
			ui.Row(c.Key("scope-actions")).Height(38).Center().Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder).Children(func() { v.headActions(c) })
		}
		ui.Scroll(c.Key("scope-list")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(2).FillWidth().Padding(9, 8).Children(func() {
				group := ""
				var open *bool
				for _, raw := range scopes {
					sc, _ := raw.(map[string]any)
					if name, _ := sc["group"].(string); name != group {
						group, open = name, nil
						if v.rail || group == "" {
							ui.Box(c).Height(1).Background(k.panelBorder).Margin(5, 2)
						} else {
							open = v.p.tspScopeOpen(v.n.ID + "/" + group)
							header := ui.Row(c.Key("group-"+group)).AlignItems(ui.Center).Padding(11, 10, 5, 10).Cursor(ui.CursorPointer)
							header.Children(func() {
								ui.Text(c, group).Grow(1).FontSize(v.a.tspText(12)).TextColor(k.textMuted)
								if !*open || header.Hovered() {
									ch := ui.Icon(c, icon("chevron-down")).Size(12, 12).TextColor(k.textMuted)
									if !*open {
										ch.Rotate(-90)
									}
								}
							})
							if header.Clicked() {
								*open = !*open
							}
						}
					}
					if open == nil || *open {
						v.scope(c, sc, false)
					}
				}
			})
		})
	})
}

func (v *pickerView) scope(c *ui.Context, sc map[string]any, bubble bool) {
	id, _ := sc["id"].(string)
	label, _ := sc["label"].(string)
	label = tspPlain(sc["label"], label)
	active := v.n.Props["scope"] == id
	count, hasCount := sc["count"].(float64)
	tip := label
	if hasCount {
		tip += fmt.Sprintf(" · %d", int(count))
	}
	row := ui.Row(c.Key("scope-" + id)).AlignItems(ui.Center).Gap(8).Radius(8).Unselectable().Role(ui.RoleButton).Label(label)
	switch {
	case bubble:
		floatingPanel(c, v.k, row, true).Radius(19).Size(38, 38).Center().Shrink(0)
	case v.rail:
		row.Size(30, 30).Center()
	default:
		row.FillWidth().MinHeight(32).Padding(4, 8).Gap(6)
	}
	if pickerEnabled(row, sc, tip) {
		if !bubble {
			choiceHighlight(c, v.k, row, active)
		} else if row.Hovered() {
			row.Background(v.k.hover.Over(v.k.panel))
		}
		if row.Clicked() {
			v.act("scope", id)
		}
	}
	tspReveal(row, active)
	row.Children(func() {
		if !v.lead(c, sc, 18) && (v.rail || bubble) {
			ui.Text(c, tspMarkInitials(label)).FontSize(11).TextColor(v.k.text)
		}
		if !v.rail && !bubble {
			ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(v.a.tspText(13.5)).TextColor(v.k.text)
			if dot, _ := sc["dot"].(string); dot != "" && (sc["mark"] != nil || sc["icon"] != nil) {
				v.dot(c, dot)
			}
			if hasCount {
				ui.Text(c, fmt.Sprint(int(count))).FontSize(v.a.tspText(11.5)).TextColor(v.k.textMuted).Shrink(0)
			}
		}
	})
}

func (v *pickerView) dot(c *ui.Context, tone string) {
	col, ok := v.a.spanColor(v.k, tone)
	if !ok {
		col = v.k.textMuted
	}
	ui.Box(c).Size(6, 6).Radius(3).Background(col).Shrink(0)
}

func (v *pickerView) lead(c *ui.Context, it map[string]any, size float32) bool {
	if mark, ok := it["mark"].(map[string]any); ok {
		v.a.tspPickerMark(c, v.k, v.p, mark, size)
	} else if name, _ := it["icon"].(string); name != "" {
		if strings.HasPrefix(name, "provider:") {
			v.a.tspPickerMark(c, v.k, v.p, it, size)
		} else {
			v.a.tspIcon(c, v.k, name).Size(size-3, size-3).Shrink(0)
		}
	} else if dot, _ := it["dot"].(string); dot != "" {
		v.dot(c, dot)
	} else if role, _ := it["role"].(string); role != "" {
		v.a.tspIcon(c, v.k, role)
	} else {
		return false
	}
	return true
}

func (v *pickerView) timeline(c *ui.Context, it map[string]any) {
	ui.Box(c).Width(18).AlignSelf(ui.Stretch).Center().Children(func() {
		ui.Box(c).Width(1).Absolute().Top(-4).Bottom(-4).Left(8).Background(v.k.panelBorder)
		ui.Box(c).Size(18, 18).Radius(9).Background(v.k.panel).Center().Children(func() {
			if !v.lead(c, it, 16) {
				name := "circle-dot"
				switch it["node"] {
				case "user":
					name = "message-square"
				case "assistant":
					name = "bot"
				case "tool":
					name = "wrench"
				}
				ui.Icon(c, icon(name)).Size(13, 13).TextColor(v.k.textMuted)
			}
		})
	})
}

var pickerTabIcons = map[string]string{
	"all": "layout-grid", "chat": "message-square", "tiny": "zap", "image": "image", "search": "search",
	"tts": "volume", "stt": "mic", "judge": "scale", "embedding": "binary", "rerank": "list-ordered", "video": "video",
}

func (v *pickerView) tabs(c *ui.Context, tabs []any) {
	ui.ScrollHorizontal(c.Key("tabstrip")).FillWidth().Shrink(0).Height(42).Scrollbars(false).Children(func() {
		ui.Row(c).Margin(7, 14, 5, 14).Padding(2).AlignItems(ui.Center).Radius(7).Background(v.k.text.Alpha(0.04)).Children(func() {
			for _, raw := range tabs {
				m, _ := raw.(map[string]any)
				id, _ := m["id"].(string)
				label, _ := m["label"].(string)
				label = tspPlain(m["label"], label)
				active := id == v.n.Props["tab"]
				tip := label
				if count, ok := m["count"].(float64); ok {
					tip += fmt.Sprintf(" · %d", int(count))
				}
				btn := ui.Row(c.Key("tab-"+id)).Height(26).Gap(6).Padding(0, 9).Radius(5).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(label).Tooltip(tip).Shrink(0)
				choiceHighlight(c, v.k, btn, active)
				tspReveal(btn, active)
				btn.Children(func() {
					name, _ := m["icon"].(string)
					svg := tspIconSVG(name)
					if glyph := pickerTabIcons[id]; svg == nil && glyph != "" {
						svg = icon(glyph)
					}
					if svg != nil {
						ui.Icon(c, svg).Size(14, 14).TextColor(v.k.text)
					}
					if len(tabs) <= 4 || active || svg == nil {
						ui.Text(c, label).FontSize(v.a.tspText(12)).TextColor(v.k.text).SingleLine()
					}
				})
				if btn.Clicked() {
					v.act("tab", id)
				}
			}
		})
	})
}
