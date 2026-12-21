package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The blocks of a transcript as omp sends them, for the work fold's tests
// (Tern's tests/view.rs builds the same).

func wkTool(id, name, intent string, at, took float64, meta ...string) *rex.TSPNode {
	props := map[string]any{"name": name, "title": workCapitalized(name), "role": "omp.tool." + name, "status": "done", "intent": intent, "at": at}
	if took > 0 {
		props["took"] = took
	}
	if len(meta) > 0 {
		var m []any
		for _, s := range meta {
			m = append(m, s)
		}
		props["meta"] = m
	}
	return &rex.TSPNode{ID: id, Kind: "tool", Props: props}
}

func wkReply(id string, at float64, kids ...*rex.TSPNode) *rex.TSPNode {
	return &rex.TSPNode{ID: id, Kind: "col", Props: map[string]any{"role": "omp.assistant", "at": at}, Children: kids}
}

func wkThought(id string, took float64, live bool) *rex.TSPNode {
	role := "omp.thinking"
	if live {
		role = "omp.thinking.live"
	}
	props := map[string]any{"role": role, "collapsible": true, "collapsed": true}
	if took > 0 {
		props["took"] = took
	}
	return &rex.TSPNode{ID: id, Kind: "section", Props: props, Children: []*rex.TSPNode{{ID: id + "-md", Kind: "md", Props: map[string]any{"text": "thinking " + id}}}}
}

func wkWords(id, text string, stream bool) *rex.TSPNode {
	return &rex.TSPNode{ID: id, Kind: "md", Props: map[string]any{"text": text, "stream": stream}}
}

func wkFooter(id string) *rex.TSPNode {
	return &rex.TSPNode{ID: id, Kind: "row", Props: map[string]any{"role": "omp.turn.usage"}}
}

func wkPrompt(id string) *rex.TSPNode {
	return &rex.TSPNode{ID: id, Kind: "col", Props: map[string]any{"role": "omp.user"}, Children: []*rex.TSPNode{wkWords(id+"-md", "do it", false)}}
}

func wkMain(kids ...*rex.TSPNode) *rex.TSPNode {
	return &rex.TSPNode{ID: "main", Kind: "col", Children: kids}
}

// wkRuns are the runs of main's items, and wkShape its items: a node's id,
// or "run:" and the ids of its steps' first blocks.
func wkRuns(s *workScan) []*workRun {
	var runs []*workRun
	for _, it := range s.items {
		if it.run != nil {
			runs = append(runs, it.run)
		}
	}
	return runs
}

func wkShape(s *workScan) []string {
	var out []string
	for _, it := range s.items {
		if it.run == nil {
			out = append(out, it.node.ID)
			continue
		}
		id := "run:"
		for i, st := range it.run.steps {
			if i > 0 {
				id += ","
			}
			id += st.nodes[0].ID
		}
		out = append(out, id)
	}
	return out
}

// A run's head reads the time from its first step's stamp to the end of
// its last, or to its answer's, and the lines its tools changed.
func TestWorkRunTimesItAndSumsItsChanges(t *testing.T) {
	main := wkMain(
		wkPrompt("u"),
		wkTool("a", "bash", "list the files", 1000, 500),
		wkTool("b", "edit", "fix the loop", 2000, 1000, "+8 −1"),
		wkTool("c", "edit", "fix the test", 4000, 500, "+5 -2"),
		wkReply("r", 9500, wkWords("w", "Done.", false), wkFooter("f")),
	)
	s := workScanOf(main, false)
	if got, want := wkShape(s), []string{"u", "run:a,b,c", "r"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	r := wkRuns(s)[0]
	if r.label() != "Worked for 8.5s" || r.stat != (workStat{13, 3}) {
		t.Fatalf("head %q %+v, want Worked for 8.5s +13 -3", r.label(), r.stat)
	}
	if text, bare := r.steps[0].text(); text != "List the files" || bare {
		t.Errorf("line %q bare %v, want the intent as a sentence", text, bare)
	}
	// Without stamps, the steps' times.
	for _, n := range main.Children {
		delete(n.Props, "at")
	}
	if r := wkRuns(workScanOf(main, false))[0]; r.label() != "Worked for 2.0s" {
		t.Errorf("unstamped head %q, want Worked for 2.0s", r.label())
	}
}

// A run reads Working while the agent works on it: until its answer is
// written, its turn ends or the turn cuts its last call.
func TestWorkRunWorksUntilItsAnswerOrTurnEnds(t *testing.T) {
	label := func(kids ...*rex.TSPNode) string {
		return wkRuns(workScanOf(wkMain(kids...), false))[0].label()
	}
	tool := wkTool("a", "bash", "build it", 1000, 500)
	if got := label(wkPrompt("u"), tool); got != "Working" {
		t.Errorf("a run at the end reads %q", got)
	}
	if got := label(wkPrompt("u"), tool, wkReply("r", 3000, wkWords("w", "Buil", true))); got != "Working" {
		t.Errorf("a run before an answer being written reads %q", got)
	}
	if got := label(wkPrompt("u"), tool, wkReply("r", 3000, wkWords("w", "Built.", false))); got != "Worked for 2.0s" {
		t.Errorf("a run before its answer reads %q", got)
	}
	if got := label(wkPrompt("u"), tool, wkReply("t", 0, wkThought("th", 400, false), wkFooter("f"))); got == "Working" {
		t.Errorf("a run holding its turn's footer reads %q", got)
	}
	cut := wkTool("b", "bash", "test it", 2000, 0)
	cut.Props["status"] = "cancelled"
	if got := label(wkPrompt("u"), tool, cut); got == "Working" {
		t.Errorf("a run whose last call was cut reads %q", got)
	}
	if r := wkRuns(workScanOf(wkMain(wkPrompt("u"), tool), true))[0]; r.working() {
		t.Error("the work of a closed transcript reads as working")
	}
}

// A run shows its last five steps, holding those before them only when
// that holds two or more; while the agent works, its last step whole.
func TestWorkRunHoldsNoLoneStep(t *testing.T) {
	steps := func(n int, answered bool) *workRun {
		kids := []*rex.TSPNode{wkPrompt("u")}
		for i := range n {
			kids = append(kids, wkTool(string(rune('a'+i)), "read", "read it", float64(1000*(i+1)), 100))
		}
		if answered {
			kids = append(kids, wkReply("r", 99000, wkWords("w", "Read.", false)))
		}
		return wkRuns(workScanOf(wkMain(kids...), false))[0]
	}
	none := func(*workStep) bool { return false }
	count := func(show []workShow, want workShow) int {
		n := 0
		for _, s := range show {
			if s == want {
				n++
			}
		}
		return n
	}
	project := func(r *workRun, all bool, opened func(*workStep) bool) ([]workShow, int) {
		show, _, held := workProject(r, all, opened, false, nil)
		return show, held
	}
	if show, held := project(steps(6, true), false, none); held != 0 || count(show, workLine) != 6 {
		t.Errorf("6 steps: %d held, %d lines; want 0 and 6", held, count(show, workLine))
	}
	if show, held := project(steps(7, true), false, none); held != 2 || count(show, workLine) != 5 {
		t.Errorf("7 steps: %d held, %d lines; want 2 and 5", held, count(show, workLine))
	}
	show, held := project(steps(7, false), false, none)
	if held != 2 || count(show, workLine) != 4 || show[6] != workNow {
		t.Errorf("7 steps working: %d held, %d lines, last %v; want 2, 4 and whole", held, count(show, workLine), show[6])
	}
	if show, held := project(steps(7, true), true, none); held != 0 || count(show, workLine) != 7 {
		t.Errorf("7 steps shown all: %d held, %d lines", held, count(show, workLine))
	}
	opened := func(s *workStep) bool { return s.nodes[0].ID == "g" }
	if show, _ := project(steps(7, true), false, opened); show[6] != workOpened {
		t.Errorf("an opened step shows %v", show[6])
	}
}

// The thoughts opening the answer that ends a run are its last step,
// drawn in the run; those closing an answer after its words open the
// next run; those opening an answer no work came before are a run.
func TestWorkThoughtsAroundAnAnswer(t *testing.T) {
	s := workScanOf(wkMain(
		wkPrompt("u"),
		wkTool("a", "bash", "build it", 1000, 500),
		wkReply("r", 5000, wkThought("t1", 3000, false), wkWords("w", "Built. Now the tests.", false), wkThought("t2", 1000, false)),
		wkTool("b", "bash", "test it", 9000, 500),
	), false)
	if got, want := wkShape(s), []string{"u", "run:a,t1", "r", "run:t2,b"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if !s.taken["t1"] || !s.taken["t2"] {
		t.Errorf("the runs do not draw the reply's thoughts: %v", s.taken)
	}
	runs := wkRuns(s)
	if text, _ := runs[0].steps[1].text(); text != "Thought for 3s" {
		t.Errorf("thought line %q", text)
	}
	// The thoughts opening the answer end past the answer's stamp.
	if runs[0].label() != "Worked for 7.0s" {
		t.Errorf("head %q, want Worked for 7.0s", runs[0].label())
	}
	lone := workScanOf(wkMain(wkPrompt("u"), wkReply("r", 1000, wkThought("t", 3000, false), wkWords("w", "Hi.", false))), false)
	if got, want := wkShape(lone), []string{"u", "run:t", "r"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if got := wkRuns(lone)[0].label(); got != "Worked for 3.0s" {
		t.Errorf("thoughts alone read %q", got)
	}
}

// What adds nothing rides with the step before it; a toast neither
// splits a run nor shows in it; events alone make no run; a wait on the
// job its call just started shows under that call.
func TestWorkRidersEventsAndWaits(t *testing.T) {
	notice := &rex.TSPNode{ID: "n", Kind: "col", Children: []*rex.TSPNode{{ID: "n1", Kind: "text", Props: map[string]any{"role": "omp.notice.rule"}}}}
	empty := wkReply("e", 0, wkFooter("ef"))
	toast := &rex.TSPNode{ID: "toast", Kind: "toast"}
	s := workScanOf(wkMain(
		wkPrompt("u"),
		wkTool("a", "bash", "build it", 1000, 500),
		notice, empty, toast,
		wkTool("b", "bash", "test it", 2000, 500),
		wkReply("r", 3000, wkWords("w", "Done.", false)),
	), false)
	if got, want := wkShape(s), []string{"u", "run:a,b", "r"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if got := len(wkRuns(s)[0].steps[0].nodes); got != 3 {
		t.Errorf("the first step has %d blocks, want the call, the notice and the empty reply", got)
	}
	receipt := &rex.TSPNode{ID: "rc", Kind: "col", Props: map[string]any{"role": "omp.fleet.receipt", "status": "done", "ref": "bg_9"}}
	if got, want := wkShape(workScanOf(wkMain(wkPrompt("u"), receipt, wkReply("r", 0, wkWords("w", "Ok.", false))), false)), []string{"u", "rc", "r"}; !slices.Equal(got, want) {
		t.Errorf("a receipt alone: %v, want %v", got, want)
	}
	task := wkTool("a", "task", "start the build", 1000, 200)
	wait := wkTool("w", "wait", "", 1200, 3000)
	wait.Props["preview"], wait.Props["collapsible"], wait.Props["title"] = "none", true, []any{map[string]any{"t": "start the build"}, map[string]any{"t": " · 1 job", "s": "muted"}}
	ws := workScanOf(wkMain(wkPrompt("u"), task, wait), false)
	if got, want := wkShape(ws), []string{"u", "run:a"}; !slices.Equal(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if st := wkRuns(ws)[0].steps[0]; !slices.Equal(st.waits, []int{1}) || st.took != 3200 {
		t.Errorf("the call took in its wait as %v, %v ms", st.waits, st.took)
	}
}

// A transcript draws its work under its head, a line each, a call's
// output out of sight until its line opens it; with Fold work off, as
// the program sent it.
func TestWorkFoldDraws(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	sf := &rex.Surface{ID: "s", Image: 1}
	out := &rex.TSPNode{ID: "out", Kind: "text", Props: map[string]any{"text": "SECRET OUTPUT"}}
	list := wkTool("a", "bash", "list the files", 1000, 500)
	list.Children = []*rex.TSPNode{out}
	main := wkMain(
		wkPrompt("u"),
		list,
		wkTool("b", "edit", "fix the loop", 2000, 1000, "+8 −1"),
		wkReply("r", 9500, wkWords("w", "All done.", false)),
	)
	tt := ui.NewTester(func(c *ui.Context) { a.tspNode(c, a.k, a.tab(), p, sf, main) }, 900, 600)
	tt.Frame()
	for _, want := range []string{"Worked for 8.5s", "List the files", "Fix the loop", "All done."} {
		if !tt.HasText(want) {
			t.Errorf("the transcript lacks %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("SECRET OUTPUT") {
		t.Error("a folded call's output shows")
	}
	if err := tt.Click("List the files"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("SECRET OUTPUT") {
		t.Errorf("an opened step hides its output: %q", tt.Texts())
	}
	off := builtin
	off.OMP.FoldWork = new(false)
	a.tsp = tspStyleOf(&off)
	tt.Frame()
	if tt.HasText("Worked for 8.5s") || !tt.HasText("SECRET OUTPUT") {
		t.Errorf("Fold work off still folds: %q", tt.Texts())
	}
}
