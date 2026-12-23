package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"gorex/internal/rex"
)

func tspDocEditFixture(text string) (*App, *Pane, *rex.Surface, *tspDocState, func() []map[string]any) {
	a, p := new(App), &Pane{stream: new(rex.Stream)}
	n := &rex.TSPNode{ID: "plan", Kind: "doc", Props: map[string]any{"text": text, "edit": true}}
	sf := &rex.Surface{ID: "sheet", Image: 7, Root: n}
	d := &tspDocState{node: n}
	d.hearSource(text)
	p.tspDocs = map[tspViewKey]*tspDocState{{sf.ID, sf.Image, n.ID}: d}
	return a, p, sf, d, tspTestEvents(a, p, sf)
}

func TestTSPDocEditIdleAndEcho(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, p, sf, d, events := tspDocEditFixture("A")
		d.edit.active = true
		d.edit.st = &editor.State{Buffer: editor.NewBuffer(d.source)}
		typeText := func(text string) {
			b := d.edit.st.Buffer
			b.Edit(editor.Edit{Start: b.Len(), End: b.Len(), Text: text})
			d.captureDraft()
			a.tspDocDelay(p, sf, d)
		}
		advance := func(ms int) {
			time.Sleep(time.Duration(ms) * time.Millisecond)
			synctest.Wait()
			a.runPosted()
		}
		typeText("B")
		advance(200)
		typeText("C")
		advance(299)
		if got := events(); len(got) != 0 || !d.unsettled() {
			t.Fatalf("sent during typing: %v", got)
		}
		advance(1)
		if got := events(); len(got) != 1 || got[0]["ev"] != "change" || got[0]["text"] != "ABC" {
			t.Fatalf("first idle change: %v", got)
		}
		typeText("D")
		advance(300)
		if got := events(); len(got) != 2 || got[1]["text"] != "ABCD" {
			t.Fatalf("second idle change: %v", got)
		}
		typeText("E")
		d.hearSource("ABC")
		if d.source != "ABCDE" || !d.unsettled() || d.edit.other != nil {
			t.Fatal("old echo replaced typing or made the review actionable")
		}
		a.tspDocExit(p, sf, d)
		advance(500)
		got := events()
		if len(got) != 4 || got[2]["text"] != "ABCDE" || got[3]["ev"] != "editing" || got[3]["on"] != false {
			t.Fatalf("exit should flush once before editing off: %v", got)
		}
		d.hearSource("ABCDE")
		if d.unsettled() {
			t.Fatal("latest echo did not settle the skipped older change")
		}
	})
}

func TestTSPDocEditTimerAfterSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, p, sf, d, events := tspDocEditFixture("original")
		d.edit.active, d.source = true, "unsent"
		a.tspDocDelay(p, sf, d)
		time.Sleep(300 * time.Millisecond)
		synctest.Wait() // the callback is already posted when the surface goes away
		d.stopEdit()
		a.runPosted()
		if got := events(); len(got) != 0 || d.source != "original" || d.editing() {
			t.Fatalf("closed surface retained or delivered an edit: %v", got)
		}
	})
}

func TestTSPDocEditLargeChange(t *testing.T) {
	text := strings.Repeat("Résumé \U00010437\r\n", 6000)
	a, p, sf, d, events := tspDocEditFixture(text)
	b := editor.NewBuffer(text)
	d.edit.active, d.edit.st = true, &editor.State{Buffer: b}
	b.Edit(editor.Edit{Start: b.Len(), End: b.Len(), Text: "最後"})
	a.tspDocExit(p, sf, d)
	got := events()
	if len(got) != 2 || got[0]["sf"] != sf.ID || got[0]["id"] != d.node.ID || got[0]["ev"] != "change" ||
		got[0]["text"] != text+"最後" || got[1]["ev"] != "editing" || got[1]["on"] != false {
		t.Fatal("exit lost part of the large source, its original line endings or its event order")
	}
	d.deliveryFailed()
	if !d.unsettled() || d.source != text+"最後" {
		t.Fatal("delivery failure lost the draft or allowed approval")
	}
}

func TestTSPDocEditRemote(t *testing.T) {
	const original = "\U00010437\nbody"
	a, p, sf, d, events := tspDocEditFixture(original)
	st := &editor.State{Buffer: editor.NewBuffer(original)}
	d.edit.active, d.edit.st = true, st
	st.Select(len(original), len(original))
	st.Insert("!")
	a.tspDocFlush(p, sf, d)
	events()
	d.hearSource(original + "!")
	st.Select(len(original), len("\U00010437\n"))
	const remote = "\U00010438 café\nbody"
	d.hearSource(remote + "!")
	if st.SelectedText() != "body" || st.Cursor() != len("\U00010438 café\n") || d.unsettled() {
		t.Fatalf("reversed selection did not follow remote splice: %v", st.Selection())
	}
	if !st.Run(editor.Undo) || st.Buffer.String() != remote {
		t.Fatalf("local undo also undid the program's change: %q", st.Buffer.String())
	}
	// Input arrived between frames. Do not apply a conflicting program
	// edit, even though the reader has not seen the undo yet.
	d.hearSource("program replacement")
	a.tspDocExit(p, sf, d)
	got := events()
	if d.source != remote || !d.unsettled() || len(got) != 2 || got[1]["ev"] != "editing" {
		t.Fatalf("conflict silently chose a version: %q, %v", d.source, got)
	}
	tt := ui.NewTester(func(c *ui.Context) {
		a.tspDocConflict(c, &colors{}, p, sf, d)
	}, 600, 250)
	tt.Frame()
	if !tt.HasText("program replacement") {
		t.Fatalf("missing conflicting version: %v", tt.Texts())
	}
	if err := tt.Click("Use program version"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.unsettled() || d.source != "program replacement" || st.Buffer.String() != d.source || len(events()) != 2 {
		t.Fatal("accepting the program's text sent a local edit or left a stale buffer")
	}
}

func TestTSPDocEditMixedEndings(t *testing.T) {
	a, p, sf, d, events := tspDocEditFixture("one\ntwo\nthree")
	d.edit.active = true
	d.edit.st = &editor.State{Buffer: editor.NewBuffer(d.source)}
	const remote = "one\r\ntwo\nthree"
	d.hearSource(remote)
	d.edit.st.Select(len("one\ntwo"), len("one\ntwo"))
	d.edit.st.Insert("!")
	a.tspDocExit(p, sf, d)
	if got := events(); len(got) != 2 || got[0]["text"] != "one\r\ntwo!\nthree" {
		t.Fatalf("typing after a remote edit converted unrelated line endings: %v", got)
	}
}

func TestTSPDocEditFocus(t *testing.T) {
	const prefix = "## Plan\r\n\U00010437"
	for _, escape := range []bool{true, false} {
		a, p, sf, d, events := tspDocEditFixture(prefix + "body")
		enter, move, leaked := true, false, false
		var other string
		tt := ui.NewTester(func(c *ui.Context) {
			if c.Shortcut(0, ui.KeyEscape) {
				leaked = true
			}
			ui.Column(c).Fill().Children(func() {
				field := ui.TextInput(c.Key("other"), &other)
				if move {
					field.Focus()
					move = false
				}
				if enter {
					a.tspDocEnter(c, p, sf, d, len(prefix))
					enter = false
				}
				if d.editing() {
					a.tspDocEditor(c, &colors{}, p, sf, d)
				}
			})
		}, 600, 300)
		tt.Frame()
		tt.Type("new ")
		tt.Frame()
		if escape {
			tt.Key(0, ui.KeyEscape)
		} else {
			move = true
		}
		tt.Frame()
		tt.Frame()
		got := events()
		if leaked || d.editing() || (a.focusReq == p) != escape || len(got) != 3 ||
			got[0]["ev"] != "editing" || got[0]["on"] != true || got[1]["ev"] != "change" ||
			got[1]["text"] != prefix+"new body" || got[2]["ev"] != "editing" || got[2]["on"] != false {
			t.Fatalf("Escape=%t: leaked=%t, editing=%t, restore=%t, events=%v", escape, leaked, d.editing(), a.focusReq == p, got)
		}
		if escape {
			d.hearSource(prefix + "new body")
			enter = true
			tt.Frame()
			if !d.edit.st.Run(editor.Undo) {
				t.Fatal("switching back to the source lost undo history")
			}
			a.tspDocExit(p, sf, d)
			if got := events(); len(got) != 6 || got[4]["text"] != prefix+"body" {
				t.Fatalf("undo after re-entry: %v", got)
			}
		} else {
			tt.Type("still here")
			tt.Frame()
			if other != "still here" {
				t.Fatal("blur stole the other field's focus")
			}
		}
	}
}
