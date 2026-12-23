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
}

// hostKinds are the ways a host can be reached, as the host dialog
// offers them.
var hostKinds = []struct{ label, glyph string }{
	{"GoRex server", "server"},
	{"Plain SSH", "terminal"},
	{"Serial port", "cable"},
}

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
		f.err = "Enter a destination, such as user@host or an alias from ~/.ssh/config."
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
	head := dialogHeading{"monitor", title, c.Theme().Accent}
	formDialog(c, k, &open, 616, head, func() {
		hostMode(c, k, f)
		if f.kind == formSerial {
			a.serialFields(c, k, f)
		} else {
			f.stopPorts()
			a.sshFields(c, k, f)
		}
		formError(c, k, f.err)
	}, func() {
		if ui.Button(c, "Cancel").Clicked() {
			a.later(c, a.closeHostForm)
		}
		if f.busy {
			dialogText(c, k, "Checking the destination…")
			return
		}
		save := a.saveHost
		if f.kind == formSerial {
			save = a.saveSerial
		}
		if ui.Button(c, "Save").Clicked() {
			a.later(c, func() { save(f, false) })
		}
		if ui.PrimaryButton(c, "Save and Connect").Clicked() {
			a.later(c, func() { save(f, true) })
		}
	})
	if !open {
		// Escape, or a click beside the dialog.
		a.later(c, a.closeHostForm)
	}
}

func hostMode(c *ui.Context, k *colors, f *hostForm) {
	kinds := hostKinds
	if !localSessions {
		kinds = kinds[:formSerial]
	}
	t := c.Theme()
	compact := narrow(c)
	ui.Column(c).Gap(8).Children(func() {
		p := ui.SegmentedBase(c, &f.kind, len(kinds))
		p.Track.Label("Connect with").Padding(3).Gap(3).Radius(11).Background(k.hover).Border(1, k.panelBorder).Children(func() {
			for i, kind := range kinds {
				tab := p.Segment(i).Label(kind.label).Row().MinWidth(0).MinHeight(34).Gap(7).Radius(8)
				ink := k.textMuted
				if i == f.kind {
					ink = t.Accent.Mix(k.text, 0.25)
					fill := k.cardFocused
					if t.Dark {
						ink = t.Accent.Mix(k.text, 0.55)
						fill = t.Accent.Alpha(0.18)
					}
					tab.Background(fill).Border(1, t.Accent.Alpha(0.32)).Shadow(0, 1, 3, 0, k.shadowFocused)
				} else if tab.Hovered() {
					tab.Background(k.hover)
				}
				tab.Children(func() {
					if !compact {
						ui.Icon(c, icon(kind.glyph)).Size(15, 15).TextColor(ink).Shrink(0)
					}
					ui.Text(c, kind.label).FontSize(13).FontWeight(600).TextColor(ink).SingleLine().Ellipsis("…").MinWidth(0)
				})
			}
		})
		p.Track.FillEqually()
		if p.Track.Changed() {
			f.err = ""
		}
		var help string
		switch f.kind {
		case formServer:
			help = "GoRex copies its server to the host for persistent sessions, file browsing and Git."
		case formPlain:
			help = "Each tab runs SSH on this PC. Nothing is installed on the host. Disconnecting ends the session."
			if !localSessions {
				help = "GoRex runs SSH in each tab. Nothing is installed on the host. Sessions end when you disconnect or Android closes GoRex."
			}
		case formSerial:
			help = "Connect to a device on this PC. Its serial session stays open when you close GoRex."
		}
		dialogText(c, k, help).Padding(0, 4)
	})
}

func (a *App) sshFields(c *ui.Context, k *colors, f *hostForm) {
	input := func(label string, v *string, placeholder string) {
		formRow(c, k, label, func() {
			in := ui.TextInput(c, v).Label(label).FillWidth().FontSize(13).Radius(7).Placeholder(placeholder)
			if v == &f.target && f.old == "" {
				in.AutoFocus()
			}
			if in.Changed() {
				f.err = ""
			}
			if in.Submitted() && !f.busy {
				a.later(c, func() { a.saveHost(f, false) })
			}
		})
	}
	formGroup(c, k, "Connection", func() {
		input("Name", &f.label, "Use the host's name")
		input("Destination", &f.target, "user@host or an alias from ~/.ssh/config")
		if f.kind == formServer {
			input("Server folder", &f.serverDir, "~/.cache/gorex")
			formHelp(c, k, "Choose a folder that allows programs to run. If GoRex creates it, only your account can use it.")
		} else {
			input("Command", &f.command, "Start the login shell")
			if f.orig.Note != "" {
				formHelp(c, k, "GoRex switched to plain SSH: "+f.orig.Note)
			}
		}
	})
	formGroup(c, k, "SSH options", func() {
		if ownKeys {
			a.hostKeyField(c, k, f)
		} else {
			input("Identity file", &f.identity, "Use the default SSH keys")
		}
		// Offer conversion for an imported PuTTY key until the user
		// supplies an identity file of their own.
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
		input("Extra options", &f.options, "-p 2222 -o ProxyJump=bastion")
		formRow(c, k, "Forward SSH agent", func() { ui.Switch(c, &f.agent).Label("Forward SSH agent") })
		if f.agent {
			formHelp(c, k, "While connected, sessions on this host and its root user can use your SSH agent. Only forward it to a host you trust.")
		}
	})
}

func (a *App) hostKeyField(c *ui.Context, k *colors, f *hostForm) {
	names := make([]string, 0, len(a.keyList))
	for _, key := range a.keyList {
		names = append(names, keyLabel(key.Name))
	}
	choice := keyLabel(f.loginKey)
	formRow(c, k, "Key", func() {
		if ui.Select(c, &choice, names).Label("Key").Grow(1).MinWidth(0).Changed() {
			f.loginKey, f.keyCopied = "", false
			if choice != keyLabel("") {
				f.loginKey = choice
			}
		}
	})
	pub := a.keyPublic(f.loginKey)
	if pub == "" {
		formHelp(c, k, "There is no key named "+f.loginKey+". Choose another.")
		return
	}
	ui.Row(c).Gap(8).Padding(0, 0, 0, formIndent(c)).AlignItems(ui.Center).Children(func() {
		ui.Text(c, pub).Font(termFont.Family).FontSize(12).TextColor(k.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		label := "Copy"
		if f.keyCopied {
			label = "Copied"
		}
		if ui.Button(c, label).Clicked() {
			a.services.WriteClipboard(pub)
			f.keyCopied = true
		}
	})
	formHelp(c, k, "Add this key to ~/.ssh/authorized_keys on the host to log in without a password. Manage keys in Settings under Keys.")
}
