package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A confirmation has no wire ID. The first frame offering it fixes both
// the question and the target until a frame removes confirm altogether.
type tspQuestion struct {
	target, text, label, act string
}

func pickerQuestion(n *rex.TSPNode) tspQuestion {
	m, _ := n.Props["confirm"].(map[string]any)
	target, _ := n.Props["selected"].(string)
	text, _ := m["text"].(string)
	label, _ := m["label"].(string)
	act, _ := m["act"].(string)
	return tspQuestion{target, tspPlain(m["text"], text), label, act}
}

type tspConfirm struct {
	tspQuestion
	node     *rex.TSPNode
	stream   *rex.Stream
	rev      uint64
	stale    bool
	revealed bool
	visible  bool
	sent     string
}

// The selected ID must name exactly one enabled row in the catalogue
// and, when filtered, in the visible order too. Check the mirror, not a
// list index from layout: the row may be off screen or already gone.
func (q tspQuestion) present(n *rex.TSPNode) bool {
	if q.target == "" || strings.TrimSpace(q.text) == "" || strings.TrimSpace(q.act) == "" || q.act == "cancel" || q.act == "close" {
		return false
	}
	items, _ := n.Props["items"].([]any)
	found := false
	for _, raw := range items {
		it, _ := raw.(map[string]any)
		if it["id"] == q.target {
			if found || it["disabled"] != nil && it["disabled"] != false {
				return false
			}
			found = true
		}
	}
	if !found || n.Props["order"] == nil {
		return found
	}
	order, _ := n.Props["order"].([]any)
	count := 0
	for _, id := range order {
		if id == q.target {
			count++
		}
	}
	return count == 1
}

func (cf *tspConfirm) check() {
	cf.rev = cf.node.Rev
	if !cf.stale && (cf.node.Props["hidden"] == true || pickerQuestion(cf.node) != cf.tspQuestion || !cf.present(cf.node)) {
		cf.stale = true
		if cf.sent == cf.act {
			// A queued decision can no longer go through. Leave Keep usable.
			cf.sent = ""
		}
	}
}

func (p *Pane) tspConfirmFor(sf *rex.Surface, n *rex.TSPNode) *tspConfirm {
	key := tspViewKey{sf.ID, sf.Image, n.ID}
	if n.Props["confirm"] == nil || sf.Closed || sf.NoListen || p.closed || p.stream == nil {
		delete(p.tspConfirms, key)
		return nil
	}
	cf := p.tspConfirms[key]
	if cf == nil || cf.node != n || cf.stream != p.stream {
		// A replacement inherits only the lock, never the right to confirm.
		cf = &tspConfirm{node: n, stream: p.stream, stale: cf != nil, tspQuestion: pickerQuestion(n)}
		if p.tspConfirms == nil {
			p.tspConfirms = make(map[tspViewKey]*tspConfirm)
		}
		p.tspConfirms[key] = cf
		cf.check()
	} else if cf.rev != n.Rev {
		cf.check()
	}
	return cf
}

func pickerSheet(n *rex.TSPNode) *rex.TSPNode {
	if n.Kind == "picker" {
		return n
	}
	if n.Kind == "prefs" {
		for i := len(n.Children) - 1; i >= 0; i-- {
			if ch := n.Children[i]; ch.Kind == "picker" && ch.Props["hidden"] != true {
				return ch
			}
		}
	}
	return nil
}

// The front sheet owns terminal keys even between an incoming frame and
// the next layout. Never send a key through a second modal to a picker.
func (p *Pane) tspFrontPicker() (*rex.Surface, *rex.TSPNode) {
	sfs := p.mirror.List()
	for i := len(sfs) - 1; i >= 0; i-- {
		sf := &sfs[i]
		if sf.Closed || sf.NoListen || sf.Root == nil || sf.Root.Props["hidden"] == true {
			continue
		}
		if sf.Root.Kind == "picker" {
			return sf, sf.Root
		}
		if layer := tspLayer(sf); layer != nil && layer.Props["hidden"] != true {
			for j := len(layer.Children) - 1; j >= 0; j-- {
				n := layer.Children[j]
				if n.Props["hidden"] == true {
					continue
				}
				if picker := pickerSheet(n); picker != nil {
					return sf, picker
				}
				if n.Kind == "prefs" || n.Kind == "overlay" && n.Props["modal"] == true {
					return sf, nil
				}
			}
		}
		if sf.Mode == "screen" {
			break
		}
	}
	return nil, nil
}

// Run for each mirror update, not only on redraw. Selection may leave
// the target and return to it before the next frame is built.
func (p *Pane) sweepTSPConfirms() {
	sfs := p.mirror.List()
	for key := range p.tspConfirms {
		n := p.mirror.Node(key.sf, key.image, key.node)
		if n == nil || n.Kind != "picker" || n.Props["confirm"] == nil {
			delete(p.tspConfirms, key)
			continue
		}
		for i := range sfs {
			if sf := &sfs[i]; sf.ID == key.sf && sf.Image == key.image {
				p.tspConfirmFor(sf, n)
				break
			}
		}
	}
	// Capture a new offer even under another sheet. It might change
	// selection before that sheet is dismissed or before the first draw.
	for i := range sfs {
		sf := &sfs[i]
		if sf.Closed || sf.NoListen || sf.Root == nil {
			continue
		}
		if n := pickerSheet(sf.Root); n != nil && n.Props["confirm"] != nil {
			p.tspConfirmFor(sf, n)
		}
		if layer := tspLayer(sf); layer != nil {
			for _, child := range layer.Children {
				if n := pickerSheet(child); n != nil && n.Props["confirm"] != nil {
					p.tspConfirmFor(sf, n)
				}
			}
		}
	}
}

func (cf *tspConfirm) allows(p *Pane, act string) bool {
	if sf, front := p.tspFrontPicker(); sf != nil && front != cf.node {
		return false
	}
	return act == "cancel" || act == "close" || !cf.stale && act == cf.act
}

func (cf *tspConfirm) take(p *Pane, n *rex.TSPNode, act string) bool {
	if cf.node != n || cf.stream != p.stream || n.Props["confirm"] == nil || cf.sent != "" {
		return false
	}
	cf.check()
	if !cf.allows(p, act) || !cf.stale && act == cf.act && !cf.visible {
		return false
	}
	cf.sent = act
	return true
}

// Revalidate at the head of the ordered queue. Clearing and reopening
// even an identical question creates a different confirmation token.
func (p *Pane) tspConfirmAllowed(b tspBatch) bool {
	cf := p.tspConfirms[b.key]
	if cf != b.confirm {
		return false
	}
	if cf == nil {
		return b.node.Props["confirm"] == nil
	}
	if cf.node != b.node || cf.stream != b.stream || b.node.Props["confirm"] == nil {
		return false
	}
	cf.check()
	ev := b.events[0]
	act, _ := ev["act"].(string)
	return ev["ev"] == "action" && act == cf.sent && cf.allows(p, act)
}

// Terminal and field callbacks also pass here while focus is moving to
// the sheet. Typing and navigation must not operate the controls behind it.
func (a *App) tspConfirmKey(p *Pane, mods ui.Modifiers, key ui.Key) bool {
	if len(p.tspConfirms) == 0 {
		return false
	}
	sf, n := p.tspFrontPicker()
	if n == nil || n.Props["confirm"] == nil {
		return false
	}
	if mods == 0 && (key == ui.KeyEscape || key == ui.KeyEnter) {
		id := tspViewKey{sf.ID, sf.Image, n.ID}
		cf := p.tspConfirms[id]
		if cf != nil && (key == ui.KeyEscape || !cf.stale) && p.tspLive(id, n) {
			act := cf.act
			if key == ui.KeyEscape {
				act = "cancel"
			}
			if cf.take(p, n, act) {
				a.tspDispatch(p, sf, n, map[string]any{"ev": "action", "act": act})
			}
		}
	}
	return true
}

func (v *pickerView) confirmKeys(c *ui.Context, sheet ui.Element) {
	if sf, front := v.p.tspFrontPicker(); sf != nil && front != v.n {
		return
	}
	sheet.Role(ui.RoleAlertDialog).Label("Confirm").Focusable().FocusRing(false).KeepFocus()
	if v.t.Focus == v.p && v.a.tab() == v.t && !sheet.FocusWithin() && v.confirm.sent == "" {
		sheet.Focus(ui.FocusOptions{PreventScroll: true})
	}
	if sheet.Shortcut(0, ui.KeyEscape) && !c.ShortcutRepeated() {
		v.act("cancel", "")
	}
	if sheet.Shortcut(0, ui.KeyEnter) && !c.ShortcutRepeated() && !v.confirm.stale {
		v.act(v.confirm.act, "")
	}
	// Escape and Enter are the two decisions. Tab cannot change scopes
	// or move to a field under the sheet.
	sheet.Shortcut(0, ui.KeyTab)
	sheet.Shortcut(ui.Shift, ui.KeyTab)
}

func (v *pickerView) confirmRow(c *ui.Context) {
	cf := v.confirm
	danger := c.Theme().Danger
	row := ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Unselectable()
	narrow := v.listW < v.a.tspText(420)
	if narrow {
		row.Column().AlignItems(ui.Stretch)
	}
	if !cf.stale {
		row.Border(1, danger.Alpha(0.25)).Background(danger.Alpha(0.08))
	}
	row.Children(func() {
		if !cf.stale {
			question := ui.Row(c.Key("question")).AlignItems(ui.Center).Gap(8).MinWidth(0)
			if !narrow {
				question.Grow(1)
			}
			question.Children(func() {
				ui.Icon(c, icon("trash-2")).Size(15, 15).TextColor(danger).Shrink(0)
				ui.Text(c, cf.text).FontSize(v.a.tspText(13)).TextColor(v.k.text).Grow(1).MinWidth(0)
			})
		}
		ui.Row(c.Key("decisions")).Gap(8).Justify(ui.End).Shrink(0).Children(func() {
			if !cf.stale {
				label := cf.label
				if label == "" {
					label = "Confirm"
				}
				if destructiveButton(c.Key("confirm"), label).Tooltip(label + "  Enter").Disabled(cf.sent != "").Clicked() {
					v.act(cf.act, "")
				}
			}
			if ui.Button(c.Key("keep"), "Keep").Tooltip("Keep  Esc").Disabled(cf.sent != "").Clicked() {
				v.act("cancel", "")
			}
		})
	})
}
