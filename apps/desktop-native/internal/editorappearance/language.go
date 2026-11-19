package editorappearance

import (
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
)

var languageCache sync.Map

func language(id string) *editor.Language {
	if id == "" || id == "text" {
		return nil
	}
	if native := editor.LanguageNamed(id); native != nil {
		return native
	}
	if loaded, ok := languageCache.Load(id); ok {
		return loaded.(*editor.Language)
	}
	lexer := lexers.Get(id)
	if lexer == nil {
		switch id {
		case "astro", "svelte", "vue":
			lexer = lexers.Get("html")
		case "prisma":
			lexer = lexers.Get("hcl")
		case "system-verilog":
			lexer = lexers.Get("verilog")
		case "jsonl":
			lexer = lexers.Get("json")
		}
	}
	if lexer == nil {
		return nil
	}
	lang := &editor.Language{Name: id, Highlighter: func(text editor.Snapshot, invalidate func()) editor.Highlighter {
		h := &grammarHighlight{lexer: lexer, language: id, text: text, invalidate: invalidate}
		return h
	}}
	actual, _ := languageCache.LoadOrStore(id, lang)
	return actual.(*editor.Language)
}

type grammarHighlight struct {
	lexer          chroma.Lexer
	language       string
	text           editor.Snapshot
	invalidate     func()
	lines          [][]editor.Token
	ready, running bool
}

func (h *grammarHighlight) Edit(_, next editor.Snapshot, _ []editor.Change) {
	h.text, h.lines, h.ready = next, nil, false
}

func (h *grammarHighlight) Highlight(_ int, _ time.Duration) bool {
	if h.ready || h.running {
		return true
	}
	h.running = true
	snapshot := h.text
	go func() {
		lines := lexLines(h.lexer, h.language, snapshot.String())
		mygo.RunOnMain(func() {
			h.running = false
			if h.text.Version() == snapshot.Version() {
				h.lines, h.ready = lines, true
			}
			if h.invalidate != nil {
				h.invalidate()
			}
		})
	}()
	return true
}

func (h *grammarHighlight) Tokens(i int, _ string, dst []editor.Token) ([]editor.Token, bool) {
	if i >= 0 && i < len(h.lines) {
		dst = append(dst, h.lines[i]...)
	}
	return dst, h.ready
}

func lexLines(lexer chroma.Lexer, language, text string) [][]editor.Token {
	iter, err := lexer.Tokenise(&chroma.TokeniseOptions{}, text)
	if err != nil {
		return nil
	}
	lines := make([][]editor.Token, 1)
	offset, consumed := 0, 0
	for token := iter(); token != chroma.EOF && consumed < len(text); token = iter() {
		value := token.Value
		if len(value) > len(text)-consumed {
			value = value[:len(text)-consumed]
		}
		consumed += len(value)
		kind := tokenKind(token.Type)
		if language == "system-verilog" && kind == editor.TokenVariable && systemVerilogKeywords[value] {
			kind = editor.TokenKeyword
		}
		for value != "" {
			part, rest, newline := strings.Cut(value, "\n")
			if part != "" {
				offset += len(part)
				i := len(lines) - 1
				lines[i] = append(lines[i], editor.Token{End: offset, Kind: kind})
			}
			if newline {
				lines = append(lines, nil)
				offset = 0
			}
			value = rest
		}
	}
	return lines
}

func tokenKind(kind chroma.TokenType) editor.TokenKind {
	switch kind {
	case chroma.NameTag:
		return editor.TokenTag
	case chroma.NameAttribute:
		return editor.TokenAttribute
	case chroma.NameClass, chroma.KeywordType:
		return editor.TokenType
	case chroma.NameFunction, chroma.NameBuiltin:
		return editor.TokenFunction
	case chroma.NameConstant, chroma.KeywordConstant:
		return editor.TokenConstant
	case chroma.LiteralStringEscape:
		return editor.TokenEscape
	case chroma.LiteralStringRegex:
		return editor.TokenRegexp
	case chroma.GenericHeading, chroma.GenericSubheading:
		return editor.TokenHeading
	case chroma.Error:
		return editor.TokenInvalid
	}
	switch kind.Category() {
	case chroma.Keyword:
		return editor.TokenKeyword
	case chroma.Comment:
		return editor.TokenComment
	case chroma.Operator:
		return editor.TokenOperator
	case chroma.Punctuation:
		return editor.TokenPunctuation
	case chroma.Name:
		return editor.TokenVariable
	}
	switch kind.SubCategory() {
	case chroma.LiteralString:
		return editor.TokenString
	case chroma.LiteralNumber:
		return editor.TokenNumber
	}
	return editor.TokenText
}

// SystemVerilog adds constructs beyond Chroma's Verilog grammar.
var systemVerilogKeywords = map[string]bool{
	"always_comb": true, "always_ff": true, "always_latch": true, "bit": true, "byte": true,
	"class": true, "endclass": true, "clocking": true, "endclocking": true, "interface": true,
	"endinterface": true, "modport": true, "logic": true, "package": true, "endpackage": true,
	"property": true, "endproperty": true, "assert": true, "cover": true, "sequence": true,
	"endsequence": true, "struct": true, "enum": true, "typedef": true, "virtual": true,
	"constraint": true, "rand": true, "randc": true, "program": true, "endprogram": true,
}

// SyntaxTokenStyle maps a lexer token to the active editor palette.
func SyntaxTokenStyle(theme *editor.Theme, kind chroma.TokenType) editor.TokenStyle {
	return theme.Tokens[tokenKind(kind)]
}
