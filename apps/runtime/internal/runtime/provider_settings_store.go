package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
)

// ProviderSettingsStore owns the Provider tables of config.toml. It keeps the
// last valid reading in memory with the bytes it came from. Reads use memory;
// Refresh rereads the file, and a write first rereads it and then replaces
// those bytes only if nothing else changed them meanwhile.
//
// Roles are the exception: each has a folder of its own beside the file, see
// hearthmateFolders. The settings list them together with the entries of the file
// that have no name.
//
// While the file is invalid the store keeps serving its last valid reading
// and refuses writes, so the UI cannot overwrite a file the user is editing.
type ProviderSettingsStore struct {
	mu     sync.Mutex
	path   string // empty keeps settings in memory only
	home   string
	raw    []byte // nil when the file does not exist
	loaded bool   // raw is what the file held at the last read
	state  providerSettingsState
	err    error // why the current file cannot be used
	// exportErr is why the previous version's Provider settings, kept in the
	// database, could not be written to the file. exportRetry tries again; a
	// refresh calls it once the file is valid and differs from exportTried,
	// the file the last attempt saw.
	exportErr     error
	exportRetry   func() error
	exportTried   []byte
	exportRunning bool
	// mates are the folders of the roles, listed as last read, and matesStamp is
	// what the folders looked like then. fileModels are the entries of AgentModels
	// that the file itself holds.
	folders    hearthmateFolders
	mates      []hearthmate
	matesStamp string
	fileModels []c.AgentModel
	// matesChanged is called after any role changed, outside the store's lock.
	matesChanged func()
	// changed receives each external edit, after the store's lock is released.
	changed func(previous, next providerSettingsState)
}

func newProviderSettingsStore(path, home string) *ProviderSettingsStore {
	s := &ProviderSettingsStore{path: path, home: home, state: defaultProviderSettingsState()}
	if path != "" {
		s.folders = newHearthmateFolders(filepath.Dir(path))
		_, _ = s.Refresh()
	}
	return s
}

// SetChanged registers the owner that applies edits made outside Hearth.
func (s *ProviderSettingsStore) SetChanged(changed func(previous, next providerSettingsState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = changed
}

// SetHearthmatesChanged registers who hears that a role changed, came or went,
// whoever did it.
func (s *ProviderSettingsStore) SetHearthmatesChanged(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.matesChanged = changed
}

// Refresh rereads the file. It reports whether the valid settings changed and
// returns the error that makes the current file unusable, if any.
func (s *ProviderSettingsStore) Refresh() (bool, error) {
	s.mu.Lock()
	previous, next, changed, err := s.refreshLocked()
	notify, matesNotify := s.changed, s.matesNotification(previous)
	var retry func() error
	if err == nil && s.exportRetry != nil && !s.exportRunning && !bytes.Equal(s.raw, s.exportTried) {
		retry, s.exportTried, s.exportRunning = s.exportRetry, s.raw, true
	}
	s.mu.Unlock()
	matesNotify()
	if changed && notify != nil {
		notify(previous, next)
	}
	if retry != nil {
		exportErr := retry()
		s.mu.Lock()
		s.exportRunning = false
		if exportErr != nil {
			s.exportErr = s.exportError(exportErr)
		} else {
			s.exportErr, s.exportRetry = nil, nil
		}
		s.mu.Unlock()
		if exportErr == nil {
			// Read what the export wrote.
			again, err := s.Refresh()
			return changed || again, err
		}
	}
	return changed, err
}

func (s *ProviderSettingsStore) refreshLocked() (previous, next providerSettingsState, changed bool, err error) {
	previous = s.state
	if s.path == "" {
		return previous, previous, false, nil
	}
	raw, err := hearthconfig.Read(s.path)
	if err != nil {
		s.err = s.invalid(err)
		return previous, previous, false, s.err
	}
	if s.loaded && (raw == nil) == (s.raw == nil) && bytes.Equal(raw, s.raw) && s.matesStamp == s.folders.stamp() {
		return previous, previous, false, s.err
	}
	s.raw, s.loaded = raw, true
	state, err := parseProviderSettings(raw, s.home)
	if err != nil {
		s.err = s.invalid(err)
		return previous, previous, false, s.err
	}
	s.err = nil
	state = s.withHearthmates(state)
	s.state = state
	return previous, state, !providerSettingsStatesEqual(previous, state), nil
}

func (s *ProviderSettingsStore) invalid(err error) error {
	var runtimeErr *c.RuntimeError
	if errors.As(err, &runtimeErr) {
		return &c.RuntimeError{Code: runtimeErr.Code, Message: s.path + " — " + runtimeErr.Message}
	}
	return &c.RuntimeError{Code: "PROVIDER_CONFIG_INVALID", Message: s.path + " — " + err.Error()}
}

// Error is why the file cannot be used, or nil.
func (s *ProviderSettingsStore) Error() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	return s.exportErr
}

// setExportError reports an export that failed on the file just read, and
// keeps retry for a later version of the file.
func (s *ProviderSettingsStore) setExportError(err error, retry func() error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exportErr, s.exportRetry, s.exportTried = s.exportError(err), retry, s.raw
}

func (s *ProviderSettingsStore) exportError(err error) error {
	return &c.RuntimeError{Code: "PROVIDER_CONFIG_INVALID",
		Message: s.path + " — Provider settings from the previous version could not be added: " + err.Error() + ". They are kept and added once the file allows it."}
}

func (s *ProviderSettingsStore) Instances() []c.ProviderInstanceConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProviderInstances(s.state.instances)
}

// Instance returns one configured instance.
func (s *ProviderSettingsStore) Instance(id string) (c.ProviderInstanceConfig, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	config, ok := s.state.instance(id)
	if !ok {
		return config, false
	}
	return cloneProviderInstances([]c.ProviderInstanceConfig{config})[0], true
}

func (s *ProviderSettingsStore) Settings() c.ProviderApplicationSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProviderApplicationSettings(s.state.settings)
}

// update rereads the file, lets edit change its bytes and the expected next
// reading, and writes the result unless the file changed in between.
func (s *ProviderSettingsStore) update(edit func(raw []byte, state providerSettingsState) ([]byte, error)) (providerSettingsState, error) {
	s.mu.Lock()
	previous, external, changed, err := s.refreshLocked()
	notify := s.changed
	result, writeErr := func() (providerSettingsState, error) {
		if err != nil {
			return providerSettingsState{}, err
		}
		raw := s.raw
		data, err := edit(slices.Clone(raw), s.state)
		if err != nil {
			return providerSettingsState{}, err
		}
		next, err := parseProviderSettings(data, s.home)
		if err != nil {
			return providerSettingsState{}, err
		}
		if s.path != "" && !bytes.Equal(data, raw) {
			if err := hearthconfig.Write(s.path, raw, data); err != nil {
				return providerSettingsState{}, providerConfigWriteError(err)
			}
		}
		next = s.withHearthmates(next)
		s.raw, s.state = data, next
		return next, nil
	}()
	matesNotify := s.matesNotification(previous)
	s.mu.Unlock()
	matesNotify()
	if changed && notify != nil {
		notify(previous, external)
	}
	return result, writeErr
}

func providerConfigWriteError(err error) error {
	switch {
	case errors.Is(err, hearthconfig.ErrConflict):
		return &c.RuntimeError{Code: "PROVIDER_CONFIG_CONFLICT", Message: "config.toml changed while saving. Try again."}
	case errors.Is(err, hearthconfig.ErrTooLarge):
		return &c.RuntimeError{Code: "PROVIDER_CONFIG_INVALID", Message: err.Error()}
	}
	return err
}

func (s *ProviderSettingsStore) UpsertInstance(config c.ProviderInstanceConfig) error {
	_, err := s.update(func(raw []byte, _ providerSettingsState) ([]byte, error) {
		return editProviderInstance(raw, &config, config.InstanceID)
	})
	return err
}

// DeleteInstance removes a non-default instance's table and reports whether
// the instance was configured.
func (s *ProviderSettingsStore) DeleteInstance(id string) (bool, error) {
	if _, isDefault := defaultProviderInstance(id); isDefault {
		return false, sshPromptError("PROVIDER_DEFAULT_DELETE", "Default Provider instances cannot be deleted.")
	}
	removed := false
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		_, removed = state.instance(id)
		return editProviderInstance(raw, nil, id)
	})
	return removed, err
}

func (s *ProviderSettingsStore) SaveSettings(value c.ProviderApplicationSettings) (*c.ProviderApplicationSettings, error) {
	next, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		return s.editSettings(raw, state, value)
	})
	if err != nil {
		return nil, err
	}
	settings := cloneProviderApplicationSettings(next.settings)
	return &settings, nil
}

// editSettings saves the roles among the settings in their folders and returns the
// file with the rest. The folders come first: if the file can't be written, a role
// is in both places rather than in none.
func (s *ProviderSettingsStore) editSettings(raw []byte, state providerSettingsState, next c.ProviderApplicationSettings) ([]byte, error) {
	previous := state.settings
	if s.path != "" {
		encoded, err := json.Marshal(next)
		if err == nil {
			_, err = c.ParseProviderApplicationSettings(encoded)
		}
		if err != nil {
			return nil, err
		}
		roles, rest := s.splitHearthmates(next.AgentModels)
		if err := s.folders.save(s.mates, roles); err != nil {
			return nil, err
		}
		previous.AgentModels, next.AgentModels = s.fileModels, rest
	}
	edits, err := providerSettingsEdits(previous, next)
	if err != nil {
		return nil, err
	}
	return applyProviderSettingsEdits(raw, edits)
}

// PatchSettings applies a validated patch to the settings the file holds now.
func (s *ProviderSettingsStore) PatchSettings(patch c.ProviderApplicationSettingsPatch) (previous, saved *c.ProviderApplicationSettings, err error) {
	next, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		current := cloneProviderApplicationSettings(state.settings)
		previous = &current
		patched, err := c.ApplyProviderApplicationSettingsPatch(current, patch)
		if err != nil {
			return nil, err
		}
		return s.editSettings(raw, state, *patched)
	})
	if err != nil {
		return nil, nil, err
	}
	settings := cloneProviderApplicationSettings(next.settings)
	return previous, &settings, nil
}

// SetSkillsDisabled records skills by their SKILL.md paths, given by catalog
// ID. Enabling them also drops hashed IDs carried over from the database.
func (s *ProviderSettingsStore) SetSkillsDisabled(skills map[string]string, disabled bool) error {
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		paths := slices.DeleteFunc(slices.Clone(state.skillPaths), func(value string) bool { return skills[disabledSkillID(value, s.home)] != "" })
		legacy := slices.DeleteFunc(slices.Clone(state.legacySkillIDs), func(value string) bool { return skills[value] != "" })
		if disabled {
			for _, path := range slices.Sorted(maps.Values(skills)) {
				paths = append(paths, abbreviateHome(path, s.home))
			}
		}
		return editDisabledSkills(raw, state, paths, legacy)
	})
	return err
}

// ForgetSkills drops the skills in deleted directories, so that installing one
// again starts enabled.
func (s *ProviderSettingsStore) ForgetSkills(deleted []string) error {
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		paths := slices.DeleteFunc(slices.Clone(state.skillPaths), func(value string) bool {
			file := resolveExisting(ExpandProviderHome(value, s.home, s.home))
			return slices.ContainsFunc(deleted, func(dir string) bool { return containsPath(dir, file) })
		})
		return editDisabledSkills(raw, state, paths, state.legacySkillIDs)
	})
	return err
}

// ResolveLegacySkills replaces the hashed IDs carried over from the database
// with the paths of the skills they name. Pass every skill the catalog found
// with a path; an ID that matches none of them names a skill that is gone.
func (s *ProviderSettingsStore) ResolveLegacySkills(paths []string) error {
	s.mu.Lock()
	pending := len(s.state.legacySkillIDs) > 0 && s.err == nil
	s.mu.Unlock()
	if !pending {
		return nil
	}
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		resolved := slices.Clone(state.skillPaths)
		for _, path := range paths {
			if slices.Contains(state.legacySkillIDs, skillID("path\x00"+path)) {
				resolved = append(resolved, abbreviateHome(path, s.home))
			}
		}
		return editDisabledSkills(raw, state, resolved, nil)
	})
	return err
}

func editDisabledSkills(raw []byte, state providerSettingsState, paths, legacy []string) ([]byte, error) {
	var err error
	if !slices.Equal(paths, state.skillPaths) {
		var value any
		if len(paths) > 0 {
			value = paths
		}
		if raw, err = hearthconfig.EditValue(raw, []string{"skills"}, "disabled", value); err != nil {
			return nil, err
		}
	}
	if !slices.Equal(legacy, state.legacySkillIDs) {
		var value any
		if len(legacy) > 0 {
			value = legacy
		}
		if raw, err = hearthconfig.EditValue(raw, []string{"skills"}, "legacy_disabled_ids", value); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

func abbreviateHome(path, home string) string {
	if home == "" || home == "/" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}

func cloneProviderInstances(configs []c.ProviderInstanceConfig) []c.ProviderInstanceConfig {
	result := make([]c.ProviderInstanceConfig, len(configs))
	for i, config := range configs {
		config.LaunchArgs = slices.Clone(config.LaunchArgs)
		if config.TerminalLaunchArgs != nil {
			args := slices.Clone(*config.TerminalLaunchArgs)
			config.TerminalLaunchArgs = &args
		}
		config.EnvironmentVariables = slices.Clone(config.EnvironmentVariables)
		result[i] = config
	}
	return result
}

func cloneProviderApplicationSettings(value c.ProviderApplicationSettings) c.ProviderApplicationSettings {
	value.DisabledSkillIDs = slices.Clone(value.DisabledSkillIDs)
	if value.DisabledPluginIDs != nil {
		ids := slices.Clone(*value.DisabledPluginIDs)
		value.DisabledPluginIDs = &ids
	}
	return value
}

func providerSettingsStatesEqual(left, right providerSettingsState) bool {
	a, errA := json.Marshal([]any{left.instances, left.settings})
	b, errB := json.Marshal([]any{right.instances, right.settings})
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// LegacyShadowHomes returns, by instance, the Codex shadow homes earlier
// releases signed in from.
func (s *ProviderSettingsStore) LegacyShadowHomes() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil
	}
	return maps.Clone(s.state.legacyShadowHomes)
}

// ForgetLegacyShadowHome removes shadow_home from an instance once its
// sign-in moved into an account. Its directory stays.
func (s *ProviderSettingsStore) ForgetLegacyShadowHome(id string) error {
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		if state.legacyShadowHomes[id] == "" {
			return raw, nil
		}
		return hearthconfig.EditValue(raw, []string{"providers", "instances", id}, "shadow_home", nil)
	})
	return err
}
