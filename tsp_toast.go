package main

import (
	"fmt"
	"time"

	"gorex/internal/rex"

	"github.com/egoist/mygo/ui"
)

// toastNode is the toast node a window toast shows: its surface and id.
type toastNode struct {
	sf    string
	image uint32
	id    string
}

// tspToast shows a program's toast (a toast node it added, or gave new
// text, h) as the window's toasts show: for its ttl, 4 seconds without
// one; one with an action with a button that sends it, until it is
// closed or its node goes (sweepToasts).
func (a *App) tspToast(p *Pane, h rex.SurfaceHint) {
	n := p.mirror.Node(h.SF, h.Image, h.ID)
	if n == nil {
		return
	}
	s, _ := n.Props["text"].(string)
	text := tspPlain(n.Props["text"], s)
	if text == "" {
		return
	}
	id := fmt.Sprintf("tsp-toast/%p/%d/%s/%s", p, h.Image, h.SF, h.ID)
	t := ui.Toast{ID: id, Title: text}
	if ttl, _ := n.Props["ttl"].(float64); ttl > 0 {
		t.Timeout = time.Duration(ttl) * time.Millisecond
	}
	if act, _ := n.Props["action"].(string); act != "" {
		label, _ := n.Props["label"].(string)
		if label == "" {
			label = act
		}
		stream, ev := p.stream, map[string]any{"ev": "action", "sf": h.SF, "id": h.ID, "act": act}
		t.Action, t.Timeout = label, -1
		t.OnAction = func() {
			go func() {
				if err := stream.TSPEvent(ev); err != nil {
					a.post(func() {
						a.toast(ui.Toast{Title: "The program did not get the click", Description: err.Error(), Type: "error"})
					})
				}
			}()
		}
		t.OnClose = func() { delete(p.toastActs, id) }
		if p.toastActs == nil {
			p.toastActs = map[string]toastNode{}
		}
		p.toastActs[id] = toastNode{sf: h.SF, image: h.Image, id: h.ID}
	}
	a.toast(t)
}

// sweepToasts closes the pane's toasts with an action whose node the
// program took away.
func (a *App) sweepToasts(p *Pane) {
	for id, t := range p.toastActs {
		if p.mirror.Node(t.sf, t.image, t.id) == nil {
			delete(p.toastActs, id)
			a.postMu.Lock()
			a.toastCloses = append(a.toastCloses, id)
			a.postMu.Unlock()
			a.services.Invalidate()
		}
	}
}
