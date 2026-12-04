package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Preferences owns Renderer preferences independently of Runtime/session data.
// System-derived appearance and locale are resolved at render time, never saved
// as an explicit user choice.
type Preferences struct {
	LastChatProvider string                             `json:"lastChatProvider,omitempty"`
	ChatSelections   map[string]ChatSelectionPreference `json:"chatSelections,omitempty"`

	ProviderModels               map[string]ProviderModelPreference `json:"providerModels,omitempty"`
	Theme                        string                             `json:"theme"`
	Language                     string                             `json:"language"`
	BrowserCookiePolicy          BrowserCookiePolicy                `json:"browserCookiePolicy"`
	Appearance                   design.AppearancePreferences       `json:"appearance"`
	Typography                   design.Typography                  `json:"typography"`
	PointerCursor                bool                               `json:"pointerCursor"`
	SourceDiffTabs               map[string]DiffTabPreference       `json:"sourceDiffTabs,omitempty"`
	SourceCommitDrafts           map[string]string                  `json:"sourceCommitDrafts,omitempty"`
	DefaultDiffLayout            string                             `json:"defaultDiffLayout"`
	AutoSaveMode                 string                             `json:"autoSaveMode"`
	AutoSaveDelay                int                                `json:"autoSaveDelayMs"`
	DefaultExternalApplicationID *string                            `json:"defaultExternalApplicationId"`
	SidebarCollapsedProjects     map[string]bool                    `json:"sidebarCollapsedProjects,omitempty"`
	Notifications                NotificationPreferences            `json:"notifications"`
	// Shortcuts keeps overrides per platform so a synced file never applies
	// macOS bindings on Windows or Linux.
	Shortcuts map[shortcuts.Platform]map[string][]shortcuts.StoredBinding `json:"shortcuts,omitempty"`
}

// ChatSelectionPreference is the last successful explicit configuration for a Provider.
type ChatSelectionPreference struct {
	ModelID               string         `json:"modelId"`
	ModelOptions          map[string]any `json:"modelOptions,omitempty"`
	RuntimeMode           string         `json:"runtimeMode"`
	AutoAcceptPermissions bool           `json:"autoAcceptPermissions,omitempty"`
}

// ProviderModelPreference is presentation-only; persisted Chat selections are unchanged.
type ProviderModelPreference struct {
	Ordered []string `json:"orderedIds,omitempty"`
	Hidden  []string `json:"hiddenIds,omitempty"`
}

// DiffTabPreference stores read-only presentation separately from tab content.
type DiffTabPreference struct {
	Inline, Wrap, Full, Words, Ignore, Expand bool
	// Old saved layouts retain their effective choice until the user changes it.
	FollowDefaultLayout bool `json:"followDefaultLayout,omitempty"`
	Open                map[string]bool
	Focus, Anchor       string
	Inset               float64
	Find                map[string]string
	FindOwner           string
	Selections          map[string]DiffSelection
}

type DiffSelection struct {
	Old        bool
	Start, End int
}

type PreferenceStore struct {
	Current Preferences
	path    string
	report  func(error)
}

// OpenPreferences recovers usable fields without making storage a UI prerequisite.
func OpenPreferences(path string, report func(error)) *PreferenceStore {
	if !filepath.IsAbs(path) {
		panic("absolute preference path required")
	}
	value := Preferences{Theme: "system", Language: "system", Appearance: design.DefaultAppearance(), Typography: design.DefaultTypography(), PointerCursor: true, AutoSaveMode: "off", AutoSaveDelay: 1000, Notifications: DefaultNotificationPreferences()}
	if raw, err := os.ReadFile(path); err == nil {
		// Read each property independently: one damaged field cannot erase another
		// explicit setting, including theme overrides and ordered fallback fonts.
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil {
			for key, target := range map[string]any{"lastChatProvider": &value.LastChatProvider, "chatSelections": &value.ChatSelections, "providerModels": &value.ProviderModels, "theme": &value.Theme, "language": &value.Language, "browserCookiePolicy": &value.BrowserCookiePolicy, "typography": &value.Typography, "pointerCursor": &value.PointerCursor, "defaultDiffLayout": &value.DefaultDiffLayout, "sourceCommitDrafts": &value.SourceCommitDrafts, "sourceDiffTabs": &value.SourceDiffTabs, "autoSaveMode": &value.AutoSaveMode, "autoSaveDelayMs": &value.AutoSaveDelay, "defaultExternalApplicationId": &value.DefaultExternalApplicationID, "sidebarCollapsedProjects": &value.SidebarCollapsedProjects, "shortcuts": &value.Shortcuts} {
				_ = json.Unmarshal(fields[key], target)
			}
			value.Appearance = design.ReadAppearance(fields["appearance"])
			// Restore each notification setting independently of malformed siblings.
			var notifications map[string]json.RawMessage
			if json.Unmarshal(fields["notifications"], &notifications) == nil {
				for key, target := range map[string]any{"timing": &value.Notifications.Timing, "permissionEnabled": &value.Notifications.PermissionEnabled, "questionEnabled": &value.Notifications.QuestionEnabled, "sound": &value.Notifications.Sound, "soundVolume": &value.Notifications.SoundVolume} {
					_ = json.Unmarshal(notifications[key], target)
				}
			}
		}
	}
	normalizePreferences(&value)
	return &PreferenceStore{Current: value, path: path, report: report}
}

func normalizePreferences(p *Preferences) {
	p.BrowserCookiePolicy = p.BrowserCookiePolicy.Normalize()
	if !slices.Contains([]string{"system", "light", "dark"}, p.Theme) {
		p.Theme = "system"
	}
	if !slices.Contains([]string{"system", "en", "ja", "zh-CN", "zh-TW", "zh-HK"}, p.Language) {
		p.Language = "system"
	}
	if p.Typography.UISize < design.MinUIFontSize || p.Typography.UISize > design.MaxUIFontSize {
		p.Typography.UISize = design.DefaultUIFontSize
	}
	if p.Typography.CodeSize < design.MinCodeFontSize || p.Typography.CodeSize > design.MaxCodeFontSize {
		p.Typography.CodeSize = design.DefaultCodeFontSize
	}
	p.Typography.UIFamilies = design.NormalizeFontFamilies(p.Typography.UIFamilies)
	p.Typography.CodeFamilies = design.NormalizeFontFamilies(p.Typography.CodeFamilies)
	if !slices.Contains([]string{"off", "after-delay", "on-focus-change", "on-window-change"}, p.AutoSaveMode) {
		p.AutoSaveMode = "off"
	}
	if p.DefaultDiffLayout != "inline" {
		p.DefaultDiffLayout = "side-by-side"
	}
	p.AutoSaveDelay = min(60000, max(100, p.AutoSaveDelay))
	p.Notifications.Normalize()
	for platform, raw := range p.Shortcuts {
		if !slices.Contains([]shortcuts.Platform{shortcuts.Darwin, shortcuts.Windows, shortcuts.Linux}, platform) {
			delete(p.Shortcuts, platform)
			continue
		}
		p.Shortcuts[platform] = shortcuts.Store(shortcuts.Sanitize(shortcuts.Load(raw), platform))
	}
	if p.DefaultExternalApplicationID != nil && !c.IsExternalApplicationID(*p.DefaultExternalApplicationID) {
		p.DefaultExternalApplicationID = nil
	}
}

// Update publishes the selected preference even if persistence is unavailable,
// while reporting the failure. Atomic replacement never leaves half a document.
func (s *PreferenceStore) Update(edit func(*Preferences)) {
	s.UpdateChecked(edit, nil)
}

// UpdateChecked is Update for settings whose page reports a failed save, as
// the original keymap does. The edit stays published for this session.
func (s *PreferenceStore) UpdateChecked(edit func(*Preferences), failed func(error)) {
	edit(&s.Current)
	normalizePreferences(&s.Current)
	err := func() error {
		raw, err := json.Marshal(s.Current)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
			return err
		}
		file, err := os.CreateTemp(filepath.Dir(s.path), ".preferences-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(file.Name()) }()
		if _, err = file.Write(raw); err != nil {
			_ = file.Close()
			return err
		}
		if err = file.Close(); err != nil {
			return err
		}
		return os.Rename(file.Name(), s.path)
	}()
	if err != nil && s.report != nil {
		s.report(err)
	}
	if err != nil && failed != nil {
		failed(err)
	}
}

// ResolveDefaultExternalApplication falls back for presentation without erasing
// an explicit choice when its application was temporarily uninstalled.
func ResolveDefaultExternalApplication(preferred *string, available []c.AvailableExternalApplication) string {
	if preferred != nil {
		for _, application := range available {
			if application.ID == *preferred {
				return *preferred
			}
		}
	}
	if len(available) > 0 {
		return available[0].ID
	}
	return ""
}
