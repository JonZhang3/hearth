package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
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
