package runtime

import (
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *SQLiteStorage) GetProviderApplicationSettings() (*c.ProviderApplicationSettings, error) {
	settings := s.providers.Settings()
	if err := s.providers.Error(); err != nil {
		settings.ConfigError = strings.TrimSpace(err.Error() + "\n" + settings.ConfigError)
	}
	return &settings, nil
}

func (s *SQLiteStorage) SaveProviderApplicationSettings(value c.ProviderApplicationSettings) (*c.ProviderApplicationSettings, error) {
	return s.providers.SaveSettings(value)
}

// patchProviderApplicationSettings applies a patch to the settings the file
// holds when it is written, so edits made elsewhere to other keys survive.
func (s *SQLiteStorage) patchProviderApplicationSettings(patch c.ProviderApplicationSettingsPatch) (previous, saved *c.ProviderApplicationSettings, err error) {
	return s.providers.PatchSettings(patch)
}
