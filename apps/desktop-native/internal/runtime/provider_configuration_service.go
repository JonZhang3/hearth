package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderConfigurationStorage preserves the original configuration/settings
// persistence boundary; adapter cleanup is deliberately outside SQLite.
type ProviderConfigurationStorage interface {
	ProviderApplicationSettingsStorage
	ListProviders() ([]c.ProviderInstanceConfig, error)
	UpsertProvider(c.ProviderInstanceConfig) error
	DeleteProvider(string) (bool, error)
}

// ProviderConfigurationLifecycle supplies the Registry's actual adapter, account,
// MCP and probe owners. RemoveAdapterState removes both adapter and snapshot;
// generation advancement remains separate and follows disposal. InstallAdapter
// must install, hydrate cached state, track events, and probe in that order.
type ProviderConfigurationLifecycle interface {
	HasAdapter(string) bool
	UpdateAdapterPresentation(c.ProviderInstanceConfig) error
	RequireSettingsEntry(string) (*c.ProviderSettingsEntry, error)
	InvalidateProbe(string)
	InvalidateMaintenance(string)
	DisposeAdapter(string) error
	DisposeAccountAdapters(string) error
	RemoveAdapterState(string)
	AdvanceAdapterGeneration(string)
	InstallAdapter(c.ProviderInstanceConfig) error
	ReplaceUnavailableCommitSelection(string) error
	DetachMCPProvider(string) error
	RemoveAccounts(string) error
	InstanceRemoved(string) error
	ForgetConfiguration(string) error
	FirstOperationalSelection() (*c.ModelSelection, error)
}

// ProviderConfigurationService preserves Registry mutation ordering, including
// partial failures after persistence. It does not invent rollback or replace live
// sessions when only presentation/new-Terminal preferences change.
type ProviderConfigurationService struct {
	storage   ProviderConfigurationStorage
	lifecycle ProviderConfigurationLifecycle
}

func NewProviderConfigurationService(storage ProviderConfigurationStorage, lifecycle ProviderConfigurationLifecycle) *ProviderConfigurationService {
	if storage == nil || lifecycle == nil {
		panic("Provider configuration requires storage and Registry lifecycle")
	}
	return &ProviderConfigurationService{storage, lifecycle}
}

// Update persists the validated patch before deciding whether to reuse the live
// adapter. Configuration changes invalidate old probes before disposing sessions.
func (service *ProviderConfigurationService) Update(patch c.ProviderSettingsPatch) (*c.ProviderSettingsEntry, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	patch, err = c.ParseProviderSettingsPatch(raw)
	if err != nil {
		return nil, err
	}
	var id string
	_ = json.Unmarshal(patch["instanceId"], &id)
	configs, err := service.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	var current *c.ProviderInstanceConfig
	for i := range configs {
		if configs[i].InstanceID == id {
			current = &configs[i]
			break
		}
	}
	if current == nil {
		return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance "+id+" is not configured.")
	}
	next, err := ApplyProviderSettingsPatch(*current, patch)
	if err != nil {
		return nil, err
	}
	if err = service.storage.UpsertProvider(*next); err != nil {
		return nil, err
	}
	existing := service.lifecycle.HasAdapter(id)
	previousFingerprint, err := ProviderModelCatalogFingerprint(*current)
	if err != nil {
		return nil, err
	}
	nextFingerprint, err := ProviderModelCatalogFingerprint(*next)
	if err != nil {
		return nil, err
	}
	if existing && current.Enabled == next.Enabled && previousFingerprint == nextFingerprint {
		if err = service.lifecycle.UpdateAdapterPresentation(*next); err != nil {
			return nil, err
		}
		return service.lifecycle.RequireSettingsEntry(id)
	}
	service.lifecycle.InvalidateProbe(id)
	service.lifecycle.InvalidateMaintenance(id)
	if existing {
		if err = service.lifecycle.DisposeAdapter(id); err != nil {
			return nil, err
		}
	}
	if err = service.lifecycle.DisposeAccountAdapters(id); err != nil {
		return nil, err
	}
	service.lifecycle.RemoveAdapterState(id)
	service.lifecycle.AdvanceAdapterGeneration(id)
	if next.Enabled {
		err = service.lifecycle.InstallAdapter(*next)
	} else {
		err = service.lifecycle.ReplaceUnavailableCommitSelection(id)
	}
	if err != nil {
		return nil, err
	}
	return service.lifecycle.RequireSettingsEntry(id)
}

// Delete rejects built-in instances before side effects, disposes owned sessions
// before deleting persistent configuration, and replaces only the original two
// selection fields. Chat-title selection is intentionally preserved.
func (service *ProviderConfigurationService) Delete(id string) (*c.ProviderConfigurationDeleteResult, error) {
	if isDefaultProviderInstance(id) {
		return nil, sshPromptError("PROVIDER_DEFAULT_DELETE", "Default Provider instances cannot be deleted.")
	}
	existing := service.lifecycle.HasAdapter(id)
	service.lifecycle.InvalidateProbe(id)
	if existing {
		if err := service.lifecycle.DisposeAdapter(id); err != nil {
			return nil, err
		}
	}
	if err := service.lifecycle.DisposeAccountAdapters(id); err != nil {
		return nil, err
	}
	service.lifecycle.RemoveAdapterState(id)
	service.lifecycle.InvalidateMaintenance(id)
	service.lifecycle.AdvanceAdapterGeneration(id)
	if err := service.lifecycle.DetachMCPProvider(id); err != nil {
		return nil, err
	}
	if err := service.lifecycle.RemoveAccounts(id); err != nil {
		return nil, err
	}
	if err := service.lifecycle.InstanceRemoved(id); err != nil {
		return nil, err
	}
	removed, err := service.storage.DeleteProvider(id)
	if err != nil {
		return nil, err
	}
	if err := service.lifecycle.ForgetConfiguration(id); err != nil {
		return nil, err
	}
	settings, err := service.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	replaceCommit := settings.CommitMessageModel != nil && settings.CommitMessageModel.InstanceID == id
	replaceDefault := settings.DefaultChatModel != nil && settings.DefaultChatModel.InstanceID == id
	if replaceCommit || replaceDefault {
		fallback, err := service.lifecycle.FirstOperationalSelection()
		if err != nil {
			return nil, err
		}
		next := *settings
		if replaceCommit {
			next.CommitMessageModel = fallback
		}
		if replaceDefault {
			next.DefaultChatModel = fallback
		}
		settings, err = service.storage.SaveProviderApplicationSettings(next)
		if err != nil {
			return nil, err
		}
	}
	return &c.ProviderConfigurationDeleteResult{Removed: removed, Settings: settings}, nil
}

// Handle validates the original transport-neutral envelopes before any lifecycle
// effect. A disconnected caller does not roll back an already persisted edit.
func (service *ProviderConfigurationService) Handle(_ context.Context, request c.Request) (any, error) {
	input, err := c.ParseProviderConfigurationRequest(request.Method, request.Params)
	if err != nil {
		return nil, err
	}
	switch value := input.(type) {
	case c.ProviderConfigurationUpdateParams:
		return service.Update(value.Patch)
	case c.ProviderConfigurationDeleteParams:
		return service.Delete(value.InstanceID)
	default:
		panic("validated Provider configuration request has unknown type")
	}
}
