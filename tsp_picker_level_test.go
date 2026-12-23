package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPickerLevelScrub(t *testing.T) {
	a := &App{eff: builtin, reduceMotion: true}
	level := map[string]any{
		"label": "Thinking", "icon": "brain", "value": "low", "detail": "provider/model",
		"steps": []any{
			map[string]any{"id": "off"}, map[string]any{"id": "low"}, map[string]any{"id": "max", "label": "Highest"},
		},
	}
	var sent []string
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspPickerLevel(c, colorsOf(c), level, func(act, value string) {
			sent = append(sent, act+":"+value)
		})
	}, 340, 60)
	tt.Frame()
	r, ok := tt.Find("Thinking")
	if !ok {
		t.Fatal("no thinking slider")
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	// Press through the chip and drag beyond the track. A lost press
	// must undo the preview, even after crossing several steps.
	tt.Press(x, y)
	tt.Move(r.X-2, y)
	tt.Frame()
	if !tt.HasText("off") || len(sent) != 0 {
		t.Fatalf("preview: %v, sent %v", tt.Texts(), sent)
	}
	tt.CancelPress()
	tt.Frame()
	if !tt.HasText("low") || len(sent) != 0 {
		t.Fatalf("canceled: %v, sent %v", tt.Texts(), sent)
	}
	tt.ClickAt(x, y)
	tt.Press(r.X+10, y)
	tt.Move(r.X+r.W+2, y)
	tt.Frame()
	if !tt.HasText("highest") || len(sent) != 0 {
		t.Fatalf("before release: %v, sent %v", tt.Texts(), sent)
	}
	tt.Release(r.X+r.W+2, y)
	tt.Frame()
	if !slices.Equal(sent, []string{"level:max"}) {
		t.Fatalf("release sent %v", sent)
	}
	// An update freezing the slider during a drag cancels that drag.
	level["value"] = "max"
	tt.Frame()
	tt.Press(x, y)
	tt.Frame()
	level["disabled"] = "This model has fixed effort"
	tt.Frame()
	tt.Release(x, y)
	tt.ClickAt(r.X+10, y)
	tt.Frame()
	if !tt.HasText("highest") || !slices.Equal(sent, []string{"level:max"}) {
		t.Fatalf("frozen: %v, sent %v", tt.Texts(), sent)
	}
}
