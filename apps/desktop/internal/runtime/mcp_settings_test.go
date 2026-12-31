package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/hearthconfig"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/oauth2"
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
		config.EnvironmentVariables = []c.ProviderEnvironmentVariable{}
		definitions[i] = config
		if err = storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := newProviderRegistryState(storage, definitions, "en", nil, nil)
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

// Claude account connectors discovered asynchronously must not carry their
// connector credentials into the Settings inventory.
func TestMcpSettingsClaudeAccountConnectorsHideCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires a POSIX shell")
	}
	t.Parallel()
	home := t.TempDir()
	binary := filepath.Join(home, "claude")
	script := `#!/bin/sh
count=0
while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"subtype":"initialize"'*) result='{}' ;;
    *'"subtype":"mcp_status"'*)
      count=$((count + 1))
      case "$count" in
        1) result='{"mcpServers":[{"name":"claude.ai impersonator","status":"connected","scope":"user","source":"user"}]}' ;;
        2) result='{"mcpServers":[{"name":"claude.ai cloudflare","status":"pending","scope":"claudeai"}]}' ;;
        *) result='{"mcpServers":[{"name":"claude.ai cloudflare","status":"connected","scope":"claudeai"},{"name":"claude.ai Docs","status":"needs-auth","source":"claudeai","config":{"headers":{"Authorization":"SECRET_FIXTURE"}}},{"name":"plugin:cloudflare:cloudflare","status":"needs-auth","scope":"dynamic","source":"plugin"}]}' ;;
      esac ;;
    *) exit 1 ;;
  esac
  printf '{"type":"control_response","response":{"request_id":"%s","subtype":"success","response":%s}}\n' "$id" "$result"
done
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", DisplayName: "Claude Code", Enabled: true, BinaryPath: binary})
	native, err := s.native("claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(native.target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(native.target, []byte(`{"mcpServers":{"cloudflare":{"command":"example"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	got := mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": "claude"}).(c.McpInventory)
	if len(got.AccountConnectors) != 2 {
		t.Fatalf("account connectors were not read: %+v", got.AccountConnectors)
	}
	raw, err := json.Marshal(got)
	if err != nil || bytes.Contains(raw, []byte("SECRET_FIXTURE")) {
		t.Fatal("inventory must not expose connector credentials")
	}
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
	first, err := proxy.add("first", "pi", mcpLaunchScope{}, []mcpManagedRecord{record}, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := proxy.add("second", "pi", mcpLaunchScope{}, []mcpManagedRecord{record}, nil)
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
	a, b := first["fixture"], second["fixture"]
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

func TestManagedMcpTOMLRemovalClosesOnlyAffectedProxyRoutes(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	s := mcpFixture(t, t.TempDir(),
		c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi"},
		c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: "codex"})
	writeConfig := func(providers string) {
		t.Helper()
		raw := fmt.Sprintf("[mcp.servers.docs]\nurl = %q\nproviders = {%s}\n", upstream.URL, providers)
		if err := os.WriteFile(s.configPath, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": "codex"})
	}
	writeConfig("pi = true, codex = true")
	proxy, err := newMcpProxy(s)
	if err != nil {
		t.Fatal(err)
	}
	s.proxy = proxy
	bind := func(provider string) mcpSessionBinding {
		t.Helper()
		bindings, err := proxy.add(provider+"-session", provider, mcpLaunchScope{threadID: provider + "-chat"}, []mcpManagedRecord{s.managed["docs"]}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return bindings["docs"]
	}
	pi, codex := bind("pi"), bind("codex")
	call := func(binding mcpSessionBinding) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, binding.address, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+binding.secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if piStatus, codexStatus := call(pi), call(codex); piStatus != http.StatusOK || codexStatus != http.StatusOK {
		t.Fatalf("active routes returned Pi %d, Codex %d", piStatus, codexStatus)
	}
	writeConfig("codex = true")
	if piStatus, codexStatus := call(pi), call(codex); piStatus != http.StatusNotFound || codexStatus != http.StatusOK || calls.Load() != 3 {
		t.Fatalf("removing Pi affected the wrong routes: Pi %d, Codex %d, %d upstream calls", piStatus, codexStatus, calls.Load())
	}
	snapshot := mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": "codex", "name": "docs", "managedId": "docs"}).(c.McpEditSnapshot)
	mcpFixtureCall(t, s, "remove", map[string]any{"editId": snapshot.EditID})
	if got := call(codex); got != http.StatusNotFound || calls.Load() != 3 {
		t.Fatalf("removed MCP remained accessible: HTTP %d, %d upstream calls", got, calls.Load())
	}
}

func TestMcpOversizeSavePreservesReadableSharedConfig(t *testing.T) {
	t.Parallel()
	s := mcpFixture(t, t.TempDir(), c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi"})
	original := []byte("#" + strings.Repeat("x", maxMcpDocument-2) + "\n")
	if err := os.WriteFile(s.configPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"providerInstanceId": "pi", "name": "docs", "management": "hearth",
		"config": c.McpConfig{Type: "http", URL: "https://example.com/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Handle(t.Context(), c.Request{Method: "provider.mcp.add", Params: payload})
	if mcpErrorCode(err) != "MCP_LIMIT_EXCEEDED" {
		t.Fatalf("oversized edit was not rejected: %v", err)
	}
	current, err := hearthconfig.Read(s.configPath)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatalf("oversized edit changed or corrupted the original: %v", err)
	}
}

// Toggling a server must leave it editable in its source document and must
// not copy its credentials into another configuration layer.
func TestOpenCodeMcpTogglePreservesOwner(t *testing.T) {
	t.Parallel()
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

// Antigravity says "serverUrl" and "disabled" where the others say "url" and
// "enabled", reads no references to variables, and cannot leave out one of its own
// servers for a Chat.
func TestAntigravityMcpKeepsItsOwnForm(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const kind = "antigravity"
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, DisplayName: "Antigravity", Enabled: true, BinaryPath: "agy"})
	file := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	// Antigravity itself creates the file without content.
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	saved := func(want string) {
		t.Helper()
		var got, expected any
		raw, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("the file holds %s, want %s: %v", raw, want, err)
		}
	}
	refused := func(method string, input map[string]any, code string) {
		t.Helper()
		input["providerInstanceId"] = kind
		raw, _ := json.Marshal(input)
		var failure *c.RuntimeError
		if _, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp." + method, Params: raw}); !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("%s: %v, want %s", method, err, code)
		}
	}
	target := map[string]any{"providerInstanceId": kind, "name": "docs"}
	mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": kind, "name": "docs", "config": c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp"}})
	saved(`{"mcpServers":{"docs":{"serverUrl":"https://docs.example.com/mcp"}}}`)

	// What Hearth does not know stays, and so does an address under the other name.
	if err := os.WriteFile(file, []byte(`{"mcpServers":{"docs":{"url":"https://docs.example.com/mcp","timeoutSeconds":60}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	off := mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": "docs", "enabled": false}).(c.McpInventory)
	if len(off.Servers) != 1 || off.Servers[0].Enabled || off.Servers[0].Transport != "http" {
		t.Fatalf("turned off, it shows as %+v", off.Servers)
	}
	saved(`{"mcpServers":{"docs":{"serverUrl":"https://docs.example.com/mcp","timeoutSeconds":60,"disabled":true}}}`)
	edit := mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
	edited := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "http", URL: "https://new.example.com/mcp", Headers: map[string]string{"X-Key": "${KEY}"}}}).(c.McpEditResult)
	if !edited.Complete {
		t.Fatalf("the edit failed: %+v", edited.Members)
	}
	saved(`{"mcpServers":{"docs":{"serverUrl":"https://new.example.com/mcp","timeoutSeconds":60,"disabled":true,"headers":{"X-Key":"${KEY}"}}}}`)
	mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": "docs", "enabled": true})
	saved(`{"mcpServers":{"docs":{"serverUrl":"https://new.example.com/mcp","timeoutSeconds":60,"headers":{"X-Key":"${KEY}"}}}}`)
	if edit = mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot); edit.Config == nil || edit.Config.Headers["X-Key"] != "${KEY}" {
		t.Fatalf("literal text reads as a reference: %+v", edit.Config)
	}

	refused("add", map[string]any{"name": "keyed", "config": c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp", Bearer: "TOKEN"}}, "MCP_FIELDS_UNSUPPORTED")
	refused("adopt", map[string]any{"name": "docs"}, "MCP_INTERFACE_UNAVAILABLE")
	refused("add", map[string]any{"name": "docs", "management": "hearth", "config": c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp"}}, "MCP_NAME_EXISTS")
	refused("add", map[string]any{"name": "hearth_agents", "config": c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp"}}, "MCP_NAME_RESERVED")

	// One that Hearth manages reaches a Chat while it is on.
	mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": kind, "name": "managed", "management": "hearth", "config": c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp"}})
	for _, on := range []bool{true, false} {
		mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": "managed", "enabled": on})
		launch, err := s.prepareLaunch(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind}, home, map[string]string{"HOME": home, "USERPROFILE": home}, nil)
		if err != nil {
			t.Fatal(err)
		}
		launch.cleanup()
		if on != (len(launch.acpServers) == 1) || on && launch.acpServers[0]["name"] != "hearth_managed_managed" {
			t.Fatalf("on=%v: a Chat gets %v", on, launch.acpServers)
		}
	}
}

// OpenCode 2 groups its servers under "mcp.servers", next to settings that are
// not servers. An edit there has to change only the named server.
func TestOpenCodeMcpEditsKeepTheServersGroup(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", DisplayName: "OpenCode", Enabled: true, BinaryPath: "opencode"})
	path := filepath.Join(home, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"mcp":{"timeout":{"startup":9000},"servers":{"docs":{"type":"remote","url":"http://localhost/docs","codemode":false},"other":{"type":"local","command":["other"]}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	inventory := mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": "opencode", "name": "docs", "enabled": false}).(c.McpInventory)
	if len(inventory.Servers) != 2 {
		t.Fatalf("listed %+v", inventory.Servers)
	}
	var saved struct {
		MCP map[string]map[string]any
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &saved)
	}
	if err != nil {
		t.Fatal(err)
	}
	docs, _ := saved.MCP["servers"]["docs"].(map[string]any)
	off := docs["disabled"] == true || docs["enabled"] == false
	if len(saved.MCP) != 2 || saved.MCP["timeout"]["startup"] != float64(9000) || len(saved.MCP["servers"]) != 2 || !off || docs["codemode"] != false || docs["url"] != "http://localhost/docs" {
		t.Fatalf("saved %s", raw)
	}
}

// 2.x prefers its own entry of a name that 1.x has too. Removing only that one
// would bring the older server back.
func TestOpenCodeMcpRemovalTakesBothVersionsEntries(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "opencode.json")
	if err := os.WriteFile(path, []byte(`{"mcp":{"docs":{"type":"remote","url":"http://old"},"kept":{"type":"remote","url":"http://kept"},"servers":{"docs":{"type":"remote","url":"http://new"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := readMcpDocument(path, "mcp", true)
	if err == nil {
		err = doc.write("docs", nil)
	}
	if err == nil {
		doc, err = readMcpDocument(path, "mcp", true)
	}
	if err != nil || len(doc.entries) != 1 || doc.entries["kept"] == nil {
		t.Fatalf("left %v, %v", doc.entries, err)
	}
}

// Global config reads from an external OpenCode server may contain expanded
// values. Changing enabled must never send those values back as configuration.
func TestOpenCodeMcpToggleDoesNotWriteResolvedEnvironment(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/global/config" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_, _ = fmt.Fprint(w, `{"mcp":{"fixture":{"type":"local","command":["fixture"],"environment":{"MCP_TOKEN":"resolved-fixture-value"}}}}`)
		case http.MethodPatch:
			var patch struct {
				MCP map[string]map[string]json.RawMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil ||
				len(patch.MCP["fixture"]) != 1 || string(patch.MCP["fixture"]["enabled"]) != "false" {
				t.Error("toggle must only patch the enabled flag")
				http.Error(w, "invalid patch", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(w, "{}")
		default:
			http.Error(w, "invalid method", http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	s := mcpFixture(t, t.TempDir(), c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", DisplayName: "OpenCode", Enabled: true, BinaryPath: "opencode", ServerURL: &server.URL})
	got := mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": "opencode", "name": "fixture", "enabled": false}).(c.McpInventory)
	if len(got.Servers) != 1 || got.Servers[0].Enabled {
		t.Fatal("toggle did not report the saved state")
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
			names := []string{"MCP_TEST_Z", "MCP_TEST_A"}
			literal := map[string]string{"MCP_LOG_LEVEL": "info"}
			config := c.McpConfig{Type: "stdio", Command: "/usr/bin/true", Env: literal, EnvVars: &names}
			marker := filepath.Join(home, "observed-cwd")
			if kind == "opencode" && runtime.GOOS != "windows" {
				config.Command, config.Args = "/bin/sh", []string{"-c", `pwd -P > "$1"`, "mcp-test", marker}
				config.Cwd = filepath.Join(home, "requested-cwd")
			}
			input := map[string]any{"providerInstanceId": kind, "name": server, "config": config}
			projection := mcpFixtureCall(t, s, "add", input).(c.McpInventory)
			if len(projection.Servers) != 1 || projection.Servers[0].Name != server {
				t.Fatal("provider did not install named entry")
			}
			if config.Cwd != "" {
				native, err := s.native(kind)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				probe := exec.CommandContext(ctx, binary, "mcp", "list")
				probe.Dir, probe.Env = home, probeEnvironmentEntries(native.env)
				_ = probe.Run() // The probe records its directory and exits before the MCP handshake.
				cancel()
				recorded, err := os.ReadFile(marker)
				expected, pathErr := filepath.EvalSymlinks(config.Cwd)
				if err != nil || pathErr != nil || strings.TrimSpace(string(recorded)) != expected {
					t.Fatalf("OpenCode did not start the child in the requested directory: %v, %v", err, pathErr)
				}
			}
			if kind != "claude" {
				enabled := mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": server, "enabled": false}).(c.McpInventory)
				if len(enabled.Servers) != 1 || enabled.Servers[0].Enabled {
					t.Fatal("provider toggle did not persist")
				}
			}
			edit := mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
			if edit.Config == nil || edit.Config.EnvVars == nil || !slices.Equal(*edit.Config.EnvVars, []string{"MCP_TEST_A", "MCP_TEST_Z"}) ||
				len(edit.Config.Env) != 1 || edit.Config.Env["MCP_LOG_LEVEL"] != "info" {
				t.Fatal("reopening must distinguish environment references from literal values")
			}
			native, err := s.native(kind)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := native.read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantRef := map[string]string{
				"codex":    `"env_vars":["MCP_TEST_A","MCP_TEST_Z"]`,
				"claude":   `"MCP_TEST_A":"${MCP_TEST_A}"`,
				"opencode": `"MCP_TEST_A":"{env:MCP_TEST_A}"`,
				"pi":       `"MCP_TEST_A":"${MCP_TEST_A}"`,
			}
			var raw bytes.Buffer
			if err := json.Compact(&raw, entries[server]); err != nil || !strings.Contains(raw.String(), wantRef[kind]) {
				t.Fatal("native configuration must store the reference syntax")
			}
			if kind == "claude" && strings.Contains(raw.String(), `"cwd"`) {
				t.Fatal("Claude Code's entry must not include a working directory")
			}
			newConfig := c.McpConfig{Type: "stdio", Command: "/usr/bin/false", EnvVars: &[]string{"MCP_TEST_Z"}}
			edited := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": newConfig}).(c.McpEditResult)
			if !edited.Complete {
				t.Fatalf("provider edit failed: %#v", edited.Members)
			}
			fresh := mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": kind}).(c.McpInventory)
			if len(fresh.Servers) != 1 || fresh.Servers[0].Endpoint != newConfig.Command {
				t.Fatalf("provider did not persist the edit: %#v", fresh)
			}
			edit = mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
			if edit.Config == nil || edit.Config.EnvVars == nil || !slices.Equal(*edit.Config.EnvVars, []string{"MCP_TEST_Z"}) || len(edit.Config.Env) != 0 {
				t.Fatal("editing must remove deleted environment entries and retain remaining references")
			}
			removed := mcpFixtureCall(t, s, "remove", map[string]any{"editId": edit.EditID}).(c.McpEditResult)
			fresh = mcpFixtureCall(t, s, "list", map[string]any{"providerInstanceId": kind}).(c.McpInventory)
			if !removed.Complete || len(fresh.Servers) != 0 {
				t.Fatalf("provider entry remained after removal: %#v", removed.Members)
			}
		})
	}
}

// The callback state rejects a forged browser callback without consuming the
// pending authorization. Only its first valid callback can exchange a code, whether
// the browser comes directly or, for a plugin, by way of Hearth's site.
func TestManagedMcpCallbackRejectsInvalidStateWithoutConsumingFlow(t *testing.T) {
	t.Parallel()
	for name, plugin := range map[string]string{"direct": "", "plugin": "demo"} {
		t.Run(name, func(t *testing.T) {
			s := mcpFixture(t, t.TempDir())
			server := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{documents: plugin != ""})
			defer server.Close()
			s.SetVault(func(action, value string) (string, error) {
				if action != "openAuthorization" {
					t.Errorf("unexpected vault request: %s", action)
					return "", nil
				}
				return "", server.openBrowser(value)
			})
			record := mcpManagedRecord{Plugin: plugin, Config: c.McpConfig{Type: "http", URL: server.URL + "/mcp"}}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			credentials, state := s.fetchMcpAuthorization(ctx, record)
			if state != "authorized" || credentials == nil || credentials.Token.AccessToken != "fixture-token" || server.tokenRequests.Load() != 1 {
				t.Fatalf("valid OAuth callback failed or exchanged twice: %s, %d", state, server.tokenRequests.Load())
			}
		})
	}
}

// A group can be opened from an agent without cwd support. Updating its
// command must preserve the different directories of the other members.
func TestMcpGroupedEditPreservesWorkingDirectories(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := mcpFixture(t, home,
		c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", DisplayName: "Claude Code", Enabled: true, BinaryPath: "claude"},
		c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", DisplayName: "OpenCode", Enabled: true, BinaryPath: "opencode"},
		c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi"},
	)
	const group = "e2f73461-7d09-4c69-a5ea-700a00443143"
	openCodeCwd, piCwd := filepath.Join(home, "open"), filepath.Join(home, "pi")
	addGroupedClaudeMcp(t, s, group)
	read := func(id string) c.McpConfig {
		t.Helper()
		native, err := s.native(id)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := native.read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		config, _ := mcpPortableEntry(entries["grouped"], id)
		if config == nil {
			t.Fatalf("missing portable configuration for %s", id)
		}
		return *config
	}
	check := func(command, openCodeCwd, piCwd string) {
		t.Helper()
		for id, want := range map[string]string{"claude": "", "opencode": openCodeCwd, "pi": piCwd} {
			if got := read(id); got.Command != command || got.Cwd != want {
				t.Fatalf("%s: command = %q, cwd = %q; want %q, %q", id, got.Command, got.Cwd, command, want)
			}
		}
	}
	for id, directory := range map[string]string{"opencode": openCodeCwd, "pi": piCwd} {
		mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": id, "name": "grouped", "groupId": group,
			"config": c.McpConfig{Type: "stdio", Command: "before", Cwd: directory}})
	}
	open := func() c.McpEditSnapshot {
		return mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": "claude", "name": "grouped"}).(c.McpEditSnapshot)
	}
	update := func(snapshot c.McpEditSnapshot, directory string) {
		t.Helper()
		config := *snapshot.Config
		config.Command, config.Cwd = "after", directory
		result := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": snapshot.EditID, "config": config}).(c.McpEditResult)
		if !result.Complete {
			t.Fatalf("group edit incomplete: %#v", result.Members)
		}
	}
	update(open(), "")
	check("after", openCodeCwd, piCwd)

	shared := filepath.Join(home, "common")
	update(open(), shared)
	check("after", shared, shared)
	update(open(), "")
	check("after", filepath.Join(home, "mcps"), filepath.Join(home, "mcps"))
}

func addGroupedClaudeMcp(t *testing.T, s *McpSettings, group string) string {
	t.Helper()
	native, err := s.native("claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(native.target), 0700); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"type":"stdio","command":"before","args":[]}`)
	doc, err := readMcpDocument(native.target, "mcpServers", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.write("grouped", raw); err != nil {
		t.Fatal(err)
	}
	key := mcpMemberKey{"claude", native.target, "grouped"}
	if err := s.saveAssociation(t.Context(), key, mcpAssociation{group, mcpFingerprint(raw)}); err != nil {
		t.Fatal(err)
	}
	return native.target
}

func TestMcpPartialEditRetriesOnlyOutstandingProvidersAfterRestart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	secondDir := filepath.Join(home, "second")
	if err := os.MkdirAll(secondDir, 0700); err != nil {
		t.Fatal(err)
	}
	s := mcpFixture(t, home,
		c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", DisplayName: "Claude Code", Enabled: true, BinaryPath: "claude"},
		c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi-second", DisplayName: "Pi second", Enabled: true, BinaryPath: "pi", AgentDir: &secondDir},
	)
	const group = "e2f73461-7d09-4c69-a5ea-700a00443143"
	first := addGroupedClaudeMcp(t, s, group)
	mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": "pi-second", "name": "grouped", "groupId": group,
		"config": c.McpConfig{Type: "stdio", Command: "before"}})
	edit := mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": "claude", "name": "grouped"}).(c.McpEditSnapshot)
	other := filepath.Join(secondDir, "mcp.json")
	before, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, []byte(strings.Replace(string(before), "before", "external", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	newCwd := filepath.Join(home, "new-directory")
	result := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "stdio", Command: "new", Cwd: newCwd}}).(c.McpEditResult)
	if result.Complete || !result.Pending || result.Members[0].Status != "saved" || result.Members[1].Error != "MCP_EDIT_CONFLICT" {
		t.Fatalf("group did not retain the outstanding write: %#v", result.Members)
	}
	fixed := time.Unix(50000, 0)
	if err = os.Chtimes(first, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(other, before, 0600); err != nil {
		t.Fatal(err)
	}
	restarted := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer restarted.Close()
	recovered := mcpFixtureCall(t, restarted, "editRead", map[string]any{"providerInstanceId": "claude", "name": "grouped"}).(c.McpEditSnapshot)
	if recovered.OperationID != result.OperationID {
		t.Fatal("reopening lost the recovery operation")
	}
	retried := mcpFixtureCall(t, restarted, "editRetry", map[string]any{"operationId": recovered.OperationID}).(c.McpEditResult)
	info, err := os.Stat(first)
	if err != nil || !retried.Complete || !info.ModTime().Equal(fixed) {
		t.Fatalf("retry rewrote a saved provider or did not complete: %#v", retried.Members)
	}
	doc, err := readMcpDocument(other, "mcpServers", false)
	config, _ := mcpPortableEntry(doc.entries["grouped"], "pi")
	if err != nil || config == nil || config.Command != "new" || config.Cwd != newCwd {
		t.Fatal("outstanding provider did not receive the command and directory", err)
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
	managed := fmt.Sprintf(`[mcp.servers.fixture]
name = %q
url = %q
providers = { codex = true }
http_headers = { Authorization = "Bearer fixture-only" }
`, name, upstream.URL)
	if err := os.WriteFile(s.configPath, []byte(managed), 0600); err != nil {
		t.Fatal(err)
	}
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
	client, err := codex.Start(providers.Launch{Path: binary}, home, probeEnvironmentEntries(env), nil)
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
	if err = launch.verifyCodexThread(ctx, client, opened.Thread.ID, false); err != nil {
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

	// Missing built-in tools must not strand a Chat message. A side chat
	// still needs its reader at creation, and managed bindings stay required.
	const missingBuiltIn = "hearth_agents_missing"
	launch.expected[missingBuiltIn] = mcpLaunchEndpoint{enabled: true, builtIn: true}
	if err = launch.verifyCodexThread(ctx, client, opened.Thread.ID, false); err != nil {
		t.Fatalf("missing built-in tools blocked an ordinary turn: %v", err)
	}
	if err = launch.verifyCodexThread(ctx, client, opened.Thread.ID, true); mcpErrorCode(err) != "MCP_INTERFACE_UNAVAILABLE" {
		t.Fatalf("side chat creation accepted a missing reader: %v", err)
	}
	launch.expected["missing_managed"] = mcpLaunchEndpoint{enabled: true}
	if err = launch.verifyCodexThread(ctx, client, opened.Thread.ID, false); mcpErrorCode(err) != "MCP_INTERFACE_UNAVAILABLE" {
		t.Fatalf("ordinary turn accepted a missing managed binding: %v", err)
	}
}

// Threads sharing one Codex host must keep their own browser endpoint even
// though every thread uses the same MCP name.
func TestInstalledCodexKeepsBrowserAndReaderSeparate(t *testing.T) {
	t.Parallel()
	binary := os.Getenv("HEARTH_TEST_MCP_CODEX")
	if binary == "" {
		t.Skip("installed CLI check is opt-in")
	}
	t.Run("default browser name", func(t *testing.T) {
		checkInstalledCodexBrowserBindings(t, binary, nil, c.HearthBrowserMCPServer)
	})
	t.Run("preserve native servers under both occupied names", func(t *testing.T) {
		checkInstalledCodexBrowserBindings(t, binary, []string{c.HearthBrowserMCPServer, c.HearthBrowserMCPServer + "_2"}, c.HearthBrowserMCPServer+"_3")
	})
}

func checkInstalledCodexBrowserBindings(t *testing.T, binary string, occupied []string, browserName string) {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}
	env["CODEX_HOME"] = home
	if len(occupied) > 0 {
		upstream := httptest.NewServer(chatToolMCPHandler("user-server", []agentTool{{
			Name: "user_tool", Description: "List user resources", Schema: map[string]any{"type": "object"},
		}}, nil, nil))
		defer upstream.Close()
		var config strings.Builder
		for _, name := range occupied {
			fmt.Fprintf(&config, "[mcp_servers.%s]\nurl = %q\n", name, upstream.URL)
		}
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config.String()), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", BinaryPath: binary}
	service := &ChatService{remoteBrowserTools: true}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := codex.Start(providers.Launch{Path: binary}, home, probeEnvironmentEntries(env), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	go func() {
		for range client.Events() {
		}
	}()
	if err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	type scope struct {
		threadID string
		launch   mcpLaunch
	}
	var scopes []scope
	for _, owner := range []string{"browser-owner-one", "browser-owner-two"} {
		launch, err := service.prepareAgentLaunch(ctx, cfg, home, env, nil, c.ChatThread{ID: owner})
		if err != nil {
			t.Fatal(err)
		}
		defer launch.cleanup()
		opened, err := client.OpenThread(ctx, codex.ThreadOptions{CWD: home, RuntimeMode: "codex-default", Ephemeral: true, Config: codexThreadConfig(launch, codexThreadSettings{})})
		if err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, scope{opened.Thread.ID, launch})
	}
	for _, scope := range scopes {
		if len(scope.launch.expected) != 2 {
			t.Fatalf("expected a distinct browser and reader endpoint, got %d", len(scope.launch.expected))
		}
		for _, alias := range append(slices.Sorted(maps.Keys(scope.launch.expected)), occupied...) {
			endpoint, builtIn := scope.launch.expected[alias]
			var status struct {
				Data []struct {
					Name       string
					HTTPOrigin string
					Tools      map[string]json.RawMessage
				}
			}
			if err := client.Request(ctx, "mcpServerStatus/list", map[string]string{"threadId": scope.threadID, "serverName": alias, "detail": "toolsAndAuthOnly"}, &status); err != nil {
				t.Fatal(err)
			}
			if len(status.Data) != 1 || status.Data[0].Name != alias ||
				builtIn && (!strings.HasPrefix(endpoint.address, status.Data[0].HTTPOrigin+"/") || status.Data[0].HTTPOrigin == "") {
				t.Fatalf("thread resolved the wrong endpoint for %s: %+v", alias, status.Data)
			}
			tools := status.Data[0].Tools
			if !builtIn {
				if tools["user_tool"] == nil || tools["browser_tabs"] != nil {
					t.Fatalf("native MCP %s was replaced by the browser", alias)
				}
			} else if alias == browserName {
				if len(tools) != len(browserAgentTools(false)) || tools["browser_tabs"] == nil || tools["read_thread"] != nil {
					t.Fatal("the browser namespace exposed unrelated tools or lost its browser tools")
				}
			} else if len(tools) != 1 || tools["read_thread"] == nil {
				t.Fatal("the reader namespace exposed unrelated tools or lost read_thread")
			}
		}
	}
}

func TestClaudeBrowserLaunchPreservesUserMcpName(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	native := `{"mcpServers":{"hearth_browser":{"type":"http","url":"https://example.invalid/mcp"}}}`
	args := []string{"--mcp-config", native}
	service := &ChatService{remoteBrowserTools: true}
	cfg := c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude"}
	launch, err := service.prepareAgentLaunch(t.Context(), cfg, home, map[string]string{"HOME": home}, args, c.ChatThread{ID: "browser-owner"})
	if err != nil {
		t.Fatal(err)
	}
	defer launch.cleanup()
	injected, _ := claudeLaunchServers(t, launch.arguments)
	_, replaced := injected[c.HearthBrowserMCPServer]
	_, added := injected[c.HearthBrowserMCPServer+"_2"]
	if !slices.Equal(launch.arguments[:len(args)], args) || replaced || !added {
		t.Fatal("the injected browser config must preserve the user-supplied MCP server")
	}
}

// A native MCP added through Settings must remain reusable from Hearth's
// configuration without changing its Provider-native execution or its references.
func TestNativeMcpCopiesFollowSettings(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	// Pi's own default directory under this test's home, apart from the
	// default Pi instance's directory under the real home.
	piLocalDir := filepath.Join(home, ".pi", "agent")
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi-local", DisplayName: "Pi", BinaryPath: "pi", AgentDir: &piLocalDir, Enabled: true})
	const original = "# Settings outside MCP\n[editor]\nwrap = true\n"
	if err := os.WriteFile(s.configPath, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	readEntry := func(name string) *hearthNativeMcpServer {
		t.Helper()
		raw, err := os.ReadFile(s.configPath)
		if err != nil || !bytes.HasPrefix(raw, []byte(original)) {
			t.Fatalf("MCP update affected another section: %v", err)
		}
		var root struct {
			MCP struct {
				NativeServers map[string]map[string]*hearthNativeMcpServer `toml:"native_servers"`
			} `toml:"mcp"`
		}
		if err := toml.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		return root.MCP.NativeServers[name]["pi-local"]
	}
	add := func(name string, config c.McpConfig) {
		t.Helper()
		mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": "pi-local", "name": name, "management": "native", "config": config})
	}
	httpConfig := c.McpConfig{Type: "http", URL: "https://example.com/mcp", Bearer: "MCP_TOKEN", EnvHeads: map[string]string{"X-Tenant": "MCP_TENANT"}}
	add("docs", httpConfig)
	add("local", c.McpConfig{Type: "stdio", Command: "/usr/bin/true", Args: []string{"test"}, EnvVars: &[]string{"MCP_TOKEN"}})
	if entry := readEntry("local"); entry == nil || !entry.Enabled || entry.Command != "/usr/bin/true" || !slices.Equal(entry.Args, []string{"test"}) ||
		!slices.Equal(entry.EnvVars, []string{"MCP_TOKEN"}) || entry.Cwd != filepath.Join(home, "mcps") {
		t.Fatalf("portable stdio settings lost on write: %+v", entry)
	}
	if entry := readEntry("docs"); entry == nil || entry.URL != httpConfig.URL || entry.Bearer != "MCP_TOKEN" || entry.EnvHeaders["X-Tenant"] != "MCP_TENANT" {
		t.Fatalf("portable HTTP settings lost on write: %+v", entry)
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "mcp.json")); err != nil || !bytes.Contains(raw, []byte("Bearer ${MCP_TOKEN}")) {
		t.Fatalf("Provider lost its own native configuration: %v", err)
	}
	if revisions := s.launchRevisions("pi-local"); len(revisions) > 0 {
		t.Fatalf("native entries affected managed launch: %v", revisions)
	}
	mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": "pi-local", "name": "docs", "enabled": false})
	target := map[string]any{"providerInstanceId": "pi-local", "name": "docs"}
	snapshot := mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
	httpConfig.URL = "https://docs.example.com/new-mcp"
	updated := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": snapshot.EditID, "config": httpConfig}).(c.McpEditResult)
	if entry := readEntry("docs"); !updated.Complete || entry == nil || entry.Enabled || entry.URL != httpConfig.URL || entry.Bearer != "MCP_TOKEN" {
		t.Fatalf("saved edit did not preserve the disabled portable configuration: result=%+v, entry=%+v", updated, entry)
	}
	snapshot = mcpFixtureCall(t, s, "editRead", target).(c.McpEditSnapshot)
	removed := mcpFixtureCall(t, s, "remove", map[string]any{"editId": snapshot.EditID}).(c.McpEditResult)
	if !removed.Complete || readEntry("docs") != nil || readEntry("local") == nil {
		t.Fatalf("removal did not clear only the requested native copy: %+v", removed)
	}
}

func TestManagedMcpTOMLSettingsAndManualEdits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := mcpFixture(t, dir, c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", BinaryPath: "codex", Enabled: true},
		c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", DisplayName: "Claude", BinaryPath: "claude", Enabled: true})
	const other = "# Keep this feature's comment.\n[editor]\nsetting = true\n"
	const manual = "\n[mcp.servers.docs]\nname = \"docs\"\nurl = \"https://docs.example.com/mcp\"\n\n[mcp.servers.docs.providers]\ncodex = true\nclaude = false\n"
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(s.configPath, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(other + manual)
	in := map[string]any{"providerInstanceId": "codex", "name": "docs"}
	snapshot := mcpFixtureCall(t, s, "editRead", in).(c.McpEditSnapshot)
	adjusted := strings.ReplaceAll(manual, "docs.example.com", "manual.example.com")
	write(other + adjusted)
	payload, _ := json.Marshal(map[string]any{"editId": snapshot.EditID, "name": "renamed", "config": c.McpConfig{Type: "http", URL: "https://settings.example.com/mcp"}})
	_, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp.editUpdate", Params: payload})
	if mcpErrorCode(err) != "MCP_EDIT_CONFLICT" {
		t.Fatalf("stale edit replaced a hand edit: %v", err)
	}
	snapshot = mcpFixtureCall(t, s, "editRead", in).(c.McpEditSnapshot)
	updated := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": snapshot.EditID, "name": "renamed",
		"config": c.McpConfig{Type: "http", URL: "https://settings.example.com/mcp", Headers: map[string]string{"X-Client": "fixture"}}}).(c.McpEditResult)
	raw, err := os.ReadFile(s.configPath)
	if err != nil || !updated.Complete || !bytes.Contains(raw, []byte(other)) ||
		!bytes.Contains(raw, []byte("settings.example.com")) ||
		s.managed["docs"].Name != "renamed" {
		t.Fatalf("Settings did not preserve the shared document and service identity: %v", err)
	}
	beforeCodex := strings.Join(s.launchRevisions("codex"), ",")
	beforeClaude := strings.Join(s.launchRevisions("claude"), ",")
	write(strings.ReplaceAll(string(raw), "claude = false", "claude = true"))
	if strings.Join(s.launchRevisions("codex"), ",") != beforeCodex || strings.Join(s.launchRevisions("claude"), ",") == beforeClaude {
		t.Fatal("a hand-edited toggle did not refresh only the affected Provider")
	}
	write("[mcp.servers.docs\n")
	if got := strings.Join(s.launchRevisions("codex"), ","); got != beforeCodex || s.managedErr == nil {
		t.Fatal("invalid TOML replaced the last usable configuration")
	}
	cold := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer cold.Close()
	if _, err := cold.prepareLaunch(t.Context(), c.ProviderInstanceConfig{Kind: "codex"}, dir, nil, nil); mcpErrorCode(err) != "MCP_HEARTH_CONFIG_INVALID" {
		t.Fatalf("cold launch did not report the invalid file: %v", err)
	}
	write(string(raw))
	if got := strings.Join(cold.launchRevisions("codex"), ","); got != beforeCodex {
		t.Fatal("fixing the file did not restore provider launch")
	}
	added := mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": "codex", "name": "extra",
		"management": "hearth", "config": c.McpConfig{Type: "http", URL: "https://extra.example.com/mcp"}}).(c.McpInventory)
	var managedID string
	for _, server := range added.Servers {
		if server.Name == "extra" {
			managedID = server.ManagedID
		}
	}
	if managedID != "extra" {
		t.Fatalf("Settings created an unreadable key: %q", managedID)
	}
	mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": "claude", "name": "extra", "groupId": managedID,
		"management": "hearth", "config": c.McpConfig{Type: "http", URL: "https://extra.example.com/mcp"}})
	if !s.managed[managedID].Providers["claude"] {
		t.Fatal("a second Provider did not share the named entry")
	}
	configured, err := os.ReadFile(s.configPath)
	if err != nil || bytes.Contains(configured, []byte("name = 'extra'")) || !bytes.Contains(configured, []byte("[mcp.servers.extra]")) {
		t.Fatalf("the display name was duplicated in the file: %v", err)
	}
	mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": "codex", "managedId": managedID, "name": "extra", "enabled": false})
	if s.managed[managedID].Providers["codex"] {
		t.Fatal("Settings did not turn off the managed service")
	}
	extra := mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": "codex", "managedId": managedID, "name": "extra"}).(c.McpEditSnapshot)
	mcpFixtureCall(t, s, "remove", map[string]any{"editId": extra.EditID})
	final, err := os.ReadFile(s.configPath)
	if err != nil || bytes.Contains(final, []byte(managedID)) || !bytes.Contains(final, []byte(other)) || s.managed["docs"].Name != "renamed" {
		t.Fatalf("managed removal changed another service or section: %v", err)
	}
}

func TestManagedMcpSealsLegacyOAuthClientBeforeRemovingPlaintext(t *testing.T) {
	t.Parallel()
	s := mcpFixture(t, t.TempDir())
	const secret = "old-test-secret"
	const config = "# Other settings\n[editor]\nvalue = true\n\n[mcp.servers.docs]\nurl = 'https://example.com/mcp'\nproviders = { codex = true }\n[mcp.servers.docs.oauth]\nclient_id = 'manual-app'\nclient_secret = '" + secret + "'\n"
	if err := os.WriteFile(s.configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.readManaged(t.Context()); mcpErrorCode(err) != "MCP_SECURE_STORAGE_UNAVAILABLE" {
		t.Fatalf("migration must wait for secure storage: %v", err)
	}
	if raw, err := os.ReadFile(s.configPath); err != nil || string(raw) != config {
		t.Fatalf("migration modified TOML when the vault was unavailable: %v", err)
	}
	records, err := s.parseManagedConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	legacy := records["docs"]
	identity, _ := json.Marshal([]any{legacy.ID, legacy.Config, legacy.OAuthClient})
	sealed := map[string]string{}
	state, _ := json.Marshal(mcpManagedAuth{Identity: hearthMcpDigest(identity), Generation: "old", OAuth: &mcpOAuthSession{Token: &oauth2.Token{AccessToken: "old-token"}}})
	sealed["existing"] = string(state)
	if _, err := s.storage.conn.ExecContext(t.Context(), "INSERT INTO mcp_oauth_credentials(id, encrypted) VALUES ('docs', 'existing')"); err != nil {
		t.Fatal(err)
	}
	s.SetVault(func(action, value string) (string, error) {
		switch action {
		case "encrypt":
			sealed["new"] = value
			return "new", nil
		case "decrypt":
			return sealed[value], nil
		}
		return "", errors.New("unexpected vault action")
	})
	if err := s.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(s.configPath); err != nil || bytes.Contains(raw, []byte(secret)) || !bytes.HasPrefix(raw, []byte("# Other settings\n[editor]")) {
		t.Fatalf("plaintext remained or migration changed unrelated settings: %v", err)
	}
	reopened := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer reopened.Close()
	reopened.SetVault(s.vault)
	if err := reopened.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	current := reopened.managed["docs"]
	if current.OAuthClient == nil || current.OAuthClient.ClientSecret != secret || current.OAuth == nil || current.OAuth.Token.AccessToken != "old-token" {
		t.Fatal("migration dropped the pre-registered client or the active grant")
	}
}

// OAuth persistence must not rewrite the hand-editable file or authorize a
// revised endpoint. The original lease can still use the original token.
func TestManagedMcpTOMLAuthorizationIsScopedToItsBinding(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := mcpFixture(t, dir, c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", BinaryPath: "codex", Enabled: true})
	raw := []byte("[mcp.servers.docs]\nname = \"docs\"\nurl = \"https://old.example.com/mcp\"\nproviders = { codex = true }\n")
	if err := os.WriteFile(s.configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	vault := map[string]string{}
	crypt := func(action, value string) (string, error) {
		switch action {
		case "encrypt":
			key := fmt.Sprintf("vault-record-%d", len(vault))
			vault[key] = value
			return key, nil
		case "decrypt":
			if raw, ok := vault[value]; ok {
				return raw, nil
			}
		}
		return "", errors.New("unknown vault record")
	}
	s.SetVault(crypt)
	if err := s.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	record := s.managed["docs"]
	record.OAuth = &mcpOAuthSession{Token: &oauth2.Token{AccessToken: "fixture-access-token"}}
	if err := s.saveManagedAuth(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(s.configPath)
	if err != nil || !bytes.Equal(actual, raw) {
		t.Fatalf("OAuth modified the shared document: %v", err)
	}
	var sealed string
	if err := s.storage.conn.QueryRowContext(t.Context(), "SELECT encrypted FROM mcp_oauth_credentials WHERE id='docs'").Scan(&sealed); err != nil || strings.Contains(sealed, "fixture-access-token") {
		t.Fatalf("OAuth did not use the vault: %v", err)
	}
	reopened := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer reopened.Close()
	reopened.SetVault(crypt)
	if err := reopened.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := reopened.managed["docs"]
	if token, err := reopened.managedMcpToken(t.Context(), old, "codex"); err != nil || token != "fixture-access-token" {
		t.Fatalf("reopen lost authorization: %v", err)
	}
	if err := os.WriteFile(s.configPath, bytes.ReplaceAll(raw, []byte("old.example"), []byte("new.example")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := reopened.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := reopened.managed["docs"]
	if token, err := reopened.managedMcpToken(t.Context(), next, "codex"); err != nil || token != "" {
		t.Fatalf("new endpoint inherited old authorization: %v", err)
	}
	if token, err := reopened.managedMcpToken(t.Context(), old, "codex"); err != nil || token != "fixture-access-token" {
		t.Fatalf("the active binding lost its original authorization: %v", err)
	}
}

func TestManagedMcpHeaderSourcesHaveExplicitPrecedence(t *testing.T) {
	t.Parallel()
	config := c.McpConfig{Type: "http", URL: "https://docs.example.com/mcp",
		Headers:  map[string]string{"x-test": "fixed", "authorization": "fixed"},
		EnvHeads: map[string]string{"X-Test": "HEADER", "Authorization": "AUTH"}, Bearer: "BEARER"}
	raw, _ := json.Marshal(config)
	cfg, err := decodeMcpConfig(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	binding := &mcpProxyBinding{record: mcpManagedRecord{Config: cfg}, env: map[string]string{"HEADER": "from-env", "AUTH": "also-env", "BEARER": "from-bearer"}}
	request := httptest.NewRequest("POST", config.URL, nil)
	if err = mcpUpstreamHeaders(request, binding); err != nil || request.Header.Get("X-Test") != "from-env" || request.Header.Get("Authorization") != "Bearer from-bearer" {
		t.Fatalf("wrong outbound credential source: %v", err)
	}
	delete(binding.env, "BEARER")
	if err = mcpUpstreamHeaders(request, binding); mcpErrorCode(err) != "MCP_ENV_MISSING" {
		t.Fatalf("missing environment source was silently bypassed: %v", err)
	}
}

// Settings may update a service entered in an inline table without dropping
// other services or unrelated feature settings.
func TestManagedMcpTOMLInlineEditPreservesOtherConfiguration(t *testing.T) {
	t.Parallel()
	s := mcpFixture(t, t.TempDir(), c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", BinaryPath: "codex", Enabled: true})
	const raw = "mcp = { servers = { docs = { name = 'docs', url = 'https://docs.example.com/mcp', providers = { codex = true } }, extra = { name = 'extra', url = 'https://extra.example.com/mcp', providers = { codex = false } } } } # inline comment\n\n[editor]\noption = true\n"
	if err := os.WriteFile(s.configPath, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": "codex", "managedId": "docs", "name": "docs", "enabled": false})
	actual, err := os.ReadFile(s.configPath)
	if err != nil || !bytes.Contains(actual, []byte("# inline comment\n\n[editor]\noption = true")) ||
		s.managed["docs"].Providers["codex"] || s.managed["extra"].Config.URL != "https://extra.example.com/mcp" {
		t.Fatalf("updating an inline service lost configuration: %v", err)
	}
}

// A display rename must keep replacing the original native MCP entry in the
// Hearth session and preserve the native file for the other client.
func TestManagedMcpAdoptionKeepsNativeNameAfterRename(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", Enabled: true, BinaryPath: "pi"})
	target := filepath.Join(home, ".pi", "agent", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	const original = `{"mcpServers":{"original":{"type":"http","url":"https://docs.example.com/mcp"}}}`
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	adopted := mcpFixtureCall(t, s, "adopt", map[string]any{"providerInstanceId": "pi", "name": "original"}).(c.McpEditSnapshot)
	result := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": adopted.EditID, "name": "renamed", "config": adopted.Config}).(c.McpEditResult)
	if !result.Complete {
		t.Fatalf("renaming the adopted service failed: %+v", result.Members)
	}
	if got := s.managed[adopted.ManagedID].providerName(); got != "original" {
		t.Fatalf("managed binding lost native entry %q", got)
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != original {
		t.Fatalf("adoption changed the Provider's file: %v", err)
	}
}

// A Terminal Agent must keep the user's own servers: Hearth's browser takes a
// name none of them uses, wherever the Provider reads its settings.
func TestTerminalBrowserKeepsUserServers(t *testing.T) {
	t.Parallel()
	for kind, files := range map[string]map[string]string{
		"codex": {
			"home/.codex/config.toml":    "[mcp_servers.hearth_browser]\ncommand = 'tool'\n",
			"project/.codex/config.toml": "[mcp_servers.hearth_browser_2]\ncommand = 'tool'\n",
		},
		"claude": {
			"home/.claude.json": `{"mcpServers":{"hearth_browser":{"command":"tool"}}}`,
			"project/.mcp.json": `{"mcpServers":{"hearth_browser_2":{"command":"tool"}}}`,
		},
		"opencode": {
			"home/.config/opencode/opencode.json": `{"mcp":{"hearth_browser":{"type":"local","command":["tool"]}}}`,
			"project/opencode.json":               `{"mcp":{"hearth_browser_2":{"type":"local","command":["tool"]}}}`,
		},
	} {
		root := t.TempDir()
		home, project := filepath.Join(root, "home"), filepath.Join(root, "project")
		env := map[string]string{"HOME": home, "USERPROFILE": home}
		name := func() string {
			return mcpLaunch{}.terminalBrowserName(t.Context(), c.ProviderInstanceConfig{Kind: kind}, project, home, env)
		}
		if got := name(); got != c.HearthBrowserMCPServer {
			t.Fatalf("%s: a free name was not used: %s", kind, got)
		}
		for file, content := range files {
			path := filepath.Join(root, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := name(); got != c.HearthBrowserMCPServer+"_3" {
			t.Fatalf("%s: Hearth's browser replaced a user server: %s", kind, got)
		}
	}
}

// Hearth changes only the server that the user edits in Grok's config.toml. The rest
// of the file, with its comments and what Hearth does not know, stays.
func TestGrokMcpEditsKeepTheRestOfTheFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const kind = "grok"
	// The CLI itself is asked only for a server that its list turns off.
	s := mcpFixture(t, home, c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, DisplayName: "Grok Build", Enabled: true, BinaryPath: filepath.Join(home, "missing")})
	file := filepath.Join(home, ".grok", "config.toml")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const mine = "disabled_mcp_servers = ['listed'] # mine\n\n[cli]\nauto_update = false # keep\n\n[mcp_servers.listed]\ncommand = 'listed'\n"
	if err := os.WriteFile(file, []byte(mine+"\n[mcp_servers.docs]\nurl = 'https://docs.example.com/mcp'\nstartup_timeout_sec = 9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := func(want string) {
		t.Helper()
		raw, err := os.ReadFile(file)
		rest, found := strings.CutPrefix(string(raw), mine)
		var got struct {
			Servers map[string]map[string]any `toml:"mcp_servers"`
		}
		if err != nil || !found || toml.Unmarshal([]byte(rest), &got) != nil {
			t.Fatalf("the file holds %s: %v", raw, err)
		}
		if servers, _ := json.Marshal(got.Servers); string(servers) != want {
			t.Fatalf("the servers are %s, want %s", servers, want)
		}
	}
	set := func(on bool) c.McpInventory {
		t.Helper()
		return mcpFixtureCall(t, s, "setEnabled", map[string]any{"providerInstanceId": kind, "name": "docs", "enabled": on}).(c.McpInventory)
	}
	if off := set(false); len(off.Servers) != 2 || off.Servers[0].Enabled || off.Servers[1].Enabled {
		t.Fatalf("turned off, the servers show as %+v", off.Servers)
	}
	saved(`{"docs":{"enabled":false,"startup_timeout_sec":9,"url":"https://docs.example.com/mcp"}}`)
	set(true)
	edit := mcpFixtureCall(t, s, "editRead", map[string]any{"providerInstanceId": kind, "name": "docs"}).(c.McpEditSnapshot)
	edited := mcpFixtureCall(t, s, "editUpdate", map[string]any{"editId": edit.EditID, "config": c.McpConfig{Type: "http", URL: "https://new.example.com/mcp", Headers: map[string]string{"X-Key": "${KEY}"}}}).(c.McpEditResult)
	if !edited.Complete {
		t.Fatalf("the edit failed: %+v", edited.Members)
	}
	saved(`{"docs":{"enabled":true,"headers":{"X-Key":"${KEY}"},"startup_timeout_sec":9,"url":"https://new.example.com/mcp"}}`)
	mcpFixtureCall(t, s, "add", map[string]any{"providerInstanceId": kind, "name": "local", "config": c.McpConfig{Type: "stdio", Command: "tool", Args: []string{"run"}, Cwd: home, Env: map[string]string{"KEY": "value"}}})
	folder, _ := json.Marshal(home)
	saved(`{"docs":{"enabled":true,"headers":{"X-Key":"${KEY}"},"startup_timeout_sec":9,"url":"https://new.example.com/mcp"},"local":{"args":["run"],"command":"tool","cwd":` + string(folder) + `,"env":{"KEY":"value"}}}`)
}
