package browser

import (
	"encoding/json"
	"strings"
)

// Language is the desktop's browser-specific projection of its current locale.
type Language struct {
	Locale          string            `json:"locale"`
	AcceptLanguages string            `json:"acceptLanguages"`
	Menu            map[string]string `json:"menu,omitempty"`
}

// LanguageFor keeps the user's web preference separate from the resource pack name.
func LanguageFor(tag string) Language {
	switch tag {
	case "ja":
		return Language{Locale: "ja", AcceptLanguages: "ja,en"}
	case "zh-CN":
		return Language{Locale: "zh-CN", AcceptLanguages: "zh-CN,zh,en"}
	case "zh-TW":
		return Language{Locale: "zh-TW", AcceptLanguages: "zh-TW,zh,en"}
	case "zh-HK":
		// Chromium ships a Traditional Chinese pack shared by these locales.
		return Language{Locale: "zh-TW", AcceptLanguages: "zh-HK,zh-TW,zh,en"}
	default:
		return Language{Locale: "en-US", AcceptLanguages: "en,en-US"}
	}
}

func (l Language) payload() string {
	raw, _ := json.Marshal(l)
	return string(raw)
}

func (l Language) unixLocale() string {
	return strings.ReplaceAll(l.Locale, "-", "_")
}

// LanguageUpdater changes guest preferences and menu labels without reopening pages.
type LanguageUpdater interface {
	SetLanguage(Language)
}
