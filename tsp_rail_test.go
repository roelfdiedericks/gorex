package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// railGrouped is the steps of finished paragraphs, then a stream's
// unfinished tail when there is one (Tern's rail.rs tests, ported).
func railGrouped(paragraphs []string, tail ...string) []railStep {
	var chunks []railChunk
	for _, p := range append(paragraphs, tail...) {
		chunks = append(chunks, railChunk{src: p, line: railLineOf(p)})
	}
	return railSteps(chunks, len(tail) > 0)
}

func railStepOf(head int, title bool, n int, rest ...railRest) railStep {
	return railStep{head: head, title: title, rest: rest, n: n}
}

func TestRailGroupsAThoughtIntoSteps(t *testing.T) {
	still := "Still writing axis module..."
	for _, c := range []struct {
		name string
		got  []railStep
		want []railStep
	}{
		{"a line said again is one step, counted",
			railGrouped([]string{still, still, "Still writing axis module.", "Still writing the view logic..."}),
			[]railStep{railStepOf(0, false, 3, railRest{1, true}, railRest{2, true}), railStepOf(3, false, 1)}},
		{"a line with Still says the line before it again",
			railGrouped([]string{"Writing the axis.", "Still writing the axis..."}),
			[]railStep{railStepOf(0, false, 2, railRest{1, true})}},
		{"a stream typing Still hides",
			railGrouped([]string{"Still writing the axis..."}, "Stil"),
			[]railStep{railStepOf(0, false, 1, railRest{1, true})}},
		{"a stream typing the line before it again hides",
			railGrouped([]string{"Writing the axis."}, "Still writing the"),
			[]railStep{railStepOf(0, false, 1, railRest{1, true})}},
		{"a stream saying something else is a step",
			railGrouped([]string{"Writing the axis."}, "Still writing a"),
			[]railStep{railStepOf(0, false, 1), railStepOf(1, false, 1)}},
		{"a title holds the paragraphs after it and counts its repeats",
			railGrouped([]string{"**Refining the lease**", "I'm tracking pins.", "**Refining the lease**", "I'm checking release order.", "**Checking cleanup**", "**Checking cleanup**"}),
			[]railStep{
				railStepOf(0, true, 2, railRest{1, false}, railRest{2, true}, railRest{3, false}),
				railStepOf(4, true, 2, railRest{5, true}),
			}},
		{"code belongs to the step before it and never repeats",
			railGrouped([]string{"```rust\nfn a() {}\n```", "I'm writing the axis.", "```rust\nfn a() {}\n```", "```rust\nfn a() {}\n```"}),
			[]railStep{railStepOf(0, false, 1), railStepOf(1, false, 1, railRest{2, false}, railRest{3, false})}},
		{"the same words finished repeat only whole",
			railGrouped([]string{still, "Still writing ax"}),
			[]railStep{railStepOf(0, false, 1), railStepOf(1, false, 1)}},
		{"a title being written opens its step at once",
			railGrouped([]string{"**Checking the cache**", "Body."}, "**Inspecting th"),
			[]railStep{railStepOf(0, true, 1, railRest{1, false}), railStepOf(2, true, 1)}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, c.got, c.want)
		}
	}
	if railLineOf("**Note:** the cache is cold.") != railProse || railLineOf("**a** and **b**") != railProse {
		t.Error("bold opening a paragraph is read as a title")
	}
	if got := railShown("Still writing axis.", railCut("Still writing axis.", railProse)); got != "Writing axis." {
		t.Errorf("Still left out: %q", got)
	}
	if railCut("Still, the axis.", railProse) != 0 || railCut("Still ", railProse) != 0 || railCut("**Still checking**", railTitle) != 0 {
		t.Error("Still cut where it says something")
	}
	if got := railChunks("One.\n\n```go\na\n\nb\n```\nTwo\nlines.\n\n\n- x\n- y"); len(got) != 4 || got[1] != "```go\na\n\nb\n```" {
		t.Errorf("chunks %q", got)
	}
}

// A run reads a thought inline, a step for each step of its text, its
// head holding the first ones of a long one.
func TestWorkRunReadsThoughtsInline(t *testing.T) {
	main := wkMain(wkPrompt("u"), wkReply("t", 1000, wkThought("th", 2000, false)), wkTool("a", "read", "read it", 4000, 100), wkTool("b", "read", "read more", 5000, 100), wkReply("r", 9000, wkWords("w", "Done.", false)))
	r := wkRuns(workScanOf(main, false))[0]
	none := func(*workStep) bool { return false }
	units := func(s *workStep) int {
		if s.act == workThoughts {
			return 6
		}
		return 1
	}
	show, skip, held := workProject(r, false, none, true, units)
	if show[0] != workInline || skip[0] != 3 || held != 3 || show[1] != workLine || show[2] != workLine {
		t.Errorf("a long thought inline: %v, skip %v, %d held; want its last 3 steps under the head", show, skip, held)
	}
	if show, _, _ := workProject(r, false, none, false, units); show[0] != workLine {
		t.Errorf("Fold thinking on: the thought shows %v, want its line", show[0])
	}
}

// Thoughts read as their steps: a heading-less thought whole under Fold
// thinking off, inline in a run; under Fold thinking on, once a call
// follows, a step folds to its title.
func TestRailDraws(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	sf := &rex.Surface{ID: "s", Image: 1}
	text := "**Checking the socket**\n\nThe pipe has no access list.\n\n**Checking the hub**\n\nIt times out after two minutes."
	thought := wkThought("th", 2000, false)
	thought.Props["collapsed"] = false
	thought.Children[0].Props["text"] = text
	main := wkMain(wkPrompt("u"), wkReply("t", 1000, thought), wkTool("a", "read", "read the hub", 4000, 100), wkReply("r", 9000, wkWords("w", "Done.", false)))
	draw := func() *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) { a.tspNode(c, a.k, a.tab(), p, sf, main) }, 900, 700)
		tt.Frame()
		return tt
	}
	tt := draw()
	for _, want := range []string{"Checking the socket", "The pipe has no access list.", "Checking the hub", "It times out after two minutes.", "Read the hub"} {
		if !tt.HasText(want) {
			t.Errorf("inline: no %q in %q", want, tt.Texts())
		}
	}
	if strings.Contains(strings.Join(tt.Texts(), "|"), "Thought for") {
		t.Errorf("an inline thought has a line: %q", tt.Texts())
	}
	on := builtin
	on.OMP.FoldThinking = new(true)
	on.OMP.FoldWork = new(false)
	a.tsp = tspStyleOf(&on)
	tt = draw()
	if !tt.HasText("Checking the socket") || !tt.HasText("Checking the hub") || tt.HasText("The pipe has no access list.") {
		t.Errorf("Fold thinking on, a call after: %q", tt.Texts())
	}
	if err := tt.Click("Checking the hub"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("It times out after two minutes.") {
		t.Errorf("an opened step hides its body: %q", tt.Texts())
	}
}
