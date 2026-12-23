package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPReviewReading(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	doc := &rex.TSPNode{ID: "d", Kind: "doc", Props: map[string]any{"text": "## Changes\n\nRead this first."}}
	body := &rex.TSPNode{ID: "body", Kind: "col", Props: map[string]any{}, Children: []*rex.TSPNode{doc}}
	group := &rex.TSPNode{ID: "g", Kind: "buttons", Props: map[string]any{"role": "omp.plan.approve", "variant": "split"}, Children: []*rex.TSPNode{
		{ID: "a", Kind: "button", Props: map[string]any{"text": "Approve", "actions": map[string]any{"click": "approve"}}},
		{ID: "m", Kind: "menu", Props: map[string]any{"text": "More", "items": []any{"execute"}}},
	}}
	cancel := &rex.TSPNode{ID: "cancel", Kind: "button", Props: map[string]any{"text": "Cancel", "actions": map[string]any{"click": "cancel"}}}
	ov := &rex.TSPNode{ID: "ov", Kind: "overlay", Props: map[string]any{"head": "Plan", "modal": true, "role": "omp.overlay.planReview"}, Children: []*rex.TSPNode{body, group, cancel}}
	layer := &rex.TSPNode{ID: "layer", Kind: "col", Children: []*rex.TSPNode{ov}}
	sf := &rex.Surface{ID: "s", Image: 3, Root: &rex.TSPNode{ID: "s", Children: []*rex.TSPNode{layer}}}
	events := tspTestEvents(a, p, sf)
	p.hostBounds = ui.Rect{W: 900, H: 600}
	if !p.tspReviewLocked() {
		t.Fatal("Enter allowed before layout")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			a.tspOverlays = []*rex.TSPNode{ov}
			a.surfaceOverlays(c, a.k, a.tab(), p, sf)
		})
	}, 900, 600)
	tt.Frame()
	if p.tspReviewLocked() || !tt.HasText("Read this first.") {
		t.Fatalf("no readable plan: %v", tt.Texts())
	}
	approve, ok := tt.Find("Approve")
	if !ok {
		t.Fatal("missing approval button")
	}
	group.Children[0].Props["disabled"] = "Waiting for feedback"
	if !p.tspReviewLocked() {
		t.Fatal("Enter allowed for disabled approval")
	}
	delete(group.Children[0].Props, "disabled")
	for _, reason := range []string{"hidden parent", "hidden", "blank", "unknown", "missing"} {
		ov.Rev++
		body.Props["hidden"] = reason == "hidden parent"
		doc.Props["hidden"] = reason == "hidden"
		switch reason {
		case "blank":
			doc.Props["text"] = "  \n"
		case "unknown":
			doc.Kind, doc.Props["text"] = "other", "unsupported"
		case "missing":
			body.Children = nil
		}
		if !p.tspReviewLocked() {
			t.Fatalf("stale approval for %s", reason)
		}
		tt.Frame()
		tt.ClickAt(approve.X+1, approve.Y+1)
		tt.Frame()
		if !tt.HasText("No plan to review.") || !tt.HasText("Cancel") || tt.HasText("More") || tt.HasText("Approve") || !p.tspReviewLocked() || len(events()) != 0 {
			t.Fatalf("%s: %v, events %v", reason, tt.Texts(), events())
		}
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := events(); len(got) != 1 || got[0]["act"] != "cancel" {
		t.Fatalf("cancel: %v", got)
	}
	ov.Rev++
	ov.Children = []*rex.TSPNode{{ID: "old", Kind: "md", Props: map[string]any{"text": "Earlier plan"}}}
	tt.Frame()
	if p.tspReviewLocked() || !tt.HasText("Earlier plan") {
		t.Fatalf("legacy review gated: %v", tt.Texts())
	}
}

func TestTSPDocDecision(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	d := &rex.TSPNode{ID: "d", Kind: "doc", Props: map[string]any{"text": "Plan source", "edit": true}}
	main := &rex.TSPNode{ID: "main", Kind: "button", Props: map[string]any{"text": "Approve", "actions": map[string]any{"click": "approve"}}}
	menu := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{"text": "Choices", "items": []any{"execute"}}}
	group := &rex.TSPNode{ID: "g", Kind: "buttons", Props: map[string]any{"role": "omp.plan.approve", "variant": "split"}, Children: []*rex.TSPNode{main, menu}}
	ov := &rex.TSPNode{ID: "ov", Kind: "overlay", Props: map[string]any{"head": "Review", "modal": true, "role": "omp.overlay.planReview"}, Children: []*rex.TSPNode{d, group}}
	sf := &rex.Surface{ID: "s", Image: 2, Root: &rex.TSPNode{ID: "s", Children: []*rex.TSPNode{{ID: "layer", Kind: "col", Children: []*rex.TSPNode{ov}}}}}
	events := tspTestEvents(a, p, sf)
	p.hostBounds = ui.Rect{W: 900, H: 600}
	enter := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			if enter {
				enter = false
				a.tspDocEnter(c, p, sf, p.tspDocFor(sf, d), len("Plan source"))
			}
			a.tspOverlays = []*rex.TSPNode{ov}
			a.surfaceOverlays(c, a.k, a.tab(), p, sf)
		})
	}, 900, 600)
	tt.Frame()
	enter = true
	tt.Frame()
	tt.Frame()
	tt.Type(" amended")
	tt.Frame()
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Approve")
	got := events()
	if len(got) != 3 || got[0]["on"] != true || got[1]["text"] != "Plan source amended" || got[2]["on"] != false || !p.tspReviewLocked() {
		t.Fatalf("dependent click did not flush and wait: %v", got)
	}
	click("Choices")
	click("Approve")
	if got = events(); len(got) != 3 {
		t.Fatalf("old decision escaped before echo: %v", got)
	}
	d.Props["text"] = "Plan source amended"
	main.Props["text"], main.Props["actions"] = "Refine", map[string]any{"click": "refine"}
	d.Rev++
	main.Rev++
	ov.Rev++
	tt.Frame()
	tt.Frame()
	if p.tspReviewLocked() || len(events()) != 3 {
		t.Fatal("new frame failed to unlock or submitted a choice automatically")
	}
	click("Refine")
	if got = events(); len(got) != 4 || got[3]["id"] != "main" || got[3]["act"] != "refine" {
		t.Fatalf("stale action: %v", got)
	}
}

func TestTSPReviewUnsupported(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	n := &rex.TSPNode{ID: "foo", Kind: "unknown", Props: map[string]any{"actions": map[string]any{"click": "bad"}}, Children: []*rex.TSPNode{
		{ID: "1", Kind: "text", Props: map[string]any{"text": "first"}},
		{ID: "2", Kind: "extra", Props: map[string]any{"text": "second", "alt": "**plain**"}},
		{ID: "3", Kind: "hidden", Props: map[string]any{"hidden": true}},
		{ID: "4", Kind: "opaque"},
	}}
	sf := &rex.Surface{ID: "s", Root: n}
	events := tspTestEvents(a, p, sf)
	tt := ui.NewTester(func(c *ui.Context) { a.tspNode(c, a.k, a.tab(), p, sf, n) }, 600, 300)
	tt.Frame()
	if !tt.HasText("first") || !tt.HasText("**plain**") || !tt.HasText("Unsupported: opaque") || tt.HasText("Unsupported: hidden") || tt.HasText("second") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("first"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(events()) != 0 {
		t.Fatal("unknown wrapper handled click")
	}
}
