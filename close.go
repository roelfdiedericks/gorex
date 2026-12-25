package main

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"

	"github.com/egoist/mygo/ui"
)

// Only a user closing a pane or tab asks. A shell exiting still removes
// its pane directly, without asking about whatever has the focus now.
func (a *App) requestClosePane(p *Pane) {
	if runtime.GOOS == "android" {
		a.mobileClose(sessionClose{pane: p})
	} else if a.confirmClose([]*Pane{p}) {
		a.closePane(p)
	}
}

func (a *App) requestCloseTabs(tabs ...*Tab) {
	if runtime.GOOS == "android" {
		a.mobileClose(sessionClose{tabs: tabs})
		return
	}
	for _, t := range tabs {
		if a.confirmClose(t.panes()) {
			a.closeTab(t)
		}
	}
}

// A phone asks once for the whole operation. Keep the targets, not tab
// indices or the current focus: the server can change the tree meanwhile.
type sessionClose struct {
	pane     *Pane // one pane, or all the panes of tabs
	tabs     []*Tab
	sessions []*Pane
}

func (r *sessionClose) panes() []*Pane {
	if r.pane != nil {
		return []*Pane{r.pane}
	}
	var panes []*Pane
	for i, t := range r.tabs {
		if i == 0 {
			panes = t.panes()
		} else {
			panes = append(panes, t.panes()...)
		}
	}
	return panes
}

// A quiet shell, an agent waiting for input and a program we can't name
// all have a session to lose. A failed connection or an ended ssh hasn't.
func liveTerminal(p *Pane) bool {
	return p.Kind == paneTerminal && p.SID != "" && !p.closed && !p.ended && !p.info.Exited
}

func liveSessions(panes []*Pane) []*Pane {
	var sessions []*Pane
	for _, p := range panes {
		if liveTerminal(p) {
			sessions = append(sessions, p)
		}
	}
	return sessions
}

func (a *App) mobileClose(r sessionClose) {
	if a.closeAsk != nil {
		return
	}
	panes := r.panes()
	if is(a.eff.General.ConfirmCloseSessions) {
		r.sessions = liveSessions(panes)
		if len(r.sessions) != 0 {
			a.closeAsk = &r
			return
		}
	}
	r.close(a, panes)
}

func (r *sessionClose) close(a *App, panes []*Pane) {
	for _, t := range r.tabs {
		if !slices.Contains(a.tabs, t) {
			return
		}
	}
	for _, p := range panes {
		if p.closed {
			return
		}
	}
	if !a.confirmUnsaved(panes) {
		return
	}
	if r.pane != nil {
		a.closePane(r.pane)
		return
	}
	for _, t := range r.tabs {
		a.closeTab(t)
	}
}

func sessionLabel(p *Pane) string {
	var name, detail string
	if plainHost != "" || p.info.Port != "" {
		name, detail = p.label()
	} else {
		name = programOf(cmp.Or(p.info.Program, p.info.Shell, "Terminal")).Name
		detail = shortDir(cmp.Or(p.info.Dir, p.startDir))
	}
	if detail == "" {
		return name
	}
	return name + " · " + detail
}

func (a *App) closeDialog(c *ui.Context, k *colors) {
	r := a.closeAsk
	if r == nil {
		return
	}
	for _, p := range r.sessions {
		if !liveTerminal(p) {
			a.closeAsk = nil
			return
		}
	}
	title, action := "Close terminal pane?", "Close pane"
	if len(r.tabs) == 1 {
		title, action = "Close tab?", "Close tab"
	} else if len(r.tabs) > 1 {
		title, action = fmt.Sprintf("Close %d other tabs?", len(r.tabs)), "Close tabs"
	}
	open, confirmed := true, false
	head := dialogHeading{"square-terminal", title, c.Theme().Danger}
	formDialog(c.Key("closeSessions"), k, &open, 440, head, func() {
		warning := "This will end the terminal session and stop its programs."
		if n := len(r.sessions); n > 1 {
			warning = fmt.Sprintf("This will end %d terminal sessions and stop their programs.", n)
		}
		dialogText(c, k, warning)
		ui.Column(c).Gap(6).Children(func() {
			for _, p := range r.sessions {
				ui.Text(c, sessionLabel(p)).FontSize(14).FontWeight(500).TextColor(k.text)
			}
		})
	}, func() {
		keep := ui.PrimaryButton(c, "Keep open").Height(48).Grow(1).AutoFocus()
		if keep.Clicked() || keep.OverlayShortcut(0, ui.KeyBack) {
			open = false
		}
		confirmed = destructiveButton(c, action).Height(48).Grow(1).Clicked()
	})
	if !open || confirmed {
		a.closeAsk = nil
	}
	if open && confirmed {
		a.later(c, func() {
			// A split or reconnect must never end a session the user
			// didn't see. Compare identities, not just the count.
			panes := r.panes()
			if slices.Equal(liveSessions(panes), r.sessions) {
				r.close(a, panes)
			}
		})
	}
}
