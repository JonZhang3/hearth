package editorappearance

import (
	_ "embed"
	"encoding/json"
	"path"
	"strings"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// catalogJSON contains the language mappings and syntax palettes maintained by Native.
//
//go:embed catalog.json
var catalogJSON []byte

var catalog = func() (data struct {
	Languages map[string]map[string]string
	Themes    map[string]map[string]struct {
		Color        string
		Bold, Italic bool
	}
}) {
	if err := json.Unmarshal(catalogJSON, &data); err != nil {
		panic(err)
	}
	return
}()

// LanguageID checks the exact filename before the case-insensitive extension.
func LanguageID(filename string) string {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if id := catalog.Languages["FILENAMES"][base]; id != "" {
		return id
	}
	return catalog.Languages["EXTENSIONS"][strings.TrimPrefix(strings.ToLower(path.Ext(base)), ".")]
}

// FenceLanguage resolves an explicit code-block language and its aliases.
func FenceLanguage(name string) *editor.Language {
	id := strings.ToLower(strings.TrimSpace(name))
	if canonical := catalog.Languages["LANGUAGE_ALIASES"][id]; canonical != "" {
		id = canonical
	}
	return language(id)
}

// FileLanguage keeps unknown filenames in plain text.
func FileLanguage(filename string) *editor.Language {
	return language(LanguageID(filename))
}

var tokenKinds = map[string]editor.TokenKind{
	"keyword": editor.TokenKeyword, "type": editor.TokenType, "function": editor.TokenFunction,
	"variable": editor.TokenVariable, "property": editor.TokenProperty, "constant": editor.TokenConstant,
	"number": editor.TokenNumber, "string": editor.TokenString, "escape": editor.TokenEscape,
	"regexp": editor.TokenRegexp, "comment": editor.TokenComment, "operator": editor.TokenOperator,
	"punctuation": editor.TokenPunctuation, "tag": editor.TokenTag, "attribute": editor.TokenAttribute,
	"meta": editor.TokenMeta, "heading": editor.TokenHeading, "emphasis": editor.TokenEmphasis,
	"strong": editor.TokenStrong, "link": editor.TokenLink, "code": editor.TokenCode,
	"inserted": editor.TokenInserted, "deleted": editor.TokenDeleted, "invalid": editor.TokenInvalid,
}

// ApplySyntax applies the selected palette at MyGo's token granularity.
func ApplySyntax(theme *editor.Theme, name string) {
	for token, kind := range tokenKinds {
		style := catalog.Themes[name][token]
		var color n.Color
		if style.Color != "" {
			color = n.Hex(style.Color)
		}
		theme.Tokens[kind] = editor.TokenStyle{Color: color, Bold: style.Bold, Italic: style.Italic}
	}
}
