package runtime

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderConfigurationAdapterEffects supplies actual adapter/MCP owners. Install
// must use InstallPreparedAdapter with the supplied generation, then subscribe
// and probe. Cached hydration is presentation-only;
// callbacks are mandatory and never substituted with successful no-ops.
type ProviderConfigurationAdapterEffects struct {
	HasAdapter             func(string) bool
	UpdatePresentation     func(c.ProviderInstanceConfig) error
	DisposeAdapter         func(string) error
	DisposeAccountAdapters func(string) error
	RemoveAdapter          func(string)
	InvalidateMaintenance  func(string)
	Install                func(c.ProviderInstanceConfig, uint64) error
	DetachMCP              func(string) error
	InstanceRemoved        func(string) error
}

// ProviderConfigurationRegistryLifecycle binds configuration mutations to the
// native Registry state and account owner while retaining external process owners.
type ProviderConfigurationRegistryLifecycle struct {
	storage  ProviderConfigurationStorage
	state    *ProviderRegistryState
	accounts *ProviderAccountRuntime
	effects  ProviderConfigurationAdapterEffects
}

func NewProviderConfigurationRegistryLifecycle(storage ProviderConfigurationStorage, state *ProviderRegistryState, accounts *ProviderAccountRuntime, effects ProviderConfigurationAdapterEffects) (*ProviderConfigurationRegistryLifecycle, error) {
	if storage == nil || state == nil || accounts == nil || effects.HasAdapter == nil || effects.UpdatePresentation == nil || effects.DisposeAdapter == nil || effects.DisposeAccountAdapters == nil || effects.RemoveAdapter == nil || effects.InvalidateMaintenance == nil || effects.Install == nil || effects.DetachMCP == nil || effects.InstanceRemoved == nil {
		return nil, errors.New("Provider configuration requires complete Registry lifecycle owners")
	}
	return &ProviderConfigurationRegistryLifecycle{storage, state, accounts, effects}, nil
}
func (l *ProviderConfigurationRegistryLifecycle) HasAdapter(id string) bool {
	return l.effects.HasAdapter(id)
}
func (l *ProviderConfigurationRegistryLifecycle) UpdateAdapterPresentation(config c.ProviderInstanceConfig) error {
	if err := l.effects.UpdatePresentation(config); err != nil {
		return err
	}
	return l.state.UpdatePresentation(config)
}
func (l *ProviderConfigurationRegistryLifecycle) RequireSettingsEntry(id string) (*c.ProviderSettingsEntry, error) {
	entries, err := l.state.ListSettings()
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Config.InstanceID == id {
			return &entry, nil
		}
	}
	return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance "+id+" is not configured.")
}
func (l *ProviderConfigurationRegistryLifecycle) InvalidateProbe(id string) {
	l.state.probes.Invalidate(id)
}
func (l *ProviderConfigurationRegistryLifecycle) InvalidateMaintenance(id string) {
	l.effects.InvalidateMaintenance(id)
}
func (l *ProviderConfigurationRegistryLifecycle) DisposeAdapter(id string) error {
	return l.effects.DisposeAdapter(id)
}
func (l *ProviderConfigurationRegistryLifecycle) DisposeAccountAdapters(id string) error {
	return l.effects.DisposeAccountAdapters(id)
}
func (l *ProviderConfigurationRegistryLifecycle) RemoveAdapterState(id string) {
	l.effects.RemoveAdapter(id)
	l.state.ClearDisposedAdapter(id)
}
func (l *ProviderConfigurationRegistryLifecycle) AdvanceAdapterGeneration(id string) {
	l.state.AdvanceDisposedGeneration(id)
}
func (l *ProviderConfigurationRegistryLifecycle) InstallAdapter(config c.ProviderInstanceConfig) error {
	generation, err := l.state.PreparedAdapterGeneration(config.InstanceID)
	if err != nil {
		return err
	}
	return l.effects.Install(config, generation)
}
func (l *ProviderConfigurationRegistryLifecycle) DetachMCPProvider(id string) error {
	return l.effects.DetachMCP(id)
}
func (l *ProviderConfigurationRegistryLifecycle) RemoveAccounts(id string) error {
	return l.accounts.RemoveAll(id)
}
func (l *ProviderConfigurationRegistryLifecycle) InstanceRemoved(id string) error {
	return l.effects.InstanceRemoved(id)
}
func (l *ProviderConfigurationRegistryLifecycle) ForgetConfiguration(id string) error {
	return l.state.ForgetConfiguration(id)
}
func (l *ProviderConfigurationRegistryLifecycle) FirstOperationalSelection() (*c.ModelSelection, error) {
	return l.state.FirstOperationalSelection()
}
func (l *ProviderConfigurationRegistryLifecycle) ReplaceUnavailableCommitSelection(id string) error {
	configs, err := l.storage.ListProviders()
	if err != nil {
		return err
	}
	for _, config := range configs {
		if config.InstanceID == id {
			if err := l.state.SyncDisposedConfiguration(config); err != nil {
				return err
			}
			break
		}
	}
	settings, err := l.storage.GetProviderApplicationSettings()
	if err != nil {
		return err
	}
	if settings.CommitMessageModel == nil || settings.CommitMessageModel.InstanceID != id {
		return nil
	}
	fallback, err := l.state.FirstOperationalSelection()
	if err != nil {
		return err
	}
	settings.CommitMessageModel = fallback
	_, err = l.storage.SaveProviderApplicationSettings(*settings)
	return err
}

var _ ProviderConfigurationLifecycle = (*ProviderConfigurationRegistryLifecycle)(nil)
