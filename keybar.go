package main

import (
	"runtime"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// touchKeys is whether a window shows the keys a phone's keyboard lacks,
// under a terminal that has the focus: on Android.
const touchKeys = runtime.GOOS == "android"

// keyBar draws, while a terminal pane has the focus, the keys a phone's
// keyboard lacks: Esc and Tab, Ctrl and Alt, the arrows, and symbols its
// first page of letters doesn't have. Ctrl and Alt hold for the next key,
// of the bar or of the keyboard (barText); a second tap lets go.
func (a *App) keyBar(c *ui.Context, k *colors) {
	if !touchKeys {
		return
	}
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.Kind != paneTerminal || t.Focus.term == nil {
		return
	}
	term := t.Focus.term
	// A tap on a key leaves the focus, and the phone's keyboard, with the
	// terminal.
	ui.Row(c).Height(42).Padding(2, 4, 4, 4).Gap(3).Shrink(0).KeepFocus().Children(func() {
		key := func(label string, held bool, press func()) {
			b := ui.Box(c.Key("key/" + label)).Grow(1).FillHeight().Center().Radius(7).Role(ui.RoleButton).Label(label).
				Background(k.text.Alpha(0.07))
			if held {
				b.Background(k.busy.Alpha(0.45))
			} else if b.Pressed() {
				b.Background(k.pressed)
			}
			if b.Clicked() {
				press()
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(14).FontWeight(600).TextColor(k.text)
			})
		}
		named := func(label string, kk ui.Key) {
			key(label, false, func() { a.barKey(term, kk) })
		}
		hold := func(label string, m ui.Modifiers) {
			key(label, a.keyMods&m != 0, func() { a.keyMods ^= m })
		}
		named("Esc", ui.KeyEscape)
		named("Tab", ui.KeyTab)
		hold("Ctrl", ui.Ctrl)
		hold("Alt", ui.Alt)
		named("←", ui.KeyLeft)
		named("↓", ui.KeyDown)
		named("↑", ui.KeyUp)
		named("→", ui.KeyRight)
		for _, s := range []string{"|", "~", "/", "-"} {
			key(s, false, func() {
				if !a.barText(term, s) {
					term.Send([]byte(s))
				}
			})
		}
	})
}

// barKey sends key with the modifiers the key bar holds, and lets go of
// them.
func (a *App) barKey(term *terminal.Terminal, key ui.Key) {
	term.SendKey(a.keyMods, key, "")
	a.keyMods = 0
}

// barText sends text, typed after the key bar's Ctrl or Alt, with them,
// lets go of them, and reports whether it did: with neither held, the
// text is the terminal's to send as typed. A key types it where one
// does, else Ctrl makes a control character of it and Alt puts Escape
// before it, as terminals have it.
func (a *App) barText(term *terminal.Terminal, text string) bool {
	mods := a.keyMods
	if mods == 0 {
		return false
	}
	a.keyMods = 0
	r, size := utf8.DecodeRuneInString(text)
	if size != len(text) || r == utf8.RuneError {
		term.Send([]byte(text)) // more than a character, as pasted
		return true
	}
	if key, shift, ok := keyOfRune(r); ok {
		if shift {
			mods |= ui.Shift
		}
		term.SendKey(mods, key, "")
		return true
	}
	out := []byte(text)
	if mods&ui.Ctrl != 0 && r >= '@' && r <= '~' {
		out = []byte{byte(r) & 0x1f}
	}
	if mods&ui.Alt != 0 {
		out = append([]byte{0x1b}, out...)
	}
	term.Send(out)
	return true
}

// keyOfRune returns the key of a US keyboard that types r, and whether
// with Shift; false for a character no key types alone.
func keyOfRune(r rune) (ui.Key, bool, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return ui.KeyA + ui.Key(r-'a'), false, true
	case r >= 'A' && r <= 'Z':
		return ui.KeyA + ui.Key(r-'A'), true, true
	case r >= '0' && r <= '9':
		return ui.Key0 + ui.Key(r-'0'), false, true
	}
	if k, ok := symbolKeys[r]; ok {
		return k, false, true
	}
	return 0, false, false
}

// symbolKeys are the keys that type symbols without Shift.
var symbolKeys = map[rune]ui.Key{
	'-': ui.KeyMinus, '=': ui.KeyEqual, ',': ui.KeyComma, '.': ui.KeyPeriod, '/': ui.KeySlash,
	';': ui.KeySemicolon, '\'': ui.KeyQuote, '[': ui.KeyBracketLeft, ']': ui.KeyBracketRight,
	'\\': ui.KeyBackslash, '`': ui.KeyBackquote, ' ': ui.KeySpace,
}
