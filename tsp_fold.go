package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// The work fold, as Tern 1.0 shows omp's transcript (WORKFOLD.md, stage
// 1; Tern's app/tern-surface/src/fold.rs, whose rules these are). The
// agent's work in a transcript's main region, its tool calls and the
// replies holding only thoughts, reads as the steps of a run under one
// head: "Working" while the agent works on it, "Worked for 8.8s" once it
// went on. The last few steps read a line each, an icon and what the
// step was for; those before them are held under the head, behind their
// icons and "+N"; the step the agent works on shows whole. A click on
// the head shows every step, a click on a line opens its step. omp sends
// its blocks as they are, and GoRex groups them as Tern does; what the
// user opens stays in the window.
//
// A step is a tool call, with what rides along with it: notes and
// notices, usage lines, hidden blocks, empty replies, replies holding
// only what the turn's reads showed, and a wait on the job the call
// just launched. Thought-only replies are steps of their own, those
// following one chaining to it. A receipt of a background job or a
// message of another agent is an event: a step of the run it comes in,
// though a run of events alone is no run. Any other block ends the run:
// the thoughts opening a reply that ends it are the run's last step,
// those closing an answer after its words open the next run.

// workRecent is how many steps a run shows above its last before its
// head holds the rest, and workIcons how many icons of those it holds
// show beside their count.
const (
	workRecent = 4
	workIcons  = 4
)

// workAct is what a step is.
type workAct int

const (
	workCall workAct = iota
	workThoughts
	workEvent
)

// workStep is a step of a run: its blocks (nodes), the first the step
// itself, the rest those riding along; a step of thoughts opening or
// closing an answer has the answer's thought sections, which the run
// draws in their reply's place (sections), and at, the reply whose
// stamp it starts at, or the first section.
type workStep struct {
	act      workAct
	nodes    []*rex.TSPNode
	sections bool
	at       *rex.TSPNode
	// took is how long it took, by the program (timed tells it said).
	took  float64
	timed bool
	// live tells that a thought of it still streams.
	live bool
	// waits are the indexes in nodes of the waits on the job the call
	// launched, shown only once the step is opened.
	waits []int
	// A call's tool, title, intent, command and state; an event's icon
	// and words in name and title, its lines in cmd. job is a wait's
	// job, as its title names it.
	name, title, intent, cmd, status, access, job string
	expired, body                                 bool
	stat                                          workStat
}

// workStat is the lines a step's tools added and removed, as their meta
// says them (+8 −1).
type workStat struct{ added, removed int }

func (s workStat) add(o workStat) workStat {
	return workStat{s.added + o.added, s.removed + o.removed}
}

// workRun is a run of steps: how long it took (timed tells it is
// known), whether the agent may still work on it (live) and whether it
// went on after it (done), the lines its tools changed, and base, the
// revision of its blocks and of what its head reads.
type workRun struct {
	steps      []*workStep
	took       float64
	timed      bool
	live, done bool
	stat       workStat
	base       uint64
}

// key is the run's first block's id, by which it is kept.
func (r *workRun) key() string { return r.steps[0].nodes[0].ID }

// working tells that the agent still works on the run.
func (r *workRun) working() bool { return r.live && !r.done }

// label is what the run's head reads: "Working", "Worked for 12.3s", or
// "Worked" when nothing says how long. Stamps a few ms apart read 0.1s.
func (r *workRun) label() string {
	switch {
	case r.working():
		return "Working"
	case r.timed:
		return "Worked for " + workDuration(max(r.took, 100))
	}
	return "Worked"
}

// workDuration writes ms as the fold does: 12.3s under a minute (tenths,
// cut), 4m 05s under an hour, then 1h 02m.
func workDuration(ms float64) string {
	s := ms / 1000
	if s < 60 {
		return fmt.Sprintf("%.1fs", math.Floor(s*10)/10)
	}
	n := int(s)
	if n < 3600 {
		return fmt.Sprintf("%dm %02ds", n/60, n%60)
	}
	return fmt.Sprintf("%dh %02dm", n/3600, n%3600/60)
}

// addTook adds took to the step's time when the program said one.
func (s *workStep) addTook(took float64, timed bool) {
	if timed {
		s.took += took
		s.timed = true
	}
}

// text is what the step's line reads: a call's intent, else its title
// (bare: its command beside it); thoughts how long they took; an event
// its words.
func (s *workStep) text() (text string, bare bool) {
	switch s.act {
	case workThoughts:
		switch {
		case !s.timed:
			return "Thought", false
		case s.took < 60000:
			return fmt.Sprintf("Thought for %ds", max(1, int(math.Round(s.took/1000)))), false
		}
		return "Thought for " + workDuration(s.took), false
	case workEvent:
		return s.title, false
	}
	if s.intent != "" {
		return s.intent, false
	}
	return s.title, true
}

// icon is the name of the step's icon: the tool's, a brain for
// thoughts, an event's own.
func (s *workStep) icon() string {
	switch s.act {
	case workThoughts:
		return "brain"
	case workEvent:
		return s.name
	}
	return tspToolIcon(s.name)
}

// launched tells that wait is a wait on the job the step's call
// launched: the call's line already reads the job's name.
func (s *workStep) launched(wait *workStep) bool {
	return s.act == workCall && wait.job != "" && s.intent == wait.job
}

// takeWait takes in the wait n on the job the step's call launched: the
// step's time runs on through it, and it shows once the step is opened.
func (s *workStep) takeWait(n *rex.TSPNode, wait *workStep) {
	s.waits = append(s.waits, len(s.nodes))
	s.nodes = append(s.nodes, n)
	s.addTook(wait.took, wait.timed)
}

// opens tells that opening the step shows more than its line: a call
// with a body, or with blocks riding along with it, does.
func (s *workStep) opens() bool {
	if s.act != workCall {
		return true
	}
	if s.body {
		return true
	}
	for _, n := range s.nodes[1:] {
		if workStr(n, "role") != "omp.tool.spotlight" {
			return true
		}
	}
	return false
}

// workScan is how a surface's main region reads at a revision: its
// items, blocks and runs in its order; taken, the thought sections of
// replies their runs draw in their place; and owner, the run each block
// of a run is in, by its key.
type workScan struct {
	main   *rex.TSPNode
	rev    uint64
	closed bool
	items  []tspItem
	taken  map[string]bool
	owner  map[string]string
}

// workScanner reads a main region into a workScan.
type workScanner struct {
	s        *workScan
	archived bool
	runs     []*workRun
	// cur are the steps of the run being read, which items holds a place
	// for at at.
	cur []*workStep
	at  int
	// waiting is the first run the agent may still go on after.
	waiting int
	// unfinished tells that the last reply since the prompt was
	// interrupted, failed or is still being written: a call after it is
	// not the agent going on.
	unfinished bool
}

// workScanOf reads main, a transcript's main region, into its items;
// archived tells that the transcript is closed, its work done.
func workScanOf(main *rex.TSPNode, archived bool) *workScan {
	sc := &workScanner{s: &workScan{main: main, rev: main.Rev, closed: archived, taken: map[string]bool{}, owner: map[string]string{}}, archived: archived}
	thinking := false
	for _, n := range main.Children {
		if n.Kind == "toast" {
			// Shown over the transcript, not in it: neither part of a
			// run nor an end of one.
			continue
		}
		w := workOf(n)
		finished := workAnswer(n) && !workStreams(n)
		// Thoughts and events are not the agent going on: a turn cut
		// while thinking leaves the run before it open.
		if finished || w != nil && w.act == workCall && !sc.unfinished {
			for _, r := range sc.runs[sc.waiting:] {
				r.done = true
			}
			sc.waiting = len(sc.runs)
		}
		switch {
		case workPart(n) == "prompt":
			sc.unfinished = false
		case w == nil && workReplyShaped(n) && !workCarried(n):
			sc.unfinished = !finished
		}
		ran := len(sc.runs)
		afterThought := thinking
		thinking = w != nil && w.act == workThoughts
		var last *workStep
		if len(sc.cur) > 0 {
			last = sc.cur[len(sc.cur)-1]
		}
		switch {
		case w != nil && w.act == workThoughts && afterThought && !w.live && last != nil:
			// Thoughts after thoughts: one step, as one thought.
			last.nodes = append(last.nodes, n)
			last.addTook(w.took, w.timed)
		case w != nil && w.act == workCall && last != nil && last.launched(w):
			last.takeWait(n, w)
		case w != nil:
			sc.push(w)
		case last != nil && workCarried(n):
			last.nodes = append(last.nodes, n)
		case last != nil:
			// The reply ending the run: the thoughts opening it are its
			// last step, or join the thoughts before them.
			if t := workOpening(n); t != nil {
				if afterThought && !t.live {
					last.nodes = append(last.nodes, t.nodes...)
					last.addTook(t.took, t.timed)
					sc.take(t)
				} else {
					sc.push(t)
				}
			}
			sc.close(finished, n)
			sc.item(n)
		case workAnswer(n):
			// An answer opening with thoughts, no work before it: they
			// are its run's one step.
			if t := workOpening(n); t != nil {
				sc.push(t)
			}
			sc.close(finished, n)
			sc.item(n)
		default:
			sc.close(false, n)
			sc.item(n)
		}
		// The thoughts closing an answer open the next run.
		if w == nil {
			if t := workClosing(n); t != nil {
				thinking = !t.live
				sc.push(t)
			}
		}
		// A run closes done only on a block that went past every run
		// before it.
		if len(sc.runs) > ran && sc.runs[ran].done {
			sc.waiting = ran + 1
		}
	}
	sc.close(false, nil)
	for _, r := range sc.runs {
		h := workHash(0, "")
		for _, s := range r.steps {
			for _, n := range s.nodes {
				h = workHash(h, n.ID)
				h = workHash(h, strconv.FormatUint(n.Rev, 10))
			}
		}
		h = workHash(h, fmt.Sprint(r.live, r.done, r.timed, r.took))
		r.base = h
	}
	return sc.s
}

// push adds step s to the run being read, which takes its place in the
// items with its first step.
func (sc *workScanner) push(s *workStep) {
	if len(sc.cur) == 0 {
		sc.at = len(sc.s.items)
		sc.s.items = append(sc.s.items, tspItem{})
	}
	sc.cur = append(sc.cur, s)
	sc.take(s)
}

// take tells that the run draws the thought sections of step s in their
// reply's place.
func (sc *workScanner) take(s *workStep) {
	if s.sections {
		for _, n := range s.nodes {
			sc.s.taken[n.ID] = true
		}
	}
}

// item adds block n to the items, drawn as itself.
func (sc *workScanner) item(n *rex.TSPNode) {
	sc.s.items = append(sc.s.items, tspItem{node: n, rev: n.Rev})
}

// close ends the run being read, done when the agent went on after it,
// next the block ending it (nil at the end). A run of events alone is no
// run: its blocks show as themselves.
func (sc *workScanner) close(done bool, next *rex.TSPNode) {
	if len(sc.cur) == 0 {
		return
	}
	steps := sc.cur
	sc.cur = nil
	if !slices.ContainsFunc(steps, func(s *workStep) bool { return s.act != workEvent }) {
		var items []tspItem
		for _, s := range steps {
			for _, n := range s.nodes {
				items = append(items, tspItem{node: n, rev: n.Rev})
			}
		}
		sc.s.items = slices.Replace(sc.s.items, sc.at, sc.at+1, items...)
		return
	}
	r := &workRun{steps: steps, done: done}
	// From the first step's start, by its stamp, to where the last
	// ended, or to the answer's start when later; else the steps' times.
	var start, end float64
	started, ended := false, false
	for _, s := range steps {
		if s.act == workEvent {
			continue
		}
		if !started {
			start, started = workNum(workAt(s), "at")
			if !started {
				break
			}
		}
		if e, ok := workEnded(s); ok && (!ended || e > end) {
			end, ended = e, true
		}
	}
	if next != nil && workAnswer(next) {
		if at, ok := workNum(next, "at"); ok && (!ended || at > end) {
			end, ended = at, true
		}
	}
	if started && ended && end >= start {
		r.took, r.timed = end-start, true
	} else {
		for _, s := range steps {
			if s.timed {
				r.took += s.took
				r.timed = true
			}
		}
	}
	// The turn cut its last call: nothing works on it.
	cut := false
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].act != workEvent {
			cut = steps[i].act == workCall && steps[i].status == "cancelled"
			break
		}
	}
	footer := false
	for _, s := range steps {
		for _, n := range s.nodes {
			footer = footer || slices.ContainsFunc(n.Children, workFooter)
		}
		if s.act == workCall {
			r.stat = r.stat.add(s.stat)
		}
	}
	r.live = !sc.archived && !cut && (next == nil || workStreams(next)) && !footer
	key := r.key()
	for _, s := range steps {
		for _, n := range s.nodes {
			sc.s.owner[n.ID] = key
		}
	}
	sc.s.items[sc.at] = tspItem{node: steps[0].nodes[0], run: r}
	sc.runs = append(sc.runs, r)
}

// workAt is the block step s starts at: the reply whose opening
// thoughts it is, else its first.
func workAt(s *workStep) *rex.TSPNode {
	if s.at != nil {
		return s.at
	}
	return s.nodes[0]
}

// workEnded is when step s ended on the program's clock: for the
// thoughts opening a reply, the reply's stamp plus their time; else the
// latest of its blocks' stamps plus their own times.
func workEnded(s *workStep) (float64, bool) {
	if s.at != nil && s.at != s.nodes[0] {
		at, ok := workNum(s.at, "at")
		return at + s.took, ok
	}
	end, ok := 0.0, false
	for _, n := range s.nodes {
		at, has := workNum(n, "at")
		if !has {
			continue
		}
		took, timed := workNum(n, "took")
		if !timed {
			for _, k := range n.Children {
				if t, ok := workNum(k, "took"); ok && workThought(k) {
					took += t
				}
			}
		}
		if e := at + took; !ok || e > end {
			end, ok = e, true
		}
	}
	return end, ok
}

// workOf is what block n is as work: a tool call, a reply holding only
// thoughts, or an event; nil for anything else, and for hidden blocks.
func workOf(n *rex.TSPNode) *workStep {
	if workFlag(n, "hidden") {
		return nil
	}
	if e := workEventOf(n); e != nil {
		return e
	}
	switch n.Kind {
	case "tool":
		title := workText(n.Props["title"])
		if title == "" {
			title = workStr(n, "name")
		}
		return workCallOf(n, title)
	case "card":
		if name := workOmpTool(n); name != "" {
			return workCallOf(n, name)
		}
	case "col", "message":
		if workPart(n) != "reply" {
			return nil
		}
		// The turn's footer rides along: a reply of thoughts ending a
		// turn is still thoughts.
		s := &workStep{act: workThoughts, nodes: []*rex.TSPNode{n}}
		any := false
		for _, k := range n.Children {
			if workFooter(k) {
				continue
			}
			if !workThought(k) {
				return nil
			}
			any = true
			s.addTook(workNum(k, "took"))
			s.live = s.live || workLive(k)
		}
		if any {
			return s
		}
	}
	return nil
}

// workCallOf is tool call n, titled title (else "Tool"), as a step.
func workCallOf(n *rex.TSPNode, title string) *workStep {
	name := workStr(n, "name")
	if name == "" {
		name = workOmpTool(n)
	}
	preview := workStr(n, "preview")
	outputWait := name == "wait" && preview == "none" && workFlag(n, "collapsible")
	intentOnly := name == "wait" && preview == "children"
	s := &workStep{
		act: workCall, nodes: []*rex.TSPNode{n}, name: name,
		status: workStr(n, "status"), access: workStr(n, "access"), expired: workFlag(n, "expired"),
		body: len(n.Children) > 0, stat: workStatOf(n),
	}
	s.addTook(workNum(n, "took"))
	if !outputWait {
		s.intent = workCapitalized(strings.TrimSpace(workStr(n, "intent")))
	}
	cmd := workStr(n, "command")
	if cmd == "" {
		cmd = workText(n.Props["target"])
	}
	s.cmd = workOneLine(cmd)
	switch {
	case outputWait:
		s.title = workText(n.Props["title"])
		// Its title's first span names the job.
		first := s.title
		if spans, ok := n.Props["title"].([]any); ok && len(spans) > 0 {
			first = tspPlain(spans[:1], "")
		}
		s.job = workCapitalized(strings.TrimSpace(first))
	case intentOnly:
		s.title = workCapitalized(name)
	case title != "":
		s.title = title
	default:
		s.title = "Tool"
	}
	return s
}

// workIRC are the roles of omp's cards of other agents' messages.
var workIRC = []string{"omp.irc.incoming", "omp.irc.relay", "omp.irc.autoreply", "omp.irc.workpool"}

// workEventOf is block n as an event: another agent's message, or the
// receipts of background jobs it delivers; nil for anything else.
func workEventOf(n *rex.TSPNode) *workStep {
	role := workStr(n, "role")
	if role == "" {
		return nil
	}
	if n.Kind == "card" && slices.Contains(workIRC, role) {
		// Its head's title, not the muted tail, and its body's first line.
		var title strings.Builder
		spans, _ := n.Props["head"].([]any)
		for _, sp := range spans {
			switch sp := sp.(type) {
			case string:
				title.WriteString(sp)
			case map[string]any:
				if st, _ := sp["s"].(string); !slices.Contains(strings.Fields(st), "muted") {
					t, _ := sp["t"].(string)
					title.WriteString(t)
				}
			}
		}
		body := ""
		for _, k := range n.Children {
			if k.Kind == "md" {
				body = workStr(k, "text")
				break
			}
		}
		return &workStep{act: workEvent, nodes: []*rex.TSPNode{n}, name: "message", title: strings.TrimSpace(title.String()), cmd: workOneLine(strings.TrimSpace(body))}
	}
	receipts := workReceipts(n)
	if len(receipts) == 0 {
		return nil
	}
	// How many ended each way, worst first, with the verb the first of
	// them reads: failed, stopped, done.
	type end struct {
		rank int
		verb string
		n    int
	}
	var ends []end
	var lines []string
	s := &workStep{act: workEvent, nodes: []*rex.TSPNode{n}}
	for _, r := range receipts {
		status := workStr(r, "status")
		rank := 0
		switch status {
		case "failed":
			rank = 2
		case "stopped":
			rank = 1
		}
		if i := slices.IndexFunc(ends, func(e end) bool { return e.rank == rank }); i >= 0 {
			ends[i].n++
		} else {
			verb := workByRole(r, "omp.fleet.receipt.verb")
			if verb == "" {
				verb = status
			}
			ends = append(ends, end{rank, verb, 1})
		}
		if l := workByRole(r, "omp.fleet.receipt.line"); l != "" {
			lines = append(lines, workOneLine(l))
		}
		if meta := workByRole(r, "omp.fleet.receipt.meta"); meta != "" {
			s.stat = s.stat.add(workStatWords(meta))
		}
	}
	slices.SortStableFunc(ends, func(a, b end) int { return b.rank - a.rank })
	if len(receipts) == 1 {
		name := workByRole(receipts[0], "omp.fleet.receipt.name")
		if name == "" {
			name = workStr(receipts[0], "ref")
		}
		s.title = strings.TrimSpace(name + " " + ends[0].verb)
	} else {
		var parts []string
		for _, e := range ends {
			parts = append(parts, fmt.Sprintf("%d %s", e.n, e.verb))
		}
		s.title = strings.Join(parts, ", ")
	}
	s.cmd = strings.Join(lines, " · ")
	s.name, s.status = []string{"check", "stop", "warn"}[ends[0].rank], []string{"done", "stopped", "error"}[ends[0].rank]
	return s
}

// workReceipts are the receipts block n delivers: itself when one, those
// of an omp.status-block, or those of the one block of an omp.activity.
func workReceipts(n *rex.TSPNode) []*rex.TSPNode {
	switch workStr(n, "role") {
	case "omp.fleet.receipt":
		return []*rex.TSPNode{n}
	case "omp.status-block":
		var out []*rex.TSPNode
		for _, k := range n.Children {
			if workStr(k, "role") == "omp.fleet.receipt" {
				out = append(out, k)
			}
		}
		return out
	case "omp.activity":
		if len(n.Children) == 1 {
			return workReceipts(n.Children[0])
		}
	}
	return nil
}

// workByRole is the plain text of n's first descendant with role role,
// depth first.
func workByRole(n *rex.TSPNode, role string) string {
	for _, k := range n.Children {
		if workStr(k, "role") == role {
			return strings.TrimSpace(tspPlain(k.Props["spans"], workText(k.Props["text"])))
		}
		if s := workByRole(k, role); s != "" {
			return s
		}
	}
	return ""
}

// workOpening is the step of the thoughts opening reply n before its
// answer (it holds something else after them); nil without.
func workOpening(n *rex.TSPNode) *workStep {
	if n.Kind != "col" && n.Kind != "message" || workPart(n) != "reply" {
		return nil
	}
	i := 0
	for i < len(n.Children) && workThought(n.Children[i]) {
		i++
	}
	if i == 0 || i == len(n.Children) {
		return nil
	}
	return workThoughtsStep(n.Children[:i], n)
}

// workClosing is the step of the thoughts closing answer n after its
// words, with nothing but the turn's footer after them; nil without.
func workClosing(n *rex.TSPNode) *workStep {
	if !workAnswer(n) {
		return nil
	}
	var kids []*rex.TSPNode
	for _, k := range n.Children {
		if !workFooter(k) {
			kids = append(kids, k)
		}
	}
	words := -1
	for i, k := range kids {
		if !workThought(k) {
			words = i
		}
	}
	if words < 0 || words == len(kids)-1 {
		return nil
	}
	return workThoughtsStep(kids[words+1:], nil)
}

// workThoughtsStep is the step of thought sections secs of a reply,
// starting at at (else at the first).
func workThoughtsStep(secs []*rex.TSPNode, at *rex.TSPNode) *workStep {
	s := &workStep{act: workThoughts, nodes: slices.Clone(secs), sections: true, at: at}
	if at == nil {
		s.at = secs[0]
	}
	for _, k := range secs {
		s.addTook(workNum(k, "took"))
		s.live = s.live || workLive(k)
	}
	return s
}

// workAnswer tells that n answers: a reply holding more than thoughts,
// what its reads showed and its footer, and no failure.
func workAnswer(n *rex.TSPNode) bool {
	if !workReplyShaped(n) || workFlag(n, "interrupted") || workCarried(n) {
		return false
	}
	words := false
	for _, k := range n.Children {
		role := workStr(k, "role")
		if strings.HasPrefix(role, "omp.assistant.abort") || strings.HasPrefix(role, "omp.error") {
			return false
		}
		if !workThought(k) && role != "omp.reads" && !workFooter(k) {
			words = true
		}
	}
	return words
}

// workStreams tells that reply n is still being written: a block of it
// streams, or a thought of it does before its words.
func workStreams(n *rex.TSPNode) bool {
	words, live := false, false
	for _, k := range n.Children {
		if workFlag(k, "stream") {
			return true
		}
		switch {
		case workThought(k):
			live = live || workLive(k)
		case !workFooter(k):
			if live {
				return true
			}
			words = true
		}
	}
	return live && !words
}

// workCarried tells that block n goes with the step before it, adding
// nothing: a note or notice, a usage line or omp's notices, a reply
// holding nothing or only what the turn's reads showed, a hidden block.
func workCarried(n *rex.TSPNode) bool {
	if p := workPart(n); p == "note" || p == "notice" || workFlag(n, "hidden") {
		return true
	}
	if n.Kind == "col" && len(n.Children) > 0 {
		// A usage line or a notice omp wraps in a column.
		if r := workStr(n.Children[0], "role"); r == "omp.usage.turn" || strings.HasPrefix(r, "omp.notice.") {
			return true
		}
	}
	if workPart(n) == "reply" && !slices.ContainsFunc(n.Children, func(k *rex.TSPNode) bool { return !workFooter(k) }) {
		return true // an empty reply
	}
	if workReplyShaped(n) && slices.ContainsFunc(n.Children, workGallery) {
		return !slices.ContainsFunc(n.Children, func(k *rex.TSPNode) bool {
			return !workGallery(k) && !workThought(k) && !workFooter(k)
		})
	}
	return false
}

// workPart is n's part in a chat: its chatPart, else what its omp role
// means (prompt, reply, thought, note, notice…), "" for none.
func workPart(n *rex.TSPNode) string {
	if p, ok := n.Props["chatPart"].(string); ok {
		return p
	}
	role := workStr(n, "role")
	switch {
	case role == "omp.user":
		return "prompt"
	case role == "omp.assistant":
		return "reply"
	case role == "omp.tool.spotlight":
		return "note"
	case role == "omp.status-block" || strings.HasPrefix(role, "omp.notice."):
		return "notice"
	case strings.HasPrefix(role, "omp.thinking"):
		return "thought"
	}
	return ""
}

// workReplyShaped tells that n is a reply or keeps a reply's shape, as
// omp's rewound and aborted replies do.
func workReplyShaped(n *rex.TSPNode) bool {
	if p, ok := n.Props["chatPart"].(string); ok {
		return p == "reply"
	}
	return strings.HasPrefix(workStr(n, "role"), "omp.assistant")
}

func workThought(n *rex.TSPNode) bool { return workPart(n) == "thought" }

// workLive tells that thought n still streams.
func workLive(n *rex.TSPNode) bool {
	if v, ok := n.Props["live"].(bool); ok {
		return v
	}
	return workStr(n, "role") == "omp.thinking.live"
}

func workFooter(n *rex.TSPNode) bool  { return workStr(n, "role") == "omp.turn.usage" }
func workGallery(n *rex.TSPNode) bool { return workStr(n, "role") == "omp.reads" }

// workOmpTool is the tool an omp tool card names (omp.tool.<name>).
func workOmpTool(n *rex.TSPNode) string {
	name, ok := strings.CutPrefix(workStr(n, "role"), "omp.tool.")
	if !ok {
		return ""
	}
	return name
}

// workStatOf is what tool n and the tools in it changed, by their meta's
// +N and −N words.
func workStatOf(n *rex.TSPNode) workStat {
	var st workStat
	if n.Kind == "tool" || workOmpTool(n) != "" {
		meta, _ := n.Props["meta"].([]any)
		for _, m := range meta {
			st = st.add(workStatWords(workText(m)))
		}
	}
	for _, k := range n.Children {
		st = st.add(workStatOf(k))
	}
	return st
}

// workStatWords is what meta says changed: its +N and −N (-N) words.
func workStatWords(meta string) workStat {
	var st workStat
	for w := range strings.SplitSeq(meta, " ") {
		if d, ok := strings.CutPrefix(w, "+"); ok {
			if n, ok := workCount(d); ok {
				st.added += n
			}
			continue
		}
		d, ok := strings.CutPrefix(w, "\u2212")
		if !ok {
			d, ok = strings.CutPrefix(w, "-")
		}
		if n, has := workCount(d); ok && has {
			st.removed += n
		}
	}
	return st
}

// workCount reads digits alone as a count.
func workCount(d string) (int, bool) {
	if d == "" || strings.IndexFunc(d, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(d)
	return n, err == nil
}

func workStr(n *rex.TSPNode, key string) string {
	s, _ := n.Props[key].(string)
	return s
}

func workFlag(n *rex.TSPNode, key string) bool {
	b, _ := n.Props[key].(bool)
	return b
}

func workNum(n *rex.TSPNode, key string) (float64, bool) {
	f, ok := n.Props[key].(float64)
	return f, ok
}

// workText is the plain text of the protocol's rich text v.
func workText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return tspPlain(v, "")
}

// workCapitalized is s with its first letter in capitals: models write
// intents as fragments, lines read them as sentences.
func workCapitalized(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// workOneLine is s's first line, with an ellipsis when more follow.
func workOneLine(s string) string {
	first, rest, more := strings.Cut(s, "\n")
	first = strings.TrimRight(first, " \t\r")
	if more && rest != "" {
		return first + " …"
	}
	return first
}

// workHash adds s to FNV-1a hash h (0 starts one).
func workHash(h uint64, s string) uint64 {
	if h == 0 {
		h = 14695981039346656037
	}
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

// workCurrentThought is the id of the thought section main ends with,
// which nothing follows, "" for none.
func workCurrentThought(main *rex.TSPNode) string {
	for i := len(main.Children) - 1; i >= 0; i-- {
		n := main.Children[i]
		if n.Kind == "toast" {
			continue
		}
		if !workReplyShaped(n) {
			return ""
		}
		for j := len(n.Children) - 1; j >= 0; j-- {
			if ch := n.Children[j]; !workFooter(ch) {
				if workThought(ch) {
					return ch.ID
				}
				return ""
			}
		}
		return ""
	}
	return ""
}

// workItems are the items of main, the main region of surface sf in
// pane p: read again when it changed, each run's revision with how the
// user folded it, for the culling.
func (a *App) workItems(p *Pane, sf *rex.Surface, main *rex.TSPNode) *workScan {
	if p.workScans == nil {
		p.workScans = map[uint32]*workScan{}
	}
	s := p.workScans[sf.Image]
	if s == nil || s.main != main || s.rev != main.Rev || s.closed != sf.Closed {
		s = workScanOf(main, sf.Closed)
		p.workScans[sf.Image] = s
	}
	for i := range s.items {
		if r := s.items[i].run; r != nil {
			h := r.base
			if p.workOpen(sf, "all/"+r.key()) {
				h = workHash(h, "all")
			}
			for _, st := range r.steps {
				if p.workOpen(sf, "open/"+st.nodes[0].ID) {
					h = workHash(h, st.nodes[0].ID)
				}
			}
			s.items[i].rev = h
		}
	}
	return s
}

// workOpen tells whether the user opened a run's steps or a step of it
// (key: all/ or open/ and its first block's id) on surface sf.
func (p *Pane) workOpen(sf *rex.Surface, key string) bool {
	return p.workFolds[fmt.Sprintf("%d/%s", sf.Image, key)]
}

// flipWork opens or folds back what key names (workOpen).
func (p *Pane) flipWork(sf *rex.Surface, key string) {
	if p.workFolds == nil {
		p.workFolds = map[string]bool{}
	}
	k := fmt.Sprintf("%d/%s", sf.Image, key)
	if p.workFolds[k] {
		delete(p.workFolds, k)
	} else {
		p.workFolds[k] = true
	}
}

// workShow is what a step of a run shows: nothing (the head holds it),
// its line, its line and its blocks (the user opened it), its blocks
// alone (the step the agent works on, or a thought still streaming), or
// a thought's steps on the run's lines (inline, under Fold thinking off).
type workShow int

const (
	workGone workShow = iota
	workLine
	workOpened
	workNow
	workInline
)

// workProject is what each step of run r shows, with all its steps
// shown (all) or the last few, how many the head holds, and of a thought
// read inline (inline: thoughts never fold) how many of its steps the
// head holds (skip). A run shows its last workRecent+1 steps, a thought
// read inline counting a step for each step of its text (units), holding
// those before them only when two or more.
func workProject(r *workRun, all bool, opened func(*workStep) bool, inline bool, units func(*workStep) int) (show []workShow, skip []int, held int) {
	working := r.working()
	now := func(i int) bool { return working && i == len(r.steps)-1 || r.steps[i].live }
	reads := func(i int) bool { return inline && r.steps[i].act == workThoughts }
	count := func(i int) int {
		if reads(i) && !now(i) {
			return units(r.steps[i])
		}
		return 1
	}
	extra := 0
	if !all {
		for i := range r.steps {
			extra += count(i)
		}
		extra = max(0, extra-(workRecent+1))
	}
	if extra < 2 {
		extra = 0
	}
	show, skip = make([]workShow, len(r.steps)), make([]int, len(r.steps))
	for i, s := range r.steps {
		n := count(i)
		h := 0
		if !now(i) {
			h = min(extra, n)
		}
		extra -= h
		held += h
		skip[i] = h
		switch {
		case now(i):
			show[i] = workNow
		case h == n:
			show[i] = workGone
		case reads(i):
			show[i] = workInline
		case opened(s):
			show[i] = workOpened
		default:
			show[i] = workLine
		}
	}
	return show, skip, held
}

// workingLabel is a working run's head, its word shimmering.
var workingLabel = &rex.TSPNode{ID: "work-label", Kind: "text", Props: map[string]any{"text": "Working"}}

// tspWorkRun draws run r of surface sf's main region: its head, the
// icons and count of the steps it holds, the lines of those it shows
// and the blocks of those shown whole.
func (a *App) tspWorkRun(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, r *workRun) ui.Element {
	key := r.key()
	all := p.workOpen(sf, "all/"+key)
	show, skip, held := workProject(r, all, func(s *workStep) bool { return p.workOpen(sf, "open/"+s.nodes[0].ID) },
		!a.tspLook().foldThinking, func(s *workStep) int { return a.workUnits(p, sf, s) })
	col := ui.Column(c.Key("work-" + key)).FillWidth()
	col.Children(func() {
		a.workHead(c, k, p, sf, r, all)
		if held > 0 && slices.ContainsFunc(show, func(s workShow) bool { return s != workGone }) {
			a.workMore(c, k, p, sf, r, skip, held)
		}
		for i, s := range r.steps {
			switch show[i] {
			case workLine:
				a.workLine(c, k, p, sf, s, false)
			case workOpened:
				a.workLine(c, k, p, sf, s, true)
				a.workBlocks(c, k, t, p, sf, s, true)
			case workNow:
				a.workBlocks(c, k, t, p, sf, s, false)
			case workInline:
				a.workInline(c, k, t, p, sf, s, skip[i])
			}
		}
	})
	return col
}

// workSections are the thought sections of thoughts step s: its thought
// sections, or those of its replies.
func workSections(s *workStep) []*rex.TSPNode {
	var secs []*rex.TSPNode
	for _, n := range s.nodes {
		if workThought(n) {
			secs = append(secs, n)
			continue
		}
		for _, ch := range n.Children {
			if workThought(ch) {
				secs = append(secs, ch)
			}
		}
	}
	return secs
}

// workUnits is how many steps the text of thoughts step s reads.
func (a *App) workUnits(p *Pane, sf *rex.Surface, s *workStep) int {
	n := 0
	for _, sec := range workSections(s) {
		for _, ch := range sec.Children {
			if ch.Kind == "md" {
				n += a.railLen(p, sf, ch, workLive(sec))
			}
		}
	}
	return max(1, n)
}

// workInline draws thoughts step s on the run's lines: the steps of its
// text, but the first skip, which the head holds; the first shown marked
// by a brain.
func (a *App) workInline(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, s *workStep, skip int) {
	ui.Column(c.Key("inline-" + s.nodes[0].ID)).FillWidth().Margin(0, 0, a.tspGap(2), 0).Italic().Children(func() {
		was, wasDraw := a.tspThoughtBody, a.tspWorkDraw
		// The size of the run's lines, as Tern's.
		look := a.thoughtLook(k)
		look.size = a.tspText(13)
		a.tspThoughtBody, a.tspWorkDraw = look, true
		shown := false
		for _, sec := range workSections(s) {
			live := workLive(sec)
			for _, ch := range sec.Children {
				if ch.Kind != "md" {
					continue
				}
				if n := a.railLen(p, sf, ch, live); skip >= n {
					skip -= n
					continue
				}
				a.tspRail(c, k, t, p, sf, sec, ch, railSeat{skip: skip, inline: true, joined: shown, current: a.tspCurrentThought == sec.ID})
				skip, shown = 0, true
			}
		}
		a.tspThoughtBody, a.tspWorkDraw = was, wasDraw
	})
}

// workRow starts a line of a run: its head, the held steps' icons, a
// step's line, quiet, lit under the pointer; a click on it does what
// flip names, with a pointer and a disclosure for assistive technology
// (open), when it does something.
func (a *App) workRow(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, key string, h float32, flip string, open bool) ui.Element {
	row := ui.Row(c.Key(key)).Gap(4).AlignItems(ui.Center).FillWidth().MinHeight(h).Padding(0, 6).Margin(0, -6, 0, -6).Radius(7).Unselectable()
	if flip != "" && !sf.Closed {
		row.Cursor(ui.CursorPointer).Role(ui.RoleDisclosure).Expanded(open).
			Transition(ui.ElementTransition{Colors: true, Duration: 120 * time.Millisecond})
		if row.Hovered() {
			row.Background(k.text.Alpha(0.03))
		}
		if row.Clicked() && !a.tspLinkClicked {
			p.flipWork(sf, flip)
		}
	}
	a.tspHold(row)
	return row
}

// workHead draws run r's head: "Working" shimmering while the agent
// works on it, else how long it took; the lines its tools changed; the
// chevron, down while every step shows.
func (a *App) workHead(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, r *workRun, all bool) {
	h := a.workRow(c, k, p, sf, "head", 24, "all/"+r.key(), all)
	ink := k.textMuted
	if h.Hovered() {
		ink = k.text
	}
	h.Children(func() {
		if r.working() && !sf.Closed {
			a.tspShimmer(c, c.Key("label"), k, sf, workingLabel)
		} else {
			ui.Text(c.Key("label"), r.label()).FontSize(a.tspText(13)).TextColor(ink).SingleLine()
		}
		a.workStat(c, k, r.stat)
		a.workChevron(c, ink, all)
	})
}

// workMore draws the icons of the steps run r holds (skip: how much of
// each), each kind once in the order they first come, and how many it
// holds; a click shows them.
func (a *App) workMore(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, r *workRun, skip []int, held int) {
	row := a.workRow(c, k, p, sf, "more", 26, "all/"+r.key(), false)
	ink := k.textMuted
	if row.Hovered() {
		ink = k.text
	}
	row.Children(func() {
		var seen []string
		for i, s := range r.steps {
			if skip[i] == 0 || len(seen) == workIcons {
				continue
			}
			if ic := s.icon(); !slices.Contains(seen, ic) {
				seen = append(seen, ic)
				a.workIcon(c.Key("ic-"+ic), k, ic, k.textMuted)
			}
		}
		ui.Text(c.Key("n"), fmt.Sprintf("+%d", held)).FontSize(a.tspText(12)).TextColor(ink).Margin(0, 0, 0, 2)
	})
}

// workLine draws step s's line: its icon, with a dot when a shell wrote
// files or ran a program; what it was for, else its title and command;
// the lines it changed; and under the pointer its command and time and
// the chevron, which shows too while it is open.
func (a *App) workLine(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, s *workStep, open bool) {
	id := s.nodes[0].ID
	flip := ""
	if s.opens() {
		flip = "open/" + id
	}
	row := a.workRow(c, k, p, sf, "line-"+id, 26, flip, open)
	hot := row.Hovered()
	ink := k.textMuted
	if hot {
		ink = k.text
	}
	row.Gap(8)
	row.Children(func() {
		ic := k.textMuted
		if s.status == "error" || s.status == "failed" {
			ic = k.attention
		}
		box := ui.Box(c.Key("icon")).Size(14, 14).Shrink(0)
		if s.expired {
			box.Opacity(0.5)
		}
		box.Children(func() {
			a.workIcon(c, k, s.icon(), ic)
			if s.access == "write" || s.access == "execute" {
				dot := k.busy
				if s.access == "write" {
					dot = k.attention
				}
				ui.Box(c.Key("dot")).Absolute().Right(-3).Bottom(-2).Size(6, 6).Radius(3).Background(dot).Border(1.5, k.card)
			}
		})
		text, bare := s.text()
		ui.Text(c.Key("text"), text).FontSize(a.tspText(13)).TextColor(ink).SingleLine().Shrink(1).MinWidth(0)
		if s.act == workCall {
			a.workStat(c, k, s.stat)
		}
		look := a.tspLook()
		if s.cmd != "" && s.act != workThoughts {
			cmd := ui.Text(c.Key("cmd"), s.cmd).Font(look.mono).FontFeatures(look.monoFeatures...).FontSize(a.tspText(11.5)).
				TextColor(k.textFaint).SingleLine().Shrink(1).MinWidth(0)
			if !bare && !hot {
				cmd.Opacity(0)
			}
		}
		ui.Box(c.Key("room")).Grow(1)
		if s.act == workCall && s.timed {
			tt := ui.Text(c.Key("time"), workDuration(s.took)).Font(look.mono).FontSize(a.tspText(11.5)).TextColor(k.textFaint).SingleLine().Shrink(0)
			if !hot {
				tt.Opacity(0)
			}
		}
		if flip != "" && (open || hot) {
			a.workChevron(c, ink, open)
		}
	})
}

// workStat draws the lines added and removed, a zero left out.
func (a *App) workStat(c *ui.Context, k *colors, st workStat) {
	look := a.tspLook()
	for _, x := range []struct {
		n    int
		sign string
		tok  string
		def  ui.Color
	}{{st.added, "+", "ins", k.busy}, {st.removed, "\u2212", "del", k.attention}} {
		if x.n == 0 {
			continue
		}
		col := x.def
		if v, ok := a.spanColor(k, x.tok); ok {
			col = v
		}
		ui.Text(c.Key("stat"+x.tok), fmt.Sprintf("%s%d", x.sign, x.n)).Font(look.mono).FontSize(a.tspText(11.5)).TextColor(col).SingleLine().Shrink(0)
	}
}

// workChevron draws a run's or a step's chevron, right while folded and
// down while open, turning between them.
func (a *App) workChevron(c *ui.Context, ink ui.Color, open bool) {
	s := a.tspText(12)
	to := float32(0)
	if open {
		to = 1
	}
	ch := ui.Icon(c.Key("chev"), icon("chevron-down")).Size(s, s).TextColor(ink.Alpha(0.7)).Shrink(0)
	ch.Rotate(-90 * (1 - ch.Animate("open", to, 260*time.Millisecond)))
}

// workIcon draws an icon of a step, 14 DIP: GoRex's, else its glyph.
func (a *App) workIcon(c *ui.Context, k *colors, name string, col ui.Color) {
	svg := tspIconSVG(name)
	if name == "terminal" {
		svg = icon("square-terminal")
	}
	if svg == nil {
		a.tspIcon(c, k, name)
		return
	}
	ui.Icon(c, svg).Size(14, 14).TextColor(col).Shrink(0)
}

// workBlocks draws step s's blocks whole: the waits it took in only once
// it is opened, and then what its blocks fold away open (its thoughts, a
// tool's hidden body) unless the user folded it.
func (a *App) workBlocks(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, s *workStep, open bool) {
	ui.Column(c.Key("blocks-"+s.nodes[0].ID)).Gap(a.tspGap(8)).FillWidth().Margin(a.tspGap(4), 0, a.tspGap(4), 0).Children(func() {
		was, wasOpen := a.tspWorkDraw, a.tspUnfold
		a.tspWorkDraw = true
		if open {
			a.tspUnfold = map[string]bool{}
			for _, n := range s.nodes {
				if workThought(n) || n.Props["preview"] == nil {
					a.tspUnfold[n.ID] = true
				}
				for _, ch := range n.Children {
					if workThought(ch) {
						a.tspUnfold[ch.ID] = true
					}
				}
			}
		}
		for i, n := range s.nodes {
			if !open && slices.Contains(s.waits, i) {
				continue
			}
			a.tspNode(c, k, t, p, sf, n)
		}
		a.tspWorkDraw, a.tspUnfold = was, wasOpen
	})
}

// tspItem draws an item of a list: a node, or a run of work.
func (a *App) tspItem(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, it tspItem) ui.Element {
	if it.run != nil {
		return a.tspWorkRun(c, k, t, p, sf, it.run)
	}
	return a.tspNode(c, k, t, p, sf, it.node)
}
