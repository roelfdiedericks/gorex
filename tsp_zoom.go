package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The zoom view shows a surface's picture (an image, a Mermaid diagram)
// over its pane, as an image viewer does. It opens fitted to the pane, or
// at its own size when smaller. The mouse wheel and a pinch zoom it around
// the pointer, up to eight times its own size; dragging it, or scrolling a
// touchpad, moves it; a double-click goes between fitted and its own size.
// The keys + and - zoom, 0 fits, 1 shows its own size, the arrows move it.
// Page Up and Down step through a run's pictures; Left and Right step
// too while the picture fits.
// A click beside it, or Escape, closes it. A diagram drawn from its SVG
// stays sharp at any zoom.

const (
	zoomMax    = 8   // the largest zoom, of the picture's own size
	zoomStep   = 1.2 // a wheel's notch, or a key, zooms by as much
	zoomMargin = 16  // around the picture fitted, in DIPs
	zoomArrow  = 40  // an arrow key moves the picture by as much, in DIPs
	// zoomGlide is how long a double-click's or a key's zoom takes.
	zoomGlide = 150 * time.Millisecond
)

// tspViewer is the zoom view's picture and how it shows: zoom is the size
// it shows at, of its own (w, h, in DIPs), and cx, cy its point at the
// middle of the view, of size vw, vh as last drawn; fit keeps it fitted to
// the view as the view's size changes. A glide (double-click, keys) moves
// the view from glideFrom to where it is. The picture comes from file
// path, when it does, which Open File opens.
type tspViewer struct {
	pane       *Pane
	pic        ui.ImageSource
	name, path string
	w, h       float32
	fit        bool
	zoom       float32
	cx, cy     float32
	vw, vh     float32
	// pressed and dragged follow a press on the view: a press that
	// dragged clicks nothing.
	pressed, dragged bool
	glideFrom        [3]float32
	glides           int

	// For a gallery, keep the scan's descriptions, not the pictures.
	// The node, not the index or blob, identifies a read across frames.
	shots        []workShot
	index        int
	key          tspViewKey
	node         *rex.TSPNode
	blob, reason string
}

// zoomPicture opens the zoom view over pane p on picture pic, whose own
// size is w by h DIPs, named name, from file path ("" for none).
func (a *App) zoomPicture(p *Pane, pic ui.ImageSource, w, h float32, name, path string) {
	if pic == nil || w <= 0 || h <= 0 {
		return
	}
	a.tspZoom = &tspViewer{pane: p, pic: pic, name: name, path: path, w: w, h: h, fit: true, zoom: 1}
}

// zoomWork opens the whole run at the clicked picture, including pictures
// whose data is still on its way.
func (a *App) zoomWork(k *colors, p *Pane, sf *rex.Surface, shots []workShot, index int) {
	if index < 0 || index >= len(shots) {
		return
	}
	a.tspZoom = &tspViewer{pane: p, key: tspViewKey{sf: sf.ID, image: sf.Image}}
	a.tspZoom.showShot(a, k, shots, index)
}

// showShot follows the selected node through a rescan. A different read
// (even of the same blob) starts fitted, without the previous glide or
// drag. Release the old picture before admitting the new one.
func (v *tspViewer) showShot(a *App, k *colors, shots []workShot, index int) {
	s := &shots[index]
	if s.node != v.node || s.blob != v.blob {
		*v = tspViewer{pane: v.pane, key: tspViewKey{v.key.sf, v.key.image, s.node.ID},
			node: s.node, blob: s.blob, fit: true, zoom: 1}
	}
	v.shots, v.index, v.name, v.path = shots, index, s.name, s.path
	v.pic, v.w, v.h, v.reason = a.tspBlob(k, v.pane, s.blob)
	if v.pic == nil {
		v.w, v.h, v.fit = s.w, s.h, true
	}
}

// fitZoom is the zoom at which the picture fits the view, at most its own
// size.
func (v *tspViewer) fitZoom() float32 {
	return min(1, max(1, v.vw-2*zoomMargin)/v.w, max(1, v.vh-2*zoomMargin)/v.h)
}

// zoomAt zooms to z, within its bounds, keeping the picture's point at
// x, y of the view where it is; at the fitted zoom it is fitted again.
func (v *tspViewer) zoomAt(z, x, y float32) {
	lo := v.fitZoom()
	z = min(max(z, lo), zoomMax)
	px, py := v.cx+(x-v.vw/2)/v.zoom, v.cy+(y-v.vh/2)/v.zoom
	v.zoom, v.fit = z, z == lo
	v.cx, v.cy = px-(x-v.vw/2)/z, py-(y-v.vh/2)/z
	v.clamp()
}

// moveBy moves the view over the picture by dx, dy DIPs of the screen.
func (v *tspViewer) moveBy(dx, dy float32) {
	v.cx += dx / v.zoom
	v.cy += dy / v.zoom
	v.clamp()
}

// clamp keeps the picture over the view: a side larger than the view
// leaves no gap at its edges, one that fits stays in the middle.
func (v *tspViewer) clamp() {
	v.cx = zoomAxis(v.cx, v.w, v.vw/v.zoom)
	v.cy = zoomAxis(v.cy, v.h, v.vh/v.zoom)
}

func zoomAxis(c, size, view float32) float32 {
	if size <= view {
		return size / 2
	}
	return min(max(c, view/2), size-view/2)
}

// glide makes change, a double-click's or a key's, move the view there in
// a moment, from where it shows now (shown).
func (v *tspViewer) glide(shown [3]float32, change func()) {
	change()
	v.glideFrom = shown
	v.glides++
}

// Register every key on the focused view every frame, even on a key
// press or while waiting for a picture. The pane's page shortcuts and
// the window's Escape must not get the next key.
func zoomKey(view ui.Element) ui.Key {
	var pressed ui.Key
	for _, key := range [...]ui.Key{ui.KeyEscape, ui.KeyPageUp, ui.KeyPageDown, ui.KeyLeft, ui.KeyRight,
		ui.KeyUp, ui.KeyDown, ui.KeyEqual, ui.KeyMinus, ui.Key0, ui.Key1} {
		if view.Shortcut(0, key) {
			pressed = key
		}
	}
	if view.Shortcut(ui.Shift, ui.KeyEqual) {
		pressed = ui.KeyEqual
	}
	return pressed
}

// zoomControls keeps the name shrinkable and the actions within a narrow
// pane. The file button belongs to this path, not to its old position.
func (a *App) zoomControls(c *ui.Context, k *colors, v *tspViewer, z float32) (step int, open bool) {
	ui.Row(c.Key("caption")).FillWidth().Wrap().Justify(ui.Center).AlignItems(ui.Center).GapX(10).GapY(4).Shrink(0).Children(func() {
		text := func(s string) ui.Element {
			return ui.Text(c, s).FontSize(a.tspText(12)).TextColor(ui.RGB(230, 230, 230)).SingleLine().MinWidth(0).Ellipsis("…")
		}
		if v.name != "" {
			text(v.name).MaxWidthPercent(100).Tooltip(v.name)
		}
		if v.pic != nil {
			text(fmt.Sprintf("%.0f×%.0f · %.0f%%", v.w, v.h, z*100))
		}
		if len(v.shots) > 1 {
			ui.Row(c.Key("gallery")).AlignItems(ui.Center).Background(k.panel).Radius(7).Gap(4).Shrink(0).Children(func() {
				if iconButton(c.Key("prev"), k, "arrow-left", "Previous", 26, 15).
					Tooltip("Previous (Page Up)").Disabled(v.index == 0).Clicked() {
					step = -1
				}
				ui.Text(c, fmt.Sprintf("%d / %d", v.index+1, len(v.shots))).FontSize(a.tspText(12)).TextColor(k.text).SingleLine()
				if iconButton(c.Key("next"), k, "arrow-right", "Next", 26, 15).
					Tooltip("Next (Page Down)").Disabled(v.index == len(v.shots)-1).Clicked() {
					step = 1
				}
			})
		}
		if v.path != "" {
			ui.Box(c.Key("open")).Background(k.panel).Radius(6).Shrink(0).Children(func() {
				open = textButton(c.Key(v.path), k, "Open File").Tooltip(v.path).Clicked()
			})
		}
	})
	return step, open
}

// surfaceZoom draws the zoom view over pane p, when it shows a picture of
// p's.
func (a *App) surfaceZoom(c *ui.Context, k *colors, t *Tab, p *Pane) {
	v := a.tspZoom
	if v == nil || v.pane != p {
		return
	}
	view := ui.Column(c.Key("tsp-zoom")).Absolute().Fill().Clip().Background(ui.RGBA(0, 0, 0, 0.75)).
		Gap(8).Padding(16).Focusable().FocusRing(false).Focus().Font(a.tspLook().font)
	key := zoomKey(view)
	closed := key == ui.KeyEscape
	if v.node != nil && !closed {
		shots, index := p.workGalleryFor(v.key, v.node)
		if index < 0 {
			closed = true
		} else {
			switch {
			case key == ui.KeyPageUp || v.fit && key == ui.KeyLeft:
				index = max(0, index-1)
			case key == ui.KeyPageDown || v.fit && key == ui.KeyRight:
				index = min(len(shots)-1, index+1)
			}
			v.showShot(a, k, shots, index)
		}
	}
	var step int
	var open bool
	view.Children(func() {
		if closed {
			return
		}
		stage := ui.Box(c.Key("stage")).Grow(1).FillWidth().MinHeight(0).Clip()
		if v.pic == nil {
			stage.Center().Children(func() {
				ui.Text(c, v.reason).FontSize(a.tspText(13)).TextColor(ui.RGB(230, 230, 230)).PassThrough()
			})
			closed = stage.Clicked()
			step, open = a.zoomControls(c, k, v, 0)
			return
		}
		r := stage.Bounds()
		if r.W != v.vw || r.H != v.vh {
			v.vw, v.vh = r.W, r.H
			if !v.fit && v.vw > 0 {
				v.clamp()
			}
		}
		if v.vw <= 0 || v.vh <= 0 {
			// Keep the controls laid out even if they take the whole
			// height of a short pane.
			step, open = a.zoomControls(c, k, v, v.zoom)
			return
		}
		if v.fit {
			v.zoom, v.cx, v.cy = v.fitZoom(), v.w/2, v.h/2
		}
		// What shows: where the view is, or on its way there.
		to := [3]float32{v.zoom, v.cx, v.cy}
		shown := to
		if a.tspMotion() {
			f := stage.Animate("glide", float32(v.glides), zoomGlide)
			if s := min(1, float32(v.glides)-f); s > 0 {
				for i := range shown {
					shown[i] = to[i] + (v.glideFrom[i]-to[i])*s
				}
			}
		}
		z, cx, cy := shown[0], shown[1], shown[2]
		left, top := v.vw/2-cx*z, v.vh/2-cy*z
		stage.HandleInput(func(ev ui.InputEvent) bool {
			switch {
			case ev.Kind == ui.InputZoom:
				v.zoomAt(v.zoom*ev.Scale, ev.X, ev.Y)
			case ev.Kind == ui.InputScroll && ev.Precise:
				// A touchpad's scrolling moves the picture.
				v.moveBy(ev.DX, ev.DY)
			case ev.Kind == ui.InputScroll && ev.DY != 0:
				step := float32(zoomStep)
				if ev.DY > 0 {
					step = 1 / step
				}
				v.zoomAt(v.zoom*step, ev.X, ev.Y)
			default:
				return false
			}
			v.glideFrom = [3]float32{v.zoom, v.cx, v.cy}
			return true
		})
		pressed := stage.Pressed()
		if pressed && !v.pressed {
			v.dragged = false
		}
		v.pressed = pressed
		if dx, dy, held := stage.Dragged(); held && (dx != 0 || dy != 0) {
			v.moveBy(-dx, -dy)
			v.dragged = true
		}
		if v.w*z > v.vw+0.5 || v.h*z > v.vh+0.5 {
			stage.Cursor(ui.CursorGrab)
			if pressed {
				stage.Cursor(ui.CursorGrabbing)
			}
		}
		if stage.DoubleClicked() {
			if x, y, ok := stage.PointerPosition(); ok {
				v.glide(shown, func() {
					if v.fit {
						v.zoomAt(1, x, y)
					} else {
						v.fit = true
					}
				})
			}
		} else if stage.Clicked() && !v.dragged {
			// Beside the picture: the view closes.
			if x, y, ok := stage.PointerPosition(); ok && (x < left || y < top || x > left+v.w*z || y > top+v.h*z) {
				closed = true
			}
		}
		stage.Children(func() {
			// On the panel's color, for a picture with no background of
			// its own (a Mermaid diagram's) over the dimmed pane.
			ui.Image(c.Key("picture"), v.pic).Absolute().Left(left).Top(top).Size(v.w*z, v.h*z).
				Background(k.panel).Radius(6).PassThrough()
		})
		step, open = a.zoomControls(c, k, v, z)
		switch key {
		case ui.KeyEqual:
			v.glide(shown, func() { v.zoomAt(v.zoom*zoomStep, v.vw/2, v.vh/2) })
		case ui.KeyMinus:
			v.glide(shown, func() { v.zoomAt(v.zoom/zoomStep, v.vw/2, v.vh/2) })
		case ui.Key0:
			v.glide(shown, func() { v.fit = true })
		case ui.Key1:
			v.glide(shown, func() { v.zoomAt(1, v.vw/2, v.vh/2) })
		case ui.KeyLeft:
			v.moveBy(-zoomArrow, 0)
		case ui.KeyRight:
			v.moveBy(zoomArrow, 0)
		case ui.KeyUp:
			v.moveBy(0, -zoomArrow)
		case ui.KeyDown:
			v.moveBy(0, zoomArrow)
		}
	})
	if open {
		path := v.path
		a.tspZoom = nil
		a.update(func() { a.openPaneFile(p, path) })
		return
	}
	if closed {
		a.tspZoom = nil
		a.surfacePressed(t, p)
		c.Invalidate()
	} else if step != 0 {
		v.showShot(a, k, v.shots, v.index+step)
		c.Invalidate()
	}
}
