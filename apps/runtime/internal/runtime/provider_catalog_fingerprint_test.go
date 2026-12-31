package runtime

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Cache identity must follow execution configuration, not display
// preferences. A changed variable or executable cannot reuse old models.
func TestProviderCatalogFingerprintTracksExecutionConfig(t *testing.T) {
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"provider","environmentVariables":[{"name":"API_KEY","secret":"sealed-first"}]}`))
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
	for _, change := range []func(*c.ProviderInstanceConfig){
		func(v *c.ProviderInstanceConfig) { v.BinaryPath = "other" },
		func(v *c.ProviderInstanceConfig) { home := "/other-account"; v.HomePath = &home },
		func(v *c.ProviderInstanceConfig) { v.LaunchArgs = []string{"--other"} },
		func(v *c.ProviderInstanceConfig) {
			v.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "API_KEY", Secret: "sealed-second"}}
		},
		func(v *c.ProviderInstanceConfig) {
			v.EnvironmentVariables = append(v.EnvironmentVariables, c.ProviderEnvironmentVariable{Name: "BASE_URL", Value: "https://gateway"})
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
	invalid.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "A=B", Value: "x"}}
	if _, err := ProviderModelCatalogFingerprint(invalid); err == nil {
		t.Fatal("malformed variables admitted into cache identity")
	}
}

// Editing Provider settings must preserve Chat/Terminal launch ownership and
// reject fields belonging to another Provider before any configuration is saved.
func TestProviderConfigPatchPreservesLaunchAndVariableOwnership(t *testing.T) {
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"claude","displayName":"P","enabled":true,"binaryPath":"claude","homePath":"/old","launchArgs":["--flag=x"],"environmentVariables":[{"name":"TOKEN","secret":"sealed-old"},{"name":"GONE","value":"x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	patch, err := c.ParseProviderSettingsPatch([]byte(`{"instanceId":"p","homePath":null,"terminalLaunchArgs":[],"environmentVariables":[{"name":"TOKEN","sensitive":true},{"name":"BASE_URL","value":"https://gateway","sensitive":false}]}`))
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
	want := []c.ProviderEnvironmentVariable{{Name: "TOKEN", Secret: "sealed-old"}, {Name: "BASE_URL", Value: "https://gateway"}}
	if !slices.Equal(next.EnvironmentVariables, want) {
		t.Fatal("variable replacement lost", next.EnvironmentVariables)
	}
	if config.HomePath == nil || config.TerminalLaunchArgs != nil {
		t.Fatal("patch mutated stored source config")
	}
	for _, input := range []string{
		`{"instanceId":"p","launchArgs":["script.sh"]}`,
		`{"instanceId":"p","environmentVariables":[{"name":"NEW","sensitive":true}]}`,
	} {
		patch, err := c.ParseProviderSettingsPatch([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		_, err = ApplyProviderSettingsPatch(*config, patch)
		requireSSHCode(t, err, "INVALID_PROVIDER_CONFIG")
	}
	for _, input := range []string{
		`{"instanceId":"p","environmentVariables":[{"name":"A","value":"x","sensitive":false},{"name":"A","value":"y","sensitive":false}]}`,
	} {
		if patch, err := c.ParseProviderSettingsPatch([]byte(input)); err == nil {
			t.Fatal("Settings accepted", patch)
		}
	}
	patch, _ = c.ParseProviderSettingsPatch([]byte(`{"instanceId":"another","enabled":false}`))
	_, err = ApplyProviderSettingsPatch(*config, patch)
	requireSSHCode(t, err, "PROVIDER_NOT_FOUND")
}

// Settings receives variable names and plain values, never a sensitive value
// sealed or opened, nor a mutable alias of Runtime configuration.
func TestProviderSettingsProjectionPreservesUIBoundary(t *testing.T) {
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"provider","homePath":"/account","environmentVariables":[{"name":"TOKEN","secret":"sealed-not-for-ui"},{"name":"BASE_URL","value":"https://gateway"}]}`))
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
	if strings.Contains(string(raw), "sealed-not-for-ui") || strings.Contains(string(raw), "secret") {
		t.Fatal("a sealed value crossed the UI boundary")
	}
	want := []c.ProviderEnvironmentVariableView{{Name: "TOKEN", Sensitive: true}, {Name: "BASE_URL", Value: "https://gateway"}}
	if !slices.Equal(projected.EnvironmentVariables, want) {
		t.Fatal("UI lost the variables", projected.EnvironmentVariables)
	}
	if _, err = c.ParseProviderSettingsConfig(raw); err != nil {
		t.Fatal(err)
	}
	*projected.HomePath = "changed"
	projected.EnvironmentVariables[1].Value = "changed"
	if *config.HomePath != "/account" || config.EnvironmentVariables[1].Value != "https://gateway" {
		t.Fatal("UI mutated Runtime config")
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["environmentVariables"] = json.RawMessage(`[{"name":"TOKEN","secret":"hidden","sensitive":true}]`)
	contaminated, _ := json.Marshal(fields)
	if _, err = c.ParseProviderSettingsConfig(contaminated); err == nil {
		t.Fatal("UI accepted a sealed value")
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
	if !info.UpdateAvailable || len(info.Methods) != 1 {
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

// Every install button must lead to a command: each way offered for a missing
// Provider, of any kind, is one that preparing the installation accepts.
func TestEveryOfferedInstallationCanBePrepared(t *testing.T) {
	t.Parallel()
	for _, kind := range agentHookKinds {
		config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"` + kind + `","displayName":"P","enabled":true,"binaryPath":"missing"}`))
		if err != nil {
			t.Fatal(err)
		}
		info, err := ProviderMaintenanceInfoProjection(*config, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(info.Methods) == 0 {
			t.Errorf("%s cannot be installed", kind)
		}
		operations := NewProviderMaintenanceOperations(func(string) (*c.ProviderInstanceConfig, error) { return config, nil }, func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) { return nil, nil }, nil)
		for _, method := range info.Methods {
			if _, err := operations.Prepare(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "install", MethodID: method.ID}); err != nil {
				t.Errorf("%s offers %s, which fails: %v", kind, method.ID, err)
			}
		}
	}
}
