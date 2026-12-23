package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"gorex/internal/rex"
)

func TestTSPDocHeadings(t *testing.T) {
	doc := parser.Parse("# Intro\n\n```\n## Example\n```\n\n### One\n\n> ## Two\n\n#### Three")
	d := tspDocState{node: &rex.TSPNode{Props: map[string]any{}}}
	for _, step := range []struct{ n, h, level int }{
		{3, 1, 0}, // already present when the view mounted
		{4, 0, 1}, {4, 0, 0}, {5, 1, 3}, {6, 1, 3}, {7, 2, 2}, {8, 3, 4}, {9, 4, -1}, {10, -1, 0},
	} {
		d.node.Props["jump"] = map[string]any{"heading": float64(step.h), "n": float64(step.n)}
		var opts markdown.Options
		d.jump(&opts)
		if step.level == 0 {
			if opts.Anchor != "" {
				t.Fatalf("jumped again at %+v", step)
			}
			continue
		}
		if opts.AnchorBlock == nil || opts.Anchor == "" {
			t.Fatalf("no anchor at %+v", step)
		}
		idx := opts.AnchorBlock(doc, opts.Anchor)
		if idx == -1 && step.level == -1 {
			continue
		}
		if idx < 0 || int(doc.Block(idx).Level) != step.level {
			t.Fatalf("wrong heading at %+v: block %d", step, idx)
		}
	}
}

func TestTSPDocScroll(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	p.hostBounds = ui.Rect{W: 900, H: 480}
	n := &rex.TSPNode{ID: "doc", Kind: "doc", Props: map[string]any{
		"text": "## Changes\n\n" + strings.Repeat("A longer plan.\n\n", 38) + "### Risks\n\nIndependent updates.\n\n## Tests\n\nFinal paragraph.",
	}}
	sf := &rex.Surface{ID: "s", Image: 7, Root: n}
	events := tspTestEvents(a, p, sf)
	key := tspViewKey{sf.ID, sf.Image, n.ID}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			a.tspNode(c, a.k, a.tab(), p, sf, n)
		})
	}, 900, 480)
	tt.Frame()
	d := p.tspDocs[key]
	if d == nil || d.scroll.MaxY < 100 || d.scroll.Y != 0 {
		t.Fatal("document did not own a scrollable body")
	}
	for i := range 2 {
		n.Props["jump"] = map[string]any{"heading": 2.0, "n": float64(i)}
		n.Rev++
		tt.Frame()
		tt.Frame()
		if d.scroll.Y < 100 {
			t.Fatalf("Tests jump %d did not scroll: %f", i, d.scroll.Y)
		}
		d.scroll.Y = 30
		n.Props["title"] = "Read before deciding"
		n.Rev++
		tt.Frame()
		if d.scroll.Y != 30 {
			t.Fatalf("unrelated frame moved the reader to %f", d.scroll.Y)
		}
	}
	other := *n
	sf.Root = &other
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	p.sweepTSPViews()
	if p.tspDocs[key] != nil || len(events()) != 0 {
		t.Fatal("document or feedback survived replacement")
	}
}

func TestTSPDocOrder(t *testing.T) {
	a, p := new(App), &Pane{stream: new(rex.Stream)}
	n := &rex.TSPNode{ID: "d", Kind: "doc"}
	sf := &rex.Surface{ID: "s", Image: 7, Root: n}
	events := tspTestEvents(a, p, sf)
	send := p.tspOut.send
	started, release := make(chan struct{}), make(chan struct{})
	p.tspOut.send = func(v any) error {
		if v.(map[string]any)["on"] == true {
			close(started)
			<-release
		}
		return send(v)
	}
	a.tspDispatch(p, sf, n, map[string]any{"ev": "editing", "on": true})
	<-started
	large := strings.Repeat("漢🌿", 12000)
	change := func(s string) { a.tspDispatch(p, sf, n, map[string]any{"ev": "change", "text": s}) }
	change("one")
	change("two")
	a.tspDispatch(p, sf, n, map[string]any{"ev": "comment", "quote": "two", "note": "keep"})
	change("three")
	change(large)
	a.tspDispatch(p, sf, n, map[string]any{"ev": "editing", "on": false})
	close(release)
	got := events()
	if len(got) != 5 || got[0]["on"] != true || got[1]["text"] != "two" || got[2]["note"] != "keep" || got[3]["text"] != large || got[4]["on"] != false {
		t.Fatalf("out-of-order delivery, got %d events", len(got))
	}
}
