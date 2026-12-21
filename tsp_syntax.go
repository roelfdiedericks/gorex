package main

import (
	"path/filepath"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/egoist/mygo/ui"
)

// tspToken is a piece of code and its class of syntax (syntaxColor), ""
// for plain text.
type tspToken struct {
	text, class string
}

// tspSyntaxMax is the most code tspSyntax colors; longer code is plain.
const tspSyntaxMax = 64 << 10

// tspSyntax is code's tokens by Chroma's lexer of its language, else of
// its file's name; nil when Chroma knows neither, or the code is long.
// The tokens are kept by language and code, as a block draws every frame.
func (a *App) tspSyntax(lang, path, code string) []tspToken {
	if code == "" || len(code) > tspSyntaxMax || (lang == "" && path == "") {
		return nil
	}
	key := lang + "\x00" + path + "\x00" + code
	if toks, ok := a.tspSyntaxes[key]; ok {
		return toks
	}
	var lexer chroma.Lexer
	if lang != "" {
		lexer = lexers.Get(lang)
	}
	if lexer == nil && path != "" {
		lexer = lexers.Match(filepath.Base(path))
	}
	var toks []tspToken
	if lexer != nil {
		if it, err := chroma.Coalesce(lexer).Tokenise(nil, code); err == nil {
			for _, tok := range it.Tokens() {
				class := tspSyntaxClass(tok.Type)
				if n := len(toks); n > 0 && toks[n-1].class == class {
					toks[n-1].text += tok.Value
					continue
				}
				toks = append(toks, tspToken{tok.Value, class})
			}
		}
	}
	// Streamed code changes every frame: the cache starts over rather
	// than keep each step of it.
	if a.tspSyntaxes == nil || len(a.tspSyntaxes) >= 256 {
		a.tspSyntaxes = map[string][]tspToken{}
	}
	a.tspSyntaxes[key] = toks
	return toks
}

// tspSyntaxClass is the class of syntax of a Chroma token: comment, kw,
// type, str, num, op, fn or var; "" for the rest.
func tspSyntaxClass(t chroma.TokenType) string {
	switch {
	case t.InCategory(chroma.Comment):
		return "comment"
	case t == chroma.KeywordType || t == chroma.NameClass || t == chroma.NameDecorator:
		return "type"
	case t.InCategory(chroma.Keyword) || t == chroma.OperatorWord:
		return "kw"
	case t.InSubCategory(chroma.LiteralString):
		return "str"
	case t.InSubCategory(chroma.LiteralNumber):
		return "num"
	case t.InCategory(chroma.Operator):
		return "op"
	case t.InSubCategory(chroma.NameFunction) || t.InSubCategory(chroma.NameBuiltin):
		return "fn"
	case t.InSubCategory(chroma.NameVariable):
		return "var"
	}
	return ""
}

// syntaxColor is the color of a class of code (comment, kw, var, str,
// num, op, fn, type), as omp's own renderer picks it: from the program's
// syntax palette, else from the terminal theme's colors, readable on the
// surface, as Tern colors code; the text's color for the rest.
func (a *App) syntaxColor(k *colors, class string) ui.Color {
	ansi := &a.ansiPalette().Palette
	var slot string
	var fallback ui.Color
	switch class {
	case "comment":
		slot, fallback = "syntaxComment", k.textMuted
	case "kw":
		slot, fallback = "syntaxKeyword", ansi[4]
	case "var":
		slot, fallback = "syntaxVariable", ansi[1]
	case "str":
		slot, fallback = "syntaxString", ansi[2]
	case "num":
		slot, fallback = "syntaxNumber", ansi[5]
	case "op":
		slot, fallback = "syntaxOperator", k.textMuted
	case "fn":
		slot, fallback = "syntaxFunction", ansi[3]
	case "type":
		slot, fallback = "syntaxType", ansi[6]
	default:
		return k.text
	}
	if col, ok := a.spanColor(k, slot); ok {
		return col
	}
	return legible(fallback, a.surfaceBg(k), k.text, 4.5)
}
