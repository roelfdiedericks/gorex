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
//   - any other paragraph is a step of its own, "Still " opening it left
//     out;
//   - a step said again right after itself is one step, its repeats never
//     shown, a ring and how many times it was said after its head;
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

// railStill is what a model opens a paragraph with while it goes on with
// the same work, which the rail leaves out.
const railStill = "Still "

// railChunk is a chunk of a thought's text: its source, what it is, and
// the md node that draws it as the rail shows it ("Still " left out).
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
	chunks []railChunk
	steps  []railStep
}

// railChunks cuts a thought's text into its chunks: paragraphs and the
// other blocks between blank lines, a fenced code block whole.
func railChunks(text string) []string {
	var chunks, cur []string
	fence := ""
	flush := func() {
		if len(cur) > 0 {
			chunks = append(chunks, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	for l := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case fence != "":
			cur = append(cur, l)
			if strings.HasPrefix(t, fence) {
				fence = ""
				flush()
			}
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
			fence = t[:3]
			cur = append(cur, l)
		case t == "":
			flush()
		default:
			cur = append(cur, l)
		}
	}
	flush()
	return chunks
}

// railLineOf is what finished chunk src is: a bold title alone on its
// line, a paragraph, or another block.
func railLineOf(src string) railLine {
	if _, ok := railTitleOf(src); ok {
		return railTitle
	}
	for l := range strings.SplitSeq(src, "\n") {
		t := strings.TrimLeft(l, " ")
		if len(l)-len(t) >= 4 || railBlockLine(t) {
			return railBlock
		}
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

// railCut is how many bytes the rail leaves out at the start of chunk src:
// "Still " opening a paragraph that says more.
func railCut(src string, line railLine) int {
	if rest, ok := strings.CutPrefix(src, railStill); ok && line == railProse && strings.TrimSpace(rest) != "" {
		return len(railStill)
	}
	return 0
}

// railShown is chunk src as the rail draws it: without its first cut
// bytes, the letter after them a capital.
func railShown(src string, cut int) string {
	rest := src[cut:]
	if cut > 0 && rest != "" && rest[0] >= 'a' && rest[0] <= 'z' {
		return string(rest[0]-'a'+'A') + rest[1:]
	}
	return rest
}

// railSaid is what a paragraph says when it repeats: itself without the
// "Still " opening it or the . or … closing it.
func railSaid(src string) string {
	s := strings.TrimSpace(src)
	s = strings.TrimPrefix(s, railStill)
	return strings.TrimRight(strings.TrimRight(s, ".…"), " \t")
}

// railBegins tells that says begins head, the case of their first
// letters aside.
func railBegins(head, says string) bool {
	if len(says) > len(head) || !utf8.ValidString(head[:len(says)]) {
		return false
	}
	h, s := head[:len(says)], says
	if h == "" || s == "" {
		return h == s
	}
	return strings.EqualFold(h[:1], s[:1]) && h[1:] == s[1:]
}

// railSteps groups chunks into steps; the last chunk is a stream's
// unfinished tail when live.
func railSteps(chunks []railChunk, live bool) []railStep {
	var steps []railStep
	var head string
	hasHead := false
	for i, ch := range chunks {
		tail := live && i == len(chunks)-1
		line, says, has := ch.line, "", false
		switch ch.line {
		case railTitle:
			says, has = railTitleOf(ch.src)
		case railProse:
			if w, ok := railOpening(ch.src); ok && tail {
				line, says, has = railTitle, w, true
			} else {
				says, has = railSaid(ch.src), true
			}
		}
		// A stream that has typed no more than "Still " says nothing yet.
		typingStill := tail && line == railProse && strings.HasPrefix(railStill, strings.TrimLeft(ch.src, " \t"))
		if len(steps) == 0 {
			steps = append(steps, railStep{head: i, title: line == railTitle, n: 1})
			head, hasHead = says, has
			continue
		}
		step := &steps[len(steps)-1]
		saidAgain := has && hasHead && len(head) == len(says) && railBegins(head, says)
		again := typingStill || line != railBlock && step.title == (line == railTitle) &&
			(saidAgain || tail && has && hasHead && railBegins(head, says))
		switch {
		case again:
			if saidAgain {
				step.n++
			}
			step.rest = append(step.rest, railRest{i, true})
		case line == railBlock || line == railProse && step.title:
			step.rest = append(step.rest, railRest{i, false})
		default:
			steps = append(steps, railStep{head: i, title: line == railTitle, n: 1})
			head, hasHead = says, has
		}
	}
	return steps
}

// railOf is md, the text of a thought on surface sf, read as a rail: read
// again when its text changed or it stopped streaming.
func (a *App) railOf(p *Pane, sf *rex.Surface, md *rex.TSPNode, live bool) *railText {
	text, _ := md.Props["text"].(string)
	key := fmt.Sprintf("%d/%s", sf.Image, md.ID)
	if r := p.rails[key]; r != nil && r.text == text && r.live == live {
		return r
	}
	if p.rails == nil {
		p.rails = map[string]*railText{}
	}
	r := &railText{text: text, live: live}
	srcs := railChunks(text)
	for i, src := range srcs {
		line := railLineOf(src)
		props := map[string]any{"text": railShown(src, railCut(src, line))}
		if live && i == len(srcs)-1 {
			props["stream"] = true
		}
		r.chunks = append(r.chunks, railChunk{src: src, line: line, node: &rex.TSPNode{ID: fmt.Sprintf("%s#%d", md.ID, i), Kind: "md", Props: props}})
	}
	r.steps = railSteps(r.chunks, live)
	p.rails[key] = r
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
// thought's look (a.tspThoughtBody). A thought of one step reads as it
// is, but on a run's lines.
func (a *App) tspRail(c *ui.Context, k *colors, t *Tab, p *Pane, sf *rex.Surface, sec, md *rex.TSPNode, seat railSeat) {
	live := workLive(sec)
	r := a.railOf(p, sf, md, live)
	look := a.tspThoughtBody
	if look == nil {
		look = &tspThoughtLook{color: k.textMuted, size: a.tspMsg(12)}
	}
	if len(r.steps) <= 1 && !seat.inline {
		a.tspNode(c, k, t, p, sf, md)
		return
	}
	key := fmt.Sprintf("%d/%s", sf.Image, md.ID)
	style := a.tspLook()
	expanded := !style.foldThinking
	hold := !expanded && a.railHold(c, p, key, seat.current, live)
	lineH := look.size * 20 / 13
	// The dots' column: on a run's lines, under its icons.
	gutter, mid := float32(15), float32(3.5)
	if seat.inline {
		gutter, mid = 22, 7
	}
	newest := len(r.steps) - 1
	ui.Column(c.Key("rail-" + md.ID)).FillWidth().MinWidth(0).Children(func() {
		for i := seat.skip; i < len(r.steps); i++ {
			st := r.steps[i]
			pick := fmt.Sprintf("%s/%d", key, i)
			open, picked := p.railOpen[pick]
			if !picked {
				open = expanded || hold || seat.current && i == newest
			}
			row := ui.Row(c.Key(fmt.Sprintf("step%d", i))).FillWidth().AlignItems(ui.Stretch)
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
							ui.Text(c.Key("folded"), railPlain(text)).FontSize(look.size).LineHeight(20.0/13).TextColor(look.color).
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
		}
	})
}

// railPlain is a step's Markdown as plain words, for its folded head.
var railPlain = strings.NewReplacer("**", "", "__", "", "`", "").Replace
