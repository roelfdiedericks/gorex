package main

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"gorex/internal/rex"
)

// The wire clock and cursor are absolute milliseconds. The window is in
// virtual milliseconds from start: only the idle bridges change the scale.
type tapeModel struct {
	node               *rex.TSPNode
	rev                uint64
	start, now, cursor float64
	follow, wireFollow bool
	lanes              []*tapeLane
	selected           int
	cache              map[*rex.TSPNode]*tapeLane

	busy                []tapeInterval
	folds               []tapeFold
	length, left, width float64
}

type tapeLane struct {
	ref, name, kind, status, meta string
	spans                         []tapeSpan
	rev, seen                     uint64
	first, last                   float64
	open                          bool
}

type tapeSpan struct {
	t0, t1                  float64 // t1 is zero until the program closes the span
	state, label, tool      string
	targetKind, targetValue string
	targetLine              int
	commands                []tapeSpan
	runs                    int
}

type tapeInterval struct{ t0, t1 float64 }
type tapeFold struct{ t0, t1, u0, u1 float64 }

func tapeMS(n *rex.TSPNode, key string) (float64, bool) {
	ms, ok := workNum(n, key)
	return ms, ok && ms >= 0 && ms < 1<<53
}

// Both span and command rows carry an interval. A bad end isn't an open end.
func tapeReadSpan(n *rex.TSPNode, role string) (tapeSpan, bool) {
	var s tapeSpan
	if workStr(n, "role") != role || workFlag(n, "hidden") {
		return s, false
	}
	var ok bool
	if s.t0, ok = tapeMS(n, "t0"); !ok {
		return s, false
	}
	if _, present := n.Props["t1"]; present {
		if s.t1, ok = tapeMS(n, "t1"); !ok || s.t1 < s.t0 {
			return s, false
		}
	}
	s.label, s.state = workStr(n, "label"), workStr(n, "state")
	if s.state != "ok" && s.state != "err" {
		s.state = "run"
	}
	if role == "omp.tape.cmd" {
		s.runs = 1
		if r, ok := workNum(n, "runs"); ok && r >= 1 && r <= math.MaxInt32 && math.Trunc(r) == r {
			s.runs = int(r)
		}
		return s, true
	}
	s.tool = workStr(n, "tool")
	target, _ := n.Props["target"].(map[string]any)
	kind, _ := target["kind"].(string)
	if value, _ := target["value"].(string); value != "" {
		switch kind {
		case "file", "agent", "job", "url":
			s.targetKind, s.targetValue = kind, value
		}
		if line, _ := target["line"].(float64); kind == "file" && line >= 1 && line <= math.MaxInt32 && math.Trunc(line) == line {
			s.targetLine = int(line)
		}
	}
	for _, c := range n.Children {
		if cmd, ok := tapeReadSpan(c, "omp.tape.cmd"); ok {
			s.commands = append(s.commands, cmd)
		}
	}
	return s, true
}

func tapeReadLane(n *rex.TSPNode) *tapeLane {
	l := &tapeLane{
		ref: cmp.Or(workStr(n, "ref"), n.ID), name: workStr(n, "name"),
		kind: workStr(n, "kind"), status: workStr(n, "status"), meta: workStr(n, "meta"),
		rev: n.Rev, spans: make([]tapeSpan, 0, len(n.Children)),
	}
	if l.name == "" {
		l.name = l.ref
	}
	for _, child := range n.Children {
		s, ok := tapeReadSpan(child, "omp.tape.span")
		if !ok {
			continue
		}
		if len(l.spans) == 0 || s.t0 < l.first {
			l.first = s.t0
		}
		l.last = max(l.last, s.t0, s.t1)
		l.open = l.open || s.t1 == 0
		l.spans = append(l.spans, s)
	}
	return l
}

// sync retains the lane data, not just its place in the list: a clock tick
// alone doesn't reparse steps or bake the old live edge into open intervals.
func (m *tapeModel) sync(n *rex.TSPNode) {
	fresh := m.node != n || m.cache == nil
	if fresh {
		*m = tapeModel{node: n, selected: -1, cache: make(map[*rex.TSPNode]*tapeLane)}
	} else if m.rev == n.Rev {
		return
	}
	// Save a zoomed window in real time in case a fold comes or goes.
	fit := m.width == m.length
	lo, hi := m.at(0), m.at(1)
	ref := ""
	if m.selected >= 0 {
		ref = m.lanes[m.selected].ref
	}
	m.selected = -1
	m.rev = n.Rev
	clear(m.lanes)
	m.lanes = m.lanes[:0]
	first, last := math.Inf(1), 0.0
	for _, c := range n.Children {
		if workStr(c, "role") != "omp.tape.lane" || workFlag(c, "hidden") {
			continue
		}
		l := m.cache[c]
		if l == nil || l.rev != c.Rev {
			l = tapeReadLane(c)
			m.cache[c] = l
		}
		l.seen = m.rev
		if len(l.spans) != 0 {
			first, last = min(first, l.first), max(last, l.last)
		}
		if m.selected < 0 || l.ref == ref {
			m.selected = len(m.lanes)
		}
		m.lanes = append(m.lanes, l)
	}
	for c, l := range m.cache {
		if l.seen != m.rev {
			delete(m.cache, c)
		}
	}
	if now, ok := tapeMS(n, "now"); ok {
		last = now
	}
	if start, ok := tapeMS(n, "start"); ok {
		first = start
	}
	m.start, m.now = min(first, last), last
	m.axis()
	// A repeated follow prop is not a request to undo local navigation.
	follow, present := n.Props["follow"].(bool)
	follow = !present || follow
	if fresh || follow != m.wireFollow {
		m.follow, m.wireFollow = follow, follow
	}
	if fresh || m.follow {
		m.cursor = m.now
	} else {
		m.cursor = min(max(m.cursor, m.start), m.now)
	}
	switch {
	case fit:
		m.fit()
	case m.follow:
		m.window(m.length-m.width, m.width)
	default:
		a := m.virtual(lo)
		m.window(a, m.virtual(hi)-a)
		m.reveal()
	}
}

// As in Tern, an agent is busy between its first and last steps (including
// thinking time). Only gaps across the entire fleet can become bridges.
func (m *tapeModel) axis() {
	m.busy = m.busy[:0]
	for _, l := range m.lanes {
		if len(l.spans) == 0 {
			continue
		}
		end := l.last
		if l.open {
			end = m.now
		}
		m.busy = append(m.busy, tapeInterval{min(l.first, m.now), min(end, m.now)})
	}
	slices.SortFunc(m.busy, func(a, b tapeInterval) int { return cmp.Compare(a.t0, b.t0) })
	m.folds = m.folds[:0]
	at := m.start
	gap := func(to float64) {
		if to-at >= 600_000 {
			m.folds = append(m.folds, tapeFold{t0: at, t1: to})
		}
	}
	for _, b := range m.busy {
		gap(b.t0)
		at = max(at, b.t1)
	}
	if len(m.busy) > 0 {
		gap(m.now)
	}
	// Fold longest first, only while a gap exceeds 20% of the remaining
	// timeline and there will still be some unfolded time to show.
	slices.SortFunc(m.folds, func(a, b tapeFold) int { return cmp.Compare(b.t1-b.t0, a.t1-a.t0) })
	rest := m.now - m.start
	for i, f := range m.folds {
		d := f.t1 - f.t0
		if d <= rest/5 || d >= rest {
			m.folds = m.folds[:i]
			break
		}
		rest -= d
	}
	slices.SortFunc(m.folds, func(a, b tapeFold) int { return cmp.Compare(a.t0, b.t0) })
	t, u := m.start, 0.0
	for i := range m.folds {
		f := &m.folds[i]
		f.u0 = u + (f.t0 - t)
		f.u1 = f.u0 + min(max((f.t1-f.t0)/40, 10_000), 120_000)
		t, u = f.t1, f.u1
	}
	m.length = u + (m.now - t)
}

// Between bridges the scale is 1:1. Interpolate inside a bridge so a hit
// there still has an unambiguous time, even when zoomed in.
func (m *tapeModel) virtual(ms float64) float64 {
	ms = min(max(ms, m.start), m.now)
	i := sort.Search(len(m.folds), func(i int) bool { return m.folds[i].t0 > ms })
	if i == 0 {
		return ms - m.start
	}
	f := m.folds[i-1]
	if ms >= f.t1 {
		return f.u1 + (ms - f.t1)
	}
	return f.u0 + (ms-f.t0)/(f.t1-f.t0)*(f.u1-f.u0)
}

func (m *tapeModel) realTime(u float64) float64 {
	if u >= m.length {
		return m.now
	}
	i := sort.Search(len(m.folds), func(i int) bool { return m.folds[i].u0 > u })
	if i == 0 {
		return m.start + u
	}
	f := m.folds[i-1]
	if u >= f.u1 {
		return f.t1 + (u - f.u1)
	}
	return f.t0 + (u-f.u0)/(f.u1-f.u0)*(f.t1-f.t0)
}

func (m *tapeModel) x(ms float64) float64 {
	if m.width == 0 {
		return 1
	}
	return (m.virtual(ms) - m.left) / m.width
}

func (m *tapeModel) at(fraction float64) float64 {
	if fraction >= 1 && m.left == m.length-m.width {
		return m.now
	}
	return m.realTime(m.left + min(max(fraction, 0), 1)*m.width)
}

func (m *tapeModel) overview(ms float64) float64 {
	if m.length == 0 {
		return 1
	}
	return m.virtual(ms) / m.length
}

func (m *tapeModel) overviewAt(fraction float64) float64 {
	return m.realTime(min(max(fraction, 0), 1) * m.length)
}

func (m *tapeModel) pick(index int) {
	m.selected = min(max(index, 0), len(m.lanes)-1)
}

// The inspector prefers the latest-started covering step, then the last
// to finish. At a shared edge the new step wins, not the one that ended.
func (m *tapeModel) indexAt(ms float64) int {
	if m.selected < 0 {
		return -1
	}
	spans := m.lanes[m.selected].spans
	current, previous := -1, -1
	for i := range spans {
		s := &spans[i]
		if s.t0 > ms {
			break // omp emits spans oldest first
		}
		if s.t1 == 0 || s.t1 >= ms {
			current = i
		} else if previous < 0 || s.t1 >= spans[previous].t1 {
			previous = i
		}
	}
	if current >= 0 {
		return current
	}
	return previous
}

func (m *tapeModel) seek(ms float64) {
	m.cursor = min(max(ms, m.start), m.now)
	m.follow = m.cursor == m.now
	m.reveal()
}

func (m *tapeModel) step(direction int) {
	if m.selected < 0 {
		return
	}
	spans := m.lanes[m.selected].spans
	i := m.indexAt(m.cursor) + direction
	if i >= 0 && i < len(spans) {
		m.seek(spans[i].t0)
	}
}

// Arrows cross a folded gap in one step. At high zoom use a round step
// close to a twelfth of the visible time instead of the usual 30 seconds.
func (m *tapeModel) move(direction int) {
	step := 30_000.0
	if m.width < m.length {
		want := (m.at(1) - m.at(0)) / 12
		for _, ms := range [...]float64{1000, 2000, 5000, 10_000, 15_000} {
			if ms >= want {
				step = ms
				break
			}
		}
	}
	to := m.cursor + float64(direction)*step
	for _, f := range m.folds {
		if f.t0 < to && to < f.t1 {
			if direction < 0 {
				to = f.t0
			} else {
				to = f.t1
			}
			break
		}
	}
	m.seek(to)
}

const tapeMinView = 5000 // virtual milliseconds

func (m *tapeModel) window(left, width float64) {
	m.width = min(max(width, tapeMinView), m.length)
	m.left = min(max(left, 0), m.length-m.width)
}

func (m *tapeModel) reveal() {
	// Compare in wire time: mapping a viewport edge to epoch ms and back
	// can round just outside it, which must not recenter a drag or zoom.
	if m.cursor < m.at(0) || m.cursor > m.at(1) {
		m.window(m.virtual(m.cursor)-m.width/2, m.width)
	}
}

func (m *tapeModel) fit() { m.window(0, m.length) }

func (m *tapeModel) zoom(factor, at float64) {
	if factor <= 0 {
		return
	}
	at = min(max(at, 0), 1)
	width := min(max(m.width/factor, tapeMinView), m.length)
	m.window(m.left+(m.width-width)*at, width)
	m.keepCursor()
}

func (m *tapeModel) pan(delta float64) {
	left := min(max(m.left+m.width*delta, 0), m.length-m.width)
	if left == m.left {
		return
	}
	right := m.cursor == m.at(1)
	m.left = left
	if right {
		m.cursor = m.at(1)
		m.follow = m.cursor == m.now
	} else {
		m.keepCursor()
	}
}

// Moving the window should neither lose the cursor nor dislodge a moment
// still visible. At an edge, the cursor travels with the window instead.
func (m *tapeModel) keepCursor() {
	if lo := m.at(0); m.cursor < lo {
		m.cursor, m.follow = lo, false
	} else if hi := m.at(1); m.cursor > hi {
		m.cursor, m.follow = hi, false
	}
}

func (m *tapeModel) focus(s *tapeSpan) {
	end := s.t1
	if end == 0 {
		end = m.now
	}
	a, b := m.virtual(s.t0), m.virtual(end)
	pad := max((b-a)/10, tapeMinView/2)
	m.window(a-pad, b-a+2*pad)
	if m.cursor < s.t0 || m.cursor > end {
		m.seek(s.t0)
	}
}
