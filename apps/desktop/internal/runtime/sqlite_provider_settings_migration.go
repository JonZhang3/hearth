package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

// migrateProviderSettings moves Provider instances and settings to config.toml
// and drops the Provider tables that only caches or nothing read. The file is
// written before the migration commits; if the commit fails, the next attempt
// finds the Provider tables in the file and keeps them. A file that cannot be
// read, parsed or written does not stop the upgrade: the instances and
// settings stay in their tables until a later start exports them.
func migrateProviderSettings(ctx context.Context, s *SQLiteStorage) error {
	exported := true
	if s.path != "" && s.path != ":memory:" {
		legacy, err := readLegacyProviderSettings(ctx, s)
		exported = err == nil && exportProviderSettings(s.configPath(), legacy, false) == nil
	}
	// Rebuild each table under its own name from a temporary copy: a rename
	// reloads the whole schema, which costs more than the rest of the upgrade.
	for _, statement := range []string{
		// A selection of another instance's account, or of no account, meant
		// the Provider's own sign-in; it is dropped.
		`CREATE TEMP TABLE provider_accounts_copy AS
		  SELECT a.account_id, a.provider_instance_id, a.provider_kind, a.snapshot_json, a.auth_path, a.created_at, a.updated_at,
		    EXISTS (SELECT 1 FROM provider_account_selections s WHERE s.provider_instance_id = a.provider_instance_id AND s.account_id = a.account_id) AS selected
		  FROM provider_accounts a`,
		`CREATE TEMP TABLE provider_codex_reset_attempts_copy AS SELECT provider_instance_id, provider_account_id, request_id, offer_revision, created_at FROM provider_codex_reset_attempts`,
		`CREATE TEMP TABLE mcp_associations_copy AS SELECT provider_instance_id, target, name, group_id, fingerprint FROM mcp_associations`,
		`DROP TABLE provider_codex_reset_attempts`,
		`DROP TABLE provider_account_selections`,
		`DROP TABLE provider_accounts`,
		`DROP TABLE mcp_associations`,
		`DROP TABLE provider_snapshot_cache`,
		`DROP TABLE provider_model_catalogs`,
		`DROP TABLE provider_turns`,
		`CREATE TABLE provider_accounts (
            account_id TEXT PRIMARY KEY,
            provider_instance_id TEXT NOT NULL,
            provider_kind TEXT NOT NULL CHECK (provider_kind IN ('codex', 'claude')),
            snapshot_json TEXT NOT NULL,
            auth_path TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1))
          )`,
		`CREATE INDEX provider_accounts_instance_updated ON provider_accounts(provider_instance_id, updated_at DESC, account_id)`,
		`CREATE UNIQUE INDEX provider_accounts_selected ON provider_accounts(provider_instance_id) WHERE selected = 1`,
		`CREATE TABLE provider_codex_reset_attempts (
            provider_instance_id TEXT NOT NULL,
            provider_account_id TEXT NOT NULL,
            request_id TEXT NOT NULL,
            offer_revision TEXT NOT NULL,
            created_at TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, provider_account_id)
          )`,
		`CREATE TABLE mcp_associations (
            provider_instance_id TEXT NOT NULL,
            target TEXT NOT NULL, name TEXT NOT NULL, group_id TEXT NOT NULL, fingerprint TEXT,
            PRIMARY KEY(provider_instance_id, target, name)
          )`,
		`INSERT INTO provider_accounts SELECT * FROM temp.provider_accounts_copy`,
		`INSERT INTO provider_codex_reset_attempts SELECT * FROM temp.provider_codex_reset_attempts_copy`,
		`INSERT INTO mcp_associations SELECT * FROM temp.mcp_associations_copy`,
		`DROP TABLE temp.provider_accounts_copy`,
		`DROP TABLE temp.provider_codex_reset_attempts_copy`,
		`DROP TABLE temp.mcp_associations_copy`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if exported {
		return dropExportedProviderSettings(ctx, s)
	}
	return nil
}

func (s *SQLiteStorage) configPath() string {
	return filepath.Join(filepath.Dir(s.path), "config.toml")
}

func dropExportedProviderSettings(ctx context.Context, s *SQLiteStorage) error {
	for _, statement := range []string{`DROP TABLE provider_application_settings`, `DROP TABLE provider_instances`} {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// finishProviderSettingsExport retries an export the upgrade could not make,
// and drops the Provider tables once config.toml holds them. The user may
// have written Provider tables meanwhile, so the retry adds only what the
// file lacks. While it keeps failing, Provider settings show why. lock
// guards each use of the database; the file is read and written outside it,
// so a slow file holds up no other storage work.
func (s *SQLiteStorage) finishProviderSettingsExport(ctx context.Context, lock func() (unlock func(), err error)) error {
	if s.path == "" || s.path == ":memory:" {
		return nil
	}
	read := func() (legacy legacyProviderSettings, pending bool, err error) {
		unlock, err := lock()
		if err != nil {
			return legacy, false, err
		}
		defer unlock()
		err = s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'provider_instances')`).Scan(&pending)
		if err == nil && pending {
			legacy, err = readLegacyProviderSettings(ctx, s)
		}
		return legacy, pending, err
	}
	legacy, pending, err := read()
	if err != nil || !pending {
		return err
	}
	if err := exportProviderSettings(s.configPath(), legacy, true); err != nil {
		return err
	}
	unlock, err := lock()
	if err != nil {
		return err
	}
	defer unlock()
	return s.transaction(func() error {
		// Drop only what was written: tables changed meanwhile wait for the
		// next attempt.
		current, err := readLegacyProviderSettings(ctx, s)
		if err != nil {
			return err
		}
		if !current.equal(legacy) {
			return errors.New("Provider settings changed while they were exported")
		}
		return dropExportedProviderSettings(ctx, s)
	})
}

// legacyProviderSettings is what the previous version kept in its Provider
// tables: each instance's stored config, and the stored settings.
type legacyProviderSettings struct {
	instances []string
	settings  sql.NullString
}

func (l legacyProviderSettings) equal(other legacyProviderSettings) bool {
	return slices.Equal(l.instances, other.instances) && l.settings == other.settings
}

func readLegacyProviderSettings(ctx context.Context, s *SQLiteStorage) (legacyProviderSettings, error) {
	var legacy legacyProviderSettings
	rows, err := s.conn.QueryContext(ctx, `SELECT config_json FROM provider_instances ORDER BY instance_id`)
	if err != nil {
		return legacy, err
	}
	for rows.Next() {
		var stored string
		if err := rows.Scan(&stored); err != nil {
			_ = rows.Close()
			return legacy, err
		}
		legacy.instances = append(legacy.instances, stored)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return legacy, err
	}
	err = s.conn.QueryRowContext(ctx, `SELECT settings_json FROM provider_application_settings WHERE singleton_id = 1`).Scan(&legacy.settings)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return legacy, err
}

// exportProviderSettings writes the database's Provider settings to
// config.toml. Only what differs from the defaults is written. On the
// upgrade, a file that already has Provider tables is the user's and is kept
// as it is. A merge, for settings no earlier export wrote, adds each instance
// and setting the file lacks and keeps those it has.
func exportProviderSettings(path string, legacy legacyProviderSettings, merge bool) error {
	raw, err := hearthconfig.Read(path)
	if err != nil {
		return err
	}
	var existing map[string]any
	if len(raw) > 0 {
		if err := toml.Unmarshal(raw, &existing); err != nil {
			// The store reports the broken file; it is not ours to rewrite.
			return err
		}
		if !merge {
			for _, table := range providerSettingsTables {
				if _, ok := existing[table]; ok {
					return nil
				}
			}
		}
	}
	var configs []c.ProviderInstanceConfig
	// The database named each variable's Runtime source. Those references go
	// to env, which the store moves into environment with their values.
	references := map[string]map[string]string{}
	// A shadow home goes to shadow_home, whose sign-in the account owner
	// moves into an account of the instance.
	shadows := map[string]string{}
	for _, stored := range legacy.instances {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(stored), &fields) != nil {
			continue
		}
		var bindings map[string]string
		_ = json.Unmarshal(fields["environmentVariables"], &bindings)
		delete(fields, "environmentVariables")
		var shadow string
		_ = json.Unmarshal(fields["shadowHomePath"], &shadow)
		delete(fields, "shadowHomePath")
		raw, err := json.Marshal(fields)
		if err != nil {
			continue
		}
		config, err := c.ParseProviderInstanceConfig(raw)
		if err != nil || !providerInstanceIDPattern.MatchString(config.InstanceID) {
			continue
		}
		configs = append(configs, *config)
		if shadow != "" && config.Kind == "codex" {
			shadows[config.InstanceID] = shadow
		}
		for target, source := range bindings {
			if c.ValidEnvironmentName(target) && c.ValidEnvironmentName(source) {
				if references[config.InstanceID] == nil {
					references[config.InstanceID] = map[string]string{}
				}
				references[config.InstanceID][target] = "$" + source
			}
		}
	}
	var instances []c.ProviderInstanceConfig
	for _, config := range configs {
		// Clear fields this kind never read, so the file parses.
		for _, field := range providerFileKindFields {
			if !slices.Contains(field.kinds, config.Kind) {
				switch field.name {
				case "home":
					config.HomePath = nil
				case "agent_dir":
					config.AgentDir = nil
				case "server_url":
					config.ServerURL = nil
				}
			}
		}
		if !tomlHas(existing, "providers", "instances", config.InstanceID) {
			instances = append(instances, config)
		}
	}
	var edits []providerSettingsEdit
	if legacy.settings.Valid {
		settings, err := c.ParseProviderApplicationSettings([]byte(legacy.settings.String))
		if err == nil {
			defaults := defaultProviderSettingsState().settings
			legacy := settings.DisabledSkillIDs
			settings.DisabledSkillIDs = defaults.DisabledSkillIDs
			if edits, err = providerSettingsEdits(defaults, *settings); err != nil {
				return err
			}
			if len(legacy) > 0 {
				// Skill IDs are hashes of paths; the catalog replaces them with
				// the paths once it has found the skills again.
				edits = append(edits, providerSettingsEdit{[]string{"skills"}, "legacy_disabled_ids", legacy})
			}
			edits = slices.DeleteFunc(edits, func(edit providerSettingsEdit) bool {
				return tomlHas(existing, append(slices.Clone(edit.table), edit.key)...)
			})
		}
	}
	export := func(data []byte) ([]byte, error) {
		for i := range instances {
			var err error
			id := instances[i].InstanceID
			if data, err = editProviderInstance(data, &instances[i], id); err != nil {
				return nil, err
			}
			if len(references[id]) > 0 {
				if data, err = hearthconfig.EditValue(data, []string{"providers", "instances", id}, "env", references[id]); err != nil {
					return nil, err
				}
			}
			if shadow := shadows[id]; shadow != "" {
				if data, err = hearthconfig.EditValue(data, []string{"providers", "instances", id}, "shadow_home", shadow); err != nil {
					return nil, err
				}
			}
		}
		return applyProviderSettingsEdits(data, edits)
	}
	data, err := export(raw)
	if err != nil {
		return err
	}
	if string(data) == string(raw) {
		return nil
	}
	if merge {
		// Merged instances may clash with the user's, as two sharing a home:
		// keep them waiting for the user to fix the file. A problem the
		// settings have on their own is written, for the store to report,
		// as one in the user's file is: only the file can fix either.
		home, _ := os.UserHomeDir()
		if _, err := parseProviderSettings(data, home); err != nil {
			if _, userErr := parseProviderSettings(raw, home); userErr == nil {
				if alone, aloneErr := export(nil); aloneErr == nil {
					if _, aloneErr = parseProviderSettings(alone, home); aloneErr == nil {
						return err
					}
				}
			}
		}
	}
	return hearthconfig.Write(path, raw, data)
}

// tomlHas reports whether a parsed TOML document sets the value at path.
func tomlHas(document map[string]any, path ...string) bool {
	for i, key := range path {
		value, ok := document[key]
		if !ok {
			return false
		}
		if i == len(path)-1 {
			return true
		}
		if document, ok = value.(map[string]any); !ok {
			return false
		}
	}
	return false
}
