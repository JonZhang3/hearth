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

	"github.com/JonZhang3/hearth/apps/desktop/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type skillRecord struct {
	c.DiscoveredSkill
	path string
	// The installer's record of the Skill, if lockKey is set.
	lockKey string
	lock    skillLockEntry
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

	services *ServicePlugins // Nil on a remote host.
	usage    *skillUsage     // Nil until TrackUsage.
	updates  skillUpdates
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
	path, err := realpath.Resolve(path)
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

// skillDiscovery is what the Providers reported, before Hearth's settings apply.
type skillDiscovery struct {
	all, configs []c.ProviderInstanceConfig // configs are the enabled ones.
	results      []providerSkills
	env          map[string]string
}

type providerSkills struct {
	skills []discoveredSkill
	err    error
}

func (s *SkillCatalog) collect(ctx context.Context, force bool) (c.SkillInventory, map[string]skillRecord, error) {
	found, err := s.discover(ctx, force)
	if err != nil {
		return c.SkillInventory{}, nil, err
	}
	return s.assemble(ctx, found)
}

// discover asks every enabled Provider for its Skills, which can start a
// process for each.
func (s *SkillCatalog) discover(ctx context.Context, force bool) (*skillDiscovery, error) {
	all, err := s.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	configs := slices.DeleteFunc(slices.Clone(all), func(cfg c.ProviderInstanceConfig) bool { return !cfg.Enabled })
	env := s.environment()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	results := make([]providerSkills, len(configs))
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
			// Codex lists the Skills of plugins that Hearth links for it. The
			// plugin page manages those.
			found = slices.DeleteFunc(found, func(item discoveredSkill) bool { return s.services.owns(skillPath(item.path)) })
			results[i] = providerSkills{append(fallback, found...), err}
		})
	}
	wg.Wait()
	return &skillDiscovery{all: all, configs: configs, results: results, env: env}, nil
}

func (s *SkillCatalog) assemble(ctx context.Context, found *skillDiscovery) (c.SkillInventory, map[string]skillRecord, error) {
	inventory := c.SkillInventory{Skills: []c.DiscoveredSkill{}, Failures: []c.SkillDiscoveryFailure{}}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return inventory, nil, err
	}
	configs, results, env := found.configs, found.results, found.env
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
	roots := s.personalSkillRoots(found.all, env)
	installed := skillInstallations(roots)
	var used map[string]int64
	if s.usage != nil {
		used, inventory.UsageFailures, inventory.UsageReady = s.usage.snapshot()
	}
	names := map[string]int{}
	for _, id := range ids {
		item := records[id]
		slices.SortStableFunc(item.Providers, func(a, b c.SkillProvider) int {
			return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
		})
		if item.Scope == "personal" {
			if source, key := skillProvenance(s.home, env, lock, item); key != "" {
				item.Source, item.SourceName = source, source.Repository
				item.lockKey, item.lock = key, lock[key]
				item.Update = s.updates.status(key, item.lock)
			}
		}
		item.AddedAt, item.LastUsedAt = skillAddedAt(item, installed[item.path]), skillLastUsed(used, item, installed[item.path].names)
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
		if row.Update == nil {
			row.Update = item.Update
		}
		row.AddedAt, row.LastUsedAt = max(row.AddedAt, item.AddedAt), max(row.LastUsedAt, item.LastUsedAt)
		for _, p := range item.Providers {
			i := slices.IndexFunc(row.Providers, func(other c.SkillProvider) bool { return other.InstanceID == p.InstanceID })
			if i < 0 {
				row.Providers = append(row.Providers, p)
			} else {
				row.Providers[i].Enabled = row.Providers[i].Enabled || p.Enabled
			}
		}
	}
	links := s.skillLinks(roots)
	for i := range inventory.Skills {
		inventory.Skills[i].Removal = s.skillRemoval(roots, links, records, inventory.Skills[i].Name)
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
		SkillIDs    []string
		Removal     c.SkillRemoval
		Update      c.SkillUpdate
		Paths       []string
		Enabled     *bool
		ForceReload bool
	}
	if err := json.Unmarshal(req.Params, &input); err != nil {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	switch req.Method {
	case "provider.skills.list":
		s.refreshUsage()
		inventory, _, err := s.collect(ctx, input.ForceReload)
		return inventory, err
	case "provider.skills.setEnabled":
		if input.SkillID != "" {
			input.SkillIDs = append(input.SkillIDs, input.SkillID)
		}
		return s.setEnabled(ctx, input.SkillIDs, input.Enabled)
	case "provider.skills.checkUpdates":
		return s.checkUpdates(ctx, input.ForceReload)
	case "provider.skills.finishRemoval":
		return s.finishRemoval(ctx, input.Paths)
	}
	if input.SkillID == "" {
		return nil, skillError("INVALID_REQUEST", "Missing Skill ID.")
	}
	if req.Method == "provider.skills.update" {
		return s.updateSkill(ctx, input.SkillID, input.Update)
	}
	found, err := s.discover(ctx, false)
	if err != nil {
		return nil, err
	}
	_, records, err := s.assemble(ctx, found)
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
	case "provider.skills.prepareRemoval":
		return s.prepareRemoval(found, records, item, input.Removal)
	}
	return nil, skillError("METHOD_NOT_FOUND", "Unknown Skill operation.")
}

// setEnabled applies one switch to every listed Skill, or to none of them.
func (s *SkillCatalog) setEnabled(ctx context.Context, ids []string, enabled *bool) (any, error) {
	if len(ids) == 0 || enabled == nil {
		return nil, skillError("INVALID_REQUEST", "Invalid Skill request.")
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	found, err := s.discover(ctx, false)
	if err != nil {
		return nil, err
	}
	_, records, err := s.assemble(ctx, found)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, id := range ids {
		item, ok := records[id]
		if !ok {
			return nil, skillError("SKILL_NOT_FOUND", "This Skill is no longer available.")
		}
		if !item.Manageable || skillPath(item.path) != item.path {
			return nil, skillError("SKILL_NOT_MANAGEABLE", "This Skill cannot be enabled or disabled.")
		}
		names[strings.ToLower(strings.TrimSpace(item.Name))] = true
	}
	// The list shows one row for all copies of a Skill. Leaving a copy on
	// would keep the Skill available to the Providers that load it.
	paths := map[string]string{}
	for id, other := range records {
		if other.Manageable && names[strings.ToLower(strings.TrimSpace(other.Name))] {
			paths[id] = other.path
		}
	}
	if err = s.storage.providers.SetSkillsDisabled(paths, !*enabled); err != nil {
		return nil, err
	}
	s.changed()
	inventory, _, err := s.assemble(ctx, found)
	return inventory, err
}

// SaveDisabledPlugins updates only the plugin preference.
func (s *SQLiteStorage) SaveDisabledPlugins(ids []string) error {
	settings := s.providers.Settings()
	saved := append([]string{}, ids...)
	settings.DisabledPluginIDs = &saved
	_, err := s.providers.SaveSettings(settings)
	return err
}
