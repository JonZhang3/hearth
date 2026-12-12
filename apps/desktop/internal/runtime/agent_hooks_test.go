package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAgentHooksPreserveOwnershipWhenDisabled(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hooks, err := NewAgentHooks(filepath.Join(root, "native"))
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	target := agentHookTarget{"codex", filepath.Join(root, "codex")}
	hooks.discover = func() []agentHookTarget { return []agentHookTarget{target} }
	if err := os.Mkdir(target.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(target.Directory, "hooks.json")
	if err := os.WriteFile(config, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-owned","timeout":10}]}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	// Codex may persist trust separately after its config editor rewrites TOML.
	trustConfig := filepath.Join(target.Directory, "config.toml")
	existingTrust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:existing\"\n", config+":stop:1:0")
	if err := os.WriteFile(trustConfig, []byte(existingTrust), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for range 2 {
		if err := hooks.SetEnabled(ctx, true); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(trustConfig)
		if err != nil {
			t.Fatal(err)
		}
		header, _, _ := strings.Cut(existingTrust, "\n")
		if strings.Count(string(raw), header) != 1 || !strings.Contains(string(raw), existingTrust) {
			t.Fatal("enabling Hearth hooks duplicated or replaced existing Codex trust")
		}
	}
	a, _, err := hooks.register("codex")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := hooks.register("codex")
	if err != nil {
		t.Fatal(err)
	}
	post := func(token, kind, event string) int {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"hook_event_name": event, "session_id": "owned-session"})
		req, err := http.NewRequest(http.MethodPost, hooks.endpoint+"/hook/"+kind, strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Hearth-Agent-Session-Token", token)
		client := &http.Client{Timeout: time.Second}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(a, "claude", "UserPromptSubmit"); code != http.StatusForbidden {
		t.Fatalf("Provider mismatch accepted: %d", code)
	}
	if code := post(a, "codex", "UserPromptSubmit"); code != http.StatusNoContent {
		t.Fatalf("owned event rejected: %d", code)
	}
	if _, got, _ := hooks.status(a); got != "working" {
		t.Fatalf("owned activity is %q", got)
	}
	if _, got, _ := hooks.status(b); got != "" {
		t.Fatalf("activity leaked into another pane: %q", got)
	}
	// Codex sends no Stop for an interrupted turn.
	if code := post(a, "codex", "Interrupt"); code != http.StatusNoContent {
		t.Fatalf("interrupt rejected: %d", code)
	}
	if _, got, _ := hooks.status(a); got != "idle" {
		t.Fatalf("interrupted turn still reports %q", got)
	}
	if err := hooks.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	_ = post(a, "codex", "Stop")
	if _, got, _ := hooks.status(a); got != "" {
		t.Fatalf("late event repopulated disabled activity: %q", got)
	}
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "user-owned") || strings.Contains(string(raw), hookMarker) {
		t.Fatal("disable removed a user hook or retained a Hearth hook")
	}
	hooks.unregister(a)
	if code := post(a, "codex", "Stop"); code != http.StatusForbidden {
		t.Fatalf("closed pane accepted activity: %d", code)
	}
}

func TestAgentHooksReplaceDuplicateInstallationEntries(t *testing.T) {
	t.Parallel()
	for kind, configName := range map[string]string{"claude": "settings.json", "codex": "hooks.json"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			target := agentHookTarget{kind, filepath.Join(root, "provider's config")}
			filename := nativeCommandFilename(kind)
			priorCommand := func(installation string) string {
				return hookCommand(filepath.Join(root, installation, "agent-hooks", filename)) + hookCommandTag
			}
			path := filepath.Join(target.Directory, configName)
			previousCommand := hookCommand(filepath.Join(root, "previous-install", "hearth-agent-session-"+kind+".sh"))
			// An earlier release of this installation registered the same script untagged.
			legacyCommand := hookCommand(filepath.Join(root, "dev", "agent-hooks", filename))
			raw := fmt.Appendf(nil, `{"hooks":{"Stop":[{"matcher":"user-matcher","hooks":[{"type":"command","command":"user-owned"},{"type":"command","command":%q},{"type":"command","command":%q}]},{"hooks":[{"type":"command","command":%q}]},{"hooks":[{"type":"command","command":%q}]}]}}`, previousCommand, priorCommand("older"), priorCommand("older's second copy"), legacyCommand)
			if err := writeHookFile(path, raw); err != nil {
				t.Fatal(err)
			}
			trustPath := filepath.Join(target.Directory, "config.toml")
			removedHash := nativeCodexTrustHash("stop", priorCommand("older"))
			legacyHash := nativeCodexTrustHash("stop", legacyCommand)
			if kind == "codex" {
				trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = %q\n\n[hooks.state.%q]\ntrusted_hash = \"sha256:user\"\n\n[hooks.state.%q]\ntrusted_hash = %q\n", path+":stop:1:0", removedHash, path+":stop:0:0", path+":stop:2:0", legacyHash)
				if err := writeHookFile(trustPath, []byte(trust)); err != nil {
					t.Fatal(err)
				}
			}
			assertCommands := func(want []string) {
				t.Helper()
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var config struct {
					Hooks map[string][]struct {
						Matcher string
						Hooks   []struct{ Command string }
					}
				}
				if err := json.Unmarshal(raw, &config); err != nil {
					t.Fatal(err)
				}
				entries := config.Hooks["Stop"]
				if len(entries) == 0 || entries[0].Matcher != "user-matcher" {
					t.Fatal("reconciliation lost the user hook matcher")
				}
				var commands []string
				for _, entry := range entries {
					for _, hook := range entry.Hooks {
						commands = append(commands, hook.Command)
					}
				}
				if !slices.Equal(commands, want) {
					t.Fatalf("Stop commands = %q, want %q", commands, want)
				}
			}
			hooks := &AgentHooks{root: filepath.Join(root, "dev", "agent-hooks"), targets: map[agentHookTarget]bool{target: true}}
			script := filepath.Join(hooks.root, nativeCommandFilename(kind))
			newCommand := hookCommand(script) + hookCommandTag
			wantEnabled := []string{"user-owned", previousCommand, newCommand}
			knownModTime := time.Unix(1700000000, 0)
			for index := range 2 {
				if err := hooks.reconcile(target, true); err != nil {
					t.Fatal(err)
				}
				assertCommands(wantEnabled)
				if index == 0 {
					if err := os.Chtimes(path, knownModTime, knownModTime); err != nil {
						t.Fatal(err)
					}
				} else if info, err := os.Stat(path); err != nil {
					t.Fatal(err)
				} else if !info.ModTime().Equal(knownModTime) {
					t.Fatal("restarting with the same hooks rewrote the shared configuration")
				}
			}
			if _, err := os.Stat(script); err != nil {
				t.Fatal(err)
			}
			if kind == "codex" {
				trust, err := os.ReadFile(trustPath)
				if err != nil || strings.Contains(string(trust), removedHash) || strings.Contains(string(trust), legacyHash) || !strings.Contains(string(trust), "sha256:user") || !strings.Contains(string(trust), nativeCodexTrustHash("stop", newCommand)) {
					t.Fatalf("Codex trust did not migrate with the owned command: %v", err)
				}
			}
			if err := hooks.SetEnabled(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			assertCommands([]string{"user-owned", previousCommand})
			if _, err := os.Stat(script); !os.IsNotExist(err) {
				t.Fatalf("disabled hook script still present or inaccessible: %v", err)
			}
			if err := hooks.SetEnabled(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			assertCommands(wantEnabled)
		})
	}
}

func TestAgentHooksRepairIncompleteTrustWithoutLosingSettings(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	config := filepath.Join(target, "config.toml")
	hooks := filepath.Join(target, "hooks.json")
	key := hooks + ":stop:0:0"
	trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:existing\"\n", key)
	userSettings := "[other]\nnotes = '''\n# BEGIN " + hookMarker + "\nThis is string content.\n'''\n"
	raw := "# BEGIN " + hookMarker + "\n" + trust + "\n" + userSettings
	if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]int{"Stop": 0, "SessionStart": 0}
	reconcile := func() string {
		t.Helper()
		if err := reconcileNativeCodexTrust(config, hooks, "/bin/sh 'hook.sh'", args, nil); err != nil {
			t.Fatal(err)
		}
		repaired, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		return string(repaired)
	}
	got := reconcile()
	if !strings.Contains(got, trust) || !strings.Contains(got, userSettings) || strings.Count(got, trust) != 1 {
		t.Fatal("recovering the orphan marker changed user settings or trust")
	}
	if !nativeCodexTrustKeys(got)[hooks+":session_start:0:0"] {
		t.Fatal("repair omitted the missing managed hook trust entry")
	}
	if again := reconcile(); got != again {
		t.Fatal("reconciling repaired trust on restart changed the file again")
	}
}

func TestAgentHooksPersistHealthyProviderDespiteAnotherProviderFailure(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("command hook requires a POSIX shell")
	}
	root := t.TempDir()
	hooks, err := NewAgentHooks(filepath.Join(root, "agent-hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	broken := agentHookTarget{"codex", filepath.Join(root, "codex")}
	healthy := agentHookTarget{"claude", filepath.Join(root, "claude")}
	if err := writeHookFile(filepath.Join(broken.Directory, "hooks.json"), []byte("{")); err != nil {
		t.Fatal(err)
	}
	hooks.discover = func() []agentHookTarget { return []agentHookTarget{broken, healthy} }
	if err := hooks.SetEnabled(t.Context(), true); err == nil {
		t.Fatal("isolated Codex configuration error went unreported")
	}
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	token, env, err := hooks.register("claude")
	if err != nil {
		t.Fatal(err)
	}
	key := terminalKey{worktree: "worktree", tab: "terminal", pane: "pane"}
	hooks.setTerminalRecovery(token, &terminalRecoveryCapture{
		storage: store, key: key,
		base: terminalRecovery{kind: "claude", cwd: root,
			metadata: terminalRecoveryMetadata{ProviderInstanceID: "claude-instance"}},
	})
	cmd := exec.Command("/bin/sh", filepath.Join(hooks.root, "hearth-agent-session-claude.sh"))
	cmd.Env = env
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"claude-previous-conversation"}`)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	record, err := store.terminalRecovery(t.Context(), key)
	if err != nil || record == nil || record.session != "claude-previous-conversation" {
		t.Fatalf("the working Provider's authenticated hook did not save its session: %v", err)
	}
}

func TestTerminalOpenCodeRoutePersistsTheSelectedSession(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hooks, err := NewAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	hooks.discover = func() []agentHookTarget { return nil }
	if err := hooks.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	token, _, err := hooks.register("opencode")
	if err != nil {
		t.Fatal(err)
	}
	key := terminalKey{"worktree", "tab", "pane"}
	hooks.setTerminalRecovery(token, &terminalRecoveryCapture{
		storage: store, key: key, base: terminalRecovery{
			kind: "opencode", cwd: dir, metadata: terminalRecoveryMetadata{ProviderInstanceID: "opencode-instance"},
		},
	})
	hooks.updateOpenCodeTerminalRoute(token, "ses_first")
	pane := &terminalPane{hooks: hooks, observeOpenCodeRoute: true, openCodeRouteToken: token, providerLaunchDir: dir}
	route := filepath.Join(dir, "opencode-route")
	if err := os.WriteFile(route, []byte("ses_second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pane.syncOpenCodeRoute()
	event := httptest.NewRequest(http.MethodPost, "/hook/opencode", strings.NewReader(`{"type":"UserPromptSubmit","properties":{"sessionID":"ses_first"}}`))
	event.Header.Set("X-Hearth-Agent-Session-Token", token)
	hooks.handle(httptest.NewRecorder(), event)
	saved, err := store.terminalRecovery(t.Context(), key)
	if err != nil || saved == nil || saved.session != "ses_second" {
		t.Fatalf("late background work overrode the TUI's selected session: %v, %v", saved, err)
	}
	if err := os.WriteFile(route, []byte("\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pane.syncOpenCodeRoute()
	if saved, err := store.terminalRecovery(t.Context(), key); err != nil || saved != nil {
		t.Fatalf("returning to the OpenCode home retained a previous session: %v, %v", saved, err)
	}
}

// Offline reports belong to the original pane and account. Recovered activity
// may be displayed, but cannot authorize input or claim historical work is live.
func TestHookReplayRetainsOwnerWithoutAuthorizingInput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	open := func() *AgentHooks {
		h, err := NewAgentHooks(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		if err = h.SetEnabled(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := open()
	key := terminalKey{"worktree", "tab", "pane"}
	register := func(h *AgentHooks, key terminalKey, account string) (string, string) {
		token, _, err := h.registerPane("claude", key, "instance", &account)
		if err != nil {
			t.Fatal(err)
		}
		return token, h.bindings[token].spool
	}
	childToken, dir := register(h, key, "account")
	put := func(name, payload string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("claude-child", `{"hook_event_name":"SubagentStop","session_id":"session","agent_id":"child"}`)
	h.replay(childToken)
	if kind, activity, _ := h.status(childToken); kind != "claude" || activity != "idle" {
		t.Fatal("child completion was not replayed", kind, activity)
	}
	if kind, _ := h.annotationAgent(childToken); kind != "" {
		t.Fatal("child completion alone authorized foreground input")
	}
	put("claude-1", `{"hook_event_name":"UserPromptSubmit","session_id":"session"}`)
	h.Close()
	h = open()
	otherPane := key
	otherPane.pane = "second"
	for _, owner := range []struct {
		k terminalKey
		a string
	}{{otherPane, "account"}, {key, "different-account"}} {
		token, _ := register(h, owner.k, owner.a)
		h.replay(token)
		if k, _, _ := h.status(token); k != "" {
			t.Fatal("offline report escaped its owner")
		}
	}
	token, _ := register(h, key, "account")
	h.replay(token)
	if _, activity, _ := h.status(token); activity != "unknown" {
		t.Fatalf("historical work reported as %q", activity)
	}
	put("claude-bad", "{")
	put("claude-expired", `{"hook_event_name":"SessionEnd","session_id":"session"}`)
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "claude-expired"), old, old); err != nil {
		t.Fatal(err)
	}
	put("claude-stop", `{"hook_event_name":"Stop","session_id":"session"}`)
	h.replay(token)
	foreground, _ := h.annotationAgent(token)
	if _, activity, _ := h.status(token); activity != "done" || foreground != "" {
		t.Fatal("replayed completion authorized foreground input or was lost")
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatal("consumed or invalid records retained", err)
	}
	put("claude-disabled", `{"hook_event_name":"Stop","session_id":"session"}`)
	if err := h.SetEnabled(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	h.replay(token)
	if kind, _, _ := h.status(token); kind != "" {
		t.Fatal("disabled activity returned after reenable")
	}
}

// An agent Terminal session is listed by when the user last prompted it. A
// prompt replayed after its pane reattaches happened before, and must not
// move it above Chats used since; a prompt as it happens moves it to the top,
// even one in the same second as another Chat's.
func TestTerminalChatMovesOnlyWhenItsAgentIsPrompted(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	for _, tab := range []struct{ id, created string }{{"older", "2026-01-01T00:00:00Z"}, {"newer", "2026-01-02T00:00:00Z"}} {
		if err := storage.CreateTerminalChat("worktree", &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: tab.id, Kind: "terminal", CreatedAt: tab.created}}); err != nil {
			t.Fatal(err)
		}
	}
	order := func() []string {
		t.Helper()
		rows, err := storage.listChatHistory(t.Context(), c.ChatListRead{ProjectID: "project"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.id)
		}
		return ids
	}
	h, err := NewAgentHooks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	recorded := make(chan error, 4)
	h.OnTerminalChatEvent(func(tab string, event TerminalChatEvent, at time.Time) {
		_, err := storage.RecordTerminalChatEvent(tab, event, at)
		recorded <- err
	})
	if err = h.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	account := "account"
	token, _, err := h.registerPane("claude", terminalKey{"worktree", "older", "pane"}, "instance", &account)
	if err != nil {
		t.Fatal(err)
	}
	prompt := `{"hook_event_name":"UserPromptSubmit","session_id":"session"}`
	if err = os.WriteFile(filepath.Join(h.bindings[token].spool, "claude-1"), []byte(prompt), 0600); err != nil {
		t.Fatal(err)
	}
	h.replay(token)
	if got := order(); !slices.Equal(got, []string{"newer", "older"}) {
		t.Fatalf("a replayed prompt reordered the Project: %v", got)
	}
	var data map[string]any
	if err = json.Unmarshal([]byte(prompt), &data); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.consumeLocked(h.bindings[token], "claude", data, false)
	h.mu.Unlock()
	if err = <-recorded; err != nil {
		t.Fatal(err)
	}
	if got := order(); !slices.Equal(got, []string{"older", "newer"}) {
		t.Fatalf("a prompt did not move its Terminal session to the top: %v", got)
	}
	// Prompts within one second still list the latest first.
	for _, prompt := range []struct{ tab, at string }{{"newer", "2030-01-01T00:00:05Z"}, {"older", "2030-01-01T00:00:05.1Z"}, {"newer", "2030-01-01T00:00:05.12Z"}} {
		at, _ := time.Parse(time.RFC3339Nano, prompt.at)
		if _, err := storage.RecordTerminalChatEvent(prompt.tab, TerminalChatPrompt, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := order(); !slices.Equal(got, []string{"newer", "older"}) {
		t.Fatalf("prompts within one second listed out of order: %v", got)
	}
	// A prompt replayed with its own time, finer than the stored millisecond,
	// is no new prompt: nothing moves or is published.
	replayed, _ := time.Parse(time.RFC3339Nano, "2030-01-01T00:00:05.1209Z")
	if project, err := storage.RecordTerminalChatEvent("newer", TerminalChatPrompt, replayed); err != nil || project != "" {
		t.Fatal("a replayed prompt was recorded as new", project, err)
	}
}

// Claude sends no Stop for an interrupted turn. Its idle prompt must settle
// that turn without erasing a finished result the user has not seen.
func TestClaudeIdlePromptSettlesInterruptedTurnOnly(t *testing.T) {
	t.Parallel()
	idle := map[string]any{"hook_event_name": "Notification", "notification_type": "idle_prompt", "session_id": "s"}
	var a terminalActivity
	a.consume("claude", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s", "prompt": "build"}, false)
	a.consume("claude", map[string]any{"hook_event_name": "PreToolUse", "session_id": "s", "tool_name": "Bash"}, false)
	a.consume("claude", idle, false)
	if got := a.status(); got != "idle" {
		t.Fatalf("interrupted turn reports %q", got)
	}
	a.consume("claude", map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s", "prompt": "again"}, false)
	a.consume("claude", map[string]any{"hook_event_name": "Stop", "session_id": "s"}, false)
	a.consume("claude", idle, false)
	if got := a.status(); got != "done" {
		t.Fatalf("idle prompt replaced a finished turn with %q", got)
	}
}

// Codex rewrites config.toml when the user trusts a hook and can move the
// end marker past unrelated tables. Reconciling must keep those settings and
// the trust decisions Codex recorded itself.
func TestAgentHooksKeepCodexSettingsAfterTheMarkerMoves(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	config := filepath.Join(target, "config.toml")
	hooks := filepath.Join(target, "hooks.json")
	command := "/bin/sh 'hook.sh'" + hookCommandTag
	header := func(label string, index int) string {
		return fmt.Sprintf("[hooks.state.%q]\n", fmt.Sprintf("%s:%s:%d:0", hooks, label, index))
	}
	codexTrust := header("interrupt", 1) + "trusted_hash = \"sha256:recorded-by-codex\"\n"
	userSettings := "[notice]\nhide_rate_limit_model_nudge = true\n\n[projects.\"/work\"]\ntrust_level = \"trusted\"\n"
	raw := "# BEGIN " + hookMarker + "\n" +
		header("stop", 0) + fmt.Sprintf("trusted_hash = %q\n", nativeCodexTrustHash("stop", command)) +
		codexTrust + userSettings + "# END " + hookMarker + "\n"
	if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	positions := map[string]int{"Stop": 0, "Interrupt": 1}
	for range 2 {
		if err := reconcileNativeCodexTrust(config, hooks, command, positions, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), userSettings) || strings.Count(string(got), codexTrust) != 1 {
		t.Fatalf("reconciling removed Codex settings or trust:\n%s", got)
	}
	if strings.Count(string(got), header("stop", 0)) != 1 || strings.Count(string(got), header("interrupt", 1)) != 1 {
		t.Fatalf("reconciling declared a trust table twice:\n%s", got)
	}
}
