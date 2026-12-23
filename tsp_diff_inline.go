package main

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// DiffView uses the same offset to place rows and highlight words. Where
// that would move a row, let it lay out the unshifted lines and mark the
// changed words in the buffers' syntax instead. Keep its actual text,
// numbering, wrap, selection and scroll on both sides.
type tspDiffPairs struct {
	hunks []editor.DiffHunk
	mode  editor.DiffInline
	theme ui.Theme
	old   map[int][]editor.Range
	new   map[int][]editor.Range
}

func (f *tspDiffFile) highlight(theme *ui.Theme, mode editor.DiffInline) {
	d := &f.diff
	d.Inline = mode
	if d.Layout != editor.DiffSplit || mode == editor.DiffInlineNone {
		if d.Theme != nil {
			d.Old.SetLanguage(f.language)
			d.New.SetLanguage(f.language)
			d.Theme = nil
		}
		return
	}
	// MyGo can offset the shorter side of an unequal replacement to
	// match similar lines. Decide before the first fit, not by observing
	// the displaced rows and moving them back on the following frame.
	if !f.checked {
		f.checked = true
		hunks := d.Hunks()
		for _, h := range hunks {
			old, nw := h.OldEnd-h.OldStart, h.NewEnd-h.NewStart
			if old > 0 && nw > 0 && old != nw {
				f.pairs = &tspDiffPairs{hunks: hunks}
				break
			}
		}
	}
	p := f.pairs
	if p == nil {
		return
	}
	d.Inline = editor.DiffInlineNone
	if d.Theme == nil || p.mode != mode {
		if p.mode != mode {
			p.mode, p.old, p.new = mode, nil, nil
		}
		d.Old.SetLanguage(f.markedLanguage(true))
		d.New.SetLanguage(f.markedLanguage(false))
	}
	if d.Theme == nil || p.theme != *theme {
		p.theme = *theme
		d.Theme = editor.DefaultTheme(theme)
		d.Theme.Tokens[editor.TokenDeleted].Bold = true
		d.Theme.Tokens[editor.TokenInserted].Bold = true
	}
}

// Only visible pairs need comparing. Cache both answers, including an
// unchanged pair, until the patch or the inline preference changes.
func (f *tspDiffFile) marks(old bool, line int) []editor.Range {
	p := f.pairs
	side := p.new
	if old {
		side = p.old
	}
	if ranges, ok := side[line]; ok {
		return ranges
	}
	i := sort.Search(len(p.hunks), func(i int) bool {
		h := p.hunks[i]
		if old {
			return h.OldEnd > line
		}
		return h.NewEnd > line
	})
	if i == len(p.hunks) {
		return nil
	}
	h := p.hunks[i]
	row := line - h.NewStart
	if old {
		row = line - h.OldStart
	}
	if row < 0 || row >= min(h.OldEnd-h.OldStart, h.NewEnd-h.NewStart) {
		return nil // context or unpaired surplus
	}
	if p.old == nil {
		p.old, p.new = make(map[int][]editor.Range), make(map[int][]editor.Range)
	}
	a, b := h.OldStart+row, h.NewStart+row
	p.old[a], p.new[b] = tspDiffEmphasis(f.diff.Old.Line(a), f.diff.New.Line(b), p.mode)
	if old {
		return p.old[a]
	}
	return p.new[b]
}

// Compare one token per line through MyGo's public line diff. The final
// newline on every token makes the last token equal wherever it occurs.
// Offsets still address the original UTF-8 line, including its whitespace.
func tspDiffEmphasis(a, b string, mode editor.DiffInline) ([]editor.Range, []editor.Range) {
	if a == b || len(a) > 1000 || len(b) > 1000 || strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return nil, nil
	}
	tokens := func(s string) (*editor.Buffer, []int) {
		var text strings.Builder
		var offsets []int
		word, space := false, false
		for i, r := range s {
			w, sp := r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r), unicode.IsSpace(r)
			join := word && w || space && sp
			if mode == editor.DiffInlineChar {
				join = unicode.IsMark(r) || r == '\u200d'
			}
			if i == 0 || !join {
				if i != 0 {
					text.WriteByte('\n')
				}
				offsets = append(offsets, i)
			}
			text.WriteRune(r)
			word, space = w, sp
		}
		text.WriteByte('\n')
		return editor.NewBuffer(text.String()), append(offsets, len(s))
	}
	left, x := tokens(a)
	right, y := tokens(b)
	comparison := editor.DiffState{Old: left, New: right}
	add := func(rs []editor.Range, text string, start, end int) []editor.Range {
		if start == end {
			return rs
		}
		if n := len(rs); n > 0 {
			gap := text[rs[n-1].End:start]
			if strings.TrimSpace(gap) == "" || mode == editor.DiffInlineWordAlt && utf8.RuneCountInString(gap) == 1 {
				rs[n-1].End = end
				return rs
			}
		}
		return append(rs, editor.Range{Start: start, End: end})
	}
	var old, nw []editor.Range
	for _, h := range comparison.Hunks() {
		old = add(old, a, x[h.OldStart], x[h.OldEnd])
		nw = add(nw, b, y[h.NewStart], y[h.NewEnd])
	}
	return old, nw
}

// The source grammar still sees the whole line, including changed text
// that can start a string or comment continuing onto later lines.
func (f *tspDiffFile) markedLanguage(old bool) *editor.Language {
	var lang editor.Language
	if f.language != nil {
		lang = *f.language
	}
	base := lang.Highlighter
	lang.Highlighter = func(text editor.Snapshot, invalidate func()) editor.Highlighter {
		var syntax editor.Highlighter
		if base != nil {
			syntax = base(text, invalidate)
		} else {
			tok := lang.Tokenizer
			if tok == nil {
				tok = editor.TokenizerFunc(func(_ string, state uint64, dst []editor.Token) ([]editor.Token, uint64) { return dst, state })
			}
			syntax = editor.NewTokenHighlighter(tok, text)
		}
		return &tspDiffHighlighter{Highlighter: syntax, file: f, old: old}
	}
	return &lang
}

type tspDiffHighlighter struct {
	editor.Highlighter
	file    *tspDiffFile
	old     bool
	scratch []editor.Token
}

func (h *tspDiffHighlighter) Tokens(i int, text string, dst []editor.Token) ([]editor.Token, bool) {
	marks := h.file.marks(h.old, i)
	if len(marks) == 0 {
		return h.Highlighter.Tokens(i, text, dst)
	}
	var ready bool
	h.scratch, ready = h.Highlighter.Tokens(i, text, h.scratch[:0])
	kind := editor.TokenInserted
	if h.old {
		kind = editor.TokenDeleted
	}
	pos, tokens := 0, h.scratch
	plain := func(end int) {
		for pos < end {
			for len(tokens) > 0 && tokens[0].End <= pos {
				tokens = tokens[1:]
			}
			t := editor.Token{Kind: editor.TokenText, End: end}
			if len(tokens) > 0 {
				t.Kind, t.End = tokens[0].Kind, min(end, tokens[0].End)
			}
			dst = append(dst, t)
			pos = t.End
		}
	}
	for _, r := range marks {
		plain(r.Start)
		dst = append(dst, editor.Token{Kind: kind, End: r.End})
		pos = r.End
	}
	plain(len(text))
	return dst, ready
}
