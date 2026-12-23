package main

import (
	"log"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A terminal placement supplies the scroll displacement, not the size
// or the position of the live transcript. The latter are in layout pixels.
// Row feedback is lossy (rounded, clamped and asynchronous) and must never
// feed back into what the user is reading.
type tspViewport struct {
	id     string
	root   *rex.TSPNode
	settle tspSettle
	need   int
	top    float32 // last laid-out origin relative to the terminal marker
	placed bool
	// The terminal may reset to the bottom on a resize. Restore only
	// a position that was held before the reflow, never a user jump.
	reading, reflow bool
	correction      float32
	clock           time.Time
	from            float32
	decay           float32
	report          tspRowReport
}

func (p *Pane) viewport(sf *rex.Surface) *tspViewport {
	v := p.tspViews[sf.Image]
	if v == nil || v.root != sf.Root || v.id != sf.ID {
		if p.tspViews == nil {
			p.tspViews = make(map[uint32]*tspViewport)
		}
		v = &tspViewport{id: sf.ID, root: sf.Root}
		p.tspViews[sf.Image] = v
	}
	return v
}

// Explicit navigation always wins over restoring the previous viewport.
func (p *Pane) tspNavigate() {
	for _, v := range p.tspViews {
		v.reading, v.reflow = false, false
	}
}

// The terminal scrolls in rows, the transcript in layout pixels. During
// the handoff from following to reading, a resize echo can already have
// moved the terminal's marker at the last paint, while the wheel event's
// displacement has yet to paint. Rebase that marker without moving the
// reading line. Once scrolling, use the actual (also fractional) movement.
func (v *tspViewport) readingBox(atBottom bool, previous, current float32) float32 {
	if atBottom {
		v.correction = 0
		return current
	}
	if previous != current && v.correction != 0 {
		previous += v.correction
		v.correction = 0
	}
	return previous
}

// A fold leaves spare rows in the terminal's scrollback. As the tool
// grows again those rows are reused, so the distance to the end changes
// even though the terminal didn't scroll. Keep the thumb and the user's
// next wheel notch at the actual reading distance. Do not count this
// correction as wheel movement on the following paint.
func (v *tspViewport) matchDistance(p *Pane, distance, cell float32, below int) {
	// Reading stays distinct from following until the reader returns.
	want := max(1, int(math.Round(float64(distance/cell))))
	if want != below {
		p.term.ScrollRows(below - want)
		v.correction = float32(p.term.LinesBelow()-below) * cell
	}
}

// Gliding the origin itself would also glide the terminal's padding and
// lag behind manual scrolling. Instead, release the height of the visible
// end of the column towards its natural height. The child never shrinks
// to this limit: it wraps, paints and reports its real size throughout.
// A maximum (not a fixed height) lets a fold shrink in the very same
// layout, without leaving an empty viewport for a frame.
func (v *tspViewport) follow(c *ui.Context, end ui.Element, shown, natural, screen float32) {
	if now := c.Now(); now != v.clock {
		// A refresh can run several passes at one timestamp. Advance
		// once, from the position on entry, not once per layout.
		dt := now.Sub(v.clock)
		v.clock, v.from = now, shown
		v.decay = float32(math.Exp(-float64(dt) / float64(38*time.Millisecond)))
	}
	if shown <= 0 || natural <= 0 || screen <= 0 || natural-shown > screen {
		return // initial layout or a new screenful, not incremental output
	}
	// A first-order response does not restart at every token, cannot
	// overshoot and has the same time constant at any refresh rate.
	lag := (natural - v.from) * v.decay
	if lag > 0.25 {
		c.AnimationFrame()
	} else {
		lag = 0
	}
	end.MaxHeight(natural - lag).Clip()
}

// Only one request per surface may cross the connection at a time. In
// particular A -> B -> A needs the final A even if the mirror still says
// A. Coalesce changes behind the in-flight call, not behind its echo.
type tspRowReport struct {
	want, sent tspSize
	busy       bool
}

func (r *tspRowReport) next(size, mirror tspSize) bool {
	r.want = size
	if r.busy || size == r.sent || r.sent.rows == 0 && size == mirror {
		return false
	}
	r.sent, r.busy = size, true
	return true
}

func (a *App) reportRows(p *Pane, v *tspViewport, image uint32, size, mirror tspSize) {
	stream := p.stream
	if stream == nil || !v.report.next(size, mirror) {
		return
	}
	if tspLayoutLog != nil {
		tspLayoutLog.Printf("f=%d %s sent rows=%d dock=%d", a.drawn, v.id, size.rows, size.dock)
	}
	go func() {
		err := stream.TSPSize(v.id, size.rows, size.dock)
		a.update(func() {
			if p.closed || p.stream != stream || p.tspViews[image] != v {
				return
			}
			v.report.busy = false
			if err != nil {
				log.Printf("tsp: reporting surface size: %v", err)
			}
			// A newer measurement wins even if the pane was hidden
			// in the meantime. Never retry the same failed RPC in a loop.
			if want := v.report.want; want != size {
				a.reportRows(p, v, image, want, size)
			}
		})
	}()
}

func tspMeasuredSize(height, dock, cell float32, most int) (tspSize, int) {
	rows := func(h float32) int { return int(math.Ceil(float64(h/cell - 0.01))) }
	need := rows(height + 8)
	size := tspSize{need, rows(dock)}
	if most > 0 {
		size.dock = min(size.dock, most-1)
		size.rows = min(need, most-size.dock)
	}
	return size, need
}
