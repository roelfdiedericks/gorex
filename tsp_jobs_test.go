package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Job lines as sent on the wire, including a minimized console and the
// unlabelled overflow child. Only the rows carry actions.
func tspJobLines(t *testing.T) *rex.TSPNode {
	t.Helper()
	var n rex.TSPNode
	err := json.Unmarshal([]byte(`{"id":"jobs","k":"col","p":{"role":"omp.hud.jobs"},"c":[
		{"id":"console","k":"row","p":{"role":"omp.hud.job","status":"running","aria":"top, console",
		 "actions":{"click":"console.show=c1","menu":[{"id":"console.show=c1","label":"Show console"},
		 {"id":"console.kill=c1","label":"Force kill","danger":true},{"id":"copy","hidden":true}]}},"c":[
			{"id":"ch","k":"text","p":{"role":"omp.hud.job.hook","spans":[]}},
			{"id":"ci","k":"icon","p":{"role":"omp.hud.job.icon","name":"bash"}},
			{"id":"cn","k":"text","p":{"role":"omp.hud.job.name","text":"top","title":"top -d 1"}},
			{"id":"ct","k":"text","p":{"role":"omp.hud.job.tail","spans":[{"t":"Waiting for input","s":"dim"}]}},
			{"id":"cc","k":"elapsed","p":{"role":"omp.hud.job.time","stopped":12999,"format":"short"}}
		]},
		{"id":"lint","k":"row","p":{"role":"omp.hud.job","ref":"bg_9","status":"queued","aria":"Lint, queued",
		 "actions":{"click":"jobs.open=bg_9","menu":[{"id":"jobs.open=bg_9","label":"Show job details"},
		 {"id":"jobs.cancel=bg_9","label":"Cancel job","disabled":"Already stopping","danger":true}]}},"c":[
			{"id":"lh","k":"text","p":{"role":"omp.hud.job.hook","spans":[]}},
			{"id":"ld","k":"text","p":{"role":"omp.hud.job.dot.queued","spans":[]}},
			{"id":"ln","k":"text","p":{"role":"omp.hud.job.name","text":"Lint"}},
			{"id":"lt","k":"text","p":{"role":"omp.hud.job.tail","spans":[{"t":"queued","s":"dim"}]}},
			{"id":"lc","k":"elapsed","p":{"role":"omp.hud.job.time","stopped":144000,"format":"short"}}
		]},
		{"id":"build","k":"row","p":{"role":"omp.hud.job","ref":"bg_7","status":"running","aria":"Build, compiling",
		 "actions":{"click":"jobs.open=bg_7","menu":[{"id":"jobs.open=bg_7","label":"Show job details"},
		 {"id":"jobs.cancel=bg_7","label":"Cancel job","danger":true}]}},"c":[
			{"id":"bh","k":"text","p":{"role":"omp.hud.job.hook","spans":[]}},
			{"id":"bd","k":"text","p":{"role":"omp.hud.job.dot","spans":[]}},
			{"id":"bn","k":"text","p":{"role":"omp.hud.job.name","text":"cargo build --release"}},
			{"id":"bt","k":"text","p":{"role":"omp.hud.job.tail","spans":[{"t":"Compiling stencil-tern (418/562)","s":"dim"}]}},
			{"id":"bc","k":"elapsed","p":{"role":"omp.hud.job.time","stopped":114000,"format":"short"}}
		]},
		{"id":"more","k":"row","p":{"role":"omp.hud.job.more","actions":{"click":"jobs.open"}},"c":[
			{"id":"mh","k":"text","p":{"role":"omp.hud.job.hook","spans":[]}},
			{"id":"ml","k":"text","p":{"spans":[{"t":"+1 more","s":"dim"}]}}
		]}
	]}`), &n)
	if err != nil {
		t.Fatal(err)
	}
	return &n
}

func TestTSPJobLines(t *testing.T) {
	n := tspJobLines(t)
	tt, _, _ := tspMenuTester(t, 0, n)
	bounds := func(s string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("missing %q in %q", s, tt.Texts())
		}
		return r
	}
	console, lint, build := bounds("top"), bounds("Lint"), bounds("cargo build --release")
	if console.X != lint.X || lint.X != build.X || lint.Y-console.Y != 22 || build.Y-lint.Y != 22 {
		t.Fatalf("misaligned console, queued and running lines: %v %v %v", console, lint, build)
	}
	for _, s := range []string{"Waiting for input", "12.9s", "queued", "2m 24s", "Compiling stencil-tern (418/562)", "1m 54s", "+1 more"} {
		bounds(s)
	}
	// When the working line disappears, omp takes away the branches.
	for _, row := range n.Children {
		row.Children[0].Props["hidden"] = true
	}
	n.Children[0].Props["hidden"] = true
	tt.Frame()
	plain := bounds("Lint")
	if plain.X >= lint.X || plain.Y != console.Y || tt.HasText("top") {
		t.Fatalf("hidden console or hook still occupies space: %v vs %v", plain, lint)
	}
	tt.SetSize(240, 240)
	tt.Frame()
	clock := bounds("1m 54s")
	if clock.X+clock.W > 240 || clock.W <= 0 || clock.Y >= bounds("+1 more").Y {
		t.Fatalf("long output pushed the clock out of the line: %v", clock)
	}
	n.Props["hidden"] = true
	tt.Frame()
	if tt.HasText("Lint") || tt.HasText("+1 more") {
		t.Fatalf("hidden job lines remain: %q", tt.Texts())
	}
}

func TestTSPJobActions(t *testing.T) {
	tt, _, events := tspMenuTester(t, 0, tspJobLines(t))
	open := func(label string) {
		t.Helper()
		if err := tt.RightClick(label); err != nil {
			t.Fatal(err)
		}
	}
	open("queued")
	cancel, ok := tt.AccessByRole(ui.RoleMenuItem, "Cancel job")
	if !ok || !cancel.Disabled || cancel.Description != "Already stopping" {
		t.Fatalf("missing disabled reason: %+v", cancel)
	}
	tt.ClickAt(cancel.Bounds.X+8, cancel.Bounds.Y+8)
	tspMenuPress(t, tt, "Show job details")
	tspMenuPress(t, tt, "cargo build --release")
	open("cargo build --release")
	tspMenuPress(t, tt, "Cancel job")
	tspMenuPress(t, tt, "+1 more")
	tspMenuPress(t, tt, "Waiting for input")
	open("top")
	if tt.HasText("Copy") || !tt.HasText("Show console") {
		t.Fatalf("console menu: %q", tt.Texts())
	}
	tspMenuPress(t, tt, "Force kill")
	want := []map[string]any{
		{"sf": "s1", "id": "lint", "ev": "action", "act": "jobs.open=bg_9"},
		{"sf": "s1", "id": "build", "ev": "action", "act": "jobs.open=bg_7"},
		{"sf": "s1", "id": "build", "ev": "action", "act": "jobs.cancel=bg_7"},
		{"sf": "s1", "id": "more", "ev": "action", "act": "jobs.open"},
		{"sf": "s1", "id": "console", "ev": "action", "act": "console.show=c1"},
		{"sf": "s1", "id": "console", "ev": "action", "act": "console.kill=c1"},
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("row and context actions: got %v; want %v", got, want)
	}
}

func TestTSPLocalActMenu(t *testing.T) {
	n := &rex.TSPNode{ID: "commands", Kind: "button", Props: map[string]any{"text": "Commands", "actions": map[string]any{
		"menu": []any{map[string]any{"header": "History"}, "copy-path", "-", map[string]any{"id": "pin", "label": "Pin entry", "icon": "pin", "detail": "Keep in list"},
			map[string]any{"id": "erase", "hidden": true}, map[string]any{"label": "Not an action"}},
	}}}
	tt, _, events := tspMenuTester(t, 0, n)
	for _, choice := range []string{"Copy path", "Pin entry"} {
		if err := tt.RightClick("Commands"); err != nil {
			t.Fatal(err)
		}
		header, ok := tt.AccessByRole(ui.RoleMenuItem, "History")
		if !ok || !header.Disabled || !tt.HasText("Keep in list") || tt.HasText("Erase") || tt.HasText("Not an action") {
			t.Fatalf("context entries: %q, header %+v", tt.Texts(), header)
		}
		tspMenuPress(t, tt, choice)
	}
	want := []map[string]any{
		{"sf": "s1", "id": "commands", "ev": "action", "act": "copy-path"},
		{"sf": "s1", "id": "commands", "ev": "action", "act": "pin"},
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("context menu sent %v; want %v", got, want)
	}
}
