package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"gorex/internal/remote"
)

// ownKeys is whether GoRex logs in to hosts with keys of its own
// (remote.LoginKey), as its own ssh client: on Android. Elsewhere ssh
// logs in with its keys.
const ownKeys = runtime.GOOS == "android"

// keyLabel names a key as the dialogs show it.
func keyLabel(name string) string {
	if name == "" || name == remote.DefaultKey {
		return "Default key"
	}
	return name
}

// keyName is how a saved host names the key name: "" for the default.
func keyName(name string) string {
	if name == remote.DefaultKey {
		return ""
	}
	return name
}

// keyForm is a dialog of GoRex's keys: making one (kind "new"), importing
// one ("import"), replacing the default ("replace"), renaming ("rename")
// or deleting ("delete") the key name. typ is the type of key to make, the
// default when "", and busy tells that it is being made; pub is the key
// made, which it then shows. keyText is the private key to import, check
// what CheckImport found in it, pass its passphrase, and keep whether it
// stays protected by it.
type keyForm struct {
	kind, name, input, typ string
	pub, err               string
	copied, busy           bool
	keyText, pass          string
	keep                   bool
	check                  remote.ImportCheck
}

// refreshKeys reads GoRex's keys, and how many saved hosts use each, for
// the Keys page and the host dialog, which show them.
func (a *App) refreshKeys() {
	if !ownKeys {
		return
	}
	list, err := remote.Keys()
	a.keyList, a.keyErr = list, ""
	if err != nil {
		a.keyErr = err.Error()
	}
	a.keyUses = map[string]int{}
	for _, r := range loadRemotes() {
		if r.LoginKey != "" {
			a.keyUses[r.LoginKey]++
		}
	}
}

// keyPublic is the line of authorized_keys of the key name, "" when GoRex
// has none of that name.
func (a *App) keyPublic(name string) string {
	if name == "" {
		name = remote.DefaultKey
	}
	for _, key := range a.keyList {
		if key.Name == name {
			return key.Public
		}
	}
	return ""
}

// hostsCount says how many hosts n is.
func hostsCount(n int) string {
	if n == 1 {
		return "1 host"
	}
	return strconv.Itoa(n) + " hosts"
}

// keyDialog draws the dialog of a key's action, a.keyForm.
func (a *App) keyDialog(c *ui.Context, k *colors) {
	f := a.keyForm
	if f == nil {
		return
	}
	open := true
	dialog(c, k, &open, 480, 0, func(box ui.Element) {
		box.Padding(18, 20).Gap(12)
		text := func(s string) {
			ui.Text(c, s).FontSize(12.5).TextColor(k.text).LineHeight(1.45)
		}
		if f.pub != "" {
			// A key made: the line for authorized_keys, with Copy.
			ui.Text(c, keyLabel(f.name)).FontSize(14).FontWeight(700).TextColor(k.text)
			text("Add it to ~/.ssh/authorized_keys on the hosts that use it, to log in without a password.")
			ui.Text(c, f.pub).Font(termFont.Family).FontSize(11.5).TextColor(k.textMuted).Selectable()
			dialogButtons(c, func() {
				label := "Copy"
				if f.copied {
					label = "Copied"
				}
				if textButton(c, k, label).Clicked() {
					a.services.WriteClipboard(f.pub)
					f.copied = true
				}
				if textButton(c, k, "Done").Clicked() {
					a.keyForm = nil
				}
			})
			return
		}
		input := func(placeholder string) {
			formRow(c, k, "Name", func() {
				in := ui.TextInput(c, &f.input).FillWidth().FontSize(13).Placeholder(placeholder).AutoFocus()
				if in.Changed() {
					f.err = ""
				}
				if in.Submitted() {
					a.later(c, func() { a.runKeyForm(f) })
				}
			})
		}
		var title, action string
		switch f.kind {
		case "new":
			title, action = "New key", "Make Key"
		case "import":
			title, action = "Import key", "Import Key"
		case "replace":
			title, action = "Replace the default key?", "Replace Key"
		case "rename":
			title, action = "Rename "+f.name, "Rename"
		case "delete":
			title, action = "Delete "+f.name+"?", "Delete Key"
		}
		ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(k.text)
		if f.typ == "" {
			f.typ = remote.DefaultKeyType
		}
		typeRow := func() {
			formRow(c, k, "Type", func() {
				ui.Select(c, &f.typ, remote.KeyTypes).Grow(1).MinWidth(0)
			})
			if f.typ == remote.KeyMLDSA44Ed25519 {
				formHelp(c, k, "A post-quantum key. Only hosts with OpenSSH 10.6 or later accept it.")
			}
		}
		switch f.kind {
		case "new":
			text("GoRex makes a key on this phone. Choose it for a host in Host Settings.")
			input("such as work or router")
			typeRow()
		case "import":
			a.importRows(c, k, f)
		case "replace":
			text("GoRex makes a new default key. Hosts that log in with it and have only the old key in ~/.ssh/authorized_keys will ask for a password until you add the new one there.")
			typeRow()
		case "rename":
			input("")
		case "delete":
			what := "The key is deleted for good. No host can be logged in to with it again."
			if n := a.keyUses[f.name]; n == 1 {
				what += " The host that uses it will log in with the default key."
			} else if n > 1 {
				what += " The " + strconv.Itoa(n) + " hosts that use it will log in with the default key."
			}
			text(what)
		}
		if f.err != "" {
			ui.Text(c, f.err).FontSize(12).TextColor(ui.Hex("#ef4444")).Selectable()
		}
		dialogButtons(c, func() {
			if textButton(c, k, "Cancel").Clicked() {
				a.keyForm = nil
			}
			if f.busy {
				action = "Making Key…"
				if f.kind == "import" {
					action = "Importing…"
				}
			}
			if textButton(c, k, action).Clicked() {
				a.later(c, func() { a.runKeyForm(f) })
			}
		})
	})
	if !open {
		// Escape, or a click beside the dialog.
		a.keyForm = nil
	}
}

// runKeyForm does what the key dialog f asks. A key is made in the
// background: an RSA key takes seconds on a phone.
func (a *App) runKeyForm(f *keyForm) {
	if f.busy {
		return
	}
	var err error
	switch f.kind {
	case "new", "replace", "import":
		f.busy, f.err = true, ""
		kind, name, typ := f.kind, f.input, f.typ
		data, pass, keep := []byte(f.keyText), f.pass, f.keep
		go func() {
			var (
				key remote.Key
				err error
			)
			switch kind {
			case "new":
				key, err = remote.NewKey(name, typ)
			case "import":
				key, err = remote.ImportKey(name, data, pass, keep)
			default:
				key, err = remote.ReplaceDefaultKey(typ)
			}
			a.laterService(func() {
				f.busy = false
				if err != nil {
					f.err = err.Error()
				} else {
					f.name, f.pub = key.Name, key.Public
					// The private key and its passphrase are kept now.
					f.keyText, f.pass = "", ""
				}
				a.refreshKeys()
			})
		}()
		return
	case "rename":
		if err = remote.RenameKey(f.name, f.input); err == nil {
			a.moveKeyUsers(f.name, f.input)
			a.keyForm = nil
		}
	case "delete":
		if err = remote.DeleteKey(f.name); err == nil {
			a.moveKeyUsers(f.name, "")
			a.keyForm = nil
		}
	}
	if err != nil {
		f.err = err.Error()
	}
	a.refreshKeys()
}

// importRows draws the rows of the Import Key dialog: the private key,
// pasted or read from a file, its name, and its passphrase when one
// protects it.
func (a *App) importRows(c *ui.Context, k *colors, f *keyForm) {
	ui.Text(c, "Paste a private key, or choose its file. GoRex reads OpenSSH, PEM and PuTTY keys.").
		FontSize(12.5).TextColor(k.text).LineHeight(1.45)
	ui.Row(c).Children(func() {
		if textButton(c, k, "Choose File…").Clicked() {
			a.chooseKeyFile(f)
		}
	})
	if ui.TextArea(c, &f.keyText).Font(termFont.Family).FontSize(11.5).FillWidth().Height(120).Placeholder("-----BEGIN OPENSSH PRIVATE KEY-----").Changed() {
		f.checkImport()
	}
	formHelp(c, k, "A pasted key passes through the clipboard, which other apps and keyboards can read. Choosing the file is safer.")
	formRow(c, k, "Name", func() {
		if ui.TextInput(c, &f.input).FillWidth().FontSize(13).Placeholder("such as laptop").Changed() {
			f.err = ""
		}
	})
	if !f.check.Protected {
		return
	}
	formRow(c, k, "Passphrase", func() {
		if ui.TextInput(c, &f.pass).Password().FillWidth().FontSize(13).Changed() {
			f.err = ""
		}
	})
	ui.Checkbox(c, &f.keep, "Keep the passphrase. GoRex asks for it once each time it starts.").FontSize(12.5)
	if !f.keep {
		formHelp(c, k, "GoRex keeps the key without its passphrase, like the keys it makes.")
	}
}

// checkImport reads the key the Import Key dialog has, for whether a
// passphrase protects it and for a name.
func (f *keyForm) checkImport() {
	f.err = ""
	f.check = remote.ImportCheck{}
	if strings.TrimSpace(f.keyText) == "" {
		return
	}
	check, err := remote.CheckImport([]byte(f.keyText))
	if err != nil {
		f.err = "GoRex can't read this as a private key: " + err.Error()
		return
	}
	f.check = check
	if f.input == "" {
		f.input = keyNameFrom(check.Comment)
	}
}

// chooseKeyFile asks for the file of the key to import, and reads it into
// the dialog f.
func (a *App) chooseKeyFile(f *keyForm) {
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Private key to import"})
		if err != nil || len(paths) == 0 || win == nil {
			return
		}
		data, err := os.ReadFile(paths[0])
		if ownKeys {
			// Android hands over a copy of the file, in a folder of its
			// own in the app's cache: no private key stays there.
			if dir := filepath.Dir(paths[0]); filepath.Base(filepath.Dir(dir)) == "picked" {
				os.RemoveAll(dir)
			}
		}
		win.Update(func() {
			if err != nil {
				f.err = "Can't read the file: " + err.Error()
				return
			}
			f.keyText = string(data)
			if f.input == "" {
				f.input = keyNameFrom(strings.TrimSuffix(filepath.Base(paths[0]), filepath.Ext(paths[0])))
			}
			f.checkImport()
			a.changed()
		})
	}()
}

// keyNameFrom makes a key's name of s, a file's or a comment's: "" when
// nothing of it fits.
func keyNameFrom(s string) string {
	name := strings.TrimLeft(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r) {
			return r
		}
		return '-'
	}, s), ".-")
	if remote.CheckKeyName(name) != nil {
		return ""
	}
	return name
}

// moveKeyUsers has the saved hosts that log in with the key old log in
// with the key name, "" for the default.
func (a *App) moveKeyUsers(old, name string) {
	for _, r := range loadRemotes() {
		if r.LoginKey == old {
			editRemote(r.Key, r.Target, func(r *savedRemote) { r.LoginKey = name })
		}
	}
}

// keysPage is the Keys page of Settings, where GoRex has keys of its own:
// each key with Copy, the default with Replace, the others with Rename
// and Delete, and making one.
func (a *App) keysPage(c *ui.Context, k *colors) {
	ui.Column(c).Gap(12).Children(func() {
		ui.Text(c, "GoRex logs in to hosts with these keys. A host uses the default key unless Host Settings chooses another. Add a key's line to ~/.ssh/authorized_keys on a host to log in there without a password.").
			FontSize(12).TextColor(k.textMuted).LineHeight(1.4)
		if a.keyErr != "" {
			ui.Text(c, "Can't read the keys: "+a.keyErr).FontSize(12).TextColor(ui.Hex("#ef4444")).Selectable()
		}
		ui.Column(c).Radius(10).Background(k.hover).Clip().Children(func() {
			for i, key := range a.keyList {
				if i > 0 {
					ui.Divider(c).Margin(0, 14)
				}
				ui.Column(c.Key("key/"+key.Name)).Padding(10, 14).Gap(6).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, keyLabel(key.Name)).FontSize(13).FontWeight(600).TextColor(k.text).Grow(1)
						if textButton(c, k, "Copy").Clicked() {
							a.services.WriteClipboard(key.Public)
							a.toast(ui.Toast{Title: "Copied " + keyLabel(key.Name), Type: "success"})
						}
						if key.Name == remote.DefaultKey {
							if textButton(c, k, "Replace…").Clicked() {
								a.keyForm = &keyForm{kind: "replace", name: key.Name}
							}
							return
						}
						if textButton(c, k, "Rename…").Clicked() {
							a.keyForm = &keyForm{kind: "rename", name: key.Name, input: key.Name}
						}
						if textButton(c, k, "Delete…").Clicked() {
							a.keyForm = &keyForm{kind: "delete", name: key.Name}
						}
					})
					ui.Text(c, key.Public).Font(termFont.Family).FontSize(11).TextColor(k.textMuted).SingleLine().Ellipsis("…")
					about := key.Type
					if key.Protected {
						about += " · protected by a passphrase"
					}
					if n := a.keyUses[keyName(key.Name)]; n > 0 {
						about += " · used by " + hostsCount(n)
					}
					ui.Text(c, about).FontSize(11.5).TextColor(k.textFaint)
				})
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			if textButton(c, k, "New Key…").Clicked() {
				a.keyForm = &keyForm{kind: "new"}
			}
			if textButton(c, k, "Import Key…").Clicked() {
				a.keyForm = &keyForm{kind: "import"}
			}
		})
	})
}
