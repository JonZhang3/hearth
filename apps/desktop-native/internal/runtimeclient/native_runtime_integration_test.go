package runtimeclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// The actual production entry must accept the host constraints that gate CLI
// work; testing a fixture dispatcher cannot detect an unmounted policy service.
// This opt-in build/process check opens no windows and isolates Provider homes,
// disables update networking and makes external CLIs unavailable.
func TestNativeRuntimeOwnsHostPolicyProtocol(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 for the production Runtime build/process check")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(cwd, "../../../.."))
	name := "hearth-runtime"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	executable := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", executable, "./apps/desktop-native/cmd/hearth-runtime")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("production Runtime build: %v\n%s", err, output)
	}
	data := t.TempDir()
	storage, err := r.OpenSQLiteStorage(filepath.Join(data, "hearth.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	settings.CheckForUpdates = false
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("PATH", t.TempDir())
	client, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var plugins []c.PluginSummary
	if err = client.Request(ctx, "plugins.list", struct{}{}, &plugins); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(plugins, func(plugin c.PluginSummary) bool { return plugin.ID == "hearth.code-simplifier" }) {
		t.Fatal("production Runtime advertised a plugin excluded from the Native bundle")
	}
	if err = client.UpdateProviderHostPower(ctx, c.ProviderHostPowerState{Locked: true, ThermalState: "serious"}); err != nil {
		t.Fatal(err)
	}
	if err = client.ReportProviderBackgroundActivity(ctx, c.ProviderBackgroundActivity{Visible: true, Focused: true, Scope: "provider-status", TTLMS: 45000, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	if err = client.Request(ctx, "provider.hostPower.update", map[string]any{"locked": "invalid"}, nil); err == nil {
		t.Fatal("production host policy accepted an invalid constraint envelope")
	}
	var snapshot c.AgentNavigationSnapshot
	if err = client.Request(ctx, "workspaceSession.agentSnapshot", struct{}{}, &snapshot); err != nil {
		t.Fatal(err)
	}
	// The regular workbench account and quota clients must reach their
	// production owners even when no CLI is installed or authenticated.
	local := c.ExecutionHost{Kind: "local"}
	accounts, err := client.ListHostProviderAccounts(ctx, local)
	if err != nil || len(accounts) != 2 {
		t.Fatalf("production account inventory: %v (%d supported Providers)", err, len(accounts))
	}
	state, err := client.SelectHostProviderAccount(ctx, local, c.ProviderAccountSelectionInput{ProviderInstanceID: accounts[0].ProviderInstanceID})
	if err != nil || state.ActiveAccountID != nil {
		t.Fatalf("system account selection: %v", err)
	}
	foreign := uuid.NewString()
	if _, err = client.SelectHostProviderAccount(ctx, local, c.ProviderAccountSelectionInput{ProviderInstanceID: accounts[0].ProviderInstanceID, AccountID: &foreign}); err == nil {
		t.Fatal("accepted an account with no local ownership")
	}
	remote := c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &foreign}
	if _, err = client.ListHostProviderAccounts(ctx, remote); err == nil {
		t.Fatal("remote request exposed the local account inventory")
	}
	// A disconnected host must not wake local CLI probes or lift local power constraints.
	if _, err = client.RequestHostProvider(ctx, remote, "provider.refresh", struct{}{}); err == nil {
		t.Fatal("an SSH refresh ran against the desktop Provider registry")
	}
	if _, err = client.RequestHostProvider(ctx, remote, "provider.hostPower.update", c.ProviderHostPowerState{ThermalState: "nominal"}); err == nil {
		t.Fatal("an SSH host changed the desktop power policy")
	}
	var quotas []c.ProviderAccountUsage
	if err = client.Request(ctx, "provider.accounts.usage.refresh", c.ProviderUsageRefresh{}, &quotas); err != nil {
		t.Fatal(err)
	}
	if len(quotas) != 2 {
		t.Fatalf("expected per-provider unavailable quota snapshots, got %d", len(quotas))
	}
	for _, quota := range quotas {
		if quota.Status != "unavailable" || quota.AccountID != nil || quota.Session != nil || quota.Weekly != nil {
			t.Fatalf("missing credentials produced quota data: %+v", quota)
		}
	}

	if runtime.GOOS != "windows" {
		verifyNativeRuntimeAccountLifecycle(t, ctx, client, data, "codex")
		verifyNativeRuntimeAccountLifecycle(t, ctx, client, data, "claude")
	}

}

// The real Runtime must accept committed Chat data across a forced exit and
// report permanent storage startup failures before binding a desktop transport.
func TestNativeRuntimeRecoversCommittedChatAndRejectsInvalidStorage(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in production Runtime build/process check")
	}
	executable := filepath.Join(t.TempDir(), "hearth-runtime")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	build := exec.Command("go", "build", "-o", executable, "./apps/desktop-native/cmd/hearth-runtime")
	build.Dir = "../../../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("production Runtime build: %v\n%s", err, output)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	data := t.TempDir()
	database := filepath.Join(data, "hearth.sqlite3")
	storage, err := r.OpenSQLiteStorage(database)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.CheckForUpdates = false
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(database)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("fresh database is not private: %v", err)
		}
	}
	client, err := StartSupervisedWithMcpHost(executable, nil, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	project, err := client.CreateProject(ctx, c.ProjectCreateInput{Name: "storage", ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	active, err := app.NewProjectActivation(client).ActivateProject(ctx, project.Project.ID)
	if err != nil || active == nil || active.Session == nil {
		t.Fatalf("Workspace activation failed: %v", err)
	}
	chat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{WorkspaceID: active.Session.WorkspaceID, TabID: uuid.NewString(), TargetGroupID: active.Session.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := chat.Snapshot.Thread.ID
	draft, err := client.SaveChatDraft(ctx, c.ChatDraftUpdateInput{ThreadID: id, Draft: "committed draft after Runtime crash"})
	if err != nil {
		t.Fatal(err)
	}
	threadHash := sha256.Sum256([]byte(id))
	staged := filepath.Join(data, "chat-attachments", hex.EncodeToString(threadHash[:]), ".pending-"+uuid.NewString())
	if err := os.MkdirAll(staged, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "incomplete.txt"), []byte("interrupted attachment write"), 0600); err != nil {
		t.Fatal(err)
	}
	var unreadable, unreadableStaged string
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		blockedHash := sha256.Sum256([]byte("unreadable-thread"))
		unreadable = filepath.Join(data, "chat-attachments", hex.EncodeToString(blockedHash[:]))
		unreadableStaged = filepath.Join(unreadable, ".pending-"+uuid.NewString())
		if err := os.MkdirAll(unreadableStaged, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0700) })
	}
	old, err := client.supervisor.connection.Require(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.supervisor.connection.requireReplacement(ctx, old); err != nil {
		t.Fatal(err)
	}
	restored, err := client.ReadChat(ctx, id)
	if err != nil || restored.Thread.Draft != draft.Thread.Draft || restored.Thread.DraftRevision != draft.Thread.DraftRevision {
		t.Fatalf("forced Runtime exit lost the acknowledged draft: %v", err)
	}

	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("production restart left an incomplete attachment published: %v", err)
	}

	if unreadable != "" {
		if err := os.Chmod(unreadable, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(unreadableStaged); err != nil {
			t.Fatalf("cleanup altered the inaccessible attachment: %v", err)
		}
	}

	for _, scenario := range []struct {
		name, file, contents, code string
	}{
		{"corrupt", "hearth.sqlite3", "intentionally invalid database", "STORAGE_CORRUPT"},
		{"missing-main", "hearth.sqlite3-wal", "remaining journal", "STORAGE_CORRUPT"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			filename := filepath.Join(root, scenario.file)
			if err := os.WriteFile(filename, []byte(scenario.contents), 0600); err != nil {
				t.Fatal(err)
			}
			child, err := StartSupervisedWithMcpHost(executable, nil, "--data-root", root)
			if child != nil {
				child.Close()
			}
			var failure *c.RuntimeError
			if child != nil || !errors.As(err, &failure) || failure.Code != scenario.code {
				t.Fatalf("desktop got the wrong startup failure: %v", err)
			}
			bytes, err := os.ReadFile(filename)
			if err != nil || string(bytes) != scenario.contents {
				t.Fatalf("failed open replaced or changed the source: %v", err)
			}
			if scenario.file != "hearth.sqlite3" {
				if _, err := os.Stat(filepath.Join(root, "hearth.sqlite3")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("startup created an empty replacement database: %v", err)
				}
			}
		})
	}
	for name, damage := range map[string]string{
		"missing evidence summary":   "ALTER TABLE chat_turn_evidence DROP COLUMN summary",
		"missing evidence size":      "ALTER TABLE chat_turn_evidence_blobs DROP COLUMN raw_size",
		"missing navigation table":   "DROP TABLE chat_navigation_schema",
		"missing navigation version": "ALTER TABLE chat_navigation_schema RENAME COLUMN version TO old_version",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "hearth.sqlite3")
			store, err := r.OpenSQLiteStorage(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(damage)
			if err := errors.Join(err, db.Close()); err != nil {
				t.Fatal(err)
			}
			child, err := StartSupervisedWithMcpHost(executable, nil, "--data-root", root)
			if child != nil {
				child.Close()
			}
			var failure *c.RuntimeError
			if child != nil || !errors.As(err, &failure) || failure.Code != "STORAGE_CORRUPT" || failure.Retryable {
				t.Fatalf("schema damage must stop recovery with a corruption diagnostic: %v", err)
			}
		})
	}
	t.Run("older database at current path", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, "hearth.sqlite3")
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY);
			INSERT INTO schema_migrations VALUES (25);
			CREATE TABLE previous_drafts(content TEXT);
			INSERT INTO previous_drafts VALUES ('preserved older draft')`)
		if err := errors.Join(err, db.Close()); err != nil {
			t.Fatal(err)
		}
		child, err := StartSupervisedWithMcpHost(executable, nil, "--data-root", root)
		if child != nil {
			child.Close()
		}
		var failure *c.RuntimeError
		if child != nil || !errors.As(err, &failure) || failure.Code != "STORAGE_VERSION" {
			t.Fatalf("the desktop did not receive an older database diagnosis: %v", err)
		}
		db, err = sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var draft string
		if err := db.QueryRow("SELECT content FROM previous_drafts").Scan(&draft); err != nil || draft != "preserved older draft" {
			t.Fatalf("failed startup changed the older database: %v", err)
		}
	})

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Run("permissions", func(t *testing.T) {
			root := t.TempDir()
			filename := filepath.Join(root, "hearth.sqlite3")
			if err := os.WriteFile(filename, []byte("private test file"), 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filename, 0600) })
			child, err := StartSupervisedWithMcpHost(executable, nil, "--data-root", root)
			if child != nil {
				child.Close()
			}
			var failure *c.RuntimeError
			if child != nil || !errors.As(err, &failure) || failure.Code != "STORAGE_UNAVAILABLE" {
				t.Fatalf("desktop got the wrong permissions failure: %v", err)
			}
		})
	}
}

// All sign-in controls must reach the same Runtime-owned process and store.
func verifyNativeRuntimeAccountLifecycle(t *testing.T, ctx context.Context, client *Client, data, instance string) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), instance)
	credential := "auth.json"
	script := `#!/bin/sh
[ "$1" = login ] || exit 1
printf 'fixture sign-in ready\n'
IFS= read -r code || exit 2
case "$code" in
 first) printf '{"email":"first@example.com","account_id":"fixture-first"}' > "$CODEX_HOME/auth.json";;
 second) printf '{"email":"second@example.com","account_id":"fixture-second"}' > "$CODEX_HOME/auth.json";;
 refresh-first) printf '{"email":"first@example.com","account_id":"fixture-first","refreshed":true}' > "$CODEX_HOME/auth.json";;
 *) exit 3;;
esac
`
	if instance == "claude" {
		credential = ".credentials.json"
		script = `#!/bin/sh
[ "$1" = auth ] || exit 1
file="$CLAUDE_CONFIG_DIR/.credentials.json"
if [ "$2" = status ]; then
	exec /bin/cat "$file"
fi
[ "$2" = login ] || exit 1
printf 'fixture sign-in ready\n'
IFS= read -r code || exit 2
case "$code" in
 first) printf '{"email":"first@example.com","organizationId":"fixture-first"}' > "$file";;
 second) printf '{"email":"second@example.com","organizationId":"fixture-second"}' > "$file";;
 refresh-first) printf '{"email":"first@example.com","organizationId":"fixture-first","refreshed":true}' > "$file";;
 *) exit 3;;
esac
`
	}
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	path, _ := json.Marshal(binary)
	instanceID, _ := json.Marshal(instance)
	if _, err := client.UpdateProviderSettings(ctx, c.ProviderSettingsPatch{"instanceId": instanceID, "binaryPath": path}); err != nil {
		t.Fatal(err)
	}
	input := c.ProviderAccountMutationInput{ProviderInstanceID: instance}
	type result struct {
		login *c.ProviderAccountLoginResult
		err   error
	}
	login := func(account, code string) c.ProviderAccountLoginResult {
		t.Helper()
		done := make(chan result, 1)
		go func() {
			var value result
			if account == "" {
				value.login, value.err = client.AddProviderAccount(ctx, input)
			} else {
				value.login, value.err = client.ReauthenticateProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: instance, AccountID: account})
			}
			done <- value
		}()
		for {
			progress, err := client.ProviderAccountLoginProgress(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			if progress.Active && strings.Contains(progress.Text, "fixture sign-in ready") {
				break
			}
			select {
			case early := <-done:
				t.Fatalf("login exited before presenting its prompt: %v", early.err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(25 * time.Millisecond):
			}
		}
		if code == "" {
			cancelled, err := client.CancelProviderAccountLogin(ctx, input)
			if err != nil || !cancelled.Cancelled {
				t.Fatalf("login did not cancel: %v", err)
			}
		} else if err := client.SendProviderAccountLoginInput(ctx, c.ProviderAccountLoginInput{ProviderInstanceID: instance, Value: code}); err != nil {
			t.Fatal(err)
		}
		select {
		case value := <-done:
			if value.err != nil {
				t.Fatal(value.err)
			}
			return *value.login
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return c.ProviderAccountLoginResult{}
		}
	}
	if cancelled := login("", ""); cancelled.Status != "cancelled" {
		t.Fatal("cancelled login changed account state", cancelled.Status)
	}
	first := login("", "first")
	if first.Status != "completed" || len(first.State.Accounts) != 1 {
		t.Fatal("first account not persisted")
	}
	firstID := first.State.Accounts[0].AccountID
	second := login("", "second")
	if second.Status != "completed" || len(second.State.Accounts) != 2 {
		t.Fatal("account isolation failed after second login")
	}
	index := slices.IndexFunc(second.State.Accounts, func(account c.ProviderManagedAccountSummary) bool { return account.Email == "second@example.com" })
	if index < 0 {
		t.Fatal("second account not listed")
	}
	secondID := second.State.Accounts[index].AccountID
	if reauthenticated := login(firstID, "refresh-first"); reauthenticated.Status != "completed" || len(reauthenticated.State.Accounts) != 2 {
		t.Fatal("reauthentication did not update the same managed account")
	}
	for id, expected := range map[string]string{firstID: "fixture-first", secondID: "fixture-second"} {
		raw, err := os.ReadFile(filepath.Join(data, "provider-accounts", instance, instance, id, "auth", credential))
		if err != nil || !strings.Contains(string(raw), expected) {
			t.Fatalf("account credentials were written to the wrong home: %v", err)
		}
	}
	selection, err := client.SelectProviderAccount(ctx, c.ProviderAccountSelectionInput{ProviderInstanceID: instance, AccountID: &firstID})
	if err != nil || selection.ActiveAccountID == nil || *selection.ActiveAccountID != firstID {
		t.Fatalf("managed selection: %v", err)
	}
	removed, err := client.RemoveProviderAccount(ctx, c.ProviderAccountTargetInput{ProviderInstanceID: instance, AccountID: firstID})
	if err != nil || len(removed.Accounts) != 1 || removed.Accounts[0].AccountID != secondID || removed.ActiveAccountID != nil {
		t.Fatalf("removal did not isolate the target or restore the system default: %v", err)
	}
	if _, err = os.Stat(filepath.Join(data, "provider-accounts", instance, instance, firstID)); !os.IsNotExist(err) {
		t.Fatal("removed credentials remain in the account home", err)
	}
}

// A real creation/clone must survive the production RPC boundary and restart;
// successful registration must activate the main Workspace rather than a branch-name guess.
func TestNativeRuntimeProjectCreationCloneAndActivation(t *testing.T) {
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in production Runtime build/process check")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(cwd, "../../../.."))
	executable := filepath.Join(t.TempDir(), "hearth-runtime")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	build := exec.Command("go", "build", "-o", executable, "./apps/desktop-native/cmd/hearth-runtime")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Hearth Verification")
	t.Setenv("GIT_AUTHOR_EMAIL", "verification@example.test")
	t.Setenv("GIT_COMMITTER_NAME", "Hearth Verification")
	t.Setenv("GIT_COMMITTER_EMAIL", "verification@example.test")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("SHELL", "/bin/sh")
	data := t.TempDir()
	client, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created, err := client.CreateProject(ctx, c.ProjectCreateInput{Name: "original", ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	progress := make(chan c.ProjectCloneProgressEvent, 64)
	stop := client.Subscribe(func(e c.RuntimeEventEnvelope) {
		if p := e.Event.CloneProgress; p != nil {
			progress <- *p
		}
	})
	defer stop()
	id := uuid.NewString()
	remote := (&url.URL{Scheme: "file", Path: created.Project.RootPath}).String()
	cloned, err := client.CloneProject(ctx, c.ProjectCloneInput{OperationID: id, RemoteURL: remote, ParentPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case p := <-progress:
			if p.OperationID != id {
				t.Fatal("progress lost operation ownership", p)
			}
			if p.Phase == "finalizing" {
				goto activated
			}
		case <-ctx.Done():
			t.Fatal("no completion progress")
		}
	}
activated:
	owner := app.NewProjectActivation(client)
	result, err := owner.ActivateProject(ctx, cloned.Project.ID)
	if err != nil || result == nil || result.Session == nil {
		t.Fatal("activation unavailable", err)
	}
	selected := result.Session.WorkspaceID
	if result.Application.CurrentWorkspaceID == nil || *result.Application.CurrentWorkspaceID != selected || result.Application.CurrentProjectID == nil || *result.Application.CurrentProjectID != cloned.Project.ID {
		t.Fatal("activation selected wrong owner")
	}
	if _, err = client.CreateProject(ctx, c.ProjectCreateInput{Name: "../escape", ParentPath: t.TempDir()}); err == nil {
		t.Fatal("unsafe create name crossed production boundary")
	}
	var linked c.WorkspaceCreateResult
	err = client.Request(ctx, "workspace.create", c.WorkspaceCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "review", BaseRef: "HEAD", BranchName: "review",
	}, &linked)
	if err != nil {
		t.Fatal("create linked Workspace", err)
	}
	t.Run("discover and save from the linked Workspace", func(t *testing.T) {
		directory := filepath.Join(linked.Workspace.Path, "command-fixture")
		if err := os.Mkdir(directory, 0755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(directory); err != nil {
				t.Error(err)
			}
		})
		if err := os.WriteFile(filepath.Join(directory, "package.json"), []byte(`{"scripts":{"check":"touch MUST_NOT_RUN"}}`), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := client.DiscoverScripts(ctx, linked.Workspace.ID)
		if err != nil || len(result.Candidates) != 1 {
			t.Fatal("linked Workspace command was not discovered", result, err)
		}
		candidate := result.Candidates[0]
		if candidate.WorkingDirectory != "command-fixture" || candidate.Command != "npm run check" {
			t.Fatal("discovery returned the wrong launcher or Workspace-relative directory", candidate)
		}
		input := c.ScriptCreateManyInput{ProjectID: cloned.Project.ID, Items: []c.ScriptCreateInput{{
			Name: candidate.Name, Command: candidate.Command, WorkingDirectory: candidate.WorkingDirectory,
		}}}
		saved, err := client.CreateScripts(ctx, input)
		if err != nil || len(saved.Created) != 1 || saved.Created[0].WorkingDirectory != candidate.WorkingDirectory {
			t.Fatal("selection lost its execution directory during persistence", saved, err)
		}
		repeated, err := client.CreateScripts(ctx, input)
		if err != nil || repeated.Skipped != 1 || len(repeated.Created) != 0 {
			t.Fatal("re-adding the same discovery candidate created a duplicate", repeated, err)
		}
		if _, err := os.Stat(filepath.Join(directory, "MUST_NOT_RUN")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("discovery or save executed project code", err)
		}
	})
	verifyNavigationRetainsResources(t, ctx, client, owner, created.Project.ID, selected, linked.Workspace.ID)
	linkedSelection, err := owner.Select(ctx, linked.Workspace.ID)
	if err != nil {
		t.Fatal("select linked Workspace", err)
	}
	tabID := uuid.NewString()
	draftChat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{
		WorkspaceID: linked.Workspace.ID, TabID: tabID, TargetGroupID: linkedSelection.Session.FocusedGroupID, OpenMode: "preview",
	})
	if err != nil {
		t.Fatal("create unsent Chat", err)
	}
	threadID := draftChat.Snapshot.Thread.ID
	const draftText = "待验证的 Workspace 草稿"
	if _, err := client.SaveChatDraft(ctx, c.ChatDraftUpdateInput{ThreadID: threadID, Draft: draftText, ExpectedDraftRevision: draftChat.Snapshot.Thread.DraftRevision}); err != nil {
		t.Fatal("save unsent draft", err)
	}
	move := c.ChatEmptyTabMoveInput{ThreadID: threadID, TabID: tabID, TargetWorkspaceID: selected, TargetGroupID: "missing-group"}
	if rejected, err := client.MoveEmptyChat(ctx, move); err == nil || rejected != nil {
		t.Fatal("move to a missing group returned a result the UI could adopt", err)
	}
	unchanged, err := client.ReadChat(ctx, threadID)
	if err != nil || unchanged.Thread.WorkspaceID != linked.Workspace.ID || unchanged.Thread.Draft != draftText {
		t.Fatal("rejected move lost source ownership or draft", err)
	}
	move.TargetGroupID = result.Session.FocusedGroupID
	moved, err := client.MoveEmptyChat(ctx, move)
	if err != nil || moved.Snapshot.Thread.WorkspaceID != selected || moved.Snapshot.Thread.Draft != draftText || len(moved.SourceWorkspaceSession.Tabs) != 0 {
		t.Fatal("moving the preview lost source or draft state", err)
	}
	input := c.WorkspaceRemoveInput{WorkspaceID: linked.Workspace.ID, DeleteWorktree: true, DeleteBranch: true}
	dirtyPath := filepath.Join(linked.Workspace.Path, "unsaved.txt")
	if err := os.WriteFile(dirtyPath, []byte("keep until inspection is clean"), 0600); err != nil {
		t.Fatal(err)
	}
	var inspection c.WorkspaceRemoveInspection
	if err := client.Request(ctx, "workspace.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) == 0 {
		t.Fatal("inspection did not report dirty checkout", err)
	}
	var removed c.WorkspaceRemoveResult
	if err := client.Request(ctx, "workspace.remove", input, &removed); err == nil {
		t.Fatal("dirty checkout was removed after inspection")
	}
	if err := os.Remove(dirtyPath); err != nil {
		t.Fatal(err)
	}
	if err := client.Request(ctx, "workspace.remove.inspect", input, &inspection); err != nil || len(inspection.Blockers) != 0 || inspection.Branch == nil {
		t.Fatal("refreshed inspection did not clear the blocker", err)
	}
	input.ExpectedBranch = inspection.Branch
	if err := client.Request(ctx, "workspace.remove", input, &removed); err != nil || removed.DeletedBranch == nil || *removed.DeletedBranch != "review" {
		t.Fatal("confirmed worktree and branch removal did not complete", err)
	}
	if _, err := client.UpdateWorkspaceSession(ctx, linkedSelection.Session); err == nil {
		t.Fatal("a late desktop write recreated the removed Workspace session")
	}
	fallback, err := owner.AfterWorkspaceRemoval(ctx, linked.Workspace.ID, *linkedSelection.Application)
	if err != nil || fallback.Session == nil || fallback.Session.WorkspaceID != selected {
		t.Fatal("removal did not return to the owning main Workspace", err)
	}
	if _, err := os.Stat(linked.Workspace.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed checkout still exists", err)
	}
	var kept c.WorkspaceCreateResult
	if err := client.Request(ctx, "workspace.create", c.WorkspaceCreateInput{
		OperationID: uuid.NewString(), ProjectID: cloned.Project.ID, Name: "keep", BaseRef: "HEAD", BranchName: "keep",
	}, &kept); err != nil {
		t.Fatal("create Workspace to remove from the sidebar only", err)
	}
	removeOnly := c.WorkspaceRemoveInput{WorkspaceID: kept.Workspace.ID}
	if err := client.Request(ctx, "workspace.remove", removeOnly, &removed); err != nil {
		t.Fatal("remove inactive Workspace and keep its checkout", err)
	}
	if _, err := os.Stat(kept.Workspace.Path); err != nil {
		t.Fatal("removing from the sidebar deleted the checkout", err)
	}
	client.Close()
	restarted, err := Start(executable, "--data-root", data)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restored, err := app.NewProjectActivation(restarted).Load(ctx)
	if err != nil || restored == nil || restored.Session == nil || restored.Session.WorkspaceID != selected || len(restored.Projects) != 2 {
		t.Fatal("restart lost registered Project or active Workspace", err)
	}
	restoredChat, err := restarted.ReadChat(ctx, threadID)
	if err != nil || restoredChat.Thread.WorkspaceID != selected || restoredChat.Thread.Draft != draftText {
		t.Fatal("restart lost the relocated Chat or its unsent draft", err)
	}
	group := restored.Session.TabGroups[0]
	if group.PreviewTabID == nil || *group.PreviewTabID != tabID {
		t.Fatal("restart changed the relocated preview into another tab")
	}
	for _, project := range restored.Projects {
		for _, workspace := range project.Workspaces {
			if workspace.ID == linked.Workspace.ID || workspace.ID == kept.Workspace.ID {
				t.Fatal("restart brought a removed Workspace back into the sidebar")
			}
		}
	}
}

// A switch must never replace the originating Workspace's live PTY or tab snapshot.
func verifyNavigationRetainsResources(t *testing.T, ctx context.Context, client *Client, owner *app.ProjectActivation, firstProject, middle, last string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	first, err := owner.ActivateProject(ctx, firstProject)
	if err != nil {
		t.Fatal(err)
	}
	start := first.Session.WorkspaceID
	now := time.Now().UTC().Format(time.RFC3339Nano)
	pty := c.NativeTerminalRequest{WorkspaceID: start, TabID: uuid.NewString(), PaneID: uuid.NewString(), StreamID: uuid.NewString()}
	terminal := &c.TerminalTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: pty.TabID, Kind: "terminal", Title: "Workspace verification", Status: "ready", CreatedAt: now},
		ActivePaneID:     pty.PaneID, Layout: c.TerminalLayoutNode{Kind: "leaf", PaneID: pty.PaneID},
		Panes: []c.TerminalPaneConfig{{ID: pty.PaneID, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "workspace"}, CreatedAt: now}},
	}
	browser := &c.BrowserTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: uuid.NewString(), Kind: "browser", Title: "Browser", Status: "ready", CreatedAt: now},
		WorkspaceID:      start, URL: "https://example.test/workspace-a", ProfileID: "default", Viewport: c.BrowserViewport{Mode: "fill"}, ColorScheme: "system", Zoom: 1,
	}
	next, err := core.InsertWorkspaceSidebarTab(first.Session, terminal)
	if err == nil {
		next, err = core.InsertWorkspaceSidebarTab(next, browser)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.UpdateWorkspaceSession(ctx, next); err != nil {
		t.Fatal(err)
	}
	chat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{WorkspaceID: start, TabID: uuid.NewString(), TargetGroupID: next.FocusedGroupID, OpenMode: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Request(ctx, "nativeTerminal.attach", pty, nil); err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		pty.ConfirmedRunningProcess = true
		_ = client.Request(closeCtx, "nativeTerminal.close", pty, nil)
	}()
	const proof = "hearth-pty-previous-shell"
	pty.Data = []byte("HEARTH_TEST_STATE='hearth-pty-previous-'\"shell\"\n")
	if err = client.Request(ctx, "nativeTerminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{middle, last} {
		if switched, err := owner.Select(ctx, want); err != nil || switched.Session.WorkspaceID != want {
			t.Fatal("switch activated the wrong Workspace", err)
		}
	}
	if _, err = owner.Select(ctx, "missing-workspace"); err == nil {
		t.Fatal("invalid target was accepted")
	}
	saved, err := owner.Load(ctx)
	if err != nil || saved.Session.WorkspaceID != last {
		t.Fatal("failed switch lost the last committed Workspace", err)
	}
	restored, err := owner.Select(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	foundBrowser, foundChat := false, false
	for _, tab := range restored.Session.Tabs {
		switch tab := tab.(type) {
		case *c.BrowserTab:
			foundBrowser = tab.ID == browser.ID && tab.WorkspaceID == start && tab.URL == browser.URL
		case *c.ChatTab:
			foundChat = tab.ThreadID == chat.Snapshot.Thread.ID && tab.WorkspaceID == start
		}
	}
	if !foundBrowser || !foundChat {
		t.Fatal("switch lost the originating Chat or Browser tab")
	}
	pty.Data = []byte("printf '%s\\n' \"$HEARTH_TEST_STATE\"\n")
	if err = client.Request(ctx, "nativeTerminal.input", pty, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var frame c.NativeTerminalFrame
		if err = client.Request(ctx, "nativeTerminal.frame", pty, &frame); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(frame.Data, []byte(proof)) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("returning to the Workspace did not retain the original Shell state")
}
