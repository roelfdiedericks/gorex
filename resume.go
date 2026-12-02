package main

import (
	"fmt"
	"log"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Resuming programs after the session server restarted (OSC 7577): restore
// takes the resume commands of the sessions the layout had (takeResumes);
// those the settings say to resume without asking start at once, and the
// others are offered in a dialog (resumeDialog), which starts each in its
// pane's place (resumePane).

// resumeOffer is a program the dialog offers to resume: in pane, the plain
// shell restore started in its session's place.
type resumeOffer struct {
	pane *Pane
	cmd  rex.ResumeCommand
	// always is the dialog's box to resume its program without asking.
	always bool
}

// takeResumes returns the resume commands of the sessions of layout l the
// server no longer has (live has those it has), by session; the server
// forgets them.
func (a *App) takeResumes(l *savedLayout, live map[string]rex.SessionInfo) map[string]rex.ResumeCommand {
	if a.client == nil || a.bind.plain || a.bind.serial != "" {
		return nil
	}
	var sids []string
	var walk func(s *savedNode)
	walk = func(s *savedNode) {
		if s == nil {
			return
		}
		if _, ok := live[s.SID]; s.SID != "" && s.Path == "" && !ok {
			sids = append(sids, s.SID)
		}
		walk(s.A)
		walk(s.B)
	}
	for _, t := range l.Tabs {
		walk(t.Root)
	}
	if len(sids) == 0 {
		return nil
	}
	cmds, err := a.client.TakeResume(sids)
	if err != nil {
		// A server of a GoRex before resume keeps none.
		log.Printf("taking the resume commands: %v", err)
		return nil
	}
	return cmds
}

// resumeWithoutAsking tells whether the settings resume cmd's program
// without asking.
func (a *App) resumeWithoutAsking(cmd rex.ResumeCommand) bool {
	switch a.eff.Shell.Resume {
	case "always":
		return true
	case "never":
		return false
	}
	return slices.Contains(resumeList(a.eff.Shell.ResumeAlways), programName(cmd))
}

// resumeList splits the setting of the programs resumed without asking.
func resumeList(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// programName names a command's program: its file's name, lowercase,
// without .exe, whichever system's path it is.
func programName(cmd rex.ResumeCommand) string {
	if len(cmd.Argv) == 0 {
		return ""
	}
	name := strings.ToLower(path.Base(strings.ReplaceAll(cmd.Argv[0], `\`, "/")))
	return strings.TrimSuffix(name, ".exe")
}

// displayCommand shows a command as a shell would take it, with each
// character that does not show, such as a right-to-left override, as its
// code: a command can't pass for another.
func displayCommand(cmd rex.ResumeCommand) string {
	parts := make([]string, len(cmd.Argv))
	for i, arg := range cmd.Argv {
		var b strings.Builder
		for _, r := range arg {
			if r != ' ' && (!unicode.IsPrint(r) || unicode.Is(unicode.Cf, r)) {
				fmt.Fprintf(&b, `\u{%04X}`, r)
				continue
			}
			b.WriteRune(r)
		}
		parts[i] = shellQuote(b.String())
	}
	return strings.Join(parts, " ")
}

// resumeDialog asks whether to resume the programs restore offers, with a
// box for each program to resume it without asking from then on.
func (a *App) resumeDialog(c *ui.Context, k *colors) {
	if len(a.resumeOffers) == 0 {
		return
	}
	if a.client == nil {
		a.resumeOffers = nil
		return
	}
	// Panes closed meanwhile have nothing to resume.
	a.resumeOffers = slices.DeleteFunc(a.resumeOffers, func(o resumeOffer) bool { return o.pane.closed })
	if len(a.resumeOffers) == 0 {
		return
	}
	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(k.backdrop)
		panel.Width(520).Radius(16).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 24, 60, -8, ui.RGBA(0, 0, 0, 0.28)).Padding(18, 20).Gap(12).Clip()
		title, what := "Resume the program?", "This program asked to be started again where it was:"
		if len(a.resumeOffers) > 1 {
			title, what = fmt.Sprintf("Resume %d programs?", len(a.resumeOffers)), "These programs asked to be started again where they were:"
		}
		ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(k.text)
		ui.Text(c, "The session server on "+a.hostName()+" restarted. "+what).FontSize(12.5).TextColor(k.text).LineHeight(1.45)
		ui.Column(c).Gap(8).Children(func() {
			for i, o := range a.resumeOffers {
				ui.Column(c.Key("offer-" + strconv.Itoa(i))).Gap(2).Children(func() {
					// Whole, wrapped: what runs is all of it.
					ui.Text(c, displayCommand(o.cmd)).Font(termFont.Family).FontSize(12).TextColor(k.text).LineHeight(1.35)
					if o.cmd.Dir != "" {
						ui.Text(c, "in "+o.cmd.Dir).FontSize(11.5).TextColor(k.textMuted).SingleLine().Ellipsis("…")
					}
				})
			}
		})
		// One box for each program, kept on its first offer.
		var seen []string
		for i := range a.resumeOffers {
			o := &a.resumeOffers[i]
			name := programName(o.cmd)
			if name == "" || slices.Contains(seen, name) {
				continue
			}
			seen = append(seen, name)
			ui.Checkbox(c.Key("always-"+name), &o.always, "Always resume "+name+" without asking")
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if textButton(c, k, "Not Now").Clicked() {
				a.resumeOffers = nil
			}
			if textButton(c, k, "Resume").Clicked() {
				offers := a.resumeOffers
				a.resumeOffers = nil
				a.later(c, func() { a.resumeAll(offers) })
			}
		})
	})
	if !open {
		// Escape, or a click beside the dialog.
		a.resumeOffers = nil
	}
}

// resumeAll resumes the programs offered, and adds those whose box was
// ticked to the host's programs resumed without asking.
func (a *App) resumeAll(offers []resumeOffer) {
	list := resumeList(a.eff.Shell.ResumeAlways)
	added := false
	for _, o := range offers {
		a.resumePane(o.pane, o.cmd)
		if name := programName(o.cmd); o.always && name != "" && !slices.Contains(list, name) {
			list = append(list, name)
			added = true
		}
	}
	if added {
		a.host.Shell.ResumeAlways = strings.Join(list, ", ")
		a.settingsChanged(true)
	}
}

// resumePane starts a session that resumes cmd in old's place, ending old's,
// a plain shell restore started.
func (a *App) resumePane(old *Pane, cmd rex.ResumeCommand) {
	t := old.Tab
	if t == nil || old.closed || a.client == nil {
		return
	}
	cols, rows := 80, 24
	if old.term != nil {
		cols, rows = old.term.Size()
	}
	p := a.startPane(old.startDir, cols, rows, &cmd)
	p.Tab, p.Node, p.restored = t, old.Node, true
	old.Node.Pane = p
	old.closed = true
	if old.term != nil {
		old.term.Close()
	}
	go a.client.Kill(old.SID)
	if t.Zoom == old {
		t.Zoom = p
	}
	if t.Focus == old {
		t.Focus = p
	}
	for i, q := range t.recent {
		if q == old {
			t.recent[i] = p
		}
	}
	if a.focusReq == old {
		a.focusReq = p
	}
	a.changed()
}
