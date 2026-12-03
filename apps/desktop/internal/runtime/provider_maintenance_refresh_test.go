package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Ancillary discovery failures cannot erase working update information or leave
// Settings stuck checking. A changed install must never inherit the old release.
func TestMaintenanceRefreshPreservesMatchingFailureFallback(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	current, latest := "1.0", "2.0"
	now := time.Unix(1000, 0)
	sourceFailure, releaseFailure := false, false
	var entered, release chan struct{}
	command := &ProviderMaintenanceCommand{ID: "update-official", Label: "npm", PackageManager: "npm", Actions: []string{"update"}, Command: "npm", Args: []string{"install", "--global", "@openai/codex"}, OwnershipKey: "owned", Direct: true}
	owner := NewProviderMaintenanceDiscovery(ProviderMaintenanceDiscoveryEffects{
		ResolveUpdateCommand: func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) {
			if entered != nil {
				close(entered)
				<-release
			}
			if sourceFailure {
				return nil, errors.New("source discovery failed")
			}
			return command, nil
		},
		LatestVersion: func(c.ProviderInstanceConfig, *ProviderMaintenanceCommand) (*string, error) {
			if releaseFailure {
				return nil, errors.New("release lookup failed")
			}
			return &latest, nil
		},
	}, func() time.Time { return now })
	refresh := func() {
		t.Helper()
		if err := owner.Refresh(*config, &current, true); err != nil {
			t.Fatal(err)
		}
	}
	read := func() *c.ProviderMaintenanceInfo {
		t.Helper()
		v, err := owner.Info(*config, &current)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	refresh()
	command.Actions[0] = "install"
	if info := read(); !info.UpdateAvailable || info.Methods[0].Actions[0] != "update" {
		t.Fatal("producer changed cached maintenance", info)
	}
	command.Actions[0] = "update"
	now = now.Add(2 * time.Hour)
	entered, release = make(chan struct{}), make(chan struct{})
	sourceFailure = true
	done := make(chan error, 1)
	go func() { done <- owner.Refresh(*config, &current, false) }()
	<-entered
	if info := read(); !info.Checking || !info.UpdateAvailable {
		t.Fatal("refresh hid expired matching info", info)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	entered, release = nil, nil
	if info := read(); info.Checking || !info.UpdateAvailable {
		t.Fatal("discovery failure erased status or checking stuck", info)
	}
	sourceFailure = false
	releaseFailure = true
	command.Label = "New source"
	refresh()
	if info := read(); !info.UpdateAvailable || info.LatestVersion == nil || *info.LatestVersion != "2.0" || info.Methods[0].Label != "New source" {
		t.Fatal("release failure did not retain matching version with new source", info)
	}
	config.BinaryPath = "replacement"
	refresh()
	if info := read(); info.UpdateAvailable || info.LatestVersion != nil {
		t.Fatal("replacement inherited unrelated cached release", info)
	}
	owner.Invalidate(config.InstanceID)
	if info := read(); len(info.Methods) != 0 || info.LatestVersion != nil {
		t.Fatal("invalidated discovery still offered maintenance", info)
	}
}

// Previewing maintenance must not accept arbitrary commands or bypass disabled
// instances/manual-only installation ownership; previews retain resolved argv.
func TestMaintenancePrepareRetainsAllowlistedCommand(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	command := &ProviderMaintenanceCommand{ID: "update-official", Label: "Managed", PackageManager: "native", Actions: []string{"update"}, Command: "/provider path/tool", Args: []string{"update", "argument with spaces"}, OwnershipKey: "native:p", Direct: true}
	owner := NewProviderMaintenanceOperations(func(id string) (*c.ProviderInstanceConfig, error) {
		if id != "p" {
			return nil, nil
		}
		return config, nil
	}, func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) { return command, nil }, nil)
	preview, err := owner.Prepare(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "update", MethodID: "update-official"})
	if err != nil {
		t.Fatal(err)
	}
	command.Args[1] = "changed after preview"
	owner.mu.Lock()
	record := owner.resolutions[preview.ResolutionID]
	owner.mu.Unlock()
	if record.command.Args[1] != "argument with spaces" || record.command.preview() != preview.CommandPreview {
		t.Fatal("confirmation no longer represents displayed command")
	}
	checkCode := func(input c.ProviderMaintenancePrepareInput, want string) {
		t.Helper()
		_, err := owner.Prepare(input)
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("wanted %s got %v", want, err)
		}
	}
	checkCode(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "install", MethodID: "arbitrary-shell"}, "INVALID_PROVIDER_MAINTENANCE")
	checkCode(c.ProviderMaintenancePrepareInput{InstanceID: "other", Action: "install", MethodID: "install-npm-global"}, "PROVIDER_NOT_FOUND")
	config.Enabled = false
	checkCode(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "install", MethodID: "install-npm-global"}, "PROVIDER_DISABLED")
	config.Enabled = true
	command.Direct = false
	checkCode(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "update", MethodID: "update-official"}, "PROVIDER_MAINTENANCE_MANUAL")
	if _, err = c.ParseProviderMaintenancePrepareInput([]byte(`{"instanceId":"p","action":"install","methodId":"install-npm-global","command":"injected"}`)); err == nil {
		t.Fatal("caller command crossed allowlist boundary")
	}
}

// One confirmation can start at most one operation, even under concurrent RPCs.
// Changed configuration/install ownership must fail before any process runs.
func TestMaintenanceExecuteConsumesConfirmationAndRevalidates(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	command := &ProviderMaintenanceCommand{ID: "update-official", Label: "Native", PackageManager: "native", Actions: []string{"update"}, Command: "codex", Args: []string{"update"}, OwnershipKey: "original", Direct: true}
	owner := NewProviderMaintenanceOperations(func(string) (*c.ProviderInstanceConfig, error) { return config, nil }, func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) { return command, nil }, func() time.Time { return now })
	prepare := func(action, method string) *c.ProviderMaintenancePreview {
		t.Helper()
		v, err := owner.Prepare(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: action, MethodID: method})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	entered, release := make(chan struct{}), make(chan struct{})
	invalidated := false
	effects := ProviderMaintenanceExecutionEffects{
		RunCommand: func(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig, options ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
			close(entered)
			<-release
			return ProviderMaintenanceOutput{Stdout: "completed"}, nil
		},
		RunInstaller: func(ProviderMaintenanceCommand, c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
			t.Error("unexpected installer")
			return ProviderMaintenanceOutput{}, nil
		},
		Invalidate: func(string) { invalidated = true },
	}
	preview := prepare("install", "install-npm-global")
	done := make(chan error, 1)
	go func() { _, err := owner.Execute(preview.ResolutionID, effects, nil); done <- err }()
	<-entered
	assertCode := func(err error, want string) {
		t.Helper()
		var failure *c.RuntimeError
		if !errors.As(err, &failure) || failure.Code != want {
			t.Fatalf("wanted %s got %v", want, err)
		}
	}
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_EXPIRED")
	close(release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if !invalidated {
		t.Fatal("successful maintenance retained stale discovery")
	}
	effects.RunCommand = func(ProviderMaintenanceCommand, c.ProviderInstanceConfig, ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
		t.Error("stale confirmation executed")
		return ProviderMaintenanceOutput{}, nil
	}
	preview = prepare("install", "install-npm-global")
	config.BinaryPath = "replacement"
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_STALE")
	config.BinaryPath = "codex"
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_EXPIRED")
	preview = prepare("update", "update-official")
	command.OwnershipKey = "changed-install"
	started := false
	_, err = owner.Execute(preview.ResolutionID, effects, func(string) error { started = true; return nil })
	assertCode(err, "PROVIDER_MAINTENANCE_STALE")
	if !started {
		t.Fatal("maintenance lifecycle did not start before source revalidation")
	}
	preview = prepare("install", "install-npm-global")
	now = now.Add(61 * time.Second)
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_EXPIRED")
	invalidated = false
	effects.RunCommand = func(ProviderMaintenanceCommand, c.ProviderInstanceConfig, ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
		return ProviderMaintenanceOutput{Stderr: "package manager failure"}, errors.New("process exited")
	}
	preview = prepare("install", "install-npm-global")
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_FAILED")
	var failure *c.RuntimeError
	errors.As(err, &failure)
	if failure.Message != "package manager failure" || !failure.Retryable || failure.Provider == nil || *failure.Provider != "codex" || invalidated {
		t.Fatal("execution failure lost diagnostics or invalidated discovery", failure)
	}
	_, err = owner.Execute(preview.ResolutionID, effects, nil)
	assertCode(err, "PROVIDER_MAINTENANCE_EXPIRED")
}

// A single batch approval covers every command even when an earlier update
// fails after the remaining confirmations would have expired.
func TestMaintenanceBatchExecutesEachApprovedUpdateOnce(t *testing.T) {
	t.Parallel()
	base, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"first","kind":"codex","displayName":"First","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	operations := NewProviderMaintenanceOperations(func(id string) (*c.ProviderInstanceConfig, error) {
		config := *base
		config.InstanceID, config.DisplayName = id, id
		return &config, nil
	}, func(config c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) {
		return &ProviderMaintenanceCommand{
			ID: "update-official", Label: "npm", PackageManager: "npm", Actions: []string{"update"},
			Command: "npm", Args: []string{"update", "--global", config.InstanceID}, OwnershipKey: config.InstanceID, Direct: true,
		}, nil
	}, func() time.Time { return now })
	var ran []string
	probes := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return nil }, func(_ *ProviderProbeAdapter, _ uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		return snapshot, nil
	})
	service := NewProviderMaintenanceService(operations, probes, ProviderMaintenanceExecutionEffects{
		RunCommand: func(command ProviderMaintenanceCommand, config c.ProviderInstanceConfig, _ ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
			ran = append(ran, command.preview())
			if config.InstanceID == "first" {
				now = now.Add(2 * time.Minute)
				return ProviderMaintenanceOutput{Stderr: "update failed"}, errors.New("process exited")
			}
			return ProviderMaintenanceOutput{}, nil
		},
		RunInstaller: func(ProviderMaintenanceCommand, c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
			t.Error("unexpected installer")
			return ProviderMaintenanceOutput{}, nil
		},
		Invalidate: func(string) {},
	}, ProviderMaintenanceLifecycle{
		Refresh:                func(string) ([]c.ProviderSnapshot, error) { return nil, nil },
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) { return &c.ProviderApplicationSettings{}, nil },
		RefreshMaintenance:     func(string) error { return nil },
	})
	var ids, approved []string
	for _, id := range []string{"first", "second"} {
		preview, err := operations.Prepare(c.ProviderMaintenancePrepareInput{InstanceID: id, Action: "update", MethodID: "update-official"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, preview.ResolutionID)
		approved = append(approved, preview.CommandPreview)
	}
	execute := func(ids []string) (any, error) {
		raw, err := json.Marshal(c.ProviderMaintenanceExecuteBatchParams{ResolutionIDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		return service.Handle(context.Background(), c.Request{Method: c.ProviderMaintenanceExecuteBatchMethod, Params: raw})
	}
	if _, err := execute([]string{ids[0], ids[0]}); err == nil || len(ran) != 0 {
		t.Fatal("duplicate confirmations allowed a command to run", err, ran)
	}
	if _, err := execute([]string{ids[0], "00000000-0000-4000-8000-000000000000"}); err == nil || len(ran) != 0 {
		t.Fatal("an unapproved command was admitted to the batch", err, ran)
	}
	value, err := execute(ids)
	if err != nil {
		t.Fatal(err)
	}
	outcomes := value.([]c.ProviderMaintenanceBatchOutcome)
	if len(outcomes) != 2 || outcomes[0].ResolutionID != ids[0] || outcomes[0].Error == nil ||
		outcomes[0].Error.Message != "update failed" || outcomes[1].ResolutionID != ids[1] || outcomes[1].Error != nil {
		t.Fatalf("batch lost individual outcomes: %+v", outcomes)
	}
	if !slices.Equal(ran, approved) {
		t.Fatalf("ran %v, approved %v", ran, approved)
	}
	if _, err := execute(ids); err == nil || len(ran) != len(approved) {
		t.Fatal("batch replay ran a command", err, ran)
	}
}

// An old readiness result cannot become authoritative after maintenance starts
// replacing CLI files; final reconciliation must own the next committed snapshot.
func TestMaintenanceServiceRevokesOldProbe(t *testing.T) {
	t.Parallel()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	commits := make(chan string, 3)
	probes := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return nil }, func(_ *ProviderProbeAdapter, _ uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		commits <- snapshot.Status
		return snapshot, nil
	})
	adapter := &ProviderProbeAdapter{InstanceID: "p", Checking: func() c.ProviderSnapshot { return c.ProviderSnapshot{InstanceID: "p", Status: "checking"} }, Probe: func(context.Context) (c.ProviderSnapshot, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return c.ProviderSnapshot{InstanceID: "p", Status: "ready", Installed: true}, nil
		}
		return c.ProviderSnapshot{InstanceID: "p", Kind: "codex", Status: "error", Installed: true}, nil
	}}
	probes.ReplaceAuthority("p", adapter)
	oldDone := make(chan struct{})
	go func() { _, _ = probes.Probe(context.Background(), adapter); close(oldDone) }()
	<-entered
	operations := NewProviderMaintenanceOperations(func(string) (*c.ProviderInstanceConfig, error) { return config, nil }, func(c.ProviderInstanceConfig) (*ProviderMaintenanceCommand, error) { return nil, nil }, nil)
	service := NewProviderMaintenanceService(operations, probes, ProviderMaintenanceExecutionEffects{
		RunCommand: func(ProviderMaintenanceCommand, c.ProviderInstanceConfig, ProviderMaintenanceCommandOptions) (ProviderMaintenanceOutput, error) {
			probes.mu.Lock()
			maintaining := probes.slot("p").maintaining
			probes.mu.Unlock()
			if !maintaining {
				t.Error("installer ran without maintenance lease")
			}
			close(release)
			<-oldDone
			return ProviderMaintenanceOutput{}, nil
		},
		RunInstaller: func(ProviderMaintenanceCommand, c.ProviderInstanceConfig) (ProviderMaintenanceOutput, error) {
			return ProviderMaintenanceOutput{}, errors.New("unexpected script")
		}, Invalidate: func(string) {},
	}, ProviderMaintenanceLifecycle{
		Refresh: func(string) ([]c.ProviderSnapshot, error) {
			snapshot, err := probes.Probe(context.Background(), adapter)
			return []c.ProviderSnapshot{snapshot}, err
		},
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) { return &c.ProviderApplicationSettings{}, nil }, RefreshMaintenance: func(string) error { return nil },
	})
	preview, err := operations.Prepare(c.ProviderMaintenancePrepareInput{InstanceID: "p", Action: "install", MethodID: "install-npm-global"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Execute(preview.ResolutionID); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-commits:
		if status != "error" {
			t.Fatal("old readiness committed after maintenance", status)
		}
	default:
		t.Fatal("final reconciliation did not commit")
	}
	select {
	case status := <-commits:
		t.Fatal("unexpected extra snapshot commit", status)
	default:
	}
	probes.mu.Lock()
	maintaining := probes.slot("p").maintaining
	probes.mu.Unlock()
	if maintaining {
		t.Fatal("finished maintenance retained lease")
	}
}

// The concrete maintenance runner must preserve explicit bindings/overrides and
// return process failure diagnostics without leaking unrelated startup secrets.
func TestMaintenanceCommandUsesOwnedEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows launch adapter remains pending")
	}
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex","environmentVariables":{"SELECTED_VALUE":"HEARTH_TEST_SELECTED"}}`))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HEARTH_TEST_SELECTED", "bound-value")
	t.Setenv("UNBOUND_VALUE", "private-other-account")
	command := ProviderMaintenanceCommand{Command: "/bin/sh", Args: []string{"-c", `printf '%s|%s' "$SELECTED_VALUE" "${UNBOUND_VALUE-unset}"; printf diagnostic >&2; exit 7`}}
	options := ProviderMaintenanceCommandOptions{Timeout: time.Second, MaxBuffer: 1024, WindowsHide: true}
	output, err := RunProviderMaintenanceCommand(command, *config, options)
	if err == nil || output.Stdout != "bound-value|unset" || output.Stderr != "diagnostic" {
		t.Fatal("concrete runner lost environment ownership or failure output", output, err)
	}
	command.Environment = json.RawMessage(`{"SELECTED_VALUE":"explicit"}`)
	output, err = RunProviderMaintenanceCommand(command, *config, options)
	if err == nil || output.Stdout != "explicit|unset" {
		t.Fatal("Runtime command override lost", output, err)
	}
}

// Discovery must preserve the installation owner: unknown/local Codex installs
// cannot be updated through an unrelated global package manager.
func TestUpdateDiscoveryPreservesInstallationOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows process adapter remains pending")
	}
	root, rootErr := filepath.EvalSymlinks(t.TempDir())
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	write := func(path, body string) string {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","enabled":true,"binaryPath":"codex"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"unknown/codex", "project/node_modules/tool/lib/node_modules/@openai/codex/bin/codex", "mise/installs/other/1/lib/node_modules/@openai/codex/bin/codex"} {
		config.BinaryPath = write(path, "#!/bin/sh\nexit 99\n")
		command, err := ResolveProviderUpdateCommand(*config, nil)
		if err != nil || command != nil {
			t.Fatalf("unowned install acquired updater: %s %+v %v", path, command, err)
		}
	}
	prefix := filepath.Join(root, "owned-node")
	config.BinaryPath = write("owned-node/lib/node_modules/@openai/codex/bin/codex", "#!/bin/sh\nexit 99\n")
	command, err := ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command == nil || command.PackageManager != "npm" || len(command.Args) < 4 || command.Args[3] != prefix {
		t.Fatalf("lost npm install prefix: %+v %v", command, err)
	}
	link := filepath.Join(root, ".bun/bin/codex")
	if err = os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(config.BinaryPath, link); err != nil {
		t.Fatal(err)
	}
	config.BinaryPath = link
	command, err = ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command == nil || command.OwnershipKey != "bun-global:codex" {
		t.Fatalf("selected Bun shim lost precedence: %+v %v", command, err)
	}
	config.BinaryPath = write("brew-owner/Caskroom/codex/1/bin/codex", "#!/bin/sh\nexit 99\n")
	bin := filepath.Join(root, "bin")
	brewPath := write("bin/brew", "#!/bin/sh\nprintf '%s' '"+filepath.Join(root, "different-brew")+"'\n")
	t.Setenv("PATH", bin)
	command, err = ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command != nil {
		t.Fatalf("different Homebrew accepted: %+v %v", command, err)
	}
	if err = os.WriteFile(brewPath, []byte("#!/bin/sh\nprintf '%s' '"+filepath.Join(root, "brew-owner")+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	command, err = ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command == nil || command.Command != brewPath || command.Homebrew == nil || command.Homebrew.Name != "codex" {
		t.Fatalf("matching Homebrew rejected: %+v %v", command, err)
	}
	config.Kind = "claude"
	config.BinaryPath = write("system/claude", "#!/bin/sh\nexit 99\n")
	write("bin/dpkg-query", "#!/bin/sh\nprintf 'claude-code: owned'\n")
	command, err = ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command == nil || command.Direct || command.ID != "update-manual" || command.PackageManager != "apt" {
		t.Fatalf("system package acquired direct updater: %+v %v", command, err)
	}
	home := filepath.Join(root, "claude-home")
	config.HomePath = &home
	write("claude-home/.claude/settings.json", `{"autoUpdatesChannel":"stable"}`)
	config.BinaryPath = write("node/lib/node_modules/@anthropic-ai/claude-code/bin/claude", "#!/bin/sh\nexit 99\n")
	command, err = ResolveProviderUpdateCommand(*config, nil)
	if err != nil || command == nil || command.ReleaseTag == nil || *command.ReleaseTag != "stable" || !strings.HasSuffix(command.Args[len(command.Args)-1], "@stable") {
		t.Fatalf("owned Claude release channel lost: %+v %v", command, err)
	}
}

// A release must come from its installation's channel. Failed or malformed
// discovery must not manufacture an executable installer candidate.
func TestMaintenanceReleaseOwnership(t *testing.T) {
	t.Parallel()
	address, body, status := "", `{"version":"v2.3.4"}`, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address = r.URL.EscapedPath()
		if r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != "Hearth" {
			t.Error("discovery request headers lost")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: maintenanceTestTransport{target: target, base: transport}}
	reader := providerVersionReader{client: client, timeout: time.Second}
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"p","kind":"claude","displayName":"P","enabled":true,"binaryPath":"claude"}`))
	if err != nil {
		t.Fatal(err)
	}
	tag := "stable"
	version, err := reader.latest(*config, &ProviderMaintenanceCommand{ReleaseTag: &tag})
	if err != nil || version == nil || *version != "2.3.4" || address != "/%40anthropic-ai%2Fclaude-code/stable" {
		t.Fatalf("wrong release channel %s %v %v", address, version, err)
	}
	body = `{"version":"9.8.7","versions":{"stable":"v3.2.1"}}`
	version, err = reader.latest(*config, &ProviderMaintenanceCommand{Homebrew: &ProviderMaintenanceHomebrew{Kind: "formula", Name: "owned"}})
	if err != nil || version == nil || *version != "3.2.1" || address != "/api/formula/owned.json" {
		t.Fatalf("wrong Homebrew source %s %v %v", address, version, err)
	}
	config.Kind = "pi"
	body = `{"version":"2.0.0-preview"}`
	version, err = reader.latest(*config, nil)
	if err != nil || version == nil || *version != "2.0.0-preview" || address != "/api/latest-version" {
		t.Fatalf("Pi release altered %s %v %v", address, version, err)
	}
	config.Kind = "opencode"
	for _, invalid := range []string{`null`, `{"version":"2.3.4-beta"}`, `{"version":123}`, `{"version":"prefix 2.3.4"}`, `{"version":"2.3.4"} trailing`} {
		body = invalid
		if version, err = reader.latest(*config, nil); err == nil || version != nil {
			t.Fatalf("invalid installer version accepted %s %v", invalid, version)
		}
	}
	body = `{"version":"v2.3.4"}`
	version, err = reader.latest(*config, nil)
	if err != nil || version == nil || *version != "2.3.4" {
		t.Fatal(version, err)
	}
	status = http.StatusServiceUnavailable
	if _, err = reader.latest(*config, nil); err == nil || err.Error() != "Version source returned HTTP 503." {
		t.Fatal("HTTP failure lost", err)
	}
	targetVersion := "1.2.3"
	address = ""
	version, err = reader.latest(*config, &ProviderMaintenanceCommand{TargetVersion: &targetVersion})
	if err != nil || version == nil || *version != targetVersion || address != "" {
		t.Fatal("fixed installer target unexpectedly rediscovered", version, err, address)
	}
	config.Kind = "claude"
	version, err = reader.latest(*config, &ProviderMaintenanceCommand{PackageManager: "apk"})
	if err != nil || version != nil {
		t.Fatal("unsupported APK release invented", version, err)
	}
}

type maintenanceTestTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (transport maintenanceTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	destination := *request.URL
	destination.Scheme = transport.target.Scheme
	destination.Host = transport.target.Host
	clone.URL = &destination
	return transport.base.RoundTrip(clone)
}

// A stalled response body must release the checking operation, not retain it
// indefinitely after receiving successful HTTP headers.
func TestMaintenanceVersionBodyTimeout(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	reader := providerVersionReader{client: server.Client(), timeout: 40 * time.Millisecond}
	if _, err := reader.fetch(server.URL); err == nil || err.Error() != "This operation was aborted" {
		t.Fatal("version body deadline lost", err)
	}
	// Host shutdown must cancel an owned read after headers without waiting for
	// the ordinary request deadline, and must not close a shared HTTP client.
	started := make(chan struct{})
	shutdownServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer shutdownServer.Close()
	client, stop := managedProviderMaintenanceClient(shutdownServer.Client())
	defer stop()
	result := make(chan error, 1)
	go func() {
		_, err := (providerVersionReader{client: client, timeout: time.Minute}).fetch(shutdownServer.URL)
		result <- err
	}()
	<-started
	stop()
	if err := <-result; err == nil {
		t.Fatal("host shutdown reported a stalled discovery as successful")
	}
}

// The composed native path must not run a preview, replay confirmation, leave
// stale readiness after failure, or publish discovery after background shutdown.
func TestMaintenanceCompositionExecutesOnlyConfirmedOwnedCLI(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows launch adapter remains pending")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "pi")
	marker := filepath.Join(root, "executed")
	writeCLI := func(fail bool) {
		t.Helper()
		body := "#!/bin/sh\n[ \"$1\" = update ] || exit 91\nprintf executed > '" + marker + "'\nprintf completed\n"
		if fail {
			body += "printf owned-failure >&2\nexit 7\n"
		}
		if err := os.WriteFile(binary, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeCLI(false)
	rawConfig, _ := json.Marshal(map[string]any{"instanceId": "p", "kind": "pi", "displayName": "P", "enabled": true, "binaryPath": binary})
	parsedConfig, parseErr := c.ParseProviderInstanceConfig(rawConfig)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	config := *parsedConfig
	disabled := config
	disabled.InstanceID = "disabled"
	disabled.Enabled = false
	version := "1.0.0"
	snapshot := c.ProviderSnapshot{InstanceID: "p", Kind: "pi", Installed: true, Status: "ready", Version: &version}
	var queries, published, refreshed atomic.Int32
	var stopped atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries.Add(1)
		_, _ = w.Write([]byte(`{"version":"2.0.0"}`))
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: maintenanceTestTransport{target: target, base: transport}}
	probes := NewProviderProbeTasks(time.Second, func(string) *c.ProviderSnapshot { return nil }, func(_ *ProviderProbeAdapter, _ uint64, s c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		return s, nil
	})
	var owner *ProviderMaintenance
	owner = NewProviderMaintenance(ProviderMaintenanceRegistry{
		GetConfig: func(id string) (*c.ProviderInstanceConfig, error) {
			if id == config.InstanceID {
				copy := config
				return &copy, nil
			}
			return nil, nil
		},
		ListConfigs: func() ([]c.ProviderInstanceConfig, error) { return []c.ProviderInstanceConfig{config, disabled}, nil },
		Snapshot: func(id string) *c.ProviderSnapshot {
			if id != "p" {
				t.Error("disabled Provider inspected")
			}
			copy := snapshot
			return &copy
		},
		BackgroundStopped: stopped.Load,
		PublishSnapshot: func(s c.ProviderSnapshot, cfg c.ProviderInstanceConfig) error {
			info, err := owner.Info(cfg, s.Version)
			if err != nil {
				return err
			}
			if !info.UpdateAvailable {
				t.Error("published before release state committed")
			}
			published.Add(1)
			return nil
		},
		Refresh: func(id string) ([]c.ProviderSnapshot, error) {
			probes.mu.Lock()
			maintaining := probes.slot(id).maintaining
			probes.mu.Unlock()
			if maintaining {
				t.Error("reconciliation retained maintenance lease")
			}
			if _, err := os.Stat(marker); err != nil {
				t.Error("reconciled before actual CLI execution", err)
			}
			refreshed.Add(1)
			return []c.ProviderSnapshot{snapshot}, nil
		},
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) {
			return &c.ProviderApplicationSettings{CheckForUpdates: true}, nil
		},
	}, probes, client)
	if err := owner.Refresh("", false); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 1 || published.Load() != 1 {
		t.Fatal("initial enabled discovery missing", queries.Load(), published.Load())
	}
	prepare := func() *c.ProviderMaintenancePreview {
		t.Helper()
		value, err := owner.Handle(context.Background(), c.Request{Method: "provider.maintenance.prepare", Params: json.RawMessage(`{"input":{"instanceId":"p","action":"update","methodId":"update-official"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		return value.(*c.ProviderMaintenancePreview)
	}
	execute := func(preview *c.ProviderMaintenancePreview) (any, error) {
		raw, _ := json.Marshal(map[string]string{"resolutionId": preview.ResolutionID})
		return owner.Handle(context.Background(), c.Request{Method: "provider.maintenance.execute", Params: raw})
	}
	preview := prepare()
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview executed updater", err)
	}
	value, err := execute(preview)
	if err != nil {
		t.Fatal(err)
	}
	if value.(*c.ProviderMaintenanceResult).Stdout != "completed" {
		t.Fatal("real CLI output missing", value)
	}
	if queries.Load() != 2 || published.Load() != 2 || refreshed.Load() != 1 {
		t.Fatal("successful update did not invalidate and reconcile", queries.Load(), published.Load(), refreshed.Load())
	}
	if _, err = execute(preview); err == nil {
		t.Fatal("confirmation replay executed")
	}
	if refreshed.Load() != 1 {
		t.Fatal("replay started lifecycle")
	}
	writeCLI(true)
	preview = prepare()
	_, err = execute(preview)
	var failure *c.RuntimeError
	if !errors.As(err, &failure) || failure.Code != "PROVIDER_MAINTENANCE_FAILED" || failure.Message != "owned-failure" {
		t.Fatal("real CLI failure lost", err)
	}
	if refreshed.Load() != 2 || queries.Load() != 2 {
		t.Fatal("failure reconciliation or success-only discovery changed", refreshed.Load(), queries.Load())
	}
	stopped.Store(true)
	if err = owner.Refresh("p", true); err != nil {
		t.Fatal(err)
	}
	if queries.Load() != 3 || published.Load() != 2 {
		t.Fatal("background shutdown published stale update", queries.Load(), published.Load())
	}
}

// Manual refresh must honor the preference at completion, not the value before
// a slow probe. Failure cannot present an old settings list as refreshed data.
func TestProviderSettingsRefreshHonorsCurrentPreferenceAndFailures(t *testing.T) {
	t.Parallel()
	enabled := true
	committed := false
	releaseChecked := false
	requested := ""
	failProbe := false
	failRelease := false
	service := NewProviderRefreshService(ProviderRefreshRegistry{
		Refresh: func(id *string) ([]c.ProviderSnapshot, error) {
			if failProbe {
				return nil, errors.New("readiness failed")
			}
			if id != nil {
				requested = *id
			}
			committed = true
			enabled = false
			return nil, nil
		},
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) {
			return &c.ProviderApplicationSettings{CheckForUpdates: enabled}, nil
		},
		RefreshMaintenance: func(id string, force bool) error {
			if !committed || !force || id != requested {
				t.Error("release lookup lost probe ownership or force semantics")
			}
			releaseChecked = true
			if failRelease {
				return errors.New("release failed")
			}
			return nil
		},
		ListSettings: func() ([]c.ProviderSettingsEntry, error) {
			if !committed {
				t.Error("uncommitted state returned")
			}
			return []c.ProviderSettingsEntry{{Config: c.ProviderSettingsConfig{InstanceID: "selected"}}, {Config: c.ProviderSettingsConfig{InstanceID: "other"}}}, nil
		},
	})
	value, err := service.Handle(context.Background(), c.Request{Method: "provider.refresh", Params: json.RawMessage(`{"instanceId":"selected"}`)})
	if err != nil || len(value.([]c.ProviderSettingsEntry)) != 2 || requested != "selected" || releaseChecked {
		t.Fatal("refresh ignored late preference or narrowed result", value, err)
	}
	// The next completed probe enables checks, forcing a fresh release lookup.
	service.registry.Refresh = func(id *string) ([]c.ProviderSnapshot, error) {
		if failProbe {
			return nil, errors.New("readiness failed")
		}
		requested = ""
		if id != nil {
			requested = *id
		}
		committed = true
		enabled = true
		return nil, nil
	}
	if _, err = service.Handle(context.Background(), c.Request{Method: "provider.refresh", Params: json.RawMessage(`{}`)}); err != nil || !releaseChecked || requested != "" {
		t.Fatal("full refresh did not honor enabled preference", err)
	}
	failProbe = true
	committed = false
	releaseChecked = false
	if entries, failure := service.RefreshSettings(nil); failure == nil || entries != nil || releaseChecked || committed {
		t.Fatal("probe failure reported refreshed settings", entries, failure)
	}
	failProbe = false
	failRelease = true
	if entries, failure := service.RefreshSettings(nil); failure == nil || entries != nil || !committed {
		t.Fatal("release failure erased commit or reported success", entries, failure)
	}
	committed = false
	if _, err = service.Handle(context.Background(), c.Request{Method: "provider.refresh", Params: json.RawMessage(`{"instanceId":null}`)}); err == nil || committed {
		t.Fatal("invalid target launched refresh", err)
	}
}
