package main

import (
	"encoding/json"
	"math"
	"testing"

	"gorex/internal/rex"
)

// Decode props as the mirror does, including epoch timestamps well above
// float32's precision and nested command/target objects.
func tapeModelNode(t *testing.T, data string) *rex.TSPNode {
	t.Helper()
	n := new(rex.TSPNode)
	if err := json.Unmarshal([]byte(data), n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTSPTapeModelLaneCache(t *testing.T) {
	n := tapeModelNode(t, `{"p":{"start":1790700024000,"now":1790700720001,"follow":true},"c":[
		{"id":"a","p":{"role":"omp.tape.lane","ref":"UxCharts","name":"Charts","kind":"agent","status":"failed","meta":"4m"},"c":[
			{"p":{"role":"omp.tape.span","t0":1790700120000,"t1":1790700240000,"state":"err","label":"Edit cpu.rs","tool":"edit","target":{"kind":"file","value":"cpu.rs","line":652}}}
		]},
		{"id":"b","p":{"role":"omp.tape.lane","ref":"bg_4","kind":"job","status":"running"},"c":[
			{"p":{"role":"omp.tape.span","t0":1790700540000,"state":"run","label":"Check","tool":"bash"},"c":[
				{"p":{"role":"omp.tape.cmd","t0":1790700540100,"t1":1790700540123,"state":"ok","label":"rg","runs":8}},
				{"p":{"role":"omp.tape.cmd","t0":1790700540201,"state":"run","label":"cargo check"}}
			]}
		]}
	]}`)
	var m tapeModel
	m.sync(n)
	if len(m.lanes) != 2 || m.selected != 0 || m.start != 1790700024000 || m.cursor != 1790700720001 || !m.follow {
		t.Fatalf("initial model: %+v", m)
	}
	a, b := m.lanes[0], m.lanes[1]
	if a.ref != "UxCharts" || a.name != "Charts" || a.status != "failed" || a.kind != "agent" || a.meta != "4m" {
		t.Fatalf("agent: %+v", a)
	}
	s := a.spans[0]
	if s.targetKind != "file" || s.targetValue != "cpu.rs" || s.targetLine != 652 || s.tool != "edit" || s.state != "err" || s.label != "Edit cpu.rs" {
		t.Fatalf("step: %+v", s)
	}
	cmds := b.spans[0].commands
	if len(cmds) != 2 || cmds[0].runs != 8 || cmds[0].t1 != 1790700540123 || cmds[1].runs != 1 || cmds[1].label != "cargo check" || cmds[1].t1 != 0 {
		t.Fatalf("command breakdown: %+v", cmds)
	}
	m.pick(1)
	n.Props["now"] = 1790700720503.0
	n.Rev++
	m.sync(n)
	if m.lanes[0] != a || m.lanes[1] != b || m.cursor != 1790700720503 || m.indexAt(m.cursor) != 0 {
		t.Fatal("clock tick lost lane state or froze the open span")
	}
	job := n.Children[1]
	job.Children[0].Props["t1"] = m.now
	job.Children[0].Props["state"] = "ok"
	job.Rev++
	n.Children[0], n.Children[1] = job, n.Children[0]
	n.Rev++
	m.sync(n)
	if m.selected != 0 || m.lanes[1] != a || m.lanes[0].open || m.lanes[0].spans[0].t1 != m.now || m.lanes[0].spans[0].state != "ok" {
		t.Fatal("selected job lost on reorder or open step did not close")
	}
	// Reuse an ID and a revision, not the node identity.
	n.Children[0] = tapeModelNode(t, `{"id":"b","p":{"role":"omp.tape.lane","ref":"other"}}`)
	n.Children[0].Rev = job.Rev
	n.Children[0], n.Children[1] = n.Children[1], n.Children[0]
	n.Rev++
	m.sync(n)
	if m.selected != 0 || m.lanes[0] != a || m.lanes[1].ref != "other" || m.cache[job] != nil {
		t.Fatal("removed selection must fall back to first remaining lane without reusing the old job")
	}
	n.Children = nil
	n.Rev++
	m.sync(n)
	m.pick(0)
	if m.selected != -1 || m.indexAt(m.now) != -1 || len(m.cache) != 0 {
		t.Fatal("empty tape retained an actionable step")
	}
}

func TestTSPTapeModelInvalidIntervals(t *testing.T) {
	n := tapeModelNode(t, `{"c":[
		{"p":{"role":"omp.tape.lane","hidden":true}},
		{"p":{"role":"omp.tape.lane","ref":"a"},"c":[
			{"p":{"role":"omp.tape.span","t1":15}},
			{"p":{"role":"omp.tape.span","t0":8,"t1":7}},
			{"p":{"role":"omp.tape.span","t0":8,"t1":"broken"}},
			{"p":{"role":"omp.tape.span","t0":8,"hidden":true}},
			{"p":{"role":"omp.tape.cmd","t0":8}},
			{"p":{"role":"omp.tape.span","t0":10,"t1":20,"target":{"kind":"unknown","value":"ignored"}},"c":[
				{"p":{"role":"omp.tape.cmd","t0":14,"t1":13}},
				{"p":{"role":"omp.tape.cmd","t0":14,"hidden":true}},
				{"p":{"role":"omp.tape.cmd","t0":15,"t1":18,"runs":-3}}
			]}
		]}
	]}`)
	var m tapeModel
	m.sync(n)
	if len(m.lanes) != 1 || len(m.lanes[0].spans) != 1 || m.start != 10 || m.now != 20 {
		t.Fatal("hidden or malformed interval influenced the extent")
	}
	s := m.lanes[0].spans[0]
	if s.targetKind != "" || s.targetValue != "" || len(s.commands) != 1 || s.commands[0].t0 != 15 || s.commands[0].runs != 1 {
		t.Fatalf("bad target or command reached the step: %+v", s)
	}
	m.sync(tapeModelNode(t, `{"p":{"now":42,"start":100}}`))
	m.zoom(2, 0.5)
	m.pan(-1)
	if m.start != 42 || m.at(0) != 42 || m.x(42) != 1 || m.overviewAt(1) != 42 || m.overview(42) != 1 {
		t.Fatal("zero-duration tape must have a well-defined live edge")
	}
}

func TestTSPTapeModelMoment(t *testing.T) {
	var m tapeModel
	m.sync(tapeModelNode(t, `{"p":{"start":0,"now":10000},"c":[{"p":{"role":"omp.tape.lane","ref":"a"},"c":[
		{"p":{"role":"omp.tape.span","t0":1000,"t1":5000}},
		{"p":{"role":"omp.tape.span","t0":1500,"t1":2000}},
		{"p":{"role":"omp.tape.span","t0":6000,"t1":7000}},
		{"p":{"role":"omp.tape.span","t0":7000}}
	]}]}`))
	for ms, want := range map[float64]int{999: -1, 1000: 0, 1500: 1, 2000: 1, 2001: 0, 5800: 0, 6999: 2, 7000: 3, 10000: 3} {
		if got := m.indexAt(ms); got != want {
			t.Errorf("moment at %v = %d, want %d", ms, got, want)
		}
	}
	m.step(-1)
	if m.cursor != 6000 || m.follow {
		t.Fatal("previous step did not pause at its start")
	}
	m.seek(m.start)
	m.step(1)
	if m.cursor != 1000 {
		t.Fatal("next from before any step should reach the first")
	}
}

func TestTSPTapeModelFolds(t *testing.T) {
	var m tapeModel
	// 10 min busy, 120 min idle, 60 min busy (including thinking), then
	// 840 min idle. Each idle gap folds to a 2 min bridge, longest first.
	m.sync(tapeModelNode(t, `{"p":{"start":0,"now":61800000},"c":[
		{"p":{"role":"omp.tape.lane","ref":"b"},"c":[
			{"p":{"role":"omp.tape.span","t0":7800000,"t1":7900000}},
			{"p":{"role":"omp.tape.span","t0":11300000,"t1":11400000}}
		]},
		{"p":{"role":"omp.tape.lane","ref":"a"},"c":[{"p":{"role":"omp.tape.span","t0":0,"t1":480000}}]},
		{"p":{"role":"omp.tape.lane","ref":"c"},"c":[{"p":{"role":"omp.tape.span","t0":120000,"t1":600000}}]}
	]}`))
	if len(m.folds) != 2 || m.overview(600000) != 10.0/74 || m.overview(7800000) != 12.0/74 || m.overview(11400000) != 72.0/74 {
		t.Fatalf("unexpected fleet idle folds: %+v", m.folds)
	}
	for _, ms := range []float64{0, 599999, 600000, 4200001, 7800000, 7800001, 10500000, 11400000, 44000000, m.now} {
		if got := m.overviewAt(m.overview(ms)); math.Abs(ms-got) > 1e-5 {
			t.Errorf("overview round trip %v -> %v", ms, got)
		}
	}
	m.move(-1)
	if m.cursor != 11400000 || m.follow {
		t.Fatal("left did not cross the tail gap")
	}
	m.move(1)
	if m.cursor != m.now || !m.follow {
		t.Fatal("right did not resume across the tail gap")
	}
	anchor := m.overview(4200001)
	m.zoom(4, anchor)
	if math.Abs(m.at(anchor)-4200001) > 1e-5 || m.x(m.start) >= 0 || m.x(m.now) <= 1 {
		t.Fatal("zoom displaced the anchor or clamped off-screen positions")
	}
	for _, x := range []float64{0, 0.1, anchor, 0.6, 1} {
		if got := m.x(m.at(x)); math.Abs(got-x) > 1e-9 {
			t.Errorf("zoomed round trip %v -> %v", x, got)
		}
	}
	if m.at(-1) != m.at(0) || m.at(1.5) != m.at(1) {
		t.Fatal("dragging outside the track must clamp to its visible edges")
	}
	m.focus(&m.lanes[0].spans[0])
	if m.at(0) >= 7800000 || m.at(1) <= 7900000 || m.at(1) >= 11300000 || m.indexAt(m.cursor) != 0 {
		t.Fatal("focus should frame the step with padding and reveal its cursor")
	}
	m.fit()
	if m.at(0) != 0 || m.at(1) != m.now {
		t.Fatal("fit lost the domain")
	}
}

func TestTSPTapeModelFollow(t *testing.T) {
	n := tapeModelNode(t, `{"p":{"start":1790700000000,"now":1790700600000,"follow":true}}`)
	var m tapeModel
	m.sync(n)
	m.zoom(2, 1)
	n.Props["now"] = 1790700600001.0
	n.Rev++
	m.sync(n)
	if !m.follow || m.cursor != 1790700600001 || m.at(1) != m.cursor || m.at(0) != m.cursor-300000 {
		t.Fatal("zoom at live edge must advance with the exact wire clock")
	}
	m.pan(-0.5)
	if m.follow || m.at(1) != m.now-150000 || m.cursor != m.at(1) {
		t.Fatal("pan away should pause and keep the cursor visible")
	}
	m.pan(0.5)
	if !m.follow || m.cursor != m.now {
		t.Fatal("pan back lost the live edge")
	}
	m.seek(1790700123456)
	lo, hi := m.at(0), m.at(1)
	n.Props["now"] = 1790700610000.0
	n.Rev++
	m.sync(n)
	if m.follow || m.cursor != 1790700123456 || m.at(0) != lo || m.at(1) != hi || m.x(m.cursor) < 0 || m.x(m.cursor) > 1 {
		t.Fatal("clock tick undid paused navigation")
	}
	m.seek(m.now)
	if !m.follow || m.at(1) != m.now {
		t.Fatal("End did not restore the live window")
	}
	n.Props["follow"] = false
	n.Rev++
	m.sync(n)
	m.seek(m.start)
	n.Props["follow"] = true
	n.Rev++
	m.sync(n)
	if !m.follow || m.cursor != m.now || m.at(1) != m.now {
		t.Fatal("a new program request to follow was ignored")
	}
}
