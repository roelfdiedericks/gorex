package main

import (
	"math"

	"github.com/egoist/mygo/ui"
)

var tapeKinds = [...]string{"Explore", "Edit", "Run", "Agents", "Other"}

func tapeCategory(l *tapeLane, s *tapeSpan) int {
	switch s.tool {
	case "read", "grep", "glob", "find", "lsp", "ast_grep", "web_search", "fetch", "browser", "github", "gitlab", "recall":
		return 0
	case "edit", "write", "ast_edit", "notebook", "memory_edit":
		return 1
	case "bash", "eval", "debug", "python", "ssh", "security_scan":
		return 2
	case "task", "wait":
		return 3
	case "":
		if l.kind == "job" {
			return 2
		}
	}
	return 4
}

func (v *tapePanel) palette(c *ui.Context) {
	base, _ := v.a.spanColor(v.k, "accent")
	hue := math.Atan2(math.Sqrt(3)*(float64(base.G)-float64(base.B)), 2*float64(base.R)-float64(base.G)-float64(base.B)) * 180 / math.Pi
	for i, turn := range [...]float32{0, -70, 85, 137} {
		col := ui.RGB(cssHSL(float32(hue)+turn, 0.65, 0.5))
		v.ink[i] = legible(col, v.k.panel, v.k.text, 4.5)
	}
	v.ink[4] = v.k.textMuted
	v.alert = legible(c.Theme().Danger, v.k.panel, v.k.text, 4.5)
}

func (v *tapePanel) color(l *tapeLane, s *tapeSpan) ui.Color {
	if s.state == "err" {
		return v.alert
	}
	return v.ink[tapeCategory(l, s)]
}

func (v *tapePanel) axis(c *ui.Context) {
	if !v.short {
		ui.Row(c.Key("overview")).FillWidth().Padding(5, 14).AlignItems(ui.Center).Shrink(0).Children(func() {
			legend := ui.Row(c).Width(v.nameW).GapX(10).GapY(2).Wrap().Shrink(0)
			legend.Children(func() {
				if v.small {
					v.label(c, "Overview", 11).TextColor(v.k.textMuted)
					return
				}
				for i, name := range tapeKinds {
					ui.Row(c).AlignItems(ui.Center).Width(v.nameW/2-8).Gap(6).Children(func() {
						ui.Box(c).Size(8, 8).Background(v.ink[i]).Radius(2)
						v.label(c, name, 11).TextColor(v.k.textMuted)
					})
				}
			})
			over := ui.Box(c).Grow(1).MinWidth(0).Height(v.a.tspText(47)).Clip().Background(v.k.hover).Radius(5).Draw(v.density)
			v.timelineInput(over, nil, true)
		})
	}
	ui.Row(c.Key("axis")).FillWidth().Padding(0, 14).Shrink(0).AlignItems(ui.Center).Children(func() {
		v.label(c, "Thread / job", 12).TextColor(v.k.textMuted).Width(v.nameW).Shrink(0)
		ruler := ui.Box(c).Height(v.a.tspText(29)).Grow(1).MinWidth(0).Clip().Draw(v.ruler)
		v.timelineInput(ruler, nil, false)
	})
}

func (v *tapePanel) density(pt *ui.Painter, r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	row := r.H / float32(len(tapeKinds))
	for _, l := range v.lanes {
		for i := range l.spans {
			s := &l.spans[i]
			cat := tapeCategory(l, s)
			x := r.W * float32(v.overview(s.t0))
			end := r.W * float32(v.overview(tapeUntil(s, v.now)))
			bar := ui.Rect{X: r.X + x, Y: r.Y + float32(cat)*row, W: max(1, end-x), H: max(row-1, 1)}
			pt.Fill(bar, v.ink[cat].Alpha(0.68), 1)
			if s.state == "err" {
				pt.Line(bar.X, r.Y+r.H-1, bar.X+bar.W, r.Y+r.H-1, 2, v.alert)
			}
		}
	}
	if v.width < v.length {
		left, right := r.W*float32(v.overview(v.at(0))), r.W*float32(v.overview(v.at(1)))
		pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: left, H: r.H}, v.k.panel.Alpha(0.58), 0)
		pt.Fill(ui.Rect{X: r.X + right, Y: r.Y, W: r.W - right, H: r.H}, v.k.panel.Alpha(0.58), 0)
		pt.Stroke(ui.Rect{X: r.X + left, Y: r.Y + 1, W: max(1, right-left), H: r.H - 2}, v.k.textMuted, 3, 1)
	}
	x := r.X + r.W*float32(v.overview(v.cursor))
	pt.Line(x, r.Y, x, r.Y+r.H, 2, v.ink[0])
}

// Tick positions and pointer hits both use the inverse of the current
// view, not a linear interpolation between its potentially folded ends.
func (v *tapePanel) ruler(pt *ui.Painter, r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	count := max(1, int(r.W/(v.font.Size*8)))
	text := func(x float32, title string, col ui.Color) {
		sp := v.font
		sp.Text, sp.Color = title, col
		w, h := pt.MeasureText(0, sp)
		pt.RichText(r.X+max(0, min(r.W-w, x-w/2)), r.Y+(r.H-h)/2-2, 0, sp)
	}
	x := r.W * float32(v.x(v.cursor))
	for i := 0; i <= count*4; i++ {
		f := float64(i) / float64(count*4)
		tick := r.W * float32(f)
		length := float32(3)
		if i%4 == 0 {
			length = 6
			if math.Abs(float64(tick-x)) > float64(v.font.Size*5) {
				text(tick, tapeTime(v.at(f)-v.start), v.k.textMuted)
			}
		}
		pt.Line(r.X+tick, r.Y+r.H-length, r.X+tick, r.Y+r.H, 1, v.k.textFaint)
	}
	now := tapeTime(v.cursor - v.start)
	if v.follow {
		now += " now"
	}
	text(x, now, v.ink[0])
	pt.Line(r.X+x, r.Y+r.H-6, r.X+x, r.Y+r.H, 2, v.ink[0])
}

func (v *tapePanel) track(c *ui.Context, index int, lane *tapeLane) {
	selected := index == v.selected
	row := ui.Row(c.Key(lane.ref)).FillWidth().Height(v.a.tspText(46)).Shrink(0).Padding(0, 14).
		AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(v.k.panelBorder)
	if selected {
		row.Background(v.k.panelSel)
	} else if row.Hovered() {
		row.Background(v.k.hover)
	}
	tspReveal(row, selected)
	row.Children(func() {
		name := ui.Row(c.Key("lane")).Width(v.nameW).FillHeight().Shrink(0).AlignItems(ui.Center).Gap(7).
			Cursor(ui.CursorPointer).KeepFocus().Role(ui.RoleButton).Label(lane.name).Tooltip(lane.name + " · " + lane.status)
		name.Children(func() {
			switch lane.status {
			case "failed":
				ui.Icon(c, icon("circle-x")).Size(13, 13).TextColor(v.alert).Shrink(0)
			case "done":
				ui.Icon(c, icon("check")).Size(13, 13).TextColor(v.k.textMuted).Shrink(0)
			default:
				ui.Box(c).Size(8, 8).Radius(4).Margin(0, 2).Background(v.k.busy).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Padding(0, 6, 0, 0).Gap(2).Children(func() {
				v.label(c, lane.name, 13).Bold()
				meta := lane.meta
				if meta == "" {
					meta = workCapitalized(lane.status)
				}
				v.label(c, meta, 11).TextColor(v.k.textMuted)
			})
		})
		// MyGo reports the double press before the release click. They
		// can fall in separate frames.
		if twice := name.DoubleClicked(); twice || name.Clicked() {
			v.pick(index)
			if twice {
				v.send("tray.thread", lane.ref)
			}
			c.Invalidate()
		}
		track := ui.Box(c.Key("spans")).FillHeight().Grow(1).MinWidth(0).Clip()
		track.Draw(func(pt *ui.Painter, r ui.Rect) { v.paintTrack(pt, r, lane) })
		v.timelineInput(track, lane, false)
	})
}

func (v *tapePanel) paintTrack(pt *ui.Painter, r ui.Rect, l *tapeLane) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	pos := func(t float64) float32 { return float32(v.x(t)) * r.W }
	count := max(1, int(r.W/(v.font.Size*8)))
	for i := 0; i < count; i++ {
		x := r.X + r.W*float32(i)/float32(count)
		pt.Line(x, r.Y, x, r.Y+r.H, 1, v.k.text.Alpha(0.08))
	}
	for _, f := range v.folds {
		x, end := max(0, pos(f.t0)), min(r.W, pos(f.t1))
		if end > x {
			tapeHatch(pt, ui.Rect{X: r.X + x, Y: r.Y, W: end - x, H: r.H}, v.k.text.Alpha(0.12))
		}
	}
	var moment *tapeSpan
	if l == v.lane() {
		moment = v.moment()
	}
	for i := range l.spans {
		s := &l.spans[i]
		x, end := pos(s.t0), pos(tapeUntil(s, v.now))
		if x >= r.W || end < 0 {
			continue
		}
		x, end = max(0, x), min(r.W, end)
		box := ui.Rect{X: r.X + x + 1, Y: r.Y + r.H*0.22, W: max(2, end-x-2), H: r.H * 0.56}
		col := v.color(l, s)
		pt.Fill(box, col, 4)
		if s.state == "run" {
			tapeHatch(pt, box, v.k.panel.Alpha(0.22))
		}
		if s == moment {
			pt.Stroke(ui.Rect{X: box.X - 1, Y: box.Y - 2, W: box.W + 2, H: box.H + 4}, v.ink[0], 5, 2)
		}
		if box.W > 35 {
			sp := v.font
			sp.Text, sp.Color, sp.Weight = s.label, v.k.panel, 600
			if s.state == "err" {
				sp.Text = "!  " + sp.Text
			}
			pt.Clip(box, 4, func() { pt.RichText(box.X+6, box.Y+(box.H-sp.Size*1.35)/2, 0, sp) })
		}
		for j := range s.commands {
			cmd := &s.commands[j]
			left, right := max(x, pos(cmd.t0)), min(end, pos(tapeUntil(cmd, v.now)))
			if right > left {
				y := box.Y + box.H + 4
				pt.Line(r.X+left, y, r.X+right, y, 2, v.color(l, cmd))
			}
		}
	}
	x := r.X + min(r.W-1, max(0, pos(v.cursor)))
	pt.Line(x, r.Y, x, r.Y+r.H, 1.5, v.ink[0])
}

func tapeHatch(pt *ui.Painter, r ui.Rect, ink ui.Color) {
	pt.Clip(r, 3, func() {
		for x := r.X - r.H; x <= r.X+r.W; x += 10 {
			pt.Line(x, r.Y+r.H, x+r.H, r.Y, 4, ink)
		}
	})
}

// The ruler scrubs; a zoomed track or overview pans. Take the press so
// dragging past a lane edge cannot start a selection in the transcript.
func (v *tapePanel) timelineInput(el ui.Element, l *tapeLane, overview bool) {
	width := el.Bounds().W
	if width <= 0 {
		return
	}
	when := func(x float32) float64 {
		if overview {
			return v.overviewAt(float64(x / width))
		}
		return v.at(float64(x / width))
	}
	if x, _, ok := el.PointerPosition(); ok && el.Hovered() {
		ms := when(x)
		label := tapeTime(ms - v.start)
		if l != nil {
			for i := range l.spans {
				s := &l.spans[i]
				if s.t0 <= ms && ms <= tapeUntil(s, v.now) {
					label += " · " + s.label
				}
			}
		}
		for _, f := range v.folds {
			if f.t0 < ms && ms < f.t1 {
				label += " · " + elapsedText((f.t1-f.t0)/1000) + " idle"
			}
		}
		el.Tooltip(label)
	}
	el.Cursor(ui.CursorPointer).KeepFocus().HandleInput(func(ev ui.InputEvent) bool {
		if v.node != v.p.tspTapeModal {
			return false
		}
		pan := func(dx float32) {
			delta := float64(dx / width)
			if overview && v.width > 0 {
				delta *= -v.length / v.width
			}
			v.pan(delta)
		}
		switch ev.Kind {
		case ui.InputScroll, ui.InputZoom:
			if ev.Mods&ui.Shift != 0 || math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY)) {
				dx := ev.DX
				if dx == 0 {
					dx = ev.DY
				}
				v.pan(float64(dx / width))
			} else {
				factor := float64(ev.Scale)
				if ev.Kind == ui.InputScroll {
					factor = math.Exp(-float64(ev.DY) / 180)
				}
				v.zoom(factor, v.x(when(ev.X)))
			}
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			v.press, v.last, v.dragged = ev.X, ev.X, false
			if l != nil {
				for i, lane := range v.lanes {
					if lane == l {
						v.pick(i)
						break
					}
				}
			}
		case ui.InputPointerMove:
			if ev.Button != 0 {
				return false
			}
			if v.dragged || math.Abs(float64(ev.X-v.press)) > 2 {
				v.dragged = true
				if (l != nil || overview) && v.width < v.length {
					pan(v.last - ev.X)
				} else {
					v.seek(when(ev.X))
				}
				v.last = ev.X
			}
		case ui.InputPointerUp:
			if !ev.Canceled && !v.dragged {
				v.seek(when(ev.X))
				if l != nil && ev.Clicks >= 2 {
					if s := v.moment(); s != nil && v.cursor <= tapeUntil(s, v.now) {
						v.focus(s)
					}
				}
			}
		default:
			return false
		}
		return true
	})
}
