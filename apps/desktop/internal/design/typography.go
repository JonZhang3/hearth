package design

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

const (
	DefaultUIFontSize     = 14
	MinUIFontSize         = 11
	MaxUIFontSize         = 16
	DefaultCodeFontSize   = 14
	MinCodeFontSize       = 8
	MaxCodeFontSize       = 24
	DefaultUIFontFamily   = "ui-sans-serif, system-ui, sans-serif"
	DefaultCodeFontFamily = `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace`
	// DefaultTerminalFontFamily follows Electron's TERMINAL_FONT_FAMILY,
	// including Nerd Font and CJK fallbacks for shell output.
	DefaultTerminalFontFamily = `"SF Mono", Menlo, Monaco, "Cascadia Mono", Consolas, "DejaVu Sans Mono", "Liberation Mono", "MesloLGS Nerd Font", "JetBrainsMono Nerd Font", "Hack Nerd Font", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Noto Sans Mono CJK SC", monospace`
)

// Typography keeps UI and source-code preferences independently owned. UI
// identifiers follow the UI family preference with a monospace fallback.
type Typography struct {
	UISize, CodeSize         int
	UIFamilies, CodeFamilies []string
}

// DefaultTypography preserves the original application's platform font stacks.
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

// ReadFontFamilies recovers the original JSON array, ignoring invalid individual entries.
func ReadFontFamilies(data []byte) []string {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return []string{}
	}
	families := []string{}
	for _, entry := range entries {
		var name string
		if json.Unmarshal(entry, &name) == nil {
			families = append(families, name)
		}
	}
	return NormalizeFontFamilies(families)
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

// ReadFontSize rejects damaged persisted values rather than clamping them into a
// different explicit choice. Radix-prefixed values retain JavaScript Number semantics.
func ReadFontSize(raw string, fallback, minimum, maximum int) int {
	value := strings.TrimFunc(raw, jsWhitespace)
	if value == "" {
		return fallback
	}
	var number float64
	var err error
	if len(value) > 2 && value[0] == '0' && strings.ContainsRune("xXoObB", rune(value[1])) {
		base := 16
		switch value[1] {
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		var n uint64
		n, err = strconv.ParseUint(value[2:], base, 64)
		number = float64(n)
	} else {
		// Go accepts hex floats and underscores; JavaScript Number accepts neither.
		if strings.ContainsAny(value, "_xXoObB") {
			return fallback
		}
		number, err = strconv.ParseFloat(value, 64)
	}
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number != math.Trunc(number) || number < float64(minimum) || number > float64(maximum) {
		return fallback
	}
	return int(number)
}

// JavaScript trim excludes NEL but includes BOM; keep imported preferences compatible.
func jsWhitespace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == 0xA0 || r == 0x1680 || (r >= 0x2000 && r <= 0x200A) || r == 0x2028 || r == 0x2029 || r == 0x202F || r == 0x205F || r == 0x3000 || r == 0xFEFF
}
