package main

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPTapeActions(t *testing.T) {
	back := map[string]any{"ev": "action", "act": "fleet.tape", "value": "off"}
	open := map[string]any{"ev": "action", "act": "tray.thread", "value": "bg_2"}
	retry := map[string]any{"ev": "action", "act": "tray.retry", "value": "failed"}
	for _, tc := range []struct {
		act, ref string
		want     []map[string]any
	}{
		{"fleet.tape", "", []map[string]any{back}},
		{"tray.thread", "bg_2", []map[string]any{open, back}},
		{"tray.retry", "failed", []map[string]any{retry}},
		{"tray.thread", "", nil}, {"tray.retry", "", nil}, {"tray.allow", "job", nil},
	} {
		if got := tapeActs(tc.act, tc.ref); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s %s: %v", tc.act, tc.ref, got)
		}
	}
}

func TestTSPTapeModal(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	n := tapeModelNode(t, `{"id":"tape","k":"col","p":{"role":"omp.tape","start":1000,"now":201000,"follow":true},"c":[
		{"id":"a","k":"col","p":{"role":"omp.tape.lane","ref":"aa","kind":"agent","name":"Editor","status":"failed"},"c":[
			{"id":"e","k":"row","p":{"role":"omp.tape.span","tool":"edit","state":"ok","t0":2000,"t1":24000,"label":"Edit main.go","target":{"kind":"file","value":"main.go"}}},
			{"id":"r","k":"row","p":{"role":"omp.tape.span","tool":"bash","state":"err","t0":45000,"t1":173000,"label":"Run tests","target":{"kind":"job","value":"bg_2"}},"c":[
				{"id":"c1","k":"row","p":{"role":"omp.tape.cmd","label":"go build","t0":47000,"t1":51000,"runs":3,"state":"ok"}},
				{"id":"c2","k":"row","p":{"role":"omp.tape.cmd","label":"go test","t0":54000,"t1":173000,"state":"err"}}]}
		]},
		{"id":"b","k":"col","p":{"role":"omp.tape.lane","ref":"bg_2","name":"Build","kind":"job","status":"running"},"c":[
			{"id":"w","k":"row","p":{"role":"omp.tape.span","t0":80000,"state":"run","label":"Compiling"}}
		]}
	]}`)
	ov := &rex.TSPNode{ID: "sheet", Kind: "overlay", Props: map[string]any{"role": "omp.overlay.tape", "modal": true}, Children: []*rex.TSPNode{n}}
	layer := &rex.TSPNode{ID: "layer", Kind: "col", Children: []*rex.TSPNode{ov}}
	sf := &rex.Surface{ID: "s", Image: 8, Root: &rex.TSPNode{ID: "s", Children: []*rex.TSPNode{layer}}}
	events := tspTestEvents(a, p, sf)
	p.hostBounds = ui.Rect{W: 950, H: 620}
	p.sweepTSPViews()
	var behind int
	tt := ui.NewTester(func(c *ui.Context) {
		if c.Shortcut(0, ui.KeyEscape) {
			behind++
		}
		ui.Box(c).Fill().Children(func() {
			ui.Box(c.Key("terminal")).Fill().Focusable().AutoFocus().HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputText {
					behind++
				}
				return false
			})
			a.tspOverlays = layer.Children
			a.surfaceOverlays(c, a.k, a.tab(), p, sf)
		})
	}, 950, 620)
	tt.Frame()
	m := p.tspTapes[tspViewKey{sf.ID, sf.Image, n.ID}]
	if m == nil || !tt.HasText("1 failed") || !tt.HasText("Retry") || !tt.HasText("×3") || !tt.HasText("go test") {
		t.Fatalf("missing lane, failure or commands: %v", tt.Texts())
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	key := func(k ui.Key) { tt.Key(0, k); tt.Frame() }
	click("Edit main.go")
	if m.follow || !tt.HasText("Open file") || m.cursor != 2000 {
		t.Fatalf("wrong step at %v: %v", m.cursor, tt.Texts())
	}
	key(ui.KeyPeriod)
	if m.cursor != 45000 || !tt.HasText("Open job") {
		t.Fatalf("next span: %v %v", m.cursor, tt.Texts())
	}
	key(ui.KeyComma)
	key(ui.KeyF)
	if m.cursor != 2000 || m.width >= m.length {
		t.Fatal("focus did not frame the previous step")
	}
	key(ui.Key0)
	key(ui.KeyDown)
	if m.width != m.length || m.selected != 1 || tt.HasText("Retry") || !tt.HasText("Open job output") {
		t.Fatal("fit or lane change retained failed lane controls")
	}
	key(ui.KeyEnd)
	if !m.follow || m.cursor != 201000 {
		t.Fatal("End did not resume follow")
	}
	for _, k := range []ui.Key{ui.KeyHome, ui.KeyRight, ui.KeyW, ui.KeyD, ui.KeyA, ui.KeyS, ui.KeyEqual, ui.KeyMinus, ui.KeyLeft, ui.Key0} {
		key(k)
	}
	if m.follow || m.cursor == m.now || m.width != m.length {
		t.Fatal("keyboard navigation did not leave the live edge")
	}
	lane, ok := tt.Find("Editor")
	if !ok {
		t.Fatal("missing lane")
	}
	cy := lane.Y + lane.H/2
	tt.ClickAt(580, cy)
	tt.Frame()
	if m.selected != 0 || m.cursor <= 45000 || m.cursor >= 173000 {
		t.Fatalf("track hit selected %d at %v", m.selected, m.cursor)
	}
	tt.Scroll(580, cy, 0, -95)
	tt.Frame()
	left := m.left
	tt.Press(580, cy)
	tt.Move(660, cy)
	tt.Release(660, cy)
	tt.Frame()
	if m.width >= m.length || m.left >= left {
		t.Fatalf("wheel/drag: left %v → %v width %v of %v", left, m.left, m.width, m.length)
	}
	left = m.left
	tt.Scroll(580, cy, 46, 0)
	tt.Frame()
	if m.left <= left {
		t.Fatal("horizontal wheel did not pan")
	}
	click("Follow live")
	tt.Type("x")
	if !m.follow || len(events()) != 0 || behind != 0 {
		t.Fatalf("follow=%v, local navigation leaked: %v, %d behind", m.follow, events(), behind)
	}
	click("Retry")
	click("Open job")
	key(ui.KeyDown)
	key(ui.KeyEnter)
	key(ui.KeyEscape)
	click("Back to Glance")
	want := [][2]string{{"tray.retry", "aa"}, {"tray.thread", "bg_2"}, {"fleet.tape", "off"}, {"tray.thread", "bg_2"}, {"fleet.tape", "off"}, {"fleet.tape", "off"}, {"fleet.tape", "off"}}
	got := events()
	if len(got) != len(want) || behind != 0 {
		t.Fatalf("wire: %v, keys behind: %d", got, behind)
	}
	for i, e := range got {
		if e["sf"] != "s" || e["id"] != "tape" || e["ev"] != "action" || e["act"] != want[i][0] || e["value"] != want[i][1] {
			t.Fatalf("action %d: %v", i, e)
		}
	}
	n.Children = nil
	n.Rev++
	tt.Frame()
	if !tt.HasText("No activity yet") || tt.HasText("Open job output") {
		t.Fatalf("empty Tape: %v", tt.Texts())
	}
	layer.Children = nil
	p.mirror.Reset(&rex.SurfaceSet{})
	p.surfaces = nil
	p.sweepTSPViews()
	if p.tspTapeModal != nil || len(p.tspTapes) != 0 {
		t.Fatal("closed Tape is still capturing input")
	}
}
