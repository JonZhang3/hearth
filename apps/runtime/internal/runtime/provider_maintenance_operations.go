package runtime

import (
	"encoding/json"
	"fmt"
	goruntime "runtime"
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

// providerInstallScripts are the official installers of the Providers whose
// documentation installs them with a script and not with a package manager.
var providerInstallScripts = map[string]struct{ unix, windows string }{
	"antigravity": {unix: "https://antigravity.google/cli/install.sh", windows: "https://antigravity.google/cli/install.ps1"},
	"grok":        {unix: "https://x.ai/cli/unified/install.sh", windows: "https://x.ai/cli/unified/install.ps1"},
}

// providerInstallScriptCommand runs a Provider's official installer on goos. Its
// preview is the command the documentation gives.
func providerInstallScriptCommand(kind, goos string) ProviderMaintenanceCommand {
	command := ProviderMaintenanceCommand{ID: "install-official", Label: "Official installer", PackageManager: "standalone", Actions: []string{"install"}, OwnershipKey: "install:standalone:" + kind, Direct: true}
	url := providerInstallScripts[kind].unix
	preview := "curl -fsSL " + url + " | bash"
	command.Command, command.Args = "bash", []string{"-s"}
	if goos == "windows" {
		url = providerInstallScripts[kind].windows
		preview = "irm " + url + " | iex"
		command.Command, command.Args = "powershell", []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File"}
	}
	command.ScriptURL, command.CommandPreview = &url, &preview
	return command
}

// providerInstallCommands lists the ways Hearth can install a kind of Provider,
// the preferred one first. The settings offer exactly these, so no button can
// name a way that Prepare does not know.
func providerInstallCommands(kind string) []ProviderMaintenanceCommand {
	if _, ok := providerInstallScripts[kind]; ok {
		return []ProviderMaintenanceCommand{providerInstallScriptCommand(kind, goruntime.GOOS)}
	}
	name, ok := maintenancePackageNames[kind]
	if !ok {
		return nil
	}
	install := func(manager, label string, args ...string) ProviderMaintenanceCommand {
		return ProviderMaintenanceCommand{ID: "install-" + manager + "-global", Label: label, PackageManager: manager, Actions: []string{"install"}, Command: manager, Args: append(args, name), OwnershipKey: "install:" + manager + ":" + kind, Direct: true}
	}
	return []ProviderMaintenanceCommand{install("npm", "npm", "install", "--global"), install("bun", "Bun", "add", "--global")}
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
		for _, install := range providerInstallCommands(config.Kind) {
			if install.ID == input.MethodID {
				command = &install
				break
			}
		}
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
