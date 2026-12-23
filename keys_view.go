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
	t := c.Theme()
	head := dialogHeading{"key-round", "New key", t.Accent}
	action := "Make Key"
	switch f.kind {
	case "import":
		head.title, action = "Import key", "Import Key"
	case "replace":
		head = dialogHeading{"refresh-cw", "Replace the default key?", t.Danger}
		action = "Replace Key"
	case "rename":
		head = dialogHeading{"pencil", "Rename " + f.name, t.Accent}
		action = "Rename"
	case "delete":
		head = dialogHeading{"trash-2", "Delete " + f.name + "?", t.Danger}
		action = "Delete Key"
	}
	if f.pub != "" {
		head = dialogHeading{"check", keyLabel(f.name), t.Success}
	}
	formDialog(c, k, &open, 520, head, func() {
		if f.pub != "" {
			dialogText(c, k, "Add the public key to ~/.ssh/authorized_keys on the hosts where you want to log in without a password.")
			formGroup(c, k, "Public key", func() {
				ui.Text(c, f.pub).Font(termFont.Family).FontSize(12).LineHeight(1.45).TextColor(k.text).Selectable()
			})
			return
		}
		switch f.kind {
		case "new", "rename", "replace":
			if f.kind == "replace" {
				dialogNotice(c, k, "key-round", "Hosts that only recognise the old key will ask for a password until you add the new public key.", t.Danger)
			} else if f.kind == "new" {
				dialogText(c, k, "GoRex creates the key on this phone. Choose it in Host Settings to use it for a connection.")
			}
			prefsCard(c, k).Padding(12, 14).Gap(10).Children(func() {
				if f.kind != "replace" {
					formRow(c, k, "Name", func() {
						in := ui.TextInput(c, &f.input).Label("Name").FillWidth().FontSize(13).Placeholder("For example, laptop").AutoFocus()
						if in.Changed() {
							f.err = ""
						}
						if in.Submitted() {
							a.later(c, func() { a.runKeyForm(f) })
						}
					})
				}
				if f.kind == "rename" {
					return
				}
				if f.typ == "" {
					f.typ = remote.DefaultKeyType
				}
				formRow(c, k, "Type", func() {
					ui.Select(c, &f.typ, remote.KeyTypes).Label("Key type").Grow(1).MinWidth(0)
				})
				if f.typ == remote.KeyMLDSA44Ed25519 {
					formHelp(c, k, "This post-quantum key requires OpenSSH 10.6 or later on the host.")
				}
			})
		case "import":
			a.importRows(c, k, f)
		case "delete":
			what := "This permanently deletes the key. You won't be able to use it to log in again."
			if n := a.keyUses[f.name]; n == 1 {
				what += " The host that uses it will switch to the default key."
			} else if n > 1 {
				what += " The " + strconv.Itoa(n) + " hosts that use it will switch to the default key."
			}
			dialogNotice(c, k, "key-round", what, t.Danger)
		}
		formError(c, k, f.err)
	}, func() {
		if f.pub != "" {
			label := "Copy"
			if f.copied {
				label = "Copied"
			}
			if ui.Button(c, label).Clicked() {
				a.services.WriteClipboard(f.pub)
				f.copied = true
			}
			if ui.PrimaryButton(c, "Done").Clicked() {
				a.keyForm = nil
			}
			return
		}
		if ui.Button(c, "Cancel").Clicked() {
			a.keyForm = nil
		}
		if f.busy {
			action = "Making Key…"
			if f.kind == "import" {
				action = "Importing…"
			}
		}
		button := ui.PrimaryButton
		if f.kind == "replace" || f.kind == "delete" {
			button = destructiveButton
		}
		if button(c, action).Disabled(f.busy).Clicked() {
			a.later(c, func() { a.runKeyForm(f) })
		}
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
	formGroup(c, k, "Private key", func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			dialogText(c, k, "Choose an OpenSSH, PEM or PuTTY file or paste the key below.").Basis(180).Grow(1)
			if ui.Button(c, "Choose File…").Clicked() {
				a.chooseKeyFile(f)
			}
		})
		if ui.TextArea(c, &f.keyText).Label("Private key").Font(termFont.Family).FontSize(12).FillWidth().Height(120).Placeholder("-----BEGIN OPENSSH PRIVATE KEY-----").Changed() {
			f.checkImport()
		}
		dialogText(c, k, "Choosing a file is safer. Other apps and keyboards may read a key you copy to the clipboard.").FontSize(12)
	})
	formGroup(c, k, "Key details", func() {
		formRow(c, k, "Name", func() {
			if ui.TextInput(c, &f.input).Label("Name").FillWidth().FontSize(13).Placeholder("For example, laptop").Changed() {
				f.err = ""
			}
		})
		if !f.check.Protected {
			return
		}
		formRow(c, k, "Passphrase", func() {
			if ui.TextInput(c, &f.pass).Label("Passphrase").Password().FillWidth().FontSize(13).Changed() {
				f.err = ""
			}
		})
		ui.Checkbox(c, &f.keep, "Keep the passphrase. GoRex asks for it once each time it starts.").FontSize(13)
		if !f.keep {
			dialogNotice(c, k, "shield", "GoRex will store the key without its passphrase.", c.Theme().Warning)
		}
	})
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
		dialogText(c, k, "GoRex uses the default key unless you choose another in Host Settings. Add a public key to ~/.ssh/authorized_keys on the host to log in without a password.")
		if a.keyErr != "" {
			formError(c, k, "Can't read the keys: "+a.keyErr)
		}
		prefsCard(c, k).Children(func() {
			for i, key := range a.keyList {
				if i > 0 {
					prefsRule(c, k)
				}
				ui.Column(c.Key("key/"+key.Name)).Padding(10, 14).Gap(6).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Icon(c, icon("key-round")).Size(15, 15).TextColor(c.Theme().Accent)
						ui.Text(c, keyLabel(key.Name)).FontSize(13).FontWeight(600).TextColor(k.text).Grow(1)
						if ui.Button(c, "Copy").Clicked() {
							a.services.WriteClipboard(key.Public)
							a.toast(ui.Toast{Title: "Copied " + keyLabel(key.Name), Type: "success"})
						}
						if key.Name == remote.DefaultKey {
							if destructiveButton(c, "Replace…").Clicked() {
								a.keyForm = &keyForm{kind: "replace", name: key.Name}
							}
							return
						}
						if ui.Button(c, "Rename…").Clicked() {
							a.keyForm = &keyForm{kind: "rename", name: key.Name, input: key.Name}
						}
						if destructiveButton(c, "Delete…").Clicked() {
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
		ui.Row(c).Gap(8).Wrap().Children(func() {
			if ui.PrimaryButton(c, "New Key…").Clicked() {
				a.keyForm = &keyForm{kind: "new"}
			}
			if ui.Button(c, "Import Key…").Clicked() {
				a.keyForm = &keyForm{kind: "import"}
			}
		})
	})
}
