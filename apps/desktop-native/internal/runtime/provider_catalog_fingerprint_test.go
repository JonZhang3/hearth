package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Cache identity must follow execution configuration, not display preferences or
// resolved secret values. A changed binding or executable cannot reuse old models.
func TestProviderCatalogFingerprintTracksExecutionConfig(t *testing.T) {
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"provider","environmentVariables":{"API_KEY":"SOURCE_KEY"}}`))
	if err != nil {
		t.Fatal(err)
	}
	initial, err := ProviderModelCatalogFingerprint(*config)
	if err != nil {
		t.Fatal(err)
	}
	renamed := *config
	renamed.DisplayName = "Renamed"
	renamed.Enabled = false
	args := []string{"--terminal-only"}
	renamed.TerminalLaunchArgs = &args
	got, err := ProviderModelCatalogFingerprint(renamed)
	if err != nil || got != initial {
		t.Fatal("display/Terminal preferences invalidated Chat cache", err)
	}
	t.Setenv("SOURCE_KEY", "first-secret")
	first, err := ProviderModelCatalogFingerprint(*config)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOURCE_KEY", "second-secret")
	second, err := ProviderModelCatalogFingerprint(*config)
	if err != nil || first != second {
		t.Fatal("fingerprint resolved secret values", err)
	}
	for _, change := range []func(*c.ProviderInstanceConfig){
		func(v *c.ProviderInstanceConfig) { v.BinaryPath = "other" },
		func(v *c.ProviderInstanceConfig) { home := "/other-account"; v.HomePath = &home },
		func(v *c.ProviderInstanceConfig) { v.LaunchArgs = []string{"--other"} },
		func(v *c.ProviderInstanceConfig) {
			v.EnvironmentVariables = json.RawMessage(`{"API_KEY":"OTHER_SOURCE"}`)
		},
	} {
		changed := *config
		change(&changed)
		digest, err := ProviderModelCatalogFingerprint(changed)
		if err != nil || digest == initial {
			t.Fatal("execution config reused stale model cache", err)
		}
	}
	invalid := *config
	invalid.EnvironmentVariables = json.RawMessage(`{"API_KEY":null}`)
	if _, err := ProviderModelCatalogFingerprint(invalid); err == nil {
		t.Fatal("malformed bindings admitted into cache identity")
	}
}

// Editing Provider settings must preserve Chat/Terminal launch ownership and
// reject fields belonging to another Provider before any configuration is saved.
func TestProviderConfigPatchPreservesLaunchAndBindingOwnership(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"claude","displayName":"P","enabled":true,"binaryPath":"claude","homePath":"/old","launchArgs":["--flag=x"],"environmentVariables":{"TOKEN":"OLD_SOURCE"}}`))
	if err != nil {
		t.Fatal(err)
	}
	patch, err := c.ParseProviderSettingsPatch([]byte(`{"instanceId":"p","homePath":null,"terminalLaunchArgs":[],"environmentBindings":[{"targetName":"TOKEN","sourceName":"NEW_SOURCE"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	next, err := ApplyProviderSettingsPatch(*config, patch)
	if err != nil {
		t.Fatal(err)
	}
	if next.HomePath != nil || next.TerminalLaunchArgs == nil || len(*next.TerminalLaunchArgs) != 0 || len(next.LaunchArgs) != 1 || next.LaunchArgs[0] != "--flag=x" {
		t.Fatal("patch changed wrong launch owner", next)
	}
	var bindings map[string]string
	if err = json.Unmarshal(next.EnvironmentVariables, &bindings); err != nil || bindings["TOKEN"] != "NEW_SOURCE" {
		t.Fatal("binding replacement lost", bindings, err)
	}
	if config.HomePath == nil || config.TerminalLaunchArgs != nil {
		t.Fatal("patch mutated stored source config")
	}
	for _, input := range []string{
		`{"instanceId":"p","shadowHomePath":null}`,
		`{"instanceId":"p","launchArgs":["script.sh"]}`,
		`{"instanceId":"p","environmentBindings":[{"targetName":"A","sourceName":"X"},{"targetName":"A","sourceName":"Y"}]}`,
	} {
		patch, err := c.ParseProviderSettingsPatch([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		_, err = ApplyProviderSettingsPatch(*config, patch)
		requireSSHCode(t, err, "INVALID_PROVIDER_CONFIG")
	}
	patch, _ = c.ParseProviderSettingsPatch([]byte(`{"instanceId":"another","enabled":false}`))
	_, err = ApplyProviderSettingsPatch(*config, patch)
	requireSSHCode(t, err, "PROVIDER_NOT_FOUND")
}

// Settings UI receives binding names, never resolved environment secrets or a
// mutable alias of Runtime configuration. Hidden fields are rejected on decoding.
func TestProviderSettingsProjectionPreservesUIBoundary(t *testing.T) {
	t.Setenv("SOURCE_KEY", "private-value-not-for-ui")
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"provider","homePath":"/account","environmentVariables":{"TOKEN":"SOURCE_KEY"}}`))
	if err != nil {
		t.Fatal(err)
	}
	projected, err := ProviderSettingsProjection(*config)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["environmentVariables"]; exists || strings.Contains(string(raw), "private-value-not-for-ui") {
		t.Fatal("runtime environment crossed UI boundary")
	}
	if len(projected.EnvironmentBindings) != 1 || projected.EnvironmentBindings[0].SourceName != "SOURCE_KEY" {
		t.Fatal("UI lost editable binding identity")
	}
	if _, err = c.ParseProviderSettingsConfig(raw); err != nil {
		t.Fatal(err)
	}
	*projected.HomePath = "changed"
	projected.EnvironmentBindings[0].SourceName = "changed"
	if *config.HomePath != "/account" || strings.Contains(string(config.EnvironmentVariables), "changed") {
		t.Fatal("UI mutated Runtime config")
	}
	fields["environmentVariables"] = json.RawMessage(`{"TOKEN":"hidden"}`)
	contaminated, _ := json.Marshal(fields)
	if _, err = c.ParseProviderSettingsConfig(contaminated); err == nil {
		t.Fatal("UI accepted hidden runtime config field")
	}
}

// Settings must not offer execution for disabled or unverified instances, while
// retaining installed-version evidence for maintenance of disabled instances.
func TestProviderSettingsEntryPreservesDisabledMaintenanceAndReadiness(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"codex","kind":"codex","displayName":"Codex","enabled":false,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"codex","kind":"codex","displayName":"Codex","status":"unauthenticated","installed":true,"auth":{"status":"unauthenticated"},"version":"1.2","models":[],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	generation := uint64(1)
	state := ProviderSelectionEntry{InstanceID: "codex", Snapshot: snapshot, AdapterGeneration: &generation, SettledGeneration: &generation}
	maintenance := func(_ c.ProviderInstanceConfig, version *string) (c.ProviderMaintenanceInfo, error) {
		if version == nil || *version != "1.2" {
			t.Fatal("disabled provider lost maintenance version")
		}
		return c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
	}
	entry, err := ProviderSettingsEntryProjection(*config, state, nil, maintenance)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Snapshot != nil || entry.TerminalLaunchable || !entry.IsDefault {
		t.Fatal("disabled settings authorized execution", entry)
	}
	config.Enabled = true
	entry, err = ProviderSettingsEntryProjection(*config, state, nil, maintenance)
	if err != nil {
		t.Fatal(err)
	}
	if !entry.TerminalLaunchable || entry.Snapshot.Status != "unauthenticated" {
		t.Fatal("authentication terminal unavailable")
	}
	entry.Snapshot.Status = "ready"
	if snapshot.Status != "unauthenticated" {
		t.Fatal("settings consumer mutated registry snapshot")
	}
	state.Snapshot = nil
	checking := func(c.ProviderInstanceConfig) (*c.ProviderSnapshot, error) {
		value := *snapshot
		value.Status = "checking"
		return &value, nil
	}
	entry, err = ProviderSettingsEntryProjection(*config, state, checking, func(_ c.ProviderInstanceConfig, version *string) (c.ProviderMaintenanceInfo, error) {
		if version != nil {
			t.Fatal("synthetic snapshot became installed-version evidence")
		}
		return c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.TerminalLaunchable || entry.Snapshot.Status != "checking" {
		t.Fatal("synthetic checking authorized execution")
	}
	state.InstanceID = "other"
	if _, err = ProviderSettingsEntryProjection(*config, state, checking, maintenance); err == nil {
		t.Fatal("foreign instance state accepted")
	}
}

// Maintenance for a previous executable or installed version must not advertise
// an update against the replacement. Display-name changes do not change ownership.
func TestProviderMaintenanceRejectsForeignDiscovery(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := ProviderMaintenanceFingerprint(*config)
	if err != nil {
		t.Fatal(err)
	}
	current, latest := "1.2.3", "1.3.0"
	discovery := ProviderMaintenanceDiscoveryView{Fingerprint: fingerprint, CurrentVersion: &current, LatestVersion: &latest, Method: &c.ProviderMaintenanceMethod{ID: "update-official", Label: "npm", PackageManager: "npm", Actions: []string{"update"}, Direct: true}}
	read := func() *c.ProviderMaintenanceInfo {
		v, err := ProviderMaintenanceInfoProjection(*config, &current, &discovery, true)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	config.DisplayName = "Renamed"
	info := read()
	if !info.UpdateAvailable || !info.Checking || len(info.Methods) != 1 {
		t.Fatal("display rename discarded maintenance", info)
	}
	info.Methods[0].Actions[0] = "install"
	if discovery.Method.Actions[0] != "update" {
		t.Fatal("consumer mutated discovery command")
	}
	config.BinaryPath = "replacement"
	info = read()
	if info.UpdateAvailable || info.LatestVersion != nil || len(info.Methods) != 0 {
		t.Fatal("replacement inherited prior executable update", info)
	}
	config.BinaryPath = "codex"
	installed := "2.0"
	info, err = ProviderMaintenanceInfoProjection(*config, &installed, &discovery, false)
	if err != nil {
		t.Fatal(err)
	}
	if info.UpdateAvailable || len(info.Methods) != 0 {
		t.Fatal("installed-version change reused discovery", info)
	}
	info, err = ProviderMaintenanceInfoProjection(*config, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if info.UpdateAvailable || len(info.Methods) != 2 {
		t.Fatal("missing installation lost install choices", info)
	}
	for _, method := range info.Methods {
		if len(method.Actions) != 1 || method.Actions[0] != "install" {
			t.Fatal("missing installation offered update")
		}
	}
}

// Display/new-Terminal preferences must preserve live sessions; execution changes
// revoke old probes before disposal, and persisted edits survive disposal failure.
func TestProviderConfigurationMutationPreservesSessionOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom","kind":"codex","displayName":"P","enabled":true,"binaryPath":"old"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	lifecycle := &configurationLifecycleFixture{t: t, storage: storage, active: true, probeValid: true}
	service := NewProviderConfigurationService(storage, lifecycle)
	update := func(patch c.ProviderSettingsPatch) (any, error) {
		raw, err := json.Marshal(c.ProviderConfigurationUpdateParams{Patch: patch})
		if err != nil {
			return nil, err
		}
		return service.Handle(context.Background(), c.Request{Method: "provider.update", Params: raw})
	}
	patch := func(raw string) c.ProviderSettingsPatch {
		t.Helper()
		value, err := c.ParseProviderSettingsPatch([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if _, err = update(patch(`{"instanceId":"custom","displayName":"Renamed","terminalLaunchArgs":["--new-terminal"]}`)); err != nil {
		t.Fatal(err)
	}
	if !lifecycle.active || !lifecycle.probeValid || lifecycle.presented != "Renamed" {
		t.Fatal("presentation update interrupted existing session", lifecycle)
	}
	lifecycle.disposeError = errors.New("session shutdown failed")
	if _, err = update(patch(`{"instanceId":"custom","binaryPath":"replacement"}`)); !errors.Is(err, lifecycle.disposeError) {
		t.Fatal("disposal failure hidden", err)
	}
	configs, err := storage.ListProviders()
	if err != nil || len(configs) != 1 || configs[0].BinaryPath != "replacement" || !lifecycle.active || lifecycle.probeValid || !lifecycle.maintenanceInvalid {
		t.Fatal("edit rollback or old-probe ownership violation", configs, err)
	}
	lifecycle.disposeError = nil
	if _, err = update(patch(`{"instanceId":"custom","enabled":false}`)); err != nil {
		t.Fatal(err)
	}
	if lifecycle.active || !lifecycle.unavailableReplacement || lifecycle.generation == 0 {
		t.Fatal("disabled Provider retained execution ownership", lifecycle)
	}
	if _, err = update(patch(`{"instanceId":"custom","enabled":true}`)); err != nil {
		t.Fatal(err)
	}
	if !lifecycle.active || lifecycle.installedBinary != "replacement" {
		t.Fatal("reenabled Provider did not use persisted executable", lifecycle)
	}
}

// Default providers are never deletable. Custom disposal failure cannot delete
// config; successful deletion clears only default/commit selections, preserving
// the original title-model preference and using the operational fallback.
func TestProviderConfigurationDeletePreservesCleanupAndSelections(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom","kind":"codex","displayName":"P","enabled":true,"binaryPath":"old"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	lifecycle := &configurationLifecycleFixture{t: t, storage: storage, active: true, probeValid: true}
	service := NewProviderConfigurationService(storage, lifecycle)
	remove := func(id string) (*c.ProviderConfigurationDeleteResult, error) {
		raw, _ := json.Marshal(c.ProviderConfigurationDeleteParams{InstanceID: id})
		value, err := service.Handle(context.Background(), c.Request{Method: "provider.delete", Params: raw})
		if err != nil {
			return nil, err
		}
		wire, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return c.ParseProviderConfigurationDeleteResult(wire)
	}
	if _, err = service.Handle(context.Background(), c.Request{Method: "provider.delete", Params: json.RawMessage(`{"instanceId":null}`)}); err == nil || !lifecycle.probeValid {
		t.Fatal("malformed deletion reached lifecycle", err)
	}
	if _, err = remove("codex"); err == nil || !lifecycle.probeValid {
		t.Fatal("built-in deletion reached lifecycle", err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	selected := &c.ModelSelection{InstanceID: "custom", Model: "old-model"}
	settings.DefaultChatModel = selected
	settings.CommitMessageModel = selected
	settings.ChatTitleModel = selected
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	lifecycle.disposeError = errors.New("busy session")
	if _, err = remove("custom"); !errors.Is(err, lifecycle.disposeError) {
		t.Fatal("failed cleanup did not stop deletion", err)
	}
	configs, err := storage.ListProviders()
	if err != nil || len(configs) != 1 {
		t.Fatal("failed disposal erased config", configs, err)
	}
	lifecycle.disposeError = nil
	lifecycle.fallback = &c.ModelSelection{InstanceID: "other", Model: "available"}
	result, err := remove("custom")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Removed || lifecycle.active || !lifecycle.detached || !lifecycle.accountsRemoved || !lifecycle.removedNotice {
		t.Fatal("deleted without ownership cleanup", result, lifecycle)
	}
	if result.Settings.DefaultChatModel.InstanceID != "other" || result.Settings.CommitMessageModel.InstanceID != "other" || result.Settings.ChatTitleModel.InstanceID != "custom" {
		t.Fatal("wrong selection rewritten", result.Settings)
	}
	configs, err = storage.ListProviders()
	if err != nil || len(configs) != 0 {
		t.Fatal("configuration survived successful cleanup", configs, err)
	}
}

type configurationLifecycleFixture struct {
	t                                                                                                        *testing.T
	storage                                                                                                  *SQLiteStorage
	active, probeValid, maintenanceInvalid, unavailableReplacement, detached, accountsRemoved, removedNotice bool
	generation                                                                                               int
	presented, installedBinary                                                                               string
	disposeError                                                                                             error
	fallback                                                                                                 *c.ModelSelection
}

func (f *configurationLifecycleFixture) HasAdapter(string) bool { return f.active }
func (f *configurationLifecycleFixture) UpdateAdapterPresentation(config c.ProviderInstanceConfig) error {
	f.presented = config.DisplayName
	return nil
}
func (f *configurationLifecycleFixture) RequireSettingsEntry(string) (*c.ProviderSettingsEntry, error) {
	return &c.ProviderSettingsEntry{}, nil
}
func (f *configurationLifecycleFixture) InvalidateProbe(string)       { f.probeValid = false }
func (f *configurationLifecycleFixture) InvalidateMaintenance(string) { f.maintenanceInvalid = true }
func (f *configurationLifecycleFixture) DisposeAdapter(string) error {
	if f.probeValid {
		f.t.Error("session disposed before old probes revoked")
	}
	if f.disposeError != nil {
		return f.disposeError
	}
	f.active = false
	return nil
}
func (f *configurationLifecycleFixture) DisposeAccountAdapters(string) error { return nil }
func (f *configurationLifecycleFixture) RemoveAdapterState(string) {
	if f.active {
		f.t.Error("active session removed before disposal")
	}
}
func (f *configurationLifecycleFixture) AdvanceAdapterGeneration(string) { f.generation++ }
func (f *configurationLifecycleFixture) InstallAdapter(config c.ProviderInstanceConfig) error {
	f.active = true
	f.installedBinary = config.BinaryPath
	return nil
}
func (f *configurationLifecycleFixture) ReplaceUnavailableCommitSelection(string) error {
	f.unavailableReplacement = true
	return nil
}
func (f *configurationLifecycleFixture) DetachMCPProvider(string) error {
	f.detached = true
	return nil
}
func (f *configurationLifecycleFixture) RemoveAccounts(string) error {
	if !f.detached {
		f.t.Error("accounts removed before MCP detached")
	}
	f.accountsRemoved = true
	return nil
}
func (f *configurationLifecycleFixture) InstanceRemoved(string) error {
	configs, err := f.storage.ListProviders()
	if err != nil {
		return err
	}
	if len(configs) != 1 {
		f.t.Error("persistent config removed before instance cleanup")
	}
	f.removedNotice = true
	return nil
}
func (f *configurationLifecycleFixture) FirstOperationalSelection() (*c.ModelSelection, error) {
	return f.fallback, nil
}

func (f *configurationLifecycleFixture) ForgetConfiguration(string) error { return nil }

// Deletion must retain durable configuration/accounts when MCP teardown fails,
// then remove Registry identity before fallback after successful cleanup.
func TestProviderConfigurationRegistryDeletionOwnsAccountsAndState(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"custom-bound","kind":"codex","displayName":"Bound","enabled":false,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	state, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{*config}, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := NewProviderAccountRuntime(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-4234-8234-123456789abc"
	path := filepath.Join(root, "accounts", "codex", config.InstanceID, id, "auth")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	timestamp := "2026-11-07T00:00:00.000Z"
	if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: "bound@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}}); err != nil {
		t.Fatal(err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	selected := &c.ModelSelection{InstanceID: config.InstanceID, Model: "old"}
	settings.DefaultChatModel = selected
	settings.CommitMessageModel = selected
	settings.ChatTitleModel = selected
	if _, err := storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	failDetach := true
	effects := ProviderConfigurationAdapterEffects{
		HasAdapter: func(string) bool { return false }, UpdatePresentation: func(c.ProviderInstanceConfig) error { return nil }, DisposeAdapter: func(string) error { return nil }, DisposeAccountAdapters: func(string) error { return nil }, RemoveAdapter: func(string) {}, InvalidateMaintenance: func(string) {}, Install: func(c.ProviderInstanceConfig, uint64) error { return nil },
		DetachMCP: func(string) error {
			if failDetach {
				return errors.New("MCP still attached")
			}
			return nil
		},
		InstanceRemoved: func(instance string) error {
			stored, err := storage.GetProviderAccount(id)
			if err != nil {
				return err
			}
			if stored != nil {
				t.Error("instance notification preceded account cleanup")
			}
			configs, err := storage.ListProviders()
			if err != nil {
				return err
			}
			if len(configs) != 1 {
				t.Error("configuration deleted before instance notification")
			}
			return nil
		},
	}
	lifecycle, err := NewProviderConfigurationRegistryLifecycle(storage, state, accounts, effects)
	if err != nil {
		t.Fatal(err)
	}
	service := NewProviderConfigurationService(storage, lifecycle)
	if _, err := service.Delete(config.InstanceID); err == nil {
		t.Fatal("failed MCP disposal reported deletion")
	}
	retained, err := state.Config(config.InstanceID)
	if err != nil || retained == nil {
		t.Fatal("failed cleanup removed Registry identity", err)
	}
	stored, err := storage.GetProviderAccount(id)
	if err != nil || stored == nil {
		t.Fatal("failed cleanup removed credentials", err)
	}
	failDetach = false
	result, err := service.Delete(config.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Removed || result.Settings.DefaultChatModel != nil || result.Settings.CommitMessageModel != nil || result.Settings.ChatTitleModel == nil || result.Settings.ChatTitleModel.InstanceID != config.InstanceID {
		t.Fatal("deletion rewrote wrong selections")
	}
	retained, err = state.Config(config.InstanceID)
	if err != nil || retained != nil {
		t.Fatal("deleted Provider retained Registry identity", err)
	}
	view, err := state.Capture()
	if err != nil || len(view) != 0 {
		t.Fatal("deleted Provider remained eligible for selection", err)
	}
	stored, err = storage.GetProviderAccount(id)
	if err != nil || stored != nil {
		t.Fatal("deleted Provider retained account", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleted Provider retained managed credential directory", err)
	}
}
