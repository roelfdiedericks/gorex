package main

import (
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPDocAnchor(t *testing.T) {
	const text = "x\U0001d11exx"
	for _, tc := range []struct {
		quote      string
		at, lo, hi int
	}{
		{"x", 3, 5, 6}, {"x", 4, 6, 7}, {"\U0001d11ex", 1, 1, 6},
		{"x", 2, 0, 1}, // inside the surrogate pair, not the x after it
		{"x", -1, 0, 1}, {"x", 8, 0, 1}, {"x", 1, 0, 1},
		{"", 0, 0, 0}, {"gone", 0, 0, 0},
	} {
		lo, hi, ok := tspDocAnchor(text, tc.quote, tc.at)
		if lo != tc.lo || hi != tc.hi || ok != (tc.hi != 0) {
			t.Errorf("%q at %d: got %d:%d, %v; want %d:%d", tc.quote, tc.at, lo, hi, ok, tc.lo, tc.hi)
		}
	}
}

func TestTSPDocCardPlacement(t *testing.T) {
	for _, tc := range []struct {
		active int
		want   [3]float32
	}{
		{-1, [3]float32{50, 88, 146}},
		{1, [3]float32{22, 60, 118}},
		{2, [3]float32{0, 38, 96}}, // no room above the last quote
	} {
		cards := []tspDocCard{{top: 50, height: 30}, {top: 60, height: 50}, {top: 70, height: 80}}
		tspDocPlaceCards(cards, tc.active, 8)
		for i := range cards {
			if cards[i].top != tc.want[i] {
				t.Errorf("active %d, card %d at %g, want %g", tc.active, i, cards[i].top, tc.want[i])
			}
		}
	}
}

func TestTSPDocNoteReanchor(t *testing.T) {
	n := &rex.TSPNode{Props: map[string]any{"comment": true, "comments": []any{
		map[string]any{"id": "a", "quote": "one", "at": float64(4), "note": "second"},
		map[string]any{"id": "b", "quote": "one", "at": 4.5, "note": "first"},
		map[string]any{"id": "c", "quote": "two", "note": "orphan"},
		map[string]any{"id": "c", "quote": "one", "note": "duplicate"},
		false, map[string]any{"id": 5, "quote": "one", "note": "bad id"},
	}}}
	d := &tspDocState{node: n, source: "one one"}
	marks := d.noteMarks()
	if len(marks) != 3 || marks[0].end != 0 || marks[1].start != 0 || marks[1].end != 3 || marks[2].start != 4 {
		t.Fatalf("orphan first and anchored marks in source order: %+v", marks)
	}
	d.activateNote(2)
	d.source = "one two" // local text can change without a revision
	marks = d.noteMarks()
	if !marks[0].active || marks[0].start != 0 || marks[2].start != 4 || d.notes.cards[2].id != "c" {
		t.Fatalf("active id or fallback lost after reanchoring: %+v", marks)
	}
	// A new comment identical to an earlier one still needs its own echo.
	d.notes.waiting = &tspDocNote{quote: "one", at: 4, text: "second"}
	n.Rev++
	d.noteMarks()
	if !d.notesPending() {
		t.Fatal("an old card acknowledged another comment")
	}
	d.notesFailed()
	if !d.notesPending() || d.notes.draft == nil || d.notes.draft.text != "second" {
		t.Fatal("delivery failure lost the draft")
	}
	d.stopNotes()
	if d.notesPending() || len(d.noteMarks()) != 3 {
		t.Fatal("sweep should keep only the program's notes")
	}
}

func TestTSPDocNoteEvents(t *testing.T) {
	const prefix, quote = "\U0001d11e **repeat**\n\n", "**repeat**"
	n := &rex.TSPNode{ID: "body", Kind: "doc", Props: map[string]any{"text": prefix + quote, "comment": true}}
	d := &tspDocState{node: n, source: prefix + quote}
	sf := &rex.Surface{ID: "review", Image: 7, Root: n}
	a, p := &App{eff: builtin}, &Pane{stream: new(rex.Stream)}
	k := &colors{}
	events := tspTestEvents(a, p, sf)
	sel := tspDocRange{0, 4}
	var narrow, escaped bool
	tt := ui.NewTester(func(c *ui.Context) {
		panel := ui.Column(c).Fill()
		panel.Children(func() {
			returnTo := ui.Box(c.Key("review")).Focusable().AutoFocus().Label("Review").Size(10, 10)
			if a.focusReq == p {
				returnTo.Focus()
				a.focusReq = nil
			}
			ui.Scroll(c).TrackScroll(&d.scroll).FillWidth().Grow(1).Children(func() {
				var body ui.Element
				if narrow {
					body = ui.Column(c).Width(420)
				} else {
					body = ui.Row(c).FillWidth().AlignItems(ui.Start)
				}
				body.Children(func() {
					ui.Text(c, d.source).Grow(1).MinHeight(90)
					marks := d.noteMarks()
					for i := range marks {
						marks[i].y = 50
					}
					a.tspDocCards(c, k, p, sf, d, sel, marks, narrow)
				})
			})
		})
		if panel.Shortcut(0, ui.KeyEscape) {
			escaped = true
		}
	}, 760, 520)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %q", err, tt.Texts())
		}
		tt.Frame()
	}
	tt.Advance(250 * time.Millisecond)
	sel = tspDocRange{len(prefix), len(d.source)}
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("Comment") {
		t.Fatal("moving the selection didn't restart the delay")
	}
	tt.Advance(50 * time.Millisecond)
	click("Comment")
	sel = tspDocRange{}
	if !tt.Focused("Comment text") || !d.notesPending() {
		t.Fatalf("draft didn't take focus: %q", tt.Texts())
	}
	tt.Type("check")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("this")
	tt.Frame()
	if len(events()) != 0 || !tt.Focused("Comment text") {
		t.Fatal("Shift+Enter submitted the note")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	want := []map[string]any{{"ev": "comment", "sf": "review", "id": "body", "quote": quote, "at": 15, "note": "check\nthis"}}
	if got := events(); !reflect.DeepEqual(got, want) || !d.notesPending() || !tt.HasText("check\nthis") {
		t.Fatalf("pending add: %v, %q", got, tt.Texts())
	}
	note := map[string]any{"id": "c1", "quote": quote, "at": float64(15), "note": "check\nthis"}
	n.Props["comments"] = []any{note}
	n.Rev++
	tt.Frame()
	if d.notesPending() {
		t.Fatal("comment echo didn't release review")
	}
	click("Edit")
	tt.Type(" discarded")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if escaped || !tt.Focused("Review") || d.notesPending() || !tt.HasText("check\nthis") || len(events()) != 1 {
		t.Fatalf("Escape reached sheet or changed note: %q", tt.Texts())
	}
	narrow = true
	tt.Frame()
	text, ok := tt.Find(d.source)
	edit, found := tt.Find("Edit")
	if !ok || !found || edit.Y < text.Y+text.H || edit.X+edit.W > 420 {
		t.Fatalf("narrow card overlaps reader: text %+v, edit %+v", text, edit)
	}
	click("Edit")
	tt.Type("!")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	want = append(want, map[string]any{"ev": "comment", "sf": "review", "id": "body", "comment": "c1", "note": "check\nthis!"})
	n.Rev++
	tt.Frame()
	if got := events(); !reflect.DeepEqual(got, want) || !d.notesPending() || !tt.HasText("check\nthis!") || note["note"] != "check\nthis" {
		t.Fatalf("stale echo lost pending edit: %v, %q", got, tt.Texts())
	}
	note["note"] = "check\nthis!"
	n.Rev++
	for _, off := range []string{"off", "closed", "quiet"} {
		n.Props["comment"], sf.Closed, sf.NoListen = off != "off", off == "closed", off == "quiet"
		n.Rev++
		tt.Frame()
		if tt.HasText("Remove") || tt.HasText("Edit") || !tt.HasText("check\nthis!") {
			t.Errorf("%s document should show only the note: %q", off, tt.Texts())
		}
	}
	sf.NoListen = false
	tt.Frame()
	click("Remove")
	want = append(want, map[string]any{"ev": "uncomment", "sf": "review", "id": "body", "comment": "c1"})
	if got := events(); !reflect.DeepEqual(got, want) || !d.notesPending() || !tt.HasText("check\nthis!") {
		t.Fatalf("pending removal: %v, %q", got, tt.Texts())
	}
	delete(n.Props, "comments")
	n.Rev++
	tt.Frame()
	if d.notesPending() || tt.HasText("check\nthis!") {
		t.Fatal("removed comment still visible or blocking review")
	}
}
