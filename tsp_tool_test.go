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
