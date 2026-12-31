package runtime

import (
	"context"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The helpers below reach one step of a longer production operation, taking the
// locks its production caller holds, so that a test can set up or observe it.

// SaveProjectHostBinding stores one binding, as adding a folder does.
func (s *SQLiteStorage) SaveProjectHostBinding(binding c.ProjectHostBinding) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveProjectHostBindingLocked(binding)
}

// Sync reads every folder of a Project again.
func (p *ProjectAdder) Sync(ctx context.Context, id string) (*c.ProjectWithWorktrees, error) {
	project, folders, err := p.localFolders(id)
	if err != nil {
		return nil, err
	}
	for i := range folders {
		if err := p.syncFolder(ctx, *project, &folders[i]); err != nil {
			return nil, err
		}
	}
	return p.projectWithWorktrees(id)
}

// AssertRemovable reports whether a host may be removed.
func (m *SSHConnectionManager) AssertRemovable(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.assertRemovableLocked(id)
}

// Expand checks and expands the plugins named in a prompt, as sending it does.
func (catalog *BundledPluginCatalog) Expand(ctx context.Context, policy *PluginPolicyState, prompt string, expanded *string) (string, error) {
	if err := catalog.AssertAvailable(ctx, policy, prompt); err != nil {
		return "", err
	}
	body := prompt
	if expanded != nil {
		body = *expanded
	}
	return catalog.ExpandCalls(ctx, policy, catalog.Calls(prompt), body)
}

// Execute runs one confirmed maintenance operation.
func (owner *ProviderMaintenanceOperations) Execute(resolutionID string, effects ProviderMaintenanceExecutionEffects, onStart func(string) error) (*c.ProviderMaintenanceResult, error) {
	resolutions, err := owner.consumeConfirmations([]string{resolutionID})
	if err != nil {
		return nil, err
	}
	return owner.executeConfirmed(resolutions[0], effects, onStart)
}

// NewProviderProbeTasks commits probes without anything to publish afterwards.
func NewProviderProbeTasks(timeout time.Duration, previous func(string) *c.ProviderSnapshot, commit func(*ProviderProbeAdapter, uint64, c.ProviderSnapshot) (c.ProviderSnapshot, error)) *ProviderProbeTasks {
	if commit == nil {
		panic("probe tasks require commit owner")
	}
	return newProviderProbeTasks(timeout, previous, func(adapter *ProviderProbeAdapter, generation uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, func(), error) {
		value, err := commit(adapter, generation, snapshot)
		return value, nil, err
	})
}

// PublishProviderProbe queues a committed probe and delivers it at once.
func PublishProviderProbe(bus *RuntimeEventBus, config c.ProviderInstanceConfig, committed CommittedProviderProbe, maintenance c.ProviderMaintenanceInfo) (c.RuntimeEventEnvelope, error) {
	envelope, drain, err := queueProviderProbe(bus, config, committed, maintenance)
	if drain != nil {
		drain()
	}
	return envelope, err
}

// ReplaceAuthority hands probing to another adapter, as replacing it does.
func (p *ProviderProbeTasks) ReplaceAuthority(id string, adapter *ProviderProbeAdapter) uint64 {
	if adapter != nil && (adapter.InstanceID != id || adapter.Probe == nil || adapter.Checking == nil) {
		panic("invalid probe adapter identity")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot(id)
	p.invalidate(slot)
	slot.authority = adapter
	slot.adapterGeneration++
	return slot.adapterGeneration
}
