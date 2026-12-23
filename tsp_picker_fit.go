package main

import "github.com/egoist/mygo/ui"

// Picker rectangles are relative to the layer, not the window. The composer
// and caret, like Bounds(), arrive in window coordinates. Keep the edge of
// the sheet against its anchor as filtering changes the number of rows.
type pickerFit struct {
	sheet, aside, bar ui.Rect
	anchored          bool
}

func fitPicker(host, composer, caret ui.Rect, size string, want float32, bar, up, aside bool) pickerFit {
	w, h := host.W, host.H
	if size == "screen" {
		return pickerFit{sheet: ui.Rect{W: w, H: h}}
	}
	if size != "md" || composer.W <= 0 || w < narrowWidth {
		margin := float32(24)
		if w < narrowWidth || h < 400 {
			margin = 8
		}
		width := min(1120, w-2*margin)
		top := min(28, margin+4)
		height := min(760, h-2*top)
		if size == "md" {
			width = min(width, 680)
			top = min(72, max(margin, h-540-margin))
			height = min(want, 540, h-top-margin)
		}
		return pickerFit{sheet: ui.Rect{X: (w - width) / 2, Y: top, W: max(0, width), H: max(0, height)}}
	}
	const gap = 8
	width := max(520, composer.W*2/3)
	lift := float32(0)
	if bar {
		width, lift = min(max(520, composer.W), 820), 44
	}
	width = min(width, w-2*gap)
	x, y := composer.X-host.X, composer.Y-host.Y
	bottom := y + composer.H
	want = min(380, want)
	above, below := y-2*gap, h-bottom-2*gap
	edge, room, down := y-gap, above, false
	if caret.H > 0 && !bar {
		x, y = caret.X-host.X-16, caret.Y-host.Y
		bottom = y + caret.H
		edge, room = y-4, y-4-gap
		if free := h - bottom - 4 - gap; free >= want || free > room {
			edge, room, down = bottom+4, free, true
		}
	} else {
		if !(bar && up) && above < want+lift && below > above {
			edge, room, down = bottom+gap, below, true
		}
		if !bar && room < min(240, want) && bottom-2*gap > room {
			x, edge, room, down = x+gap, bottom-gap, bottom-2*gap, false
		}
	}
	x = max(gap, min(x, w-width-gap))
	room = max(0, room-lift)
	fit := pickerFit{anchored: true}
	if bar {
		fit.bar = ui.Rect{X: x, Y: edge, W: width, H: lift - 6}
		if !down {
			fit.bar.Y -= fit.bar.H
			edge -= lift
		} else {
			edge += lift
		}
	}
	box := func(left, width, height float32) ui.Rect {
		r := ui.Rect{X: left, Y: edge, W: width, H: min(room, height)}
		if !down {
			r.Y -= r.H
		}
		return r
	}
	fit.sheet = box(x, width, want)
	if aside {
		const gutter = 10
		left, right := x-gutter-gap, w-x-width-gutter-gap
		if free := max(left, right); free >= 300 {
			aw, ax := min(free, 480), x+width+gutter
			if left > right {
				ax = x - gutter - aw
			}
			fit.aside = box(ax, aw, max(260, want))
		}
	}
	return fit
}

// Below the side-by-side threshold keep the list usable first: put the
// detail below it, or omit it when even that would crowd out the choices.
func (fit pickerFit) preview(mode string) string {
	if mode == "none" || mode == "aside" && fit.anchored {
		return mode
	}
	if mode != "below" && fit.sheet.W >= 980 {
		return "side"
	}
	if fit.sheet.W >= 640 && fit.sheet.H >= 350 {
		return "below"
	}
	return "none"
}
