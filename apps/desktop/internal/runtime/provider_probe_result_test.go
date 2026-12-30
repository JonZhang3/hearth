package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The instance's resolved backend must not select Claude Auto on a backend
// that rejects it, even when the local CLI cannot complete discovery. The
// backend is what the Provider starts with: inherited, or configured over it.
func TestClaudeCatalogPermissionDefaultsFollowConfiguredBackend(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, variables, inherited, defaultMode string
	}{
		{"direct", `[]`, "", "claude-auto"},
		{"bedrock", `[{"name":"CLAUDE_CODE_USE_BEDROCK","value":" 1 "}]`, "", "claude-default"},
		{"vertex", `[{"name":"CLAUDE_CODE_USE_VERTEX","value":"true"}]`, "", "claude-default"},
		{"explicitly-disabled", `[{"name":"CLAUDE_CODE_USE_VERTEX","value":" OFF "}]`, "1", "claude-auto"},
		{"inherited", `[]`, "1", "claude-default"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			config, err := c.ParseProviderInstanceConfig(fmt.Appendf(nil, `{"instanceId":"claude","kind":"claude","displayName":"Claude Code","enabled":true,"binaryPath":%q,"environmentVariables":%s}`, home+"/missing-claude", test.variables))
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := NewCatalogProbe(*config, home, home, func() map[string]string {
				if test.inherited == "" {
					return map[string]string{}
				}
				return map[string]string{"CLAUDE_CODE_USE_VERTEX": test.inherited}
			}, nil)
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
func TestAgentAsksForAClaudeModelByItsShortName(t *testing.T) {
	entry := ProviderSelectionEntry{Snapshot: &c.ProviderSnapshot{Models: mapClaudeCatalog([]claudeCatalogModel{
		{Value: "opus", ResolvedModel: "claude-opus-5-6", DisplayName: "Opus 5.6"},
		{Value: "claude-opus-5-5", DisplayName: "Opus 5.5"},
		{Value: "claude-opus-5", DisplayName: "Opus 5"},
	})}}
	for name, want := range map[string]string{"opus": "claude-opus-5-6", "Opus 5.5": "claude-opus-5-5", "claude-opus-5": "claude-opus-5"} {
		if model := entry.model(name); model == nil || model.ID != want {
			t.Errorf("%s = %+v, want %s", name, model, want)
		}
	}
}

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

// Replacing a live adapter must atomically revoke old readiness and prevent its
// delayed result from overwriting the replacement's durable catalog. Readers
// cannot mutate Runtime-owned model data or proof through returned snapshots.
func TestProviderRegistryStateOwnsProbeGenerationAndSnapshots(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, databasePath := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"owned","homePath":"~/.codex-p"}`))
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
	// A file where the cache directory belongs makes the snapshot write fail.
	cacheDir := filepath.Join(filepath.Dir(databasePath), "caches", "providers")
	if err = os.Rename(cacheDir, cacheDir+".aside"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cacheDir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = state.ProbeTasks().Probe(ctx, fresh); err == nil {
		t.Fatal("failed snapshot write reported successful probe")
	}
	if bus.Watermark().Sequence != 1 {
		t.Fatal("failed persistence published readiness", bus.Watermark())
	}
	if err = os.Remove(cacheDir); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(cacheDir+".aside", cacheDir); err != nil {
		t.Fatal(err)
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
	if err != nil || !afterRename.OperationalSelection(selection) || *afterRename[0].AdapterGeneration != *beforeRename[0].AdapterGeneration {
		t.Fatal("rename lost live readiness", afterRename, err)
	}
	if bus.Watermark().Sequence != 2 {
		t.Fatal("rename did not publish updated state", bus.Watermark())
	}
	renamedEvent := <-events
	if !renamedEvent.Event.ProviderChanged.Payload.TerminalLaunchable {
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
	if publication.Models[0].ID != "fresh" || state.Snapshot("p").Models[0].ID != "fresh" {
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

// Settings reads cannot execute a Provider, expose sensitive values, or leak
// mutable Runtime state.
func TestRegistrySettingsListUsesOwnedCapturedState(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Registry locale collation is currently macOS-only")
	}
	storage, _ := sqliteFixture(t)
	configs := []c.ProviderInstanceConfig{}
	for _, raw := range []string{`{"instanceId":"custom","kind":"codex","displayName":"Custom","enabled":true,"binaryPath":"owned","homePath":"~/.codex-custom","environmentVariables":[{"name":"API_KEY","secret":"secret-not-for-settings"}]}`, `{"instanceId":"codex","kind":"codex","displayName":"Default","enabled":false,"binaryPath":"disabled"}`} {
		config, err := c.ParseProviderInstanceConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, *config)
	}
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
	if len(entries) != 2 || entries[1].Snapshot == nil || len(entries[1].Config.EnvironmentVariables) != 1 {
		t.Fatal("settings lost the configured instance", entries)
	}
	raw, err := json.Marshal(entries)
	if err != nil || strings.Contains(string(raw), "secret-not-for-settings") || strings.Contains(string(raw), `"secret"`) {
		t.Fatal("settings exposed hidden configuration", string(raw), err)
	}
	entries[1].Snapshot.Models[0].ID = "caller-mutated"
	entries[1].Config.EnvironmentVariables[0].Name = "CALLER_NAME"
	again, err := state.ListSettings()
	if err != nil || again[1].Snapshot.Models[0].ID != "known" || again[1].Config.EnvironmentVariables[0].Name != "API_KEY" {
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
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom","kind":"codex","displayName":"Old","enabled":true,"binaryPath":"owned","homePath":"~/.codex-custom"}`))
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
	if _, err = storage.deleteProvider("custom"); err != nil {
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
	if err != nil || cache == nil || cache.Snapshot.Models[0].ID != "fresh" {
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
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"owned","homePath":"~/.codex-p"}`))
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
	if err != nil || settings.DefaultChatModel != nil {
		t.Fatal("a probe wrote the default model", settings, err)
	}
}

// Cached models cannot establish execution proof during installation; only a
// live probe after event subscription can. Cache failure retains the
// installed adapter for subsequent recovery rather than silently replacing it.
func TestRegistryInstallerRequiresLiveProbeForExecutionProof(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"install","kind":"codex","displayName":"Current","enabled":true,"binaryPath":"codex","homePath":"~/.codex-install"}`))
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
		if len(view) != 1 {
			t.Error("installed instance missing from registry")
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

// fakeCLI installs a stand-in for a Provider's CLI and returns its path. It is
// this test binary, which then does what runFakeCLI has for behavior.
func fakeCLI(t *testing.T, name, behavior string) string {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if runtime.GOOS != "windows" {
		script := "#!/bin/sh\nexec " + posixQuote(binary) + " fake-cli " + behavior + " \"$@\"\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Hearth passes no free text to a batch file, so it has to be a program. It
	// finds its behavior in the file beside it.
	path += ".exe"
	program, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(path, program, 0o755), os.WriteFile(path+".fake", []byte(behavior), 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeProgram installs a script as an executable and returns its path. Windows
// runs no scripts, so there it is this test binary, which runs the script beside
// it. The script starts with "#!/bin/sh" or "#!" and fixturePython.
func fakeProgram(t *testing.T, path, script string) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if body, ok := strings.CutPrefix(script, "#!/bin/sh\n"); ok {
		shell, found := providers.InstallerShell(t.TempDir(), os.Environ())
		if !found {
			t.Skip("Git for Windows is not installed")
		}
		script = "#!" + shell + "\n" + body
	} else {
		// Python there writes "\r\n" for "\n" and opens no path of 260 characters or more
		// as it is. No Provider is like that.
		first, body, _ := strings.Cut(script, "\n")
		script = first + `
import os, sys
sys.stdout.reconfigure(newline='\n')
def open(file, mode='r', *args, _open=open, **options):
    if 'b' not in mode: options.setdefault('newline', '\n')
    if isinstance(file, str) and len(file) >= 260: file = '\\\\?\\' + os.path.abspath(file)
    return _open(file, mode, *args, **options)
` + body
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path += ".exe"
	if err := os.WriteFile(path+".script", []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		return path // Only the script changes.
	}
	// A copy takes far longer; it is for a temporary folder on another drive.
	if err := os.Link(self, path); err != nil {
		program, err := os.ReadFile(self)
		if err == nil {
			err = os.WriteFile(path, program, 0o700)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// runFakeProgram runs the script that fakeProgram put beside this program, and
// returns false if there is none.
func runFakeProgram() (int, bool) {
	self, err := os.Executable()
	if err != nil {
		return 0, false
	}
	script := self + ".script"
	raw, err := os.ReadFile(script)
	if err != nil {
		return 0, false
	}
	first, _, _ := strings.Cut(string(raw), "\n")
	command := exec.Command(strings.TrimPrefix(first, "#!"), append([]string{filepath.ToSlash(script)}, os.Args[1:]...)...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := command.Run(); err != nil && command.ProcessState == nil {
		fmt.Fprintln(os.Stderr, err)
		return 126, true
	}
	return command.ProcessState.ExitCode(), true
}

// fixtureEnded reports whether the fakeProgram that holds the file at path open
// has ended. Elsewhere it removes the file when asked to stop; Windows only
// ends a program, and removes no file that a running one holds.
func fixtureEnded(path string) bool {
	if runtime.GOOS == "windows" {
		return os.Remove(path) == nil
	}
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// fixturePython returns a working Python 3 for the scripts of fakeProgram.
// Windows puts a "python3" on PATH that only opens the Store.
func fixturePython(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if output, err := exec.Command(path, "--version").Output(); err == nil && strings.HasPrefix(string(output), "Python 3") {
			return path
		}
	}
	t.Skip("Python is not installed")
	return ""
}

func runFakeCLI(behavior string, args []string) int {
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		key = "none"
	}
	switch {
	case len(args) > 0 && args[0] == "--version":
		fmt.Println("1.19.6")
		return 0
	case behavior == "hang":
		time.Sleep(30 * time.Second)
		return 0
	case behavior == "opencode-refused":
		config, _ := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "opencode.json"))
		fmt.Fprintf(os.Stderr, "\033[91mError: \033[0mIncorrect API key: env=%s data=%s %s\n", key, os.Getenv("XDG_DATA_HOME"), config)
	case behavior == "pi-refused":
		models, _ := os.ReadFile(filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "models.json"))
		fmt.Fprintf(os.Stderr, "401: shell=%s %s\n", key, models)
	}
	return 1
}

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "fake-cli" {
		os.Exit(runFakeCLI(os.Args[2], os.Args[3:]))
	}
	if behavior, err := os.ReadFile(os.Args[0] + ".fake"); err == nil {
		os.Exit(runFakeCLI(string(behavior), os.Args[1:]))
	}
	if code, ok := runFakeProgram(); ok {
		os.Exit(code)
	}
	switch os.Getenv("HEARTH_TEST_TASK") {
	case "tree":
		// A command that runs its work through a shell, as npm does.
		command := exec.Command("/bin/sh", "-c", `"$0"; exit 0`, os.Args[0])
		command.Env = append(os.Environ(), "HEARTH_TEST_TASK=leaf")
		_ = command.Run()
		os.Exit(0)
	case "leaf":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if os.Getenv("HEARTH_TEST_SERVICE") == "1" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(2)
		}
		// A leaked fixture leaves on its own.
		time.Sleep(time.Minute)
		_ = listener.Close()
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == AgentHookMode {
		RunAgentHook(os.Args[2])
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == BrowserBridgeMode {
		if err := RunBrowserBridge(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == TerminalAgentMode {
		if err := RunTerminalAgent(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("HEARTH_CODEX_PROBE_FIXTURE") == "1" && len(os.Args) > 1 {
		mode := os.Getenv("PROBE_MODE")
		switch os.Args[1] {
		case "--version":
			if mode == "version-failure" {
				fmt.Fprint(os.Stderr, "version unavailable")
				os.Exit(7)
			}
			version := "codex-cli 0.145.0"
			if mode == "outdated" {
				version = "codex-cli 0.144.6"
			}
			if _, err := fmt.Fprint(os.Stdout, version); err != nil {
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
	// The tests' sessions are not the user's: keep their locks and server notes
	// out of the folders the installed Hearth uses. Both create theirs on use.
	shared := filepath.Join(os.TempDir(), fmt.Sprintf("hearth-runtime-test-%d", os.Getpid()))
	chatWriterDir = func() (string, error) { return filepath.Join(shared, "chat-writers"), nil }
	keptServerDir = func() string { return filepath.Join(shared, "kept-servers") }
	code := m.Run()
	_ = os.RemoveAll(shared)
	os.Exit(code)
}

// Actual version/app-server processes must produce the original readiness
// distinctions and login fallback; Registry may only execute verified models.
func TestCodexProbeComposesRealCommandAndRPC(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows native Codex resolver remains pending")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"ready", "fallback", "incompatible", "outdated", "version-failure"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			raw, _ := json.Marshal(map[string]any{"instanceId": "native-codex", "kind": "codex", "displayName": "Native Codex", "enabled": true, "binaryPath": binary, "homePath": root, "environmentVariables": []map[string]string{{"name": "HEARTH_CODEX_PROBE_FIXTURE", "value": "1"}, {"name": "PROBE_MODE", "value": mode}}})
			config, err := c.ParseProviderInstanceConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			adapter, err := NewCodexProbe(*config, root, root, func() map[string]string {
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
				if snapshot.Status != "ready" || !snapshot.Installed || len(snapshot.Models) != 1 || *snapshot.DefaultRuntimeMode != "codex-auto-review" {
					t.Fatal("live Codex probe lost capabilities or identity", snapshot)
				}
			case "fallback":
				if snapshot.Status != "unauthenticated" || !snapshot.Installed || snapshot.Auth.LoginCommand != "codex login" || len(snapshot.Models) != 1 {
					t.Fatal("login-status fallback lost discovery evidence", snapshot)
				}
			case "incompatible":
				if snapshot.Status != "incompatible" || !snapshot.Installed || snapshot.NeededVersion != nil || len(snapshot.Models) != 0 {
					t.Fatal("installed incompatible CLI reported missing/ready", snapshot)
				}
			case "outdated":
				// This version starts, but an edited message keeps the replies it replaces.
				if snapshot.Status != "incompatible" || snapshot.Version == nil || snapshot.NeededVersion == nil || *snapshot.NeededVersion != "0.145.0" {
					t.Fatal("a Codex that cannot fork at a message was accepted", snapshot)
				}
			case "version-failure":
				if snapshot.Status != "unavailable" || snapshot.Installed || snapshot.Message == nil {
					t.Fatal("failed version check reported installation", snapshot)
				}
			}
		})
	}
}

// A Provider is usable or not by the version its CLI prints, which can come with
// its name. Read wrongly, a working CLI is refused, or one that loses replies is
// used. A CLI whose version is unknown is not refused.
func TestProviderVersionDecidesWhatItCanDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ kind, printed, status, needed string }{
		{"codex", "codex-cli 0.144.6", "incompatible", "0.145.0"},
		{"codex", "codex-cli 0.145.0-alpha.2", "ready", ""},
		{"claude", "2.1.196 (Claude Code)", "incompatible", "2.1.197"},
		{"claude", "2.1.333 (Claude Code)", "ready", "2.1.334"},
		{"claude", "2.1.348 (Claude Code)", "ready", ""},
		{"pi", "0.80.3", "ready", "0.80.4"},
		{"pi", "1.10.0", "ready", ""},
		{"opencode", "1.1.65", "ready", ""},
		{"codex", "codex-cli dev", "ready", ""},
		{"codex", "codex-cli 0.0.0", "ready", ""}, // Built from source.
	} {
		snapshot := c.ProviderSnapshot{Kind: test.kind, Version: &test.printed, Status: "ready"}
		usable, needed := checkProviderVersion(&snapshot), ""
		if snapshot.NeededVersion != nil {
			needed = *snapshot.NeededVersion
		}
		if snapshot.Status != test.status || needed != test.needed || usable != (test.status == "ready") {
			t.Errorf("%s: %s %q", test.printed, snapshot.Status, needed)
		}
	}
}

// Pi offers the models of the model providers its account signed in to, and
// Codex is ready when its account is signed in, so both are read as the
// account new work starts on.
func TestProviderIsReadAsItsDefaultAccount(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("test fixture uses POSIX shell")
	}
	for kind, variable := range map[string]string{"pi": "PI_CODING_AGENT_DIR", "codex": "CODEX_HOME"} {
		root := t.TempDir()
		binary, seen, account := filepath.Join(root, kind), filepath.Join(root, "seen"), filepath.Join(root, "account")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf %s \"$"+variable+"\" > '"+seen+"'\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		config := c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: true, BinaryPath: binary, LaunchArgs: []string{}}
		environment := func() map[string]string { return map[string]string{"PATH": "/usr/bin:/bin"} }
		overrides := func() (map[string]*string, error) { return map[string]*string{variable: &account}, nil }
		adapter, err := NewCatalogProbe(config, root, root, environment, overrides)
		if kind == "codex" {
			adapter, err = NewCodexProbe(config, root, root, environment, overrides)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := adapter.Probe(t.Context()); err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile(seen); string(raw) != account {
			t.Fatalf("%s was read in %q", kind, raw)
		}
	}
}
