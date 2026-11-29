package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func TestNativeTerminalTitlesFollowOwnedProviderSessions(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"codex", "claude", "opencode", "pi"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			hooks, err := NewNativeAgentHooks(filepath.Join(home, "hooks"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(hooks.Close)
			if err := hooks.SetEnabled(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			token, _, err := hooks.register(kind)
			if err != nil {
				t.Fatal(err)
			}
			other, _, err := hooks.register(kind)
			if err != nil {
				t.Fatal(err)
			}
			config := c.ProviderInstanceConfig{Kind: kind}
			const session = "owned"
			const generated = "Generated conversation title"
			env := map[string]string{}
			file, first, done := "", "UserPromptSubmit", "Stop"
			write := func(file, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			saveTitle := func() {}
			switch kind {
			case "codex":
				env["CODEX_HOME"] = home
				write(filepath.Join(home, "session_index.jsonl"), `{"id":"owned","thread_name":"Indexed title"}`)
				db, err := sql.Open("sqlite", filepath.Join(home, "state_14.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				if _, err = db.Exec("PRAGMA journal_mode = WAL; CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT)"); err != nil {
					t.Fatal(err)
				}
				saveTitle = func() {
					if _, err := db.Exec("INSERT INTO threads VALUES (?, ?)", session, generated); err != nil {
						t.Fatal(err)
					}
				}
			case "claude":
				env["CLAUDE_CONFIG_DIR"] = home
				file = filepath.Join(home, "projects", "checkout", "owned.jsonl")
				saveTitle = func() {
					write(file, fmt.Sprintf("{\"type\":\"ai-title\",\"sessionId\":\"owned\",\"aiTitle\":%q}\n", generated))
				}
			case "pi":
				env["PI_CODING_AGENT_DIR"] = home
				file = filepath.Join(home, "sessions", "checkout", "owned.jsonl")
				first, done = "before_agent_start", "agent_settled"
				saveTitle = func() {
					write(file, fmt.Sprintf("{\"type\":\"session\",\"id\":\"owned\"}\n{\"type\":\"session_info\",\"name\":%q}\n", generated))
				}
			case "opencode":
				done = "session.idle"
				host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method != http.MethodGet || req.URL.Path != "/session/owned" || req.URL.Query().Get("directory") != home {
						http.Error(w, "wrong session owner", http.StatusNotFound)
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"id": session, "title": generated})
				}))
				t.Cleanup(host.Close)
				config.ServerURL = &host.URL
			}
			hooks.setTerminalTitleReader(token, (&ChatService{}).providerTerminalTitleReader(config, env, home, home, nil))
			post := func(event, id, title string) {
				t.Helper()
				payload := map[string]string{"hook_event_name": event, "session_id": id, "transcript_path": file}
				if event == first {
					payload["prompt"] = "First prompt"
				}
				if title != "" {
					payload["title"] = title
				}
				raw, _ := json.Marshal(payload)
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, hooks.endpoint+"/hook/"+kind, strings.NewReader(string(raw)))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("X-Hearth-Agent-Session-Token", token)
				response, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = response.Body.Close()
				if response.StatusCode != http.StatusNoContent {
					t.Fatalf("Provider hook returned %d", response.StatusCode)
				}
			}
			post(first, session, "")
			if _, _, got := hooks.status(token); got != "First prompt" {
				t.Fatalf("initial fallback title = %q", got)
			}
			if kind == "codex" {
				saveTitle() // The current WAL entry must beat the old title index.
			}
			post(done, session, "")
			if file != "" {
				time.Sleep(80 * time.Millisecond) // Provider writes the title after turn completion.
				saveTitle()
			}
			deadline := time.Now().Add(6 * time.Second)
			for {
				if _, _, got := hooks.status(token); got == generated {
					break
				} else if time.Now().After(deadline) {
					t.Fatalf("title never reached its owning terminal: %q", got)
				}
				time.Sleep(15 * time.Millisecond)
			}
			if _, _, got := hooks.status(other); got != "" {
				t.Fatalf("another terminal received %q", got)
			}
			if kind == "opencode" {
				post("session.updated", session, "Updated independently")
				post("session.updated", "stale", "Unrelated name")
				if _, activity, title := hooks.status(token); title != "Updated independently" || activity != "done" {
					t.Fatalf("OpenCode metadata update altered session ownership/status: %q %q", activity, title)
				}
			}
			if kind == "claude" {
				started, canceled := make(chan struct{}), make(chan struct{})
				hooks.setTerminalTitleReader(token, func(ctx context.Context, _, _ string) nativeAgentTitle {
					close(started)
					<-ctx.Done()
					close(canceled)
					return providerNativeTitle("Title from retired session")
				})
				post(done, session, "")
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("title read did not start")
				}
				post(first, "replacement", "")
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatal("changing sessions left a stale title read running")
				}
				if _, _, title := hooks.status(token); title != "First prompt" {
					t.Fatalf("replaced session inherited old title %q", title)
				}
			}
			if kind == "pi" || kind == "claude" {
				file = filepath.Join(filepath.Dir(file), "resumed.jsonl")
				if kind == "pi" {
					write(file, "{\"type\":\"session\",\"id\":\"resumed\"}\n{\"type\":\"message\",\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":\"Original prompt in resumed session\"}]}}\n")
				} else {
					hooks.setTerminalTitleReader(token, (&ChatService{}).providerTerminalTitleReader(config, env, home, home, nil))
					write(file, "{\"type\":\"ai-title\",\"sessionId\":\"resumed\",\"aiTitle\":\"Original prompt in resumed session\"}\n")
				}
				post("session_start", "resumed", "")
				deadline := time.Now().Add(2 * time.Second)
				for {
					_, activity, title := hooks.status(token)
					if activity == "idle" && title == "Original prompt in resumed session" {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("resume required a new prompt to resolve title: %q %q", activity, title)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		})
	}
}

func TestNativeAgentHooksPreserveOwnershipWhenDisabled(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hooks, err := NewNativeAgentHooks(filepath.Join(root, "native"))
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	target := nativeAgentHookTarget{"codex", filepath.Join(root, "codex")}
	hooks.discover = func() []nativeAgentHookTarget { return []nativeAgentHookTarget{target} }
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
	if !strings.Contains(string(raw), "user-owned") || strings.Contains(string(raw), nativeHookMarker) {
		t.Fatal("disable removed a user hook or retained a Hearth hook")
	}
	hooks.unregister(a)
	if code := post(a, "codex", "Stop"); code != http.StatusForbidden {
		t.Fatalf("closed pane accepted activity: %d", code)
	}
}

func TestNativeAgentHooksReplaceDuplicateInstallationEntries(t *testing.T) {
	t.Parallel()
	for kind, configName := range map[string]string{"claude": "settings.json", "codex": "hooks.json"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			target := nativeAgentHookTarget{kind, filepath.Join(root, "provider's config")}
			filename := nativeCommandFilename(kind)
			priorCommand := func(installation string) string {
				return nativeHookCommand(filepath.Join(root, installation, "agent-hooks", filename)) + nativeHookCommandTag
			}
			path := filepath.Join(target.Directory, configName)
			electronCommand := nativeHookCommand(filepath.Join(root, "electron", "hearth-agent-session-"+kind+".sh"))
			raw := fmt.Appendf(nil, `{"hooks":{"Stop":[{"matcher":"user-matcher","hooks":[{"type":"command","command":"user-owned"},{"type":"command","command":%q},{"type":"command","command":%q}]},{"hooks":[{"type":"command","command":%q}]}]}}`, electronCommand, priorCommand("older"), priorCommand("older's second copy"))
			if err := writeNativeHookFile(path, raw); err != nil {
				t.Fatal(err)
			}
			trustPath := filepath.Join(target.Directory, "config.toml")
			removedHash := nativeCodexTrustHash("stop", priorCommand("older"))
			if kind == "codex" {
				trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = %q\n\n[hooks.state.%q]\ntrusted_hash = \"sha256:user\"\n", path+":stop:1:0", removedHash, path+":stop:0:0")
				if err := writeNativeHookFile(trustPath, []byte(trust)); err != nil {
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
			hooks := &NativeAgentHooks{root: filepath.Join(root, "dev", "agent-hooks"), targets: map[nativeAgentHookTarget]bool{target: true}}
			script := filepath.Join(hooks.root, nativeCommandFilename(kind))
			newCommand := nativeHookCommand(script) + nativeHookCommandTag
			wantEnabled := []string{"user-owned", electronCommand, newCommand}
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
				if err != nil || strings.Contains(string(trust), removedHash) || !strings.Contains(string(trust), "sha256:user") || !strings.Contains(string(trust), nativeCodexTrustHash("stop", newCommand)) {
					t.Fatalf("Codex trust did not migrate with the owned command: %v", err)
				}
			}
			if err := hooks.SetEnabled(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			assertCommands([]string{"user-owned", electronCommand})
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

func TestNativeAgentHooksRepairIncompleteTrustWithoutLosingSettings(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	config := filepath.Join(target, "config.toml")
	hooks := filepath.Join(target, "hooks.json")
	key := hooks + ":stop:0:0"
	trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:existing\"\n", key)
	userSettings := "[other]\nnotes = '''\n# BEGIN " + nativeHookMarker + "\nThis is string content.\n'''\n"
	raw := "# BEGIN " + nativeHookMarker + "\n" + trust + "\n" + userSettings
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

func TestNativeAgentHooksPersistHealthyProviderDespiteAnotherProviderFailure(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("command hook requires a POSIX shell")
	}
	root := t.TempDir()
	hooks, err := NewNativeAgentHooks(filepath.Join(root, "agent-hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	broken := nativeAgentHookTarget{"codex", filepath.Join(root, "codex")}
	healthy := nativeAgentHookTarget{"claude", filepath.Join(root, "claude")}
	if err := writeNativeHookFile(filepath.Join(broken.Directory, "hooks.json"), []byte("{")); err != nil {
		t.Fatal(err)
	}
	hooks.discover = func() []nativeAgentHookTarget { return []nativeAgentHookTarget{broken, healthy} }
	if err := hooks.SetEnabled(t.Context(), true); err == nil {
		t.Fatal("isolated Codex configuration error went unreported")
	}
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	token, env, err := hooks.register("claude")
	if err != nil {
		t.Fatal(err)
	}
	key := nativeTerminalKey{worktree: "worktree", tab: "terminal", pane: "pane"}
	hooks.setTerminalRecovery(token, &nativeTerminalRecoveryCapture{
		storage: store, key: key,
		base: nativeTerminalRecovery{kind: "claude", cwd: root,
			metadata: nativeTerminalRecoveryMetadata{ProviderInstanceID: "claude-instance"}},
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

func TestNativeTerminalOpenCodeRoutePersistsTheSelectedSession(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hooks, err := NewNativeAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	hooks.discover = func() []nativeAgentHookTarget { return nil }
	if err := hooks.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	token, _, err := hooks.register("opencode")
	if err != nil {
		t.Fatal(err)
	}
	key := nativeTerminalKey{"worktree", "tab", "pane"}
	hooks.setTerminalRecovery(token, &nativeTerminalRecoveryCapture{
		storage: store, key: key, base: nativeTerminalRecovery{
			kind: "opencode", cwd: dir, metadata: nativeTerminalRecoveryMetadata{ProviderInstanceID: "opencode-instance"},
		},
	})
	hooks.updateOpenCodeTerminalRoute(token, "ses_first")
	pane := &nativeTerminalPane{hooks: hooks, observeOpenCodeRoute: true, openCodeRouteToken: token, providerLaunchDir: dir}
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

// A resumed Codex session reports no SessionStart, so the sidebar must not
// keep showing it as still connecting once its screen is drawn and quiet,
// nor call it ready while it is still drawing; a state a hook did report is
// left alone.
func TestNativeAgentHooksSettleQuietResumedSession(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	hooks, err := NewNativeAgentHooks(filepath.Join(dir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	hooks.discover = func() []nativeAgentHookTarget { return nil }
	if err := hooks.SetEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	resume := func() string {
		token, _, err := hooks.register("codex")
		if err != nil {
			t.Fatal(err)
		}
		hooks.setTerminalRecovery(token, &nativeTerminalRecoveryCapture{
			last: &nativeTerminalRecovery{kind: "codex", session: "codex-previous", cwd: dir},
			base: nativeTerminalRecovery{kind: "codex", cwd: dir},
		})
		if _, activity, _ := hooks.status(token); activity != "connecting" {
			t.Fatalf("a resumed session started as %q, not connecting", activity)
		}
		return token
	}
	start := time.Now()
	ready := recoveryReadiness{started: start}
	screen := ""
	at := func(d time.Duration) bool { return ready.observe(func() string { return screen }, start.Add(d)) }
	if at(time.Second) {
		t.Fatal("a resumed session was ready before drawing anything")
	}
	screen = "Codex\n> "
	if at(2 * time.Second) {
		t.Fatal("a resumed session was ready while still drawing")
	}
	if !at(3 * time.Second) {
		t.Fatal("a drawn, quiet resumed session stayed connecting")
	}
	if !(&recoveryReadiness{started: start}).observe(func() string { return "" }, start.Add(recoveryDrawLimit)) {
		t.Fatal("a resumed session that never draws stayed connecting")
	}
	quiet := resume()
	hooks.settleRecovered(quiet)
	if _, activity, _ := hooks.status(quiet); activity != "idle" {
		t.Fatalf("a quiet resumed session stayed %q", activity)
	}
	busy := resume()
	hooks.mu.Lock()
	hooks.bindings[busy].activity.parent = "working"
	hooks.mu.Unlock()
	hooks.settleRecovered(busy)
	if _, activity, _ := hooks.status(busy); activity != "working" {
		t.Fatalf("settling replaced a reported state with %q", activity)
	}
}

// Offline reports belong to the original pane and account. Recovered activity
// may be displayed, but cannot authorize input or claim historical work is live.
func TestNativeHookReplayRetainsOwnerWithoutAuthorizingInput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	open := func() *NativeAgentHooks {
		h, err := NewNativeAgentHooks(root)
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
	key := nativeTerminalKey{"worktree", "tab", "pane"}
	register := func(h *NativeAgentHooks, key nativeTerminalKey, account string) (string, string) {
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
		k nativeTerminalKey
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
