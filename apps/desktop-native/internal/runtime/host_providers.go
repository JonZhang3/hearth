package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// HostProviders owns the executable adapters and maintenance state for one host.
type HostProviders struct {
	Registry    *ProviderRegistryState
	Maintenance *NativeProviderMaintenance
	NewProbe    func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error)
}

// OpenHostProviders uses only the owning host's configuration and environment.
// The caller controls when probing starts and when background work stops.
func OpenHostProviders(probeContext context.Context, storage *SQLiteStorage, events *RuntimeEventBus, home string, environment func() map[string]string) (*HostProviders, error) {
	// Seed the same default identities without overwriting saved configuration.
	for _, provider := range []struct{ ID, Name string }{{"codex", "Codex"}, {"claude", "Claude Code"}, {"opencode", "OpenCode"}, {"pi", "Pi"}} {
		if err := storage.InsertProviderIfMissing(c.ProviderInstanceConfig{InstanceID: provider.ID, Kind: provider.ID, DisplayName: provider.Name, Enabled: true, BinaryPath: provider.ID, LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}); err != nil {
			return nil, err
		}
	}
	configs, err := storage.ListProviders()
	if err != nil {
		return nil, err
	}
	var maintenance *NativeProviderMaintenance
	registry, err := NewPublishingProviderRegistryState(storage, configs, "zh-CN", events, func(config c.ProviderInstanceConfig, version *string) (*c.ProviderMaintenanceInfo, error) {
		return maintenance.Info(config, version)
	})
	if err != nil {
		return nil, err
	}
	probeFactory := func(config c.ProviderInstanceConfig) (*ProviderProbeAdapter, error) {
		if config.Kind == "codex" {
			return NewNativeCodexProbe(config, home, home, environment, nil)
		}
		return NewNativeCatalogProbe(config, home, home, environment)
	}
	for _, config := range configs {
		if !config.Enabled {
			continue
		}
		adapter, err := probeFactory(config)
		if err != nil {
			return nil, err
		}
		if err = registry.ReplaceAdapter(config, adapter, nil); err != nil {
			return nil, err
		}
	}
	maintenance = NewNativeProviderMaintenance(ProviderMaintenanceRegistry{
		GetConfig: registry.Config, ListConfigs: storage.ListProviders, Snapshot: registry.Snapshot,
		BackgroundStopped: registry.BackgroundStopped, PublishSnapshot: registry.PublishMaintenance,
		Refresh:                func(id string) ([]c.ProviderSnapshot, error) { return registry.Refresh(probeContext, id) },
		GetApplicationSettings: storage.GetProviderApplicationSettings,
	}, registry.ProbeTasks(), nil)
	return &HostProviders{registry, maintenance, probeFactory}, nil
}

// ListOnDemand probes stale adapters only while a client is reading this host.
// The Relay has no desktop activity lease to justify a periodic probe timer.
func (h *HostProviders) ListOnDemand(ctx context.Context) ([]c.ProviderSettingsEntry, error) {
	for _, entry := range h.Registry.BackgroundAdapters() {
		if snapshot := h.Registry.Snapshot(entry.Adapter.InstanceID); snapshot != nil {
			checked, err := time.Parse(time.RFC3339Nano, snapshot.CheckedAt)
			if age := time.Since(checked); err == nil && age >= 0 && age < providerRefreshInterval {
				continue
			}
		}
		if _, err := h.Registry.ProbeTasks().Probe(ctx, entry.Adapter); err != nil {
			return nil, err
		}
	}
	return h.Registry.ListNativeSettings()
}
