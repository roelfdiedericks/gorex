package main

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"gorex/internal/rex"
)

// The reader and the editor share source, including its original line
// endings. Only an edited document needs a buffer. Keep it on returning
// to the reader so the next editing session can still undo the last one.
type tspDocEdit struct {
	st          *editor.State
	version     uint64 // buffer version represented by source
	mixedRemote bool
	active      bool
	focus       bool
	escape      bool
	anchorY     float32

	said   string   // last text from the program
	sent   []string // changes still awaiting their echoes, oldest first
	other  *string  // conflicting program text, even if an echo follows it
	failed bool
	timer  *time.Timer
	ticket uint64
}

func (d *tspDocState) editing() bool { return d.edit.active }

func (d *tspDocState) unsettled() bool {
	e := &d.edit
	return e.failed || e.other != nil || len(e.sent) != 0 || d.source != e.said ||
		e.st != nil && e.version != e.st.Buffer.Version()
}

// base is the text the next change replaces, not necessarily what the
// program showed last. Undo to the latter may itself need a change.
func (e *tspDocEdit) base() string {
	if n := len(e.sent); n != 0 {
		return e.sent[n-1]
	}
	return e.said
}

// unsent retires just the change replaced at the tail of the outbox.
// The same text may also have been sent earlier, before an undo.
func (d *tspDocState) unsent(text string) {
	e := &d.edit
	for i := len(e.sent) - 1; i >= 0; i-- {
		if e.sent[i] == text {
			e.sent = slices.Delete(e.sent, i, i+1)
			return
		}
	}
}

func (e *tspDocEdit) cancelTimer() {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
		e.ticket++ // a callback may already be waiting on the UI thread
	}
}

func (d *tspDocState) stopEdit() {
	e := &d.edit
	e.cancelTimer()
	// A kept surface shows the program's last version, not unsent input.
	d.source = e.said
	*e = tspDocEdit{said: e.said, ticket: e.ticket}
}

func (d *tspDocState) deliveryFailed() {
	e := &d.edit
	e.cancelTimer()
	d.captureDraft()
	e.sent = nil
	e.failed = true
}

// hearSource may run after input but before the editor's next build. A
// change already in its buffer is local work too, even before debounce.
func (d *tspDocState) hearSource(text string) {
	e := &d.edit
	if text == e.said {
		return
	}
	if i := slices.Index(e.sent, text); i >= 0 {
		e.said = text
		e.sent = slices.Delete(e.sent, 0, i+1)
		return
	}
	d.captureDraft()
	local := d.unsettled()
	e.said = text
	if text == d.source {
		return
	}
	e.cancelTimer()
	if local {
		e.other = &text
		return
	}
	d.takeSource(text)
}

// The editor uses byte offsets into LF-normalised text. Its remote
// edits map selections, folds and the undo stack past the changed range.
func (d *tspDocState) takeSource(text string) {
	e := &d.edit
	if e.st != nil && text != d.source {
		b := e.st.Buffer
		if e.active {
			b.EditRemote(tspDocSplice(tspDocLF(d.source), tspDocLF(text)))
			// EditRemote follows the old buffer's line ending on insert.
			// A document-wide conversion from the program is not an undo.
			ending := tspDocEnding(text)
			e.mixedRemote = ending == ""
			if !e.mixedRemote && (b.LineEnding() != ending || b.MixedLineEndings()) {
				b.SetLineEnding(ending)
			}
		} else {
			b.Reset(text)
			e.mixedRemote = false
		}
		e.version = b.Version()
	}
	d.source = text
}

// tspDocEnding returns "" for mixed endings.
func tspDocEnding(s string) string {
	cr := strings.Count(s, "\r")
	if cr == 0 {
		return "\n"
	}
	lf := strings.Count(s, "\n")
	if lf == 0 {
		return "\r"
	}
	if cr == lf && cr == strings.Count(s, "\r\n") {
		return "\r\n"
	}
	return ""
}

func tspDocLF(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func tspDocSplice(old, text string) editor.Edit {
	start := 0
	for start < len(old) && start < len(text) && old[start] == text[start] {
		start++
	}
	for start > 0 && start < len(old) && !utf8.RuneStart(old[start]) {
		start--
	}
	end, next := len(old), len(text)
	for end > start && next > start && old[end-1] == text[next-1] {
		end--
		next--
	}
	for end < len(old) && !utf8.RuneStart(old[end]) {
		end++
		next++
	}
	return editor.Edit{Start: start, End: end, Text: text[start:next]}
}

// tspDocRaw maps a buffer offset back to the source, counting each
// CRLF as one byte in the buffer.
func tspDocRaw(s string, off int) int {
	for i := 0; i < off; {
		j := strings.Index(s[i:], "\r\n")
		if j < 0 || i+j >= off {
			break
		}
		off++
		i += j + 2
	}
	return off
}

func (d *tspDocState) captureDraft() bool {
	e := &d.edit
	if e.st == nil {
		return false
	}
	b := e.st.Buffer
	version := b.Version()
	if e.version == version {
		return false
	}
	e.version = version
	var text string
	if b.LineEnding() == "\n" && !b.MixedLineEndings() {
		text = b.String()
	} else {
		var s strings.Builder
		s.Grow(b.Len() + b.LineCount() - 1)
		b.WriteTo(&s)
		text = s.String()
	}
	// A remote splice may have introduced mixed endings that the editor
	// cannot set individually. Preserve the original ones outside the edit.
	if e.mixedRemote {
		change := tspDocSplice(tspDocLF(d.source), tspDocLF(text))
		before := d.source[:tspDocRaw(d.source, change.Start)]
		after := d.source[tspDocRaw(d.source, change.End):]
		insert := text[tspDocRaw(text, change.Start):tspDocRaw(text, change.Start+len(change.Text))]
		text = before + insert + after
	}
	d.source = text
	return true
}

func (e *tspDocEdit) input(ev ui.InputEvent) bool {
	if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
		e.escape = true
		return true
	}
	return false
}

func (a *App) tspDocEnter(c *ui.Context, p *Pane, sf *rex.Surface, d *tspDocState, caret int) {
	e := &d.edit
	if e.active || d.node.Props["edit"] != true || sf.Closed || sf.NoListen {
		return
	}
	if e.st == nil {
		b := editor.NewBuffer(d.source)
		b.SetLanguage(editor.LanguageFor("document.md"))
		e.st = &editor.State{
			Buffer: b, Label: "Markdown source", SoftWrap: true, LineNumbers: editor.LineNumbersOff,
			NoFolding: true, NoIndentGuides: true, NoScrollPastEnd: true, OnInput: e.input,
		}
		e.version = b.Version()
	}
	e.active, e.focus, e.escape = true, true, false
	e.anchorY = -1
	if scroll := c.Resolve(d.scroll.Handle); scroll.Valid() {
		if _, y, over := scroll.PointerPosition(); over {
			e.anchorY = y
		}
	}
	caret = min(max(caret, 0), len(d.source))
	caret -= strings.Count(d.source[:caret], "\r\n")
	e.st.Select(caret, caret)
	a.tspDispatch(p, sf, d.node, map[string]any{"ev": "editing", "on": true})
	a.tspResized(p, sf, d.node.ID)
	c.Invalidate()
}

func (a *App) tspDocEditor(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, d *tspDocState) {
	e := &d.edit
	st, look := e.st, a.tspLook()
	st.Font.Family, st.Font.Size = look.mono, look.monoSize
	if (st.Font.Features != "") != (len(look.monoFeatures) != 0) {
		st.Font.Features = strings.Join(look.monoFeatures, ",")
	}
	st.LineHeight = look.lineHeight
	v := editor.View(c.Key("source"), st).Grow(1).FillWidth().MinHeight(0)
	// A window shortcut can claim Escape before OnInput. Register it
	// here too, at the innermost member of the focus chain.
	if v.Shortcut(0, ui.KeyEscape) {
		e.escape = true
	}
	if e.focus {
		e.focus = false
		v.Focus(ui.FocusOptions{PreventScroll: true})
	} else if e.escape || v.FocusLeft() || v.PressedOutside() {
		if e.escape && v.FocusWithin() {
			a.focusReq = p
		}
		a.tspDocExit(p, sf, d)
		c.Invalidate()
		return
	}
	// Keep the clicked line under the pointer once the editor has its
	// first layout. The reader's own scroll stays untouched throughout.
	if e.anchorY >= 0 && st.ViewportHeight() > 0 {
		if r, ok := st.Rect(st.Cursor()); ok {
			st.SetScrollY(st.ScrollY() + float64(r.Y+r.H/2-e.anchorY))
		}
		e.anchorY = -1
	}
	if d.captureDraft() {
		a.tspDocDelay(p, sf, d)
	}
}

func (a *App) tspDocDelay(p *Pane, sf *rex.Surface, d *tspDocState) {
	e := &d.edit
	e.cancelTimer()
	if e.failed || e.other != nil || d.source == e.base() {
		return
	}
	key := tspViewKey{sf.ID, sf.Image, d.node.ID}
	ticket, stream := e.ticket, p.stream
	e.timer = time.AfterFunc(300*time.Millisecond, func() {
		a.update(func() {
			if ticket != e.ticket || !e.active || p.stream != stream || p.tspDocs[key] != d || !p.tspLive(key, d.node) {
				return
			}
			e.timer = nil
			if d.node.Props["edit"] != true {
				return
			}
			// A surface update or input may have landed before the redraw.
			d.hearSource(workStr(d.node, "text"))
			if d.captureDraft() {
				a.tspDocDelay(p, sf, d)
				return
			}
			a.tspDocFlush(p, sf, d)
		})
	})
}

func (a *App) tspDocFlush(p *Pane, sf *rex.Surface, d *tspDocState) {
	e := &d.edit
	e.cancelTimer()
	d.captureDraft()
	if e.failed || e.other != nil || d.source == e.base() {
		return
	}
	if len(e.sent) == tspMaxSent {
		e.sent = slices.Delete(e.sent, 0, 1)
	}
	e.sent = append(e.sent, d.source)
	a.tspDispatch(p, sf, d.node, map[string]any{"ev": "change", "text": d.source})
}

func (a *App) tspDocExit(p *Pane, sf *rex.Surface, d *tspDocState) {
	e := &d.edit
	if !e.active {
		return
	}
	e.active = false
	a.tspDocFlush(p, sf, d)
	a.tspDispatch(p, sf, d.node, map[string]any{"ev": "editing", "on": false})
	a.tspResized(p, sf, d.node.ID)
}

// Keep the program text available for comparison even if a delayed echo
// has since replaced it in the mirror. Neither choice approves a plan.
func (a *App) tspDocConflict(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, d *tspDocState) {
	e := &d.edit
	if e.other == nil && !e.failed {
		return
	}
	text, message := e.said, "The program did not get the edit. Your draft is still here."
	if e.other != nil {
		text, message = *e.other, "The document changed while you were editing. Program version:"
	}
	ui.Column(c.Key("conflict")).FillWidth().Shrink(0).Gap(4).Padding(6).Background(k.hover).Children(func() {
		ui.Text(c, message).FontSize(a.tspText(12)).TextColor(k.attention)
		if e.other != nil {
			ui.Scroll(c).FillWidth().MaxHeight(84).Children(func() {
				ui.Text(c, text).Selectable().FontSize(a.tspText(12)).TextColor(k.text)
			})
		}
		ui.Row(c).Gap(6).Children(func() {
			keep := ui.Button(c, "Send draft").Clicked()
			take := ui.Button(c, "Use program version").Clicked()
			if !keep && !take {
				return
			}
			d.captureDraft()
			failed := e.failed
			e.failed, e.other = false, nil
			if take {
				d.takeSource(text)
			}
			// A competing update can supersede a sent change without ever
			// echoing it. An explicit choice must still send that version.
			if d.source != e.said && e.base() == d.source {
				d.unsent(d.source)
			}
			a.tspDocFlush(p, sf, d)
			if failed {
				a.tspDispatch(p, sf, d.node, map[string]any{"ev": "editing", "on": e.active})
			}
			a.tspResized(p, sf, d.node.ID)
			c.Invalidate()
		})
	})
}
