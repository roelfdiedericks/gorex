package main

import (
	"context"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"gorex/internal/askpass"
	"gorex/internal/rex"
)

// loginPrompt is what ssh asks while the window connects (gen): a
// password, a passphrase, a code, whether to trust a host's key. The
// window shows it until the user answers, which goes back to ssh by
// reply, or the prompt goes.
type loginPrompt struct {
	askpass.Prompt
	host  string
	gen   int64
	reply chan loginReply
}

type loginReply struct {
	answer string
	ok     bool
}

// loginSession starts the session through which the ssh's of a connect
// of the window (gen) to b ask the user. It is nil when the window can't
// ask, whose ssh's then ask nothing.
func (a *App) loginSession(win *mygo.Window, b binding, gen int64) *askpass.Session {
	a.askOnce.Do(func() {
		if err := os.MkdirAll(rex.Dir(), 0o700); err != nil {
			a.askErr = err
			return
		}
		a.askSrv, a.askErr = askpass.Listen(rex.Dir())
	})
	if a.askSrv == nil {
		a.logConn("GoRex can't ask for passwords: " + a.askErr.Error())
		return nil
	}
	return a.askSrv.Session(func(ctx context.Context, p askpass.Prompt) (string, bool) {
		lp := &loginPrompt{Prompt: p, host: b.label(), gen: gen, reply: make(chan loginReply, 1)}
		a.logConn("ssh is asking: " + firstLine(p.Text))
		win.Update(func() {
			if a.gen.Load() != gen {
				lp.reply <- loginReply{}
				return
			}
			a.login, a.loginText = lp, ""
		})
		select {
		case r := <-lp.reply:
			return r.answer, r.ok
		case <-ctx.Done():
			win.Update(func() {
				if a.login == lp {
					a.login, a.loginText = nil, ""
				}
			})
			return "", false
		}
	})
}

// endLogin answers lp, if it still shows, and takes it away. The
// Connection Log tells what the user did, never what they typed.
func (a *App) endLogin(lp *loginPrompt, answer string, ok bool) {
	if lp == nil || a.login != lp {
		return
	}
	a.login, a.loginText = nil, ""
	switch {
	case !ok:
		a.logConn("cancelled")
	case lp.Kind == askpass.HostKey && answer == "yes":
		a.logConn("trusted the host's key")
	case lp.Kind == askpass.HostKey:
		a.logConn("did not trust the host's key")
	default:
		a.logConn("answered")
	}
	lp.reply <- loginReply{answer, ok}
}

// loginDialog shows what ssh asks while the window connects: its words,
// as ssh wrote them, and a field for a secret, which never shows, or
// buttons for a yes or no.
func (a *App) loginDialog(c *ui.Context, k *colors) {
	lp := a.login
	if lp == nil {
		return
	}
	if lp.gen != a.gen.Load() {
		// The window moved on: another host, or connecting again.
		a.endLogin(lp, "", false)
		return
	}
	end := func(answer string, ok bool) { a.later(c, func() { a.endLogin(lp, answer, ok) }) }
	open := true
	head := dialogHeading{"key-round", "Log in to " + lp.host, c.Theme().Accent}
	switch lp.Kind {
	case askpass.HostKey:
		head = dialogHeading{"shield", "Verify the key for " + lp.host, c.Theme().Warning}
	case askpass.Confirm, askpass.Notice:
		head = dialogHeading{"server", lp.host, c.Theme().Accent}
	}
	formDialog(c, k, &open, 520, head, func() {
		prefsCard(c, k).Padding(14).Gap(10).Children(func() {
			prompt := strings.TrimSpace(lp.Text)
			message := dialogText(c, k, prompt).TextColor(k.text).Selectable()
			if lp.Kind == askpass.HostKey {
				message.Font(termFont.Family).FontSize(12.5)
			}
			if lp.Again {
				formError(c, k, "That didn't work. Try again.")
			}
			if lp.Kind == askpass.Secret {
				in := ui.TextInput(c, &a.loginText).Label(prompt).Password().FillWidth().FontSize(14).AutoFocus()
				if in.Submitted() {
					end(a.loginText, true)
				}
			}
		})
		if lp.Kind == askpass.HostKey {
			dialogText(c, k, "Compare the fingerprint with one you trust before connecting. If you can't verify it, choose Don't Connect.")
		}
	}, func() {
		if lp.Kind == askpass.HostKey {
			if ui.Button(c, "Don't Connect").Clicked() {
				end("no", true)
			}
			if ui.Button(c, "Trust and Connect").Clicked() {
				end("yes", true)
			}
			return
		}
		if ui.Button(c, "Cancel").Clicked() {
			end("", false)
		}
		if lp.Kind != askpass.Notice && ui.PrimaryButton(c, "OK").Clicked() {
			end(a.loginText, true)
		}
	})
	if !open {
		// Escape, or a click beside the dialog.
		end("", false)
	}
}

// firstLine is the first line of s.
func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l)
}
