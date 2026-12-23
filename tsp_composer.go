package main

import (
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A paste is for the exact draft the user saw and the program that drew
// it. Keep the local selection intact while its deletion is in flight;
// after handoff keep just that draft, never a copy of the clipboard.
type tspPaste struct {
	key     tspViewKey
	field   *tspField
	term    *terminal.Terminal
	clip    string
	version uint64

	until         time.Time
	draft         string
	anchor, caret int // native runes, with direction
	want          tspSent
	editing       bool // sent the selection deletion or caret move
	handed        bool // called Paste, never call it again for this request
	offered       bool // mode 5522: the terminal will report a result
}

const tspPasteWait = 3 * time.Second

func (p *Pane) sweepTSPPaste() {
	q := p.tspPaste
	if q == nil {
		return
	}
	f := q.field
	if p.term != q.term || closed(q.term.Done()) || p.stream != f.stream || p.fields[q.key] != f || !p.tspLive(q.key, f.node) ||
		f.node.Props["hidden"] == true || f.node.Props["readonly"] == true || p.tspSheetOpen() {
		p.tspPaste = nil
	}
}

// The outbox also calls this synchronously at saturation. Record the edit
// before dispatch, and never advance a paste or Enter past a lost edit.
func (p *Pane) tspFieldFailed(b tspBatch) {
	f := p.fields[b.key]
	if f == nil || f.node != b.node || f.stream != b.stream {
		return
	}
	for _, ev := range b.events {
		if ev["ev"] == "edit" {
			f.sent, f.press, f.failed = nil, nil, true
			if q := p.tspPaste; q != nil && q.field == f {
				p.tspPaste = nil
			}
			return
		}
	}
}

// An echo and the local completion of its write arrive independently.
// Require both: a queued edit might still be refused or dropped.
func (q *tspPaste) waiting(p *Pane) bool {
	if len(q.field.sent) != 0 {
		return true
	}
	for _, b := range p.tspOut.queue {
		if b.node == q.field.node && b.key == q.key && b.stream == q.field.stream && b.events[0]["ev"] == "edit" {
			return true
		}
	}
	return false
}

func (a *App) tspAdvancePaste(c *ui.Context, p *Pane, sf *rex.Surface, q *tspPaste) {
	f := q.field
	if q.handed {
		// A bracketed paste has no terminal status. Its reply (or new
		// input) supersedes the backup. An offered paste has its own
		// timeout and refusal notification in the terminal.
		if f.text != q.want.text || f.saidAt != q.want.at || q.version != f.version {
			p.tspPaste = nil
		} else if !c.Now().Before(q.until) {
			a.tspCancelPaste(p, q)
		}
		return
	}
	if q.until.IsZero() {
		q.until = c.Now().Add(tspPasteWait)
		q.draft, q.anchor, q.caret = f.text, f.anchorRunes, f.caretRunes
		q.want.text, q.want.at = f.base()
	}
	if f.failed || q.version != f.version || q.draft != f.text || q.anchor != f.anchorRunes || q.caret != f.caretRunes ||
		!c.Now().Before(q.until) {
		a.tspCancelPaste(p, q)
		return
	}
	if q.waiting(p) {
		c.After(q.until.Sub(c.Now()))
		return
	}
	if f.said != q.want.text || f.saidAt != q.want.at || !q.editing && q.draft != f.said {
		a.tspCancelPaste(p, q)
		return
	}
	// Let any typing settle first. In particular, deleting just-typed
	// text can return to the original text and cursor. That original
	// frame cannot acknowledge a deletion we haven't sent yet.
	if !q.editing && !f.modal() {
		start, end := min(q.anchor, q.caret), max(q.anchor, q.caret)
		lo := runeByte(q.draft, start)
		from := utf16Len(q.draft[:lo])
		if start != end || from != f.saidAt {
			hi := lo + runeByte(q.draft[lo:], end-start)
			to := from + utf16Len(q.draft[lo:hi])
			q.want = tspSent{text: q.draft[:lo] + q.draft[hi:], at: from}
			q.editing = true
			f.send(q.want.text, from)
			a.tspDispatch(p, sf, f.node, map[string]any{"ev": "edit", "from": from, "to": to,
				"text": "", "cursor": from, "len": to + utf16Len(q.draft[hi:])})
			c.After(q.until.Sub(c.Now()))
			return
		}
	}
	p.pasteText, q.handed = true, true
	q.term.Paste(q.clip)
	q.clip = ""
	if !q.editing {
		p.tspPaste = nil
		return
	}
	f.text = q.want.text
	f.anchorRunes, f.caretRunes, f.place = min(q.anchor, q.caret), min(q.anchor, q.caret), true
	c.Invalidate()
	// The terminal reports an untaken offer after five seconds.
	q.until = c.Now().Add(6 * time.Second)
	c.After(q.until.Sub(c.Now()))
}

// Restore only the local widget. Never send a compensating edit: it
// could overwrite a newer draft in another window. The next explicit
// change is computed against what the program actually has.
func (q *tspPaste) restore() {
	f := q.field
	f.text, f.anchorRunes, f.caretRunes = q.draft, q.anchor, q.caret
	f.place, f.failed = true, q.draft != f.said || len(f.sent) != 0
}

func (a *App) tspCancelPaste(p *Pane, q *tspPaste) {
	p.tspPaste = nil
	q.clip = ""
	notice := ui.Toast{Title: "Could not confirm the paste position", Type: "error"}
	if q.handed {
		notice.Title = "The program did not confirm the paste"
	}
	if q.editing && q.draft != q.want.text {
		if q.field.text == q.draft {
			q.field.sent = nil
			q.field.failed = true
		} else {
			notice.Action = "Restore draft"
			notice.OnAction = func() {
				if p.fields[q.key] == q.field && p.stream == q.field.stream && p.tspLive(q.key, q.field.node) && !q.field.modal() {
					q.restore()
				}
			}
		}
	}
	a.toast(notice)
}

func (a *App) tspPasteStatus(p *Pane, status terminal.PasteStatus) {
	q := p.tspPaste
	if q == nil || !q.handed || q.term != p.term || q.field.stream != p.stream || !p.tspLive(q.key, q.field.node) {
		return
	}
	switch status {
	case terminal.PasteOffered:
		q.offered = true
	case terminal.PasteSent:
		p.tspPaste = nil
	case terminal.PasteNotTaken, terminal.PasteNoText:
		p.tspPaste = nil
		if f := q.field; p.fields[q.key] == f && f.text == q.want.text && f.saidAt == q.want.at && f.version == q.version {
			q.restore()
		}
	}
}
