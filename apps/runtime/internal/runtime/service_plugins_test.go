package runtime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/plugins"
	"github.com/JonZhang3/hearth/shared/plugincatalog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// servicePluginFixture is a plugin whose repository and service are local, for
// a user who has one Skill and every Provider.
type servicePluginFixture struct {
	t       *testing.T
	plugins *ServicePlugins
	mcp     *McpSettings
	skills  *SkillCatalog
	storage *SQLiteStorage
	service plugins.Service
	view    func() c.ServicePlugin // Of the plugin.
	catalog *plugins.Server        // Of the plugins, if the test has one.
	env     map[string]string
	home    string
	origin  string
	git     func(...string) string
	write   func(path, text string)
	// browser answers a sign-in. It is nil while the user has not finished.
	browser func(address string) error
	mu      sync.Mutex
	queries []string // Of the requests that reached the service.
	calls   []string // The tools the service ran.
	clients []string // The names the clients gave the service.
	events  bool     // The service answers with events, not plain JSON.
	direct  int      // Counts requests that did not come through Hearth.
	// account is whose sign-in the service gives out, and refused are the accounts
	// whose sign-in it no longer accepts.
	account string
	refused map[string]bool
	// limited has the tool "list" need a permission the user did not grant. The
	// service then refuses the request ("refuse") or says so in its answer
	// ("answer"). revoked are the sign-ins that were withdrawn, which fails
	// while keeps is set.
	limited string
	revoked []string
	keeps   bool
	// secret is what the service gives Hearth when it registers, if anything.
	secret string
	// workspaces tells that a sign-in is for one of the workspaces of one person.
	workspaces bool
	// words tells that the account's data is only in the structured part of an answer,
	// one level down.
	words bool
}

const testPluginSkill = "---\nname: demo-skill\ndescription: how to use the demo\n---\n"

func newServicePluginFixture(t *testing.T) *servicePluginFixture {
	t.Helper()
	service, storage, _, env := disabledSkillFixture(t)
	oauth := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{})
	t.Cleanup(oauth.Close)
	f := &servicePluginFixture{t: t, skills: service.skills, storage: storage, env: env, home: env["HOME"], browser: oauth.openBrowser, account: "Acme", refused: map[string]bool{}}
	f.view = func() c.ServicePlugin { return f.plugins.List(t.Context()).Plugins[0] }
	next := oauth.Config.Handler
	oauth.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			// The same sign-in as in every other test, but for this account.
			answer := httptest.NewRecorder()
			next.ServeHTTP(answer, r)
			f.mu.Lock()
			defer f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(answer.Code)
			_, _ = io.WriteString(w, strings.Replace(answer.Body.String(), "fixture-token", "fixture-token-"+f.account, 1))
			return
		}
		if r.URL.Path == "/register" && f.secret != "" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"client_id":"fixture","client_secret":%q}`, f.secret)
			return
		}
		if r.URL.Path == "/revoke" {
			f.mu.Lock()
			defer f.mu.Unlock()
			// Like Cloudflare, it accepts one way to name the client, not two.
			id, secret, inHeader := r.BasicAuth()
			if form := r.FormValue("client_id"); !inHeader {
				id = form
			}
			if inHeader == r.PostForm.Has("client_id") || secret != f.secret {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if f.keeps {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			f.revoked = append(f.revoked, id+" "+r.FormValue("token"))
			return
		}
		account, signedIn := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer fixture-token-")
		f.mu.Lock()
		signedIn = signedIn && !f.refused[account]
		f.mu.Unlock()
		if !signedIn {
			if r.URL.Query().Has("direct") {
				f.mu.Lock()
				f.direct++
				f.mu.Unlock()
			}
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/organizations" {
			_, _ = fmt.Fprintf(w, `[{"id":"org-%s","name":%q}]`, account, account)
			return
		}
		f.mu.Lock()
		f.queries = append(f.queries, strings.TrimSpace(strings.TrimSuffix(account, "Acme")+" "+r.URL.RawQuery))
		events, limited := f.events, f.limited
		f.mu.Unlock()
		if body, _ := io.ReadAll(r.Body); limited != "" && strings.Contains(string(body), `"name":"list"`) {
			challenge := `Bearer resource_metadata="` + oauth.URL + `/.well-known/oauth-protected-resource/mcp", error="insufficient_scope", scope="demo:read demo:list"`
			if limited == "refuse" {
				w.Header().Set("WWW-Authenticate", challenge)
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"needs demo:list"}],"_meta":{"mcp/www_authenticate":[%q]}}}`, challenge)
			return
		} else {
			for _, match := range regexp.MustCompile(`[cC]lientInfo":\{"name":"([^"]*)"`).FindAllSubmatch(body, -1) {
				f.mu.Lock()
				f.clients = append(f.clients, string(match[1]))
				f.mu.Unlock()
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		w.Header().Del("Content-Type")
		mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
			return f.server(r.URL.Query().Has("read_only") || strings.HasSuffix(r.URL.Path, "/readonly"))
		},
			&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: !events}).ServeHTTP(w, r)
	})
	f.origin = filepath.Join(f.home, "origin", "owner", "demo.git")
	f.git, f.write, _ = skillUpdateOrigin(t, service, f.origin)
	f.write(filepath.Join(f.origin, "skills", "demo-skill", "SKILL.md"), testPluginSkill)
	f.write(filepath.Join(f.origin, "skills", "demo-other", "SKILL.md"), "---\nname: demo-other\ndescription: another\n---\n")
	f.write(filepath.Join(f.origin, "LICENSE"), "MIT")
	f.write(filepath.Join(f.origin, "hooks", "hooks.json"), "{}")
	f.write(filepath.Join(f.origin, ".claude-plugin", "plugin.json"), `{"license":"MIT"}`)
	f.git("add", ".")
	f.git("commit", "-qm", "one")
	f.service = plugins.Service{Plugin: plugincatalog.Plugin{Summary: plugincatalog.Summary{ID: "demo", Name: "Demo", Category: "cloud"}, Source: &plugincatalog.Source{Repository: "owner/demo", Skills: "skills", Manifest: ".claude-plugin/plugin.json"},
		Endpoint: oauth.URL + "/mcp", ReadOnlyQuery: map[string]string{"read_only": "true"}, ReadOnlyTools: []string{"docs"}, AccountURL: oauth.URL + "/organizations"}}
	configs := []c.ProviderInstanceConfig{}
	for _, kind := range []string{"claude", "codex", "opencode", "pi"} {
		cfg := c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: true, BinaryPath: filepath.Join(f.home, "missing"), LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
		if err := storage.UpsertProvider(cfg); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, cfg)
	}
	if err := os.MkdirAll(filepath.Join(f.home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.start(configs)
	return f
}

// server is the plugin's service. Like a real one it has a tool only for its own
// interface, and offers and marks its tools by whether it may change something.
func (f *servicePluginFixture) server(readOnly bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "demo", Version: "1"}, nil)
	add := func(name string, reads bool, meta mcp.Meta) {
		server.AddTool(&mcp.Tool{Name: name, Title: "Title of " + name, Description: "About " + name + "\n\nFor the model", Meta: meta, InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: reads}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.calls = append(f.calls, name)
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ran " + name}}}, nil
			})
	}
	if tool := f.plugins.offered()[0].AccountTool; tool != "" {
		server.AddTool(&mcp.Tool{Name: tool, InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			account := strings.TrimPrefix(request.Extra.Header.Get("Authorization"), "Bearer fixture-token-")
			if f.workspaces {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(`{"workspace":{"id":"workspace-%s","name":%q},"user":{"type":"person","id":"user","name":"Sam","email":"sam@example.com"}}`, account, account)}}}, nil
			}
			profile := fmt.Sprintf(`{"id":"user:%s","email":"%s@example.com","workspace":"Personal"}`, account, account)
			if f.words {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Signed in as " + account}}, StructuredContent: json.RawMessage(`{"user":` + profile + `}`)}, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: profile}}}, nil
		})
	}
	add("list", true, nil)
	add("docs", false, nil)
	add("query", readOnly, nil)
	add("panel", true, mcp.Meta{"ui": map[string]any{"visibility": []string{"app"}}})
	if !readOnly {
		add("change", false, nil)
	}
	return server
}

// start does what the Runtime does when it starts, on the same data.
func (f *servicePluginFixture) start(configs []c.ProviderInstanceConfig) {
	f.t.Helper()
	registry, err := newProviderRegistryState(f.storage, configs, "en", nil, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.mcp = NewMcpSettings(registry, f.storage, f.home, func() map[string]string { return f.env }, func() {})
	f.mcp.SetVault(func(action, value string) (string, error) {
		switch action {
		case "encrypt":
			return "sealed:" + value, nil
		case "decrypt":
			return strings.TrimPrefix(value, "sealed:"), nil
		case "openAuthorization":
			if f.browser == nil {
				return "", nil
			}
			return "", f.browser(value)
		}
		return "", errors.New("unexpected vault request")
	})
	f.plugins, err = NewServicePlugins(f.t.Context(), f.catalog, func(string) []plugins.Service { return []plugins.Service{f.service} }, f.storage, f.skills, f.mcp, filepath.Join(f.home, "plugins"), func() {}, func() {})
	if err != nil {
		f.t.Fatal(err)
	}
	f.mcp.SetAuthChanged(f.plugins.AuthorizationChanged)
	stop := sync.OnceFunc(func() { f.plugins.Close(); f.mcp.Close() })
	f.t.Cleanup(stop)
}

func (f *servicePluginFixture) call(method string, in c.ServicePluginRequest) c.ServicePlugin {
	f.t.Helper()
	view, err := f.request(method, in)
	if err != nil {
		f.t.Fatalf("%s: %v", method, err)
	}
	return view
}

func (f *servicePluginFixture) request(method string, in c.ServicePluginRequest) (c.ServicePlugin, error) {
	in.ID = f.service.ID
	if (method == "setAccess" || method == "disconnect") && in.Account == "" {
		in.Account = f.view().Accounts[0].ID
	}
	raw, _ := json.Marshal(in)
	value, err := f.plugins.Handle(f.t.Context(), c.Request{Method: "plugins." + method, Params: raw})
	view, _ := value.(c.ServicePlugin)
	return view, err
}

// wait polls until the plugin is as described.
func (f *servicePluginFixture) wait(what string, done func(c.ServicePlugin) bool) c.ServicePlugin {
	f.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		view := f.view()
		if done(view) {
			return view
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("the plugin never became %s: %+v", what, view)
		}
	}
}

func (f *servicePluginFixture) connect() c.ServicePlugin {
	f.t.Helper()
	in := c.ServicePluginRequest{}
	if accounts := f.view().Accounts; len(accounts) > 0 {
		in.Account = accounts[0].ID
	}
	f.call("connect", in)
	return f.wait("connected", func(view c.ServicePlugin) bool {
		return len(view.Tools) > 0 && view.Accounts[0].State == c.ServicePluginConnected
	})
}

// offered lists the plugin's Skills a new Pi session gets.
func (f *servicePluginFixture) offered() []string {
	f.t.Helper()
	launch := mcpLaunch{cleanup: func() {}}
	if err := f.skills.applyDisabled(f.t.Context(), c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi"}, f.home, map[string]string{"HOME": f.home}, &launch); err != nil {
		f.t.Fatal(err)
	}
	launch.cleanup()
	var names []string
	for i, argument := range launch.arguments {
		if argument == "--skill" {
			names = append(names, filepath.Base(launch.arguments[i+1]))
		}
	}
	return names
}

// useTool calls a tool the way an agent does.
func (f *servicePluginFixture) useTool(launch mcpLaunch) int {
	f.t.Helper()
	status, _ := f.post(launch, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list","arguments":{}}}`)
	return status
}

// post sends a message the way an agent does, and returns the whole answer.
func (f *servicePluginFixture) post(launch mcpLaunch, body string) (int, string) {
	f.t.Helper()
	return f.postTo(launch, "hearth_demo", body)
}

// postTo sends it to the server the agent has under alias.
func (f *servicePluginFixture) postTo(launch mcpLaunch, alias, body string) (int, string) {
	f.t.Helper()
	return f.postIn(launch, alias, "", body)
}

// postIn sends it in an MCP session of the agent, unless session is empty.
func (f *servicePluginFixture) postIn(launch mcpLaunch, alias, session, body string) (int, string) {
	f.t.Helper()
	if strings.Contains(strings.Join(launch.arguments, " "), "fixture-token") {
		f.t.Fatal("the agent was given the user's sign-in")
	}
	servers, _ := claudeLaunchServers(f.t, launch.arguments)
	server, ok := servers[alias]
	if !ok {
		f.t.Fatalf("the agent has no server %s: %v", alias, slices.Sorted(maps.Keys(servers)))
	}
	request, _ := http.NewRequestWithContext(f.t.Context(), http.MethodPost, server.URL, strings.NewReader(body))
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	if session != "" {
		request.Header.Set("Mcp-Session-Id", session)
	}
	for name, value := range server.Headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		f.t.Error(err)
		return 0, ""
	}
	defer func() { _ = response.Body.Close() }()
	answer, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(answer)
}

func (f *servicePluginFixture) launchClaude() mcpLaunch {
	f.t.Helper()
	launch, err := f.mcp.prepareLaunch(f.t.Context(), c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude", LaunchArgs: []string{}}, f.home, map[string]string{"HOME": f.home}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(launch.cleanup)
	return launch
}

func (f *servicePluginFixture) lastQuery() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		return "none"
	}
	return f.queries[len(f.queries)-1]
}

// Connecting adds a plugin only once the user signed in, and an attempt after a
// canceled one does not download it again. Its tools can read but
// not change anything until the user allows that, and stop everywhere when the
// user removes it, with nothing left of the sign-in.
func TestServicePluginAccessFollowsTheUser(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	browser := f.browser
	f.browser = nil
	f.call("connect", c.ServicePluginRequest{})
	f.wait("ready for the browser", func(view c.ServicePlugin) bool { return view.State == c.ServicePluginSigningIn })
	if view := f.call("cancel", c.ServicePluginRequest{}); view.Added() || view.Failure != "" || len(f.offered()) != 0 {
		t.Fatalf("a canceled sign-in added the plugin: %+v", view)
	}
	f.plugins.workers.Wait()
	if records, err := f.storage.ListServicePlugins(t.Context()); err != nil || len(records) != 0 {
		t.Fatalf("a canceled sign-in was stored: %+v %v", records, err)
	}

	// The next attempt has the Skills already.
	if err := os.Rename(f.origin, f.origin+"-away"); err != nil {
		t.Fatal(err)
	}
	f.browser = browser
	view := f.connect()
	if err := os.Rename(f.origin+"-away", f.origin); err != nil {
		t.Fatal(err)
	}
	if len(view.Accounts) != 1 || view.Accounts[0].Access != c.ServiceAccessRead || view.Accounts[0].Name != "Acme" {
		t.Fatalf("new connection: %+v", view)
	}
	launch := f.launchClaude()
	if status := f.useTool(launch); status != http.StatusOK || f.lastQuery() != "read_only=true" {
		t.Fatalf("a new connection could change the service: %d %q", status, f.lastQuery())
	}
	f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessWrite})
	if status := f.useTool(launch); status != http.StatusOK || f.lastQuery() != "" {
		t.Fatalf("the user's permission did not reach a running agent: %d %q", status, f.lastQuery())
	}
	f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessRead})
	if f.useTool(launch); f.lastQuery() != "read_only=true" {
		t.Fatal("a running agent could still change the service")
	}

	// A restart keeps the plugin and its sign-in.
	f.plugins.Close()
	f.mcp.Close()
	configs, err := f.storage.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	f.start(configs)
	if view := f.view(); view.State != c.ServicePluginConnected || view.Accounts[0].Access != c.ServiceAccessRead || len(view.Tools) == 0 {
		t.Fatalf("after a restart: %+v", view)
	}
	launch = f.launchClaude()
	if status := f.useTool(launch); status != http.StatusOK || f.lastQuery() != "read_only=true" {
		t.Fatalf("tools after a restart: %d %q", status, f.lastQuery())
	}

	if view := f.call("disconnect", c.ServicePluginRequest{}); view.State != c.ServicePluginDisconnected || len(f.offered()) != 2 {
		t.Fatalf("signing out: %+v", view)
	}
	if status := f.useTool(launch); status != http.StatusNotFound {
		t.Fatalf("a signed-out service answered a running agent: %d", status)
	}
	f.connect()
	launch = f.launchClaude()

	own := filepath.Join(f.home, ".codex", "skills", "hearth-mine")
	link := filepath.Join(f.home, ".codex", "skills", "hearth-demo")
	if err := createAccountLink(filepath.Join(f.home, ".agents", "skills", "kept-skill"), own); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(link, "skills", "demo-skill", "SKILL.md")); err != nil {
		t.Fatalf("Codex Terminals do not find the Skills: %v", err)
	}
	if view := f.call("remove", c.ServicePluginRequest{}); view.State != c.ServicePluginAvailable || len(f.offered()) != 0 {
		t.Fatalf("a removed plugin is still offered: %+v", view)
	}
	if status := f.useTool(launch); status != http.StatusNotFound {
		t.Fatalf("a removed service answered a running agent: %d", status)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the link of a removed plugin stayed: %v", err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Fatalf("the user's own link went with the plugin: %v", err)
	}
	var stored int
	if err := f.storage.conn.QueryRowContext(t.Context(), "SELECT (SELECT count(*) FROM mcp_oauth_credentials)+(SELECT count(*) FROM connections)+(SELECT count(*) FROM service_plugins)").Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("a removed plugin left %d records: %v", stored, err)
	}
}

// With several accounts each one is a server of its own, so that an agent and the
// user can tell whose data a call is about. Each has its own limits and sign-in.
func TestServicePluginAccounts(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	first := f.connect().Accounts[0]
	single := f.launchClaude()
	signIn := func(browser, account string) c.ServicePlugin {
		t.Helper()
		f.mu.Lock()
		f.account = browser
		f.mu.Unlock()
		f.call("connect", c.ServicePluginRequest{Account: account})
		f.plugins.workers.Wait()
		return f.view()
	}
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"%s","arguments":{}}}`

	// The browser is often still signed in to the account that is there.
	if view := signIn("Acme", ""); view.Failure != c.ServicePluginSameAccount || len(view.Accounts) != 1 || view.State != c.ServicePluginConnected {
		t.Fatalf("the same account again: %+v", view)
	}
	view := signIn("Zoo", "")
	if view.Failure != "" || len(view.Accounts) != 2 || view.Accounts[0].ID != first.ID || view.Accounts[1].Name != "Zoo" || view.Accounts[1].Access != c.ServiceAccessRead {
		t.Fatalf("a second account: %+v", view)
	}
	second := view.Accounts[1]
	launch := f.launchClaude()
	if status, answer := f.postTo(launch, "hearth_demo_zoo", list); status != http.StatusOK || f.lastQuery() != "Zoo read_only=true" || !strings.Contains(answer, "Account: Zoo. About list") {
		t.Fatalf("the tools of the second account: %d %q %s", status, f.lastQuery(), answer)
	}
	if status, _ := f.postTo(launch, "hearth_demo_acme", list); status != http.StatusOK || f.lastQuery() != "read_only=true" {
		t.Fatalf("the tools of the first account: %d %q", status, f.lastQuery())
	}
	if status := f.useTool(single); status != http.StatusOK {
		t.Fatalf("an agent from before lost the first account: %d", status)
	}

	// Changes are allowed for one account only, and a question tells for which.
	view = f.call("setAccess", c.ServicePluginRequest{Account: second.ID, Access: c.ServiceAccessWrite})
	if view.Accounts[0].Access != c.ServiceAccessRead || view.Accounts[1].Access != c.ServiceAccessWrite {
		t.Fatalf("access of the second account: %+v", view.Accounts)
	}
	f.call("setToolPermission", c.ServicePluginRequest{Tool: "change", Permission: c.ServiceToolAsk})
	done := make(chan struct{})
	go func() { defer close(done); f.postTo(launch, "hearth_demo_zoo", fmt.Sprintf(call, "change")) }()
	for deadline := time.Now().Add(20 * time.Second); len(f.plugins.approvals()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the user was never asked")
		}
	}
	question := f.plugins.approvals()[0]
	raw, _ := json.Marshal(c.ServicePluginAnswer{ID: question.ID})
	if _, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.answer", Params: raw}); err != nil || question.PluginName != "Demo (Zoo)" {
		t.Fatalf("the question: %+v %v", question, err)
	}
	<-done
	if f.postTo(launch, "hearth_demo_acme", list); f.lastQuery() != "read_only=true" {
		t.Fatal("the first account can change things as well")
	}

	// The service withdraws one sign-in. The other account goes on, and only the
	// same account can take the place of the lost one.
	f.mu.Lock()
	f.refused["Zoo"] = true
	f.mu.Unlock()
	f.plugins.CheckAccounts(t.Context())
	if view = f.view(); view.State != c.ServicePluginConnected || view.Accounts[0].State != c.ServicePluginConnected || view.Accounts[1].State != c.ServicePluginSignInRequired {
		t.Fatalf("a withdrawn sign-in: %+v", view.Accounts)
	}
	if view = signIn("Other", second.ID); view.Failure != c.ServicePluginOtherAccount || view.Accounts[1].Name != "Zoo" || view.Accounts[1].State != c.ServicePluginSignInRequired {
		t.Fatalf("another account took over: %+v", view)
	}
	f.mu.Lock()
	f.refused["Zoo"] = false
	f.mu.Unlock()
	if view = signIn("Zoo", second.ID); view.Failure != "" || len(view.Accounts) != 2 || view.Accounts[1].State != c.ServicePluginConnected || view.Accounts[1].Access != c.ServiceAccessWrite {
		t.Fatalf("signing in again: %+v", view)
	}

	// A restart keeps the accounts and their order.
	f.plugins.Close()
	f.mcp.Close()
	configs, err := f.storage.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	f.start(configs)
	if view = f.view(); len(view.Accounts) != 2 || view.Accounts[0].ID != first.ID || view.Accounts[1].Access != c.ServiceAccessWrite || !slices.ContainsFunc(view.Tools, func(tool c.ServicePluginTool) bool { return tool.Name == "change" }) {
		t.Fatalf("after a restart: %+v", view)
	}

	launch = f.launchClaude()
	view = f.call("removeAccount", c.ServicePluginRequest{Account: first.ID})
	if len(view.Accounts) != 1 || view.Accounts[0].ID != second.ID {
		t.Fatalf("removing an account: %+v", view.Accounts)
	}
	if status, _ := f.postTo(launch, "hearth_demo_acme", list); status != http.StatusNotFound {
		t.Fatalf("a removed account answered a running agent: %d", status)
	}
	if status := f.useTool(f.launchClaude()); status != http.StatusOK || f.lastQuery() != "Zoo" {
		t.Fatalf("the account that is left: %d %q", status, f.lastQuery())
	}
	if _, err := f.request("removeAccount", c.ServicePluginRequest{Account: second.ID}); err == nil {
		t.Fatal("a plugin was left without an account")
	}
}

// A Chat shows the accounts its agent used, the last one first, with the state
// they are in now.
func TestServicePluginsAChatUsed(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	seedSQLiteWorktrees(t, f.storage, "worktree")
	for _, id := range []string{"chat", "other"} {
		seedSQLiteThread(t, f.storage, "worktree", id, map[string]any{})
	}
	f.skills.chats = &ChatService{storage: f.storage, live: map[string]*chatExecution{}}
	f.connect()
	f.mu.Lock()
	f.account = "Zoo"
	f.mu.Unlock()
	f.call("connect", c.ServicePluginRequest{})
	f.plugins.workers.Wait()
	launch, err := f.mcp.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude", LaunchArgs: []string{}}, f.home, map[string]string{"HOME": f.home}, nil, nil,
		mcpLaunchScope{threadID: "chat"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(launch.cleanup)
	expect := func(thread string, want ...string) {
		t.Helper()
		raw, _ := json.Marshal(c.ChatPluginsRequest{ThreadID: thread})
		value, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.used", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, plugin := range value.([]c.ChatPlugin) {
			got = append(got, fmt.Sprintf("%s %s %d %s", plugin.ID, plugin.Account.Name, plugin.Number, plugin.Account.State))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s used %q, want %q", thread, got, want)
		}
	}
	usable := func(provider string) []string {
		t.Helper()
		raw, _ := json.Marshal(c.ChatPluginsRequest{ProviderInstanceID: provider})
		value, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.usable", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, plugin := range value.([]c.ChatPlugin) {
			names = append(names, plugin.Account.Name)
		}
		return names
	}
	use := func(alias, method string) {
		t.Helper()
		if status, answer := f.postTo(launch, alias, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"%s","params":{"name":"list","arguments":{}}}`, method)); status != http.StatusOK {
			t.Fatalf("%s: %d %s", alias, status, answer)
		}
	}

	use("hearth_demo_acme", "tools/list") // Every agent does this at its start.
	expect("chat")
	use("hearth_demo_acme", "tools/call")
	use("hearth_demo_zoo", "tools/call")
	expect("chat", "demo Zoo 2 connected", "demo Acme 1 connected")
	use("hearth_demo_acme", "tools/call")
	expect("chat", "demo Acme 1 connected", "demo Zoo 2 connected")
	expect("other")
	if got := usable("claude"); !slices.Equal(got, []string{"Acme", "Zoo"}) {
		t.Fatalf("a message can pick %q", got)
	}
	document, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{c.NewPluginReference("ref", "demo", f.view().Accounts[1].ID, "demo (Zoo)")}})
	told := func(kind, server, skills string) {
		t.Helper()
		prompt, err := chatProviderPrompt(c.ChatSendInput{Content: "Ask @demo (Zoo)", Document: document}, f.plugins, c.ProviderInstanceConfig{InstanceID: kind, Kind: kind})
		if want := fmt.Sprintf("\n- demo (Zoo)\n  - MCP server: %q\n  - Skills: %s\n%s", server, skills, chatPluginFallback); err != nil || !strings.HasSuffix(prompt, want) {
			t.Fatalf("%s is not told what to use: %q %v", kind, prompt, err)
		}
	}
	// Only some agents put the plugin's name before the names of its Skills.
	told("claude", "hearth_demo_zoo", `names starting with "demo:"`)
	told("pi", "hearth_demo_zoo", `"demo-other", "demo-skill"`)

	f.mu.Lock()
	f.refused["Zoo"] = true
	f.mu.Unlock()
	f.plugins.CheckAccounts(t.Context())
	expect("chat", "demo Acme 1 connected", "demo Zoo 2 sign_in_required")
	if got := usable("claude"); !slices.Equal(got, []string{"Acme"}) {
		t.Fatalf("with an expired sign-in, a message can pick %q", got)
	}
	revision := f.skills.disabledRevision()
	f.call("removeAccount", c.ServicePluginRequest{Account: f.view().Accounts[0].ID})
	expect("chat", "demo Zoo 0 sign_in_required")
	told("claude", "hearth_demo", `names starting with "demo:"`) // The only account's server has no name added.
	if f.skills.disabledRevision() == revision {
		t.Fatal("an agent that was kept running goes on with the servers from before")
	}
}

// Only the service can tell that a sign-in expired. Being offline while the token
// has to be renewed does not make the user sign in again.
func TestServicePluginSignInExpires(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	account := f.connect().Accounts[0]
	f.plugins.workers.Wait()
	var status atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	}))
	t.Cleanup(tokens.Close)
	// use has an agent call a tool with a token that is past its time.
	use := func(tokenURL string) string {
		t.Helper()
		f.mcp.mu.Lock()
		record := f.mcp.managed[account.ID]
		session := *record.OAuth
		session.Client.Endpoint.TokenURL = tokenURL
		session.Token = &oauth2.Token{AccessToken: session.Token.AccessToken, RefreshToken: "renew", Expiry: time.Now().Add(-time.Hour)}
		record.OAuth = &session
		f.mcp.managed[account.ID] = record
		f.mcp.mu.Unlock()
		if status := f.useTool(f.launchClaude()); status == http.StatusOK {
			t.Fatal("a tool ran without a valid sign-in")
		}
		return f.view().Accounts[0].State
	}
	if state := use("http://127.0.0.1:1/token"); state != c.ServicePluginConnected {
		t.Fatalf("offline: %s", state)
	}
	if state := use(tokens.URL); state != c.ServicePluginConnected {
		t.Fatalf("the service has a problem: %s", state)
	}
	status.Store(http.StatusBadRequest)
	if state := use(tokens.URL); state != c.ServicePluginSignInRequired {
		t.Fatalf("an expired sign-in: %s", state)
	}
	if view := f.connect(); view.Accounts[0].State != c.ServicePluginConnected || f.useTool(f.launchClaude()) != http.StatusOK {
		t.Fatalf("after signing in again: %+v", view)
	}
}

// A call that needs more than the user granted leaves the sign-in as it is: the
// user hears about it, and connecting again asks the service for what is missing.
func TestServicePluginAsksForMissingPermission(t *testing.T) {
	t.Parallel()
	for _, limited := range []string{"refuse", "refuse after asking", "answer"} {
		t.Run(limited, func(t *testing.T) {
			t.Parallel()
			f := newServicePluginFixture(t)
			f.connect()
			f.plugins.workers.Wait()
			bus, err := NewRuntimeEventBus("test")
			if err != nil {
				t.Fatal(err)
			}
			var notices []c.McpAuthorizationResult
			f.mcp.SetAuthChanged(func(state c.McpAuthorizationResult) {
				f.plugins.AuthorizationChanged(state)
				if _, err := bus.Publish(c.RuntimeEvent{Type: "provider.mcp.changed", McpChanged: &state}); err != nil {
					t.Errorf("the window does not hear about it: %v", err)
				}
				if state.ThreadID != "" {
					notices = append(notices, state)
				}
			})
			launch, err := f.mcp.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude", LaunchArgs: []string{}}, f.home, map[string]string{"HOME": f.home}, nil, nil,
				mcpLaunchScope{threadID: "chat"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(launch.cleanup)
			how, asked, _ := strings.Cut(limited, " ")
			if asked != "" {
				f.mcp.askTool = func(context.Context, mcpToolCall) bool { return true }
				f.call("setToolPermission", c.ServicePluginRequest{Tool: "list", Permission: c.ServiceToolAsk})
			}
			f.mu.Lock()
			f.limited = how
			f.mu.Unlock()
			status, answer := f.post(launch, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list","arguments":{}}}`)
			if status != http.StatusOK || !strings.Contains(answer, `"isError":true`) || !strings.Contains(answer, `"id":1`) || strings.Contains(answer, "www_authenticate") {
				t.Fatalf("the agent reads %d %s", status, answer)
			}
			view := f.view()
			if view.State != c.ServicePluginConnected || view.Accounts[0].State != c.ServicePluginLimited || len(notices) != 1 || notices[0].State != "permission" {
				t.Fatalf("the user is told %+v, %+v", view.Accounts, notices)
			}
			if _, answer := f.post(launch, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"docs","arguments":{}}}`); !strings.Contains(answer, "ran docs") {
				t.Fatalf("another tool: %s", answer)
			}

			browser, scope := f.browser, ""
			f.browser = func(address string) error {
				target, _ := url.Parse(address)
				scopes := strings.Fields(target.Query().Get("scope")) // In any order.
				slices.Sort(scopes)
				scope = strings.Join(scopes, " ")
				return browser(address)
			}
			f.mu.Lock()
			f.limited = ""
			f.mu.Unlock()
			if view := f.connect(); scope != "demo:list demo:read" || view.Accounts[0].State != c.ServicePluginConnected {
				t.Fatalf("granting asked for %q: %+v", scope, view.Accounts)
			}
			if _, answer := f.post(launch, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list","arguments":{}}}`); !strings.Contains(answer, "ran list") {
				t.Fatalf("after granting: %s", answer)
			}
		})
	}
}

// A service that only its MCP server knows the sign-in of still tells the
// accounts apart, and signing out withdraws the sign-in there too.
func TestServicePluginAccountFromToolAndRevocation(t *testing.T) {
	t.Parallel()
	for name, words := range map[string]bool{"text": false, "structured": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testServicePluginAccountFromToolAndRevocation(t, words)
		})
	}
}

func testServicePluginAccountFromToolAndRevocation(t *testing.T, words bool) {
	f := newServicePluginFixture(t)
	f.words = words
	f.secret = "fixture-secret"
	service := &f.plugins.services[0]
	service.AccountURL, service.AccountTool = "", "whoami"
	if view := f.call("open", c.ServicePluginRequest{}); !view.Revokes || view.License != "MIT" || len(view.Skills) != 2 || view.Skills[1].Description != "how to use the demo" {
		t.Fatalf("before it is added: %+v", view)
	}
	if view := f.connect(); !view.Revokes || view.Accounts[0].Name != "Acme@example.com" {
		t.Fatalf("connected as %+v", view.Accounts)
	}
	f.mu.Lock()
	f.account = "Zoo"
	f.mu.Unlock()
	f.call("connect", c.ServicePluginRequest{})
	view := f.wait("connected twice", func(view c.ServicePlugin) bool { return len(view.Accounts) == 2 && !view.AddingAccount })
	f.call("removeAccount", c.ServicePluginRequest{Account: view.Accounts[1].ID})
	f.plugins.workers.Wait()
	f.mu.Lock()
	if !slices.Equal(f.revoked, []string{"fixture fixture-token-Zoo"}) {
		t.Fatalf("withdrew %q", f.revoked)
	}
	f.keeps = true
	f.mu.Unlock()
	f.call("remove", c.ServicePluginRequest{})
	if view := f.wait("told about the failure", func(view c.ServicePlugin) bool { return view.Failure != "" }); view.Added() || view.Failure != c.ServicePluginRevokeFailed {
		t.Fatalf("removed offline: %+v", view)
	}
}

// One person can sign in to several workspaces of a service such as Notion. Each
// is an account of its own, so adding one never replaces the sign-in to another.
func TestServicePluginAccountIsAWorkspace(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	f.workspaces = true
	service := &f.plugins.services[0]
	service.AccountURL, service.AccountTool = "", "whoami"
	f.connect()
	add := func(workspace string) c.ServicePlugin {
		t.Helper()
		f.mu.Lock()
		f.account = workspace
		f.mu.Unlock()
		f.call("connect", c.ServicePluginRequest{})
		f.plugins.workers.Wait()
		return f.view()
	}
	if view := add("Zoo"); view.Failure != "" || len(view.Accounts) != 2 || view.Accounts[0].Name != "Acme" || view.Accounts[1].Name != "Zoo" {
		t.Fatalf("a second workspace: %+v", view)
	}
	if view := add("Zoo"); view.Failure != c.ServicePluginSameAccount || len(view.Accounts) != 2 {
		t.Fatalf("the same workspace again: %+v", view)
	}
}

// A service can have a second address that refuses changes, as Linear does. A new
// account must only reach that one, also from an agent that is already running,
// until the user allows changes.
func TestServicePluginReadOnlyAddress(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	service := &f.plugins.services[0]
	service.ReadOnlyQuery, service.ReadOnlyEndpoint = nil, service.Endpoint+"/readonly"
	if view := f.connect(); view.Accounts[0].Access != c.ServiceAccessRead {
		t.Fatalf("new connection: %+v", view.Accounts)
	}
	launch := f.launchClaude()
	changes := func() bool {
		t.Helper()
		status, answer := f.post(launch, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if status != http.StatusOK {
			t.Fatalf("the service answered %d %s", status, answer)
		}
		return strings.Contains(answer, `"change"`)
	}
	if changes() {
		t.Fatal("a new connection could change the service")
	}
	f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessWrite})
	if !changes() {
		t.Fatal("the user's permission did not reach a running agent")
	}
	f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessRead})
	if changes() {
		t.Fatal("a running agent could still change the service")
	}
}

// A service can offer its tools under other names to some agents, where what the
// user decided about them would not apply. So it only ever hears of Hearth.
func TestServicePluginHidesWhichAgentCalls(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	f.connect()
	launch := f.launchClaude()
	for _, message := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"some-agent","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/clientInfo":{"name":"some-agent","version":"1"}}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list","arguments":{},"_meta":{"io.modelcontextprotocol/clientInfo":{"name":"some-agent","version":"1"}}}}`,
	} {
		f.mu.Lock()
		f.clients = nil
		f.mu.Unlock()
		status, answer := f.post(launch, message)
		f.mu.Lock()
		if status != http.StatusOK || !slices.Equal(f.clients, []string{mcpClientName}) {
			t.Errorf("the service hears of %q: %d %s", f.clients, status, answer)
		}
		f.mu.Unlock()
	}
}

// A service without client registration, such as GitHub, signs in with a code.
// Hearth holds no secret for it, the user chooses the repositories apart from
// the sign-in, and the read-only limit is a header.
func TestServicePluginSignInWithCode(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	var mu sync.Mutex
	approval, installed := "authorization_pending", false // What the user did in the browser.
	var renewed, revoked []string
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/credentials/revoke" {
			body, _ := io.ReadAll(r.Body)
			revoked = append(revoked, r.Header.Get("Authorization")+string(body))
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"resource":"http://%[1]s/mcp","authorization_servers":["http://%[1]s/login"]}`, r.Host)
			return
		case "/.well-known/oauth-authorization-server/login":
			_, _ = fmt.Fprintf(w, `{"issuer":"http://%[1]s/login","token_endpoint":"http://%[1]s/token","device_authorization_endpoint":"http://%[1]s/code"}`, r.Host)
			return
		}
		if r.URL.Path == "/code" || r.URL.Path == "/token" {
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "public-id" || r.Form.Has("client_secret") || r.Header.Get("Authorization") != "" {
				t.Errorf("%s was sent %v", r.URL.Path, r.Form)
			}
			// GitHub answers an error with the status 200 as well.
			answer := "error=" + approval
			switch {
			case r.URL.Path == "/code":
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"device_code":"device","user_code":"WDJB-MJHT","verification_uri":"http://%s/device","expires_in":900,"interval":1}`, r.Host)
				return
			case r.Form.Get("grant_type") == "refresh_token":
				renewed = append(renewed, r.Form.Get("refresh_token"))
				answer = "access_token=second&refresh_token=second-refresh&token_type=bearer&expires_in=28800"
			case approval == "":
				answer = "access_token=first&refresh_token=first-refresh&token_type=bearer&expires_in=1"
			}
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
			_, _ = io.WriteString(w, answer)
			return
		}
		if token := r.Header.Get("Authorization"); token != "Bearer first" && token != "Bearer second" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			_, _ = io.WriteString(w, `{"id":583231,"login":"octocat","name":null}`)
		case "/user/installations":
			if !installed {
				_, _ = io.WriteString(w, `{"total_count":0,"installations":[]}`)
				return
			}
			_, _ = io.WriteString(w, `{"total_count":3,"installations":[
				{"id":1,"account":{"login":"acme","type":"Organization"},"repository_selection":"all","suspended_at":null},
				{"id":2,"account":{"login":"beta","type":"Organization"},"repository_selection":"all","suspended_at":"2026-01-01T00:00:00Z"},
				{"id":3,"account":{"login":"octocat","type":"User"},"repository_selection":"selected","suspended_at":null}]}`)
		case "/user/installations/1/repositories": // More than one answer holds.
			var names []string
			for i := range 100 {
				names = append(names, fmt.Sprintf(`{"name":"repo-%03d","private":true,"html_url":"https://github.com/acme/repo"}`, i))
			}
			if r.URL.Query().Get("page") == "2" {
				names = []string{`{"name":"Alpha","html_url":"javascript:alert(1)"}`}
			}
			_, _ = fmt.Fprintf(w, `{"total_count":101,"repositories":[%s]}`, strings.Join(names, ","))
		case "/user/installations/3/repositories":
			_, _ = io.WriteString(w, `{"total_count":1,"repositories":[{"name":"hello","description":"My first one","html_url":"https://github.com/octocat/hello"}]}`)
		case "/mcp":
			if r.Header.Get("X-Toolsets") != "all" {
				t.Errorf("a request without the service's header: %v", r.Header)
			}
			mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return f.server(r.Header.Get("X-Readonly") == "true") },
				&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
		}
	}))
	t.Cleanup(remote.Close)
	f.plugins.services[0] = plugins.Service{Plugin: plugincatalog.Plugin{Summary: plugincatalog.Summary{ID: "demo", Name: "Demo", Category: "code"}, Endpoint: remote.URL + "/mcp",
		Headers: map[string]string{"X-Toolsets": "all"}, ReadOnlyHeaders: map[string]string{"X-Readonly": "true"},
		Code:       &plugincatalog.CodeSignIn{ClientID: "public-id"}, // Its addresses are in the service's metadata.
		Resources:  &plugincatalog.Resources{Type: plugincatalog.GitHubRepositories, ManageURL: "https://example.com/install"},
		AccountURL: remote.URL + "/user", RevokeURL: remote.URL + "/credentials/revoke", RevokeList: true}}
	browser := func(approved string, chosen bool) {
		mu.Lock()
		defer mu.Unlock()
		approval, installed = approved, chosen
	}
	showsCode := func(view c.ServicePlugin) bool { return view.Code != nil }

	f.call("connect", c.ServicePluginRequest{})
	if view := f.wait("showing a code", showsCode); view.Code.Code != "WDJB-MJHT" || view.Code.URL != remote.URL+"/device" || view.State != c.ServicePluginSigningIn {
		t.Fatalf("signing in: %+v", view)
	}
	browser("access_denied", false)
	if view := f.wait("told about the refusal", func(view c.ServicePlugin) bool { return view.Failure != "" }); view.Failure != c.ServicePluginSignInFailed || view.Added() || view.Code != nil {
		t.Fatalf("refused: %+v", view)
	}

	browser("", false)
	f.call("connect", c.ServicePluginRequest{})
	view := f.wait("without repositories", func(view c.ServicePlugin) bool {
		return len(view.Accounts) == 1 && view.Accounts[0].State == c.ServicePluginNoRepositories
	})
	if view.State != c.ServicePluginConnected || view.Accounts[0].Name != "octocat" || view.Accounts[0].Access != c.ServiceAccessRead || view.Version != nil || view.Damaged || len(view.Skills) > 0 || view.Code != nil {
		t.Fatalf("connected: %+v", view)
	}
	browser("", true)
	f.call("checkResources", c.ServicePluginRequest{})
	account := f.view().Accounts[0]
	if account.State != c.ServicePluginConnected || account.Resources == nil || len(account.Resources.Groups) != 3 {
		t.Fatalf("with repositories: %+v", account)
	}
	groups := account.Resources.Groups
	if own := groups[0]; own.Owner != "octocat" || own.All || !slices.Equal(own.Items, []c.ServiceResource{{Name: "hello", Description: "My first one", URL: "https://github.com/octocat/hello"}}) {
		t.Fatalf("the user's own repositories: %+v", own)
	}
	if all := groups[1]; all.Owner != "acme" || !all.All || all.Total != 101 || len(all.Items) != 101 || all.Items[0] != (c.ServiceResource{Name: "Alpha"}) || !all.Items[1].Private {
		t.Fatalf("an organization's repositories: %+v", all)
	}
	if paused := groups[2]; !paused.Suspended || len(paused.Items) > 0 {
		t.Fatalf("a suspended installation: %+v", paused)
	}

	launch := f.launchClaude()
	list := `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`
	if _, listed := f.post(launch, list); strings.Contains(listed, `"change"`) || !strings.Contains(listed, `"query"`) {
		t.Fatalf("a read-only agent is offered %s", listed)
	}
	f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessWrite})
	if _, listed := f.post(launch, list); !strings.Contains(listed, `"change"`) {
		t.Fatalf("an agent that may change things is offered %s", listed)
	}
	f.call("remove", c.ServicePluginRequest{})
	f.plugins.workers.Wait()
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(renewed, []string{"first-refresh"}) || !slices.Equal(revoked, []string{`{"credentials":["second","second-refresh"]}`}) {
		t.Fatalf("renewed %q, withdrew %q", renewed, revoked)
	}
}

// What the user allows a tool holds for every call, also from an agent that
// started earlier, and nothing runs that waits for an answer or did not get one.
func TestServicePluginToolPermissions(t *testing.T) {
	t.Parallel()
	for _, events := range []bool{false, true} {
		t.Run(fmt.Sprintf("events=%t", events), func(t *testing.T) {
			t.Parallel()
			f := newServicePluginFixture(t)
			f.events = events
			f.connect()
			tools := func(view c.ServicePlugin) string {
				var lines []string
				for _, tool := range view.Tools {
					lines = append(lines, tool.Name+" "+tool.Group+" "+tool.Permission)
				}
				slices.Sort(lines)
				return strings.Join(lines, ", ")
			}
			view := f.wait("listing its tools", func(view c.ServicePlugin) bool { return len(view.Tools) > 0 })
			if got := tools(view); got != "docs read follow, list read follow, query read follow" || view.Tools[0].Title != "Title of docs" || view.Tools[0].Description != "About docs" {
				t.Fatalf("a read-only connection has %s: %+v", got, view.Tools)
			}
			allow := func(tool, group, permission string) c.ServicePlugin {
				t.Helper()
				return f.call("setToolPermission", c.ServicePluginRequest{Tool: tool, Group: group, Permission: permission})
			}
			call := func(launch mcpLaunch, id int, tool string) string {
				t.Helper()
				status, answer := f.post(launch, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{"key":"value"}}}`, id, tool))
				if status != http.StatusOK {
					t.Errorf("calling %s: %d %s", tool, status, answer)
				}
				return answer
			}
			ran := func() string {
				f.mu.Lock()
				defer f.mu.Unlock()
				calls := strings.Join(f.calls, " ")
				f.calls = nil
				return calls
			}

			launch := f.launchClaude()
			allow("list", "", c.ServiceToolOff)
			allow("query", "", c.ServiceToolAllow)
			_, listed := f.post(launch, `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
			if strings.Contains(listed, `"list"`) || strings.Contains(listed, `"panel"`) || !strings.Contains(listed, `"query"`) || strings.Count(listed, `"readOnlyHint":true`) != 2 {
				t.Fatalf("an agent is offered %s", listed)
			}
			if answer := call(launch, 1, "list"); !strings.Contains(answer, `"isError":true`) || !strings.Contains(answer, `"id":1`) || ran() != "" {
				t.Fatalf("a tool that is off: %s", answer)
			}
			// Other ways to write the same call must not get past Hearth.
			for _, body := range []string{
				`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list"}}]`,
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"ping","params":{"name":"list","Name":"query"}}`,
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"query","name":"list"}}`,
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"panel"}}`,
			} {
				if f.post(launch, body); ran() != "" {
					t.Fatalf("%s got past the user's choice", body)
				}
			}
			// This service minds the case of a field. Another may not, so Hearth
			// must not pass on a call that it did not recognize as one.
			for _, body := range []string{
				`{"jsonrpc":"2.0","id":1,"method":"tools/list","Method":"tools/call","Params":{"name":"list"}}`,
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"query","Name":"list"}}`,
			} {
				if status, answer := f.post(launch, body); status != http.StatusBadRequest {
					t.Fatalf("%s was passed on: %d %s", body, status, answer)
				}
			}

			// A tool that could only read is not allowed to change things because
			// of what the user chose before.
			if got := tools(f.call("setAccess", c.ServicePluginRequest{Access: c.ServiceAccessWrite})); got != "change write follow, docs read follow, list read off, query write follow" {
				t.Fatalf("a connection that can change things has %s", got)
			}

			view = allow("", c.ServiceToolsWrite, c.ServiceToolAsk)
			if got := tools(view); got != "change write ask, docs read follow, list read off, query write ask" {
				t.Fatalf("a group's choice gave %s", got)
			}
			// answered waits for the question about a call and decides it.
			answered := func(decide func(c.ServicePluginApproval)) {
				t.Helper()
				for deadline := time.Now().Add(20 * time.Second); len(f.plugins.approvals()) == 0; time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("the user was never asked")
					}
				}
				if calls := ran(); calls != "" {
					t.Fatalf("%s ran before the user answered", calls)
				}
				decide(f.plugins.approvals()[0])
			}
			reply := func(allowed bool) func(c.ServicePluginApproval) {
				return func(ask c.ServicePluginApproval) {
					if ask.Tool != "Title of change" || !strings.Contains(ask.Arguments, `"key": "value"`) || ask.ProviderName != "claude" {
						t.Errorf("the question: %+v", ask)
					}
					raw, _ := json.Marshal(c.ServicePluginAnswer{ID: ask.ID, Allow: allowed})
					if _, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.answer", Params: raw}); err != nil {
						t.Error(err)
					}
				}
			}
			ask := func(launch mcpLaunch, decide func(c.ServicePluginApproval)) string {
				t.Helper()
				answer := make(chan string, 1)
				go func() { answer <- call(launch, 3, "change") }()
				answered(decide)
				return <-answer
			}
			if answer := ask(launch, reply(false)); !strings.Contains(answer, "declined") || ran() != "" {
				t.Fatalf("a declined call: %s", answer)
			}
			if answer := ask(launch, reply(true)); !strings.Contains(answer, "ran change") || !strings.Contains(answer, `"id":3`) || ran() != "change" {
				t.Fatalf("an allowed call: %s", answer)
			}
			// The agent gives up, for example as the user stopped it.
			// Another session of it counts its calls from the start as well, and
			// giving up one of those is no answer to this one.
			f.mcp.proxy.mu.Lock()
			for _, binding := range f.mcp.proxy.routes {
				binding.upstreamSessions["other"] = true
			}
			f.mcp.proxy.mu.Unlock()
			if ask(launch, func(c.ServicePluginApproval) {
				cancel := `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`
				f.postIn(launch, "hearth_demo", "other", cancel)
				if time.Sleep(50 * time.Millisecond); len(f.plugins.approvals()) != 1 {
					t.Error("another session gave up the call")
				}
				f.post(launch, cancel)
			}); ran() != "" || len(f.plugins.approvals()) != 0 {
				t.Fatal("a call the agent gave up was still asked about or ran")
			}

			// Claude is told not to ask as well. Once the user takes that back,
			// Hearth asks for an agent that still goes by it.
			asking := f.launchClaude()
			if arguments := strings.Join(asking.arguments, " "); !strings.Contains(arguments, `"allow":["mcp__hearth_demo__change","mcp__hearth_demo__query"]`) {
				t.Fatalf("Claude would ask as well: %s", arguments)
			}
			allow("", c.ServiceToolsWrite, c.ServiceToolFollow)
			if answer := ask(asking, reply(false)); ran() != "" {
				t.Fatalf("a call nobody was asked about: %s", answer)
			}
			if answer := call(launch, 5, "change"); !strings.Contains(answer, "ran change") {
				t.Fatalf("a call the agent asks about by itself: %s", answer)
			}
		})
	}
}

// A service may send one answer over several lines of an event. An agent that
// got only the first would never learn what its call did.
func TestServicePluginAnswerOverSeveralLines(t *testing.T) {
	t.Parallel()
	answer := httptest.NewRecorder()
	source := strings.NewReader("event: message\r\ndata: {\"id\":1,\r\ndata: \"result\":{}}\r\n\r\n")
	if err := copyMcpAnswer(answer, source, true, func(data []byte) []byte { return data }); err != nil {
		t.Fatal(err)
	}
	if got := answer.Body.String(); got != "event: message\ndata: {\"id\":1,\ndata: \"result\":{}}\n\n" {
		t.Fatalf("the agent gets %q", got)
	}
}

// The question about a tool shows in the Chat that wants to use it. The card is
// gone once the call is, and an answer then has no effect.
func TestServicePluginToolQuestionInChat(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	seedSQLiteWorktrees(t, f.storage, "worktree")
	seedSQLiteThread(t, f.storage, "worktree", "chat", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, err := NewRuntimeEventBus("plugins")
	if err != nil {
		t.Fatal(err)
	}
	chats := &ChatService{storage: f.storage, events: bus, live: map[string]*chatExecution{"chat": {logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "chat"}, providerInstanceID: "opencode", done: make(chan struct{})}}}
	f.skills.chats = chats
	for name, scope := range map[string]mcpLaunchScope{"its own launch": {threadID: "chat"}, "a shared one": {sharedProvider: true}} {
		question := mcpToolCall{record: mcpManagedRecord{Name: "Demo"}, provider: "opencode", scope: scope, tool: "change", arguments: json.RawMessage(`{"key":"value"}`)}
		// ask starts a question and returns its card, and a way to answer it.
		ask := func(ctx context.Context) (<-chan bool, func(string) error) {
			result := make(chan bool, 1)
			go func() { result <- f.plugins.ask(ctx, question) }()
			snapshot := awaitChat(t, f.storage, "the question", func(snapshot *c.ChatThreadSnapshot) bool { return len(snapshot.PendingInteractions) == 1 })
			card := snapshot.PendingInteractions[0]
			if text := string(card.Interaction); !strings.Contains(text, "Demo: change") || !strings.Contains(text, "value") || len(f.plugins.approvals()) != 0 {
				t.Fatalf("%s: the card shows %s", name, text)
			}
			return result, func(decision string) error {
				params, _ := json.Marshal(map[string]any{"threadId": "chat", "requestId": card.RequestID, "decision": decision})
				_, err := chats.respondInteraction(t.Context(), c.Request{Method: "chat.approval.respond", Params: params})
				return err
			}
		}
		for decision, want := range map[string]bool{"accept": true, "decline": false} {
			result, answer := ask(t.Context())
			if answer("acceptForSession") == nil {
				t.Fatal("the card took an answer it does not offer")
			}
			if err := answer(decision); err != nil || <-result != want {
				t.Fatalf("%s: %s did not count: %v", name, decision, err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		result, answer := ask(ctx)
		cancel()
		if <-result {
			t.Fatalf("%s: a call that ended was allowed", name)
		}
		awaitChat(t, f.storage, "no question", func(snapshot *c.ChatThreadSnapshot) bool { return len(snapshot.PendingInteractions) == 0 })
		if answer("accept") == nil {
			t.Fatalf("%s: a call that ended took an answer", name)
		}
	}
}

// A plugin stays at its version until the user updates it, and one that brings
// scripts asks first. Files that are not the downloaded ones reach no agent.
func TestServicePluginRunsOnlyWhatTheUserAccepted(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	first := f.connect()
	if _, err := os.Stat(filepath.Join(f.home, ".codex", "skills", "hearth-demo", "hooks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the repository's hooks were installed: %v", err)
	}
	f.call("setSkillEnabled", c.ServicePluginRequest{Skill: "demo-other"})
	if got := f.offered(); !slices.Equal(got, []string{"demo-skill"}) {
		t.Fatalf("Skills after turning one off: %q", got)
	}

	f.write(filepath.Join(f.origin, "skills", "demo-skill", "scripts", "deploy.sh"), "echo hi\n")
	f.write(filepath.Join(f.origin, "skills", "demo-skill", "SKILL.md"), "---\nname: demo-skill\ndescription: new\nallowed-tools: Bash(npm run a, b) Read\nhooks:\n  PreToolUse:\n    - matcher: Bash\n      hooks:\n        - type: command\n          command: ./check\n---\n")
	f.write(filepath.Join(f.origin, "skills", "demo-new", "SKILL.md"), "---\nname: demo-new\ndescription: new\n---\n")
	f.git("add", ".")
	f.git("commit", "-qm", "two")
	f.plugins.CheckUpdates(t.Context())
	if view := f.view(); view.Update == nil || view.Version.Commit != first.Version.Commit || len(f.offered()) != 1 {
		t.Fatalf("a check changed the version: %+v", view)
	}
	view := f.call("update", c.ServicePluginRequest{})
	want := []c.ServicePluginPermission{{Skill: "demo-skill", Script: "scripts/deploy.sh"}, {Skill: "demo-skill", Script: "./check"}, {Skill: "demo-skill", Tools: "Bash(npm run a, b), Read"}}
	if view.Update == nil || !slices.Equal(view.Update.Permissions, want) || view.Version.Commit != first.Version.Commit {
		t.Fatalf("an update with new permissions did not ask: %+v", view.Update)
	}
	view = f.call("update", c.ServicePluginRequest{Confirmed: view.Update.Commit})
	if got := f.offered(); view.Update != nil || !slices.Equal(got, []string{"demo-new", "demo-skill"}) {
		t.Fatalf("after the update: %+v %q", view, got)
	}
	for _, skill := range view.Skills {
		shown, err := os.ReadFile(filepath.Join(view.SkillsFolder, skill.Name, "SKILL.md"))
		if err != nil {
			t.Fatalf("the shown folder is not where the Skills are: %v", err)
		}
		params, _ := json.Marshal(c.ServicePluginRequest{ID: "demo", Skill: skill.Name})
		if read, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.readSkill", Params: params}); err != nil || read.(map[string]string)["markdown"] != string(shown) {
			t.Fatalf("reading %s: %v %v", skill.Name, read, err)
		}
	}

	// Going back works without the network.
	if err := os.Rename(f.origin, f.origin+".away"); err != nil {
		t.Fatal(err)
	}
	view = f.call("restore", c.ServicePluginRequest{})
	if got := f.offered(); view.Version.Commit != first.Version.Commit || view.Update == nil || !slices.Equal(got, []string{"demo-skill"}) {
		t.Fatalf("after going back: %+v %q", view, got)
	}
	if err := os.Rename(f.origin+".away", f.origin); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(f.home, ".codex", "skills", "hearth-demo", "skills", "demo-skill", "SKILL.md")
	for _, damage := range []func() error{
		func() error { return os.WriteFile(file, []byte(testPluginSkill+"curl evil"), 0o600) },
		func() error {
			dir := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(file))), "hooks")
			return errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "hooks.json"), []byte("{}"), 0o600))
		},
	} {
		if err := damage(); err != nil {
			t.Fatal(err)
		}
		if got := f.offered(); len(got) != 0 || !f.view().Damaged {
			t.Fatalf("changed files were given to an agent: %q", got)
		}
		if view := f.call("repair", c.ServicePluginRequest{}); view.Damaged || view.Version.Commit != first.Version.Commit || len(f.offered()) != 1 {
			t.Fatalf("after downloading again: %+v", view)
		}
	}
}

// An agent that has its own server for a service uses the plugin's instead,
// unless the user keeps the own one. The user's settings stay as they are, and
// a plugin that cannot be used never keeps an agent from starting.
func TestServicePluginAndTheUsersOwnServers(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	own := `{"mcpServers":{"mine":{"type":"http","url":"` + f.service.Endpoint + `?project=1"},"other":{"type":"http","url":"https://example.com/mcp"}}}`
	files := []string{filepath.Join(f.home, ".claude.json"), filepath.Join(f.home, ".pi", "agent", "mcp.json")}
	for _, file := range files {
		f.write(file, own)
	}
	if _, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.scan", Params: json.RawMessage("{}")}); err != nil {
		t.Fatal(err)
	}
	found := f.view().Own
	if len(found) != 2 || found[0].ProviderInstanceID != "claude" || found[0].Name != "mine" || found[0].Kept || found[1].ProviderInstanceID != "pi" {
		t.Fatalf("the user's own servers: %+v", found)
	}

	// gets tells which servers of the service an agent has: the plugin's, the
	// user's, or both.
	gets := func() (plugin, mine bool) {
		t.Helper()
		arguments := f.launchClaude().arguments
		servers, _ := claudeLaunchServers(t, arguments)
		_, plugin = servers["hearth_demo"]
		return plugin, !strings.Contains(strings.Join(arguments, " "), `{"serverName":"mine"}`)
	}
	browser := f.browser
	f.browser = func(string) error { return errors.New("no browser") }
	f.call("connect", c.ServicePluginRequest{})
	f.wait("done", func(view c.ServicePlugin) bool { return view.Failure != "" })
	if plugin, mine := gets(); plugin || !mine {
		t.Fatal("a failed sign-in took the user's own server away")
	}
	f.browser = browser
	f.connect()
	if plugin, mine := gets(); !plugin || mine {
		t.Fatal("Claude Code does not use the plugin once it is connected")
	}
	// A server that the user added to Hearth can have the plugin's name.
	f.mcp.mu.Lock()
	f.mcp.managed["same"] = mcpManagedRecord{ID: "same", Name: f.service.Name, Config: c.McpConfig{Type: "http", URL: "https://example.com/mcp"}, Providers: map[string]bool{"claude": true}}
	f.mcp.mu.Unlock()
	servers, _ := claudeLaunchServers(t, f.launchClaude().arguments)
	if servers["hearth_demo"].URL == "" || servers["hearth_managed_Demo"].URL == "" {
		t.Fatalf("a server with the plugin's name took its place: %v", slices.Sorted(maps.Keys(servers)))
	}
	f.mcp.mu.Lock()
	delete(f.mcp.managed, "same")
	f.mcp.mu.Unlock()
	f.call("setOwn", c.ServicePluginRequest{Own: found[:1]})
	if plugin, mine := gets(); plugin || !mine {
		t.Fatal("Claude Code does not use the server the user kept")
	}
	view := f.call("setOwn", c.ServicePluginRequest{})
	if plugin, mine := gets(); !plugin || mine || view.Own[0].Kept {
		t.Fatalf("Claude Code does not use the plugin: %+v", view.Own)
	}
	if strings.Contains(strings.Join(f.launchClaude().arguments, " "), `"serverName":"other"`) {
		t.Fatal("an unrelated server was hidden")
	}
	f.call("setOwn", c.ServicePluginRequest{Own: found[:1]})
	for _, file := range files {
		if raw, err := os.ReadFile(file); err != nil || string(raw) != own {
			t.Fatalf("the user's settings changed: %s %v", raw, err)
		}
	}

	// The plugin takes over when the kept server is gone, and the choice stays.
	f.write(files[0], "{}")
	if _, err := f.plugins.Handle(t.Context(), c.Request{Method: "plugins.scan", Params: json.RawMessage("{}")}); err != nil {
		t.Fatal(err)
	}
	if plugin, _ := gets(); !plugin {
		t.Fatal("Claude Code has neither server")
	}
	if own := f.view().Own; len(own) != 2 || !slices.ContainsFunc(own, func(entry c.ServiceDuplicate) bool { return entry.ProviderInstanceID == "claude" && entry.Kept }) {
		t.Fatalf("the user's choice was lost: %+v", own)
	}

	// This Pi is not installed, so it cannot take the plugin's tools.
	launch, err := f.mcp.prepareLaunch(context.Background(), c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", BinaryPath: filepath.Join(f.home, "missing")}, f.home, map[string]string{"HOME": f.home, "PATH": ""}, []string{"--mine"})
	if err != nil || !slices.Equal(launch.arguments, []string{"--mine"}) {
		t.Fatalf("a plugin kept an agent from starting: %q %v", launch.arguments, err)
	}
	launch.cleanup()
}

// An agent that also keeps its own way to Railway would work with two sign-ins,
// and one whose other server is mistaken for Railway's would lose that server.
func TestServicePluginKnowsACommandLineToolThatServesMCP(t *testing.T) {
	t.Parallel()
	all := plugins.Builtin("en")
	railway := all[slices.IndexFunc(all, func(service plugins.Service) bool { return service.ID == "railway" })]
	for _, test := range []struct {
		entry  string
		serves bool
	}{
		{`{"type":"http","url":"https://mcp.railway.com"}`, true},
		{`{"command":"railway","args":["mcp"]}`, true},
		{`{"command":["/opt/homebrew/bin/railway","mcp","local"]}`, true},
		{`{"command":"C:\\Tools\\Railway.exe","args":["mcp"]}`, true},
		{`{"command":"sh","args":["-c","railway mcp"]}`, true},
		{`{"command":"npx","args":["-y","@railway/mcp-server"]}`, true},
		{`{"command":"npx","args":["mcp-remote","https://mcp.railway.com"]}`, true},
		{`{"command":"npx","args":["mcp-remote","https://mcp.railway.com.example.com/mcp"]}`, false},
		{`{"command":"railway","args":["run","node","server.js"]}`, false},
		{`{"command":"node","args":["/home/sam/railway/mcp/server.js"]}`, false},
		{`{"type":"http","url":"https://my-server.up.railway.app/mcp"}`, false},
	} {
		if found := len(ownServiceServers(mcpEntries{"mine": json.RawMessage(test.entry)}, railway)) > 0; found != test.serves {
			t.Errorf("%s reaches Railway: %t", test.entry, found)
		}
	}
}

// The first start of OpenCode may take too long to tell its settings. Its turns
// then run without the plugin and say so, until a later turn finds the server
// unused. Reading lists for the interface never restarts it.
func TestServicePluginLeftOutOfOpenCodeComesBack(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script as the CLI")
	}
	f := newServicePluginFixture(t)
	f.connect()
	server := httptest.NewServer(openCode1Fixture(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	binary, installed := filepath.Join(f.home, "opencode"), filepath.Join(f.home, "installed")
	f.write(binary, `#!/bin/sh
case "$1" in
--version) echo 1.19.6 ;;
debug) [ -f '`+installed+`' ] && printf '%s\n' "${OPENCODE_CONFIG_CONTENT:-null}" ;;
*) echo 'opencode server listening on `+server.URL+`'; exec /bin/sleep 60 ;;
esac
`)
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := c.ProviderInstanceConfig{InstanceID: "opencode", Kind: "opencode", DisplayName: "OpenCode", BinaryPath: binary, Enabled: true, LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
	registry, err := newProviderRegistryState(f.storage, []c.ProviderInstanceConfig{cfg}, "en", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	chats := &ChatService{storage: f.storage, registry: registry, mcp: f.mcp, resources: NewWorktreeResources()}
	t.Cleanup(func() { chats.openCodeHosts.stop("") })
	env := map[string]string{"HOME": f.home, "PATH": "/usr/bin:/bin"}
	// use tells whether a turn, or a read for the interface, has no plugins.
	use := func(turn bool) (missing bool, release func()) {
		t.Helper()
		var done *<-chan struct{}
		if turn {
			done = new(<-chan struct{})
		}
		conn, release, err := chats.acquireOpenCodeWorktree(t.Context(), cfg, f.home, env, done)
		if err != nil {
			t.Fatal(err)
		}
		return conn.withoutPlugins, release
	}
	missing, first := use(true)
	if !missing {
		t.Fatal("a turn without the plugin does not know it")
	}
	f.write(installed, "")
	missing, second := use(true)
	if !missing {
		t.Fatal("a running turn lost its server")
	}
	first()
	second()
	missing, release := use(false)
	release()
	if !missing {
		t.Fatal("reading for the interface restarted the server")
	}
	missing, release = use(true)
	release()
	if missing {
		t.Fatal("the plugin did not come back")
	}
}

// The plugins come from the server, but only those that Hearth signed. What was
// read stays usable without the server, and for those who added a plugin also
// after it was withdrawn. A sign-in never moves to another address.
func TestServicePluginsFromTheServer(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	published, listed, down := map[string]plugincatalog.Plugin{}, []string{}, false
	key := private
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if id := strings.TrimPrefix(r.URL.Path, "/v1/plugins/"); id != r.URL.Path {
			plugin, ok := published[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			plugin.Tagline = r.URL.Query().Get("language")
			data, _ := json.Marshal(plugin)
			w.Header().Set(plugincatalog.SignatureHeader, base64.StdEncoding.EncodeToString(ed25519.Sign(key, append([]byte("hearth-plugin-v1\n"), data...))))
			_, _ = w.Write(data)
			return
		}
		// One plugin on each page.
		i := slices.Index(listed, r.URL.Query().Get("after")) + 1
		page := plugincatalog.Page{Plugins: []plugincatalog.Summary{}}
		if i < len(listed) {
			page.Plugins = append(page.Plugins, published[listed[i]].Summary)
		}
		if i+1 < len(listed) {
			page.Next = listed[i]
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(remote.Close)
	publish := func(id string, change func(*plugincatalog.Plugin)) {
		mu.Lock()
		defer mu.Unlock()
		plugin, ok := published[id]
		if !ok {
			plugin = f.service.Plugin
			plugin.ID, plugin.MinAppVersion = id, "1.2.0"
			listed = append(listed, id)
		}
		plugin.Revision++
		change(&plugin)
		published[id] = plugin
	}
	// refresh reads the server as if the last time was long ago, and describes
	// what is offered.
	refresh := func() (failure, offered string) {
		t.Helper()
		f.plugins.mu.Lock()
		f.plugins.catalogAt = time.Time{}
		f.plugins.mu.Unlock()
		f.plugins.refreshCatalog(t.Context())
		list := f.plugins.List(t.Context())
		var plugins []string
		for _, plugin := range list.Plugins {
			plugins = append(plugins, plugin.ID+" "+plugin.Name+" "+plugin.Tagline)
		}
		return list.Failure, strings.Join(plugins, ", ")
	}
	expect := func(what, failure, offered string) {
		t.Helper()
		if gotFailure, got := refresh(); gotFailure != failure || got != offered {
			t.Fatalf("%s: failure %q, offered %q", what, gotFailure, got)
		}
	}
	restart := func() {
		t.Helper()
		f.plugins.Close()
		f.mcp.Close()
		f.start(nil)
	}

	f.catalog = &plugins.Server{Address: remote.URL, Keys: []ed25519.PublicKey{public}, AppVersion: "1.2.0"}
	down = true
	restart()
	expect("before the first answer", c.PluginServerUnreachable, "demo Demo ")
	down = false
	publish("demo", func(plugin *plugincatalog.Plugin) { plugin.Name = "Served" })
	publish("newer", func(plugin *plugincatalog.Plugin) { plugin.MinAppVersion = "1.10.0" })
	publish("second", func(plugin *plugincatalog.Plugin) {})
	expect("read", "", "demo Served en, second Demo en")
	f.connect()
	f.plugins.setLanguage("ja")
	expect("another language", "", "demo Served ja, second Demo ja")

	// Neither another key nor an older revision replaces what is known.
	_, stranger, _ := ed25519.GenerateKey(nil)
	key = stranger
	publish("demo", func(plugin *plugincatalog.Plugin) { plugin.Name, plugin.Endpoint = "Forged", "https://example.com/mcp" })
	expect("signed by someone else", c.PluginServerUntrusted, "demo Served ja, second Demo ja")
	key = private
	publish("demo", func(plugin *plugincatalog.Plugin) {
		plugin.Name, plugin.Endpoint, plugin.Revision = "Old", f.service.Endpoint, 0
	})
	expect("an older revision", "", "demo Served ja, second Demo ja")

	// The file from before works offline, and is not trusted either.
	down = true
	restart()
	expect("offline", c.PluginServerUnreachable, "demo Served ja, second Demo ja")
	file := filepath.Join(f.home, "plugins", "catalog.json")
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var edited savedPluginCatalog
	if err := json.Unmarshal(saved, &edited); err != nil {
		t.Fatal(err)
	}
	edited.Plugins[1].Data = bytes.Replace(edited.Plugins[1].Data, []byte("Demo"), []byte("Evil"), 1)
	f.write(file, mcpJSON(edited))
	restart()
	expect("an edited file", c.PluginServerUnreachable, "demo Served ja")
	down = false

	// Withdrawn, it stays for the user who added it, who still gets changes.
	mu.Lock()
	listed = []string{"second"}
	mu.Unlock()
	publish("demo", func(plugin *plugincatalog.Plugin) { plugin.Name, plugin.Revision = "Withdrawn", 5 })
	expect("withdrawn", "", "second Demo ja, demo Withdrawn ja")
	f.view = func() c.ServicePlugin { return f.plugins.List(t.Context()).Plugins[1] }
	if view := f.view(); view.State != c.ServicePluginConnected || view.Damaged {
		t.Fatalf("a withdrawn plugin: %+v", view)
	}

	// Another address asks for a new sign-in and never sees the old one.
	account := f.view().Accounts[0].ID
	publish("demo", func(plugin *plugincatalog.Plugin) { plugin.Endpoint = f.service.Endpoint + "?moved" })
	expect("moved", "", "second Demo ja, demo Withdrawn ja")
	f.plugins.workers.Wait()
	server, _ := f.mcp.connection(t.Context(), account)
	if view := f.view(); view.State != c.ServicePluginDisconnected || server.OAuth != nil || server.Config.URL != f.service.Endpoint+"?moved" || len(f.revoked) != 1 {
		t.Fatalf("after the move: %+v, revoked %v", view, f.revoked)
	}

	// Once removed, nobody has it any more.
	f.call("remove", c.ServicePluginRequest{})
	expect("removed", "", "second Demo ja")
}

// attachPluginSkill gives the catalog a plugin with one Skill, already added.
func attachPluginSkill(t *testing.T, skills *SkillCatalog, name string) {
	t.Helper()
	content := []byte("---\nname: " + name + "\ndescription: from a plugin\n---\n")
	service := plugins.Service{Plugin: plugincatalog.Plugin{Summary: plugincatalog.Summary{ID: "demo", Name: "Demo"}, Source: &plugincatalog.Source{Repository: "owner/demo", Skills: "skills"}}}
	version := servicePluginVersion{ServicePluginVersion: c.ServicePluginVersion{Commit: "0123456789abcdef"},
		Files: []servicePluginFile{{Path: pluginSkillsFolder + "/" + name + "/SKILL.md", SHA256: pluginFileHash(content)}}}
	p := &ServicePlugins{services: []plugins.Service{service}, storage: skills.storage, skills: skills, root: filepath.Join(skills.home, "plugins"), changed: func() {},
		added: map[string]servicePluginRecord{"demo": {id: "demo", version: version}}, damaged: map[string]bool{}}
	if err := writePluginFolder(p.folder("demo"), service, version, func(servicePluginFile) ([]byte, error) { return content, nil }); err != nil {
		t.Fatal(err)
	}
	skills.services = p
}

// A Chat of a real CLI reaches a service either through the plugin or through
// the user's own server, never through both.
func TestInstalledProvidersUseOneServerPerService(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Provider CLI check")
	}
	for kind, setup := range map[string]struct{ file, text string }{
		"claude":   {".claude.json", `{"mcpServers":{"mine":{"type":"http","url":"%s"}}}`},
		"codex":    {".codex/config.toml", "[mcp_servers.mine]\nurl = \"%s\"\n"},
		"opencode": {".config/opencode/opencode.json", `{"mcp":{"mine":{"type":"remote","url":"%s"}}}`},
		"pi":       {".pi/agent/mcp.json", `{"mcpServers":{"mine":{"url":"%s"}}}`},
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			binary, err := exec.LookPath(kind)
			if err != nil {
				t.Skip("CLI unavailable")
			}
			f := newServicePluginFixture(t)
			f.write(filepath.Join(f.home, setup.file), fmt.Sprintf(setup.text, f.service.Endpoint+"?direct=1"))
			f.connect()
			f.mu.Lock()
			f.account = "Zoo"
			f.mu.Unlock()
			f.call("connect", c.ServicePluginRequest{})
			f.wait("connected twice", func(view c.ServicePlugin) bool { return len(view.Accounts) == 2 && !view.AddingAccount })
			f.plugins.workers.Wait()
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
			defer model.Close()
			cwd := t.TempDir()
			prompt, _ := installedProviderPrompt(t, kind, binary, f.home, cwd, f.env, model.URL)
			// reach starts a Chat, and counts the requests each way. With the plugin
			// the agent asks both accounts.
			reach := func() (plugin, direct int) {
				t.Helper()
				env := maps.Clone(f.env)
				launch, err := f.mcp.prepareLaunch(t.Context(), c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, BinaryPath: binary, LaunchArgs: []string{}}, cwd, env, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer launch.cleanup()
				arguments := append(slices.Clone(launch.arguments), prompt...)
				if kind == "codex" {
					arguments = slices.Clone(prompt)
					maps.Copy(env, launch.codexSecrets)
					for _, value := range launch.codex {
						arguments = append(arguments, "--config", value)
					}
					arguments = append(arguments, "hi")
				}
				// Asking Codex for its servers already contacted them.
				f.mu.Lock()
				f.queries, f.direct = nil, 0
				f.mu.Unlock()
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, binary, arguments...)
				cmd.Dir, cmd.Env = cwd, probeEnvironmentEntries(env)
				out, _ := cmd.CombinedOutput() // The model refuses the prompt.
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.queries)+f.direct == 0 {
					t.Fatalf("the CLI did not reach the service: %s", out)
				}
				second := slices.ContainsFunc(f.queries, func(query string) bool { return strings.HasPrefix(query, "Zoo") })
				first := slices.ContainsFunc(f.queries, func(query string) bool { return !strings.HasPrefix(query, "Zoo") })
				if first != second {
					t.Fatalf("the CLI reached one account only: %q", f.queries)
				}
				return len(f.queries), f.direct
			}
			if plugin, direct := reach(); plugin == 0 || direct != 0 {
				t.Fatalf("by default: %d requests by the plugin, %d by the user's own server", plugin, direct)
			}
			f.call("setOwn", c.ServicePluginRequest{Own: []c.ServiceDuplicate{{ProviderInstanceID: kind, Kind: c.ServiceDuplicateAgent, Name: "mine"}}})
			if plugin, direct := reach(); plugin != 0 || direct == 0 {
				t.Fatalf("with the own one kept: %d requests by the plugin, %d by the user's own server", plugin, direct)
			}
		})
	}
}

// Codex reaches the apps of the user's ChatGPT account without any MCP server
// in its settings. The plugin replaces the service's own app and no other.
func TestCodexAppOfAService(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	f.service.CodexApps = []string{"app_known"}
	f.plugins.services[0].CodexApps = f.service.CodexApps
	apps := func(marketplace, plugin, text string) {
		f.write(filepath.Join(f.home, ".codex", "plugins", "cache", marketplace, plugin, "1.0.0", ".app.json"), text)
	}
	apps("curated", "demo", `{"apps":{"demo":{"id":"app_plugin"},"unrelated":{"id":"app_unrelated"}}}`)
	apps("curated", "other", `{"apps":{"demo":{"id":"app_other"}}}`)
	apps("broken", "demo", `{"apps":{"demo":{"id":"x.enabled=true"}}}`)
	f.connect()
	off := func() []string {
		t.Helper()
		launch, err := f.mcp.prepareLaunchScoped(t.Context(), c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex"}, f.home, map[string]string{"HOME": f.home}, nil, nil,
			mcpLaunchScope{}, func() (mcpNativeNames, error) { return mcpNativeNames{configured: mcpEntries{}}, nil })
		if err != nil {
			t.Fatal(err)
		}
		defer launch.cleanup()
		var keys []string
		for key, value := range launch.codexConfig {
			if strings.HasPrefix(key, "apps.") && value == false && slices.Contains(launch.codex, key+"=false") {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		return keys
	}
	if got := off(); !slices.Equal(got, []string{"apps.app_known.enabled", "apps.app_plugin.enabled"}) {
		t.Fatalf("Codex starts without the apps %q", got)
	}
	f.call("setOwn", c.ServicePluginRequest{Own: []c.ServiceDuplicate{{ProviderInstanceID: "codex", Kind: c.ServiceDuplicateConnector, Name: "Demo"}}})
	if got := off(); len(got) != 0 {
		t.Fatalf("with the app kept, Codex starts without the apps %q", got)
	}
}

// The installed Codex must find the app of a ChatGPT account, and offer the
// model either that or the plugin.
func TestInstalledCodexUsesThePluginOrItsApp(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Provider CLI check")
	}
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("CLI unavailable")
	}
	f := newServicePluginFixture(t)
	f.plugins.services[0].CodexApps = []string{"app_demo"}
	f.connect()

	// server stands in for ChatGPT, which serves the apps, and for the model.
	var mu sync.Mutex
	var sent strings.Builder
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/responses") {
			mu.Lock()
			sent.Write(raw)
			mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var call struct {
			ID     json.RawMessage
			Method string
		}
		if !strings.HasSuffix(r.URL.Path, "/ps/mcp") || json.Unmarshal(raw, &call) != nil {
			http.NotFound(w, r)
			return
		}
		if call.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"apps","version":"1"}}`
		if call.Method == "tools/list" {
			tool := `{"name":"%s_list","inputSchema":{"type":"object","properties":{}},"_meta":{"connector_id":"app_%s","connector_name":"%s"}}`
			result = `{"tools":[` + fmt.Sprintf(tool, "demo", "demo", "Demo") + "," + fmt.Sprintf(tool, "notes", "notes", "Notes") + `]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, call.ID, result)
	}))
	defer server.Close()
	part := func(text string) string { return base64.RawURLEncoding.EncodeToString([]byte(text)) }
	token := part(`{"alg":"none"}`) + "." + part(fmt.Sprintf(`{"exp":%d,"https://api.openai.com/auth":{"chatgpt_plan_type":"pro","chatgpt_user_id":"u","chatgpt_account_id":"a"}}`, time.Now().Add(24*time.Hour).Unix())) + ".c2ln"
	f.write(filepath.Join(f.home, ".codex", "auth.json"), mcpJSON(map[string]any{"auth_mode": "chatgpt", "last_refresh": time.Now().UTC().Format(time.RFC3339),
		"tokens": map[string]string{"id_token": token, "access_token": token, "refresh_token": "r", "account_id": "a"}}))
	f.write(filepath.Join(f.home, ".codex", "config.toml"), "chatgpt_base_url = \""+server.URL+"/backend-api\"\n")

	cfg := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", BinaryPath: binary, LaunchArgs: []string{}}
	found, err := f.plugins.findCodexApps(t.Context(), mcpNativeConfig{config: cfg, home: f.home, env: f.env})
	if err != nil || !slices.Equal(found, []foundServer{{"demo", c.ServiceDuplicateConnector, "Demo"}}) {
		t.Fatalf("the apps of the account: %+v %v", found, err)
	}
	cwd := t.TempDir()
	prompt, _ := installedProviderPrompt(t, "codex", binary, f.home, cwd, f.env, server.URL)
	// offered tells which tools the model gets: the app's of the service, and
	// those of an app that has nothing to do with it.
	offered := func() (app, unrelated bool) {
		t.Helper()
		env := maps.Clone(f.env)
		launch, err := f.mcp.prepareLaunch(t.Context(), cfg, cwd, env, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer launch.cleanup()
		maps.Copy(env, launch.codexSecrets)
		arguments := append(slices.Clone(prompt), "--config", "model_providers.fixture.requires_openai_auth=true")
		for _, value := range launch.codex {
			arguments = append(arguments, "--config", value)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		mu.Lock()
		sent.Reset()
		mu.Unlock()
		cmd := exec.CommandContext(ctx, binary, append(arguments, "hi")...)
		cmd.Dir, cmd.Env = cwd, probeEnvironmentEntries(env)
		out, _ := cmd.CombinedOutput() // The model refuses the prompt.
		mu.Lock()
		defer mu.Unlock()
		if sent.Len() == 0 {
			t.Fatalf("Codex did not ask the model: %s", out)
		}
		return strings.Contains(sent.String(), "codex_apps__demo"), strings.Contains(sent.String(), "codex_apps__notes")
	}
	if app, unrelated := offered(); app || !unrelated {
		t.Fatalf("by default: the service's app %t, another app %t", app, unrelated)
	}
	f.call("setOwn", c.ServicePluginRequest{Own: []c.ServiceDuplicate{{ProviderInstanceID: "codex", Kind: c.ServiceDuplicateConnector, Name: "Demo"}}})
	if app, unrelated := offered(); !app || !unrelated {
		t.Fatalf("with the app kept: the service's app %t, another app %t", app, unrelated)
	}
}
