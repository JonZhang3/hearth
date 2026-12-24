package runtime

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderMaintenanceOutput carries captured stdout/stderr even when execution
// fails. Stderr takes precedence over the error message.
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
		entries, err := orderedStringEntries(command.Environment)
		if err != nil {
			return "", err
		}
		out.WriteByte('{')
		for i, entry := range entries {
			if i > 0 {
				out.WriteByte(',')
			}
			appendPluginJSONString(&out, entry.Name)
			out.WriteByte(':')
			appendPluginJSONString(&out, entry.Value)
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
	resolutions, err := owner.consumeConfirmations([]string{resolutionID})
	if err != nil {
		return nil, err
	}
	return owner.executeConfirmed(resolutions[0], effects, onStart)
}

// Consume the entire approval before starting any command. Once accepted,
// later commands can wait for earlier ones without their confirmations expiring.
func (owner *ProviderMaintenanceOperations) consumeConfirmations(ids []string) ([]providerMaintenanceResolution, error) {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	now := owner.now()
	resolutions := make([]providerMaintenanceResolution, 0, len(ids))
	for _, id := range ids {
		resolution, exists := owner.resolutions[id]
		if !exists || resolution.expiresAt.Before(now) {
			return nil, sshPromptError("PROVIDER_MAINTENANCE_EXPIRED", "The Provider maintenance confirmation expired.")
		}
		resolutions = append(resolutions, resolution)
	}
	for _, id := range ids {
		delete(owner.resolutions, id)
	}
	return resolutions, nil
}

func (owner *ProviderMaintenanceOperations) executeConfirmed(resolution providerMaintenanceResolution, effects ProviderMaintenanceExecutionEffects, onStart func(string) error) (*c.ProviderMaintenanceResult, error) {
	if effects.RunCommand == nil || effects.RunInstaller == nil || effects.Invalidate == nil {
		panic("maintenance execution requires process, installer and cache owners")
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
			kind := config.Kind
			// An absolute path is the Provider's own, not a tool to install.
			if errors.Is(runErr, providers.ErrExecutableNotFound) && !filepath.IsAbs(command.Command) {
				return nil, &c.RuntimeError{Code: c.ProviderMaintenanceCommandMissing, Message: runErr.Error(), Retryable: true, Provider: &kind, Details: map[string]any{"command": command.Command}}
			}
			message := output.Stderr
			if message == "" {
				message = runErr.Error()
			}
			if message == "" {
				message = "Provider maintenance failed."
			}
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
