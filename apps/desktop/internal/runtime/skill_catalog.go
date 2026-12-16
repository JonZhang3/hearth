package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type skillRecord struct {
	c.DiscoveredSkill
	path string
}

type SkillCatalog struct {
	chats       *ChatService
	storage     *SQLiteStorage
	home        string
	environment func() map[string]string
	plugins     *BundledPluginCatalog
	policy      *PluginPolicyState
	changed     func()
	writes      sync.Mutex

	legacyMu sync.Mutex
	legacy   map[string][]string // Disabled Skills found by an earlier version's ID.
}

func NewSkillCatalog(storage *SQLiteStorage, home string, environment func() map[string]string, plugins *BundledPluginCatalog, policy *PluginPolicyState, changed func()) *SkillCatalog {
	return &SkillCatalog{storage: storage, home: home, environment: environment, plugins: plugins, policy: policy, changed: changed}
}

func skillError(code, message string) error { return &c.RuntimeError{Code: code, Message: message} }

func skillID(identity string) string {
	hash := sha256.Sum256([]byte(identity))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}
func skillPath(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Base(path) != "SKILL.md" {
		return ""
	}
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > maxSkillBytes {
		return ""
	}
	return path
}

var skillScopeOrder = map[string]int{"personal": 1, "plugin": 2, "builtin": 3, "managed": 4}

func (s *SkillCatalog) collect(ctx context.Context, force bool) (c.SkillInventory, map[string]skillRecord, error) {
	inventory := c.SkillInventory{Skills: []c.DiscoveredSkill{}, Failures: []c.SkillDiscoveryFailure{}}
	configs, err := s.storage.ListProviders()
	if err != nil {
		return inventory, nil, err
	}
	configs = slices.DeleteFunc(configs, func(cfg c.ProviderInstanceConfig) bool { return !cfg.Enabled })
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return inventory, nil, err
	}
	env := s.environment()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	type discovery struct {
		skills []discoveredSkill
		err    error
	}
	results := make([]discovery, len(configs))
	var wg sync.WaitGroup
	sharedOwner := -1
	for i, cfg := range configs {
		if cfg.Kind != "pi" {
			sharedOwner = i
			break
		}
	}
	if sharedOwner < 0 && len(configs) > 0 {
		sharedOwner = 0
	}
	for i, cfg := range configs {
		wg.Go(func() {
			var fallback []discoveredSkill
			if i == sharedOwner {
				fallback = scanSkillRoot(ctx, skillRoot{filepath.Join(s.home, ".agents", "skills"), "personal", ""})
			}
			found, err := discoverProviderSkills(ctx, cfg, s.home, s.home, env, force, false)
			authoritative := map[string]bool{}
			for _, item := range found {
				if path := skillPath(item.path); path != "" {
					authoritative[path] = true
				}
			}
			fallback = slices.DeleteFunc(fallback, func(item discoveredSkill) bool { return authoritative[skillPath(item.path)] })
			results[i] = discovery{append(fallback, found...), err}
		})
	}
	wg.Wait()
	records := map[string]skillRecord{}
	var ids []string
	provider := func(cfg c.ProviderInstanceConfig, enabled bool) c.SkillProvider {
		return c.SkillProvider{InstanceID: cfg.InstanceID, Kind: cfg.Kind, DisplayName: cfg.DisplayName, Enabled: enabled}
	}
	for i, result := range results {
		cfg := configs[i]
		if result.err != nil {
			inventory.Failures = append(inventory.Failures, c.SkillDiscoveryFailure{InstanceID: cfg.InstanceID, DisplayName: cfg.DisplayName, Message: "Skill discovery failed."})
		}
		for _, item := range result.skills {
			builtinProvider := ""
			if item.scope == "builtin" && item.source == "" {
				builtinProvider = cfg.Kind
			}
			path := skillPath(item.path)
			identity := "native\x00" + cfg.InstanceID + "\x00" + item.scope + "\x00" + strings.ToLower(strings.TrimSpace(item.name))
			if path != "" {
				identity = "path\x00" + path
			}
			id := skillID(identity)
			enabled := item.enabled && !slices.Contains(settings.DisabledSkillIDs, id)
			existing, ok := records[id]
			if !ok {
				execution := c.SkillExecution{Kind: "file", Invocation: item.name}
				if item.native || path == "" {
					execution.Kind = "native"
					if item.invocation != "" {
						execution.Invocation = item.invocation
					}
				}
				records[id] = skillRecord{DiscoveredSkill: c.DiscoveredSkill{ID: id, Name: item.name, Description: item.description, Scope: item.scope, SourceName: item.source, BuiltinProviderKind: builtinProvider, Execution: execution, Enabled: enabled, Revealable: path != "", Manageable: path != "" && !item.native, Providers: []c.SkillProvider{provider(cfg, enabled)}}, path: path}
				ids = append(ids, id)
				continue
			}
			if !slices.ContainsFunc(existing.Providers, func(p c.SkillProvider) bool { return p.InstanceID == cfg.InstanceID }) {
				existing.Providers = append(existing.Providers, provider(cfg, enabled))
			}
			existing.Enabled = existing.Enabled || enabled
			if existing.Description == "" {
				existing.Description = item.description
			}
			if skillScopeOrder[item.scope] > skillScopeOrder[existing.Scope] {
				existing.Scope = item.scope
				existing.SourceName, existing.BuiltinProviderKind = item.source, builtinProvider
			} else if item.scope == existing.Scope && existing.SourceName == "" && existing.BuiltinProviderKind == "" {
				existing.SourceName, existing.BuiltinProviderKind = item.source, builtinProvider
			}
			records[id] = existing
		}
	}
	if len(inventory.Failures) == 0 {
		// A complete discovery can name the skills that hashed IDs carried
		// over from the database stand for.
		var paths []string
		for _, record := range records {
			if record.path != "" {
				paths = append(paths, record.path)
			}
		}
		_ = s.storage.providers.ResolveLegacySkills(paths)
	}
	lock := readSkillSources(s.home, env)
	slices.SortStableFunc(ids, func(a, b string) int {
		left, right := records[a], records[b]
		if delta := skillScopeOrder[left.Scope] - skillScopeOrder[right.Scope]; delta != 0 {
			return delta
		}
		return strings.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name))
	})
	names := map[string]int{}
	for _, id := range ids {
		item := records[id]
		slices.SortStableFunc(item.Providers, func(a, b c.SkillProvider) int {
			return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
		})
		if item.Scope == "personal" {
			item.Source, item.SourceName = skillProvenance(s.home, env, lock, item)
		}
		records[id] = item
		key := strings.ToLower(strings.TrimSpace(item.Name))
		shown, ok := names[key]
		if !ok {
			names[key] = len(inventory.Skills)
			item.Providers = slices.Clone(item.Providers)
			inventory.Skills = append(inventory.Skills, item.DiscoveredSkill)
			continue
		}
		// One row stands for every copy of a Skill, and so does its switch.
		row := &inventory.Skills[shown]
		row.Enabled = row.Enabled || item.Enabled && item.Manageable
		for _, p := range item.Providers {
			i := slices.IndexFunc(row.Providers, func(other c.SkillProvider) bool { return other.InstanceID == p.InstanceID })
			if i < 0 {
				row.Providers = append(row.Providers, p)
			} else {
				row.Providers[i].Enabled = row.Providers[i].Enabled || p.Enabled
			}
		}
	}
	if len(configs) > 0 && s.plugins != nil {
		for _, plugin := range s.plugins.List(ctx, s.policy) {
			name := plugin.Name
			if plugin.DisplayName != nil {
				name = *plugin.DisplayName
			}
			for _, component := range plugin.Components {
				if component.Kind != "skill" {
					continue
				}
				item := c.DiscoveredSkill{ID: component.ID, Name: component.Invocation, Description: plugin.Description, Scope: "builtin", SourceName: name, PluginOwner: &c.SkillPluginOwner{PluginID: plugin.ID, ComponentID: component.ID}, Enabled: plugin.Enabled, Execution: c.SkillExecution{Kind: "file", Invocation: "hearth-" + plugin.Name + ":" + component.Invocation}}
				for _, cfg := range configs {
					item.Providers = append(item.Providers, provider(cfg, plugin.Enabled))
				}
				inventory.Skills = append(inventory.Skills, item)
				records[item.ID] = skillRecord{DiscoveredSkill: item}
			}
		}
	}
	return inventory, records, nil
}

func (s *SkillCatalog) Handle(ctx context.Context, req c.Request) (any, error) {
	var input struct {
		SkillID     string
		Enabled     *bool
		ForceReload bool
	}
	if err := json.Unmarshal(req.Params, &input); err != nil {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	if req.Method == "provider.skills.list" {
		inventory, _, err := s.collect(ctx, input.ForceReload)
		return inventory, err
	}
	if input.SkillID == "" {
		return nil, skillError("INVALID_REQUEST", "Missing Skill ID.")
	}
	if req.Method == "provider.skills.setEnabled" {
		s.writes.Lock()
		defer s.writes.Unlock()
	}
	_, records, err := s.collect(ctx, false)
	if err != nil {
		return nil, err
	}
	item, ok := records[input.SkillID]
	if !ok {
		return nil, skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
	}
	switch req.Method {
	case "provider.skills.read":
		if item.PluginOwner != nil {
			plugin, err := s.plugins.Read(ctx, s.policy, item.PluginOwner.PluginID)
			if err != nil {
				return nil, err
			}
			return map[string]string{"markdown": plugin.Markdown}, nil
		}
		if item.path == "" || skillPath(item.path) != item.path {
			return nil, skillError("SKILL_NOT_READABLE", "This Skill cannot be previewed.")
		}
		root, err := os.OpenRoot(filepath.Dir(item.path))
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		markdown, err := readSkillRootFile(root, filepath.Base(item.path))
		if err != nil {
			return nil, err
		}
		return map[string]string{"markdown": string(markdown)}, nil
	case "provider.skills.resolveNativeTarget":
		if item.path == "" || skillPath(item.path) != item.path {
			return nil, skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
		}
		return map[string]string{"absolutePath": item.path}, nil
	case "provider.skills.setEnabled":
		if input.Enabled == nil || !item.Manageable || skillPath(item.path) != item.path {
			return nil, skillError("SKILL_NOT_MANAGEABLE", "This Skill cannot be enabled or disabled.")
		}
		// The list shows one row for all copies of a Skill. Leaving a copy on
		// would keep the Skill available to the Providers that load it.
		for id, other := range records {
			if !other.Manageable || !strings.EqualFold(strings.TrimSpace(other.Name), strings.TrimSpace(item.Name)) {
				continue
			}
			if err = s.storage.providers.SetSkillDisabled(id, other.path, !*input.Enabled); err != nil {
				return nil, err
			}
		}
		s.changed()
		inventory, _, err := s.collect(ctx, true)
		return inventory, err
	}
	return nil, skillError("METHOD_NOT_FOUND", "Unknown Skill operation.")
}

// SaveDisabledPlugins updates only the plugin preference.
func (s *SQLiteStorage) SaveDisabledPlugins(ids []string) error {
	settings := s.providers.Settings()
	saved := append([]string{}, ids...)
	settings.DisabledPluginIDs = &saved
	_, err := s.providers.SaveSettings(settings)
	return err
}
