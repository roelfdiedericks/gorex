package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"gorex/internal/rex"
)

// The document, not the surrounding Contents or margin, owns its place,
// selection and local edits. Source ranges are half-open UTF-8 byte offsets.
type tspDocState struct {
	node   *rex.TSPNode
	source string
	scroll ui.ScrollState
	reader tspDocReader
	edit   tspDocEdit
	notes  tspDocNotes

	jumpSeen bool
	jumpN    float64
	jumpRev  uint64
}

type tspDocRange struct{ start, end int }

type tspDocMark struct {
	tspDocRange
	y                       float32
	active, bubble, clicked bool
}

func (d *tspDocState) jump(opts *markdown.Options) {
	j, _ := d.node.Props["jump"].(map[string]any)
	n, ok := j["n"].(float64)
	if !d.jumpSeen {
		d.jumpSeen = true
		if ok {
			d.jumpN = n
			d.jumpRev++
		}
		return
	}
	if !ok || d.jumpRev > 0 && n == d.jumpN {
		return
	}
	d.jumpN = n
	d.jumpRev++
	h, ok := j["heading"].(float64)
	if !ok || h < 0 || float64(int(h)) != h {
		return
	}
	opts.Anchor, opts.AnchorVersion = "tsp:heading", d.jumpRev
	opts.AnchorBlock = func(doc *parser.Document, anchor string) int {
		if anchor == "tsp:heading" {
			left := int(h)
			for i := range doc.Len() {
				if doc.Block(i).Kind == parser.Heading {
					if left == 0 {
						return i
					}
					left--
				}
			}
		}
		return -1
	}
}

func (p *Pane) tspDocFor(sf *rex.Surface, n *rex.TSPNode) *tspDocState {
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	d := p.tspDocs[id]
	if d == nil || d.node != n {
		if p.tspDocs == nil {
			p.tspDocs = make(map[tspViewKey]*tspDocState)
		}
		d = &tspDocState{node: n}
		p.tspDocs[id] = d
	}
	d.hearSource(workStr(n, "text"))
	return d
}

func (d *tspDocState) blocked() bool {
	return d.editing() || d.unsettled() || d.notesPending() || d.source != workStr(d.node, "text")
}

func (a *App) tspDocView(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	d := p.tspDocFor(sf, n)
	live := !sf.Closed && !sf.NoListen
	inReview := a.tspReview != nil && a.tspReview.doc == n
	col := ui.Column(key.Key(n)).FillWidth().MinHeight(0)
	if inReview {
		col.Grow(1)
		a.tspReview.state = d
	} else {
		col.MaxHeight(max(180, p.hostBounds.H*0.65))
	}
	col.Children(func() {
		if live {
			a.tspDocConflict(c, k, p, sf, d)
		}
		if d.editing() {
			if !live || n.Props["edit"] != true {
				a.tspDocExit(p, sf, d)
			} else {
				if !inReview {
					col.Height(max(180, p.hostBounds.H*0.5))
				}
				a.tspDocEditor(c, k, p, sf, d)
				return
			}
		}
		body := ui.Scroll(c.Key("reader")).FillWidth().MinHeight(0).TrackScroll(&d.scroll)
		if inReview {
			body.Grow(1)
		} else {
			body.Shrink(1)
		}
		box := body.Bounds()
		narrow := box.W < 560
		body.Children(func() {
			var layout ui.Element
			if narrow {
				layout = ui.Column(c)
			} else {
				layout = ui.Row(c).AlignItems(ui.Start)
			}
			layout.FillWidth().Gap(12).Padding(0, 10, 0, 0).Children(func() {
				marks := d.noteMarks()
				var sel tspDocRange
				var caret int
				text := ui.Column(c.Key("content")).MinWidth(0)
				if narrow {
					text.FillWidth()
				} else {
					text.Grow(1)
				}
				text.Children(func() {
					opts := a.tspMarkdownOptions(c, k, p)
					d.jump(opts)
					sel, caret = d.reader.draw(c, opts, d.source, marks)
				})
				for i := range marks {
					if marks[i].clicked {
						d.activateNote(i)
					}
				}
				if live && n.Props["edit"] == true && caret >= 0 && d.notes.draft == nil {
					a.tspDocEnter(c, p, sf, d, caret)
				}
				a.tspDocCards(c, k, p, sf, d, sel, marks, narrow)
			})
		})
		if inReview && !d.blocked() {
			a.tspReview.measured(c, p.hostBounds, box)
		}
	})
	return col
}
