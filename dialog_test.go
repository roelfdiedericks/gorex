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
		formDialog(c, k, &open, 560, dialogHeading{"server", "Add a host", c.Theme().Accent}, func() {
			formGroup(c, k, "Connection", func() {
				formRow(c, k, "Destination", func() {
					ui.TextInput(c, &dest).FillWidth().Label("destination field")
				})
			})
		}, func() {
			ui.Button(c, "Cancel")
			ui.Button(c, "Save")
			ui.PrimaryButton(c, "Save and Connect")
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

	t.Run("short", func(t *testing.T) {
		a := &App{hostForm: &hostForm{}}
		tt := ui.NewTester(func(c *ui.Context) { a.hostDialog(c, colorsOf(c)) }, 720, 350)
		tt.Frame()
		save, ok := tt.Find("Save and Connect")
		if !ok || save.H == 0 || save.Y+save.H > 350 {
			t.Fatalf("the action is clipped: %v", save)
		}
		tt.Move(350, 230)
		tt.Scroll(350, 230, 0, 900)
		tt.Frame()
		if r, _ := tt.Find("Forward SSH agent"); r.H == 0 || r.Y+r.H > save.Y {
			t.Errorf("the last control is not reachable above the actions: %v", r)
		}
		if r, _ := tt.Find("Save and Connect"); r.Y != save.Y {
			t.Errorf("scrolling moved the actions from %v to %v", save, r)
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

// Protected imports add enough fields to overrun a small phone window.
// Reaching the passphrase must not push Cancel or Import off the sheet.
func TestDialogProtectedImport(t *testing.T) {
	a := &App{keyForm: &keyForm{kind: "import"}}
	a.keyForm.check.Protected = true
	tt := ui.NewTester(func(c *ui.Context) { a.keyDialog(c, colorsOf(c)) }, 360, 480)
	tt.Frame()
	tt.Move(30, 96)
	tt.Scroll(30, 96, 0, 900)
	tt.Frame()
	pass, ok := tt.Find("Passphrase")
	if !ok || pass.H == 0 {
		t.Fatal("can't reach the passphrase")
	}
	for _, label := range []string{"Cancel", "Import Key"} {
		if r, ok := tt.Find(label); !ok || r.H == 0 || r.Y < pass.Y+pass.H || r.Y+r.H > 480 || r.X+r.W > 360 {
			t.Errorf("%s is not visible below the passphrase: %v", label, r)
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.keyForm != nil {
		t.Error("Escape did not dismiss the import")
	}
}
