package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type providerRegistrySettingsCapture struct {
	Configs  []c.ProviderInstanceConfig
	View     ProviderSelectionView
	Checking map[string]c.ProviderSnapshot
	Inactive map[string]bool
}

// captureSettings takes one detached configuration/snapshot/proof view. Adapter
// Checking follows the same non-reentrant contract as the probe admission owner;
// maintenance projection and response parsing run after releasing that lock.
func (state *ProviderRegistryState) captureSettings(allowInactive bool) (*providerRegistrySettingsCapture, error) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	captured := providerRegistrySettingsCapture{Configs: []c.ProviderInstanceConfig{}, View: state.view, Checking: map[string]c.ProviderSnapshot{}, Inactive: map[string]bool{}}
	for _, entry := range state.view {
		config := state.configs[entry.InstanceID]
		captured.Configs = append(captured.Configs, config)
		if !config.Enabled || entry.Snapshot != nil {
			continue
		}
		slot := state.probes.slots[entry.InstanceID]
		if slot == nil || slot.authority == nil {
			if allowInactive {
				captured.Inactive[entry.InstanceID] = true
				continue
			}
			return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance "+entry.InstanceID+" is not active.")
		}
		captured.Checking[entry.InstanceID] = slot.authority.Checking()
	}
	raw, err := json.Marshal(captured)
	if err != nil {
		return nil, err
	}
	var detached providerRegistrySettingsCapture
	if err = json.Unmarshal(raw, &detached); err != nil {
		return nil, err
	}
	return &detached, nil
}

// ListSettings returns every configured instance using the current ordered view,
// hidden configuration projection and generation-gated Terminal readiness. It
// requires the real maintenance owner instead of supplying placeholder metadata.
func (state *ProviderRegistryState) ListSettings() ([]c.ProviderSettingsEntry, error) {
	return state.listSettings(false)
}

// ListNativeSettings retains configured providers whose Native adapter is not
// available. The missing adapter supplies neither a snapshot nor launch proof.
func (state *ProviderRegistryState) ListNativeSettings() ([]c.ProviderSettingsEntry, error) {
	return state.listSettings(true)
}

func (state *ProviderRegistryState) listSettings(allowInactive bool) ([]c.ProviderSettingsEntry, error) {
	if state.maintenance == nil {
		return nil, errors.New("Provider settings require the maintenance owner")
	}
	captured, err := state.captureSettings(allowInactive)
	if err != nil {
		return nil, err
	}
	entries := make([]c.ProviderSettingsEntry, 0, len(captured.Configs))
	for index, config := range captured.Configs {
		presentation := config
		if captured.Inactive[config.InstanceID] {
			presentation.Enabled = false
		}
		entry, err := ProviderSettingsEntryProjection(presentation, captured.View[index], func(config c.ProviderInstanceConfig) (*c.ProviderSnapshot, error) {
			snapshot, exists := captured.Checking[config.InstanceID]
			if !exists {
				return nil, errors.New("captured checking snapshot is missing")
			}
			return &snapshot, nil
		}, func(config c.ProviderInstanceConfig, version *string) (c.ProviderMaintenanceInfo, error) {
			info, err := state.maintenance(captured.Configs[index], version)
			if err != nil {
				return c.ProviderMaintenanceInfo{}, err
			}
			if info == nil {
				return c.ProviderMaintenanceInfo{}, errors.New("maintenance projection is missing")
			}
			return *info, nil
		})
		if err != nil {
			return nil, err
		}
		entry.Config.Enabled = config.Enabled
		entries = append(entries, *entry)
	}
	return entries, nil
}

// HandleList exposes the original provider.list envelope without resolving
// secret values or instantiating an adapter merely to serve a settings read.
func (state *ProviderRegistryState) HandleList(_ context.Context, request c.Request) (any, error) {
	if request.Method != "provider.list" {
		return nil, fmt.Errorf("unsupported Provider list method: %s", request.Method)
	}
	if _, err := c.ParseProviderListRequest(request.Params); err != nil {
		return nil, err
	}
	return state.ListSettings()
}

// ComposerCatalog captures only non-secret selection metadata under one Registry
// lock. Metadata-only adapters can supply choices without admitting Chat
// execution. A live adapter may supply checking state; absent adapters stay nil.
func (state *ProviderRegistryState) ComposerCatalog() ([]c.ChatConfigurationProvider, error) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	result := make([]c.ChatConfigurationProvider, 0, len(state.view))
	for _, entry := range state.view {
		config := state.configs[entry.InstanceID]
		snapshot := entry.Snapshot
		if snapshot == nil && config.Enabled {
			if slot := state.probes.slots[entry.InstanceID]; slot != nil && slot.authority != nil {
				checking := slot.authority.Checking()
				snapshot = &checking
			}
		}
		result = append(result, c.ChatConfigurationProvider{InstanceID: entry.InstanceID, Kind: config.Kind, DisplayName: config.DisplayName, Enabled: config.Enabled, Snapshot: snapshot})
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return c.ParseChatConfigurationCatalog(raw)
}
