package main

import (
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Enter presses the composer's send button where omp shows one that takes
// a click; while a turn runs, when the button is Stop, it submits to the
// field itself; while dictation holds the draft the button has no action,
// and Enter sends the text as before, as it does without omp's composer.
func TestTSPEnterPress(t *testing.T) {
	tree := func(b *rex.TSPNode) *rex.TSPNode {
		return &rex.TSPNode{ID: "root", Kind: "col", Children: []*rex.TSPNode{
			{ID: "composer", Kind: "row", Children: []*rex.TSPNode{{ID: "composer.field", Kind: "editor"}, b}},
		}}
	}
	node := func(id, kind, role string, actions map[string]any) *rex.TSPNode {
		p := map[string]any{"role": role}
		if actions != nil {
			p["actions"] = actions
		}
		return &rex.TSPNode{ID: id, Kind: kind, Props: p}
	}
	for _, c := range []struct {
		situation string
		button    *rex.TSPNode
		want      *tspPress
	}{
		{"idle", node("composer.send", "kbd", "omp.composer.send", map[string]any{"click": "submit"}), &tspPress{id: "composer.send", act: "submit"}},
		{"running", node("composer.stop", "text", "omp.composer.stop", map[string]any{"click": "interrupt"}), &tspPress{id: "composer.field", act: "submit"}},
		{"dictating", node("composer.send", "kbd", "omp.composer.send", nil), nil},
		{"another program's button", node("x", "kbd", "", map[string]any{"click": "submit"}), nil},
	} {
		got := tspEnterPress(tree(c.button), "composer.field")
		if (got == nil) != (c.want == nil) || got != nil && (got.id != c.want.id || got.act != c.want.act) {
			t.Errorf("%s: %+v, want %+v", c.situation, got, c.want)
		}
	}
}

// A one-line field's change goes to its program as the keys that make
// it: the caret moves to the end of the part that differs, Backspace
// takes it out, the replacement is typed, and the caret moves to where
// the field has it.
func TestTSPEditKeys(t *testing.T) {
	show := func(keys []tspKey) string {
		var s strings.Builder
		for _, k := range keys {
			switch k.key {
			case ui.KeyLeft:
				s.WriteString("←")
			case ui.KeyRight:
				s.WriteString("→")
			case ui.KeyBackspace:
				s.WriteString("⌫")
			default:
				s.WriteString(k.text)
			}
		}
		return s.String()
	}
	for _, c := range []struct {
		old       string
		oldAt     int
		new       string
		newAt     int
		want      string
		situation string
	}{
		{"hai", 3, "haik", 4, "k", "typed at the end"},
		{"haiku", 5, "hai", 3, "⌫⌫", "erased at the end"},
		{"hiku", 1, "haiku", 2, "a", "typed in the middle"},
		{"haiku", 5, "hiku", 1, "←←←⌫", "erased in the middle, caret at the end"},
		{"opus", 4, "haiku", 5, "⌫⌫⌫⌫haiku", "replaced, as a selection typed over"},
		{"a😀b", 4, "a😀xb", 4, "←x", "UTF-16 offsets around a character outside the BMP"},
		{"abc", 3, "abc", 0, "←←←", "the caret moved alone"},
	} {
		if got := show(tspEditKeys(c.old, c.oldAt, c.new, c.newAt)); got != c.want {
			t.Errorf("%s: %q, want %q", c.situation, got, c.want)
		}
	}
}

// A field takes what its program says unless it is an echo of what the
// field sent: typed ahead of the echoes, the field keeps its text; a
// text the program has of its own (a send, another window's typing)
// replaces it, even while echoes were awaited that will not come.
func TestTSPFieldHear(t *testing.T) {
	f := &tspField{anchor: -1}
	f.text = "ab"
	f.send("a", 1)
	f.send("ab", 2)
	if base, at := f.base(); base != "ab" || at != 2 {
		t.Errorf("base while typing: %q at %d", base, at)
	}
	// The echo of "a" comes after "ab" was typed: stale, kept.
	if f.hear("a", 1, -1, "") || f.text != "ab" || len(f.sent) != 1 {
		t.Errorf("a stale echo: text %q, waiting %v", f.text, f.sent)
	}
	if f.hear("ab", 2, -1, "") || f.text != "ab" || len(f.sent) != 0 {
		t.Errorf("the last echo: text %q, waiting %v", f.text, f.sent)
	}
	// An edit the program dropped is never echoed; another window's text
	// comes instead, and is taken.
	f.text = "abc"
	f.send("abc", 3)
	if !f.hear("from window two", 15, -1, "") || f.text != "from window two" || len(f.sent) != 0 {
		t.Errorf("the program's own text: text %q, waiting %v", f.text, f.sent)
	}
	if base, at := f.base(); base != "from window two" || at != 15 {
		t.Errorf("base after the program's text: %q at %d", base, at)
	}
	// Said again unchanged: nothing.
	if f.hear("from window two", 15, -1, "") {
		t.Error("the same word heard twice moved the caret")
	}
	// The program clears it after a send: taken.
	if !f.hear("", 0, -1, "") || f.text != "" {
		t.Errorf("after a send: %q", f.text)
	}
	// The waiting texts are capped.
	for i := range tspMaxSent + 5 {
		f.send(string(rune('a'+i%26)), 1)
	}
	if len(f.sent) != tspMaxSent {
		t.Errorf("waiting %d texts", len(f.sent))
	}
}

func TestTSPFieldNativePaste(t *testing.T) {
	for _, kind := range []string{"input", "editor", "picker"} {
		t.Run(kind, func(t *testing.T) {
			v := tspTestField(t, kind, map[string]any{"text": "q", "query": "q"}, false)
			clip := strings.Repeat("\U00010437", 501)
			v.tt.SetClipboard(clip)
			v.tt.Key(ui.Cmd, ui.KeyV)
			f := v.p.fields[v.key]
			if f == nil || f.node != v.sf.Root || f.text != "q"+clip {
				t.Fatal("native paste missed the field or used the wrong owner")
			}
			got := v.events()
			if kind == "editor" {
				if len(got) != 1 || got[0]["ev"] != "edit" || got[0]["from"] != 1 || got[0]["to"] != 1 ||
					got[0]["text"] != clip || got[0]["cursor"] != 1003 || got[0]["len"] != 1 {
					t.Fatal("ordinary editor did not receive a single native edit")
				}
				v.expect(t, "")
			} else {
				if len(got) != 0 {
					t.Fatal("one-line search sent a field edit instead of keys")
				}
				v.expect(t, clip)
			}
			v.p.sweepTSPViews()
			v.tt.Frame()
			if v.p.fields[v.key] != f || f.text != "q"+clip {
				t.Fatal("unrelated frame dropped the field's pending typing")
			}
			if kind == "picker" {
				v.sf.Root.Props["query"] = "q" + clip
			}
			v.echo("q"+clip, 1003)
			if len(f.sent) != 0 || f.text != "q"+clip {
				t.Fatal("program echo replaced a query or did not settle it")
			}
			v.expect(t, "")
		})
	}
}

func TestTSPFieldGeneration(t *testing.T) {
	v := tspTestField(t, "picker", map[string]any{"query": "one"}, false)
	v.tt.Type("x")
	v.expect(t, "x")
	v.sf.Root = &rex.TSPNode{ID: v.sf.Root.ID, Kind: "picker", Props: map[string]any{"query": "two"}}
	v.p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{v.sf}})
	v.p.surfaces = v.p.mirror.List()
	v.p.sweepTSPViews()
	v.tt.Frame()
	if f := v.p.fields[v.key]; f.node != v.sf.Root || f.text != "two" || len(f.sent) != 0 {
		t.Fatal("a new picker inherited the previous query")
	}
	v.p.surfaces[0].NoListen = true
	v.tt.SetClipboard(strings.Repeat("q", 4))
	v.tt.Command("paste")
	v.expect(t, "")
	if len(v.events()) != 0 || v.p.fields[v.key].text != "two" {
		t.Fatal("a non-listening query accepted input")
	}
}

// A chord typed in a program's field goes to the program but for the
// field's own: Ctrl+C is the program's interrupt but for a selection
// where Ctrl+C copies; Alt with a letter or digit is Meta with the key's
// character (on macOS only with Option as Alt), with an arrow the
// field's; the other Ctrl chords are the program's but the editing ones.
func TestTSPChord(t *testing.T) {
	for _, c := range []struct {
		key                              ui.Key
		mods                             ui.Modifiers
		selected, ctrlCCopies, optionAlt bool
		sent                             bool
		text                             string
		situation                        string
	}{
		{ui.KeyC, ui.Ctrl, false, true, false, true, "", "Ctrl+C with nothing selected"},
		{ui.KeyC, ui.Ctrl, true, true, false, false, "", "Ctrl+C copying a selection"},
		{ui.KeyC, ui.Ctrl, true, false, false, true, "", "Ctrl+C with a selection, the setting off"},
		{ui.KeyC, ui.Ctrl | ui.Shift, true, true, false, false, "", "Ctrl+Shift+C"},
		{ui.KeyP, ui.Alt, false, false, true, true, "p", "Alt+P"},
		{ui.KeyP, ui.Alt | ui.Shift, false, false, true, true, "P", "Alt+Shift+P"},
		{ui.Key3, ui.Alt, false, false, true, true, "3", "Alt+3"},
		{ui.KeyLeft, ui.Alt, false, false, true, false, "", "Alt+Left, a word move"},
		{ui.KeyR, ui.Ctrl, false, false, false, true, "", "Ctrl+R"},
		{ui.KeyV, ui.Ctrl, false, false, false, false, "", "Ctrl+V, the field's paste"},
	} {
		if text, sent := tspChord(c.key, c.mods, c.selected, c.ctrlCCopies, c.optionAlt); sent != c.sent || text != c.text {
			t.Errorf("%s: sent %v %q, want %v %q", c.situation, sent, text, c.sent, c.text)
		}
	}
	if runtime.GOOS == "darwin" {
		if _, sent := tspChord(ui.KeyP, ui.Alt, false, false, false); sent {
			t.Error("Option+P without Option as Alt went to the program")
		}
	}
}
