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

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func providerSettingsRuntimeFixture(args []string) int {
	path := args[0]
	storage, err := r.OpenSQLiteStorage(path)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer func() { _ = storage.Close() }()
	view := r.ProviderSelectionView{{InstanceID: "chosen", Enabled: true, Snapshot: &c.ProviderSnapshot{Models: []c.ProviderModel{{ID: "supported", Availability: "available", ReasoningEfforts: []string{"high"}}}}}}
	service := r.NewProviderSettingsService(storage, r.ProviderSettingsEffects{
		KnownSelection:     view.KnownSelection,
		RefreshMaintenance: func() error { return nil },
		EnsureAgentBridge:  func(context.Context) error { return nil },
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
	bus, err := r.NewRuntimeEventBus("provider-settings")
	if err != nil {
		return 2
	}
	defer bus.Close()
	registry, err := r.NewPublishingProviderRegistryState(storage, nil, "en", bus, func(c.ProviderInstanceConfig, *string) (*c.ProviderMaintenanceInfo, error) {
		return &c.ProviderMaintenanceInfo{}, nil
	})
	if err != nil {
		return 2
	}
	record := func(suffix, id string) error {
		file, err := os.OpenFile(path+suffix, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		_, err = file.WriteString(id + "\n")
		return err
	}
	maintenance := r.NewProviderMaintenanceService(operations, registry.ProbeTasks(), r.ProviderMaintenanceExecutionEffects{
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
	return serveRuntimeFixture(nil, func(ctx context.Context, request c.Request) (any, error) {
		if request.Method == "provider.maintenance.prepare" || request.Method == "provider.maintenance.execute" {
			return maintenance.Handle(ctx, request)
		}
		return service.Handle(ctx, request)
	})
}

// Settings edits must survive a real Runtime process restart. Unknown models and
// invalid patches cannot overwrite choices.
func TestProviderApplicationSettingsRPCPersistenceAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.sqlite")
	client := requireRuntimeFixture(t, "provider-settings", path)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if initial, err := client.GetProviderApplicationSettings(ctx); err != nil {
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
	client.Close()
	client = requireRuntimeFixture(t, "provider-settings", path)
	restored, err := client.GetProviderApplicationSettings(ctx)
	if err != nil || restored.DefaultChatModel == nil || restored.DefaultChatModel.Model != "supported" || restored.CommitMessagePrompt != "custom instructions" {
		t.Fatal("restart lost actual committed settings", restored, err)
	}
	cleared, err := client.UpdateProviderApplicationSettings(ctx, c.ProviderApplicationSettingsPatch{"defaultChatModel": json.RawMessage(`null`)})
	if err != nil || cleared.DefaultChatModel != nil || cleared.CommitMessagePrompt != "custom instructions" {
		t.Fatal("explicit clear reset unrelated settings", cleared, err)
	}
}

// A real Runtime process must preserve one-shot confirmation and reconcile failed
// installers; only confirmed unavailability turns successful installation into failure.
func TestProviderMaintenanceRPCConfirmationAndReconciliation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "maintenance.sqlite")
	storage, err := r.OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"installed", "failed", "missing-cli"} {
		raw, _ := json.Marshal(map[string]any{"instanceId": id, "kind": "codex", "displayName": id, "binaryPath": "codex", "homePath": "~/.codex-" + id, "enabled": true})
		config, err := c.ParseProviderInstanceConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
	}
	_ = storage.Close()
	client := requireRuntimeFixture(t, "provider-settings", path)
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
	for _, failing := range []struct{ id, code string }{{"failed", "PROVIDER_MAINTENANCE_FAILED"}, {"missing-cli", c.ProviderMaintenanceAgentMissing}} {
		preview = prepare(failing.id)
		_, err = client.ExecuteProviderMaintenance(ctx, preview.ResolutionID)
		checkCode(err, failing.code)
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

func providerHostRuntimeFixture([]string) int {
	return serveRuntimeFixture(nil, func(_ context.Context, request c.Request) (any, error) {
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
}

// Explicit host ownership must survive the real process boundary; a malformed
// account list cannot be treated as an empty or successful account selection.
func TestProviderHostRPCPreservesOwnership(t *testing.T) {
	client := requireRuntimeFixture(t, "provider-host")
	// The settings page sends these account methods through the same envelope.
	account := func(ctx context.Context, host c.ExecutionHost, method string, input, result any) error {
		raw, err := client.RequestHostProvider(ctx, host, method, input)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, result)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, id := range []string{"remote-a", "remote-b"} {
		values, err := client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id})
		if err != nil || len(values) != 1 || values[0].ProviderInstanceID != id {
			t.Fatalf("host %s lost: %v %v", id, values, err)
		}
		raw, _ := json.Marshal(values)
		if strings.Contains(string(raw), "credential") {
			t.Fatal("unknown credential field reached UI DTO")
		}

		host := c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}
		input := c.ProviderAccountMutationInput{ProviderInstanceID: id}
		var login c.ProviderAccountLoginResult
		err = account(ctx, host, "provider.accounts.add", c.ProviderAccountAddInput{ProviderInstanceID: id}, &login)
		if err != nil || login.Status != "completed" || login.State.ProviderInstanceID != id {
			t.Fatal("remote login changed host", err)
		}
		login = c.ProviderAccountLoginResult{}
		err = account(ctx, host, "provider.accounts.reauthenticate", c.ProviderAccountTargetInput{ProviderInstanceID: id, AccountID: "12345678-1234-4234-8234-123456789abc"}, &login)
		if err != nil || login.State.ProviderInstanceID != id {
			t.Fatal("remote reauthentication changed host", err)
		}
		progress, err := client.HostProviderAccountLoginProgress(ctx, host, input)
		if err != nil || progress.Text != id || !progress.Active {
			t.Fatal("remote login progress changed host", err)
		}
		if err := client.SendHostProviderAccountLoginInput(ctx, host, c.ProviderAccountLoginInput{ProviderInstanceID: id, Value: id}); err != nil {
			t.Fatal(err)
		}
		cancelled, err := client.CancelHostProviderAccountLogin(ctx, host, input)
		if err != nil || !cancelled.Cancelled {
			t.Fatal("remote cancellation lost", err)
		}
	}

	remoteID := "remote-a"
	selectedID := "12345678-1234-4234-8234-123456789abc"
	remoteHost := c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remoteID}
	var selectedState c.ProviderAccountState
	err := account(ctx, remoteHost, "provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: remoteID, AccountID: &selectedID}, &selectedState)
	if err != nil || selectedState.ActiveAccountID == nil || *selectedState.ActiveAccountID != selectedID {
		t.Fatal("host-scoped account selection lost", err)
	}
	selectedState = c.ProviderAccountState{}
	err = account(ctx, remoteHost, "provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: remoteID}, &selectedState)
	if err != nil || selectedState.ActiveAccountID != nil {
		t.Fatal("explicit remote system selection lost", err)
	}

	var removedState c.ProviderAccountState
	err = account(ctx, remoteHost, "provider.accounts.remove", c.ProviderAccountTargetInput{ProviderInstanceID: remoteID, AccountID: selectedID}, &removedState)
	if err != nil || removedState.ProviderInstanceID != remoteID || removedState.ActiveAccountID != nil {
		t.Fatal("remote removal response lost", err)
	}
	if _, err = client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh"}); err == nil {
		t.Fatal("missing SSH owner accepted")
	}
	malformed := "malformed"
	if _, err = client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &malformed}); err == nil {
		t.Fatal("malformed account selection accepted")
	}
	values, err := client.ListHostProviderAccounts(ctx, c.ExecutionHost{Kind: "local"})
	if err != nil || len(values) != 1 || values[0].ProviderInstanceID != "local" {
		t.Fatalf("explicit local request failed: %v", err)
	}

	entries, err := client.ListHostProviders(ctx, c.ExecutionHost{Kind: "local"})
	if err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("empty Provider list lost: %v", err)
	}
}

func durableAccountRuntimeFixture(args []string) int {
	root := args[0]
	storage, err := r.OpenSQLiteStorage(filepath.Join(root, "accounts.sqlite"))
	if err != nil {
		return 2
	}
	defer func() { _ = storage.Close() }()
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
		return 3
	}
	return serveRuntimeFixture(nil, func(_ context.Context, request c.Request) (any, error) { return owner.Handle(request, false) })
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
printf '%s' '{"email":"rpc-login@example.com","account_id":"rpc-worktree"}' > "$CODEX_HOME/auth.json"
`
	if runtime.GOOS == "windows" {
		binary += ".cmd"
		script = "@>\"%CODEX_HOME%\\auth.json\" echo {\"email\":\"rpc-login@example.com\",\"account_id\":\"rpc-worktree\"}\r\n"
	}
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := requireRuntimeFixture(t, "durable-account", root)
	mutation := c.ProviderAccountMutationInput{ProviderInstanceID: config.InstanceID}
	login, err := client.AddProviderAccount(ctx, c.ProviderAccountAddInput{ProviderInstanceID: config.InstanceID})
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
	cancelled, err := client.CancelHostProviderAccountLogin(ctx, c.ExecutionHost{Kind: "local"}, mutation)
	if err != nil || cancelled.Cancelled {
		t.Fatal("completed RPC login remained cancellable", err)
	}
	if err := client.SendHostProviderAccountLoginInput(ctx, c.ExecutionHost{Kind: "local"}, c.ProviderAccountLoginInput{ProviderInstanceID: config.InstanceID, Value: "late"}); err == nil {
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
	client = requireRuntimeFixture(t, "durable-account", root)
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
	if _, err := client.RequestHostProvider(ctx, c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}, "provider.accounts.remove", c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id}); err == nil {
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
