package runtime

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderMaintenanceOutput carries captured stdout/stderr even when execution
// fails. Stderr takes precedence over the error message, matching the original.
type ProviderMaintenanceOutput struct{ Stdout, Stderr string }
type ProviderMaintenanceCommandOptions struct {
	Timeout     time.Duration
	MaxBuffer   int
	WindowsHide bool
}

// ProviderMaintenanceExecutionEffects binds actual process/script execution and
// cache invalidation. Runners resolve the Runtime-owned config environment; the
// command runner must enforce the supplied execution limits.
type ProviderMaintenanceExecutionEffects struct {
	RunCommand   func(ProviderMaintenanceCommand, c.ProviderInstanceConfig, ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error)
	RunInstaller func(ProviderMaintenanceCommand, c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error)
	Invalidate   func(string)
}

func maintenanceCommandFingerprint(command ProviderMaintenanceCommand) (string, error) {
	var out strings.Builder
	out.WriteByte('[')
	for i, value := range []string{command.OwnershipKey, command.PackageManager, command.Command} {
		if i > 0 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, value)
	}
	out.WriteString(",[")
	for i, arg := range command.Args {
		if i > 0 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, arg)
	}
	out.WriteString("],")
	if command.Environment == nil || strings.TrimSpace(string(command.Environment)) == "null" {
		out.WriteString("null")
	} else {
		var environment map[string]string
		if err := json.Unmarshal(command.Environment, &environment); err != nil {
			return "", err
		}
		bindings, err := providerOrderedBindings(command.Environment)
		if err != nil {
			return "", err
		}
		out.WriteByte('{')
		for i, binding := range bindings {
			if i > 0 {
				out.WriteByte(',')
			}
			appendPluginJSONString(&out, binding.TargetName)
			out.WriteByte(':')
			appendPluginJSONString(&out, binding.SourceName)
		}
		out.WriteByte('}')
	}
	out.WriteByte(',')
	if command.ScriptURL == nil {
		out.WriteString("null")
	} else {
		appendPluginJSONString(&out, *command.ScriptURL)
	}
	out.WriteByte(']')
	return out.String(), nil
}
func maintenanceOutputLimit(value string) string {
	units := utf16.Encode([]rune(value))
	if len(units) > 10*1024 {
		units = units[:10*1024]
	}
	return string(utf16.Decode(units))
}

// Execute consumes the confirmation before any asynchronous work. Failures,
// including stale ownership, cannot replay it. onStart precedes update-source
// revalidation just as in the original ProviderRegistry maintenance lifecycle.
func (owner *ProviderMaintenanceOperations) Execute(resolutionID string, effects ProviderMaintenanceExecutionEffects, onStart func(string) error) (*c.ProviderMaintenanceResult, error) {
	if effects.RunCommand == nil || effects.RunInstaller == nil || effects.Invalidate == nil {
		panic("maintenance execution requires process, installer and cache owners")
	}
	owner.mu.Lock()
	resolution, exists := owner.resolutions[resolutionID]
	delete(owner.resolutions, resolutionID)
	owner.mu.Unlock()
	if !exists || resolution.expiresAt.Before(owner.now()) {
		return nil, sshPromptError("PROVIDER_MAINTENANCE_EXPIRED", "The Provider maintenance confirmation expired.")
	}
	config, err := owner.getConfig(resolution.input.InstanceID)
	if err != nil {
		return nil, err
	}
	fingerprint := ""
	if config != nil {
		fingerprint, err = ProviderMaintenanceFingerprint(*config)
		if err != nil {
			return nil, err
		}
	}
	if config == nil || config.Kind != resolution.kind || fingerprint != resolution.configFingerprint {
		return nil, sshPromptError("PROVIDER_MAINTENANCE_STALE", "The Provider configuration changed before maintenance started.")
	}
	if !config.Enabled {
		return nil, sshPromptError("PROVIDER_DISABLED", "Enable the Provider before running maintenance.")
	}
	if onStart != nil {
		if err = onStart(config.InstanceID); err != nil {
			return nil, err
		}
	}
	command := resolution.command
	if resolution.input.Action == "update" {
		current, err := owner.resolveUpdate(*config)
		if err != nil {
			return nil, err
		}
		oldFingerprint, err := maintenanceCommandFingerprint(command)
		if err != nil {
			return nil, err
		}
		currentFingerprint := ""
		if current != nil {
			currentFingerprint, err = maintenanceCommandFingerprint(*current)
			if err != nil {
				return nil, err
			}
		}
		if current == nil || oldFingerprint != currentFingerprint {
			return nil, sshPromptError("PROVIDER_MAINTENANCE_STALE", "The Provider installation changed before maintenance started.")
		}
		command = *current
	}
	value, err := owner.managerQueue.Run(command.PackageManager, func() (any, error) {
		var output ProviderMaintenanceOutput
		var runErr error
		if command.ScriptURL != nil && *command.ScriptURL != "" {
			output, runErr = effects.RunInstaller(command, *config)
		} else {
			output, runErr = effects.RunCommand(command, *config, ProviderMaintenanceCommandOptions{Timeout: 10 * time.Minute, MaxBuffer: 10 * 1024, WindowsHide: true})
		}
		if runErr != nil {
			message := output.Stderr
			if message == "" {
				message = runErr.Error()
			}
			if message == "" {
				message = "Provider maintenance failed."
			}
			kind := config.Kind
			return nil, &c.RuntimeError{Code: "PROVIDER_MAINTENANCE_FAILED", Message: maintenanceOutputLimit(message), Retryable: true, Provider: &kind}
		}
		return output, nil
	})
	if err != nil {
		return nil, err
	}
	effects.Invalidate(config.InstanceID)
	output := value.(ProviderMaintenanceOutput)
	result := c.ProviderMaintenanceResult{InstanceID: config.InstanceID, Action: resolution.input.Action, Stdout: maintenanceOutputLimit(output.Stdout), Stderr: maintenanceOutputLimit(output.Stderr)}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderMaintenanceResult(raw)
}
