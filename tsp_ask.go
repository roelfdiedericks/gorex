package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The question replaces the composer. Only its options (or the review
// of answers) give up space to the header and action row. Inputs here
// are ordinary fields, not the prompt.
func (a *App) tspAsk(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, nodes []*rex.TSPNode) {
	for _, n := range nodes {
		if workFlag(n, "hidden") {
			continue
		}
		switch workStr(n, "role") {
		case "omp.ask.options", "omp.ask.answers":
			ui.Scroll(c.Key("ask-body-" + n.ID)).FillWidth().MinHeight(0).Shrink(1).Children(func() {
				a.tspNode(c, k, t, p, sf, n).Shrink(0)
			})
		case "omp.actions":
			a.tspNode(c, k, t, p, sf, n).Shrink(0).Wrap()
		default:
			a.tspNode(c, k, t, p, sf, n).Shrink(0)
		}
	}
}

func tspAskChoice(role string) ui.Role {
	switch role {
	case "omp.ask.option", "omp.ask.other":
		return ui.RoleRadio
	case "omp.ask.check", "omp.ask.other.check":
		return ui.RoleCheckBox
	}
	return ui.RoleAuto
}

func (a *App) tspAskMark(c *ui.Context, k *colors, role ui.Role, checked bool) {
	mark := ui.Box(c).Size(15, 15).Shrink(0).Border(1.5, k.textMuted).Center().Radius(3)
	if role == ui.RoleRadio {
		mark.Radius(8)
	}
	if checked {
		accent := c.Theme().Accent
		mark.BorderColor(accent).Children(func() {
			if role == ui.RoleRadio {
				ui.Box(c).Size(7, 7).Radius(4).Background(accent)
			} else {
				ui.Icon(c, icon("check")).Size(13, 13).TextColor(accent)
			}
		})
	}
}

// Only lift a terminal action row, never actions from one of several
// columns or from a section that may be independently collapsed.
func tspTrailingActions(n *rex.TSPNode) *rex.TSPNode {
	for {
		var last *rex.TSPNode
		count := 0
		for _, ch := range n.Children {
			if !workFlag(ch, "hidden") {
				last = ch
				count++
			}
		}
		if last == nil {
			return nil
		}
		if last.Kind == "row" && last.Props["role"] == "omp.actions" {
			return last
		}
		if count != 1 || last.Kind != "col" {
			return nil
		}
		n = last
	}
}

func tspReviewLine(list string, n *rex.TSPNode) string {
	if list != "omp.review.text" && list != "omp.review.diff" || n.Props["role"] == "omp.review.note" {
		return ""
	}
	line := strings.TrimSpace(workText(n.Props["value"]))
	for _, r := range line {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return line
}
