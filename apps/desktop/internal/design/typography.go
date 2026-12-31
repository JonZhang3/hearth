package design

import (
	"math"
	"strings"
)

const (
	DefaultUIFontSize     = 14
	MinUIFontSize         = 10
	MaxUIFontSize         = 18
	DefaultCodeFontSize   = 14
	MinCodeFontSize       = 8
	MaxCodeFontSize       = 24
	DefaultUIFontFamily   = "ui-sans-serif, system-ui, sans-serif"
	DefaultCodeFontFamily = `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace`
	// DefaultTerminalFontFamily includes fixed-width families,
	// including Nerd Font and CJK fallbacks for shell output.
	DefaultTerminalFontFamily = `"SF Mono", Menlo, Monaco, "Cascadia Mono", Consolas, "DejaVu Sans Mono", "Liberation Mono", "MesloLGS Nerd Font", "JetBrainsMono Nerd Font", "Hack Nerd Font", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Noto Sans Mono CJK SC", monospace`
)

// Typography keeps UI and source-code preferences independently owned. UI
// identifiers follow the UI family preference with a monospace fallback.
type Typography struct {
	UISize, CodeSize         int
	UIFamilies, CodeFamilies []string
}

// DefaultTypography sets the default font stacks for each platform.
func DefaultTypography() Typography {
	return Typography{UISize: DefaultUIFontSize, CodeSize: DefaultCodeFontSize}
}

// NormalizeFontFamilies preserves literal names and order, discarding control
// characters and case-insensitive duplicates without accepting CSS declarations.
func NormalizeFontFamilies(families []string) []string {
	result := make([]string, 0, len(families))
	seen := map[string]bool{}
	for _, value := range families {
		family := strings.TrimFunc(value, jsWhitespace)
		key := strings.ToLower(family)
		if family == "" || seen[key] || strings.ContainsFunc(family, func(r rune) bool { return r < 32 || r == 127 }) {
			continue
		}
		seen[key] = true
		result = append(result, family)
	}
	return result
}

// FontFamilyStack quotes each name separately so punctuation cannot create extra families.
func FontFamilyStack(families []string, fallback string) string {
	names := NormalizeFontFamilies(families)
	for i, name := range names {
		names[i] = `"` + strings.ReplaceAll(strings.ReplaceAll(name, `\`, `\\`), `"`, `\"`) + `"`
	}
	if fallback != "" {
		names = append(names, fallback)
	}
	return strings.Join(names, ", ")
}

// ClampFontSize follows Math.round, including non-finite inputs at the edit boundary.
func ClampFontSize(value float64, minimum, maximum int) int {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return minimum
	}
	return int(math.Min(float64(maximum), math.Max(float64(minimum), math.Floor(value+.5))))
}

// JavaScript trim excludes NEL but includes BOM; keep imported preferences compatible.
func jsWhitespace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == 0xA0 || r == 0x1680 || (r >= 0x2000 && r <= 0x200A) || r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 || r == 0xFEFF
}
