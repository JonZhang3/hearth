package app

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

// uiConfigTables are the tables of config.toml the Desktop owns. The Runtime
// owns the others and the Desktop leaves them alone.
var uiConfigTables = []string{"general", "appearance", "editor", "diff", "browser", "open_in", "notifications", "power", "model_picker"}

// configEntry is one key of config.toml. A nil value removes the key.
type configEntry struct {
	table []string
	key   string
	value any
}

func configID(table []string, key string) string {
	return strings.Join(append(slices.Clone(table), key), "\x1f")
}

// uiSetting maps one fixed key of config.toml to a field of Preferences. get
// returns the value as TOML decodes it; set reports whether value is valid.
type uiSetting struct {
	table []string
	key   string
	get   func(*Preferences) any
	set   func(*Preferences, any) bool
}

func enumSetting(table []string, key string, values []string, field func(*Preferences) *string) uiSetting {
	return uiSetting{table, key, func(p *Preferences) any { return *field(p) }, func(p *Preferences, v any) bool {
		s, ok := v.(string)
		if ok && slices.Contains(values, s) {
			*field(p) = s
		}
		return ok && slices.Contains(values, s)
	}}
}

func boolSetting(table []string, key string, field func(*Preferences) *bool) uiSetting {
	return uiSetting{table, key, func(p *Preferences) any { return *field(p) }, func(p *Preferences, v any) bool {
		b, ok := v.(bool)
		if ok {
			*field(p) = b
		}
		return ok
	}}
}

func intSetting(table []string, key string, low, high int, field func(*Preferences) *int) uiSetting {
	return uiSetting{table, key, func(p *Preferences) any { return int64(*field(p)) }, func(p *Preferences, v any) bool {
		n, ok := v.(int64)
		ok = ok && n >= int64(low) && n <= int64(high)
		if ok {
			*field(p) = int(n)
		}
		return ok
	}}
}

func fontsSetting(key string, field func(*Preferences) *[]string) uiSetting {
	return uiSetting{[]string{"appearance", "fonts"}, key, func(p *Preferences) any { return stringList(*field(p)) }, func(p *Preferences, v any) bool {
		names, ok := stringsOf(v)
		if ok {
			*field(p) = design.NormalizeFontFamilies(names)
		}
		return ok
	}}
}

var uiSettings = func() []uiSetting {
	appearance, fonts, notifications := []string{"appearance"}, []string{"appearance", "fonts"}, []string{"notifications"}
	sounds := []string{"system"}
	for _, sound := range NotificationSounds {
		sounds = append(sounds, sound.ID)
	}
	return []uiSetting{
		enumSetting([]string{"general"}, "language", []string{"system", "en", "ja", "zh-CN", "zh-TW", "zh-HK"}, func(p *Preferences) *string { return &p.Language }),
		enumSetting(appearance, "theme", []string{"system", "light", "dark"}, func(p *Preferences) *string { return &p.Theme }),
		{appearance, "palette", func(p *Preferences) any { return p.Appearance.Series }, func(p *Preferences, v any) bool {
			s, ok := v.(string)
			ok = ok && design.GetColorTheme(s).ID == s
			if ok {
				p.Appearance.Series = s
			}
			return ok
		}},
		{appearance, "zoom", func(p *Preferences) any { return int64(p.Zoom) }, func(p *Preferences, v any) bool {
			percent, ok := v.(int64)
			ok = ok && design.ValidZoom(int(percent))
			if ok {
				p.Zoom = int(percent)
			}
			return ok
		}},
		boolSetting(appearance, "pointer_cursor", func(p *Preferences) *bool { return &p.PointerCursor }),
		boolSetting(appearance, "wrap_code_blocks", func(p *Preferences) *bool { return &p.WrapCodeBlocks }),
		boolSetting(appearance, "show_hearthling", func(p *Preferences) *bool { return &p.ShowHearthling }),
		intSetting(fonts, "ui_size", design.MinUIFontSize, design.MaxUIFontSize, func(p *Preferences) *int { return &p.Typography.UISize }),
		intSetting(fonts, "code_size", design.MinCodeFontSize, design.MaxCodeFontSize, func(p *Preferences) *int { return &p.Typography.CodeSize }),
		fontsSetting("ui", func(p *Preferences) *[]string { return &p.Typography.UIFamilies }),
		fontsSetting("code", func(p *Preferences) *[]string { return &p.Typography.CodeFamilies }),
		enumSetting([]string{"editor"}, "auto_save", []string{"off", "after-delay", "on-focus-change", "on-window-change"}, func(p *Preferences) *string { return &p.AutoSaveMode }),
		intSetting([]string{"editor"}, "auto_save_delay_ms", 100, 60000, func(p *Preferences) *int { return &p.AutoSaveDelay }),
		enumSetting([]string{"diff"}, "layout", []string{"side-by-side", "inline"}, func(p *Preferences) *string { return &p.DefaultDiffLayout }),
		{[]string{"browser"}, "cookies", func(p *Preferences) any { return string(p.BrowserCookiePolicy) }, func(p *Preferences, v any) bool {
			s, ok := v.(string)
			ok = ok && BrowserCookiePolicy(s).Normalize() == BrowserCookiePolicy(s)
			if ok {
				p.BrowserCookiePolicy = BrowserCookiePolicy(s)
			}
			return ok
		}},
		{[]string{"open_in"}, "default_app", func(p *Preferences) any {
			if p.DefaultExternalApplicationID == nil {
				return nil
			}
			return *p.DefaultExternalApplicationID
		}, func(p *Preferences, v any) bool {
			s, ok := v.(string)
			ok = ok && c.IsExternalApplicationID(s)
			if ok {
				p.DefaultExternalApplicationID = &s
			}
			return ok
		}},
		enumSetting(notifications, "timing", []string{"never", "when-unfocused", "always"}, func(p *Preferences) *string { return &p.Notifications.Timing }),
		boolSetting(notifications, "permission", func(p *Preferences) *bool { return &p.Notifications.PermissionEnabled }),
		boolSetting(notifications, "question", func(p *Preferences) *bool { return &p.Notifications.QuestionEnabled }),
		enumSetting(notifications, "sound", sounds, func(p *Preferences) *string { return &p.Notifications.Sound }),
		intSetting(notifications, "volume", 0, 100, func(p *Preferences) *int { return &p.Notifications.SoundVolume }),
		boolSetting([]string{"background"}, "keep_running", func(p *Preferences) *bool { return &p.KeepRunning }),
		boolSetting([]string{"background"}, "always_show_icon", func(p *Preferences) *bool { return &p.AlwaysShowIcon }),
		boolSetting([]string{"power"}, "prevent_sleep", func(p *Preferences) *bool { return &p.Power.PreventSleep }),
		boolSetting([]string{"power"}, "keep_awake_on_lid_close", func(p *Preferences) *bool { return &p.Power.KeepAwakeOnLidClose }),
	}
}()

var colorFields = []string{"accent", "background", "foreground"}

func stringList(values []string) []any {
	list := make([]any, len(values))
	for i, v := range values {
		list[i] = v
	}
	return list
}

func stringsOf(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	result := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		result = append(result, s)
	}
	return result, true
}

// uiConfigEntries lists the keys config.toml holds for p: only values that
// differ from the defaults.
func uiConfigEntries(p *Preferences) map[string]configEntry {
	defaults := defaultPreferences()
	entries := map[string]configEntry{}
	for _, s := range uiSettings {
		value := s.get(p)
		if value != nil && !reflect.DeepEqual(value, s.get(&defaults)) {
			entries[configID(s.table, s.key)] = configEntry{s.table, s.key, value}
		}
	}
	for series, modes := range p.Appearance.Overrides {
		for mode, colors := range modes {
			for field, color := range colors {
				table := []string{"appearance", "colors", series, string(mode)}
				entries[configID(table, field)] = configEntry{table, field, color}
			}
		}
	}
	for instance, models := range p.ProviderModels {
		table := []string{"model_picker", instance}
		if len(models.Ordered) > 0 {
			entries[configID(table, "order")] = configEntry{table, "order", stringList(models.Ordered)}
		}
		if len(models.Hidden) > 0 {
			entries[configID(table, "hidden")] = configEntry{table, "hidden", stringList(models.Hidden)}
		}
	}
	return entries
}

// readUIConfig applies the Desktop tables of a parsed config.toml to p. A
// value that is not valid leaves its default and is reported; so is a key it
// does not know. It returns the values it read, by configID.
func readUIConfig(doc map[string]any, p *Preferences) (map[string]any, []string) {
	seen := map[string]any{}
	var problems []string
	invalid := func(path []string) { problems = append(problems, strings.Join(path, ".")+": invalid value") }
	unknown := func(path []string) { problems = append(problems, strings.Join(path, ".")+": unknown setting") }
	known := map[string]bool{}
	for _, s := range uiSettings {
		known[configID(s.table, s.key)] = true
		table, ok := tableAt(doc, s.table)
		if !ok {
			continue
		}
		value, exists := table[s.key]
		if !exists {
			continue
		}
		seen[configID(s.table, s.key)] = value
		if !s.set(p, value) {
			invalid(append(slices.Clone(s.table), s.key))
		}
	}
	for _, name := range uiConfigTables {
		raw, exists := doc[name]
		if !exists {
			continue
		}
		table, ok := raw.(map[string]any)
		if !ok {
			invalid([]string{name})
			continue
		}
		for _, key := range sortedKeys(table) {
			path := []string{name, key}
			switch {
			case name == "appearance" && key == "fonts":
				fonts, ok := table[key].(map[string]any)
				if !ok {
					invalid(path)
					continue
				}
				for _, font := range sortedKeys(fonts) {
					if !known[configID(path, font)] {
						unknown(append(path, font))
					}
				}
			case name == "appearance" && key == "colors":
				problems = append(problems, readColors(table[key], p, seen)...)
			case name == "model_picker":
				problems = append(problems, readModelPicker(key, table[key], p, seen)...)
			case !known[configID([]string{name}, key)]:
				unknown(path)
			}
		}
	}
	return seen, problems
}

func readColors(raw any, p *Preferences, seen map[string]any) []string {
	var problems []string
	families, ok := raw.(map[string]any)
	if !ok {
		return []string{"appearance.colors: invalid value"}
	}
	for _, series := range sortedKeys(families) {
		path := []string{"appearance", "colors", series}
		modes, ok := families[series].(map[string]any)
		if !ok || design.GetColorTheme(series).ID != series {
			problems = append(problems, strings.Join(path, ".")+": unknown palette")
			continue
		}
		for _, mode := range sortedKeys(modes) {
			colors, ok := modes[mode].(map[string]any)
			if !ok || mode != string(design.Light) && mode != string(design.Dark) {
				problems = append(problems, strings.Join(append(path, mode), ".")+": expected light or dark")
				continue
			}
			for _, field := range sortedKeys(colors) {
				table := append(slices.Clone(path), mode)
				key := strings.Join(append(slices.Clone(table), field), ".")
				if !slices.Contains(colorFields, field) {
					problems = append(problems, key+": unknown setting")
					continue
				}
				seen[configID(table, field)] = colors[field]
				value, _ := colors[field].(string)
				color := design.NormalizeThemeColor(value)
				if color == "" {
					problems = append(problems, key+": invalid value")
					continue
				}
				if p.Appearance.Overrides == nil {
					p.Appearance.Overrides = map[string]map[design.ColorMode]design.ColorOverrides{}
				}
				if p.Appearance.Overrides[series] == nil {
					p.Appearance.Overrides[series] = map[design.ColorMode]design.ColorOverrides{}
				}
				if p.Appearance.Overrides[series][design.ColorMode(mode)] == nil {
					p.Appearance.Overrides[series][design.ColorMode(mode)] = design.ColorOverrides{}
				}
				p.Appearance.Overrides[series][design.ColorMode(mode)][field] = color
			}
		}
	}
	return problems
}

// An instance that no longer exists keeps its table: the order applies again
// if an instance with that ID is added back.
func readModelPicker(instance string, raw any, p *Preferences, seen map[string]any) []string {
	path := "model_picker." + instance
	table, ok := raw.(map[string]any)
	if !ok {
		return []string{path + ": invalid value"}
	}
	var problems []string
	var models ProviderModelPreference
	for _, key := range sortedKeys(table) {
		if key != "order" && key != "hidden" {
			problems = append(problems, path+"."+key+": unknown setting")
			continue
		}
		seen[configID([]string{"model_picker", instance}, key)] = table[key]
		ids, ok := stringsOf(table[key])
		if !ok {
			problems = append(problems, path+"."+key+": invalid value")
			continue
		}
		if key == "order" {
			models.Ordered = ids
		} else {
			models.Hidden = ids
		}
	}
	if len(models.Ordered) > 0 || len(models.Hidden) > 0 {
		if p.ProviderModels == nil {
			p.ProviderModels = map[string]ProviderModelPreference{}
		}
		p.ProviderModels[instance] = models
	}
	return problems
}

func tableAt(doc map[string]any, path []string) (map[string]any, bool) {
	table := doc
	for _, key := range path {
		next, ok := table[key].(map[string]any)
		if !ok {
			return nil, false
		}
		table = next
	}
	return table, true
}

// valueAt reads one key from a parsed config.toml.
func valueAt(doc map[string]any, table []string, key string) any {
	t, ok := tableAt(doc, table)
	if !ok {
		return nil
	}
	return t[key]
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func parseConfigDocument(raw []byte) (map[string]any, error) {
	doc := map[string]any{}
	if err := toml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("config.toml is not valid TOML: %w", err)
	}
	return doc, nil
}
