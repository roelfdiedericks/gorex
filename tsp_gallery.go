package main

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A picture belongs either to the visible body of its step or to the
// row under the heading. Keep the folds on its path so a hidden body
// never has to be mounted just to find out what pictures it contains.
type workShot struct {
	node, root       *rex.TSPNode
	step             int
	folds            []*rex.TSPNode
	blob, name, path string
	w, h             float32
	body             bool
}

func workImageName(n *rex.TSPNode) string {
	if name := strings.TrimSpace(workStr(n, "alt")); name != "" {
		return name
	}
	for _, ch := range n.Children {
		if ch.Kind == "text" && !workFlag(ch, "hidden") {
			if name := strings.TrimSpace(tspPlain(ch.Props["spans"], workStr(ch, "text"))); name != "" {
				return name
			}
		}
	}
	return "Image"
}

func (r *workRun) pictures(step int, root, n *rex.TSPNode, folds []*rex.TSPNode) {
	if workFlag(n, "hidden") {
		return
	}
	if n.Kind == "image" {
		blob := workStr(n, "blob")
		if blob == "" || workStr(n, "builtin") != "" {
			return
		}
		w, _ := workNum(n, "w")
		h, _ := workNum(n, "h")
		if !(w > 0 && h > 0 && w <= mediaSide && h <= mediaSide) {
			w, h = 0, 0
		}
		if r.images == nil {
			r.images = make(map[*rex.TSPNode]int)
		}
		r.images[n] = len(r.shots)
		r.shots = append(r.shots, workShot{
			node: n, root: root, step: step, folds: slices.Clone(folds), blob: blob,
			name: workImageName(n), path: tspFileHref(workStr(n, "href")), w: float32(w), h: float32(h),
		})
		return
	}
	if len(n.Children) == 0 || workThought(n) || workFooter(n) {
		return
	}
	if workFlag(n, "collapsible") {
		switch n.Kind {
		case "tool", "section", "card", "agent":
			folds = append(folds, n)
		}
	}
	head := workStr(n, "head")
	reply := workReplyShaped(n)
	for _, child := range n.Children {
		if head != "" && child.ID == head || reply && !workGallery(child) {
			continue
		}
		r.pictures(step, root, child, folds)
	}
}

func (s *workShot) inBody(p *Pane, sf *rex.Surface, show workShow) bool {
	if show != workOpened && show != workNow {
		return false
	}
	for _, n := range s.folds {
		unfold := show == workOpened && s.root == n && n.Props["preview"] == nil
		if p.tspCollapsed(sf, n, unfold) {
			// A preview can clip the body; even a mounted preview must
			// leave this picture to the thumbnail row.
			return false
		}
	}
	return true
}

// Rebind the viewer by occurrence after a frame, even for repeated reads.
func (p *Pane) workGalleryFor(key tspViewKey, node *rex.TSPNode) ([]workShot, int) {
	s := p.workScans[key.image]
	if s != nil && s.surface == key.sf && s.main.Rev == s.rev && p.mirror.Node(key.sf, key.image, key.node) == node {
		for _, it := range s.items {
			if r := it.run; r != nil {
				if i, ok := r.images[node]; ok {
					return r.shots, i
				}
			}
		}
	}
	return nil, -1
}

func (a *App) workPictures(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, run *workRun, show []workShow) {
	row := false
	for i := range run.shots {
		s := &run.shots[i]
		s.body = s.inBody(p, sf, show[s.step]) && (show[s.step] != workNow || !slices.ContainsFunc(run.steps[s.step].waits, func(j int) bool {
			return run.steps[s.step].nodes[j] == s.root
		}))
		row = row || !s.body
	}
	if !row {
		return
	}
	ui.Row(c.Key("pictures")).Wrap().FillWidth().MinWidth(0).Gap(8).MarginY(6).Children(func() {
		for i := range run.shots {
			s := &run.shots[i]
			if !s.body {
				el := a.workTile(c, c.Key(s.node.ID), k, p, sf, run.shots, i)
				a.tspHoverCardFor(c, k, t, p, sf, s.node, el)
			}
		}
	})
}

func (a *App) workTile(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, shots []workShot, index int) ui.Element {
	s := &shots[index]
	pic, w, h, reason := a.tspBlob(k, p, s.blob)
	if pic == nil {
		w, h = s.w, s.h
	}
	ratio := float32(1.5)
	if w > 0 && h > 0 {
		ratio = min(1.85, max(0.72, w/h))
	}
	height := a.tspText(154)
	tile := ui.Column(key).Width(height*ratio).MaxWidthPercent(100).MinWidth(0).Shrink(0).Clip().
		Background(k.bgLow).Radius(9).Border(1, k.cardBorder).Unselectable().Label(s.name).Tooltip(s.name)
	if pic != nil {
		tile.Role(ui.RoleButton).Label("View " + s.name).Cursor(ui.CursorPointer)
		if tile.Hovered() {
			tile.BorderColor(k.busy)
		}
		if tile.Clicked() {
			a.tspLinkClicked = true
			a.zoomWork(k, p, sf, shots, index)
			c.Invalidate()
		}
	}
	tile.Children(func() {
		if pic != nil {
			ui.Image(c, pic).Fit(ui.Contain).FillWidth().Height(height).PassThrough()
		} else {
			ui.Box(c).Height(height).FillWidth().Center().Padding(8).Children(func() {
				ui.Text(c, reason).TextColor(k.textMuted).FontSize(a.tspText(12))
			})
		}
		ui.Text(c, s.name).SingleLine().MinWidth(0).Padding(4, 8).FontSize(a.tspText(12)).TextColor(k.textMuted)
	})
	return tile
}
