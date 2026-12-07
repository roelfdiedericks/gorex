package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// omp shows a Bash call's command as its shell engine presents it: a shell
// node (TspShellProps) whose presentation is rows of semantic segments, in
// the Raw view (the script as written) or the Pseudo view (what it does),
// with the run's progress on them. The window draws it as Tern does
// (sf-shell): the command in the terminal's font, a small Raw/Pseudo switch
// and a menu (layers, split, inspect) at the right of its first line,
// markers in the gutter, and in the inspector the replay's controls under
// it. Every control goes back to omp as the node's shell-viz action
// ("view:raw", "layer:color", "split", "inspect", "select:<node>",
// "expand:<node>", "play", "seek:3", …); omp sends the presentation again.

// tspShellView is a shell node's presentation, read from its props.
type tspShellView struct {
	view     string
	layers   map[string]bool
	split    bool
	selected string
	expanded map[string]bool
	playing  bool
	speed    float64
	// cursor is the replay's position in the timeline, -1 live.
	cursor, length int
	trimmed        bool
	running        bool
	rows, original []map[string]any
	output         string
	message        string
}

// tspShellLayers are the presentation's layers, as the menu lists them.
var tspShellLayers = []struct{ name, label string }{
	{"color", "Color"}, {"inline", "Inline vars"}, {"idioms", "Idioms"}, {"effects", "Effects"}, {"unwrap", "Unwrap"},
}

// tspShellSpeeds are the replay's speeds.
var tspShellSpeeds = []float64{0.5, 1, 2, 4}

func tspShellOf(pres map[string]any) tspShellView {
	v := tspShellView{layers: map[string]bool{}, expanded: map[string]bool{}, cursor: -1, speed: 1}
	prefs, _ := pres["preferences"].(map[string]any)
	v.view, _ = prefs["view"].(string)
	if layers, ok := prefs["layers"].(map[string]any); ok {
		for name, on := range layers {
			v.layers[name], _ = on.(bool)
		}
	}
	v.split, _ = prefs["split"].(bool)
	v.selected, _ = prefs["selectedNode"].(string)
	for _, node := range tspList(prefs["expandedNodes"]) {
		if s, ok := node.(string); ok {
			v.expanded[s] = true
		}
	}
	v.playing, _ = prefs["playing"].(bool)
	if s, ok := prefs["speed"].(float64); ok {
		v.speed = s
	}
	if cur, ok := prefs["cursor"].(float64); ok {
		v.cursor = int(cur)
	}
	if tl, ok := pres["timeline"].(map[string]any); ok {
		l, _ := tl["length"].(float64)
		v.length = int(l)
		v.trimmed, _ = tl["trimmed"].(bool)
	}
	v.running, _ = pres["running"].(bool)
	v.rows = tspMaps(pres["rows"])
	v.original = tspMaps(pres["original"])
	v.output, _ = pres["output"].(string)
	v.message, _ = pres["message"].(string)
	return v
}

func tspList(v any) []any {
	l, _ := v.([]any)
	return l
}

func tspMaps(v any) []map[string]any {
	var out []map[string]any
	for _, x := range tspList(v) {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// tspShellDraw draws one shell node's rows.
type tspShellDraw struct {
	a       *App
	k       *colors
	v       tspShellView
	steps   bool
	focus   map[string]bool
	stream  bool
	size    float32
	mono    string
	gutterW float32
	// hover is the step under the pointer in the last frame, whose
	// segments light together; hot the one this frame finds.
	hover, hot string
	send       func(action string)
}

// tspShell draws omp's shell node, as Tern does.
func (a *App) tspShell(c *ui.Context, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	pres, _ := n.Props["presentation"].(map[string]any)
	v := tspShellOf(pres)
	inspector, _ := n.Props["inspector"].(bool)
	steps, _ := n.Props["steps"].(bool)
	stream, _ := n.Props["stream"].(bool)
	cwd, _ := n.Props["cwd"].(string)
	focus := map[string]bool{}
	for _, f := range tspList(n.Props["focus"]) {
		if s, ok := f.(string); ok {
			focus[s] = true
		}
	}
	id := fmt.Sprintf("%d/%s", sf.Image, n.ID)
	size := a.tspCode(12)
	d := &tspShellDraw{
		a: a, k: k, v: v, steps: steps, focus: focus, stream: stream,
		size: size, mono: a.tspLook().mono, gutterW: size*0.6 + 3,
		hover: p.shellHover[id],
		send: func(action string) {
			a.tspSend(p, map[string]any{"ev": "action", "sf": sf.ID, "id": n.ID, "act": "shell-viz", "value": action})
		},
	}
	// The command's folded preview: so many drawn lines, under an
	// Expand that opens it in place; never in the inspector. The window
	// follows the write head while the command streams in, then the
	// running step.
	limit := 0
	if pv, ok := n.Props["preview"].(map[string]any); ok && !inspector {
		if l, ok := pv["lines"].(float64); ok && l > 0 {
			limit = int(l)
		}
	}
	open := p.codeMore[id]
	from, to, more := 0, len(v.rows), 0
	if limit > 0 && len(v.rows) > limit {
		more = len(v.rows) - limit
		if !open {
			switch at := d.activeRow(); {
			case stream:
				from = len(v.rows) - limit
			case at >= 0:
				from = min(max(at-limit/2, 0), len(v.rows)-limit)
			}
			to = from + limit
		}
	}
	fill, edge, py, px, radius := k.bgLow, k.cardBorder, float32(8), float32(10), float32(6)
	lead := max(px-d.gutterW, 2)
	switch {
	case a.tspInRun:
		// A segment of its run's box (tspRun), which frames and pads it,
		// the gutter hanging in the box's padding.
		fill, edge, py, px, radius, lead = ui.Transparent, ui.Transparent, 0, 0, 0, 0
	case a.tspInOverlay:
		fill, edge, py, px = k.text.Alpha(0.04), k.panelBorder, 10, 14
		lead = px - d.gutterW
	}
	block := ui.Column(key).Radius(radius).Background(fill).Border(1, edge).FillWidth().MinWidth(0).Clip()
	if a.tspInRun {
		block.Border(0, ui.Transparent)
	}
	block.Children(func() {
		head := ui.Row(c.Key("main")).FillWidth().AlignItems(ui.Start).Gap(6).Padding(py, px, py, lead)
		head.Children(func() {
			body := ui.Column(c.Key("panes")).Grow(1).MinWidth(0)
			body.Children(func() {
				if v.message != "" {
					ui.Text(c.Key("message"), v.message).FontSize(a.tspText(11)).TextColor(k.textMuted).Margin(0, 0, 4, d.gutterW)
				}
				if cwd != "" {
					ui.Text(c.Key("cwd"), cwd).Font(d.mono).FontSize(size).TextColor(k.textFaint).Margin(0, 0, 0, d.gutterW)
				}
				d.panes(c, from, to)
			})
			d.toolbar(c, inspector)
		})
		if more > 0 {
			label := fmt.Sprintf("%d more lines", more)
			if more == 1 {
				label = "1 more line"
			}
			if open {
				label = "Show less"
			}
			btn := ui.Text(c.Key("more"), label).FontSize(a.tspText(11)).TextColor(k.textMuted).Padding(0, px, 6, lead+d.gutterW).Cursor(ui.CursorPointer).Unselectable()
			if btn.Hovered() {
				btn.TextColor(k.text)
			}
			if btn.Clicked() {
				if p.codeMore == nil {
					p.codeMore = map[string]bool{}
				}
				p.codeMore[id] = !open
				a.tspResized(p, sf, n.ID)
				a.changed()
			}
		}
		if inspector {
			d.replay(c, px, py)
		}
	})
	if d.hot != d.hover {
		if p.shellHover == nil {
			p.shellHover = map[string]string{}
		}
		p.shellHover[id] = d.hot
		a.changed()
	}
	return block
}

// activeRow is the index of the row holding the running step, -1 for
// none.
func (d *tspShellDraw) activeRow() int {
	if !d.v.running {
		return -1
	}
	for i, r := range d.v.rows {
		if b, _ := r["active"].(bool); b {
			return i
		}
	}
	return -1
}

// panes draws the rows from..to: the Pseudo view beside the original,
// split, as Tern's (stacked where the pane is narrow), else alone.
func (d *tspShellDraw) panes(c *ui.Context, from, to int) {
	if !d.v.split || d.v.view == "raw" {
		d.rows(c.Key("visual"), d.v.rows, from, to, true)
		return
	}
	ui.Row(c.Key("split")).FillWidth().Wrap().Gap(16).AlignItems(ui.Start).Children(func() {
		pane := func(name, title string, rows []map[string]any, visual bool) {
			col := ui.Column(c.Key(name)).Grow(1).Basis(280).MinWidth(0)
			if !visual {
				col.Padding(0, 12, 0, 0).BorderWidth(0, 1, 0, 0).BorderColor(d.k.text.Alpha(0.08))
			}
			col.Children(func() {
				ui.Text(c.Key("title"), title).FontSize(d.a.tspText(10.5)).FontWeight(500).TextColor(d.k.textFaint).Margin(0, 0, 2, d.gutterW).Unselectable()
				d.rows(c.Key("rows"), rows, from, min(to, len(rows)), visual)
			})
		}
		pane("original", "Original", d.v.original, false)
		pane("visual", "Pseudo", d.v.rows, true)
	})
}

func (d *tspShellDraw) rows(c *ui.Context, rows []map[string]any, from, to int, visual bool) {
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		for i := from; i < to && i < len(rows); i++ {
			d.row(c.Key(i), rows[i], visual && i == len(rows)-1)
		}
	})
}

// row draws one presentation row: its gutter mark, its effects, its
// segments indented by its depth, its meta and its variables' values.
func (d *tspShellDraw) row(c *ui.Context, r map[string]any, last bool) {
	k, v := d.k, d.v
	role, _ := r["role"].(string)
	state, _ := r["state"].(string)
	depth, _ := r["depth"].(float64)
	node, _ := r["node"].(string)
	rowActive, _ := r["active"].(bool)
	segs := tspMaps(r["segments"])
	failedInSegs, activeSeg, selected := false, false, v.selected != "" && node == v.selected
	for _, s := range segs {
		if st, _ := s["state"].(string); st == "fail" {
			failedInSegs = true
		}
		if b, _ := s["active"].(bool); b {
			activeSeg = true
		}
		if n, _ := s["node"].(string); v.selected != "" && n == v.selected {
			selected = true
		}
	}
	scope := role == "head" || role == "mid" || role == "tail"
	gutter, gutterCol := "", k.attention
	switch {
	case state == "fail" && !failedInSegs && !scope:
		gutter = "×"
	case v.running && activeSeg:
		gutter, gutterCol = "▶", k.busy
	case selected:
		gutter, gutterCol = "›", k.busy
	}
	muted := v.running && !rowActive
	line := ui.Row(c).FillWidth().AlignItems(ui.Start).MinHeight(d.size * 1.45)
	line.Children(func() {
		g := ui.Text(c.Key("g"), gutter).Font(d.mono).FontSize(d.size).TextColor(gutterCol).Width(d.gutterW).Shrink(0).Unselectable()
		g.Padding(0, 3, 0, 0)
		if v.layers["effects"] {
			var glyphs, why []string
			for _, e := range tspMaps(r["effects"]) {
				glyph, _ := e["glyph"].(string)
				label, _ := e["label"].(string)
				reason, _ := e["why"].(string)
				glyphs = append(glyphs, glyph)
				why = append(why, strings.TrimSpace(label+": "+reason))
			}
			if len(glyphs) > 0 {
				ef := ui.Text(c.Key("effects"), strings.Join(glyphs, "")).FontSize(d.size).TextColor(k.textMuted).Padding(0, 4, 0, 0).Shrink(0).Tooltip(strings.Join(why, "\n")).Unselectable()
				if muted {
					ef.Opacity(0.45)
				}
			}
		}
		// The text, then the variables' values after it, taking the room
		// left, and the meta at the right end, as Tern's.
		body := ui.RichText(c.Key("t")).Shrink(1).MinWidth(0).Padding(0, 0, 0, float32(2*depth)*d.size*0.6)
		body.Children(func() { d.segments(c, r, segs, role, scope, rowActive, last) })
		if notes := tspMaps(r["annotations"]); len(notes) > 0 {
			d.annotations(c, notes, muted)
		} else {
			ui.Box(c.Key("room")).Grow(1)
		}
		if meta, _ := r["meta"].(string); meta != "" && role != "mid" && role != "tail" {
			col := k.textFaint
			if state == "fail" {
				col = k.attention
			}
			m := ui.Text(c.Key("m"), meta).Font(d.mono).FontSize(d.size).TextColor(col).Padding(0, 0, 0, d.size*1.4).Shrink(0).Unselectable()
			if role == "head" {
				m.Opacity(0.65)
			}
		}
	})
}

// segments draws a row's segments, each its own span: colored by its
// semantic tokens, dimmed while another step runs or when skipped, bold
// while it runs, a click target in step mode and on a chip that expands.
func (d *tspShellDraw) segments(c *ui.Context, r map[string]any, segs []map[string]any, role string, scope, rowActive, last bool) {
	k, v := d.k, d.v
	rowNode, _ := r["node"].(string)
	rowState, _ := r["state"].(string)
	failed := map[string]bool{}
	for j, s := range segs {
		text, _ := s["text"].(string)
		style, _ := s["style"].(string)
		node, _ := s["node"].(string)
		exec, _ := s["executionNode"].(string)
		if exec == "" {
			exec = node
		}
		if exec == "" {
			exec = rowNode
		}
		state, _ := s["state"].(string)
		active, hasActive := s["active"].(bool)
		if !hasActive {
			active = rowActive
		}
		tokens := strings.Fields(style)
		if full, _ := s["expanded"].(string); full != "" && node != "" && v.expanded[node] {
			text = full
		}
		text = strings.NewReplacer("\r", " ", "\n", " ", "\t", "    ").Replace(text)
		sp := ui.Span{Text: text, Font: d.mono, Size: d.size, Color: k.text}
		semantic := false
		for _, t := range tokens {
			switch t {
			case "chip", "badge", "secret":
				semantic = true
			}
			if glyph, ok := tspShellDiscard[t]; ok {
				sp.Text, sp.Font = " "+glyph, symbolsFont
			}
		}
		if v.layers["color"] || semantic {
			sp.Color = d.tokenColor(tokens)
		}
		chip := slices.Contains(tokens, "chip") || slices.Contains(tokens, "badge")
		if chip {
			sp.Background, sp.Radius, sp.PaddingX = k.text.Alpha(0.06), 4, 3
			if slices.Contains(tokens, "badge") {
				sp.Color = k.textMuted
			}
		}
		alpha := float32(1)
		switch {
		case state == "skipped" || rowState == "skipped":
			alpha = 0.32
		case v.running && !active:
			alpha = 0.45
		case scope && !active:
			alpha = 0.65
		}
		if v.running && active {
			sp.Weight = 600
		}
		if d.steps && exec != "" {
			switch {
			case d.focus[exec] && d.hover == exec:
				sp.Background = k.busy.Alpha(0.17)
			case d.focus[exec]:
				sp.Background = k.busy.Alpha(0.11)
			case d.hover == exec:
				sp.Background = k.text.Alpha(0.07)
			}
			if d.focus[exec] {
				sp.Underline, sp.DecorationColor = true, k.busy.Alpha(0.55)
				if v.running && !active {
					alpha = 0.8
				}
			}
		}
		sp.Color = sp.Color.Alpha(alpha)
		if state == "fail" && exec != "" && !failed[exec] {
			failed[exec] = true
			ui.RichText(c.Key(fmt.Sprintf("x%d", j)), ui.Span{Text: "× ", Font: d.mono, Size: d.size, Color: k.attention.Alpha(alpha)})
		}
		el := ui.RichText(c.Key(j), sp)
		if tip, _ := s["tip"].(string); tip != "" {
			el.Tooltip(tip)
		}
		full, _ := s["expanded"].(string)
		switch {
		case chip && full != "" && node != "":
			el.Cursor(ui.CursorPointer)
			if el.Clicked() {
				d.send("expand:" + node)
			}
		case d.steps && exec != "":
			el.Cursor(ui.CursorPointer)
			if el.Hovered() {
				d.hot = exec
			}
			if el.Clicked() {
				d.send("select:" + exec)
			}
		}
	}
	if d.stream && last {
		// The write head, while the command streams in.
		ui.RichText(c.Key("head"), ui.Span{Text: "▍", Font: d.mono, Size: d.size, Color: k.busy})
	}
}

// tspShellDiscard are the Nerd Font glyphs that stand for a /dev/null
// redirection's badge, by style token.
var tspShellDiscard = map[string]string{
	"badge-discard-out": "\U000f164d",
	"badge-discard-err": "\U000f14bc",
	"badge-discard-all": "\U000f0581",
}

// tokenColor is a segment's color by its semantic tokens, as omp's own
// renderer picks it: from the program's syntax palette, else from the
// terminal theme's colors, readable on the surface, as Tern colors code.
func (d *tspShellDraw) tokenColor(tokens []string) ui.Color {
	ansi := &d.a.ansiPalette().Palette
	bg := d.a.surfaceBg(d.k)
	pick := func(name string, fallback ui.Color) ui.Color {
		if col, ok := d.a.spanColor(d.k, name); ok {
			return col
		}
		return legible(fallback, bg, d.k.text, 4.5)
	}
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return slices.Contains(tokens, n) })
	}
	switch {
	case has("comment"):
		return pick("syntaxComment", d.k.textMuted)
	case has("kw"):
		return pick("syntaxKeyword", ansi[4])
	case has("var", "secret"):
		return pick("syntaxVariable", ansi[1])
	case has("str", "path"):
		return pick("syntaxString", ansi[2])
	case has("num"):
		return pick("syntaxNumber", ansi[5])
	case has("op"):
		return pick("syntaxOperator", d.k.textMuted)
	case has("cmd", "fn"):
		return pick("syntaxFunction", ansi[3])
	case has("chip", "badge"):
		return d.k.busy
	}
	return d.k.text
}

// annotations draws the latest values of the variables a row sets, faint,
// as Tern's: name = value, each whole in its tooltip.
func (d *tspShellDraw) annotations(c *ui.Context, notes []map[string]any, muted bool) {
	k := d.k
	ui.Row(c.Key("notes")).Gap(8).Padding(0, 0, 0, d.size*1.4).Grow(1).MinWidth(0).Clip().Children(func() {
		for i, w := range notes {
			name, _ := w["name"].(string)
			value, _ := w["value"].(string)
			full, _ := w["fullLength"].(float64)
			shown := value
			if int(full) > len(value) {
				shown += "…"
			}
			alpha := float32(0.48)
			if muted {
				alpha = 0.3
			}
			sp := []ui.Span{
				{Text: name, Font: d.mono, Size: d.size, Color: d.tokenColor([]string{"var"}).Alpha(alpha)},
				{Text: " = ", Font: d.mono, Size: d.size, Color: k.textMuted.Alpha(alpha)},
				{Text: shown, Font: d.mono, Size: d.size, Color: d.tokenColor([]string{"str"}).Alpha(alpha)},
			}
			tip := name + " = " + fmt.Sprintf("%q", value)
			if scope, _ := w["scope"].(string); scope != "" {
				tip += "\nScope: " + scope
			}
			if int(full) > len(value) {
				tip += fmt.Sprintf("\nOriginal length: %d", int(full))
			}
			ui.RichText(c.Key(i), sp...).SingleLine().MinWidth(0).Tooltip(tip)
		}
	})
}

// toolbar draws the Raw/Pseudo switch and the menu of layers, split and
// the inspector, as Tern's at the right of the first line.
func (d *tspShellDraw) toolbar(c *ui.Context, inspector bool) {
	k, v := d.k, d.v
	ui.Row(c.Key("tools")).Gap(2).AlignItems(ui.Center).Shrink(0).Height(d.size * 1.45).Children(func() {
		label, next, tip := "Pseudo", "view:raw", "View: Pseudo; switch to Raw"
		if v.view == "raw" {
			label, next, tip = "Raw", "view:pseudo", "View: Raw; switch to Pseudo"
		}
		sw := ui.Text(c.Key("view"), label).FontSize(d.a.tspText(10.5)).FontWeight(500).TextColor(k.textFaint).
			Padding(1, 5).Radius(4).Border(1, k.text.Alpha(0.12)).Cursor(ui.CursorPointer).Tooltip(tip).Unselectable()
		if sw.Hovered() {
			sw.TextColor(k.text).Background(k.text.Alpha(0.06))
		}
		if sw.Clicked() {
			d.send(next)
		}
		trigger := ui.Box(c.Key("menu")).Size(18, 16).Radius(4).AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Tooltip("Layers, split and inspector")
		col := k.textFaint
		if trigger.Hovered() {
			trigger.Background(k.text.Alpha(0.06))
			col = k.text
		}
		trigger.Children(func() { ui.Icon(c, icon("menu")).Size(12, 12).TextColor(col) })
		trigger.Menu(func(m *ui.Menu) {
			for _, l := range tspShellLayers {
				if m.Item(l.label).Checked(v.layers[l.name]).Chosen() {
					d.send("layer:" + l.name)
				}
			}
			m.Separator()
			split := m.Item("Split").Checked(v.split && v.view != "raw").Disabled(v.view == "raw")
			if split.Chosen() {
				d.send("split")
			}
			if !inspector {
				m.Separator()
				if m.Item("Inspect Command").Chosen() {
					d.send("inspect")
				}
			}
		})
	})
}

// replay draws the inspector's replay under the command, as Tern's:
// Play or Pause, Step, Reset and Live, the speeds, the position in the
// run, and the output up to it.
func (d *tspShellDraw) replay(c *ui.Context, px, py float32) {
	a, k, v := d.a, d.k, d.v
	ui.Column(c.Key("replay")).FillWidth().Gap(5).Padding(8, px, py, px).BorderWidth(1, 0, 0, 0).BorderColor(k.text.Alpha(0.08)).Children(func() {
		none := v.length == 0
		ui.Row(c.Key("controls")).Wrap().Gap(3).Children(func() {
			control := func(label, action string, pressed, disabled bool) {
				b := ui.Text(c.Key(action), label).FontSize(a.tspText(11)).FontWeight(500).Padding(2, 7).Radius(5).
					Border(1, k.text.Alpha(0.12)).TextColor(k.textMuted).Unselectable()
				switch {
				case disabled:
					b.TextColor(k.textFaint)
				case pressed:
					b.TextColor(k.busy).Border(1, k.busy.Alpha(0.4))
				default:
					b.Cursor(ui.CursorPointer)
					if b.Hovered() {
						b.TextColor(k.text).Background(k.text.Alpha(0.06))
					}
				}
				if !disabled && b.Clicked() {
					d.send(action)
				}
			}
			if v.playing {
				control("Pause", "pause", false, none)
			} else {
				control("Play", "play", false, none)
			}
			control("Step", "step", false, none)
			control("Reset", "reset", false, none)
			control("Live", "live", v.cursor < 0, none)
			for _, s := range tspShellSpeeds {
				label := strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.1f", s), "0"), ".") + "×"
				control(label, fmt.Sprintf("speed:%g", s), v.speed == s, none)
			}
		})
		frac := float32(1)
		if v.cursor >= 0 && v.length > 0 {
			frac = float32(v.cursor) / float32(v.length)
		}
		seek := ui.Row(c.Key("seek")).FillWidth().Height(6).Radius(4).Clip().Background(k.text.Alpha(0.08)).
			Tooltip("Replay position").Cursor(ui.CursorPointer)
		seek.Children(func() {
			if frac > 0 {
				ui.Box(c.Key("done")).Grow(frac).Basis(0).Height(6).Background(k.busy.Alpha(0.4))
			}
			if frac < 1 {
				ui.Box(c.Key("left")).Grow(1 - frac).Basis(0).Height(6)
			}
		})
		if !none && seek.Clicked() {
			if x, _, _ := seek.PointerPosition(); seek.Bounds().W > 0 {
				at := int(math.Round(float64(x / seek.Bounds().W * float32(v.length))))
				d.send(fmt.Sprintf("seek:%d", min(max(at, 0), v.length)))
			}
		}
		switch {
		case none:
			ui.Text(c.Key("note"), "Replay unavailable: no retained execution history").FontSize(a.tspText(11)).TextColor(k.textMuted)
		case v.trimmed:
			ui.Text(c.Key("note"), "Retained execution history was truncated").FontSize(a.tspText(11)).TextColor(k.textMuted)
		}
		if out := strings.TrimRight(v.output, "\n"); out != "" {
			ui.Text(c.Key("output"), out).Font(d.mono).FontSize(d.size).TextColor(k.text).Selectable().MinWidth(0)
		}
	})
}

// tspRun draws one run of a command or code cell (omp.run) as Tern's one
// box: its input (a shell or code node), its output and its foot, each a
// segment padded alike under a hairline, the box ringed in the error or
// warning color for a failed or timed-out run. The segments draw no frames
// of their own in it (tspInRun).
func (a *App) tspRun(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	ring := k.text.Alpha(0.12)
	switch tone, _ := n.Props["tone"].(string); tone {
	case "error":
		ring = k.attention.Alpha(0.45)
	case "warning":
		if col, ok := a.spanColor(k, "warning"); ok {
			ring = col.Alpha(0.45)
		}
	}
	fill := k.bgLow
	if a.tspInOverlay {
		fill = k.text.Alpha(0.04)
	}
	gutter := a.tspCode(12)*0.6 + 3
	box := ui.Column(key).FillWidth().MinWidth(0).Radius(10).Background(fill).Border(1, ring).Clip()
	box.Children(func() {
		first := true
		for _, ch := range n.Children {
			if hidden, _ := ch.Props["hidden"].(bool); hidden || tspBlank(ch) {
				continue
			}
			role, _ := ch.Props["role"].(string)
			part := ui.Column(c.Key("part-" + ch.ID)).FillWidth().MinWidth(0)
			switch {
			case role == "omp.run.foot":
				part.Padding(0, 12).MinHeight(28).Justify(ui.Center)
			case ch.Kind == "shell":
				part.Padding(8, 12, 8, max(12-gutter, 2))
			default:
				part.Padding(8, 12)
			}
			if !first {
				part.BorderWidth(1, 0, 0, 0).BorderColor(k.text.Alpha(0.08))
			}
			first = false
			part.Children(func() {
				if role == "omp.run.foot" {
					a.tspRunFoot(c, k, t, p, sf, ch)
					return
				}
				was, wasTool := a.tspInRun, a.tspInToolCommand
				a.tspInRun, a.tspInToolCommand = true, role == "omp.tool.bash.command-tool"
				a.tspNode(c, k, t, p, sf, ch)
				a.tspInRun, a.tspInToolCommand = was, wasTool
			})
		}
	})
	return box
}

// tspRunFoot draws a run's foot as Tern's: the state with its mark (✓
// done, ✕ failed or timed out, a breathing dot while it runs) in its tone,
// the run time in the terminal's font, and the quiet facts.
func (a *App) tspRunFoot(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) {
	size := a.tspText(11.5)
	mono := a.tspLook().mono
	ui.Row(c.Key(n.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		for _, ch := range n.Children {
			role, _ := ch.Props["role"].(string)
			switch {
			case role == "omp.run.state":
				text, _ := ch.Props["text"].(string)
				tone, _ := ch.Props["tone"].(string)
				col, mark := k.textMuted, ""
				switch tone {
				case "success":
					col, mark = k.busy, "✓"
					if s, ok := a.spanColor(k, "success"); ok {
						col = s
					}
				case "error":
					col, mark = k.attention, "✕"
				case "warning":
					col, mark = k.attention, "✕"
					if w, ok := a.spanColor(k, "warning"); ok {
						col = w
					}
				case "pending":
					col = k.busy
				}
				ui.Row(c.Key(ch.ID)).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
					if tone == "pending" && !sf.Closed {
						// Breathing while it runs, as Tern's.
						phase := float64(time.Now().UnixMilli()%1200) / 1200
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(col.Alpha(float32(0.55+0.45*math.Cos(phase*2*math.Pi)))).Margin(0, 2, 0, 2)
						c.After(60 * time.Millisecond)
					} else if mark != "" {
						ui.Text(c.Key("mark"), mark).FontSize(size).FontWeight(500).TextColor(col)
					}
					ui.Text(c.Key("word"), tspPlain(ch.Props["spans"], text)).FontSize(size).FontWeight(500).TextColor(col).SingleLine()
				})
			case ch.Kind == "elapsed":
				age, _ := ch.Props["age"].(float64)
				var stopped *float64
				if s, ok := ch.Props["stopped"].(float64); ok {
					stopped = &s
				}
				secs := a.liveMS(c, p, sf, ch.ID, age, stopped) / 1000
				label := elapsedText(secs)
				if secs < 60 {
					// Under a minute to the tenth, as Tern's short format.
					label = fmt.Sprintf("%.1fs", secs)
				}
				ui.Text(c.Key(ch.ID), label).Font(mono).FontSize(size).TextColor(k.textFaint).SingleLine().Shrink(0)
			case role == "omp.run.facts":
				sp, _ := a.tspSpans(k, tspList(ch.Props["spans"]), 11.5, false)
				for i := range sp {
					if sp[i].Color == k.textMuted {
						sp[i].Color = k.textFaint
					}
				}
				ui.RichText(c.Key(ch.ID), sp...).SingleLine().MinWidth(0).Shrink(1)
			default:
				a.tspNode(c, k, t, p, sf, ch)
			}
		}
	})
}
