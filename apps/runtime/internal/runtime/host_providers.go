package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync/atomic"
	"time"
)

// HostProviders owns the executable adapters and maintenance state for one host.
type HostProviders struct {
	Registry    *ProviderRegistryState
	Maintenance *ProviderMaintenance
	NewProbe    func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error)
	accounts    *atomic.Pointer[ProviderAccountExecutions]
}

// AttachAccounts lets probes run as an instance's default account. The
// accounts need the Registry first, so they come after it; attach them before
// probing starts.
func (h *HostProviders) AttachAccounts(accounts *ProviderAccountExecutions) {
	h.accounts.Store(accounts)
}

// OpenHostProviders uses only the owning host's configuration and environment.
// The caller controls when probing starts and when background work stops.
func OpenHostProviders(probeContext context.Context, storage *SQLiteStorage, events *RuntimeEventBus, home string, environment func() map[string]string) (*HostProviders, error) {
	configs, err := storage.ListProviders()
	if err != nil {
		return nil, err
	}
	storage.providerCache.Prune(configs)
	var maintenance *ProviderMaintenance
	registry, err := NewPublishingProviderRegistryState(storage, configs, "zh-CN", events, func(config c.ProviderInstanceConfig, version *string) (*c.ProviderMaintenanceInfo, error) {
		return maintenance.Info(config, version)
	})
	if err != nil {
		return nil, err
	}
	accounts := &atomic.Pointer[ProviderAccountExecutions]{}
	probeFactory := func(config c.ProviderInstanceConfig) (*ProviderProbeAdapter, error) {
		account := func() (map[string]*string, error) {
			owner := accounts.Load()
			if owner == nil {
				return nil, nil
			}
			execution, err := owner.Resolve(config, nil)
			if err != nil {
				return nil, err
			}
			return execution.EnvironmentOverrides, nil
		}
		if config.Kind == "codex" {
			return NewCodexProbe(config, home, home, environment, account)
		}
		return NewCatalogProbe(config, home, home, environment, account)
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
	maintenance = NewProviderMaintenance(ProviderMaintenanceRegistry{
		GetConfig: registry.Config, ListConfigs: storage.ListProviders, Snapshot: registry.Snapshot,
		BackgroundStopped: registry.BackgroundStopped, PublishSnapshot: registry.PublishMaintenance,
		Refresh:                func(id string) ([]c.ProviderSnapshot, error) { return registry.Refresh(probeContext, id) },
		GetApplicationSettings: storage.GetProviderApplicationSettings,
	}, registry.ProbeTasks(), nil)
	return &HostProviders{registry, maintenance, probeFactory, accounts}, nil
}

// ListOnDemand probes stale adapters only while a client is reading this host.
// The Relay has no desktop activity lease to justify a periodic probe timer.
// The probes run side by side. A phone gets what is known at once, as
// HostProvidersChanged tells it what they find. Others wait for them.
func (h *HostProviders) ListOnDemand(ctx context.Context) ([]c.ProviderSettingsEntry, error) {
	var probes []ProviderProbeAwaiter
	for _, entry := range h.Registry.BackgroundAdapters() {
		if snapshot := h.Registry.Snapshot(entry.Adapter.InstanceID); snapshot != nil {
			checked, err := time.Parse(time.RFC3339Nano, snapshot.CheckedAt)
			if age := time.Since(checked); err == nil && age >= 0 && age < providerRefreshInterval {
				continue
			}
		}
		probes = append(probes, h.Registry.ProbeTasks().Begin(entry.Adapter))
	}
	if !fromPhone(ctx) {
		for _, wait := range probes {
			if _, err := wait(ctx); err != nil {
				return nil, err
			}
		}
	}
	return h.Registry.ListNativeSettings()
}
