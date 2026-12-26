package runtime

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// servicePluginDuplicateTimeout bounds the look for duplicates. What an agent
// has not told by then is left out.
const servicePluginDuplicateTimeout = 15 * time.Second

// duplicates finds the ways an agent already reaches the service, so that the
// user does not connect it twice by accident. MCP servers of single Projects are
// not looked at.
func (p *ServicePlugins) duplicates(ctx context.Context, service plugins.Service) []c.ServiceDuplicate {
	ctx, cancel := context.WithTimeout(ctx, servicePluginDuplicateTimeout)
	defer cancel()
	configs, err := p.storage.ListProviders()
	if err != nil {
		return []c.ServiceDuplicate{}
	}
	results := make([][]c.ServiceDuplicate, len(configs))
	var wg sync.WaitGroup
	for i, cfg := range configs {
		if cfg.Enabled {
			wg.Go(func() { results[i] = p.mcp.serviceDuplicates(ctx, cfg, service) })
		}
	}
	wg.Wait()
	return append([]c.ServiceDuplicate{}, slices.Concat(results...)...)
}

func (s *McpSettings) serviceDuplicates(ctx context.Context, cfg c.ProviderInstanceConfig, service plugins.Service) []c.ServiceDuplicate {
	native, err := s.native(cfg.InstanceID)
	if err != nil {
		return nil
	}
	var found []c.ServiceDuplicate
	add := func(kind, name string) {
		found = append(found, c.ServiceDuplicate{Kind: kind, ProviderInstanceID: cfg.InstanceID, ProviderName: cfg.DisplayName, Name: name,
			Fixed: kind == c.ServiceDuplicateAgent && cfg.Kind == "claude"})
	}
	s.mu.Lock()
	_ = s.readManaged(ctx)
	managed := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(s.managed)) {
		record := s.managed[id]
		if record.Providers[cfg.InstanceID] && service.Serves(record.Config.URL, nil) {
			add(c.ServiceDuplicateHearth, record.Name)
		}
		if _, ok := record.Providers[cfg.InstanceID]; ok {
			managed[record.providerName()] = true // The agent does not use its own entry.
		}
	}
	s.mu.Unlock()
	// An agent that does not answer has nothing to report.
	entries, _ := native.read(ctx)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if managed[name] || !mcpServerEnabled(entries[name]) {
			continue
		}
		if address, command := mcpEntryTarget(entries[name]); service.Serves(address, command) {
			add(c.ServiceDuplicateAgent, name)
		}
	}
	switch cfg.Kind {
	case "claude":
		for name := range claudeInstalledPlugins(claudeConfigDir(native.env, s.home, native.home)) {
			if strings.EqualFold(name, service.ID) {
				add(c.ServiceDuplicatePlugin, name)
			}
		}
		connectors, _ := s.claudeAccountConnectors(ctx, native)
		for _, connector := range connectors {
			if strings.EqualFold(connector.Name, service.Name) && connector.Status != "disabled" {
				add(c.ServiceDuplicateConnector, connector.Name)
			}
		}
	case "codex":
		if codexPluginServers(filepath.Dir(native.target))[service.ID] {
			add(c.ServiceDuplicatePlugin, service.ID)
		}
	}
	return found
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
	if json.Unmarshal(entry.Command, &command) != nil && json.Unmarshal(entry.Command, &program) == nil {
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
			names[name] = true
		}
	}
	return names
}
