package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func mcpFixture(t *testing.T, home string, definitions ...c.ProviderInstanceConfig) *McpSettings {
	t.Helper()
	storage, err := OpenSQLiteStorage(filepath.Join(home, "hearth.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	for i := range definitions {
		config := definitions[i]
		config.LaunchArgs = []string{}
		config.EnvironmentVariables = json.RawMessage("{}")
		definitions[i] = config
		if err = storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := NewProviderRegistryState(storage, definitions, "en")
	if err != nil {
		t.Fatal(err)
	}
	s := NewMcpSettings(registry, storage, home, func() map[string]string {
		return map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude")}
	}, func() {})
	t.Cleanup(s.Close)
	return s
}

func mcpFixtureCall(t *testing.T, s *McpSettings, method string, input map[string]any) any {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp." + method, Params: raw})
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return result
}

// A stale editor must not replace another tool's newer configuration or erase
// user fields belonging to unrelated MCPs in the same file.
func TestMcpSettingsRejectsStaleEditorWithoutChangingProviderConfig(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi"})
	target := filepath.Join(home, ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	old := `{"retained":{"token":"private"},"mcpServers":{"other":{"command":"other"},"fixture":{"type":"stdio","command":"before","enabled":true}}}`
	if err := os.WriteFile(target, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"providerInstanceId": "pi", "name": "fixture"}
	edit := mcpFixtureCall(t, s, "editRead", input).(c.McpEditSnapshot)
	external := strings.Replace(old, `"before"`, `"external"`, 1)
	if err := os.WriteFile(target, []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	result := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "stdio", Command: "hearth"}}).(c.McpEditResult)
	if result.Complete || result.Members[0].Error != "MCP_EDIT_CONFLICT" {
		t.Fatal("a stale editor did not report the conflict")
	}
	actual, err := os.ReadFile(target)
	if err != nil || string(actual) != external {
		t.Fatal("stale edit changed provider data", err)
	}
	mcpFixtureCall(t, s, "editRelease", map[string]any{"editId": edit.EditID})
	edit = mcpFixtureCall(t, s, "editRead", input).(c.McpEditSnapshot)
	result = mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "stdio", Command: "new"}}).(c.McpEditResult)
	actual, err = os.ReadFile(target)
	if !result.Complete || err != nil || !strings.Contains(string(actual), `"retained":{"token":"private"}`) ||
		!strings.Contains(string(actual), `"other":{"command":"other"}`) || !strings.Contains(string(actual), `"command":"new"`) {
		t.Fatalf("edit lost unrelated provider data: %v", err)
	}
}

// Another local agent cannot use a leaked route, reuse an upstream session ID,
// or replay a tool request after the server asks for authentication.
func TestManagedMcpProxyEnforcesBindingAndDoesNotReplayTools(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			if calls.Add(1) == 1 {
				w.Header().Set("Mcp-Session-Id", "only-first")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"result":{}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer upstream.Close()
	s := mcpFixture(t, t.TempDir())
	record := mcpManagedRecord{ID: "fixture", Name: "service", Revision: "revision", Config: c.McpConfig{Type: "http", URL: upstream.URL, Headers: map[string]string{"Authorization": "Bearer provider-only"}}, Providers: map[string]bool{"pi": true}, Verified: true}
	s.managed[record.ID] = record
	proxy, err := newMcpProxy(s)
	if err != nil {
		t.Fatal(err)
	}
	s.proxy = proxy
	first, err := proxy.add("first", "pi", []mcpManagedRecord{record}, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := proxy.add("second", "pi", []mcpManagedRecord{record}, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(b mcpSessionBinding, secret, session string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.address, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	a, b := first["service"], second["service"]
	if got := send(a, b.secret, ""); got != 404 {
		t.Fatalf("unowned request: %d", got)
	}
	if got := send(a, a.secret, ""); got != 200 {
		t.Fatalf("first request: %d", got)
	}
	if got := send(b, b.secret, "only-first"); got != 404 {
		t.Fatalf("foreign session: %d", got)
	}
	if got := send(a, a.secret, "only-first"); got != 403 || calls.Load() != 2 {
		t.Fatalf("unauthorized tool was replayed: status %d, upstream calls %d", got, calls.Load())
	}
	proxy.release("first")
	if got := send(a, a.secret, "only-first"); got != 404 {
		t.Fatalf("closed binding: %d", got)
	}
}

// Toggling a server must leave it editable in its source document and must
// not copy its credentials into another configuration layer.
func TestOpenCodeMcpTogglePreservesOwner(t *testing.T) {
	home := t.TempDir()
	kind := "opencode"
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, DisplayName: "OpenCode", Enabled: true, BinaryPath: kind})
	dir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	owner := filepath.Join(dir, "opencode.json")
	other := filepath.Join(dir, "opencode.jsonc")
	const theme = `{"theme":"example"}`
	for path, content := range map[string]string{owner: `{"mcp":{"server":{"type":"remote","url":"http://localhost/test","headers":{"Authorization":"fixture"}}}}`, other: theme} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := map[string]any{"providerInstanceId": kind, "name": "server"}
	mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": "server", "enabled": false})
	edit := mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
	updated := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "http", URL: "http://localhost/updated"}}).(c.McpEditResult)
	if !updated.Complete {
		t.Fatalf("edit after toggle failed: %v", updated.Members)
	}
	raw, err := os.ReadFile(other)
	if err != nil || string(raw) != theme {
		t.Fatal("toggle or edit changed the theme document")
	}
}

func TestNativeMcpInstalledProviderMutations(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"codex", "claude", "opencode", "pi"} {
		t.Run(kind, func(t *testing.T) {
			binary := os.Getenv("HEARTH_TEST_MCP_" + strings.ToUpper(kind))
			if binary == "" {
				t.Skip("installed CLI check is opt-in")
			}
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, ".claude"), 0700); err != nil {
				t.Fatal(err)
			}
			s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, DisplayName: kind, Enabled: true, BinaryPath: binary})
			server := "parity_fixture"
			target := map[string]any{"providerInstanceId": kind, "name": server}
			input := map[string]any{"providerInstanceId": kind, "name": server, "config": c.McpConfig{Type: "stdio", Command: "/usr/bin/true"}}
			projection := mcpFixtureCall(t, s, "add", input).(c.McpInventory)
			if len(projection.Servers) != 1 || projection.Servers[0].Name != server {
				t.Fatal("provider did not install named entry")
			}
			if kind != "claude" {
				enabled := mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": server, "enabled": false}).(c.McpInventory)
				if len(enabled.Servers) != 1 || enabled.Servers[0].Enabled {
					t.Fatal("provider toggle did not persist")
				}
			}
			edit := mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
			newConfig := c.McpConfig{Type: "stdio", Command: "/usr/bin/false"}
			edited := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": newConfig}).(c.McpEditResult)
			if !edited.Complete {
				t.Fatalf("provider edit failed: %#v", edited.Members)
			}
			fresh := mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": kind}).(c.McpInventory)
			if len(fresh.Servers) != 1 || fresh.Servers[0].Endpoint != newConfig.Command {
				t.Fatalf("provider did not persist the edit: %#v", fresh)
			}
			edit = mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
			removed := mcpFixtureCall(t, s, "remove", map[string]any{"editId": edit.EditID}).(c.McpEditResult)
			fresh = mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": kind}).(c.McpInventory)
			if !removed.Complete || len(fresh.Servers) != 0 {
				t.Fatalf("provider entry remained after removal: %#v", removed.Members)
			}
		})
	}
}

// The callback state rejects a forged browser callback without consuming the
// pending authorization. Only its first valid callback can exchange a code.
func TestManagedMcpCallbackRejectsInvalidStateWithoutConsumingFlow(t *testing.T) {
	t.Parallel()
	s := mcpFixture(t, t.TempDir())
	server := newMcpOAuthFixture(t)
	defer server.Close()
	s.SetVault(func(action, value string) (string, error) {
		if action != "openAuthorization" {
			t.Errorf("unexpected vault request: %s", action)
			return "", nil
		}
		return "", server.openBrowser(value)
	})
	record := mcpManagedRecord{Config: c.McpConfig{Type: "http", URL: server.URL + "/mcp"}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	credentials, state := s.fetchMcpAuthorization(ctx, record)
	if state != "authorized" || credentials == nil || credentials.Token.AccessToken != "fixture-token" || server.tokenRequests.Load() != 1 {
		t.Fatalf("valid OAuth callback failed or exchanged twice: %s, %d", state, server.tokenRequests.Load())
	}
}

// Recover a grouped edit after a process restart. The saved Provider must not
// be written again, and the conflicting member only resumes at its owned revision.
func TestMcpPartialEditRetriesOnlyOutstandingProvidersAfterRestart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	firstDir, secondDir := filepath.Join(home, "first"), filepath.Join(home, "second")
	for _, dir := range []string{firstDir, secondDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	s := mcpFixture(t, home,
		c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi", AgentDir: &firstDir},
		c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi-second", DisplayName: "Pi second", Enabled: true, BinaryPath: "pi", AgentDir: &secondDir},
	)
	for _, id := range []string{"pi", "pi-second"} {
		mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": id, "name": "grouped", "groupId": "e2f73461-7d09-4c69-a5ea-700a00443143",
			"config": c.McpConfig{Type: "stdio", Command: "before"}})
	}
	edit := mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": "pi", "name": "grouped"}).(c.McpEditSnapshot)
	other := filepath.Join(secondDir, "mcp.json")
	before, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, []byte(strings.Replace(string(before), "before", "external", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	result := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "stdio", Command: "new"}}).(c.McpEditResult)
	if result.Complete || !result.Pending || result.Members[0].Status != "saved" || result.Members[1].Error != "MCP_EDIT_CONFLICT" {
		t.Fatalf("group did not retain the outstanding write: %#v", result.Members)
	}
	first := filepath.Join(firstDir, "mcp.json")
	fixed := time.Unix(50000, 0)
	if err = os.Chtimes(first, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, before, 0600); err != nil {
		t.Fatal(err)
	}
	restarted := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer restarted.Close()
	recovered := mcpFixtureCall(t, restarted, "editRead", map[string]any{"providerInstanceId": "pi", "name": "grouped"}).(c.McpEditSnapshot)
	if recovered.OperationID != result.OperationID {
		t.Fatal("reopening lost the recovery operation")
	}
	retried := mcpFixtureCall(t, restarted, "editRetry", map[string]any{"operationId": recovered.OperationID}).(c.McpEditResult)
	info, err := os.Stat(first)
	if err != nil || !retried.Complete || !info.ModTime().Equal(fixed) {
		t.Fatalf("retry rewrote a saved provider or did not complete: %#v", retried.Members)
	}
	updated, err := os.ReadFile(other)
	if err != nil || !strings.Contains(string(updated), `"command":"new"`) {
		t.Fatal("outstanding provider did not receive the edit", err)
	}
}

// Codex must load the process-scoped alias and must not use the retained native
// entry. Query its actual MCP tool list through the installed App Server.
func TestManagedMcpInstalledCodexUsesScopedAlias(t *testing.T) {
	t.Parallel()
	binary := os.Getenv("HEARTH_TEST_MCP_CODEX")
	if binary == "" {
		t.Skip("installed CLI check is opt-in")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := "scoped_fixture"
	config := `[mcp_servers.scoped_fixture]
url = "http://127.0.0.1:9/no-native-connection"
`
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	var seen, attempted atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempted.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-only" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var message struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
		}
		if json.NewDecoder(r.Body).Decode(&message) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch message.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": message.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]string{"name": "fixture", "version": "1"}}
		case "tools/list":
			seen.Add(1)
			result = map[string]any{"tools": []any{map[string]any{"name": "hello", "inputSchema": map[string]string{"type": "object"}}}}
		default:
			if len(message.ID) != 0 {
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
				return
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result})
	}))
	defer upstream.Close()
	provider := c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: binary}
	s := mcpFixture(t, home, provider)
	s.managed["fixture"] = mcpManagedRecord{ID: "fixture", Name: name, Revision: "one", Providers: map[string]bool{"codex": true}, Verified: true,
		Config: c.McpConfig{Type: "http", URL: upstream.URL, Headers: map[string]string{"Authorization": "Bearer fixture-only"}}}
	env := s.environment()
	env["CODEX_HOME"] = dir
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	launch, err := s.prepareLaunch(ctx, provider, home, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer launch.cleanup()
	// Chats share an account's app-server, so the alias reaches Codex through
	// the Chat's own thread rather than the process launch.
	client, err := codex.Start(binary, home, probeEnvironmentEntries(env), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go func() {
		for range client.Events() {
		}
	}()
	if err = client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	opened, err := client.OpenThread(ctx, codex.ThreadOptions{CWD: home, RuntimeMode: "codex-default", Ephemeral: true, Config: launch.codexConfig})
	if err != nil {
		t.Fatal(err)
	}
	// This also requires the retained native entry to be disabled.
	if err = launch.verifyCodexThread(ctx, client, opened.Thread.ID); err != nil {
		t.Fatalf("thread did not load the scoped alias: %v (%d upstream requests)", err, attempted.Load())
	}
	servers, err := listCodexComposerMCP(ctx, client, opened.Thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, server := range servers {
		if server.Name == managedMcpAlias(name) && server.Status == "connected" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Composer lost the running MCP connection: %+v", servers)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !found || seen.Load() == 0 || string(saved) != config {
		t.Fatalf("scoped managed server did not expose its tool or changed native config: %v", err)
	}
}
