package main

import (
	"log"

	"github.com/egoist/mygo/ui"
)

// A window narrower than narrowWidth, as a phone's, shows a dialog as a
// sheet across its bottom, and a form's labels above their fields; a
// wider one shows a dialog as a panel in its middle, with the labels of
// a form beside the fields.
const narrowWidth = 600

// narrow reports whether the window is narrower than narrowWidth.
func narrow(c *ui.Context) bool {
	w, _ := c.Size()
	return w > 0 && w < narrowWidth
}

// fitWidth is w, or the window's width less a margin at each side when
// that is less: a panel's width on a window too narrow for it.
func fitWidth(c *ui.Context, w float32) float32 {
	if ww, _ := c.Size(); ww > 0 {
		return min(w, ww-16)
	}
	return w
}

// dialog draws a dialog with GoRex's look, while *open, which Escape or a
// click beside it clears. On a wide window it is a panel w wide in the
// middle of the window, and h high when h > 0. On a narrow one it is a
// sheet across the bottom, above the system's bars and the keyboard: as
// high as the window lets it with h > 0, else as high as its content up
// to that, which then scrolls. content draws into box, which takes its
// padding and gap: the panel, or the column that scrolls in it.
func dialog(c *ui.Context, k *colors, open *bool, w, h float32, content func(box ui.Element)) {
	ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		// Temporary, for the Settings sheet closing by itself on macOS:
		// says what closed a dialog. Remove once the cause is known.
		if panel.Dismissed() {
			how := "Escape"
			if backdrop.Clicked() {
				how = "a click beside it, or Enter or Space on the backdrop"
			}
			log.Printf("dialog %.0fx%.0f: closed by %s", w, h, how)
		}
		backdrop.Background(k.backdrop)
		panel.Background(k.panel).Border(1, k.panelBorder).Shadow(0, 24, 60, -8, ui.RGBA(0, 0, 0, 0.28)).Clip()
		if !narrow(c) {
			panel.Width(w).Radius(16)
			if h > 0 {
				panel.Height(h)
			}
			content(panel)
			return
		}
		top, _, bottom, _ := c.SafeArea()
		_, wh := c.Size()
		room := max(wh-top-bottom-24, 120)
		backdrop.Justify(ui.End).Padding(top+24, 0, bottom, 0)
		panel.FillWidth().Radius(16, 16, 0, 0).BorderWidth(1, 0, 0, 0)
		if h > 0 {
			panel.Height(room)
			content(panel)
			return
		}
		panel.MaxHeight(room)
		ui.Scroll(c.Key("sheet")).MinHeight(0).Shrink(1).Children(func() {
			box := ui.Column(c)
			box.Children(func() { content(box) })
		})
	})
}

// A form's labels are formLabel wide beside their fields, formGap from
// them.
const (
	formLabel = 130
	formGap   = 12
)

// formIndent is how far in a form's fields start, for what lines up with
// them: none on a narrow window, whose labels are above the fields.
func formIndent(c *ui.Context) float32 {
	if narrow(c) {
		return 0
	}
	return formLabel + formGap
}

// formRow draws a row of a form: its label, beside the field or above it
// on a narrow window, and the field.
func formRow(c *ui.Context, k *colors, label string, field func()) {
	if narrow(c) {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, label).FontSize(12.5).TextColor(k.textMuted)
			ui.Row(c).MinWidth(0).AlignItems(ui.Center).Children(field)
		})
		return
	}
	ui.Row(c).Gap(formGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(k.textMuted).Width(formLabel).Shrink(0)
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Children(field)
	})
}

// formHelp draws a line of help in a form, lined up with its fields.
func formHelp(c *ui.Context, k *colors, s string) {
	ui.Text(c, s).FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35).Padding(0, 0, 0, formIndent(c))
}

// dialogButtons draws a dialog's row of buttons, at its right; on a
// narrow window those that don't fit go onto another line.
func dialogButtons(c *ui.Context, buttons func()) {
	row := ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center)
	if narrow(c) {
		row.Wrap()
	}
	row.Children(buttons)
}
