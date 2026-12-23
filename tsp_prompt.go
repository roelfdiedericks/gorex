package main

import (
	"gorex/internal/rex"

	"github.com/egoist/mygo/ui"
)

// tspPrompt draws a prompt (omp.user, or omp.user.synthetic for one omp
// wrote) as Tern's chat bubble: at the right, as wide as its text up to
// 540 DIP, its bottom right corner tighter, filled with Tern's second
// layer (outlined only for omp's own). Its tools (copy, edit, time) hang
// under it from its left edge, over the gap below rather than in the
// layout, shown while the pointer is over the row (tspRevealing).
func (a *App) tspPrompt(c *ui.Context, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	var tools *rex.TSPNode
	var body []*rex.TSPNode
	for _, ch := range n.Children {
		if r, _ := ch.Props["role"].(string); r == "omp.user.tools" && tools == nil {
			tools = ch
			continue
		}
		body = append(body, ch)
	}
	layer := ui.RGBA(24, 26, 44, 0.09)
	if a.dark {
		layer = ui.RGBA(255, 255, 255, 0.1)
	}
	// 12 DIP under it keep its tools, which hang below, off what follows
	// (a thought's copy button).
	// Include both spaces in the measured row, even when it is culled.
	row := ui.Column(key).FillWidth().AlignItems(ui.End).Padding(4, 0, 12, 0)
	was := a.tspShowTools
	a.tspShowTools = a.tspRevealing(c, p, sf, n.ID, row.Hovered())
	row.Children(func() {
		bubble := ui.Column(c.Key("bubble")).MaxWidth(540).Gap(8).Padding(10, 16).Radius(18, 18, 6, 18)
		if r, _ := n.Props["role"].(string); r == "omp.user.synthetic" {
			bubble.Border(1, layer)
		} else {
			bubble.Background(layer)
		}
		bubble.Children(func() {
			a.tspUserBody = true
			for _, ch := range body {
				a.tspNode(c, k, t, p, sf, ch)
			}
			a.tspUserBody = false
			if tools != nil {
				ui.Box(c.Key("tools")).Absolute().TopPercent(100).Left(0).Padding(5, 0, 0, 0).Children(func() {
					a.tspNode(c, k, t, p, sf, tools)
				})
			}
		})
	})
	a.tspShowTools = was
	return row
}
