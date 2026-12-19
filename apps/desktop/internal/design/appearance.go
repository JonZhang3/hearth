package design

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ColorMode identifies the independent light and dark preferences of a family.
type ColorMode string

const (
	Light ColorMode = "light"
	Dark  ColorMode = "dark"
)

// Palette preserves UI endpoints, explicit primary text, syntax and ANSI colors.
// Tokens holds a family's own surface tokens. They apply while its background and
// foreground endpoints are the family's own, because they were chosen for them.
type Palette struct {
	Syntax     string            `json:"syntax"`
	Accent     string            `json:"accent"`
	OnPrimary  string            `json:"onPrimary,omitempty"`
	Background string            `json:"background"`
	Foreground string            `json:"foreground"`
	ANSI       map[string]string `json:"ansi"`
	Tokens     map[string]string `json:"tokens,omitempty"`
}

// ThemeSeries is one original paired color family.
type ThemeSeries struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Light Palette `json:"light"`
	Dark  Palette `json:"dark"`
}

// ColorOverrides contains only the three user-editable color endpoints.
type ColorOverrides map[string]string

// AppearancePreferences retains the original persisted JSON shape and ownership.
type AppearancePreferences struct {
	Series    string                                  `json:"series"`
	Overrides map[string]map[ColorMode]ColorOverrides `json:"overrides"`
}

//go:embed palettes.json
var paletteData []byte
var themes = func() []ThemeSeries {
	var data struct {
		Themes []ThemeSeries `json:"themes"`
	}
	if err := json.Unmarshal(paletteData, &data); err != nil {
		panic(err)
	}
	if len(data.Themes) == 0 {
		panic("empty Hearth theme catalog")
	}
	return data.Themes
}()

// ThemeFamilies returns detached data; callers cannot mutate the embedded catalog.
func ThemeFamilies() []ThemeSeries {
	result := make([]ThemeSeries, len(themes))
	for i, t := range themes {
		result[i] = copySeries(t)
	}
	return result
}
func copySeries(t ThemeSeries) ThemeSeries {
	t.Light.ANSI = maps.Clone(t.Light.ANSI)
	t.Dark.ANSI = maps.Clone(t.Dark.ANSI)
	t.Light.Tokens = maps.Clone(t.Light.Tokens)
	t.Dark.Tokens = maps.Clone(t.Dark.Tokens)
	return t
}

// GetColorTheme falls back to the default for unknown families.
func GetColorTheme(id string) ThemeSeries {
	for _, t := range themes {
		if t.ID == id {
			return copySeries(t)
		}
	}
	return copySeries(themes[0])
}

var opaqueHex = regexp.MustCompile(`^#[0-9a-f]{6}$|^#[0-9a-f]{3}$`)

// NormalizeThemeColor accepts only opaque Hex colors, exactly as the original UI.
func NormalizeThemeColor(value string) string {
	hex := strings.ToLower(strings.TrimFunc(value, jsWhitespace))
	if !opaqueHex.MatchString(hex) {
		return ""
	}
	if len(hex) == 4 {
		return fmt.Sprintf("#%c%c%c%c%c%c", hex[1], hex[1], hex[2], hex[2], hex[3], hex[3])
	}
	return hex
}

// DefaultAppearance does not persist a choice inferred from system appearance.
func DefaultAppearance() AppearancePreferences {
	return AppearancePreferences{Series: "hearth", Overrides: map[string]map[ColorMode]ColorOverrides{}}
}

// ReadAppearance reads saved preferences, discarding invalid fields independently so
// one malformed value does not erase unrelated customized palettes.
func ReadAppearance(data []byte) AppearancePreferences {
	result := DefaultAppearance()
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return result
	}
	var series string
	_ = json.Unmarshal(raw["series"], &series)
	result.Series = GetColorTheme(series).ID
	// Parse each level independently: malformed families/modes are not permission
	// to discard a sibling family's valid persisted values.
	var families map[string]json.RawMessage
	_ = json.Unmarshal(raw["overrides"], &families)
	for _, theme := range themes {
		var modes map[ColorMode]json.RawMessage
		if json.Unmarshal(families[theme.ID], &modes) != nil {
			continue
		}
		for _, mode := range []ColorMode{Light, Dark} {
			var values map[string]json.RawMessage
			if json.Unmarshal(modes[mode], &values) != nil {
				continue
			}
			colors := ColorOverrides{}
			for _, field := range []string{"accent", "background", "foreground"} {
				var value string
				if json.Unmarshal(values[field], &value) == nil {
					if normalized := NormalizeThemeColor(value); normalized != "" {
						colors[field] = normalized
					}
				}
			}
			if len(colors) > 0 {
				if result.Overrides[theme.ID] == nil {
					result.Overrides[theme.ID] = map[ColorMode]ColorOverrides{}
				}
				result.Overrides[theme.ID][mode] = colors
			}
		}
	}
	return result
}

// UpdateAppearanceColor changes only one family/mode. An empty field resets that
// mode; an empty value removes that field. Nonempty values must be normalized by
// the caller.
func UpdateAppearanceColor(p AppearancePreferences, mode ColorMode, field, value string) AppearancePreferences {
	result := AppearancePreferences{Series: p.Series, Overrides: map[string]map[ColorMode]ColorOverrides{}}
	for family, modes := range p.Overrides {
		result.Overrides[family] = map[ColorMode]ColorOverrides{}
		for m, colors := range modes {
			result.Overrides[family][m] = maps.Clone(colors)
		}
	}
	if result.Overrides[p.Series] == nil {
		result.Overrides[p.Series] = map[ColorMode]ColorOverrides{}
	}
	colors := result.Overrides[p.Series][mode]
	if colors == nil {
		colors = ColorOverrides{}
	}
	if field == "" {
		clear(colors)
	} else if value == "" {
		delete(colors, field)
	} else {
		colors[field] = value
	}
	result.Overrides[p.Series][mode] = colors
	return result
}

// ResolvedAppearance exposes the same palette and derived tokens as the renderer,
// plus the subset actually applied on top of CSS defaults by applyAppearance.
type ResolvedAppearance struct {
	Colors        Palette           `json:"colors"`
	Tokens        map[string]string `json:"tokens"`
	Custom        bool              `json:"custom"`
	AppliedTokens map[string]string `json:"appliedTokens"`
}

// ResolveAppearance applies theme polarity
// reversal, explicit onPrimary preservation and Hearth accent-only customization.
func ResolveAppearance(p AppearancePreferences, mode ColorMode) ResolvedAppearance {
	theme := GetColorTheme(p.Series)
	colors := theme.Light
	if mode == Dark {
		colors = theme.Dark
	}
	overrides := p.Overrides[theme.ID][mode]
	if value, ok := overrides["accent"]; ok {
		colors.Accent = value
	}
	if value, ok := overrides["background"]; ok {
		colors.Background = value
	}
	if value, ok := overrides["foreground"]; ok {
		colors.Foreground = value
	}
	bg, fg, accent := colors.Background, colors.Foreground, colors.Accent
	primaryForeground := colors.OnPrimary
	if overrides["accent"] != "" || primaryForeground == "" {
		primaryForeground = accentText(accent)
	}
	card, muted, hover := mixHex(bg, fg, .03), mixHex(bg, fg, .06), mixHex(bg, fg, .08)
	border, secondaryText := mixHex(bg, fg, .14), mixHex(bg, fg, .6)
	// The window canvas and Sidebar must read as a separate plane from the panel,
	// however close a family's background and foreground are.
	canvas := readableColor(mixHex(bg, fg, .03), fg, []string{bg}, 1.08)
	lift, amount := fg, .04
	if luminance(bg) > luminance(fg) {
		lift, amount = "#ffffff", .4
	}
	popover := readableColor(mixHex(bg, lift, amount), bg, []string{fg}, math.Min(4.5, contrast(bg, fg)))
	// Secondary text sits on the panel, the canvas, hover fills and raised inputs.
	raised := mixHex(bg, "#ffffff", .4)
	if mode == Dark {
		raised = mixHex(canvas, fg, .11)
	}
	surfaces := []string{bg, canvas, hover, raised}
	mutedText := readableColor(secondaryText, fg, surfaces, 4.5)
	// The user's messages sit on a tint of the accent. A tint too faint to see,
	// from a custom accent close to the background, moves toward the foreground.
	tint := .1
	if mode == Dark {
		tint = .16
	}
	bubble := readableColor(mixHex(bg, accent, tint), fg, []string{bg}, 1.06)
	bubbleText := tintedText(bubble, fg, accent)
	// The Sidebar's update notice is the same tint, over the Sidebar's own plane.
	notice := readableColor(mixHex(canvas, accent, tint), fg, []string{canvas}, 1.06)
	// Primary used as text, such as links and selected toggles, must stay readable
	// when a family's accent is too light or too dark for its background.
	toggle, toggleHover := mixHex(bg, accent, .16), mixHex(bg, accent, .24)
	primaryText := readableColor(accent, fg, []string{bg, canvas, bubble}, 4.5)
	if contrast(primaryText, bubble) < 4.5 {
		primaryText = readableColor(accent, accentText(bubble), []string{bg, canvas, bubble}, 4.5)
	}
	toggleText := readableColor(accent, fg, []string{toggle, toggleHover}, 4.5)
	// Selection keeps its tint visible even when the accent is close to the background.
	selectionTint := accent
	if contrast(accent, bg) < 3 {
		selectionTint = readableColor(accent, fg, []string{bg}, 3)
	}
	selection, inactive := .4, .24
	if mode == Dark {
		selection, inactive = .56, .32
	}
	tokens := map[string]string{
		"background": bg, "foreground": fg, "card": card, "card-foreground": fg, "popover": popover, "popover-foreground": fg,
		"primary": accent, "primary-foreground": primaryForeground, "secondary": muted, "secondary-foreground": fg, "muted": muted, "muted-foreground": mutedText,
		"accent": hover, "accent-foreground": fg, "border": border, "input": border, "ring": accent,
		"sidebar": canvas, "sidebar-foreground": fg, "sidebar-primary": accent, "sidebar-primary-foreground": primaryForeground,
		"sidebar-accent": mixHex(canvas, fg, .09), "sidebar-hover": mixHex(canvas, fg, .05), "sidebar-accent-foreground": fg, "sidebar-border": border, "sidebar-ring": accent,
		"selection": mixHex(bg, selectionTint, selection), "selection-inactive": mixHex(bg, selectionTint, inactive),
		"faint-foreground":  readableColor(mixHex(mutedText, bg, .35), fg, surfaces, 3),
		"context-fill":      readableColor(bg, fg, surfaces, 3),
		"primary-text":      primaryText,
		"toggle-foreground": toggleText,
		"user-bubble":       bubble, "user-bubble-foreground": bubbleText,
		"update-accent": notice, "update-accent-foreground": tintedText(notice, fg, accent),
		"update-accent-muted": readableColor(mutedText, accentText(notice), []string{notice}, 4.5),
	}
	if theme.ID != "hearth" {
		tokens["primary-hover"] = mixHex(accent, accentText(primaryForeground), .08)
	}
	if mode == Light {
		tokens["skill-foreground"] = readableColor(accent, fg, []string{mixHex(bg, accent, .1)}, 4.5)
	}
	maps.Copy(tokens, statusTokens(colors.ANSI, bg))
	custom := len(overrides) > 0
	applied := map[string]string{}
	if p.Series != "hearth" || custom {
		active := p.Overrides[p.Series][mode]
		accentOnly := p.Series == "hearth" && active["background"] == "" && active["foreground"] == ""
		for key, value := range tokens {
			if !accentOnly {
				applied[key] = value
				continue
			}
			switch key {
			case "primary", "primary-foreground", "ring", "sidebar-primary", "sidebar-primary-foreground", "sidebar-ring", "selection", "selection-inactive":
				applied[key] = value
			}
		}
	}
	// Readability corrections apply to every family, including Hearth's defaults;
	// Hearth's own family tokens below still take precedence where it sets them.
	for _, key := range []string{"muted-foreground", "faint-foreground", "context-fill", "primary-text", "toggle-foreground", "primary-foreground", "user-bubble", "user-bubble-foreground",
		"update-accent", "update-accent-foreground", "update-accent-muted"} {
		applied[key] = tokens[key]
	}
	if mode == Light {
		applied["skill-foreground"] = tokens["skill-foreground"]
	}
	if overrides["background"] == "" && overrides["foreground"] == "" {
		// Family tokens reference var(--primary), so a custom accent still flows through.
		maps.Copy(applied, colors.Tokens)
	}
	return ResolvedAppearance{colors, tokens, custom, applied}
}

func hexChannels(color string) [3]float64 {
	if len(color) != 7 || color[0] != '#' {
		panic("appearance requires opaque six-digit Hex colors")
	}
	var result [3]float64
	for i := range result {
		n, err := strconv.ParseUint(color[1+2*i:3+2*i], 16, 8)
		if err != nil {
			panic(err)
		}
		result[i] = float64(n)
	}
	return result
}
func mixHex(background, foreground string, amount float64) string {
	a, b := hexChannels(background), hexChannels(foreground)
	return fmt.Sprintf("#%02x%02x%02x", int(math.Floor(a[0]+(b[0]-a[0])*amount+.5)), int(math.Floor(a[1]+(b[1]-a[1])*amount+.5)), int(math.Floor(a[2]+(b[2]-a[2])*amount+.5)))
}

// tintedText is a deep or pale shade of accent for prose on surface, a tint of
// the same accent. The foreground gives only its lightness, since its own hue can
// cancel the accent's. Both gain contrast toward black or white before they mix,
// which would otherwise wash the hue out.
func tintedText(surface, fg, accent string) string {
	ink, on := accentText(surface), []string{surface}
	c := hexChannels(fg)
	gray := int(math.Floor(c[0]*.2126 + c[1]*.7152 + c[2]*.0722 + .5))
	plain := readableColor(fmt.Sprintf("#%02x%02x%02x", gray, gray, gray), ink, on, 7)
	hue := readableColor(accent, ink, on, 7)
	text := hue
	// A muted accent takes a larger share, until its hue shows.
	for share := 4; share < 10; share++ {
		mixed := mixHex(plain, hue, float64(share)/10)
		if c := hexChannels(mixed); max(c[0], c[1], c[2])-min(c[0], c[1], c[2]) >= 20 {
			text = mixed
			break
		}
	}
	text = readableColor(text, ink, on, 7)
	// user-bubble-chip, under inline code and skills.
	return readableColor(text, ink, []string{surface, mixHex(surface, fg, .08)}, 4.5)
}
func luminance(color string) float64 {
	c := hexChannels(color)
	for i, v := range c {
		v /= 255
		if v <= .04045 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+.055)/1.055, 2.4)
		}
	}
	return c[0]*.2126 + c[1]*.7152 + c[2]*.0722
}
func contrast(first, second string) float64 {
	a, b := luminance(first), luminance(second)
	return (math.Max(a, b) + .05) / (math.Min(a, b) + .05)
}
func accentText(color string) string {
	if luminance(color) > .179 {
		return "#000000"
	}
	return "#ffffff"
}

// statusTokens takes danger, success, warning, info and Git colors from a family's
// own terminal palette, so they match its hues, then makes them readable on its
// background. Error text sits on tinted fills, so it is checked against those too.
// They gain contrast toward black or white: a soft foreground may lack it itself,
// and moving toward that would turn the color into plain text.
func statusTokens(ansi map[string]string, bg string) map[string]string {
	pick := func(name string) string {
		normal, bright := ansi[name], ansi["bright"+strings.ToUpper(name[:1])+name[1:]]
		if normal == "" {
			return bright
		}
		if bright != "" && contrast(bright, bg) > contrast(normal, bg) {
			return bright
		}
		return normal
	}
	red, green, yellow, blue := pick("red"), pick("green"), pick("yellow"), pick("blue")
	if red == "" || green == "" || yellow == "" || blue == "" {
		return nil
	}
	ink := accentText(bg)
	text := func(c string, surfaces ...string) string {
		return readableColor(c, ink, append([]string{bg}, surfaces...), 4.5)
	}
	mark := func(c string) string { return readableColor(c, ink, []string{bg}, 3) }
	danger := text(red, mixHex(bg, red, .15))
	return map[string]string{
		"destructive": danger, "danger-foreground": danger,
		"success": mark(green), "warning": mark(yellow), "warning-foreground": text(yellow),
		"info": text(blue), "git-added": text(green), "git-deleted": text(red), "git-conflict": text(red),
		"git-modified": text(yellow), "git-renamed": text(blue),
	}
}

func readableColor(start, endpoint string, surfaces []string, minimum float64) string {
	for step := 0; step <= 100; step++ {
		candidate := mixHex(start, endpoint, float64(step)/100)
		readable := true
		for _, surface := range surfaces {
			if contrast(candidate, surface) < minimum {
				readable = false
				break
			}
		}
		if readable {
			return candidate
		}
	}
	return endpoint
}
