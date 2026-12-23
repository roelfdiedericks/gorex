package main

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// tspDocAnchor returns source bytes, not rendered characters. utf16ToRunes
// rounds a split surrogate up, so verify that the offset was a boundary.
func tspDocAnchor(text, quote string, at int) (start, end int, ok bool) {
	if quote == "" {
		return 0, 0, false
	}
	if at >= 0 && at <= len(text) {
		if i := utf16ToRunes(text, at); i >= 0 {
			b := runeByte(text, i)
			if strings.HasPrefix(text[b:], quote) && utf16Len(text[:b]) == at {
				return b, b + len(quote), true
			}
		}
	}
	if b := strings.Index(text, quote); b >= 0 {
		return b, b + len(quote), true
	}
	return 0, 0, false
}

type tspDocNote struct {
	id, quote, text string // only a new local note has no id
	at              int    // UTF-16; -1 if unspecified
}

type tspDocCard struct {
	tspDocNote
	span        tspDocRange
	top, height float32
}

type tspDocNotes struct {
	rev    uint64
	source string
	valid  bool
	cards  []tspDocCard
	marks  []tspDocMark

	active string
	reveal bool
	// Only one mutation at a time: an insertion has no wire identity
	// until the program assigns one. A removal waits with empty text.
	draft, waiting *tspDocNote
	focus, submit  bool
	sel            tspDocRange
	offerAt        time.Time
}

func (d *tspDocState) notesPending() bool {
	return d.notes.draft != nil || d.notes.waiting != nil
}

func (d *tspDocState) stopNotes() {
	// Context.After only requests a frame; there's no callback holding a
	// document or sending to the surface after it's gone.
	d.notes = tspDocNotes{}
}

func (d *tspDocState) notesFailed() {
	s := &d.notes
	if w := s.waiting; w != nil {
		s.waiting, s.valid = nil, false
		if w.text != "" {
			s.draft, s.active, s.focus = w, w.id, true
		}
	}
}

// hear rebuilds the quote ranges only when the source, comments or local
// draft changed. Keep the program's cards immutable while an edit is out.
func (s *tspDocNotes) hear(d *tspDocState) {
	if s.valid && s.rev == d.node.Rev && s.source == d.source {
		return
	}
	if s.source != d.source {
		s.sel, s.offerAt = tspDocRange{}, time.Time{}
	}
	s.rev, s.source, s.valid = d.node.Rev, d.source, true
	if d.node.Props["comment"] != true {
		s.draft, s.waiting, s.focus, s.submit = nil, nil, false, false
		s.sel, s.offerAt = tspDocRange{}, time.Time{}
	}
	// A new note can duplicate an existing quote and even its text. Only
	// an id absent before the send can acknowledge the new card.
	type prior struct {
		height float32
		seen   bool
	}
	ids := make(map[string]prior, len(s.cards))
	for _, card := range s.cards {
		ids[card.id] = prior{height: card.height}
	}
	clear(s.cards)
	s.cards = s.cards[:0]
	add := func(note tspDocNote, height float32) {
		start, end, _ := tspDocAnchor(d.source, note.quote, note.at)
		s.cards = append(s.cards, tspDocCard{tspDocNote: note, span: tspDocRange{start, end}, height: height})
	}
	comments, _ := d.node.Props["comments"].([]any)
	for _, item := range comments {
		m, _ := item.(map[string]any)
		id, _ := m["id"].(string)
		quote, q := m["quote"].(string)
		text, t := m["note"].(string)
		old, known := ids[id]
		if id == "" || old.seen || !q || !t {
			continue
		}
		old.seen = true
		ids[id] = old
		at := -1
		if v, ok := m["at"].(float64); ok && v >= 0 && v == float64(int(v)) {
			at = int(v)
		}
		if w := s.waiting; w != nil && w.text != "" && text == w.text {
			switch {
			case id == w.id:
				s.waiting = nil
			case w.id == "" && !known && quote == w.quote && (at < 0 || at == w.at):
				if s.active == "" {
					s.active = id
				}
				s.waiting = nil
			}
		}
		add(tspDocNote{id, quote, text, at}, old.height)
	}
	if !ids[s.active].seen {
		s.active, s.reveal = "", false
	}
	if w := s.waiting; w != nil && w.id != "" && !ids[w.id].seen {
		s.waiting = nil // removed, here or by another window
	}
	if n := s.draft; n != nil && n.id != "" && !ids[n.id].seen {
		s.draft, s.focus, s.submit = nil, false, false
	}
	local := s.draft
	if local == nil {
		local = s.waiting
	}
	if local != nil && local.id == "" {
		add(*local, ids[""].height)
	}
	// Empty spans are orphans, including when a real quote starts at 0.
	slices.SortStableFunc(s.cards, func(a, b tspDocCard) int {
		if a.span.end == 0 || b.span.end == 0 {
			return a.span.end - b.span.end
		}
		return a.span.start - b.span.start
	})
}

// One mark per card (including empty orphan ranges), then optionally a
// geometry-only mark so the reader can locate the selection's first line.
func (d *tspDocState) noteMarks() []tspDocMark {
	s := &d.notes
	s.hear(d)
	s.marks = s.marks[:0]
	for _, card := range s.cards {
		s.marks = append(s.marks, tspDocMark{tspDocRange: card.span, y: -1, active: card.id == s.active})
	}
	if !s.offerAt.IsZero() {
		s.marks = append(s.marks, tspDocMark{tspDocRange: s.sel, y: -1, bubble: true})
	}
	return s.marks
}

func (d *tspDocState) activateNote(index int) {
	s := &d.notes
	if index >= 0 && index < len(s.cards) && s.draft == nil {
		s.active, s.reveal = s.cards[index].id, true
	}
}

// Pack up from the active quote and down after it. If the first card
// would cross the top, the downward pass pushes the stack back in bounds.
func tspDocPlaceCards(cards []tspDocCard, active int, gap float32) {
	for i := active - 1; i >= 0; i-- {
		cards[i].top = min(cards[i].top, cards[i+1].top-gap-cards[i].height)
	}
	var next float32
	for i := range cards {
		cards[i].top = max(next, cards[i].top)
		next = cards[i].top + cards[i].height + gap
	}
}

// A still selection offers a comment without taking any width from the
// reader. Keep the offered range through the button's own pointer press.
func (a *App) tspDocOffer(c *ui.Context, k *colors, d *tspDocState, sel tspDocRange, marks []tspDocMark, margin float32) {
	s := &d.notes
	if !s.offerAt.IsZero() && !c.Now().Before(s.offerAt) && len(marks) > len(s.cards) {
		y := marks[len(s.cards)].y
		if y < d.scroll.Y+a.tspText(34) {
			y = max(y, d.scroll.Y) + a.tspText(23)
		} else {
			y -= a.tspText(34)
		}
		b := floatingPanel(c, k, ui.ButtonBase(c.Key("offer-comment")), true).Absolute().Right(margin+6).Top(y).
			Padding(5, 10).KeepFocus().Label("Comment").Border(1, c.Theme().Accent)
		b.Children(func() { ui.Text(c, "Comment").FontSize(a.tspText(12)).TextColor(c.Theme().Accent) })
		if b.Clicked() {
			r := s.sel
			s.draft = &tspDocNote{quote: d.source[r.start:r.end], at: utf16Len(d.source[:r.start])}
			s.active, s.focus, s.valid, s.offerAt = "", true, false, time.Time{}
			return
		}
		if b.Pressed() {
			return
		}
		if s.sel != sel {
			c.Invalidate() // remove the old offer even if selection just collapsed
		}
	}
	if s.sel != sel {
		s.sel, s.offerAt = sel, time.Time{}
		if sel.start >= 0 && sel.start < sel.end && sel.end <= len(d.source) {
			s.offerAt = c.Now().Add(300 * time.Millisecond)
		}
	}
	if left := s.offerAt.Sub(c.Now()); left > 0 {
		c.After(left)
	}
}

// The caller builds the reader and these cards in the same scroll. Use
// flow margins rather than absolute cards: a stack taller than the text
// extends the scroll range, and a changed height never overlaps a sibling.
func (a *App) tspDocCards(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, d *tspDocState, sel tspDocRange, marks []tspDocMark, narrow bool) {
	s := &d.notes
	live := !sf.Closed && !sf.NoListen && d.node.Props["comment"] == true
	var margin float32
	if !narrow && len(s.cards) > 0 {
		margin = min(270, max(200, a.tspText(226)))
	}
	if live && !d.notesPending() {
		a.tspDocOffer(c, k, d, sel, marks, margin)
	} else {
		s.offerAt = time.Time{}
	}
	if len(s.cards) > 0 {
		gap := a.tspGap(8)
		column := ui.Column(c.Key("notes")).Shrink(0)
		if narrow {
			column.FillWidth().MarginTop(gap).Gap(gap)
		} else {
			column.Width(margin).Padding(0, 0, 0, 12)
			active := -1
			for i := range s.cards {
				s.cards[i].top = max(0, marks[i].y)
				if s.cards[i].id == s.active {
					active = i
				}
			}
			tspDocPlaceCards(s.cards, active, gap)
		}
		column.Children(func() {
			var end float32
			for i := range s.cards {
				card := &s.cards[i]
				box := ui.Column(c.Key(card.id)).Shrink(0).FillWidth().Gap(5).Padding(8, 10).
					Background(k.card).Border(1, k.panelBorder).Radius(8).Clip()
				if !narrow {
					box.MarginTop(max(0, card.top-end))
					end = card.top + card.height
				}
				if h := box.LayoutBounds().H; h != card.height || h == 0 {
					card.height = h
					c.Invalidate()
				}
				if card.id == s.active {
					box.BorderColor(c.Theme().Accent)
					if s.reveal || live && s.focus {
						box.ScrollIntoView()
						s.reveal = false
						c.Invalidate()
					}
				}
				box.Children(func() { a.tspDocCard(c, k, p, sf, d, card, live) })
				if box.Clicked() && s.draft == nil && s.active != card.id {
					d.activateNote(i)
					c.Invalidate()
				}
			}
		})
	}
	if !s.valid {
		a.tspResized(p, sf, d.node.ID)
		c.Invalidate()
	}
}

func (a *App) tspDocCard(c *ui.Context, k *colors, p *Pane, sf *rex.Surface, d *tspDocState, card *tspDocCard, live bool) {
	s := &d.notes
	if card.span.end == 0 {
		ui.Text(c, "Quote not found").FontSize(a.tspText(11)).TextColor(k.textMuted).Italic()
	}
	if card.quote != "" {
		ui.Text(c, card.quote).FillWidth().FontSize(a.tspText(12)).TextColor(k.textMuted).MaxLines(2).Ellipsis("…")
	}
	button := func(label string) bool {
		return textButton(c.Key(label), k, label).KeepFocus().Clicked()
	}
	if n := s.draft; live && n != nil && n.id == card.id {
		input := ui.TextArea(c.Key(n), &n.text).Label("Comment text").Placeholder("Add a comment").
			FillWidth().Lines(2, 8).FontSize(a.tspText(13)).TextColor(k.text)
		if s.focus {
			at := utf8.RuneCountInString(n.text)
			input.Focus().SetTextSelection(at, at)
			s.focus = false
		}
		input.OnTextKey(func(key ui.TextKey) bool {
			if key.Key != ui.KeyEnter || key.Mods != 0 || s.draft != n {
				return false // Shift+Enter belongs to the text area.
			}
			n.text, s.submit = key.Text(), true
			return true
		})
		cancel := input.Shortcut(0, ui.KeyEscape)
		ui.Row(c).FillWidth().Wrap().Justify(ui.End).Gap(4).Children(func() {
			if button("Cancel") {
				cancel = true
			}
			if button("Save") {
				s.submit = true
			}
		})
		if !cancel && !s.submit {
			if input.Changed() {
				a.tspResized(p, sf, d.node.ID)
			}
			return
		}
		s.draft, s.submit, s.valid = nil, false, false
		a.focusReq = p
		n.text = strings.TrimSpace(n.text)
		if cancel || n.text == "" || n.id != "" && n.text == card.text {
			return
		}
		ev := map[string]any{"ev": "comment", "note": n.text}
		if n.id == "" {
			ev["quote"], ev["at"] = n.quote, n.at
		} else {
			ev["comment"] = n.id
		}
		s.waiting = n
		a.tspDispatch(p, sf, d.node, ev)
		return
	}
	text, status := card.text, ""
	if w := s.waiting; w != nil && w.id == card.id {
		if w.text == "" {
			status = "Removing…"
		} else {
			text, status = w.text, "Saving…"
		}
	}
	body := ui.Text(c.Key("note"), text).FillWidth().FontSize(a.tspText(13)).TextColor(k.text)
	if status != "" {
		body.Opacity(0.7)
		ui.Text(c, status).FontSize(a.tspText(11)).TextColor(k.textMuted)
	}
	if !live || d.notesPending() {
		return
	}
	edit := body.Cursor(ui.CursorPointer).Clicked()
	ui.Row(c).FillWidth().Wrap().Justify(ui.End).Gap(4).Children(func() {
		if button("Edit") {
			edit = true
		}
		if button("Remove") {
			s.waiting, s.valid = &tspDocNote{id: card.id}, false
			a.tspDispatch(p, sf, d.node, map[string]any{"ev": "uncomment", "comment": card.id})
		}
	})
	if edit && s.waiting == nil {
		n := card.tspDocNote
		s.draft, s.active, s.focus, s.valid = &n, n.id, true, false
	}
}
