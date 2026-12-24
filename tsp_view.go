package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"gorex/internal/rex"
)

// A surface of the Tern Surface Protocol (TSP.md) draws over the pane's
// terminal: the program's tree of nodes, laid out in MyGo's UI. A
// screen surface fills the pane while it is open. An inline surface
// draws at the rows its anchor takes in the terminal (internal/rex
// tsp.go), which scroll with the output: as tall as its content, which
// the window measures and tells the server, whose anchor then takes
// that many rows; closed with keep, it stays drawn there, in the rows it
// had. The kinds drawn are those the server's hello reply names
// (internal/rex tspKinds); unknown kinds preserve readable children or
// plain alternative text. A click on a node that has a
// click action goes to the program as an action event.

// surfaces draws the pane's surfaces over its terminal, in the box the
// terminal's view fills.
func (a *App) surfaces(c *ui.Context, k *colors, t *Tab, p *Pane, host ui.Element) {
	a.tspPane, a.tspLinkClicked = p, false
	defer func() { a.tspPane = nil }()
	a.takeHints(c, p)
	// The nodes the overlays were anchored at in the last frame record
	// where they draw in this one (overlayAnchor).
	p.tspAnchorWant, p.tspAnchorNext, p.tspAnchorAt = p.tspAnchorNext, nil, nil
	if len(p.tspAnchorWant) > 0 {
		p.tspAnchorAt = make(map[string]tspAnchorBox, len(p.tspAnchorWant))
	}
	var placements []terminal.AppPlacement
	for i := range p.surfaces {
		sf := &p.surfaces[i]
		// The surface's colors: its program's palette over GoRex's.
		k := a.surfaceColors(k, sf)
		switch {
		case sf.Mode == "screen":
			a.screenSurface(c, k, t, p, sf)
		case sf.Image != 0:
			if placements == nil {
				placements = p.surfacePlacements(c, host)
			}
			// Its anchor (one cell) and its end marker (two): from the
			// anchor, or when the scrollback dropped it, up from the end,
			// its head cut.
			var start, end *terminal.AppPlacement
			for i := range placements {
				switch pl := &placements[i]; {
				case pl.Image != sf.Image:
				case pl.Cols == 2:
					end = pl
				default:
					start = pl
				}
			}
			switch {
			case start != nil:
				a.inlineSurface(c, k, t, p, sf, *start, false)
			case end != nil:
				pl, up := *end, max(sf.Rows, 1)-1
				pl.Row -= up
				pl.Rect.Y -= pl.Rect.H / float32(max(pl.Rows, 1)) * float32(up)
				a.inlineSurface(c, k, t, p, sf, pl, true)
			default:
				// The mirror can lead terminal output by several frames.
				// The placement arriving will cause the next draw.
				continue
			}
		}
		// A hidden or non-field target must not steal focus later.
		if f := p.tspFocus; f.node != nil && f.key.sf == sf.ID && f.key.image == sf.Image {
			p.tspFocus = tspFieldFocus{}
		}
	}
	a.tspPal = nil
	a.tspJump(c, k, p)
	a.surfaceZoom(c, k, t, p)
}

// tspJump draws, while a live omp transcript is scrolled back, a round ↓
// button at the pane's right edge above the composer, as Tern does: it
// widens to tell how many lines are below as the pointer comes over it,
// and a click brings the view to the end. It takes no focus, so the keys
// stay with the composer, and hands the wheel to the terminal. Its width
// is animated here, its right edge where it is: a transition of its size
// put it at its new left edge at once, away from the pointer, which then
// left it, and it went back and forth.
func (a *App) tspJump(c *ui.Context, k *colors, p *Pane) {
	dock := p.dockOver()
	below := p.term.LinesBelow()
	if dock <= 0 || below <= 0 {
		return
	}
	const round = 28
	pill := ui.Row(c.Key("tsp-jump")).Absolute().Right(p.term.ScrollbarStrip()+6).Bottom(dock+tspDockPadBottom+8).
		Height(round).AlignItems(ui.Center).ClipX().
		Radius(round/2).Background(k.panel).Border(1, k.panelBorder).Cursor(ui.CursorPointer).
		Font(a.tspLook().font).
		Transition(ui.ElementTransition{Duration: 150 * time.Millisecond, Colors: true, Enter: &ui.Motion{}, Exit: &ui.Motion{}})
	hovered := pill.Hovered()
	shown := float32(0)
	if hovered {
		shown = 1
	}
	text := fmt.Sprintf("%d lines below", below)
	if below == 1 {
		text = "1 line below"
	}
	// The arrow and the count, at their own width: the pill as wide as
	// the arrow shows the arrow alone, and widening shows the count.
	full := float32(round)
	pill.Children(func() {
		inner := ui.Row(c.Key("inner")).Shrink(0).Padding(0, 10).Gap(6).AlignItems(ui.Center)
		full = max(inner.Bounds().W, round)
		inner.Children(func() {
			ui.Text(c, "↓").FontSize(a.tspText(13)).TextColor(k.textMuted)
			ui.Text(c.Key("label"), text).FontSize(a.tspText(12)).TextColor(k.textMuted).SingleLine().
				Opacity(pill.Animate("label", shown, 150*time.Millisecond))
		})
	})
	target := float32(round)
	if hovered {
		target = full
	}
	pill.Width(pill.Animate("width", target, 150*time.Millisecond))
	term, view := p.term, p.hostBounds
	pill.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		b := pill.Bounds()
		ev.X, ev.Y = ev.X+b.X-view.X, ev.Y+b.Y-view.Y
		p.tspNavigate()
		return term.Scroll(ev)
	})
	if pill.Clicked() {
		p.tspNavigate()
		term.ScrollToBottom()
		a.services.Invalidate()
	}
}

// screenSurface draws a screen surface over a pane's terminal, filling
// the box it is in: its content scrolls, and its dock stays at the
// bottom, as Tern's: the rewind page's map of branches, and its bar on a
// card across the pane.
func (a *App) screenSurface(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface) {
	a.tspOverlays = a.tspOverlays[:0]
	a.tspDock = nil
	page := ui.Column(c.Key("tsp-page-" + sf.ID)).Absolute().Fill().Background(k.bgBottom).Font(a.tspLook().font)
	page.Children(func() {
		s := ui.Scroll(c.Key("tsp-"+sf.ID)).Grow(1).MinHeight(0).FillWidth().Padding(12, 16)
		s.Children(func() { a.surfaceContent(c, k, t, p, sf, true) })
		if s.Pressed() {
			a.surfacePressed(t, p)
		}
		dock := a.tspDock
		if dock == nil || tspBlank(dock) {
			return
		}
		ui.Column(c.Key("tsp-page-dock")).FillWidth().Shrink(0).Padding(0, 10, 10, 10).Children(func() {
			a.tspPinned = true
			for _, ch := range dock.Children {
				if role, _ := ch.Props["role"].(string); role != "omp.rewind.bar" {
					a.tspNode(c, k, t, p, sf, ch)
					continue
				}
				card := floatingPanel(c, k, ui.Column(c.Key("bar-"+ch.ID)), true).FillWidth().Padding(8, 14)
				card.Children(func() { a.tspNode(c, k, t, p, sf, ch) })
				if card.Pressed() {
					a.surfacePressed(t, p)
				}
			}
			a.tspPinned = false
		})
	})
	a.surfaceOverlays(c, k, t, p, sf)
}

// inlineSurface draws an inline surface from its anchor's row, over the
// terminal's width. Live, it is as tall as its content, and its height
// in rows, as the last frame laid it out, goes to the server when it
// differs from the rows the surface has; kept, it is cut to those rows.
// Live with a dock, it reaches the pane's bottom, where the dock is
// pinned, over the rows the server pads it with (tspTracker.padding):
// no terminal shows between them; its content is laid out up from its
// end, above the dock, when it needs more rows than it has. A surface
// takes no more rows than the scrollback keeps (rex.Surface.Most):
// content taller shows its end, its head cut, as a terminal's oldest
// lines go first; so does a surface whose anchor the scrollback dropped
// (headless), placed up from its end marker. Scrolled out of the
// viewport it draws nothing.
func (a *App) inlineSurface(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, pl terminal.AppPlacement, headless bool) {
	_, screenRows := p.term.Size()
	docked := !sf.Closed && tspDocked(sf)
	// A live surface with a dock reaches the pane's bottom whatever rows
	// it has: it shows while its anchor is above the view's end.
	v := p.viewport(sf)
	rows := max(sf.Rows+sf.Dock, v.report.want.rows+v.report.want.dock, 1) + sf.Spare
	if pl.Row >= screenRows || !docked && pl.Row+rows <= 0 {
		// Scrolled above a live surface's start, its dock stays pinned
		// at the pane's bottom, as Tern's composer does: the user types,
		// and the focus in its field stays, whatever part of the
		// scrollback is in view.
		if docked {
			a.surfaceDock(c, k, t, p, sf, tspDockRegion(sf), pl.Rect.X)
		}
		return
	}
	cell := pl.Rect.H / float32(max(pl.Rows, 1))
	// The most rows the content takes, and whether the last frame
	// measured it taller.
	most := 0
	if sf.Most > 0 {
		most = max(sf.Most-sf.Dock, 1)
		if sf.Closed {
			most = sf.Most
		}
	}
	// A surface settling after a change of the pane's width is laid out
	// from its end, as one cut, while what is far above the view keeps
	// the heights measured before (tsp_cull.go).
	settle := &v.settle
	a.settling(p, settle)
	if !docked {
		settle.synced = true
	}
	cut := headless || most > 0 && v.need > most || docked && settle.on
	// A live surface with a dock ends above its dock, as Tern's transcript
	// ends above its composer: it is laid out up from its end. With the
	// view at the terminal's end, that is the pane's bottom, whatever rows
	// the server has given it yet: a line of output it has no row for
	// (TSPSize) shows above the dock at once, the content's head cut at
	// the anchor, and the rows the server then adds (padding, which
	// scrolls the terminal, or fewer rows spare) show more of the head,
	// the end staying where it is. Placed by those rows instead, it moved
	// as they came, and again as the terminal scrolled, which the window
	// gets apart from them. Scrolled back (held), the node at the top of
	// the view keeps its place, and moves only as the terminal scrolls:
	// what changes above it, as a section omp folds when it is done,
	// grows or shrinks upward, out of sight, and output that comes goes
	// under it (tspHolding).
	// Content that needs fewer rows than the screen has under its anchor
	// starts at the anchor.
	fromEnd := cut || docked
	// Placements and AtBottom describe the last paint. The viewport
	// itself can already have left the tail on this input event.
	lines := 0
	if docked {
		lines = p.term.LinesBelow()
	}
	paintedEnd := docked && p.term.AtBottom()
	atEnd := paintedEnd && lines == 0 && !v.reflow
	if docked && p.tspGrid.frozen {
		// The placements are from before the restart. Use the reading
		// state from that same paint, not the partially rebuilt grid.
		atEnd = !v.reading
	}
	held := v.placed && docked && !atEnd
	if !held {
		v.correction = 0
	}
	box := ui.Box(c.Key(fmt.Sprintf("tsp-%d", sf.Image))).Absolute().Left(pl.Rect.X).Top(pl.Rect.Y).Right(p.term.ScrollbarStrip()).Background(k.bgBottom).Font(a.tspLook().font)
	// A live surface with a dock reaches the screen's last row, under its
	// rows, where the cursor stays (rex.tspTracker.padding).
	below := float32(0)
	if docked {
		below = cell
	}
	// The least height of the content laid out from the end: what starts
	// it at the anchor when it fits, the anchor on the screen.
	fill := float32(0)
	// The box's height, but for one that reaches the pane's bottom.
	boxH := float32(-1)
	switch {
	case sf.Closed:
		boxH = cell * float32(sf.Rows)
		box.Height(boxH)
	case atEnd:
		box.Bottom(0)
		if !cut && pl.Row >= 0 {
			fill = max(cell*float32(screenRows-pl.Row)-8-below, 0)
		}
	case held:
		box.Bottom(0)
	case cut:
		// Its rows, and its dock's, which reach the pane's bottom
		// when it is scrolled to the end: a surface cut takes the
		// screen.
		boxH = cell*float32(sf.Rows+sf.Dock+sf.Spare) + below
		box.Height(boxH)
	case docked:
		// Scrolled back: its rows, and its dock's, or as many as the
		// screen has under its anchor, which the server pads it with
		// while its content needs fewer (rex.Surface.under).
		span := max(sf.Rows+sf.Dock+sf.Spare, screenRows-1-pl.Row)
		boxH = cell*float32(span) + below
		box.Height(boxH)
		if pl.Row >= 0 {
			fill = max(cell*float32(span-sf.Spare)-8, 0)
		}
	}
	if fromEnd || sf.Closed {
		box.Clip()
	}
	if !fromEnd {
		// Under the rows the surface has spare above its content, with
		// its anchor in the scrollback (rex.Surface.Spare).
		box.Padding(4+cell*float32(sf.Spare), 8, 4, 8)
	}
	// The wheel over the surface scrolls the terminal, as over its rows.
	term, at := p.term, pl.Rect
	box.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		ev.X, ev.Y = ev.X+at.X, ev.Y+at.Y
		p.tspNavigate()
		return term.Scroll(ev)
	})
	a.tspOverlays = a.tspOverlays[:0]
	a.tspDock = nil
	var content, end ui.Element
	box.Children(func() {
		if !fromEnd {
			// The content hangs from the box's top, where its nodes
			// are measured from.
			a.startCulling(p, sf, settle, box.Bounds().Y, func(view ui.Rect) float32 { return view.Y + pl.Rect.Y })
			content = a.surfaceContent(c, k, t, p, sf, !sf.Closed)
			return
		}
		// Laid out from the box's bottom, the content's head goes out
		// of the top, where the box cuts it; at least as tall as fill,
		// content that fits starts at the top. Held, it is placed by
		// the node at the top of the view, or without one in view, at
		// the top it had in the last frame.
		end = ui.Column(c.Key("end")).Absolute().Left(8).Right(8)
		// Its nodes are measured from its top, which is where its
		// bottom is less its height: the box's top moves with the
		// anchor and the rows the server gives, which leave the
		// content's end where it is, so offsets from the box's top go
		// stale, and the nodes culled by them stayed culled, the view
		// blank, as when a resumed session took its rows at once.
		last, b := end.LayoutBounds(), box.LayoutBounds()
		view := p.hostBounds
		marker := view.Y + pl.Rect.Y
		if docked && last.H > 0 && b.H > 0 {
			base := b.Y
			if held {
				base = v.readingBox(paintedEnd, b.Y, marker)
				a.tspHeld = tspHolding{on: true, line: max(view.Y, b.Y), box: base, screen: view.H}
			}
			v.top, v.placed = last.Y-base, true
		}
		a.startCulling(p, sf, settle, last.Y, func(view ui.Rect) float32 {
			if held {
				return view.Y + pl.Rect.Y + v.top
			}
			bottom := view.Y + view.H
			if boxH >= 0 {
				bottom = view.Y + pl.Rect.Y + boxH
			}
			return bottom - 4 - below - p.dockH[sf.Image] - last.H
		})
		end.Children(func() { content = a.surfaceContent(c, k, t, p, sf, !sf.Closed).Shrink(0) })
		if held {
			inset := 4 + below + p.dockH[sf.Image]
			bottom := view.Y + view.H - inset
			// A surviving line wins. If the whole block disappeared,
			// keep the last origin only as far as the new content goes.
			// The unshrunk column still measures and draws past the end.
			if a.tspHeld.found {
				end.Top(v.top).HoldTop(a.tspHeld.at)
			} else {
				// Inside a tall diff there is no individual line to hold.
				// Resolve both edges in this layout: a height cap from the
				// last frame would move the text by the keyboard's height.
				// The unshrinkable content starts at the top on overflow;
				// if it folds, the free space goes above it.
				end.Top(v.top).Bottom(inset).Justify(ui.End)
			}
			// Only correct a resting, synchronized terminal, never an
			// in-flight wheel glide, a pending echo or a user jump.
			still := v.reading && !settle.on && settle.left == 0 && !paintedEnd && b.Y == marker && lines > 0 &&
				sf.Spare > 0 && pl.Row+sf.Rows+sf.Dock+sf.Spare == lines+screenRows-1
			if cell > 0 && !p.tspGrid.frozen && (v.reflow || still) {
				prev := content.LayoutBounds()
				if prev.H > 0 {
					v.matchDistance(p, prev.Y+prev.H-bottom, cell, lines)
				}
				v.reflow = false
			}
		}
		v.reading = held
		a.tspHeld = tspHolding{}
		if docked {
			// A last, solitary update also needs a frame to consume its
			// measurement. Don't keep repainting a stationary transcript.
			h, services := content.LayoutBounds().H, c.Services()
			content.Draw(func(_ *ui.Painter, r ui.Rect) {
				if r.H != h {
					services.Invalidate()
				}
			})
			if tspLayoutLog != nil {
				a.traceTranscript(content, held, atEnd, sf.Image, p.mirror.Version(), pl.Rect.Y)
			}
		}
	})
	a.endCulling(p, settle)
	if box.Pressed() {
		// Desktop sends the keys to the terminal. On Android this may
		// be the start of a swipe, not a request for text input.
		a.surfacePressed(t, p)
		p.termHeld = !touchKeys
	}
	if dock := a.tspDock; dock != nil {
		a.surfaceDock(c, k, t, p, sf, dock, pl.Rect.X)
	}
	// The dock is a sibling, not part of the measured transcript. Use
	// both sizes from the same layout. Only the viewport gets a moving
	// limit; neither measurement includes it or the terminal's padding.
	dockH := float32(0)
	if docked {
		dockH = p.dockH[sf.Image]
	}
	ch := content.LayoutBounds().H
	reflow := settle.on && a.drawn <= settle.at+2 || settle.left > 0
	if fromEnd && !held {
		end.Bottom(4 + below + dockH)
		if fill > dockH {
			end.MinHeight(fill - dockH)
		}
		if atEnd && !reflow && a.tspMotion() && is(a.eff.Appearance.SmoothScroll) {
			v.follow(c, end, end.LayoutBounds().H, ch, p.hostBounds.H)
		}
	}
	a.surfaceOverlays(c, k, t, p, sf)
	if cell <= 0 {
		return
	}
	// A kept surface can grow once. Don't spend that measurement
	// on the last live layout before the composer was detached.
	if sf.Closed {
		if p.keptFrames == nil {
			p.keptFrames = map[uint32]int{}
		}
		p.keptFrames[sf.Image]++
		if p.keptFrames[sf.Image] < 2 {
			return
		}
	}
	if ch <= 0 || docked && (dockH <= 0 || reflow && settle.on) {
		return
	}
	if docked && tspLayoutLog != nil {
		a.logSurfaceLayout(p, sf, pl, screenRows, cut, dockH, ch, box.Bounds())
	}
	size, need := tspMeasuredSize(ch, dockH, cell, sf.Most)
	v.need = need
	mirror := tspSize{sf.Rows, sf.Dock}
	if docked {
		settle.synced = size == mirror
	}
	if sf.Closed && size.rows <= sf.Rows {
		return
	}
	if st := p.tray[sf.Image]; docked && st != nil && (st.moving || st.rowMoving) {
		// Report the final tray height, not each animation step.
		return
	}
	a.reportRows(p, v, sf.Image, size, mirror)
}

// tspHolding finds, as a held surface's content is built, the node it is
// placed by: the node at the top of the view in the last frame's layout,
// the first one drawn whose box then reached below line (the view's top,
// or the box's where the surface starts lower), inner nodes before the
// node around them, as each is drawn after what is inside it. The content
// goes where that node is at below the box's top (ui.Element.HoldTop),
// as it was in the last frame: as the terminal scrolls, the box and the
// node move with it, and what changes above the node moves what is above.
type tspHolding struct {
	on, found  bool
	line, box  float32
	at, screen float32
}

// tspHold takes el, the element of a node just drawn, as the node the
// held content is placed by, when none is yet and its box in the last
// frame reached below the line.
func (a *App) tspHold(el ui.Element) {
	h := &a.tspHeld
	if !h.on || h.found || a.tspPinned {
		return
	}
	b := el.LayoutBounds()
	if b.H <= 0 || b.Y+b.H <= h.line {
		return
	}
	// After a tool folds, its outer column may be the only survivor.
	// Its top, many screens away, is not a visible reading position.
	if h.screen > 0 && (b.Y < h.line-h.screen || b.Y >= h.line+h.screen) {
		return
	}
	h.found, h.at = true, b.Y-h.box
	el.HoldHere()
}

// tspSize is what a window measures a live inline surface to need: the
// rows of its content, and of the dock pinned under it.
type tspSize struct{ rows, dock int }

// composerShadow raises the composer's card as Tern's (themes.css
// --pop-shadow, --rim): outside, a hairline edge, a contact shadow, a
// near one and a soft drop; inside, a rim of white, strongest at the
// top, faint down the sides, a little more at the bottom. Over output
// scrolled under the dock (busy, as Tern's backdrop-busy) the shadows
// cast 1.6 times as dark and a quarter wider, eased over 0.3s; anim is
// the element that keeps the easing.
func (a *App) composerShadow(card, anim ui.Element, p *Pane) {
	busy := float32(0)
	if !p.term.AtBottom() {
		busy = 1
	}
	b := anim.AnimateTo("shadow-busy", busy, ui.Animation{Duration: 300 * time.Millisecond})
	panelShadow(card, a.dark, true, b)
}

// tspDocked reports whether a surface has a dock region, as the server
// pads it for (rex.Surface.docked).
func tspDocked(sf *rex.Surface) bool { return tspDockRegion(sf) != nil }

// tspDockRegion is a surface's dock region, nil for none.
func tspDockRegion(sf *rex.Surface) *rex.TSPNode {
	if sf.Root == nil {
		return nil
	}
	for _, n := range sf.Root.Children {
		if n.ID == "dock" {
			return n
		}
	}
	return nil
}

// surfaceDock draws a live surface's dock region (a program's composer
// and status bar) pinned to the bottom of the pane, where the user
// types whatever part of the output they look at. At the bottom, the
// transcript ends above the dock. It floats over the output: centered,
// no wider than the OMP settings' composer width. Scrolled back, the
// output under the dock's strip shows blurred (dockBand), the dock's own
// cards solid over it.
func (a *App) surfaceDock(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, dock *rex.TSPNode, x float32) {
	if h := p.dockH[sf.Image]; h > 0 && !p.term.AtBottom() {
		a.dockBand(c, k, p, sf, x, dockLead+min(h+tspDockPadTop+tspDockPadBottom, dockBandMost))
	}
	// The pinned strip passes the pointer through beside the dock, to the
	// output under it.
	pinned := ui.Column(c.Key(fmt.Sprintf("tsp-dock-%d", sf.Image))).Absolute().Left(x).Right(p.term.ScrollbarStrip()).Bottom(0).
		Padding(tspDockPadTop, 16, tspDockPadBottom, 16).AlignItems(ui.Center).Font(a.tspLook().font).PassThrough()
	term := p.term
	var inner ui.Element
	pinned.Children(func() {
		inner = ui.Column(c).Gap(a.tspGap(8)).FillWidth().MaxWidth(a.tspLook().dockW).Children(func() {
			a.dockNodes(c, k, t, p, sf, dock)
		})
	})
	inner.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		p.tspNavigate()
		return term.Scroll(ev)
	})
	if inner.Pressed() {
		a.surfacePressed(t, p)
	}
	prev, services := pinned.LayoutBounds().H, c.Services()
	pinned.Draw(func(_ *ui.Painter, r ui.Rect) {
		if r.H != prev {
			services.Invalidate()
		}
	})
	if h := prev - tspDockPadTop - tspDockPadBottom; h > 0 && h != p.dockH[sf.Image] {
		if p.dockH == nil {
			p.dockH = map[uint32]float32{}
		}
		p.dockH[sf.Image] = h
	}
}

// dockNodes draws the nodes of a dock region, pinned, knowing its tray,
// whose quiet dots its status row takes (tsp_tray.go).
func (a *App) dockNodes(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, dock *rex.TSPNode) {
	a.tspPinned, a.trayAt = true, findTray(dock)
	for _, ch := range dock.Children {
		a.tspNode(c, k, t, p, sf, ch)
	}
	a.tspPinned, a.trayAt = false, trayDock{}
}

// dockBlur is how much the output blurs at the bottom of the dock's
// strip, in DIPs: its text no longer reads, its shape still shows; and
// dockDim how much of the surface's background it fades under then.
// dockLead is how far above the dock the strip starts, about a line, so
// that the blur grows over the line before the dock; dockBandMost the
// most of the dock the strip covers, from the pane's bottom, so that a
// tall dock (its tray's peek open) does not blur the whole view.
const (
	dockBlur     = 8
	dockDim      = 0.35
	dockLead     = 24
	dockBandMost = 240
)

// dockBand draws the strip h tall at the pane's bottom, from x to the
// scroll bar, that the dock floats in, over the output scrolled back
// under it: blurred and dimmed, as Tern's, from none at its top to the
// most at its bottom. At the end of the output nothing is under the
// dock, so it has none there.
func (a *App) dockBand(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, x, h float32) {
	band := func(key string) ui.Element {
		return ui.Box(c.Key(fmt.Sprintf("tsp-dock-%s-%d", key, sf.Image))).Absolute().Left(x).Right(p.term.ScrollbarStrip()).
			Bottom(0).Height(h).PassThrough()
	}
	// glass.Blur's mask reads From, To, Start and End, not Stops.
	band("blur").Material(glass.Blur{Radius: dockBlur, Mask: &ui.LinearGradient{From: ui.Transparent, To: ui.RGB(0, 0, 0), Angle: 180}})
	band("dim").LinearGradient(ui.LinearGradient{From: k.bgBottom.Alpha(0), To: k.bgBottom.Alpha(dockDim), Angle: 180})
}

// The room around the dock, in DIPs.
const (
	tspDockPadTop    = 6
	tspDockPadBottom = 10
)

// tspComposer draws a program's composer in the dock (omp's role
// omp.editor) as Tern does: a card around the input and the bar under
// it, its context meter a hairline along the card's top edge, filled to
// what is used, with the share used over the fill's end and the window's
// size over the line's (tspEdgeLabels, tspEdgeLine). What the dock has above the
// composer (omp's activity row) floats over the output, outside the card.
func (a *App) tspComposer(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	var meter *rex.TSPNode
	var rest []*rex.TSPNode
	for _, ch := range n.Children {
		if hidden, _ := ch.Props["hidden"].(bool); ch.Kind == "meter" && meter == nil && !hidden {
			meter = ch
		} else {
			rest = append(rest, ch)
		}
	}
	col := ui.Column(key).FillWidth()
	// Its fields' popups open above it (tspOverlayAt).
	p.tspCard = col.Bounds()
	col.Children(func() {
		// The pointer over the meter, its labels or its marks' icons
		// raises it, as Tern's: hot goes 0 to 1 over tspEdgeHotMove.
		var hot float32
		if p.tspMeterHot {
			hot = 1
		}
		hot = col.AnimateTo("meter-hot", hot, ui.Animation{Duration: tspEdgeHotMove})
		var labels ui.Element
		if meter != nil {
			labels = a.tspEdgeLabels(c, k, meter, hot)
		}
		// omp's tray, while something runs: a tab on top of the card,
		// under the meter, which then runs along the tab's top edge.
		if tray := a.trayAt.tray; tray != nil && a.trayOnComposer(p, sf, tray) {
			a.tspTray(c, c.Key("tray-tab"), k, t, p, sf, tray, true)
		}
		// Raised as Tern's, opaque, so that the output under the card
		// does not show through: in a dark theme a touch toward the
		// text's color from the output's, in a light one toward white,
		// lighter than the output and the tray on it, as Tern's white
		// card. Its border is a touch toward the text's color.
		raised := k.bgBottom.Mix(k.text, 0.06)
		if !a.dark {
			raised = k.bgBottom.Mix(ui.RGB(255, 255, 255), 0.7)
		}
		// Keep the focused editor when the tray tab above it turns into
		// dots, including at the end of the closing animation.
		cardEl := ui.Column(c.Key("composer-card")).FillWidth().Radius(tspComposerR).Background(raised)
		a.composerShadow(cardEl, col, p)
		cardEl.Children(func() {
			body := ui.Column(c).Gap(10).FillWidth().Radius(tspComposerR).Padding(16, 16, 14, 16)
			if n.Props["role"] == "omp.editor.ask" {
				if h := p.hostBounds.H; h > 0 {
					body.MaxHeight(max(0, h-tspDockPadTop-tspDockPadBottom))
				}
				body.Children(func() { a.tspAsk(c, k, t, p, sf, rest) })
				return
			}
			body.Children(func() {
				// While the tray's row shows, its lit card and MAIN tell
				// what is viewed and lead back: the Viewing line hides,
				// as Tern's.
				rowViewing := a.trayAt.viewing != "" && a.trayAt.tray != nil && a.trayOnComposer(p, sf, a.trayAt.tray)
				a.tspFieldBare = true
				for _, ch := range rest {
					if role, _ := ch.Props["role"].(string); rowViewing && role == "omp.composer.focus" {
						continue
					}
					a.tspNode(c, k, t, p, sf, ch)
				}
				a.tspFieldBare = false
			})
		})
		if cardEl.PressedInside() {
			// The tray's peek closes, and a row from the dots folds.
			a.trayComposerPressed(p, sf)
		}
		if meter != nil {
			// Over the card's top border, inside its corners, as tall as
			// to take a click a few DIPs either side of it; omp's tone
			// pending says a turn runs.
			tone, _ := n.Props["tone"].(string)
			line := a.tspEdgeLine(c, k, meter, tone == "pending", hot).Absolute().Top(tspEdgeLabelsH - tspEdgeLinePad).Left(tspComposerR).Right(tspComposerR)
			a.tspClick(t, p, sf, meter, labels)
			a.tspClick(t, p, sf, meter, line)
			if title, _ := meter.Props["title"].(string); title != "" {
				labels.Tooltip(title)
				line.Tooltip(title)
			}
			if over := labels.Hovered() || line.Hovered(); over != p.tspMeterHot {
				p.tspMeterHot = over
				a.changed()
			}
		}
	})
	return col
}

// tspEdgeLabelsH is the height of the labels over a composer's edge meter,
// and tspComposerR the radius of the composer's card, whose corners the
// meter keeps inside. The line's box reaches tspEdgeLinePad above and
// below it, to take a click; tspEdgeHotMove is how long the meter takes to
// rise under the pointer, as Tern's.
const (
	tspEdgeLabelsH = 15
	tspComposerR   = 22
	tspEdgeLinePad = 3
	tspEdgeHotMove = 180 * time.Millisecond
)

// tspEdgeLabels draws the labels of a composer's edge meter, over the
// card: the share used ending where the fill ends, and the total at the
// right end, faint, the text's color under the pointer (hot 1). Each mark
// with an icon (omp's compaction summary and auto-compact) has it over
// the line, as Tern's, faint, its tone's color if it has one, its title a
// tooltip; it rises 3 DIPs and goes solid under the pointer.
func (a *App) tspEdgeLabels(c *ui.Context, k *colors, n *rex.TSPNode, hot float32) ui.Element {
	value, _ := n.Props["value"].(float64)
	value = max(0, min(1, value))
	label, _ := n.Props["label"].(string)
	total, _ := n.Props["total"].(string)
	marks, _ := n.Props["marks"].([]any)
	ink := k.textFaint.Mix(k.text, hot)
	row := ui.Row(c.Key("edge-labels")).FillWidth().Height(tspEdgeLabelsH).Padding(0, tspComposerR).AlignItems(ui.End)
	span := row.Bounds().W - 2*tspComposerR
	row.Children(func() {
		ui.Row(c).Grow(float32(value)).Basis(0).MinWidth(0).Justify(ui.End).Children(func() {
			if label != "" {
				ui.Text(c, label).FontSize(a.tspText(10.5)).TextColor(ink).SingleLine()
			}
		})
		ui.Row(c).Grow(float32(1 - value)).Basis(0).MinWidth(0).Justify(ui.End).Children(func() {
			if total != "" {
				ui.Text(c, total).FontSize(a.tspText(10.5)).TextColor(ink).SingleLine()
			}
		})
		if span <= 0 {
			return
		}
		for i, m := range marks {
			m, _ := m.(map[string]any)
			name, _ := m["icon"].(string)
			svg := tspIconSVG(name)
			if svg == nil {
				continue
			}
			at, _ := m["at"].(float64)
			tone, _ := m["tone"].(string)
			color := k.textFaint
			if tone != "" {
				color = elTone(k, tone)
			}
			mark := ui.Box(c.Key(fmt.Sprintf("edge-mark-%d", i))).Absolute().Size(10, 10).
				Left(tspComposerR + span*float32(max(0, min(1, at))) - 5).Bottom(2 + 3*hot)
			if title, _ := m["title"].(string); title != "" {
				mark.Tooltip(title)
			}
			mark.Children(func() {
				ui.Icon(c, svg).Size(10, 10).TextColor(color.Alpha(0.75 + 0.25*hot))
			})
		}
	})
	return row
}

// tspEdgeSweep is how long the streak of a running turn takes to cross a
// composer's edge meter, as Tern's.
const tspEdgeSweep = 2200 * time.Millisecond

// tspEdgeLine draws a composer's edge meter as Tern's: a hairline, the
// text's color faint, filled in it a little stronger to the share used
// (the error's color past the bad threshold), its parts in their tokens'
// colors (omp's summed part past the compaction summary's mark in the
// accent's). Under the pointer (hot 1) it thickens to 2 DIPs and its
// marks show, ticks across it. While a turn runs, a streak in the text's
// color, a quarter of the line wide, crosses the whole line from left to
// right.
func (a *App) tspEdgeLine(c *ui.Context, k *colors, n *rex.TSPNode, running bool, hot float32) ui.Element {
	value, has := n.Props["value"].(float64)
	value = max(0, min(1, value))
	marks, _ := n.Props["marks"].([]any)
	parts, _ := n.Props["parts"].([]any)
	fill := k.text.Alpha(0.42)
	if tspMeterFill(k, n) == k.attention {
		fill = k.attention
	}
	line := ui.Box(c.Key("edge-line")).Height(2*tspEdgeLinePad + 2)
	var sweep float32 = -1
	if running && a.tspMotion() {
		sweep = line.Loop("sweep", tspEdgeSweep, ui.EaseInOut)
	}
	line.Draw(func(pt *ui.Painter, r ui.Rect) {
		r.Y += tspEdgeLinePad - hot*0.5
		r.H = 1 + hot
		pt.Fill(r, k.text.Alpha(0.09+0.04*hot), r.H/2)
		if has && len(parts) > 0 {
			x := r.X
			for _, part := range parts {
				part, _ := part.(map[string]any)
				v, _ := part["value"].(float64)
				w := r.W * float32(max(0, min(1, v)))
				color := fill
				if tok, _ := part["token"].(string); tok != "" {
					color = elTone(k, tok)
				}
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: min(w, r.X+r.W-x), H: r.H}, color, r.H/2)
				x += w
			}
		} else if has {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(value), H: r.H}, fill, r.H/2)
		}
		if sweep >= 0 {
			// From wholly before the line's start to wholly past its end.
			w := r.W * 0.24
			x := r.X - w + sweep*(r.W+w)
			pt.Clip(r, 0, func() {
				pt.FillGradient(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
					{Color: k.text.Alpha(0), At: 0},
					{Color: k.text.Alpha(0.85), At: 0.7},
					{Color: k.text.Alpha(0), At: 1},
				}}, 0)
			})
		}
		if hot <= 0 {
			return
		}
		for _, m := range marks {
			m, _ := m.(map[string]any)
			at, _ := m["at"].(float64)
			color := k.text.Alpha(0.4)
			if tone, _ := m["tone"].(string); tone != "" {
				color = elTone(k, tone)
			}
			color = color.Alpha(hot)
			pt.Fill(ui.Rect{X: r.X + r.W*float32(max(0, min(1, at))), Y: r.Y - 3, W: 1, H: r.H + 6}, color, 0)
		}
	})
	return line
}

// tspSubmit draws omp's send and stop controls in the composer
// (omp.composer.send, a keycap of Enter, and omp.composer.stop, the
// word) as Tern does: a round button, a return arrow on it, or a square
// while a turn runs. Send is faint while there is nothing to send (idle:
// the composer empty), as is a muted one (a draft held by dictation).
func (a *App) tspSubmit(c *ui.Context, key *ui.Context, k *colors, n *rex.TSPNode, stop, idle bool) ui.Element {
	bg, ink := k.text, k.bgBottom
	if tone, _ := n.Props["tone"].(string); tone == "muted" {
		bg = bg.Alpha(0.3)
	}
	if idle && !stop {
		bg, ink = k.text.Alpha(0.14), k.textMuted
	}
	b := ui.Box(key).Size(34, 34).Radius(17).Center().Background(bg).Shrink(0).Cursor(ui.CursorPointer).Role(ui.RoleButton)
	if b.Hovered() {
		b.Background(bg.Alpha(0.8))
	}
	b.Children(func() {
		if stop {
			ui.Box(c).Size(11, 11).Radius(2.5).Background(ink)
		} else {
			ui.Icon(c, icon("corner-down-left")).Size(18, 18).TextColor(ink)
		}
	})
	return b
}

// tspSent brings the terminal to its end when el, omp's send or stop
// control, is clicked with something in the composer, which sends or
// queues it: the message shows at the transcript's end, above the
// composer, as what is typed in a terminal shows at its end. Scrolled
// back, the transcript keeps what is read in place, and the message went
// under the composer. A stop with the composer empty leaves the view.
func (a *App) tspSent(p *Pane, el ui.Element) {
	if el.Clicked() && !p.composerEmpty {
		p.tspNavigate()
		p.term.ScrollToBottom()
	}
}

// tspStarburst are the frames of omp's working glyph (spinner style
// starburst); text stars only, as ✳ and ✴ draw as emoji.
var tspStarburst = []string{"✢", "✣", "✶", "✻", "✽", "✻", "✶", "✣"}

// tspFocusLine draws the children of the composer's Viewing line
// (omp.composer.focus) as Tern's: the eye in the attention color,
// "Viewing" quiet, the subagents above the one viewed as crumbs a ›
// apart, the one viewed as a pill in the attention color, and the way
// back to the main session (omp.composer.exit) at the right end.
func (a *App) tspFocusLine(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) {
	mono := a.tspLook().mono
	for _, ch := range n.Children {
		role, _ := ch.Props["role"].(string)
		text, _ := ch.Props["text"].(string)
		key := c.Key("focus-" + ch.ID)
		switch {
		case ch.Kind == "icon":
			name, _ := ch.Props["name"].(string)
			if svg := tspIconSVG(name); svg != nil {
				ui.Icon(key, svg).Size(14, 14).TextColor(k.attention).Shrink(0)
			}
		case role == "omp.composer.agent":
			pill := ui.Box(key).Height(20).Padding(0, 8).Radius(10).Background(k.attention.Alpha(0.1)).
				Border(1, k.attention.Alpha(0.22)).AlignItems(ui.Center).Justify(ui.Center).MinWidth(0)
			pill.Children(func() {
				ui.Text(c, text).Font(mono).FontSize(a.tspText(11.5)).FontWeight(600).TextColor(k.attention).SingleLine()
			})
		case role == "omp.composer.crumb":
			a.tspNode(c, k, t, p, sf, ch).Font(mono).FontSize(a.tspText(11.5)).TextColor(k.text.Alpha(0.75))
			ui.Text(c.Key("focus-sep-"+ch.ID), "›").FontSize(a.tspText(12)).TextColor(k.textFaint).Shrink(0)
		case role == "omp.composer.exit":
			ui.Box(c.Key("focus-push")).Grow(1)
			a.tspNode(c, k, t, p, sf, ch)
		case ch.Kind == "text":
			ui.Text(key, text).FontSize(a.tspText(12)).FontWeight(500).TextColor(k.textMuted).SingleLine().Shrink(0)
		default:
			a.tspNode(c, k, t, p, sf, ch)
		}
	}
}

// tspComposerBar draws the composer's bar (omp.composer.bar) with, as
// Tern has, the pane's directory after the model, effort and rate: omp
// leaves the path to the terminal.
func (a *App) tspComposerBar(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) {
	dir := shortDir(p.info.Dir)
	if plainHost != "" {
		// The folder of the ssh on this machine, not of the host's shell.
		dir = ""
	}
	for _, ch := range n.Children {
		role, _ := ch.Props["role"].(string)
		if dir != "" && role != "omp.composer.model" && role != "omp.composer.effort" && role != "omp.composer.rate" {
			ui.Row(c.Key("cwd")).Gap(5).AlignItems(ui.Center).Shrink(0).Tooltip(p.info.Dir).Children(func() {
				ui.Icon(c, icon("folder")).Size(13, 13).TextColor(k.textMuted)
				ui.Text(c, dir).Font(a.tspLook().mono).FontFeatures(a.tspLook().monoFeatures...).FontSize(a.tspCode(12)).TextColor(k.textMuted).SingleLine()
			})
			dir = ""
		}
		a.tspNode(c, k, t, p, sf, ch)
	}
}

// tspChecklist draws a checklist whole: its phases, each item with its
// status and note.
func (a *App) tspChecklist(c *ui.Context, key *ui.Context, k *colors, n *rex.TSPNode, phases []any) ui.Element {
	cl := ui.Column(key).Gap(3).FillWidth()
	cl.Children(func() {
		for pi, ph := range phases {
			ph, _ := ph.(map[string]any)
			if title := ph["title"]; title != nil {
				a.tspRich(c.Key(pi), k, title, 12, true)
			}
			items, _ := ph["items"].([]any)
			for i, it := range items {
				it, _ := it.(map[string]any)
				status, _ := it["status"].(string)
				row := ui.Row(c.Key(fmt.Sprintf("%d.%d", pi, i))).Gap(6).AlignItems(ui.Baseline).FillWidth()
				row.Children(func() {
					glyph, color := "☐", k.textMuted
					switch status {
					case "active":
						glyph, color = "◉", k.busy
					case "done":
						glyph, color = "☑", k.busy
					case "dropped":
						glyph = "⊘"
					case "blocked":
						glyph, color = "⊗", k.attention
					}
					ui.Text(c, glyph).FontSize(a.tspText(13)).TextColor(color)
					t := a.tspRich(c, k, it["text"], 13, false)
					if status == "done" || status == "dropped" {
						t.TextColor(k.textMuted)
					}
				})
				if note := it["note"]; note != nil {
					a.tspRich(c, k, note, 12, false).TextColor(k.textMuted).Padding(0, 0, 0, 20)
				}
			}
		}
		if note := n.Props["note"]; note != nil {
			a.tspRich(c, k, note, 12, false).TextColor(k.textMuted)
		}
	})
	return cl
}

// tspChecklistPill draws a checklist HUD (mode hud) as Tern does: a pill
// of a ring filled to the share done, the item at work (or the next) and
// the count, whose click shows the whole plan in a popover.
func (a *App) tspChecklistPill(c *ui.Context, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode, phases []any) ui.Element {
	done, total := 0, 0
	var current, next any
	for _, ph := range phases {
		ph, _ := ph.(map[string]any)
		items, _ := ph["items"].([]any)
		for _, it := range items {
			it, _ := it.(map[string]any)
			total++
			switch status, _ := it["status"].(string); status {
			case "done", "dropped":
				done++
			case "active":
				if current == nil {
					current = it["text"]
				}
			default:
				if next == nil {
					next = it["text"]
				}
			}
		}
	}
	if current == nil {
		current = next
	}
	if p.hudOpen == nil {
		p.hudOpen = map[string]*bool{}
	}
	openKey := strconvImage(sf.Image) + ":" + n.ID
	open := p.hudOpen[openKey]
	if open == nil {
		open = new(bool)
		p.hudOpen[openKey] = open
	}
	pill := ui.Row(key).Gap(7).AlignItems(ui.Center).Padding(3, 8).Radius(12).MinWidth(0).MaxWidth(360).Cursor(ui.CursorPointer)
	if pill.Hovered() || *open {
		pill.Background(k.hover)
	}
	share := float32(0)
	if total > 0 {
		share = float32(done) / float32(total)
	}
	pill.Children(func() {
		ui.Box(c).Size(14, 14).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.FillConicGradient(r, ui.ConicGradient{Stops: []ui.GradientStop{
				{Color: k.busy, At: 0}, {Color: k.busy, At: share}, {Color: k.track, At: share}, {Color: k.track, At: 1},
			}}, r.W/2)
			hole := ui.Rect{X: r.X + 2.5, Y: r.Y + 2.5, W: r.W - 5, H: r.H - 5}
			pt.Fill(hole, k.bgBottom, hole.W/2)
		})
		if current != nil {
			a.tspRich(c, k, current, 12.5, false).TextColor(k.text).SingleLine().MinWidth(0)
		}
		ui.Text(c, fmt.Sprintf("%d/%d", done, total)).FontSize(a.tspText(12)).TextColor(k.textMuted).SingleLine().Shrink(0)
	})
	if pill.Clicked() {
		*open = !*open
	}
	ui.PopoverBase(c, pill, open, func(panel ui.Element) {
		floatingPanel(c, k, panel, true).Clip()
		ui.Scroll(c).MaxHeight(420).Width(420).Padding(10, 12).Children(func() {
			a.tspChecklist(c, c.Key("plan"), k, n, phases)
		})
	})
	return pill
}

// tspBlank reports whether n is a container that draws nothing: a col or
// row whose children are all hidden or blank themselves, as the empty
// placeholders a program keeps (omp's dock has one per HUD). It takes no
// room, nor the gap beside it.
func tspBlank(n *rex.TSPNode) bool {
	if n.Kind != "col" && n.Kind != "row" || n.Props["role"] == "omp.tape" {
		return false
	}
	if _, ok := n.Props["actions"]; ok {
		return false
	}
	for _, ch := range n.Children {
		if hidden, _ := ch.Props["hidden"].(bool); !hidden && !tspBlank(ch) {
			return false
		}
	}
	return true
}

// surfaceContent draws a surface's document. Its paragraphs are
// selectable, each on its own (Markdown within itself); a press on one
// takes the focus, as selecting text does anywhere, and a press
// anywhere else on the surface, or on a control of the program's, gives
// it back to the terminal (surfacePressed), as Escape does, which the
// program gets too: the key most programs end a surface with. With
// pin, the dock region is left as a space for surfaceDock to draw. With
// the focus in an inline surface's text, Page Up and Page Down, Home and
// End scroll the terminal it is drawn among, as over the terminal.
func (a *App) surfaceContent(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, pin bool) ui.Element {
	content := ui.Column(c).FillWidth().Gap(a.tspGap(8))
	if w := a.tspLook().msgW; w > 0 {
		// The transcript no wider than the setting, centered in the
		// pane as the dock is.
		content.MaxWidth(w).AlignSelf(ui.Center)
	}
	content.Children(func() {
		if sf.Root == nil {
			return
		}
		for _, region := range sf.Root.Children {
			if region.ID == "dock" {
				if sf.Closed {
					// A program's composer and controls go with it.
					continue
				}
				if pin {
					a.tspDock = region
					if sf.Mode != "screen" {
						// A screen draws its dock under its scroll.
						// Keep the region gap. The dock's height is an
						// inset of the viewport, not of this column.
						ui.Box(c.Key("dock-space")).Height(0)
					}
					continue
				}
			}
			a.tspNode(c, k, t, p, sf, region)
		}
	})
	if p.tspTapeModal == nil && content.Shortcut(0, ui.KeyEscape) {
		a.surfacePressed(t, p)
		if !sf.Closed && !a.tspConfirmKey(p, 0, ui.KeyEscape) && !a.trayEscape(p, sf) {
			p.term.SendKey(0, ui.KeyEscape, "")
		}
	}
	if sf.Image != 0 && p.tspTapeModal == nil {
		for key, by := range tspPageKeys {
			if content.Shortcut(0, key) {
				a.scrollTerm(p, by)
			}
		}
	}
	return content
}

// tspPageKeys are the keys that scroll the terminal with the focus in an
// inline surface's text, and how.
var tspPageKeys = map[ui.Key]string{ui.KeyPageUp: "page-up", ui.KeyPageDown: "page-down", ui.KeyHome: "start", ui.KeyEnd: "end"}

// surfacePressed takes a press on a surface's edge, or on a control of
// the program's: the pane and its terminal get the focus, so that keys
// go to the program (to its composer, with a live dock: view.go).
func (a *App) surfacePressed(t *Tab, p *Pane) {
	if t.Focus != p {
		t.setFocus(p)
	}
	a.focusReq = p
	p.termHeld = false
	a.changed()
}

// tspRevealing reports whether a message's footer or tools show: while the
// pointer is over the message (hovered), and half a second after it left,
// as Tern's, the window drawn again when that time is up.
func (a *App) tspRevealing(c *ui.Context, p *Pane, sf *rex.Surface, id string, hovered bool) bool {
	key := fmt.Sprintf("%d/%s", sf.Image, id)
	if hovered {
		if p.tspRevealAt == nil {
			p.tspRevealAt = map[string]time.Time{}
		}
		p.tspRevealAt[key] = time.Now()
		return true
	}
	at, ok := p.tspRevealAt[key]
	if !ok {
		return false
	}
	if left := 500*time.Millisecond - time.Since(at); left > 0 {
		c.After(left)
		return true
	}
	delete(p.tspRevealAt, key)
	return false
}

// tspNode draws a node and its children, and returns its element: none
// for a node drawn elsewhere (an overlay) or not at all.
func (a *App) tspNode(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) (el ui.Element) {
	if n == a.tspFooter || a.tspTaken[n.ID] && !a.tspWorkDraw {
		// A thought section of a reply that its run of work draws.
		return
	}
	role, _ := n.Props["role"].(string)
	// The status row seats a quiet tray's dots, empty as omp sends it.
	dots := a.tspPinned && role == "omp.hud.activity" && a.trayDotsHere(p, sf)
	if hidden, _ := n.Props["hidden"].(bool); hidden || tspBlank(n) && !dots {
		return
	}
	if a.tspPinned && role == "omp.working.stop" {
		// Tern leaves the working row's Esc Stop out: the composer's
		// round button stops the turn.
		return
	}
	// The rewind page's marks (TspCommonProps.mark) box the node.
	if mark, _ := n.Props["mark"].(string); (mark == "pick" || mark == "drop") && a.tspMarked != n {
		return a.tspMark(c, k, t, p, sf, n, mark)
	}
	// Whether n's parent is a row; its own children learn theirs anew.
	inRow := a.tspInRow
	a.tspInRow = false
	defer func() { a.tspInRow = inRow }()
	key := c.Key("n-" + n.ID)
	text, _ := n.Props["text"].(string)
	children := func() { a.tspChildren(c, k, t, p, sf, n) }
	// A node with a click action is a control: its text is not
	// selectable, so that a click on it reaches the node.
	wasHead, clickable := a.tspHead, true
	if actions, ok := n.Props["actions"].(map[string]any); ok && actions["click"] != nil && !a.tspHead {
		a.tspHead = true
		defer func() { a.tspHead = false }()
	}
	switch n.Kind {
	case "col":
		if role == "omp.tape" {
			el = a.tspTape(c, key, k, t, p, sf, n)
			clickable = false
			break
		}
		if role == "omp.hud.jobs" {
			el = a.tspJobs(c, key, k, t, p, sf, n)
			clickable = false
			break
		}
		if a.tspPinned && strings.HasPrefix(role, "omp.editor") {
			el = a.tspComposer(c, key, k, t, p, sf, n)
			break
		}
		if role == "omp.run" {
			el = a.tspRun(c, key, k, t, p, sf, n)
			break
		}
		if role == "omp.run.status" {
			el = a.tspRunStatus(c, key, k, t, p, sf, n)
			break
		}
		if role == "omp.tray" {
			if a.trayAt.tray == n && a.trayAt.dotted && trayQuiet(p, sf, n) {
				return // its dots are in the status row
			}
			if a.trayOnComposer(p, sf, n) {
				return // the composer draws it, on top of its card
			}
			el = a.tspTray(c, key, k, t, p, sf, n, false)
			break
		}
		sheet := a.tspSheet
		if sheet != nil && sheet.panes[n.ID] {
			// A pane of an overlay's sheet: it scrolls on its own, as
			// tall as the row of panes (tspPaneSheet). The jobs sheet's
			// list is a third of it, apart from the detail by a line, as
			// Tern draws it.
			pane := ui.Scroll(key).TrackScroll(p.overlayScroll(n.ID))
			a.scrolled(p, n.ID, pane)
			// Clear of its scroll bar, which draws over its right edge.
			pt, pr, pb, pl := float32(0), float32(12), float32(0), float32(0)
			switch {
			case role == "omp.jobs.master":
				pane.WidthPercent(30).MinWidth(200).MaxWidth(300).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(k.panelBorder)
				pt, pr, pb, pl = 10, 10, 10, 8
			case role == "omp.jobs.detail":
				pane.Grow(1).MinWidth(0)
				pt, pr, pb, pl = 18, 24, 18, 24
			case !tspFlexed(n):
				pane.Grow(1)
			}
			el = pane.Children(func() {
				ui.Column(c).Gap(a.tspGap(8)).FillWidth().Padding(pt, pr, pb, pl).Children(children)
			})
			break
		}
		if role == "omp.tray.done" {
			// A peek's finished list: the height the peek leaves, scrolled
			// without a bar, its lines' light reaching the peek's edge.
			list := ui.Scroll(key).FillWidth().Grow(1).MinHeight(0).TrackScroll(&p.trayOf(sf.Image).done).Scrollbars(false)
			el = list.Children(func() {
				ui.Column(c).FillWidth().Margin(0, 0, 0, -6).Children(children)
			})
			break
		}
		col := ui.Column(key).Gap(a.tspGap(8))
		switch {
		case a.tspReview != nil && a.tspReview.path[n]:
			col.Grow(1).MinHeight(0).MinWidth(0)
			if !inRow {
				col.FillWidth()
			}
		case a.tspPinned && role == "omp.hud.status":
			// The working rows, beside the todo HUD on their line.
			col.Grow(1).MinWidth(0)
		case role == "omp.jobs.master":
			// The jobs sheet's list, beside the selected job's detail:
			// about a third of the sheet.
			col.WidthPercent(30).MinWidth(200).MaxWidth(300).Shrink(0)
		case role == "omp.jobs.detail":
			// The rest, its long lines wrapped or scrolled in it; under
			// the list where there is no room beside it.
			col.Grow(1).MinWidth(360)
		case role == "omp.job.widget.side":
			// A job widget's figure beside its chart, which takes the
			// rest of the row.
			col.Shrink(0)
		case role == "omp.jobs.widget":
			// A job's widget in the jobs sheet: a card of its own.
			col.FillWidth().Padding(10, 14).Radius(8).Border(1, k.panelBorder).Background(k.text.Alpha(0.03))
		case role == "omp.tray.tail":
			// A peeked subagent's last tools, a line each, close.
			col.FillWidth().Gap(1)
		case role == "omp.usage.stat":
			// A figure of the usage sheet's card: a quarter of it, as
			// Tern's.
			col.Grow(1).Basis(0).MinWidth(0).Gap(3).Padding(0, 18)
		case role == "omp.jobs.empty":
			// The jobs sheet without jobs: its icon, title and note
			// centered, well clear of the edges, as Tern's.
			col.FillWidth().AlignItems(ui.Center).Gap(6).Padding(52, 24, 48, 24)
		case tspFlexed(n):
			// Sized by its row (tspFlex), as a pane beside another.
		default:
			// A column in a row takes its content's width, as a row in
			// a row does: filling it would leave its siblings none.
			if !inRow {
				col.FillWidth()
			}
		}
		if sheet != nil && sheet.path[n.ID] {
			// Between a sheet and its row of panes: as tall as the sheet
			// leaves it.
			col.Grow(1).MinHeight(0)
		}
		if role == "omp.jobs.empty" {
			el = col.Children(func() {
				was := a.tspJobsEmpty
				a.tspJobsEmpty = true
				children()
				a.tspJobsEmpty = was
			})
			break
		}
		if role == "omp.assistant" || role == "omp.assistant.rewound" {
			// Its turn footer shows while the pointer is over the
			// answer (tspRevealing).
			was := a.tspShowTools
			a.tspShowTools = a.tspRevealing(c, p, sf, n.ID, col.Hovered())
			el = col.Children(children)
			a.tspShowTools = was
			break
		}
		el = col.Children(children)
	case "row":
		if role == "omp.btn" {
			// omp's button, drawn as a row of its label and key: MyGo's
			// button, the key in its tooltip, as Tern's.
			el = a.tspButton(key, k, n)
			break
		}
		if role == "omp.recap" {
			var ok bool
			if el, ok = a.tspRecap(c, key, k, n); ok {
				break
			}
		}
		row := ui.Row(key).Gap(8).AlignItems(tspRowAlign(n))
		if a.tspReview != nil && a.tspReview.path[n] {
			row.Grow(1).MinHeight(0).AlignItems(ui.Stretch)
		}
		if s := a.tspSheet; s != nil && s.row == n.ID {
			// A sheet's row of panes fills it, each pane as tall.
			row.Grow(1).MinHeight(0).AlignItems(ui.Stretch)
		}
		switch {
		case role == "omp.tray.head":
			// A tray card's head, its parts 7 DIPs apart, as Tern's.
			row.FillWidth().Gap(7)
		case role == "omp.tray.peek.head" || role == "omp.tray.ev":
			// A peek's head (its buttons at the end) and its tool lines.
			row.FillWidth().Gap(8)
		case role == "omp.tray.tools":
			// A tray card's tool count, right after its time and as wide
			// as it, without omp's gear, as Tern's cards show it.
			row.Gap(1).Shrink(0).Margin(0, 0, 0, -7)
		case role == "omp.context.summary":
			// The Context dialog's head: what is used, large, and the room
			// left before auto-compaction, as Tern's.
			row.FillWidth().Gap(16).Margin(0, 0, 6, 0)
		case role == "omp.tray.glance":
			// A job card's figure, spark and stage, the stage going to a
			// second line where they do not fit one, as Tern's.
			row.FillWidth().Gap(0).Wrap().Height(32).Clip()
		case role == "omp.tray.done.item":
			// A line of a peek's finished list: 24 DIPs, lit under the
			// pointer.
			row.FillWidth().Gap(8).Height(24).Padding(0, 6).Radius(6).Shrink(0)
			if row.Hovered() {
				row.Background(k.hover)
			}
		case role == "omp.job.widget.head" || role == "omp.job.widget.bar" || role == "omp.job.widget.meter":
			row.FillWidth().Gap(8)
		case role == "omp.composer.focus":
			// The composer's Viewing line: a strip of its own over the
			// input, under a hairline, as Tern's.
			row.FillWidth().Height(32).Gap(6).Padding(0, 0, 8, 6).Margin(-3, -6, 0, -6).
				BorderWidth(0, 0, 1, 0).BorderColor(k.text.Alpha(0.08)).AlignItems(ui.Center)
		case role == "omp.composer.exit":
			// Its way back to the main session, a pill lit under the
			// pointer.
			row.Height(20).Gap(5).Padding(0, 8, 0, 3).Radius(10).Shrink(0).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(k.text.Alpha(0.08))
			}
		case role == "omp.usage.turn":
			// A request's usage under its answer: one line, as Tern's.
			row.FillWidth().MinHeight(20)
		case role == "omp.usage.stats":
			// The usage sheet's figures: a card of equal cells side by
			// side, as Tern's.
			row.FillWidth().Gap(0).Padding(14, 0).Radius(12).Background(k.text.Alpha(0.03)).
				Border(1, k.panelBorder).AlignItems(ui.Stretch)
		case role == "omp.usage.window":
			// A quota's line, at least 28 DIPs tall, as Tern's.
			row.FillWidth().MinHeight(28)
		case role == "omp.turn.usage" || role == "omp.user.tools":
			// An answer's footer and a message's tools, as Tern's: kept
			// in their place but unseen until the pointer is over their
			// message, fading in, and out half a second after it leaves.
			target, d := float32(0), 100*time.Millisecond
			if a.tspShowTools {
				target, d = 1, 180*time.Millisecond
			}
			row.FillWidth().Opacity(row.Animate("reveal", target, d))
		case !a.tspPinned:
			// A row in a row takes its content's width, as in a flex
			// row: filling it would leave its siblings none.
			if !inRow {
				row.FillWidth()
			}
		case role == "omp.composer.model":
			// Tern's model chip: an outlined pill.
			row.Gap(6).Padding(5, 12, 5, 10).Radius(16).Border(1, k.bgBottom.Mix(k.text, 0.22)).Shrink(0).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(k.hover)
			}
		case role == "omp.composer.mode":
			// The shell-mode chip before the input.
			row.Gap(4).Padding(1, 8).Radius(10).Background(k.hover).Shrink(0)
		case role == "omp.hud.pill":
			// omp's running-work counter, as Tern's: an outlined pill
			// at the right end, as wide as its segments.
			row.Gap(2).Padding(2).Radius(16).Border(1, k.bgBottom.Mix(k.text, 0.22)).Shrink(0)
		case role == "omp.hud.seg":
			// A segment of it: a button of an icon, a count, and a
			// job's glance and spark.
			row.Gap(5).Padding(4, 8).Radius(14).Shrink(0).Cursor(ui.CursorPointer)
			if row.Hovered() {
				row.Background(k.hover)
			}
		case role == "omp.ask.head":
			row.FillWidth().MinWidth(0).Shrink(0)
		case role == "omp.overlay.hints" && a.tspInOverlay:
			row.MinWidth(0).Grow(1).Shrink(1).Wrap()
		case role == "omp.actions" && a.tspSheet != nil:
			// A sheet's actions, under a line across it.
			row.FillWidth().Padding(10, 18).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder)
		case role == "omp.jobs.split":
			// The jobs sheet: its list and the selected job side by
			// side; outside a sheet of panes, from the top, or stacked
			// in a narrow pane.
			row.FillWidth()
			if s := a.tspSheet; s != nil && s.row == n.ID {
				row.Gap(0)
			} else {
				row.AlignItems(ui.Start).Gap(14).Wrap()
			}
		case role == "omp.composer.chips":
			// The draft's chips side by side, 6 DIPs apart, as Tern's.
			row.FillWidth().Gap(6)
		case strings.HasPrefix(role, "omp.composer.") && role != "omp.composer.bar" && role != "omp.composer.line":
			// The composer's other controls take their content's width.
			row.Shrink(0)
		default:
			if !inRow {
				row.FillWidth()
			}
		}
		a.tspInRow = true
		if wrap, _ := n.Props["wrap"].(bool); wrap && role != "omp.usage.stats" {
			row.Wrap()
		}
		switch justify, _ := n.Props["justify"].(string); justify {
		case "end":
			row.Justify(ui.End)
		case "between":
			row.Justify(ui.SpaceBetween)
		case "center":
			row.Justify(ui.Center)
		}
		if a.tspPinned && role == "omp.hud.activity" {
			// The todo pill keeps the right end, with the working row
			// beside it during a turn or without it after; the tray's
			// dots, when it has them, the left.
			row.Justify(ui.End)
			if dots {
				row.Justify(ui.SpaceBetween)
				el = row.Children(func() {
					a.statusDots(c, k, p, sf)
					children()
				})
				break
			}
		}
		if role == "omp.tray.tools" {
			el = row.Children(func() {
				for _, ch := range n.Children {
					if ch.Kind != "icon" {
						a.tspNode(c, k, t, p, sf, ch)
					}
				}
			})
			break
		}
		if a.tspPinned && role == "omp.composer.bar" {
			el = row.Children(func() { a.tspComposerBar(c, k, t, p, sf, n) })
			break
		}
		switch role {
		case "omp.tool.file", "omp.tool.chip", "omp.tool.diagnostic":
			outer := a.tspRowFile
			a.tspRowFile = tspFileRow(n, a.tspToolBody)
			el = row.Children(children)
			a.tspRowFile = outer
		case "omp.tray.glance":
			el = row.Children(func() {
				for i, ch := range n.Children {
					if e := a.tspNode(c, k, t, p, sf, ch); i < len(n.Children)-1 {
						e.Margin(0, 6, 0, 0)
					}
				}
			})
		case "omp.usage.stats":
			// A line between the figures, as Tern's.
			el = row.Children(func() {
				for i, ch := range n.Children {
					if e := a.tspNode(c, k, t, p, sf, ch); i > 0 {
						e.BorderWidth(0, 0, 0, 1).BorderColor(k.panelBorder)
					}
				}
			})
		case "omp.usage.window":
			// A quota's line in Tern's columns: its name and its meter
			// share the room 1 to 1.3, the meter at least 96 DIPs; what
			// is left and when it resets keep 72 and 104, at the end.
			el = row.Children(func() {
				for _, ch := range n.Children {
					e := a.tspNode(c, k, t, p, sf, ch)
					switch r, _ := ch.Props["role"].(string); {
					case r == "omp.usage.label":
						e.Grow(1).Basis(0).MinWidth(0)
					case ch.Kind == "meter":
						e.Grow(1.3).Basis(0).MinWidth(96)
					case r == "omp.usage.pct":
						e.Width(72).Shrink(0).TextAlign(ui.End)
					case r == "omp.usage.reset":
						e.Width(104).Shrink(0).TextAlign(ui.End)
					}
				}
			})
		case "omp.tray.done.item":
			// Its name and what it reported, then the model, effort,
			// time, tools and cost at the end, as Tern orders them.
			el = row.Children(func() {
				var meta *rex.TSPNode
				for _, ch := range n.Children {
					if r, _ := ch.Props["role"].(string); r == "omp.tray.meta" {
						meta = ch
						continue
					}
					a.tspNode(c, k, t, p, sf, ch)
				}
				if meta != nil {
					a.tspNode(c, k, t, p, sf, meta).Shrink(0)
				}
			})
		case "omp.tray.peek.head", "omp.job.widget.head":
			// What ends the row (a peek's buttons, a widget's headline)
			// at its right end, unless something before it grows.
			el = row.Children(func() {
				pushed := false
				for _, ch := range n.Children {
					if g, _ := ch.Props["grow"].(float64); g > 0 {
						pushed = true
					}
				}
				for _, ch := range n.Children {
					if r, _ := ch.Props["role"].(string); !pushed && (ch.Kind == "button" || r == "omp.job.widget.headline") {
						ui.Box(c).Grow(1)
						pushed = true
					}
					a.tspNode(c, k, t, p, sf, ch)
				}
			})
		case "omp.job.widget.bar", "omp.job.widget.meter":
			el = row.Children(func() {
				a.tspJobRow = true
				children()
				a.tspJobRow = false
			})
		case "omp.usage.turn":
			el = row.Children(func() {
				a.tspUsageRow = true
				children()
				a.tspUsageRow = false
			})
		case "omp.composer.focus":
			el = row.Children(func() { a.tspFocusLine(c, k, t, p, sf, n) })
		case "omp.composer.exit":
			// Its key cap small, and its label quiet, the text's color
			// under the pointer.
			hot := row.Hovered()
			el = row.Children(func() {
				for _, ch := range n.Children {
					if ch.Kind == "kbd" {
						keys, _ := ch.Props["keys"].([]any)
						a.tspKeys(c.Key(ch.ID), k, keys)
						continue
					}
					label, _ := ch.Props["text"].(string)
					ink := k.textMuted
					if hot {
						ink = k.text
					}
					ui.Text(c.Key(ch.ID), label).FontSize(a.tspText(12)).FontWeight(500).TextColor(ink).SingleLine()
				}
			})
		default:
			el = row.Children(children)
		}
	case "card":
		if role == "omp.composer.chip" {
			el = a.tspChip(c, key, k, t, p, sf, n)
			break
		}
		if role == "omp.user" || role == "omp.user.synthetic" {
			el = a.tspPrompt(c, key, k, t, p, sf, n)
			break
		}
		status, _ := n.Props["status"].(string)
		variant, _ := n.Props["variant"].(string)
		head, body, collapsed := a.tspFold(p, sf, n)
		drawCard := func(key *ui.Context) ui.Element {
			card := ui.Column(key).Gap(a.tspGap(10)).FillWidth()
			if variant != "bare" && a.tspFlat == 0 {
				card.Radius(cardR).Background(k.card).Border(1, k.cardBorder).Padding(a.tspGap(12), a.tspGap(14))
				if tone, _ := n.Props["tone"].(string); tone != "" {
					if bg, ok := a.toneBg(k, tone); ok {
						card.Background(bg)
					}
				}
				if selected, _ := n.Props["selected"].(bool); selected {
					card.Border(1, k.busy)
				}
			}
			card.Children(func() {
				collapsible, _ := n.Props["collapsible"].(bool)
				if head == nil && tspPlain(n.Props["head"], "") == "" && status == "" && !collapsible {
					// No heading, fold or status: only the body, as
					// Tern's prompt bubble shows only its text.
					for _, ch := range body {
						a.tspNode(c, k, t, p, sf, ch)
					}
					return
				}
				h := ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth()
				if collapsible {
					h.Unselectable()
				}
				h.Children(func() {
					a.tspChevron(c, k, n, collapsed)
					if head != nil {
						a.tspHead = true
						ui.Box(c).Grow(1).Children(func() { a.tspNode(c, k, t, p, sf, head) })
						a.tspHead = false
					} else {
						a.tspRich(c, k, n.Props["head"], 14, true).Grow(1)
					}
					if status != "" {
						a.tspStatus(c, k, status)
					}
				})
				a.tspFoldHead(h, p, sf, n, collapsed)
				if !collapsed {
					for _, ch := range body {
						a.tspNode(c, k, t, p, sf, ch)
					}
				}
			})
			return card
		}
		el = drawCard(key)
	case "section":
		if role == "omp.thinking" || role == "omp.thinking.live" {
			// A thought, apart from the answer, as Tern's (tsp_thought.go).
			el = a.tspThought(c, key, k, t, p, sf, n)
			break
		}
		head, body, collapsed := a.tspFold(p, sf, n)
		sec := ui.Column(key).Gap(a.tspGap(8)).FillWidth()
		sec.Children(func() {
			h := ui.Row(c).Gap(6).AlignItems(ui.Center).FillWidth()
			if collapsible, _ := n.Props["collapsible"].(bool); collapsible {
				h.Unselectable()
			}
			h.Children(func() {
				a.tspChevron(c, k, n, collapsed)
				if head != nil {
					a.tspHead = true
					a.tspNode(c, k, t, p, sf, head)
					a.tspHead = false
				} else if hd := n.Props["head"]; hd != nil {
					if f := tspSectionFile(n, a.tspToolBody); f.path != "" {
						link := ui.Text(c.Key("file"), f.label).Font(a.tspLook().mono).FontSize(a.tspText(13)).Bold().SingleLine().Shrink(1).MinWidth(0)
						a.tspFileText(link, k, p, f.path, f.marks)
						if spans, _ := hd.([]any); len(spans) > 1 {
							a.tspRich(c, k, spans[1:], 13, true).Shrink(0)
						}
					} else {
						a.tspRich(c, k, hd, 13, true)
					}
				}
			})
			a.tspFoldHead(h, p, sf, n, collapsed)
			if !collapsed {
				for _, ch := range body {
					a.tspNode(c, k, t, p, sf, ch)
				}
			}
		})
		el = sec
	case "text":
		if a.tspPinned && role == "omp.composer.stop" {
			el = a.tspSubmit(c, key, k, n, true, false)
			a.tspSent(p, el)
			break
		}
		if a.tspPinned && role == "omp.working.sep" {
			// Tern divides the time from the label with a rule.
			el = ui.Box(key).Size(1, 14).Background(k.cardBorder).Margin(0, 2)
			break
		}
		if role == "omp.tray.dot" {
			el = a.trayDot(c, key, k, p, sf, n)
			break
		}
		truncate, _ := n.Props["truncate"].(string)
		spans, isSpans := n.Props["spans"].([]any)
		cut := truncate == "middle" || truncate == "start"
		if isSpans && (cut || a.tspRowFile.node == n && a.tspRowFile.path != "") {
			sp, hrefs := a.tspSpans(k, spans, 13, false)
			f := a.tspRowFile
			if f.node != n {
				f = tspToolFile{}
				// A tool's labelled output file (e.g. Full output: …).
				if a.tspToolBody != nil {
					for i, raw := range spans {
						m, _ := raw.(map[string]any)
						if m["s"] == "path" && hrefs[i] == "" {
							f = tspToolFile{node: n, tool: a.tspToolBody, span: i, label: sp[i].Text, path: tspToolPath(sp[i].Text)}
							break
						}
					}
				}
			}
			if cut {
				el = a.tspCutText(c, k, p, sp, hrefs, truncate, f)
			} else {
				el = ui.RichText(c).SingleLine().Label(sp[f.span].Text)
				sp[f.span].Color, sp[f.span].Underline = k.busy, el.Hovered()
				el.Children(func() { ui.RichText(c, sp...) })
				a.fileLink(el, p, f.path, f.marks)
			}
			break
		}
		// A tone colors the text, as Tern's data-tone: the spans of no
		// color of their own too.
		tone, _ := n.Props["tone"].(string)
		toneCol, toned := a.spanColor(k, tone)
		if !toned && tone == "pending" {
			// Work under way, in amber, as Tern's.
			toneCol, toned = k.attention, true
		}
		// The spans' size: the tray's and job widgets' texts are smaller,
		// as Tern's (trayTextSize), a widget's bar labels too.
		spanSize := float32(13)
		if s := trayTextSize(role); s > 0 {
			spanSize = s
		} else if a.tspJobRow {
			spanSize = 11.5
		}
		switch {
		case role == "omp.usage":
			el = a.tspUsageLine(c, k, tspPlain(n.Props["spans"], text))
		case a.tspUsageRow && isSpans:
			// A request's usage under its answer, as Tern's: small, in
			// the terminal's font, faint.
			sp, _ := a.tspSpans(k, spans, 10.5, false)
			for i := range sp {
				sp[i].Font, sp[i].Color = a.tspLook().mono, k.textFaint
			}
			el = ui.RichText(c, sp...)
		case role == "omp.jobs.state" && toned:
			// The selected job's status: MyGo's badge in its tone.
			el = ui.Badge(c, tspPlain(n.Props["spans"], text)).Background(toneCol.Alpha(0.15)).TextColor(toneCol)
		case role == "omp.context.used" || role == "omp.context.room":
			// The Context dialog's head, as Tern's: the figure used large,
			// what it is of and the room left faint.
			size := float32(13)
			if role == "omp.context.room" {
				size = 12.5
			}
			sp := []ui.Span{{Text: text, Size: a.tspText(size)}}
			if isSpans {
				sp, _ = a.tspSpans(k, spans, size, false)
			}
			for i := range sp {
				if role == "omp.context.used" && sp[i].Weight > 400 {
					sp[i].Size, sp[i].Weight, sp[i].Color = a.tspText(28), 600, k.text
				} else {
					sp[i].Color = k.textFaint
				}
			}
			el = ui.RichText(c, sp...)
		case role == "omp.usage.stat.value":
			// A usage figure, as Tern's: large, its dim parts small.
			sp := []ui.Span{{Text: text, Color: k.text}}
			if isSpans {
				sp, _ = a.tspSpans(k, spans, 22, false)
			}
			for i := range sp {
				if sp[i].Color == k.text {
					sp[i].Size, sp[i].Weight, sp[i].Font = a.tspText(22), 550, a.tspLook().font
				} else {
					sp[i].Size, sp[i].Weight, sp[i].Color = a.tspText(13), 400, k.textMuted
				}
			}
			el = ui.RichText(c, sp...).SingleLine()
		case role == "omp.picker.title":
			// A picker's preview title, as Tern's: 17 DIPs, semibold.
			el = ui.Text(c, tspPlain(n.Props["spans"], text)).FontSize(a.tspText(17)).FontWeight(550).TextColor(k.text)
		case role == "omp.jobs.empty.title":
			el = ui.Text(c, tspPlain(n.Props["spans"], text)).FontSize(a.tspText(14)).FontWeight(550).TextColor(k.text)
		case role == "omp.jobs.empty.note":
			el = ui.Text(c, tspPlain(n.Props["spans"], text)).FontSize(a.tspText(12.5)).LineHeight(1.5).
				TextColor(k.textMuted).TextAlign(ui.Center).MaxWidth(340)
		case isSpans && toned:
			sp, _ := a.tspSpans(k, spans, spanSize, false)
			for i := range sp {
				if sp[i].Color == k.text {
					sp[i].Color = toneCol
				}
			}
			el = ui.RichText(c, sp...).TextColor(toneCol)
		case isSpans:
			el = a.tspRich(c, k, spans, spanSize, false)
		case toned:
			el = ui.Text(c, text).FontSize(a.tspText(13)).TextColor(toneCol)
		default:
			el = ui.Text(c, text).FontSize(a.tspText(13)).TextColor(k.text)
		}
		if a.tspPinned && role == "omp.composer.usage" {
			// The session's cost, quiet beside the send button, as Tern's.
			el.TextColor(k.textMuted)
		}
		if !a.trayText(el, k, role) && a.tspJobRow {
			// A job widget's bar or meter row: its label small, in the
			// terminal's font, quiet, as Tern's.
			el.Font(a.tspLook().mono).FontSize(a.tspText(11.5)).TextColor(k.textMuted)
		}
		// Kept on one line: whole, or cut with an ellipsis. A text of
		// several lines (a job's last output) keeps them, each whole.
		wrap, _ := n.Props["wrap"].(string)
		switch {
		case truncate != "":
			el.SingleLine().MinWidth(0)
		case wrap == "none" && strings.Contains(text, "\n"):
			el.NoWrap()
		case wrap == "none":
			el.SingleLine().Shrink(0)
		}
		if !a.tspHead {
			el.Selectable()
		}
	case "md":
		el = a.tspMarkdown(c, key, k, p, text, n.Props["stream"] == true)
	case "doc":
		el = a.tspDocView(c, key, k, p, sf, n)
	case "badge":
		b := ui.Box(key).Radius(6).Background(k.hover).Padding(3, 10)
		ink := k.text
		if a.tspInOverlay {
			b.Radius(10).Padding(2, 8)
			if tone, ok := a.spanColor(k, workStr(n, "tone")); ok {
				ink = legible(tone, k.panel, k.text, 4.5)
				b.Background(tone.Alpha(0.12))
			}
		}
		b.Children(func() {
			ui.Text(c, text).FontSize(a.tspText(12)).TextColor(ink)
		})
		el = b
	case "kv":
		items, _ := n.Props["items"].([]any)
		inline, _ := n.Props["layout"].(string)
		kv := ui.Column(key).Gap(4).FillWidth()
		if inline == "inline" {
			kv = ui.Row(key).Gap(14).Wrap().FillWidth()
		}
		kv.Children(func() {
			for i, it := range items {
				pair, _ := it.(map[string]any)
				r := ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Baseline)
				r.Children(func() {
					if a.tspInOverlay && inline != "inline" {
						a.tspRich(c, k, pair["k"], 12.5, false).TextColor(k.textMuted).Shrink(0)
						a.tspRich(c, k, pair["v"], 12.5, false).Grow(1).MinWidth(0).TextAlign(ui.End)
					} else {
						a.tspRich(c, k, pair["k"], 13, false).TextColor(k.textMuted).MinWidth(90)
						a.tspRich(c, k, pair["v"], 13, false)
					}
				})
			}
		})
		el = kv
	case "list":
		selected, _ := n.Props["selected"].(string)
		wasSel, wasList, wasRole := a.tspSelected, a.tspList, a.tspListRole
		a.tspSelected, a.tspList, a.tspListRole = selected, n.ID, role
		el = ui.Column(key).Gap(2).FillWidth().Children(children)
		a.tspSelected, a.tspList, a.tspListRole = wasSel, wasList, wasRole
	case "item":
		item := ui.Row(key).Gap(8).AlignItems(ui.Center).FillWidth().Padding(3, 6).Radius(4)
		disabled := workFlag(n, "disabled")
		if disabled {
			item.Disabled(true).Opacity(0.5)
		}
		ask := tspAskChoice(role)
		line := tspReviewLine(a.tspListRole, n)
		if ask != ui.RoleAuto {
			item.Role(ask).Label(workText(n.Props["label"])).Checked(n.Props["tone"] == "accent").
				Unselectable().Cursor(ui.CursorPointer).Padding(6, 9).MinHeight(30).Shrink(0)
		}
		selected := a.tspSelected != "" && a.tspSelected == n.ID
		if a.tspInOverlay {
			item.Radius(8).Padding(6, 12).MinHeight(32).Unselectable()
			choiceHighlight(c, k, item, selected)
		} else if selected {
			item.Background(k.hover).BorderWidth(0, 0, 0, 2).BorderColor(k.busy)
		}
		// Into view as it is selected, not every frame after, which would
		// pin the scroll on it.
		tspReveal(item, selected)
		if line != "" {
			item.AlignItems(ui.Start)
		}
		item.Children(func() {
			if line != "" {
				ui.Text(c, line).Font(a.tspLook().mono).FontSize(a.tspText(12)).TextColor(k.textMuted).
					Width(a.tspText(44)).TextAlign(ui.End).SingleLine().Shrink(0).Unselectable()
			}
			if ask != ui.RoleAuto {
				a.tspAskMark(c, k, ask, n.Props["tone"] == "accent")
			} else if icon, _ := n.Props["icon"].(string); icon != "" {
				ic := a.tspIcon(c, k, icon)
				if tone, _ := n.Props["tone"].(string); tone != "" {
					if col, ok := a.spanColor(k, tone); ok {
						ic.TextColor(col)
					}
				}
			}
			if a.tspCompleting {
				a.tspRich(c, k, n.Props["label"], 13.5, false).SingleLine().Ellipsis("…").MaxWidthPercent(60).Shrink(0)
				if d := n.Props["detail"]; d != nil {
					a.tspRich(c, k, d, 13, false).TextColor(k.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				} else {
					ui.Box(c).Grow(1)
				}
			} else {
				ui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
					label := a.tspRich(c, k, n.Props["label"], 13, false).MinWidth(0)
					if line == "" && ask == ui.RoleAuto {
						label.SingleLine()
					}
					if d := n.Props["detail"]; d != nil {
						a.tspRich(c, k, d, 12, false).TextColor(k.textMuted).SingleLine().MinWidth(0)
					}
				})
			}
			if v := n.Props["value"]; v != nil && line == "" {
				value := a.tspRich(c, k, v, 12, false).TextColor(k.textMuted).SingleLine().Shrink(0)
				if a.tspCompleting {
					value.MaxWidthPercent(32).Ellipsis("…")
				}
			}
			if hint, _ := n.Props["hint"].([]any); len(hint) > 0 {
				a.tspKeys(c, k, hint)
			}
		})
		// In a list, a click selects the item, and a double click or a
		// click on the item already selected activates it, as Enter
		// does; as in a picker. The two clicks of a double click mostly
		// come in frames of their own, which Clicks alone does not join.
		if a.tspList != "" && !sf.Closed && !disabled {
			if clicks := item.Clicks(); clicks > 0 {
				ev := "select"
				if clicks > 1 || selected || item.DoubleClicked() {
					ev = "activate"
				}
				a.surfacePressed(t, p)
				if list := p.mirror.Node(sf.ID, sf.Image, a.tspList); list != nil {
					a.tspDispatch(p, sf, list, map[string]any{"ev": ev, "item": n.ID})
				}
			}
		}
		el = item
	case "input":
		el = a.tspField(c, key, k, t, p, sf, n, false)
	case "overlay":
		// Drawn over the surface, after it (surfaceOverlays).
		if !sf.Closed {
			a.tspOverlays = append(a.tspOverlays, n)
		}
		return
	case "code":
		el = a.tspCodeBlock(c, key, k, p, sf, n, text)
	case "diff":
		el = a.tspDiffBlock(c, key, k, p, sf, n)
	case "agent":
		// A subagent: its name and kind, state, model and what it cost,
		// its task, and what it did, folding as a card does.
		name, _ := n.Props["name"].(string)
		kind, _ := n.Props["agent"].(string)
		status, _ := n.Props["status"].(string)
		model, _ := n.Props["model"].(string)
		_, body, collapsed := a.tspFold(p, sf, n)
		ag := ui.Column(key).Gap(6).FillWidth().Radius(cardR).Background(k.card).Border(1, k.cardBorder).Padding(8, 12)
		ag.Children(func() {
			h := ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().Unselectable()
			h.Children(func() {
				a.tspChevron(c, k, n, collapsed)
				ui.Text(c, name).FontSize(a.tspText(13)).Bold().TextColor(k.text)
				if kind != "" {
					ui.Text(c, kind).FontSize(a.tspText(12)).TextColor(k.textMuted)
				}
				if badges, _ := n.Props["badges"].([]any); len(badges) > 0 {
					for i, b := range badges {
						b, _ := b.(map[string]any)
						t, _ := b["text"].(string)
						ui.Text(c.Key(i), t).FontSize(a.tspText(11)).TextColor(k.textMuted).Padding(1, 6).Radius(4).Background(k.hover)
					}
				}
				ui.Box(c).Grow(1)
				if model != "" {
					ui.Text(c, model).FontSize(a.tspText(11)).TextColor(k.textMuted)
				}
				if st, ok := n.Props["stats"].(map[string]any); ok {
					var parts []string
					if l, _ := st["contextLabel"].(string); l != "" {
						parts = append(parts, l)
					}
					if cost, _ := st["cost"].(float64); cost > 0 {
						parts = append(parts, fmt.Sprintf("$%.2f", cost))
					}
					if len(parts) > 0 {
						ui.Text(c, strings.Join(parts, " · ")).FontSize(a.tspText(11)).TextColor(k.textMuted)
					}
				}
				if status != "" {
					a.tspStatus(c, k, status)
				}
			})
			a.tspFoldHead(h, p, sf, n, collapsed)
			if task := n.Props["task"]; task != nil {
				a.tspRich(c, k, task, 12, false).TextColor(k.textMuted)
			}
			if !collapsed {
				for _, ch := range body {
					a.tspNode(c, k, t, p, sf, ch)
				}
			}
		})
		el = ag
	case "toast":
		// Not in the surface: the window shows it as one of its toasts
		// as it comes (tspToast), as Tern does.
	case "chart":
		if n.Props["kind"] == "scatter" {
			el = a.tspScatter(c, key, k, n, func(id string) {
				if !sf.Closed {
					a.surfacePressed(t, p)
					a.tspSend(p, map[string]any{"ev": "select", "sf": sf.ID, "id": n.ID, "item": id})
				}
			})
		} else {
			el = a.tspChart(c, k, key, n)
		}
	case "table":
		el = a.tspTable(c, k, key, n)
	case "progress":
		value, has := n.Props["value"].(float64)
		bar := ui.Column(key).Gap(4).FillWidth()
		bar.Children(func() {
			if l := n.Props["label"]; l != nil {
				a.tspRich(c, k, l, 12, false).TextColor(k.textMuted)
			}
			track := ui.Box(c).Height(6).Radius(3).Background(k.track).FillWidth().Clip()
			track.Children(func() {
				if has {
					ui.Box(c).WidthPercent(float32(max(0, min(1, value)) * 100)).Height(6).Background(k.busy)
				} else {
					activityDot(c, k.busy, 6)
				}
			})
		})
		el = bar
	case "spinner":
		sp := ui.Row(key).Gap(6).AlignItems(ui.Center)
		style, _ := n.Props["style"].(string)
		// Under Fold work a thought's spinner is a brain, as the run's
		// thought lines are, breathing while the thought streams, as
		// Tern's: to half and 0.88 of its size and back in 1.8s.
		brain := role == "omp.thinking.spin" && a.tspLook().foldWork
		frame := -1
		if style == "starburst" && !brain {
			// omp's working glyph, as Tern draws it: a star that
			// turns through its points; still with less motion.
			frame = 3
			if a.tspMotion() && !sf.Closed {
				frame = int(sp.Loop("starburst", time.Duration(len(tspStarburst))*120*time.Millisecond, ui.Linear)*float32(len(tspStarburst))) % len(tspStarburst)
			}
		}
		sp.Children(func() {
			switch {
			case brain:
				col := k.busy
				if th, ok := a.spanColor(k, "thinkingMedium"); ok {
					col = th
				}
				br := ui.Icon(c.Key("brain"), icon("brain")).Size(14, 14).TextColor(col).Shrink(0)
				if a.tspMotion() && !sf.Closed {
					f := float32(0.5 + 0.5*math.Cos(2*math.Pi*float64(time.Now().UnixMilli()%1800)/1800))
					br.Opacity(0.5 + 0.5*f).Scale(0.88+0.12*f, 0.88+0.12*f)
					c.After(60 * time.Millisecond)
				}
			case frame >= 0:
				col := k.busy
				if role == "omp.thinking.spin" {
					// omp's thinking color, as Tern's.
					if th, ok := a.spanColor(k, "thinkingMedium"); ok {
						col = th
					}
				}
				ui.Text(c, tspStarburst[frame]).FontSize(a.tspText(15)).TextColor(col).Width(a.tspText(15)).Shrink(0)
			default:
				activityDot(c, k.busy, 8)
			}
			if l := n.Props["label"]; l != nil {
				a.tspRich(c, k, l, 12, false).TextColor(k.textMuted)
			}
		})
		el = sp
	case "status":
		st := ui.Row(key).Gap(8).AlignItems(ui.Center).FillWidth().Padding(4, 8).Radius(6)
		if transparent, _ := n.Props["transparent"].(bool); !transparent {
			st.Background(k.hover)
		}
		el = st.Children(children)
	case "rule":
		rule := ui.Row(key).Gap(8).AlignItems(ui.Center).FillWidth()
		rule.Children(func() {
			ui.Box(c).Height(1).Background(k.cardBorder).Grow(1)
			if l := n.Props["label"]; l != nil {
				a.tspRich(c, k, l, 11, false).TextColor(k.textMuted)
				ui.Box(c).Height(1).Background(k.cardBorder).Grow(1)
			}
		})
		el = rule
	case "spacer":
		size, _ := n.Props["size"].(string)
		el = ui.Box(key).Height(map[string]float32{"none": 0, "xs": 2, "sm": 4, "md": 8, "lg": 16}[size])
	case "kbd":
		if a.tspPinned && role == "omp.composer.send" {
			el = a.tspSubmit(c, key, k, n, false, p.composerEmpty)
			a.tspSent(p, el)
			break
		}
		keys, _ := n.Props["keys"].([]any)
		el = a.tspKeys(c.Key(n.ID), k, keys)
	case "icon":
		name, _ := n.Props["name"].(string)
		if a.tspJobsEmpty {
			// The empty jobs sheet's icon, in a faint tile, as Tern's.
			el = ui.Box(c.Key(n.ID)).Size(44, 44).Radius(12).Background(k.text.Alpha(0.05)).Center().Margin(0, 0, 10, 0).
				Children(func() { a.tspIcon(c, k, name).Size(20, 20).TextColor(k.textMuted) })
			break
		}
		if provider, ok := strings.CutPrefix(name, "provider:"); ok {
			el = a.tspPickerMark(key, k, p, map[string]any{"icon": name, "text": provider}, 16)
			break
		}
		el = a.tspIcon(c.Key(n.ID), k, name)
		if tone, _ := n.Props["tone"].(string); tone != "" {
			if col, ok := a.spanColor(k, tone); ok {
				el.TextColor(col)
			}
		}
	case "editor":
		el = a.tspField(c, key, k, t, p, sf, n, true)
	case "meter":
		el = a.tspMeter(c, key, k, n)
	case "seg":
		seg := ui.Row(key).Gap(4).AlignItems(ui.Center)
		seg.Children(func() {
			if icon, _ := n.Props["icon"].(string); icon != "" {
				a.tspIcon(c, k, icon)
			}
			a.tspRich(c, k, n.Props["spans"], 12, false).TextColor(k.textMuted).SingleLine()
		})
		el = seg
	case "image":
		alt, _ := n.Props["alt"].(string)
		builtin, _ := n.Props["builtin"].(string)
		if alt == "" {
			alt = builtin
		}
		if builtin == "omp" {
			// omp's mark, which GoRex draws itself, as Tern ships it.
			w, _ := n.Props["w"].(float64)
			el = a.tspLogo(key, float32(w), alt)
			break
		}
		if run := a.tspGallery; run != nil {
			if i, ok := run.images[n]; ok {
				if !run.shots[i].body {
					return ui.Element{} // the row above an abbreviated preview owns it
				}
				el = a.workTile(c, key, k, p, sf, run.shots, i)
				clickable = false
				break
			}
		}
		blob, _ := n.Props["blob"].(string)
		if alt == "" {
			alt = workImageName(n)
		}
		pic, w, h, reason := a.tspBlob(k, p, blob)
		if pic == nil && blob != "" && (a.tspBlobs.byID[blob] == nil || a.tspBlobs.byID[blob].reason == "") {
			a.tspCull.pending++
		}
		if pic != nil {
			scale := min(1, 160/w, 96/h)
			el = ui.Image(key, pic).Size(w*scale, h*scale).Radius(4).Tooltip(alt)
			if el.Clicked() {
				a.zoomPicture(p, pic, w, h, alt, tspFileHref(workStr(n, "href")))
			}
			break
		}
		el = ui.Box(key).Radius(6).Background(k.hover).Padding(6, 12).Children(func() {
			ui.Text(c, alt+" · "+reason).FontSize(a.tspText(13)).TextColor(k.textMuted)
		})
	case "elapsed":
		// A live timer: the program says how long so far, in ms, and
		// the window keeps counting from when it heard, until stopped.
		age, _ := n.Props["age"].(float64)
		var stopped *float64
		if s, ok := n.Props["stopped"].(float64); ok {
			stopped = &s
		}
		el = ui.Text(c, elapsedText(a.liveMS(c, p, sf, n.ID, age, stopped)/1000)).FontSize(a.tspText(12)).TextColor(k.textMuted).SingleLine().Shrink(0)
		if role == "omp.tray.time" {
			el.Font(a.tspLook().mono).FontSize(a.tspText(11))
		}
	case "media":
		el = a.tspMedia(c, key, k, p, n)
	case "tabs":
		el = a.tspTabs(c, key, k, p, sf, n, inRow)
	case "effort":
		el = a.tspEffort(c, key, k, sf, n)
	case "shimmer":
		el = a.tspShimmer(c, key, k, sf, n)
		if a.tspPinned {
			// omp's working label: one line, cut to the room it has.
			el.SingleLine().MinWidth(0)
		}
	case "rows":
		el = a.tspRows(c, key, k, n)
	case "prefs":
		// In the layer region a sheet, drawn over the surface after it.
		if a.tspPrefsQueued(sf, n) {
			return
		}
		el = a.tspPrefs(c, key, k, t, p, sf, n)
	case "math":
		el = a.tspMath(c, key, k, n)
	case "el":
		// Drawn whole, its actions with its form's values (tsp_el.go).
		a.tspEl(c, key, k, t, p, sf, n)
		return
	case "tool":
		el = a.tspTool(c, key, k, t, p, sf, n)
	case "shell":
		// A Bash call's command as omp's shell engine presents it
		// (tsp_shell.go).
		el = a.tspShell(c, key, k, p, sf, n)
	case "picker":
		// A modal sheet, drawn over the surface after it.
		if !sf.Closed {
			a.tspOverlays = append(a.tspOverlays, n)
		}
		return
	case "rate":
		value, _ := n.Props["value"].(float64)
		unit, _ := n.Props["unit"].(string)
		el = ui.Text(c, fmt.Sprintf("%.1f %s", value, unit)).FontSize(a.tspText(12)).TextColor(k.textMuted).SingleLine().Shrink(0)
		if a.tspUsageRow {
			el.Font(a.tspLook().mono).FontSize(a.tspText(10.5))
		}
	case "ansi":
		el = a.tspANSI(c, key, k, p, sf, n, text)
	case "checklist":
		phases, _ := n.Props["phases"].([]any)
		if mode, _ := n.Props["mode"].(string); mode == "hud" {
			el = a.tspChecklistPill(c, key, k, p, sf, n, phases)
			break
		}
		el = a.tspChecklist(c, key, k, n, phases)
	case "tree":
		nodes, _ := n.Props["nodes"].([]any)
		tree := ui.Column(key).Gap(2).FillWidth()
		tree.Children(func() { a.tspTreeNodes(c, k, nodes, 0) })
		el = tree
	case "json":
		el = a.tspJSON(c, key, k, p, sf, n)
	case "button":
		el = a.tspSmallButton(c, key, k, n)
		clickable = !a.tspReviewControl(c, p, sf, n, el)
	case "buttons":
		el = a.tspButtons(c, key, k, t, p, sf, n)
	case "menu":
		el = a.tspMenuControl(c, key, k, p, sf, n)
	default:
		a.tspHead, clickable = wasHead, false
		if len(n.Children) != 0 {
			el = ui.Column(key).Gap(a.tspGap(8)).Children(children)
		} else {
			label := workStr(n, "alt")
			if label == "" {
				label = text
			}
			ink := k.text
			if label == "" {
				label, ink = "Unsupported: "+n.Kind, k.textMuted
			}
			el = a.selectable(ui.Text(key, label).FontSize(a.tspText(13)).TextColor(ink))
		}
	}
	a.revealed(p, sf, n, el)
	if p.tspAnchorWant[n.ID] {
		// An overlay is anchored at it (overlayAnchor).
		p.tspAnchorAt[n.ID] = tspAnchorBox{el.Bounds(), n.Kind, a.tspPinned}
	}
	if grow, _ := n.Props["grow"].(float64); grow > 0 {
		el.Grow(float32(grow))
	}
	tspFlex(p, n, el)
	// A tool's title is its verb, printed in its head (TspToolProps), not
	// a tooltip. A hover card, while it shows, takes the tooltip's place.
	carded := a.tspHoverCardFor(c, k, t, p, sf, n, el)
	if title, _ := n.Props["title"].(string); title != "" && n.Kind != "tool" && n.Kind != "button" && n.Kind != "menu" && !carded &&
		(a.tspRowFile.node != n || a.tspRowFile.path == "") {
		el.Tooltip(title)
	}
	if clickable {
		a.tspClick(t, p, sf, n, el)
	}
	a.tspHold(el)
	return el
}

func (a *App) tspMarkdown(c, key *ui.Context, k *colors, p *Pane, text string, streaming bool) ui.Element {
	box := ui.Box(key)
	if !a.tspUserBody {
		box.FillWidth()
	}
	return box.Children(func() {
		opts := a.tspMarkdownOptions(c, k, p)
		if streaming {
			opts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
			markdown.Stream(c, text, opts)
		} else {
			markdown.View(c, text, opts)
		}
	})
}

func (a *App) tspMarkdownOptions(c *ui.Context, k *colors, p *Pane) *markdown.Options {
	look := a.tspLook()
	ink, size, lh, blocks := k.text, a.tspMsg(14), look.lineHeight, 0.75*look.gap
	if th := a.tspThoughtBody; th != nil {
		ink, size, lh = th.color, th.size, 20.0/13
	}
	if a.tspUserBody {
		lh, blocks = 1.5, 8/size
	}
	return &markdown.Options{
		Theme: &markdown.Theme{
			Text: ink, Muted: k.textMuted, Link: k.busy,
			Font: look.font, FontSize: size, LineHeight: lh,
			CodeFont: look.mono, CodeSize: a.tspCode(12) / size, BlockSpacing: blocks,
		},
		Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"svg": func(c *ui.Context, b *markdown.CodeBlockView) {
			if !b.Open {
				if s := a.tspSVGFor(k, b.Code()); s != nil {
					s.draw(c)
					return
				}
			}
			markdown.DefaultCodeBlock(c, b)
		}, "mermaid": func(c *ui.Context, b *markdown.CodeBlockView) {
			a.tspMermaidBlock(c, k, p, b)
		}},
		Extensions:     tspMDExtensions,
		Math:           a.tspMDMath(k),
		InlineMath:     tspInlineMath(k),
		CodeLink:       a.tspCodeLinker(p),
		OnLink:         func(dest string) { a.tspOpenLink(c, p, dest) },
		LinkMenu:       func(m *ui.Menu, dest string) { a.tspLinkItems(m, p, dest) },
		ShareSelection: a.tspHead,
	}
}

// tspMark draws a node of the rewind page with its mark, as Tern does
// (TspCommonProps.mark): the point chosen has a bar in the accent color
// down its left, a little out from the column, the bars of neighbours
// running into one; what a rewind there would drop is faded.
func (a *App) tspMark(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode, mark string) ui.Element {
	box := ui.Column(c.Key("mark-" + n.ID)).FillWidth()
	box.Children(func() {
		a.tspMarked = n
		a.tspNode(c, k, t, p, sf, n)
		a.tspMarked = nil
		if mark == "pick" {
			col, ok := a.spanColor(k, "accent")
			if !ok {
				col = k.busy
			}
			half := a.tspGap(8) / 2
			ui.Box(c.Key("pick")).Absolute().Left(-15).Top(-half).Bottom(-half).Width(2).Background(col)
		}
	})
	if mark == "drop" {
		box.Opacity(0.4)
	}
	return box
}

// selectable makes el's text selectable, but not within a control (a
// node with a click action, tspHead), whose click it would take.
func (a *App) selectable(el ui.Element) ui.Element {
	if !a.tspHead {
		el.Selectable()
	}
	return el
}

// tspRecap draws omp's recap (omp.recap), written while the user was
// away, as Tern does: the history icon beside the text, in italics and
// the muted color, at the labels' size, a little apart from what is
// above it. Not ok for a recap without plain text, which draws as a row.
func (a *App) tspRecap(c *ui.Context, key *ui.Context, k *colors, n *rex.TSPNode) (ui.Element, bool) {
	var recap string
	for _, ch := range n.Children {
		if ch.Kind == "text" {
			recap, _ = ch.Props["text"].(string)
		}
	}
	if recap == "" {
		return ui.Element{}, false
	}
	const lineHeight = 1.4
	size := a.tspText(12)
	row := ui.Row(key).FillWidth().Gap(8).AlignItems(ui.Start).Margin(a.tspGap(6), 0, 0, 0)
	row.Children(func() {
		// On the middle of the text's first line.
		ui.Box(c.Key("icon")).Height(size * lineHeight).Center().Shrink(0).Children(func() {
			ui.Icon(c, icon("history")).Size(size*0.9, size*0.9).TextColor(k.textMuted)
		})
		a.selectable(ui.Text(c.Key("text"), recap).FontSize(size).LineHeight(lineHeight).Italic().TextColor(k.textMuted).
			Grow(1).MinWidth(0))
	})
	return row, true
}

// tspFlexed reports whether a node sizes itself in its row (grow, shrink
// or basis), which it then does rather than fill the row.
func tspFlexed(n *rex.TSPNode) bool {
	for _, k := range []string{"grow", "shrink", "basis"} {
		if _, ok := n.Props[k]; ok {
			return true
		}
	}
	return false
}

// tspRowAlign is how a row aligns its children across: as its align
// prop says; else centered, but at the top for a row of panes (a column
// sized in it, as a list beside a reader).
func tspRowAlign(n *rex.TSPNode) ui.Align {
	switch align, _ := n.Props["align"].(string); align {
	case "start":
		return ui.Start
	case "end":
		return ui.End
	case "stretch":
		return ui.Stretch
	case "center", "baseline":
		return ui.Center
	}
	for _, ch := range n.Children {
		if ch.Kind == "col" && tspFlexed(ch) {
			return ui.Start
		}
	}
	return ui.Center
}

// tspFlex applies a node's common sizing props to el: shrink, and the min
// and max bounds, in "<n>ch", "<n>lines" or a fraction of the parent (0
// for a min: as small as the row needs, under its content). A basis is
// the layout's own: one that grows starts from nothing (Grow), as omp's
// basis 0 beside a grow asks.
func tspFlex(p *Pane, n *rex.TSPNode, el ui.Element) {
	if s, ok := n.Props["shrink"].(float64); ok && s >= 0 {
		el.Shrink(float32(s))
	}
	cw, lh := mediaCell(p)
	bound := func(prop, axis string, px, pct func(float32) ui.Element) {
		m, _ := n.Props[prop].(map[string]any)
		v, ok := m[axis]
		if !ok {
			return
		}
		unit := cw
		if axis == "h" {
			unit = lh
		}
		if f, ok := v.(float64); ok && f == 0 && prop == "min" {
			px(0)
			return
		}
		switch d, frac := mediaExtent(v, unit, unit); {
		case d > 0:
			px(d)
		case frac > 0:
			pct(frac * 100)
		}
	}
	bound("min", "w", el.MinWidth, el.MinWidthPercent)
	bound("min", "h", el.MinHeight, el.MinHeightPercent)
	bound("max", "w", el.MaxWidth, el.MaxWidthPercent)
	bound("max", "h", el.MaxHeight, el.MaxHeightPercent)
}

// tspClick sends the program n's click action, where it has one and the
// surface is live, when el is clicked: the program gets it, and the keys
// after it. A copy or open action acts on n's href here first, as Tern
// does (tspLocal), and n's menu actions make el's context menu. Each
// program's surfaces have ids of its own, so the kept ones are keyed by
// their anchors.
func (a *App) tspClick(t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode, el ui.Element) {
	actions, ok := n.Props["actions"].(map[string]any)
	if sf.Closed || sf.NoListen || n.Kind == "buttons" || n.Kind == "menu" || !ok && n.Kind != "button" {
		return
	}
	if n.Kind == "button" && (tspButtonDisabled(n) || a.tspReviewBlocked(n)) {
		return
	}
	send := func(act string) {
		a.surfacePressed(t, p)
		a.tspDispatch(p, sf, n, map[string]any{"ev": "action", "act": act})
	}
	a.tspMenu(el, n, send)
	// These controls already send select/activate with an item id.
	// Their menus (for example Note on an answer) still belong to n.
	if n.Kind == "tabs" || n.Kind == "list" || n.Kind == "item" && a.tspList != "" {
		return
	}
	act, _ := actions["click"].(string)
	if act == "" && n.Kind == "button" {
		act = "click"
	}
	if act == "" || !el.Clicked() {
		return
	}
	a.tspLocal(n, act)
	send(act)
}

// tspMeter draws a meter of the protocol's, as Tern's: a rounded track, 6
// DIPs tall, 10 for size lg, filled to its value (tspMeterFill), or in its
// parts one after the other, each in its token's color and hatched if it
// says so (omp's Context dialog: its categories, the free space and the
// auto-compact buffer). Its marks are ticks across it, 2 DIPs wide, in
// their tones' colors, ringed in the panel's. A bar, or a meter told to
// grow, takes the width it has; another meter's track is 120 DIPs wide.
// Its label follows it.
func (a *App) tspMeter(c *ui.Context, key *ui.Context, k *colors, n *rex.TSPNode) ui.Element {
	value, has := n.Props["value"].(float64)
	value = max(0, min(1, value))
	marks, _ := n.Props["marks"].([]any)
	parts, _ := n.Props["parts"].([]any)
	label, _ := n.Props["label"].(string)
	style, _ := n.Props["style"].(string)
	size, _ := n.Props["size"].(string)
	h := float32(6)
	if size == "lg" {
		h = 10
	}
	fill := tspMeterFill(k, n)
	// The rail, and the free space a part of the track's token shows, as
	// Tern's layer color: the text's, faint.
	rail := k.text.Alpha(0.1)
	hatchInk := ui.RGBA(255, 255, 255, 0.45)
	// A bar, and a meter the program tells to grow (a job widget's bars),
	// stretches its track across the width it has.
	grow, _ := n.Props["grow"].(float64)
	stretch := style == "bar" || grow > 0
	meter := ui.Row(key).Gap(8).AlignItems(ui.Center)
	if style == "bar" {
		meter.FillWidth()
	}
	if stretch {
		meter.MinWidth(0)
	}
	meter.Children(func() {
		track := ui.Box(c.Key("track")).Height(h)
		if stretch {
			track.Grow(1).MinWidth(40)
		} else {
			track.Width(120).Shrink(0)
		}
		track.Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(r, rail, h/2)
			pt.Clip(r, h/2, func() {
				if len(parts) == 0 {
					if has {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(value), H: r.H}, fill, 0)
					}
					return
				}
				x := r.X
				for _, part := range parts {
					part, _ := part.(map[string]any)
					v, _ := part["value"].(float64)
					pr := ui.Rect{X: x, Y: r.Y, W: r.W * float32(max(0, min(1, v))), H: r.H}
					x += pr.W
					color := fill
					if tok, _ := part["token"].(string); tok == "track" {
						color = rail
					} else if tok != "" {
						if col, ok := a.spanColor(k, tok); ok {
							color = col
						} else {
							color = k.textMuted
						}
					}
					pt.Fill(pr, color, 0)
					if hatch, _ := part["hatch"].(bool); hatch {
						// Light stripes rising to the right, as Tern's, each
						// cut at the part's ends.
						x0, x1 := pr.X, pr.X+pr.W
						seg := make([][2]float32, 2)
						for sx := x0 - pr.H; sx < x1; sx += 5.5 {
							t0, t1 := max(0, (x0-sx)/pr.H), min(1, (x1-sx)/pr.H)
							if t0 < t1 {
								seg[0] = [2]float32{sx + pr.H*t0, pr.Y + pr.H*(1-t0)}
								seg[1] = [2]float32{sx + pr.H*t1, pr.Y + pr.H*(1-t1)}
								pt.StrokePolyline(seg, 1.5, hatchInk)
							}
						}
					}
				}
			})
			for _, m := range marks {
				m, _ := m.(map[string]any)
				at, _ := m["at"].(float64)
				color := k.textMuted
				if tone, _ := m["tone"].(string); tone != "" {
					color = elTone(k, tone)
				}
				mr := ui.Rect{X: r.X + r.W*float32(max(0, min(1, at))) - 1, Y: r.Y - 3, W: 2, H: r.H + 6}
				pt.Fill(ui.Rect{X: mr.X - 1, Y: mr.Y - 1, W: mr.W + 2, H: mr.H + 2}, k.panel, 2)
				pt.Fill(mr, color, 1)
			}
		})
		if label != "" {
			ui.Text(c, label).FontSize(a.tspText(11)).TextColor(k.textMuted)
		}
	})
	return meter
}

// tspMeterFill is the color of a meter's fill: by its thresholds of what
// is left, warn and bad, the attention color.
func tspMeterFill(k *colors, n *rex.TSPNode) ui.Color {
	value, has := n.Props["value"].(float64)
	if th, ok := n.Props["thresholds"].(map[string]any); ok && has {
		if bad, ok := th["bad"].(float64); ok && 1-value < bad {
			return k.attention
		} else if warn, ok := th["warn"].(float64); ok && 1-value < warn {
			return k.attention.Alpha(0.7)
		}
	}
	return k.busy
}

func (a *App) tspChildren(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) {
	if n.ID == "main" && !a.tspPinned {
		// The thought the transcript ends with folds once anything
		// follows it (tsp_rail.go).
		was := a.tspCurrentThought
		a.tspCurrentThought = workCurrentThought(n)
		defer func() { a.tspCurrentThought = was }()
	}
	if n.ID == "main" && !a.tspPinned && a.tspLook().foldWork {
		// A transcript: the agent's work folds (tsp_fold.go).
		s := a.workItems(p, sf, n)
		was := a.tspTaken
		a.tspTaken = s.taken
		defer func() { a.tspTaken = was }()
		if a.tspCull.on && len(s.items) >= tspCullMin {
			a.tspCulledItems(c, k, t, p, sf, s.items)
			return
		}
		for _, it := range s.items {
			a.tspItem(c, k, t, p, sf, it)
		}
		return
	}
	if a.tspCull.on && !a.tspPinned && len(n.Children) >= tspCullMin {
		items := make([]tspItem, len(n.Children))
		for i, ch := range n.Children {
			items[i] = tspItem{node: ch, rev: ch.Rev}
		}
		a.tspCulledItems(c, k, t, p, sf, items)
		return
	}
	for _, ch := range n.Children {
		a.tspNode(c, k, t, p, sf, ch)
	}
}

// tspRich draws rich text of the protocol's: a string, or spans of
// text with style tokens (muted, strong, em, code, accent, success,
// warning, error, link, …). A span with a web address (href) is a link:
// a click opens it in the browser, and its context menu opens or copies
// it. A span with a file's link (file://) opens the file as a click on a
// file does, underlined while hovered.
func (a *App) tspRich(c *ui.Context, k *colors, v any, size float32, bold bool) ui.Element {
	switch v := v.(type) {
	case string:
		t := ui.Text(c, v).FontSize(a.tspText(size)).TextColor(k.text)
		if bold {
			t.Bold()
		}
		return t
	case []any:
		spans, hrefs := a.tspSpans(k, v, size, bold)
		if !slices.ContainsFunc(hrefs, a.tspOpenable) {
			return ui.RichText(c, spans...)
		}
		return ui.RichText(c).Children(func() {
			for i, sp := range spans {
				switch href := hrefs[i]; {
				case webURL(href):
					l := ui.Link(c.Key(i), "", href).Children(func() { ui.RichText(c, sp) })
					a.tspLinkMenu(l, href)
				case a.tspFileLink(href) != "":
					a.tspFileSpan(c.Key(i), sp, a.tspFileLink(href))
				default:
					ui.RichText(c.Key(i), sp)
				}
			}
		})
	}
	return ui.Text(c, "").FontSize(a.tspText(size))
}

// tspFileLink is the file a span's href links to when a click can open
// it: a file:// link in a pane's surface; "" for none.
func (a *App) tspFileLink(href string) string {
	if a.tspPane == nil {
		return ""
	}
	return tspFileHref(href)
}

// tspOpenable tells an href a click opens: a web address or a file.
func (a *App) tspOpenable(href string) bool { return webURL(href) || a.tspFileLink(href) != "" }

// tspFileSpan draws a span that links to a file as a tool card's file
// name is drawn: underlined while hovered, opening the file on a click as
// the settings say, with the file's menu.
func (a *App) tspFileSpan(c *ui.Context, sp ui.Span, file string) {
	w := ui.RichText(c)
	sp.Underline = w.Hovered()
	w.Children(func() { ui.RichText(c, sp) })
	a.fileLink(w, a.tspPane, file, nil)
}

// tspButton draws omp's button (an omp.btn row of its label and key) as
// MyGo's button, the key in its tooltip as Tern has it: the accent tone's
// as the primary button, the error tone's label in the error color, one
// without a click action disabled.
func (a *App) tspButton(key *ui.Context, k *colors, n *rex.TSPNode) ui.Element {
	var label strings.Builder
	for _, ch := range n.Children {
		if ch.Kind == "text" {
			text, _ := ch.Props["text"].(string)
			label.WriteString(tspPlain(ch.Props["spans"], text))
		}
	}
	tone, _ := n.Props["tone"].(string)
	var b ui.Element
	if tone == "accent" {
		b = ui.PrimaryButton(key, label.String())
	} else {
		b = ui.Button(key, label.String())
	}
	if tone == "error" {
		b.TextColor(k.attention)
	}
	if _, ok := n.Props["actions"]; !ok {
		b.Disabled(true)
	}
	return b.Shrink(0)
}

// tspChip draws a chip of omp's composer (omp.composer.chip), a paste or
// an image attached to the draft, as Tern's: 44 DIPs tall and at most 220
// wide, a 36 DIP tile at its left (a pasted text's first lines, tiny, or
// the image), its name over its size at its right.
func (a *App) tspChip(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	var preview, size *rex.TSPNode
	if len(n.Children) > 0 {
		preview = n.Children[0]
	}
	if len(n.Children) > 1 {
		size = n.Children[1]
	}
	mono := a.tspLook().mono
	chip := ui.Row(key).Height(44).MaxWidth(220).Padding(4, 12, 4, 4).Gap(9).Radius(10).Shrink(0).
		Background(k.text.Alpha(0.04)).Border(1, k.text.Alpha(0.08)).AlignItems(ui.Center)
	chip.Children(func() {
		tile := ui.Box(c.Key("tile")).Size(36, 36).Radius(7).Background(k.text.Alpha(0.04)).Clip().Shrink(0)
		tile.Children(func() {
			switch {
			case preview == nil:
			case preview.Kind == "text":
				text, _ := preview.Props["text"].(string)
				ui.Text(c, tspPlain(preview.Props["spans"], text)).Font(mono).FontSize(5).LineHeight(7.0/5).
					TextColor(k.textMuted).NoWrap().Margin(5, 4, 0, 4)
			case preview.Kind == "image":
				blob, _ := preview.Props["blob"].(string)
				if pic, _, _, reason := a.tspBlob(k, p, blob); pic != nil {
					ui.Image(c, pic).Size(36, 36).Fit(ui.Contain)
				} else {
					tile.Tooltip(workImageName(preview) + " · " + reason)
					a.tspIcon(c, k, "image").Size(18, 18).TextColor(k.textMuted).AlignSelf(ui.Center)
				}
			}
		})
		ui.Column(c.Key("label")).MinWidth(0).Justify(ui.Center).Children(func() {
			a.tspRich(c, k, n.Props["head"], 12, true).SingleLine()
			if size != nil {
				text, _ := size.Props["text"].(string)
				ui.Text(c, tspPlain(size.Props["spans"], text)).Font(mono).FontSize(a.tspText(11)).TextColor(k.textFaint).SingleLine()
			}
		})
	})
	return chip
}

// tspPlain is the plain text of the protocol's rich text v (spans), else
// text.
func tspPlain(v any, text string) string {
	spans, ok := v.([]any)
	if !ok {
		return text
	}
	var s strings.Builder
	for _, sp := range spans {
		switch sp := sp.(type) {
		case string:
			s.WriteString(sp)
		case map[string]any:
			t, _ := sp["t"].(string)
			s.WriteString(t)
		}
	}
	return s.String()
}

// tspSpans makes the spans of the protocol's rich text, with each one's
// href ("" for none).
func (a *App) tspSpans(k *colors, v []any, size float32, bold bool) ([]ui.Span, []string) {
	spans := make([]ui.Span, 0, len(v))
	hrefs := make([]string, 0, len(v))
	for _, s := range v {
		m, _ := s.(map[string]any)
		text, _ := m["t"].(string)
		style, _ := m["s"].(string)
		sp := ui.Span{Text: text, Size: a.tspText(size), Color: k.text}
		if bold {
			sp.Weight = 600
		}
		for _, tok := range strings.Fields(style) {
			// A token's color: semantic, or one of the program's
			// palette by name (statusLineModel).
			if col, ok := a.spanColor(k, tok); ok {
				sp.Color = col
			}
			switch tok {
			case "strong":
				sp.Weight = 600
			case "em":
				sp.Italic = true
			case "icon":
				// Glyphs of the Nerd Fonts, which GoRex bundles.
				sp.Font = symbolsFont
			case "code", "mono", "path", "key", "num":
				if tok != "mono" || !a.tspInOverlay {
					sp.Font = a.tspLook().mono
				}
			case "del":
				sp.Strikethrough = true
			case "ins":
				sp.Background = k.hover
			case "mark":
				sp.Background = k.hover
				if col, ok := a.tspPal["selectedBg"]; ok {
					sp.Background = tint(k.hover, col)
				}
			}
		}
		href, _ := m["href"].(string)
		if href != "" {
			// A file's link underlines only while hovered (tspFileSpan).
			sp.Underline, sp.Color = tspFileHref(href) == "", k.busy
		}
		spans = append(spans, sp)
		hrefs = append(hrefs, href)
	}
	return spans, hrefs
}

// tspUsageLine draws omp's usage line under a group of reads (omp.usage)
// as Tern's: in the terminal's font, faint, under a hairline, each icon in
// the icon font a little larger, with room after it.
func (a *App) tspUsageLine(c *ui.Context, k *colors, line string) ui.Element {
	size := a.tspText(12.5)
	mono := a.tspLook().mono
	var spans []ui.Span
	var run strings.Builder
	var gap float32
	flush := func() {
		if run.Len() > 0 {
			spans = append(spans, ui.Span{Text: run.String(), Font: mono, Size: size, Color: k.textFaint, PaddingStart: gap})
			run.Reset()
		}
		gap = 0
	}
	for _, r := range strings.Join(strings.Fields(line), " ") {
		if !tspIconRune(r) {
			run.WriteRune(r)
			continue
		}
		flush()
		spans = append(spans, ui.Span{Text: string(r), Font: symbolsFont, Size: size * 1.1, Color: k.textFaint, PaddingX: size * 0.1})
		gap = size * 0.35
	}
	flush()
	return ui.RichText(c, spans...).FillWidth().Padding(5, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(k.text.Alpha(0.08))
}

// tspIconRune reports whether r is an icon of the Nerd Fonts, which omp
// writes in its text: a character of a private use area.
func tspIconRune(r rune) bool {
	return r >= 0xe000 && r <= 0xf8ff || r >= 0xf0000
}

// tspSmallButton draws a button or a menu's trigger. A group supplies
// the size and the rim, not the action: tspClick takes a button's click
// and tspMenuControl takes the trigger's.
func (a *App) tspSmallButton(c *ui.Context, key *ui.Context, k *colors, n *rex.TSPNode) ui.Element {
	text, _ := n.Props["text"].(string)
	name, _ := n.Props["icon"].(string)
	keys, _ := n.Props["keys"].([]any)
	aria, _ := n.Props["aria"].(string)
	title, _ := n.Props["title"].(string)
	variant, _ := n.Props["variant"].(string)
	size, _ := n.Props["size"].(string)
	busy, _ := n.Props["busy"].(bool)
	on, toggle := n.Props["on"].(bool)
	menu := n.Kind == "menu"
	caret := false
	if menu {
		variant, _ = n.Props["trigger"].(string)
		caret, _ = n.Props["caret"].(bool)
		keys = nil
		if name == "" && text == "" {
			name = "more"
		}
	}
	if a.tspGroup.variant != "" {
		size = a.tspGroup.size
	}
	h, pad, font := float32(28), float32(10), a.tspText(13)
	if size == "sm" {
		h, pad, font = 22, 7, a.tspText(12)
	}
	if aria == "" {
		aria = text
	}
	if aria == "" {
		aria = title
	}
	if aria == "" && menu {
		aria = "Menu"
	}
	// Neither a replacement nor a newly unlocked decision may inherit a
	// press. The program can acknowledge an edit before the mouse goes up.
	if a.tspReviewBlocked(n) {
		key = key.Key("locked")
	}
	b := ui.Row(key.Key(n)).Gap(5).Center().Height(h).KeepFocus().Unselectable().Role(ui.RoleButton).Label(aria)
	if menu {
		b.Role(ui.RoleMenuButton).HasPopup(ui.PopupMenu)
	} else if toggle {
		b.Role(ui.RoleToggleButton).Checked(on)
	}
	if text == "" && len(keys) == 0 && !caret {
		b.Width(h).Shrink(0)
	} else {
		b.Padding(0, pad).MinWidth(0).Shrink(1)
	}
	if why, _ := n.Props["disabled"].(string); why != "" {
		title = why
	}
	if title != "" {
		b.Tooltip(title)
	}
	off := tspButtonDisabled(n)
	if off {
		b.Disabled(true).Busy(busy)
	} else {
		b.Cursor(ui.CursorPointer)
	}
	if a.tspGroup.variant == "" || a.tspGroup.variant == "toolbar" {
		b.Radius(6)
	}
	col := k.text
	tone, _ := n.Props["tone"].(string)
	if variant == "danger" || tone == "error" {
		col = c.Theme().Danger
	}
	switch {
	case variant == "primary" || on:
		b.Background(c.Theme().Accent)
		col = c.Theme().AccentText
		if !off && b.Hovered() {
			b.Background(c.Theme().Accent.Alpha(0.85))
		}
	case !off && b.Hovered():
		b.Background(k.hover)
	case a.tspGroup.variant == "" && variant != "quiet":
		b.Background(k.card).Border(1, k.panelBorder)
	}
	b.Children(func() {
		switch {
		case busy && a.tspMotion() && !c.Preferences().ReduceMotion:
			ui.Spinner(c).Size(font, font).TextColor(col).Label("Busy")
		case busy:
			ui.Text(c, tspStarburst[3]).FontSize(font).TextColor(col).Label("Busy")
		case name != "":
			a.tspIcon(c, k, name).TextColor(col)
		}
		if text != "" {
			ui.Text(c, text).FontSize(font).TextColor(col).SingleLine().MinWidth(0).Ellipsis("…")
		}
		if len(keys) > 0 {
			a.tspKeys(c, k, keys)
		}
		if caret {
			ui.Icon(c, icon("chevron-down")).Size(12, 12).TextColor(col).Shrink(0)
		}
	})
	return b
}

// tspKeys draws key caps, as a hint of what a key does, the keys named
// as Tern names them (tspKeyCap).
func (a *App) tspKeys(c *ui.Context, k *colors, keys []any) ui.Element {
	row := ui.Row(c).Gap(3).AlignItems(ui.Center)
	row.Children(func() {
		for i, key := range keys {
			s, _ := key.(string)
			cap := ui.Box(c.Key(i)).Radius(4).Background(k.bgLow).Border(1, k.cardBorder).Padding(1, 5)
			cap.Children(func() {
				if label := tspKeyCap(s); label == "⏎" {
					// Enter alone: the return arrow, as Tern's cap.
					size := a.tspText(11)
					ui.Icon(c, icon("corner-down-left")).Size(size, size).TextColor(k.textMuted)
				} else {
					ui.Text(c, label).FontSize(a.tspText(11)).TextColor(k.textMuted)
				}
			})
		}
	})
	return row
}

// tspKeyCap is a key's name as a cap shows it, as Tern's: Escape as esc,
// Enter as ⏎, each key of a chord (ctrl+enter) so.
func tspKeyCap(keys string) string {
	parts := strings.Split(keys, "+")
	for i, part := range parts {
		switch strings.ToLower(part) {
		case "escape", "esc":
			parts[i] = "esc"
		case "enter", "return":
			parts[i] = "⏎"
		}
	}
	return strings.Join(parts, "+")
}

// tspIcons are GoRex's icons by the protocol's names.
var tspIcons = map[string]string{
	"check": "check", "x": "x", "copy": "copy", "folder": "folder", "folder-open": "folder-open",
	"file": "file", "file-code": "file-code", "branch": "git-branch", "diff": "diff", "trash": "trash-2",
	"search": "search", "terminal": "terminal", "model": "sparkles", "bot": "bot", "settings": "settings-2", "gear": "settings-2",
	"users": "users", "user": "users", "job": "play", "run": "play", "play": "play",
	"rewind": "rotate-ccw", "undo": "rotate-ccw", "refresh": "refresh-cw", "more": "ellipsis", "plus": "plus",
	"minus": "minus", "arrow-left": "arrow-left", "chev": "chevron-down", "chev-down": "chevron-down",
	"circle": "circle-dot", "eye": "eye", "pencil": "pencil", "pen": "pencil", "globe": "globe", "database": "database",
	"cpu": "cpu", "server": "server", "keyboard": "keyboard", "command": "command", "activity": "activity",
	"open": "external-link", "link": "link", "history": "history", "doc": "file", "sliders": "settings-2",
	"layers": "layers", "brain": "brain", "laptop": "laptop", "monitor": "monitor", "tree": "folder-tree",
	"list": "list-checks", "list-checks": "list-checks", "box": "puzzle", "puzzle": "puzzle", "plug": "plug",
	"sparkle": "sparkles", "wrench": "wrench", "palette": "palette", "grid": "layout-grid", "columns": "columns-2",
	"selection": "square-dot", "wand": "wand", "pin": "pin",
	// Tern's tool icons (tspToolIcon).
	"code": "code", "file-plus": "file-plus", "file-text": "file-text", "file-pen": "file-pen", "send": "send",
	"message-square": "message-square", "clipboard": "clipboard", "shield": "shield", "timer": "timer",
	"braces": "braces", "image": "image", "zap": "zap", "circle-x": "circle-x", "minimize-2": "minimize-2",
	// omp's settings pages.
	"appearance": "palette", "interaction": "mouse-pointer-click", "context": "layers", "memory": "brain",
	"files": "file", "shell": "terminal", "tools": "wrench", "tasks": "list-checks", "providers": "plug",
	"plugins": "puzzle",
}

// tspIconAliases are the names Tern takes for its icons, when no icon has
// the name (omp's symbol names and common words), as its book lists them.
var tspIconAliases = map[string]string{
	"success": "check", "done": "check", "error": "x", "failed": "x", "warning": "warn", "pending": "clock",
	"running": "activity", "jobs": "activity", "aborted": "stop", "cancelled": "stop", "disabled": "minus", "model": "sparkle",
	"plan": "list", "goal": "pin", "loop": "redo", "git": "branch", "pr": "merge", "tokens": "hash",
	"speculation": "selection", "compaction": "wand", "context": "layers", "cost": "hash", "time": "clock",
	"context.speculation": "selection", "context.compaction": "wand",
	"agents": "user", "agent": "user", "job": "run", "cache": "database", "input": "download", "output": "send",
	"host": "laptop", "session": "history", "worktree": "tree", "bash": "terminal", "shell": "terminal",
	"edit": "pen", "write": "pen", "read": "doc", "web": "globe", "url": "link", "todo": "list", "task": "layers",
	"thinking": "sparkle", "settings": "sliders", "appearance": "ink", "interaction": "keyboard", "memory": "brain",
	"tools": "wand", "tasks": "list", "providers": "server", "plugins": "box", "advisor": "sparkle",
	"git-branch": "branch", "sparkles": "sparkle", "bolt": "zap", "fast": "zap", "redo": "refresh",
	"message": "message-square",
	// omp's symbols Tern takes for its own icons.
	"computer": "monitor", "restart": "undo", "extension": "box", "action": "terminal",
	"mcp": "plug", "extensionTool": "plug",
}

// tspIconName is the name of GoRex's icon for the protocol's name, as
// Tern's finds it: the name, else the icon Tern takes it for, either by
// the name's last segment for omp's theme symbols (icon.file, cmd.gear),
// else for a tool's symbol (tool.webSearch) that tool's icon.
func tspIconName(name string) string {
	find := func(n string) (string, bool) {
		if _, ok := tspIcons[n]; ok {
			return n, true
		}
		alias, ok := tspIconAliases[n]
		return alias, ok
	}
	if n, ok := find(name); ok {
		return n
	}
	if n, ok := find(name[strings.LastIndexByte(name, '.')+1:]); ok {
		return n
	}
	if tool, ok := strings.CutPrefix(name, "tool."); ok {
		return tspToolIcon(snakeCase(tool))
	}
	return name
}

// snakeCase is a camel-case name in snake case: webSearch, web_search.
func snakeCase(s string) string {
	var b strings.Builder
	for _, r := range s {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('_')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// tspIconSVG is GoRex's icon of the protocol's name (tspIconName); nil
// when GoRex has none.
func tspIconSVG(name string) *ui.SVG {
	svg, ok := tspIcons[tspIconName(name)]
	if !ok {
		return nil
	}
	return icon(svg)
}

// tspIcon draws an icon of the protocol's by name, those GoRex has
// (tspIconName), else a glyph.
func (a *App) tspIcon(c *ui.Context, k *colors, name string) ui.Element {
	name = tspIconName(name)
	if svg, ok := tspIcons[name]; ok {
		return ui.Icon(c, icon(svg)).Size(13, 13).TextColor(k.textMuted).Shrink(0)
	}
	glyph := map[string]string{
		"close": "✕", "x-circle": "⊗", "warn": "⚠", "warning": "⚠", "error": "⊗", "info": "ⓘ", "help": "?",
		"arrow-up": "↑", "arrow-down": "↓", "arrow-right": "→", "back": "←", "forward": "→",
		"chev-r": "›", "chev-up": "︿", "dot": "•", "star": "★", "clock": "◷", "timer": "⏱", "lightbulb": "💡",
		"pause": "⏸", "stop": "■", "send": "➤", "lock": "🔒", "key": "⚿", "bell": "🔔",
		"commit": "●", "merge": "⑂",
	}[name]
	if glyph == "" {
		if mark := tspMarkGlyphs[name]; mark != "" {
			return ui.Text(c, mark).Font(symbolsFont).FontSize(a.tspText(13)).TextColor(k.textMuted)
		}
		glyph = "•"
	}
	return ui.Text(c, glyph).FontSize(a.tspText(13)).TextColor(k.textMuted)
}

// tspTable draws a table: its columns' heads, then its rows' cells by
// column id, as rich text or a meter.
func (a *App) tspTable(c *ui.Context, k *colors, key *ui.Context, n *rex.TSPNode) ui.Element {
	cols, _ := n.Props["cols"].([]any)
	rows, _ := n.Props["rows"].([]any)
	table := ui.Column(key).FillWidth().Radius(6).Border(1, k.cardBorder).Clip()
	cell := func(c *ui.Context, col map[string]any, v any, head bool) {
		grow, _ := col["grow"].(float64)
		align, _ := col["align"].(string)
		box := ui.Box(c).Padding(4, 8).MinWidth(60)
		if grow > 0 {
			box.Grow(float32(grow))
		}
		if align == "right" || align == "end" {
			box.AlignItems(ui.End)
		}
		box.Children(func() {
			switch v := v.(type) {
			case map[string]any:
				// A meter cell.
				value, _ := v["value"].(float64)
				track := ui.Box(c).Height(6).Radius(3).Background(k.track).Width(80).Clip()
				track.Children(func() {
					ui.Box(c).WidthPercent(float32(max(0, min(1, value)) * 100)).Height(6).Background(k.busy)
				})
			default:
				t := a.tspRich(c, k, v, 12, head)
				if head {
					t.TextColor(k.textMuted)
				}
			}
		})
	}
	table.Children(func() {
		h := ui.Row(c).FillWidth().Background(k.bgLow)
		h.Children(func() {
			for i, col := range cols {
				col, _ := col.(map[string]any)
				cell(c.Key(i), col, col["head"], true)
			}
		})
		for ri, row := range rows {
			row, _ := row.(map[string]any)
			cells, _ := row["cells"].(map[string]any)
			r := ui.Row(c.Key(ri)).FillWidth()
			if ri%2 == 1 {
				r.Background(k.bgTint)
			}
			r.Children(func() {
				for i, col := range cols {
					col, _ := col.(map[string]any)
					id, _ := col["id"].(string)
					cell(c.Key(i), col, cells[id], false)
				}
			})
		}
	})
	return table
}

// tspStatus draws a card's status chip.
func (a *App) tspStatus(c *ui.Context, k *colors, status string) {
	color := k.textMuted
	switch status {
	case "running":
		color = k.live
	case "done":
		color = k.busy
	case "error", "failed":
		color = k.attention
	}
	chip := ui.Row(c).Gap(5).AlignItems(ui.Center).Radius(6).Background(k.hover).Padding(2, 8)
	chip.Children(func() {
		if status == "running" {
			activityDot(c, color, 8)
		}
		ui.Text(c, fmt.Sprint(status)).FontSize(a.tspText(11)).TextColor(color)
	})
}

// tspTreeNodes draws a tree's nodes, indented by depth.
func (a *App) tspTreeNodes(c *ui.Context, k *colors, nodes []any, depth int) {
	for i, nd := range nodes {
		nd, _ := nd.(map[string]any)
		row := ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Baseline).FillWidth().Padding(1, 0, 1, float32(depth*16))
		row.Children(func() {
			if icon, _ := nd["icon"].(string); icon != "" {
				a.tspIcon(c, k, icon)
			}
			a.tspRich(c, k, nd["label"], 13, false)
		})
		if children, _ := nd["children"].([]any); len(children) > 0 {
			ui.Column(c.Key(fmt.Sprintf("c%d", i))).Gap(2).FillWidth().Children(func() { a.tspTreeNodes(c, k, children, depth+1) })
		}
	}
}

// elapsedText formats seconds as a program shows how long something
// took: 36s, 1m 12s, 2h 05m.
func elapsedText(secs float64) string {
	s := int(secs)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm", s/3600, s%3600/60)
}

// elapsedStart is a live timer as the window first saw it: the age the
// program gave, and when; image and id name its node, without which it
// is forgotten (sweepTimers).
type elapsedStart struct {
	age   float64
	at    time.Time
	image uint32
	id    string
}

// tspFold reads a card's or section's head and body: the head is the
// child the head prop names (a slot), when it names one, and the body
// the other children; collapsed tells that only the head shows, as the
// program said at first and as the user flipped it since.
func (a *App) tspFold(p *Pane, sf *rex.Surface, n *rex.TSPNode) (head *rex.TSPNode, body []*rex.TSPNode, collapsed bool) {
	slot, _ := n.Props["head"].(string)
	for _, ch := range n.Children {
		if slot != "" && ch.ID == slot && head == nil {
			head = ch
		} else {
			body = append(body, ch)
		}
	}
	return head, body, p.tspCollapsed(sf, n, a.tspUnfold[n.ID])
}

// A fold the reader flipped wins over both the program and an open step.
func (p *Pane) tspCollapsed(sf *rex.Surface, n *rex.TSPNode, unfold bool) bool {
	if !workFlag(n, "collapsible") {
		return false
	}
	if p.folds != nil {
		if v, ok := p.folds[fmt.Sprintf("%d/%s", sf.Image, n.ID)]; ok {
			return v
		}
	}
	return !unfold && workFlag(n, "collapsed")
}

// tspFoldHead makes a collapsible node's head row flip its fold on a
// click, which the program is told of (a toggle event). The row shows it
// can, as MyGo's disclosures do: a pointer, a shade on hover, and a
// disclosure, open or not, to assistive technology.
func (a *App) tspFoldHead(h ui.Element, p *Pane, sf *rex.Surface, n *rex.TSPNode, collapsed bool) {
	if collapsible, _ := n.Props["collapsible"].(bool); !collapsible || sf.Closed {
		return
	}
	h.Cursor(ui.CursorPointer).Role(ui.RoleDisclosure).Expanded(!collapsed).Radius(6).
		Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
	if h.Hovered() {
		h.Background(a.k.hover)
	}
	// A click on a file link in the head opened the file, not the fold.
	if h.Clicked() && !a.tspLinkClicked {
		if p.folds == nil {
			p.folds = map[string]bool{}
		}
		p.folds[fmt.Sprintf("%d/%s", sf.Image, n.ID)] = !collapsed
		a.tspResized(p, sf, n.ID)
		a.tspDispatch(p, sf, n, map[string]any{"ev": "toggle", "collapsed": !collapsed})
	}
}

// tspChevron draws a collapsible node's fold mark, first in its head as
// MyGo's disclosures have it: a chevron pointing down while open and
// right while folded, turning between them. A node that does not fold
// has none.
func (a *App) tspChevron(c *ui.Context, k *colors, n *rex.TSPNode, collapsed bool) {
	if collapsible, _ := n.Props["collapsible"].(bool); !collapsible {
		return
	}
	open := float32(1)
	if collapsed {
		open = 0
	}
	s := a.tspText(13)
	ch := ui.Icon(c.Key("fold"), icon("chevron-down")).Size(s, s).TextColor(k.textMuted).Shrink(0)
	ch.Rotate(-90 * (1 - ch.Animate("open", open, 160*time.Millisecond)))
}

// surfaceOverlays draws the overlays a surface's document has (pickers,
// dialogs) floating over the pane: anchored at the bottom, the top or
// the center, sized sm, md, lg or full, a modal one over a dim backdrop.
// Their keys go to the program through the terminal, as any.
func (a *App) surfaceOverlays(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface) {
	overlays := a.tspOverlays
	a.tspOverlays = nil
	a.tspPinned = true
	defer func() { a.tspPinned = false }()
	a.tspScrolled = map[string]bool{}
	defer func() {
		// A closed overlay opens again at its start, unless told
		// otherwise.
		if !sf.Closed {
			for id := range p.tspOverlayScroll {
				if !a.tspScrolled[id] {
					delete(p.tspOverlayScroll, id)
					delete(p.tspOverlayH, id)
				}
			}
		}
		a.tspScrolled = nil
	}()
	for _, ov := range overlays {
		if ov.Kind == "prefs" {
			a.tspPrefsSheet(c, k, t, p, sf, ov)
			continue
		}
		if ov.Kind == "picker" {
			a.tspPicker(c, k, t, p, sf, ov, p.hostBounds)
			continue
		}
		if ov.Props["role"] == "omp.overlay.tape" {
			ui.Box(c.Key("tape-dim-" + ov.ID)).Absolute().Fill().Background(k.backdrop)
			panel := ui.Column(c.Key("tape-panel-" + ov.ID)).Absolute().Left(8).Right(8).Top(8).Bottom(8)
			floatingPanel(c, k, panel, false).Font(a.tspLook().font).Clip().Children(func() {
				for _, ch := range ov.Children {
					a.tspNode(c, k, t, p, sf, ch)
				}
			})
			continue
		}
		var backdrop ui.Element
		outside := false
		if modal, _ := ov.Props["modal"].(bool); modal {
			back := ui.Box(c.Key("tsp-back-" + ov.ID)).Absolute().Fill().Background(k.backdrop)
			backdrop, outside = back, true
			if back.Pressed() {
				a.surfacePressed(t, p)
			}
		}
		size, _ := ov.Props["size"].(string)
		// Anchored at a node, or at a field's caret: placed beside it
		// (tspOverlayAt), hidden while it is not drawn. Any other
		// anchor centers it.
		at, _ := ov.Props["anchor"].(map[string]any)
		anchored := at["node"] != nil || at["caret"] != nil
		var near tspAnchorBox
		if anchored {
			var ok bool
			if near, ok = a.overlayAnchor(p, at); !ok {
				continue
			}
		}
		width := map[string]float32{"sm": 40, "md": 60, "lg": 80, "full": 100}[size]
		if width == 0 {
			width = 60
		}
		// An overlay of panes side by side (tspPaneSheet) is a sheet of
		// its own height, which the panes' row fills, each scrolling on
		// its own, what is above and under them staying in view; any
		// other scrolls whole.
		sheet := tspPaneSheet(ov)
		review := p.tspReviewFor(sf, ov)
		if review != nil {
			sheet = nil
		}
		if anchored && size != "full" {
			sheet = nil
		}
		// A sheet with a head draws as Tern's: the head on a line of its
		// own over a hairline, what is under it scrolling (or its row of
		// panes, each scrolling); without one it scrolls whole.
		head := ov.Props["head"]
		var panel ui.Element
		switch {
		case sheet != nil || review != nil:
			panel = ui.Column(c.Key("tsp-sheet-" + ov.ID)).Absolute()
			if !anchored {
				panel.HeightPercent(84)
			}
		case head != nil:
			panel = ui.Column(c.Key("tsp-ov-" + ov.ID)).Absolute().MaxHeightPercent(85)
		default:
			panel = ui.Scroll(c.Key("tsp-ov-" + ov.ID)).Absolute().MaxHeightPercent(85).TrackScroll(p.overlayScroll(ov.ID))
			a.scrolled(p, ov.ID, panel)
		}
		floatingPanel(c, k, panel, anchored).Font(a.tspLook().font)
		completion := ov.Props["role"] == "omp.autocomplete"
		if completion {
			panel.Padding(6)
		} else if head == nil {
			panel.Padding(12, 14)
		} else {
			panel.Clip()
		}
		if anchored {
			if completion && near.dock && p.tspCard.W > 0 {
				host, card := p.hostBounds, p.tspCard
				panel.Left(card.X - host.X).Width(min(card.W, 740)).Bottom(host.Y + host.H - card.Y + 16).
					MaxHeight(min(380, max(card.Y-host.Y-24, 40)))
			} else {
				a.tspOverlayAt(panel, p, at, near, size)
			}
		} else {
			if role, _ := ov.Props["role"].(string); role == "omp.overlay.report" && size == "lg" {
				// omp's reports (the Context dialog) at most 720 DIPs wide,
				// as Tern's, centered clear of the scroll bar.
				host, strip := p.hostBounds, p.term.ScrollbarStrip()
				w := max(min(720, host.W-16-strip), 0)
				panel.Left((host.W - strip - w) / 2).Width(w)
			} else {
				panel.LeftPercent((100 - width) / 2).WidthPercent(width)
			}
			anchor, _ := ov.Props["anchor"].(string)
			switch anchor {
			case "top":
				panel.Top(8)
			case "bottom":
				panel.Bottom(8)
			default:
				panel.TopPercent(8)
			}
		}
		panel.Children(func() {
			wasOverlay, wasCompleting := a.tspInOverlay, a.tspCompleting
			a.tspInOverlay, a.tspCompleting = true, completion
			draw := func() {
				a.tspSheet = sheet
				for _, ch := range ov.Children {
					a.tspNode(c, k, t, p, sf, ch)
				}
				a.tspSheet = nil
			}
			switch {
			case review != nil:
				if head != nil {
					a.tspSheetHead(c, k, ov, head)
				}
				a.tspReviewBody(c, k, t, p, sf, review, draw)
			case head == nil:
				draw()
			case sheet != nil:
				a.tspSheetHead(c, k, ov, head)
				draw()
			default:
				a.tspSheetHead(c, k, ov, head)
				body := ui.Scroll(c.Key("tsp-ov-body-" + ov.ID)).TrackScroll(p.overlayScroll(ov.ID)).FillWidth().MinHeight(0).Shrink(1)
				a.scrolled(p, ov.ID, body)
				var footer *rex.TSPNode
				if !anchored && !completion {
					footer = tspTrailingActions(ov)
				}
				previous := a.tspFooter
				a.tspFooter = footer
				body.Children(func() { ui.Column(c).Gap(a.tspGap(8)).FillWidth().Padding(14, 18).Children(draw) })
				a.tspFooter = previous
				if footer != nil {
					a.tspNode(c, k, t, p, sf, footer).Shrink(0).FillWidth().Padding(10, 18).
						BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder)
				}
			}
			a.tspInOverlay, a.tspCompleting = wasOverlay, wasCompleting
		})
		var doc *tspDocState
		if review != nil {
			doc = review.state
		} else {
			for _, ch := range ov.Children {
				if ch.Kind == "doc" && ch.Props["hidden"] != true {
					doc = p.tspDocs[tspViewKey{sf.ID, sf.Image, ch.ID}]
					break
				}
			}
		}
		if outside && backdrop.Clicked() {
			actions, _ := ov.Props["actions"].(map[string]any)
			if act, _ := actions["outside"].(string); act != "" {
				if doc != nil && doc.editing() {
					a.tspDocExit(p, sf, doc)
				}
				a.tspDispatch(p, sf, ov, map[string]any{"ev": "action", "act": act})
			}
		}
		if panel.Pressed() {
			a.surfacePressed(t, p)
		}
		// Escape with the focus in it (its text) is the program's, as
		// with the focus in the terminal: it closes the sheet.
		if (doc == nil || !doc.editing() && doc.notes.draft == nil) && panel.Shortcut(0, ui.KeyEscape) && !a.tspConfirmKey(p, 0, ui.KeyEscape) {
			a.surfacePressed(t, p)
			p.term.SendKey(0, ui.KeyEscape, "")
		}
	}
}

// tspSheetIcons are the icons Tern heads omp's sheets with, which omp
// does not send, by their roles.
var tspSheetIcons = map[string]string{"omp.overlay.jobs": "activity"}

// tspSheetHead draws an overlay's head as Tern does: its icon (its own,
// or its role's) and its title on a row, over a hairline across it.
func (a *App) tspSheetHead(c *ui.Context, k *colors, ov *rex.TSPNode, head any) {
	row := ui.Row(c.Key("head")).Gap(10).AlignItems(ui.Center).FillWidth().Shrink(0).Padding(14, 18).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder)
	row.Children(func() {
		name, _ := ov.Props["icon"].(string)
		if name == "" {
			role, _ := ov.Props["role"].(string)
			name = tspSheetIcons[role]
		}
		if name != "" {
			a.tspIcon(c, k, name).TextColor(k.text)
		}
		a.tspRich(c, k, head, 15, true).MinWidth(0)
		if meta := ov.Props["meta"]; meta != nil {
			a.tspRich(c, k, meta, 12, false).TextColor(k.textMuted).SingleLine().MinWidth(0)
		}
	})
}

// tspSheetLayout is how an overlay of panes lays out (tspPaneSheet): the
// panes' row, the nodes between it and the overlay, which grow to the
// sheet's height, and the panes, which scroll each.
type tspSheetLayout struct {
	row   string
	path  map[string]bool
	panes map[string]bool
}

// tspPaneSheet finds in an overlay a row of panes, columns side by side
// one of which sizes itself in the row (grow or basis), as a list beside
// a reader: nil for none.
func tspPaneSheet(ov *rex.TSPNode) *tspSheetLayout {
	// omp's usage sheet is one padded scrolling body, as Tern's; its
	// provider rows' growing quota column is not a pane.
	if role, _ := ov.Props["role"].(string); role == "omp.overlay.usage" {
		return nil
	}
	var path []string
	var find func(n *rex.TSPNode) *tspSheetLayout
	find = func(n *rex.TSPNode) *tspSheetLayout {
		if hidden, _ := n.Props["hidden"].(bool); hidden {
			return nil
		}
		if n.Kind == "row" {
			panes := map[string]bool{}
			sized := false
			for _, ch := range n.Children {
				if ch.Kind == "col" {
					panes[ch.ID] = true
					_, grow := ch.Props["grow"]
					_, basis := ch.Props["basis"]
					sized = sized || grow || basis
				}
			}
			// omp's jobs sheet: its list beside the selected job,
			// sized here (tspNode's col), as Tern sizes them.
			if role, _ := n.Props["role"].(string); role == "omp.jobs.split" {
				sized = true
			}
			if sized {
				s := &tspSheetLayout{row: n.ID, path: map[string]bool{}, panes: panes}
				for _, id := range path {
					s.path[id] = true
				}
				return s
			}
		}
		if n.Kind != "col" && n.Kind != "row" {
			return nil
		}
		path = append(path, n.ID)
		for _, ch := range n.Children {
			if s := find(ch); s != nil {
				return s
			}
		}
		path = path[:len(path)-1]
		return nil
	}
	for _, ch := range ov.Children {
		if s := find(ch); s != nil {
			return s
		}
	}
	return nil
}

// scrolled notes that the scroller of node id (an overlay or a pane of
// one) was drawn as el, and how tall it was laid out, for a page of the
// scroll ops (scrollHint).
func (a *App) scrolled(p *Pane, id string, el ui.Element) {
	if p.tspOverlayH == nil {
		p.tspOverlayH = map[string]float32{}
	}
	p.tspOverlayH[id] = el.Bounds().H
	if a.tspScrolled != nil {
		a.tspScrolled[id] = true
	}
}

// tspAnchorBox is where a node an overlay is anchored at was drawn, and
// its kind: a caret anchor needs a field; dock tells one drawn in the
// pinned dock, as the composer's field.
type tspAnchorBox struct {
	r    ui.Rect
	kind string
	dock bool
}

// overlayAnchor returns where the node an anchored overlay names was
// drawn ({node} or {caret}), as the nodes drew this frame (tspNode
// records those the overlays named the frame before); false while it
// is not drawn, or names no field for a caret.
func (a *App) overlayAnchor(p *Pane, at map[string]any) (tspAnchorBox, bool) {
	caret, _ := at["caret"].(string)
	id := caret
	if id == "" {
		id, _ = at["node"].(string)
	}
	if id == "" {
		return tspAnchorBox{}, false
	}
	if p.tspAnchorNext == nil {
		p.tspAnchorNext = map[string]bool{}
	}
	p.tspAnchorNext[id] = true
	box, ok := p.tspAnchorAt[id]
	if !ok || box.r.W <= 0 || caret != "" && box.kind != "editor" && box.kind != "input" {
		return tspAnchorBox{}, false
	}
	return box, true
}

// tspOverlayAt places an anchored overlay beside what it is anchored at
// (near, in the window). One of a field in the dock, as omp's slash
// commands at the composer's caret, opens above the composer, as wide
// as it, as Tern's do. Any other goes under the node, or above it with
// side above (tspOverlayDown), left-aligned with it; under a field, 10
// DIPs left of it; kept 8 DIPs inside the pane, its height capped to
// the room it has. Its width is the size's: sm 320, md 480, lg 720;
// full fills the pane.
func (a *App) tspOverlayAt(panel ui.Element, p *Pane, at map[string]any, near tspAnchorBox, size string) {
	host := p.hostBounds
	// Clear of the terminal's scroll bar at the right edge.
	strip := p.term.ScrollbarStrip()
	if size == "full" {
		panel.Left(8).Right(8 + strip).Top(8).Bottom(8)
		return
	}
	if _, caret := at["caret"]; caret && near.dock && p.tspCard.W > 0 {
		card := p.tspCard
		panel.Left(card.X - host.X).Width(card.W).Bottom(host.Y + host.H - card.Y + 6).MaxHeight(max(card.Y-host.Y-14, 40))
		return
	}
	w := map[string]float32{"md": 480, "lg": 720}[size]
	if w == 0 {
		w = 320
	}
	w = max(min(w, host.W-16-strip), 0)
	r := near.r
	x := r.X - host.X
	if _, caret := at["caret"]; caret {
		x -= 10
	}
	x = max(8, min(x, host.W-w-8-strip))
	panel.Left(x).Width(w)
	below := host.Y + host.H - (r.Y + r.H) - 12
	above := r.Y - host.Y - 12
	side, _ := at["side"].(string)
	if tspOverlayDown(side == "above", below, above, panel.Bounds().H) {
		panel.Top(r.Y + r.H - host.Y + 4).MaxHeight(max(below, 40))
	} else {
		panel.Bottom(host.Y + host.H - r.Y + 4).MaxHeight(max(above, 40))
	}
}

// tspOverlayRoom is the room an anchored overlay needs on its side at
// least, below which it goes to the other side when that has more.
const tspOverlayRoom = 200

// tspOverlayDown reports whether an anchored overlay goes under what it
// is anchored at: the side asked for (under, unless above), but for the
// other when the asked side has less room than the overlay needs (its
// height last frame, and tspOverlayRoom at least, as the height a cap
// left it would never tell) and the other has more.
func tspOverlayDown(above bool, below, aboveRoom, h float32) bool {
	need := max(h, tspOverlayRoom)
	down := !above
	if down && below < need && aboveRoom > below || !down && aboveRoom < need && below > aboveRoom {
		down = !down
	}
	return down
}

// tspChart draws a chart: a bars chart as a bar for each point of its
// series, labeled, scaled to its domain; a spark as a row of thin bars
// (tspSpark); a heatmap as a grid of cells shaded by intensity, its
// month labels over their weeks; the summary under it, unless it has
// month labels, as Tern hides it then.
func (a *App) tspChart(c *ui.Context, k *colors, key *ui.Context, n *rex.TSPNode) ui.Element {
	kind, _ := n.Props["kind"].(string)
	if kind == "spark" {
		return a.tspSpark(c, k, key, n)
	}
	chart := ui.Column(key).Gap(3).FillWidth()
	chart.Children(func() {
		cols, _ := n.Props["cols"].([]any)
		if kind == "bars" {
			// As Tern draws it: one bar per point, side by side across
			// the row, at most 24 DIPs wide, 2, 4 or 8 lines tall by
			// size, scaled to the domain, in the token's color or the
			// point's tone; a point's title, else label, its tooltip.
			series, _ := n.Props["series"].([]any)
			lo, _ := n.Props["min"].(float64)
			hi, ok := n.Props["max"].(float64)
			if !ok {
				for _, pt := range series {
					pt, _ := pt.(map[string]any)
					if v, _ := pt["value"].(float64); v > hi {
						hi = v
					}
				}
			}
			fill := k.busy
			if tok, _ := n.Props["token"].(string); tok != "" {
				if col, ok := a.spanColor(k, tok); ok {
					fill = col
				}
			}
			size, _ := n.Props["size"].(string)
			lines := map[string]float32{"sm": 2, "lg": 8}[size]
			if lines == 0 {
				lines = 4
			}
			h := lines * a.tspText(13) * 1.4
			bars := ui.Row(c).Gap(2).AlignItems(ui.End).FillWidth().Height(h)
			bars.Children(func() {
				for i, pt := range series {
					pt, _ := pt.(map[string]any)
					v, _ := pt["value"].(float64)
					frac := float32(0)
					if hi > lo {
						frac = float32(max(0, min(1, (v-lo)/(hi-lo))))
					}
					col := fill
					if tone, _ := pt["tone"].(string); tone != "" {
						if tc, ok := a.spanColor(k, tone); ok {
							col = tc
						}
					}
					bar := ui.Box(c.Key(i)).Grow(1).MaxWidth(24).Height(max(1, frac*h)).Radius(2).Background(col)
					if title, _ := pt["title"].(string); title != "" {
						bar.Tooltip(title)
					} else if label, _ := pt["label"].(string); label != "" {
						bar.Tooltip(label)
					}
				}
			})
		} else {
			cells, _ := n.Props["cells"].([]any)
			labels, _ := n.Props["rows"].([]any)
			if len(cols) > 0 {
				// The months over the weeks they start: a cell and its
				// gap a week, after the rows' labels.
				gutter := float32(0)
				if len(labels) > 0 {
					gutter = 62
				}
				ui.Box(c.Key("months")).FillWidth().Height(16).Children(func() {
					for i, m := range cols {
						m, _ := m.(map[string]any)
						at, _ := m["at"].(float64)
						l, _ := m["label"].(string)
						ui.Text(c.Key(i), l).FontSize(a.tspText(11)).TextColor(k.textMuted).NoWrap().
							Absolute().Left(gutter + float32(at)*14).Top(0)
					}
				})
			}
			for i, r := range cells {
				r, _ := r.([]any)
				row := ui.Row(c.Key(i)).Gap(2).AlignItems(ui.Center)
				row.Children(func() {
					if i < len(labels) {
						l, _ := labels[i].(string)
						ui.Text(c, l).FontSize(a.tspText(11)).TextColor(k.textMuted).Width(60).NoWrap()
					}
					for j, v := range r {
						cell := ui.Box(c.Key(j)).Size(12, 12).Radius(2).Background(k.track)
						if f, ok := v.(float64); ok {
							cell.Background(k.busy.Alpha(float32(0.15 + 0.85*max(0, min(1, f)))))
						}
					}
				})
			}
		}
		if s := n.Props["summary"]; s != nil && len(cols) == 0 {
			a.tspRich(c, k, s, 12, false).TextColor(k.textMuted)
		}
	})
	return chart
}

// tspSpark draws a spark chart as Tern does: a row of thin bars, one line
// tall, scaled to its domain, in its token's color or each point's tone;
// its summary under it, except in omp's HUD, whose segment says it.
func (a *App) tspSpark(c *ui.Context, k *colors, key *ui.Context, n *rex.TSPNode) ui.Element {
	series, _ := n.Props["series"].([]any)
	lo, _ := n.Props["min"].(float64)
	hi, ok := n.Props["max"].(float64)
	if !ok {
		for _, pt := range series {
			pt, _ := pt.(map[string]any)
			if v, _ := pt["value"].(float64); v > hi {
				hi = v
			}
		}
	}
	fill := k.busy
	if tok, _ := n.Props["token"].(string); tok != "" {
		if col, ok := a.spanColor(k, tok); ok {
			fill = col
		}
	}
	h := a.tspText(13)
	chart := ui.Column(key).Gap(3).AlignItems(ui.Start).Shrink(0)
	chart.Children(func() {
		bars := ui.Row(c).Gap(1).AlignItems(ui.End).Height(h).Shrink(0)
		bars.Children(func() {
			for i, pt := range series {
				pt, _ := pt.(map[string]any)
				v, _ := pt["value"].(float64)
				frac := float32(0)
				if hi > lo {
					frac = float32(max(0, min(1, (v-lo)/(hi-lo))))
				}
				col := fill
				if tone, _ := pt["tone"].(string); tone != "" {
					if tc, ok := a.spanColor(k, tone); ok {
						col = tc
					}
				}
				bar := ui.Box(c.Key(i)).Width(3).Height(max(1, frac*h)).Radius(1).Background(col).Shrink(0)
				if title, _ := pt["title"].(string); title != "" {
					bar.Tooltip(title)
				} else if label, _ := pt["label"].(string); label != "" {
					bar.Tooltip(label)
				}
			}
		})
		if role, _ := n.Props["role"].(string); role != "omp.hud.spark" {
			if s := n.Props["summary"]; s != nil {
				a.tspRich(c, k, s, 12, false).TextColor(k.textMuted)
			}
		}
	})
	return chart
}
