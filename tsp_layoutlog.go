package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspLayoutLog logs how live surfaces with a dock are laid out, while
// GOREX_TSPLOG names a file when GoRex starts: a line each time what
// places the transcript changes (the anchor, the rows the server gave,
// the dock's height, the content's), and each size sent to the server,
// to find what moves the transcript while a turn runs or a key is typed.
var tspLayoutLog = func() *log.Logger {
	path := os.Getenv("GOREX_TSPLOG")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	return log.New(f, "", log.Ltime|log.Lmicroseconds)
}()

// Sample at paint, not during the (possibly repeated) builds that see
// the previous layout. Keep the content out of the log. This measures
// view construction through transcript paint, not GPU presentation.
func (a *App) traceTranscript(el ui.Element, held, following bool, image uint32, version uint64, y float32) {
	frame, start := a.drawn, a.tspFrameStart
	el.DrawOver(func(_ *ui.Painter, r ui.Rect) {
		tspLayoutLog.Printf("paint f=%d image=%d v=%d held=%t tail=%t anchor=%.2f y=%.2f h=%.2f us=%d",
			frame, image, version, held, following, y, r.Y, r.H, time.Since(start).Microseconds())
	})
}

// logSurfaceLayout logs a docked surface's layout in this frame when it
// differs from the one logged last for the surface.
func (a *App) logSurfaceLayout(p *Pane, sf *rex.Surface, pl terminal.AppPlacement, screenRows int, cut bool, dockH, contentH float32, box ui.Rect) {
	line := fmt.Sprintf("%s anchor=%d y=%.1f screen=%d cut=%v rows=%d dock=%d spare=%d most=%d dockH=%.1f contentH=%.1f boxY=%.1f boxH=%.1f",
		sf.ID, pl.Row, pl.Rect.Y, screenRows, cut, sf.Rows, sf.Dock, sf.Spare, sf.Most, dockH, contentH, box.Y, box.H)
	key := fmt.Sprintf("%p/%d", p, sf.Image)
	if a.tspLogged[key] == line {
		return
	}
	if a.tspLogged == nil {
		a.tspLogged = map[string]string{}
	}
	a.tspLogged[key] = line
	tspLayoutLog.Printf("f=%d %s", a.drawn, line)
}
