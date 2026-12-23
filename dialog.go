package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// A floating panel has a contact shadow, a close shadow and a soft drop.
// The half-point outline is outside the panel; the light rim is inside.
// Popups sit a little closer to the surface, like the composer.
func panelShadow(el ui.Element, dark, popup bool, busy float32) {
	edge, contact, near, drop := float32(0.17), float32(0.01), float32(0.02), float32(0.11)
	top, side, bottom := float32(0.95), float32(0.30), float32(0.55)
	if dark {
		edge, contact, near, drop = 0.60, 0.40, 0.35, 0.60
		top, side, bottom = 0.04, 0.025, 0.03
	}
	black := func(alpha float32) ui.Color { return ui.RGBA(0, 0, 0, min(alpha, 1)) }
	white := func(alpha float32) ui.Color { return ui.RGBA(255, 255, 255, alpha) }
	el.Shadow(0, 0, 0, 0.5, black(edge))
	if popup {
		contact, near, drop = 0.015, 0.025, 0.09
		if dark {
			contact, near, drop = 0.35, 0.30, 0.55
		}
		strength, wide := 1+0.6*busy, 1+0.25*busy
		el.Shadow(0, 1, 2*wide, 0, black(contact*strength)).
			Shadow(0, 3, 8*wide, 0, black(near*strength)).
			Shadow(0, 8, 21*wide, -7, black(drop*strength))
	} else {
		el.Shadow(0, 1, 3, 0, black(contact)).
			Shadow(0, 4, 10, 0, black(near)).
			Shadow(0, 10, 24, -8, black(drop))
	}
	el.InsetShadow(0, 0, 0, 1, white(side)).
		InsetShadow(0, 1, 0, 0, white(top)).
		InsetShadow(0, -1, 0, 0, white(bottom))
}

// floatingPanel leaves positioning, clipping and input ownership to the
// caller. In particular a completion popup must not take the editor's focus.
func floatingPanel(c *ui.Context, k *colors, el ui.Element, popup bool) ui.Element {
	radius, duration := float32(16), 200*time.Millisecond
	if popup {
		radius, duration = 12, 130*time.Millisecond
	}
	// Without a backdrop blur, translucent panels let transcript text
	// show through the rows, particularly in the light theme.
	fill := k.panel
	fill.A = 255
	el.Background(fill).Radius(radius)
	panelShadow(el, c.Theme().Dark, popup, 0)
	if !c.Preferences().ReduceMotion {
		el.Transition(ui.ElementTransition{Colors: true, Duration: duration, Enter: &ui.Motion{Scale: 0.975}})
	}
	return el
}

func choiceHighlight(c *ui.Context, k *colors, row ui.Element, selected bool) {
	if !c.Preferences().ReduceMotion {
		row.Transition(ui.ElementTransition{Colors: true, Duration: 90 * time.Millisecond})
	}
	if selected {
		row.Background(k.pressed).InsetShadow(0, 0, 0, 1, k.text.Alpha(0.035))
	} else if row.Hovered() {
		row.Background(k.hover)
	}
}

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

// dialog centers a panel on a desktop and docks a sheet above the keyboard
// on a phone. Settings and the log have their own scrolling regions; a
// form sizes to its contents until it runs out of room.
func dialog(c *ui.Context, k *colors, open *bool, w, h float32, content func(panel ui.Element)) {
	ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(k.backdrop)
		floatingPanel(c, k, panel, false).Clip()
		top, _, bottom, _ := c.SafeArea()
		_, wh := c.Size()
		room := max(wh-top-bottom-24, 120)
		if narrow(c) {
			backdrop.Justify(ui.End).Padding(top+24, 0, bottom, 0)
			panel.FillWidth().Radius(16, 16, 0, 0)
			if h > 0 {
				h = room
			}
		} else {
			panel.Width(fitWidth(c, w))
		}
		if h > 0 {
			panel.Height(min(h, room))
		} else {
			panel.MaxHeight(room)
		}
		content(panel)
	})
}

type dialogHeading struct {
	glyph, title string
	tone         ui.Color
}

func dialogMark(c *ui.Context, glyph string, tone ui.Color) {
	ui.Box(c).Size(36, 36).Radius(11).Shrink(0).Center().
		Gradient(tone.Alpha(0.17), tone.Alpha(0.06), 140).Border(1, tone.Alpha(0.18)).Children(func() {
		ui.Icon(c, icon(glyph)).Size(20, 20).TextColor(tone)
	})
}

// formDialog keeps the actions in reach even when the form or its title
// wraps. Only the body scrolls, so the keyboard can't hide Save or Cancel.
func formDialog(c *ui.Context, k *colors, open *bool, w float32, head dialogHeading, body, actions func()) {
	dialog(c, k, open, w, 0, func(panel ui.Element) {
		panel.Label(head.title).FontSize(13)
		pad := float32(20)
		if narrow(c) {
			pad = 14
		}
		ui.Scroll(c.Key("body")).MinHeight(0).Shrink(1).Children(func() {
			ui.Column(c).FillWidth().Gap(16).Padding(pad).Children(func() {
				ui.Row(c).Gap(11).AlignItems(ui.Center).Children(func() {
					dialogMark(c, head.glyph, head.tone)
					ui.Text(c, head.title).FontSize(19).FontWeight(650).TextColor(k.text).LineHeight(1.25).Grow(1).MinWidth(0)
					if iconButton(c, k, "x", "Close", 28, 15).Shrink(0).Clicked() {
						*open = false
					}
				})
				body()
			})
		})
		ui.Row(c.Key("actions")).Gap(8).Justify(ui.End).AlignItems(ui.Center).Wrap().Shrink(0).
			Padding(12, pad).BorderWidth(1, 0, 0, 0).BorderColor(k.panelBorder).Background(k.text.Alpha(0.02)).
			Children(actions)
	})
}

func formGroup(c *ui.Context, k *colors, title string, fields func()) {
	ui.Column(c.Key(title)).Gap(7).Children(func() {
		prefsSectionTitle(c, k, title, 13)
		prefsCard(c, k).Padding(12, 14).Gap(10).Children(fields)
	})
}

func dialogText(c *ui.Context, k *colors, s string) ui.Element {
	return ui.Text(c, s).FontSize(13).LineHeight(1.45).TextColor(k.textMuted)
}

func dialogNotice(c *ui.Context, k *colors, glyph, s string, tone ui.Color) ui.Element {
	row := ui.Row(c).Gap(9).Padding(10, 12).Radius(10).AlignItems(ui.Start).
		Background(tone.Alpha(0.07)).Border(1, tone.Alpha(0.22))
	row.Children(func() {
		ui.Icon(c, icon(glyph)).Size(16, 16).Shrink(0).Margin(1, 0, 0, 0).TextColor(tone)
		ui.Text(c, s).FontSize(13).TextColor(k.text).LineHeight(1.4).Grow(1).MinWidth(0).Selectable()
	})
	return row
}

func formError(c *ui.Context, k *colors, message string) {
	if message == "" {
		return
	}
	note := dialogNotice(c.Key(message), k, "circle-x", message, c.Theme().Danger)
	// Reveal a new error once, not while scrolling back to correct it.
	if note.Bounds().H == 0 {
		note.ScrollIntoView()
	}
}

// Keep the ordinary button's keyboard, hover and disabled states. A
// destructive action is never the accent-coloured default.
func destructiveButton(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	return ui.Button(c, label).TextColor(t.Danger.Mix(t.Text, 0.18)).BorderColor(t.Danger.Alpha(0.38))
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
	stack := narrow(c)
	row := ui.Row(c.Key(label)).Gap(formGap).AlignItems(ui.Center)
	if stack {
		row.Column().Gap(5).AlignItems(ui.Stretch)
	}
	row.Children(func() {
		name := ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(k.text).Shrink(0)
		control := ui.Row(c).MinWidth(0).AlignItems(ui.Center).Role(ui.RoleGroup).Label(label)
		if !stack {
			name.Width(formLabel)
			control.Grow(1)
		}
		control.Children(field)
	})
}

// formHelp draws a line of help in a form, lined up with its fields.
func formHelp(c *ui.Context, k *colors, s string) {
	dialogText(c, k, s).FontSize(12).Padding(0, 0, 0, formIndent(c))
}
