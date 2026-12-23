package main

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A thought's rail, as Tern 1.0 draws a thought (WORKFOLD.md, stage 2;
// Tern's app/tern-surface/src/kinds/md/rail.rs, whose rules these are):
// its text as steps on a line rather than as a stack of paragraphs.
//
// Models sum up their thinking as bold titles, each alone or over a
// paragraph, or as first-person paragraphs, which turn to "Still writing
// the parser..." while the model works at length, often the same line
// several times in a row. The rail reads them alike:
//   - a bold title opens a step, the paragraphs after it its body;
//   - any other paragraph is a step of its own;
//   - completed repeats of a step are counted with a ring after its head.
//     A live prefix isn't a repeat, even if it starts with "Still ";
//   - anything else (code, a list, a table) belongs to the step before.
//
// Each step is a dot on a line and its head. Unless Fold thinking is on,
// every step is open but those the user folds. With it on, every step
// is open while the thought streams and a moment after, then only the
// newest while nothing follows the thought, and none once a call or a
// reply follows: a step folds to its head, on as many lines as Thought
// lines says.

// railSettle is how long a thought's steps stay open once its stream
// ended, while nothing follows it.
const railSettle = 800 * time.Millisecond

// railLine is what a chunk of a thought's text is to the rail.
type railLine int

const (
	railProse railLine = iota
	railTitle
	railBlock
)

// railChunk is a chunk of a thought's text, its kind and the md node
// that draws it. Repetition is compared separately from displayed text.
type railChunk struct {
	src  string
	line railLine
	node *rex.TSPNode
}

// railStep is a step of the rail: the chunk heading it, whether that is a
// bold title, the chunks after it (again: a repeat of the head, hidden),
// and how many times its head was said in a row.
type railStep struct {
	head  int
	title bool
	rest  []railRest
	n     int
}

type railRest struct {
	chunk int
	again bool
}

// folds tells that opening the step shows more than its head folded
// does: a body, or a paragraph head, which folds to its first lines.
func (s railStep) folds() bool {
	if !s.title {
		return true
	}
	for _, r := range s.rest {
		if !r.again {
			return true
		}
	}
	return false
}

// railText is a thought's text read as a rail: its chunks and steps, for
// its text and whether it was streaming.
type railText struct {
	text   string
	live   bool
	tail   int // byte offset of the only chunk an append can still change
	chunks []railChunk
	steps  []railStep
}

// railChunks cuts a thought's text into its chunks: paragraphs and the
// other blocks between blank lines, a fenced code block whole.
func railChunks(text string) (chunks []string, tail int) {
	start, at := -1, 0
	fence := ""
	flush := func(end int) {
		if start >= 0 {
			chunks = append(chunks, text[start:end])
			tail, start = start, -1
		}
	}
	for l := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case fence != "":
			if strings.HasPrefix(t, fence) {
				fence = ""
				flush(at + len(l))
			}
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush(at - 1)
			fence, start = t[:3], at
		case t == "":
			flush(at - 1)
		case start < 0:
			start = at
			// A title may be followed by its body on the very next
			// line. Don't turn both back into the preceding step.
			if _, ok := railTitleOf(l); ok {
				flush(at + len(l))
			}
		}
		at += len(l) + 1
	}
	flush(len(text))
	return chunks, tail
}

// railLineOf is what finished chunk src is: a bold title alone on its
// line, a paragraph, or another block.
func railLineOf(src string) railLine {
	if _, ok := railTitleOf(src); ok {
		return railTitle
	}
	// A list or quote added below prose doesn't move that prose to
	// the preceding step.
	first, _, _ := strings.Cut(src, "\n")
	t := strings.TrimLeft(first, " ")
	if len(first)-len(t) >= 4 || railBlockLine(t) {
		return railBlock
	}
	return railProse
}

// railBlockLine tells that a line starts something other than a
// paragraph's text: a heading, a quote, a list item, a table row, a rule
// or a fence.
func railBlockLine(t string) bool {
	for _, p := range []string{"#", ">", "|", "- ", "* ", "+ ", "```", "~~~", "---", "***", "___"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && t[i+1] == ' '
}

// railTitleOf is the words of title src (**Checking the cache**): one
// bold run on one line.
func railTitleOf(src string) (string, bool) {
	w, ok := strings.CutPrefix(strings.TrimSpace(src), "**")
	if !ok {
		return "", false
	}
	if w, ok = strings.CutSuffix(w, "**"); !ok || w == "" || strings.Contains(w, "**") || strings.Contains(w, "\n") {
		return "", false
	}
	return strings.TrimSpace(w), true
}

// railOpening is the words so far of a title a stream still writes
// (**Checking th).
func railOpening(src string) (string, bool) {
	w, ok := strings.CutPrefix(strings.TrimLeft(src, " \t"), "**")
	if !ok || strings.Contains(w, "**") || strings.Contains(w, "\n") {
		return "", false
	}
	return strings.TrimSpace(w), true
}

// A marker still being typed belongs with the previous step, just
// like the list, rule or fence it may introduce. Its text still draws.
func railMarker(src string) bool {
	t := strings.TrimLeft(src, " \t")
	switch t {
	case "-", "--", "+", "*", "**", "_", "__", "`", "``", "~", "~~":
		return true
	}
	d := strings.TrimRight(t, "0123456789")
	if d == "" {
		return t != ""
	}
	if len(t) > 1 && (t[len(t)-1] == '.' || t[len(t)-1] == ')') {
		return strings.TrimRight(t[:len(t)-1], "0123456789") == ""
	}
	return false
}

// railSaid is what a paragraph says when it repeats: itself without the
// "Still " opening it or the . or … closing it.
func railSaid(src string) string {
	s := strings.TrimSpace(src)
	s = strings.TrimPrefix(s, "Still ")
	return strings.TrimRight(strings.TrimRight(s, ".…"), " \t")
}

// Ignore the case of the first letter after a possible "Still ".
func railRepeat(head, says string) bool {
	_, h := utf8.DecodeRuneInString(head)
	_, s := utf8.DecodeRuneInString(says)
	return h > 0 && s > 0 && head[h:] == says[s:] && strings.EqualFold(head[:h], says[:s])
}

// Regroup only the growing tail. Undo its previous contribution first:
// a head, a body chunk, or a repeat completed by a blank line.
func (r *railText) group(keep int, live bool) {
	chunks, steps := r.chunks, r.steps
	var head string
	if keep == 0 {
		steps = steps[:0]
	} else {
		last := &steps[len(steps)-1]
		if last.head == keep {
			steps = steps[:len(steps)-1]
			last = &steps[len(steps)-1]
		} else {
			j := len(last.rest) - 1
			if last.rest[j].again {
				last.n--
			}
			last.rest = last.rest[:j]
		}
		ch := chunks[last.head]
		if last.title {
			head, _ = railTitleOf(ch.src)
		} else if ch.line == railProse {
			head = railSaid(ch.src)
		}
	}
	for i := keep; i < len(chunks); i++ {
		ch := chunks[i]
		tail := live && i == len(chunks)-1
		line, says := ch.line, ""
		switch line {
		case railTitle:
			says, _ = railTitleOf(ch.src)
		case railProse:
			if tail && railMarker(ch.src) {
				line = railBlock
			} else if tail {
				if _, ok := railOpening(ch.src); ok {
					line = railTitle
				}
			} else {
				says = railSaid(ch.src)
			}
		}
		if len(steps) > 0 {
			step := &steps[len(steps)-1]
			switch {
			case !tail && step.title == (line == railTitle) && railRepeat(head, says):
				step.n++
				step.rest = append(step.rest, railRest{i, true})
				continue
			case line == railBlock || line == railProse && step.title:
				step.rest = append(step.rest, railRest{i, false})
				continue
			}
		}
		steps = append(steps, railStep{head: i, title: line == railTitle, n: 1})
		head = says
	}
	if len(r.steps) > len(steps) {
		clear(r.steps[len(steps):])
	}
	r.steps = steps
}

// railOf is md, the text of a thought on surface sf, read as a rail: read
// again when its text changed or it stopped streaming.
func (a *App) railOf(p *Pane, sf *rex.Surface, md *rex.TSPNode, live bool) *railText {
	text, _ := md.Props["text"].(string)
	key := fmt.Sprintf("%d/%s", sf.Image, md.ID)
	r := p.rails[key]
	if r == nil {
		if p.rails == nil {
			p.rails = map[string]*railText{}
		}
		r = &railText{}
		p.rails[key] = r
	} else if r.text == text && r.live == live {
		return r
	}
	// On append only the final chunk can still change. Keep each
	// Markdown node (including the growing one) across revisions.
	from, keep := 0, 0
	if r.live && len(r.chunks) != 0 && strings.HasPrefix(text, r.text) {
		from, keep = r.tail, len(r.chunks)-1
	}
	srcs, tail := railChunks(text[from:])
	r.text, r.live, r.tail = text, live, from+tail
	old := r.chunks
	r.chunks = old[:keep]
	stream := false
	for i, src := range srcs {
		if live && i < len(srcs)-1 {
			// Do not pin a whole previous version per finished chunk.
			src = strings.Clone(src)
		}
		var node *rex.TSPNode
		if j := keep + i; j < len(old) {
			node = old[j].node
		} else {
			node = &rex.TSPNode{ID: fmt.Sprintf("%s#%d", md.ID, j), Kind: "md", Props: map[string]any{}}
		}
		node.Rev = md.Rev
		node.Props["text"] = src
		stream = live && i == len(srcs)-1 && strings.Count(text[r.tail+len(src):], "\n") < 2
		if stream {
			node.Props["stream"] = true
		} else {
			delete(node.Props, "stream")
		}
		r.chunks = append(r.chunks, railChunk{src: src, line: railLineOf(src), node: node})
	}
	if len(old) > len(r.chunks) {
		clear(old[len(r.chunks):])
	}
	r.group(keep, stream)
	return r
}

// railLen is how many steps the text of thought md reads, at least one.
func (a *App) railLen(p *Pane, sf *rex.Surface, md *rex.TSPNode, live bool) int {
	return max(1, len(a.railOf(p, sf, md, live).steps))
}

// railSeat is where a rail is drawn: skip, the steps a run's head holds
// out of sight; inline, on a run's lines, its first step shown marked by
// a brain unless joined (a rail of the same step shows above it); and
// current, that nothing follows the thought.
type railSeat struct {
	skip    int
	inline  bool
	joined  bool
	current bool
}

// railHold tells whether a current thought's steps all stay open: while
// it streams, and railSettle after, the window drawn again then.
func (a *App) railHold(c *ui.Context, p *Pane, key string, current, live bool) bool {
	if !current {
		delete(p.railSeen, key)
		return false
	}
	if p.railSeen == nil {
		p.railSeen = map[string]time.Time{}
	}
	if live {
		p.railSeen[key] = time.Now()
		return true
	}
	seen, ok := p.railSeen[key]
	if !ok {
		return false
	}
	if left := railSettle - time.Since(seen); left > 0 {
		c.After(left)
		return true
	}
	delete(p.railSeen, key)
	return false
}

// tspRail draws md, the text of thought section sec, as its rail, in the
// thought's look (a.tspThoughtBody). Keep the same rail from the first
// word through the final inline projection, including for a single step.
func (a *App) tspRail(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, sec, md *rex.TSPNode, seat railSeat) {
	live := workLive(sec)
	r := a.railOf(p, sf, md, live)
	look := a.tspThoughtBody
	if look == nil {
		look = &tspThoughtLook{color: k.textMuted, size: a.tspMsg(12)}
	}
	key := fmt.Sprintf("%d/%s", sf.Image, md.ID)
	style := a.tspLook()
	expanded := !style.foldThinking
	hold := !expanded && a.railHold(c, p, key, seat.current, live)
	lineH := look.size * 20 / 13
	const gutter, mid = 22, 7
	newest := len(r.steps) - 1
	ui.Column(c.Key("rail-" + md.ID)).FillWidth().MinWidth(0).Children(func() {
		for i := seat.skip; i < len(r.steps); i++ {
			st := r.steps[i]
			pick := fmt.Sprintf("%s/%d", key, st.head)
			open, picked := p.railOpen[pick]
			if !picked {
				open = expanded || hold || seat.current && i == newest || newest == 0 && !seat.inline
			}
			row := ui.Row(c.Key(fmt.Sprintf("step%d", st.head))).FillWidth().AlignItems(ui.Stretch)
			row.Children(func() {
				ui.Column(c.Key("gutter")).Width(gutter).Shrink(0).Children(func() {
					switch {
					case seat.inline && i == seat.skip && !seat.joined:
						ui.Icon(c.Key("brain"), icon("brain")).Size(14, 14).TextColor(k.textMuted).Margin((lineH-14)/2, 0, 0, mid-7)
					default:
						d, col := float32(5), k.textFaint
						if open {
							d, col = 7, look.color
						}
						ui.Box(c.Key("dot")).Size(d, d).Radius(d/2).Background(col).Margin((lineH-d)/2, 0, 0, mid-d/2)
					}
					if i < newest {
						ui.Box(c.Key("line")).Width(1).Grow(1).Background(k.textFaint.Alpha(0.5)).Margin(2, 0, 0, mid-0.5)
					}
				})
				body := ui.Column(c.Key("body")).Grow(1).MinWidth(0).Padding(0, 0, 6, 0).Italic()
				body.Children(func() {
					h := ui.Row(c.Key("head")).Gap(6).AlignItems(ui.Start).FillWidth()
					h.Children(func() {
						head := r.chunks[st.head]
						if open {
							ui.Box(c.Key("md")).Grow(1).MinWidth(0).Children(func() { a.tspNode(c, k, t, p, sf, head.node) })
						} else {
							text, _ := head.node.Props["text"].(string)
							ui.Text(c.Key("folded"), railPlain(text)).FontSize(look.size).LineHeight(20.0 / 13).TextColor(look.color).
								MaxLines(style.thoughtLines).Grow(1).MinWidth(0)
						}
						if st.n > 1 {
							rep := ui.Row(c.Key("rep")).Gap(2).AlignItems(ui.Center).Shrink(0).Margin((lineH-9)/2, 0, 0, 0).
								Tooltip(fmt.Sprintf("Said %d times", st.n))
							rep.Children(func() {
								ring := k.textFaint
								if live && i == newest {
									if col, ok := a.spanColor(k, "thinkingMedium"); ok {
										ring = col
									}
								}
								ui.Box(c.Key("ring")).Size(9, 9).Radius(4.5).Border(1.5, ring.Alpha(0.6))
								ui.Text(c.Key("n"), fmt.Sprint(st.n)).FontSize(9).FontFeatures("tnum").TextColor(k.textFaint)
							})
						}
					})
					if st.folds() && !sf.Closed {
						h.Cursor(ui.CursorPointer).Role(ui.RoleDisclosure).Expanded(open)
						if h.Clicked() && !a.tspLinkClicked {
							if p.railOpen == nil {
								p.railOpen = map[string]bool{}
							}
							p.railOpen[pick] = !open
							a.tspResized(p, sf, sec.ID)
						}
					}
					if !open {
						return
					}
					for _, rest := range st.rest {
						if !rest.again {
							a.tspNode(c, k, t, p, sf, r.chunks[rest.chunk].node)
						}
					}
				})
			})
			a.tspHold(row)
		}
	})
}

// railPlain is a step's Markdown as plain words, for its folded head.
var railPlain = strings.NewReplacer("**", "", "__", "", "`", "").Replace
