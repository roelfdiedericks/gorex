package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/remote"
)

// hostForm is a host's settings as the host dialog edits them: of the
// saved host of key old, or, with old "", a host to add. Kind is the
// index of the choice among hostKinds. fromSettings brings the settings
// back when the dialog closes, as they close for it.
type hostForm struct {
	old          string
	orig         savedRemote
	kind         int
	label        string
	target       string
	identity     string
	options      string
	serverDir    string
	command      string
	agent        bool
	serial       serialForm
	err          string
	busy         bool
	fromSettings bool
	// ppk is the panel of the PuTTY key the identity file names, or the
	// host was imported with (ppkconvert.go).
	ppk *ppkForm
	// loginKey names the key of GoRex's own the host logs in with, where
	// it has keys (ownKeys), "" for the default; keyCopied tells that the
	// key was copied, which its button then says.
	loginKey  string
	keyCopied bool
	// chrome has omp on the host drive Chrome on this computer
	// (savedRemote.OmpChrome), as the index of the choice of ompBrowsers.
	chrome int
}

// hostKinds are the ways a host can be reached, as the host dialog
// offers them.
var hostKinds = []string{"GoRex's server", "Plain ssh", "Serial port"}

// ompBrowsers are the browsers omp on a host can use, as the host dialog
// offers them.
var ompBrowsers = []string{"GoRex panes", "My Chrome"}

const (
	formServer = iota
	formPlain
	formSerial
)

// editHost opens the host dialog on the saved host of key, or on a new
// one for "". From the settings, which close for it, and come back after.
func (a *App) editHost(key string, fromSettings bool) {
	f := &hostForm{old: key, fromSettings: fromSettings}
	r, ok := findRemote(key)
	if ok && key != "" {
		f.orig = r
		f.label, f.target, f.identity, f.options = r.Label, r.Target, r.Identity, r.Options
		f.serverDir, f.command, f.agent, f.loginKey = r.ServerDir, r.Command, r.ForwardAgent, r.LoginKey
		if r.OmpChrome {
			f.chrome = 1
		}
		switch r.Kind {
		case kindPlain:
			f.kind = formPlain
		case kindSerial:
			f.kind = formSerial
		}
	}
	// A serial port's settings, or those it starts with: 115200 8N1.
	f.serial.set(f.orig)
	a.hostForm = f
	a.refreshKeys()
	a.hostOpen = false
	if fromSettings {
		a.settings.open = false
	}
}

// closeHostForm closes the host dialog, and brings back the settings it
// was opened from.
func (a *App) closeHostForm() {
	f := a.hostForm
	if f != nil {
		f.stopPorts()
	}
	if f != nil && f.fromSettings {
		a.openSettings()
	}
	a.hostForm = nil
}

// saveHost saves the host as the dialog has it, under the key ssh makes
// of its destination and options, and then, with connect, connects the
// window to it: again, as its settings now say, when it is the one the
// window shows.
func (a *App) saveHost(f *hostForm, connect bool) {
	spec := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(f.target), "ssh "))
	if spec == "" {
		f.err = "Enter a destination: user@host, or a Host from ~/.ssh/config."
		return
	}
	r := f.orig
	if r.Kind == kindSerial {
		// A serial port's host that becomes one of ssh keeps none of
		// the port's settings.
		r = savedRemote{LastUsed: r.LastUsed}
	}
	r.Target, r.Label = spec, strings.TrimSpace(f.label)
	r.Identity, r.Options = strings.TrimSpace(f.identity), strings.TrimSpace(f.options)
	r.LoginKey = f.loginKey
	if r.Identity != "" {
		// The key the host was imported with is replaced.
		r.PuttyKey = ""
	}
	r.ServerDir, r.Command = strings.TrimSpace(f.serverDir), strings.TrimSpace(f.command)
	r.ForwardAgent = f.agent
	r.OmpChrome = f.chrome == 1 && f.kind == formServer
	r.Kind = kindServer
	if f.kind == formPlain {
		r.Kind = kindPlain
	} else {
		r.Note = ""
	}
	if r.LastUsed.IsZero() {
		r.LastUsed = time.Now()
	}
	f.busy, f.err = true, ""
	win := a.win
	go func() {
		t, err := remote.Resolve(spec, r.sshOpts())
		win.Update(func() {
			f.busy = false
			if a.hostForm != f {
				return
			}
			if err != nil {
				f.err = "ssh can't resolve " + spec + ": " + err.Error()
				a.changed()
				return
			}
			r.Key = t.Key()
			putRemote(f.old, r)
			a.remotes = loadRemotes()
			if a.bind.host() && r.Key == a.bind.target.Key() {
				a.hostLabel = r.Label
			}
			if connect {
				// The window connects, and what connecting asks shows
				// over it: the settings stay closed.
				f.fromSettings = false
			}
			a.closeHostForm()
			if connect {
				if b, err := hostBinding(spec, ""); err != nil {
					a.err = "Can't connect to " + spec + ": " + err.Error()
				} else {
					a.switchTo(b, b.key() == a.bind.key())
				}
			}
			a.changed()
		})
	}()
}

// hostDialog draws the host dialog: its name, how it is reached, ssh's
// destination and options, and what the kind adds, the folder of GoRex's
// server there or the command of a plain host's tabs; or a serial port's
// settings (serialFields).
func (a *App) hostDialog(c *ui.Context, k *colors) {
	f := a.hostForm
	if f == nil {
		return
	}
	open := true
	title := "Add a host"
	if f.old != "" {
		title = f.orig.title()
	}
	dialog(c, k, &open, 560, 0, func(box ui.Element) {
		box.Padding(18, 20).Gap(12)
		ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(k.text)
		row := func(label string, field func()) { formRow(c, k, label, field) }
		input := func(v *string, placeholder string, focus bool) {
			in := ui.TextInput(c, v).FillWidth().FontSize(13).Placeholder(placeholder)
			if focus {
				in.AutoFocus()
			}
			if in.Changed() {
				f.err = ""
			}
			if in.Submitted() && !f.busy && f.kind != formSerial {
				a.later(c, func() { a.saveHost(f, false) })
			}
		}
		help := func(s string) { formHelp(c, k, s) }
		row("Connect with", func() {
			kinds := hostKinds
			if !localSessions {
				// A phone has no serial ports of its own.
				kinds = kinds[:formSerial]
			}
			ui.Segmented(c, &f.kind, kinds...)
		})
		switch f.kind {
		case formServer:
			help("GoRex copies its server to the host. Sessions keep running when the connection drops, and GoRex shows the host's files and git.")
		case formPlain:
			if localSessions {
				help("The host's tabs run ssh on this PC. Nothing is copied to the host, and a tab's session ends when its connection ends.")
			} else {
				help("The host's tabs run in GoRex's own ssh client. Nothing is copied to the host, and a tab's session ends when its connection ends or when Android closes GoRex.")
			}
		case formSerial:
			help("A serial port on this PC, such as the console of a switch or router. Its single session stays open while GoRex is closed.")
		}
		if f.kind == formSerial {
			a.serialFields(c, k, f, row, help)
		} else {
			f.stopPorts()
			row("Name", func() { input(&f.label, "the name the host reports", false) })
			row("Destination", func() { input(&f.target, "user@host, or a Host from ~/.ssh/config", f.old == "") })
			if !ownKeys {
				row("Identity file", func() { input(&f.identity, "ssh's default keys", false) })
			} else {
				// The key of GoRex's own the host logs in with, and its
				// line for the host's authorized_keys.
				var names []string
				for _, key := range a.keyList {
					names = append(names, keyLabel(key.Name))
				}
				choice := keyLabel(f.loginKey)
				row("Key", func() {
					if ui.Select(c, &choice, names).Grow(1).MinWidth(0).Changed() {
						f.loginKey, f.keyCopied = "", false
						if choice != keyLabel("") {
							f.loginKey = choice
						}
					}
				})
				if pub := a.keyPublic(f.loginKey); pub != "" {
					ui.Row(c).Gap(8).Padding(0, 0, 0, formIndent(c)).AlignItems(ui.Center).Children(func() {
						ui.Text(c, pub).Font(termFont.Family).FontSize(11.5).TextColor(k.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						label := "Copy"
						if f.keyCopied {
							label = "Copied"
						}
						if textButton(c, k, label).Clicked() {
							a.services.WriteClipboard(pub)
							f.keyCopied = true
						}
					})
					help("Add this key to ~/.ssh/authorized_keys on the host to log in without a password. Make and manage keys in Settings, under Keys.")
				} else {
					help("There is no key named " + f.loginKey + ". Choose another.")
				}
			}
			// A PuTTY key, which ssh can't read: in the agent, or to
			// convert, which makes the converted file the identity.
			id, key := strings.TrimSpace(f.identity), ""
			switch {
			case isPPK(id):
				key = id
			case id == "" && f.orig.PuttyKey != "":
				key = f.orig.PuttyKey
			}
			if key != "" && (f.ppk == nil || f.ppk.path != key) {
				f.ppk = a.newPPKForm(key)
			}
			if f.ppk != nil && (key == f.ppk.path || f.ppk.done != "" && id == f.ppk.done) {
				a.ppkPanel(c, k, f.ppk, formIndent(c), func(out string) { f.identity = out })
			}
			row("More ssh options", func() { input(&f.options, "-p 2222 -o ProxyJump=bastion", false) })
			row("Forward ssh agent", func() { ui.Switch(c, &f.agent) })
			switch f.kind {
			case formServer:
				row("Server folder", func() { input(&f.serverDir, "~/.cache/gorex", false) })
				help("The folder on the host where GoRex keeps its server. Programs must be able to run there, so it can't be on a noexec mount. If GoRex creates the folder, only your user can use it.")
				if localSessions {
					row("omp's browser", func() { ui.Segmented(c, &f.chrome, ompBrowsers...) })
					if f.chrome == 1 {
						help("omp on the host uses Chrome on this PC, with your logins, through omp's Chrome extension (omp browser-relay install). GoRex carries it over the ssh connection while this window is connected. Other users who can log in to the host can reach it there too, so choose this only on a host that is yours alone. It takes effect when GoRex next connects, in new tabs.")
					} else if browserPanes {
						help("omp on the host opens its pages in GoRex's browser panes, beside its tab.")
					} else {
						help("omp on the host uses its own browser there.")
					}
				}
			case formPlain:
				row("Command", func() { input(&f.command, "the login shell", false) })
				if f.orig.Note != "" {
					help("Switched to plain ssh because: " + f.orig.Note)
				}
			}
		}
		if f.err != "" {
			ui.Text(c, f.err).FontSize(12).TextColor(ui.Hex("#ef4444")).LineHeight(1.35).Selectable()
		}
		dialogButtons(c, func() {
			if textButton(c, k, "Cancel").Clicked() {
				a.later(c, a.closeHostForm)
			}
			if f.busy {
				return
			}
			save := a.saveHost
			if f.kind == formSerial {
				save = a.saveSerial
			}
			if textButton(c, k, "Save").Clicked() {
				a.later(c, func() { save(f, false) })
			}
			if textButton(c, k, "Save and Connect").Clicked() {
				a.later(c, func() { save(f, true) })
			}
		})
	})
	if !open {
		// Escape, or a click beside the dialog.
		a.later(c, a.closeHostForm)
	}
}
