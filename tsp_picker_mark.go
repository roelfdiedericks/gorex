package main

import (
	"embed"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// tspPickerMark shows a provider or avatar in a fixed square. Pictures are
// content-addressed across surfaces; show the icon or initials until the
// picture arrives. Like Tern, leave a pixel around logos but not pictures.
func (a *App) tspPickerMark(c *ui.Context, k *colors, p *Pane, mark map[string]any, size float32) ui.Element {
	radius := size * 5 / 18
	if blob, _ := mark["blob"].(string); blob != "" {
		if pic, _, _, _ := a.tspBlob(k, p, blob); pic != nil {
			return ui.Image(c, pic).Size(size, size).Fit(ui.Contain).Radius(radius).Shrink(0)
		}
	}
	name, _ := mark["icon"].(string)
	text, _ := mark["text"].(string)
	id, provider := strings.CutPrefix(name, "provider:")
	if !provider {
		id, provider = strings.CutPrefix(name, "provider-")
	}
	if provider {
		// Image keeps a logo's colors and resolves currentColor against the
		// sheet's ink. The two existing brand stencils need an explicit tint.
		switch slug := tspProviderID(id); slug {
		case "openai":
			return ui.Icon(c, icon("brand:openai")).TextColor(k.text).Size(size, size).Padding(1).Shrink(0)
		case "anthropic":
			return ui.Icon(c, icon("brand:claude")).TextColor(programs["claude"].TileBg).Size(size, size).Padding(1).Shrink(0)
		default:
			if svg := tspProviderLogo(slug); svg != nil {
				return ui.Image(c, svg).TextColor(k.text).Size(size, size).Padding(1).Shrink(0)
			}
		}
		// A bare provider icon (outside a mark) has no supplied initials.
		if text == "" {
			text = id
		}
	} else if name != "" {
		short := name[strings.LastIndexByte(name, '.')+1:]
		var svg *ui.SVG
		switch short {
		case "key-round":
			svg = icon(short)
		default:
			svg = tspIconSVG(name)
		}
		if svg != nil {
			return ui.Icon(c, svg).TextColor(k.text).Size(size, size).Padding(1).Shrink(0)
		}
		if glyph := tspMarkGlyphs[short]; glyph != "" {
			return ui.Box(c).Size(size, size).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, glyph).Font(symbolsFont).FontSize(size).LineHeight(1).TextColor(k.text)
			})
		}
	}
	seed, _ := mark["seed"].(string)
	if seed == "" {
		seed = text
	}
	return ui.Box(c).Size(size, size).Radius(radius).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		LinearGradient(tspMarkGradient(seed)).Border(1, ui.RGBA(0, 0, 0, 0.08)).Clip().Children(func() {
		ui.Text(c, tspMarkInitials(text)).FontSize(min(a.tspText(11), size*0.6)).FontWeight(600).
			LineHeight(1).NoWrap().TextColor(ui.RGB(255, 255, 255))
	})
}

// The remaining symbols offered by omp's provider icon chooser, from the
// bundled Nerd Fonts. An unrecognized name falls through to initials.
var tspMarkGlyphs = map[string]string{
	"flame": "\uf06d", "star": "\uf005", "diamond": "\uf219", "sun": "\uf185", "moon": "\uf186",
	"cube": "\uf1b2", "rocket": "\uf135", "gauge": "\uf0e4", "compass": "\uf14e", "bug": "\uf188",
}

// tspMarkInitials takes the first two non-space characters, keeping the
// case omp chose. The usual mark already contains just those characters.
func tspMarkInitials(text string) string {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	_, n := utf8.DecodeRuneInString(text)
	rest := strings.TrimLeftFunc(text[n:], unicode.IsSpace)
	_, m := utf8.DecodeRuneInString(rest)
	if n+len(rest) == len(text) {
		return text[:n+m]
	}
	return text[:n] + rest[:m]
}

// tspMarkGradient is Tern's avatar gradient: two nearby hues from the
// seed's FNV-1a hash, independent of the order the providers appear in.
func tspMarkGradient(seed string) ui.LinearGradient {
	h := uint32(2166136261)
	for i := range len(seed) {
		h ^= uint32(seed[i])
		h *= 16777619
	}
	hue := float32(h % 360)
	return ui.LinearGradient{
		Angle: 135,
		From:  ui.RGB(cssHSL(hue, 0.70, 0.62)),
		To:    ui.RGB(cssHSL(hue+28, 0.68, 0.48)),
	}
}

// tspProviderID normalizes a provider name as Tern does, including ids
// that share another provider's artwork.
func tspProviderID(id string) string {
	id = strings.Map(func(r rune) rune {
		switch {
		case 'A' <= r && r <= 'Z':
			return r + 'a' - 'A'
		case 'a' <= r && r <= 'z', '0' <= r && r <= '9':
			return r
		}
		return '-'
	}, id)
	switch id {
	case "anthropic-long-lived", "claude":
		return "anthropic"
	case "antigravity-cli":
		return "google-antigravity"
	case "apple":
		return "apple-intelligence"
	case "bedrock-mantle":
		return "amazon-bedrock"
	case "cloudflare-workers-ai":
		return "cloudflare-ai-gateway"
	case "codex", "openai-codex-device":
		return "openai-codex"
	case "devin-cli", "devin-windsurf":
		return "devin"
	case "firepass":
		return "fireworks"
	case "google-ai-ultra":
		return "gemini"
	case "kimi-code-global":
		return "kimi-code"
	case "minimax-cn", "minimax-code", "minimax-code-cn":
		return "minimax"
	case "muse-code":
		return "meta"
	case "ollama-cloud":
		return "ollama"
	case "opencode-go", "opencode-zen":
		return "opencode"
	case "siliconflow-cn":
		return "siliconflow"
	case "zai-coding-plan":
		return "zai"
	}
	return id
}

//go:embed assets/providers
var tspProviderAssets embed.FS

var tspProviderLogos map[string]*ui.SVG

// Like icon, parse a logo once, on first use. Index only the embedded
// files so arbitrary ids neither grow the cache nor cause repeated reads.
func tspProviderLogo(id string) *ui.SVG {
	if tspProviderLogos == nil {
		files, err := tspProviderAssets.ReadDir("assets/providers")
		if err != nil {
			panic(err)
		}
		tspProviderLogos = make(map[string]*ui.SVG, len(files))
		for _, f := range files {
			if name, ok := strings.CutSuffix(f.Name(), ".svg"); ok {
				tspProviderLogos[name] = nil
			}
		}
	}
	if svg, ok := tspProviderLogos[id]; !ok || svg != nil {
		return svg
	}
	data, err := tspProviderAssets.ReadFile("assets/providers/" + id + ".svg")
	if err != nil {
		panic(err)
	}
	svg := ui.MustParseSVG(data)
	tspProviderLogos[id] = svg
	return svg
}
