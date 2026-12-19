package runtime

import (
	"context"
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

// One plugin file serves every installed OpenCode. Early 1.x calls each export,
// 2.x takes only an object, and loads the file anew for each directory. A wrong
// form loses the status of every Terminal Chat; copies that do not share what
// they know report a sub-agent's end as the end of the turn.
func TestOpenCodePluginServesEveryVersion(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in JavaScript runtime")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	dir := t.TempDir()
	plugin := "const deliverNativeHook = async (kind, payload) => { globalThis.sent.push(payload.type + \":\" + payload.properties.sessionID); };\n" + string(nativeOpenCodePlugin)
	if err := os.WriteFile(filepath.Join(dir, "plugin.mjs"), []byte(plugin), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `
globalThis.sent = [];
const fail = (why) => { console.log(why); process.exit(1); };
for (const main of ["/$bunfs/root/src/index.js", "/$bunfs/root/src/cli/cmd/tui/worker.js", "B:\\~BUN\\root\\src\\index.js"]) {
  globalThis.Bun = { main };
  const old = await import("./plugin.mjs?" + encodeURIComponent(main));
  for (const entry of Object.values(old)) {
    if (typeof entry !== "function" || typeof (await entry({})).event !== "function") fail("1.x cannot call the export under " + main);
  }
}
// A Chat's server has no Terminal to report to, and its commands still need
// the session of the Chat, which a sub-agent's own session does not name.
const token = process.env.HEARTH_AGENT_SESSION_TOKEN;
delete process.env.HEARTH_AGENT_SESSION_TOKEN;
globalThis.Bun = { main: "/$bunfs/root/src/index.js" };
const hooks = await (await import("./plugin.mjs?commands")).default({});
await hooks.event({ event: { type: "session.created", properties: { info: { id: "worker", parentID: "chat" } } } });
for (const [sessionID, want] of [["chat", "chat"], ["worker", "chat"], [undefined, undefined]]) {
  const output = { env: {} };
  await hooks["shell.env"]({ cwd: "/", sessionID }, output);
  if (output.env.OPENCODE_SESSION_ID !== want) fail("a command of " + sessionID + " got " + output.env.OPENCODE_SESSION_ID);
}
process.env.HEARTH_AGENT_SESSION_TOKEN = token;
globalThis.Bun = { main: "/$bunfs/root/opencode" };
const copies = [];
for (const directory of ["a", "b"]) {
  const plugin = (await import("./plugin.mjs?" + directory)).default;
  if (typeof plugin !== "object" || !plugin.id || typeof plugin.setup !== "function") fail("2.x refuses the export");
  const queue = []; let wake = () => {};
  plugin.setup({ event: { subscribe: () => (async function* () { for (;;) { while (queue.length) yield queue.shift(); await new Promise((next) => { wake = next; }); } })() } });
  copies.push(async (event) => { queue.push(event); wake(); await new Promise((next) => setTimeout(next, 5)); });
}
const event = (id, type, data) => ({ id, type, data });
const turn = [
  event("1", "session.created", { sessionID: "root" }),
  event("2", "session.inbox.enqueued", { sessionID: "root", item: { type: "user", payload: { text: "hi" } } }),
  event("3", "session.text.started", { sessionID: "root" }),
  event("4", "session.created", { sessionID: "child", parentID: "root" }),
  event("5", "session.execution.succeeded", { sessionID: "child" }),
  event("6", "session.execution.succeeded", { sessionID: "root" }),
];
// The second copy is a whole event behind, then one turn.
for (const next of turn.slice(0, 4)) await copies[0](next);
for (const next of turn.slice(0, 2)) await copies[1](next);
await copies[1](turn[4]);
await copies[0](turn[4]);
await copies[0](turn[5]);
for (const next of [turn[2], turn[3], turn[5]]) await copies[1](next);
// Only a refusal ends a run whose server says that it shuts down.
for (const next of [
  event("7", "session.execution.started", { sessionID: "root" }),
  event("8", "session.execution.interrupted", { sessionID: "root", reason: "shutdown" }),
  event("9", "permission.replied", { sessionID: "root", reply: "reject" }),
  event("10", "session.execution.interrupted", { sessionID: "root", reason: "shutdown" }),
]) await copies[0](next);
console.log(sent.join(" "));
process.exit(0);
`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), node, "run.mjs")
	command.Dir, command.Env = dir, append(os.Environ(), "HEARTH_AGENT_SESSION_TOKEN=token")
	output, err := command.CombinedOutput()
	if want := "session.created:root UserPromptSubmit:root AssistantMessage:root SubagentStart:root SubagentStop:root session.idle:root session.status:root permission.replied:root session.idle:root"; err != nil || strings.TrimSpace(string(output)) != want {
		t.Fatalf("%v\n got %s\nwant %s", err, output, want)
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

// A CLI configuration that says nothing must not take down the Runtime with
// every Chat and Terminal in it.
func TestTerminalOpenCode2RouteTakesAnEmptyConfiguration(t *testing.T) {
	t.Parallel()
	for _, content := range []string{"null", "{}", ""} {
		home := t.TempDir()
		env, err := configureOpenCode2TerminalRoute(t.TempDir(), []string{"HOME=" + home, "OPENCODE_CLI_CONFIG_CONTENT=" + content})
		if err != nil || !strings.Contains(strings.Join(env, "\n"), "opencode-route") {
			t.Fatalf("%q: %v, %v", content, env, err)
		}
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
