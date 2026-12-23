package main

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The Deployment menu from tern-surface/tests/menu.rs.
func tspDeployment() []any {
	return []any{
		map[string]any{"header": "Deployment"},
		map[string]any{"id": "logs", "label": "Open logs", "icon": "list", "keys": []any{"cmd", "L"}},
		map[string]any{"id": "follow", "label": "Follow output", "checked": false},
		"-",
		map[string]any{"id": "name", "label": "Name", "radio": "sort", "checked": true},
		map[string]any{"id": "size", "label": "Size", "radio": "sort"},
		map[string]any{"id": "pin", "label": "Pin", "disabled": "Sign in first"},
		map[string]any{"id": "export", "label": "Export", "items": []any{map[string]any{"id": "csv", "label": "CSV"}}},
		"-",
		map[string]any{"id": "delete", "label": "Delete…", "danger": true},
	}
}

func TestTSPMenuEntries(t *testing.T) {
	rows, hidden := tspMenuItems([]any{
		nil, false, "", " ", map[string]any{"id": 1}, map[string]any{"label": "Missing ID"},
		map[string]any{"id": "copy", "hidden": true}, map[string]any{"header": "Files"},
		"copy-path", "-", map[string]any{"id": "copy-path", "label": "Duplicate"},
		map[string]any{"id": "more", "items": []any{map[string]any{"id": "copy-path", "keys": "ctrl+c"}}},
		map[string]any{"id": "empty", "items": []any{}}, map[string]any{"id": "broken", "items": true},
	}, 0)
	if !hidden || len(rows) != 6 || rows[0].header != "Files" || rows[1].label != "Copy path" || !rows[2].separator {
		t.Fatalf("filtered entries: %+v, hidden Copy %v", rows, hidden)
	}
	if sub := rows[3].items; len(sub) != 1 || sub[0].id != "copy-path" || !reflect.DeepEqual(sub[0].keys, []any{"ctrl+c"}) {
		t.Errorf("a duplicate in another menu is independent: %+v", sub)
	}
	for _, r := range rows[4:] {
		if !r.submenu || !r.disabled {
			t.Errorf("empty parent became a command: %+v", r)
		}
	}
	deep := []any{"unreachable"}
	for range 40 {
		deep = []any{map[string]any{"id": "more", "items": deep}}
	}
	rows, _ = tspMenuItems(deep, 0)
	for level := 1; level <= 16; level++ {
		if len(rows) != 1 || !rows[0].submenu || rows[0].disabled != (level == 16) {
			t.Fatalf("submenu at level %d: %+v", level, rows)
		}
		rows = rows[0].items
	}
	if len(rows) != 0 {
		t.Fatal("the parser descended past the submenu limit")
	}
}

// Keep a focused control behind the menus. A pointer choosing a command
// should not leave the program's keyboard input focused on the popover.
func tspMenuTester(t *testing.T, left float32, nodes ...*rex.TSPNode) (*ui.Tester, *rex.Surface, func() []map[string]any) {
	t.Helper()
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	p.hostBounds = ui.Rect{W: 760, H: 540}
	sf := &rex.Surface{ID: "s1", Image: 1, Root: &rex.TSPNode{ID: "main", Kind: "col", Children: nodes}}
	events := tspTestEvents(a, p, sf)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).AlignItems(ui.Start).Padding(12, 0, 0, left).Gap(6).Children(func() {
			ui.Box(c.Key("typing")).Size(20, 15).Focusable().AutoFocus().Label("Typing")
			for _, n := range sf.Root.Children {
				a.tspNode(c, a.k, a.tab(), p, sf, n)
			}
		})
	}, 1100, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	return tt, sf, events
}

func tspMenuPress(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if err := tt.Click(text); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	tt.Frame()
}

func TestTSPMenuEvents(t *testing.T) {
	m := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{"text": "Deploy", "items": tspDeployment(), "caret": true}}
	tt, _, events := tspMenuTester(t, 20, m)
	click := func(s string) { tspMenuPress(t, tt, s) }
	click("Deploy")
	if !tt.HasText("Deployment") || !tt.Focused("Typing") {
		t.Fatalf("opening the menu: focus %v, %q", tt.Focused("Typing"), tt.Texts())
	}
	click("Open logs")
	if tt.HasText("Deployment") || !tt.Focused("Typing") {
		t.Fatal("a choice should close the menu and keep the focus")
	}
	click("Deploy")
	click("Follow output")
	if m.Props["items"].([]any)[2].(map[string]any)["checked"] != false {
		t.Fatal("the click changed the mirror instead of the local mark")
	}
	m.Props["items"] = tspDeployment()
	m.Props["title"] = "Updated"
	m.Rev++
	click("Deploy")
	if r, ok := tt.AccessByRole(ui.RoleMenuItemCheckBox, "Follow output"); !ok || !r.Checked {
		t.Fatalf("an unrelated frame lost the check: %+v", r)
	}
	click("Follow output")
	click("Deploy")
	click("Deploy")
	click("Deploy")
	tt.ClickAt(700, 500)
	tt.Frame()
	if tt.HasText("Open logs") {
		t.Error("outside press didn't dismiss")
	}
	open := map[string]any{"ev": "toggle", "sf": "s1", "id": "m", "open": true}
	close := map[string]any{"ev": "toggle", "sf": "s1", "id": "m", "open": false}
	want := []map[string]any{
		open, {"ev": "action", "sf": "s1", "id": "m", "act": "logs"}, close,
		open, {"ev": "action", "sf": "s1", "id": "m", "act": "follow", "checked": true}, close,
		open, {"ev": "action", "sf": "s1", "id": "m", "act": "follow", "checked": false}, close,
		open, close, open, close,
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Errorf("menu actions and dismissals: got %v; want %v", got, want)
	}
}

func TestTSPMenuProgramAndRadio(t *testing.T) {
	m := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{"open": true, "items": tspDeployment()}}
	tt, _, events := tspMenuTester(t, 20, m)
	radio := func(name string, want bool) {
		t.Helper()
		if r, ok := tt.AccessByRole(ui.RoleMenuItemRadio, name); !ok || r.Checked != want {
			t.Fatalf("%q checked = %v: %+v", name, want, r)
		}
	}
	radio("Name", true)
	radio("Size", false)
	tspMenuPress(t, tt, "Size")
	m.Props["items"] = tspDeployment()
	m.Rev++
	tt.Frame()
	if tt.HasText("Size") {
		t.Error("the same open:true undid a local close")
	}
	tspMenuPress(t, tt, "Menu")
	radio("Name", false)
	radio("Size", true)
	items := tspDeployment()
	items[4].(map[string]any)["checked"] = false
	m.Props["items"] = items
	m.Rev++
	tt.Frame()
	radio("Name", false)
	radio("Size", false)
	m.Props["open"] = false
	m.Rev++
	tt.Frame()
	if tt.HasText("Size") {
		t.Fatal("program close lost to local open")
	}
	m.Props["open"] = true
	m.Rev++
	tt.Frame()
	radio("Size", false)
	want := []map[string]any{
		{"ev": "action", "sf": "s1", "id": "m", "act": "size", "checked": true},
		{"ev": "toggle", "sf": "s1", "id": "m", "open": false},
		{"ev": "toggle", "sf": "s1", "id": "m", "open": true},
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Errorf("program updates sent events: %v; want %v", got, want)
	}
}

func TestTSPMenuRemovedChoices(t *testing.T) {
	m := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{"items": tspDeployment()}}
	var state tspMenuState
	state.hear(m)
	tspMenuRadio(state.items, &state.items[5])
	state.items[2].checked = true
	state.path[0] = "export"
	items := tspDeployment()
	m.Props["items"] = []any{items[4], items[2]}
	m.Rev++
	state.hear(m)
	if !state.items[0].checked || !state.items[1].checked || state.path[0] != "" {
		t.Error("removing Size and Export should restore Name, keep Follow and clear the old branch")
	}
}

func TestTSPMenuSubmenu(t *testing.T) {
	m := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{
		"text": "Deploy", "open": true, "active": "csv", "variant": "dense", "align": "end", "items": tspDeployment(),
	}}
	tt, _, events := tspMenuTester(t, 660, m)
	csv, shown := tt.Find("CSV")
	export, ok := tt.Find("Export")
	if !ok || !shown || csv.X >= export.X || csv.X < 0 || export.X+export.W > 760 {
		t.Fatalf("active submenu didn't open into the pane: CSV %+v, Export %+v", csv, export)
	}
	m.Props["active"] = "logs"
	m.Rev++
	tt.Frame()
	if tt.HasText("CSV") {
		t.Fatal("a changed keyboard cursor left the old branch expanded")
	}
	pin, ok := tt.AccessByRole(ui.RoleMenuItem, "Pin")
	if !ok || !pin.Disabled || pin.Description != "Sign in first" {
		t.Fatalf("disabled menu row: %+v", pin)
	}
	tt.ClickAt(pin.Bounds.X+8, pin.Bounds.Y+8)
	tt.Move(export.X+8, export.Y+8)
	tt.Frame()
	if !tt.HasText("CSV") {
		t.Fatal("pointing at Export didn't open its submenu")
	}
	tspMenuPress(t, tt, "Export")
	tspMenuPress(t, tt, "CSV")
	want := []map[string]any{
		{"ev": "action", "sf": "s1", "id": "m", "act": "csv"},
		{"ev": "toggle", "sf": "s1", "id": "m", "open": false},
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Errorf("disabled, parent and child clicks: got %v; want %v", got, want)
	}
}

func TestTSPMenuInertAndReplaced(t *testing.T) {
	m := &rex.TSPNode{ID: "m", Kind: "menu", Props: map[string]any{"text": "Deploy", "open": true, "items": tspDeployment()}}
	tt, sf, events := tspMenuTester(t, 20, m)
	r, ok := tt.Find("Deploy")
	if !ok || !tt.HasText("Open logs") {
		t.Fatal("program-opened menu missing")
	}
	for _, off := range []string{"disabled", "quiet", "kept"} {
		m.Props["disabled"] = off == "disabled"
		m.Rev++
		sf.NoListen, sf.Closed = off == "quiet", off == "kept"
		tt.Frame()
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		tt.Frame()
		if tt.HasText("Open logs") {
			t.Errorf("%s trigger opened", off)
		}
	}
	if got := events(); len(got) != 0 {
		t.Errorf("inert menu sent %v", got)
	}
	// A different node generation can have the same ID and revision.
	var state tspMenuState
	state.hear(m)
	state.items[2].checked = true
	state.path[0] = "export"
	state.hear(&rex.TSPNode{ID: m.ID, Kind: m.Kind, Rev: m.Rev, Props: map[string]any{"items": tspDeployment()}})
	if state.open || state.path[0] != "" || state.items[2].checked {
		t.Error("a replacement inherited the previous menu's open branch or mark")
	}
}

func TestTSPButtonGroups(t *testing.T) {
	group := &rex.TSPNode{ID: "split", Kind: "buttons", Props: map[string]any{
		"label": "Review", "variant": "split", "size": "sm", "actions": map[string]any{"click": "wrapper"},
	}, Children: []*rex.TSPNode{
		{ID: "apply", Kind: "button", Props: map[string]any{"text": "Refine", "variant": "primary", "keys": []any{"enter"}, "size": "md", "actions": map[string]any{"click": "refine"}}},
		{ID: "more", Kind: "menu", Props: map[string]any{"icon": "chev", "trigger": "primary", "title": "Options", "items": []any{"save"}, "actions": map[string]any{"click": "wrong"}}},
	}}
	bar := &rex.TSPNode{ID: "bar", Kind: "buttons", Props: map[string]any{"variant": "toolbar", "label": "Tools"}, Children: []*rex.TSPNode{
		{ID: "toggle", Kind: "button", Props: map[string]any{"icon": "pin", "aria": "Keep", "on": true, "size": "sm"}},
		{ID: "gone", Kind: "button", Props: map[string]any{"text": "Hidden", "hidden": true}},
	}}
	next := &rex.TSPNode{ID: "next", Kind: "button", Props: map[string]any{"text": "Next", "size": "sm"}}
	tt, _, events := tspMenuTester(t, 20, group, bar, next)
	for _, b := range []struct {
		name string
		role ui.Role
		h    float32
	}{{"Refine", ui.RoleButton, 22}, {"Options", ui.RoleMenuButton, 22}, {"Keep", ui.RoleToggleButton, 28}, {"Next", ui.RoleButton, 22}} {
		if r, ok := tt.AccessByRole(b.role, b.name); !ok || r.Bounds.H != b.h || r.Checked != (b.name == "Keep") {
			t.Errorf("%s: want height %g, got %+v", b.name, b.h, r)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleToolbar, "Tools"); !ok || tt.HasText("Hidden") {
		t.Error("toolbar missing or drew its hidden child")
	}
	tspMenuPress(t, tt, "Options")
	tspMenuPress(t, tt, "Save")
	tspMenuPress(t, tt, "Refine")
	tspMenuPress(t, tt, "Keep")
	want := []map[string]any{
		{"ev": "toggle", "sf": "s1", "id": "more", "open": true},
		{"ev": "action", "sf": "s1", "id": "more", "act": "save"},
		{"ev": "toggle", "sf": "s1", "id": "more", "open": false},
		{"ev": "action", "sf": "s1", "id": "apply", "act": "refine"},
		{"ev": "action", "sf": "s1", "id": "toggle", "act": "click"},
	}
	if got := events(); !reflect.DeepEqual(got, want) {
		t.Errorf("split trigger, primary and default clicks: got %v; want %v", got, want)
	}
}

func TestTSPButtonDisabled(t *testing.T) {
	actions := map[string]any{"click": "run", "menu": []any{"other"}}
	group := &rex.TSPNode{ID: "group", Kind: "buttons", Children: []*rex.TSPNode{
		{ID: "blocked", Kind: "button", Props: map[string]any{"text": "Blocked", "actions": actions, "title": "Run", "disabled": "No access"}},
		{ID: "busy", Kind: "button", Props: map[string]any{"text": "Running", "actions": actions, "busy": true}},
		{ID: "disabled", Kind: "button", Props: map[string]any{"text": "Offline", "actions": actions, "disabled": true}},
	}}
	tt, _, events := tspMenuTester(t, 20, group)
	for _, name := range []string{"Blocked", "Running", "Offline"} {
		b, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok || !b.Disabled || b.Busy != (name == "Running") || name == "Blocked" && b.Description != "No access" {
			t.Fatalf("disabled button %s: %+v", name, b)
		}
		x, y := b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2
		tt.ClickAt(x, y)
		tt.RightClickAt(x, y)
		tt.Frame()
		if items := tt.Menu(); len(items) > 0 {
			t.Errorf("%s offered context actions %v", name, items)
		}
	}
	if got := events(); len(got) != 0 {
		t.Errorf("inert buttons sent %v", got)
	}
}
