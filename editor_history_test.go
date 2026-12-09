package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestPaneHistory: an editor pane goes back and forward along the files
// it showed, as a browser's tab, with Alt+← and Alt+→ (⌘[ and ⌘] on
// macOS) and the mouse's side buttons, each file the view it was left
// as; opening a file after going back drops what was ahead.
func TestPaneHistory(t *testing.T) {
	a, tt := newTestApp(t)
	a.eff = builtin
	root := testDir(t)
	defer os.RemoveAll(root)
	file := func(name string) string { return filepath.Join(root, name) }
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		os.WriteFile(file(name), []byte(name+"\n"), 0o644)
	}
	tab := a.newEditorTab(root)
	open := func(name string) {
		a.openFile(tab, file(name), false)
		waitFor(t, tt, name, func() bool { p := tab.treeFocus(); return p.edit.path == file(name) && p.edit.buf != nil })
	}
	open("a.txt")
	first := tab.treeFocus().edit
	open("b.txt")
	open("c.txt")
	p := tab.treeFocus()
	if len(p.back) != 2 || len(p.fwd) != 0 {
		t.Fatalf("history after three files: back %d, forward %d", len(p.back), len(p.fwd))
	}
	mods, back, fwd := ui.Alt, ui.KeyLeft, ui.KeyRight
	if runtime.GOOS == "darwin" {
		mods, back, fwd = ui.Cmd, ui.KeyBracketLeft, ui.KeyBracketRight
	}
	step := func(mods ui.Modifiers, key ui.Key, want string) {
		t.Helper()
		tt.Key(mods, key)
		tt.Frame()
		waitFor(t, tt, want, func() bool { return p.edit.path == file(want) && p.edit.buf != nil })
	}
	step(mods, back, "b.txt")
	step(mods, back, "a.txt")
	if p.edit != first {
		t.Error("going back did not bring the view the file was left as")
	}
	tt.Key(mods, back)
	tt.Frame()
	if p.edit.path != file("a.txt") {
		t.Errorf("back past the first file showed %s", p.edit.path)
	}
	step(mods, fwd, "b.txt")
	step(0, ui.KeyForward, "c.txt")
	step(0, ui.KeyBack, "b.txt")
	open("d.txt")
	if len(p.fwd) != 0 || len(p.back) != 2 {
		t.Errorf("opening a file after going back: back %d, forward %d", len(p.back), len(p.fwd))
	}
}
