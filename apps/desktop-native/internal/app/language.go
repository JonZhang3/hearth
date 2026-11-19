package app

import (
	"strings"

	"golang.org/x/text/language"
)

// ResolveLanguage preserves the existing explicit preference and system fallback.
func ResolveLanguage(preference string, preferred []string) string {
	switch preference {
	case "en", "ja", "zh-CN", "zh-TW", "zh-HK":
		return preference
	}
	for _, value := range preferred {
		tag, err := language.Parse(strings.ReplaceAll(strings.TrimSpace(value), "_", "-"))
		if err != nil {
			continue
		}
		base, script, region := tag.Raw()
		switch base.String() {
		case "en", "ja":
			return base.String()
		case "zh":
			switch region.String() {
			case "HK", "MO":
				return "zh-HK"
			case "TW":
				return "zh-TW"
			}
			if script.String() == "Hant" {
				return "zh-TW"
			}
			return "zh-CN"
		}
	}
	return "en"
}
