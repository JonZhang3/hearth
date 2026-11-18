package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestProviderSettingsRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-provider-settings-child" {
		return
	}
	storage, err := r.OpenSQLiteStorage(os.Args[len(os.Args)-2])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	view := r.ProviderSelectionView{{InstanceID: "chosen", Enabled: true, Snapshot: &c.ProviderSnapshot{Models: []c.ProviderModel{{ID: "supported", Availability: "available", ReasoningEfforts: []string{"high"}}}}}}
	service := r.NewProviderSettingsService(storage, r.ProviderSettingsEffects{
		KnownSelection:     view.KnownSelection,
		RefreshMaintenance: func() error { return nil },
		EnsureAgentBridge:  func(context.Context) error { return nil },
		SetManagedHooksEnabled: func(_ context.Context, enabled bool) error {
			if !enabled {
				return &c.RuntimeError{Code: "HOOKS_FAILED", Message: "Controlled hook failure"}
			}
			return nil
		},
		SuspendAgentStatusUpdates: func() {},
	}, &r.KeyedOperationQueue{})

	operations := r.NewProviderMaintenanceOperations(func(id string) (*c.ProviderInstanceConfig, error) {
		configs, err := storage.ListProviders()
		if err != nil {
			return nil, err
		}
		for _, config := range configs {
			if config.InstanceID == id {
				return &config, nil
			}
		}
		return nil, nil
	}, func(c.ProviderInstanceConfig) (*r.ProviderMaintenanceCommand, error) { return nil, nil }, nil)
	probes := r.NewProviderProbeTasks(0, func(string) *c.ProviderSnapshot { return nil }, func(_ *r.ProviderProbeAdapter, _ uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		return snapshot, nil
	})
	record := func(suffix, id string) error {
		file, err := os.OpenFile(os.Args[len(os.Args)-2]+suffix, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		_, err = file.WriteString(id + "\n")
		return err
	}
	maintenance := r.NewProviderMaintenanceService(operations, probes, r.ProviderMaintenanceExecutionEffects{
		RunCommand: func(_ r.ProviderMaintenanceCommand, config c.ProviderInstanceConfig, _ r.ProviderMaintenanceCommandOptions) (r.ProviderMaintenanceOutput, error) {
			if err := record(".executed", config.InstanceID); err != nil {
				return r.ProviderMaintenanceOutput{}, err
			}
			if config.InstanceID == "failed" {
				return r.ProviderMaintenanceOutput{Stderr: "controlled installer failure"}, errors.New("exit 1")
			}
			return r.ProviderMaintenanceOutput{Stdout: "controlled installation finished"}, nil
		},
		RunInstaller: func(r.ProviderMaintenanceCommand, c.ProviderInstanceConfig) (r.ProviderMaintenanceOutput, error) {
			return r.ProviderMaintenanceOutput{}, errors.New("unexpected script")
		},
		Invalidate: func(string) {},
	}, r.ProviderMaintenanceLifecycle{
		Refresh: func(id string) ([]c.ProviderSnapshot, error) {
			if err := record(".refreshed", id); err != nil {
				return nil, err
			}
			status := "error"
			if id == "missing-cli" {
				status = "unavailable"
			}
			return []c.ProviderSnapshot{{InstanceID: id, Kind: "codex", Status: status, Installed: false}}, nil
		},
		GetApplicationSettings: storage.GetProviderApplicationSettings,
		RefreshMaintenance:     func(id string) error { return record(".maintenance", id) },
	})
	backgroundPolicy := r.NewProviderBackgroundPolicy(nil)
	background := r.NewProviderBackgroundService(backgroundPolicy, func() bool { return false }, func(c.ProviderBackgroundActivity) error {
		return errors.New("usage owner must not be started by activity")
	})
	configuration := r.NewProviderConfigurationService(storage, &inactiveConfigurationFixture{storage: storage})
	err = r.ServeContext(context.Background(), os.Stdin, os.Stdout, func(ctx context.Context, request c.Request) (any, error) {
		if request.Method == "provider.backgroundActivity.report" || request.Method == "provider.hostPower.update" {
			return background.Handle(ctx, request)
		}
		if request.Method == "test.background.shouldRefresh" {
			return backgroundPolicy.ShouldRefresh(), nil
		}
		if request.Method == "provider.update" || request.Method == "provider.delete" {
			return configuration.Handle(ctx, request)
		}
		if request.Method == "provider.maintenance.prepare" || request.Method == "provider.maintenance.execute" {
			return maintenance.Handle(ctx, request)
		}
		if request.Method != "provider.list" {
			return service.Handle(ctx, request)
		}
		if _, err := c.ParseProviderListRequest(request.Params); err != nil {
			return nil, err
		}
		configs, err := storage.ListProviders()
		if err != nil {
			return nil, err
		}
		return r.ProviderSettingsList(configs, nil, "en-US", nil, func(c.ProviderInstanceConfig, *string) (c.ProviderMaintenanceInfo, error) {
			return c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
		})
	})
	_ = storage.Close()
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Settings edits must survive a real Runtime process restart. Unknown models and
// invalid patches cannot overwrite choices; post-save hook errors remain visible
// while a subsequent read reports the actual already-persisted preference.
func TestProviderApplicationSettingsRPCPersistenceAndFailure(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "settings.sqlite")
	start := func() *Client {
		client, err := Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	client := start()
	defer func() { client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	initial, err := client.GetProviderApplicationSettings(ctx)
	if err != nil || !initial.AgentStatusHooksEnabled {
		t.Fatal(initial, err)
	}
	patch := c.ProviderApplicationSettingsPatch{"defaultChatModel": json.RawMessage(`{"instanceId":"chosen","model":"supported","options":{"reasoningEffort":"high"}}`), "commitMessagePrompt": json.RawMessage(`"  custom instructions  "`)}
	saved, err := client.UpdateProviderApplicationSettings(ctx, patch)
	if err != nil || saved.DefaultChatModel == nil || saved.DefaultChatModel.Model != "supported" || saved.CommitMessagePrompt != "custom instructions" {
		t.Fatal(saved, err)
	}
	_, err = client.UpdateProviderApplicationSettings(ctx, c.ProviderApplicationSettingsPatch{"defaultChatModel": json.RawMessage(`{"instanceId":"chosen","model":"missing"}`)})
	var runtimeErr *c.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Code != "MODEL_NOT_FOUND" {
		t.Fatal("unknown model failure lost across process", err)
	}
	if _, err = client.UpdateProviderApplicationSettings(ctx, c.ProviderApplicationSettingsPatch{"disabledPluginIds": json.RawMessage(`[]`)}); err == nil {
		t.Fatal("invalid patch bypassed plugin owner")
	}
	_, err = client.UpdateProviderApplicationSettings(ctx, c.ProviderApplicationSettingsPatch{"agentStatusHooksEnabled": json.RawMessage(`false`)})
	runtimeErr = nil
	if !errors.As(err, &runtimeErr) || runtimeErr.Code != "HOOKS_FAILED" {
		t.Fatal("hook failure reported success", err)
	}
	client.Close()
	client = start()
	restored, err := client.GetProviderApplicationSettings(ctx)
	if err != nil || restored.AgentStatusHooksEnabled || restored.DefaultChatModel == nil || restored.DefaultChatModel.Model != "supported" || restored.CommitMessagePrompt != "custom instructions" {
		t.Fatal("restart lost actual committed settings", restored, err)
	}
	cleared, err := client.UpdateProviderApplicationSettings(ctx, c.ProviderApplicationSettingsPatch{"defaultChatModel": json.RawMessage(`null`)})
	if err != nil || cleared.DefaultChatModel != nil || cleared.CommitMessagePrompt != "custom instructions" {
		t.Fatal("explicit clear reset unrelated settings", cleared, err)
	}
}

// A settings read must retain every persisted account and binding in Runtime
// order without exposing resolved secrets or authorizing disabled accounts.
func TestProviderListRPCPreservesPersistedAccountBoundary(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native ICU ordering is currently macOS-only")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "provider-list.sqlite")
	storage, err := r.OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	t.Setenv("PRIVATE_PROVIDER_KEY", "secret-never-for-ui")
	for _, raw := range []string{
		`{"instanceId":"a-custom","kind":"codex","displayName":"Custom","enabled":false,"binaryPath":"codex","environmentVariables":{"API_KEY":"PRIVATE_PROVIDER_KEY"}}`,
		`{"instanceId":"pi","kind":"pi","displayName":"Pi","enabled":false,"binaryPath":"pi"}`,
	} {
		config, err := c.ParseProviderInstanceConfig([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
	}
	_ = storage.Close()
	client, err := Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := client.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Config.InstanceID != "pi" || entries[1].Config.InstanceID != "a-custom" {
		t.Fatal("persisted account order lost", entries)
	}
	for _, entry := range entries {
		if entry.Snapshot != nil || entry.TerminalLaunchable {
			t.Fatal("disabled account became launchable", entry)
		}
	}
	bindings := entries[1].Config.EnvironmentBindings
	if len(bindings) != 1 || bindings[0].SourceName != "PRIVATE_PROVIDER_KEY" {
		t.Fatal("binding ownership lost", bindings)
	}
	if !entries[0].IsDefault || entries[1].IsDefault {
		t.Fatal("custom account acquired default ownership")
	}
	var reply json.RawMessage
	if err = client.Request(ctx, "provider.list", nil, &reply); err == nil {
		t.Fatal("null list request was accepted")
	}
}

// A real Runtime process must preserve one-shot confirmation and reconcile failed
// installers; only confirmed unavailability turns successful installation into failure.
func TestProviderMaintenanceRPCConfirmationAndReconciliation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "maintenance.sqlite")
	storage, err := r.OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"installed", "failed", "missing-cli"} {
		raw, _ := json.Marshal(map[string]any{"instanceId": id, "kind": "codex", "displayName": id, "binaryPath": "codex", "enabled": true})
		config, err := c.ParseProviderInstanceConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
	}
	_ = storage.Close()
	client, err := Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prepare := func(id string) *c.ProviderMaintenancePreview {
		t.Helper()
		v, err := client.PrepareProviderMaintenance(ctx, c.ProviderMaintenancePrepareInput{InstanceID: id, Action: "install", MethodID: "install-npm-global"})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	checkCode := func(err error, want string) {
		t.Helper()
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("wanted %s got %v", want, err)
		}
	}
	preview := prepare("installed")
	if _, err = os.Stat(path + ".executed"); !os.IsNotExist(err) {
		t.Fatal("preview executed a command", err)
	}
	result, err := client.ExecuteProviderMaintenance(ctx, preview.ResolutionID)
	if err != nil || result.InstanceID != "installed" {
		t.Fatal("probe timeout misreported successful install", result, err)
	}
	_, err = client.ExecuteProviderMaintenance(ctx, preview.ResolutionID)
	checkCode(err, "PROVIDER_MAINTENANCE_EXPIRED")
	for _, id := range []string{"failed", "missing-cli"} {
		preview = prepare(id)
		_, err = client.ExecuteProviderMaintenance(ctx, preview.ResolutionID)
		checkCode(err, "PROVIDER_MAINTENANCE_FAILED")
	}
	executed, err := os.ReadFile(path + ".executed")
	if err != nil {
		t.Fatal(err)
	}
	refreshed, err := os.ReadFile(path + ".refreshed")
	if err != nil {
		t.Fatal(err)
	}
	if string(executed) != "installed\nfailed\nmissing-cli\n" || string(refreshed) != string(executed) {
		t.Fatal("replay executed twice or failure skipped reconciliation", string(executed), string(refreshed))
	}
	maintenance, err := os.ReadFile(path + ".maintenance")
	if err != nil || strings.TrimSpace(string(maintenance)) != "installed" {
		t.Fatal("failed maintenance ran success-only refresh", string(maintenance), err)
	}
}

// This child fixture has no active adapters, MCP sessions or accounts. Enabling
// an adapter is explicitly rejected rather than simulating real readiness.
type inactiveConfigurationFixture struct{ storage *r.SQLiteStorage }

func (f *inactiveConfigurationFixture) HasAdapter(string) bool { return false }
func (f *inactiveConfigurationFixture) UpdateAdapterPresentation(c.ProviderInstanceConfig) error {
	return errors.New("no active adapter")
}
func (f *inactiveConfigurationFixture) RequireSettingsEntry(id string) (*c.ProviderSettingsEntry, error) {
	configs, err := f.storage.ListProviders()
	if err != nil {
		return nil, err
	}
	for _, config := range configs {
		if config.InstanceID == id {
			return r.ProviderSettingsEntryProjection(config, r.ProviderSelectionEntry{InstanceID: id, Enabled: config.Enabled}, nil, func(c.ProviderInstanceConfig, *string) (c.ProviderMaintenanceInfo, error) {
				return c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
			})
		}
	}
	return nil, errors.New("missing fixture Provider")
}
func (f *inactiveConfigurationFixture) InvalidateProbe(string)       {}
func (f *inactiveConfigurationFixture) InvalidateMaintenance(string) {}
func (f *inactiveConfigurationFixture) DisposeAdapter(string) error {
	return errors.New("no active adapter")
}
func (f *inactiveConfigurationFixture) DisposeAccountAdapters(string) error { return nil }
func (f *inactiveConfigurationFixture) RemoveAdapterState(string)           {}
func (f *inactiveConfigurationFixture) AdvanceAdapterGeneration(string)     {}
func (f *inactiveConfigurationFixture) InstallAdapter(c.ProviderInstanceConfig) error {
	return errors.New("fixture cannot enable adapters")
}
func (f *inactiveConfigurationFixture) ReplaceUnavailableCommitSelection(string) error { return nil }
func (f *inactiveConfigurationFixture) DetachMCPProvider(string) error                 { return nil }
func (f *inactiveConfigurationFixture) RemoveAccounts(string) error                    { return nil }
func (f *inactiveConfigurationFixture) InstanceRemoved(string) error                   { return nil }
func (f *inactiveConfigurationFixture) FirstOperationalSelection() (*c.ModelSelection, error) {
	return nil, nil
}

// A settings mutation must reach the intended persisted instance across a real
// child-process boundary; deletion must retain its guard and reconciled result.
func TestProviderConfigurationRPCPersistenceAndDeleteGuard(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "configuration.sqlite")
	storage, err := r.OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom","kind":"codex","displayName":"Original","enabled":false,"binaryPath":"owned"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	start := func() *Client {
		t.Helper()
		client, err := Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	client := start()
	defer func() { client.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	patch, err := c.ParseProviderSettingsPatch([]byte(`{"instanceId":"custom","displayName":"Changed","binaryPath":"new-owned"}`))
	if err != nil {
		t.Fatal(err)
	}
	entry, err := client.UpdateProviderSettings(ctx, patch)
	if err != nil || entry == nil {
		t.Fatal(entry, err)
	}
	var runtimeErr *c.RuntimeError
	if _, err = client.DeleteProviderSettings(ctx, "codex"); !errors.As(err, &runtimeErr) || runtimeErr.Code != "PROVIDER_DEFAULT_DELETE" {
		t.Fatal("default delete guard lost", err)
	}
	client.Close()
	client = start()
	// Wait for the new child to finish initializing SQLite before independently
	// opening the same database to verify that the mutation survived restart.
	if _, err := client.ListProviders(ctx); err != nil {
		t.Fatal("restarted runtime did not become ready", err)
	}
	storage, err = r.OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	configs, err := storage.ListProviders()
	if err = errors.Join(err, storage.Close()); err != nil || len(configs) != 1 || configs[0].DisplayName != "Changed" || configs[0].BinaryPath != "new-owned" {
		t.Fatal("mutation lost across restart", configs, err)
	}
	result, err := client.DeleteProviderSettings(ctx, "custom")
	if err != nil || result == nil || !result.Removed || result.Settings == nil {
		t.Fatal("delete result lost", result, err)
	}
	result, err = client.DeleteProviderSettings(ctx, "custom")
	if err != nil || result.Removed {
		t.Fatal("absent custom deletion misreported", result, err)
	}
}

// Background notifications must carry their policy effect across the real child
// boundary. Disconnected host power must not queue stale state for a later child.
func TestProviderBackgroundRPCPolicyAndDisconnectedPower(t *testing.T) {
	connection := NewConnection()
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host := c.ProviderHostPowerState{Locked: true, ThermalState: "unknown"}
	if err := connection.UpdateProviderHostPower(ctx, host); err != nil {
		t.Fatal("disconnected power notification waited for Runtime", err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "background.sqlite")
	client, err := Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	eligible := func() bool {
		t.Helper()
		var value bool
		if err := client.Request(ctx, "test.background.shouldRefresh", struct{}{}, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	activity := c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 120000, ObservedAt: "2026-11-07T00:00:00Z"}
	if err = client.ReportProviderBackgroundActivity(ctx, activity); err != nil || !eligible() {
		t.Fatal("activity not received as policy lease", err)
	}
	if err = client.UpdateProviderHostPower(ctx, host); err != nil || eligible() {
		t.Fatal("locked host allowed periodic probes", err)
	}
	host.Locked = false
	if err = client.UpdateProviderHostPower(ctx, host); err != nil || !eligible() {
		t.Fatal("unlocked host lost existing lease", err)
	}
	activity.Visible = false
	if err = client.ReportProviderBackgroundActivity(ctx, activity); err != nil || eligible() {
		t.Fatal("hidden UI retained demand", err)
	}
	// Ready must replay the cached locked state even though the notification was
	// received while disconnected; reconnect must later use only the latest state.
	if err = connection.Ready(client); err != nil {
		t.Fatal(err)
	}
	activity.Visible = true
	if err = client.ReportProviderBackgroundActivity(ctx, activity); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for eligible() {
		if time.Now().After(deadline) {
			t.Fatal("first Runtime readiness lost cached lock state")
		}
		time.Sleep(time.Millisecond)
	}
	connection.Disconnect(client)
	client.Close()
	host.Locked = true
	if err = connection.UpdateProviderHostPower(ctx, host); err != nil {
		t.Fatal(err)
	}
	host.Locked = false
	if err = connection.UpdateProviderHostPower(ctx, host); err != nil {
		t.Fatal(err)
	}
	client, err = Start(executable, "-test.run=^TestProviderSettingsRuntimeChild$", "--", path, "runtime-provider-settings-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = connection.Ready(client); err != nil {
		t.Fatal(err)
	}
	if err = client.ReportProviderBackgroundActivity(ctx, activity); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(time.Second)
	for !eligible() {
		if time.Now().After(deadline) {
			t.Fatal("replacement Runtime inherited obsolete lock state")
		}
		time.Sleep(time.Millisecond)
	}
}

// A stale Runtime must not replace current model availability, and one consumer
// must not mutate another consumer's Provider snapshot.
func TestProviderEventsPreserveRuntimeAndSnapshotOwnership(t *testing.T) {
	owner := NewConnection()
	defer owner.Close()
	old, current := &Client{}, &Client{}
	owner.client = current
	event := c.ProviderChangedEvent{ProviderInstanceID: "chosen", Payload: c.ProviderChangedPayload{Snapshot: c.ProviderSnapshot{Models: []c.ProviderModel{{ID: "supported"}}}}}
	stopMutator := owner.OnProviderChanged(func(value c.ProviderChangedEvent) {
		value.Payload.Snapshot.Models[0].ID = "wrong-model"
	})
	var received []string
	stop := owner.OnProviderChanged(func(value c.ProviderChangedEvent) {
		received = append(received, value.Payload.Snapshot.Models[0].ID)
	})
	owner.notifyProviderChanged(old, event)
	owner.notifyProviderChanged(current, event)
	stopMutator()
	stop()
	owner.notifyProviderChanged(current, event)
	if len(received) != 1 || received[0] != "supported" || event.Payload.Snapshot.Models[0].ID != "supported" {
		t.Fatalf("Provider snapshot ownership lost: %v", received)
	}
	owner.OnProviderChanged(func(c.ProviderChangedEvent) { owner.Disconnect(current) })
	owner.OnProviderChanged(func(c.ProviderChangedEvent) { t.Fatal("disconnected Runtime delivered to a later listener") })
	owner.notifyProviderChanged(current, event)
	owner.Close()
	owner.notifyProviderChanged(current, event)
}

var _ app.WorkspaceProviderAPI = (*Connection)(nil)
var _ app.WorkspaceProviderAPI = (*Client)(nil)

func TestProviderHostRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "runtime-provider-host-child" {
		return
	}
	err := r.ServeContext(context.Background(), os.Stdin, os.Stdout, func(_ context.Context, request c.Request) (any, error) {
		raw, _ := json.Marshal(request)
		checked, err := c.ParseMigratedRelayRequest(raw)
		if err != nil {
			return nil, err
		}
		host, err := c.ParseExecutionHost(checked.Host)
		if err != nil {
			return nil, err
		}
		if checked.Method == "provider.list" {
			return []c.ProviderSettingsEntry{}, nil
		}
		id := "local"
		if host.Kind == "ssh" {
			id = *host.ConnectionProfileID
		}

		switch checked.Method {
		case "provider.accounts.add", "provider.accounts.reauthenticate", "provider.accounts.loginProgress", "provider.accounts.loginInput", "provider.accounts.cancelAdd":
			var input struct {
				ProviderInstanceID string `json:"providerInstanceId"`
				Value              string `json:"value"`
			}
			if err := json.Unmarshal(checked.Params, &input); err != nil {
				return nil, err
			}
			if input.ProviderInstanceID != id {
				return nil, errors.New("fixture login host mismatch")
			}
			switch checked.Method {
			case "provider.accounts.add", "provider.accounts.reauthenticate":
				return c.ProviderAccountLoginResult{Status: "completed", State: &c.ProviderAccountState{ProviderInstanceID: id, Provider: "codex", Accounts: []c.ProviderManagedAccountSummary{}, SystemDefault: c.ProviderSystemAccountSummary{AuthStatus: "unknown"}}}, nil
			case "provider.accounts.loginProgress":
				return c.ProviderAccountLoginProgress{Text: id, Active: true}, nil
			case "provider.accounts.cancelAdd":
				return c.ProviderAccountCancelResult{Cancelled: true}, nil
			default:
				if input.Value != id {
					return nil, errors.New("fixture input sent to wrong host")
				}
				return nil, nil
			}
		}

		if checked.Method == "provider.accounts.remove" {
			input, err := c.ParseProviderAccountTargetInput(checked.Params)
			if err != nil {
				return nil, err
			}
			if input.ProviderInstanceID != id {
				return nil, errors.New("fixture host/Provider mismatch")
			}
			return c.ProviderAccountState{ProviderInstanceID: id, Provider: "codex", Accounts: []c.ProviderManagedAccountSummary{}, SystemDefault: c.ProviderSystemAccountSummary{AuthStatus: "unknown"}}, nil
		}
		if checked.Method == "provider.accounts.select" {
			input, err := c.ParseProviderAccountSelectionInput(checked.Params)
			if err != nil {
				return nil, err
			}
			if input.ProviderInstanceID != id {
				return nil, errors.New("fixture host/Provider mismatch")
			}
			return c.ProviderAccountState{ProviderInstanceID: id, Provider: "codex", Accounts: []c.ProviderManagedAccountSummary{}, ActiveAccountID: input.AccountID, SystemDefault: c.ProviderSystemAccountSummary{AuthStatus: "unknown"}}, nil
		}
		if id == "malformed" {
			return json.RawMessage(`[{"providerInstanceId":"codex","provider":"codex","accounts":[],"activeAccountId":"not-a-uuid","systemDefault":{"authStatus":"unknown"}}]`), nil
		}
		// Extra data must be stripped by the same contract at the receiving boundary.
		value := []map[string]any{{"providerInstanceId": id, "provider": "codex", "accounts": []any{}, "activeAccountId": nil, "systemDefault": map[string]any{"authStatus": "unknown"}, "credential": "must-not-reach-state"}}
		return value, nil
	})
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Explicit host ownership must survive the real process boundary; a malformed
// account list cannot be treated as an empty or successful account selection.
func TestProviderHostRPCPreservesOwnership(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := Start(executable, "-test.run=^TestProviderHostRuntimeChild$", "--", "runtime-provider-host-child")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	owner := NewConnection()
	defer owner.Close()
	if err = owner.Ready(client); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, id := range []string{"remote-a", "remote-b"} {
		values, err := owner.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id})
		if err != nil || len(values) != 1 || values[0].ProviderInstanceID != id {
			t.Fatalf("host %s lost: %v %v", id, values, err)
		}
		raw, _ := json.Marshal(values)
		if strings.Contains(string(raw), "credential") {
			t.Fatal("unknown credential field reached UI DTO")
		}

		host := c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}
		input := c.ProviderAccountMutationInput{ProviderInstanceID: id}
		login, err := owner.AddHostProviderAccount(ctx, host, input)
		if err != nil || login.Status != "completed" || login.State.ProviderInstanceID != id {
			t.Fatal("remote login changed host", err)
		}
		login, err = owner.ReauthenticateHostProviderAccount(ctx, host, c.ProviderAccountTargetInput{ProviderInstanceID: id, AccountID: "12345678-1234-4234-8234-123456789abc"})
		if err != nil || login.State.ProviderInstanceID != id {
			t.Fatal("remote reauthentication changed host", err)
		}
		progress, err := owner.HostProviderAccountLoginProgress(ctx, host, input)
		if err != nil || progress.Text != id || !progress.Active {
			t.Fatal("remote login progress changed host", err)
		}
		if err := owner.SendHostProviderAccountLoginInput(ctx, host, c.ProviderAccountLoginInput{ProviderInstanceID: id, Value: id}); err != nil {
			t.Fatal(err)
		}
		cancelled, err := owner.CancelHostProviderAccountLogin(ctx, host, input)
		if err != nil || !cancelled.Cancelled {
			t.Fatal("remote cancellation lost", err)
		}
	}

	remoteID := "remote-a"
	selectedID := "12345678-1234-4234-8234-123456789abc"
	selectedState, err := owner.SelectHostProviderAccount(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remoteID}, c.ProviderAccountSelectionInput{ProviderInstanceID: remoteID, AccountID: &selectedID})
	if err != nil || selectedState.ActiveAccountID == nil || *selectedState.ActiveAccountID != selectedID {
		t.Fatal("host-scoped account selection lost", err)
	}
	selectedState, err = owner.SelectHostProviderAccount(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remoteID}, c.ProviderAccountSelectionInput{ProviderInstanceID: remoteID})
	if err != nil || selectedState.ActiveAccountID != nil {
		t.Fatal("explicit remote system selection lost", err)
	}

	removedState, err := owner.RemoveHostProviderAccount(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remoteID}, c.ProviderAccountTargetInput{ProviderInstanceID: remoteID, AccountID: selectedID})
	if err != nil || removedState.ProviderInstanceID != remoteID || removedState.ActiveAccountID != nil {
		t.Fatal("remote removal response lost", err)
	}
	if _, err = owner.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh"}); err == nil {
		t.Fatal("missing SSH owner accepted")
	}
	malformed := "malformed"
	if _, err = owner.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &malformed}); err == nil {
		t.Fatal("malformed account selection accepted")
	}
	values, err := owner.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "local"})
	if err != nil || len(values) != 1 || values[0].ProviderInstanceID != "local" {
		t.Fatalf("explicit local request failed: %v", err)
	}

	remote, binding := "workspace-host", "workspace-binding"
	workspace := c.Workspace{ID: "workspace", ProjectID: "project", BindingID: &binding}
	state := app.NewWorkspaceProviderState(ctx, owner, func() []c.ProjectWithWorkspaces {
		return []c.ProjectWithWorkspaces{{Project: c.Project{ID: "project"}, Workspaces: []c.Workspace{workspace}, HostBindings: &[]c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remote}}}}}
	})
	if err := state.Load(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	snapshot, accounts := state.Snapshot()
	if snapshot.WorkspaceEntries[workspace.ID] == nil || len(accounts[workspace.ID]) != 1 || accounts[workspace.ID][0].ProviderInstanceID != remote {
		t.Fatal("Workspace loader did not retain explicit remote account ownership")
	}
	entries, err := owner.ListHostProviders(ctx, c.ExecutionHost{Kind: "local"})
	if err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("empty Provider list lost: %v", err)
	}
}

func TestDurableAccountRuntimeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "durable-account-child" {
		return
	}
	root := os.Args[len(os.Args)-2]
	storage, err := r.OpenSQLiteStorage(filepath.Join(root, "accounts.sqlite"))
	if err != nil {
		os.Exit(2)
	}
	owner, err := r.NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, r.ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error {
			if _, err := os.Stat(filepath.Join(root, "fail-teardown")); err == nil {
				return errors.New("fixture teardown failed")
			}
			return nil
		},
		DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		os.Exit(3)
	}
	err = r.ServeContext(context.Background(), os.Stdin, os.Stdout, func(_ context.Context, request c.Request) (any, error) { return owner.Handle(request) })
	_ = storage.Close()
	if err != nil {
		os.Exit(4)
	}
	os.Exit(0)
}

// The typed client must exercise the real account mutation owner and durable
// storage across a process boundary, not merely decode fabricated RPC results.
func TestDurableAccountRPCSelectionAndRemoval(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "accounts.sqlite")
	storage, err := r.OpenSQLiteStorage(database)
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(root, "shared")
	if err := os.MkdirAll(shared, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"instanceId": "durable-account", "kind": "codex", "displayName": "Durable", "enabled": false, "binaryPath": "codex", "homePath": shared})
	config, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "isolated-login")
	script := `#!/bin/sh
printf '%s' '{"email":"rpc-login@example.com","account_id":"rpc-workspace"}' > "$CODEX_HOME/auth.json"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	config.BinaryPath = binary
	if err := storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-4234-8234-123456789abc"
	owned := filepath.Join(root, "managed", "codex", config.InstanceID, id, "auth")
	if err := os.MkdirAll(owned, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owned, ".hearth-managed-provider-account"), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	timestamp := "2026-11-07T00:00:00Z"
	if _, err := storage.SaveProviderAccount(r.StoredProviderAccount{Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: "managed@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}, AuthPath: owned}); err != nil {
		t.Fatal(err)
	}
	_ = storage.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Client {
		t.Helper()
		client, err := Start(executable, "-test.run=^TestDurableAccountRuntimeChild$", "--", root, "durable-account-child")
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := start()
	defer client.Close()
	mutation := c.ProviderAccountMutationInput{ProviderInstanceID: config.InstanceID}
	login, err := client.AddProviderAccount(ctx, mutation)
	if err != nil || login.Status != "completed" || login.State == nil || len(login.State.Accounts) != 2 {
		t.Fatal("native RPC login did not persist a new account", err)
	}
	var added string
	for _, account := range login.State.Accounts {
		if account.AccountID != id {
			added = account.AccountID
		}
	}
	progress, err := client.ProviderAccountLoginProgress(ctx, mutation)
	if err != nil || progress.Active || progress.Text != "" {
		t.Fatal("completed RPC login retained progress", err)
	}
	cancelled, err := client.CancelProviderAccountLogin(ctx, mutation)
	if err != nil || cancelled.Cancelled {
		t.Fatal("completed RPC login remained cancellable", err)
	}
	if err := client.SendProviderAccountLoginInput(ctx, c.ProviderAccountLoginInput{ProviderInstanceID: config.InstanceID, Value: "late"}); err == nil {
		t.Fatal("completed RPC login accepted input")
	}
	if _, err := client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: added}); err != nil {
		t.Fatal(err)
	}
	login, err = client.ReauthenticateProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id})
	if err != nil || login.Status != "completed" {
		t.Fatal("native RPC reauthentication failed", err)
	}
	state, err := client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: config.InstanceID, AccountID: &id})
	if err != nil || state.ActiveAccountID == nil || *state.ActiveAccountID != id {
		t.Fatal("durable RPC selection failed", err)
	}
	client.Close()
	check, err := r.OpenSQLiteStorage(database)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := check.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected == nil || *selected != id {
		t.Fatal("RPC selection did not persist", err)
	}
	_ = check.Close()
	client = start()
	defer client.Close()
	if err := os.WriteFile(filepath.Join(root, "fail-teardown"), []byte("fail"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id}); err == nil {
		t.Fatal("failed teardown reported successful deletion")
	}
	if _, err := os.Stat(owned); err != nil {
		t.Fatal("failed teardown removed account directory", err)
	}
	host := "unexpected-remote"
	if _, err := client.RemoveHostProviderAccount(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}, c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id}); err == nil {
		t.Fatal("unrouted remote deletion executed locally")
	}
	if err := os.Remove(filepath.Join(root, "fail-teardown")); err != nil {
		t.Fatal(err)
	}
	state, err = client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id})
	if err != nil || state.ActiveAccountID != nil || len(state.Accounts) != 0 {
		t.Fatal("durable RPC deletion failed", err)
	}
	client.Close()
	check, err = r.OpenSQLiteStorage(database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = check.Close() }()
	account, err := check.GetProviderAccount(id)
	if err != nil || account != nil {
		t.Fatal("deleted account returned after restart", err)
	}
	selected, err = check.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected != nil {
		t.Fatal("deleted account remained selected", err)
	}
	if _, err := os.Stat(owned); !os.IsNotExist(err) {
		t.Fatal("deleted account directory remains", err)
	}
}

func (f *inactiveConfigurationFixture) ForgetConfiguration(string) error { return nil }
