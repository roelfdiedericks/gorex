package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// In a program-owned mode keep the native editor for layout, focus,
// selection and paste commands, but make the input method's document
// just its preedit. Native commits can go straight to TextInputClient,
// bypassing HandleInput. Observing key-down or diffing the widget loses
// repeated characters, commits over a selection and input method text.
type tspModeInput struct {
	commit   func(string)
	marked   string
	selected ui.TextInputRange
	font     ui.Font
	chip     *ui.TextLayout
	layout   *ui.TextLayout
	origin   ui.Rect // the preedit beside the mode, relative to the field
}

func (in *tspModeInput) TextForRange(r ui.TextInputRange) (string, ui.TextInputRange) {
	a := ui.UTF16ByteOffset(in.marked, min(r.Start, r.End))
	b := ui.UTF16ByteOffset(in.marked, max(r.Start, r.End))
	return in.marked[a:b], ui.TextInputRange{Start: utf16Len(in.marked[:a]), End: utf16Len(in.marked[:b])}
}

func (in *tspModeInput) Selection() ui.TextInputSelection {
	return ui.TextInputSelection{Range: in.selected}
}

func (in *tspModeInput) MarkedRange() (ui.TextInputRange, bool) {
	return ui.TextInputRange{End: utf16Len(in.marked)}, in.marked != ""
}

func (in *tspModeInput) SetMarkedText(r *ui.TextInputRange, s string, selected ui.TextInputRange) {
	if r != nil {
		lo, hi := ui.UTF16ByteOffset(in.marked, min(r.Start, r.End)), ui.UTF16ByteOffset(in.marked, max(r.Start, r.End))
		start := utf16Len(in.marked[:lo])
		selected.Start += start
		selected.End += start
		s = in.marked[:lo] + s + in.marked[hi:]
	}
	in.marked, in.layout = s, nil
	_, in.selected = in.TextForRange(selected)
}

func (in *tspModeInput) ReplaceText(r *ui.TextInputRange, s string) {
	in.SetMarkedText(r, s, ui.TextInputRange{})
	in.UnmarkText()
}

func (in *tspModeInput) UnmarkText() {
	s := in.marked
	in.marked, in.selected, in.layout = "", ui.TextInputRange{}, nil
	if s != "" {
		in.commit(s)
	}
}

func (in *tspModeInput) BoundsForRange(r ui.TextInputRange) (ui.Rect, ui.TextInputRange, bool) {
	_, actual := in.TextForRange(r)
	box := in.origin
	if in.layout != nil {
		caret := in.layout.Caret(actual.Start)
		box.X += caret.X
		box.Y += caret.Y
		box.H = caret.H
		box.W = max(1, in.layout.Caret(actual.End).X-caret.X)
	}
	return box, actual, box.H != 0
}

func (in *tspModeInput) IndexForPoint(pt ui.Point) (int, bool) {
	if in.layout == nil {
		return 0, in.marked == ""
	}
	pt.X -= in.origin.X
	pt.Y -= in.origin.Y
	return in.layout.IndexAt(pt), true
}

// Reserve the chip's width in the editor, including its placeholder. It
// must not overlap the caret even on a wrapped first line. The field keeps
// its element identity and focus when the label comes and goes.
func (a *App) tspFieldDecor(el ui.Element, f *tspField, k *colors, size, padX, padY float32, placeholder []ui.Span) {
	var chip *ui.TextLayout
	var w, h, reserve float32
	if in := f.input; in != nil {
		font := ui.Font{Family: a.tspLook().font, Size: a.tspText(10), Weight: 650}
		label, _, _ := strings.Cut(f.mode[:runeByte(f.mode, 24)], "\n")
		if in.font != font {
			in.font, in.chip, in.layout = font, ui.ShapeText(label, font, 0), nil
		}
		chip = in.chip
		w, h = chip.Size()
		w += 12
		if in.marked != "" {
			if in.layout == nil {
				in.layout = ui.ShapeText(in.marked, font, 0)
			}
			x, _ := in.layout.Size()
			w += x + 6
		}
		if width := el.Bounds().W; width > 0 {
			w = min(w, width*0.45)
		}
		reserve = w + 8
		el.Label(label).Padding(padY, padX+reserve, padY, padX)
	}
	el.Draw(func(pt *ui.Painter, r ui.Rect) {
		if f.text == "" && placeholder != nil {
			box := r
			box.W = max(1, r.W-reserve)
			l := ui.ShapeRichText(placeholder, ui.Font{Family: a.tspLook().font, Size: size}, max(box.W-2*padX, 1))
			pt.Clip(box, 0, func() { pt.TextLayout(l, r.X+padX, r.Y+padY, k.textMuted) })
		}
		if chip == nil {
			return
		}
		box := ui.Rect{X: r.X + r.W - padX - w, Y: r.Y + padY, W: w, H: min(r.H, h+4)}
		pt.Fill(box, k.busy.Alpha(0.16), 4)
		pt.Clip(box, 4, func() {
			x, y := box.X+6, box.Y+(box.H-h)/2
			pt.TextLayout(chip, x, y, k.busy)
			if in := f.input; in != nil {
				width, _ := chip.Size()
				x += width + 6
				in.origin = ui.Rect{X: x - r.X, Y: y - r.Y, W: 1, H: h}
				if in.layout != nil {
					pt.TextLayout(in.layout, x, y, k.text)
				}
			}
		})
	})
}
