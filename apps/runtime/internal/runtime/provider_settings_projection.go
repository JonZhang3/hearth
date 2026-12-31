package runtime

import (
	"encoding/json"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderSettingsEntryProjection follows listSettings for one configured
// instance. The registry retains ordering, adapter ownership and maintenance
// discovery; checking is called only for an enabled instance without a snapshot.
// Call with a consistently captured registry view, outside any callback lock.
func ProviderSettingsEntryProjection(config c.ProviderInstanceConfig, state ProviderSelectionEntry, checking func(c.ProviderInstanceConfig) (*c.ProviderSnapshot, error), maintenance func(c.ProviderInstanceConfig, *string) (c.ProviderMaintenanceInfo, error)) (*c.ProviderSettingsEntry, error) {
	if state.InstanceID != config.InstanceID {
		return nil, fmt.Errorf("provider settings state belongs to a different instance")
	}
	safe, err := ProviderSettingsProjection(config)
	if err != nil {
		return nil, err
	}
	var snapshot *c.ProviderSnapshot
	if config.Enabled {
		snapshot = state.Snapshot
		if snapshot == nil {
			if checking == nil {
				return nil, fmt.Errorf("provider checking snapshot owner is required")
			}
			snapshot, err = checking(config)
			if err != nil {
				return nil, err
			}
			if snapshot == nil {
				return nil, fmt.Errorf("provider checking snapshot is missing")
			}
		}
	}
	if maintenance == nil {
		return nil, fmt.Errorf("provider maintenance owner is required")
	}
	// Disabled instances hide their snapshot but still use its installed version
	// to compute maintenance. A synthetic checking snapshot cannot grant readiness.
	var version *string
	if state.Snapshot != nil {
		version = state.Snapshot.Version
	}
	info, err := maintenance(config, version)
	if err != nil {
		return nil, err
	}
	isDefault := isDefaultProviderInstance(config.InstanceID)
	entry := c.ProviderSettingsEntry{Config: *safe, Snapshot: snapshot, TerminalLaunchable: config.Enabled && state.TerminalLaunchable(), IsDefault: isDefault, Maintenance: info,
		TerminalAdditions: terminalLaunchAdditions(config.Kind, config.Kind == "opencode" && openCodeVersion2(version))}
	// Validate and detach nested state at the same boundary used by settings RPC.
	raw, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderSettingsEntry(raw)
}

// ProviderSettingsProjection is what Settings shows of an instance. Sensitive
// values stay sealed in the Runtime and are shown only as present.
func ProviderSettingsProjection(config c.ProviderInstanceConfig) (*c.ProviderSettingsConfig, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	normalized, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return nil, err
	}
	variables := make([]c.ProviderEnvironmentVariableView, 0, len(normalized.EnvironmentVariables))
	for _, variable := range normalized.EnvironmentVariables {
		variables = append(variables, c.ProviderEnvironmentVariableView{Name: variable.Name, Value: variable.Value, Sensitive: variable.Secret != "" || variable.Source != ""})
	}
	terminalArgs := ProviderTerminalLaunchArgs(*normalized)
	return &c.ProviderSettingsConfig{InstanceID: normalized.InstanceID, Kind: normalized.Kind, DisplayName: normalized.DisplayName, Enabled: normalized.Enabled, BinaryPath: normalized.BinaryPath, HomePath: normalized.HomePath, AccountSwitching: normalized.AccountSwitching, LaunchArgs: normalized.LaunchArgs, TerminalLaunchArgs: &terminalArgs, ServerURL: normalized.ServerURL, AgentDir: normalized.AgentDir, EnvironmentVariables: variables}, nil
}
