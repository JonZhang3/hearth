package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
)

// Provider settings live in config.toml beside the database, grouped by the
// feature that reads them:
//
//	[chat]                     default_model, title_model, prompt_suggestions,
//	                           prompt_suggestion_model, agent_models
//	[git.commit_message]       model, prompt
//	[skills]                   disabled (SKILL.md paths), legacy_disabled_ids
//	[plugins]                  disabled
//	[providers]                check_for_updates, auto_refresh_usage
//	[providers.instances.<id>] one Provider instance
//
// The Runtime keeps the transport DTOs (ProviderInstanceConfig and
// ProviderApplicationSettings) and converts at this boundary only.

// providerSettingsTables are the top-level tables these settings own. A file
// that has any of them has already been written by this code or by the user.
var providerSettingsTables = []string{"chat", "git", "skills", "plugins", "providers"}

var providerInstanceIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

type providerDefaultInstance struct{ ID, Name, Command string }

// providerDefaultInstances always exist. Their tables hold only what differs
// from these defaults and may be left out.
var providerDefaultInstances = []providerDefaultInstance{{"codex", "Codex", "codex"}, {"claude", "Claude Code", "claude"}, {"opencode", "OpenCode", "opencode"}, {"pi", "Pi", "pi"}, {"antigravity", "Antigravity", "agy"}, {"grok", "Grok Build", "grok"}}

func defaultProviderInstance(id string) (c.ProviderInstanceConfig, bool) {
	for _, entry := range providerDefaultInstances {
		if entry.ID == id {
			return c.ProviderInstanceConfig{InstanceID: id, Kind: id, DisplayName: entry.Name, Enabled: true, BinaryPath: entry.Command, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}, true
		}
	}
	return c.ProviderInstanceConfig{}, false
}

type providerFileModel struct {
	Provider string          `toml:"provider"`
	Model    string          `toml:"model"`
	Options  *map[string]any `toml:"options,omitempty"`
}

// providerFileAgentModel is a model and the work the user finds it suits. With a
// name it is a role.
type providerFileAgentModel struct {
	Name   string `toml:"name,omitempty"`
	Avatar string `toml:"avatar,omitempty"`
	providerFileModel
	UseFor       string `toml:"use_for,omitempty"`
	Instructions string `toml:"instructions,multiline,omitempty"`
}

type providerFileInstance struct {
	Kind         string            `toml:"kind,omitempty"`
	Name         string            `toml:"name,omitempty"`
	Enabled      *bool             `toml:"enabled,omitempty"`
	Command      string            `toml:"command,omitempty"`
	Args         []string          `toml:"args,omitempty"`
	TerminalArgs *[]string         `toml:"terminal_args,omitempty"`
	Env          map[string]string `toml:"env,inline,omitempty"`
	Environment  map[string]any    `toml:"environment,inline,omitempty"`
	Home         *string           `toml:"home,omitempty"`
	// ShadowHome is what earlier releases called a Codex home that signs in
	// on its own. It is not applied: the store moves its sign-in into an
	// account of the instance.
	ShadowHome       *string `toml:"shadow_home,omitempty"`
	AgentDir         *string `toml:"agent_dir,omitempty"`
	ServerURL        *string `toml:"server_url,omitempty"`
	AccountSwitching string  `toml:"account_switching,omitempty"`
}

func (f providerFileInstance) empty() bool {
	return f.Kind == "" && f.Name == "" && f.Enabled == nil && f.Command == "" && len(f.Args) == 0 && f.TerminalArgs == nil &&
		len(f.Env) == 0 && len(f.Environment) == 0 && f.Home == nil && f.ShadowHome == nil && f.AgentDir == nil && f.ServerURL == nil && f.AccountSwitching == ""
}

type providerFileDocument struct {
	Chat *struct {
		DefaultModel          *providerFileModel       `toml:"default_model"`
		TitleModel            *providerFileModel       `toml:"title_model"`
		PromptSuggestions     *bool                    `toml:"prompt_suggestions"`
		PromptSuggestionModel *providerFileModel       `toml:"prompt_suggestion_model"`
		AgentModels           []providerFileAgentModel `toml:"agent_models"`
	} `toml:"chat"`
	Git *struct {
		CommitMessage *struct {
			Model  *providerFileModel `toml:"model"`
			Prompt *string            `toml:"prompt"`
		} `toml:"commit_message"`
	} `toml:"git"`
	Skills *struct {
		Disabled          []string `toml:"disabled"`
		LegacyDisabledIDs []string `toml:"legacy_disabled_ids"`
	} `toml:"skills"`
	Plugins *struct {
		Disabled *[]string `toml:"disabled"`
	} `toml:"plugins"`
	Providers *struct {
		CheckForUpdates  *bool `toml:"check_for_updates"`
		AutoRefreshUsage *bool `toml:"auto_refresh_usage"`
		// StatusHooks is what earlier releases wrote; it is no longer read.
		StatusHooks *bool                           `toml:"status_hooks"`
		Instances   map[string]providerFileInstance `toml:"instances"`
	} `toml:"providers"`
}

// providerSettingsState is one valid reading of the file.
type providerSettingsState struct {
	instances []c.ProviderInstanceConfig // sorted by instance ID
	settings  c.ProviderApplicationSettings
	// skillPaths and legacySkillIDs are what [skills] holds; settings carries
	// their hashed IDs for the skill catalog.
	skillPaths     []string
	legacySkillIDs []string
	// legacyShadowHomes holds, by instance, the shadow homes earlier releases
	// signed in from.
	legacyShadowHomes map[string]string
}

func (s providerSettingsState) instance(id string) (c.ProviderInstanceConfig, bool) {
	for _, config := range s.instances {
		if config.InstanceID == id {
			return config, true
		}
	}
	return c.ProviderInstanceConfig{}, false
}

func defaultProviderSettingsState() providerSettingsState {
	state, err := parseProviderSettings(nil, "")
	if err != nil {
		panic(err)
	}
	return state
}

// parseProviderSettings reads the Provider tables of config.toml. Other tables
// belong to other owners and are ignored; within these tables an unknown key
// is an error, so a misspelt setting is reported instead of silently ignored.
func parseProviderSettings(raw []byte, home string) (providerSettingsState, error) {
	var doc providerFileDocument
	if len(bytes.TrimSpace(raw)) > 0 {
		var all map[string]any
		if err := toml.Unmarshal(raw, &all); err != nil {
			return providerSettingsState{}, err
		}
		owned := map[string]any{}
		for _, table := range providerSettingsTables {
			if value, ok := all[table]; ok {
				owned[table] = value
			}
		}
		subset, err := toml.Marshal(owned)
		if err != nil {
			return providerSettingsState{}, err
		}
		decoder := toml.NewDecoder(bytes.NewReader(subset))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&doc); err != nil {
			var strict *toml.StrictMissingError
			if errors.As(err, &strict) {
				return providerSettingsState{}, unknownProviderSettingError(strict)
			}
			return providerSettingsState{}, err
		}
	}
	state := providerSettingsState{}
	instances := map[string]providerFileInstance{}
	if doc.Providers != nil && doc.Providers.Instances != nil {
		instances = doc.Providers.Instances
	}
	for _, entry := range providerDefaultInstances {
		if _, ok := instances[entry.ID]; !ok {
			instances[entry.ID] = providerFileInstance{}
		}
	}
	ids := make([]string, 0, len(instances))
	for id := range instances {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		config, err := providerInstanceFromFile(id, instances[id])
		if err != nil {
			return providerSettingsState{}, fmt.Errorf("providers.instances.%s: %w", id, err)
		}
		state.instances = append(state.instances, config)
		if shadow := instances[id].ShadowHome; shadow != nil && *shadow != "" {
			if state.legacyShadowHomes == nil {
				state.legacyShadowHomes = map[string]string{}
			}
			state.legacyShadowHomes[id] = *shadow
		}
	}
	if err := checkProviderHomes(state.instances, home); err != nil {
		return providerSettingsState{}, err
	}

	settings := map[string]any{"checkForUpdates": true, "autoRefreshUsage": true, "commitMessagePrompt": ""}
	if doc.Providers != nil {
		if doc.Providers.CheckForUpdates != nil {
			settings["checkForUpdates"] = *doc.Providers.CheckForUpdates
		}
		if doc.Providers.AutoRefreshUsage != nil {
			settings["autoRefreshUsage"] = *doc.Providers.AutoRefreshUsage
		}
	}
	if doc.Chat != nil {
		settings["defaultChatModel"] = doc.Chat.DefaultModel.selection()
		settings["chatTitleModel"] = doc.Chat.TitleModel.selection()
		if doc.Chat.PromptSuggestions != nil {
			settings["promptSuggestions"] = *doc.Chat.PromptSuggestions
		}
		settings["promptSuggestionModel"] = doc.Chat.PromptSuggestionModel.selection()
		models := []map[string]any{}
		for _, entry := range doc.Chat.AgentModels {
			models = append(models, map[string]any{"model": entry.selection(), "useFor": entry.UseFor, "name": entry.Name, "avatar": entry.Avatar, "instructions": entry.Instructions})
		}
		settings["agentModels"] = models
	}
	if doc.Git != nil && doc.Git.CommitMessage != nil {
		settings["commitMessageModel"] = doc.Git.CommitMessage.Model.selection()
		if doc.Git.CommitMessage.Prompt != nil {
			settings["commitMessagePrompt"] = *doc.Git.CommitMessage.Prompt
		}
	}
	if doc.Plugins != nil && doc.Plugins.Disabled != nil {
		settings["disabledPluginIds"] = *doc.Plugins.Disabled
	}
	skillIDs := []string{}
	if doc.Skills != nil {
		for _, path := range doc.Skills.Disabled {
			if strings.TrimSpace(path) == "" {
				return providerSettingsState{}, errors.New("skills.disabled: expected a SKILL.md path")
			}
			state.skillPaths = append(state.skillPaths, path)
			skillIDs = append(skillIDs, disabledSkillID(path, home))
		}
		state.legacySkillIDs = slices.Clone(doc.Skills.LegacyDisabledIDs)
		skillIDs = append(skillIDs, state.legacySkillIDs...)
	}
	settings["disabledSkillIds"] = skillIDs
	encoded, err := json.Marshal(settings)
	if err != nil {
		return providerSettingsState{}, err
	}
	parsed, err := c.ParseProviderApplicationSettings(encoded)
	if err != nil {
		return providerSettingsState{}, err
	}
	state.settings = *parsed
	return state, nil
}

func unknownProviderSettingError(err *toml.StrictMissingError) error {
	var keys []string
	for _, entry := range err.Errors {
		keys = append(keys, strings.Join(entry.Key(), "."))
	}
	return errors.New("unknown setting " + strings.Join(keys, ", "))
}

func (m *providerFileModel) selection() any {
	if m == nil {
		return nil
	}
	value := map[string]any{"instanceId": m.Provider, "model": m.Model}
	if m.Options != nil {
		options := *m.Options
		if options == nil {
			options = map[string]any{}
		}
		value["options"] = options
	}
	return value
}

func fileModel(selection *c.ModelSelection) *providerFileModel {
	if selection == nil {
		return nil
	}
	model := &providerFileModel{Provider: selection.InstanceID, Model: selection.Model}
	if selection.Options != nil {
		options := selection.Options
		model.Options = &options
	}
	return model
}

// disabledSkillID is the catalog ID of a disabled skill written as a path.
// The catalog names a skill by its resolved SKILL.md path.
func disabledSkillID(path, home string) string {
	return skillID("path\x00" + resolvedProviderPath(path, home))
}

// providerFileKindFields lists the instance fields that only some kinds read.
var providerFileKindFields = []struct {
	name  string
	kinds []string
	set   func(providerFileInstance) bool
}{
	{"home", []string{"codex", "claude"}, func(f providerFileInstance) bool { return f.Home != nil }},
	{"shadow_home", []string{"codex"}, func(f providerFileInstance) bool { return f.ShadowHome != nil }},
	{"agent_dir", []string{"pi"}, func(f providerFileInstance) bool { return f.AgentDir != nil }},
	{"server_url", []string{"opencode"}, func(f providerFileInstance) bool { return f.ServerURL != nil }},
	{"account_switching", []string{"codex", "claude", "pi", "grok"}, func(f providerFileInstance) bool { return f.AccountSwitching != "" }},
}

// legacyProviderEnvironment reads env, where earlier releases named the
// Runtime variable each Provider variable was copied from as $SOURCE.
func legacyProviderEnvironment(file providerFileInstance) ([]orderedStringEntry, error) {
	var result []orderedStringEntry
	for _, target := range slices.Sorted(maps.Keys(file.Env)) {
		source, ok := strings.CutPrefix(file.Env[target], "$")
		if !ok || !c.ValidEnvironmentName(target) || !c.ValidEnvironmentName(source) {
			return nil, errors.New("env." + target + " must name a variable as $NAME")
		}
		result = append(result, orderedStringEntry{Name: target, Value: source})
	}
	return result, nil
}

func providerInstanceFromFile(id string, file providerFileInstance) (c.ProviderInstanceConfig, error) {
	if !providerInstanceIDPattern.MatchString(id) {
		return c.ProviderInstanceConfig{}, errors.New("an instance ID uses 1 to 64 lowercase letters, digits and hyphens")
	}
	base, isDefault := defaultProviderInstance(id)
	if isDefault {
		if file.Kind != "" && file.Kind != base.Kind {
			return c.ProviderInstanceConfig{}, errors.New("kind of the default instance " + id + " is " + base.Kind)
		}
	} else {
		for field, value := range map[string]string{"kind": file.Kind, "name": file.Name, "command": file.Command} {
			if value == "" {
				return c.ProviderInstanceConfig{}, errors.New(field + " is required")
			}
		}
		base = c.ProviderInstanceConfig{InstanceID: id, Kind: file.Kind, Enabled: true, LaunchArgs: []string{}}
	}
	for _, field := range providerFileKindFields {
		if field.set(file) && !slices.Contains(field.kinds, base.Kind) {
			return c.ProviderInstanceConfig{}, errors.New(field.name + " does not apply to " + base.Kind)
		}
	}
	config := base
	if file.Name != "" {
		config.DisplayName = file.Name
	}
	if file.Enabled != nil {
		config.Enabled = *file.Enabled
	}
	if file.Command != "" {
		config.BinaryPath = file.Command
	}
	if file.Args != nil {
		config.LaunchArgs = slices.Clone(file.Args)
	}
	config.TerminalLaunchArgs, config.HomePath, config.AgentDir, config.ServerURL = file.TerminalArgs, file.Home, file.AgentDir, file.ServerURL
	switch file.AccountSwitching {
	case "", c.ProviderAccountSwitchingManual:
	case c.ProviderAccountSwitchingAutomatic:
		config.AccountSwitching = file.AccountSwitching
	default:
		return c.ProviderInstanceConfig{}, errors.New("account_switching is manual or automatic")
	}
	names := slices.Sorted(maps.Keys(file.Environment))
	config.EnvironmentVariables = make([]c.ProviderEnvironmentVariable, 0, len(names))
	for _, name := range names {
		variable := c.ProviderEnvironmentVariable{Name: name}
		switch value := file.Environment[name].(type) {
		case string:
			variable.Value = value
		case map[string]any:
			sealed, ok := value["secret"].(string)
			if !ok || len(value) != 1 || sealed == "" {
				return c.ProviderInstanceConfig{}, errors.New("environment." + name + " is a value or { secret = \"...\" }")
			}
			variable.Secret = sealed
		default:
			return c.ProviderInstanceConfig{}, errors.New("environment." + name + " is a value or { secret = \"...\" }")
		}
		config.EnvironmentVariables = append(config.EnvironmentVariables, variable)
	}
	legacy, err := legacyProviderEnvironment(file)
	if err != nil {
		return c.ProviderInstanceConfig{}, err
	}
	for _, reference := range legacy {
		if _, set := file.Environment[reference.Name]; !set {
			config.EnvironmentVariables = append(config.EnvironmentVariables, c.ProviderEnvironmentVariable{Name: reference.Name, Source: reference.Value})
		}
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return c.ProviderInstanceConfig{}, err
	}
	parsed, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return c.ProviderInstanceConfig{}, err
	}
	return *parsed, nil
}

// providerInstanceToFile writes what differs from the instance's defaults; a
// default instance with nothing changed has no table.
func providerInstanceToFile(config c.ProviderInstanceConfig) (providerFileInstance, error) {
	base, isDefault := defaultProviderInstance(config.InstanceID)
	if !isDefault {
		base = c.ProviderInstanceConfig{Kind: config.Kind, Enabled: true}
	}
	file := providerFileInstance{Home: config.HomePath, AgentDir: config.AgentDir, ServerURL: config.ServerURL, AccountSwitching: config.AccountSwitching}
	// Saving from Settings fills in the Terminal arguments the instance
	// already uses; those are its default and are not written.
	if config.TerminalLaunchArgs != nil {
		implicit := config
		implicit.TerminalLaunchArgs = nil
		if !slices.Equal(*config.TerminalLaunchArgs, ProviderTerminalLaunchArgs(implicit)) {
			args := slices.Clone(*config.TerminalLaunchArgs)
			file.TerminalArgs = &args
		}
	}
	if !isDefault {
		file.Kind = config.Kind
	}
	if config.DisplayName != base.DisplayName {
		file.Name = config.DisplayName
	}
	if config.Enabled != base.Enabled {
		enabled := config.Enabled
		file.Enabled = &enabled
	}
	if config.BinaryPath != base.BinaryPath {
		file.Command = config.BinaryPath
	}
	if len(config.LaunchArgs) > 0 {
		file.Args = slices.Clone(config.LaunchArgs)
	}
	for _, variable := range config.EnvironmentVariables {
		if variable.Source != "" {
			if file.Env == nil {
				file.Env = map[string]string{}
			}
			file.Env[variable.Name] = "$" + variable.Source
			continue
		}
		if file.Environment == nil {
			file.Environment = map[string]any{}
		}
		if variable.Secret != "" {
			file.Environment[variable.Name] = map[string]any{"secret": variable.Secret}
		} else {
			file.Environment[variable.Name] = variable.Value
		}
	}
	return file, nil
}

// providerHomeDir is the home directory an instance reads its settings and
// sessions from.
func providerHomeDir(config c.ProviderInstanceConfig, home string) string {
	var path string
	switch config.Kind {
	case "codex":
		path = "~/.codex"
		if config.HomePath != nil {
			path = *config.HomePath
		}
	case "claude":
		path = "~"
		if config.HomePath != nil {
			path = *config.HomePath
		}
	case "pi":
		path = "~/.pi/agent"
		if config.AgentDir != nil {
			path = *config.AgentDir
		}
	default:
		return ""
	}
	return resolvedProviderPath(path, home)
}

func resolvedProviderPath(path, home string) string {
	path = filepath.Clean(ExpandProviderHome(path, home, home))
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path
}

// checkProviderHomes rejects instances of one kind that would sign in from
// the same directory. Codex instances may share a home: its history is read
// once for all of them. OpenCode, Antigravity and Grok have no directory setting,
// so each has one instance.
func checkProviderHomes(configs []c.ProviderInstanceConfig, home string) error {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	owners := map[string]string{}
	claim := func(kind, path, id string) error {
		key := kind + "\x00" + path
		if other, ok := owners[key]; ok {
			return &c.RuntimeError{Code: "PROVIDER_HOME_CONFLICT", Message: "Provider instances " + other + " and " + id + " use the same directory " + path + "."}
		}
		owners[key] = id
		return nil
	}
	single := map[string]string{"opencode": "OpenCode", "antigravity": "Antigravity", "grok": grokName}
	for _, config := range configs {
		if name := single[config.Kind]; name != "" {
			if other := owners[config.Kind]; other != "" {
				return &c.RuntimeError{Code: "PROVIDER_HOME_CONFLICT", Message: "Only one " + name + " instance is supported; " + other + " and " + config.InstanceID + " are both configured."}
			}
			owners[config.Kind] = config.InstanceID
			continue
		}
		if config.Kind == "codex" {
			// Codex instances over one home share its sign-in; an account
			// signs in on its own in a directory of its own.
			continue
		}
		path := providerHomeDir(config, home)
		if err := claim(config.Kind, path, config.InstanceID); err != nil {
			return err
		}
	}
	return nil
}

// providerSettingsEdit is one key of the Provider tables to set or remove.
type providerSettingsEdit struct {
	table []string
	key   string
	value any // nil removes the key
}

// providerSettingsEdits lists the keys whose value differs between two
// settings documents. Values equal to the defaults are left out of the file.
// Disabled skills are written by their own operation, which knows the paths.
func providerSettingsEdits(previous, next c.ProviderApplicationSettings) ([]providerSettingsEdit, error) {
	var edits []providerSettingsEdit
	flag := func(table []string, key string, before, after bool) {
		if before != after {
			var value any
			if !after {
				value = false
			}
			edits = append(edits, providerSettingsEdit{table, key, value})
		}
	}
	model := func(table []string, key string, before, after *c.ModelSelection) {
		left, _ := json.Marshal(before)
		right, _ := json.Marshal(after)
		if !bytes.Equal(left, right) {
			var value any
			if after != nil {
				value = fileModel(after)
			}
			edits = append(edits, providerSettingsEdit{table, key, value})
		}
	}
	flag([]string{"providers"}, "check_for_updates", previous.CheckForUpdates, next.CheckForUpdates)
	flag([]string{"providers"}, "auto_refresh_usage", previous.AutoRefreshUsage, next.AutoRefreshUsage)
	model([]string{"chat"}, "default_model", previous.DefaultChatModel, next.DefaultChatModel)
	model([]string{"chat"}, "title_model", previous.ChatTitleModel, next.ChatTitleModel)
	flag([]string{"chat"}, "prompt_suggestions", previous.PromptSuggestions, next.PromptSuggestions)
	model([]string{"chat"}, "prompt_suggestion_model", previous.PromptSuggestionModel, next.PromptSuggestionModel)
	left, _ := json.Marshal(previous.AgentModels)
	right, _ := json.Marshal(next.AgentModels)
	if !bytes.Equal(left, right) {
		var value any
		if len(next.AgentModels) > 0 {
			entries := make([]providerFileAgentModel, len(next.AgentModels))
			for i, entry := range next.AgentModels {
				entries[i] = providerFileAgentModel{Name: entry.Name, Avatar: entry.Avatar, providerFileModel: *fileModel(&entry.Model), UseFor: entry.UseFor, Instructions: entry.Instructions}
			}
			value = entries
		}
		edits = append(edits, providerSettingsEdit{[]string{"chat"}, "agent_models", value})
	}
	model([]string{"git", "commit_message"}, "model", previous.CommitMessageModel, next.CommitMessageModel)
	if previous.CommitMessagePrompt != next.CommitMessagePrompt {
		var value any
		if next.CommitMessagePrompt != "" {
			value = next.CommitMessagePrompt
		}
		edits = append(edits, providerSettingsEdit{[]string{"git", "commit_message"}, "prompt", value})
	}
	var before, after []string
	if previous.DisabledPluginIDs != nil {
		before = *previous.DisabledPluginIDs
	}
	if next.DisabledPluginIDs != nil {
		after = *next.DisabledPluginIDs
	}
	if !slices.Equal(before, after) {
		var value any
		if len(after) > 0 {
			value = after
		}
		edits = append(edits, providerSettingsEdit{[]string{"plugins"}, "disabled", value})
	}
	if !slices.Equal(previous.DisabledSkillIDs, next.DisabledSkillIDs) {
		return nil, errors.New("disabled Skills change through the Skill catalog")
	}
	return edits, nil
}

func applyProviderSettingsEdits(raw []byte, edits []providerSettingsEdit) ([]byte, error) {
	for _, edit := range edits {
		var err error
		if raw, err = hearthconfig.EditValue(raw, edit.table, edit.key, edit.value); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// editProviderInstance rewrites one instance table, or removes it. A shadow
// home whose sign-in has not moved into an account yet stays in the table.
func editProviderInstance(raw []byte, config *c.ProviderInstanceConfig, id string) ([]byte, error) {
	prefix := []string{"providers", "instances", id}
	if config == nil {
		return hearthconfig.EditTable(raw, prefix, nil)
	}
	file, err := providerInstanceToFile(*config)
	if err != nil {
		return nil, err
	}
	var current providerFileDocument
	if err := toml.Unmarshal(raw, &current); err == nil && current.Providers != nil {
		file.ShadowHome = current.Providers.Instances[id].ShadowHome
	}
	if file.empty() {
		return hearthconfig.EditTable(raw, prefix, nil)
	}
	return hearthconfig.EditTable(raw, prefix, file)
}
