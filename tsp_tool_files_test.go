package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

func TestTSPFileTargets(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	tab := a.tab()
	p := tab.Focus
	root := t.TempDir()
	p.info.Dir = root
	file := func(rel string) string { return filepath.Join(root, rel) }
	const readme, arch = "tribesneo/README.md", "tribesneo/docs/ARCHITECTURE.md"
	for _, path := range []string{readme, arch, "a/x.go", "b/x.go", "plain file.txt"} {
		if err := os.MkdirAll(filepath.Dir(file(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file(path), []byte(strings.Repeat("on disk\n", 40)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	span := func(style, text string) map[string]any { return map[string]any{"s": style, "t": text} }
	section := func(id, path string, line float64) *rex.TSPNode {
		return &rex.TSPNode{ID: id, Kind: "section", Props: map[string]any{
			"role": "omp.tool.edit.file", "collapsible": true, "head": []any{span("path", path), span("ins", " +1"), span("del", " −1")},
		}, Children: []*rex.TSPNode{{ID: id + "-diff", Kind: "diff", Props: map[string]any{
			"path": file(path), "hunks": []any{map[string]any{"oldStart": line, "newStart": line, "lines": []any{" context", "-old", "+proposed"}}},
		}}}}
	}
	tool := wkTool("edit", "edit", "", 1000, 10)
	tool.Props["status"], tool.Props["collapsible"] = "pending", true
	tool.Props["targetKind"], tool.Props["target"] = "text", "README.md, ARCHITECTURE.md, visual-testing.md, 2 more files"
	tool.Children = []*rex.TSPNode{section("second", arch, 17), section("first", readme, 22)}
	sf := &rex.Surface{ID: "s", Image: 7, Root: tool}
	events := tspTestEvents(a, p, sf)
	tt := ui.NewTester(func(c *ui.Context) {
		a.runPosted()
		a.tspPane, a.tspLinkClicked = p, false
		a.tspNode(c, a.k, tab, p, sf, sf.Root)
	}, 960, 680)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v; visible %q", err, tt.Texts())
		}
		tt.Frame()
	}
	peek := func(path string, line int, wrote bool) {
		t.Helper()
		if a.peek == nil || a.peek.over != p || !samePath(a.peek.view.path, file(path)) {
			t.Fatalf("wanted popup for %s, got %v; visible %q", path, a.peek, tt.Texts())
		}
		m := a.peek.view.marks
		if line > 0 && (m == nil || m.line != line-1 || m.wrote != wrote || wrote && !slices.Equal(m.ranges, []lineRange{{line - 1, line - 1}})) {
			t.Fatalf("%s: want line %d, wrote %v, got %+v", path, line, wrote, m)
		}
		waitFor(t, tt, "popup disk contents", func() bool { return a.peek.view.buf != nil })
		if got := a.peek.view.buf.String(); !strings.HasPrefix(got, "on disk") {
			t.Fatalf("popup showed %q instead of current file", got)
		}
		a.dropPeek()
	}
	tt.Frame()
	link, ok := tt.Find("README.md")
	if !ok {
		t.Fatalf("missing README link: %q", tt.Texts())
	}
	tt.Move(link.X+link.W/2, link.Y+link.H/2)
	tt.Frame()
	if hot, ok := tt.Find("README.md"); !ok || hot != link {
		t.Fatalf("hover moved the link: %+v to %+v", link, hot)
	}
	click("README.md")
	peek(readme, 23, true)
	click(arch)
	peek(arch, 18, true)
	if err := tt.RightClick("ARCHITECTURE.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(tt.Menu(), "Copy Path") || !slices.Contains(tt.Menu(), "Open in Editor Tab") {
		t.Fatalf("file menu: %q", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Open in Popup"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	peek(arch, 18, true)
	if got := events(); len(got) != 0 {
		t.Fatalf("file links toggled a disclosure: %v", got)
	}
	click("2 more files")
	if got := events(); len(got) != 1 || got[0]["collapsed"] != true || a.peek != nil || tt.HasText(arch) {
		t.Fatalf("the count should fold, not open a file: events %v, texts %q", got, tt.Texts())
	}
	click("ARCHITECTURE.md")
	peek(arch, 18, true)
	if len(events()) != 1 || tt.HasText(arch) {
		t.Fatal("opening a link in the collapsed summary expanded the edit")
	}

	// Two equal basenames, now in the one-line work fold. Opening one
	// must not expand the step or mark lines from the other section.
	edit := wkTool("multi", "edit", "", 2000, 20)
	edit.Props["targetKind"], edit.Props["target"] = "text", "a/x.go, b/x.go"
	edit.Children = []*rex.TSPNode{section("left", "a/x.go", 5), section("right", "b/x.go", 29)}
	sf = &rex.Surface{ID: "s", Image: 8, Root: wkMain(wkPrompt("u"), wkTool("ls", "bash", "list files", 1000, 30), edit,
		wkReply("r", 9500, wkWords("w", "Done.", false)))}
	tt.Frame()
	click("b/x.go")
	peek("b/x.go", 30, true)
	if p.workOpen(sf, "open/multi") || tt.HasText("proposed") {
		t.Fatal("opening a work link also unfolded the step")
	}
	click("Edit")
	if !p.workOpen(sf, "open/multi") {
		t.Fatal("the rest of the work line stopped toggling the step")
	}

	// The list and the preview can be in a different order from the
	// names in a grouped Read. The file href wins over its displayed path.
	read := wkTool("read", "read", "", 1, 2)
	read.Props["targetKind"], read.Props["target"] = "text", "plain file.txt, x.go"
	name := span("strong", "x.go")
	name["href"] = strings.Replace(fileURL(file("b/x.go")), "gorex-file://localhost", "file://", 1)
	read.Children = []*rex.TSPNode{
		{ID: "row", Kind: "row", Props: map[string]any{"role": "omp.tool.file"}, Children: []*rex.TSPNode{
			{ID: "name", Kind: "text", Props: map[string]any{"spans": []any{span("dim", "a/"), name, span("muted", ":4-7")}, "truncate": "middle"}},
		}},
		{ID: "preview", Kind: "section", Props: map[string]any{"head": []any{span("path", "plain file.txt"), span("muted", ":11+2")}}},
	}
	sf = &rex.Surface{ID: "s", Image: 9, Root: read}
	tt.Frame()
	click("x.go")
	if a.peek == nil || a.peek.view.marks == nil || !slices.Equal(a.peek.view.marks.ranges, []lineRange{{3, 6}}) {
		t.Fatal("grouped Read lost its selection")
	}
	peek("b/x.go", 4, false)
	click("a/x.go")
	peek("b/x.go", 4, false)
	click("plain file.txt")
	peek("plain file.txt", 11, false)

	// Grep's first match need not be the first line of context.
	grep := wkTool("grep", "grep", "", 1, 2)
	grep.Children = []*rex.TSPNode{{ID: "results", Kind: "col", Props: map[string]any{"role": "omp.tool.search.file"}, Children: []*rex.TSPNode{
		{ID: "hit", Kind: "row", Props: map[string]any{"role": "omp.tool.file"}, Children: []*rex.TSPNode{
			{ID: "result", Kind: "text", Props: map[string]any{"spans": []any{span("dim", "a/"), span("strong", "x.go")}, "truncate": "middle"}},
		}},
		{ID: "lines", Kind: "code", Props: map[string]any{"text": "before\nhit", "path": "a/x.go", "start": 6.0, "marks": []any{map[string]any{"line": 7.0}}}},
	}}}
	sf = &rex.Surface{ID: "s", Image: 10, Root: grep}
	tt.Frame()
	click("a/x.go")
	peek("a/x.go", 7, false)

	// A diagnostic gives a column as well as a line. Do not jump to
	// the (smaller) column number as if it were another line selector.
	diag := &rex.TSPNode{ID: "diag", Kind: "row", Props: map[string]any{"role": "omp.tool.diagnostic"}, Children: []*rex.TSPNode{
		{ID: "location", Kind: "text", Props: map[string]any{"spans": []any{span("mono muted", "a/x.go:19:2")}}},
		{ID: "message", Kind: "text", Props: map[string]any{"spans": []any{span("muted", "unused var")}}},
	}}
	sf = &rex.Surface{ID: "diagnostic", Image: 10, Root: diag}
	tt.Frame()
	click("a/x.go:19:2")
	peek("a/x.go", 19, false)

	// Raw unified patches carry their filenames on the hunk bars.
	patch := &rex.TSPNode{ID: "diff", Kind: "diff", Props: map[string]any{"text": "--- a/a/x.go\n+++ b/a/x.go\n@@ -3 +3 @@\n-a\n+b\n--- a/b/x.go\n+++ b/b/x.go\n@@ -11 +11 @@ func f\n-x\n+y"}}
	sf = &rex.Surface{ID: "s", Image: 11, Root: patch}
	tt.Frame()
	click("b/x.go")
	peek("b/x.go", 11, true)

	// A chip only shows its basename. Ctrl+click must use its full title.
	chip := &rex.TSPNode{ID: "chip", Kind: "row", Props: map[string]any{"role": "omp.tool.chip", "title": "b/x.go"}, Children: []*rex.TSPNode{
		{ID: "chipname", Kind: "text", Props: map[string]any{"spans": []any{span("strong", "x.go")}}},
	}}
	sf = &rex.Surface{ID: "s", Image: 12, Root: chip}
	tt.Frame()
	if err := tt.ClickWith(ui.Ctrl, "x.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ed := a.tab().treeFocus().edit; ed == nil || !samePath(ed.path, file("b/x.go")) || a.peek != nil {
		t.Fatal("Ctrl+click did not open the chip's file in an editor tab")
	}
}

func TestTSPFileAmbiguity(t *testing.T) {
	tool := wkTool("t", "edit", "", 1, 2)
	for _, path := range []string{"one/file.txt", "two/file.txt"} {
		tool.Children = append(tool.Children, &rex.TSPNode{Kind: "section", Props: map[string]any{
			"role": "omp.tool.edit.file", "head": []any{map[string]any{"s": "path", "t": path}},
		}})
	}
	for _, x := range tspSummaryFiles(tool, "file.txt, missing.go, 2 more files") {
		if x.file.path != "" {
			t.Errorf("%q guessed %q", x.name, x.file.path)
		}
	}
	for _, s := range []string{"https://example.org/x.go", "agent://foo", "local://1.log", "src/", ".../…", "*.go", "", ".."} {
		if path := tspToolPath(s); path != "" {
			t.Errorf("%q was treated as a host file %q", s, path)
		}
	}
	tool.Props["targetKind"], tool.Props["target"] = "path", "src/a.go:3-5"
	if f := tspTargetFile(tool); f.path != filepath.FromSlash("src/a.go") {
		t.Errorf("path without an href, got %q", f.path)
	}
}
