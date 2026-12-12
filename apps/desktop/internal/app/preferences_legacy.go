package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// readLegacyPreferences reads preferences.json and power-preferences.json,
// which earlier versions wrote. Each property is read on its own, as they
// were then: one damaged field cannot erase another.
func readLegacyPreferences(root string) (Preferences, bool) {
	value := defaultPreferences()
	raw, err := os.ReadFile(filepath.Join(root, "preferences.json"))
	found := err == nil
	if found {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil {
			for key, target := range map[string]any{"lastChatProvider": &value.LastChatProvider, "chatSelections": &value.ChatSelections, "providerModels": &value.ProviderModels, "theme": &value.Theme, "language": &value.Language, "browserCookiePolicy": &value.BrowserCookiePolicy, "typography": &value.Typography, "pointerCursor": &value.PointerCursor, "defaultDiffLayout": &value.DefaultDiffLayout, "sourceCommitDrafts": &value.SourceCommitDrafts, "sourceDiffTabs": &value.SourceDiffTabs, "autoSaveMode": &value.AutoSaveMode, "autoSaveDelayMs": &value.AutoSaveDelay, "defaultExternalApplicationId": &value.DefaultExternalApplicationID, "sidebarCollapsedProjects": &value.SidebarCollapsedProjects, "shortcuts": &value.Shortcuts} {
				_ = json.Unmarshal(fields[key], target)
			}
			value.Appearance = design.ReadAppearance(fields["appearance"])
			var notifications map[string]json.RawMessage
			if json.Unmarshal(fields["notifications"], &notifications) == nil {
				for key, target := range map[string]any{"timing": &value.Notifications.Timing, "permissionEnabled": &value.Notifications.PermissionEnabled, "questionEnabled": &value.Notifications.QuestionEnabled, "sound": &value.Notifications.Sound, "soundVolume": &value.Notifications.SoundVolume} {
					_ = json.Unmarshal(notifications[key], target)
				}
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, "power-preferences.json")); err == nil {
		found = true
		if power, err := c.ParsePowerPreferences(raw); err == nil {
			value.Power = *power
		}
	}
	normalizePreferences(&value)
	return value, found
}

// migrate moves the earlier files' values: settings to config.toml, shortcuts
// to keybindings.json, the rest to desktop-state.json. A value config.toml or
// keybindings.json already holds is kept, so running it again after an
// interruption never undoes a newer edit. The earlier files go last.
func (s *PreferenceStore) migrate(legacy Preferences) error {
	if err := s.migrateConfig(legacy); err != nil {
		return err
	}
	if err := s.migrateKeys(legacy); err != nil {
		return err
	}
	if err := writeFileAtomic(s.path("desktop-state.json"), stateBytes(legacy)); err != nil {
		return err
	}
	for _, name := range []string{"preferences.json", "power-preferences.json"} {
		if err := os.Remove(s.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *PreferenceStore) migrateConfig(legacy Preferences) error {
	path := s.path("config.toml")
	entries := uiConfigEntries(&legacy)
	ids := sortedKeys(entries)
	for range conflictRetries {
		raw, err := hearthconfig.Read(path)
		if err != nil {
			return err
		}
		doc, err := parseConfigDocument(raw)
		if err != nil {
			return err
		}
		edited := raw
		for _, id := range ids {
			entry := entries[id]
			if valueAt(doc, entry.table, entry.key) != nil {
				continue
			}
			if edited, err = hearthconfig.EditValue(edited, entry.table, entry.key, entry.value); err != nil {
				return fmt.Errorf("config.toml: %w", err)
			}
		}
		if string(edited) == string(raw) {
			return nil
		}
		if _, err := parseConfigDocument(edited); err != nil {
			return err
		}
		err = hearthconfig.Write(path, raw, edited)
		if !errors.Is(err, hearthconfig.ErrConflict) {
			return err
		}
	}
	return hearthconfig.ErrConflict
}

func (s *PreferenceStore) migrateKeys(legacy Preferences) error {
	path := s.path("keybindings.json")
	if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var data []byte
	for _, platform := range slices.Sorted(maps.Keys(legacy.Shortcuts)) {
		list := keybindingList(platform, legacy.Shortcuts[platform])
		if len(list) == 0 {
			continue
		}
		var err error
		if data, err = replaceKeybindingGroup(data, platform, list); err != nil {
			return err
		}
	}
	if data == nil {
		return nil
	}
	err := hearthconfig.Write(path, nil, data)
	if errors.Is(err, hearthconfig.ErrConflict) {
		return nil
	}
	return err
}
