package app

import (
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Preferences owns Desktop preferences independently of Runtime/session data.
// The settings a user edits live in config.toml and keybindings.json; what the
// Desktop remembers for the user lives in desktop-state.json. System-derived
// appearance and locale are resolved at render time, never saved as an explicit
// user choice.
type Preferences struct {
	LastChatProvider string                             `json:"lastChatProvider,omitempty"`
	ChatSelections   map[string]ChatSelectionPreference `json:"chatSelections,omitempty"`
	// HostChatSelections keeps the same choices for each SSH host, by its
	// profile ID, since a host has its own Providers and permissions.
	HostChatSelections map[string]HostChatSelections `json:"hostChatSelections,omitempty"`

	// AgentModels is the model last used with each agent picked with @, by its
	// Provider instance.
	AgentModels map[string]AgentModelPreference `json:"agentModels,omitempty"`

	ProviderModels               map[string]ProviderModelPreference `json:"providerModels,omitempty"`
	Theme                        string                             `json:"theme"`
	Language                     string                             `json:"language"`
	BrowserCookiePolicy          BrowserCookiePolicy                `json:"browserCookiePolicy"`
	Appearance                   design.AppearancePreferences       `json:"appearance"`
	Typography                   design.Typography                  `json:"typography"`
	PointerCursor                bool                               `json:"pointerCursor"`
	WrapCodeBlocks               bool                               `json:"-"`
	ShowHearthling               bool                               `json:"-"`
	SourceDiffTabs               map[string]DiffTabPreference       `json:"sourceDiffTabs,omitempty"`
	SourceCommitDrafts           map[string]string                  `json:"sourceCommitDrafts,omitempty"`
	DefaultDiffLayout            string                             `json:"defaultDiffLayout"`
	AutoSaveMode                 string                             `json:"autoSaveMode"`
	AutoSaveDelay                int                                `json:"autoSaveDelayMs"`
	DefaultExternalApplicationID *string                            `json:"defaultExternalApplicationId"`
	SidebarCollapsedProjects     map[string]bool                    `json:"sidebarCollapsedProjects,omitempty"`
	Notifications                NotificationPreferences            `json:"notifications"`
	Power                        c.PowerPreferences                 `json:"-"`
	// KeepRunning leaves the Runtime running when the desktop quits. It also
	// does while other devices may connect, whatever this says.
	KeepRunning bool `json:"-"`
	// AlwaysShowIcon shows the menu bar or tray icon also while the desktop runs.
	// Without the desktop it always shows.
	AlwaysShowIcon bool `json:"-"`
	// BackgroundNoticed is true once the person was told that Hearth goes on
	// without its window.
	BackgroundNoticed bool `json:"-"`
	// Zoom is the interface zoom in percent, one of design.ZoomLevels.
	Zoom int `json:"-"`
	// HearthlingPlace is where Hearthling stands on the Composer, from 0 at the
	// right end to 1 at the left.
	HearthlingPlace float32 `json:"-"`
	// Onboarding is true from the first launch until the person has finished
	// or skipped the pages it shows, so quitting in between keeps them.
	Onboarding bool `json:"-"`
	// OpeningSeen is true once the opening animation has played, so it plays
	// once for a new data directory and once for an earlier version's.
	OpeningSeen bool `json:"-"`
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

// HostChatSelections is what new Chats on one SSH host start with.
type HostChatSelections struct {
	LastProvider string                             `json:"lastProvider"`
	Selections   map[string]ChatSelectionPreference `json:"selections"`
}

// AgentModelPreference is a model an agent was asked to work with. The effort is
// empty if the user left it to the default.
type AgentModelPreference struct {
	ModelID         string `json:"modelId"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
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
	// FocusRequest is the last click on a file that the Tab has answered.
	FocusRequest string `json:"focusRequest,omitempty"`
	Inset        float64
	Find         map[string]string
	FindOwner    string
	Selections   map[string]DiffSelection
}

type DiffSelection struct {
	Old        bool
	Start, End int
}

// defaultPreferences are the values a fresh installation shows.
func defaultPreferences() Preferences {
	p := Preferences{Theme: "system", Language: "system", Appearance: design.DefaultAppearance(), Typography: design.DefaultTypography(), Zoom: design.DefaultZoom, PointerCursor: true, ShowHearthling: true, AutoSaveMode: "off", AutoSaveDelay: 1000, Notifications: DefaultNotificationPreferences()}
	normalizePreferences(&p)
	return p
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
	if !design.ValidZoom(p.Zoom) {
		p.Zoom = design.DefaultZoom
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
