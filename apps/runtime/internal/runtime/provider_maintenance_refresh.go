package runtime

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ProviderMaintenanceCommand remains Runtime-owned. Public settings expose only
// its method projection; execution requires the separate prepare/execute owner.
type ProviderMaintenanceCommand struct {
	ID, Label, PackageManager string
	Actions                   []string
	Command                   string
	Args                      []string
	CommandPreview            *string
	ScriptURL                 *string
	TargetVersion             *string
	ReleaseTag                *string
	OwnershipKey              string
	Environment               json.RawMessage
	Path                      string // The PATH to run with, or empty for the Runtime's own.
	Homebrew                  *ProviderMaintenanceHomebrew
	// Package is the npm package whose releases this installation follows.
	Package           string
	Direct            bool
	UnavailableReason *string
}

// ProviderMaintenanceHomebrew identifies the discovered Homebrew installation.
type ProviderMaintenanceHomebrew struct{ Kind, Name string }

var maintenancePreviewLiteral = regexp.MustCompile(`^[A-Za-z0-9@/:._=-]+$`)

func (command ProviderMaintenanceCommand) publicMethod() *c.ProviderMaintenanceMethod {
	method := &c.ProviderMaintenanceMethod{ID: command.ID, Label: command.Label, PackageManager: command.PackageManager, Actions: append([]string{}, command.Actions...), Direct: command.Direct}
	if !command.Direct {
		preview := command.preview()
		method.CommandPreview = &preview
	}
	if command.UnavailableReason != nil && *command.UnavailableReason != "" {
		method.UnavailableReason = command.UnavailableReason
	}
	return method
}

func (command ProviderMaintenanceCommand) preview() string {
	if command.CommandPreview != nil {
		return *command.CommandPreview
	}
	args := append([]string{command.Command}, command.Args...)
	for i, value := range args {
		if !maintenancePreviewLiteral.MatchString(value) {
			var quoted strings.Builder
			appendPluginJSONString(&quoted, value)
			args[i] = quoted.String()
		}
	}
	return strings.Join(args, " ")
}

// ProviderMaintenanceDiscoveryEffects supplies the actual install-source and
// release-channel readers. Both operations may fail without failing probing.
type ProviderMaintenanceDiscoveryEffects struct {
	ResolveUpdateCommand func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error)
	LatestVersion        func(c.ProviderInstanceConfig, *ProviderMaintenanceCommand) (*string, error)
}
type providerMaintenanceDiscovery struct {
	fingerprint    string
	currentVersion *string
	command        *ProviderMaintenanceCommand
	latestVersion  *string
	expiresAt      time.Time
}

// ProviderMaintenanceDiscovery owns per-instance refresh serialization and the
// discovery cache. It does not own approval tokens or execute installations.
type ProviderMaintenanceDiscovery struct {
	mu          sync.Mutex
	queue       KeyedOperationQueue
	discoveries map[string]providerMaintenanceDiscovery
	checking    map[string]bool
	effects     ProviderMaintenanceDiscoveryEffects
	now         func() time.Time
}

// NewProviderMaintenanceDiscovery binds discovery readers; a nil clock uses
// wall time. A supplied clock must be safe for concurrent, side-effect-free reads.
func NewProviderMaintenanceDiscovery(effects ProviderMaintenanceDiscoveryEffects, now func() time.Time) *ProviderMaintenanceDiscovery {
	if effects.ResolveUpdateCommand == nil || effects.LatestVersion == nil {
		panic("maintenance discovery requires install-source and release readers")
	}
	if now == nil {
		now = time.Now
	}
	return &ProviderMaintenanceDiscovery{discoveries: map[string]providerMaintenanceDiscovery{}, checking: map[string]bool{}, effects: effects, now: now}
}
func sameMaintenanceVersion(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
func (owner *ProviderMaintenanceDiscovery) currentLocked(id, fingerprint string, version *string) (providerMaintenanceDiscovery, bool) {
	cached, ok := owner.discoveries[id]
	return cached, ok && cached.fingerprint == fingerprint && sameMaintenanceVersion(cached.currentVersion, version)
}

// Info retains matching expired discovery while a refresh is pending, as in
// the original manager. Output parsing detaches nested Runtime-owned state.
func (owner *ProviderMaintenanceDiscovery) Info(config c.ProviderInstanceConfig, currentVersion *string) (*c.ProviderMaintenanceInfo, error) {
	fingerprint, err := ProviderMaintenanceFingerprint(config)
	if err != nil {
		return nil, err
	}
	current := NormalizeProviderMaintenanceVersion(currentVersion)
	owner.mu.Lock()
	defer owner.mu.Unlock()
	cached, ok := owner.currentLocked(config.InstanceID, fingerprint, current)
	var view *ProviderMaintenanceDiscoveryView
	if ok {
		view = &ProviderMaintenanceDiscoveryView{Fingerprint: cached.fingerprint, CurrentVersion: cached.currentVersion, LatestVersion: cached.latestVersion}
		if cached.command != nil {
			view.Method = cached.command.publicMethod()
		}
	}
	return ProviderMaintenanceInfoProjection(config, currentVersion, view, owner.checking[config.InstanceID])
}

// Refresh queues every request, then checks cache freshness on admission. A
// release lookup failure retains the matching previous version; source-discovery
// failure leaves the old record untouched. Neither failure breaks Provider probes.
func (owner *ProviderMaintenanceDiscovery) Refresh(config c.ProviderInstanceConfig, currentVersion *string, force bool) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	value, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	config = *value
	fingerprint, err := ProviderMaintenanceFingerprint(config)
	if err != nil {
		return err
	}
	current := NormalizeProviderMaintenanceVersion(currentVersion)
	_, err = owner.queue.Run(config.InstanceID, func() (any, error) {
		owner.mu.Lock()
		cached, ok := owner.currentLocked(config.InstanceID, fingerprint, current)
		if !force && ok && cached.expiresAt.After(owner.now()) {
			owner.mu.Unlock()
			return nil, nil
		}
		owner.checking[config.InstanceID] = true
		owner.mu.Unlock()
		defer func() { owner.mu.Lock(); delete(owner.checking, config.InstanceID); owner.mu.Unlock() }()
		command, err := owner.effects.ResolveUpdateCommand(config)
		if err != nil {
			return nil, nil
		}
		latest, err := owner.effects.LatestVersion(config, command)
		if err != nil {
			latest = nil
			if ok {
				latest = cached.latestVersion
			}
		}
		// Effects retain no mutable references into committed discovery state.
		if command != nil {
			encoded, _ := json.Marshal(command)
			var detached ProviderMaintenanceCommand
			_ = json.Unmarshal(encoded, &detached)
			command = &detached
		}
		if latest != nil {
			copy := *latest
			latest = &copy
		}
		owner.mu.Lock()
		owner.discoveries[config.InstanceID] = providerMaintenanceDiscovery{fingerprint, current, command, latest, owner.now().Add(time.Hour)}
		owner.mu.Unlock()
		return nil, nil
	})
	return err
}

// Invalidate removes cached discovery. Like the original manager, it does not
// cancel an in-flight refresh; its result is still gated by config/version identity.
func (owner *ProviderMaintenanceDiscovery) Invalidate(instanceID string) {
	owner.mu.Lock()
	delete(owner.discoveries, instanceID)
	owner.mu.Unlock()
}
