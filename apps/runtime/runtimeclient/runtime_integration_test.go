package runtimeclient

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
	"github.com/google/uuid"
)

// The actual production entry must accept the host constraints that gate CLI
// work; testing a fixture dispatcher cannot detect an unmounted policy service.
// This opt-in build/process check opens no windows and isolates Provider homes,
// disables update networking and makes external CLIs unavailable.
func TestRuntimeOwnsHostPolicyProtocol(t *testing.T) {
	executable := buildRuntime(t)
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
	client, err := Options{Executable: executable, DataRoot: data}.open(runtimesocket.RoleDesktop, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var list c.ServicePluginList
	if err = client.Request(ctx, "plugins.list", struct{}{}, &list); err != nil {
		t.Fatal(err)
	}
	plugins := list.Plugins
	if len(plugins) == 0 || slices.ContainsFunc(plugins, c.ServicePlugin.Added) {
		t.Fatalf("a new installation offers no plugins, or added one by itself: %+v", plugins)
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
	var snapshot c.ChatNavigationSnapshot
	if err = client.Request(ctx, "chatNavigation.getSnapshot", struct{}{}, &snapshot); err != nil {
		t.Fatal(err)
	}
	// The regular workbench account and quota clients must reach their
	// production owners even when no CLI is installed or authenticated.
	local := c.ExecutionHost{Kind: "local"}
	accounts, err := client.ListHostProviderAccounts(ctx, local)
	if err != nil || len(accounts) != len(c.ProviderAccountKinds) {
		t.Fatalf("production account inventory: %v (%d supported Providers)", err, len(accounts))
	}
	// Codex has a system account to go back to, unlike a Provider with one shared login.
	codex := accounts[slices.IndexFunc(accounts, func(state c.ProviderAccountState) bool { return state.Provider == "codex" })]
	selected, err := client.RequestHostProvider(ctx, local, "provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: codex.ProviderInstanceID})
	if err != nil {
		t.Fatal(err)
	}
	if state, err := c.ParseProviderAccountState(selected); err != nil || state.ActiveAccountID != nil {
		t.Fatalf("system account selection: %v", err)
	}
	foreign := uuid.NewString()
	if _, err = client.RequestHostProvider(ctx, local, "provider.accounts.select", c.ProviderAccountSelectionInput{ProviderInstanceID: codex.ProviderInstanceID, AccountID: &foreign}); err == nil {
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
	if len(quotas) == 0 {
		t.Fatal("no Provider reported that its quota is unavailable")
	}
	for _, quota := range quotas {
		if quota.Status != "unavailable" || quota.AccountID != nil || quota.Session != nil || quota.Weekly != nil {
			t.Fatalf("missing credentials produced quota data: %+v", quota)
		}
	}

	if runtime.GOOS != "windows" {
		verifyRuntimeAccountLifecycle(t, ctx, client, data, "codex")
		verifyRuntimeAccountLifecycle(t, ctx, client, data, "claude")
	}

}

// The real Runtime must accept committed Chat data across a forced exit and
// report permanent storage startup failures before binding a desktop transport.
func TestRuntimeRecoversCommittedChatAndRejectsInvalidStorage(t *testing.T) {
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_NAME", "Hearth Verification")
		t.Setenv("GIT_"+role+"_EMAIL", "verification@example.test")
	}
	executable := buildRuntime(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// The name of this test makes t.TempDir too long for a socket.
	data, err := os.MkdirTemp("", "hearth")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(data) })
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
	client, err := Connect(Options{Executable: executable, DataRoot: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	project := addTestFolder(t, client, filepath.Join(t.TempDir(), "storage"), true)
	session, err := client.GetChatView(ctx, project.Worktrees[0].ID)
	if err != nil || session == nil {
		t.Fatalf("Worktree session is unavailable: %v", err)
	}
	chat, err := client.CreateChatTab(ctx, c.ChatTabCreateInput{WorktreeID: session.WorktreeID, TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID})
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
	if err := old.process.kill(); err != nil {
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
			child, err := Connect(Options{Executable: executable, DataRoot: root})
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
		"missing evidence summary": "ALTER TABLE chat_turn_evidence DROP COLUMN summary",
		"missing evidence size":    "ALTER TABLE chat_turn_evidence_blobs DROP COLUMN raw_size",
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
			child, err := Connect(Options{Executable: executable, DataRoot: root})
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
		child, err := Connect(Options{Executable: executable, DataRoot: root})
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
			child, err := Connect(Options{Executable: executable, DataRoot: root})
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
func verifyRuntimeAccountLifecycle(t *testing.T, ctx context.Context, client *Client, data, instance string) {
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
				value.login, value.err = client.AddProviderAccount(ctx, c.ProviderAccountAddInput{ProviderInstanceID: input.ProviderInstanceID})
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
			cancelled, err := client.CancelHostProviderAccountLogin(ctx, c.ExecutionHost{Kind: "local"}, input)
			if err != nil || !cancelled.Cancelled {
				t.Fatalf("login did not cancel: %v", err)
			}
		} else if err := client.SendHostProviderAccountLoginInput(ctx, c.ExecutionHost{Kind: "local"}, c.ProviderAccountLoginInput{ProviderInstanceID: instance, Value: code}); err != nil {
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

// A real creation/clone must survive the production RPC boundary and restart.
// addTestFolder makes a Project of the folder at path, which is created if asked.
func addTestFolder(t *testing.T, client *Client, path string, create bool) *c.ProjectWithWorktrees {
	t.Helper()
	input := c.ProjectFoldersInput{Paths: []string{path}}
	if create {
		input.Create = input.Paths
	}
	project, err := client.AddProjectFolders(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

// A desktop that detaches leaves its Runtime running, and the next one gets the
// same Runtime.
func TestRuntimeOutlivesDesktop(t *testing.T) {
	options := Options{Executable: buildRuntime(t), DataRoot: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	instance := func(client *Client) string {
		t.Helper()
		var snapshot c.ChatNavigationSnapshot
		if err := client.Request(ctx, "chatNavigation.getSnapshot", struct{}{}, &snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot.RuntimeInstanceID
	}
	first, err := Connect(options)
	if err != nil {
		t.Fatal(err)
	}
	before := instance(first)
	if _, err = Connect(options); err == nil || !strings.Contains(err.Error(), "RUNTIME_IN_USE") {
		t.Fatalf("a second desktop connected: %v", err)
	}
	first.Detach()
	status, err := Watch(options, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Connect(options)
	if err != nil {
		t.Fatal(err)
	}
	if after := instance(second); after != before {
		t.Fatal("the second desktop got another Runtime")
	}
	select {
	case <-status.Done():
	case <-ctx.Done():
		t.Fatal("the status connection stayed beside a desktop")
	}
	status.Detach()
	second.Close()
	if _, err = Watch(options, false); !runtimesocket.NotRunning(err) {
		t.Fatalf("the Runtime runs after it was closed: %v", err)
	}
}

// A Runtime that something else started goes on without the desktop. One that
// another computer started makes way for the version of the desktop, but a
// system service does not.
func TestIndependentRuntimeOutlivesItsDesktop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the Runtime with a signal")
	}
	executable := buildRuntime(t)
	for _, arguments := range [][]string{{"serve"}, {"serve", "--ssh"}} {
		home := t.TempDir()
		serve := exec.Command(executable, arguments...)
		serve.Env = append(os.Environ(), "HOME="+home)
		if err := serve.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { _ = serve.Wait(); close(ended) }()
		t.Cleanup(func() { _ = serve.Process.Kill(); <-ended })

		options := Options{Executable: executable, DataRoot: filepath.Join(home, ".hearth")}
		var client *Client
		for deadline := time.Now().Add(20 * time.Second); client == nil; time.Sleep(20 * time.Millisecond) {
			var err error
			if client, err = Watch(options, false); err != nil && (!runtimesocket.NotRunning(err) || time.Now().After(deadline)) {
				t.Fatal(err)
			}
		}
		client.Close()
		select {
		case <-ended:
			t.Fatal("ended with a program that used it", arguments)
		case <-time.After(time.Second):
		}

		options.Version = "other"
		client, err := Connect(options)
		if err != nil {
			t.Fatal(err)
		}
		if replaced := !client.Independent(); replaced != (len(arguments) == 2) {
			t.Fatal("replaced:", replaced, arguments)
		}
		client.Close()
	}
}

// buildRuntime builds the production Runtime, or skips the test.
func buildRuntime(t *testing.T) string {
	t.Helper()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("set HEARTH_RUN_NATIVE_RUNTIME_TESTS=1 for the production Runtime build/process check")
	}
	return buildProgram(t, "./apps/runtime/cmd/runtime")
}

// buildProgram builds the command in folder, which begins at the repository's root.
func buildProgram(t *testing.T, folder string) string {
	t.Helper()
	executable := filepath.Join(t.TempDir(), "program")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	build := exec.Command("go", "build", "-o", executable, folder)
	build.Dir = "../../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build of %s: %v\n%s", folder, err, output)
	}
	return executable
}
