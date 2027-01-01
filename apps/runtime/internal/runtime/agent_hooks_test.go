package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// An earlier release installed its hooks in the Provider's own configuration.
// Left there, they would report every event of a launch twice.
func TestAgentHooksRemoveTheirInstallationAndKeepPanesApart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hooks, err := NewAgentHooks(filepath.Join(root, "agent-hooks"))
	if err != nil {
		t.Fatal(err)
	}
	defer hooks.Close()
	target := agentHookTarget{"codex", filepath.Join(root, "codex")}
	installed := hookCommand(filepath.Join(hooks.root, nativeCommandFilename("codex"))) + hookCommandTag
	config := filepath.Join(target.Directory, "hooks.json")
	if err := writeHookFile(config, fmt.Appendf(nil, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-owned","timeout":10}]},{"hooks":[{"type":"command","command":%q,"timeout":10}]}]}}`, installed)); err != nil {
		t.Fatal(err)
	}
	// Codex may persist trust separately after its config editor rewrites TOML.
	trustConfig := filepath.Join(target.Directory, "config.toml")
	existingTrust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:existing\"\n", config+":stop:0:0")
	managed := fmt.Sprintf("# BEGIN %s\n[hooks.state.%q]\ntrusted_hash = %q\n# END %s\n", hookMarker, config+":stop:1:0", nativeCodexTrustHash("stop", installed, 10), hookMarker)
	if err := writeHookFile(trustConfig, []byte(existingTrust+managed)); err != nil {
		t.Fatal(err)
	}
	// The plugin it left for OpenCode, and an unrelated file of the same name
	// where it recorded Pi.
	openCodePlugin := filepath.Join(root, "opencode", "plugins", hookMarker+".js")
	piExtension := filepath.Join(root, "pi", "extensions", hookMarker+".ts")
	if err := writeHookFile(openCodePlugin, []byte("// "+hookMarker+"\nexport default {}\n")); err != nil {
		t.Fatal(err)
	}
	if err := writeHookFile(piExtension, []byte("// the user's own\n")); err != nil {
		t.Fatal(err)
	}
	// Settings Claude refuses to read stay as they are, and keep nothing else
	// from being cleaned.
	claudeSettings := filepath.Join(root, "claude", "settings.json")
	if err := writeHookFile(claudeSettings, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	// The record earlier releases kept of where they installed, now unread.
	if err := writeHookFile(filepath.Join(hooks.root, "targets.json"), []byte("{truncated")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hooks.removeInstalled(ctx, map[string]string{
		"CODEX_HOME": target.Directory, "CLAUDE_CONFIG_DIR": filepath.Join(root, "claude"),
		"OPENCODE_CONFIG_DIR": filepath.Join(root, "opencode"), "PI_CODING_AGENT_DIR": filepath.Join(root, "pi"),
	}, root)
	if raw, err := os.ReadFile(claudeSettings); err != nil || string(raw) != "{not json" {
		t.Fatalf("cleanup changed settings it could not read: %q, %v", raw, err)
	}
	if raw, err := os.ReadFile(config); err != nil || !strings.Contains(string(raw), "user-owned") || strings.Contains(string(raw), hookMarker) {
		t.Fatalf("removing the installation lost a user hook or kept Hearth's: %s, %v", raw, err)
	}
	if raw, err := os.ReadFile(trustConfig); err != nil || string(raw) != existingTrust {
		t.Fatalf("removing the installation changed the user's Codex trust: %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(hooks.root, "targets.json")); !os.IsNotExist(err) {
		t.Fatalf("the unread record was kept: %v", err)
	}
	if _, err := os.Stat(openCodePlugin); !os.IsNotExist(err) {
		t.Fatalf("the OpenCode plugin would report every event twice: %v", err)
	}
	if _, err := os.Stat(piExtension); err != nil {
		t.Fatalf("removal took a file Hearth did not write: %v", err)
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
	hooks.unregister(a)
	if code := post(a, "codex", "Stop"); code != http.StatusForbidden {
		t.Fatalf("closed pane accepted activity: %d", code)
	}
}

// Several Hearth installations, such as a release and a development build,
// share the Providers' configuration. Each still relies on its own hooks until
// it moves to launch hooks, so removal takes only this installation's.
func TestAgentHooksRemoveOnlyTheirInstallationsEntries(t *testing.T) {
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
			raw := fmt.Appendf(nil, `{"hooks":{"Stop":[{"matcher":"user-matcher","hooks":[{"type":"command","command":"user-owned"},{"type":"command","command":%q},{"type":"command","command":%q}]},{"hooks":[{"type":"command","command":%q}]},{"hooks":[{"type":"command","command":%q}]}]}}`, previousCommand, priorCommand("release"), priorCommand("dev"), legacyCommand)
			if err := writeHookFile(path, raw); err != nil {
				t.Fatal(err)
			}
			trustPath := filepath.Join(target.Directory, "config.toml")
			removedHash := nativeCodexTrustHash("stop", priorCommand("dev"), 10)
			legacyHash := nativeCodexTrustHash("stop", legacyCommand, 10)
			releaseHash := nativeCodexTrustHash("stop", priorCommand("release"), 10)
			if kind == "codex" {
				trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = %q\n\n[hooks.state.%q]\ntrusted_hash = \"sha256:user\"\n\n[hooks.state.%q]\ntrusted_hash = %q\n\n[hooks.state.%q]\ntrusted_hash = %q\n", path+":stop:1:0", removedHash, path+":stop:0:0", path+":stop:2:0", legacyHash, path+":stop:0:2", releaseHash)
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
					t.Fatal("removal lost the user hook matcher")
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
			hooks := &AgentHooks{root: filepath.Join(root, "dev", "agent-hooks")}
			want := []string{"user-owned", previousCommand, priorCommand("release")}
			knownModTime := time.Unix(1700000000, 0)
			for index := range 2 {
				if err := hooks.uninstall(target); err != nil {
					t.Fatal(err)
				}
				assertCommands(want)
				if index == 0 {
					if err := os.Chtimes(path, knownModTime, knownModTime); err != nil {
						t.Fatal(err)
					}
				} else if info, err := os.Stat(path); err != nil {
					t.Fatal(err)
				} else if !info.ModTime().Equal(knownModTime) {
					t.Fatal("removing nothing rewrote the shared configuration")
				}
			}
			if kind == "codex" {
				trust, err := os.ReadFile(trustPath)
				if err != nil || strings.Contains(string(trust), removedHash) || strings.Contains(string(trust), legacyHash) || !strings.Contains(string(trust), "sha256:user") || !strings.Contains(string(trust), releaseHash) {
					t.Fatalf("Codex trust did not leave with the removed commands: %v", err)
				}
			}
		})
	}
}

// A marker left without its end, or one that only appears in a string, must
// not take the user's settings or trust with it.
func TestAgentHooksRemovalKeepsSettingsAfterAnOrphanMarker(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	config := filepath.Join(target, "config.toml")
	hooks := filepath.Join(target, "hooks.json")
	trust := fmt.Sprintf("[hooks.state.%q]\ntrusted_hash = \"sha256:existing\"\n", hooks+":stop:0:0")
	userSettings := "[other]\nnotes = '''\n# BEGIN " + hookMarker + "\nThis is string content.\n'''\n"
	if err := os.WriteFile(config, []byte("# BEGIN "+hookMarker+"\n"+trust+"\n"+userSettings), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := removeNativeCodexTrust(config, hooks, "/bin/sh 'hook.sh'", nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(config)
	if err != nil || strings.Count(string(got), trust) != 1 || strings.Count(string(got), userSettings) != 1 {
		t.Fatalf("removal changed user settings or trust: %q, %v", got, err)
	}
}

// A resumed Terminal Chat continues the conversation its hook reported.
func TestClaudeLaunchHookSavesItsSessionForRecovery(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hooks, err := NewAgentHooks(filepath.Join(root, "agent-hooks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	launch := mcpLaunch{}
	if err := hooks.attachLaunch("claude", root, &launch, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Args    []string
			}
		}
	}
	if len(launch.arguments) != 2 || json.Unmarshal([]byte(launch.arguments[1]), &settings) != nil || len(settings.Hooks["SessionStart"]) != 1 {
		t.Fatalf("the launch registers no hook: %q", launch.arguments)
	}
	hook := settings.Hooks["SessionStart"][0].Hooks[0]
	store := sqliteOpen(t, filepath.Join(t.TempDir(), "recovery.sqlite"))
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
	// Claude starts a hook with arguments itself, and any other in a shell.
	cmd := exec.Command(hook.Command, hook.Args...)
	if hook.Args == nil {
		cmd = exec.Command("/bin/sh", "-c", hook.Command)
	}
	cmd.Env = env
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"claude-previous-conversation"}`)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	record, err := store.terminalRecovery(t.Context(), key)
	if err != nil || record == nil || record.session != "claude-previous-conversation" {
		t.Fatalf("the launch's authenticated hook did not save its session: %v", err)
	}
	// Claude names the session before its first message writes it; resuming
	// it then ends the agent with "No conversation found".
	config := filepath.Join(root, "claude-config")
	claudeEnv := map[string]string{"CLAUDE_CONFIG_DIR": config}
	if terminalConversationWritten(record, claudeEnv, root, root, config) {
		t.Fatal("a session without a conversation would be resumed")
	}
	transcript := filepath.Join(config, "projects", "project", "claude-previous-conversation.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !terminalConversationWritten(record, claudeEnv, root, root, config) {
		t.Fatal("a written conversation would start anew")
	}
	// One continued from another directory is written there too.
	second := filepath.Join(config, "projects", "worktree", filepath.Base(transcript))
	if err := os.MkdirAll(filepath.Dir(second), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !terminalConversationWritten(record, claudeEnv, root, root, config) {
		t.Fatal("a conversation with two transcripts would start anew")
	}
	// Codex compresses a session it has not touched for a while.
	codex := &terminalRecovery{kind: "codex", session: "019b3001-32ff-7db3-8f8a-e51614c0e229"}
	day := filepath.Join(root, "codex", "sessions", "2026", "01", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(day, "rollout-2026-01-02T03-04-05-"+codex.session+".jsonl.zst"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !terminalConversationWritten(codex, nil, root, root, filepath.Join(root, "codex")) {
		t.Fatal("a compressed conversation would start anew")
	}
	// Antigravity begins another conversation when it does not have the one asked for.
	antigravity := &terminalRecovery{kind: "antigravity", session: "0d0c5b0e-6a35-4c0f-9d0e-3f1f5a1f8f10"}
	// Windows hands programs variables without a name, which are not its home.
	conversations := filepath.Join(hookTarget("antigravity", map[string]string{"": "ExitCode=00000000"}, root, root).Directory, "conversations")
	if conversations != filepath.Join(root, ".gemini", "antigravity-cli", "conversations") {
		t.Fatalf("Antigravity conversations = %s", conversations)
	}
	if err := os.MkdirAll(conversations, 0o700); err != nil {
		t.Fatal(err)
	}
	if terminalConversationWritten(antigravity, nil, root, root, filepath.Dir(conversations)) {
		t.Fatal("a deleted conversation would be resumed")
	}
	if err := os.WriteFile(filepath.Join(conversations, antigravity.session+".db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !terminalConversationWritten(antigravity, nil, root, root, filepath.Dir(conversations)) {
		t.Fatal("a saved conversation would start anew")
	}
	// Grok saves a session in one of two places and fails to resume one it lacks.
	for _, folder := range []string{"sessions/project", "agent-host/sessions"} {
		home, grok := t.TempDir(), &terminalRecovery{kind: "grok", session: "0d0c5b0e-6a35-4c0f-9d0e-3f1f5a1f8f10"}
		if terminalConversationWritten(grok, nil, root, root, home) {
			t.Fatal("a deleted Grok session would be resumed")
		}
		saved := filepath.Join(home, filepath.FromSlash(folder), grok.session, "summary.json")
		if err := errors.Join(os.MkdirAll(filepath.Dir(saved), 0o700), os.WriteFile(saved, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
		if !terminalConversationWritten(grok, nil, root, root, home) {
			t.Fatalf("a Grok session in %s would start anew", folder)
		}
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
// OpenCode 2 tells the plugin of sessions through its events alone.
globalThis.Bun = { main: "/$bunfs/root/opencode" };
{
  const plugin = (await import("./plugin.mjs?chat2")).default;
  const queue = [{ id: "chat2-created", type: "session.created", data: { sessionID: "worker2", parentID: "chat2" } }];
  plugin.setup({ event: { subscribe: () => (async function* () { while (queue.length) yield queue.shift(); await new Promise(() => {}); })() } });
  await new Promise((next) => setTimeout(next, 5));
  const output = { env: {} };
  await (await plugin.server({}))["shell.env"]({ cwd: "/", sessionID: "worker2" }, output);
  if (output.env.OPENCODE_SESSION_ID !== "chat2") fail("a 2.x sub-agent's command got " + output.env.OPENCODE_SESSION_ID);
}
process.env.HEARTH_AGENT_SESSION_TOKEN = token;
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
}

// Codex rewrites config.toml when the user trusts a hook and can move the
// end marker past unrelated tables. Removal must keep those settings and the
// trust decisions Codex recorded itself.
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
		header("stop", 0) + fmt.Sprintf("trusted_hash = %q\n", nativeCodexTrustHash("stop", command, 10)) +
		codexTrust + userSettings + "# END " + hookMarker + "\n"
	if err := os.WriteFile(config, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := removeNativeCodexTrust(config, hooks, command, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), userSettings) || strings.Count(string(got), codexTrust) != 1 {
		t.Fatalf("removal took Codex settings or trust:\n%s", got)
	}
	if strings.Contains(string(got), header("stop", 0)) {
		t.Fatalf("removal kept Hearth's trust:\n%s", got)
	}
}

// Claude reads only the last --settings, so hooks passed in their own would
// drop the settings the user launches the Terminal Chat with. Settings from a
// file may hold secrets: they reach Claude in a private file, never in its
// arguments, which every local user can read.
func TestClaudeLaunchHooksKeepTheUserSettings(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	hooks := &AgentHooks{root: t.TempDir()}
	user := `{"env":{"API_KEY":"secret-key"},"permissions":{"allow":["Bash"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-owned"}]}]}}`
	if err := os.WriteFile(filepath.Join(home, "work.json"), []byte(user), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--model", "opus", "--settings", user}, {"--settings=~/work.json"}} {
		launch := mcpLaunch{arguments: slices.Clone(args), cleanup: func() {}}
		if err := hooks.attachLaunch("claude", cwd, &launch, map[string]string{"HOME": home, "USERPROFILE": home}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(launch.cleanup)
		var passed []string
		for i, arg := range launch.arguments {
			if arg == "--settings" {
				passed = append(passed, launch.arguments[i+1])
			} else if value, ok := strings.CutPrefix(arg, "--settings="); ok {
				passed = append(passed, value)
			}
		}
		if len(passed) != 1 {
			t.Fatalf("Claude would read %d settings values of %q", len(passed), launch.arguments)
		}
		raw := []byte(passed[0])
		if file := !strings.HasPrefix(passed[0], "{"); file != (args[0] != "--model") {
			t.Fatalf("settings from a file were passed in the arguments: %q", launch.arguments)
		} else if file {
			var err error
			if raw, err = os.ReadFile(passed[0]); err != nil {
				t.Fatal(err)
			}
		}
		var settings struct {
			Permissions struct{ Allow []string }
			Hooks       map[string][]struct{ Hooks []struct{ Command string } }
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		var stop []string
		for _, entry := range settings.Hooks["Stop"] {
			for _, hook := range entry.Hooks {
				stop = append(stop, hook.Command)
			}
		}
		hook, err := hooks.claudeHook()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(settings.Permissions.Allow, []string{"Bash"}) || !slices.Equal(stop, []string{"user-owned", hook["command"].(string)}) || len(settings.Hooks) != len(nativeClaudeEvents) {
			t.Fatalf("merged settings lost the user's or the status hooks: %s", raw)
		}
	}
}

// OpenCode reads one inline configuration, which also carries the Terminal's
// browser tools. The plugin must join it rather than replace it.
func TestOpenCodeLaunchPluginJoinsTheInlineConfiguration(t *testing.T) {
	t.Parallel()
	hooks := &AgentHooks{root: t.TempDir()}
	for _, v2 := range []bool{false, true} {
		env := map[string]string{"OPENCODE_CONFIG_CONTENT": `{"permission":{"bash":{"rm *":"deny","*":"ask"}},"mcp":{"browser":{"type":"remote"}}, // comment
"plugin":["user-plugin"],"plugins":[{"package":"user-package"}]}`}
		if err := hooks.attachLaunch("opencode", t.TempDir(), &mcpLaunch{openCode2: v2}, env); err != nil {
			t.Fatal(err)
		}
		var config struct {
			Mcp     map[string]any
			Plugin  []string
			Plugins []struct{ Package string }
		}
		if err := json.Unmarshal([]byte(env["OPENCODE_CONFIG_CONTENT"]), &config); err != nil {
			t.Fatal(err)
		}
		server := filepath.Join(hooks.root, "opencode", hookMarker, "server.js")
		plugin, packages := []string{"user-plugin"}, []string{"user-package"}
		if v2 {
			packages = append(packages, filepath.Dir(server))
		} else {
			plugin = append(plugin, server)
		}
		var listed []string
		for _, entry := range config.Plugins {
			listed = append(listed, entry.Package)
		}
		if config.Mcp["browser"] == nil || !slices.Equal(config.Plugin, plugin) || !slices.Equal(listed, packages) {
			t.Fatalf("v2=%v lost inline settings or the plugin: %s", v2, env["OPENCODE_CONFIG_CONTENT"])
		}
		// OpenCode applies permission rules in the order they are written.
		if !strings.HasPrefix(env["OPENCODE_CONFIG_CONTENT"], `{"permission":{"bash":{"rm *":"deny","*":"ask"}},"mcp"`) {
			t.Fatalf("v2=%v reordered the inline settings: %s", v2, env["OPENCODE_CONFIG_CONTENT"])
		}
		if _, err := os.Stat(server); err != nil {
			t.Fatal(err)
		}
	}
}

// Codex runs a hook only when it trusts it. Its trust key and hash are its own
// format: a change leaves every Terminal Chat without status, or asks the user
// to review the hooks before each start.
func TestCodexTrustsTheLaunchHooks(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in installed Codex")
	}
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("Codex unavailable")
	}
	home := t.TempDir()
	args := []string{"app-server"}
	command, err := (&AgentHooks{root: t.TempDir()}).codexCommand()
	if err != nil {
		t.Fatal(err)
	}
	for _, override := range codexHookOverrides(command) {
		args = append(args, "--config", override)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = home, append(os.Environ(), "CODEX_HOME="+home)
	diagnostics := &providers.OutputTail{}
	cmd.Stderr = diagnostics
	// The server ends at the end of its input, before it answers.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); cancel(); _ = cmd.Wait() }()
	if _, err := io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"hearth-test","version":"1"}}}
{"jsonrpc":"2.0","method":"initialized"}
{"jsonrpc":"2.0","id":2,"method":"hooks/list","params":{"cwds":[`+mcpJSON(home)+`]}}
`); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(stdout)
	for {
		var message struct {
			ID     int
			Result struct {
				Data []struct {
					Hooks []struct{ Key, TrustStatus string }
				}
			}
		}
		if err := decoder.Decode(&message); err != nil {
			t.Fatalf("%v: %s", err, diagnostics)
		}
		if message.ID != 2 {
			continue
		}
		if len(message.Result.Data) != 1 || len(message.Result.Data[0].Hooks) != len(codexLaunchEvents) {
			t.Fatalf("Codex did not load every hook: %+v", message.Result)
		}
		for _, hook := range message.Result.Data[0].Hooks {
			if hook.TrustStatus != "trusted" {
				t.Fatalf("Codex does not trust %s: %s", hook.Key, hook.TrustStatus)
			}
		}
		break
	}
	if entries, err := os.ReadDir(home); err != nil || slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return entry.Name() == "config.toml" || entry.Name() == "hooks.json"
	}) {
		t.Fatalf("the launch wrote Codex configuration: %v", err)
	}
}

// The Codex TUI reports its state in its output, and starts working before its
// SessionStart hook arrives. The hook names the session without taking the
// state back, and each turn orders the Chat once when it starts and ends.
// Each change of state reaches the desktop once, in order, with its pane, so
// it can notify when the agent finishes or waits. What the agent answered or
// asks follows from its hooks and joins the state's report, so the
// notification shows it.
func TestCodexTerminalReportsDriveActivity(t *testing.T) {
	t.Parallel()
	hooks, err := NewAgentHooks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	events := make(chan TerminalChatEvent, 8)
	hooks.OnTerminalChatEvent(func(_ string, event TerminalChatEvent, _ time.Time) { events <- event })
	statuses := make(chan TerminalAgentStatus, 16)
	hooks.OnTerminalAgentStatus(func(status TerminalAgentStatus) { statuses <- status })
	token, _, err := hooks.registerPane("codex", terminalKey{"worktree", "tab", "pane"}, "codex-instance", nil)
	if err != nil {
		t.Fatal(err)
	}
	hooks.statusFromTerminal(token)
	expect := func(want string, event TerminalChatEvent) {
		t.Helper()
		if _, got, _ := hooks.status(token); got != want {
			t.Fatalf("status %q, want %q", got, want)
		}
		if event == 0 {
			select {
			case got := <-events:
				t.Fatalf("unexpected Chat event %v", got)
			case <-time.After(20 * time.Millisecond):
			}
			return
		}
		select {
		case got := <-events:
			if got != event {
				t.Fatalf("Chat event %v, want %v", got, event)
			}
		case <-time.After(time.Second):
			t.Fatalf("no Chat event %v", event)
		}
	}
	hookEvent := func(body string) {
		req := httptest.NewRequest(http.MethodPost, "/hook/codex", strings.NewReader(body))
		req.Header.Set("X-Hearth-Agent-Session-Token", token)
		hooks.handle(httptest.NewRecorder(), req)
	}
	hooks.terminalReport(token, "codex", "state=idle:app=codex")
	hooks.terminalReport(token, "codex", "state=working:app=codex")
	expect("working", TerminalChatPrompt)
	hookEvent(`{"hook_event_name":"SessionStart","session_id":"thread-1"}`)
	expect("working", 0)
	hooks.terminalReport(token, "codex", "state=blocked:app=codex:kind=permission")
	expect("waiting-permission", 0)
	hookEvent(`{"hook_event_name":"PermissionRequest","session_id":"thread-1","tool_name":"Bash","tool_input":{"command":"rm -rf build","secret":"hidden"}}`)
	expect("waiting-permission", 0)
	hooks.terminalReport(token, "codex", "state=working:app=codex")
	expect("working", 0)
	hooks.terminalReport(token, "codex", "state=done:app=codex")
	expect("done", TerminalChatResponse)
	hookEvent(`{"hook_event_name":"Stop","session_id":"thread-1","last_assistant_message":"Removed the\nbuild."}`)
	expect("done", 0)
	hookEvent(`{"hook_event_name":"Stop","session_id":"thread-old","last_assistant_message":"Another session's answer."}`)
	hooks.mu.Lock()
	session := hooks.bindings[token].activity.session
	hooks.mu.Unlock()
	if session != "thread-1" {
		t.Fatalf("a late event of another session took the pane: %q", session)
	}
	// An interrupted turn ends without a response.
	hooks.terminalReport(token, "codex", "state=working:app=codex")
	expect("working", TerminalChatPrompt)
	hooks.terminalReport(token, "codex", "state=idle:app=codex")
	expect("idle", 0)
	hooks.terminalReport(token, "codex", "state=clear:app=codex")
	want := []struct {
		activity, message string
		sameState         bool
	}{
		// What a permission request would run is never reported: a
		// notification can show on a locked or shared screen.
		{"idle", "", false}, {"working", "", false}, {"waiting-permission", "", false},
		{"working", "", false}, {"done", "", false},
		{"done", "Removed the build.", true}, {"working", "", false}, {"idle", "", false}, {"", "", false},
	}
	var sequence int64
	for _, report := range want {
		select {
		case got := <-statuses:
			later := got.Sequence > sequence
			if report.sameState {
				later = got.Sequence == sequence
			}
			if got.Activity != report.activity || got.Message != report.message || got.Pane != "pane" || got.Tab != "tab" || got.Worktree != "worktree" || !later {
				t.Fatalf("status report %+v, want %+v for the pane after sequence %d", got, report, sequence)
			}
			sequence = got.Sequence
		case <-time.After(time.Second):
			t.Fatalf("no status report %+v", report)
		}
	}
	select {
	case got := <-statuses:
		t.Fatalf("unexpected status report %+v", got)
	case <-time.After(20 * time.Millisecond):
	}
}

// Antigravity's TUI reports its state with the title and the answer in Base64.
// Its hooks only name the session: SessionStart does not run for one the user
// resumed, and the hooks of a subagent carry the subagent's own ID.
func TestAntigravityTerminalReportsDriveActivity(t *testing.T) {
	t.Parallel()
	hooks, err := NewAgentHooks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	token, _, err := hooks.registerPane("antigravity", terminalKey{"worktree", "tab", "pane"}, "antigravity", nil)
	if err != nil {
		t.Fatal(err)
	}
	hooks.statusFromTerminal(token)
	text := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	for _, step := range []struct{ hook, report, status, title, reply string }{
		{report: "state=blocked:kind=auth:app=antigravity:msg=" + text("Sign in required"), status: "idle"},
		{report: "state=idle:app=antigravity", status: "idle"},
		{report: "state=working:app=antigravity:title=" + text("Fix the build"), status: "working", title: "Fix the build"},
		{hook: `{"conversationId":"subagent","rootConversationId":"main"}`, status: "working", title: "Fix the build"},
		{report: "state=blocked:kind=permission:app=antigravity:title=" + text("Fix the build"), status: "waiting-permission", title: "Fix the build"},
		{report: "state=done:app=antigravity:title=" + text("Fix the build") + ":msg=" + text("The build\npasses."), status: "done", title: "Fix the build", reply: "The build passes."},
		{hook: `{"conversationId":"main","rootConversationId":"main"}`, status: "done", title: "Fix the build", reply: "The build passes."},
		{report: "state=error:app=antigravity", status: "failed"}, // A new conversation.
	} {
		if step.hook != "" {
			request := httptest.NewRequest(http.MethodPost, "/hook/antigravity", strings.NewReader(step.hook))
			request.Header.Set("X-Hearth-Agent-Session-Token", token)
			hooks.handle(httptest.NewRecorder(), request)
		} else {
			hooks.terminalReport(token, "antigravity", step.report)
		}
		_, status, _ := hooks.status(token)
		hooks.mu.Lock()
		activity := hooks.bindings[token].activity
		title, reply, session := activity.title.text, activity.reply, activity.session
		hooks.mu.Unlock()
		if status != step.status || title != step.title || step.reply != "" && reply != step.reply || step.hook != "" && session != "main" {
			t.Fatalf("after %q%q: status %q, title %q, answer %q, session %q", step.hook, step.report, status, title, reply, session)
		}
	}
}

// Grok's TUI reports its state, also of sessions that are not on screen, but never which
// session it shows. Hearth names the first one, and Grok's own list tells which it
// shows after the user began or opened another.
func TestGrokTerminalReportsDriveActivity(t *testing.T) {
	t.Parallel()
	hooks, err := NewAgentHooks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hooks.Close)
	answers, titles := make(chan struct{}, 8), make(chan string, 8)
	hooks.OnTerminalChatEvent(func(_ string, event TerminalChatEvent, _ time.Time) {
		if event == TerminalChatResponse {
			answers <- struct{}{}
		}
	})
	token, _, err := hooks.registerPane("grok", terminalKey{"worktree", "tab", "pane"}, "grok", nil)
	if err != nil {
		t.Fatal(err)
	}
	hooks.statusFromTerminal(token)
	first, second, home := uuid.NewString(), uuid.NewString(), t.TempDir()
	open := func(list string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "active_sessions.json"), []byte(list), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(session string, pid int) string { return fmt.Sprintf(`{"session_id":%q,"pid":%d}`, session, pid) }
	hooks.setTerminalTitleReader(token, func(_ context.Context, session, _ string) nativeAgentTitle {
		titles <- session
		return nativeAgentTitle{text: "Named", native: true}
	})
	hooks.nameSession(token, "grok", grokNamedSession([]string{"--session-id", first}), func(session string) string { return grokSessionOnScreen(home, session) })
	text := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	for _, step := range []struct {
		list, report, status, session, request string
		answered                               bool
	}{
		{"", "state=idle:app=grok", "idle", first, "", false},
		{"[" + entry(first, 7) + "," + entry(uuid.NewString(), 8) + "]", "state=working:app=grok", "working", first, "", false},
		{"", "state=done:app=grok:id=s2:msg=" + text("Elsewhere"), "working", first, "", false},
		{"", "state=blocked:kind=permission:app=grok", "waiting-permission", first, "", false},
		{"", "state=blocked:kind=question:app=grok:msg=" + text("Which color?"), "waiting-input", first, "Which color?", false},
		{"", "state=done:app=grok:msg=" + text("Turn complete in 0.1s."), "done", first, "", true}, // Not what the model answered.
		{"[" + entry(first, 7) + "," + entry(second, 7) + "," + entry(uuid.NewString(), 8) + "]", "state=working:app=grok", "working", second, "", false},
		{"", "state=idle:app=grok", "idle", second, "", true}, // Done, while the user looks at it.
	} {
		if step.list != "" {
			open(step.list)
		}
		hooks.terminalReport(token, "grok", step.report)
		_, status, _ := hooks.status(token)
		hooks.mu.Lock()
		activity := hooks.bindings[token].activity
		hooks.mu.Unlock()
		if status != step.status || activity.session != step.session || activity.request != step.request || activity.reply != "" {
			t.Fatalf("after %q: status %q, request %q, answer %q, session %q, want %+v", step.report, status, activity.request, activity.reply, activity.session, step)
		}
		if !step.answered {
			continue
		}
		select {
		case <-answers:
		case <-time.After(time.Second):
			t.Fatalf("no answer recorded after %q", step.report)
		}
		select {
		case session := <-titles:
			if session != step.session {
				t.Fatalf("read the title of %q, want %q", session, step.session)
			}
		case <-time.After(time.Second):
			t.Fatalf("no title read after %q", step.report)
		}
	}
	if len(answers) != 0 {
		t.Fatalf("%d answers too many", len(answers))
	}
}

// A Terminal Chat's tab may hold agents in several panes. A pane that
// finishes while another works must still notify, and one pane's agent ending
// must not hide another's completion the user has yet to see. The session row
// shows the pane that needs the user most.
func TestTerminalChatKeepsEachPanesAgentState(t *testing.T) {
	t.Parallel()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	if err := store.CreateTerminalChat("worktree", &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: "tab", CreatedAt: chatNow()}}); err != nil {
		t.Fatal(err)
	}
	events, err := NewRuntimeEventBus("runtime")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var published []c.ChatNavigationChange
	events.On(func(e c.RuntimeEventEnvelope) {
		if e.Event.ChatNavigation != nil {
			mu.Lock()
			published = append(published, e.Event.ChatNavigation.Changes...)
			mu.Unlock()
		}
	})
	latest := func() (c.ChatNavigationChange, bool) {
		mu.Lock()
		defer mu.Unlock()
		if len(published) == 0 {
			return c.ChatNavigationChange{}, false
		}
		return published[len(published)-1], true
	}
	n := &ChatNavigation{chats: &ChatService{storage: store}, events: events, active: map[string]c.ChatSummary{}, terminalPanes: map[string]map[string]TerminalAgentStatus{}, failures: map[string]error{}}
	// The desktop notifies for each pane whose published activity changes.
	activities := map[string]string{}
	report := func(pane, activity string, sequence int64) (c.ChatNavigationChange, []string) {
		t.Helper()
		if err := n.SetTerminalAgentStatus(TerminalAgentStatus{Worktree: "worktree", Tab: "tab", Pane: pane, Kind: "codex", Activity: activity, Sequence: sequence}); err != nil {
			t.Fatal(err)
		}
		change, ok := latest()
		if !ok {
			t.Fatal("nothing published")
		}
		var notified []string
		if change.Operation == "upsert" {
			for _, listed := range change.Summary.AgentPanes {
				if listed.Activity == "done" && activities[listed.PaneID] != "done" {
					notified = append(notified, listed.PaneID+":"+listed.Activity)
				}
				activities[listed.PaneID] = listed.Activity
			}
		}
		return change, notified
	}
	report("a", "working", 1)
	report("b", "working", 2)
	got, notified := report("a", "done", 3)
	if got.Summary.Activity != "working" || !slices.Equal(notified, []string{"a:done"}) {
		t.Fatalf("a pane that finished while another works was not told: %s, %q", got.Summary.Activity, notified)
	}
	got, notified = report("b", "done", 4)
	if got.Summary.PaneID != "b" || got.Summary.CompletionID == nil || !slices.Equal(notified, []string{"b:done"}) {
		t.Fatalf("the last completion is not listed: %+v, %q", got.Summary, notified)
	}
	got, _ = report("b", "", 5)
	if !*got.Active || got.Summary.PaneID != "a" || got.Summary.Activity != "done" || got.Summary.CompletionID == nil {
		t.Fatalf("another pane's agent ending hid an unseen completion: %+v", got.Summary)
	}
	if got, _ := report("a", "", 6); *got.Active {
		t.Fatalf("a session with no agent is still active: %+v", got.Summary)
	}
	// A report is sent once. An agent that ends while the session cannot be
	// read must not stay listed as working.
	report("a", "working", 7)
	sqliteExec(t, store, `ALTER TABLE chats RENAME TO chats_unavailable`)
	if err := n.SetTerminalAgentStatus(TerminalAgentStatus{Worktree: "worktree", Tab: "tab", Pane: "a", Kind: "codex", Sequence: 8}); err == nil {
		t.Fatal("the session was read from a missing table")
	}
	sqliteExec(t, store, `ALTER TABLE chats_unavailable RENAME TO chats`)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got, _ := latest(); got.Active != nil && !*got.Active {
			break
		}
		if time.Now().After(deadline) {
			got, _ := latest()
			t.Fatalf("the ended agent stayed listed: %+v", got.Summary)
		}
	}
	// A session deleted while its agent ran leaves the list when it ends.
	report("a", "working", 9)
	sqliteExec(t, store, `DELETE FROM chats WHERE id = 'tab' AND kind = 'terminal'`)
	if got, _ := report("a", "", 10); got.Operation != "remove" || got.Key != c.TerminalChatKey("tab") {
		t.Fatalf("a deleted session came back: %+v", got)
	}
}

// Terminal Chats carry their hooks in each launch. Starting one must leave
// the user's Provider configuration as it was: the global hooks it replaced
// were what made Hearth own entries in those files.
func TestTerminalLaunchHooksLeaveProviderConfigurationAlone(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	files := map[string]string{
		".codex/config.toml":                   "model = \"o\"\n[features]\nhooks = true\n",
		".codex/hooks.json":                    `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-owned"}]}]}}`,
		".claude/settings.json":                `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-owned"}]}]}}`,
		".config/opencode/opencode.json":       `{"plugin":["user-plugin"]}`,
		".pi/agent/settings.json":              `{"extensions":[]}`,
		".config/opencode/plugins/user-own.js": "export default {}\n",
		".pi/agent/extensions/user-own.ts":     "export default () => {}\n",
		"work-settings.json":                   `{"permissions":{"allow":["Bash"]}}`,
	}
	for name, data := range files {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() map[string]string {
		found := map[string]string{}
		err := filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			found[path] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	before := snapshot()
	hooks := &AgentHooks{root: t.TempDir()}
	for _, tc := range []struct {
		kind string
		args []string
		v2   bool
	}{{"codex", nil, false}, {"claude", []string{"--settings=~/work-settings.json"}, false}, {"opencode", nil, false}, {"opencode", nil, true}, {"pi", nil, false}} {
		launch := mcpLaunch{arguments: tc.args, cleanup: func() {}, openCode2: tc.v2}
		env := map[string]string{"HOME": home, "CODEX_HOME": filepath.Join(home, ".codex"), "OPENCODE_CONFIG_CONTENT": `{"mcp":{}}`}
		if err := hooks.attachLaunch(tc.kind, home, &launch, env); err != nil {
			t.Fatal(err)
		}
		launch.cleanup()
	}
	if after := snapshot(); !maps.Equal(before, after) {
		t.Fatalf("a Terminal launch changed the user's Provider files:\nbefore %v\nafter  %v", before, after)
	}
}

// A launch replaces the plugin an earlier build wrote, whatever its line endings:
// refusing it would keep the Terminal from opening. A file of the user's stays.
func TestLaunchReplacesOnlyItsOwnPlugins(t *testing.T) {
	t.Parallel()
	for kind, name := range map[string]string{"opencode": filepath.Join("opencode", hookMarker, "server.js"), "pi": filepath.Join("pi", hookMarker+".ts")} {
		hooks := &AgentHooks{root: t.TempDir()}
		path := filepath.Join(hooks.root, name)
		launch := func() error {
			return hooks.attachLaunch(kind, t.TempDir(), &mcpLaunch{}, map[string]string{})
		}
		if err := writeHookFile(path, []byte("// "+hookMarker+"\r\nearlier build\r\n")); err != nil {
			t.Fatal(err)
		}
		if err := launch(); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if raw, err := os.ReadFile(path); err != nil || strings.Contains(string(raw), "earlier build") {
			t.Fatalf("%s: the earlier plugin stayed: %v", kind, err)
		}
		const own = "// the user's own\n"
		if err := os.WriteFile(path, []byte(own), 0600); err != nil {
			t.Fatal(err)
		}
		if launch() == nil {
			t.Fatalf("%s: a launch took over the user's file", kind)
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != own {
			t.Fatalf("%s: a launch changed the user's file: %v", kind, err)
		}
	}
}

// Settings previews what a Terminal launch carries besides the user's own
// arguments. Each Provider's status hooks must be where the preview says.
func TestSettingsPreviewShowsWhereTheStatusHooksGo(t *testing.T) {
	t.Parallel()
	hooks := &AgentHooks{root: t.TempDir()}
	for _, tc := range []struct {
		kind string
		v2   bool
	}{{"codex", false}, {"claude", false}, {"opencode", false}, {"opencode", true}, {"pi", false}, {"antigravity", false}, {"grok", false}} {
		launch := mcpLaunch{cleanup: func() {}, openCode2: tc.v2}
		env := map[string]string{"HOME": t.TempDir()}
		if err := hooks.attachLaunch(tc.kind, t.TempDir(), &launch, env); err != nil {
			t.Fatal(err)
		}
		launch.cleanup()
		var args []string
		for _, override := range launch.codex {
			args = append(args, "--config", override)
		}
		args = append(args, launch.arguments...)
		var shown []string
		for _, addition := range terminalLaunchAdditions(tc.kind, tc.v2) {
			if addition.Purpose == "status" || addition.Purpose == "config" {
				shown = append(shown, addition.Text)
			}
		}
		if len(shown) == 0 {
			t.Fatalf("%s v2=%v: the preview shows no status hooks", tc.kind, tc.v2)
		}
		for _, text := range shown {
			if name, value, _ := strings.Cut(text, "="); name == "OPENCODE_CONFIG_CONTENT" || name == "AGY_CLI_OSC7501" || name == "REX_BLOCK" {
				if env[name] == "" || !strings.Contains(value, "…") && env[name] != value {
					t.Fatalf("%s v2=%v: the preview shows %q, the launch has %q", tc.kind, tc.v2, text, env[name])
				}
				continue
			}
			// Compare up to the first value the preview leaves out.
			prefix := strings.FieldsFunc(text, func(r rune) bool { return r == '…' })[0]
			if !strings.Contains(strings.Join(args, " "), strings.TrimRight(prefix, "[{")) {
				t.Fatalf("%s: the preview shows %q, the launch carries %q", tc.kind, text, args)
			}
		}
	}
}
