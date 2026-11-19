package runtime

import (
	"bytes"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"regexp"
	"strings"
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
	for key, allowed := range map[string]bool{"homePath": current.Kind == "codex" || current.Kind == "claude", "shadowHomePath": current.Kind == "codex", "launchArgs": current.Kind == "claude", "serverUrl": current.Kind == "opencode", "agentDir": current.Kind == "pi"} {
		if _, present := patch[key]; present && !allowed {
			return nil, sshPromptError("INVALID_PROVIDER_CONFIG", "Provider settings do not match "+current.Kind+".")
		}
	}
	var bindings []c.ProviderEnvironmentBinding
	if raw, present := patch["environmentBindings"]; present {
		_ = json.Unmarshal(raw, &bindings)
		seen := map[string]bool{}
		for _, binding := range bindings {
			if seen[binding.TargetName] {
				return nil, sshPromptError("INVALID_PROVIDER_CONFIG", "Environment target names must be unique.")
			}
			seen[binding.TargetName] = true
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
		if key == "environmentBindings" {
			continue
		}
		if bytes.Equal(value, []byte("null")) {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
	if _, present := patch["environmentBindings"]; present {
		var environment strings.Builder
		environment.WriteByte('{')
		for i, binding := range bindings {
			if i > 0 {
				environment.WriteByte(',')
			}
			appendPluginJSONString(&environment, binding.TargetName)
			environment.WriteByte(':')
			appendPluginJSONString(&environment, binding.SourceName)
		}
		environment.WriteByte('}')
		fields["environmentVariables"] = json.RawMessage(environment.String())
	}
	raw, err = json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderInstanceConfig(raw)
}
