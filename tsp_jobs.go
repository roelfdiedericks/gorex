package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspJobs draws the lines omp chose for the main thread. The tray is
// independent: neither its cards nor a local count determine these rows.
func (a *App) tspJobs(c, key *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	end := len(n.Children)
	for end > 0 && workFlag(n.Children[end-1], "hidden") {
		end--
	}
	h := max(22, a.tspText(18))
	return ui.Column(key).FillWidth().MinWidth(0).Children(func() {
		for i, row := range n.Children[:end] {
			if workFlag(row, "hidden") {
				continue
			}
			switch workStr(row, "role") {
			case "omp.hud.job", "omp.hud.job.more":
			default:
				a.tspNode(c, k, t, p, sf, row)
				continue
			}
			line := ui.Row(c.Key(row.ID)).FillWidth().Height(h).Shrink(0).AlignItems(ui.Center).
				Gap(a.tspGap(8)).Padding(0, 8, 0, 19).Clip().Unselectable()
			if aria := workStr(row, "aria"); aria != "" {
				line.Label(aria)
			}
			actions, _ := row.Props["actions"].(map[string]any)
			click, _ := actions["click"].(string)
			live := !sf.Closed && !sf.NoListen && click != ""
			if live {
				line.Role(ui.RoleButton).Cursor(ui.CursorPointer)
			}
			hot := live && line.Hovered()
			line.Children(func() {
				for _, part := range row.Children {
					if !workFlag(part, "hidden") {
						a.tspJobPart(c, k, p, sf, part, h, i == end-1, hot)
					}
				}
			})
			a.tspClick(t, p, sf, row, line)
		}
	})
}

// The line owns clicks and its menu, including over its text. The hook
// and dot are empty text nodes; an empty tail still spaces out the clock.
func (a *App) tspJobPart(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode, h float32, last, hot bool) {
	key := c.Key(n.ID)
	role := workStr(n, "role")
	ink, dim := k.textMuted, k.textFaint
	if hot {
		ink, dim = k.text, k.textMuted
	}
	switch role {
	case "omp.hud.job.hook":
		// End the trunk with an elbow on the last visible line.
		stroke := k.textFaint.Alpha(0.55)
		ui.Column(key).Size(12, h).MarginLeft(2.5).Shrink(0).Children(func() {
			bend := ui.Box(c).Size(12, h/2).BorderWidth(0, 0, 1, 1).BorderColor(stroke)
			if last {
				bend.Radius(0, 0, 0, 6)
			} else {
				ui.Box(c).Size(1, h/2).Background(stroke)
			}
		})
	case "omp.hud.job.dot":
		ui.Box(key).Size(6, 6).Shrink(0).Radius(3).Background(a.trayPulse(c, sf, k.busy))
	case "omp.hud.job.dot.queued":
		ui.Box(key).Size(6, 6).Shrink(0).Radius(3).Border(1, k.textFaint)
	case "omp.hud.job.icon":
		// Center a 12 DIP console icon on the 6 DIP dot column.
		a.tspIcon(key, k, workStr(n, "name")).Size(12, 12).Margin(0, -3).TextColor(ink).Shrink(0)
	case "omp.hud.job.time":
		age, _ := workNum(n, "age")
		var stopped *float64
		if ms, ok := workNum(n, "stopped"); ok {
			stopped = &ms
		}
		ms := max(0, a.liveMS(c, p, sf, n.ID, age, stopped))
		var label string
		if ms < 60000 {
			// Short format truncates to tenths until the first minute.
			label = fmt.Sprintf("%d.%ds", int(ms)/1000, int(ms)/100%10)
			if stopped == nil && !sf.Closed {
				c.After(time.Duration(100-int(ms)%100) * time.Millisecond)
			}
		} else {
			label = elapsedText(ms / 1000)
		}
		ui.Text(key, label).SingleLine().FontFeatures("tnum").FontSize(a.tspText(11)).TextColor(k.textFaint).Shrink(0)
	default:
		text := tspPlain(n.Props["spans"], workStr(n, "text"))
		el := ui.Text(key, text).SingleLine().Ellipsis("…").FontSize(a.tspText(12)).MinWidth(0).Shrink(1)
		switch role {
		case "omp.hud.job.name":
			el.TextColor(ink)
		case "omp.hud.job.tail":
			el.TextColor(dim).Grow(1).Shrink(4)
		default: // The overflow label has no role.
			if hot {
				el.TextColor(ink)
			} else {
				el.TextColor(dim)
			}
		}
		if title := workStr(n, "title"); title != "" {
			el.Tooltip(title)
		}
	}
}
