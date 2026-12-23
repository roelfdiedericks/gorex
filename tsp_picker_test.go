package main

import (
	"fmt"
	"maps"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// TestPickerScrollsPastSelected: the wheel scrolls a picker's rows away
// from the one selected, which stays where it is scrolled to; a row that
// becomes the selected one comes into view.
func TestPickerScrollsPastSelected(t *testing.T) {
	a := &App{eff: builtin}
	items := make([]any, 60)
	for i := range items {
		id := fmt.Sprintf("i%d", i)
		items[i] = map[string]any{"id": id, "label": "Row " + id}
	}
	n := &rex.TSPNode{Props: map[string]any{"items": items, "selected": "i0"}}
	v := pickerView{a: a, n: n, data: &pickerData{}}
	tt := ui.NewTester(func(c *ui.Context) {
		v.k = colorsOf(c)
		v.data.update(n)
		ui.Column(c).Height(200).FillWidth().Children(func() { v.list(c) })
	}, 600, 400)
	tt.Frame()
	at := func(label string) float32 {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q", label)
		}
		return r.Y
	}
	if y := at("Row i0"); y < 0 || y > 200 {
		t.Fatalf("initial selection at %v", y)
	}
	tt.Scroll(300, 100, 0, 400)
	tt.Frame()
	tt.Frame()
	// Off-screen rows are virtualized. Check one the wheel brought in.
	moved := at("Row i13")
	if moved < 0 || moved > 200 {
		t.Fatalf("row 13 not in view after scrolling: %v", moved)
	}
	tt.Frame()
	if again := at("Row i13"); again != moved {
		t.Errorf("the rows went back from %v to %v", moved, again)
	}

	n.Props["selected"] = "i50"
	n.Rev++
	tt.Frame()
	tt.Frame()
	if y := at("Row i50"); y < 0 || y > 200 {
		t.Errorf("the selected row is at %v, out of the list's view", y)
	}
}

func TestPickerBesideComposer(t *testing.T) {
	host := ui.Rect{X: 340, Y: 50, W: 1280, H: 760}
	dock := ui.Rect{X: 440, Y: 650, W: 840, H: 100}
	fit := func() pickerFit { return fitPicker(host, dock, ui.Rect{}, "md", 500, false, false, true) }
	f := fit()
	if f.sheet.X != 100 || f.sheet.Y+f.sheet.H >= 600 || f.aside.X <= f.sheet.X+f.sheet.W || f.aside.W == 0 {
		t.Fatalf("switcher isn't above the dock with its chart on the right: %+v", f)
	}
	dock.X, dock.Y, dock.W = 1050, 72, 540
	f = fit()
	if f.sheet.Y < 122 || f.aside.W == 0 || f.aside.X+f.aside.W >= f.sheet.X {
		t.Fatalf("switcher didn't drop down with room for the chart on the left: %+v", f)
	}
	host.W = 760
	dock.X = host.X + 12
	if f = fit(); f.aside.W != 0 || f.sheet.X+f.sheet.W > host.W {
		t.Fatalf("chart crowds the list in a split: %+v", f)
	}
	dock.Y = 650
	f = fitPicker(host, dock, ui.Rect{}, "md", 240, true, true, false)
	if f.bar.H == 0 || f.sheet.Y+f.sheet.H >= f.bar.Y || f.bar.Y+f.bar.H >= 600 {
		t.Fatalf("completion list or search bar covers the draft: %+v", f)
	}
}

func TestPickerPrioritizesModelFacts(t *testing.T) {
	pr := map[string]any{"columns": []any{
		map[string]any{"id": "speed", "priority": 2.0},
		map[string]any{"id": "intelligence", "priority": 3.0},
		map[string]any{"id": "price", "format": "price", "priority": 1.0},
	}}
	if cols := pickerColumns(pr, 480, 1); len(cols) != 1 || cols[0].id != "intelligence" {
		t.Errorf("dock should keep only intelligence, got %v", cols)
	}
	if cols := pickerColumns(pr, 550, 1); len(cols) != 2 || cols[0].id != "speed" || cols[1].id != "intelligence" {
		t.Errorf("dialog should show the two highest priorities in display order, got %v", cols)
	}
	if cols := pickerColumns(pr, 280, 1); len(cols) != 0 {
		t.Errorf("a narrow pane should leave room for labels, got %v", cols)
	}
}

func TestPickerCompletionKeepsDraft(t *testing.T) {
	n := &rex.TSPNode{Kind: "picker", Props: map[string]any{"modal": false, "anchor": map[string]any{"caret": "draft"}}}
	layer := &rex.TSPNode{ID: "layer", Children: []*rex.TSPNode{n}}
	p := &Pane{surfaces: []rex.Surface{{Root: &rex.TSPNode{Children: []*rex.TSPNode{layer}}}}}
	if p.tspSheetOpen() || !tspCompletionOpen(&p.surfaces[0], "draft") || tspCompletionOpen(&p.surfaces[0], "other") {
		t.Fatal("inline completion would take the focus or send Enter to the wrong field")
	}
	delete(n.Props, "modal")
	if !p.tspSheetOpen() || tspCompletionOpen(&p.surfaces[0], "draft") {
		t.Fatal("modal picker leaves keys with the composer")
	}
}

type pickerConfirmTest struct {
	a      *App
	p      *Pane
	sf     *rex.Surface
	n      *rex.TSPNode
	tt     *ui.Tester
	events func() []map[string]any
}

func newPickerConfirmTest(t *testing.T, width, height int) *pickerConfirmTest {
	t.Helper()
	p := &Pane{stream: new(rex.Stream)}
	tab := &Tab{Focus: p}
	p.Tab = tab
	a := &App{eff: builtin, tabs: []*Tab{tab}}
	n := &rex.TSPNode{ID: "sessions", Kind: "picker", Props: map[string]any{
		"size": "lg", "query": "", "placeholder": "Search sessions", "selected": "b",
		"items": []any{
			map[string]any{"id": "a", "label": "First row"},
			map[string]any{"id": "b", "label": "Second row"},
			map[string]any{"id": "c", "label": "Third row"},
		},
		"order": []any{map[string]any{"group": "now", "label": "Today"}, "a", "b", "c"},
		"confirm": map[string]any{"text": "Delete this session?", "act": "delete-confirm", "label": "Delete"},
		"actions": []any{
			map[string]any{"id": "resume", "label": "Resume", "primary": true},
			map[string]any{"id": "rename", "label": "Rename", "head": true},
			map[string]any{"id": "delete", "label": "Delete"},
		},
		"level":  map[string]any{"label": "Thinking", "value": "low", "steps": []any{map[string]any{"id": "low"}, map[string]any{"id": "high"}}},
		"tabs":   []any{map[string]any{"id": "home", "label": "Home tab"}},
		"scopes": []any{map[string]any{"id": "all", "label": "All projects"}},
		"strip":  map[string]any{"items": []any{map[string]any{"id": "pin", "label": "Pin item"}}},
	}}
	layer := &rex.TSPNode{ID: "layer", Kind: "col", Children: []*rex.TSPNode{n}}
	sf := &rex.Surface{ID: "s", Image: 7, Root: &rex.TSPNode{ID: "s", Kind: "col", Children: []*rex.TSPNode{layer}}}
	x := &pickerConfirmTest{a: a, p: p, sf: sf, n: n, events: tspTestEvents(a, p, sf)}
	p.sweepTSPConfirms()
	p.hostBounds = ui.Rect{W: float32(width), H: float32(height)}
	x.tt = ui.NewTester(func(c *ui.Context) {
		host := ui.Box(c).Fill()
		host.Children(func() {
			ui.Box(c.Key("composer")).Fill().Focusable().AutoFocus().HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputText {
					t.Error("input reached the composer during confirmation")
				}
				return false
			})
			a.tspPicker(c, colorsOf(c), tab, p, sf, x.n, p.hostBounds)
		})
		if host.Shortcut(0, ui.KeyEnter) || host.Shortcut(0, ui.KeyEscape) {
			t.Error("input reached the panel behind the confirmation")
		}
	}, width, height)
	x.tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	x.tt.Frame()
	return x
}

func (x *pickerConfirmTest) update() {
	x.n.Rev++
	x.p.sweepTSPConfirms()
}

func (x *pickerConfirmTest) replace() {
	n := *x.n
	x.n = &n
	tspLayer(x.sf).Children[0] = x.n
	x.p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{x.sf}})
	x.p.surfaces = x.p.mirror.List()
	x.p.sweepTSPConfirms()
}

func (x *pickerConfirmTest) wantAction(t *testing.T, act string) {
	t.Helper()
	got := x.events()
	want := map[string]any{"ev": "action", "act": act, "sf": "s", "id": "sessions"}
	if len(got) != 1 || !maps.Equal(got[0], want) {
		t.Fatalf("got %v, want just %v", got, want)
	}
}

func TestPickerConfirmDecisions(t *testing.T) {
	for _, input := range []string{"Delete", "Keep", "Escape", "Enter", "outside"} {
		t.Run(input, func(t *testing.T) {
			x := newPickerConfirmTest(t, 780, 390)
			tt := x.tt
			for _, label := range []string{"Delete", "Keep"} {
				if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
					t.Fatalf("the confirmation hides its %s button from assistive technology", label)
				}
			}
			before, first := tt.Find("First row")
			button, offered := tt.Find("Delete")
			after, third := tt.Find("Third row")
			if !first || !third || !offered || before.Y >= button.Y || after.Y <= button.Y ||
				!tt.HasText("Delete this session?") || !tt.HasText("Keep") || tt.HasText("Second row") {
				t.Fatalf("confirmation did not replace the selected row: %q", tt.Texts())
			}
			for _, label := range []string{"Resume", "Rename", "Thinking", "Home tab", "All projects", "Pin item"} {
				if tt.HasText(label) {
					t.Fatalf("ordinary control %q still offered", label)
				}
			}
			tt.ClickAt(before.X+2, before.Y+2)
			tt.Key(0, ui.KeyTab)
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyBackspace)
			tt.Type("filter")
			tt.Frame()
			if len(x.events()) != 0 {
				t.Fatal("selection, search or actions remained active")
			}
			want := "cancel"
			switch input {
			case "Delete", "Keep":
				if err := tt.Click(input); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if input == "Delete" {
					tt.ClickAt(button.X+button.W/2, button.Y+button.H/2)
					want = "delete-confirm"
				}
			case "Escape":
				tt.Key(0, ui.KeyEscape)
			case "Enter":
				tt.Key(0, ui.KeyEnter)
				want = "delete-confirm"
			case "outside":
				tt.ClickAt(2, 2)
				want = "close"
			}
			tt.Frame()
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			x.wantAction(t, want)
		})
	}
}

func TestPickerConfirmStale(t *testing.T) {
	for _, change := range []string{"selection", "selection returned", "removed", "filtered", "replacement", "action", "question", "disabled"} {
		t.Run(change, func(t *testing.T) {
			x := newPickerConfirmTest(t, 360, 280)
			pr := x.n.Props
			switch change {
			case "selection", "selection returned":
				pr["selected"] = "a"
				if change == "selection returned" {
					x.update() // no intervening layout
					pr["selected"] = "b"
				}
			case "removed":
				pr["items"] = pr["items"].([]any)[:1]
			case "filtered":
				pr["order"] = []any{"a", "c"}
			case "replacement":
				x.replace()
			case "action":
				pr["confirm"].(map[string]any)["act"] = "other"
			case "question":
				pr["confirm"].(map[string]any)["text"] = "Something else?"
			case "disabled":
				pr["items"].([]any)[1].(map[string]any)["disabled"] = "In use"
			}
			x.update()
			x.tt.Frame()
			if !x.tt.HasText("Keep") || x.tt.HasText("Delete") || x.tt.HasText("Something else?") {
				t.Fatalf("stale question still offered: %q", x.tt.Texts())
			}
			x.tt.Key(0, ui.KeyEnter)
			if !x.a.tspConfirmKey(x.p, 0, ui.KeyEnter) || len(x.events()) != 0 {
				t.Fatal("stale Enter handled as consent or leaked to the terminal")
			}
			if err := x.tt.Click("Keep"); err != nil {
				t.Fatal(err)
			}
			x.tt.Frame()
			x.wantAction(t, "cancel")
		})
	}
}

func TestPickerConfirmReveal(t *testing.T) {
	x := newPickerConfirmTest(t, 480, 280)
	offer := x.n.Props["confirm"]
	items := x.n.Props["items"].([]any)
	for i := range 60 {
		id := fmt.Sprintf("other-%d", i)
		items = append(items, map[string]any{"id": id, "label": id})
	}
	x.n.Props = map[string]any{"search": "none", "items": items, "selected": "b"}
	x.update()
	x.tt.Frame()
	scroll := func() {
		x.tt.Scroll(240, 110, 0, 600)
		x.tt.Frame()
	}
	scroll()
	if r, ok := x.tt.Find("Second row"); ok && r.Y >= 0 {
		t.Fatal("selection should be above the viewport")
	}
	x.n.Props["confirm"] = offer
	x.update()
	x.tt.Frame()
	if r, ok := x.tt.Find("Delete"); !ok || r.Y < 0 || r.Y+r.H > 280 {
		t.Fatalf("did not reveal the decision in the list: %v", r)
	}
	scroll()
	x.tt.Key(0, ui.KeyEnter)
	if len(x.events()) != 0 {
		t.Fatal("Enter accepted a question scrolled out of view")
	}
	x.tt.Key(0, ui.KeyEscape)
	x.wantAction(t, "cancel")
}

func TestPickerConfirmActionBoundary(t *testing.T) {
	x := newPickerConfirmTest(t, 640, 400)
	v := pickerView{a: x.a, t: x.p.Tab, p: x.p, sf: x.sf, n: x.n, confirm: x.p.tspConfirmFor(x.sf, x.n)}
	v.send(map[string]any{"ev": "activate", "item": "b"})
	v.send(map[string]any{"ev": "select", "item": "a"})
	v.act("delete", "")
	v.act("resume", "")
	v.act("delete-confirm", "a")
	v.act("level", "high")
	if len(x.events()) != 0 {
		t.Fatal("a hidden picker control reached the program")
	}
	x.n.Props["subtitle"] = "Updated"
	x.update()
	x.tt.Frame()
	x.tt.Key(0, ui.KeyEnter)
	x.wantAction(t, "delete-confirm")
}

func TestPickerConfirmQueue(t *testing.T) {
	for _, change := range []string{"selection", "reopened", "replacement", "detached", "closed", "no listener"} {
		t.Run(change, func(t *testing.T) {
			x := newPickerConfirmTest(t, 640, 400)
			// Only events() runs the posted completion of this first send.
			x.a.tspDispatch(x.p, x.sf, x.sf.Root, map[string]any{"ev": "action", "act": "first"})
			if !x.a.tspConfirmKey(x.p, 0, ui.KeyEnter) || len(x.p.tspOut.queue) != 2 {
				t.Fatal("decision did not queue behind the first send")
			}
			switch change {
			case "selection":
				x.n.Props["selected"] = "c"
			case "reopened":
				cf := x.n.Props["confirm"]
				delete(x.n.Props, "confirm")
				x.update()
				x.n.Props["confirm"] = cf
			case "replacement":
				x.replace()
			case "detached":
				x.p.stream = new(rex.Stream)
			case "closed":
				x.p.surfaces[0].Closed = true
			case "no listener":
				x.p.surfaces[0].NoListen = true
			}
			x.update()
			if got := x.events(); len(got) != 1 || got[0]["act"] != "first" {
				t.Fatalf("old confirmation survived %s: %v", change, got)
			}
		})
	}
}

func TestPickerConfirmReopen(t *testing.T) {
	x := newPickerConfirmTest(t, 360, 280)
	if !x.a.tspConfirmKey(x.p, 0, ui.KeyEscape) {
		t.Fatal("terminal Escape was not consumed")
	}
	x.tt.Key(0, ui.KeyEscape)
	x.wantAction(t, "cancel")
	delete(x.n.Props, "confirm")
	x.update()
	if x.a.tspConfirmKey(x.p, 0, ui.KeyEnter) {
		t.Fatal("confirmation kept the keyboard after the program cleared it")
	}
	x.n.Props["confirm"] = map[string]any{"text": "Remove this entry from the list?", "label": "Remove", "act": "remove-entry"}
	x.update()
	if !x.a.tspConfirmKey(x.p, 0, ui.KeyEnter) || len(x.events()) != 1 {
		t.Fatal("Enter confirmed a question before it was drawn")
	}
	x.tt.Frame()
	if err := x.tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	x.tt.Frame()
	if got := x.events(); len(got) != 2 || got[1]["act"] != "remove-entry" {
		t.Fatalf("new question did not use its supplied action: %v", got)
	}
}
