package runtime

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type providerMaintenanceResolution struct {
	expiresAt         time.Time
	input             c.ProviderMaintenancePrepareInput
	command           ProviderMaintenanceCommand
	kind              string
	configFingerprint string
}

// ProviderMaintenanceOperations owns private confirmations. Preview text never
// becomes executable input; only the recorded, allowlisted command is retained.
type ProviderMaintenanceOperations struct {
	mu            sync.Mutex
	managerQueue  KeyedOperationQueue
	resolutions   map[string]providerMaintenanceResolution
	getConfig     func(string) (*c.ProviderInstanceConfig, error)
	resolveUpdate func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error)
	now           func() time.Time
}

// NewProviderMaintenanceOperations binds current configuration and install-source
// discovery. A supplied clock must be safe for concurrent reads.
func NewProviderMaintenanceOperations(getConfig func(string) (*c.ProviderInstanceConfig, error), resolveUpdate func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error), now func() time.Time) *ProviderMaintenanceOperations {
	if getConfig == nil || resolveUpdate == nil {
		panic("maintenance operations require configuration and install-source owners")
	}
	if now == nil {
		now = time.Now
	}
	return &ProviderMaintenanceOperations{resolutions: map[string]providerMaintenanceResolution{}, getConfig: getConfig, resolveUpdate: resolveUpdate, now: now}
}

func providerInstallCommand(kind, methodID string) *ProviderMaintenanceCommand {
	names := map[string]string{"codex": "@openai/codex", "claude": "@anthropic-ai/claude-code", "opencode": "opencode-ai", "pi": "@earendil-works/pi-coding-agent"}
	name, ok := names[kind]
	if !ok {
		return nil
	}
	var manager, label string
	var args []string
	switch methodID {
	case "install-npm-global":
		manager, label, args = "npm", "npm", []string{"install", "--global", name}
	case "install-bun-global":
		manager, label, args = "bun", "Bun", []string{"add", "--global", name}
	default:
		return nil
	}
	return &ProviderMaintenanceCommand{ID: methodID, Label: label, PackageManager: manager, Actions: []string{"install"}, Command: manager, Args: args, OwnershipKey: "install:" + manager + ":" + kind, Direct: true}
}

// Prepare resolves an allowlisted method to a short-lived, one-time confirmation.
// It neither starts installation nor interprets caller-supplied command text.
func (owner *ProviderMaintenanceOperations) Prepare(input c.ProviderMaintenancePrepareInput) (*c.ProviderMaintenancePreview, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	parsed, err := c.ParseProviderMaintenancePrepareInput(raw)
	if err != nil {
		return nil, err
	}
	input = *parsed
	config, err := owner.getConfig(input.InstanceID)
	if err != nil {
		return nil, err
	}
	if config == nil {
		return nil, sshPromptError("PROVIDER_NOT_FOUND", fmt.Sprintf("Provider instance %s is not configured.", input.InstanceID))
	}
	if !config.Enabled {
		return nil, sshPromptError("PROVIDER_DISABLED", "Enable the Provider before running maintenance.")
	}
	var command *ProviderMaintenanceCommand
	if input.Action == "install" {
		command = providerInstallCommand(config.Kind, input.MethodID)
	} else if input.MethodID == "update-official" {
		command, err = owner.resolveUpdate(*config)
		if err != nil {
			return nil, err
		}
	}
	if command == nil || !slices.Contains(command.Actions, input.Action) {
		return nil, sshPromptError("INVALID_PROVIDER_MAINTENANCE", "The selected Provider maintenance method is unavailable.")
	}
	if !command.Direct {
		message := "Run this update manually."
		if command.UnavailableReason != nil {
			message = *command.UnavailableReason
		}
		return nil, sshPromptError("PROVIDER_MAINTENANCE_MANUAL", message)
	}
	fingerprint, err := ProviderMaintenanceFingerprint(*config)
	if err != nil {
		return nil, err
	}
	// Discovery may reuse its own structures; confirmation retains the exact result.
	raw, err = json.Marshal(command)
	if err != nil {
		return nil, err
	}
	var detached ProviderMaintenanceCommand
	if err = json.Unmarshal(raw, &detached); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	expires := owner.now().Add(time.Minute)
	owner.mu.Lock()
	owner.resolutions[id] = providerMaintenanceResolution{expires, input, detached, config.Kind, fingerprint}
	owner.mu.Unlock()
	time.AfterFunc(time.Minute, func() { owner.mu.Lock(); delete(owner.resolutions, id); owner.mu.Unlock() })
	preview := c.ProviderMaintenancePreview{ResolutionID: id, InstanceID: input.InstanceID, Action: input.Action, MethodLabel: command.Label, CommandPreview: command.preview(), ExpiresAt: expires.UTC().Format("2006-01-02T15:04:05.000Z")}
	raw, err = json.Marshal(preview)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderMaintenancePreview(raw)
}
