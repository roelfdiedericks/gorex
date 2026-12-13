package main

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// recConn is a terminal's Conn that keeps what the terminal sends.
type recConn struct {
	mu  sync.Mutex
	out []byte
}

func (c *recConn) Read([]byte) (int, error) { select {} }
func (c *recConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.out = append(c.out, p...)
	return len(p), nil
}
func (c *recConn) Close() error { return nil }

// take waits a moment for what the terminal sends, and returns it.
func (c *recConn) take() string {
	time.Sleep(50 * time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	s := string(c.out)
	c.out = nil
	return s
}

// The key bar's Ctrl and Alt go with the next key, of the bar or typed,
// and let go after it; with neither held, typed text is the terminal's.
func TestKeyBarModifiers(t *testing.T) {
	conn := &recConn{}
	// The bar's Alt is Meta, as it is on a phone; a Mac's terminal makes
	// Option of Alt unless Option as Alt is on.
	term, err := terminal.New(terminal.Options{Conn: conn, OptionAsAlt: true})
	if err != nil {
		t.Skip("no terminal:", err)
	}
	defer term.Close()
	a := &App{}
	for _, tc := range []struct {
		name string
		mods ui.Modifiers
		text string
		want string
	}{
		{"Ctrl and a letter", ui.Ctrl, "c", "\x03"},
		{"Alt and a letter", ui.Alt, "x", "\x1bx"},
		{"Ctrl and a symbol no key types alone", ui.Ctrl, "|", "\x1c"},
	} {
		a.keyMods = tc.mods
		if !a.barText(term, tc.text) {
			t.Errorf("%s: not taken", tc.name)
		}
		if got := conn.take(); got != tc.want {
			t.Errorf("%s: sent %q, want %q", tc.name, got, tc.want)
		}
		if a.keyMods != 0 {
			t.Errorf("%s: the bar still holds %v", tc.name, a.keyMods)
		}
	}
	if a.barText(term, "c") {
		t.Error("text typed with nothing held was taken")
	}
	a.keyMods = ui.Ctrl
	a.barKey(term, ui.KeyUp)
	if got := conn.take(); got != "\x1b[1;5A" {
		t.Errorf("Ctrl and ↑ sent %q", got)
	}
	if a.keyMods != 0 {
		t.Errorf("the bar still holds %v after ↑", a.keyMods)
	}
}
