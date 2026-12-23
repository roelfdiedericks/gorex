package main

import (
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Absolute ends, not substrings: a token must not keep the entire source
// from the frame in which it first appeared alive.
type tspToken struct {
	end   int
	class string
}

// The editor's lexers carry a small state across lines (block comments,
// raw strings, etc.). Save a checkpoint *before* the unfinished line.
type tspLexer struct {
	lang, path string
	lexer      editor.Tokenizer
	scratch    []editor.Token
	state      uint64
	prefix     int
}

func (v *tspCodeView) tokenize(first int) {
	s := &v.syntax
	if first == 0 {
		l := editor.LanguageNamed(s.lang)
		if l == nil && s.path != "" {
			l = editor.LanguageFor(s.path)
		}
		if l != nil {
			s.lexer = l.Tokenizer
		}
		s.state, s.prefix = 0, 0
	}
	if s.lexer == nil {
		v.tokens = tspChroma(s.lang, s.path, v.text)
		return
	}
	v.tokens = v.tokens[:s.prefix]
	state := s.state
	for i := first; i < len(v.lines); i++ {
		l := &v.lines[i]
		if i == len(v.lines)-1 {
			s.prefix, s.state = len(v.tokens), state
		}
		s.scratch, state = s.lexer.Tokenize(v.text[l.start:l.end], state, s.scratch[:0])
		for _, tok := range s.scratch {
			v.tokens = append(v.tokens, tspToken{l.start + tok.End, tspEditorClass(tok.Kind)})
		}
		if l.end < len(v.text) {
			v.tokens = append(v.tokens, tspToken{end: l.end + 1})
		}
	}
}

func tspEditorClass(t editor.TokenKind) string {
	switch t {
	case editor.TokenKeyword, editor.TokenMeta:
		return "kw"
	case editor.TokenType, editor.TokenTag:
		return "type"
	case editor.TokenFunction:
		return "fn"
	case editor.TokenVariable, editor.TokenProperty:
		// The editor uses these for ordinary identifiers too. Honor a
		// supplied syntaxVariable color, not the terminal's error red.
		return "identifier"
	case editor.TokenAttribute:
		return "var"
	case editor.TokenNumber, editor.TokenConstant:
		return "num"
	case editor.TokenString, editor.TokenEscape, editor.TokenRegexp:
		return "str"
	case editor.TokenComment:
		return "comment"
	case editor.TokenOperator:
		return "op"
	}
	return ""
}

// Chroma covers languages without a line lexer. Keep the existing size
// bound for those grammars, which must parse the whole source.
func tspChroma(lang, path, code string) []tspToken {
	if code == "" || len(code) > 64<<10 || lang == "" && path == "" {
		return nil
	}
	var lexer chroma.Lexer
	if lang != "" {
		lexer = lexers.Get(lang)
	}
	if lexer == nil && path != "" {
		lexer = lexers.Match(filepath.Base(path))
	}
	if lexer == nil {
		return nil
	}
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return nil
	}
	var toks []tspToken
	for pos := 0; pos < len(code); {
		tok := it()
		if tok == chroma.EOF {
			break
		}
		// Never apply normalized lexer offsets to the original source.
		part := tok.Value[:min(len(tok.Value), len(code)-pos)]
		if !strings.HasPrefix(code[pos:], part) {
			return nil
		}
		pos += len(part)
		class := tspSyntaxClass(tok.Type)
		if n := len(toks); n > 0 && toks[n-1].class == class {
			toks[n-1].end = pos
		} else {
			toks = append(toks, tspToken{pos, class})
		}
	}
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
	case "identifier":
		slot, fallback = "syntaxVariable", k.text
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
