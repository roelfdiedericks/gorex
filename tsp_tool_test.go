package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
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
// of it; a language Chroma does not know leaves it plain.
func TestSyntaxTokens(t *testing.T) {
	a := &App{}
	code := "for n in range(3):\n    print('x')  # done\n"
	classes := map[string]string{}
	text := ""
	for _, tok := range a.tspSyntax("python", "", code) {
		text += tok.text
		classes[tok.text] = tok.class
	}
	if text != code {
		t.Fatalf("tokens make %q, want %q", text, code)
	}
	for tok, want := range map[string]string{"for": "kw", "'x'": "str", "# done": "comment", "3": "num"} {
		if classes[tok] != want {
			t.Errorf("%q is %q, want %q", tok, classes[tok], want)
		}
	}
	if toks := a.tspSyntax("", "src/main.go", "package main\n"); len(toks) == 0 || toks[0].class != "kw" {
		t.Errorf("main.go's code: %v, want a keyword first", toks)
	}
	if toks := a.tspSyntax("no-such-language", "", code); toks != nil {
		t.Errorf("an unknown language gives %v, want plain", toks)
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
