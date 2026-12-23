package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/remote"
)

// When GoRex's server can't run on a host where ssh works, the window
// falls back: to another folder there, where the one the server lands in
// runs no programs (noexec), or to plain ssh. What it does for a host the
// user has not decided for is General.ServerFallback's: ask, try other
// folders then plain ssh, or plain ssh. Either way the host's settings
// keep what was done, its folder (savedRemote.ServerDir) or its kind
// (kindPlain, with a note of why), which later connections follow, and
// its settings change.

// cantRunAsk is the window's question when GoRex's server can't run on
// the host of b, while connecting to it (gen): with reason, the note a
// host made plain keeps (cantRunNote), and whether another folder may do.
type cantRunAsk struct {
	b            binding
	reason, note string
	folders      bool
	gen          int64
}

// serverCantRun does what the settings say for a host where GoRex's
// server can't run, for the reason e. Another folder may do where the
// server does not start, but not when a folder of the host's settings is
// the one that failed.
func (a *App) serverCantRun(b binding, e *remote.StopError) {
	folders := e.CantRun == remote.NoStart && b.target.Dir == ""
	note := cantRunNote(b, e)
	switch a.eff.General.ServerFallback {
	case "plain":
		a.goPlain(b, note)
	case "folders":
		if folders {
			a.findFolder(b, note)
		} else {
			a.goPlain(b, note)
		}
	default:
		a.cantRun = &cantRunAsk{b: b, reason: e.Reason, note: note, folders: folders, gen: a.gen.Load()}
	}
}

// cantRunNote says why GoRex's server can't run on the host of b, for e,
// as the note of a host made plain keeps it: e's reason, but where the
// server did not start, which folder, as the Connection Log's lines that
// tell more are not kept.
func cantRunNote(b binding, e *remote.StopError) string {
	if e.CantRun != remote.NoStart {
		return e.Reason
	}
	dir := b.target.Dir
	if dir == "" {
		dir = "~/.cache/gorex"
	}
	return "GoRex's server can't run from " + dir + " on the host"
}

// goPlain makes the host of b a plain host, why the note of it, and
// connects the window to it so.
func (a *App) goPlain(b binding, why string) {
	editRemote(b.target.Key(), b.target.Spec, func(r *savedRemote) { r.Kind, r.Note = kindPlain, why })
	a.logConn("connecting to " + b.label() + " with plain ssh from now on; you can change this in Host Settings")
	a.switchTo(binding{plain: true, target: b.target}, true)
}

// findFolder looks for a folder on the host of b where programs run,
// for GoRex's server, which the host's settings then keep, and connects
// the window to the server there; with none, it makes the host a plain
// one, the note of it why.
func (a *App) findFolder(b binding, why string) {
	win, gen := a.win, a.gen.Load()
	a.status, a.connDown = "Looking for a folder on "+b.label()+" where GoRex's server can run…", false
	a.logConn("looking for a folder on " + b.label() + " where programs can run")
	go func() {
		login := a.loginSession(win, b, gen)
		dir, err := remote.FindDir(b.target, a.logConn, login)
		if login != nil {
			login.Close()
		}
		win.Update(func() {
			if a.gen.Load() != gen {
				return
			}
			switch {
			case err != nil:
				a.status, a.connDown = "Can't look for a folder on "+b.label()+": "+err.Error(), true
			case dir == "":
				a.goPlain(b, why+"; no other folder on the host can run programs")
			default:
				a.logConn("GoRex's server can run in " + dir + "; this folder is now saved in Host Settings")
				editRemote(b.target.Key(), b.target.Spec, func(r *savedRemote) { r.ServerDir = dir })
				nb := b
				nb.target.Dir = dir
				a.switchTo(nb, true)
			}
			a.changed()
		})
	}()
}

// cantRunDialog asks what to do on a host where GoRex's server can't
// run: look for another folder, when one may do, or connect with plain
// ssh. Cancelling leaves the window as it is, not connected.
func (a *App) cantRunDialog(c *ui.Context, k *colors) {
	q := a.cantRun
	if q == nil {
		return
	}
	if q.gen != a.gen.Load() {
		// The window moved on: another host, or connecting again.
		a.cantRun = nil
		return
	}
	end := func(then func()) {
		a.later(c, func() {
			a.cantRun = nil
			if then != nil {
				then()
			}
		})
	}
	open := true
	head := dialogHeading{"server", "GoRex's server can't run on " + q.b.label(), c.Theme().Warning}
	formDialog(c, k, &open, 540, head, func() {
		dialogNotice(c, k, "circle-x", strings.TrimSpace(q.reason), c.Theme().Warning)
		if q.folders {
			formGroup(c, k, "Try other folders", func() {
				dialogText(c, k, "GoRex can look for a folder that allows programs to run in /run/user, /var/tmp, /dev/shm and /tmp. If none works, it will use plain SSH.")
			})
		}
		formGroup(c, k, "Connect with plain SSH", func() {
			how := "This PC runs SSH in each tab. Sessions end when you disconnect."
			if !localSessions {
				how = "GoRex runs SSH in each tab. Sessions end when you disconnect or Android closes GoRex."
			}
			dialogText(c, k, how+" The file browser and Git features won't be available.")
		})
		dialogText(c, k, "GoRex remembers your choice. You can change it in Host Settings.").FontSize(12)
	}, func() {
		if ui.Button(c, "Cancel").Clicked() {
			end(nil)
		}
		if ui.Button(c, "Connect with Plain SSH").Clicked() {
			end(func() { a.goPlain(q.b, q.note) })
		}
		if q.folders && ui.PrimaryButton(c, "Try Other Folders").Clicked() {
			end(func() { a.findFolder(q.b, q.note) })
		}
	})
	if !open {
		// Escape, or a click beside the dialog.
		end(nil)
	}
}
