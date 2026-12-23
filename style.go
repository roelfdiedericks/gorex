package main

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// colors are the app's own, in light and dark windows.
type colors struct {
	// The window's background: a gradient from top through mid to bottom,
	// and a tint toward the right.
	bgTop, bgMid, bgLow, bgBottom, bgTint ui.Color

	card, cardFocused, cardBorder, cardBorderFocused ui.Color
	shadow, shadowFocused                            ui.Color

	text, textMuted, textFaint, iconMuted ui.Color
	hover, pressed                        ui.Color

	track, trackBorder, tabActive, tabSep ui.Color
	tileRim                               ui.Color

	busy, attention, exited ui.Color
	// live is the color of work running in a surface: the Running color
	// setting's (applyRunning).
	live ui.Color

	panel, panelBorder, panelSel, backdrop ui.Color
}

var lightColors = colors{
	bgTop:    ui.Hex("#f6e7f6"),
	bgMid:    ui.Hex("#efe1e6"),
	bgLow:    ui.Hex("#eee0d3"),
	bgBottom: ui.Hex("#ece1bd"),
	bgTint:   ui.RGBA(242, 214, 222, 0.35),

	card:              ui.RGBA(255, 255, 255, 0.66),
	cardFocused:       ui.RGBA(255, 255, 255, 0.95),
	cardBorder:        ui.RGBA(255, 255, 255, 0.72),
	cardBorderFocused: ui.RGBA(255, 255, 255, 1),
	shadow:            ui.RGBA(60, 40, 50, 0.07),
	shadowFocused:     ui.RGBA(60, 40, 50, 0.12),

	text:      ui.Hex("#1d1d1f"),
	textMuted: ui.Hex("#636366"),
	textFaint: ui.Hex("#8e8e93"),
	iconMuted: ui.Hex("#8a8a8f"),
	hover:     ui.RGBA(0, 0, 0, 0.055),
	pressed:   ui.RGBA(0, 0, 0, 0.1),

	track:       ui.RGBA(255, 255, 255, 0.34),
	trackBorder: ui.RGBA(255, 255, 255, 0.45),
	tabActive:   ui.RGBA(255, 255, 255, 0.97),
	tabSep:      ui.RGBA(0, 0, 0, 0.13),
	tileRim:     ui.RGBA(255, 255, 255, 0.95),

	busy:      ui.Hex("#34a853"),
	live:      ui.Hex("#d9730d"),
	attention: ui.Hex("#f59e0b"),
	exited:    ui.Hex("#a1a1a6"),

	panel:       ui.RGBA(252, 252, 253, 0.97),
	panelBorder: ui.RGBA(0, 0, 0, 0.08),
	panelSel:    ui.RGBA(46, 111, 208, 0.12),
	backdrop:    ui.RGBA(29, 29, 31, 0.08),
}

var darkColors = colors{
	bgTop:    ui.Hex("#2c2131"),
	bgMid:    ui.Hex("#231e27"),
	bgLow:    ui.Hex("#221f22"),
	bgBottom: ui.Hex("#2a2619"),
	bgTint:   ui.RGBA(80, 40, 60, 0.25),

	card:              ui.RGBA(20, 20, 24, 0.5),
	cardFocused:       ui.RGBA(36, 36, 41, 0.94),
	cardBorder:        ui.RGBA(255, 255, 255, 0.05),
	cardBorderFocused: ui.RGBA(255, 255, 255, 0.14),
	shadow:            ui.RGBA(0, 0, 0, 0.25),
	shadowFocused:     ui.RGBA(0, 0, 0, 0.4),

	text:      ui.Hex("#f2f2f7"),
	textMuted: ui.Hex("#aeaeb2"),
	textFaint: ui.Hex("#8e8e93"),
	iconMuted: ui.Hex("#98989d"),
	hover:     ui.RGBA(255, 255, 255, 0.08),
	pressed:   ui.RGBA(255, 255, 255, 0.14),

	track:       ui.RGBA(255, 255, 255, 0.06),
	trackBorder: ui.RGBA(255, 255, 255, 0.06),
	tabActive:   ui.RGBA(255, 255, 255, 0.14),
	tabSep:      ui.RGBA(255, 255, 255, 0.14),
	tileRim:     ui.RGBA(255, 255, 255, 0.22),

	busy:      ui.Hex("#4ade80"),
	live:      ui.Hex("#f59e42"),
	attention: ui.Hex("#fbbf24"),
	exited:    ui.Hex("#636366"),

	panel:       ui.RGBA(26, 30, 40, 0.985),
	panelBorder: ui.RGBA(255, 255, 255, 0.1),
	panelSel:    ui.RGBA(108, 178, 255, 0.18),
	backdrop:    ui.RGBA(0, 0, 0, 0.30),
}

// runningColors are the colors of the Running color setting, for light
// and dark windows, Tern's orange the default.
var runningColors = map[string][2]ui.Color{
	"orange": {ui.Hex("#d9730d"), ui.Hex("#f59e42")},
	"amber":  {ui.Hex("#b7791f"), ui.Hex("#fbbf24")},
	"purple": {ui.Hex("#8b5cf6"), ui.Hex("#a86af4")},
	"blue":   {ui.Hex("#2563eb"), ui.Hex("#60a5fa")},
	"green":  {ui.Hex("#34a853"), ui.Hex("#4ade80")},
	"pink":   {ui.Hex("#db2777"), ui.Hex("#f472b6")},
}

// applyRunning sets the color of running work by the setting's name,
// orange for one it does not know.
func applyRunning(name string) {
	c, ok := runningColors[name]
	if !ok {
		c = runningColors["orange"]
	}
	lightColors.live, darkColors.live = c[0], c[1]
}

func colorsOf(c *ui.Context) *colors {
	if c.Theme().Dark {
		return &darkColors
	}
	return &lightColors
}

// neutral are the window's background stops without color: the grays
// of the same lightness as the app's own, in light and dark windows.
var neutralLight = [5]ui.Color{ui.Hex("#ebebeb"), ui.Hex("#e4e4e4"), ui.Hex("#e2e2e2"), ui.Hex("#e1e1e1"), ui.RGBA(228, 228, 228, 0.35)}
var neutralDark = [5]ui.Color{ui.Hex("#252525"), ui.Hex("#202020"), ui.Hex("#202020"), ui.Hex("#262626"), ui.RGBA(50, 50, 50, 0.25)}

// tinted are the colors of each tint and appearance, as made last.
var tinted = map[string]*colors{}

// colors returns the window's colors by the host's tint: the app's own
// gradient, neutral grays, or custom colors mixed into the gradient, so
// that a host is told at a glance.
func (a *App) colors(c *ui.Context) *colors {
	base := colorsOf(c)
	tint := a.eff.Appearance.Tint
	top, bottom, kind := parseTint(tint)
	if kind == "gorex" {
		return base
	}
	key := fmt.Sprint(c.Theme().Dark, tint)
	if k, ok := tinted[key]; ok {
		return k
	}
	k := *base
	if kind == "none" {
		n := neutralLight
		if c.Theme().Dark {
			n = neutralDark
		}
		k.bgTop, k.bgMid, k.bgLow, k.bgBottom, k.bgTint = n[0], n[1], n[2], n[3], n[4]
	} else {
		amount := float32(0.3)
		if c.Theme().Dark {
			amount = 0.4
		}
		// The stops take the custom colors by their height, top to bottom.
		k.bgTop = k.bgTop.Mix(top, amount)
		k.bgMid = k.bgMid.Mix(top.Mix(bottom, 0.38), amount)
		k.bgLow = k.bgLow.Mix(top.Mix(bottom, 0.7), amount)
		k.bgBottom = k.bgBottom.Mix(bottom, amount)
		k.bgTint = top.Alpha(float32(k.bgTint.A) / 255)
	}
	tinted[key] = &k
	return &k
}

// parseTint reads a tint setting: kind is "gorex" (also for values that
// are not tints, as a host may send), "none", or "custom" with its top and
// bottom colors, the same for a single color.
func parseTint(s string) (top, bottom ui.Color, kind string) {
	switch s {
	case "none":
		return top, bottom, "none"
	case "gorex", "":
		return top, bottom, "gorex"
	}
	a, b, _ := strings.Cut(s, ",")
	if !validHex(a) {
		return top, bottom, "gorex"
	}
	if b == "" {
		b = a
	} else if !validHex(b) {
		return top, bottom, "gorex"
	}
	return ui.Hex(a), ui.Hex(b), "custom"
}

// validHex reports whether s is a color as #rrggbb.
func validHex(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// paintBackground paints the window's background: the gradient, which
// over a material (vibrant) is a translucent wash of itself.
func paintBackground(p *ui.Painter, r ui.Rect, k *colors, vibrant bool) {
	top, mid, low, bottom := k.bgTop, k.bgMid, k.bgLow, k.bgBottom
	if vibrant {
		const wash = 0.45
		top, mid, low, bottom = top.Alpha(wash), mid.Alpha(wash), low.Alpha(wash), bottom.Alpha(wash)
	}
	h1, h2 := r.H*0.38, r.H*0.32
	p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: h1 + 1}, ui.LinearGradient{From: top, To: mid, Angle: 180}, 0)
	p.FillGradient(ui.Rect{X: r.X, Y: r.Y + h1, W: r.W, H: h2 + 1}, ui.LinearGradient{From: mid, To: low, Angle: 180}, 0)
	p.FillGradient(ui.Rect{X: r.X, Y: r.Y + h1 + h2, W: r.W, H: r.H - h1 - h2}, ui.LinearGradient{From: low, To: bottom, Angle: 180}, 0)
	clear := k.bgTint
	clear.A = 0
	p.FillGradient(r, ui.LinearGradient{From: clear, To: k.bgTint, Angle: 90, Start: 0.35, End: 1}, 0)
}

//go:embed assets/fonts/JetBrainsMono-Regular.ttf
var fontRegular []byte

//go:embed assets/fonts/JetBrainsMono-Bold.ttf
var fontBold []byte

//go:embed assets/fonts/JetBrainsMono-Italic.ttf
var fontItalic []byte

//go:embed assets/fonts/JetBrainsMono-BoldItalic.ttf
var fontBoldItalic []byte

// The Nerd Fonts' icons alone (file types, git, powerline), which prompts
// and tools like eza show: the terminal falls back to them under any font.
//
//go:embed assets/fonts/SymbolsNerdFontMono-Regular.ttf
var fontSymbols []byte

const symbolsFont = "Symbols Nerd Font Mono"

func registerFonts() {
	for _, f := range [][]byte{fontRegular, fontBold, fontItalic, fontBoldItalic} {
		ui.RegisterFont(f, "JetBrains Mono")
	}
	ui.RegisterFont(fontSymbols, symbolsFont)
}

// termFamily is the terminal's family list under a chosen font: the
// system's monospaced fonts after it, the icons, and the generic name.
func termFamily(font string) string {
	return font + ", " + symbolsFont + ", SF Mono, Menlo, monospace"
}

var termFont = terminal.Font{Family: termFamily("JetBrains Mono"), Size: 11.6, LineHeight: 1.0}

// The terminals' colors: soft ink on the panes' paper, and the dark kind.
var lightTerm = &terminal.Theme{
	Foreground: ui.Hex("#2a2d31"),
	Background: ui.Hex("#fbfbfb"),
	Cursor:     ui.Hex("#3a3d42"),
	Selection:  ui.RGBA(46, 111, 208, 0.2),
	Palette: [16]ui.Color{
		ui.Hex("#2a2d31"), ui.Hex("#c2465a"), ui.Hex("#4e8e5f"), ui.Hex("#b07a1e"),
		ui.Hex("#2e6fd0"), ui.Hex("#9050c8"), ui.Hex("#1e8c9c"), ui.Hex("#8a8d93"),
		ui.Hex("#6e7178"), ui.Hex("#d9566b"), ui.Hex("#5ba671"), ui.Hex("#c89026"),
		ui.Hex("#4a8fe0"), ui.Hex("#a56bd8"), ui.Hex("#2ba2b3"), ui.Hex("#b5b8be"),
	},
}

var darkTerm = &terminal.Theme{
	Foreground: ui.Hex("#e6e6ea"),
	Background: ui.Hex("#1e1e22"),
	Cursor:     ui.Hex("#e6e6ea"),
	Selection:  ui.RGBA(108, 178, 255, 0.28),
	Palette: [16]ui.Color{
		ui.Hex("#3a3a40"), ui.Hex("#ff6b7f"), ui.Hex("#7bd88f"), ui.Hex("#e5c07b"),
		ui.Hex("#6cb2ff"), ui.Hex("#c792ea"), ui.Hex("#56d4dd"), ui.Hex("#d0d0d6"),
		ui.Hex("#6e6e78"), ui.Hex("#ff8c9c"), ui.Hex("#9be8a8"), ui.Hex("#f2d28a"),
		ui.Hex("#8ec5ff"), ui.Hex("#d7a8f2"), ui.Hex("#7fe3ea"), ui.Hex("#ffffff"),
	},
}
