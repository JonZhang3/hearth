package runtime

import (
	"context"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// BackgroundAdapters captures live adapter identities in Registry order. Saved
// configurations alone cannot authorize periodic CLI execution.
func (state *ProviderRegistryState) BackgroundAdapters() []ProviderBackgroundAdapter {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	result := []ProviderBackgroundAdapter{}
	for _, entry := range state.view {
		slot := state.probes.slots[entry.InstanceID]
		if entry.Enabled && slot != nil && slot.authority != nil {
			result = append(result, ProviderBackgroundAdapter{Kind: state.configs[entry.InstanceID].Kind, Adapter: slot.authority})
		}
	}
	return result
}

// OwnsAdapter rechecks a captured handle after asynchronous discovery.
func (state *ProviderRegistryState) OwnsAdapter(adapter *ProviderProbeAdapter) bool {
	if adapter == nil {
		return false
	}
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slots[adapter.InstanceID]
	return slot != nil && slot.authority == adapter
}

// Snapshot returns detached presentation state without granting probe authority.
func (state *ProviderRegistryState) Snapshot(instanceID string) *c.ProviderSnapshot {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	entry := state.view.find(instanceID)
	if entry == nil || entry.Snapshot == nil {
		return nil
	}
	snapshot, err := cloneRegistrySnapshot(*entry.Snapshot)
	if err != nil {
		return nil
	}
	return &snapshot
}

// Refresh admits current live adapters through the shared coalescing owner.
// Maintenance and a Settings refresh therefore cannot launch competing probes.
func (state *ProviderRegistryState) Refresh(ctx context.Context, instanceID string) ([]c.ProviderSnapshot, error) {
	adapters := state.BackgroundAdapters()
	results := []c.ProviderSnapshot{}
	for _, entry := range adapters {
		if instanceID != "" && entry.Adapter.InstanceID != instanceID {
			continue
		}
		result, err := state.probes.Probe(ctx, entry.Adapter)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	if instanceID != "" && len(results) == 0 {
		return nil, errors.New("Provider adapter is unavailable")
	}
	return results, nil
}

// PublishMaintenance uses the current readiness snapshot, not a snapshot captured
// before an HTTP discovery. A replaced configuration must not publish stale state.
func (state *ProviderRegistryState) PublishMaintenance(_ c.ProviderSnapshot, config c.ProviderInstanceConfig) error {
	state.probes.mu.Lock()
	current, exists := state.configs[config.InstanceID]
	entry := state.view.find(config.InstanceID)
	if state.backgroundStopped || !exists || entry == nil || entry.Snapshot == nil {
		state.probes.mu.Unlock()
		return nil
	}
	a, err := ProviderMaintenanceFingerprint(current)
	if err != nil {
		state.probes.mu.Unlock()
		return err
	}
	b, err := ProviderMaintenanceFingerprint(config)
	if err != nil {
		state.probes.mu.Unlock()
		return err
	}
	if a != b {
		state.probes.mu.Unlock()
		return nil
	}
	if state.maintenance == nil || state.bus == nil {
		state.probes.mu.Unlock()
		return errors.New("Provider maintenance publication requires its event owner")
	}
	settings, err := state.storage.GetProviderApplicationSettings()
	if err != nil {
		state.probes.mu.Unlock()
		return err
	}
	info, err := state.maintenance(current, entry.Snapshot.Version)
	if err != nil {
		state.probes.mu.Unlock()
		return err
	}
	if info == nil {
		state.probes.mu.Unlock()
		return errors.New("Provider maintenance publication requires its event owner")
	}
	_, drain, err := queueProviderProbe(state.bus, current, CommittedProviderProbe{Snapshot: *entry.Snapshot, ApplicationSettings: *settings, TerminalLaunchable: entry.Enabled && entry.TerminalLaunchable()}, *info)
	state.probes.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
