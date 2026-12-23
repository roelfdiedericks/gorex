package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// A file as named by a tool, its section or one of its rows. Keep the
// source of the link: two sections can edit different files of the same
// name. Read their lines only when opening the file, never while drawing.
type tspToolFile struct {
	tool, node *rex.TSPNode
	label      string // the path as displayed, before any line selection
	path, href string
	span       int // the name in a row of spans
}

// Only for fields the protocol identifies as paths, not prose or commands.
// A selection belongs to the label, not the file; keep a Windows drive.
func tspToolPath(s string) string {
	if s == "" || strings.ContainsAny(s, "\x00\r\n…*?") || strings.Contains(s, "://") {
		return ""
	}
	start := 0
	if len(s) >= 3 && s[1] == ':' && (s[2] == '/' || s[2] == '\\') {
		start = 2
	}
	if i := strings.IndexByte(s[start:], ':'); i >= 0 {
		i += start
		sel := strings.TrimPrefix(s[i+1:], "raw:")
		if sel != "raw" && (sel == "" || strings.Trim(strings.TrimSuffix(sel, ":raw"), "0123456789-+,: ") != "") {
			return ""
		}
		s = s[:i]
	}
	if s == "" || s == "~" || strings.HasSuffix(s, "/") || strings.HasSuffix(s, `\`) || baseName(s) == "." || baseName(s) == ".." {
		return ""
	}
	if hostGOOS == "windows" {
		s = strings.ReplaceAll(s, "/", `\`)
	}
	return s
}

func (f tspToolFile) resolve(path string) tspToolFile {
	if f.href != "" {
		// In particular, never turn a web link or a virtual URI into a
		// relative path. A file href may resolve a corrected spelling.
		f.path = tspFileHref(f.href)
	} else {
		f.path = tspToolPath(path)
	}
	return f
}

// The code or diff carries the unshortened path. Only consult the
// immediate body of a single-file operation: an LSP call, for example,
// can list results in files other than its target.
func tspBodyPath(n *rex.TSPNode, fallback string) string {
	for _, ch := range n.Children {
		if ch.Kind == "diff" || ch.Kind == "code" {
			if path := workStr(ch, "path"); path != "" {
				return path
			}
		}
	}
	return fallback
}

func tspTargetFile(n *rex.TSPNode) tspToolFile {
	f := tspToolFile{node: n, tool: n, href: workStr(n, "href")}
	if f.href != "" {
		return f.resolve("")
	}
	if n.Props["targetKind"] != "path" {
		return tspToolFile{}
	}
	path := workText(n.Props["target"])
	switch workStr(n, "name") {
	case "edit", "ast_edit", "write", "read":
		path = tspBodyPath(n, path)
	}
	return f.resolve(path)
}

// FileSection and grouped Read put the path first, followed by +a −d or
// :lines. Neither the figures nor a Diagnostics section is a file link.
func tspSectionFile(n, tool *rex.TSPNode) tspToolFile {
	f := tspToolFile{tool: tool, node: n}
	role := workStr(n, "role")
	typed := role == "omp.tool.edit.file" || role == "omp.tool.ast_edit.file"
	if !typed && tool == nil {
		return tspToolFile{}
	}
	head, _ := n.Props["head"].([]any)
	if len(head) > 0 {
		first, _ := head[0].(map[string]any)
		if first["s"] != "path" && !typed {
			return tspToolFile{}
		}
		f.label, _ = first["t"].(string)
		f.href, _ = first["href"].(string)
	} else if typed {
		f.label = workStr(n, "head")
	}
	if f.label == "" {
		return tspToolFile{}
	}
	return f.resolve(tspBodyPath(n, f.label))
}

// FileRow's title can be an error message. Its first text has the
// directory, strong name and optional selection. A chip instead carries
// the full path on the row itself. Later text nodes are metadata.
func tspFileRow(row, tool *rex.TSPNode) tspToolFile {
	role := workStr(row, "role")
	for _, ch := range row.Children {
		if ch.Kind == "icon" && (ch.Props["name"] == "folder" || ch.Props["name"] == "trash") {
			break
		}
		if ch.Kind != "text" {
			continue
		}
		f := tspToolFile{node: ch, tool: tool}
		spans, _ := ch.Props["spans"].([]any)
		for i, raw := range spans {
			sp, _ := raw.(map[string]any)
			if sp["s"] == "strong" || sp["href"] != nil {
				f.span = i
				f.href, _ = sp["href"].(string)
				break
			}
		}
		switch role {
		case "omp.tool.chip":
			f.label = workStr(row, "title")
		case "omp.tool.file":
			// Read sends its selector as a separate muted span.
			if len(spans) > f.span+1 {
				spans = spans[:f.span+1]
			}
			f.label = tspPlain(spans, workStr(ch, "text"))
		case "omp.tool.diagnostic":
			// path:line:column. A bare line:column has no path.
			loc := tspPlain(spans, workStr(ch, "text"))
			i := strings.LastIndexByte(loc, ':')
			if i > 0 {
				if j := strings.LastIndexByte(loc[:i], ':'); j > 0 {
					f.label = loc[:j]
				}
			}
		}
		return f.resolve(f.label)
	}
	return tspToolFile{}
}

func (f tspToolFile) marks() *lineMarks {
	name := ""
	if f.tool != nil {
		name = workStr(f.tool, "name")
	}
	switch f.node.Kind {
	case "tool", "section":
		if m := toolLineMarks(f.node, f.path); m != nil {
			return m
		}
		if f.node.Kind == "section" {
			if m := textLineMarks(workText(f.node.Props["head"]), f.label, name); m != nil {
				return m
			}
		}
	case "text":
		text := tspPlain(f.node.Props["spans"], workStr(f.node, "text"))
		if loc, ok := strings.CutPrefix(text, f.label+":"); ok && name != "read" {
			line, _, _ := strings.Cut(loc, ":")
			if n, err := strconv.Atoi(line); err == nil && n > 0 {
				return &lineMarks{line: n - 1}
			}
		}
		if m := textLineMarks(text, f.label, name); m != nil {
			return m
		}
		if f.tool != nil {
			if m := tspResultLine(f.tool, f.node); m != nil {
				return m
			}
		}
	}
	if f.href != "" {
		return hrefLineMarks(f.href)
	}
	return nil
}

// Grep, Find and LSP group a file row with its numbered results. Prefer
// the first match over the context above it. Scope by row, not basename.
func tspResultLine(n, label *rex.TSPNode) *lineMarks {
	for i, ch := range n.Children {
		if ch.Kind == "col" {
			if m := tspResultLine(ch, label); m != nil {
				return m
			}
		}
		if ch.Props["role"] != "omp.tool.file" || i+1 >= len(n.Children) || !slices.Contains(ch.Children, label) {
			continue
		}
		code := n.Children[i+1]
		if code.Kind != "code" {
			return nil
		}
		line := code.Props["start"]
		if marks, _ := code.Props["marks"].([]any); len(marks) > 0 {
			m, _ := marks[0].(map[string]any)
			line = m["line"]
		} else if nums, _ := code.Props["nums"].([]any); len(nums) > 0 {
			line = nums[0]
		}
		if x, ok := tspCodeCount(line); ok && x > 0 {
			return &lineMarks{line: x - 1}
		}
	}
	return nil
}

// omp lists as many parent directories as it takes to disambiguate a
// name. Match whole path components, not positions: previews and listed
// reads arrive out of order. An ambiguous or still missing name stays
// ordinary text. The summary is never itself a path relative to the cwd.
type tspFileName struct {
	name string
	file tspToolFile
}

func tspSummaryFiles(tool *rex.TSPNode, text string) []tspFileName {
	names := make([]tspFileName, 0, strings.Count(text, ", ")+1)
	for name := range strings.SplitSeq(text, ", ") {
		names = append(names, tspFileName{name: name})
	}
	for _, n := range tool.Children {
		var f tspToolFile
		switch {
		case n.Kind == "section":
			f = tspSectionFile(n, tool)
		case n.Props["role"] == "omp.tool.file" || n.Props["role"] == "omp.tool.chip":
			f = tspFileRow(n, tool)
		default:
			continue
		}
		label := strings.ReplaceAll(f.label, `\`, "/")
		// For a/x.go and b/a/x.go only the longest matching name
		// belongs to the latter. An unresolved tie is not a link.
		best := -1
		for i, x := range names {
			if label == x.name || strings.HasSuffix(label, "/"+x.name) {
				if best < 0 || len(x.name) > len(names[best].name) {
					best = i
				}
			}
		}
		if best < 0 {
			continue
		}
		found := &names[best].file
		if found.node == nil {
			*found = f
		} else if !samePath(found.path, f.path) {
			found.path = ""
		}
	}
	return names
}

func (a *App) tspFileText(el ui.Element, k *colors, p *Pane, path string, marks func() *lineMarks) {
	el.TextColor(k.busy)
	if el.Hovered() {
		el.Underline()
	}
	a.fileLink(el, p, path, marks)
}

// The same target in a card and in its one-line Worked summary. Keep
// commas, counts and the rest of the disclosure outside the hit areas.
func (a *App) tspFileTarget(c *ui.Context, k *colors, p *Pane, n *rex.TSPNode, folded bool) (ui.Element, bool) {
	target := n.Props["target"]
	kind := workStr(n, "targetKind")
	file := tspTargetFile(n)
	text, _ := target.(string)
	var names []tspFileName
	if file.path == "" {
		if kind != "text" || text == "" || file.href != "" || len(n.Children) == 0 ||
			(n.Props["name"] != "read" && n.Props["name"] != "edit") {
			return ui.Element{}, false
		}
		names = tspSummaryFiles(n, text)
		if !slices.ContainsFunc(names, func(x tspFileName) bool { return x.file.path != "" }) {
			return ui.Element{}, false
		}
	}
	row := ui.Row(c).AlignItems(ui.Center).MinWidth(0).Shrink(1).Clip()
	row.Children(func() {
		if file.path != "" && !folded {
			a.tspToolTarget(c, k, target, kind, true, row.Hovered()).Shrink(1).MinWidth(0)
			a.fileLink(row, p, file.path, file.marks)
			return
		}
		piece := func(s string, f tspToolFile) {
			el := ui.Text(c, s).FontSize(a.tspText(13)).TextColor(k.text).SingleLine().PreserveSpaces().Shrink(0)
			if folded {
				look := a.tspLook()
				el.Font(look.mono).FontFeatures(look.monoFeatures...).FontSize(a.tspText(11.5)).TextColor(k.textFaint)
			}
			if f.path != "" {
				a.tspFileText(el, k, p, f.path, f.marks)
			}
		}
		if file.path != "" {
			piece(workOneLine(workText(target)), file)
			return
		}
		for i, x := range names {
			if i > 0 {
				piece(", ", tspToolFile{})
			}
			piece(x.name, x.file)
		}
	})
	return row, true
}
