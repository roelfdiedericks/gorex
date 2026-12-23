package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspThought draws omp's thinking section (omp.thinking, omp.thinking.live)
// as Tern's chat does, apart from the answer: its heading in italic, quiet,
// the fold arrow after it, pointing right while folded and down while open,
// lit under the pointer; the thought itself italic in omp's thinking color,
// smaller than the answer and set in from it; and a copy button at its
// right while the pointer is over it.
func (a *App) tspThought(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	return a.drawThought(c, key, k, t, p, sf, n, railSeat{})
}

// The work fold seats a finished thought in the same section as a live
// one. Only the leading steps held under the run's head are omitted.
func (a *App) drawThought(c, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode, seat railSeat) ui.Element {
	seat.current = a.tspCurrentThought == n.ID
	head, body, collapsed := a.tspFold(p, sf, n)
	look := a.thoughtLook(k)
	size := look.size
	// Keep the supplied heading as Thinking becomes Thought. Removing
	// its row here would move the rail just as the answer starts.
	live := workLive(n)
	hidden, _ := n.Props["collapsed"].(bool)
	// A heading-less thought reads inline throughout. Otherwise the
	// entire body replaces an empty chevron as the first answer arrives.
	held := !a.tspLook().foldThinking && !(head != nil && live && hidden)
	if held {
		collapsed = false
	}
	sec := ui.Column(key).FillWidth()
	showCopy := a.tspRevealing(c, p, sf, n.ID+"#copy", sec.Hovered())
	copyText := ""
	for _, b := range body {
		if b.Kind == "md" && !workFlag(b, "hidden") {
			copyText, _ = b.Props["text"].(string)
		}
	}
	copyButton := func() {
		if copyText == "" {
			return
		}
		target, d := float32(0), 100*time.Millisecond
		if showCopy {
			target, d = 1, 180*time.Millisecond
		}
		btn := ui.Box(c.Key("copy")).Size(24, 24).Radius(7).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
			Cursor(ui.CursorPointer).Tooltip("Copy thought").Label("Copy thought")
		btn.Opacity(btn.Animate("reveal", target, d))
		col := k.textMuted
		if btn.Hovered() {
			btn.Background(k.text.Alpha(0.06))
			col = k.text
		}
		btn.Children(func() { ui.Icon(c, icon("copy")).Size(14, 14).TextColor(col) })
		if showCopy && btn.Clicked() {
			a.services.WriteClipboard(copyText)
		}
	}
	drawBody := func() {
		ui.Column(c.Key("body")).FillWidth().MinWidth(0).Margin(4, 0, 2, 0).Italic().
			Children(func() {
				was := a.tspThoughtBody
				a.tspThoughtBody = look
				for _, ch := range body {
					if workFlag(ch, "hidden") {
						continue
					}
					if ch.Kind == "md" {
						if seat.skip > 0 {
							if units := a.railLen(p, sf, ch, live); seat.skip >= units {
								seat.skip -= units
								continue
							}
						}
						a.tspRail(c, k, t, p, sf, n, ch, seat)
						seat.skip, seat.joined = 0, true
						continue
					}
					a.tspNode(c, k, t, p, sf, ch)
				}
				a.tspThoughtBody = was
			})
	}
	if held && head == nil {
		// No heading: the thought's steps, its Copy over their corner.
		sec.Children(func() {
			drawBody()
			ui.Box(c.Key("corner")).Absolute().Top(0).Right(0).Children(copyButton)
		})
		return sec
	}
	sec.Children(func() {
		h := ui.Row(c.Key("head")).Gap(4).AlignItems(ui.Center).FillWidth().MinHeight(24).Unselectable()
		ink := k.textMuted
		if h.Hovered() {
			ink = k.text
		}
		h.Children(func() {
			label := ui.Row(c.Key("label")).Gap(4).AlignItems(ui.Center).Shrink(1).MinWidth(0)
			label.Children(func() { a.tspThoughtHead(c, k, t, p, sf, head, size, ink) })
			if !sf.Closed && !held {
				open := float32(1)
				if collapsed {
					open = 0
				}
				s := a.tspText(13)
				ch := ui.Icon(c.Key("fold"), icon("chevron-down")).Size(s, s).TextColor(ink.Alpha(0.7)).Shrink(0)
				ch.Rotate(-90 * (1 - ch.Animate("open", open, 260*time.Millisecond)))
			}
			ui.Box(c.Key("room")).Grow(1)
			copyButton()
		})
		// The fold follows a click on the heading; the heading lights its
		// text, not a background, as Tern's. A thought held open has none.
		if !held {
			a.tspFoldHead(h, p, sf, n, collapsed)
		}
		h.Background(ui.Transparent)
		a.tspHold(h)
		if collapsed {
			return
		}
		drawBody()
	})
	return sec
}

// thoughtLook is how a thought's text draws: in omp's thinking color,
// smaller than the answer.
func (a *App) thoughtLook(k *colors) *tspThoughtLook {
	look := &tspThoughtLook{color: k.textMuted, size: a.tspMsg(12)}
	if col, ok := a.spanColor(k, "thinkingText"); ok {
		look.color = col
	}
	return look
}

// tspThoughtLook is how a thought's Markdown draws: its color and size.
type tspThoughtLook struct {
	color ui.Color
	size  float32
}

// tspThoughtHead draws a thinking section's heading: "Thought for 3s", or
// while it thinks the spinner, "Thinking…", the time and the rate, the
// words in italic in ink, the time and rate faint.
func (a *App) tspThoughtHead(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, head *rex.TSPNode, size float32, ink ui.Color) {
	if head == nil {
		return
	}
	nodes := []*rex.TSPNode{head}
	if head.Kind == "row" {
		nodes = head.Children
	}
	for _, n := range nodes {
		switch n.Kind {
		case "text":
			text, _ := n.Props["text"].(string)
			ui.Text(c.Key(n.ID), tspPlain(n.Props["spans"], text)).FontSize(size).Italic().TextColor(ink).SingleLine().MinWidth(0)
		case "elapsed":
			age, _ := n.Props["age"].(float64)
			var stopped *float64
			if s, ok := n.Props["stopped"].(float64); ok {
				stopped = &s
			}
			secs := a.liveMS(c, p, sf, n.ID, age, stopped) / 1000
			ui.Text(c.Key(n.ID), elapsedText(secs)).FontSize(size).FontFeatures("tnum").TextColor(k.textFaint).SingleLine().Shrink(0)
		case "rate":
			value, _ := n.Props["value"].(float64)
			unit, _ := n.Props["unit"].(string)
			ui.Text(c.Key(n.ID), fmt.Sprintf("%.1f %s", value, unit)).FontSize(size).FontFeatures("tnum").TextColor(k.textFaint).SingleLine().Shrink(0)
		default:
			a.tspNode(c, k, t, p, sf, n)
		}
	}
}
