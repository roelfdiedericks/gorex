package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A split review is safe to act on only after laying out this particular
// revision of its reader. The legacy Markdown sheet has no split group.
type tspReview struct {
	node, doc, group, cancel *rex.TSPNode
	state                    *tspDocState
	rev                      uint64
	path                     map[*rex.TSPNode]bool
	mounted, ready           bool
	host                     ui.Rect
}

func (p *Pane) tspReviewFor(sf *rex.Surface, ov *rex.TSPNode) *tspReview {
	if ov.Kind != "overlay" || ov.Props["role"] != "omp.overlay.planReview" || ov.Props["hidden"] == true {
		return nil
	}
	key := tspViewKey{sf.ID, sf.Image, ov.ID}
	r := p.tspReviews[key]
	if r == nil || r.node != ov || r.rev != ov.Rev {
		r = &tspReview{node: ov, rev: ov.Rev, path: make(map[*rex.TSPNode]bool)}
		r.scan(ov, p, sf)
		if p.tspReviews == nil {
			p.tspReviews = make(map[tspViewKey]*tspReview)
		}
		p.tspReviews[key] = r
	}
	if r.group == nil {
		return nil
	}
	return r
}

func (r *tspReview) scan(n *rex.TSPNode, p *Pane, sf *rex.Surface) bool {
	if n.Props["hidden"] == true || n != r.node && n.Kind == "overlay" {
		return false
	}
	if n.Kind == "buttons" && n.Props["role"] == "omp.plan.approve" {
		r.group = n
		return false
	}
	if n.Kind == "button" {
		if ac, _ := n.Props["actions"].(map[string]any); ac["click"] == "cancel" {
			r.cancel = n
		}
	}
	if n.Kind == "doc" && r.doc == nil {
		// Clearing a draft must not unmount the editor on its own echo.
		d := p.tspDocs[tspViewKey{sf.ID, sf.Image, n.ID}]
		if strings.TrimSpace(workStr(n, "text")) != "" || d != nil && d.node == n && (d.editing() || d.unsettled()) {
			r.doc = n
			return true
		}
	}
	for _, ch := range n.Children {
		if r.scan(ch, p, sf) {
			r.path[n] = true
		}
	}
	return r.path[n]
}

func (a *App) tspReviewBody(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, r *tspReview, draw func()) {
	r.ready = false
	ui.Column(c.Key("review")).Grow(1).MinHeight(0).FillWidth().Padding(12, 18).Children(func() {
		if r.doc == nil {
			ui.Text(c, "No plan to review.").TextColor(k.textMuted).Grow(1)
			if r.cancel != nil {
				ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
					a.tspNode(c, k, t, p, sf, r.cancel)
				})
			}
			return
		}
		was := a.tspReview
		a.tspReview = r
		draw()
		a.tspReview = was
	})
}

func (r *tspReview) measured(c *ui.Context, host, box ui.Rect) {
	if !r.mounted || r.host != host {
		r.mounted, r.host = true, host
		c.Invalidate()
		return
	}
	r.ready = min(box.X+box.W, host.X+host.W) > max(box.X, host.X) &&
		min(box.Y+box.H, host.Y+host.H) > max(box.Y, host.Y)
}

func (r *tspReview) locked() bool {
	return !r.ready || r.node.Rev != r.rev || r.state != nil && (r.state.blocked() || strings.TrimSpace(r.state.source) == "")
}

func (a *App) tspReviewBlocked(n *rex.TSPNode) bool {
	r := a.tspReview
	return r != nil && n != r.cancel && r.locked()
}

// A press while editing is an exit, not consent to the action the old
// frame proposed. The next frame may offer Refine instead of Approve.
func (a *App) tspReviewControl(c *ui.Context, p *Pane, sf *rex.Surface, n *rex.TSPNode, el ui.Element) bool {
	r := a.tspReview
	if r != nil && r.state != nil && r.state.editing() {
		if el.Clicked() {
			a.tspDocExit(p, sf, r.state)
			c.Invalidate()
		}
		if n != r.cancel {
			el.Opacity(0.55)
			return true
		}
	}
	if a.tspReviewBlocked(n) {
		el.Disabled(true)
		return true
	}
	return false
}

// Check again at terminal input, not just when building the controls: a
// replacement frame can arrive between layout and the next Enter.
func (p *Pane) tspReviewLocked() bool {
	for i := len(p.surfaces) - 1; i >= 0; i-- {
		sf := &p.surfaces[i]
		if sf.Closed || sf.NoListen {
			continue
		}
		layer := tspLayer(sf)
		if layer == nil || layer.Props["hidden"] == true {
			continue
		}
		for j := len(layer.Children) - 1; j >= 0; j-- {
			ov := layer.Children[j]
			if ov.Props["hidden"] == true || ov.Props["modal"] != true {
				continue
			}
			r := p.tspReviewFor(sf, ov)
			if r == nil {
				return false
			}
			for _, ch := range r.group.Children {
				if ch.Kind == "button" && ch.Props["hidden"] != true {
					return r.locked() || tspButtonDisabled(ch)
				}
			}
			return true
		}
	}
	return false
}
