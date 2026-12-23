package main

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Every tool Tern has an icon for draws one of the icons GoRex ships: a
// name with no file would panic when its call is drawn.
func TestToolIconsAreShipped(t *testing.T) {
	for name := range tspToolIcons {
		ic := tspToolIcon(name)
		if ic == "terminal" {
			icon("square-terminal")
			continue
		}
		if tspIconSVG(ic) == nil {
			t.Errorf("%s: GoRex has no icon %q", name, ic)
		}
	}
	// The languages' logos an eval's badges draw as (icon panics without).
	for _, logo := range tspEvalLogos {
		icon(logo[0])
	}
}

// omp's theme symbols, as its eval's helper calls name their icons, find
// the icons Tern draws for them rather than a dot.
func TestIconNamesOfOmpSymbols(t *testing.T) {
	for name, want := range map[string]string{
		"icon.file":          "file",
		"icon.search":        "search",
		"icon.pin":           "pin",
		"icon.folder":        "folder",
		"icon.extensionTool": "plug",
		"icon.git":           "branch",
		"cmd.gear":           "gear",
		"cmd.computer":       "monitor",
		"tool.bash":          "terminal",
		"tool.write":         "pen", // Tern's alias of write, before its role
		"tool.webSearch":     "globe",
		"tool.lsp":           "braces",
		"mcp":                "plug",
		"check":              "check",
		"goal":               "pin",
	} {
		if got := tspIconName(name); got != want {
			t.Errorf("%s: icon %q, want %q", name, got, want)
		}
		if tspIconSVG(name) == nil {
			t.Errorf("%s: GoRex has no icon for it", name)
		}
	}
}

// Code is colored by its language, else by its file's name, losing none
// of it; an unknown language leaves it plain.
func TestSyntaxTokens(t *testing.T) {
	tokens := func(lang, path, code string) []tspToken {
		var v tspCodeView
		v.update(&App{}, &rex.TSPNode{}, code, lang, path)
		return v.tokens
	}
	code := "for n in range(3):\n    print('x')  # done\n"
	classes := map[string]string{}
	text := ""
	for _, tok := range tokens("python", "", code) {
		part := code[len(text):tok.end]
		text += part
		classes[part] = tok.class
	}
	if text != code {
		t.Fatalf("tokens make %q, want %q", text, code)
	}
	for tok, want := range map[string]string{"for": "kw", "'x'": "str", "# done": "comment", "3": "num"} {
		if classes[tok] != want {
			t.Errorf("%q is %q, want %q", tok, classes[tok], want)
		}
	}
	if toks := tokens("", "src/main.go", "package main\n"); len(toks) == 0 || toks[0].class != "kw" {
		t.Errorf("main.go's code: %v, want a keyword first", toks)
	}
	if toks := tokens("no-such-language", "", code); toks != nil {
		t.Errorf("an unknown language gives %v, want plain", toks)
	}
}

func TestTSPCodeToolDisclosure(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	code := &rex.TSPNode{ID: "snippet", Kind: "code", Props: map[string]any{
		"text": "first\nlast", "numbers": true, "start": 38.0, "preview": map[string]any{"lines": 1.0},
	}}
	tool := wkTool("read", "read", "", 1, 10)
	tool.Props["preview"], tool.Props["collapsible"], tool.Props["collapsed"] = "children", true, true
	tool.Children = []*rex.TSPNode{code}
	sf := &rex.Surface{ID: "s", Image: 7, Root: tool}
	events := tspTestEvents(a, p, sf)
	tt := ui.NewTester(func(c *ui.Context) { a.tspNode(c, a.k, a.tab(), p, sf, tool) }, 640, 360)
	tt.Frame()
	if !tt.HasText("38") || tt.HasText("39") {
		t.Fatalf("preview did not keep the first source line: %v", tt.Texts())
	}
	if err := tt.Click("1 more line"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := events()
	if len(got) != 1 || got[0]["id"] != tool.ID || got[0]["ev"] != "toggle" || got[0]["collapsed"] != false ||
		!tt.HasText("39") || !tt.HasText("last") || tt.HasText("Show less") {
		t.Fatalf("expanded tool: %v, events %v", tt.Texts(), got)
	}
}

func TestTSPDiffCullAndPreviewIdentity(t *testing.T) {
	a, _ := newTestApp(t)
	a.eff = builtin
	p := a.tab().Focus
	code := &rex.TSPNode{ID: "snippet", Kind: "code", Props: map[string]any{
		"text": "first\nlast", "numbers": true, "preview": map[string]any{"lines": 1.0},
	}}
	patch := &rex.TSPNode{ID: "patch", Kind: "diff", Props: map[string]any{"text": "@@ -1 +1 @@\n-before\n+after"}}
	root := &rex.TSPNode{ID: "root", Kind: "col", Children: []*rex.TSPNode{code, patch}}
	sf := &rex.Surface{ID: "s", Image: 8, Root: root}
	tspTestEvents(a, p, sf)
	tt := ui.NewTester(func(c *ui.Context) { a.tspNode(c, a.k, a.tab(), p, sf, root) }, 700, 400)
	tt.Frame()
	if err := tt.Click("1 more line"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	key := tspViewKey{sf.ID, sf.Image, patch.ID}
	if !tt.HasText("last") || p.tspDiffs[key] == nil || p.tspMore(&rex.Surface{ID: "other", Image: sf.Image}, code) {
		t.Fatalf("expanded preview, patch or surface isolation failed: %v", tt.Texts())
	}
	a.drawn += 512 - a.drawn%256
	a.endCulling(p, &tspSettle{})
	if p.tspDiffs[key] != nil || len(p.tspCodes) != 0 {
		t.Fatal("culled source still owns its drawing buffers")
	}
	tt.Frame()
	if !tt.HasText("last") || p.tspDiffs[key] == nil {
		t.Fatal("returning to the source lost expansion or patch")
	}
	replacement := *code
	root.Children = []*rex.TSPNode{&replacement}
	p.mirror.Reset(&rex.SurfaceSet{Surfaces: []*rex.Surface{sf}})
	p.sweepTSPViews()
	tt.Frame()
	if tt.HasText("last") || p.tspDiffs[key] != nil || len(p.codeMore) != 0 {
		t.Fatalf("same-ID replacement inherited old view: %v", tt.Texts())
	}
}

// The Running color setting colors running work, Tern's --live among the
// el nodes' variables; a name it does not know is orange.
func TestRunningColor(t *testing.T) {
	defer applyRunning("orange")
	applyRunning("blue")
	if lightColors.live != runningColors["blue"][0] || darkColors.live != runningColors["blue"][1] {
		t.Fatalf("running colors %v %v, want blue's", lightColors.live, darkColors.live)
	}
	vars := elVars(&darkColors, true, "monospace", &[16]ui.Color{})
	if vars["--live"] != cssHex(runningColors["blue"][1]) || vars["--accent"] == vars["--live"] {
		t.Errorf("--live %s, --accent %s", vars["--live"], vars["--accent"])
	}
	applyRunning("nonsense")
	if lightColors.live != runningColors["orange"][0] {
		t.Errorf("an unknown name gives %v, want orange", lightColors.live)
	}
}
