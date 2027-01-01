package runtime

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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

// Synchronizing shared choices must not switch the managed identity, share
// credentials, state backups or running sessions, or erase account-specific
// project state, and a new account must not start in Claude's first-run setup.
func TestClaudeAccountConfigPreservesIdentityAndProjectState(t *testing.T) {
	t.Parallel()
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
	write(sharedState, `{"oauthAccount":{"email":"shared@example.com"},"hasCompletedOnboarding":true,"theme":"dark","mcpServers":{"shared":{"command":"shared-server"}},"projects":{"/repo":{"hasTrustDialogAccepted":true,"mcpServers":{"project":{}},"identityOnly":"wrong"},"/owned":{"hasTrustDialogAccepted":false},"/ignored":null}}`)
	write(filepath.Join(shared, ".credentials.json"), "shared-credential")
	write(filepath.Join(shared, ".config.json"), "shared-private-config")
	write(filepath.Join(shared, "settings.json"), `{"sharedSetting":true}`)
	for _, name := range []string{"backups", "sessions", "projects"} {
		if err := os.MkdirAll(filepath.Join(shared, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(shared, "backups", ".claude.json.backup"), `{"oauthAccount":{"email":"shared@example.com"}}`)
	write(managedState, `{"oauthAccount":{"email":"managed@example.com"},"accountSecret":"managed-only","projects":{"/repo":{"enabledMcpjsonServers":["keep"],"identityOnly":"owned"},"/owned":{"hasTrustDialogAccepted":true},"/private":{"localOnly":true}}}`)
	write(filepath.Join(managed, ".credentials.json"), "managed-credential")
	// An earlier layout linked the state backups into the account.
	if err := os.Symlink(filepath.Join(shared, "backups"), filepath.Join(managed, "backups")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	owner := NewClaudeAccountConfig()
	if err := owner.Prepare(shared, sharedState, managed); err != nil {
		t.Fatal(err)
	}
	next := readClaudeStateObject(managedState)
	if next["oauthAccount"].(map[string]any)["email"] != "managed@example.com" || next["accountSecret"] != "managed-only" {
		t.Fatal("shared state replaced managed identity")
	}
	if next["hasCompletedOnboarding"] != true || next["theme"] != "dark" {
		t.Fatal("new account starts in Claude's first-run setup", next)
	}
	projects := next["projects"].(map[string]any)
	project := projects["/repo"].(map[string]any)
	if project["hasTrustDialogAccepted"] != true || project["identityOnly"] != "owned" || project["enabledMcpjsonServers"] == nil || projects["/private"] == nil {
		t.Fatal("project merge crossed ownership or erased omitted fields", projects)
	}
	if projects["/owned"].(map[string]any)["hasTrustDialogAccepted"] != true {
		t.Fatal("shared state revoked a folder the account trusted")
	}
	// The shared directory had only projects: what else a conversation needs,
	// as the files it can restore, must not stay with one account.
	for _, name := range claudeConversationDirectories {
		if target, linked := accountLinkTarget(filepath.Join(managed, name)); !linked || !sameAccountPath(target, filepath.Join(shared, name)) {
			t.Fatal("a conversation leaves its data with one account", name)
		}
	}
	for _, name := range []string{"backups", "sessions"} {
		if _, err := os.Lstat(filepath.Join(managed, name)); !os.IsNotExist(err) {
			t.Fatal("account shares another account's runtime state", name, err)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(managed, "settings.json")); err != nil || string(raw) != `{"sharedSetting":true}` {
		t.Fatal("account lost shared settings", err)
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
	next["accountSecret"], next["theme"] = "new-login", "light"
	encoded, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	write(managedState, string(encoded))
	write(sharedState, `{"theme":"dark","verbose":true,"projects":{}}`)
	if err := owner.Prepare(shared, sharedState, managed); err != nil {
		t.Fatal(err)
	}
	next = readClaudeStateObject(managedState)
	if next["accountSecret"] != "new-login" {
		t.Fatal("cached synchronization reverted new account identity")
	}
	if next["theme"] != "light" || next["verbose"] != true {
		t.Fatal("a preference chosen in the account was replaced", next)
	}
}

// Future executions must honor explicit system-default choice, reject foreign
// accounts, and remove API-key overrides when a managed identity is selected.
// A managed account signs in from its own home and shares the instance's
// sessions: conversations it kept itself move into the shared home.
func TestProviderAccountExecutionSelectionAndEnvironmentOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.MkdirAll(shared, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"instanceId": "execution-provider", "kind": "codex", "displayName": "Provider", "enabled": true, "binaryPath": "codex", "homePath": shared, "environmentVariables": []map[string]string{{"name": "OPENAI_API_KEY", "value": "isolated-token"}}})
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
	if err := os.MkdirAll(filepath.Join(owned, "sessions", "2026"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owned, "sessions", "2026", "rollout.jsonl"), []byte("account-history"), 0600); err != nil {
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
	source := map[string]string{"HOME": root, "OPENAI_API_KEY": "ambient-token"}
	owner := NewProviderAccountExecutions(storage, filepath.Join(root, "accounts"), root, root, func() map[string]string { return source })
	result, err := owner.Resolve(*config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.AccountID == nil || *result.AccountID != id || result.Config.HomePath == nil || *result.Config.HomePath != shared {
		t.Fatal("managed execution home lost")
	}
	if history, err := os.ReadFile(filepath.Join(shared, "sessions", "2026", "rollout.jsonl")); err != nil || string(history) != "account-history" {
		t.Fatal("the account's conversation did not reach the shared sessions", err)
	}
	env, err := BuildProviderEnvironment(result.Config, source, result.EnvironmentOverrides, root, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := env["OPENAI_API_KEY"]; exists {
		t.Fatal("managed account inherited instance API key")
	}
	if env["CODEX_HOME"] != owned || env["CODEX_SQLITE_HOME"] != shared {
		t.Fatal("managed execution does not sign in from its own home over the shared one")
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
	selector := NewProviderAccountSelection(owner, NewProviderAccountSnapshots(storage, owner, NewClaudeAccountKeychain(), func(config c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return owner.ReadSystemAccount(config, NewClaudeAccountKeychain())
	}), &KeyedOperationQueue{}, func(string) error { return errors.New("discovery failed") }, func(_ string, selected *string) error { usage <- selected; return errors.New("quota failed") })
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
	removal := NewProviderAccountRemoval(storage, owner, NewProviderAccountSnapshots(storage, owner, NewClaudeAccountKeychain(), func(config c.ProviderInstanceConfig) (c.ProviderSystemAccountSummary, error) {
		return owner.ReadSystemAccount(config, NewClaudeAccountKeychain())
	}), &KeyedOperationQueue{}, &ClaudeAccountKeychain{platform: "linux"}, func(string, string) error {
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
	if err := createAccountLink(shared, filepath.Join(owned, "shared-reference")); err != nil {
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
			variables := []map[string]string{}
			source := map[string]string{"HOME": root}
			for _, key := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "AWS_BEARER_TOKEN_BEDROCK"} {
				variables = append(variables, map[string]string{"name": key, "value": "isolated-token"})
			}
			if relocated {
				shared = filepath.Join(root, "relocated")
				statePath = filepath.Join(shared, ".claude.json")
				variables = append(variables, map[string]string{"name": "CLAUDE_CONFIG_DIR", "value": shared})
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
			raw, _ := json.Marshal(map[string]any{"instanceId": "claude-account", "kind": "claude", "displayName": "Claude", "enabled": true, "binaryPath": "claude", "homePath": home, "environmentVariables": variables})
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
			variables := []map[string]string{}
			expected := legacyClaudeKeychainService
			if relocated {
				dir = filepath.Join(home, "custom")
				statePath = filepath.Join(dir, ".claude.json")
				variables = append(variables, map[string]string{"name": "CLAUDE_CONFIG_DIR", "value": dir})
				expected = claudeAccountKeychainService(dir)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(statePath, []byte(`{"oauthAccount":{"emailAddress":" user@example.com ","organizationName":" Team "}}`), 0600); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"instanceId": "system-claude", "kind": "claude", "displayName": "System", "enabled": true, "binaryPath": "claude", "homePath": home, "environmentVariables": variables})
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
	auth := &accountAuthentication{storage: storage, owner: owner, login: func(_ context.Context, _ c.ProviderInstanceConfig, path string, _ accountLoginRequest) (providerAccountIdentity, error) {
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
		if _, err := auth.reauthenticate(config.InstanceID, ids[0], false)(); err == nil {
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
	state, err := auth.reauthenticate(config.InstanceID, ids[0], false)()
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
	if _, err := auth.reauthenticate(config.InstanceID, ids[0], false)(); err == nil {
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
	if _, err := auth.add(config.InstanceID, accountLoginRequest{})(); err == nil {
		t.Fatal("duplicate workspace was added")
	}
	if _, err := os.Stat(loginPath); !os.IsNotExist(err) {
		t.Fatal("failed add retained managed credential directory", err)
	}
	unique := "workspace-2"
	identity.WorkspaceID = &unique
	identity.Email = "added@example.com"
	state, err = auth.add(config.InstanceID, accountLoginRequest{})()
	if err != nil || len(state.Accounts) != 3 || state.ActiveAccountID == nil || *state.ActiveAccountID != ids[0] {
		t.Fatal("add did not preserve existing account selection", err)
	}
	if _, err := os.Stat(loginPath); err != nil {
		t.Fatal("successful add removed its credentials", err)
	}
	loginErr = context.Canceled
	if _, err := auth.add(config.InstanceID, accountLoginRequest{})(); !errors.Is(err, context.Canceled) {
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
				return map[string]string{"HOME": root, "OPENAI_API_KEY": "must-not-inherit", "ANTHROPIC_API_KEY": "must-not-inherit"}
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
			state, err := owner.authentication.add(config.InstanceID, accountLoginRequest{Remote: true})()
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
			if runtime.GOOS == "windows" {
				binary += ".cmd"
				script = "@if not \"%1\"==\"login\" exit /b 8\r\n@if defined OPENAI_API_KEY exit /b 8\r\n" +
					"@>\"%CODEX_HOME%\\auth.json\" echo {\"email\":\"process@example.com\",\"account_id\":\"process-workspace\"}\r\n"
				if kind == "claude" {
					script = "@if defined ANTHROPIC_API_KEY exit /b 8\r\n@if not \"%CLAUDE_CONFIG_DIR%\"==\"%CLAUDE_SECURESTORAGE_CONFIG_DIR%\" exit /b 8\r\n@if \"%2\"==\"status\" goto status\r\n" +
						"@>\"%CLAUDE_CONFIG_DIR%\\.credentials.json\" echo {\"claudeAiOauth\":{\"email\":\"process@example.com\"}}\r\n@exit /b 0\r\n" +
						":status\r\n@echo {\"account\":{\"email\":\"process@example.com\"},\"organizationUuid\":\"process-org\"}\r\n"
				}
			}
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			config.BinaryPath = binary
			if err := storage.UpsertProvider(*config); err != nil {
				t.Fatal(err)
			}
			nativeCommand := &accountLoginCommand{owner: owner, run: providers.RunAccountCommand}
			owner.authentication.login = nativeCommand.login
			state, err = owner.authentication.add(config.InstanceID, accountLoginRequest{Remote: true})()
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

// The desktop learns of a background read only from its event. Every Provider whose
// usage Hearth reads must get through, or the status bar shows none or an old one.
func TestBackgroundUsageReachesTheDesktop(t *testing.T) {
	t.Parallel()
	bus, err := NewRuntimeEventBus("usage")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	usage := NewProviderUsage(t.Context(), nil, nil, bus, nil)
	t.Cleanup(usage.Close)
	events := bus.Subscribe()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, kind := range c.ProviderKinds {
		if !c.ProviderReportsUsage(kind) {
			continue
		}
		usage.publish(c.ProviderAccountUsage{ProviderInstanceID: kind, Provider: kind, Status: "ok", UpdatedAt: time.Now().UTC(), Weekly: &c.ProviderUsageWindow{UsedPercent: 20}})
		event, err := events.Next(ctx)
		if err != nil || event.Event.ProviderUsage == nil || event.Event.ProviderUsage.Provider != kind || event.Event.ProviderUsage.Weekly == nil {
			t.Fatalf("the usage of %s did not reach the desktop: %+v, %v", kind, event.Event.ProviderUsage, err)
		}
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
		EnvironmentVariables: []c.ProviderEnvironmentVariable{{Name: "CODEX_HOME", Value: systemHome}}}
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

// Turning automatic refresh off means a Provider is asked for usage once when
// Hearth starts, and then only when the user opens the usage panel or presses
// refresh.
func TestUsageIsReadAtStartupAndOnRequestWhenAutomaticRefreshIsOff(t *testing.T) {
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
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: binary, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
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
	events := bus.Subscribe()
	usage.Start()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The stand-in fails, so the startup read ends with a reading that says so.
	for status := ""; status != "unavailable" && status != "error"; {
		event, err := events.Next(ctx)
		if err != nil {
			t.Fatal("usage was not read at startup", err)
		}
		if value := event.Event.ProviderUsage; value != nil {
			status = value.Status
		}
	}
	if err := os.Remove(asked); err != nil {
		t.Fatal("the startup read did not ask the Provider", err)
	}
	usage.refreshAfterTurn("codex", nil)
	_ = usage.RefreshAllAccounts("codex")
	handle := func(method, params string) {
		t.Helper()
		if _, err := usage.Handle(context.Background(), c.Request{Method: "provider.accounts.usage." + method, Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
	}
	handle("list", `{}`)
	time.Sleep(200 * time.Millisecond) // An unwanted read would start by now.
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatal("usage was read without a request", err)
	}
	handle("refresh", `{}`)
	if _, err := os.Stat(asked); err != nil {
		t.Fatal("a requested refresh did not read usage", err)
	}
	// A sign-in can replace the account's owner. No read follows, so the
	// desktop must be told to drop the previous owner's usage.
	events = bus.Subscribe()
	if err := usage.RefreshAllAccounts("codex"); err != nil {
		t.Fatal(err)
	}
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
		LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}); err != nil {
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

// When an account reaches its limit, automatic switching moves the work, and
// the default if it was on that account, to the next account in the
// rotation that can work: paused accounts, accounts waiting for their own
// limit and accounts that are not signed in are passed over. With none left
// the instance stays where it is and says when the first account returns.
func TestAccountRotationSkipsAccountsThatCannotWork(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	storage, err := OpenSQLiteStorage(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	parsed, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"rotation","kind":"codex","displayName":"Rotation","binaryPath":"codex","homePath":"~/.codex-rotation","enabled":false,"accountSwitching":"automatic"}`))
	if err != nil {
		t.Fatal(err)
	}
	config := *parsed
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	changes := 0
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
		Changed: func(string) { changes++ },
	})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"12345678-1234-4234-8234-12345678900a", "12345678-1234-4234-8234-12345678900b", "12345678-1234-4234-8234-12345678900c", "12345678-1234-4234-8234-12345678900d"}
	for i, id := range ids {
		path := filepath.Join(root, "managed", "codex", config.InstanceID, id, "auth")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(config.InstanceID+"\n"+id+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		// The third account never finished signing in.
		if i != 2 {
			if err := os.WriteFile(filepath.Join(path, "auth.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		timestamp := fmt.Sprintf("2026-11-07T00:00:0%d.000Z", i)
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: config.InstanceID, Provider: "codex", Email: fmt.Sprintf("user%d@example.com", i), AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &ids[0]); err != nil {
		t.Fatal(err)
	}
	// The system sign-in has no credentials in this home, so it is passed
	// over too.
	if _, err := owner.arrange(c.ProviderAccountRotationInput{ProviderInstanceID: config.InstanceID, Entries: []c.ProviderAccountArrangement{
		{AccountID: &ids[0]}, {AccountID: &ids[1], Paused: true}, {AccountID: nil}, {AccountID: &ids[2]}, {AccountID: &ids[3]},
	}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := json.Marshal(c.RuntimeEvent{Type: "provider.accounts.changed"}); err != nil {
		t.Fatal(err)
	} else if _, err := c.ParseRuntimeEvent(raw); err != nil {
		t.Fatal("the desktop cannot be told of a switch", err)
	}
	reset := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	limit, err := owner.LimitReached(config.InstanceID, &ids[0], &reset, "")
	if err != nil || !limit.Switched || limit.Next == nil || *limit.Next != ids[3] {
		t.Fatalf("switched to %+v, want the next account that can work: %v", limit, err)
	}
	if active, _ := owner.executions.ActiveAccountID(config.InstanceID); active == nil || *active != ids[3] {
		t.Fatal("new work stays on the limited default account", active)
	}
	if changes == 0 {
		t.Fatal("the desktop was not told the accounts changed")
	}
	limit, err = owner.LimitReached(config.InstanceID, &ids[3], nil, "")
	if err != nil || limit.Switched || !limit.Exhausted || limit.EarliestReset == nil {
		t.Fatalf("an account that cannot work was used: %+v %v", limit, err)
	}
	if at, err := time.Parse(time.RFC3339Nano, *limit.EarliestReset); err != nil || time.Until(at) > 2*time.Hour+time.Minute || time.Until(at) < time.Hour {
		t.Fatal("the earliest return is not the first account's reset", *limit.EarliestReset, err)
	}
	if active, _ := owner.executions.ActiveAccountID(config.InstanceID); active == nil || *active != ids[3] {
		t.Fatal("an exhausted rotation moved the default", active)
	}
	state, err := owner.snapshots.Snapshot(config)
	if err != nil {
		t.Fatal(err)
	}
	cooling := 0
	for _, entry := range state.Rotation {
		if entry.CooldownUntil != nil {
			cooling++
		}
	}
	if cooling != 2 {
		t.Fatal("limits were not shown on the accounts that reached them", state.Rotation)
	}

	cooldown := func(key string) *string {
		t.Helper()
		rows, err := storage.ListProviderAccountRotation(config.InstanceID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.key == key {
				return row.cooldownUntil
			}
		}
		return nil
	}
	// A limit reached after an earlier one ended waits anew, or the account
	// would be picked again at once.
	past := time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	if err := storage.SaveProviderAccountCooldown(config.InstanceID, ids[3], &past); err != nil {
		t.Fatal(err)
	}
	// A sign-in waits on the person; work that reached its limit does not.
	signingIn, signedIn := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = owner.queue.Run(config.InstanceID, func() (any, error) { close(signingIn); <-signedIn; return nil, nil })
	}()
	<-signingIn
	reached := make(chan error, 1)
	go func() {
		_, err := owner.LimitReached(config.InstanceID, &ids[3], nil, "")
		reached <- err
	}()
	select {
	case err := <-reached:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a limited Chat waited for a sign-in")
	}
	close(signedIn)
	until := cooldown(ids[3])
	if until == nil || *until <= time.Now().UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Fatal("an ended limit was taken for the new one", until)
	}
	if err := owner.LimitLifted(config.InstanceID, &ids[3]); err != nil || cooldown(ids[3]) != nil {
		t.Fatal("an account with room again still waits", err)
	}
	if _, err := storage.deleteProvider(config.InstanceID); err != nil {
		t.Fatal(err)
	}
	if rows, err := storage.ListProviderAccountRotation(config.InstanceID); err != nil || len(rows) != 0 {
		t.Fatal("a new instance of this ID would inherit the deleted one's limits", rows, err)
	}
}

// A usage reading limits its account only while the window it read runs, and
// only once: one shown again after a failed read says nothing new.
func TestUsageReadingLimitsOnlyItsOwnWindow(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ended, running, failed := now.Add(-time.Minute), now.Add(time.Hour), "offline"
	full := func(reset time.Time) c.ProviderAccountUsage {
		return c.ProviderAccountUsage{Status: "ok", Session: &c.ProviderUsageWindow{UsedPercent: 100, ResetsAt: &reset}}
	}
	if _, exhausted := ProviderUsageExhausted(full(running), now); !exhausted {
		t.Fatal("a used up window does not limit its account")
	}
	if _, exhausted := ProviderUsageExhausted(full(ended), now); exhausted {
		t.Fatal("a window that has reset limits its account again")
	}
	kept := full(running)
	kept.Error = &failed
	if _, exhausted := ProviderUsageExhausted(kept, now); exhausted {
		t.Fatal("a failed read reported a limit")
	}
}

// Pi work continues only on an account signed in to its model's provider.
func TestPiRotationKeepsTheModelProvider(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	storage := sqliteOpen(t, filepath.Join(root, "state.sqlite"))
	config, _ := storage.ProviderSettings().Instance("pi")
	agent := filepath.Join(root, "agent")
	config.AgentDir, config.AccountSwitching = &agent, c.ProviderAccountSwitchingAutomatic
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"12345678-1234-4234-8234-12345678900a", "12345678-1234-4234-8234-12345678900b", "12345678-1234-4234-8234-12345678900c"}
	for i, backend := range []string{"anthropic", "deepseek", "anthropic"} {
		path := filepath.Join(root, "managed", "pi", "pi", ids[i], "auth")
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte("pi\n"+ids[i]+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "auth.json"), []byte(`{"`+backend+`":{"type":"api_key"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		at := fmt.Sprintf("2026-11-07T00:00:0%d.000Z", i)
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: ids[i], ProviderInstanceID: "pi", Provider: "pi", Backends: []string{backend}, AuthStatus: "authenticated", CreatedAt: at, UpdatedAt: at, LastAuthenticatedAt: at}}); err != nil {
			t.Fatal(err)
		}
	}
	// A model whose key every account shares gains nothing from a switch.
	if limit, err := owner.LimitReached("pi", &ids[0], nil, "custom"); err != nil || limit.Switched || limit.Exhausted {
		t.Fatalf("a shared key's limit moved the work: %+v %v", limit, err)
	}
	limit, err := owner.LimitReached("pi", &ids[0], nil, "anthropic")
	if err != nil || !limit.Switched || limit.Next == nil || *limit.Next != ids[2] {
		t.Fatalf("the work moved to %+v, which cannot run its model: %v", limit, err)
	}
}

// An instance that earlier releases signed in from a shadow home keeps that
// sign-in: it becomes an account of the instance and its default, the
// setting goes, and the shadow home's directory is left where it is.
func TestLegacyShadowHomeBecomesDefaultAccount(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	shadow := filepath.Join(root, "shadow")
	if err := os.MkdirAll(shadow, 0700); err != nil {
		t.Fatal(err)
	}
	credential := `{"email":"shadow@example.com","tokens":{}}`
	if err := os.WriteFile(filepath.Join(shadow, "auth.json"), []byte(credential), 0600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.toml")
	own := "[providers.instances.work]\nkind = 'codex'\nname = 'Work'\ncommand = 'codex'\nhome = '~/.codex-work'\nshadow_home = '" + filepath.ToSlash(shadow) + "'\n"
	if err := os.WriteFile(configPath, []byte(own), 0600); err != nil {
		t.Fatal(err)
	}
	storage := sqliteOpen(t, filepath.Join(root, "hearth.sqlite3"))
	if problem := storage.ProviderSettings().Error(); problem != nil {
		t.Fatal("an earlier release's setting made the file unusable", problem)
	}
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		owner.ImportLegacyShadowHomes(storage.ProviderSettings())
	}
	accounts, err := storage.ListProviderAccounts("work")
	if err != nil || len(accounts) != 1 || accounts[0].Summary.Email != "shadow@example.com" {
		t.Fatal("the shadow home's sign-in did not become one account", accounts, err)
	}
	if active, _ := owner.executions.ActiveAccountID("work"); active == nil || *active != accounts[0].Summary.AccountID {
		t.Fatal("new work does not sign in as the shadow home did", active)
	}
	if raw, _ := os.ReadFile(filepath.Join(accounts[0].AuthPath, "auth.json")); string(raw) != credential {
		t.Fatal("the account lost the shadow home's credential")
	}
	if raw, _ := os.ReadFile(configPath); strings.Contains(string(raw), "shadow_home") || !strings.Contains(string(raw), "home = '~/.codex-work'") {
		t.Fatal("the setting stayed or the instance changed", string(raw))
	}
	if raw, _ := os.ReadFile(filepath.Join(shadow, "auth.json")); string(raw) != credential {
		t.Fatal("the shadow home's own files were touched")
	}
}

// A shadow home that signed in with an API key has no email. The key still
// becomes an account; a sign-in that cannot be read keeps the setting, also
// when the instance is saved meanwhile.
func TestLegacyShadowHomeWithoutEmailIsKept(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	shadow := filepath.Join(root, "shadow")
	if err := os.MkdirAll(shadow, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(root, "config.toml")
	write(configPath, "[providers.instances.work]\nkind = 'codex'\nname = 'Work'\ncommand = 'codex'\nhome = '~/.codex-work'\nshadow_home = '"+filepath.ToSlash(shadow)+"'\nenv = { TOKEN = '$MY_TOKEN' }\n")
	write(filepath.Join(shadow, "auth.json"), "damaged")
	storage := sqliteOpen(t, filepath.Join(root, "hearth.sqlite3"))
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	owner.ImportLegacyShadowHomes(storage.ProviderSettings())
	work, _ := storage.ProviderSettings().Instance("work")
	work.DisplayName = "Renamed"
	if err := storage.UpsertProvider(work); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(configPath); !strings.Contains(string(raw), "shadow_home") || !strings.Contains(string(raw), "$MY_TOKEN") || !strings.Contains(string(raw), "Renamed") {
		t.Fatal("saving the instance dropped what has not moved yet", string(raw))
	}
	credential := `{"auth_mode":"apikey","OPENAI_API_KEY":"fixture-key"}`
	write(filepath.Join(shadow, "auth.json"), credential)
	owner.ImportLegacyShadowHomes(storage.ProviderSettings())
	accounts, err := storage.ListProviderAccounts("work")
	if err != nil || len(accounts) != 1 || accounts[0].Summary.Name == nil {
		t.Fatal("the API key did not become an account", accounts, err)
	}
	if raw, _ := os.ReadFile(filepath.Join(accounts[0].AuthPath, "auth.json")); string(raw) != credential {
		t.Fatal("the account lost the API key")
	}
	if raw, _ := os.ReadFile(configPath); strings.Contains(string(raw), "shadow_home") {
		t.Fatal("the setting stayed after its sign-in moved", string(raw))
	}
}

// An account of an earlier release kept its conversations to itself. They are
// in the shared home before any account is used, so that a Chat moved to
// another account finds its own.
func TestEarlierAccountsShareTheirConversationsAtStartup(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	storage := sqliteOpen(t, filepath.Join(root, "state.sqlite"))
	home := filepath.Join(root, "codex")
	config, _ := storage.ProviderSettings().Instance("codex")
	config.HomePath = &home
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, at := "12345678-1234-4234-8234-12345678900a", "2026-11-07T00:00:00.000Z"
	path := filepath.Join(root, "managed", "codex", "codex", id, "auth")
	rollout := filepath.Join("sessions", "2026", "11", "07", "rollout-own.jsonl")
	for name, value := range map[string]string{managedProviderAccountMarker: "codex\n" + id + "\n", "auth.json": "{}", rollout: "own"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(path, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: "codex", Provider: "codex", Email: "user@example.com", AuthStatus: "authenticated", CreatedAt: at, UpdatedAt: at, LastAuthenticatedAt: at}}); err != nil {
		t.Fatal(err)
	}
	owner.PrepareAccounts()
	if raw, _ := os.ReadFile(filepath.Join(home, rollout)); string(raw) != "own" {
		t.Fatal("the account's conversation is not in the shared home")
	}
}

// A sign-in on an SSH host opens no browser there, which Pi takes only for an
// account: an API key asks for none.
func TestPiKeySignInRunsOnAnSSHHost(t *testing.T) {
	t.Parallel()
	for _, key := range []bool{true, false} {
		var args []string
		command := &accountLoginCommand{owner: &ProviderAccountRuntime{logins: newAccountLoginTasks(&KeyedOperationQueue{}), executions: &ProviderAccountExecutions{}}, runTerminal: func(_ context.Context, launched []string, _ string, _ []string, _ time.Duration, _ func(string), _ func(func(string))) error {
			args = launched
			return errors.New("ended")
		}}
		_, _ = command.loginPi(t.Context(), c.ProviderInstanceConfig{InstanceID: "pi", BinaryPath: "pi"}, t.TempDir(), nil, accountLoginRequest{Backend: "anthropic", APIKey: key, Remote: true})
		if len(args) == 0 || slices.Contains(args, "--no-browser") == key || slices.Contains(args, "--api-key") != key {
			t.Fatalf("an SSH host runs %q", args)
		}
	}
}

// A shadow home stood for the instance's own sign-in: work that ran there goes
// on as its account. The default account the person chose stays, and so does
// the work of an SSH host, which signs in there.
func TestLegacyShadowHomeKeepsAccountsOfExistingWork(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	shadow := filepath.Join(root, "shadow")
	if err := os.MkdirAll(shadow, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "auth.json"), []byte(`{"email":"shadow@example.com","tokens":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[providers.instances.work]\nkind = 'codex'\nname = 'Work'\ncommand = 'codex'\nshadow_home = '"+filepath.ToSlash(shadow)+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	storage := sqliteOpen(t, filepath.Join(root, "hearth.sqlite3"))
	seedSQLiteWorktrees(t, storage, "local", "remote")
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,root_path,snapshot_json) SELECT 'remote-binding',project_id,'ssh:host','/remote',snapshot_json FROM project_host_bindings LIMIT 1`)
	sqliteExec(t, storage, `UPDATE worktrees SET binding_id='remote-binding' WHERE id='remote'`)
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	chosen, at := "12345678-1234-4234-8234-12345678900a", "2026-11-07T00:00:00.000Z"
	if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: filepath.Join(root, "managed", "codex", "work", chosen, "auth"), Summary: c.ProviderManagedAccountSummary{AccountID: chosen, ProviderInstanceID: "work", Provider: "codex", Email: "chosen@example.com", AuthStatus: "authenticated", CreatedAt: at, UpdatedAt: at, LastAuthenticatedAt: at}}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveProviderAccountSelection("work", &chosen); err != nil {
		t.Fatal(err)
	}
	frozen := map[string]any{"providerInstanceId": "work", "providerAccountId": nil, "modelId": "m"}
	seedSQLiteThread(t, storage, "local", "started", map[string]any{"providerInstanceId": "work", "messageCount": 1, "turnConfiguration": frozen})
	seedSQLiteThread(t, storage, "local", "chosen", map[string]any{"providerInstanceId": "work", "providerAccountId": chosen, "messageCount": 1})
	seedSQLiteThread(t, storage, "local", "other", map[string]any{"providerInstanceId": "codex", "messageCount": 1})
	seedSQLiteThread(t, storage, "remote", "ssh", map[string]any{"providerInstanceId": "work", "messageCount": 1})
	if err := storage.writeChatNativeSession(&chatNativeSession{ThreadID: "started", NativeSessionID: "native", ProviderInstanceID: "work", Provider: "codex", Status: "ready", UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	terminal := terminalKey{worktree: "local", tab: "tab", pane: "pane"}
	if err := storage.saveTerminalRecovery(terminal, terminalRecovery{kind: "codex", session: "native", cwd: root, metadata: terminalRecoveryMetadata{ProviderInstanceID: "work"}}); err != nil {
		t.Fatal(err)
	}
	owner.ImportLegacyShadowHomes(storage.ProviderSettings())
	accounts, err := storage.ListProviderAccounts("work")
	if err != nil || len(accounts) != 2 {
		t.Fatal("the shadow home did not become an account", accounts, err)
	}
	imported := accounts[0].Summary.AccountID
	if imported == chosen {
		imported = accounts[1].Summary.AccountID
	}
	if active, _ := owner.executions.ActiveAccountID("work"); active == nil || *active != chosen {
		t.Fatal("the upgrade changed the default account", active)
	}
	for id, want := range map[string]string{"started": imported, "chosen": chosen, "other": "", "ssh": ""} {
		snapshot, err := storage.ReadChatSnapshot(id, 1, nil)
		if err != nil || snapshot == nil {
			t.Fatal(id, err)
		}
		var account string
		_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &account)
		if account != want {
			t.Fatalf("Chat %s runs as %q, want %q", id, account, want)
		}
		if id == "started" && !strings.Contains(string(snapshot.Thread.TurnConfiguration), imported) {
			t.Fatal("the Chat would note a switch nobody made", string(snapshot.Thread.TurnConfiguration))
		}
	}
	if native, err := storage.readChatNativeSession("started"); err != nil || string(native.ProviderAccountID) != strconv.Quote(imported) {
		t.Fatal("the Chat's session resumes on another account", native, err)
	}
	if saved, err := storage.terminalRecovery(t.Context(), terminal); err != nil || saved == nil || saved.metadata.ProviderAccountID == nil || *saved.metadata.ProviderAccountID != imported {
		t.Fatal("the Terminal resumes on another account", saved, err)
	}
}

// Work the person sent to a backend of their own never moves to an account.
func TestClaudeBackendWorkStaysOffAccounts(t *testing.T) {
	t.Parallel()
	account := "account"
	configured := c.ProviderInstanceConfig{Kind: "claude", EnvironmentVariables: []c.ProviderEnvironmentVariable{{Name: "CLAUDE_CODE_USE_FOUNDRY", Value: "1"}}}
	for _, test := range []struct {
		config    c.ProviderInstanceConfig
		inherited map[string]string
		account   *string
		rotates   bool
	}{
		{c.ProviderInstanceConfig{Kind: "claude"}, map[string]string{"CLAUDE_CODE_USE_FOUNDRY": "1"}, nil, false},
		{c.ProviderInstanceConfig{Kind: "claude"}, map[string]string{"ANTHROPIC_BASE_URL": "https://company.example"}, nil, false},
		{c.ProviderInstanceConfig{Kind: "claude"}, map[string]string{"ANTHROPIC_BASE_URL": "https://company.example"}, &account, true},
		{configured, nil, &account, false},
		{c.ProviderInstanceConfig{Kind: "claude"}, nil, nil, true},
	} {
		owner := &ProviderAccountRuntime{executions: &ProviderAccountExecutions{environment: func() map[string]string { return test.inherited }}}
		if got := owner.rotates(test.config, test.account); got != test.rotates {
			t.Fatalf("work with %v and %v on %v moves: %v", test.config.EnvironmentVariables, test.inherited, test.account, got)
		}
	}
}

// New work leaves the default account when its room runs out, not when the
// person made an account default whose windows were already full.
func TestUsageReadingKeepsTheAccountChosenByHand(t *testing.T) {
	t.Parallel()
	for _, chosen := range []bool{false, true} {
		root := t.TempDir()
		storage := sqliteOpen(t, filepath.Join(root, "state.sqlite"))
		config, _ := storage.ProviderSettings().Instance("codex")
		config.AccountSwitching = c.ProviderAccountSwitchingAutomatic
		if err := storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
		changed := make(chan struct{}, 4)
		owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string { return map[string]string{"HOME": root} }, ProviderAccountRuntimeEffects{
			CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
			Changed: func(string) { changed <- struct{}{} },
		})
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{"12345678-1234-4234-8234-12345678900a", "12345678-1234-4234-8234-12345678900b"}
		for i, id := range ids {
			path := filepath.Join(root, "managed", "codex", "codex", id, "auth")
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{managedProviderAccountMarker: "codex\n" + id + "\n", "auth.json": "{}"} {
				if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			at := fmt.Sprintf("2026-11-07T00:00:0%d.000Z", i)
			if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: "codex", Provider: "codex", Email: fmt.Sprintf("user%d@example.com", i), AuthStatus: "authenticated", CreatedAt: at, UpdatedAt: at, LastAuthenticatedAt: at}}); err != nil {
				t.Fatal(err)
			}
		}
		if err := storage.SaveProviderAccountSelection("codex", &ids[0]); err != nil {
			t.Fatal(err)
		}
		events, err := NewRuntimeEventBus("runtime")
		if err != nil {
			t.Fatal(err)
		}
		usage := NewProviderUsage(t.Context(), storage, owner, events, nil)
		reset := time.Now().Add(time.Hour)
		read := func(percent float64) {
			usage.mu.Lock()
			defer usage.mu.Unlock()
			usage.publish(c.ProviderAccountUsage{ProviderInstanceID: "codex", Provider: "codex", AccountID: &ids[0], Status: "ok", UpdatedAt: time.Now().UTC(), Session: &c.ProviderUsageWindow{UsedPercent: percent, ResetsAt: &reset}})
		}
		read(60)
		if chosen {
			usage.mu.Lock()
			usage.selected[providerQuotaKey("codex", &ids[0])] = true
			usage.mu.Unlock()
		}
		read(100)
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("the full account does not wait for its limit")
		}
		want := ids[1]
		if chosen {
			want = ids[0]
		}
		if active, _ := owner.executions.ActiveAccountID("codex"); active == nil || *active != want {
			t.Fatalf("chosen by hand: %v; the default account is %v, want %s", chosen, active, want)
		}
		usage.Close()
	}
}

// Pi signs in with the program its other work starts, which the instance's
// own PATH can name.
func TestAccountTerminalFindsTheInstancesProgram(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "fixture-pi"), []byte("#!/bin/sh\n[ \"$1\" = auth ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAccountTerminal(t.Context(), []string{"fixture-pi", "auth"}, bin, []string{"PATH=" + bin + ":/usr/bin:/bin"}, 10*time.Second, func(string) {}, func(func(string)) {}); err != nil {
		t.Fatal(err)
	}
}

// Every account of an instance shares Codex's databases, which name its
// conversations.
func TestCodexTerminalOnAnAccountReadsSharedTitles(t *testing.T) {
	t.Parallel()
	account, shared := t.TempDir(), t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(shared, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE threads(id TEXT, name TEXT); INSERT INTO threads VALUES('native','Named by Codex')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	read := (&ChatService{}).providerTerminalTitleReader(c.ProviderInstanceConfig{Kind: "codex"}, map[string]string{"CODEX_HOME": account, "CODEX_SQLITE_HOME": shared}, account, account, nil)
	if title := read(t.Context(), "native", ""); title.text != "Named by Codex" {
		t.Fatalf("the Terminal is titled %q", title.text)
	}
}

// Antigravity has one sign-in per computer, and the CLI may hold the only copy of
// one. Switching accounts loses none, not even those renewed or made meanwhile, and
// leaves their tokens readable only to the CLI and the vault.
func TestAntigravityAccountsShareTheComputersSignIn(t *testing.T) {
	root := t.TempDir()
	vault := func(operation, text string) (string, error) {
		if operation == "encrypt" {
			return "sealed:" + base64.StdEncoding.EncodeToString([]byte(text)), nil
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(text, "sealed:"))
		return string(raw), err
	}
	SetProviderSecretVault(vault)
	t.Cleanup(func() { SetProviderSecretVault(nil) })
	storage := sqliteOpen(t, filepath.Join(root, "state.sqlite"))
	owner, err := NewProviderAccountRuntime(storage, filepath.Join(root, "managed"), root, root, func() map[string]string {
		return map[string]string{"HOME": root, "USERPROFILE": root, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1"}
	}, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return errors.New("a Terminal was closed") }, DisposeAdapter: func(string, string) error { return errors.New("a Chat was stopped") }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	config, _ := storage.ProviderSettings().Instance("antigravity")
	folder := filepath.Join(root, ".gemini", "antigravity-cli")
	login := func(name, grant string) string {
		return fmt.Sprintf(`{"token":{"access_token":"access-%s","refresh_token":"secret-%s"},"id_token_email":"%s@example.com"}`, grant, grant, name)
	}
	signIn := func(text string) {
		t.Helper()
		if err := writeFileAtomically(filepath.Join(folder, "antigravity-oauth-token"), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	signedIn := func(want string) {
		t.Helper()
		store, err := owner.executions.logins.store(config)
		if err != nil {
			t.Fatal(err)
		}
		if current, _, err := store.read(); err != nil || current == nil || current.text != want {
			t.Fatalf("the CLI is signed in with %+v, want %s: %v", current, want, err)
		}
	}
	request := func(method string, params any) (*c.ProviderAccountState, error) {
		raw, _ := json.Marshal(params)
		result, err := owner.Handle(c.Request{Method: method, Params: raw}, false)
		if login, ok := result.(*c.ProviderAccountLoginResult); ok && login != nil {
			return login.State, err
		}
		state, _ := result.(*c.ProviderAccountState)
		return state, err
	}
	must := func(state *c.ProviderAccountState, err error) *c.ProviderAccountState {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	add := func() (*c.ProviderAccountState, error) {
		return request("provider.accounts.add", c.ProviderAccountAddInput{ProviderInstanceID: "antigravity"})
	}
	use := func(id string) (*c.ProviderAccountState, error) {
		return request("provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: "antigravity", AccountID: &id})
	}
	launch := func() string {
		t.Helper()
		owner.executions.logins.seen = map[string]sharedLoginSight{}
		execution, err := owner.executions.Resolve(config, nil)
		if err != nil {
			t.Fatal(err)
		}
		return rotationKey(execution.AccountID)
	}

	var failure *c.RuntimeError
	if _, err := add(); !errors.As(err, &failure) || failure.Code != "PROVIDER_LOGIN_MISSING" {
		t.Fatal("an account was saved without a sign-in", err)
	}
	signIn(login("first", "1"))
	state := must(add())
	if len(state.Accounts) != 1 || state.ActiveAccountID == nil || state.Accounts[0].Email != "first@example.com" {
		t.Fatalf("the current sign-in did not become the account in use: %+v", state)
	}
	first := *state.ActiveAccountID

	// The person signs in to another account, which only the CLI knows.
	signIn(login("second", "2"))
	if launch() != "" {
		t.Fatal("work on an unsaved sign-in was put down to a saved account")
	}
	SetProviderSecretVault(nil)
	if _, err := use(first); !errors.As(err, &failure) || failure.Code != "PROVIDER_LOGIN_STORAGE_UNAVAILABLE" {
		t.Fatal("switching went on without a place to save the sign-in it replaces", err)
	}
	signedIn(login("second", "2"))
	SetProviderSecretVault(vault)
	state = must(use(first))
	signedIn(login("first", "1"))
	if len(state.Accounts) != 2 || rotationKey(state.ActiveAccountID) != first {
		t.Fatalf("the sign-in that was replaced was not saved: %+v", state)
	}
	second := state.Accounts[slices.IndexFunc(state.Accounts, func(a c.ProviderManagedAccountSummary) bool { return a.AccountID != first })].AccountID

	// A CLI still running since before the switch writes its own sign-in back.
	signIn(login("second", "2"))
	if launch() != first {
		t.Fatal("work started on an account that was not chosen")
	}
	signedIn(login("first", "1"))

	// The person signs in to a saved account again: that is their choice, and
	// the new sign-in is the one to come back to.
	signIn(login("second", "3"))
	if launch() != second {
		t.Fatal("the person's own sign-in was taken for an old one")
	}
	signedIn(login("second", "3"))
	must(use(first))
	must(use(second))
	signedIn(login("second", "3"))

	// A sign-in of the newer kind has a place of its own.
	unified := strings.Replace(login("third", "4"), `{"token"`, `{"unified":true,"token"`, 1)
	for name, text := range map[string]string{"antigravity-oauth-token-unified": unified, "antigravity-oauth-token-unified-session": ""} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	third := rotationKey(must(add()).ActiveAccountID)
	must(use(first))
	signedIn(login("first", "1"))
	must(use(third))
	signedIn(unified)

	// Removing an account deletes the copy, not the CLI's sign-in.
	state = must(request("provider.accounts.remove", c.ProviderAccountTargetInput{ProviderInstanceID: "antigravity", AccountID: third}))
	signedIn(unified)
	if len(state.Accounts) != 2 || state.ActiveAccountID != nil {
		t.Fatalf("the removed account is still in use: %+v", state)
	}
	if limit, err := owner.LimitReached("antigravity", nil, nil, ""); err != nil || limit.Switched {
		t.Fatal("a limit replaced the computer's sign-in by itself", limit, err)
	}
	err = filepath.WalkDir(filepath.Join(root, "managed"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if raw, err := os.ReadFile(path); err != nil || strings.Contains(string(raw), "secret-") || strings.Contains(string(raw), "access-") {
			t.Errorf("%s shows a sign-in's tokens: %v", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Each Grok account signs in for itself and shares the settings and conversations, so
// a Chat can go on with another account.
func TestGrokAccountKeepsOnlyItsSignIn(t *testing.T) {
	t.Parallel()
	shared, account := filepath.Join(t.TempDir(), "shared"), filepath.Join(t.TempDir(), "account")
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(shared, "auth.json"), `{"issuer":{"key":"shared","email":"shared@example.com"}}`)
	write(filepath.Join(shared, "managed_config.toml"), "team")
	write(filepath.Join(shared, "config.toml"), "mine")
	if err := grokAccountHome.materialize(shared, account); err != nil {
		t.Fatal(err)
	}
	if identity := readGrokAccountIdentity(account); identity != nil {
		t.Fatalf("a new account is signed in as %+v", identity)
	}
	if _, err := os.Stat(filepath.Join(account, "managed_config.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the account has another team's settings: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(account, "config.toml")); err != nil || string(raw) != "mine" {
		t.Fatalf("the account has the settings %q: %v", raw, err)
	}
	// An entry without a key is no sign-in.
	write(filepath.Join(account, "auth.json"), `{"a":{"email":"old@example.com"},"b":{"key":"own","email":"own@example.com","team_id":"team","team_name":"Team"}}`)
	for _, folder := range grokAccountHome.created {
		write(filepath.Join(account, folder, "project", "session"), "text")
		if raw, err := os.ReadFile(filepath.Join(shared, folder, "project", "session")); err != nil || string(raw) != "text" {
			t.Fatalf("the account's conversation in %s is not shared: %v", folder, err)
		}
	}
	if err := grokAccountHome.materialize(shared, account); err != nil {
		t.Fatal(err)
	}
	if identity := readGrokAccountIdentity(account); identity == nil || *identity.Email != "own@example.com" || *identity.OrganizationID != "team" || *identity.OrganizationName != "Team" {
		t.Fatalf("the account is signed in as %+v", identity)
	}
	if identity := readGrokAccountIdentity(shared); *identity.Email != "shared@example.com" {
		t.Fatalf("the shared sign-in became %+v", identity)
	}
}
