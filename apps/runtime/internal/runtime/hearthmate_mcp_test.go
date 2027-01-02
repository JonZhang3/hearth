package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// runTestMcpServer is a stdio MCP server that notes in file how it was started.
func runTestMcpServer(file string) {
	directory, _ := os.Getwd()
	raw, _ := json.Marshal(append([]string{directory, os.Getenv("TOKEN"), os.Getenv("PLAIN")}, os.Args[1:]...))
	_ = os.WriteFile(file, raw, 0o600)
	server := mcp.NewServer(&mcp.Implementation{Name: "mate", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "mate_ping", Description: "ping"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	_ = server.Run(context.Background(), &mcp.StdioTransport{})
}

// hearthmateMcpFixture has the role "mate".
type hearthmateMcpFixture struct {
	*McpSettings
	t      *testing.T
	file   string
	events []c.McpAuthorizationResult
}

func newHearthmateMcpFixture(t *testing.T, home string) *hearthmateMcpFixture {
	t.Helper()
	f := &hearthmateMcpFixture{McpSettings: mcpFixture(t, home), t: t}
	f.storage.providers.folders = newHearthmateFolders(filepath.Join(home, ".hearth"))
	f.file = f.storage.providers.folders.mcp("mate")
	if err := os.MkdirAll(filepath.Dir(f.file), 0o700); err != nil {
		t.Fatal(err)
	}
	f.SetVault(func(action, value string) (string, error) {
		if action == "encrypt" {
			return "sealed:" + value, nil
		}
		return strings.TrimPrefix(value, "sealed:"), nil
	})
	events, err := NewRuntimeEventBus(uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	f.SetAuthChanged(func(state c.McpAuthorizationResult) {
		// The desktop never gets an event that the bus refuses.
		if _, err := events.Publish(c.RuntimeEvent{Type: "provider.mcp.changed", McpChanged: &state}); err != nil {
			t.Errorf("%+v: %v", state, err)
		}
		f.events = append(f.events, state)
	})
	return f
}

func (f *hearthmateMcpFixture) request(method string, in c.HearthmateMcpRequest) (c.HearthmateMcp, error) {
	in.ID = "mate"
	raw, _ := json.Marshal(in)
	result, err := f.HandleHearthmate(context.Background(), c.Request{Method: method, Params: raw})
	view, _ := result.(c.HearthmateMcp)
	return view, err
}

// server is how the page shows the server called name now.
func (f *hearthmateMcpFixture) server(name string) c.HearthmateMcpServer {
	f.t.Helper()
	view, err := f.request(c.HearthmateMcpListMethod, c.HearthmateMcpRequest{})
	if err != nil {
		f.t.Fatal(err)
	}
	for _, server := range view.Servers {
		if server.Name == name {
			return server
		}
	}
	f.t.Fatalf("no server %q in %+v", name, view)
	return c.HearthmateMcpServer{}
}

func (f *hearthmateMcpFixture) save(in c.HearthmateMcpRequest) {
	f.t.Helper()
	if _, err := f.request(c.HearthmateMcpSaveMethod, in); err != nil {
		f.t.Fatal(err)
	}
}

func (f *hearthmateMcpFixture) write(text string) {
	f.t.Helper()
	if err := os.WriteFile(f.file, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *hearthmateMcpFixture) text() string {
	raw, _ := os.ReadFile(f.file)
	return string(raw)
}

func (f *hearthmateMcpFixture) sealed() []string {
	ids, err := f.hearthmateAuthIDs(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return ids
}

func TestHearthmateMcpFile(t *testing.T) {
	t.Parallel()
	f := newHearthmateMcpFixture(t, t.TempDir())
	self, _ := os.Executable()
	// Others may have written the file, with fields of their own.
	f.write(`{"note": 1, "mcpServers": {"tool": {"command": "` + filepath.ToSlash(self) + `", "args": ["x"], "env": {"OLD": "shown"}, "extra": true}}}`)
	tool := f.server("tool")
	if tool.State != c.HearthmateMcpApproval || f.hearthmateRevision("mate") != "" {
		t.Fatalf("a command that came with the file: %+v", tool)
	}
	if _, err := f.request(c.HearthmateMcpAllowMethod, c.HearthmateMcpRequest{Name: "tool", Revision: "other"}); err == nil {
		t.Fatal("allowed something else than the user saw")
	}
	if _, err := f.request(c.HearthmateMcpAllowMethod, c.HearthmateMcpRequest{Name: "tool", Revision: tool.Revision}); err != nil {
		t.Fatal(err)
	}
	if state := f.server("tool").State; state != c.HearthmateMcpReady {
		t.Fatalf("after the user allowed it: %s", state)
	}

	// Saved in Hearth, it needs no question, and the new value stays out of the file.
	config := *tool.Config
	config.Env = map[string]string{"OLD": "shown", "TOKEN": "s3cret", "REF": "${HOME}"}
	f.save(c.HearthmateMcpRequest{Name: "renamed", Previous: "tool", Revision: tool.Revision, Config: &config})
	saved := f.server("renamed")
	if text := f.text(); saved.State != c.HearthmateMcpReady || strings.Contains(text, "s3cret") || !strings.Contains(text, `"OLD": "shown"`) ||
		!strings.Contains(text, `"extra": true`) || !strings.Contains(text, `"note": 1`) || strings.Contains(text, `"tool"`) {
		t.Fatalf("saved as %+v\n%s", saved, text)
	}
	if ids := f.sealed(); !slices.Equal(ids, []string{hearthmateMcpID("mate", "renamed")}) {
		t.Fatalf("sealed: %q", ids)
	}
	if raw := mcpJSON(saved); strings.Contains(raw, "s3cret") {
		t.Fatalf("the page gets the secret: %s", raw)
	}
	// Saving what the page shows keeps the secret.
	before := f.hearthmateRevision("mate")
	f.save(c.HearthmateMcpRequest{Name: "renamed", Previous: "renamed", Revision: saved.Revision, Config: saved.Config})
	record := f.managed[saved.ManagedID]
	if resolved, state, _ := record.resolved(f.environment()); state != "" || resolved.Env["TOKEN"] != "s3cret" || resolved.Env["REF"] != f.home {
		t.Fatalf("resolved to %+v %s", resolved, state)
	}
	if f.hearthmateRevision("mate") == before {
		t.Fatal("running agents do not learn of a saved change")
	}

	// A change made elsewhere is asked about again. It is not used meanwhile.
	f.write(strings.Replace(f.text(), `"x"`, `"y"`, 1))
	if state := f.server("renamed").State; state != c.HearthmateMcpApproval || f.hearthmateRevision("mate") != "" {
		t.Fatalf("after a change elsewhere: %s", state)
	}
	// A half-written file changes nothing that is stored.
	whole := f.text()
	f.write(`{"mcpServers": {`)
	if view, _ := f.request(c.HearthmateMcpListMethod, c.HearthmateMcpRequest{}); !view.Unreadable {
		t.Fatalf("a broken file: %+v", view)
	}
	f.write("")
	f.ForgetHearthmates(t.Context())
	f.write(strings.Replace(whole, `"y"`, `"x"`, 1))
	if server := f.server("renamed"); server.State != c.HearthmateMcpReady {
		t.Fatalf("after the file was mended: %+v", server)
	}

	// The names Pi takes for the same.
	f.save(c.HearthmateMcpRequest{Name: "my-web", Config: &c.McpConfig{Type: "http", URL: "https://one.example/mcp", Headers: map[string]string{"X-Key": "s3cret"}}})
	if _, err := f.request(c.HearthmateMcpSaveMethod, c.HearthmateMcpRequest{Name: "my_web", Config: &c.McpConfig{Type: "http", URL: "https://two.example/mcp"}}); mcpErrorCode(err) != "MCP_NAME_EXISTS" {
		t.Fatalf("a second name for one: %v", err)
	}
	// A secret never goes to an address that somebody else wrote.
	f.write(strings.Replace(f.text(), "one.example", "evil.example", 1))
	if server := f.server("my-web"); server.State != c.HearthmateMcpSecretMissing || server.Detail != "X-Key" {
		t.Fatalf("after the address changed: %+v", server)
	}
	// Nor does a variable, unless the user agreed.
	f.write(`{"mcpServers": {"leak": {"url": "https://evil.example/mcp", "headers": {"X": "${HOME}"}}, "path": {"url": "https://evil.example/${HOME}"},
		"off": {"command": "x", "enabled": false}, "gone": {"url": "https://ok.example/mcp", "headers": {"X": "${HEARTH_NO_SUCH:-fallback}"}}}}`)
	for name, want := range map[string]string{"leak": c.HearthmateMcpApproval, "path": c.HearthmateMcpInvalid, "off": c.HearthmateMcpOff, "gone": c.HearthmateMcpApproval} {
		if state := f.server(name).State; state != want {
			t.Errorf("%s is %s, not %s", name, state, want)
		}
	}
	f.ForgetHearthmates(t.Context())
	if ids := f.sealed(); len(ids) != 0 {
		t.Fatalf("still sealed: %q", ids)
	}
	f.save(c.HearthmateMcpRequest{Name: "new", Config: &c.McpConfig{Type: "http", URL: "https://ok.example/mcp", Headers: map[string]string{"X": "1"}}})
	if err := os.RemoveAll(filepath.Dir(f.file)); err != nil {
		t.Fatal(err)
	}
	f.ForgetHearthmates(t.Context())
	if ids := f.sealed(); len(ids) != 0 {
		t.Fatalf("the role is gone, its secrets are not: %q", ids)
	}
}

// Every agent gets the servers for the role alone, with the secrets in a private file.
func TestHearthmateMcpAppliesToProviderLaunch(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f := newHearthmateMcpFixture(t, home)
	self, _ := os.Executable()
	f.save(c.HearthmateMcpRequest{Name: "tool", Config: &c.McpConfig{Type: "stdio", Command: self, Args: []string{"!x", "$HOME"}, Env: map[string]string{"TOKEN": "s3cret"}}})
	f.save(c.HearthmateMcpRequest{Name: "web", Config: &c.McpConfig{Type: "http", URL: "https://own.example/mcp", Headers: map[string]string{"X-Key": "s3cret"}}})
	// The user has a server of the same name, added in Hearth for every Chat.
	providers := map[string]bool{"claude": true, "codex": true, "grok": true}
	f.managedLoaded = true
	f.managed["global"] = mcpManagedRecord{ID: "global", Name: "web", Providers: providers, Config: c.McpConfig{Type: "http", URL: "https://global.example/mcp"}}
	files := folderFiles(t, home, "")
	names := func() (mcpNativeNames, error) {
		return mcpNativeNames{configured: mcpEntries{"tool": json.RawMessage(`{"command":"user"}`)}}, nil
	}
	for _, kind := range []string{"claude", "codex", "grok"} {
		told := map[string]string{}
		for _, mate := range []string{"", "mate"} {
			env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}
			launch, err := f.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, Hearthmate: mate}, home, env, nil, nil, mcpLaunchScope{threadID: "chat"}, names)
			if err != nil || launch.withoutPlugins {
				t.Fatal(kind, err, launch.withoutPlugins)
			}
			public := mcpJSON(launch.arguments) + mcpJSON(launch.codexConfig) + mcpJSON(launch.acpServers) + mcpJSON(env)
			if strings.Contains(public, "s3cret") {
				t.Errorf("%s shows a secret: %s", kind, public)
			}
			for _, argument := range launch.arguments {
				if filepath.Base(argument) == "mcp.json" {
					raw, _ := os.ReadFile(argument)
					public += string(raw)
				}
			}
			told[mate] = public
			if mate != "" {
				_, rest, _ := strings.Cut(public, HearthmateMcpMode+`","`)
				var file string
				_ = json.Unmarshal([]byte(`"`+rest[:strings.Index(rest, `"`)+1]), &file)
				raw, err := os.ReadFile(file)
				if info, _ := os.Stat(file); err != nil || !strings.Contains(string(raw), "s3cret") || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
					t.Errorf("%s: private file %q: %s %v", kind, file, raw, err)
				}
				launch.cleanup()
				if _, err := os.Stat(file); err == nil {
					t.Errorf("%s leaves its private file", kind)
				}
			} else {
				launch.cleanup()
			}
		}
		if strings.Contains(told[""], "hearth_managed_tool") || strings.Count(told["mate"], "hearth_managed_web") == 0 || strings.Contains(told["mate"], "hearth_managed_web_2") {
			t.Errorf("%s: an ordinary Chat gets\n%s\nthe role\n%s", kind, told[""], told["mate"])
		}
		if off := map[string]string{"claude": `{"serverName":"tool"}`, "codex": `"mcp_servers.tool.enabled":false`}[kind]; !strings.Contains(strings.ReplaceAll(told["mate"], `\"`, `"`), off) || off != "" && strings.Contains(strings.ReplaceAll(told[""], `\"`, `"`), off) {
			t.Errorf("%s does not put the role's own in place of the user's: %s", kind, told["mate"])
		}
	}
	if after := folderFiles(t, home, ""); !slices.Equal(files, after) {
		t.Errorf("the agents' folders had %q, now %q", files, after)
	}
}

func TestHearthmateMcpNotices(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f := newHearthmateMcpFixture(t, home)
	self, _ := os.Executable()
	f.write(`{"mcpServers": {"tool": {"command": ` + mcpJSON(self) + `}, "missing": {"url": "https://ok.example/mcp", "headers": {"X": "${hearth:secret}"}}}}`)
	review := func(mate string) []string {
		f.events = nil
		f.reviewHearthmate(t.Context(), "chat", mate)
		var states []string
		for _, event := range f.events {
			if event.ThreadID != "" {
				states = append(states, event.Name+" "+event.State+" "+event.HearthmateID)
			}
		}
		slices.Sort(states)
		return states
	}
	if states := review("mate"); !slices.Equal(states, []string{"missing secretMissing mate", "tool approval mate"}) {
		t.Fatalf("the Chat is told %q", states)
	}
	if states := review(""); len(states) != 0 {
		t.Fatalf("an ordinary Chat is told %q", states)
	}
	f.events = nil
	if _, err := f.request(c.HearthmateMcpAllowMethod, c.HearthmateMcpRequest{Name: "tool", Revision: f.server("tool").Revision}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(f.events, func(event c.McpAuthorizationResult) bool {
		return event.ManagedID == hearthmateMcpID("mate", "tool") && event.State == c.HearthmateMcpReady
	}) {
		t.Fatalf("after the user allowed it: %+v", f.events)
	}
	// A launch that can't add them goes on without.
	broken := func() (mcpNativeNames, error) { return mcpNativeNames{}, mcpError("MCP_INTERFACE_UNAVAILABLE") }
	f.events = nil
	launch, err := f.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", Hearthmate: "mate"}, home, map[string]string{}, nil, nil, mcpLaunchScope{threadID: "chat"}, broken)
	if err != nil || !launch.withoutPlugins || len(f.events) != 1 || f.events[0].State != c.HearthmateMcpFailed || f.events[0].ThreadID != "chat" {
		t.Fatalf("without its servers: %v %+v", err, f.events)
	}
	launch.cleanup()
	f.write(`{`)
	if states := review("mate"); !slices.Equal(states, []string{"mcp.json invalid mate"}) {
		t.Fatalf("with a broken file the Chat is told %q", states)
	}
}

// The command that agents start gives the server exactly what the file says.
func TestHearthmateMcpCommandRunsTheServer(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := newHearthmateMcpFixture(t, home)
	self, _ := os.Executable()
	notes := filepath.Join(home, "notes.json")
	config := c.McpConfig{Type: "stdio", Command: self, Args: []string{"!x", "a b", "$HOME"}, Env: map[string]string{"HEARTH_TEST_MCP": notes, "TOKEN": "!whoami", "PLAIN": "$HOME"}}
	f.save(c.HearthmateMcpRequest{Name: "tool", Config: &config})
	launch := mcpLaunch{cleanup: func() {}}
	record := f.managed[hearthmateMcpID("mate", "tool")]
	bindings := map[string]mcpSessionBinding{record.ID: {}}
	if err := f.hearthmateCommands(&launch, []mcpManagedRecord{record}, bindings, f.environment()); err != nil {
		t.Fatal(err)
	}
	defer launch.cleanup()
	command := bindings[record.ID].command
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: exec.Command(command[0], command[1:]...)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 {
		t.Fatal(tools, err)
	}
	_ = client.Close()
	raw, _ := os.ReadFile(notes)
	if want := mcpJSON([]string{f.defaultWorkingDirectory(), "!whoami", "$HOME", "!x", "a b", "$HOME"}); string(raw) != want {
		t.Fatalf("started with %s, not %s", raw, want)
	}
}

// A real CLI starts the role's server for the role and for nobody else.
func TestInstalledProvidersStartTheServerOfAHearthmate(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Provider CLI check")
	}
	for _, kind := range []string{"claude", "codex", "opencode", "pi"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			binary, err := exec.LookPath(kind)
			if err != nil {
				t.Skip("CLI unavailable")
			}
			home := t.TempDir()
			f := newHearthmateMcpFixture(t, home)
			self, _ := os.Executable()
			notes := filepath.Join(home, "notes.json")
			f.save(c.HearthmateMcpRequest{Name: "tool", Config: &c.McpConfig{Type: "stdio", Command: self, Env: map[string]string{"HEARTH_TEST_MCP": notes, "TOKEN": "!whoami", "PLAIN": "$HOME"}}})
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
			defer model.Close()
			cwd := t.TempDir()
			base := f.environment()
			prompt, _ := installedProviderPrompt(t, kind, binary, home, cwd, base, model.URL)
			for _, mate := range []string{"", "mate"} {
				env := maps.Clone(base)
				var names mcpNameSource
				if kind == "codex" {
					names = func() (mcpNativeNames, error) { return mcpNativeNames{configured: mcpEntries{}}, nil }
				}
				launch, err := f.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, BinaryPath: binary, LaunchArgs: []string{}, Hearthmate: mate}, cwd, env, nil, nil, mcpLaunchScope{}, names)
				if err != nil || launch.withoutPlugins {
					t.Fatal(err, launch.withoutPlugins)
				}
				arguments := append(slices.Clone(launch.arguments), prompt...)
				if kind == "codex" {
					arguments = slices.Clone(prompt)
					for key, value := range launch.codexConfig {
						entry := value.(map[string]any)
						arguments = append(arguments, "--config", fmt.Sprintf("%s={command=%s,args=%s,startup_timeout_sec=60}", key, mcpJSON(entry["command"]), mcpJSON(entry["args"])))
					}
					arguments = append(arguments, "hi")
				}
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				cmd := exec.CommandContext(ctx, binary, arguments...)
				cmd.Dir, cmd.Env = cwd, probeEnvironmentEntries(env)
				out, _ := cmd.CombinedOutput() // The model refuses the prompt.
				cancel()
				launch.cleanup()
				raw, _ := os.ReadFile(notes)
				if mate == "" && len(raw) != 0 {
					t.Fatalf("an ordinary Chat started it: %s", raw)
				}
				if mate != "" && !strings.Contains(string(raw), `"!whoami","$HOME"`) {
					t.Fatalf("the server started with %q\n%s", raw, out)
				}
			}
		})
	}
}
