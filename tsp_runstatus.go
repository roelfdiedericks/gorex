package main

import (
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspRunStatus draws an eval cell's helper calls (omp.run.status) as
// Tern's: an "N earlier" line, then a row for each call (tspStatusRow),
// with under an opened call the names it listed and the text it returned,
// set in under its verb.
func (a *App) tspRunStatus(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	col := ui.Column(key).FillWidth().MinWidth(0)
	col.Children(func() {
		first := true
		for _, ch := range n.Children {
			switch role, _ := ch.Props["role"].(string); role {
			case "omp.tool.eval.status", "omp.tool.eval.status.phase":
				a.tspStatusRow(c, k, t, p, sf, ch, first)
			case "omp.tool.eval.status.event":
				ui.Column(c.Key(ch.ID)).FillWidth().MinWidth(0).Children(func() {
					for _, part := range ch.Children {
						switch role, _ := part.Props["role"].(string); role {
						case "omp.tool.eval.status", "omp.tool.eval.status.phase":
							a.tspStatusRow(c, k, t, p, sf, part, first)
						default:
							ui.Column(c.Key(part.ID)).FillWidth().MinWidth(0).Padding(2, 0, 6, 19).Children(func() {
								a.tspNode(c, k, t, p, sf, part)
							})
						}
					}
				})
			case "omp.run.status.earlier":
				ui.Row(c.Key(ch.ID)).MinHeight(22).AlignItems(ui.Center).Children(func() {
					a.tspStatusText(c, k, ch, k.textMuted).SingleLine()
				})
			default:
				a.tspNode(c, k, t, p, sf, ch)
			}
			first = false
		}
	})
	return col
}

// tspStatusRow draws one helper call as Tern's line: the op's icon, its
// verb, what it acted on (paths and commands in the mono face), a failure
// in the error color, then its progress and facts flush right in a quiet
// column; a failed call's icon and verb in the error color. A phase() is
// a heading over the rows after it: its icon in the accent color, its
// title strong, set off from the rows before it. While its call runs, a
// row that is not a heading leaves a bead for the call's line (tspBeads).
func (a *App) tspStatusRow(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode, first bool) {
	role, _ := n.Props["role"].(string)
	phase := role == "omp.tool.eval.status.phase"
	tone, _ := n.Props["tone"].(string)
	failed := tone == "error"
	iconInk, verbInk, verbWeight := k.textFaint, k.textMuted, 500
	if phase {
		iconInk, verbInk, verbWeight = k.busy, k.text, 600
		if col, ok := a.spanColor(k, "accent"); ok {
			iconInk = col
		}
	}
	if failed {
		col, _ := a.spanColor(k, "error")
		iconInk, verbInk = col, col
	}
	row := ui.Row(c.Key(n.ID)).FillWidth().MinWidth(0).MinHeight(22).Gap(6).AlignItems(ui.Center)
	if phase && !first {
		row.MarginTop(6)
	}
	row.Children(func() {
		pushed := false
		push := func() {
			if !pushed {
				ui.Box(c.Key("push")).Grow(1).MinWidth(6)
				pushed = true
			}
		}
		for _, ch := range n.Children {
			switch role, _ := ch.Props["role"].(string); role {
			case "omp.tool.eval.status.icon":
				name, _ := ch.Props["name"].(string)
				a.tspIcon(c.Key(ch.ID), k, name).TextColor(iconInk)
			case "omp.tool.eval.status.verb":
				verb := a.tspStatusText(c.Key(ch.ID), k, ch, verbInk).FontWeight(verbWeight).SingleLine()
				if phase {
					verb.MinWidth(0)
				} else {
					verb.Shrink(0)
				}
			case "omp.tool.eval.status.target", "omp.tool.eval.status.error":
				a.tspStatusText(c.Key(ch.ID), k, ch, k.textMuted).SingleLine().MinWidth(0)
			case "omp.tool.eval.status.progress":
				push()
				ui.Box(c.Key(ch.ID)).Width(64).Shrink(0).Children(func() {
					a.tspNode(c, k, t, p, sf, ch)
				})
			case "omp.tool.eval.status.facts":
				push()
				a.tspStatusText(c.Key(ch.ID), k, ch, k.textFaint).SingleLine().Shrink(0).FontFeatures("tnum")
			default:
				a.tspNode(c, k, t, p, sf, ch)
			}
		}
	})
	if a.tspBeading && !phase {
		a.tspBeads = append(a.tspBeads, tspBead{row: row, failed: failed})
	}
}

// tspStatusText draws a text node of a helper call's row at the rows'
// size: its spans in their own colors, the rest in ink.
func (a *App) tspStatusText(c *ui.Context, k *colors, n *rex.TSPNode, ink ui.Color) ui.Element {
	spans, ok := n.Props["spans"].([]any)
	if !ok {
		text, _ := n.Props["text"].(string)
		return ui.Text(c, text).FontSize(a.tspText(12)).TextColor(ink)
	}
	sp, _ := a.tspSpans(k, spans, 12, false)
	for i := range sp {
		if sp[i].Color == k.text {
			sp[i].Color = ink
		}
		if sp[i].Font == a.tspLook().mono {
			sp[i].Size = a.tspCode(11.5)
		}
	}
	return ui.RichText(c, sp...)
}
