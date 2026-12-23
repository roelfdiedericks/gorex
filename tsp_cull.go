package main

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A long transcript, as omp's of a day's work, is a list of hundreds of
// nodes under one of its surface's regions, most of them far out of the
// pane's view. Built and laid out every frame, they made each frame cost
// tens of milliseconds, whatever moved: a scroll, a line of a command's
// output, a working indicator. So the nodes of such a list that a frame
// measured, and that have not changed since, are drawn as space of their
// height while they are farther from the view than its height; those
// nearer, those never measured and those that changed are drawn whole.
//
// A pane made narrower or wider changes the height of every node, which
// laid out all at once cost half a second a frame while the window was
// dragged. So the surface settles instead: those far from the view keep
// the height measured at the old width while the width changes, the live
// surface's content laid out from its end (as when its head is cut), so
// that the view shows its end right whatever is above; once the width
// stands, a few of them a frame are drawn again and measured, nearest
// first, until all are, and the program has the rows they take.

// tspCullMin is how many children a node has before they are culled.
const tspCullMin = 32

// tspRemeasure is how many nodes measured at another width or style a
// settling surface draws again a frame, to measure them.
const tspRemeasure = 24

// tspSettleFrames is how many frames a surface settles at most after the
// last change of the width, whether or not the program took its rows.
const tspSettleFrames = 600

// tspCullOff turns culling off, for the debug verb cull.
var tspCullOff bool

// tspCullKey names a node of a pane's surfaces: by its surface's anchor,
// as each program's surfaces have ids of their own.
type tspCullKey struct {
	img uint32
	id  string
}

// tspSizedNode is what the frames drew and measured of a child of a long
// list. A pass's Bounds are of the last frame's layout: they measure the
// node as it was drawn then (prev), when it has not changed since.
type tspSizedNode struct {
	node, pnode   *rex.TSPNode
	rev, prev     uint64
	drawn, pdrawn uint64
	width, pwidth float32
	style, pstyle int
	ready, pready bool
	// mnode at mrev was measured off below the surface's box, h tall, in
	// a pane w wide with the style gen.
	mnode  *rex.TSPNode
	mrev   uint64
	off, h float32
	w      float32
	gen    int
	// focus tells that the keyboard focus was in it as it was last drawn,
	// as in text the user selected: it stays drawn until the focus goes.
	focus bool
	// seen is the last frame that drew its list.
	seen uint64
}

// tspSettle is how a surface settles after its pane's width or the style
// changed: on from the change until no node is left measured as it was
// before (left) and the program took the rows the content needs (synced),
// at the latest tspSettleFrames frames after the change (at).
type tspSettle struct {
	w, h   float32
	gen    int
	on     bool
	at     uint64
	left   int
	synced bool
}

// settling tracks a width/style change across frames.
func (a *App) settling(p *Pane, s *tspSettle) {
	if w := p.hostBounds.W; w > 0 {
		if s.w != 0 && (w != s.w || p.hostBounds.H != s.h || a.tspGen != s.gen) {
			s.on, s.at, s.synced = true, a.drawn, false
		}
		s.w, s.h, s.gen = w, p.hostBounds.H, a.tspGen
	}
	if s.on && a.drawn > s.at+2 && (s.left == 0 && s.synced || a.drawn > s.at+tspSettleFrames) {
		s.on = false
	}
}

// tspCulling is how the inline surface being drawn culls its lists: its
// content's top in the last frame's layout (origin) and in this frame's
// (originNow), the band of the window near the view, the pane's width,
// and the nodes drawn whatever their place: those a hint waits for (a
// reveal, a focus, an overlay's anchor) and the nodes over them. While
// the surface settles, nodes measured at another width or style are
// culled too, and once the width stands (stable) those picked are drawn
// to be measured; stale counts those left as they were.
type tspCulling struct {
	on                bool
	origin, originNow float32
	top, bottom       float32
	w                 float32
	keep              map[string]bool
	settle, stable    bool
	pick              map[*rex.TSPNode]bool
	stale             int
	pages             int // completed code pages remeasured this frame
	pending           int // asynchronous children without final geometry
}

// startCulling sets how the inline surface sf culls its lists: origin is
// where its content's top was in the last frame's layout, which the
// offsets of the nodes measured are from, and now where it is placed in
// this frame, given the view. A pane shown again, as its tab is, has no
// layout of the last frame: what was measured before stands, in the view
// it had.
func (a *App) startCulling(p *Pane, sf *rex.Surface, s *tspSettle, origin float32, now func(view ui.Rect) float32) {
	view := p.hostBounds
	if view.H > 0 {
		p.tspView = view
	} else {
		// Placed as the terminal last painted, which may be long ago:
		// the next frame draws what this one placed.
		view = p.tspView
		a.services.Invalidate()
	}
	a.tspCull = tspCulling{}
	if view.H <= 0 || tspCullOff {
		return
	}
	a.tspCull = tspCulling{
		on:        true,
		origin:    origin,
		originNow: now(view),
		top:       view.Y - view.H,
		bottom:    view.Y + 2*view.H,
		w:         view.W,
		settle:    s.on,
		stable:    s.on && a.drawn > s.at+2,
	}
	keep := func(id string) {
		if a.tspCull.keep == nil {
			a.tspCull.keep = map[string]bool{}
		}
		p.mirror.Ancestors(sf, id, func(n *rex.TSPNode) { a.tspCull.keep[n.ID] = true })
	}
	for id := range a.tspReveal {
		keep(id)
	}
	if f := p.tspFocus; f.node != nil && f.key.sf == sf.ID && f.key.image == sf.Image {
		keep(f.key.node)
	}
	for id := range p.tspAnchorWant {
		keep(id)
	}
}

// endCulling ends a surface's culling, telling s how many nodes are left
// to measure again, and forgets now and then what was measured of nodes
// no frame drew of late.
func (a *App) endCulling(p *Pane, s *tspSettle) {
	s.left = a.tspCull.stale
	if a.tspCull.on && (s.left > 0 || s.on && !a.tspCull.stable) {
		a.services.Invalidate()
	}
	a.tspCull = tspCulling{}
	if a.drawn%256 != 0 {
		return
	}
	// The patch buffers and styled code are much larger than a
	// measurement. Retire them on the same schedule, not the user's folds.
	for key, v := range p.tspDiffs {
		if v.seen+256 < a.drawn {
			delete(p.tspDiffs, key)
		}
	}
	for key, v := range p.tspCodes {
		if v.seen+256 < a.drawn {
			delete(p.tspCodes, key)
		}
	}
	for key, v := range p.tspOutputs {
		if v.seen+256 < a.drawn {
			delete(p.tspOutputs, key)
		}
	}
	for key, v := range p.tspShells {
		if v.seen+256 < a.drawn {
			delete(p.tspShells, key)
		}
	}
	for key, e := range p.tspSized {
		if e.seen+256 < a.drawn {
			delete(p.tspSized, key)
		}
	}
}

// far reports how far a node measured as e is from the band near the
// view, 0 for one in it.
func (cu *tspCulling) far(e *tspSizedNode) float32 {
	y := cu.originNow + e.off
	return max(cu.top-(y+e.h), y-cu.bottom, 0)
}

// tspResized tells the culling that the node id of sf changed its height
// by the user's hand (an Expand, a Show more), which the program does not
// see: the list's children over it are drawn whole and measured again,
// as when the program changes them, and so is the run of work a block
// over it is in. Kept, their old measure would stand for the node drawn
// as it is now, which draws it in one frame and space in the next, on
// and on.
func (a *App) tspResized(p *Pane, sf *rex.Surface, id string) {
	work := p.workScans[sf.Image]
	p.mirror.Ancestors(sf, id, func(n *rex.TSPNode) {
		delete(p.tspSized, tspCullKey{sf.Image, n.ID})
		if work != nil {
			if key, ok := work.owner[n.ID]; ok {
				delete(p.tspSized, tspCullKey{sf.Image, key})
			}
		}
	})
}

// tspItem is what a list draws as one: a node, or a run of the agent's
// work in its blocks' place (tsp_fold.go), named by its first block
// (node). rev is the node's revision, or the run's.
type tspItem struct {
	node *rex.TSPNode
	run  *workRun
	rev  uint64
}

// tspCulledItems draws a long list's items: those measured as they are,
// far from the view, as space of their height.
func (a *App) tspCulledItems(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, items []tspItem) {
	cu := &a.tspCull
	if p.tspSized == nil {
		p.tspSized = map[tspCullKey]*tspSizedNode{}
	}
	entry := func(ch *rex.TSPNode) *tspSizedNode {
		key := tspCullKey{sf.Image, ch.ID}
		e := p.tspSized[key]
		if e == nil {
			e = &tspSizedNode{}
			p.tspSized[key] = e
		}
		return e
	}
	// kept tells that it is drawn whatever its place: a hint waits for a
	// node of it.
	kept := func(it tspItem) bool {
		if cu.keep[it.node.ID] {
			return true
		}
		if it.run != nil && cu.keep != nil {
			for _, s := range it.run.steps {
				for _, n := range s.nodes {
					if cu.keep[n.ID] {
						return true
					}
				}
			}
		}
		return false
	}
	// measured tells that e is it as it was measured, and fresh that the
	// measure is good for this width and style.
	measured := func(e *tspSizedNode, it tspItem) bool {
		return e.mnode == it.node && e.mrev == it.rev && !e.focus && !kept(it)
	}
	fresh := func(e *tspSizedNode) bool { return e.gen == a.tspGen && e.w == cu.w }
	if cu.stable {
		// The nearest of those measured as they were, drawn to measure.
		type stale struct {
			ch   *rex.TSPNode
			dist float32
		}
		var all []stale
		for _, it := range items {
			if e := entry(it.node); measured(e, it) && !fresh(e) {
				all = append(all, stale{it.node, cu.far(e)})
			}
		}
		slices.SortFunc(all, func(x, y stale) int {
			switch {
			case x.dist < y.dist:
				return -1
			case x.dist > y.dist:
				return 1
			}
			return 0
		})
		cu.pick = map[*rex.TSPNode]bool{}
		for _, s := range all[:min(len(all), tspRemeasure)] {
			cu.pick[s.ch] = true
		}
	}
	// space draws a node far from the view as a box of its height, and
	// measures the node from where that box was in the last frame, as a
	// node drawn is: what changes height above it moves it.
	space := func(e *tspSizedNode, ch *rex.TSPNode) {
		if b := ui.Box(c.Key("cull-" + ch.ID)).Height(e.h).Shrink(0).FillWidth().LayoutBounds(); b.H > 0 {
			e.off = b.Y - cu.origin
		}
	}
	for _, it := range items {
		ch := it.node
		e := entry(ch)
		e.seen = a.drawn
		if measured(e, it) && cu.far(e) > 0 {
			switch {
			case fresh(e):
				space(e, ch)
				continue
			case cu.settle && !cu.pick[ch]:
				cu.stale++
				space(e, ch)
				continue
			}
		}
		if cu.settle && measured(e, it) && !fresh(e) && cu.pick[ch] {
			// Drawn to be measured: left until it is.
			cu.stale++
		}
		if e.drawn != a.drawn {
			e.pnode, e.prev, e.pdrawn = e.node, e.rev, e.drawn
			e.pwidth, e.pstyle, e.pready = e.width, e.style, e.ready
		}
		e.node, e.rev, e.drawn, e.width, e.style = ch, it.rev, a.drawn, cu.w, a.tspGen
		before := cu.pending
		el := a.tspItem(c, k, t, p, sf, it)
		e.ready = before == cu.pending
		if !el.Valid() {
			// Nothing drawn (hidden, blank, or drawn elsewhere, as an
			// overlay): nothing to stand in for.
			e.mnode = nil
			continue
		}
		e.focus = el.FocusWithin()
		// Never certify an old measurement with the new width or
		// style, or substitute a loading card for a finished picture.
		if !e.ready || !e.pready {
			e.mnode = nil
		} else if b := el.LayoutBounds(); b.H > 0 && e.pdrawn+1 == a.drawn && e.pnode == ch && e.prev == it.rev {
			e.mnode, e.mrev, e.off, e.h = ch, it.rev, b.Y-cu.origin, b.H
			e.w, e.gen = e.pwidth, e.pstyle
		}
	}
}
