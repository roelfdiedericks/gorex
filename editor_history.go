package main

import (
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// An editor pane keeps the files it showed, as a browser's tab does:
// every file it shows, from a link, the file tree or omp, goes on its
// history, and Back and Forward go along it, each file where it was left
// (its caret, the scroll of its preview or hex view). Opening a file
// after going back drops what was ahead. Alt+← and Alt+→ (⌘[ and ⌘] on
// macOS), the mouse's side buttons and the arrows in the file's header go
// back and forward.

// paneHistoryMost is how many files a pane remembers each way.
const paneHistoryMost = 50

// pushHistory puts the view a pane leaves for another file on its
// history, and drops what was ahead of it.
func (p *Pane) pushHistory(old *fileView) {
	for _, e := range p.fwd {
		e.gone = true
	}
	p.fwd = nil
	if old == nil || old.path == "" {
		return
	}
	p.back = append(p.back, old)
	if n := len(p.back) - paneHistoryMost; n > 0 {
		for _, e := range p.back[:n] {
			e.gone = true
		}
		p.back = append(p.back[:0], p.back[n:]...)
	}
}

// goHistory shows the file before pane p's of tab t (forward false) or
// after it. A file with unsaved changes asks first: saved, it is kept as
// it is; not saved, it is read again when it is shown again.
func (a *App) goHistory(t *Tab, p *Pane, forward bool) {
	if p == nil || p.Kind != paneEditor {
		return
	}
	from, to := &p.back, &p.fwd
	if forward {
		from, to = &p.fwd, &p.back
	}
	if len(*from) == 0 {
		return
	}
	cur := p.edit
	if cur.modified() {
		switch a.askUnsaved(cur) {
		case unsavedSave:
			a.saveFile(cur)
		case unsavedDrop:
			cur = &fileView{path: cur.path, mode: modeEditor}
		default:
			return
		}
	}
	next := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	a.dropPreview(p.edit)
	p.edit.gone = true
	*to = append(*to, cur)
	p.edit = next
	a.reviveView(next)
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

// reviveView shows again a view the pane's history kept: one left while
// its file was read reads it again; one left as it was is looked at, and
// read again when the file changed since.
func (a *App) reviveView(e *fileView) {
	e.gone = false
	switch {
	case e.loading || e.buf == nil && e.data == nil && e.mode != modeView && e.err == "":
		e.loading = false
		a.loadFile(e, 0)
	case e.mode == modeView:
		// The engine shows it again as the view is drawn (viewBody).
	default:
		a.checkFile(e)
	}
}

// historyKeys goes back and forward in the focused editor pane's history
// on Alt+← and Alt+→ (⌘[ and ⌘] on macOS) and the mouse's side buttons.
// Elsewhere, as in a terminal, the keys are the program's.
func (a *App) historyKeys(c *ui.Context) {
	if a.peek != nil || a.paletteOpen {
		return
	}
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.Kind != paneEditor {
		return
	}
	p := t.Focus
	mods, back, fwd := ui.Alt, ui.KeyLeft, ui.KeyRight
	if runtime.GOOS == "darwin" {
		mods, back, fwd = ui.Cmd, ui.KeyBracketLeft, ui.KeyBracketRight
	}
	switch {
	case c.Shortcut(0, ui.KeyBack) || c.Shortcut(mods, back):
		a.later(c, func() { a.goHistory(t, p, false) })
	case c.Shortcut(0, ui.KeyForward) || c.Shortcut(mods, fwd):
		a.later(c, func() { a.goHistory(t, p, true) })
	}
}

// historyKeyName is how a tooltip names the key that goes back (forward
// false) or forward.
func historyKeyName(forward bool) string {
	if runtime.GOOS == "darwin" {
		if forward {
			return "⌘]"
		}
		return "⌘["
	}
	if forward {
		return "Alt+→"
	}
	return "Alt+←"
}

// historyButtons draws the header's Back and Forward arrows of an editor
// pane of tab t that has a history: lit where there is a file to go to,
// which the tooltip names.
func (a *App) historyButtons(c *ui.Context, k *colors, t *Tab, h *fileHost) {
	p := h.pane
	if t == nil || p == nil || len(p.back) == 0 && len(p.fwd) == 0 {
		return
	}
	for _, forward := range []bool{false, true} {
		list := p.back
		label := "Back"
		if forward {
			list, label = p.fwd, "Forward"
		}
		on := len(list) > 0
		b := ui.Box(c.Key("history-"+label)).Size(26, 26).Center().Radius(10).Role(ui.RoleButton).Label(label)
		col := k.textFaint.Alpha(0.5)
		if on {
			b.Cursor(ui.CursorPointer).Tooltip(label + " to " + baseName(list[len(list)-1].path) + "  " + historyKeyName(forward))
			col = k.iconMuted
			if b.Pressed() {
				b.Background(k.pressed)
			} else if b.Hovered() {
				b.Background(k.hover)
				col = k.text
			}
			b.Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
		}
		turn := float32(0)
		if forward {
			turn = 180
		}
		b.Children(func() {
			ui.Icon(c, icon("arrow-left")).Size(15, 15).TextColor(col).Rotate(turn)
		})
		if on && b.Clicked() {
			h.take()
			a.later(c, func() { a.goHistory(t, p, forward) })
		}
	}
}

// The answers to askUnsaved.
const (
	unsavedSave = iota
	unsavedDrop
	unsavedCancel
)

// askUnsaved asks what to do with a file's unsaved changes: save them,
// drop them, or stop. Without the dialog, they are dropped.
func (a *App) askUnsaved(e *fileView) int {
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent: a.win, Type: mygo.MessageWarning, Title: "Save " + baseName(e.path) + "?",
		Message: "The file has unsaved changes.",
		Buttons: []string{"Save", "Don't Save", "Cancel"}, DefaultButton: 0, CancelButton: 2,
	})
	if err != nil {
		return unsavedDrop
	}
	return res.Button
}
