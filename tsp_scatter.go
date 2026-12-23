package main

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The chart owns its geometry. A pointer move only needs to pick among the
// painted centers; neither it nor an animation frame reparses the wire data.
type tspScatterPlot struct {
	node       *rex.TSPNode
	rev        uint64
	start      time.Time
	dots       []scatterDot
	groups     []string
	front      []int
	labels     []int
	x, y       scatterAxis
	palette    [10]ui.Color
	accent, bg ui.Color

	font      ui.Font
	w, h      float32
	plot      ui.Rect
	line      [][2]float32
	length    float32
	placed    []scatterLabel
	hot, last int
	hoverAt   time.Time
}

type scatterDot struct {
	x, y, size                  float64
	u, v, cx, cy, r             float32
	id, label, tag, tone, title string
	group                       int
	front, selected             bool
}

type scatterAxis struct {
	lo, hi     float64
	log        bool
	name, unit string
	ticks      []scatterTick
}

type scatterTick struct {
	at   float32
	text string
}

func (a *App) tspScatter(c, key *ui.Context, k *colors, n *rex.TSPNode, selectPoint func(string)) ui.Element {
	h := float32(192)
	switch workStr(n, "size") {
	case "sm":
		h = 135
	case "lg":
		h = 245
	}
	chart := ui.Column(key).FillWidth().Height(h).Shrink(0).Gap(6).Clip()
	s := ui.Local(chart, "scatter", func() tspScatterPlot {
		return tspScatterPlot{start: c.Now(), hot: -1, last: -1}
	})
	if s.node != n || s.rev != n.Rev {
		s.load(n)
	}
	accent, ok := a.spanColor(k, workStr(n, "token"))
	if !ok {
		accent, _ = a.spanColor(k, "accent")
	}
	if bg := a.surfaceBg(k); s.accent != accent || s.bg != bg {
		s.accent, s.bg = accent, bg
		s.colors(k)
	}
	font := ui.Font{Family: a.tspLook().font, Size: a.tspText(11)}
	if font != s.font {
		s.font, s.w = font, 0
	}
	motion := a.tspMotion()
	chart.Children(func() {
		plot := ui.Box(c.Key("plot")).FillWidth().Grow(1).MinHeight(0).Clip()
		x, y, over := plot.PointerPosition()
		clicked := plot.Clicked()
		hot := -1
		if over && (plot.Hovered() || clicked) {
			hot = s.hit(x, y)
		}
		if hot != s.hot {
			s.last, s.hot, s.hoverAt = s.hot, hot, c.Now()
		}
		if hot >= 0 {
			d := &s.dots[hot]
			if d.title == "" {
				d.title = scatterValue(d.x, s.x.unit) + " · " + scatterValue(d.y, s.y.unit)
				if d.label != "" {
					d.title = d.label + " · " + d.title
				}
			}
			plot.Tooltip(d.title)
			if d.id != "" && selectPoint != nil {
				plot.Cursor(ui.CursorPointer)
				if clicked {
					selectPoint(d.id)
				}
			}
		}
		plot.Draw(func(p *ui.Painter, r ui.Rect) {
			if len(s.dots) > 0 && r.W > 0 && r.H > 0 {
				s.paint(p, r, k, motion)
			}
		})
		if len(s.groups) != 0 {
			ui.Scroll(c.Key("legend")).FillWidth().MaxHeight(h * 0.45).Shrink(0).Children(func() {
				ui.Row(c).FillWidth().Wrap().GapX(12).GapY(3).Children(func() {
					for i, name := range s.groups {
						ui.Row(c.Key(i)).Gap(5).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(s.palette[i%len(s.palette)])
							ui.Text(c, name).Font(font.Family).FontSize(font.Size).TextColor(k.textMuted).NoWrap()
						})
					}
				})
			})
		}
	})
	return chart
}

// First appearance assigns the colors. In the model chart Assigned comes
// first, so it takes the chart's accent rather than a family color.
func (s *tspScatterPlot) colors(k *colors) {
	s.palette[0] = s.accent
	r, g, b := float64(s.accent.R), float64(s.accent.G), float64(s.accent.B)
	hue := math.Atan2(math.Sqrt(3)*(g-b), 2*r-g-b) * 180 / math.Pi
	for i, turn := range [...]float32{60, 120, 180, 240, 300, 30, 150, 210, 330} {
		col := ui.RGB(cssHSL(float32(hue)+turn, 0.68, 0.52))
		s.palette[i+1] = legible(col, s.bg, k.text, 3)
	}
}

func (s *tspScatterPlot) load(n *rex.TSPNode) {
	s.node, s.rev, s.w = n, n.Rev, 0
	s.hot, s.last = -1, -1
	s.x = scatterAxis{name: workStr(n, "xLabel"), unit: workStr(n, "xUnit"), log: workFlag(n, "xLog")}
	s.y = scatterAxis{name: workStr(n, "yLabel"), unit: workStr(n, "yUnit")}
	selected := workStr(n, "selected")
	items, _ := n.Props["points"].([]any)
	s.dots = slices.Grow(s.dots[:0], len(items))
	s.groups, s.labels = s.groups[:0], s.labels[:0]
	largest := 0.0
	for _, item := range items {
		m, _ := item.(map[string]any)
		x, xok := m["x"].(float64)
		y, yok := m["y"].(float64)
		if !xok || !yok || math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) || s.x.log && x <= 0 {
			continue
		}
		d := scatterDot{x: x, y: y}
		d.id, _ = m["id"].(string)
		d.label, _ = m["label"].(string)
		d.title, _ = m["title"].(string)
		d.tag, _ = m["tag"].(string)
		d.tone, _ = m["tone"].(string)
		d.selected = selected != "" && d.id == selected
		if size, _ := m["size"].(float64); size > 0 && !math.IsInf(size, 0) {
			d.size, largest = size, max(largest, size)
		}
		if group, _ := m["group"].(string); group != "" {
			d.group = slices.Index(s.groups, group)
			if d.group < 0 {
				d.group = len(s.groups)
				s.groups = append(s.groups, group)
			}
		}
		if len(s.dots) == 0 {
			s.x.lo, s.x.hi, s.y.lo, s.y.hi = x, x, y, y
		} else {
			s.x.lo, s.x.hi = min(s.x.lo, x), max(s.x.hi, x)
			s.y.lo, s.y.hi = min(s.y.lo, y), max(s.y.hi, y)
		}
		s.dots = append(s.dots, d)
	}
	s.front = s.front[:0]
	if len(s.dots) == 0 {
		return
	}
	s.x.scale(0.06, 0.06, 5)
	s.y.scale(0.08, 0.14, 4)
	s.frontier(workStr(n, "frontier"))
	for i := range s.dots {
		d := &s.dots[i]
		d.u, d.v = s.x.place(d.x), 1-s.y.place(d.y)
		d.r = 3
		if largest > 0 {
			d.r = float32(math.Sqrt(9 + 55*(d.size/largest)))
		}
		if d.tag != "" || d.label != "" && (d.selected || d.front) {
			s.labels = append(s.labels, i)
		}
	}
	slices.SortStableFunc(s.labels, func(i, j int) int {
		a, b := &s.dots[i], &s.dots[j]
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(a.v, b.v))
	})
}

func (d *scatterDot) rank() int {
	if d.selected {
		return 0
	}
	if d.tag != "" {
		return 1
	}
	return 2
}

// Sweep from the preferred x end, best y first within a column. Only
// improvements survive, except that coincident points all share the line.
func (s *tspScatterPlot) frontier(corner string) {
	switch corner {
	case "up-left", "down-left", "up-right", "down-right":
	default:
		return
	}
	right, up := strings.HasSuffix(corner, "right"), strings.HasPrefix(corner, "up")
	s.front = slices.Grow(s.front, len(s.dots))
	for i := range s.dots {
		s.front = append(s.front, i)
	}
	slices.SortFunc(s.front, func(i, j int) int {
		a, b := &s.dots[i], &s.dots[j]
		x, y := cmp.Compare(a.x, b.x), cmp.Compare(a.y, b.y)
		if right {
			x = -x
		}
		if up {
			y = -y
		}
		return cmp.Or(x, y)
	})
	var best *scatterDot
	keep := s.front[:0]
	for _, i := range s.front {
		d := &s.dots[i]
		if best == nil || up && d.y > best.y || !up && d.y < best.y || d.x == best.x && d.y == best.y {
			d.front, best = true, d
			keep = append(keep, i)
		}
	}
	s.front = keep
	if right {
		slices.Reverse(s.front)
	}
}

func (a *scatterAxis) place(v float64) float32 {
	if a.log {
		v = math.Log10(v)
	}
	t := (v - a.lo) / (a.hi - a.lo)
	if math.IsNaN(t) {
		return 0.5
	}
	return float32(min(1, max(0, t)))
}

// Store log bounds in decades. Prefer ticks at 1, 2 and 5 per decade,
// falling back to linear tick values for a tight cluster within one step.
func (a *scatterAxis) scale(before, after float64, limit int) {
	if a.log {
		a.lo, a.hi = math.Log10(a.lo), math.Log10(a.hi)
	}
	if a.hi-a.lo <= 2.22e-16*max(1, math.Abs(a.lo)) {
		delta := math.Abs(a.lo) / 10
		if a.log {
			delta = 0.5
		} else if delta == 0 {
			delta = 1
		}
		a.lo, a.hi = a.lo-delta, a.hi+delta
	}
	span := a.hi - a.lo
	a.lo, a.hi = a.lo-before*span, a.hi+after*span
	lo, hi := a.lo, a.hi
	add := func(v float64) {
		a.ticks = append(a.ticks, scatterTick{a.place(v), scatterValue(v, a.unit)})
	}
	if a.log {
		lo, hi = math.Pow(10, lo), math.Pow(10, hi)
		first, last := int(math.Ceil(a.lo)), int(math.Floor(a.hi))
		if last-first+1 >= 3 {
			step := (last - first + limit) / limit
			for e := first; e <= last; e += step {
				if v := math.Pow10(e); v > 0 && !math.IsInf(v, 0) {
					add(v)
				}
			}
			return
		}
		var steps []float64
		for e := first - 1; e <= last; e++ {
			for _, multiple := range [...]float64{1, 2, 5} {
				if v := multiple * math.Pow10(e); v >= lo && v <= hi && v > 0 && !math.IsInf(v, 0) {
					steps = append(steps, v)
				}
			}
		}
		if len(steps) > limit {
			for e := first; e <= last; e++ {
				add(math.Pow10(e))
			}
			return
		}
		if len(steps) >= 2 {
			for _, v := range steps {
				add(v)
			}
			return
		}
	}
	raw := (hi - lo) / float64(limit-1)
	base := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, multiple := range [...]float64{1, 2, 2.5, 5, 10} {
		step := multiple * base
		if step < raw || step <= 0 || math.IsInf(step, 0) {
			continue
		}
		start := math.Ceil(lo / step)
		for j := range limit {
			if v := (start + float64(j)) * step; v <= hi && (!a.log || v > 0) {
				add(v)
			}
		}
		break
	}
}

func scatterValue(v float64, unit string) string {
	abs, sign, suffix := math.Abs(v), "", ""
	if v < 0 {
		sign = "−"
	}
	switch {
	case abs >= 1e9:
		abs, suffix = abs/1e9, "B"
	case abs >= 1e6:
		abs, suffix = abs/1e6, "M"
	case abs >= 1e3:
		abs, suffix = abs/1e3, "k"
	}
	digits := 2
	if abs >= 100 {
		digits = 0
	} else if abs >= 10 || suffix != "" {
		digits = 1
	}
	text := strconv.FormatFloat(abs, 'f', digits, 64)
	if abs > 0 && abs < 0.01 {
		text = strconv.FormatFloat(abs, 'g', 3, 64)
	} else if digits > 0 {
		text = strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
	}
	text += suffix
	switch unit {
	case "$", "€", "£", "¥":
		return sign + unit + text
	case "", "%", "×", "°":
		return sign + text + unit
	default:
		return sign + text + " " + unit
	}
}

func (s *tspScatterPlot) hit(x, y float32) int {
	if s.w <= 0 {
		return -1
	}
	best, dist := -1, float32(math.Inf(1))
	for i := range s.dots {
		d := &s.dots[i]
		dx, dy, reach := x-d.cx, y-d.cy, d.r+4
		r2 := dx*dx + dy*dy
		if r2 > reach*reach || r2 > dist || r2 == dist && best >= 0 && s.dots[best].selected {
			continue
		}
		best, dist = i, r2
	}
	return best
}

// Local coordinates keep moving the picker independent of label placement.
type scatterLabel struct {
	index                    int
	box                      ui.Rect
	name, tag                ui.Span
	nameW, nameH, tagW, tagH float32
	left                     bool
}

func (s *tspScatterPlot) fit(p *ui.Painter, w, h float32, tick ui.Span) {
	s.w, s.h = w, h
	tick.Text = s.y.name
	gutter, _ := p.MeasureText(0, tick)
	for _, t := range s.y.ticks {
		tick.Text = t.text
		tw, _ := p.MeasureText(0, tick)
		gutter = max(gutter, tw)
	}
	gutter = min(gutter+8, w*0.3)
	s.plot = ui.Rect{X: gutter, Y: 5, W: max(0, w-gutter-5), H: max(0, h-12-1.6*tick.Size)}
	for i := range s.dots {
		d := &s.dots[i]
		d.cx, d.cy = s.plot.X+s.plot.W*d.u, s.plot.Y+s.plot.H*d.v
	}
	s.length, s.line = 0, s.line[:0]
	for _, i := range s.front {
		d := &s.dots[i]
		if n := len(s.line); n > 0 {
			prev := s.line[n-1]
			s.length += float32(math.Hypot(float64(d.cx-prev[0]), float64(d.cy-prev[1])))
		}
		s.line = append(s.line, [2]float32{d.cx, d.cy})
	}
	s.placed = s.placed[:0]
	for _, i := range s.labels {
		s.placeLabel(p, i)
	}
}

func scatterOver(a, b ui.Rect) bool {
	return a.X < b.X+b.W+1 && b.X < a.X+a.W+1 && a.Y < b.Y+b.H+1 && b.Y < a.Y+a.H+1
}

// Selected and tagged names win. Prefer the right, then the left; pinned
// names may cover other dots when neither side is clear, never other names.
func (s *tspScatterPlot) placeLabel(p *ui.Painter, i int) {
	d := &s.dots[i]
	gap := d.r + 4
	room := max(d.cx-s.plot.X, s.plot.X+s.plot.W-d.cx) - gap
	if room < 12 {
		return
	}
	l := scatterLabel{index: i}
	l.name = ui.Span{Text: d.label, Font: s.font.Family, Size: s.font.Size, PaddingX: 2, Radius: 3}
	if d.selected {
		l.name.Weight = 500
	}
	l.tag = ui.Span{Text: d.tag, Font: s.font.Family, Size: s.font.Size * 10 / 11, Weight: 600, PaddingX: 2, Radius: 3}
	measure := func(sp *ui.Span) (float32, float32) {
		if sp.Text == "" {
			return 0, 0
		}
		w, h := p.MeasureText(0, *sp)
		if w > room && d.rank() < 2 {
			parts := cutSpans(p, room, []ui.Span{*sp}, false)
			var text strings.Builder
			for _, part := range parts {
				text.WriteString(part.Text)
			}
			sp.Text = text.String()
			w, h = p.MeasureText(0, *sp)
		}
		return w, h
	}
	l.nameW, l.nameH = measure(&l.name)
	l.tagW, l.tagH = measure(&l.tag)
	l.box.W, l.box.H = max(l.nameW, l.tagW), l.nameH+l.tagH
	if l.box.W > room || l.box.H > s.plot.Y+s.plot.H {
		return
	}
	l.box.Y = max(0, min(d.cy+l.nameH/2-l.box.H, s.plot.Y+s.plot.H-l.box.H))
	var fallback scatterLabel
	for _, left := range [...]bool{false, true} {
		l.left, l.box.X = left, d.cx+gap
		if left {
			l.box.X = d.cx - gap - l.box.W
		}
		if l.box.X < s.plot.X || l.box.X+l.box.W > s.plot.X+s.plot.W {
			continue
		}
		busy := false
		for j := range s.placed {
			if scatterOver(l.box, s.placed[j].box) {
				busy = true
				break
			}
		}
		if busy {
			continue
		}
		if d.rank() < 2 && fallback.box.W == 0 {
			fallback = l
		}
		for j := range s.dots {
			q := &s.dots[j]
			if !(q.front || q.selected || q.tag != "") || q.cx == d.cx && q.cy == d.cy {
				continue
			}
			if scatterOver(l.box, ui.Rect{X: q.cx - q.r, Y: q.cy - q.r, W: 2 * q.r, H: 2 * q.r}) {
				busy = true
				break
			}
		}
		if !busy {
			s.placed = append(s.placed, l)
			return
		}
	}
	if fallback.box.W > 0 {
		s.placed = append(s.placed, fallback)
	}
}

func (s *tspScatterPlot) axes(p *ui.Painter, r ui.Rect, k *colors, sp ui.Span) {
	x, y := r.X+s.plot.X, r.Y+s.plot.Y
	right, bottom := x+s.plot.W, y+s.plot.H
	grid := k.text.Alpha(0.1)
	sp.Color = k.textMuted
	top, end := r.Y, r.X+r.W
	if s.y.name != "" {
		sp.Text = s.y.name
		w, h := p.MeasureText(0, sp)
		p.RichText(x-w-6, y, 0, sp)
		top = y + h + 2
	}
	if s.x.name != "" {
		sp.Text = s.x.name
		w, _ := p.MeasureText(0, sp)
		p.RichText(right-w, bottom+5, 0, sp)
		end = right - w - 6
	}
	for _, t := range slices.Backward(s.y.ticks) {
		cy := bottom - t.at*s.plot.H
		for xx := x; xx < right; xx += 7 {
			p.Line(xx, cy, min(xx+3, right), cy, 1, grid)
		}
		sp.Text = t.text
		w, h := p.MeasureText(0, sp)
		if cy-h/2 >= top {
			p.RichText(x-w-6, cy-h/2, 0, sp)
			top = cy + h/2 + 2
		}
	}
	start := r.X
	for _, t := range s.x.ticks {
		cx := x + t.at*s.plot.W
		for yy := y; yy < bottom; yy += 7 {
			p.Line(cx, yy, cx, min(yy+3, bottom), 1, grid)
		}
		sp.Text = t.text
		w, _ := p.MeasureText(0, sp)
		if cx-w/2 >= start && cx+w/2 <= end {
			p.RichText(cx-w/2, bottom+5, 0, sp)
			start = cx + w/2 + 5
		}
	}
	p.Line(x, y, x, bottom, 1, k.text.Alpha(0.2))
	p.Line(x, bottom, right, bottom, 1, k.text.Alpha(0.2))
}

func scatterEase(t float32) float32 {
	u := 1 - min(1, max(0, t))
	return 1 - u*u*u
}

func (s *tspScatterPlot) paint(p *ui.Painter, r ui.Rect, k *colors, motion bool) {
	tick := ui.Span{Font: s.font.Family, Size: s.font.Size * 10 / 11}
	if r.W != s.w || r.H != s.h {
		s.fit(p, r.W, r.H, tick)
	}
	if s.plot.W <= 0 || s.plot.H <= 0 {
		return
	}
	s.axes(p, r, k, tick)
	elapsed, hover := float32(1100), float32(1)
	if motion {
		elapsed = float32(p.Now().Sub(s.start).Milliseconds())
		hover = scatterEase(float32(p.Now().Sub(s.hoverAt).Milliseconds()) / 160)
		if elapsed < 1100 || hover < 1 {
			p.AnimationFrame()
		}
	}
	if s.length > 0 && elapsed > 200 {
		p.Transform(ui.Translation(r.X, r.Y), 0, 0, func() {
			if elapsed < 1100 {
				remaining := s.length * scatterEase((elapsed-200)/900)
				for i := 1; i < len(s.line); i++ {
					a, b := s.line[i-1], s.line[i]
					dx, dy := b[0]-a[0], b[1]-a[1]
					length := float32(math.Hypot(float64(dx), float64(dy)))
					if remaining < length {
						f := remaining / length
						s.line[i] = [2]float32{a[0] + f*dx, a[1] + f*dy}
						p.StrokePolyline(s.line[:i+1], 1.25, k.textMuted)
						s.line[i] = b
						return
					}
					remaining -= length
				}
			}
			p.StrokePolyline(s.line, 1.25, k.textMuted)
		})
	}
	// Layer the dim field, frontier, selection and hover, in that order.
	for layer := range 4 {
		for i := range s.dots {
			d := &s.dots[i]
			z := 0
			switch {
			case i == s.hot:
				z = 3
			case d.selected:
				z = 2
			case d.front:
				z = 1
			}
			if layer != z {
				continue
			}
			pop := scatterEase((elapsed - float32(min(i, 40)*10)) / 360)
			if pop <= 0 {
				continue
			}
			grow := float32(0)
			if i == s.hot {
				grow = hover
			} else if i == s.last {
				grow = 1 - hover
			}
			rad := d.r * pop * (1 + 0.3*grow)
			box := func(radius float32) ui.Rect {
				return ui.Rect{X: r.X + d.cx - radius, Y: r.Y + d.cy - radius, W: 2 * radius, H: 2 * radius}
			}
			col := s.palette[d.group%len(s.palette)].Alpha(pop)
			switch {
			case d.selected:
				p.Fill(box(rad+2), col.Alpha(0.3), rad+2)
				p.Stroke(box(rad+3.5), k.text.Alpha(pop), rad+3.5, 1.5)
			case d.front:
				p.Fill(box(rad+1.5), col.Alpha(0.25), rad+1.5)
			case len(s.front) > 0:
				col = col.Alpha(0.3 + 0.7*grow)
			}
			p.Fill(box(rad), col, rad)
		}
	}
	if elapsed <= 300 {
		return
	}
	fade := scatterEase((elapsed - 300) / 320)
	for i := range s.placed {
		l := &s.placed[i]
		d := &s.dots[l.index]
		draw := func(sp ui.Span, w, offset float32, col ui.Color) {
			if sp.Text == "" {
				return
			}
			x := r.X + l.box.X
			if l.left {
				x += l.box.W - w
			}
			sp.Color, sp.Background = col.Alpha(fade), k.panel.Alpha(0.9*fade)
			p.RichText(x, r.Y+l.box.Y+offset, 0, sp)
		}
		name := k.textMuted
		if d.selected {
			name = k.text
		}
		draw(l.name, l.nameW, l.tagH, name)
		draw(l.tag, l.tagW, 0, elTone(k, d.tone))
	}
}
