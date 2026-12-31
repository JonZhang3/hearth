package runtime

import (
	"bytes"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"regexp"
)

// ProviderTerminalLaunchArgs preserves legacy new-Terminal defaults. Resume
// launches must not inherit these preferences; Chat launchArgs remain separate.
func ProviderTerminalLaunchArgs(config c.ProviderInstanceConfig) []string {
	if config.TerminalLaunchArgs != nil {
		return append([]string{}, (*config.TerminalLaunchArgs)...)
	}
	if config.Kind == "claude" {
		result := []string{"--dangerously-skip-permissions"}
		for _, arg := range config.LaunchArgs {
			if arg != "--dangerously-skip-permissions" {
				result = append(result, arg)
			}
		}
		return result
	}
	if config.Kind == "codex" {
		return []string{"--dangerously-bypass-approvals-and-sandbox"}
	}
	return []string{}
}

var claudeLaunchFlag = regexp.MustCompile(`^--[A-Za-z0-9][A-Za-z0-9-]*(?:=[^\r\n\x{2028}\x{2029}]*)?$`)

// ApplyProviderSettingsPatch performs the original validation/merge only. The
// registry must still persist, replace/dispose adapters and publish changed state.
func ApplyProviderSettingsPatch(current c.ProviderInstanceConfig, patch c.ProviderSettingsPatch) (*c.ProviderInstanceConfig, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	patch, err = c.ParseProviderSettingsPatch(raw)
	if err != nil {
		return nil, err
	}
	var instance string
	_ = json.Unmarshal(patch["instanceId"], &instance)
	if instance != current.InstanceID {
		return nil, sshPromptError("PROVIDER_NOT_FOUND", "Provider instance "+instance+" is not configured.")
	}
	for key, allowed := range map[string]bool{"homePath": current.Kind == "codex" || current.Kind == "claude", "launchArgs": current.Kind == "claude", "serverUrl": current.Kind == "opencode", "agentDir": current.Kind == "pi", "accountSwitching": c.ProviderSwitchesAccounts(current.Kind)} {
		if _, present := patch[key]; present && !allowed {
			return nil, sshPromptError("INVALID_PROVIDER_CONFIG", "Provider settings do not match "+current.Kind+".")
		}
	}
	var variables []c.ProviderEnvironmentVariable
	if raw, present := patch["environmentVariables"]; present {
		var edits []c.ProviderEnvironmentVariableEdit
		_ = json.Unmarshal(raw, &edits)
		if variables, err = applyProviderEnvironmentEdits(current.EnvironmentVariables, edits); err != nil {
			return nil, err
		}
	}
	if raw, present := patch["launchArgs"]; present {
		var args []string
		_ = json.Unmarshal(raw, &args)
		for _, arg := range args {
			if !claudeLaunchFlag.MatchString(arg) {
				return nil, sshPromptError("INVALID_PROVIDER_CONFIG", "Claude launch arguments must use --flag or --flag=value syntax.")
			}
		}
	}
	raw, err = json.Marshal(current)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	fields["terminalLaunchArgs"], err = json.Marshal(ProviderTerminalLaunchArgs(current))
	if err != nil {
		return nil, err
	}
	for key, value := range patch {
		if key == "environmentVariables" {
			continue
		}
		if bytes.Equal(value, []byte("null")) {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
	if variables != nil {
		if fields["environmentVariables"], err = json.Marshal(variables); err != nil {
			return nil, err
		}
	}
	raw, err = json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderInstanceConfig(raw)
}

// applyProviderEnvironmentEdits seals the sensitive values Settings sends. A
// variable sent without a value keeps the one it has; a sensitive value is
// never turned back into a plain one without being entered again.
func applyProviderEnvironmentEdits(current []c.ProviderEnvironmentVariable, edits []c.ProviderEnvironmentVariableEdit) ([]c.ProviderEnvironmentVariable, error) {
	previous := map[string]c.ProviderEnvironmentVariable{}
	for _, variable := range current {
		previous[variable.Name] = variable
	}
	result := []c.ProviderEnvironmentVariable{}
	for _, edit := range edits {
		variable := c.ProviderEnvironmentVariable{Name: edit.Name}
		value := edit.Value
		if value == nil {
			kept, ok := previous[edit.Name]
			switch {
			case ok && (kept.Secret != "" || kept.Source != "") == edit.Sensitive:
				result = append(result, kept)
				continue
			case ok && kept.Secret == "" && kept.Source == "":
				value = &kept.Value
			default:
				return nil, sshPromptError("INVALID_PROVIDER_CONFIG", "Enter a value for "+edit.Name+".")
			}
		}
		if edit.Sensitive {
			sealed, err := sealProviderSecret(*value)
			if err != nil {
				return nil, err
			}
			variable.Secret = sealed
		} else {
			variable.Value = *value
		}
		result = append(result, variable)
	}
	return result, nil
}
