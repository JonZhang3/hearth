package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The instance's resolved backend must not select Claude Auto on a backend
// that rejects it, even when the local CLI cannot complete discovery.
func TestClaudeCatalogPermissionDefaultsFollowConfiguredBackend(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, bindings, flag, defaultMode string
	}{
		{"direct", `{}`, "", "claude-auto"},
		{"bedrock", `{"CLAUDE_CODE_USE_BEDROCK":"HEARTH_TEST_BACKEND"}`, " 1 ", "claude-default"},
		{"vertex", `{"CLAUDE_CODE_USE_VERTEX":"HEARTH_TEST_BACKEND"}`, "true", "claude-default"},
		{"explicitly-disabled", `{"CLAUDE_CODE_USE_VERTEX":"HEARTH_TEST_BACKEND"}`, " OFF ", "claude-auto"},
		{"unbound", `{}`, "1", "claude-auto"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			config, err := c.ParseProviderInstanceConfig(fmt.Appendf(nil, `{"instanceId":"claude","kind":"claude","displayName":"Claude Code","enabled":true,"binaryPath":%q,"environmentVariables":%s}`, home+"/missing-claude", test.bindings))
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := NewNativeCatalogProbe(*config, home, home, func() map[string]string {
				return map[string]string{"HEARTH_TEST_BACKEND": test.flag, "CLAUDE_CODE_USE_VERTEX": "1"}
			})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := adapter.Probe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.DefaultRuntimeMode == nil || *snapshot.DefaultRuntimeMode != test.defaultMode {
				t.Fatalf("default mode = %v, want %s", snapshot.DefaultRuntimeMode, test.defaultMode)
			}
			if snapshot.RuntimeModes == nil || slices.Contains(*snapshot.RuntimeModes, "claude-auto") != (test.defaultMode == "claude-auto") {
				t.Fatal("Claude Auto availability diverged from the resolved backend")
			}
		})
	}
}

// A transient discovery failure keeps last-known models, but OpenCode ready
// with no models is authoritative and must not resurrect removed selections.
func TestProbeCatalogFallbackPreservesProviderSemantics(t *testing.T) {
	t.Parallel()
	old, err := c.ParseProviderModel([]byte(`{"id":"old","name":"Old"}`))
	if err != nil {
		t.Fatal(err)
	}
	previous := &c.ProviderSnapshot{Models: []c.ProviderModel{*old}}
	empty := c.ProviderSnapshot{Status: "ready", Models: []c.ProviderModel{}}
	codex, discovered := ReconcileProviderProbeSnapshot(empty, previous, "codex")
	if len(discovered) != 0 || len(codex.Models) != 1 || !*codex.ModelsStale {
		t.Fatal("transient empty discovery lost cached models")
	}
	openCode, discovered := ReconcileProviderProbeSnapshot(empty, previous, "opencode")
	if len(discovered) != 0 || len(openCode.Models) != 0 || *openCode.ModelsStale {
		t.Fatal("OpenCode ready resurrected removed models")
	}
	empty.Status = "error"
	failed, _ := ReconcileProviderProbeSnapshot(empty, previous, "opencode")
	if len(failed.Models) != 1 || !*failed.ModelsStale {
		t.Fatal("failed OpenCode discovery erased cache")
	}
	fresh, err := c.ParseProviderModel([]byte(`{"id":"fresh","name":"Fresh"}`))
	if err != nil {
		t.Fatal(err)
	}
	failed.Models = []c.ProviderModel{*fresh, *fresh}
	updated, discovered := ReconcileProviderProbeSnapshot(failed, previous, "opencode")
	if len(discovered) != 1 || len(updated.Models) != 1 || updated.Models[0].ID != "fresh" || *updated.ModelsStale {
		t.Fatal("new discovery not authoritative", updated)
	}
	if previous.Models[0].ID != "old" {
		t.Fatal("reconciliation mutated previous cache")
	}
}

// A timeout cannot prove uninstallation or clear the previously observed CLI
// version. Failure status must still revoke ready execution semantics.
func TestProbeFailureRetainsInstallationFacts(t *testing.T) {
	t.Parallel()
	version := "1.0"
	previous := &c.ProviderSnapshot{Installed: true, Version: &version, Status: "ready"}
	checking := c.ProviderSnapshot{Installed: false, Status: "checking"}
	failed := ProviderProbeFailureSnapshot(checking, previous, "Provider probe timed out.")
	if !failed.Installed || failed.Version == nil || *failed.Version != version || failed.Status != "error" || failed.Message == nil {
		t.Fatal("timeout misreported installation", failed)
	}
	if checking.Status != "checking" || previous.Status != "ready" {
		t.Fatal("failure mutated source snapshots")
	}
	previous.Installed = false
	failed = ProviderProbeFailureSnapshot(checking, previous, "transport failed")
	if failed.Installed || failed.Version != nil {
		t.Fatal("unverified installation facts inherited", failed)
	}
}

// Replacing a live adapter must atomically revoke old readiness and prevent its
// delayed result from overwriting the replacement's durable catalog. Readers
// cannot mutate Runtime-owned model data or proof through returned snapshots.
func TestProviderRegistryStateOwnsProbeGenerationAndSnapshots(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"owned"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"fresh","name":"Fresh"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("provider-state-test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := NewPublishingProviderRegistryState(storage, []c.ProviderInstanceConfig{*config}, "en-US", bus, func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error) {
		return &c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan c.RuntimeEventEnvelope, 4)
	dispose := bus.On(func(event c.RuntimeEventEnvelope) {
		// Reentrant state reads must not deadlock on the commit admission lock.
		if _, err := state.Capture(); err != nil {
			t.Error(err)
		}
		cache, err := storage.GetProviderSnapshotCache("p")
		if err != nil || cache == nil {
			t.Error("event preceded durable cache", err)
		}
		events <- event
	})
	defer dispose()
	checking := func() c.ProviderSnapshot { copy := *snapshot; copy.Status = "checking"; return copy }
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	oldExited := make(chan struct{})
	old := &ProviderProbeAdapter{InstanceID: "p", Checking: checking, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		close(entered)
		<-release
		defer close(oldExited)
		copy, _ := cloneRegistrySnapshot(*snapshot)
		copy.Models[0].ID = "obsolete"
		return copy, nil
	}}
	if err = state.ReplaceAdapter(*config, old, nil); err != nil {
		t.Fatal(err)
	}
	oldDone := make(chan struct{})
	go func() { _, _ = state.ProbeTasks().Probe(context.Background(), old); close(oldDone) }()
	<-entered
	fresh := &ProviderProbeAdapter{InstanceID: "p", Checking: checking, Probe: func(context.Context) (c.ProviderSnapshot, error) { return *snapshot, nil }}
	if err = state.ReplaceAdapter(*config, fresh, snapshot); err != nil {
		t.Fatal(err)
	}
	view, err := state.Capture()
	if err != nil {
		t.Fatal(err)
	}
	selection := c.ModelSelection{InstanceID: "p", Model: "fresh"}
	if view.OperationalSelection(selection) || view[0].TerminalLaunchable() {
		t.Fatal("hydrated cache restored execution proof")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := state.ProbeTasks().Probe(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	<-oldExited
	<-oldDone
	if bus.Watermark().Sequence != 1 {
		t.Fatal("stale probe published an event", bus.Watermark())
	}
	event := <-events
	if event.Event.ProviderChanged == nil || event.Event.ProviderChanged.Payload.Snapshot.Models[0].ID != "fresh" {
		t.Fatal("event lost committed snapshot", event)
	}
	result.Models[0].ID = "mutated-result"
	view, err = state.Capture()
	if err != nil || !view.OperationalSelection(selection) || view[0].Snapshot.Models[0].ID != "fresh" {
		t.Fatal("old result or caller mutation changed authoritative state", view, err)
	}
	view[0].Snapshot.Models[0].ID = "mutated-view"
	*view[0].VerifiedGeneration = 999
	again, err := state.Capture()
	if err != nil || !again.OperationalSelection(selection) {
		t.Fatal("selection capture leaked mutable proof", again, err)
	}
	cache, err := storage.GetProviderSnapshotCache("p")
	if err != nil || cache == nil || cache.Snapshot.Models[0].ID != "fresh" {
		t.Fatal("old probe replaced durable catalog", cache, err)
	}
	sqliteExec(t, storage, `CREATE TRIGGER reject_registry_snapshot BEFORE INSERT ON provider_snapshot_cache BEGIN SELECT RAISE(FAIL, 'snapshot write failed'); END`)
	if _, err = state.ProbeTasks().Probe(ctx, fresh); err == nil {
		t.Fatal("failed snapshot write reported successful probe")
	}
	if bus.Watermark().Sequence != 1 {
		t.Fatal("failed persistence published readiness", bus.Watermark())
	}
	if event.Event.ProviderChanged.Payload.Snapshot.Models[0].ID != "fresh" {
		t.Fatal("event aliased later state")
	}
	beforeRename, err := state.Capture()
	if err != nil {
		t.Fatal(err)
	}
	renamed := *config
	renamed.DisplayName = "Renamed"
	terminalArgs := []string{"--new-terminal"}
	renamed.TerminalLaunchArgs = &terminalArgs
	if err = storage.UpsertProvider(renamed); err != nil {
		t.Fatal(err)
	}
	if err = state.UpdatePresentation(renamed); err != nil {
		t.Fatal(err)
	}
	afterRename, err := state.Capture()
	if err != nil || !afterRename.OperationalSelection(selection) || *afterRename[0].AdapterGeneration != *beforeRename[0].AdapterGeneration || afterRename[0].Snapshot.DisplayName != "Renamed" {
		t.Fatal("rename lost live readiness", afterRename, err)
	}
	if bus.Watermark().Sequence != 2 {
		t.Fatal("rename did not publish updated state", bus.Watermark())
	}
	renamedEvent := <-events
	if renamedEvent.Event.ProviderChanged.Payload.Snapshot.DisplayName != "Renamed" || !renamedEvent.Event.ProviderChanged.Payload.TerminalLaunchable {
		t.Fatal("rename event lost launch state", renamedEvent)
	}
	capturedConfig, err := state.Config("p")
	if err != nil {
		t.Fatal(err)
	}
	(*capturedConfig.TerminalLaunchArgs)[0] = "caller-edit"
	capturedConfig, err = state.Config("p")
	if err != nil || (*capturedConfig.TerminalLaunchArgs)[0] != "--new-terminal" {
		t.Fatal("config read leaked mutable arguments", capturedConfig, err)
	}
	changed := renamed
	changed.BinaryPath = "different-account-executable"
	if err = state.UpdatePresentation(changed); err == nil {
		t.Fatal("execution change reused live proof")
	}
	capturedConfig, err = state.Config("p")
	if err != nil || capturedConfig.BinaryPath != config.BinaryPath || bus.Watermark().Sequence != 2 {
		t.Fatal("rejected execution change mutated state", capturedConfig, err)
	}
	// Periodic discovery must retain live identity and publish current readiness,
	// even when its HTTP task captured a snapshot before a rename/model refresh.
	adapters := state.BackgroundAdapters()
	if len(adapters) != 1 || adapters[0].Adapter != fresh || state.OwnsAdapter(old) || !state.OwnsAdapter(fresh) {
		t.Fatal("background discovery inherited obsolete adapter authority")
	}
	detached := state.Snapshot("p")
	detached.Models[0].ID = "obsolete-discovery"
	if err = state.PublishMaintenance(*detached, *config); err != nil {
		t.Fatal(err)
	}
	maintenanceEvent := <-events
	publication := maintenanceEvent.Event.ProviderChanged.Payload.Snapshot
	if publication.DisplayName != "Renamed" || publication.Models[0].ID != "fresh" || state.Snapshot("p").Models[0].ID != "fresh" {
		t.Fatal("maintenance restored stale readiness or leaked mutable snapshots", publication)
	}
	if err = state.PublishMaintenance(*detached, changed); err != nil || bus.Watermark().Sequence != 3 {
		t.Fatal("foreign execution configuration published maintenance", err)
	}
	if err = state.ReplaceAdapter(*config, nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err = state.Capture()
	if err != nil || again.OperationalSelection(selection) || again[0].Snapshot != nil {
		t.Fatal("removed adapter retained readiness", again, err)
	}
	if len(state.BackgroundAdapters()) != 0 || state.OwnsAdapter(fresh) {
		t.Fatal("removed adapter retained background execution authority")
	}
}

// Renaming a custom Provider can change which instance owns initial automatic
// selection. Stale construction-time order must not block or choose another CLI.
func TestRegistryRenameUpdatesInitialSelectionOrder(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	configs := []c.ProviderInstanceConfig{}
	for _, raw := range []string{`{"instanceId":"a","kind":"codex","displayName":"Zulu","enabled":true,"binaryPath":"a"}`, `{"instanceId":"b","kind":"codex","displayName":"Beta","enabled":true,"binaryPath":"b"}`} {
		config, err := c.ParseProviderInstanceConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, *config)
	}
	state, err := NewProviderRegistryState(storage, configs, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	adapters := map[string]*ProviderProbeAdapter{}
	for _, config := range configs {
		snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"` + config.InstanceID + `","kind":"codex","displayName":"` + config.DisplayName + `","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"model","name":"Model"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
		if err != nil {
			t.Fatal(err)
		}
		adapter := &ProviderProbeAdapter{InstanceID: config.InstanceID, Checking: func() c.ProviderSnapshot { copy := *snapshot; copy.Status = "checking"; return copy }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return *snapshot, nil }}
		if err = state.ReplaceAdapter(config, adapter, nil); err != nil {
			t.Fatal(err)
		}
		adapters[config.InstanceID] = adapter
	}
	before, err := state.Capture()
	if err != nil || before[0].InstanceID != "b" {
		t.Fatal("initial locale order incorrect", before, err)
	}
	renamed := configs[0]
	renamed.DisplayName = "Alpha"
	if err = storage.UpsertProvider(renamed); err != nil {
		t.Fatal(err)
	}
	if err = state.UpdatePresentation(renamed); err != nil {
		t.Fatal(err)
	}
	after, err := state.Capture()
	if err != nil || after[0].InstanceID != "a" || *after[0].AdapterGeneration != *before[1].AdapterGeneration {
		t.Fatal("rename lost ordering or adapter identity", after, err)
	}
	if _, err = state.ProbeTasks().Probe(context.Background(), adapters["a"]); err != nil {
		t.Fatal(err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil || settings.DefaultChatModel == nil || settings.CommitMessageModel == nil || settings.DefaultChatModel.InstanceID != "a" || settings.CommitMessageModel.InstanceID != "a" {
		t.Fatal("stale order blocked or misdirected initial selection", settings, err)
	}
}

// Settings reads cannot execute a Provider, expose bound secret values, grant
// readiness to checking/disabled instances or leak mutable Runtime state.
func TestRegistrySettingsListUsesOwnedCapturedState(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	configs := []c.ProviderInstanceConfig{}
	for _, raw := range []string{`{"instanceId":"custom","kind":"codex","displayName":"Custom","enabled":true,"binaryPath":"owned","environmentVariables":{"API_KEY":"PRIVATE_SOURCE"}}`, `{"instanceId":"codex","kind":"codex","displayName":"Default","enabled":false,"binaryPath":"disabled"}`} {
		config, err := c.ParseProviderInstanceConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, *config)
	}
	t.Setenv("PRIVATE_SOURCE", "secret-not-for-settings")
	checking, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"custom","kind":"codex","displayName":"Custom","status":"checking","installed":false,"auth":{"status":"unknown"},"version":null,"models":[{"id":"known","name":"Known"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("settings-capture")
	if err != nil {
		t.Fatal(err)
	}
	var state *ProviderRegistryState
	state, err = NewPublishingProviderRegistryState(storage, configs, "en-US", bus, func(config c.ProviderInstanceConfig, version *string) (*c.ProviderMaintenanceInfo, error) {
		if _, err := state.Capture(); err != nil {
			return nil, err
		}
		if version != nil {
			t.Error("synthetic checking version used as stored proof")
		}
		return &c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.ListSettings(); err == nil {
		t.Fatal("missing active adapter replaced with synthetic readiness")
	}
	native, err := state.ListNativeSettings()
	if err != nil || len(native) != 2 || !native[1].Config.Enabled || native[1].Snapshot != nil || native[1].TerminalLaunchable {
		t.Fatal("Native settings hid an enabled configuration or granted launch proof without an adapter", native, err)
	}
	adapter := &ProviderProbeAdapter{InstanceID: "custom", Checking: func() c.ProviderSnapshot { return *checking }, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		t.Error("settings read launched Provider")
		return *checking, nil
	}}
	if err = state.ReplaceAdapter(configs[0], adapter, nil); err != nil {
		t.Fatal(err)
	}
	result, err := state.HandleList(context.Background(), c.Request{Method: "provider.list", Params: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	entries := result.([]c.ProviderSettingsEntry)
	if len(entries) != 2 || entries[0].Config.InstanceID != "codex" || entries[0].Snapshot != nil || entries[0].TerminalLaunchable || entries[1].Snapshot.Status != "checking" || entries[1].TerminalLaunchable {
		t.Fatal("settings lost disabled/checking ownership", entries)
	}
	raw, err := json.Marshal(entries)
	if err != nil || strings.Contains(string(raw), "secret-not-for-settings") || strings.Contains(string(raw), "environmentVariables") {
		t.Fatal("settings exposed hidden configuration", string(raw), err)
	}
	if len(entries[1].Config.EnvironmentBindings) != 1 || entries[1].Config.EnvironmentBindings[0].SourceName != "PRIVATE_SOURCE" {
		t.Fatal("safe binding lost", entries[1].Config)
	}
	entries[1].Snapshot.Models[0].ID = "caller-mutated"
	entries[1].Config.EnvironmentBindings[0].SourceName = "caller-source"
	again, err := state.ListSettings()
	if err != nil || again[1].Snapshot.Models[0].ID != "known" || again[1].Config.EnvironmentBindings[0].SourceName != "PRIVATE_SOURCE" {
		t.Fatal("returned settings aliased Runtime data", again, err)
	}
	if bus.Watermark().Sequence != 0 {
		t.Fatal("read-only settings query published probe state")
	}
}

// Deleting/recreating the same ID must not revive an old adapter's result or
// allow deletion to orphan a still-live session. The recreated instance starts
// without proof even if it uses the same executable and model names.
func TestRegistryDeleteRecreateRevokesOldInstanceAuthority(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom","kind":"codex","displayName":"Old","enabled":true,"binaryPath":"owned"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"custom","kind":"codex","displayName":"Old","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"old","name":"Old"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	state, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{*config}, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	entered, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	checking := func() c.ProviderSnapshot { copy := *snapshot; copy.Status = "checking"; return copy }
	old := &ProviderProbeAdapter{InstanceID: "custom", Checking: checking, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		close(entered)
		<-release
		close(exited)
		return *snapshot, nil
	}}
	if err = state.ReplaceAdapter(*config, old, nil); err != nil {
		t.Fatal(err)
	}
	if err = state.ForgetConfiguration("custom"); err == nil {
		t.Fatal("forgot config while adapter retained session ownership")
	}
	if err = state.RegisterConfiguration(*config); err == nil {
		t.Fatal("duplicate registration overwrote active instance")
	}
	oldDone := make(chan struct{})
	go func() { _, _ = state.ProbeTasks().Probe(context.Background(), old); close(oldDone) }()
	<-entered
	state.RevokeAdapterState("custom")
	obsoleteInstall, err := state.PreparedAdapterGeneration("custom")
	if err != nil {
		t.Fatal(err)
	}
	retained, err := state.Config("custom")
	if err != nil || retained == nil {
		t.Fatal("revoking session deleted persistent identity prematurely", retained, err)
	}
	if _, err = storage.DeleteProvider("custom"); err != nil {
		t.Fatal(err)
	}
	if err = state.ForgetConfiguration("custom"); err != nil {
		t.Fatal(err)
	}
	if selected, err := state.FirstOperationalSelection(); err != nil || selected != nil {
		t.Fatal("removed instance selected as fallback", selected, err)
	}
	recreated := *config
	recreated.DisplayName = "Recreated"
	if err = storage.UpsertProvider(recreated); err != nil {
		t.Fatal(err)
	}
	if err = state.RegisterConfiguration(recreated); err != nil {
		t.Fatal(err)
	}
	freshSnapshot, _ := cloneRegistrySnapshot(*snapshot)
	freshSnapshot.DisplayName = "Recreated"
	freshSnapshot.Models[0].ID = "fresh"
	fresh := &ProviderProbeAdapter{InstanceID: "custom", Checking: checking, Probe: func(context.Context) (c.ProviderSnapshot, error) { return freshSnapshot, nil }}
	state.AdvanceDisposedGeneration("custom")
	currentInstall, err := state.PreparedAdapterGeneration("custom")
	if err != nil {
		t.Fatal(err)
	}
	if err := state.InstallPreparedAdapter(*config, old, nil, obsoleteInstall); err == nil {
		t.Fatal("old factory work replaced recreated instance")
	}
	if err := state.InstallPreparedAdapter(recreated, fresh, nil, currentInstall); err != nil {
		t.Fatal(err)
	}
	if err := state.InstallPreparedAdapter(*config, old, nil, currentInstall); err == nil {
		t.Fatal("reused install token replaced live adapter")
	}
	if selected, err := state.FirstOperationalSelection(); err != nil || selected != nil {
		t.Fatal("recreated instance inherited execution proof", selected, err)
	}
	if _, err = state.ProbeTasks().Probe(context.Background(), fresh); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-exited
	<-oldDone
	selected, err := state.FirstOperationalSelection()
	if err != nil || selected == nil || selected.Model != "fresh" {
		t.Fatal("old result replaced new instance authority", selected, err)
	}
	cache, err := storage.GetProviderSnapshotCache("custom")
	if err != nil || cache == nil || cache.Snapshot.DisplayName != "Recreated" || cache.Snapshot.Models[0].ID != "fresh" {
		t.Fatal("old instance resurrected in storage", cache, err)
	}
}

// Stopping background work must prevent a late probe from changing durable
// models/preferences or publishing into shutdown, without erasing prior proof.
func TestRegistryStopBackgroundRejectsLateProbeCommit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"owned"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"verified","name":"Verified"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("shutdown-proof")
	if err != nil {
		t.Fatal(err)
	}
	state, err := NewPublishingProviderRegistryState(storage, []c.ProviderInstanceConfig{*config}, "en-US", bus, func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error) {
		return &c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var probes atomic.Int32
	entered, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	adapter := &ProviderProbeAdapter{InstanceID: "p", Checking: func() c.ProviderSnapshot { copy := *snapshot; copy.Status = "checking"; return copy }, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		if probes.Add(1) == 1 {
			return *snapshot, nil
		}
		close(entered)
		<-release
		copy, _ := cloneRegistrySnapshot(*snapshot)
		copy.Models[0].ID = "late"
		close(exited)
		return copy, nil
	}}
	if err = state.ReplaceAdapter(*config, adapter, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = state.ProbeTasks().Probe(context.Background(), adapter); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _, _ = state.ProbeTasks().Probe(context.Background(), adapter); close(done) }()
	<-entered
	state.StopBackground()
	if !state.BackgroundStopped() {
		t.Fatal("shutdown state lost")
	}
	close(release)
	<-exited
	<-done
	if bus.Watermark().Sequence != 1 {
		t.Fatal("late probe published during shutdown", bus.Watermark())
	}
	cache, err := storage.GetProviderSnapshotCache("p")
	if err != nil || cache == nil || cache.Snapshot.Models[0].ID != "verified" {
		t.Fatal("shutdown probe replaced durable model", cache, err)
	}
	selection, err := state.FirstOperationalSelection()
	if err != nil || selection == nil || selection.Model != "verified" {
		t.Fatal("shutdown erased established proof", selection, err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil || settings.DefaultChatModel == nil || settings.DefaultChatModel.Model != "verified" {
		t.Fatal("shutdown changed default selection", settings, err)
	}
}

// Cached models may be shown during installation, but only a live probe after
// event subscription can establish execution proof. Cache failure retains the
// installed adapter for subsequent recovery rather than silently replacing it.
func TestRegistryInstallerKeepsCachePresentationAndLiveProofSeparate(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"install","kind":"codex","displayName":"Current","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	cached, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"install","kind":"codex","displayName":"Cached","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"cached","name":"Cached"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := ProviderModelCatalogFingerprint(*config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.SaveProviderSnapshotCache(c.ProviderSnapshotCache{InstanceID: config.InstanceID, Kind: config.Kind, ConfigFingerprint: fingerprint, Snapshot: *cached, CheckedAt: cached.CheckedAt}); err != nil {
		t.Fatal(err)
	}
	state, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{*config}, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	state.AdvanceDisposedGeneration(config.InstanceID)
	generation, err := state.PreparedAdapterGeneration(config.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	subscribed := false
	live, _ := cloneRegistrySnapshot(*cached)
	live.DisplayName = "Current"
	live.Models[0].ID = "live"
	adapter := &ProviderProbeAdapter{InstanceID: config.InstanceID, Checking: func() c.ProviderSnapshot {
		copy := *cached
		copy.DisplayName = "Current"
		copy.Status = "checking"
		return copy
	}, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		if !subscribed {
			t.Error("probe ran before event subscription")
		}
		return live, nil
	}}
	installer, err := NewProviderRegistryInstaller(state, storage, func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error) { return adapter, nil }, func(*ProviderProbeAdapter) error {
		view, err := state.Capture()
		if err != nil {
			return err
		}
		if len(view) != 1 || view[0].Snapshot == nil || view[0].Snapshot.Models[0].ID != "cached" || view[0].Snapshot.Status != "checking" || view[0].Snapshot.DisplayName != "Current" {
			t.Error("cache was not hydrated for presentation")
		}
		selected, err := state.FirstOperationalSelection()
		if err != nil {
			return err
		}
		if selected != nil {
			t.Error("cached models became executable before live probe")
		}
		subscribed = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := installer.Install(*config, generation); err != nil {
		t.Fatal(err)
	}
	selected, err := state.FirstOperationalSelection()
	if err != nil || selected == nil || selected.Model != "live" {
		t.Fatal("fresh probe did not establish execution proof", err)
	}
	state.ClearDisposedAdapter(config.InstanceID)
	state.AdvanceDisposedGeneration(config.InstanceID)
	generation, err = state.PreparedAdapterGeneration(config.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("cache unavailable")
	failed, err := NewProviderRegistryInstaller(state, failedInstallCache{ProviderCacheReader: storage, err: failure}, func(c.ProviderInstanceConfig) (*ProviderProbeAdapter, error) { return adapter, nil }, func(*ProviderProbeAdapter) error { t.Error("cache failure continued into subscription"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := failed.Install(*config, generation); !errors.Is(err, failure) {
		t.Fatal("cache failure hidden", err)
	}
	if selected, err := state.FirstOperationalSelection(); err != nil || selected != nil {
		t.Fatal("failed hydration retained prior execution proof", err)
	}
	if _, err := state.PreparedAdapterGeneration(config.InstanceID); err == nil {
		t.Fatal("cache failure discarded installed adapter ownership")
	}
	if _, err := state.ProbeTasks().Probe(context.Background(), adapter); err != nil {
		t.Fatal(err)
	}
	if selected, err := state.FirstOperationalSelection(); err != nil || selected == nil {
		t.Fatal("installed adapter could not recover by live probe", err)
	}
}

type failedInstallCache struct {
	ProviderCacheReader
	err error
}

func (f failedInstallCache) GetProviderSnapshotCache(string) (*c.ProviderSnapshotCache, error) {
	return nil, f.err
}

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == NativeTerminalAgentMode {
		if err := RunNativeTerminalAgent(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("HEARTH_NATIVE_CODEX_PROBE_FIXTURE") == "1" && len(os.Args) > 1 {
		mode := os.Getenv("PROBE_MODE")
		switch os.Args[1] {
		case "--version":
			if mode == "version-failure" {
				fmt.Fprint(os.Stderr, "version unavailable")
				os.Exit(7)
			}
			if _, err := fmt.Fprint(os.Stdout, "codex-cli 0.115.0"); err != nil {
				os.Exit(3)
			}
			os.Exit(0)
		case "login":
			fmt.Fprint(os.Stderr, "Not logged in")
			os.Exit(1)
		case "app-server":
			scanner := bufio.NewScanner(os.Stdin)
			encoder := json.NewEncoder(os.Stdout)
			for scanner.Scan() {
				var message struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(scanner.Bytes(), &message) != nil {
					os.Exit(3)
				}
				if len(message.ID) == 0 {
					continue
				}
				if mode == "incompatible" {
					if err := encoder.Encode(map[string]any{"id": message.ID, "error": map[string]any{"code": -32601, "message": "unsupported initialization"}}); err != nil {
						os.Exit(3)
					}
					continue
				}
				result := json.RawMessage(`{}`)
				switch message.Method {
				case "account/read":
					if mode == "fallback" {
						result = json.RawMessage(`{"account":{"type":null}}`)
					} else {
						result = json.RawMessage(`{"account":{"type":"chatgpt","email":"fixture@example.com","planType":"plus"}}`)
					}
				case "model/list":
					result = json.RawMessage(`{"data":[{"id":"fixture-model","displayName":"Fixture"}]}`)
				}
				if err := encoder.Encode(map[string]any{"id": message.ID, "result": result}); err != nil {
					os.Exit(3)
				}
			}
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

// Actual version/app-server processes must produce the original readiness
// distinctions and login fallback; Registry may only execute verified models.
func TestNativeCodexProbeComposesRealCommandAndRPC(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows native Codex resolver remains pending")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"ready", "fallback", "incompatible", "version-failure"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			raw, _ := json.Marshal(map[string]any{"instanceId": "native-codex", "kind": "codex", "displayName": "Native Codex", "enabled": true, "binaryPath": binary, "homePath": root, "environmentVariables": map[string]string{"HEARTH_NATIVE_CODEX_PROBE_FIXTURE": "FIXTURE_FLAG", "PROBE_MODE": "FIXTURE_MODE"}})
			config, err := c.ParseProviderInstanceConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := NewNativeCodexProbe(*config, root, root, func() map[string]string {
				return map[string]string{"HOME": root, "FIXTURE_FLAG": "1", "FIXTURE_MODE": mode}
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			snapshot, err := adapter.Probe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.ParseProviderSnapshot(encoded); err != nil {
				t.Fatal("native probe produced invalid snapshot", err)
			}
			switch mode {
			case "ready":
				if snapshot.Status != "ready" || !snapshot.Installed || snapshot.Auth.Account != "fixture@example.com" || len(snapshot.Models) != 1 || *snapshot.DefaultRuntimeMode != "codex-auto-review" {
					t.Fatal("live Codex probe lost capabilities or identity", snapshot)
				}
			case "fallback":
				if snapshot.Status != "unauthenticated" || !snapshot.Installed || snapshot.Auth.LoginCommand != "codex login" || len(snapshot.Models) != 1 {
					t.Fatal("login-status fallback lost discovery evidence", snapshot)
				}
			case "incompatible":
				if snapshot.Status != "incompatible" || !snapshot.Installed || snapshot.Version != nil || len(snapshot.Models) != 0 {
					t.Fatal("installed incompatible CLI reported missing/ready", snapshot)
				}
			case "version-failure":
				if snapshot.Status != "unavailable" || snapshot.Installed || snapshot.Message == nil {
					t.Fatal("failed version check reported installation", snapshot)
				}
			}
		})
	}
}
