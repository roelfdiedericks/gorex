package main

import (
	"encoding/json"
	"fmt"
	"iter"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"gorex/internal/rex"
)

// tspDiffPatches accepts the wire's numbered hunks, a unified patch (also
// without file headers), or just its marked lines. Never show only the
// part that parsed: a partial change can be mistaken for the whole edit.
func tspDiffPatches(n *rex.TSPNode) ([]editor.FilePatch, bool) {
	hunks, ok := n.Props["hunks"].([]any)
	if !ok && n.Props["hunks"] != nil {
		return nil, false
	}
	if len(hunks) > 0 {
		file := editor.FilePatch{Hunks: make([]editor.PatchHunk, len(hunks))}
		for i, raw := range hunks {
			item, _ := raw.(map[string]any)
			old, a := item["oldStart"].(float64)
			nw, b := item["newStart"].(float64)
			lines, _ := item["lines"].([]any)
			if !a || !b || float64(int(old)) != old || float64(int(nw)) != nw || len(lines) == 0 {
				return nil, false
			}
			h := &file.Hunks[i]
			h.OldStart, h.NewStart = int(old), int(nw)
			h.Lines = make([]string, len(lines))
			for j, value := range lines {
				h.Lines[j], _ = value.(string)
			}
			if !tspDiffCount(h) {
				return nil, false
			}
		}
		return []editor.FilePatch{file}, true
	}

	text, _ := n.Props["text"].(string)
	// Don't let the newline ending the last row stand in for a missing
	// context line: ParsePatch accepts blank lines with the space stripped.
	text = strings.TrimSuffix(text, "\n")
	files, err := editor.ParsePatch(text)
	if err != nil || text == "" {
		return nil, false
	}
	if len(files) == 0 {
		if strings.HasPrefix(text, "--- ") || strings.HasPrefix(text, "+++ ") {
			return nil, false
		}
		h := editor.PatchHunk{OldStart: 1, NewStart: 1, Lines: strings.Split(text, "\n")}
		if !tspDiffCount(&h) {
			return nil, false
		}
		return []editor.FilePatch{{Hunks: []editor.PatchHunk{h}}}, true
	}
	// ParsePatch also reads patches embedded in mail, ignoring everything
	// outside the hunks. Account for *all* rows here, including extra
	// changes beyond a header's counts and an unfinished next header.
	for _, file := range files {
		if file.Binary || len(file.Hunks) == 0 {
			return nil, false
		}
		for i, h := range file.Hunks {
			for !strings.HasPrefix(text, "@@ ") {
				line, rest, _ := strings.Cut(text, "\n")
				if i != 0 || !tspDiffFileHeader(line) {
					return nil, false
				}
				if strings.HasPrefix(line, "--- ") {
					if !strings.HasPrefix(rest, "+++ ") {
						return nil, false
					}
					_, rest, _ = strings.Cut(rest, "\n")
				}
				text = rest
			}
			_, text, _ = strings.Cut(text, "\n")
			old, nw := h.OldLines, h.NewLines
			if !tspDiffCount(&h) || old != h.OldLines || nw != h.NewLines {
				return nil, false
			}
			for range h.Lines {
				_, text, _ = strings.Cut(text, "\n")
			}
		}
	}
	if text != "" {
		return nil, false
	}
	return files, true
}

func tspDiffFileHeader(line string) bool {
	for _, prefix := range []string{"--- ", "diff --git ", "index ", "new file mode ", "deleted file mode ", "old mode ", "new mode ",
		"rename from ", "rename to ", "copy from ", "copy to ", "similarity index ", "dissimilarity index "} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// A note about the previous row belongs to the patch but not to either
// file's line count. Zero is a start only on an empty side (new/deleted).
func tspDiffCount(h *editor.PatchHunk) bool {
	h.OldLines, h.NewLines = 0, 0
	for i, line := range h.Lines {
		if line == "" || strings.Contains(line, "\n") {
			return false
		}
		switch line[0] {
		case ' ':
			h.OldLines++
			h.NewLines++
		case '-':
			h.OldLines++
		case '+':
			h.NewLines++
		case '\\':
			if i == 0 || h.Lines[i-1][0] == '\\' || strings.TrimSuffix(line, "\r") != `\ No newline at end of file` {
				return false
			}
		default:
			return false
		}
	}
	valid := func(start, count int) bool {
		return (start > 0 || start == 0 && count == 0) && start <= math.MaxInt-count
	}
	return len(h.Lines) > 0 && valid(h.OldStart, h.OldLines) && valid(h.NewStart, h.NewLines)
}

type tspDiffView struct {
	node      *rex.TSPNode
	seen, rev uint64
	text      string
	hunks     any
	path      string
	lang      string
	fallback  string
	files     []*tspDiffFile
	parked    []*tspDiffFile // last viewers during an incomplete stream frame
	width     float32
	height    float32
}

type tspDiffFile struct {
	patch editor.FilePatch
	diff  editor.DiffState
	file  int // regions of a sparse file share its layout decision
	// The room one side needs unwrapped, for this font and text system.
	need       float32
	generation uint64
	refit      bool
	checked    bool
	language   *editor.Language
	pairs      *tspDiffPairs
}

// The patch viewer attaches a separator to the next line on each side.
// A wholly empty side, or an insertion/deletion ending the preceding
// hunk, leaves that header and the filler competing for the same line.
// Break there rather than cover the change or invent a line of context.
func tspDiffRegions(patch editor.FilePatch) iter.Seq[editor.FilePatch] {
	return func(yield func(editor.FilePatch) bool) {
		start := 0
		for i := 1; i < len(patch.Hunks); i++ {
			h := patch.Hunks[i]
			if h.OldLines != 0 && h.NewLines != 0 && !tspDiffOneSidedEnd(patch.Hunks[i-1]) {
				continue
			}
			part := patch
			part.Hunks = patch.Hunks[start:i]
			if !yield(part) {
				return
			}
			start = i
		}
		patch.Hunks = patch.Hunks[start:]
		yield(patch)
	}
}

func tspDiffOneSidedEnd(h editor.PatchHunk) bool {
	var side byte
	for i := len(h.Lines) - 1; i >= 0; i-- {
		switch ch := h.Lines[i][0]; ch {
		case '\\':
		case ' ':
			return side != 0
		default:
			if side != 0 && side != ch {
				return false
			}
			side = ch
		}
	}
	return side != 0
}

// A growing last addition can keep the actual buffers, and with them the
// selection and horizontal scroll. Hunk starts, headers and syntax restarts
// must stay put. EditRemote compares the lines again; if it would pair them
// differently from the patch (e.g. repeated lines), use SetPatch instead.
func (f *tspDiffFile) extend(next editor.FilePatch) bool {
	i := len(next.Hunks) - 1
	if len(f.patch.Hunks) != i+1 || !reflect.DeepEqual(f.patch.Hunks[:i], next.Hunks[:i]) {
		return false
	}
	a, b := f.patch.Hunks[i], next.Hunks[i]
	if a.OldStart != b.OldStart || a.NewStart != b.NewStart || a.Section != b.Section || a.NewLines > b.NewLines {
		return false
	}
	// The program may keep context after the addition.
	j, k := len(a.Lines)-1, len(b.Lines)-1
	for j >= 0 && k >= 0 && a.Lines[j][0] == ' ' && a.Lines[j] == b.Lines[k] {
		j--
		k--
	}
	if j < 0 || k < j || a.Lines[j][0] != '+' || !slices.Equal(a.Lines[:j], b.Lines[:j]) {
		return false
	}
	tail, ok := strings.CutPrefix(b.Lines[j], a.Lines[j])
	if !ok || strings.ContainsRune(a.Lines[j], '\r') || strings.ContainsRune(tail, '\r') {
		return false
	}
	if k > j {
		var text strings.Builder
		text.WriteString(tail)
		for _, line := range b.Lines[j+1 : k+1] {
			if line[0] != '+' || strings.ContainsRune(line, '\r') {
				return false
			}
			text.WriteByte('\n')
			text.WriteString(line[1:])
		}
		tail = text.String()
	}
	d := &f.diff
	want := d.Hunks()
	last := &want[len(want)-1]
	at := d.New.Snapshot().LineEnd(last.NewEnd - 1)
	last.NewEnd += k - j
	d.New.EditRemote(editor.Edit{Start: at, End: at, Text: tail})
	return slices.Equal(d.Hunks(), want)
}

func (f *tspDiffFile) setPatch(patch editor.FilePatch) {
	if reflect.DeepEqual(f.patch, patch) {
		return
	}
	if !f.extend(patch) {
		f.diff.SetPatch(patch)
		f.diff.SetSelectedLines(editor.DiffLineRange{}, false)
	}
	f.patch, f.need, f.refit = patch, 0, true
	f.checked, f.pairs, f.diff.Theme = false, nil, nil
}

// A sparse hunk gaining its second side can merge two regions. Match the
// others by file and first source locations, not their positions in the UI.
type tspDiffRegionKey struct {
	oldName, newName string
	old, nw          int
}

func tspDiffRegionID(p editor.FilePatch) tspDiffRegionKey {
	h := p.Hunks[0]
	return tspDiffRegionKey{p.OldName, p.NewName, h.OldStart, h.NewStart}
}

// A set op replaces a prop's value. Changing stream, mode, wrap, or an
// unrelated prop leaves the parsed patch, buffers, tokens and scroll alone.
func (v *tspDiffView) update(n *rex.TSPNode) {
	fresh := v.node != n
	if fresh {
		*v = tspDiffView{node: n}
	} else if v.rev == n.Rev {
		return
	}
	v.rev = n.Rev
	text, _ := n.Props["text"].(string)
	hunks := n.Props["hunks"]
	path, _ := n.Props["path"].(string)
	lang, _ := n.Props["lang"].(string)
	source := fresh || text != v.text || !reflect.DeepEqual(hunks, v.hunks)
	if source {
		v.text, v.hunks, v.fallback = text, hunks, ""
		patches, ok := tspDiffPatches(n)
		if !ok {
			if n.Props["stream"] != true {
				v.parked = nil
			} else if len(v.files) > 0 {
				v.parked = v.files
			}
			v.files, v.fallback, v.height = nil, text, 0
			rows, array := hunks.([]any)
			if text == "" && hunks != nil && (!array || len(rows) > 0) {
				data, _ := json.Marshal(hunks)
				v.fallback = string(data)
			}
			return
		}
		old := v.files
		if old == nil {
			old = v.parked
		}
		v.parked = nil
		byID := make(map[tspDiffRegionKey]*tspDiffFile, len(old))
		if path == v.path || path == "" || v.path == "" {
			for _, f := range old {
				byID[tspDiffRegionID(f.patch)] = f
			}
		}
		files := make([]*tspDiffFile, 0, len(patches))
		for file, patch := range patches {
			tspDiffLabels(patch, len(patches) > 1)
			for region := range tspDiffRegions(patch) {
				id := tspDiffRegionID(region)
				f := byID[id]
				if f == nil {
					f = &tspDiffFile{}
				} else {
					delete(byID, id)
				}
				f.setPatch(region)
				f.file = file
				files = append(files, f)
			}
		}
		v.files = files
	} else if n.Props["stream"] != true {
		v.parked = nil
	}
	if source || path != v.path || lang != v.lang {
		v.path, v.lang = path, lang
		for _, f := range v.files {
			name := path
			if name == "" {
				name = f.patch.NewName
				if name == "" {
					name = f.patch.OldName
				}
			}
			var language *editor.Language
			if lang != "" {
				language = editor.LanguageNamed(lang)
			} else {
				language = editor.LanguageFor(name)
			}
			if f.language != language || f.diff.Theme == nil {
				f.language, f.diff.Theme = language, nil
				f.diff.Old.SetLanguage(language)
				f.diff.New.SetLanguage(language)
			}
			tab := 4
			if language != nil && language.TabSize > 0 {
				tab = min(language.TabSize, 16)
			}
			if f.diff.TabSize != tab {
				f.diff.TabSize, f.need = tab, 0
			}
		}
	}
}

// SetPatch makes each separator's Header from the ranges and Section.
// Put the display label in the private patch, never in the mirrored props.
func tspDiffLabels(patch editor.FilePatch, multiple bool) {
	end := 0
	for i := range patch.Hunks {
		h := &patch.Hunks[i]
		label := ""
		if i == 0 {
			if multiple {
				label = patch.NewName
				if label == "" {
					label = patch.OldName
				}
			}
			if label == "" && h.Section == "" {
				start := h.NewStart
				if h.NewLines == 0 {
					start = h.OldStart
				}
				label = fmt.Sprintf("Line %d", start)
			}
		} else if gap := h.OldStart - end; gap > 0 {
			label = "⋯ 1 unchanged line"
			if gap > 1 {
				label = fmt.Sprintf("⋯ %d unchanged lines", gap)
			}
		} else {
			label = "⋯"
		}
		if h.Section != "" {
			if label != "" {
				label += "   "
			}
			label += h.Section
		}
		h.Section = label
		end = h.OldStart + h.OldLines
	}
}

func tspDiffSeparator(c *ui.Context, sep ui.Element, s *editor.DiffSeparator) {
	_, s.Header, _ = strings.Cut(s.Header, " @@ ")
	sep.Label(s.Header)
	editor.DefaultSeparator(c, sep, s)
}

// A unified patch can supply its own file headings in place of section
// nodes. Only its filename is a link, never a hunk's trailing context.
func (a *App) tspPatchHeader(p *Pane, patch editor.FilePatch) func(*ui.Context, ui.Element, *editor.DiffSeparator) {
	path := tspToolPath(patch.NewName)
	if path == "" {
		return tspDiffSeparator
	}
	return func(c *ui.Context, sep ui.Element, s *editor.DiffSeparator) {
		_, label, _ := strings.Cut(s.Header, " @@ ")
		if label != patch.Hunks[0].Section {
			tspDiffSeparator(c, sep, s)
			return
		}
		k, font := colorsOf(c), s.Font()
		sep.Padding(4).Children(func() {
			ui.Row(c).Grow(1).AlignItems(ui.Center).Padding(0, c.Theme().Space(1.5)).Radius(6).Background(k.hover).Children(func() {
				text := func(s string) ui.Element {
					return ui.Text(c, s).Font(font.Family).FontSize(font.Size - 1).SingleLine().Shrink(1).MinWidth(0)
				}
				a.tspFileText(text(patch.NewName), k, p, path, func() *lineMarks { return patchMarks(patch.Hunks) })
				if rest := strings.TrimPrefix(label, patch.NewName); rest != "" {
					text(rest).TextColor(k.textMuted)
				}
			})
		})
	}
}

// Match DiffView's gutter (at least three digits, the change bar and
// padding) and its tab stops in rune columns. Only measure when auto can
// actually split. Resizing then compares widths, without reshaping text.
func (f *tspDiffFile) sideWidth(c *ui.Context) float32 {
	gen := c.TextSystem().Generation()
	if f.need != 0 && f.generation == gen {
		return f.need
	}
	d := &f.diff
	span := ui.Span{Text: "0", Font: d.Font.Family, Size: d.Font.Size}
	digit, _ := c.MeasureText(0, span)
	digits := max(3, len(strconv.Itoa(max(d.Old.LineCount(), d.New.LineCount()))))
	gutter := float32(math.Ceil(float64((float32(digits)+1.5)*digit + 10)))
	var widest float32
	for _, h := range f.patch.Hunks {
		for _, line := range h.Lines {
			if line[0] == '\\' {
				continue
			}
			span.Text = strings.TrimSuffix(line[1:], "\r")
			if strings.Contains(span.Text, "\t") {
				var expanded strings.Builder
				expanded.Grow(len(span.Text))
				col := 0
				for _, r := range span.Text {
					if r != '\t' {
						expanded.WriteRune(r)
						col++
						continue
					}
					spaces := 1
					if col < 256 { // editor's maxTabColumn
						spaces = d.TabSize - col%d.TabSize
					}
					expanded.WriteString("                "[:spaces])
					col += spaces
				}
				span.Text = expanded.String()
			}
			w, _ := c.MeasureText(0, span)
			widest = max(widest, w)
		}
	}
	f.generation = gen
	f.need = gutter + 8 + float32(math.Ceil(float64(widest)))
	return f.need
}

func (f *tspDiffFile) layout(c *ui.Context, n *rex.TSPNode, width float32, unified bool) editor.DiffLayout {
	switch n.Props["mode"] {
	case "split":
		return editor.DiffSplit
	case "unified":
		return editor.DiffUnified
	}
	if width <= 1 || unified || n.Props["stream"] == true {
		return editor.DiffUnified
	}
	share := float32(0.5)
	if pct := f.diff.SplitPercent; pct > 0 {
		share = min(pct, 100-pct) / 100
	}
	need := f.sideWidth(c)
	if !f.diff.Wrap {
		need += 10 // scroll track when sharing the horizontal offset
	}
	if (width-1)*share >= need {
		return editor.DiffSplit
	}
	return editor.DiffUnified
}

func (a *App) tspDiffBlock(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if p.tspDiffs == nil {
		p.tspDiffs = make(map[tspViewKey]*tspDiffView)
	}
	v := p.tspDiffs[id]
	if v == nil {
		v = &tspDiffView{}
		p.tspDiffs[id] = v
	}
	revised := v.node != n || v.rev != n.Rev
	v.update(n)
	v.seen = a.drawn
	block := ui.Column(key).FillWidth()
	if len(v.files) == 0 && v.fallback == "" {
		return block.Height(0)
	}
	block.Radius(6).Background(k.bgLow).Border(1, k.cardBorder).Clip()
	font := a.editorFont()
	if len(v.files) == 0 {
		return block.Children(func() {
			ui.ScrollHorizontal(c).FillWidth().Padding(6, 10).Children(func() {
				a.selectable(ui.Text(c, v.fallback).Font(font.Family).FontSize(font.Size).TextColor(k.text).PreserveSpaces().NoWrap())
			})
		})
	}
	// LayoutBounds can be absent on re-entry after culling. Keep the
	// last measured width across that gap and across source revisions.
	width := block.LayoutBounds().W
	if width <= 0 {
		width = v.width
	}
	auto := n.Props["mode"] != "split" && n.Props["mode"] != "unified" &&
		n.Props["stream"] != true && a.eff.Editor.DiffLayout != "unified"
	services := c.Services()
	block.Draw(func(_ *ui.Painter, r ui.Rect) {
		v.width = r.W
		if auto && r.W != width {
			services.Invalidate()
		}
	})
	inline := editor.DiffInlineWordAlt
	switch a.eff.Editor.DiffInline {
	case "characters":
		inline = editor.DiffInlineChar
	case "off":
		inline = editor.DiffInlineNone
	}
	var height float32
	block.Children(func() {
		var layout editor.DiffLayout
		for i, f := range v.files {
			if i == 0 || v.files[i-1].file != f.file {
				layout = editor.DiffSplit
				for _, part := range v.files[i:] {
					if part.file != f.file {
						break
					}
					d := &part.diff
					if d.Font.Family != font.Family || d.Font.Size != font.Size {
						d.Font, part.need, part.refit = font, 0, true
					}
					if wrap := n.Props["wrap"] != false; wrap != d.Wrap {
						d.Wrap, part.refit = wrap, true
					}
					if layout == editor.DiffSplit {
						layout = part.layout(c, n, width-2, a.eff.Editor.DiffLayout == "unified")
					}
				}
			}
			d := &f.diff
			if revised {
				d.RenderSeparator = tspDiffSeparator
				if v.files[len(v.files)-1].file > 0 && (i == 0 || v.files[i-1].file != f.file) {
					d.RenderSeparator = a.tspPatchHeader(p, f.patch)
				}
			}
			if d.Layout != layout {
				d.Layout, f.refit = layout, true
			}
			f.highlight(c.Theme(), inline)
			height += f.draw(c.Key(f))
		}
	})
	// A new revision already makes the enclosing item remeasure. Only
	// a later local reflow can leave a stale measurement for that revision.
	if !revised && height != v.height {
		a.tspResized(p, sf, n.ID)
		c.Invalidate()
	}
	v.height = height
	return block
}

func (f *tspDiffFile) draw(c *ui.Context) float32 {
	d := &f.diff
	// MyGo detaches the two scroll offsets in FitContent. For an
	// unwrapped split, fit once and keep that exact content height on
	// subsequent frames, when the editors share horizontal scrolling.
	shared := !d.Wrap && d.Layout == editor.DiffSplit
	d.FitContent = !shared || f.refit
	el := editor.DiffView(c, d).FillWidth()
	height := float32(d.LineTop(editor.DiffNew, d.New.LineCount()))
	if !d.FitContent {
		el.Height(height)
	} else if shared {
		c.Invalidate()
	}
	f.refit = false
	return height
}
