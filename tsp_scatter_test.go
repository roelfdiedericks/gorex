package main

import (
	"math"
	"slices"
	"testing"

	"gorex/internal/rex"
)

func TestScatterFrontierTies(t *testing.T) {
	// The same x with a worse y and the same y with a worse x both
	// lose. Two models with identical coordinates must both survive.
	for corner, want := range map[string][]int{
		"up-left":    {1, 2, 3, 5},
		"up-right":   {5},
		"down-left":  {0},
		"down-right": {0, 4},
	} {
		s := tspScatterPlot{dots: []scatterDot{
			{x: 1, y: 0}, {x: 1, y: 2}, {x: 2, y: 3},
			{x: 2, y: 3}, {x: 3, y: 2}, {x: 3, y: 4},
		}}
		s.frontier(corner)
		slices.Sort(s.front)
		if !slices.Equal(s.front, want) {
			t.Errorf("%s: frontier %v, want %v", corner, s.front, want)
		}
	}
}

func TestScatterLogSelection(t *testing.T) {
	var s tspScatterPlot
	s.load(&rex.TSPNode{Props: map[string]any{
		"xLog": true, "selected": "fast", "frontier": "up-left",
		"points": []any{
			map[string]any{"x": 0.0, "y": 4.0, "size": 300.0},
			map[string]any{"x": 0.5, "y": math.NaN()},
			map[string]any{"x": 0.1, "y": 2.0},
			map[string]any{"x": 1.0, "y": 2.0, "size": 30.0, "id": "fast", "label": "Fast"},
			map[string]any{"x": 10.0, "y": 2.0},
		},
	}})
	if len(s.dots) != 3 || s.dots[1].u != 0.5 || s.dots[1].r != 8 || !slices.Equal(s.labels, []int{1}) {
		t.Fatalf("log plot lost its dominated selection or scaled against an invalid point: %+v, labels %v", s.dots, s.labels)
	}
	s.w = 300
	for i := range s.dots {
		d := &s.dots[i]
		d.cx, d.cy = d.u*s.w, d.v*100
	}
	if i := s.hit(150, 50); i != 1 || s.dots[i].id != "fast" {
		t.Fatalf("hover over the middle decade hit point %d", i)
	}
	if i := s.hit(180, 50); i != -1 {
		t.Fatalf("empty space hit point %d", i)
	}
}
