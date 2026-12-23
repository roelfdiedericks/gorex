package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func tspShellTestRows(labels ...string) []any {
	rows := make([]any, len(labels))
	for i, label := range labels {
		rows[i] = map[string]any{"segments": []any{map[string]any{"text": label}}}
	}
	return rows
}

func tspShellTester(n *rex.TSPNode, width int) *ui.Tester {
	a, p := &App{eff: builtin}, &Pane{}
	sf := &rex.Surface{ID: "bash", Image: 1, Root: n}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspShell(c, c.Key(n.ID), colorsOf(c), p, sf, n)
	}, width, 600)
	tt.Frame()
	return tt
}

func TestTSPShellWindow(t *testing.T) {
	labels := []string{"echo A", "echo B", "echo C", "echo D", "echo E", "echo F", "echo G"}
	rows := tspShellTestRows(labels...)
	pres := map[string]any{"rows": rows}
	n := &rex.TSPNode{ID: "shell", Kind: "shell", Props: map[string]any{
		"stream": true, "preview": map[string]any{"lines": 3.0}, "presentation": pres,
	}}
	tt := tspShellTester(n, 400)
	check := func(first int) {
		t.Helper()
		n.Rev++
		tt.Frame()
		for i, label := range labels {
			if tt.HasText(label) != (i >= first && i < first+3) {
				t.Fatalf("expected window starting at %s, got %q", labels[first], tt.Texts())
			}
		}
	}
	check(4)
	n.Props["stream"] = false
	check(4)
	pres["running"] = true
	step := func(i int) map[string]any {
		return rows[i].(map[string]any)["segments"].([]any)[0].(map[string]any)
	}
	step(2)["active"] = true
	check(2)
	step(2)["active"] = false
	check(2)
	step(4)["active"] = true
	check(2)
	step(4)["active"] = false
	step(5)["active"] = true
	check(3)
	step(5)["active"] = false
	pres["running"] = false
	check(3)
	step(1)["state"] = "fail"
	step(6)["state"] = "fail"
	check(1)
}

func TestTSPShellWrapped(t *testing.T) {
	long := strings.Repeat("word ", 40)
	rows := tspShellTestRows(long, "next")
	pres := map[string]any{"rows": rows, "running": true}
	n := &rex.TSPNode{ID: "shell", Kind: "shell", Props: map[string]any{
		"preview": map[string]any{"lines": 2.0}, "presentation": pres,
	}}
	tt := tspShellTester(n, 260)
	if !tt.HasText("more line") {
		t.Fatalf("wrapped command has no expansion control: %q", tt.Texts())
	}
	rows[1].(map[string]any)["active"] = true
	n.Rev++
	tt.Frame()
	pos, ok := tt.Find("next")
	if !ok || pos.H <= 0 || pos.Y > 60 {
		t.Fatalf("wrapped predecessor hid the running step: %v %q", pos, tt.Texts())
	}
	rows[1].(map[string]any)["active"] = false
	n.Rev++
	tt.Frame()
	if held, ok := tt.Find("next"); !ok || held.Y != pos.Y {
		t.Errorf("wrapped window jumped between steps: %v -> %v", pos, held)
	}
}

func TestTSPShellSplit(t *testing.T) {
	pres := map[string]any{
		"preferences": map[string]any{"split": true, "view": "pseudo"},
		"rows":        tspShellTestRows("summary"),
		"original":    tspShellTestRows("line A", "line B", "line C"),
	}
	n := &rex.TSPNode{ID: "shell", Kind: "shell", Props: map[string]any{
		"preview": map[string]any{"lines": 2.0}, "presentation": pres,
	}}
	tt := tspShellTester(n, 840)
	if !tt.HasText("summary") || !tt.HasText("line B") || tt.HasText("line C") {
		t.Fatalf("split preview: %q", tt.Texts())
	}
	if err := tt.Click("1 more line"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("summary") || !tt.HasText("line C") {
		t.Errorf("short Pseudo pane truncated Original: %q", tt.Texts())
	}
}
