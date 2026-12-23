package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

const (
	tspJSONInlineLimit = 60
	tspJSONPreviewMax  = 100
	tspJSONLineMax     = 2000
	tspJSONDepthMax    = 64
	tspJSONRowMax      = 20_000
)

// Folds belong to an instance of the node, not to a particular revision of
// its value. A missing override follows the program's open depth.
type tspJSONView struct {
	node  *rex.TSPNode
	rev   uint64
	rows  []tspJSONRow
	folds map[string]bool
	dirty bool
	list  ui.ListState
}

func (v *tspJSONView) update(n *rex.TSPNode) {
	if v.node != n {
		*v = tspJSONView{node: n}
	} else if v.rows != nil && v.rev == n.Rev && !v.dirty {
		return
	}
	value := n.Props["value"]
	if v.rev != n.Rev {
		tspJSONPrune(value, v.folds)
	}
	open, _ := n.Props["open"].(float64)
	v.rows = tspJSONRows(value, int(min(open, tspJSONDepthMax)), v.folds)
	v.rev, v.dirty = n.Rev, false
}

func (a *App) tspJSON(c, key *ui.Context, k *colors, p *Pane, sf *rex.Surface, n *rex.TSPNode) ui.Element {
	id := tspViewKey{sf.ID, sf.Image, n.ID}
	if p.tspJSONViews == nil {
		p.tspJSONViews = make(map[tspViewKey]*tspJSONView)
	}
	v := p.tspJSONViews[id]
	if v == nil {
		v = &tspJSONView{}
		p.tspJSONViews[id] = v
	}
	v.update(n)
	size, look := a.tspText(13), a.tspLook()
	muted, _ := a.spanColor(k, "muted")
	draw := func(c *ui.Context, r tspJSONRow) {
		// Keep an empty line in a multiline string visible, too.
		row := ui.Row(c.Key(r.path)).FillWidth().MinHeight(size + 4).Gap(4).
			Padding(1, 0, 1, float32(r.depth*16)).AlignItems(ui.Center)
		if r.fold {
			row.Cursor(ui.CursorPointer).Unselectable().Label(r.key + r.text)
			if row.Hovered() {
				row.Background(k.hover)
			}
		}
		row.Children(func() {
			if r.fold {
				chevron := ui.Icon(c, icon("chevron-down")).Size(12, 12).TextColor(muted).Shrink(0)
				if !r.open {
					chevron.Rotate(-90)
				}
			} else {
				ui.Box(c).Width(12).Shrink(0)
			}
			ink := k.text
			if r.class == "dim" {
				ink, _ = a.spanColor(k, "dim")
			} else if r.class != "" {
				ink = a.syntaxColor(k, r.class)
			}
			label := ui.RichText(c,
				ui.Span{Text: r.key, Color: muted, Font: look.mono, Size: size},
				ui.Span{Text: r.text, Color: ink, Font: look.mono, Size: size},
			).FontFeatures(look.monoFeatures...).MinWidth(0).Grow(1)
			if !r.fold {
				a.selectable(label)
			}
		})
		if r.fold && row.Clicked() {
			if v.folds == nil {
				v.folds = make(map[string]bool)
			}
			v.folds[r.path] = !r.open
			v.dirty = true
			a.tspResized(p, sf, n.ID)
			c.Invalidate()
		}
	}
	if len(v.rows) > 20 {
		list := ui.List(key, &v.list, len(v.rows)).FillWidth().Height(a.tspText(360)).MinHeight(0).Shrink(1)
		list.ItemKey(func(i int) any { return v.rows[i].path }).Rows(func(r ui.ListRow) {
			draw(r.Context, v.rows[r.Index])
		})
		return list
	}
	return ui.Column(key).Gap(2).FillWidth().Children(func() {
		for _, r := range v.rows {
			draw(c, r)
		}
	})
}

// A value's path is its JSON pointer. The suffixes ~2 (line), ~3 (cut),
// ~4 (range) and ~5 (packed row) cannot occur in an escaped pointer.
var tspJSONEscape = strings.NewReplacer("~", "~0", "/", "~1")
var tspJSONUnescape = strings.NewReplacer("~0", "~", "~1", "/")

// Look up only paths the reader touched. A closed ancestor does not mean
// the folds inside it disappeared. Array ranges have no pointer component.
func tspJSONPrune(value any, folds map[string]bool) {
	var units map[string]int
	for path := range folds {
		pointer, bucket, isRange := strings.Cut(path, "~4")
		v := value
		if pointer != "" {
			for part := range strings.SplitSeq(pointer[1:], "/") {
				switch parent := v.(type) {
				case map[string]any:
					v = parent[tspJSONUnescape.Replace(part)]
				case []any:
					i, err := strconv.Atoi(part)
					v = nil
					if err == nil && i >= 0 && i < len(parent) && strconv.Itoa(i) == part {
						v = parent[i]
					}
				default:
					v = nil
				}
				if v == nil {
					break
				}
			}
		}
		switch x := v.(type) {
		case []any:
			if !isRange {
				continue
			}
			// A range exists only if its parent span still splits at
			// this power of ten. A shorter or newly packed array may
			// contain the same index but no longer have that range.
			size, first, _ := strings.Cut(bucket, ".")
			step, _ := strconv.Atoi(size)
			start, _ := strconv.Atoi(first)
			if start >= len(x) {
				break
			}
			span := step * 10
			count := min(span, len(x)-start/span*span)
			if count <= step || count <= 50 {
				break
			}
			if units == nil {
				units = make(map[string]int)
			}
			if units[pointer] == 0 {
				units[pointer], _ = tspJSONPack(x)
			}
			if count > 50*units[pointer] {
				continue
			}
		case map[string]any:
			if !isRange {
				continue
			}
		case string:
			if !isRange && strings.Contains(x, "\n") {
				continue
			}
		}
		delete(folds, path)
	}
}

type tspJSONRow struct {
	path, key, text, class string
	depth                  int
	fold, open             bool
}

type tspJSONBuilder struct {
	rows    []tspJSONRow
	folds   map[string]bool
	open    int
	omitted int
}

// Only visit the entries of open containers. A root has no enclosing
// disclosure, so its entries (or the root itself when empty) start at 0.
func tspJSONRows(value any, open int, folds map[string]bool) []tspJSONRow {
	b := tspJSONBuilder{open: open, folds: folds}
	if tspJSONCount(value) > 0 {
		b.entries(value, "", 0, 0)
	} else {
		b.entry(value, "", "", 0, 0)
	}
	if b.omitted > 0 {
		// Reserve the last visible row for the count only on overflow.
		b.rows[len(b.rows)-1] = tspJSONMore("", 0, b.omitted+1)
	}
	return b.rows
}

func tspJSONCount(value any) int {
	switch v := value.(type) {
	case []any:
		return len(v)
	case map[string]any:
		return len(v)
	}
	return 0
}

func tspJSONMore(path string, depth, count int) tspJSONRow {
	return tspJSONRow{path: path + "~3", depth: depth, text: fmt.Sprintf("… %d more", count), class: "dim"}
}

func (b *tspJSONBuilder) full(left int) bool {
	if len(b.rows) < tspJSONRowMax {
		return false
	}
	b.omitted += left
	return true
}

func (b *tspJSONBuilder) branch(r tspJSONRow, initial bool) bool {
	r.fold, r.open = true, initial
	if open, ok := b.folds[r.path]; ok {
		r.open = open
	}
	b.rows = append(b.rows, r)
	return r.open
}

func (b *tspJSONBuilder) entries(value any, path string, depth, level int) {
	count := tspJSONCount(value)
	if b.full(count) {
		return
	}
	if depth >= tspJSONDepthMax {
		b.rows = append(b.rows, tspJSONMore(path, depth, count))
		return
	}
	switch v := value.(type) {
	case map[string]any:
		for i, key := range slices.Sorted(maps.Keys(v)) {
			if b.full(len(v) - i) {
				break
			}
			b.entry(v[key], path+"/"+tspJSONEscape.Replace(key), tspJSONKey(key, tspJSONLineMax)+": ", depth, level)
		}
	case []any:
		unit, width := tspJSONPack(v)
		a := tspJSONArray{v, path, unit, width, len(strconv.Itoa(len(v) - 1)), level}
		b.array(a, 0, len(v), depth)
	}
}

func (b *tspJSONBuilder) entry(value any, path, key string, depth, level int) {
	r := tspJSONRow{path: path, key: key, depth: depth}
	switch v := value.(type) {
	case map[string]any, []any:
		if text, ok := tspJSONInline(v, tspJSONInlineLimit); ok {
			r.text = text
			break
		}
		r.text = tspJSONPreview(v, 0, true)
		if b.branch(r, level < b.open) {
			b.entries(v, path, depth+1, level+1)
		}
		return
	case string:
		first, _, multi := strings.Cut(v, "\n")
		if !multi {
			r.text, r.class = tspJSONQuote(v, tspJSONLineMax), "str"
			break
		}
		lines := 1 + strings.Count(v, "\n")
		note := fmt.Sprintf(" %d lines", lines)
		first = strings.TrimRight(first, "\r")
		r.text = tspJSONQuote(tspJSONClip(first, tspJSONPreviewMax)+"…", tspJSONPreviewMax-len(note)) + note
		r.class = "str"
		if !b.branch(r, false) || b.full(lines) {
			return
		}
		if depth+1 >= tspJSONDepthMax {
			b.rows = append(b.rows, tspJSONMore(path, depth+1, lines))
			return
		}
		i := 0
		for line := range strings.SplitSeq(v, "\n") {
			if b.full(lines - i) {
				break
			}
			b.rows = append(b.rows, tspJSONRow{path: path + "~2" + strconv.Itoa(i), depth: depth + 1,
				text: tspJSONClip(strings.TrimRight(line, "\r"), tspJSONLineMax), class: "str"})
			i++
		}
		return
	default:
		r.text, r.class = tspJSONScalar(v)
	}
	b.rows = append(b.rows, r)
}

// Ranges indent their contents without changing the program's open level
// or the indices in their pointers. Compute the packing once per array.
type tspJSONArray struct {
	items                      []any
	path                       string
	unit, width, digits, level int
}

func (b *tspJSONBuilder) array(a tspJSONArray, lo, hi, depth int) {
	if b.full(hi - lo) {
		return
	}
	if depth >= tspJSONDepthMax {
		b.rows = append(b.rows, tspJSONMore(a.path+"~4"+strconv.Itoa(lo), depth, hi-lo))
		return
	}
	if hi-lo > 50*a.unit {
		step := 10
		for (hi-lo-1)/step >= 10 {
			step *= 10
		}
		from := len(strconv.Itoa(lo + (hi-lo-1)/step*step))
		to := len(strconv.Itoa(hi - 1))
		for i := lo; i < hi && !b.full(hi-i); i += step {
			end := min(i+step, hi)
			r := tspJSONRow{path: fmt.Sprintf("%s~4%d.%d", a.path, step, i), depth: depth,
				key:  fmt.Sprintf("%*d‥%-*d  ", from, i, to, end-1),
				text: tspJSONPreview(a.items[i:end], i, false)}
			if b.branch(r, false) {
				b.array(a, i, end, depth+1)
			}
		}
		return
	}
	for i := lo; i < hi && !b.full(hi-i); i += a.unit {
		index := fmt.Sprintf("%*d", a.digits, i)
		if a.unit == 1 {
			b.entry(a.items[i], a.path+"/"+strconv.Itoa(i), index+": ", depth, a.level)
			continue
		}
		r := tspJSONRow{path: a.path + "~5" + strconv.Itoa(i), key: index + "  ", depth: depth}
		var line strings.Builder
		items := a.items[i:min(i+a.unit, hi)]
		for j, item := range items {
			if a.unit == 50 {
				if j > 0 && j%10 == 0 {
					line.WriteByte(' ')
				}
				if item == true {
					line.WriteRune('■')
				} else {
					line.WriteRune('□')
				}
				r.class = "kw"
				continue
			}
			if j > 0 {
				line.WriteByte(' ')
			}
			text, class := tspJSONScalar(item)
			if class == "num" {
				fmt.Fprintf(&line, "%*s", a.width, text)
			} else if j+1 < len(items) {
				fmt.Fprintf(&line, "%-*s", a.width, text)
			} else {
				line.WriteString(text)
			}
		}
		r.text = line.String()
		b.rows = append(b.rows, r)
	}
}

// Return the items per row and the widest packed scalar. Keep no per-cell
// strings for the hundreds of thousands of values behind closed ranges.
func tspJSONPack(items []any) (int, int) {
	if len(items) <= 10 {
		return 1, 0
	}
	widest, flags := 0, true
	for _, item := range items {
		switch x := item.(type) {
		case []any, map[string]any:
			return 1, 0
		case bool:
			widest = max(widest, len(strconv.FormatBool(x)))
			continue
		case float64:
			var buf [32]byte
			widest = max(widest, len(tspJSONNumber(buf[:0], x)))
		case string:
			if len(x) > 4*12 || strings.Contains(x, "\n") {
				return 1, 0
			}
			widest = max(widest, utf8.RuneCountInString(tspJSONQuote(x, tspJSONLineMax)))
		default:
			text, _ := tspJSONScalar(item)
			widest = max(widest, utf8.RuneCountInString(text))
		}
		flags = false
		if widest > 14 {
			return 1, 0
		}
	}
	switch {
	case flags:
		return 50, 0
	case widest <= 6:
		return 10, widest
	default:
		return 5, widest
	}
}

// Match JSON's decimal notation for ordinary numbers, including large
// integers that FormatFloat's 'g' would turn into exponent notation.
func tspJSONNumber(dst []byte, n float64) []byte {
	abs := n
	if abs < 0 {
		abs = -abs
	}
	if abs >= 1e21 || (abs != 0 && abs < 1e-6) {
		return strconv.AppendFloat(dst, n, 'e', -1, 64)
	}
	return strconv.AppendFloat(dst, n, 'f', -1, 64)
}

func tspJSONScalar(value any) (string, string) {
	switch v := value.(type) {
	case nil:
		return "null", "kw"
	case bool:
		return strconv.FormatBool(v), "kw"
	case string:
		return tspJSONQuote(v, tspJSONLineMax), "str"
	case float64:
		var buf [32]byte
		return string(tspJSONNumber(buf[:0], v)), "num"
	default:
		return fmt.Sprint(v), "num"
	}
}

func tspJSONClip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	last, n := 0, 0
	for i := range s {
		if n == limit {
			return s[:last] + "…"
		}
		last, n = i, n+1
	}
	return s
}

// Quote only a bounded string, never a whole value. Keep the closing quote
// and don't cut a JSON escape in half when escaping used up the budget.
func tspJSONQuote(s string, limit int) string {
	s = tspJSONClip(s, limit-2)
	quoted, _ := json.Marshal(s)
	if len(quoted) <= limit || utf8.RuneCount(quoted) <= limit {
		return string(quoted)
	}
	i, left := 1, limit-3
	for left > 0 {
		_, size := utf8.DecodeRune(quoted[i:])
		width := 1
		if quoted[i] == '\\' {
			width = 2
			if quoted[i+1] == 'u' {
				width = 6
			}
			if width > left {
				break
			}
			size = width
		}
		i, left = i+size, left-width
	}
	return string(quoted[:i]) + `…"`
}

func tspJSONKey(s string, limit int) string {
	s = tspJSONClip(s, limit)
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '$')
	}) < 0 {
		return s
	}
	return tspJSONQuote(s, limit)
}

// Every descent reserves both brackets. Reject a large container by its
// minimum possible width before sorting keys or touching any descendants.
func tspJSONInline(value any, limit int) (string, bool) {
	var line strings.Builder
	left := limit
	var write func(any) bool
	write = func(value any) bool {
		var open, close byte
		var keys []string
		switch v := value.(type) {
		case []any:
			if left < 2 || len(v) > left/3 {
				return false
			}
			open, close = '[', ']'
		case map[string]any:
			if left < 2 || len(v) > left/6 {
				return false
			}
			open, close = '{', '}'
			keys = slices.Sorted(maps.Keys(v))
		default:
			if s, ok := v.(string); ok && (len(s) > left*4 || strings.Contains(s, "\n")) {
				return false
			}
			text, _ := tspJSONScalar(v)
			left -= utf8.RuneCountInString(text)
			if left < 0 {
				return false
			}
			line.WriteString(text)
			return true
		}
		line.WriteByte(open)
		left -= 2
		for i := range tspJSONCount(value) {
			if i > 0 {
				line.WriteString(", ")
				left -= 2
			}
			var item any
			if open == '{' {
				key := tspJSONKey(keys[i], limit+1)
				left -= utf8.RuneCountInString(key) + 2
				line.WriteString(key)
				line.WriteString(": ")
				item = value.(map[string]any)[keys[i]]
			} else {
				item = value.([]any)[i]
			}
			if left <= 0 || !write(item) {
				return false
			}
		}
		line.WriteByte(close)
		return true
	}
	if !write(value) {
		return "", false
	}
	return line.String(), true
}

func tspJSONPreview(value any, base int, count bool) string {
	var line strings.Builder
	var keys []string
	var close byte
	switch v := value.(type) {
	case []any:
		if count {
			fmt.Fprintf(&line, "(%d) ", len(v))
		}
		if len(v) > 10 && tspJSONFlags(&line, v, base) {
			return tspJSONClip(line.String(), tspJSONPreviewMax)
		}
		line.WriteByte('[')
		close = ']'
	case map[string]any:
		// Only the first few sorted keys can make the preview. Don't
		// allocate a second copy of a closed object's entire key set.
		const maxKeys = tspJSONPreviewMax/6 + 1
		for k := range v {
			if len(keys) == maxKeys && k > keys[maxKeys-1] {
				continue
			}
			i, _ := slices.BinarySearch(keys, k)
			keys = slices.Insert(keys, i, k)
			keys = keys[:min(len(keys), maxKeys)]
		}
		line.WriteByte('{')
		close = '}'
	}
	for i := range tspJSONCount(value) {
		if line.Len() >= tspJSONPreviewMax && utf8.RuneCountInString(line.String()) >= tspJSONPreviewMax {
			break
		}
		if i > 0 {
			line.WriteString(", ")
		}
		var item any
		if close == '}' {
			line.WriteString(tspJSONKey(keys[i], tspJSONPreviewMax))
			line.WriteString(": ")
			item = value.(map[string]any)[keys[i]]
		} else {
			item = value.([]any)[i]
		}
		switch x := item.(type) {
		case []any, map[string]any:
			if text, ok := tspJSONInline(x, 20); ok {
				line.WriteString(text)
			} else if _, array := x.([]any); array {
				line.WriteString("[…]")
			} else {
				line.WriteString("{…}")
			}
		case string:
			line.WriteString(tspJSONQuote(x, 43))
		default:
			text, _ := tspJSONScalar(x)
			line.WriteString(text)
		}
	}
	return tspJSONClip(line.String(), tspJSONPreviewMax-1) + string(close)
}

// A boolean strip previews the counts and the runs of its rarer value.
func tspJSONFlags(line *strings.Builder, items []any, base int) bool {
	trues := 0
	for _, item := range items {
		flag, ok := item.(bool)
		if !ok {
			return false
		}
		if flag {
			trues++
		}
	}
	falses := len(items) - trues
	if trues > 0 {
		fmt.Fprintf(line, "%d true", trues)
	}
	if falses > 0 {
		if trues > 0 {
			line.WriteString(", ")
		}
		fmt.Fprintf(line, "%d false", falses)
	}
	if trues == 0 || falses == 0 {
		return true
	}
	rare := trues <= falses
	fmt.Fprintf(line, " · %t at", rare)
	for i := 0; i < len(items) && line.Len() < 3*tspJSONPreviewMax; i++ {
		if items[i] != rare {
			continue
		}
		first := i
		for i+1 < len(items) && items[i+1] == rare {
			i++
		}
		fmt.Fprintf(line, " %d", base+first)
		if i != first {
			fmt.Fprintf(line, "‥%d", base+i)
		}
	}
	return true
}
