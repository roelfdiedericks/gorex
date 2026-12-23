package main

import (
	"image"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const tspLevelHeight = 26

var (
	tspLevelOut   = ui.CubicBezier(0.16, 1, 0.3, 1)
	tspLevelEase  = ui.CubicBezier(0.2, 0.7, 0.2, 1)
	tspLevelMorph = ui.Animation{Duration: 280 * time.Millisecond, Ease: tspLevelOut}
)

type tspLevelStep struct{ id, name string }

type tspLevelState struct {
	x                  float32
	dragging, released bool
	// Keep the released step until the program replaces the level prop.
	pending *any
	value   string
	shown   int
	flux    tspLevelFlux
}

// Taking the press captures moves and the release outside the track too.
// The keys, including the arrows, stay with the program.
func (s *tspLevelState) input(ev ui.InputEvent) bool {
	if ev.Button != 0 {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		s.dragging, s.released = true, false
	case ui.InputPointerMove:
		if !s.dragging {
			return false
		}
	case ui.InputPointerUp:
		s.released, s.dragging = s.dragging && !ev.Canceled, false
	default:
		return false
	}
	s.x = ev.X
	return true
}

// tspPickerLevel draws the stepped slider at the foot of the sheet. Only
// a release on a different step commits the preview under the pointer.
func (a *App) tspPickerLevel(c *ui.Context, k *colors, level map[string]any, act func(string, string)) {
	wire, _ := level["steps"].([]any)
	value, _ := level["value"].(string)
	steps := make([]tspLevelStep, 0, 9)
	at := 0
	for _, raw := range wire {
		step, _ := raw.(map[string]any)
		id, ok := step["id"].(string)
		if !ok {
			continue
		}
		name, ok := step["label"].(string)
		if !ok {
			name = id
		}
		if id == value {
			at = len(steps)
		}
		steps = append(steps, tspLevelStep{id, name})
	}
	if len(steps) == 0 {
		return
	}
	label, _ := level["label"].(string)
	icon, _ := level["icon"].(string)
	detail, _ := level["detail"].(string)
	reason, disabled := level["disabled"].(string)
	disabled = disabled || level["disabled"] == true
	row := ui.Row(c.Key("level")).FillWidth().Height(44).Shrink(0).AlignItems(ui.Center).Gap(14).
		Padding(0, 14, 0, 20).InsetShadow(0, 1, 0, 0, k.panelBorder).Unselectable().KeepFocus()
	if disabled {
		row.Opacity(0.5)
	}
	row.Children(func() {
		if svg := tspIconSVG(icon); svg != nil {
			ui.Icon(c, svg).Size(16, 16).Shrink(0).TextColor(k.iconMuted).Tooltip(label)
		} else {
			ui.Text(c, label).FontSize(a.tspText(12.5)).TextColor(k.textMuted).SingleLine().Ellipsis("…").MaxWidthPercent(35).MinWidth(0)
		}
		track := ui.Box(c.Key("track")).Grow(1).Basis(0).MinWidth(0).Height(tspLevelHeight).Radius(13).Center().
			Background(k.text.Alpha(0.06)).InsetShadow(0, 0, 0, 1, k.panelBorder).Role(ui.RoleSlider).Label(label).AccessDisabled(disabled)
		s := ui.Local(track, "level", func() tspLevelState {
			return tspLevelState{flux: tspLevelFlux{start: c.Now()}}
		})
		last := len(steps) - 1
		if disabled {
			s.dragging, s.released, s.pending = false, false, nil
			if reason == "" {
				reason = label + " is unavailable"
			}
			track.Tooltip(reason)
		} else {
			keys, _ := level["keys"].([]any)
			track.Cursor(ui.CursorResizeEW).Tooltip(tspLevelTitle(label, keys)).HandleInput(s.input)
			if s.pending == &wire[0] && s.value == value && s.shown <= last {
				at = s.shown
			} else {
				s.pending = nil
			}
			if s.dragging || s.released {
				x := max(0, min(1, s.x/max(1, track.LayoutBounds().W)))
				shown := int(x*float32(last) + 0.5)
				if s.released && shown != at {
					s.pending, s.value, s.shown = &wire[0], value, shown
					act("level", steps[shown].id)
				}
				at, s.released = shown, false
			}
		}
		step := steps[at]
		track.Range(0, float64(last), float64(at)).Step(1).Value(step.name)
		motion, dark := a.tspMotion(), c.Theme().Dark
		fraction := float32(at) / float32(max(1, last))
		heat := int(fraction*5 + 0.5)
		if motion {
			fraction = track.AnimateWith("fill", fraction, 260*time.Millisecond, tspLevelOut)
		}
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			fill := r
			fill.W = min(r.W, max(tspLevelHeight, r.W*fraction))
			s.flux.draw(p, fill, r.W, heat, dark, motion)
			for i := 1; i <= last; i++ {
				f := float32(i) / float32(last)
				x := r.W*f - 13
				if x < 1.5 || f > 0.38 && f < 0.62 {
					continue
				}
				color := k.textFaint
				if i <= at {
					color = ui.RGBA(255, 255, 255, 0.55)
				}
				p.Fill(ui.Rect{X: r.X + x - 1.5, Y: r.Y + r.H - 7, W: 3, H: 3}, color, 1.5)
			}
		})
		track.Children(func() {
			alpha := float32(0.64)
			if dark {
				alpha = 0.42
			}
			white := ui.RGB(255, 255, 255)
			chip := ui.Row(c.Key("readout")).Height(18).MaxWidthPercent(100).MinWidth(0).Padding(0, 9, 0, 5).Radius(9).
				AlignItems(ui.Center).Background(ui.RGBA(0, 0, 0, alpha)).InsetShadow(0, 0, 0, 1, white.Alpha(0.18)).
				Clip().IgnoreInput(true).AccessHidden(true)
			chip.Children(func() {
				tspLevelRing(c, step.id, heat, motion)
				size := min(15, a.tspText(11.5))
				name := ui.Text(c.Key("name"), strings.ToLower(step.name)).Font(a.tspLook().mono).FontWeight(500).FontSize(size).
					TextColor(white).Margin(0, 0, 0, 6).SingleLine().Ellipsis("…").MinWidth(0).Shrink(0.1)
				if motion {
					name.ContentTransition(ui.ContentTransition{Morph: true, Animation: &tspLevelMorph})
				}
				if detail != "" {
					ui.Text(c, "· "+detail).FontSize(size).TextColor(white.Alpha(0.6)).Margin(0, 0, 0, 4).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				}
			})
		})
	})
}

var tspLevelCaps = map[string]string{
	"ctrl": "⌃", "control": "⌃", "alt": "⌥", "option": "⌥", "opt": "⌥", "shift": "⇧",
	"cmd": "⌘", "command": "⌘", "meta": "⌘", "super": "⌘", "win": "⌘", "tab": "⇥",
	"left": "←", "right": "→", "up": "↑", "down": "↓", "backspace": "⌫", "delete": "⌦", "del": "⌦",
	"pageup": "⇞", "pagedown": "⇟", "home": "↖", "end": "↘",
}

func tspLevelTitle(label string, keys []any) string {
	if len(keys) == 0 {
		return label
	}
	var b strings.Builder
	b.Grow(len(label) + 2 + 3*len(keys))
	b.WriteString(label)
	b.WriteString("  ")
	for _, key := range keys {
		s, _ := key.(string)
		if glyph := tspLevelCaps[strings.ToLower(s)]; glyph != "" {
			b.WriteString(glyph)
		} else if len(s) == 1 {
			b.WriteString(strings.ToUpper(s))
		} else {
			b.WriteString(tspKeyCap(s))
		}
	}
	return b.String()
}

// The thinking glyph's 16-unit view box, drawn at 12px in the readout.
var (
	tspLevelCircle   = new(ui.Path).Circle(8, 8, 5.25)
	tspLevelAuto     = new(ui.Path).Circle(8, 8, 5.25).Dash(0, 1.6, 1.7)
	tspLevelInfinity = new(ui.Path).MoveTo(4.4, 4.8).CubeTo(7.2, 4.8, 8.8, 11.2, 11.6, 11.2).
				CubeTo(15.87, 11.2, 15.87, 4.8, 11.6, 4.8).CubeTo(8.8, 4.8, 7.2, 11.2, 4.4, 11.2).
				CubeTo(0.13, 11.2, 0.13, 4.8, 4.4, 4.8).Close()
	tspLevelCrown = new(ui.Path).MoveTo(2.8, 7.27).CubeTo(1.4, 5.4, 2, 3, 3.3, 1.3).
			CubeTo(4.1, 0.3, 4.4, -0.9, 4.1, -2.4).CubeTo(6.2, -1.2, 7.3, 0.4, 7.3, 1.8).
			CubeTo(8.2, 1.1, 8.8, 0.1, 8.9, -1).CubeTo(10.8, 0.3, 11.7, 1.9, 11.6, 3.2).
			CubeTo(12.2, 2.9, 12.7, 2.4, 13.1, 1.8).CubeTo(14.2, 3.4, 14.3, 5.4, 13.2, 7.27).
			CubeTo(12.4, 1.25, 3.6, 1.25, 2.8, 7.27).Close()
	tspLevelEmber = new(ui.Path).MoveTo(8, 11.2).CubeTo(6.6, 11.2, 5.9, 10.1, 6.2, 8.9).
			CubeTo(6.4, 9.4, 6.8, 9.6, 7.2, 9.6).CubeTo(7, 8.3, 7.6, 7.1, 8.9, 6.5).
			CubeTo(8.7, 7.7, 10.1, 8.4, 9.9, 9.8).CubeTo(9.8, 10.6, 9, 11.2, 8, 11.2).Close()
)

func tspLevelRing(c *ui.Context, id string, heat int, motion bool) {
	el := ui.Box(c.Key("ring")).Size(12, 12).Shrink(0)
	level, known := tspEffortLevels[id]
	rung := level.rung
	if !known && id != "auto" && id != "persistent" {
		rung = [...]int{0, 1, 2, 3, 4, 6}[heat]
	}
	arc, fire := float32(rung)/6, float32(0)
	if rung == 6 {
		fire = 1
	}
	var lit time.Time
	if motion {
		if el.LayoutBounds().W == 0 {
			el.Animate("arc", 0, 450*time.Millisecond)
		}
		arc = el.AnimateWith("arc", arc, 450*time.Millisecond, tspLevelOut)
		fire = el.AnimateWith("fire", fire, 350*time.Millisecond, tspLevelEase)
		since := ui.Local(el, "lit", func() time.Time { return time.Time{} })
		if rung != 6 {
			*since = time.Time{}
		} else if since.IsZero() {
			*since = c.Now()
		}
		lit = *since
	}
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Transform(ui.Scaling(0.75, 0.75).Then(ui.Translation(r.X, r.Y)), 0, 0, func() {
			white := ui.RGB(255, 255, 255)
			if id == "persistent" {
				p.StrokePath(tspLevelInfinity, 2, white)
				return
			}
			if fire < 1 {
				track := tspLevelCircle
				if id == "auto" {
					track = tspLevelAuto
				}
				p.StrokePath(track, 2, white.Alpha(0.28*(1-fire)))
				if arc > 0 {
					path := *tspLevelCircle
					p.Transform(ui.Rotation(-90), 8, 8, func() {
						p.StrokePath(path.Trim(0, arc), 2, white.Alpha(1-fire))
					})
				}
			}
			if fire > 0 {
				blaze := ui.LinearGradient{From: ui.RGBA(255, 92, 32, fire), To: ui.RGBA(255, 205, 76, fire)}
				flicker := float32(0)
				if age := p.Now().Sub(lit).Seconds(); !lit.IsZero() && age < 4.7 {
					flicker = 0.08 * float32(math.Sin(max(0, age-0.5)*2*math.Pi/0.7))
					p.AnimationFrameRate(30)
				}
				p.Transform(ui.Scaling(0.7+0.3*fire, 0.2+0.8*fire+flicker), 8, 8, func() {
					p.FillPathGradient(tspLevelCrown, blaze)
				})
				p.StrokePathGradient(tspLevelCircle, 2.2, blaze)
				p.FillPath(tspLevelEmber, ui.RGBA(255, 224, 138, fire))
			}
		})
	})
}

// Tern's flux: a pair of drifting fields with the bright filaments along
// their ridges. Bake the vertical interpolation of the 16-cell loop once:
// each column then needs just two horizontal blends, even in software.
type tspFluxColumn [tspLevelHeight]float32

func tspFluxSmooth(t float32) float32 { return t * t * (3 - 2*t) }

func tspFluxHash(x, y int) float32 {
	n := math.Sin(float64(x&15)*127.1+float64(y)*311.7) * 43758.5453
	return float32(n - math.Floor(n))
}

var tspFluxNoise = func() (field [2][16]tspFluxColumn) {
	for layer := range field {
		for x := range field[layer] {
			for y := range field[layer][x] {
				v := (float32(y)+0.5)/9*float32(1+layer) + 3.1*float32(layer)
				i := int(v)
				a, b := tspFluxHash(x, i), tspFluxHash(x, i+1)
				field[layer][x][y] = a + (b-a)*tspFluxSmooth(v-float32(i))
			}
		}
	}
	return field
}()

func tspFluxAt(layer int, x float32) (*tspFluxColumn, *tspFluxColumn, float32) {
	i := int(math.Floor(float64(x)))
	return &tspFluxNoise[layer][i&15], &tspFluxNoise[layer][(i+1)&15], tspFluxSmooth(x - float32(i))
}

var tspLevelLight = [6][2]ui.Color{
	{ui.Hex("#b3b5bb"), ui.Hex("#6a6c74")}, {ui.Hex("#367ec5"), ui.Hex("#15a9cc")},
	{ui.Hex("#2f63f0"), ui.Hex("#3d6fff")}, {ui.Hex("#7540bd"), ui.Hex("#a86af4")},
	{ui.Hex("#9f49cf"), ui.Hex("#e8418f")}, {ui.Hex("#e5484d"), ui.Hex("#d98a0b")},
}

var tspLevelDark = [6][2]ui.Color{
	{ui.Hex("#55555c"), ui.Hex("#8a8a92")}, {ui.Hex("#5299ed"), ui.Hex("#3ec4dd")},
	{ui.Hex("#2a5fe0"), ui.Hex("#5a8cff")}, {ui.Hex("#6d37b5"), ui.Hex("#a86af4")},
	{ui.Hex("#b564eb"), ui.Hex("#f156aa")}, {ui.Hex("#ff6166"), ui.Hex("#f5a524")},
}

// Keep the texture at track width as the fill moves. Alternate two pixel
// buffers: Bitmap.Update borrows the current one until the next update.
type tspLevelFlux struct {
	start  time.Time
	bitmap *ui.Bitmap
	pixels [2]*image.RGBA
	width  int
	heat   int
	dark   bool
	frame  int64
}

func (f *tspLevelFlux) draw(p *ui.Painter, r ui.Rect, track float32, heat int, dark, motion bool) {
	if r.W <= 0 {
		return
	}
	colors := tspLevelLight[heat]
	if dark {
		colors = tspLevelDark[heat]
	}
	if heat == 0 {
		p.FillGradient(r, ui.LinearGradient{From: colors[0], To: colors[1], Angle: 90}, 13)
	} else {
		var frame int64
		if motion {
			frame = 1 + p.Now().Sub(f.start).Milliseconds()*30/1000
			p.AnimationFrameRate(30)
		}
		t := float64(frame%1800) / 30
		if heat >= 3 {
			tspLevelGlow(p, r, heat, frame)
		}
		w := max(1, int(r.W+0.5))
		if f.width != w || f.heat != heat || f.dark != dark || f.frame != frame {
			if f.pixels[0] == nil || f.pixels[0].Rect.Dx() < w {
				bounds := image.Rect(0, 0, (int(track)+64)&^63, tspLevelHeight)
				for i := range f.pixels {
					f.pixels[i] = image.NewRGBA(bounds)
				}
			}
			f.width, f.heat, f.dark, f.frame = w, heat, dark, frame
			img := f.pixels[0]
			f.paint(img, colors[0], colors[1], t)
			if f.bitmap == nil {
				f.bitmap = ui.NewBitmap(img)
			} else {
				f.bitmap.Update(img)
			}
			f.pixels[0], f.pixels[1] = f.pixels[1], img
		}
		p.Clip(r, 13, func() {
			p.ImageRegion(f.bitmap, ui.Rect{W: float32(w), H: tspLevelHeight}, r, ui.ImageOptions{})
		})
	}
	p.Clip(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H / 2}, 0, func() {
		p.Stroke(r, ui.RGBA(255, 255, 255, 0.18), 13, 1)
	})
}

func tspLevelGlow(p *ui.Painter, r ui.Rect, heat int, frame int64) {
	if heat == 5 {
		a := float32(1)
		if frame != 0 {
			a = [...]float32{0.7, 0.85, 1, 0.85}[frame*5/24%4]
		}
		p.Shadow(r, 13, 0, 0, 18, 2, ui.RGBA(255, 160, 60, 0.65*a))
		p.Shadow(r, 13, 0, 0, 6, 0, ui.RGBA(240, 68, 26, 0.8*a))
		return
	}
	period := int64(72) // 2.4s out, 2.4s back
	if heat == 4 {
		period = 42
	}
	a := float32(1)
	if frame != 0 {
		phase := frame % (2 * period)
		a = 0.45 + 0.55*tspLevelEase(float32(min(phase, 2*period-phase))/float32(period))
	}
	if heat == 3 {
		p.Shadow(r, 13, 0, 0, 10, 0, ui.RGBA(146, 104, 247, 0.45*a))
	} else {
		p.Shadow(r, 13, 0, 0, 14, 1, ui.RGBA(232, 65, 143, 0.55*a))
	}
}

func (f *tspLevelFlux) paint(img *image.RGBA, lo, hi ui.Color, t float64) {
	heat := float32(f.heat) / 5
	drift := float32(1+int(heat*heat*14)) * 16 / 60 * float32(t)
	pulse := 0.85 + 0.15*float32(math.Sin(t*2*math.Pi*(0.5+float64(int(heat*3)))))
	wisps := 0.4 * tspFluxSmooth(max(0, min(1, (heat-0.25)/0.45)))
	for x := range f.width {
		u := float32(x) + 0.5
		base := lo.Mix(hi, tspFluxSmooth(u/float32(f.width)))
		front := tspFluxSmooth(max(0, 1-(float32(f.width)-u)/22)) * (0.12 + 0.3*heat) * pulse
		q := u/38 - drift
		a, b, s := tspFluxAt(0, q)
		c, d, v := tspFluxAt(1, 2*q-drift)
		for y := range tspLevelHeight {
			n := 0.65*(a[y]+(b[y]-a[y])*s) + 0.35*(c[y]+(d[y]-c[y])*v)
			energy := 1 + (0.05+0.2*heat)*(2*n-1)
			wisp := float32(0)
			if wisps > 0 {
				ridge := 1 - float32(math.Abs(float64(2*n-1)))
				r2 := ridge * ridge
				r4 := r2 * r2
				wisp = wisps * r4 * r4 * r2
				for range 5 - f.heat {
					wisp *= r4
				}
			}
			flame, fire := ui.Color{}, float32(0)
			if f.heat == 5 {
				k := n + (1-(float32(y)+0.5)/tspLevelHeight)*0.35
				flame = lo.Mix(hi, tspFluxSmooth(max(0, min(1, (k-0.2)/0.7))))
				fire = (1 - front) * 0.75
			}
			stream := 1 - front - fire
			gain, white := energy*(1-wisp)*stream, (wisp*stream+front)*255
			i := y*img.Stride + 4*x
			pix := img.Pix[i : i+4]
			pix[0] = uint8(min(255, gain*float32(base.R)+fire*float32(flame.R)+white))
			pix[1] = uint8(min(255, gain*float32(base.G)+fire*float32(flame.G)+white))
			pix[2] = uint8(min(255, gain*float32(base.B)+fire*float32(flame.B)+white))
			pix[3] = 255
		}
	}
	if f.heat == 5 {
		// Sparks ride a faster, much sparser lattice than the flames.
		for col := -int(6*drift) - 1; ; col++ {
			x := int((float32(col) + 6*drift + 0.5) * 7)
			if x >= f.width {
				break
			}
			for row := range 4 {
				h := tspFluxHash(col+41, row+17)
				if x < 0 || h < 0.85 {
					continue
				}
				light := 0.5 + 0.5*math.Sin((t*2.5+float64(h))*2*math.Pi)
				y := row*7 + 3
				for yy := y - 1; yy <= y+1; yy++ {
					for xx := max(0, x-1); xx <= min(f.width-1, x+1); xx++ {
						i := yy*img.Stride + 4*xx
						add := int(255*light) >> ((xx-x)*(xx-x) + (yy-y)*(yy-y))
						pix := img.Pix[i : i+3]
						pix[0] = uint8(min(255, int(pix[0])+add))
						pix[1] = uint8(min(255, int(pix[1])+add*86/100))
						pix[2] = uint8(min(255, int(pix[2])+add*60/100))
					}
				}
			}
		}
	}
}
