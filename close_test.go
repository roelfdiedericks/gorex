package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A quiet shell is just as easy to lose as a running agent. Exercise the
// phone's sheet over a real split, with the other pane focused.
func TestMobileClosePane(t *testing.T) {
	a, tt := newTestApp(t)
	defaults := decodeSettings([]byte(`{"general":{"confirmClose":false}}`))
	host := Settings{General: General{ConfirmCloseSessions: off}}
	a.eff = effective(&defaults, &host)
	p := a.tab().Focus
	a.split(true)
	other := a.tab().Focus
	tt.SetSize(360, 640)
	p.info.Idle, p.info.Program, p.info.Shell, p.info.Dir = true, "", "sh", "/work"
	ask := func() {
		t.Helper()
		a.mobileClose(sessionClose{pane: p})
		tt.Frame()
		if p.closed || !tt.HasText("Close terminal pane?") {
			t.Fatalf("pane not protected: %q", tt.Texts())
		}
	}
	ask()
	if !tt.HasText("sh · /work") {
		t.Fatalf("idle shell not identified: %q", tt.Texts())
	}
	for _, label := range []string{"Keep open", "Close pane"} {
		b, ok := tt.AccessByRole(ui.RoleButton, label)
		r := b.Bounds
		if !ok || b.Offscreen || r.X < 0 || r.X+r.W > 360 || r.Y < 480 || r.Y+r.H > 640 || r.H < 48 {
			t.Fatalf("%s not reachable at the bottom: %+v", label, r)
		}
		t.Logf("%s: %+v", label, r)
	}
	for _, dismiss := range []string{"Keep open", "Back", "Escape", "outside", "Enter"} {
		switch dismiss {
		case "Keep open":
			if err := tt.Click(dismiss); err != nil {
				t.Fatal(err)
			}
		case "Back":
			tt.Key(0, ui.KeyBack)
		case "Escape":
			tt.Key(0, ui.KeyEscape)
		case "outside":
			tt.ClickAt(12, 15)
		case "Enter":
			tt.Key(0, ui.KeyEnter)
		}
		tt.Frame()
		if p.closed || other.closed || tt.HasText("Close terminal pane?") || len(a.tab().panes()) != 2 {
			t.Fatalf("%s didn't keep both sessions and dismiss the sheet: %q", dismiss, tt.Texts())
		}
		p.info.Idle, p.info.Program = false, "omp"
		ask()
	}
	if !tt.HasText("omp · /work") {
		t.Fatalf("agent not identified: %q", tt.Texts())
	}
	// A second close request can't retarget a visible confirmation.
	a.mobileClose(sessionClose{pane: other})
	if err := tt.Click("Close pane"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !p.closed || other.closed || !slices.Equal(a.tab().panes(), []*Pane{other}) {
		t.Fatal("didn't close just the original pane")
	}
}

func TestMobileCloseTabs(t *testing.T) {
	a, tt := newTestApp(t)
	a.eff = builtin
	keep := a.tab()
	tab := a.newTab(os.TempDir())
	a.split(false)
	tt.SetSize(360, 320)
	a.mobileClose(sessionClose{tabs: []*Tab{tab}})
	tt.Frame()
	if !tt.HasText("Close tab?") || !tt.HasText("2 terminal sessions") {
		t.Fatalf("split tab: %q", tt.Texts())
	}
	// Another session has joined the tab since the user was asked.
	a.split(true)
	if err := tt.Click("Close tab"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.tabs) != 2 || len(tab.panes()) != 3 || tab.Focus.closed {
		t.Fatal("stale confirmation closed a changed tab")
	}
	other := a.newTab(os.TempDir())
	targets := []*Tab{tab, other}
	a.mobileClose(sessionClose{tabs: targets})
	tt.Frame()
	if !tt.HasText("Close 2 other tabs?") || !tt.HasText("4 terminal sessions") {
		t.Fatalf("bulk close: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if len(a.tabs) != 3 || tt.HasText("Keep open") {
		t.Fatal("cancelling Close Other Tabs didn't cancel the whole operation")
	}
	a.mobileClose(sessionClose{tabs: targets})
	tt.Frame()
	if err := tt.Click("Close tabs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(a.tabs, []*Tab{keep}) || keep.Focus.closed || tt.HasText("Keep open") {
		t.Fatal("one confirmation didn't close exactly the other tabs")
	}
}

func TestMobileCloseExemptions(t *testing.T) {
	a, tt := newTestApp(t)
	a.eff = builtin
	keep := a.tab().Focus
	ed := a.newEditorTab(t.TempDir())
	a.mobileClose(sessionClose{tabs: []*Tab{ed}})
	if len(a.tabs) != 1 || a.tab().Focus != keep || keep.closed {
		t.Fatal("an unmodified editor tab should close immediately")
	}
	a.split(false)
	p := a.tab().Focus
	a.mobileClose(sessionClose{pane: p})
	tt.Frame()
	if !tt.HasText("Keep open") {
		t.Fatal("no prompt before shell exit")
	}
	waitFor(t, tt, "shell prompt", func() bool { return strings.Contains(p.term.Text(), testShell.prompt) })
	p.term.Send([]byte("exit\r"))
	waitFor(t, tt, "shell exit", func() bool { return p.closed })
	if tt.HasText("Keep open") || keep.closed {
		t.Fatal("exit left a stale prompt over the remaining pane")
	}
	defaults := decodeSettings([]byte(`{"general":{"confirmCloseSessions":false,"confirmClose":true}}`))
	host := Settings{General: General{ConfirmCloseSessions: on}}
	a.eff = effective(&defaults, &host)
	other := a.newTab(os.TempDir())
	a.mobileClose(sessionClose{tabs: []*Tab{other}})
	if len(a.tabs) != 1 || keep.closed || !other.Focus.closed {
		t.Fatal("local mobile opt-out didn't close the tab immediately")
	}
}
