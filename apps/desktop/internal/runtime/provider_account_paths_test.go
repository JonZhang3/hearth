package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Credential consumers must reject a sibling account or a directory with a
// missing/mismatched owner marker before reading or deleting account contents.
func TestProviderAccountPathRejectsForeignOwnership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	config := c.ProviderInstanceConfig{Kind: "codex", InstanceID: "provider-a"}
	id := "12345678-1234-4234-8234-123456789abc"
	owned := filepath.Join(root, config.Kind, config.InstanceID, id, "auth")
	if err := os.MkdirAll(owned, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(owned, managedProviderAccountMarker)
	if _, err := AssertOwnedProviderAccountPath(root, config, id, owned); err == nil {
		t.Fatal("unmarked account accepted", err)
	}
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(marker, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("provider-b\n" + id + "\n")
	if _, err := AssertOwnedProviderAccountPath(root, config, id, owned); err == nil {
		t.Fatal("foreign marker accepted")
	}
	write(config.InstanceID + "\nwrong-account\n")
	if _, err := AssertOwnedProviderAccountPath(root, config, id, owned); err == nil {
		t.Fatal("wrong account marker accepted")
	}
	write("\ufeff" + config.InstanceID + "\r\n" + id + "\r\n")
	actual, err := AssertOwnedProviderAccountPath(root, config, id, owned+string(os.PathSeparator)+".")
	if err != nil || actual != owned {
		t.Fatal("valid normalized account rejected", actual, err)
	}
	other := filepath.Join(root, "sibling")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := AssertOwnedProviderAccountPath(root, config, id, other); err == nil {
		t.Fatal("matching marker outside owned path accepted")
	}
}

// Shared configuration changes must remain visible, while history remains
// account-owned and unique local configuration is not deleted during preparation.
func TestCodexAccountHomeSeparatesHistoryFromSharedConfiguration(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows junction implementation pending")
	}
	root := t.TempDir()
	shared, managed := filepath.Join(root, "shared"), filepath.Join(root, "managed")
	mkdir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(shared)
	mkdir(managed)
	mkdir(filepath.Join(shared, "sessions"))
	mkdir(filepath.Join(shared, "skills"))
	mkdir(filepath.Join(managed, "skills"))
	write(filepath.Join(shared, "config.toml"), "shared-config")
	write(filepath.Join(shared, "sessions", "history.json"), "shared-history")
	write(filepath.Join(managed, "skills", "unique.md"), "account-only")
	if err := os.Symlink(filepath.Join(shared, "sessions"), filepath.Join(managed, "sessions")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCodexAccountHome(shared, managed); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(managed, "sessions"))
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("history still points at shared home", err)
	}
	if _, err := os.Stat(filepath.Join(managed, "sessions", "history.json")); !os.IsNotExist(err) {
		t.Fatal("shared history copied into managed account", err)
	}
	write(filepath.Join(shared, "config.toml"), "changed-shared-config")
	content, err := os.ReadFile(filepath.Join(managed, "config.toml"))
	if err != nil || string(content) != "changed-shared-config" {
		t.Fatal("configuration edits no longer shared", err)
	}
	content, err = os.ReadFile(filepath.Join(managed, "skills", "unique.md"))
	if err != nil || string(content) != "account-only" {
		t.Fatal("unique account config deleted", err)
	}
	write(filepath.Join(managed, "sessions", "own.json"), "owned-history")
	if err := os.Remove(filepath.Join(shared, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCodexAccountHome(shared, managed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(managed, "config.toml")); !os.IsNotExist(err) {
		t.Fatal("dangling shared config link retained", err)
	}
	content, err = os.ReadFile(filepath.Join(managed, "sessions", "own.json"))
	if err != nil || string(content) != "owned-history" {
		t.Fatal("preparation replaced account history", err)
	}
	if err := os.Remove(filepath.Join(managed, "logs")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(managed, "logs"), "conflicting-data")
	if err := PrepareCodexAccountHome(shared, managed); err == nil {
		t.Fatal("conflicting account data silently replaced")
	}
	content, err = os.ReadFile(filepath.Join(managed, "logs"))
	if err != nil || string(content) != "conflicting-data" {
		t.Fatal("conflicting account data lost", err)
	}
}

// Synchronizing shared MCP and trust choices must not switch the managed
// identity, copy shared credentials, or erase account-specific project state.
func TestClaudeAccountConfigPreservesIdentityAndProjectState(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows junction implementation pending")
	}
	root := t.TempDir()
	shared, managed := filepath.Join(root, "shared"), filepath.Join(root, "managed")
	for _, path := range []string{shared, managed} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sharedState := filepath.Join(shared, ".claude.json")
	managedState := filepath.Join(managed, ".claude.json")
	write(sharedState, `{"oauthAccount":{"email":"shared@example.com"},"mcpServers":{"shared":{"command":"shared-server"}},"projects":{"/repo":{"hasTrustDialogAccepted":true,"mcpServers":{"project":{}},"identityOnly":"wrong"},"/ignored":null}}`)
	write(filepath.Join(shared, ".credentials.json"), "shared-credential")
	write(filepath.Join(shared, ".config.json"), "shared-private-config")
	write(filepath.Join(shared, "settings.json"), `{"sharedSetting":true}`)
	write(managedState, `{"oauthAccount":{"email":"managed@example.com"},"accountSecret":"managed-only","projects":{"/repo":{"enabledMcpjsonServers":["keep"],"identityOnly":"owned"},"/private":{"localOnly":true}}}`)
	write(filepath.Join(managed, ".credentials.json"), "managed-credential")
	owner := NewClaudeAccountConfig()
	if err := owner.Prepare(shared, sharedState, managed); err != nil {
		t.Fatal(err)
	}
	next := readClaudeStateObject(managedState)
	if next["oauthAccount"].(map[string]any)["email"] != "managed@example.com" || next["accountSecret"] != "managed-only" {
		t.Fatal("shared state replaced managed identity")
	}
	projects := next["projects"].(map[string]any)
	project := projects["/repo"].(map[string]any)
	if project["hasTrustDialogAccepted"] != true || project["identityOnly"] != "owned" || project["enabledMcpjsonServers"] == nil || projects["/private"] == nil {
		t.Fatal("project merge crossed ownership or erased omitted fields", projects)
	}
	if projects["/ignored"] != nil {
		t.Fatal("non-object shared project copied")
	}
	raw, err := os.ReadFile(filepath.Join(managed, ".credentials.json"))
	if err != nil || string(raw) != "managed-credential" {
		t.Fatal("shared credentials replaced account credentials", err)
	}
	if _, err := os.Lstat(filepath.Join(managed, ".config.json")); !os.IsNotExist(err) {
		t.Fatal("shared private config linked", err)
	}
	write(sharedState, `{"projects":{}}`)
	if err := owner.Prepare(shared, sharedState, managed); err != nil {
		t.Fatal(err)
	}
	next = readClaudeStateObject(managedState)
	if _, exists := next["mcpServers"]; exists {
		t.Fatal("removed global MCP configuration retained")
	}
	if next["projects"].(map[string]any)["/repo"].(map[string]any)["mcpServers"] == nil {
		t.Fatal("omitted per-project fields incorrectly removed")
	}
	// A login can update identity independently between preparation calls.
	next["accountSecret"] = "new-login"
	encoded, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	write(managedState, string(encoded))
	if err := owner.Prepare(shared, sharedState, managed); err != nil {
		t.Fatal(err)
	}
	if readClaudeStateObject(managedState)["accountSecret"] != "new-login" {
		t.Fatal("cached synchronization reverted new account identity")
	}
}

// Future executions must honor explicit system-default choice, reject foreign
// accounts, and remove API-key overrides when a managed identity is selected.
func TestProviderAccountExecutionSelectionAndEnvironmentOwnership(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows junction implementation pending")
	}
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.MkdirAll(shared, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"instanceId": "execution-provider", "kind": "codex", "displayName": "Provider", "enabled": true, "binaryPath": "codex", "homePath": shared, "environmentVariables": map[string]string{"OPENAI_API_KEY": "TEST_TOKEN"}})
	config, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-4234-8234-123456789abc"
	owned := filepath.Join(root, "accounts", "codex", config.InstanceID, id, "auth")
	if err := os.MkdirAll(owned, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owned, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	timestamp := "2026-11-07T00:00:00Z"
	account := StoredProviderAccount{Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: "managed@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}, AuthPath: owned}
	if _, err := storage.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &id); err != nil {
		t.Fatal(err)
	}
	source := map[string]string{"HOME": root, "TEST_TOKEN": "isolated-token"}
	owner := NewProviderAccountExecutions(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string { return source })
	result, err := owner.Resolve(*config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.AccountID == nil || *result.AccountID != id || result.Config.HomePath == nil || *result.Config.HomePath != owned || result.Config.ShadowHomePath != nil {
		t.Fatal("managed execution home lost")
	}
	env, err := BuildProviderEnvironment(result.Config, source, result.EnvironmentOverrides, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := env["OPENAI_API_KEY"]; exists {
		t.Fatal("managed account inherited instance API key")
	}
	if env["CODEX_HOME"] != owned {
		t.Fatal("managed execution uses a shared home")
	}
	var system *string
	result, err = owner.Resolve(*config, &system)
	if err != nil || result.AccountID != nil || len(result.EnvironmentOverrides) != 0 || *result.Config.HomePath != shared {
		t.Fatal("explicit system selection ignored", err)
	}
	owner.SetRemoving(id, true)
	result, err = owner.Resolve(*config, nil)
	if err != nil || result.AccountID != nil {
		t.Fatal("removing account remains default execution", err)
	}
	selected, err := storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected == nil || *selected != id {
		t.Fatal("temporary removal erased durable choice", err)
	}
	explicit := &id
	if _, err := owner.Resolve(*config, &explicit); err == nil {
		t.Fatal("explicit removing account accepted")
	}
	owner.SetRemoving(id, false)
	foreign := *config
	foreign.InstanceID = "different-provider"
	if _, err := owner.Resolve(foreign, &explicit); err == nil {
		t.Fatal("foreign account accepted")
	}

	usage := make(chan *string, 4)
	selector := NewProviderAccountSelection(owner, NewHostProviderAccountSnapshots(storage, owner), &KeyedOperationQueue{}, func(string) error { return errors.New("discovery failed") }, func(_ string, selected *string) error { usage <- selected; return errors.New("quota failed") })
	selectedState, err := selector.Select(c.ProviderAccountSelectionInput{ProviderInstanceID: config.InstanceID})
	if err != nil || selectedState.ActiveAccountID != nil {
		t.Fatal("system account switch failed on quiet refresh", err)
	}
	select {
	case selected := <-usage:
		if selected != nil {
			t.Fatal("quota targeted wrong system account")
		}
	case <-time.After(time.Second):
		t.Fatal("quota refresh not dispatched")
	}
	absent := "42345678-1234-4234-8234-123456789abc"
	if _, err := selector.Select(c.ProviderAccountSelectionInput{ProviderInstanceID: config.InstanceID, AccountID: &absent}); err == nil {
		t.Fatal("missing account selected")
	}
	persisted, err := storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || persisted != nil {
		t.Fatal("failed switch changed durable selection", err)
	}
	if _, err := selector.Handle(c.Request{Method: "provider.accounts.select", Params: json.RawMessage(`{"providerInstanceId":"execution-provider","accountId":null,"unexpected":true}`)}); err == nil {
		t.Fatal("strict selection request accepted unknown field")
	}
	selectedState, err = selector.Select(c.ProviderAccountSelectionInput{ProviderInstanceID: config.InstanceID, AccountID: &id})
	if err != nil || selectedState.ActiveAccountID == nil || *selectedState.ActiveAccountID != id {
		t.Fatal("managed account switch failed", err)
	}
	brokenSnapshots := NewProviderAccountSnapshots(storage, owner, &ClaudeAccountKeychain{platform: "linux"}, func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return c.ProviderSystemAccountSummary{}, errors.New("snapshot failed")
	})
	brokenSelector := NewProviderAccountSelection(owner, brokenSnapshots, &KeyedOperationQueue{}, func(string) error { t.Fatal("failed snapshot ran success refresh"); return nil }, func(string, *string) error { t.Error("failed snapshot ran quota refresh"); return nil })
	if _, err := brokenSelector.Select(c.ProviderAccountSelectionInput{ProviderInstanceID: config.InstanceID}); err == nil {
		t.Fatal("snapshot failure hidden")
	}
	persisted, err = storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || persisted != nil {
		t.Fatal("snapshot failure rolled back accepted selection", err)
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &id); err != nil {
		t.Fatal(err)
	}

	stopFailure := true
	teardownCalls := 0
	removal := NewProviderAccountRemoval(storage, owner, NewHostProviderAccountSnapshots(storage, owner), &KeyedOperationQueue{}, &ClaudeAccountKeychain{platform: "linux"}, func(string, string) error {
		teardownCalls++
		if _, err := owner.Resolve(*config, &explicit); err == nil {
			t.Error("new execution admitted during teardown")
		}
		if stopFailure {
			return errors.New("terminal stop failed")
		}
		return nil
	}, func(string, string) error {
		if stopFailure {
			t.Error("adapter teardown ran after terminal failure")
		}
		record, err := storage.GetProviderAccount(id)
		if err != nil || record == nil {
			t.Error("account deleted before adapter teardown")
		}
		return nil
	}, func(string) error { return errors.New("quiet refresh failure") }, func(string) error { return nil }, func(message string, err error) { t.Errorf("unexpected cleanup failure: %s: %v", message, err) })

	for _, raw := range []string{`{"providerInstanceId":"execution-provider","accountId":null}`, `{"providerInstanceId":"execution-provider"}`, `{"providerInstanceId":"execution-provider","accountId":"12345678-1234-4234-8234-123456789abc","unexpected":true}`} {
		if _, err := removal.Handle(c.Request{Method: "provider.accounts.remove", Params: json.RawMessage(raw)}); err == nil {
			t.Fatal("invalid removal request accepted")
		}
	}
	if teardownCalls != 0 {
		t.Fatal("invalid removal reached process teardown")
	}
	if _, err := removal.Remove(config.InstanceID, id); err == nil {
		t.Fatal("teardown failure hidden")
	}
	record, err := storage.GetProviderAccount(id)
	if err != nil || record == nil {
		t.Fatal("failed teardown deleted account", err)
	}
	persisted, err = storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || persisted == nil || *persisted != id {
		t.Fatal("failed teardown changed selection", err)
	}
	if _, err := owner.Resolve(*config, &explicit); err != nil {
		t.Fatal("failed teardown left account unavailable", err)
	}
	retained := filepath.Join(shared, "retained-data")
	if err := os.WriteFile(retained, []byte("shared-data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(owned, "shared-reference")); err != nil {
		t.Fatal(err)
	}
	stopFailure = false
	removeParams, _ := json.Marshal(c.ProviderAccountTargetInput{ProviderInstanceID: config.InstanceID, AccountID: id})
	removedValue, err := removal.Handle(c.Request{Method: "provider.accounts.remove", Params: removeParams})
	if err != nil {
		t.Fatal(err)
	}
	removedState := removedValue.(*c.ProviderAccountState)
	if err != nil || removedState.ActiveAccountID != nil || len(removedState.Accounts) != 0 {
		t.Fatal("account removal did not settle", err)
	}
	if _, err := os.Stat(filepath.Dir(owned)); !os.IsNotExist(err) {
		t.Fatal("owned account directory retained", err)
	}
	if raw, err := os.ReadFile(retained); err != nil || string(raw) != "shared-data" {
		t.Fatal("account cleanup followed link into shared config", err)
	}

	// A corrupt durable auth path must never authorize deletion outside ownership.
	foreignDirectory := t.TempDir()
	protected := filepath.Join(foreignDirectory, "protected")
	if err := os.WriteFile(protected, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	account.AuthPath = foreignDirectory
	if _, err := storage.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	warned := false
	removal.warn = func(string, error) { warned = true }
	if _, err := removal.Remove(config.InstanceID, id); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(protected); err != nil || string(raw) != "keep" || !warned {
		t.Fatal("unowned credential path cleanup was not refused", err)
	}
	selected, err = owner.ActiveAccountID(config.InstanceID)
	if err != nil || selected != nil {
		t.Fatal("deleted account still selected", err)
	}
	selected, err = storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected != nil {
		t.Fatal("stale durable selection not reconciled", err)
	}
}

// Claude keeps its configured user home while execution scopes credentials to
// the selected managed account. Both ordinary and relocated shared directories
// must sync the correct MCP state without importing the shared identity.
func TestClaudeAccountExecutionUsesOwnedCredentialsAndSharedState(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows junction implementation pending")
	}
	for _, relocated := range []bool{false, true} {
		t.Run(fmt.Sprint(relocated), func(t *testing.T) {
			storage, _ := sqliteFixture(t)
			root := t.TempDir()
			home := filepath.Join(root, "user-home")
			shared := filepath.Join(home, ".claude")
			statePath := filepath.Join(home, ".claude.json")
			bindings := map[string]string{}
			source := map[string]string{"HOME": root, "TEST_TOKEN": "isolated-token"}
			for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"} {
				bindings[key] = "TEST_TOKEN"
			}
			if relocated {
				shared = filepath.Join(root, "relocated")
				statePath = filepath.Join(shared, ".claude.json")
				bindings["CLAUDE_CONFIG_DIR"] = "TEST_CONFIG_DIR"
				source["TEST_CONFIG_DIR"] = shared
			}
			if err := os.MkdirAll(shared, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(statePath, []byte(`{"oauthAccount":{"email":"shared@example.com"},"mcpServers":{"expected-source":{}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(shared, ".credentials.json"), []byte("shared-credential"), 0600); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"instanceId": "claude-account", "kind": "claude", "displayName": "Claude", "enabled": true, "binaryPath": "claude", "homePath": home, "environmentVariables": bindings})
			config, err := c.ParseProviderInstanceConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := storage.UpsertProvider(*config); err != nil {
				t.Fatal(err)
			}
			id := "12345678-1234-4234-8234-123456789abc"
			owned := filepath.Join(root, "accounts", "claude", config.InstanceID, id, "auth")
			if err := os.MkdirAll(owned, 0700); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{managedProviderAccountMarker: config.InstanceID + "\n" + id + "\n", ".credentials.json": "managed-credential", ".claude.json": `{"oauthAccount":{"email":"managed@example.com"}}`} {
				if err := os.WriteFile(filepath.Join(owned, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			timestamp := "2026-11-07T00:00:00Z"
			if _, err := storage.SaveProviderAccount(StoredProviderAccount{Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "claude", Email: "managed@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}, AuthPath: owned}); err != nil {
				t.Fatal(err)
			}
			if err := storage.SaveProviderAccountSelection(config.InstanceID, &id); err != nil {
				t.Fatal(err)
			}
			owner := NewProviderAccountExecutions(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string { return source })
			result, err := owner.Resolve(*config, nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.AccountID == nil || *result.AccountID != id || *result.Config.HomePath != home {
				t.Fatal("Claude execution rewrote configured home or lost selected account")
			}
			env, err := BuildProviderEnvironment(result.Config, source, result.EnvironmentOverrides, root, root)
			if err != nil {
				t.Fatal(err)
			}
			if env["HOME"] != home || env["CLAUDE_CONFIG_DIR"] != owned || env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] != owned {
				t.Fatal("Claude credential scope escaped managed home")
			}
			for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"} {
				if _, exists := env[key]; exists {
					t.Fatalf("managed execution retained %s", key)
				}
			}
			state := readClaudeStateObject(filepath.Join(owned, ".claude.json"))
			if state["oauthAccount"].(map[string]any)["email"] != "managed@example.com" || state["mcpServers"].(map[string]any)["expected-source"] == nil {
				t.Fatal("execution synchronization lost identity or selected wrong shared state")
			}
			credential, err := os.ReadFile(filepath.Join(owned, ".credentials.json"))
			if err != nil || string(credential) != "managed-credential" {
				t.Fatal("execution imported system credentials", err)
			}
			// The quota belongs to the account whose sign-in Claude Code was
			// started with, and asking for it must not start a conversation.
			result.Config.BinaryPath = filepath.Join(root, "claude")
			// Claude keeps the last --settings, so the user's own must not bring
			// their hooks back. A Claude that cannot run now keeps the last reading.
			result.Config.LaunchArgs = []string{"--settings", "team.json"}
			script := `#!/bin/sh
[ "$CLAUDE_CONFIG_DIR" = "` + owned + `" ] || exit 1
if [ "$1" = auth ]; then echo '{"loggedIn":true,"planTier":"max_20x"}'; exit; fi
for last; do :; done
[ "$last" = '{"disableAllHooks":true}' ] || exit 1
while IFS= read -r line; do
	id=${line#*'"request_id":"'}; id=${id%%'"'*}
	case "$line" in
		*'"subtype":"initialize"'*) response='{}';;
		*'"subtype":"get_usage"'*) response='{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":25},"seven_day":{"utilization":47}}}';;
		*) exit 1;;
	esac
	printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":%s}}\n' "$id" "$response"
done
`
			if err := os.WriteFile(result.Config.BinaryPath, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			usage := &ProviderUsage{accounts: &ProviderAccountRuntime{executions: owner}}
			var quota c.ProviderAccountUsage
			if err := usage.readClaudeUsage(context.Background(), result, &quota); err != nil || quota.Session == nil || quota.Weekly == nil ||
				quota.Session.UsedPercent != 25 || quota.Weekly.UsedPercent != 47 || quota.PlanType == nil || *quota.PlanType != "max20" {
				t.Fatalf("Claude returned unusable account quota: %+v, %v", quota, err)
			}
			if err := os.WriteFile(result.Config.BinaryPath, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := usage.readClaudeUsage(context.Background(), result, &quota); err == nil || !providerUsageTransient(err) {
				t.Fatalf("a Claude that did not run counts as an answer: %v", err)
			}
		})
	}
}

// Scoped credentials must never fall back to the legacy system account, and a
// restore must not expose its secret in process arguments or accept extra commands.
func TestClaudeKeychainAccountIsolationAndSecretTransport(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	actual := filepath.Join(root, "actual")
	alias := filepath.Join(root, "alias")
	if err := os.Mkdir(actual, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actual, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	canonical, err := filepath.EvalSymlinks(actual)
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	var input string
	keychain := &ClaudeAccountKeychain{platform: "darwin", username: func() string { return "test-user" }}
	keychain.run = func(args []string, stdin *string) accountSecurityResult {
		calls = append(calls, append([]string(nil), args...))
		if stdin != nil {
			input = *stdin
			return accountSecurityResult{}
		}
		if len(args) > 2 && args[2] == claudeAccountKeychainService(canonical) {
			return accountSecurityResult{stdout: " scoped-credential\n"}
		}
		return accountSecurityResult{status: 44}
	}
	value := keychain.ReadManaged(alias)
	if value == nil || *value != "scoped-credential" || len(calls) != 2 {
		t.Fatal("canonical scoped credential not recovered")
	}
	for _, args := range calls {
		if args[2] == legacyClaudeKeychainService {
			t.Fatal("managed lookup fell back to system credentials")
		}
	}
	if claudeAccountKeychainService("/account/e\u0301") != claudeAccountKeychainService("/account/é") {
		t.Fatal("NFC-equivalent account path lost its Keychain identity")
	}
	if claudeAccountKeychainService(actual) == claudeAccountKeychainService(filepath.Join(root, "other")) {
		t.Fatal("different account paths shared credential service")
	}
	calls = nil
	secret := "isolated\\credential\"value"
	if err := keychain.WriteManaged(alias, secret); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "-i" {
		t.Fatal("credential write did not use interactive stdin")
	}
	if !strings.Contains(input, `isolated\\credential\"value`) {
		t.Fatal("credential was not correctly quoted")
	}
	before := len(calls)
	if err := keychain.WriteManaged(alias, "secret\nextra-command"); err == nil || len(calls) != before {
		t.Fatal("multiline credential reached command interpreter")
	}
	keychain.run = func([]string, *string) accountSecurityResult { return accountSecurityResult{status: 1} }
	if err := keychain.WriteManaged(alias, secret); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatal("failed restore succeeded or disclosed credential")
	}
	keychain.run = func([]string, *string) accountSecurityResult {
		t.Fatal("file credential unexpectedly queried Keychain")
		return accountSecurityResult{}
	}
	if err := os.WriteFile(filepath.Join(actual, ".credentials.json"), []byte("isolated"), 0600); err != nil {
		t.Fatal(err)
	}
	if !keychain.HasManagedCredential(actual) {
		t.Fatal("file credential not recognized")
	}
	keychain.platform = "linux"
	if keychain.ReadManaged(actual) != nil {
		t.Fatal("non-macOS keychain lookup returned credentials")
	}
	if err := keychain.WriteManaged(actual, "ignored\nvalue"); err != nil {
		t.Fatal("non-macOS write should be a no-op", err)
	}
}

// Reading account state must not disclose owned paths or credentials, rewrite
// durable identity, or erase a selection whose removal is still in progress.
func TestProviderAccountSnapshotsUseLiveOwnedCredentialState(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"snapshot-provider","kind":"codex","displayName":"Snapshot","enabled":false,"binaryPath":"codex","homePath":"~/.codex-snapshot"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	ids := []string{"12345678-1234-4234-8234-123456789abc", "22345678-1234-4234-8234-123456789abc", "32345678-1234-4234-8234-123456789abc"}
	timestamp := "2026-11-07T00:00:00Z"
	paths := []string{}
	for i, id := range ids {
		path := filepath.Join(root, "codex", config.InstanceID, id, "auth")
		paths = append(paths, path)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		marker := config.InstanceID + "\n" + id + "\n"
		if i == 2 {
			marker = "wrong-owner\n" + id + "\n"
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.WriteFile(filepath.Join(path, "auth.json"), []byte("private-auth-content"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: "managed@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}, AuthPath: path}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &ids[0]); err != nil {
		t.Fatal(err)
	}
	executions := NewProviderAccountExecutions(storage, root, root, root, func() map[string]string { return map[string]string{"HOME": root} })
	keychain := &ClaudeAccountKeychain{platform: "linux"}
	snapshots := NewProviderAccountSnapshots(storage, executions, keychain, func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return c.ProviderSystemAccountSummary{AuthStatus: "unknown"}, nil
	})
	state, err := snapshots.Snapshot(*config)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(state)
	if strings.Contains(string(raw), root) || strings.Contains(string(raw), "private-auth-content") {
		t.Fatal("account response disclosed owned path or credential content")
	}
	if err := os.Remove(filepath.Join(paths[0], "auth.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = snapshots.Snapshot(*config); err != nil {
		t.Fatal(err)
	}
	stored, err := storage.GetProviderAccount(ids[0])
	if err != nil || stored.Summary.AuthStatus != "authenticated" {
		t.Fatal("status read mutated durable identity", err)
	}
	executions.SetRemoving(ids[0], true)
	if _, err = snapshots.Snapshot(*config); err != nil {
		t.Fatal(err)
	}
	selected, err := storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected == nil {
		t.Fatal("snapshot erased in-progress removal selection", err)
	}
}

// A relocated Claude instance checks its scoped system Keychain service, while
// ordinary configuration checks the legacy service without requesting its secret.
func TestClaudeSystemAccountUsesStatusOnlyScopedKeychain(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	for _, relocated := range []bool{false, true} {
		t.Run(fmt.Sprint(relocated), func(t *testing.T) {
			home := filepath.Join(root, fmt.Sprint(relocated))
			dir := filepath.Join(home, ".claude")
			statePath := filepath.Join(home, ".claude.json")
			source := map[string]string{"HOME": home}
			bindings := map[string]string{}
			expected := legacyClaudeKeychainService
			if relocated {
				dir = filepath.Join(home, "custom")
				statePath = filepath.Join(dir, ".claude.json")
				source["TEST_CONFIG_DIR"] = dir
				bindings["CLAUDE_CONFIG_DIR"] = "TEST_CONFIG_DIR"
				expected = claudeAccountKeychainService(dir)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(statePath, []byte(`{"oauthAccount":{"emailAddress":" user@example.com ","organizationName":" Team "}}`), 0600); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"instanceId": "system-claude", "kind": "claude", "displayName": "System", "enabled": true, "binaryPath": "claude", "homePath": home, "environmentVariables": bindings})
			config, err := c.ParseProviderInstanceConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			owner := NewProviderAccountExecutions(storage, root, root, root, func() map[string]string { return source })
			status := 0
			keychain := &ClaudeAccountKeychain{platform: "darwin", run: func(args []string, input *string) accountSecurityResult {
				if len(args) != 3 || args[0] != "find-generic-password" || args[1] != "-s" || args[2] != expected || input != nil {
					t.Fatal("wrong system scope or secret-reading invocation")
				}
				return accountSecurityResult{status: status}
			}}
			result, err := owner.ReadSystemAccount(*config, keychain)
			if err != nil || result.AuthStatus != "authenticated" {
				t.Fatal("scoped system identity not discovered", result, err)
			}
			status = 44
			result, err = owner.ReadSystemAccount(*config, keychain)
			if err != nil || result.AuthStatus != "unknown" {
				t.Fatal("stale OAuth metadata reported authenticated account", err)
			}
		})
	}
}

// Failed reauthentication must restore prior credentials, remove newly created
// auth files, and leave unrelated account history intact.
func TestManagedAuthSnapshotRestoresFailedReauthentication(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			root := t.TempDir()
			name := "auth.json"
			if provider == "claude" {
				name = ".credentials.json"
			}
			write := func(name, value string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(name, "previous credential")
			write("history", "retained history")
			credential := "previous scoped credential"
			var restored string
			deleted := false
			keychain := &ClaudeAccountKeychain{platform: "darwin", username: func() string { return "fixture" }, run: func(args []string, input *string) accountSecurityResult {
				switch args[0] {
				case "find-generic-password":
					return accountSecurityResult{stdout: credential}
				case "-i":
					restored = *input
				case "delete-generic-password":
					deleted = true
				}
				return accountSecurityResult{}
			}}
			snapshot := readManagedAuthSnapshot(provider, root, keychain)
			write(name, "replacement credential")
			if provider == "claude" {
				write(".claude.json", "new identity")
				write(".config.json", "new config")
			}
			if err := restoreManagedAuthSnapshot(provider, root, snapshot, keychain); err != nil {
				t.Fatal(err)
			}
			contents, err := os.ReadFile(filepath.Join(root, name))
			if err != nil || string(contents) != "previous credential" {
				t.Fatal("prior credentials lost", err)
			}
			contents, err = os.ReadFile(filepath.Join(root, "history"))
			if err != nil || string(contents) != "retained history" {
				t.Fatal("unrelated account data lost", err)
			}
			if provider == "claude" {
				if !strings.Contains(restored, credential) || deleted {
					t.Fatal("prior scoped Keychain credential was not restored")
				}
				for _, name := range []string{".claude.json", ".config.json"} {
					if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
						t.Fatal("new authentication file survived rollback", err)
					}
				}
				snapshot.claudeKeychain = nil
				if err := restoreManagedAuthSnapshot(provider, root, snapshot, keychain); err != nil || !deleted {
					t.Fatal("new scoped Keychain credential survived rollback", err)
				}
				deleted = false
				if err := os.Mkdir(filepath.Join(root, ".claude.json"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := restoreManagedAuthSnapshot(provider, root, snapshot, keychain); err == nil || deleted {
					t.Fatal("failed file rollback continued into Keychain deletion")
				}
			}
		})
	}
}

// A duplicate login must not launch another credential writer; cancellation is
// scoped to the active login and cannot discard queued account mutations.
func TestAccountLoginTasksShareAndSerializeCredentialWriters(t *testing.T) {
	t.Parallel()
	queue := &KeyedOperationQueue{}
	owner := newAccountLoginTasks(queue)
	started := make(chan struct{})
	finish := make(chan struct{})
	defer close(finish)
	first := owner.begin("add\x00one", "one", func(ctx context.Context) (*c.ProviderAccountState, error) {
		close(started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return nil, nil
		}
	})
	<-started
	duplicate := owner.begin("add\x00one", "one", func(context.Context) (*c.ProviderAccountState, error) {
		t.Error("duplicate login launched another writer")
		return nil, nil
	})
	secondStarted := make(chan struct{})
	second := owner.begin("reauthenticate\x00one\x00account", "one", func(ctx context.Context) (*c.ProviderAccountState, error) {
		close(secondStarted)
		if ctx.Err() != nil {
			t.Error("cancel leaked into queued login")
		}
		return nil, nil
	})
	other := owner.begin("add\x00two", "two", func(context.Context) (*c.ProviderAccountState, error) { return nil, nil })
	if _, err := other(); err != nil {
		t.Fatal(err)
	}
	if owner.cancel("two") {
		t.Fatal("finished login retained cancellation ownership")
	}
	select {
	case <-secondStarted:
		t.Fatal("concurrent credential writers for one Provider")
	default:
	}
	if !owner.cancel("one") {
		t.Fatal("active login cannot be cancelled")
	}
	if _, err := first(); !errors.Is(err, context.Canceled) {
		t.Fatal("original waiter lost cancellation", err)
	}
	if _, err := duplicate(); !errors.Is(err, context.Canceled) {
		t.Fatal("duplicate waiter lost shared cancellation", err)
	}
	if _, err := second(); err != nil {
		t.Fatal(err)
	}
	if owner.cancel("one") {
		t.Fatal("completed login retained cancellation ownership")
	}
	retried := false
	retry := owner.begin("add\x00one", "one", func(context.Context) (*c.ProviderAccountState, error) { retried = true; return nil, nil })
	if _, err := retry(); err != nil || !retried {
		t.Fatal("failed login prevented retry", err)
	}
}

// Reauthentication must not replace credentials with a duplicate account or
// lose the prior credential on cancellation; success keeps durable ownership.
func TestAccountReauthenticationPreservesIdentityAndRollback(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	storage, err := OpenSQLiteStorage(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	parsed, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"reauth","kind":"codex","displayName":"Reauth","binaryPath":"codex","homePath":"~/.codex-reauth","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	config := *parsed
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"12345678-1234-4234-8234-123456789abc", "12345678-1234-4234-8234-123456789abd"}
	paths := make([]string, 2)
	for i, id := range ids {
		path := filepath.Join(root, "managed", "codex", config.InstanceID, id, "auth")
		paths[i] = path
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "auth.json"), []byte("previous"), 0600); err != nil {
			t.Fatal(err)
		}
		timestamp := "2026-11-07T00:00:00.000Z"
		workspace := fmt.Sprintf("workspace-%d", i)
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: fmt.Sprintf("user%d@example.com", i), WorkspaceID: &workspace, AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &ids[0]); err != nil {
		t.Fatal(err)
	}
	identity := providerAccountIdentity{Email: "changed@example.com"}
	duplicateWorkspace := "workspace-1"
	identity.WorkspaceID = &duplicateWorkspace
	var loginErr error
	credential := "replacement"
	var loginPath string
	auth := &accountAuthentication{storage: storage, owner: owner, login: func(_ context.Context, _ c.ProviderInstanceConfig, path string) (providerAccountIdentity, error) {
		loginPath = path
		if err := os.WriteFile(filepath.Join(path, "auth.json"), []byte(credential), 0600); err != nil {
			return providerAccountIdentity{}, err
		}
		return identity, loginErr
	}}
	for _, failure := range []string{"duplicate", "cancelled"} {
		if failure == "cancelled" {
			loginErr = context.Canceled
		}
		if _, err := auth.reauthenticate(config.InstanceID, ids[0])(); err == nil {
			t.Fatal("failed authentication succeeded", failure)
		}
		contents, err := os.ReadFile(filepath.Join(paths[0], "auth.json"))
		if err != nil || string(contents) != "previous" {
			t.Fatal("prior credential lost", err)
		}
		account, err := storage.GetProviderAccount(ids[0])
		if err != nil || account.Summary.Email != "user0@example.com" {
			t.Fatal("failed login replaced identity", err)
		}
	}
	loginErr = nil
	ownWorkspace := "workspace-0"
	identity.WorkspaceID = &ownWorkspace
	state, err := auth.reauthenticate(config.InstanceID, ids[0])()
	if err != nil || state.ActiveAccountID == nil || *state.ActiveAccountID != ids[0] {
		t.Fatal("successful login lost selection", err)
	}
	account, err := storage.GetProviderAccount(ids[0])
	if err != nil || account.Summary.Email != identity.Email || account.Summary.CreatedAt != "2026-11-07T00:00:00.000Z" {
		t.Fatal("successful login did not preserve durable identity ownership", err)
	}
	contents, err := os.ReadFile(filepath.Join(paths[0], "auth.json"))
	if err != nil || string(contents) != "replacement" {
		t.Fatal("successful credential was rolled back", err)
	}
	owner.snapshots.system = func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return c.ProviderSystemAccountSummary{}, errors.New("snapshot failed")
	}
	identity.Email = "persisted-before-snapshot@example.com"
	credential = "must roll back after snapshot failure"
	if _, err := auth.reauthenticate(config.InstanceID, ids[0])(); err == nil {
		t.Fatal("snapshot failure suppressed")
	}
	account, err = storage.GetProviderAccount(ids[0])
	if err != nil || account.Summary.Email != identity.Email {
		t.Fatal("post-persistence snapshot failure reverted durable identity", err)
	}
	contents, err = os.ReadFile(filepath.Join(paths[0], "auth.json"))
	if err != nil || string(contents) != "replacement" {
		t.Fatal("snapshot failure retained replacement credential", err)
	}

	owner.snapshots.system = func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return c.ProviderSystemAccountSummary{AuthStatus: "unknown"}, nil
	}
	if _, err := auth.add(config.InstanceID)(); err == nil {
		t.Fatal("duplicate workspace was added")
	}
	if _, err := os.Stat(loginPath); !os.IsNotExist(err) {
		t.Fatal("failed add retained managed credential directory", err)
	}
	unique := "workspace-2"
	identity.WorkspaceID = &unique
	identity.Email = "added@example.com"
	state, err = auth.add(config.InstanceID)()
	if err != nil || len(state.Accounts) != 3 || state.ActiveAccountID == nil || *state.ActiveAccountID != ids[0] {
		t.Fatal("add did not preserve existing account selection", err)
	}
	if _, err := os.Stat(loginPath); err != nil {
		t.Fatal("successful add removed its credentials", err)
	}
	loginErr = context.Canceled
	if _, err := auth.add(config.InstanceID)(); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled add succeeded", err)
	}
	if _, err := os.Stat(loginPath); !os.IsNotExist(err) {
		t.Fatal("cancelled add retained credentials", err)
	}
	accounts, err := storage.ListProviderAccounts(config.InstanceID)
	if err != nil || len(accounts) != 3 {
		t.Fatal("cancelled add changed durable account list", err)
	}

	// Instance deletion must clean only its own accounts, and refuse unsafe
	// stored auth paths even while deleting their stale database records.
	other := *parsed
	other.InstanceID = "other-provider"
	otherHome := "~/.codex-other-provider"
	other.HomePath = &otherHome
	if err := storage.UpsertProvider(other); err != nil {
		t.Fatal(err)
	}
	foreignPath := filepath.Join(root, "foreign-credentials")
	if err := os.MkdirAll(foreignPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreignPath, "auth.json"), []byte("must survive"), 0600); err != nil {
		t.Fatal(err)
	}
	sibling := accounts[0]
	sibling.Summary.AccountID = "12345678-1234-4234-8234-123456789abe"
	sibling.Summary.ProviderInstanceID = other.InstanceID
	sibling.AuthPath = foreignPath
	if _, err := storage.SaveProviderAccount(sibling); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveProviderAccountSelection(other.InstanceID, &sibling.Summary.AccountID); err != nil {
		t.Fatal(err)
	}
	corrupt := accounts[0]
	corrupt.AuthPath = foreignPath
	if _, err := storage.SaveProviderAccount(corrupt); err != nil {
		t.Fatal(err)
	}
	warned := false
	owner.removal.warn = func(string, error) { warned = true }
	if err := owner.RemoveAll(config.InstanceID); err != nil {
		t.Fatal(err)
	}
	remaining, err := storage.ListProviderAccounts(config.InstanceID)
	if err != nil || len(remaining) != 0 {
		t.Fatal("instance cleanup left durable accounts", err)
	}
	selected, err := storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil || selected != nil {
		t.Fatal("deleted instance retained account selection", err)
	}
	for _, account := range accounts {
		if account.Summary.AccountID == corrupt.Summary.AccountID {
			continue
		}
		if _, err := os.Stat(account.AuthPath); !os.IsNotExist(err) {
			t.Fatal("owned account credentials survived instance cleanup", err)
		}
	}
	preserved, err := storage.GetProviderAccount(sibling.Summary.AccountID)
	if err != nil || preserved == nil {
		t.Fatal("instance cleanup deleted another Provider account", err)
	}
	selected, err = storage.GetProviderAccountSelection(other.InstanceID)
	if err != nil || selected == nil || *selected != sibling.Summary.AccountID {
		t.Fatal("instance cleanup changed another Provider selection", err)
	}
	contents, err = os.ReadFile(filepath.Join(foreignPath, "auth.json"))
	if err != nil || string(contents) != "must survive" || !warned {
		t.Fatal("unsafe credential path was not protected", err)
	}
	if err := owner.RemoveAll("missing-provider"); err != nil {
		t.Fatal("missing Provider cleanup should be harmless", err)
	}
}

// Account creation must use scoped CLI credentials, collect the correct login
// identity, and stop accepting input after the interactive command completes.
func TestAccountLoginCommandScopesCredentialsAndPersistsIdentity(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"codex", "claude"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			storage, err := OpenSQLiteStorage(filepath.Join(root, "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = storage.Close() }()
			raw, _ := json.Marshal(map[string]any{"instanceId": "login", "kind": kind, "displayName": "Login", "binaryPath": "fixture-cli", "homePath": "~/.login-" + kind, "enabled": false})
			config, err := c.ParseProviderInstanceConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := storage.UpsertProvider(*config); err != nil {
				t.Fatal(err)
			}
			owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string {
				return map[string]string{"HOME": root, "HEARTH_REMOTE_RELAY": "1", "OPENAI_API_KEY": "must-not-inherit", "ANTHROPIC_API_KEY": "must-not-inherit"}
			}, ProviderAccountRuntimeEffects{
				CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
			})
			if err != nil {
				t.Fatal(err)
			}
			keychain := &ClaudeAccountKeychain{platform: "linux"}
			owner.removal.keychain = keychain
			owner.snapshots.keychain = keychain
			owner.snapshots.system = func(c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
				return c.ProviderSystemAccountSummary{AuthStatus: "unknown"}, nil
			}
			command := &accountLoginCommand{owner: owner}
			statusRead := false
			command.run = func(program string, args []string, options providers.AccountCommandOptions) (string, error) {
				env := map[string]string{}
				for _, entry := range options.Env {
					pair := strings.SplitN(entry, "=", 2)
					env[pair[0]] = pair[1]
				}
				path := env["CODEX_HOME"]
				removedKey := "OPENAI_API_KEY"
				if kind == "claude" {
					path = env["CLAUDE_CONFIG_DIR"]
					removedKey = "ANTHROPIC_API_KEY"
					if env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] != path {
						t.Error("Claude secure storage escaped managed account")
					}
				}
				if _, present := env[removedKey]; present {
					t.Error("login inherited API key instead of managed auth")
				}
				if !strings.HasPrefix(path, filepath.Join(root, "managed")+string(os.PathSeparator)) {
					t.Error("login did not use owned account directory")
				}
				if program != "fixture-cli" {
					t.Error("wrong Provider binary")
				}
				if strings.Join(args, " ") == "auth status --json" {
					statusRead = true
					if options.Interactive || options.OnInput != nil {
						t.Error("status command retained interactive ownership")
					}
					return `{"account":{"email":"status@example.com"},"email":"wrong@example.com","organizationUuid":"org-status"}`, nil
				}
				expected := "login --device-auth"
				if kind == "claude" {
					expected = "auth login --claudeai"
				}
				if strings.Join(args, " ") != expected {
					t.Error("wrong login invocation", args)
				}
				if found, err := options.CompletionProbe(); err != nil || found {
					t.Error("missing credential completed login")
				}
				var input string
				options.OnInput(func(value string) { input = value })
				defer options.OnInput(nil)
				if err := owner.logins.writeInput(config.InstanceID, "code"); err != nil || input != "code\n" {
					t.Error("login input lost", err)
				}
				name, content := "auth.json", `{"email":"codex@example.com","account_id":"workspace"}`
				if kind == "claude" {
					name = ".credentials.json"
					content = `{"claudeAiOauth":{"email":"fallback@example.com"}}`
				}
				if err := os.WriteFile(filepath.Join(path, name), []byte(content), 0600); err != nil {
					return "", err
				}
				if found, err := options.CompletionProbe(); err != nil || !found {
					t.Error("changed credential did not complete login")
				}
				return "", nil
			}
			owner.authentication.login = command.login
			state, err := owner.authentication.add(config.InstanceID)()
			if err != nil || len(state.Accounts) != 1 {
				t.Fatal("login did not persist account", err)
			}
			expectedEmail := "codex@example.com"
			if kind == "claude" {
				expectedEmail = "status@example.com"
				if !statusRead {
					t.Fatal("Claude status was not read")
				}
			}
			if state.Accounts[0].Email != expectedEmail {
				t.Fatal("wrong login identity persisted")
			}
			if err := owner.logins.writeInput(config.InstanceID, "late"); err == nil {
				t.Fatal("completed login accepted input")
			}

			if runtime.GOOS != "windows" {
				script := `#!/bin/sh
if [ "$1" != login ] || [ -n "${OPENAI_API_KEY+x}" ]; then exit 8; fi
printf '%s' '{"email":"process@example.com","account_id":"process-workspace"}' > "$CODEX_HOME/auth.json"
`
				if kind == "claude" {
					script = `#!/bin/sh
if [ -n "${ANTHROPIC_API_KEY+x}" ] || [ "$CLAUDE_CONFIG_DIR" != "$CLAUDE_SECURESTORAGE_CONFIG_DIR" ]; then exit 8; fi
if [ "$1 $2" = "auth login" ]; then
 printf '%s' '{"claudeAiOauth":{"email":"process@example.com"}}' > "$CLAUDE_CONFIG_DIR/.credentials.json"
elif [ "$1 $2" = "auth status" ]; then
 printf '%s' '{"account":{"email":"process@example.com"},"organizationUuid":"process-org"}'
else exit 9
fi
`
				}
				binary := filepath.Join(root, "isolated-provider")
				if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				config.BinaryPath = binary
				if err := storage.UpsertProvider(*config); err != nil {
					t.Fatal(err)
				}
				nativeCommand := &accountLoginCommand{owner: owner, run: providers.RunAccountCommand}
				owner.authentication.login = nativeCommand.login
				state, err = owner.authentication.add(config.InstanceID)()
				if err != nil || len(state.Accounts) != 2 {
					t.Fatal("real CLI process did not persist new account", err)
				}
				found := false
				for _, account := range state.Accounts {
					if account.Email == "process@example.com" {
						found = true
					}
				}
				if !found {
					t.Fatal("real CLI identity missing from durable snapshot")
				}
			}
		})
	}
}

// Cancelled/timed-out sign-ins must remain normal result statuses and must not
// trigger success refresh; discovery/quota failures cannot undo a saved login.
func TestAccountLoginResultPreservesCancellationAndRefreshBoundary(t *testing.T) {
	t.Parallel()
	refreshed := 0
	usage := make(chan string, 1)
	owner := &ProviderAccountRuntime{removal: &ProviderAccountRemoval{refresh: func(string) error { refreshed++; return errors.New("probe failed") }}, refreshAllAccountUsage: func(instance string) error { usage <- instance; return errors.New("quota failed") }}
	for _, status := range []string{"cancelled", "timed_out"} {
		result, err := owner.completeLogin("instance", func() (*c.ProviderAccountState, error) {
			return nil, &providers.AccountLoginError{Status: status, Message: "fixture"}
		})
		if err != nil || result.Status != status || result.State != nil {
			t.Fatal("login outcome lost", err)
		}
	}
	failure := errors.New("credential failure")
	if _, err := owner.completeLogin("instance", func() (*c.ProviderAccountState, error) { return nil, failure }); !errors.Is(err, failure) {
		t.Fatal("ordinary failure was converted to a normal outcome", err)
	}
	if refreshed != 0 || len(usage) != 0 {
		t.Fatal("failed login ran success effects")
	}
	state := &c.ProviderAccountState{ProviderInstanceID: "instance"}
	result, err := owner.completeLogin("instance", func() (*c.ProviderAccountState, error) { return state, nil })
	if err != nil || result.Status != "completed" || result.State != state || refreshed != 1 {
		t.Fatal("discovery failure invalidated completed login", err)
	}
	select {
	case instance := <-usage:
		if instance != "instance" {
			t.Fatal("quota refresh targeted wrong Provider")
		}
	case <-time.After(time.Second):
		t.Fatal("completed login omitted all-account refresh")
	}
}

// Codex plans report different window lengths. A ChatGPT Free account has a
// single 30-day window; dropping it would report the quota as unavailable.
func TestCodexQuotaKeepsEveryPlanWindow(t *testing.T) {
	t.Parallel()
	window := func(used, minutes float64) map[string]any {
		return map[string]any{"usedPercent": used, "windowDurationMins": minutes, "resetsAt": float64(1799726434)}
	}
	session, weekly := codexQuotaWindows(map[string]any{"primary": window(12, 43200), "secondary": nil})
	if session != nil || weekly == nil || weekly.WindowMinutes != 43200 || weekly.UsedPercent != 12 || weekly.ResetsAt == nil {
		t.Fatalf("Free plan window lost: session=%+v weekly=%+v", session, weekly)
	}
	session, weekly = codexQuotaWindows(map[string]any{"primary": window(30, 300), "secondary": window(60, 10080)})
	if session == nil || session.WindowMinutes != 300 || session.UsedPercent != 30 || weekly == nil || weekly.WindowMinutes != 10080 || weekly.UsedPercent != 60 {
		t.Fatalf("paid plan windows misplaced: session=%+v weekly=%+v", session, weekly)
	}
	session, weekly = codexQuotaWindows(map[string]any{"primary": window(5, 1440), "secondary": window(40, 4320)})
	if session == nil || session.WindowMinutes != 1440 || weekly == nil || weekly.WindowMinutes != 4320 || weekly.UsedPercent != 40 {
		t.Fatalf("second unmatched window dropped: session=%+v weekly=%+v", session, weekly)
	}
}

// Codex updates carry only the limits it has news of. Reading one as complete
// would hide a nearly used up week, and a model's own limit is not the account's.
func TestCodexLimitUpdatesKeepWhatTheyLeaveOut(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	configs, err := storage.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	config := configs[slices.IndexFunc(configs, func(config c.ProviderInstanceConfig) bool { return config.InstanceID == "codex" })]
	config.Enabled = true
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("limits")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	usage := NewProviderUsage(context.Background(), storage, nil, bus, NewProviderBackgroundPolicy(nil))
	t.Cleanup(usage.Close)
	for _, update := range []string{
		`{"limitId":"codex","primary":{"usedPercent":10,"windowDurationMins":300,"resetsAt":1799726434},"secondary":{"usedPercent":91,"windowDurationMins":10080,"resetsAt":1799726434}}`,
		`{"limitId":"codex","primary":{"usedPercent":12,"windowDurationMins":null},"secondary":null}`,
		`{"limitId":"codex_other","primary":{"usedPercent":100,"windowDurationMins":300}}`,
	} {
		usage.ingestCodexLimits(config, nil, json.RawMessage(`{"rateLimits":`+update+`}`))
	}
	value := usage.cache[providerQuotaKey("codex", nil)]
	if value.Session == nil || value.Session.UsedPercent != 12 || value.Session.WindowMinutes != 300 || value.Session.ResetsAt == nil {
		t.Fatalf("partial update misread the short window: %+v", value.Session)
	}
	if value.Weekly == nil || value.Weekly.UsedPercent != 91 {
		t.Fatalf("partial update dropped the week: %+v", value.Weekly)
	}
}

// A timed-out redemption already sent to Codex may have succeeded. Retrying
// after a Runtime restart must replay its ID, including repeated confirmation.
func TestCodexQuotaResetReplaysUncertainRequestAfterRestart(t *testing.T) {
	t.Parallel()
	t.Run("system", func(t *testing.T) { checkCodexQuotaResetReplay(t, false) })
	t.Run("managed", func(t *testing.T) { checkCodexQuotaResetReplay(t, true) })
}

func checkCodexQuotaResetReplay(t *testing.T, managed bool) {
	root := t.TempDir()
	systemHome := filepath.Join(root, ".codex")
	home := systemHome
	var account *string
	if managed {
		id := "12345678-1234-4234-8234-123456789abc"
		account = &id
		home = filepath.Join(root, "accounts", "codex", "codex", id, "auth")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	writeToken := func(token string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"tokens": map[string]string{"access_token": token, "account_id": "shared-workspace"}})
		if err := os.WriteFile(filepath.Join(home, "auth.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeToken("isolated-token")
	binary := filepath.Join(root, "codex")
	script := `#!/bin/sh
[ -f "$CODEX_HOME/auth.json" ] || exit 1
while IFS= read -r line; do
	case "$line" in
		*'"method":"initialize"'*) response='{}';;
		*'"method":"account/rateLimits/read"'*) response='{"rateLimits":{"primary":{"usedPercent":88,"windowDurationMins":300}},"rateLimitResetCredits":{"availableCount":1,"credits":[{"status":"available","expiresAt":"2030-01-01T00:00:00Z"}]}}';;
		*'"method":"account/read"'*) response='{"account":{"planType":"fixture"}}';;
		*) continue;;
	esac
	id=${line#*'"id":'}
	id=${id%%,*}
	printf '{"id":%s,"result":%s}\n' "$id" "$response"
done
`
	if runtime.GOOS == "windows" {
		t.Skip("test fixture uses POSIX shell")
	}
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, "quota.sqlite")
	ctx := context.Background()
	unresolvedHome := filepath.Join(root, "unused-home")
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: binary, HomePath: &unresolvedHome, LaunchArgs: []string{},
		EnvironmentVariables: json.RawMessage(`{"CODEX_HOME":"HEARTH_FIXTURE_CODEX_HOME"}`)}
	var sent []string
	newRuntime := func() (*ProviderUsage, *SQLiteStorage) {
		t.Helper()
		storage, err := OpenSQLiteStorage(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string {
			return map[string]string{"HOME": root, "PATH": "/usr/bin:/bin", "HEARTH_FIXTURE_CODEX_HOME": systemHome}
		}, ProviderAccountRuntimeEffects{
			CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil },
			RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
		})
		if err != nil {
			t.Fatal(err)
		}
		bus, err := NewRuntimeEventBus("reset")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(bus.Close)
		usage := NewProviderUsage(ctx, storage, owner, bus, NewProviderBackgroundPolicy(nil))
		usage.http.Transport = quotaTestTransport(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.String() != codexResetURL+"/consume" || request.Header.Get("Authorization") != "Bearer isolated-token" {
				t.Error("redemption used unexpected provider or credentials")
				return nil, errors.New("unexpected request")
			}
			var payload map[string]string
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				return nil, err
			}
			sent = append(sent, payload["redeem_request_id"])
			if len(sent) == 1 {
				return nil, errors.New("connection lost after request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":"already_redeemed"}`))}, nil
		})
		return usage, storage
	}
	usage, storage := newRuntime()
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	disableOtherDefaultProviders(t, storage, config.InstanceID)
	if account != nil {
		if err := os.WriteFile(filepath.Join(home, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+*account+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		summary := c.ProviderManagedAccountSummary{AccountID: *account, ProviderInstanceID: config.InstanceID, Provider: "codex",
			Email: "fixture@example.com", AuthStatus: "authenticated", CreatedAt: now, UpdatedAt: now, LastAuthenticatedAt: now}
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{Summary: summary, AuthPath: home}); err != nil {
			t.Fatal(err)
		}
		if err := storage.SaveProviderAccountSelection(config.InstanceID, account); err != nil {
			t.Fatal(err)
		}
	}
	values, err := usage.refresh(ctx, c.ProviderUsageRefresh{}, 0)
	if err != nil || len(values) != 1 || values[0].ResetCredits == nil || values[0].Session.UsedPercent != 88 {
		t.Fatalf("missing validated account quota: %+v, %v", values, err)
	}
	input := c.CodexResetCreditInput{ProviderInstanceID: config.InstanceID, AccountID: account, OfferRevision: values[0].ResetCredits.OfferRevision}
	if _, err = usage.consume(ctx, input); err == nil {
		t.Fatal("lost response was reported as successful")
	}
	usage.Close()
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	usage, storage = newRuntime()
	defer func() { _ = storage.Close() }()
	defer usage.Close()
	writeToken("another-user-in-the-same-workspace")
	value, err := usage.consume(ctx, input)
	if err != nil || value.(*c.CodexResetCreditResult).Reason != "accountChanged" || len(sent) != 1 {
		t.Fatalf("uncertain redemption crossed account ownership: %+v, %v", value, err)
	}
	values, err = usage.refresh(ctx, c.ProviderUsageRefresh{}, 0)
	if err != nil || len(values) != 1 || values[0].ResetCredits == nil || values[0].ResetCredits.OfferRevision == input.OfferRevision {
		t.Fatalf("a new account with identical quota inherited the old confirmation: %+v, %v", values, err)
	}
	writeToken("isolated-token")
	value, err = usage.consume(ctx, input)
	if err != nil || value.(*c.CodexResetCreditResult).Outcome != "alreadyRedeemed" || len(sent) != 2 || sent[0] == "" || sent[0] != sent[1] {
		t.Fatalf("uncertain redemption failed to replay the request: %v", err)
	}
	if _, err = usage.consume(ctx, input); err != nil || len(sent) != 2 {
		t.Fatal("duplicate confirmation sent a third redemption", err)
	}
}

// Turning automatic refresh off means no Provider is asked for usage until the
// user opens the usage panel or presses refresh.
func TestUsageIsReadOnlyOnRequestWhenAutomaticRefreshIsOff(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("test fixture uses POSIX shell")
	}
	root := t.TempDir()
	asked, binary := filepath.Join(root, "asked"), filepath.Join(root, "codex")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n: > '"+asked+"'\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSQLiteStorage(filepath.Join(root, "quota.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: binary, LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	disableOtherDefaultProviders(t, storage, config.InstanceID)
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.AutoRefreshUsage = false
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string {
		return map[string]string{"HOME": root, "PATH": "/usr/bin:/bin"}
	}, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil },
		RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("automatic")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	usage := NewProviderUsage(context.Background(), storage, owner, bus, NewProviderBackgroundPolicy(nil))
	defer usage.Close()
	usage.started.Store(true)
	usage.refreshAfterClaudeTurn("codex", nil)
	_ = usage.RefreshAllAccounts("codex")
	handle := func(method, params string) {
		t.Helper()
		if _, err := usage.Handle(context.Background(), c.Request{Method: "provider.accounts.usage." + method, Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
	}
	handle("list", `{}`)
	usage.workers.Wait()
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatal("usage was read without a request", err)
	}
	handle("refresh", `{}`)
	if _, err := os.Stat(asked); err != nil {
		t.Fatal("a requested refresh did not read usage", err)
	}
	// A sign-in can replace the account's owner. No read follows, so the
	// desktop must be told to drop the previous owner's usage.
	events := bus.Subscribe()
	if err := usage.RefreshAllAccounts("codex"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	event, err := events.Next(ctx)
	if err != nil || event.Event.ProviderUsage == nil || event.Event.ProviderUsage.ProviderInstanceID != "codex" || event.Event.ProviderUsage.Status != c.ProviderUsageUnread {
		t.Fatalf("the previous owner's usage was not cleared: %+v, %v", event.Event.ProviderUsage, err)
	}
}

type quotaTestTransport func(*http.Request) (*http.Response, error)

func TestCodexResetAttemptSurvivesUnrelatedTransactionRollback(t *testing.T) {
	t.Parallel()
	storage, err := OpenSQLiteStorage(filepath.Join(t.TempDir(), "quota.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	key := providerUsageKey{instance: "codex"}
	if err := storage.UpsertProvider(c.ProviderInstanceConfig{InstanceID: key.instance, Kind: "codex", DisplayName: "Codex", BinaryPath: "codex",
		LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage("{}")}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	storage.mu.Lock()
	if _, err := storage.conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		storage.mu.Unlock()
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		saved <- storage.saveResetAttempt(ctx, key, "durable-request", "offer")
	}()
	<-started
	var premature bool
	select {
	case err = <-saved:
		premature = true
	case <-time.After(100 * time.Millisecond):
	}
	_, rollbackErr := storage.conn.ExecContext(ctx, "ROLLBACK")
	storage.mu.Unlock()
	if !premature {
		err = <-saved
	}
	if rollbackErr != nil || err != nil {
		t.Fatalf("test transaction did not settle: %v, %v", rollbackErr, err)
	}
	request, _, err := storage.readResetAttempt(ctx, key)
	if premature || err != nil || request != "durable-request" {
		t.Fatalf("request was not committed independently: %q, %v", request, err)
	}
}

func (f quotaTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// disableOtherDefaultProviders turns off the default instances a test does not
// install, since every default instance exists whether or not it is written.
func disableOtherDefaultProviders(t *testing.T, storage *SQLiteStorage, keep ...string) {
	t.Helper()
	for _, entry := range providerDefaultInstances {
		if slices.Contains(keep, entry.ID) {
			continue
		}
		config, _ := storage.ProviderSettings().Instance(entry.ID)
		config.Enabled = false
		if err := storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
	}
}
