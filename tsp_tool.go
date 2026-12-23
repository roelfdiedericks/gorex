package main

import (
	"fmt"
	"maps"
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
				phase := float64(c.Now().UnixMilli()%1600) / 1600
				ie.Opacity(float32(0.725 + 0.275*math.Cos(2*math.Pi*phase)))
				if r := ie.Bounds(); r.Y+r.H > p.hostBounds.Y && r.Y < p.hostBounds.Y+p.hostBounds.H {
					c.After(60 * time.Millisecond)
				}
			}
			a.tspRich(c, k, n.Props["title"], 13, false).FontWeight(500).Shrink(0)
			if target := n.Props["target"]; target != nil {
				if _, linked := a.tspFileTarget(c.Key("target"), k, p, n, false); !linked {
					a.tspToolTarget(c, k, target, workStr(n, "targetKind"), false, false).Shrink(1).MinWidth(0)
				}
			}
			badges, _ := n.Props["badges"].([]any)
			if name == "eval" {
				badges = a.tspLanguageLogos(c, k, badges)
			}
			ui.Box(c.Key("room")).Grow(1)
			if meta, _ := n.Props["meta"].([]any); len(meta) > 0 {
				for i, m := range meta {
					text := a.tspRich(c.Key(fmt.Sprintf("meta%d", i)), k, m, 11.5, false).Font(a.tspLook().mono).TextColor(k.textFaint).Shrink(0)
					if s, ok := m.(string); ok && name == "edit" && strings.HasPrefix(s, "→ ") {
						if path := tspToolPath(s[len("→ "):]); path != "" {
							a.tspFileText(text, k, p, path, nil)
						}
					}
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
		a.tspFoldHead(h, p, sf, n, collapsed)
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
			outer, outerBeading := a.tspToolBody, a.tspBeading
			a.tspToolBody, a.tspBeading = n, beading
			open, fold := a.tspToolOpen, a.tspToolFold
			if collapsible {
				a.tspToolOpen, a.tspToolFold = !collapsed, nil
				if collapsed {
					a.tspToolFold = n
				}
			}
			if beading {
				a.tspBeads = a.tspBeads[:0]
			}
			for _, ch := range body {
				a.tspNode(c, k, t, p, sf, ch)
			}
			a.tspToolBody, a.tspBeading = outer, outerBeading
			a.tspToolOpen, a.tspToolFold = open, fold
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
		live := k.live
		ui.Box(c.Key("run-ring")).Absolute().Left(x-10).Bottom(end-10).Size(20, 20).PassThrough().
			Draw(func(pt *ui.Painter, r ui.Rect) {
				if t := float32(time.Now().UnixMilli()%2000) / 2000; t < 0.7 {
					d := 7 + 12*t/0.7
					pt.Fill(ui.Rect{X: r.X + (20-d)/2, Y: r.Y + (20-d)/2, W: d, H: d}, live.Alpha(0.55*(1-t/0.7)), d/2)
				}
				pt.After(60 * time.Millisecond)
			})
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
			a.tspDispatch(p, sf, n, map[string]any{"ev": "action", "act": id})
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
	c.After(time.Second)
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

type tspViewKey struct {
	sf    string
	image uint32
	node  string
}

func (p *Pane) tspMore(sf *rex.Surface, n *rex.TSPNode) bool {
	return p.codeMore[tspViewKey{sf.ID, sf.Image, n.ID}] == n
}

func (a *App) toggleTSPMore(c *ui.Context, p *Pane, sf *rex.Surface, n *rex.TSPNode) {
	if fold := a.tspToolFold; fold != nil && n.Kind == "code" {
		if p.folds == nil {
			p.folds = make(map[string]bool)
		}
		p.folds[fmt.Sprintf("%d/%s", sf.Image, fold.ID)] = false
		a.tspDispatch(p, sf, fold, map[string]any{"ev": "toggle", "collapsed": false})
	} else {
		key := tspViewKey{sf.ID, sf.Image, n.ID}
		if p.codeMore[key] == n {
			delete(p.codeMore, key)
		} else {
			if p.codeMore == nil {
				p.codeMore = make(map[tspViewKey]*rex.TSPNode)
			}
			p.codeMore[key] = n
		}
	}
	a.tspResized(p, sf, n.ID)
	c.Invalidate()
}

func (p *Pane) tspLive(key tspViewKey, n *rex.TSPNode) bool {
	if p.closed || p.stream == nil || p.mirror.Node(key.sf, key.image, key.node) != n {
		return false
	}
	for i := range p.surfaces {
		sf := &p.surfaces[i]
		if sf.ID == key.sf && sf.Image == key.image {
			return !sf.Closed && !sf.NoListen
		}
	}
	return false
}

func (p *Pane) sweepTSPViews() {
	for image, v := range p.tspViews {
		if v.root == nil || p.mirror.Node(v.id, image, v.root.ID) != v.root {
			delete(p.tspViews, image)
			delete(p.dockH, image)
			delete(p.keptFrames, image)
		}
	}
	for key, v := range p.tspShells {
		if p.mirror.Node(key.sf, key.image, key.node) != v.node {
			delete(p.tspShells, key)
		}
	}
	for key, v := range p.tspOutputs {
		if p.mirror.Node(key.sf, key.image, key.node) != v.node {
			delete(p.tspOutputs, key)
		}
	}
	if f := p.tspFocus; f.node != nil && !p.tspLive(f.key, f.node) {
		p.tspFocus = tspFieldFocus{}
	}
	p.tspTapeModal = p.frontTape()
	for key, v := range p.tspTapes {
		if !p.tspLive(key, v.node) {
			delete(p.tspTapes, key)
		}
	}
	p.sweepTSPConfirms()
	p.sweepTSPPaste()
	for key, f := range p.fields {
		owner := key
		owner.node = f.node.ID // a synthetic #query belongs to its picker
		if !p.tspLive(owner, f.node) {
			delete(p.fields, key)
		}
	}
	for image, s := range p.workScans {
		if p.mirror.Node(s.surface, image, s.main.ID) != s.main {
			delete(p.workScans, image)
		}
	}
	for key, n := range p.codeMore {
		if p.mirror.Node(key.sf, key.image, key.node) != n {
			delete(p.codeMore, key)
		}
	}
	for key, v := range p.tspCodes {
		if p.mirror.Node(key.sf, key.image, key.node) != v.node {
			delete(p.tspCodes, key)
		}
	}
	for key, v := range p.tspDiffs {
		if p.mirror.Node(key.sf, key.image, key.node) != v.node {
			delete(p.tspDiffs, key)
		}
	}
	for key, d := range p.tspDocs {
		if !p.tspLive(key, d.node) {
			d.stopEdit()
			d.stopNotes()
			delete(p.tspDocs, key)
		}
	}
	for key, v := range p.tspJSONViews {
		if p.mirror.Node(key.sf, key.image, key.node) != v.node {
			delete(p.tspJSONViews, key)
		}
	}
	for key, v := range p.tspMenus {
		if !p.tspLive(key, v.node) {
			delete(p.tspMenus, key)
		}
	}
	for key, v := range p.tspReviews {
		if !p.tspLive(key, v.node) {
			delete(p.tspReviews, key)
		}
	}
}

// A batch belongs to a node instance, not just its wire ID. Only the
// call itself leaves the UI thread. Check the target between events too.
type tspBatch struct {
	key     tspViewKey
	node    *rex.TSPNode
	stream  *rex.Stream
	events  []map[string]any
	review  *tspReview
	confirm *tspConfirm
}

type tspOutbox struct {
	send     func(any) error
	queue    []tspBatch
	draining bool
}

func (a *App) tspDispatch(p *Pane, sf *rex.Surface, n *rex.TSPNode, events ...map[string]any) {
	if len(events) == 0 || sf.Closed || sf.NoListen {
		return
	}
	b := tspBatch{key: tspViewKey{sf.ID, sf.Image, n.ID}, node: n, stream: p.stream}
	if n.Kind == "picker" {
		b.confirm = p.tspConfirms[b.key]
	}
	if r := a.tspReview; r != nil && n != r.cancel && (n.Kind == "button" || n.Kind == "menu") {
		b.review = r
	}
	out := &p.tspOut
	if out.draining {
		b.events = events
		p.tspUndelivered(b)
		return
	}
	b.events = make([]map[string]any, len(events))
	for i, ev := range events {
		m := maps.Clone(ev)
		m["sf"], m["id"] = sf.ID, n.ID
		b.events[i] = m
	}
	// The head is in flight. Only replace an adjacent, still unsent
	// whole-document change, never an edit across a mode or action event.
	if size := len(out.queue); size > 1 && n.Kind == "doc" && len(events) == 1 && events[0]["ev"] == "change" {
		last := &out.queue[size-1]
		if last.node == n && last.key == b.key && last.stream == b.stream && len(last.events) == 1 && last.events[0]["ev"] == "change" {
			if d := p.tspDocs[b.key]; d != nil && d.node == n {
				text, _ := last.events[0]["text"].(string)
				d.unsent(text)
			}
			*last = b
			return
		}
	}
	if len(out.queue) >= 64 {
		// The first call still owns the lane until its completion.
		out.draining = true
		p.tspUndelivered(b)
		a.tspDeliveryFailed(p, "Too many pending events")
		return
	}
	out.queue = append(out.queue, b)
	if len(out.queue) == 1 {
		a.tspDeliver(p)
	}
}

func (p *Pane) tspUndelivered(b tspBatch) {
	p.tspFieldFailed(b)
	if d := p.tspDocs[b.key]; d != nil && d.node == b.node {
		for _, ev := range b.events {
			switch ev["ev"] {
			case "editing", "change":
				d.deliveryFailed()
			case "comment", "uncomment":
				d.notesFailed()
			}
		}
	}
}

func (a *App) tspDeliveryFailed(p *Pane, why string) {
	for _, b := range p.tspOut.queue {
		p.tspUndelivered(b)
	}
	p.tspOut.queue = nil
	a.toast(ui.Toast{Title: "The program did not get the event", Description: why, Type: "error"})
}

func (a *App) tspDeliver(p *Pane) {
	out := &p.tspOut
	if len(out.queue) == 0 {
		return
	}
	b := out.queue[0]
	if b.stream != p.stream || !p.tspLive(b.key, b.node) || b.node.Kind == "picker" && !p.tspConfirmAllowed(b) {
		a.tspDeliveryFailed(p, "The target is no longer available")
		return
	}
	if r := b.review; r != nil && b.events[0]["ev"] == "action" && (r.locked() ||
		p.mirror.Node(b.key.sf, b.key.image, r.node.ID) != r.node) {
		a.tspDeliveryFailed(p, "The plan changed. Review it again.")
		return
	}
	win, send := a.win, out.send
	go func() {
		err := send(b.events[0])
		done := func() {
			if out.draining {
				out.draining = false
				return
			}
			if err != nil {
				a.tspDeliveryFailed(p, err.Error())
				return
			}
			out.queue[0].events = b.events[1:]
			if len(b.events) == 1 {
				out.queue[0] = tspBatch{}
				out.queue = out.queue[1:]
			}
			a.tspDeliver(p)
		}
		if win != nil {
			win.Update(done)
		} else {
			a.post(done)
		}
	}()
}
