package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// A form dialog fits a phone's width, with its labels above its fields,
// as a sheet at the bottom; on a wide window it is a panel in the middle
// with its labels beside the fields.
func TestDialogNarrowAndWide(t *testing.T) {
	dest := ""
	view := func(c *ui.Context) {
		open := true
		k := &lightColors
		dialog(c, k, &open, 560, 0, func(box ui.Element) {
			box.Padding(18, 20).Gap(12)
			formRow(c, k, "Destination", func() {
				ui.TextInput(c, &dest).FillWidth().Label("destination field")
			})
			dialogButtons(c, func() {
				textButton(c, k, "Cancel")
				textButton(c, k, "Save")
				textButton(c, k, "Save and Connect")
			})
		})
	}

	t.Run("narrow", func(t *testing.T) {
		tt := ui.NewTester(view, 400, 800)
		tt.Image()
		label, _ := tt.Find("Destination")
		field, ok := tt.Find("destination field")
		if !ok {
			t.Fatal("no field")
		}
		save, _ := tt.Find("Save and Connect")
		if save.X < 0 || save.X+save.W > 400 {
			t.Errorf("Save and Connect is at %v..%v, outside the 400-point window", save.X, save.X+save.W)
		}
		if label.Y+label.H > field.Y {
			t.Errorf("the label (y %v..%v) is not above its field (y %v)", label.Y, label.Y+label.H, field.Y)
		}
		if field.W < 300 {
			t.Errorf("the field is %v wide, not the sheet's width", field.W)
		}
		if save.Y+save.H < 700 {
			t.Errorf("the buttons end at y %v: the sheet is not at the bottom", save.Y+save.H)
		}
	})

	t.Run("wide", func(t *testing.T) {
		tt := ui.NewTester(view, 1000, 800)
		tt.Image()
		label, _ := tt.Find("Destination")
		field, _ := tt.Find("destination field")
		if d := field.X - label.X; d < formLabel+formGap-1 || d > formLabel+formGap+1 {
			t.Errorf("the field starts %v after its label, not beside it at %v", d, formLabel+formGap)
		}
		if field.Y > label.Y+label.H {
			t.Errorf("the field (y %v) is under its label, not beside it", field.Y)
		}
		save, _ := tt.Find("Save and Connect")
		if mid := save.Y + save.H/2; mid > 600 {
			t.Errorf("the buttons are at y %v: the panel is not in the middle", mid)
		}
	})
}
