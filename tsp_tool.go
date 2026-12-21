package main

import (
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspTool draws a tool call (kind tool): a head drawn from its data, its
// icon, verb and target, short facts, badges, a note, the exit code, the
// time it ran and its state, and the body of its children, folding as a
// card does. Nested cards and tools in the body are drawn bare, as
// sections of the one frame.
func (a *App) tspTool(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	name, _ := n.Props["name"].(string)
	status, _ := n.Props["status"].(string)
	frame, _ := n.Props["frame"].(string)
	intent, _ := n.Props["intent"].(string)
	_, body, collapsed := a.tspFold(p, sf, n)
	nested := a.tspFlat > 0
	flat := frame == "inline" || nested
	// A running call is tinted in the running color, its icon breathing
	// and a line down its body, as Tern's.
	running := status == "running" || status == "pending"
	tool := ui.Column(key).Gap(8).FillWidth()
	if !flat {
		bg := k.card
		if running {
			bg = k.live.Alpha(liveTint(c.Theme().Dark)).Over(k.card)
		}
		tool.Radius(cardR).Background(bg).Border(1, k.cardBorder).Padding(10, 14).
			Transition(ui.ElementTransition{Colors: true, Duration: 300 * time.Millisecond})
	}
	tool.Children(func() {
		// The head as Tern's: a quiet line, a faint rounded tint under
		// the pointer; the fold arrow, the time of a quick run, the
		// program's actions and Copy command shown only then.
		h := ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().MinHeight(24).Padding(0, 6).Margin(0, -6, 0, -6).Radius(7)
		hot := h.Hovered()
		collapsible, _ := n.Props["collapsible"].(bool)
		if hot && collapsible {
			h.Background(k.text.Alpha(0.03))
		}
		// The file the card names (its href), its name a link to it.
		href, _ := n.Props["href"].(string)
		file := tspFileHref(href)
		opened := false
		if collapsible {
			h.Unselectable()
		}
		h.Children(func() {
			ic := k.textMuted
			switch status {
			case "running", "pending":
				ic = k.live
			case "error", "failed":
				ic = k.attention
			}
			glyph := tspIconSVG(tspToolIcon(name))
			if tspToolIcon(name) == "terminal" {
				// Tern's shell tools: a terminal in a box.
				glyph = icon("square-terminal")
			}
			var ie ui.Element
			if glyph != nil {
				ie = ui.Icon(c.Key("icon"), glyph).Size(14, 14).TextColor(ic).Shrink(0)
			} else {
				ie = a.tspIcon(c, k, tspToolIcon(name))
			}
			if running && a.tspMotion() && !sf.Closed {
				// Breathing: from whole to 0.45 and back in 1.6s.
				phase := float64(time.Now().UnixMilli()%1600) / 1600
				ie.Opacity(float32(0.725 + 0.275*math.Cos(2*math.Pi*phase)))
				c.After(60 * time.Millisecond)
			}
			a.tspRich(c, k, n.Props["title"], 13, false).FontWeight(500).Shrink(0)
			if target := n.Props["target"]; target != nil {
				kind, _ := n.Props["targetKind"].(string)
				if file != "" {
					// The file's name, a link to it: in the links' color,
					// underlined while the pointer is on it, as a
					// message's links are.
					link := ui.Row(c.Key("target")).Shrink(1).MinWidth(0)
					hover := link.Hovered()
					link.Children(func() {
						a.tspToolTarget(c, k, target, kind, true, hover).Shrink(1).MinWidth(0)
					})
					// At the lines the call read or wrote (line_marks.go).
					opened = a.fileLink(link, p, file, func() *lineMarks { return toolLineMarks(n, file) })
				} else {
					a.tspToolTarget(c, k, target, kind, false, false).Shrink(1).MinWidth(0)
				}
			}
			badges, _ := n.Props["badges"].([]any)
			if name == "eval" {
				badges = a.tspLanguageLogos(c, k, badges)
			}
			ui.Box(c.Key("room")).Grow(1)
			if meta, _ := n.Props["meta"].([]any); len(meta) > 0 {
				for i, m := range meta {
					a.tspRich(c.Key(fmt.Sprintf("meta%d", i)), k, m, 11.5, false).Font(a.tspLook().mono).TextColor(k.textFaint).Shrink(0)
				}
			}
			a.tspChips(c, k, badges)
			if note := n.Props["note"]; note != nil {
				a.tspRich(c, k, note, 12, false).TextColor(k.textMuted)
			}
			// A run's state, time and exit are in its box's foot (tspRun),
			// as Tern's, not repeated in the head.
			footed := tspHasRun(body)
			if exit, _ := n.Props["exit"].(float64); exit != 0 && !footed {
				ui.Text(c, fmt.Sprintf("exit %d", int(exit))).FontSize(a.tspText(11)).TextColor(k.attention).Padding(1, 6).Radius(4).Background(k.hover)
			}
			// The time in the terminal's font, faint; a quick run's only
			// under the pointer.
			running := status == "running" || status == "pending"
			timeText := func(secs float64) {
				label := elapsedText(secs)
				if secs < 60 {
					label = fmt.Sprintf("%.1fs", secs)
				}
				col := k.textFaint
				if running {
					col = k.textMuted
				}
				tt := ui.Text(c.Key("time"), label).Font(a.tspLook().mono).FontSize(a.tspText(11.5)).TextColor(col).SingleLine().Shrink(0)
				if !running && secs < 1 && !hot {
					tt.Opacity(0)
				}
			}
			switch took, ok := n.Props["took"].(float64); {
			case footed:
			case ok && !running:
				timeText(took / 1000)
			default:
				if age, ok := n.Props["age"].(float64); ok {
					var stopped *float64
					if !running {
						stopped = &age
					}
					timeText(a.liveMS(c, p, sf, n.ID, age, stopped) / 1000)
				}
			}
			switch {
			case footed:
			case status != "" && status != "done":
				a.tspStatus(c, k, status)
			case status == "done" && !flat:
				ui.Text(c, "✓").FontSize(a.tspText(12)).TextColor(k.busy)
			}
			if tools, _ := n.Props["tools"].([]any); len(tools) > 0 {
				acts := ui.Row(c.Key("acts")).Gap(4).AlignItems(ui.Center).Shrink(0)
				if !hot {
					acts.Opacity(0)
				}
				acts.Children(func() { a.tspActions(c, k, p, sf, n, tools) })
			}
			if collapsible && !sf.Closed {
				open := float32(1)
				if collapsed {
					open = 0
				}
				s := a.tspText(13)
				ch := ui.Icon(c.Key("fold"), icon("chevron-down")).Size(s, s).TextColor(k.textMuted).Shrink(0)
				ch.Rotate(-90 * (1 - ch.Animate("open", open, 200*time.Millisecond)))
				ch.Opacity(ch.Animate("shown", map[bool]float32{true: 1, false: 0}[hot], 150*time.Millisecond))
			}
			// Copy command, as Tern's: the raw command line.
			command, _ := n.Props["command"].(string)
			if kind, _ := n.Props["targetKind"].(string); command == "" && kind == "command" {
				command, _ = n.Props["target"].(string)
			}
			if command != "" {
				cp := ui.Box(c.Key("copy")).Size(22, 22).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer).Tooltip("Copy command").Label("Copy command")
				col := k.textMuted
				if cp.Hovered() {
					cp.Background(k.text.Alpha(0.06))
					col = k.text
				}
				cp.Opacity(cp.Animate("shown", map[bool]float32{true: 1, false: 0}[hot], 150*time.Millisecond))
				cp.Children(func() { ui.Icon(c, icon("copy")).Size(13, 13).TextColor(col) })
				if hot && cp.Clicked() {
					a.services.WriteClipboard(command)
					a.tspLinkClicked = true
				}
			}
		})
		if !opened {
			// A click on the file's name opened it, not the fold.
			a.tspFoldHead(h, p, sf, n, collapsed)
		}
		// The model's intent: the working row shows it while the call
		// runs, the head's tooltip after, as omp asks.
		if intent != "" && status != "running" {
			h.Tooltip(intent)
		}
		if len(body) == 0 {
			return
		}
		// A running call's line (tspRunLine) takes a bead for each helper
		// call its rows show (tspStatusRow), placed by where the last
		// frame laid them out in the body.
		var bodyEl ui.Element
		beading := running && !nested
		drawBody := func() {
			a.tspFlat++
			outer, outerBeading := a.tspToolName, a.tspBeading
			a.tspToolName, a.tspBeading = name, beading
			if beading {
				a.tspBeads = a.tspBeads[:0]
			}
			for _, ch := range body {
				a.tspNode(c, k, t, p, sf, ch)
			}
			a.tspToolName, a.tspBeading = outer, outerBeading
			a.tspFlat--
			if beading {
				a.tspRunLine(c, k, sf, flat, bodyEl)
			}
		}
		if !collapsed {
			bodyEl = ui.Column(c.Key("body")).Gap(8).FillWidth()
			bodyEl.Children(drawBody)
			return
		}
		// Collapsed: the body's head or its tail, as many lines as the
		// preview says; its children's own previews; or nothing.
		switch pv := n.Props["preview"].(type) {
		case string:
			if pv == "children" {
				bodyEl = ui.Column(c.Key("body")).Gap(8).FillWidth()
				bodyEl.Children(drawBody)
			}
		case map[string]any:
			lines, tail := pv["lines"].(float64)
			if !tail {
				lines, _ = pv["tail"].(float64)
			}
			if lines <= 0 {
				return
			}
			bodyEl = ui.Column(c.Key("body")).Gap(8).FillWidth().MaxHeight(float32(lines) * 18).Clip()
			if tail {
				bodyEl.Justify(ui.End)
			}
			bodyEl.Children(drawBody)
		}
	})
	return tool
}

// tspHasRun reports whether a tool's body holds a run's box (omp.run),
// whose foot shows the run's state and time.
func tspHasRun(body []*rex.TSPNode) bool {
	for _, ch := range body {
		if role, _ := ch.Props["role"].(string); role == "omp.run" {
			return true
		}
	}
	return false
}

// tspToolTarget draws a tool's primary argument by its kind: a command in
// the mono face, a path with its directory dim and its name strong, a
// pattern or a query quoted in the accent color. A link (the file the
// card names) is in the links' color, underlined while hovered.
func (a *App) tspToolTarget(c *ui.Context, k *colors, v any, kind string, link, hover bool) ui.Element {
	mono := a.tspLook().mono
	ink := k.text
	if link {
		ink = k.busy
	}
	s, isString := v.(string)
	if !isString {
		spans, ok := v.([]any)
		if !ok || !link {
			return a.tspRich(c, k, v, 12, false).Font(mono).SingleLine()
		}
		sp, _ := a.tspSpans(k, spans, 12, false)
		for i := range sp {
			sp[i].Font, sp[i].Underline = mono, hover
			if sp[i].Color == k.text {
				sp[i].Color = ink
			}
		}
		return ui.RichText(c, sp...).SingleLine()
	}
	var t ui.Element
	switch kind {
	case "path":
		dir, file := path.Split(s)
		return ui.RichText(c,
			ui.Span{Text: dir, Font: mono, Size: a.tspCode(12), Color: k.textMuted, Underline: hover},
			ui.Span{Text: file, Font: mono, Size: a.tspCode(12), Color: ink, Weight: 600, Underline: hover},
		).SingleLine()
	case "pattern", "query":
		t = ui.Text(c, "“"+s+"”").Font(mono).FontSize(a.tspCode(12)).TextColor(k.busy).SingleLine()
	case "text":
		t = ui.Text(c, s).FontSize(a.tspText(13)).TextColor(ink).SingleLine()
	default:
		first, _, _ := strings.Cut(s, "\n")
		t = ui.Text(c, first).Font(mono).FontFeatures(a.tspLook().monoFeatures...).FontSize(a.tspCode(12)).TextColor(ink).SingleLine()
	}
	if hover {
		t.Underline()
	}
	return t
}

// tspToolIcon is the icon of a tool by its name: Tern's (its icons.rs
// ROLES), else by what the name says.
func tspToolIcon(name string) string {
	if ic, ok := tspToolIcons[name]; ok {
		return ic
	}
	switch {
	case strings.HasSuffix(name, "exec"):
		return "terminal"
	case strings.Contains(name, "search"):
		return "search"
	case strings.HasPrefix(name, "mcp__"):
		return "server"
	}
	return "activity"
}

// tspToolIcons are the icons of omp's tools by name, as Tern draws them.
var tspToolIcons = map[string]string{
	"bash": "terminal", "shell": "terminal", "eval": "code", "python": "file-code", "js": "file-code",
	"edit": "pencil", "patch": "pencil", "write": "file-plus", "changes": "file-pen", "apply_patch": "diff",
	"ast-edit": "wand", "ast_edit": "wand", "read": "file-text", "view": "file-text", "notebook": "file-text",
	"grep": "search", "search": "search", "glob": "search", "find": "sparkle", "ls": "folder",
	"web": "globe", "web_search": "globe", "fetch": "globe", "browser": "globe",
	"todo": "list-checks", "todo_write": "list-checks", "task": "users", "agent": "users", "agent_control": "send",
	"ask": "message-square", "irc": "message-square", "plan_mode": "clipboard", "review": "shield",
	"compaction": "minimize-2", "memory": "brain", "proc": "activity", "jobs": "activity", "wait": "timer",
	"lsp": "braces", "image": "image", "user": "users", "assistant": "sparkle", "thinking": "sparkle",
	"think": "sparkle", "skill": "zap", "summary": "history", "context": "layers", "error": "circle-x",
	"custom": "box", "hook": "link",
}

// liveTint is how much of the running color tints a running call's card:
// a little more in dark windows, as Tern's.
func liveTint(dark bool) float32 {
	if dark {
		return 0.12
	}
	return 0.1
}

// tspRunLine draws a running call's line down the left of its body: in a
// card's margin, or for an inline call (flat) on the left edge of what
// its body shows, as Tern's runs open on the line. The running color
// with a soft glow, down to a dot near the body's end that breathes out
// a ring every two seconds, with a bead beside each helper call's row
// in the body (a.tspBeads), grey, or red for a failed one, as Tern's.
func (a *App) tspRunLine(c *ui.Context, k *colors, sf *rex.Surface, flat bool, body ui.Element) {
	x := float32(-7) // the line's middle
	if flat {
		x = 1
	}
	const end = 10 // its end, above the body's
	ui.Box(c.Key("run-line")).Absolute().Left(x-1).Top(0).Bottom(end).Width(2).Radius(1).Background(k.live).
		Shadow(0, 0, 10, 0, k.live.Alpha(0.55))
	if a.tspMotion() && !sf.Closed {
		if t := float32(time.Now().UnixMilli()%2000) / 2000; t < 0.7 {
			d := 7 + 12*t/0.7
			ui.Box(c.Key("run-ring")).Absolute().Left(x-d/2).Bottom(end-d/2).Size(d, d).Radius(d/2).
				Background(k.live.Alpha(0.55 * (1 - t/0.7)))
		}
		c.After(60 * time.Millisecond)
	}
	ui.Box(c.Key("run-dot")).Absolute().Left(x-3.5).Bottom(end-3.5).Size(7, 7).Radius(3.5).Background(k.live)
	if len(a.tspBeads) == 0 {
		return
	}
	top := body.Bounds()
	if top.H == 0 {
		return
	}
	failed, _ := a.spanColor(k, "error")
	for i, b := range a.tspBeads {
		r := b.row.Bounds()
		if r.H == 0 {
			continue
		}
		ink := k.textFaint
		if b.failed {
			ink = failed
		}
		ui.Box(c.Key(tspBeadKey(i))).Absolute().Left(x-3).Top(r.Y+r.H/2-top.Y-3).Size(6, 6).Radius(3).Background(ink)
	}
}

// tspBead is a helper call's row on a running call's line (tspRunLine),
// whose bead is keyed by its index (tspBeadKey).
type tspBead struct {
	row    ui.Element
	failed bool
}

type tspBeadKey int

// tspEvalLogos are the logos an eval's language badges draw as, with the
// languages' names, as Tern's.
var tspEvalLogos = map[string][2]string{
	"python": {"brand:python", "Python"},
	"js":     {"brand:javascript", "JavaScript"},
}

// tspLanguageLogos draws an eval's language badges as their languages'
// logos after its title, named in their tooltips, as Tern's, and returns
// its other badges, which draw as chips.
func (a *App) tspLanguageLogos(c *ui.Context, k *colors, badges []any) []any {
	rest := badges[:0:0]
	for i, b := range badges {
		m, _ := b.(map[string]any)
		text, _ := m["text"].(string)
		logo, ok := tspEvalLogos[text]
		if !ok {
			rest = append(rest, b)
			continue
		}
		ui.Icon(c.Key(fmt.Sprintf("lang%d", i)), icon(logo[0])).Size(14, 14).TextColor(k.textMuted).Shrink(0).
			Tooltip(logo[1]).Label(logo[1])
	}
	return rest
}

// tspChips draws chips: badges of text and tone, with their tooltips.
func (a *App) tspChips(c *ui.Context, k *colors, v any) {
	chips, _ := v.([]any)
	for i, ch := range chips {
		ch, _ := ch.(map[string]any)
		text, _ := ch["text"].(string)
		tone, _ := ch["tone"].(string)
		color := k.textMuted
		switch tone {
		case "accent", "info", "success":
			color = k.busy
		case "warning", "error":
			color = k.attention
		}
		chip := ui.Text(c.Key(fmt.Sprintf("chip%d", i)), text).FontSize(a.tspText(11)).TextColor(color).Padding(1, 6).Radius(4).Background(k.hover).Shrink(0)
		if title, _ := ch["title"].(string); title != "" {
			chip.Tooltip(title)
		}
	}
}

// tspActions draws buttons a program offers (a tool's head tools, a
// picker's action bar) as MyGo's buttons, as Tern's: the primary one as
// the primary button, one that is on as chosen, a danger one's label in
// the error color, a disabled one with its reason as its tooltip, the
// keys in the tooltip. A click sends the action with the button's id.
func (a *App) tspActions(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode, v any) {
	actions, _ := v.([]any)
	for i, ac := range actions {
		ac, _ := ac.(map[string]any)
		id, _ := ac["id"].(string)
		label, _ := ac["label"].(string)
		primary, _ := ac["primary"].(bool)
		danger, _ := ac["danger"].(bool)
		on, _ := ac["on"].(bool)
		disabled := ac["disabled"] != nil && ac["disabled"] != false
		key := c.Key(fmt.Sprintf("act-%d-%s", i, id))
		var btn ui.Element
		if primary {
			btn = ui.PrimaryButton(key, label)
		} else {
			btn = ui.Button(key, label)
		}
		btn.Shrink(0)
		if on {
			btn.Selected(true)
		}
		if danger {
			btn.TextColor(k.attention)
		}
		tip := label
		if keys, _ := ac["keys"].([]any); len(keys) > 0 {
			names := make([]string, 0, len(keys))
			for _, key := range keys {
				if s, ok := key.(string); ok {
					names = append(names, s)
				}
			}
			tip += "  " + strings.Join(names, " ")
		}
		if disabled {
			btn.Disabled(true)
			if why, ok := ac["disabled"].(string); ok {
				tip = why
			}
		}
		if tip != "" {
			btn.Tooltip(tip)
		}
		if btn.Clicked() && !disabled && !sf.Closed {
			// The keys stay the program's, not the button's.
			a.focusReq = p
			a.changed()
			a.tspSend(p, map[string]any{"ev": "action", "sf": sf.ID, "id": n.ID, "act": id})
		}
	}
}

// tspSend sends a program an event of its surface.
func (a *App) tspSend(p *Pane, ev map[string]any) {
	stream := p.stream
	go func() {
		if err := stream.TSPEvent(ev); err != nil {
			a.post(func() {
				a.toast(ui.Toast{Title: "The program did not get the event", Description: err.Error(), Type: "error"})
			})
		}
	}()
}

// liveMS is a live timer's milliseconds: the age the program gave, plus
// the time since the window first heard it, redrawn every second; with
// stopped, that. id names the timer among the surface's.
func (a *App) liveMS(c *ui.Context, p *Pane, sf *rex.Surface, id string, age float64, stopped *float64) float64 {
	key := fmt.Sprintf("%d/%s", sf.Image, id)
	if stopped != nil {
		delete(p.elapsed, key)
		return *stopped
	}
	if sf.Closed {
		return age
	}
	st, ok := p.elapsed[key]
	if !ok || st.age != age {
		st = elapsedStart{age: age, at: time.Now(), image: sf.Image, id: id}
		if p.elapsed == nil {
			p.elapsed = map[string]elapsedStart{}
		}
		p.elapsed[key] = st
	}
	if !a.elapsedDue {
		a.elapsedDue = true
		time.AfterFunc(time.Second, func() {
			a.elapsedDue = false
			c.Invalidate()
		})
	}
	return age + float64(time.Since(st.at)/time.Millisecond)
}

// sweepTimers forgets the live timers whose node the surfaces no longer
// have, as the working row between turns: the next turn's row, which
// often has the same id and the same age, counts from when it comes, not
// from the first turn's.
func (p *Pane) sweepTimers() {
	for key, st := range p.elapsed {
		if !p.mirror.Has(st.image, st.id) {
			delete(p.elapsed, key)
		}
	}
}
