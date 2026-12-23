package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func askButton(id, text string) *rex.TSPNode {
	return &rex.TSPNode{ID: id, Kind: "button", Props: map[string]any{"text": text, "actions": map[string]any{"click": id}}}
}

func TestTSPAskDock(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	var items []any
	for i := range 8 {
		items = append(items, map[string]any{"id": fmt.Sprint(i), "label": fmt.Sprintf("Question number %d", i)})
	}
	tabs := &rex.TSPNode{ID: "questions", Kind: "tabs", Props: map[string]any{"items": items, "active": "7", "actions": map[string]any{"click": "select"}}}
	head := &rex.TSPNode{ID: "head", Kind: "row", Props: map[string]any{"role": "omp.ask.head"}, Children: []*rex.TSPNode{tabs}}
	choices := &rex.TSPNode{ID: "choices", Kind: "list", Props: map[string]any{"role": "omp.ask.options", "selected": "r"}}
	for i := range 25 {
		choices.Children = append(choices.Children, &rex.TSPNode{ID: fmt.Sprint(i), Kind: "item", Props: map[string]any{"role": "omp.ask.option", "label": fmt.Sprintf("Option %d", i)}})
	}
	radio := &rex.TSPNode{ID: "r", Kind: "item", Props: map[string]any{"role": "omp.ask.other", "label": "Focused"}}
	check := &rex.TSPNode{ID: "c", Kind: "item", Props: map[string]any{"role": "omp.ask.check", "label": "Checked", "tone": "accent", "icon": "check"}}
	choices.Children = append(choices.Children, check, radio)
	outer := &rex.TSPNode{ID: "outer", Kind: "list", Props: map[string]any{"role": "omp.ask.options"}, Children: []*rex.TSPNode{choices}}
	footer := &rex.TSPNode{ID: "actions", Kind: "row", Props: map[string]any{"role": "omp.actions"}, Children: []*rex.TSPNode{askButton("cancel", "Cancel"), askButton("submit", "Submit")}}
	ask := &rex.TSPNode{ID: "ask", Kind: "col", Props: map[string]any{"role": "omp.editor.ask"}, Children: []*rex.TSPNode{head, outer, footer}}
	sf := &rex.Surface{ID: "s", Image: 4, Root: ask}
	events := tspTestEvents(a, p, sf)
	p.hostBounds = ui.Rect{W: 380, H: 265}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Justify(ui.End).Children(func() {
			a.tspPinned = true
			a.tspNode(c, a.k, a.tab(), p, sf, ask)
			a.tspPinned = false
		})
	}, 380, 265)
	tt.Frame()
	visible := func(role ui.Role, label string) ui.AccessInfo {
		t.Helper()
		el, ok := tt.AccessByRole(role, label)
		r := el.Bounds
		if !ok || el.Offscreen || r.W < 24 || r.H < 15 || r.X < 0 || r.X+r.W > 380 || r.Y < 0 || r.Y+r.H > 265 {
			t.Fatalf("%s (role %v) outside card: %+v, present: %v", label, role, r, ok)
		}
		return el
	}
	active := visible(ui.RoleTab, "Question number 7")
	focus := visible(ui.RoleRadio, "Focused")
	other := visible(ui.RoleCheckBox, "Checked")
	cancel := visible(ui.RoleButton, "Cancel")
	visible(ui.RoleButton, "Submit")
	if focus.Checked || !other.Checked || !active.Selected || focus.Bounds.Y+focus.Bounds.H > cancel.Bounds.Y || other.Bounds.Y < active.Bounds.Y+active.Bounds.H {
		t.Fatal("checked state follows focus, wrong active tab or overlapping controls")
	}
	tt.ClickAt(other.Bounds.X+3, other.Bounds.Y+10)
	tt.Frame()
	if got := events(); len(got) != 1 || got[0]["ev"] != "select" || got[0]["id"] != "choices" || got[0]["item"] != "c" {
		t.Fatalf("choice hit: %v", got)
	}
	tabs.Props["active"] = "0"
	tt.Frame()
	tt.Frame()
	if !visible(ui.RoleTab, "Question number 0").Selected {
		t.Fatal("newly selected tab was not revealed")
	}
	if err := tt.Click("Question number 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := events(); len(got) != 2 || got[1]["ev"] != "select" || got[1]["id"] != "questions" || got[1]["item"] != "1" {
		t.Fatalf("tab hit: %v", got)
	}
	tabs.Props["active"] = "7"
	tt.Frame()
	tt.Frame()
	tt.SetSize(276, 265)
	tt.Frame()
	tt.Frame()
	if r := visible(ui.RoleTab, "Question number 7").Bounds; r.X+r.W > 276 || r.W < active.Bounds.W-1 {
		t.Fatalf("resizing clipped the active question: %+v", r)
	}
}

func TestTSPOverlayAnnotation(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	list := &rex.TSPNode{ID: "lines", Kind: "list", Props: map[string]any{"role": "omp.review.text"}}
	long := strings.Repeat("continuation ", 9)
	for i := range 32 {
		label := fmt.Sprintf("Line %d", i)
		if i == 0 {
			label = long
		}
		list.Children = append(list.Children, &rex.TSPNode{ID: label, Kind: "item", Props: map[string]any{"label": label, "value": []any{map[string]any{"t": fmt.Sprintf("%3d", i+1)}}}})
	}
	footer := &rex.TSPNode{ID: "bar", Kind: "row", Props: map[string]any{"role": "omp.actions"}, Children: []*rex.TSPNode{askButton("close", "Close"), askButton("paste", "Paste into prompt")}}
	body := &rex.TSPNode{ID: "body", Kind: "col", Children: []*rex.TSPNode{list, footer}}
	ov := &rex.TSPNode{ID: "ov", Kind: "overlay", Props: map[string]any{"head": "Annotate text", "size": "full", "modal": true, "role": "omp.overlay.annotateText"}, Children: []*rex.TSPNode{body}}
	sf := &rex.Surface{ID: "s", Image: 3, Root: ov}
	events := tspTestEvents(a, p, sf)
	p.hostBounds = ui.Rect{W: 502, H: 350}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Children(func() {
			a.tspOverlays = []*rex.TSPNode{ov}
			a.surfaceOverlays(c, a.k, a.tab(), p, sf)
		})
	}, 502, 350)
	tt.Frame()
	for _, role := range []string{"omp.review.text", "omp.review.diff"} {
		list.Props["role"] = role
		tt.Frame()
		num, ok := tt.Find("1")
		line, label := tt.Find(long)
		paste, button := tt.Find("Paste into prompt")
		if !ok || !label || !button || num.X+num.W > line.X || line.H <= num.H || paste.H < 14 || paste.Y < line.Y+line.H || paste.Y+paste.H > 350 {
			t.Fatalf("%s: gutter %+v, line %+v, footer %+v", role, num, line, paste)
		}
	}
	if err := tt.Click("Paste into prompt"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := events(); len(got) != 1 || got[0]["id"] != "paste" || got[0]["act"] != "paste" {
		t.Fatalf("paste action: %v", got)
	}
	n := list.Children[0]
	if tspReviewLine("other", n) != "" {
		t.Fatal("ordinary numeric value moved into gutter")
	}
	n.Props["role"] = "omp.review.note"
	if tspReviewLine("omp.review.diff", n) != "" {
		t.Fatal("note treated as a line")
	}
}
