package main

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"gorex/internal/rex"
)

// Capture at the stream boundary; completing a send posts back to the
// same queue a window without a native event loop uses.
func tspTestEvents(a *App, p *Pane, sf *rex.Surface) func() []map[string]any {
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	p.surfaces = p.mirror.List()
	var got []map[string]any
	p.tspOut.send = func(v any) error {
		got = append(got, v.(map[string]any))
		return nil
	}
	return func() []map[string]any {
		timeout := time.Now().Add(3 * time.Second)
		for len(p.tspOut.queue) != 0 || p.tspOut.draining {
			if time.Now().After(timeout) {
				panic("timed out waiting for TSP delivery")
			}
			runtime.Gosched()
			a.runPosted()
		}
		return got
	}
}

func TestTSPDispatch(t *testing.T) {
	for _, mode := range []string{"ok", "closed", "removed", "detached", "reset", "noListen", "failure", "full"} {
		t.Run(mode, func(t *testing.T) {
			a, p := new(App), &Pane{stream: new(rex.Stream)}
			n := &rex.TSPNode{ID: "m", Kind: "menu"}
			sf := &rex.Surface{ID: "s", Image: 8, Root: n}
			events := tspTestEvents(a, p, sf)
			first, release := make(chan struct{}), make(chan struct{})
			send := p.tspOut.send
			p.tspOut.send = func(v any) error {
				if v.(map[string]any)["open"] == true {
					close(first)
					<-release
					if mode == "failure" {
						return errors.New("refused")
					}
				}
				return send(v)
			}
			a.tspDispatch(p, sf, n, map[string]any{"ev": "toggle", "open": true})
			<-first
			choice := map[string]any{"ev": "action", "act": "logs"}
			a.tspDispatch(p, sf, n, choice, map[string]any{"ev": "toggle", "open": false})
			choice["act"] = "bad"
			switch mode {
			case "closed":
				p.surfaces[0].Closed = true
			case "removed":
				p.mirror.Reset(&rex.SurfaceSet{})
			case "detached":
				p.stream = new(rex.Stream)
			case "reset":
				sf.Root = &rex.TSPNode{ID: "m", Kind: "menu"}
				p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
			case "noListen":
				p.surfaces[0].NoListen = true
			case "full":
				for range 63 {
					a.tspDispatch(p, sf, n, choice)
				}
			}
			close(release)
			got := events()
			if mode == "ok" {
				if len(got) != 3 || got[0]["open"] != true || got[1]["sf"] != "s" || got[1]["id"] != "m" || got[1]["act"] != "logs" || got[2]["open"] != false {
					t.Fatalf("delivery: %v", got)
				}
			} else if mode == "failure" && len(got) != 0 || mode != "failure" && (len(got) != 1 || got[0]["open"] != true) {
				t.Fatalf("dependent event after %s: %v", mode, got)
			}
		})
	}
}
