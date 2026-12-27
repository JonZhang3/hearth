package runtime

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// An agent can already reach a plugin's service with a server of the user's
// own. It uses one of the two: the plugin's, unless the user chose otherwise.
// Hearth hides the other for the launch alone and leaves the user's settings as
// they are, so the agent works as before outside Hearth.

// servicePluginScanTimeout bounds the look for the user's own servers. What an
// agent has not told by then stays as it was known before.
const servicePluginScanTimeout = 15 * time.Second

// claudeConnectorPrefix starts the names Claude Code gives the connectors of a
// Claude account.
const claudeConnectorPrefix = "claude.ai "

// scan looks for the user's own servers for every service in every agent. Each
// answer shows at once, as some take seconds. Servers of single Projects are
// only found by a launch there.
func (p *ServicePlugins) scan(ctx context.Context) {
	p.scans.Lock()
	defer p.scans.Unlock()
	ctx, cancel := context.WithTimeout(ctx, servicePluginScanTimeout)
	defer cancel()
	configs, err := p.storage.ListProviders()
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	sources := map[string]bool{}
	look := func(source string, find func(context.Context, mcpNativeConfig) ([]foundServer, error), cfg c.ProviderInstanceConfig) {
		sources[source] = true
		wg.Go(func() {
			native, err := p.mcp.native(cfg.InstanceID)
			if err != nil {
				return
			}
			servers, err := find(ctx, native)
			if err != nil {
				return
			}
			found := map[string][]c.ServiceDuplicate{}
			for _, server := range servers {
				found[server.service] = append(found[server.service], c.ServiceDuplicate{Kind: server.kind, Name: server.name,
					ProviderInstanceID: cfg.InstanceID, ProviderName: cfg.DisplayName, ProviderKind: cfg.Kind,
					// Antigravity always loads its own servers.
					Fixed: cfg.Kind == "antigravity" && server.kind == c.ServiceDuplicateAgent})
			}
			p.mu.Lock()
			p.found[source] = found
			p.mu.Unlock()
			p.changed()
		})
	}
	for _, cfg := range configs {
		if !cfg.Enabled {
			continue
		}
		look(cfg.InstanceID, p.findServers, cfg)
		switch cfg.Kind {
		case "claude":
			look(cfg.InstanceID+"/connectors", p.findConnectors, cfg)
		case "codex":
			look(cfg.InstanceID+"/connectors", p.findCodexApps, cfg)
		}
	}
	wg.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	maps.DeleteFunc(p.found, func(source string, _ map[string][]c.ServiceDuplicate) bool { return !sources[source] })
}

// foundServer is a server of the user's own for a service.
type foundServer struct{ service, kind, name string }

// findServers looks in what an agent is set up with, in its own settings and in
// Hearth's.
func (p *ServicePlugins) findServers(ctx context.Context, native mcpNativeConfig) ([]foundServer, error) {
	entries, err := native.read(ctx)
	if err != nil {
		return nil, err
	}
	var installed map[string]bool // Claude plugins are known by name only.
	var pluginServers mcpEntries
	switch native.config.Kind {
	case "claude":
		installed = claudeInstalledPlugins(claudeConfigDir(native.env, p.mcp.home, native.home))
	case "codex":
		pluginServers = codexPluginServers(filepath.Dir(native.target))
	}
	p.mcp.mu.Lock()
	defer p.mcp.mu.Unlock()
	_ = p.mcp.readManaged(ctx)
	records := slices.SortedFunc(maps.Values(p.mcp.managed), func(a, b mcpManagedRecord) int { return strings.Compare(a.ID, b.ID) })
	entries = maps.Clone(entries)
	for _, record := range records {
		if _, ok := record.Providers[native.config.InstanceID]; ok {
			delete(entries, record.providerName()) // The agent does not use its own entry.
		}
	}
	var found []foundServer
	for _, service := range p.offered() {
		for _, record := range records {
			if record.Providers[native.config.InstanceID] && service.Serves(record.Config.URL, nil) {
				found = append(found, foundServer{service.ID, c.ServiceDuplicateHearth, record.Name})
			}
		}
		for _, name := range ownServiceServers(entries, service) {
			found = append(found, foundServer{service.ID, c.ServiceDuplicateAgent, name})
		}
		for _, name := range ownServiceServers(pluginServers, service) {
			found = append(found, foundServer{service.ID, c.ServiceDuplicatePlugin, name})
		}
		if installed[service.ID] {
			found = append(found, foundServer{service.ID, c.ServiceDuplicatePlugin, service.Name})
		}
	}
	return found, nil
}

// findConnectors asks Claude Code, which needs several seconds.
func (p *ServicePlugins) findConnectors(ctx context.Context, native mcpNativeConfig) ([]foundServer, error) {
	connectors, err := p.mcp.claudeAccountConnectors(ctx, native)
	var found []foundServer
	for _, service := range p.offered() {
		for _, connector := range connectors {
			if strings.EqualFold(connector.Name, service.Name) && connector.Status != "disabled" {
				found = append(found, foundServer{service.ID, c.ServiceDuplicateConnector, connector.Name})
			}
		}
	}
	return found, err
}

// findCodexApps asks Codex for the apps of the user's ChatGPT account. They are
// no MCP servers in its settings: Codex reaches them all through one of its own.
func (p *ServicePlugins) findCodexApps(ctx context.Context, native mcpNativeConfig) ([]foundServer, error) {
	native, err := p.mcp.accountNative(native)
	if err != nil {
		return nil, err
	}
	var installed struct {
		Apps []struct {
			ID       string
			Callable bool // The app is on and has tools for the model.
		}
	}
	err = native.codex(ctx, func(client *codex.Client, _ mcpEntries, _ string) error {
		return client.Request(ctx, "app/installed", map[string]bool{"forceRefresh": true}, &installed)
	})
	if err != nil {
		return nil, err
	}
	var found []foundServer
	for _, service := range p.offered() {
		ids := codexServiceApps(codexHome(native.env, native.home), service)
		for _, app := range installed.Apps {
			if app.Callable && slices.Contains(ids, app.ID) {
				found = append(found, foundServer{service.ID, c.ServiceDuplicateConnector, service.Name})
				break
			}
		}
	}
	return found, nil
}

// codexServiceApps lists the IDs of the ChatGPT apps for service: the known
// ones, and those that the service's plugin in a Codex home names.
func codexServiceApps(home string, service plugins.Service) []string {
	ids := slices.Clone(service.CodexApps)
	// Plugins are kept as cache/<marketplace>/<plugin>/<version>.
	cache := filepath.Join(home, "plugins", "cache")
	files, _ := fs.Glob(os.DirFS(cache), "*/"+service.ID+"/*/.app.json")
	for _, file := range files {
		var declared struct {
			Apps map[string]struct{ ID string }
		}
		raw, err := os.ReadFile(filepath.Join(cache, file))
		if err != nil || json.Unmarshal(raw, &declared) != nil {
			continue
		}
		// The ID becomes part of a settings key, so it has to be a plain one.
		if id := declared.Apps[service.ID].ID; id != "" && !mcpAliasInvalid.MatchString(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// ownServers lists the user's own servers for a service, and which of them the
// agents use. One the user kept stays in the list when it is not found, so that
// the choice can be changed. It runs with mu held.
func (p *ServicePlugins) ownServers(id string, kept []c.ServiceDuplicate) []c.ServiceDuplicate {
	var own []c.ServiceDuplicate
	for _, source := range slices.Sorted(maps.Keys(p.found)) {
		own = append(own, p.found[source][id]...)
	}
	for i := range own {
		own[i].Kept = own[i].Fixed || slices.ContainsFunc(kept, func(entry c.ServiceDuplicate) bool { return entry.ProviderInstanceID == own[i].ProviderInstanceID })
	}
	for _, entry := range kept {
		if !slices.ContainsFunc(own, func(other c.ServiceDuplicate) bool { return other.ProviderInstanceID == entry.ProviderInstanceID }) {
			entry.Kept = true
			own = append(own, entry)
		}
	}
	return own
}

// chooseServiceServers decides, for each plugin among records, whether this
// launch gets the plugin's server or keeps the user's own. It returns the
// records that remain, and notes in launch what the plugins' servers replace.
func (s *McpSettings) chooseServiceServers(launch *mcpLaunch, cfg c.ProviderInstanceConfig, env map[string]string, records []mcpManagedRecord, native mcpNativeNames, reserved mcpEntries) []mcpManagedRecord {
	servers := mcpEntries{}
	for _, entries := range []mcpEntries{reserved, native.plugins, native.configured} {
		maps.Copy(servers, entries)
	}
	for _, record := range records {
		delete(servers, record.providerName()) // The launch handles it already.
	}
	for _, plugin := range slices.Clone(records) {
		if plugin.Plugin == "" {
			continue
		}
		rival := func(record mcpManagedRecord) bool {
			return record.Plugin == "" && record.Providers[cfg.InstanceID] && plugin.Service.Serves(record.Config.URL, nil)
		}
		own := ownServiceServers(servers, plugin.Service)
		keep := cfg.Kind == "antigravity" && len(own) > 0 // It cannot be hidden there.
		for _, entry := range plugin.Own {
			if entry.ProviderInstanceID != cfg.InstanceID || keep {
				continue
			}
			// The plugin takes over once the user turned the own server off. Only
			// asking the account, which takes too long here, tells of a connector or app.
			keep = entry.Kind == c.ServiceDuplicateConnector || len(own) > 0 || slices.ContainsFunc(records, rival) ||
				cfg.Kind == "claude" && claudeInstalledPlugins(claudeConfigDir(env, s.home, providerHome("claude", env, "")))[plugin.Plugin]
		}
		if keep {
			records = slices.DeleteFunc(records, func(record mcpManagedRecord) bool { return record.ID == plugin.ID })
			continue
		}
		records = slices.DeleteFunc(records, func(record mcpManagedRecord) bool {
			if !rival(record) {
				return false
			}
			// Without the record, the agent's entry it stands for would be back.
			if name := record.providerName(); native.configured[name] != nil {
				own, servers[name] = append(own, name), native.configured[name]
			}
			return true
		})
		if cfg.Kind == "codex" { // Codex does not load a server with such a name.
			own = slices.DeleteFunc(own, mcpAliasInvalid.MatchString)
		}
		if !slices.ContainsFunc(launch.services, func(other plugins.Service) bool { return other.ID == plugin.Plugin }) { // Another account's.
			launch.services = append(launch.services, plugin.Service)
		}
		for _, name := range own {
			if launch.replaced == nil {
				launch.replaced = mcpEntries{}
			}
			launch.replaced[name] = servers[name]
		}
	}
	return records
}

// ownServiceServers names the servers in entries that are on and reach service.
func ownServiceServers(entries mcpEntries, service plugins.Service) []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if address, command := mcpEntryTarget(entries[name]); mcpServerEnabled(entries[name]) && service.Serves(address, command) {
			names = append(names, name)
		}
	}
	return names
}

// mcpEntryTarget reads the address of an MCP server, or the command that starts
// it, from any Provider's settings.
func mcpEntryTarget(raw json.RawMessage) (address string, command []string) {
	var entry struct {
		URL     string
		Command json.RawMessage
		Args    []string
	}
	_ = json.Unmarshal(raw, &entry)
	var program string
	if json.Unmarshal(entry.Command, &command) != nil && json.Unmarshal(entry.Command, &program) == nil && program != "" {
		command = []string{program}
	}
	return entry.URL, append(command, entry.Args...)
}

// claudeInstalledPlugins names the plugins installed in a Claude configuration
// that are not turned off.
func claudeInstalledPlugins(dir string) map[string]bool {
	var installed struct{ Plugins map[string]json.RawMessage }
	raw, err := os.ReadFile(filepath.Join(dir, "plugins", "installed_plugins.json"))
	if err != nil || json.Unmarshal(raw, &installed) != nil {
		return nil
	}
	var settings struct{ EnabledPlugins map[string]json.RawMessage }
	if raw, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &settings)
	}
	names := map[string]bool{}
	for key := range installed.Plugins { // As plugin@marketplace.
		if string(settings.EnabledPlugins[key]) != "false" {
			name, _, _ := strings.Cut(key, "@")
			names[strings.ToLower(name)] = true
		}
	}
	return names
}
