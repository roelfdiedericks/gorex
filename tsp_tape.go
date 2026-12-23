package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The Tape owns the keys while it is the top sheet. In particular the
// terminal must not see the Escape that also returns to the tray.
func (p *Pane) frontTape() *rex.TSPNode {
	for i := len(p.surfaces) - 1; i >= 0; i-- {
		sf := &p.surfaces[i]
		layer := tspLayer(sf)
		if sf.Closed || sf.NoListen || layer == nil || workFlag(layer, "hidden") {
			continue
		}
		for j := len(layer.Children) - 1; j >= 0; j-- {
			ov := layer.Children[j]
			if workFlag(ov, "hidden") {
				continue
			}
			if ov.Props["role"] == "omp.overlay.tape" {
				for _, n := range ov.Children {
					if n.Props["role"] == "omp.tape" && !workFlag(n, "hidden") {
						return n
					}
				}
			}
			if ov.Kind == "overlay" || ov.Kind == "picker" || ov.Kind == "prefs" {
				return nil
			}
		}
	}
	return nil
}

// Open the thread before asking the program to remove our event target.
func tapeActs(act, ref string) []map[string]any {
	event := func(name, value string) map[string]any {
		return map[string]any{"ev": "action", "act": name, "value": value}
	}
	switch {
	case act == "fleet.tape":
		return []map[string]any{event(act, "off")}
	case act == "tray.thread" && ref != "":
		return []map[string]any{event(act, ref), event("fleet.tape", "off")}
	case act == "tray.retry" && ref != "":
		return []map[string]any{event(act, ref)}
	}
	return nil
}

type tapeView struct {
	tapeModel
	press, last float32
	dragged     bool
}

// Frame-local geometry and colors. The pane keeps only tapeView.
type tapePanel struct {
	*tapeView
	a     *App
	p     *Pane
	sf    *rex.Surface
	k     *colors
	font  ui.Span
	ink   [5]ui.Color
	alert ui.Color
	nameW float32
	small bool
	short bool
}

func (v *tapePanel) send(act, ref string) {
	if v.p.tspTapeModal == v.node {
		v.a.tspDispatch(v.p, v.sf, v.node, tapeActs(act, ref)...)
	}
}

func (v *tapePanel) lane() *tapeLane {
	if v.selected < 0 || v.selected >= len(v.lanes) {
		return nil
	}
	return v.lanes[v.selected]
}

func (v *tapePanel) moment() *tapeSpan {
	if l := v.lane(); l != nil {
		if i := v.indexAt(v.cursor); i >= 0 {
			return &l.spans[i]
		}
	}
	return nil
}

func (v *tapePanel) keys(c *ui.Context, root ui.Element) {
	for _, key := range [...]ui.Key{ui.KeyEscape, ui.KeyEnter, ui.KeyHome, ui.KeyEnd, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight,
		ui.KeyComma, ui.KeyPeriod, ui.KeyW, ui.KeyS, ui.KeyEqual, ui.KeyMinus, ui.KeyA, ui.KeyD, ui.Key0, ui.KeyF, ui.KeyTab} {
		if !root.Shortcut(0, key) {
			continue
		}
		switch key {
		case ui.KeyEscape:
			if !c.ShortcutRepeated() {
				v.send("fleet.tape", "")
			}
		case ui.KeyEnter:
			if l := v.lane(); l != nil && !c.ShortcutRepeated() {
				v.send("tray.thread", l.ref)
			}
		case ui.KeyUp:
			v.pick(max(0, v.selected-1))
		case ui.KeyDown:
			v.pick(min(len(v.lanes)-1, v.selected+1))
		case ui.KeyLeft:
			v.move(-1)
		case ui.KeyRight:
			v.move(1)
		case ui.KeyComma:
			v.step(-1)
		case ui.KeyPeriod:
			v.step(1)
		case ui.KeyHome:
			v.seek(v.start)
		case ui.KeyEnd:
			v.seek(v.now)
		case ui.KeyW, ui.KeyEqual:
			v.zoom(1.6, v.x(v.cursor))
		case ui.KeyS, ui.KeyMinus:
			v.zoom(1/1.6, v.x(v.cursor))
		case ui.KeyA:
			v.pan(-0.2)
		case ui.KeyD:
			v.pan(0.2)
		case ui.Key0:
			v.fit()
		case ui.KeyF:
			if s := v.moment(); s != nil {
				v.focus(s)
			}
		}
	}
	root.Shortcut(ui.Shift, ui.KeyTab)
	if root.Shortcut(ui.Shift, ui.KeyEqual) {
		v.zoom(1.6, v.x(v.cursor))
	}
}

func (a *App) tspTape(c, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if p.tspTapes == nil {
		p.tspTapes = make(map[tspViewKey]*tapeView)
	}
	state := p.tspTapes[id]
	if state == nil || state.node != n {
		state = new(tapeView)
		p.tspTapes[id] = state
	}
	state.sync(n)
	root := ui.Column(key).Fill().MinHeight(0).Clip().Role(ui.RoleGroup).Label("Work Tape").Unselectable()
	w, h := p.hostBounds.W, p.hostBounds.H
	v := &tapePanel{tapeView: state, a: a, p: p, sf: sf, k: k,
		font: ui.Span{Font: a.tspLook().font, Size: a.tspText(11)},
		nameW: min(a.tspText(186), w*0.31), small: w < a.tspText(710), short: h < a.tspText(470)}
	v.palette(c)
	if p.tspTapeModal == n {
		root.Focusable().KeepFocus().FocusRing(false)
		if t.Focus == p && a.tab() == t {
			root.Focus(ui.FocusOptions{PreventScroll: true})
		}
		v.keys(c, root)
	}
	root.Children(func() {
		v.header(c)
		if len(v.lanes) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Gap(6).Children(func() {
				v.label(c, "No activity yet", 15).Bold()
				v.label(c, "Agent and job steps will appear here.", 12).TextColor(k.textMuted)
			})
			return
		}
		v.axis(c)
		ui.Scroll(c.Key("lanes")).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
			for i, l := range v.lanes {
				v.track(c, i, l)
			}
		})
		if l := v.lane(); l != nil {
			ui.Row(c.Key("details")).FillWidth().Height(min(a.tspText(192), h*0.32)).AlignItems(ui.Stretch).Shrink(0).
				BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder).Children(func() {
				v.steps(c, l)
				v.inspect(c, l)
			})
		}
		if !v.short {
			ui.Row(c).Padding(8, 14).Gap(12).FillWidth().Shrink(0).Background(k.hover).Children(func() {
				v.label(c, "Time cursor  "+tapeTime(v.cursor-v.start), 12).Bold().Shrink(0)
				if v.follow {
					v.label(c, "Following live edge", 12).TextColor(k.textMuted)
				}
				ui.Box(c).Grow(1)
				v.label(c, "← → time    ↑ ↓ lane    , . step    W S zoom    A D pan    F focus    0 fit    Enter open    Esc back", 11).TextColor(k.textMuted)
			})
		}
	})
	return root
}

func tapeTime(ms float64) string {
	s := int(math.Round(max(ms, 0) / 1000))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func (v *tapePanel) label(c *ui.Context, s string, size float32) ui.Element {
	return ui.Text(c, s).TextColor(v.k.text).FontSize(v.a.tspText(size)).SingleLine().MinWidth(0).Ellipsis("…")
}

func (v *tapePanel) header(c *ui.Context) {
	failed := 0
	for _, l := range v.lanes {
		if l.status == "failed" {
			failed++
		}
	}
	ui.Column(c.Key("title")).Gap(3).FillWidth().Shrink(0).Padding(8, 14, 5, 14).Children(func() {
		ui.Row(c).AlignItems(ui.Center).FillWidth().Gap(9).Children(func() {
			v.label(c, "Work Tape", 17).Bold()
			if v.follow {
				v.label(c, "LIVE", 11).Bold().TextColor(v.ink[0]).Background(v.ink[0].Alpha(0.10)).Padding(2, 7).Radius(10)
			}
			ui.Box(c).Grow(1)
			if ui.Button(c.Key("back"), "Back to Glance").Tooltip("Escape").KeepFocus().Clicked() {
				v.send("fleet.tape", "")
			}
		})
		ui.Row(c).AlignItems(ui.Center).Gap(6).FillWidth().Children(func() {
			v.label(c, fmt.Sprintf("%d lanes  ·  %s elapsed", len(v.lanes), elapsedText((v.now-v.start)/1000)), 12).TextColor(v.k.textMuted)
			if failed > 0 {
				v.label(c, fmt.Sprintf("%d failed", failed), 12).TextColor(v.alert).Shrink(0)
			}
			ui.Box(c).Grow(1)
			if iconButton(c.Key("minus"), v.k, "minus", "Zoom out", 24, 14).KeepFocus().Clicked() {
				v.zoom(1/1.6, v.x(v.cursor))
			}
			if ui.Button(c.Key("fit"), "Fit").KeepFocus().Tooltip("Show the full timeline (0)").Clicked() {
				v.fit()
			}
			if iconButton(c.Key("plus"), v.k, "plus", "Zoom in", 24, 14).KeepFocus().Clicked() {
				v.zoom(1.6, v.x(v.cursor))
			}
			if ui.Button(c.Key("follow"), "Follow live").KeepFocus().Tooltip("End").AccessSelected(v.follow).Clicked() {
				v.seek(v.now)
			}
		})
	})
}

func tapeUntil(s *tapeSpan, now float64) float64 {
	if s.t1 != 0 {
		return s.t1
	}
	return now
}

func (v *tapePanel) steps(c *ui.Context, lane *tapeLane) {
	at := v.indexAt(v.cursor)
	ui.Column(c.Key("steps-" + lane.ref)).Grow(1).MinWidth(0).Basis(0).Padding(8, 10).Gap(4).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).FillWidth().Shrink(0).Children(func() {
			v.label(c, "Steps · "+lane.name, 12).Bold().Grow(1)
			v.label(c, fmt.Sprintf("%d steps", len(lane.spans)), 11).TextColor(v.k.textMuted)
		})
		ui.Scroll(c).FillWidth().MinHeight(0).Grow(1).Children(func() {
			if len(lane.spans) == 0 {
				v.label(c, "No steps yet", 12).TextColor(v.k.textMuted)
			}
			for i := range lane.spans {
				s := &lane.spans[i]
				v.stepRow(c, lane, s, nil, i == at)
				for j := range s.commands {
					cmd := &s.commands[j]
					v.stepRow(c, lane, cmd, s, i == at && cmd.t0 <= v.cursor && v.cursor <= tapeUntil(cmd, v.now))
				}
			}
		})
	})
}

func (v *tapePanel) stepRow(c *ui.Context, lane *tapeLane, s, parent *tapeSpan, active bool) {
	row := ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(8).Padding(5, 7).Radius(5).
		Role(ui.RoleButton).Label(s.label).KeepFocus().Tooltip(s.label).Cursor(ui.CursorPointer)
	if active {
		row.Background(v.k.panelSel)
	} else if row.Hovered() {
		row.Background(v.k.hover)
	}
	tspReveal(row, active)
	row.Children(func() {
		col := v.color(lane, s)
		if parent == nil {
			if !v.small {
				v.label(c, tapeTime(s.t0-v.start), 11).TextColor(v.k.textMuted).Width(v.a.tspText(54)).Shrink(0)
			}
			ui.Box(c).Size(8, 8).Radius(2).Background(col).Shrink(0)
		} else {
			ui.Box(c).Width(15).Shrink(0)
			ui.Icon(c, icon("terminal")).Size(13, 13).TextColor(col).Shrink(0)
		}
		label := v.label(c, s.label, 12).Grow(1)
		if s.state == "err" {
			label.TextColor(v.alert)
		}
		if parent != nil {
			if s.runs > 1 {
				v.label(c, fmt.Sprintf("×%d", s.runs), 11).Shrink(0)
			}
			if !v.small {
				width := max(1, tapeUntil(parent, v.now)-parent.t0)
				from, to := (s.t0-parent.t0)/width, (tapeUntil(s, v.now)-parent.t0)/width
				ui.Box(c).Size(60, 5).Clip().Shrink(0).Radius(3).Background(v.k.hover).Children(func() {
					ui.Box(c).Absolute().LeftPercent(float32(100*max(0, min(1, from)))).WidthPercent(float32(100*max(0, min(1, to-from)))).FillHeight().Background(col)
				})
			}
		}
		if !v.small {
			v.label(c, v.stateLabel(s), 11).TextColor(col).Shrink(0)
			v.label(c, elapsedText((tapeUntil(s, v.now)-s.t0)/1000), 11).Width(v.a.tspText(56)).TextAlign(ui.End).TextColor(v.k.textMuted).Shrink(0)
		}
	})
	if twice := row.DoubleClicked(); twice || row.Clicked() {
		v.seek(s.t0)
		if twice {
			v.focus(s)
		}
		c.Invalidate()
	}
}

func (v *tapePanel) stateLabel(s *tapeSpan) string {
	switch s.state {
	case "err":
		return "Failed"
	case "ok":
		return "Done"
	case "run":
		return "Running"
	case "wait":
		return "Waiting"
	}
	return workCapitalized(s.state)
}

func (v *tapePanel) inspect(c *ui.Context, l *tapeLane) {
	s := v.moment()
	width := float32(36)
	if v.small {
		width = 53
	}
	ui.Column(c.Key("moment")).WidthPercent(width).Padding(8, 12).Gap(5).Background(v.k.hover).Children(func() {
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).Gap(5).FillWidth().Children(func() {
				v.label(c, "Moment", 12).Bold()
				if s == nil {
					v.label(c, "No step at this time", 12).TextColor(v.k.textMuted)
					return
				}
				v.label(c, v.stateLabel(s)+"  ·  "+tapeKinds[tapeCategory(l, s)], 12).TextColor(v.color(l, s)).Bold()
				ui.Text(c, s.label).TextColor(v.k.text).FontSize(v.a.tspText(14))
				end := tapeUntil(s, v.now)
				v.label(c, l.name+"  ·  "+tapeTime(s.t0-v.start)+" → "+tapeTime(end-v.start)+"  ·  "+elapsedText((end-s.t0)/1000), 11).TextColor(v.k.textMuted)
				v.target(c, l, s)
			})
		})
		ui.Row(c).FillWidth().Wrap().Gap(5).Justify(ui.End).Shrink(0).Children(func() {
			if l.status == "failed" && ui.Button(c.Key("retry"), "Retry").Tooltip("Retry "+l.name).KeepFocus().Clicked() {
				v.send("tray.retry", l.ref)
			}
			label := "Open agent thread"
			if l.kind == "job" {
				label = "Open job output"
			}
			if ui.PrimaryButton(c.Key("open"), label).KeepFocus().Clicked() {
				v.send("tray.thread", l.ref)
			}
		})
	})
}

// A file or URL only opens on its own explicit click. Opening either
// locally leaves the Tape (including its cursor) in place.
func (v *tapePanel) target(c *ui.Context, lane *tapeLane, s *tapeSpan) {
	dest := s.targetValue
	if dest == "" {
		return
	}
	label := ""
	switch s.targetKind {
	case "agent", "job":
		if dest == lane.ref {
			return
		}
		label = "Open " + s.targetKind
	case "file":
		label = "Open file"
	case "url":
		if !webURL(dest) {
			return
		}
		label = "Open link"
	default:
		return
	}
	if !ui.Button(c.Key("target-"+dest), label).Tooltip(dest).KeepFocus().Clicked() {
		return
	}
	switch s.targetKind {
	case "file":
		if tspFileHref(dest) != "" {
			v.a.tspOpenLink(c, v.p, dest)
			return
		}
		view := v.a.openFileBy(v.p, mediaPath(v.p, dest), c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0)
		if s.targetLine > 0 {
			v.a.markLines(view, &lineMarks{line: s.targetLine - 1})
		}
	case "url":
		v.a.tspOpenLink(c, v.p, dest)
	default:
		v.send("tray.thread", dest)
	}
}
