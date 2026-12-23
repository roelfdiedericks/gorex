package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A group changes its buttons' look, never their identities or actions.
type tspButtonGroup struct {
	variant, size string
}

func (a *App) tspButtons(c, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	variant, _ := n.Props["variant"].(string)
	size, _ := n.Props["size"].(string)
	label, _ := n.Props["label"].(string)
	group := ui.Row(key).AlignItems(ui.Center).Radius(7).Role(ui.RoleGroup).Label(label).MinWidth(0).Shrink(1)
	switch variant {
	case "toolbar":
		group.Role(ui.RoleToolbar).Gap(2).Padding(3).Background(k.hover)
	case "split":
		group.Gap(1).Dividers(1, k.tabSep).Background(k.card).Clip()
	default:
		variant = "joined"
		group.Gap(1).Dividers(1, k.panelBorder).Border(1, k.panelBorder).Background(k.card).Clip()
	}
	group.Children(func() {
		was, inRow := a.tspGroup, a.tspInRow
		a.tspGroup, a.tspInRow = tspButtonGroup{variant, size}, true
		for _, ch := range n.Children {
			a.tspNode(c, k, t, p, sf, ch)
		}
		a.tspGroup, a.tspInRow = was, inRow
	})
	return group
}

func tspButtonDisabled(n *rex.TSPNode) bool {
	busy, _ := n.Props["busy"].(bool)
	off, _ := tspMenuDisabled(n.Props["disabled"])
	return busy || off
}

func tspMenuDisabled(value any) (bool, string) {
	off, _ := value.(bool)
	why, _ := value.(string)
	return off || why != "", why
}

const tspMenuDepth = 16

type tspMenuItem struct {
	id, label, icon, detail string
	header, reason, radio   string
	keys                    []any
	disabled, danger        bool
	separator, submenu      bool
	items                   []tspMenuItem
	// check distinguishes an explicit false from a plain command. Keep
	// the program's value apart from the mark the pointer has flipped.
	check, initial, checked bool
	active, hovered         bool
}

// tspMenuItems reads both menu.items and actions.menu. A hidden Copy
// also suppresses the context menu's implicit Copy. An empty or truncated
// submenu is still a parent, never a command named after it.
func tspMenuItems(entries []any, depth int) (rows []tspMenuItem, hideCopy bool) {
	if depth >= tspMenuDepth || len(entries) == 0 {
		return nil, false
	}
	seen := make(map[string]bool)
	for _, entry := range entries {
		var r tspMenuItem
		m, _ := entry.(map[string]any)
		if m != nil {
			r.id, _ = m["id"].(string)
			if hidden, _ := m["hidden"].(bool); hidden {
				hideCopy = hideCopy || r.id == "copy"
				continue
			}
			if header, ok := m["header"].(string); ok {
				if strings.TrimSpace(header) != "" {
					rows = append(rows, tspMenuItem{header: header})
				}
				continue
			}
		} else {
			r.id, _ = entry.(string)
			if r.id == "-" {
				rows = append(rows, tspMenuItem{separator: true})
				continue
			}
		}
		if strings.TrimSpace(r.id) == "" || seen[r.id] {
			continue
		}
		seen[r.id] = true
		r.label, _ = m["label"].(string)
		if r.label == "" {
			r.label = tspActLabel(r.id)
		}
		r.icon, _ = m["icon"].(string)
		r.detail, _ = m["detail"].(string)
		r.danger, _ = m["danger"].(bool)
		r.disabled, r.reason = tspMenuDisabled(m["disabled"])
		switch keys := m["keys"].(type) {
		case string:
			if keys != "" {
				r.keys = []any{keys}
			}
		case []any:
			for _, key := range keys {
				if s, ok := key.(string); ok && s != "" {
					r.keys = append(r.keys, s)
				}
			}
		}
		r.initial, r.check = m["checked"].(bool)
		r.checked = r.initial
		r.radio, _ = m["radio"].(string)
		if children, ok := m["items"]; ok {
			r.submenu = true
			entries, _ := children.([]any)
			r.items, _ = tspMenuItems(entries, depth+1)
			r.disabled = r.disabled || len(r.items) == 0
		}
		rows = append(rows, r)
	}
	return rows, hideCopy
}

// The pointer owns open and the marks only until the corresponding prop
// changes. IDs in path name the expanded submenu at each level.
type tspMenuState struct {
	node     *rex.TSPNode
	rev      uint64
	items    []tspMenuItem
	open     bool
	wireOpen any // nil, false and true are three different inputs
	active   string
	path     [tspMenuDepth]string
}

func (s *tspMenuState) hear(n *rex.TSPNode) {
	if s.node == n && s.rev == n.Rev {
		return
	}
	if s.node != n {
		*s = tspMenuState{node: n}
	}
	s.rev = n.Rev
	open, ok := n.Props["open"].(bool)
	var wire any
	if ok {
		wire = open
	}
	active, _ := n.Props["active"].(string)
	if wire != s.wireOpen || active != s.active {
		s.path = [tspMenuDepth]string{}
	}
	if wire != s.wireOpen {
		s.open, s.wireOpen = open, wire
	}
	s.active = active
	entries, _ := n.Props["items"].([]any)
	rows, _ := tspMenuItems(entries, 0)
	if len(s.items) != 0 {
		reset := make(map[string]bool)
		tspMenuCarry(rows, s.items, reset, s.path[:])
		if len(reset) != 0 {
			tspMenuResetRadios(rows, reset)
		}
	}
	s.items = rows
	if active != "" {
		tspMenuActive(rows, active)
	}
}

// Match IDs within their own menu, so a new label, a reorder or an
// unrelated update doesn't undo a click. Radios change as a group, even
// when the program changes just one of its members in another submenu.
func tspMenuCarry(rows, prev []tspMenuItem, reset map[string]bool, path []string) {
	byID := make(map[string]*tspMenuItem, len(prev))
	for i := range prev {
		if prev[i].id != "" {
			byID[prev[i].id] = &prev[i]
		}
	}
	pointed := false
	for i := range rows {
		r := &rows[i]
		if r.id == "" {
			continue
		}
		old := byID[r.id]
		var children []tspMenuItem
		var branch []string
		if old != nil {
			delete(byID, r.id)
			children = old.items
			r.hovered = old.hovered
			if len(path) > 0 && path[0] == r.id && !r.disabled && r.submenu == old.submenu {
				pointed, branch = true, path[1:]
			}
			if r.radio == old.radio && r.check == old.check && r.initial == old.initial && r.submenu == old.submenu {
				r.checked = old.checked
			} else {
				if old.radio != "" {
					reset[old.radio] = true
				}
				if r.radio != "" {
					reset[r.radio] = true
				}
			}
		} else if r.radio != "" && r.initial {
			reset[r.radio] = true
		}
		if len(r.items)+len(children) > 0 {
			tspMenuCarry(r.items, children, reset, branch)
		}
	}
	if !pointed {
		clear(path)
	}
	// Losing the picked row must not leave its siblings forced off.
	for _, old := range byID {
		if old.radio != "" && (old.initial || old.checked) {
			reset[old.radio] = true
		}
		if len(old.items) > 0 {
			tspMenuCarry(nil, old.items, reset, nil)
		}
	}
}

func tspMenuResetRadios(rows []tspMenuItem, reset map[string]bool) {
	for i := range rows {
		r := &rows[i]
		if reset[r.radio] {
			r.checked = r.initial
		}
		if len(r.items) > 0 {
			tspMenuResetRadios(r.items, reset)
		}
	}
}

func tspMenuActive(rows []tspMenuItem, id string) bool {
	for i := range rows {
		r := &rows[i]
		if r.id == id || len(r.items) > 0 && tspMenuActive(r.items, id) {
			r.active = true
			return true
		}
	}
	return false
}

func tspMenuRadio(rows []tspMenuItem, pick *tspMenuItem) {
	for i := range rows {
		r := &rows[i]
		if r.radio == pick.radio {
			r.checked = r == pick
		}
		if len(r.items) > 0 {
			tspMenuRadio(r.items, pick)
		}
	}
}

func (a *App) tspMenuControl(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	btn := a.tspSmallButton(c, key, k, n)
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if sf.Closed || sf.NoListen {
		delete(p.tspMenus, id)
		return btn.Disabled(true).Expanded(false)
	}
	s := p.tspMenus[id]
	if s == nil {
		if p.tspMenus == nil {
			p.tspMenus = make(map[tspViewKey]*tspMenuState)
		}
		s = &tspMenuState{}
		p.tspMenus[id] = s
	}
	s.hear(n)
	if tspButtonDisabled(n) || a.tspReviewControl(c, p, sf, n, btn) {
		s.open = false
		return btn.Expanded(false)
	}
	if btn.Clicked() {
		s.open = !s.open
		s.path = [tspMenuDepth]string{}
		a.tspDispatch(p, sf, n, map[string]any{"ev": "toggle", "open": s.open})
	}
	if !s.open {
		return btn.Expanded(false)
	}
	v := tspMenuView{a: a, k: k, state: s, bounds: p.hostBounds}
	v.dense = n.Props["variant"] == "dense"
	v.end = n.Props["align"] == "end"
	v.level(c, btn, s.items, 0)
	if v.pick != nil || v.dismissed {
		s.open = false
		s.path = [tspMenuDepth]string{}
		close := map[string]any{"ev": "toggle", "open": false}
		if r := v.pick; r != nil {
			ev := map[string]any{"ev": "action", "act": r.id}
			if r.radio != "" {
				tspMenuRadio(s.items, r)
				ev["checked"] = true
			} else if r.check {
				r.checked = !r.checked
				ev["checked"] = r.checked
			}
			a.tspDispatch(p, sf, n, ev, close)
		} else {
			a.tspDispatch(p, sf, n, close)
		}
		c.Invalidate()
	}
	return btn.Expanded(s.open)
}

// tspMenuView lives for one build. All levels belong to the trigger's
// popover through AttachTo, so a press in a child isn't an outside press.
type tspMenuView struct {
	a          *App
	k          *colors
	state      *tspMenuState
	bounds     ui.Rect
	dense, end bool
	pick       *tspMenuItem
	dismissed  bool
}

func (v *tspMenuView) level(c *ui.Context, anchor ui.Element, rows []tspMenuItem, depth int) {
	open := true
	pop := ui.PopoverBase(c, anchor, &open, func(panel ui.Element) {
		floatingPanel(c, v.k, panel, true).Role(ui.RoleMenu).KeepFocus().Padding(5).Font(v.a.tspLook().font).Clip()
		h := v.place(c, panel, anchor, depth)
		var next ui.Element
		var sub *tspMenuItem
		ui.Scroll(c.Key("options")).FillWidth().MaxHeight(h).MinHeight(0).Shrink(1).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Children(func() {
				for i := range rows {
					r := &rows[i]
					switch {
					case r.separator:
						ui.Box(c).Height(1).FillWidth().Background(v.k.panelBorder).MarginY(3)
					case r.header != "":
						ui.Text(c, r.header).FontSize(v.a.tspText(12)).TextColor(v.k.textMuted).Padding(4, 8)
					default:
						el := v.row(c, r, depth)
						if r.submenu && !r.disabled && v.expanded(r, depth) {
							next, sub = el, r
						}
					}
				}
			})
		})
		if sub != nil && v.expanded(sub, depth) {
			v.level(c, next, sub.items, depth+1)
		}
	})
	// A press in the parent is outside a child, but not the whole menu.
	if pop.Dismissed() && (depth == 0 || !pop.PressedOutside()) {
		v.dismissed = true
	}
}

func (v *tspMenuView) expanded(r *tspMenuItem, depth int) bool {
	if id := v.state.path[depth]; id != "" {
		return id == r.id
	}
	return r.active
}

// MyGo flips at the window edge. In a split window choose the side
// within the pane first, and constrain the scroll to the room there.
func (v *tspMenuView) place(c *ui.Context, panel, anchor ui.Element, depth int) float32 {
	b := v.bounds
	if b.W <= 0 || b.H <= 0 {
		b.W, b.H = c.Size()
	}
	r := anchor.Bounds()
	if r.W == 0 {
		c.Invalidate() // a program-opened menu may precede its anchor's layout
	}
	left, right := b.X+4, b.X+b.W-4
	top, bottom := b.Y+4, b.Y+b.H-4
	w := max(1, min(320, right-left))
	h := max(1, min(360, bottom-top))
	at, self := ui.AnchorBottomLeft, ui.AnchorTopLeft
	x := r.X
	if depth > 0 {
		at, self = ui.AnchorTopRight, ui.AnchorTopLeft
		x = r.X + r.W
		if x+w > right && r.X-left > right-x {
			at, self = ui.AnchorTopLeft, ui.AnchorTopRight
			x = r.X - w
		}
		if r.Y+h > bottom && r.Y+r.H-top > bottom-r.Y {
			at, self = ui.AnchorBottomRight, ui.AnchorBottomLeft
			if x < r.X {
				at, self = ui.AnchorBottomLeft, ui.AnchorBottomRight
			}
			h = min(h, r.Y+r.H-top)
		} else {
			h = min(h, bottom-r.Y)
		}
	} else {
		below, above := bottom-r.Y-r.H-4, r.Y-top-4
		if below < h && above > below {
			at, self = ui.AnchorTopLeft, ui.AnchorBottomLeft
			panel.MarginBottom(4)
			h = min(h, above)
		} else {
			panel.MarginTop(4)
			h = min(h, below)
		}
		if v.end {
			x += r.W - w
		}
	}
	shift := max(left, min(x, right-w))
	if depth == 0 {
		shift -= r.X
	} else {
		shift -= x
	}
	panel.AttachTo(anchor, at, self).MarginLeft(shift).Width(w)
	return max(1, h-10)
}

func (v *tspMenuView) row(c *ui.Context, r *tspMenuItem, depth int) ui.Element {
	a, k := v.a, v.k
	pad := float32(6)
	if v.dense {
		pad = 3
	}
	el := ui.Row(c.Key(r.id)).Gap(8).AlignItems(ui.Center).Padding(pad, 8).Radius(6).FillWidth().Unselectable().
		Role(ui.RoleMenuItem).Label(r.label).KeepFocus()
	hover := el.Hovered()
	if r.disabled {
		el.Disabled(true)
		if r.reason != "" {
			el.Tooltip(r.reason)
		}
	} else {
		el.Cursor(ui.CursorPointer)
		click := el.Clicked()
		if click || hover && !r.hovered {
			v.state.path[depth] = r.id
			clear(v.state.path[depth+1:])
		}
		if click && !r.submenu {
			v.pick = r
		}
	}
	r.hovered = hover
	switch {
	case r.submenu:
		el.HasPopup(ui.PopupMenu).Expanded(!r.disabled && v.expanded(r, depth))
	case r.radio != "":
		el.Role(ui.RoleMenuItemRadio).Checked(r.checked)
	case r.check:
		el.Role(ui.RoleMenuItemCheckBox).Checked(r.checked)
	}
	if r.active || r.submenu && v.expanded(r, depth) {
		el.Background(k.panelSel)
	} else if hover && !r.disabled {
		el.Background(k.hover)
	}
	tspReveal(el, r.active)
	col := k.text
	if r.danger {
		col = c.Theme().Danger
	}
	el.Children(func() {
		ui.Box(c).Size(14, 14).Center().Shrink(0).Children(func() {
			switch {
			case r.radio != "":
				dot := ui.Box(c).Size(12, 12).Radius(6).Border(1, k.textMuted).Center()
				if r.checked {
					dot.BorderColor(c.Theme().Accent).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(c.Theme().Accent)
					})
				}
			case r.checked:
				ui.Icon(c, icon("check")).Size(14, 14).TextColor(c.Theme().Accent)
			case r.icon != "":
				a.tspIcon(c, k, r.icon).TextColor(col)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, r.label).FontSize(a.tspText(13)).TextColor(col)
			if r.detail != "" {
				ui.Text(c, r.detail).FontSize(a.tspText(12)).TextColor(k.textMuted)
			}
		})
		if len(r.keys) > 0 {
			a.tspKeys(c, k, r.keys)
		}
		if r.submenu {
			ui.Icon(c, icon("chevron-down")).Rotate(-90).Size(12, 12).TextColor(k.textMuted).Shrink(0)
		}
	})
	return el
}
