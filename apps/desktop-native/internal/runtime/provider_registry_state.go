package runtime

import (
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sort"
)

// ProviderRegistryState owns configuration, selection snapshots and generation
// proof under one lock. It shares the probe admission lock so adapter replacement
// cannot race between checking generation and persisting a probe result.
// Event listeners run outside the lock; adapter disposal remains lifecycle work.
type ProviderRegistryState struct {
	backgroundStopped bool
	locale            string
	probes            *ProviderProbeTasks
	storage           ProviderProbeStorage
	configs           map[string]c.ProviderInstanceConfig
	view              ProviderSelectionView
	bus               *RuntimeEventBus
	maintenance       func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error)
}

// NewProviderRegistryState orders configurations using the original Registry
// rules and the Runtime collation locale. Hydration and adapter installation are explicit subsequent
// operations; persisted catalogs never establish live readiness by themselves.
func NewProviderRegistryState(storage ProviderProbeStorage, ordered []c.ProviderInstanceConfig, locale string) (*ProviderRegistryState, error) {
	return newProviderRegistryState(storage, ordered, locale, nil, nil)
}

// NewPublishingProviderRegistryState connects admitted durable probes to ordered
// Runtime events. Maintenance must read its own cache without reentering this
// state owner. Listeners run only after releasing the probe admission lock.
func NewPublishingProviderRegistryState(storage ProviderProbeStorage, ordered []c.ProviderInstanceConfig, locale string, bus *RuntimeEventBus, maintenance func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error)) (*ProviderRegistryState, error) {
	if bus == nil || maintenance == nil {
		return nil, errors.New("publishing Registry state requires events and maintenance")
	}
	return newProviderRegistryState(storage, ordered, locale, bus, maintenance)
}
func newProviderRegistryState(storage ProviderProbeStorage, ordered []c.ProviderInstanceConfig, locale string, bus *RuntimeEventBus, maintenance func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error)) (*ProviderRegistryState, error) {
	if storage == nil {
		return nil, errors.New("Provider Registry state requires storage")
	}
	state := &ProviderRegistryState{locale: locale, storage: storage, bus: bus, maintenance: maintenance, configs: map[string]c.ProviderInstanceConfig{}, view: ProviderSelectionView{}}
	for _, config := range ordered {
		raw, err := json.Marshal(config)
		if err != nil {
			return nil, err
		}
		copy, err := c.ParseProviderInstanceConfig(raw)
		if err != nil {
			return nil, err
		}
		if _, exists := state.configs[copy.InstanceID]; exists {
			return nil, errors.New("duplicate Provider instance")
		}
		state.configs[copy.InstanceID] = *copy
		state.view = append(state.view, ProviderSelectionEntry{InstanceID: copy.InstanceID, Enabled: copy.Enabled})
	}
	if err := state.reorderLocked(); err != nil {
		return nil, err
	}
	state.probes = newProviderProbeTasks(0, func(id string) *c.ProviderSnapshot {
		entry := state.view.find(id)
		if entry == nil {
			return nil
		}
		if entry.Snapshot == nil {
			return nil
		}
		detached, _ := cloneRegistrySnapshot(*entry.Snapshot)
		return &detached
	}, func(adapter *ProviderProbeAdapter, generation uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, func(), error) {
		config, exists := state.configs[adapter.InstanceID]
		if !exists {
			return c.ProviderSnapshot{}, nil, errors.New("probe configuration no longer exists")
		}
		snapshot.DisplayName = config.DisplayName
		snapshot, err := cloneRegistrySnapshot(snapshot)
		if err != nil {
			return c.ProviderSnapshot{}, nil, err
		}
		fingerprint, err := ProviderModelCatalogFingerprint(config)
		if err != nil {
			return c.ProviderSnapshot{}, nil, err
		}
		committed, err := CommitProviderProbe(state.storage, state.view, ProviderProbeCommitIdentity{InstanceID: config.InstanceID, Kind: config.Kind, ConfigFingerprint: fingerprint, MetadataOnly: adapter.MetadataOnly}, generation, snapshot)
		if err != nil {
			return snapshot, nil, err
		}
		detached, err := cloneRegistrySnapshot(committed.Snapshot)
		if err != nil {
			return c.ProviderSnapshot{}, nil, err
		}
		if bus == nil {
			return detached, nil, nil
		}
		info, err := maintenance(config, committed.Snapshot.Version)
		if err != nil {
			return detached, nil, err
		}
		if info == nil {
			return detached, nil, errors.New("maintenance projection is required for Provider event")
		}
		_, drain, err := queueProviderProbe(bus, config, *committed, *info)
		return detached, drain, err
	})
	return state, nil
}

// ProbeTasks returns the single admission owner shared with maintenance. Adapter
// authority must be replaced through ReplaceAdapter to keep selection proof and
// task generations atomic; callers may invalidate probes or acquire maintenance.
func (state *ProviderRegistryState) ProbeTasks() *ProviderProbeTasks { return state.probes }

// ReplaceAdapter revokes operational proof and atomically changes probe authority.
// A nil adapter represents the generation after removal/disable. Hydrated state
// is presentation-only and must have been resolved for the supplied config.
func (state *ProviderRegistryState) ReplaceAdapter(config c.ProviderInstanceConfig, adapter *ProviderProbeAdapter, hydrated *c.ProviderSnapshot) error {
	return state.replaceAdapter(config, adapter, hydrated, nil, nil)
}

// PreparedAdapterGeneration captures the already advanced generation before
// asynchronous factory/cache work. A later configuration change invalidates it.
func (state *ProviderRegistryState) PreparedAdapterGeneration(instance string) (uint64, error) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slots[instance]
	if _, exists := state.configs[instance]; !exists || slot == nil || slot.authority != nil || slot.adapterGeneration == 0 {
		return 0, errors.New("Provider installation requires a prepared inactive generation")
	}
	return slot.adapterGeneration, nil
}

// InstallPreparedAdapter admits factory work only into its original prepared
// generation. It never advances again or replaces an already installed adapter.
func (state *ProviderRegistryState) InstallPreparedAdapter(config c.ProviderInstanceConfig, adapter *ProviderProbeAdapter, hydrated *c.ProviderSnapshot, generation uint64) error {
	if adapter == nil {
		return errors.New("prepared Provider installation requires an adapter")
	}
	return state.replaceAdapter(config, adapter, hydrated, &generation, nil)
}

// InstallPreparedAdapterFromCache installs authority before reading cached data,
// matching the source failure boundary. Cache reads share the probe admission
// lock so a background probe cannot be overwritten by stale hydration.
func (state *ProviderRegistryState) InstallPreparedAdapterFromCache(config c.ProviderInstanceConfig, adapter *ProviderProbeAdapter, generation uint64, cache ProviderCacheReader) error {
	if adapter == nil || cache == nil {
		return errors.New("cached Provider installation requires adapter and storage")
	}
	return state.replaceAdapter(config, adapter, nil, &generation, cache)
}

func (state *ProviderRegistryState) replaceAdapter(config c.ProviderInstanceConfig, adapter *ProviderProbeAdapter, hydrated *c.ProviderSnapshot, expected *uint64, cache ProviderCacheReader) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	validated, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	if adapter != nil && (adapter.InstanceID != validated.InstanceID || adapter.Probe == nil || adapter.Checking == nil) {
		return errors.New("adapter does not belong to Provider configuration")
	}
	if hydrated != nil && (hydrated.InstanceID != validated.InstanceID || hydrated.Kind != validated.Kind) {
		return errors.New("cached snapshot does not belong to Provider configuration")
	}
	var snapshot *c.ProviderSnapshot
	if hydrated != nil {
		raw, err = json.Marshal(hydrated)
		if err != nil {
			return err
		}
		snapshot, err = c.ParseProviderSnapshot(raw)
		if err != nil {
			return err
		}
		snapshot.Status = "checking"
	}
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	entry := state.view.find(validated.InstanceID)
	if entry == nil {
		return errors.New("Provider configuration is not registered")
	}
	slot := state.probes.slot(validated.InstanceID)
	if expected != nil && (*expected == 0 || slot.adapterGeneration != *expected || slot.authority != nil) {
		return errors.New("Provider installation generation is no longer current")
	}
	state.probes.invalidate(slot)
	slot.authority = adapter
	if expected == nil {
		slot.adapterGeneration++
	}
	generation := slot.adapterGeneration
	state.configs[validated.InstanceID] = *validated
	*entry = ProviderSelectionEntry{InstanceID: validated.InstanceID, Enabled: validated.Enabled, Snapshot: snapshot, AdapterGeneration: &generation}
	if err := state.reorderLocked(); err != nil {
		return err
	}
	if cache != nil {
		fingerprint, err := ProviderModelCatalogFingerprint(*validated)
		if err != nil {
			return err
		}
		checking := adapter.Checking()
		if checking.InstanceID != validated.InstanceID || checking.Kind != validated.Kind {
			return errors.New("checking snapshot does not belong to installed Provider")
		}
		hydrated, err := HydrateProviderSnapshot(cache, checking, fingerprint)
		if err != nil {
			return err
		}
		if hydrated != nil {
			detached, err := cloneRegistrySnapshot(*hydrated)
			if err != nil {
				return err
			}
			state.view.find(validated.InstanceID).Snapshot = &detached
		}
	}
	return nil
}

// Capture returns detached selection state. UI, settings and selection readers
// cannot mutate Runtime-owned catalogs, options or generation proof through it.
func (state *ProviderRegistryState) Capture() (ProviderSelectionView, error) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	raw, err := json.Marshal(state.view)
	if err != nil {
		return nil, err
	}
	var detached ProviderSelectionView
	err = json.Unmarshal(raw, &detached)
	return detached, err
}

func cloneRegistrySnapshot(snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return c.ProviderSnapshot{}, err
	}
	var detached c.ProviderSnapshot
	err = json.Unmarshal(raw, &detached)
	return detached, err
}

// UpdatePresentation applies the Runtime-unchanged branch after configuration
// persistence and the adapter's own displayName/terminalLaunchArgs update. It
// retains probe tasks, generation proof, models and sessions. Execution changes
// must use replacement and are rejected here before state mutation.
func (state *ProviderRegistryState) UpdatePresentation(config c.ProviderInstanceConfig) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	next, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	state.probes.mu.Lock()
	drain, err := state.updatePresentationLocked(*next)
	state.probes.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
func (state *ProviderRegistryState) updatePresentationLocked(next c.ProviderInstanceConfig) (func(), error) {
	current, exists := state.configs[next.InstanceID]
	entry := state.view.find(next.InstanceID)
	slot := state.probes.slots[next.InstanceID]
	if !exists || entry == nil || slot == nil || slot.authority == nil {
		return nil, errors.New("presentation update requires an active Provider adapter")
	}
	previousFingerprint, err := ProviderModelCatalogFingerprint(current)
	if err != nil {
		return nil, err
	}
	nextFingerprint, err := ProviderModelCatalogFingerprint(next)
	if err != nil {
		return nil, err
	}
	if current.Enabled != next.Enabled || previousFingerprint != nextFingerprint {
		return nil, errors.New("execution configuration requires Provider adapter replacement")
	}
	state.configs[next.InstanceID] = next
	if entry.Snapshot == nil {
		return nil, state.reorderLocked()
	}
	updated := *entry.Snapshot
	updated.DisplayName = next.DisplayName
	entry.Snapshot = &updated
	if err := state.reorderLocked(); err != nil {
		return nil, err
	}
	if state.bus == nil {
		return nil, nil
	}
	settings, err := state.storage.GetProviderApplicationSettings()
	if err != nil {
		return nil, err
	}
	info, err := state.maintenance(next, updated.Version)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, errors.New("maintenance projection is required for Provider event")
	}
	committed := CommittedProviderProbe{Snapshot: updated, ApplicationSettings: *settings, TerminalLaunchable: entry.Enabled && entry.TerminalLaunchable()}
	_, drain, err := queueProviderProbe(state.bus, next, committed, *info)
	return drain, err
}

// Config returns a detached authoritative configuration for lifecycle/read APIs.
func (state *ProviderRegistryState) Config(instanceID string) (*c.ProviderInstanceConfig, error) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	config, exists := state.configs[instanceID]
	if !exists {
		return nil, nil
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderInstanceConfig(raw)
}

// SQLite supplies instance-ID order before the original stable locale sort.
// Rebuild after names change while retaining all per-instance readiness proof.
func (state *ProviderRegistryState) reorderLocked() error {
	ids := make([]string, 0, len(state.configs))
	for id := range state.configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	configs := make([]c.ProviderInstanceConfig, 0, len(ids))
	for _, id := range ids {
		configs = append(configs, state.configs[id])
	}
	ordered, err := OrderedProviderConfigs(configs, state.locale)
	if err != nil {
		return err
	}
	entries := make(map[string]ProviderSelectionEntry, len(state.view))
	for _, entry := range state.view {
		entries[entry.InstanceID] = entry
	}
	view := make(ProviderSelectionView, 0, len(ordered))
	for _, config := range ordered {
		view = append(view, entries[config.InstanceID])
	}
	state.view = view
	return nil
}

// RegisterConfiguration adds a newly persisted instance without installing an
// adapter or restoring execution proof. Existing IDs must use the edit lifecycle;
// a removed ID retains its probe tombstone so late work cannot regain authority.
func (state *ProviderRegistryState) RegisterConfiguration(config c.ProviderInstanceConfig) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	validated, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	if _, exists := state.configs[validated.InstanceID]; exists {
		return errors.New("Provider configuration is already registered")
	}
	state.configs[validated.InstanceID] = *validated
	state.view = append(state.view, ProviderSelectionEntry{InstanceID: validated.InstanceID, Enabled: validated.Enabled})
	return state.reorderLocked()
}

// RevokeAdapterState runs after adapter/account disposal. It clears snapshots
// and execution proof and advances generation even for an already absent adapter,
// matching deleteSettings. Persisted configuration remains until cleanup succeeds.
func (state *ProviderRegistryState) RevokeAdapterState(instanceID string) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slot(instanceID)
	state.probes.invalidate(slot)
	slot.authority = nil
	slot.adapterGeneration++
	if entry := state.view.find(instanceID); entry != nil {
		generation := slot.adapterGeneration
		entry.Snapshot = nil
		entry.AdapterGeneration = &generation
		entry.SettledGeneration = nil
		entry.VerifiedGeneration = nil
	}
}

// ForgetConfiguration follows successful persistent deletion, before selecting a
// replacement model. It refuses to orphan a live adapter and retains generation
// tombstones so delete/recreate cannot admit work belonging to the old instance.
func (state *ProviderRegistryState) ForgetConfiguration(instanceID string) error {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slots[instanceID]
	if slot != nil && slot.authority != nil {
		return errors.New("Provider adapter must be disposed before removing configuration")
	}
	delete(state.configs, instanceID)
	return state.reorderLocked()
}

// FirstOperationalSelection excludes removed, disabled and unverified instances;
// returned model options are detached together with the selection view.
func (state *ProviderRegistryState) FirstOperationalSelection() (*c.ModelSelection, error) {
	view, err := state.Capture()
	if err != nil {
		return nil, err
	}
	return view.FirstOperationalSelection(false), nil
}

// StopBackground revokes in-flight probes during host shutdown without deleting
// snapshots, disposal ownership or established readiness. Like the original,
// manual refresh remains a separate operation; the scheduler must stop admitting
// periodic work and cancel its timer before returning from its own stop method.
func (state *ProviderRegistryState) StopBackground() {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	state.backgroundStopped = true
	for _, slot := range state.probes.slots {
		if slot.authority != nil {
			state.probes.invalidate(slot)
		}
	}
}
func (state *ProviderRegistryState) BackgroundStopped() bool {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	return state.backgroundStopped
}

// ClearDisposedAdapter removes execution authority after disposal without yet
// advancing the adapter generation; configuration lifecycle controls that order.
func (state *ProviderRegistryState) ClearDisposedAdapter(instance string) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slot(instance)
	state.probes.invalidate(slot)
	slot.authority = nil
	if entry := state.view.find(instance); entry != nil {
		entry.Snapshot = nil
		entry.SettledGeneration = nil
		entry.VerifiedGeneration = nil
	}
}

// AdvanceDisposedGeneration follows maintenance invalidation on deletion.
func (state *ProviderRegistryState) AdvanceDisposedGeneration(instance string) {
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slot(instance)
	slot.adapterGeneration++
	if entry := state.view.find(instance); entry != nil {
		generation := slot.adapterGeneration
		entry.AdapterGeneration = &generation
		entry.SettledGeneration = nil
		entry.VerifiedGeneration = nil
	}
}

// SyncDisposedConfiguration updates the persisted disabled configuration without
// installing an adapter or advancing the generation for a second time.
func (state *ProviderRegistryState) SyncDisposedConfiguration(config c.ProviderInstanceConfig) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	checked, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return err
	}
	state.probes.mu.Lock()
	defer state.probes.mu.Unlock()
	slot := state.probes.slot(checked.InstanceID)
	entry := state.view.find(checked.InstanceID)
	if slot.authority != nil || entry == nil {
		return errors.New("disposed Provider configuration requires registered inactive authority")
	}
	state.configs[checked.InstanceID] = *checked
	entry.Enabled = checked.Enabled
	return state.reorderLocked()
}
