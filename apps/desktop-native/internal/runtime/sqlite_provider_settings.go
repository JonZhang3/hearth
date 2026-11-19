package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

var retiredCommitMessagePrompts = map[string]bool{
	"Return one JSON object with exactly two string fields: \"subject\" and \"body\".\nThe subject must be imperative, specific, at most 72 characters, and have no trailing period.\nThe body may be empty. When present, explain why the change was made instead of repeating the patch. Do not include Git trailers. Do not wrap the JSON in Markdown.": true,
	"Write a concise Git commit message that accurately describes the supplied changes.\nExplain the reason for the changes when useful, without repeating the patch or adding Git trailers.":                                                                                                                                                              true,
}

// GetProviderApplicationSettings falls back for malformed documents, not database
// failures. Retired built-in prompts migrate without replacing custom instructions.
func (s *SQLiteStorage) GetProviderApplicationSettings() (*c.ProviderApplicationSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getProviderApplicationSettingsLocked()
}

func (s *SQLiteStorage) getProviderApplicationSettingsLocked() (*c.ProviderApplicationSettings, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), "SELECT settings_json FROM provider_application_settings WHERE singleton_id = 1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return c.ParseProviderApplicationSettings([]byte(`{}`))
	}
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProviderApplicationSettings([]byte(raw))
	if err != nil {
		return c.ParseProviderApplicationSettings([]byte(`{}`))
	}
	if retiredCommitMessagePrompts[value.CommitMessagePrompt] {
		value.CommitMessagePrompt = ""
		// Original read-time migration remains usable even on a read-only database.
		if saved, err := s.saveProviderApplicationSettingsLocked(*value); err == nil {
			return saved, nil
		}
	}
	return value, nil
}

// patchProviderApplicationSettings merges under the same lock as probe defaults.
func (s *SQLiteStorage) patchProviderApplicationSettings(patch c.ProviderApplicationSettingsPatch) (previous, saved *c.ProviderApplicationSettings, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, err = s.getProviderApplicationSettingsLocked()
	if err != nil {
		return nil, nil, err
	}
	next, err := c.ApplyProviderApplicationSettingsPatch(*previous, patch)
	if err != nil {
		return nil, nil, err
	}
	saved, err = s.saveProviderApplicationSettingsLocked(*next)
	return
}

func (s *SQLiteStorage) seedProviderModelSelections(selection *c.ModelSelection) (*c.ProviderApplicationSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.getProviderApplicationSettingsLocked()
	if err != nil || selection == nil || current.DefaultChatModel != nil && current.CommitMessageModel != nil {
		return current, err
	}
	if current.DefaultChatModel == nil {
		current.DefaultChatModel = selection
	}
	if current.CommitMessageModel == nil {
		current.CommitMessageModel = selection
	}
	return s.saveProviderApplicationSettingsLocked(*current)
}

func (s *SQLiteStorage) SaveProviderApplicationSettings(value c.ProviderApplicationSettings) (*c.ProviderApplicationSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveProviderApplicationSettingsLocked(value)
}
func (s *SQLiteStorage) saveProviderApplicationSettingsLocked(value c.ProviderApplicationSettings) (*c.ProviderApplicationSettings, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	normalized, err := c.ParseProviderApplicationSettings(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_application_settings(singleton_id, settings_json, updated_at) VALUES (1, ?, ?) ON CONFLICT(singleton_id) DO UPDATE SET settings_json=excluded.settings_json, updated_at=excluded.updated_at`, string(raw), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return nil, err
	}
	return normalized, nil
}
