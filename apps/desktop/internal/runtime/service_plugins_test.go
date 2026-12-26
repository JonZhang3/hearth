package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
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
	env     map[string]string
	home    string
	origin  string
	git     func(...string) string
	write   func(path, text string)
	// browser answers a sign-in. It is nil while the user has not finished.
	browser func(address string) error
	mu      sync.Mutex
	queries []string // Of the requests that reached the service.
}

const testPluginSkill = "---\nname: demo-skill\ndescription: how to use the demo\n---\n"

func newServicePluginFixture(t *testing.T) *servicePluginFixture {
	t.Helper()
	service, storage, _, env := disabledSkillFixture(t)
	oauth := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{})
	t.Cleanup(oauth.Close)
	f := &servicePluginFixture{t: t, skills: service.skills, storage: storage, env: env, home: env["HOME"], browser: oauth.openBrowser}
	next := oauth.Config.Handler
	oauth.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-token" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/organizations" {
			_, _ = w.Write([]byte(`[{"id":"org","name":"Acme"}]`))
			return
		}
		f.mu.Lock()
		f.queries = append(f.queries, r.URL.RawQuery)
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	})
	f.origin = filepath.Join(f.home, "origin", "owner", "demo.git")
	f.git, f.write, _ = skillUpdateOrigin(t, service, f.origin)
	f.write(filepath.Join(f.origin, "skills", "demo-skill", "SKILL.md"), testPluginSkill)
	f.write(filepath.Join(f.origin, "skills", "demo-other", "SKILL.md"), "---\nname: demo-other\ndescription: another\n---\n")
	f.write(filepath.Join(f.origin, "LICENSE"), "MIT")
	f.write(filepath.Join(f.origin, "hooks", "hooks.json"), "{}")
	f.git("add", ".")
	f.git("commit", "-qm", "one")
	f.service = plugins.Service{ID: "demo", Name: "Demo", Category: plugins.CategoryCloud, Repository: "owner/demo", Skills: []string{"demo-skill"},
		Endpoint: oauth.URL + "/mcp", ReadOnlyQuery: url.Values{"read_only": {"true"}}, AccountURL: oauth.URL + "/organizations"}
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

// start does what the Runtime does when it starts, on the same data.
func (f *servicePluginFixture) start(configs []c.ProviderInstanceConfig) {
	f.t.Helper()
	registry, err := NewProviderRegistryState(f.storage, configs, "en")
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
	f.plugins, err = NewServicePlugins(f.t.Context(), []plugins.Service{f.service}, f.storage, f.skills, f.mcp, filepath.Join(f.home, "plugins"), func() {})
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
	raw, _ := json.Marshal(in)
	value, err := f.plugins.Handle(f.t.Context(), c.Request{Method: "plugins." + method, Params: raw})
	view, _ := value.(c.ServicePlugin)
	return view, err
}

func (f *servicePluginFixture) view() c.ServicePlugin { return f.plugins.List(f.t.Context())[0] }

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

func (f *servicePluginFixture) connect(disable ...c.ServiceDuplicate) c.ServicePlugin {
	f.t.Helper()
	f.call("connect", c.ServicePluginRequest{Disable: disable})
	return f.wait("connected", func(view c.ServicePlugin) bool {
		return view.State == c.ServicePluginConnected && view.Account != ""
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

// useTool sends a tool call the way an agent does.
func (f *servicePluginFixture) useTool(launch mcpLaunch) int {
	f.t.Helper()
	i := slices.Index(launch.arguments, "--mcp-config")
	if i < 0 {
		f.t.Fatalf("the agent has no tools: %q", launch.arguments)
	}
	if strings.Contains(strings.Join(launch.arguments, " "), "fixture-token") {
		f.t.Fatal("the agent was given the user's sign-in")
	}
	var config struct {
		Servers map[string]struct {
			URL     string
			Headers map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(launch.arguments[i+1]), &config); err != nil {
		f.t.Fatal(err)
	}
	server := config.Servers["hearth_demo"]
	request, _ := http.NewRequestWithContext(f.t.Context(), http.MethodPost, server.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`))
	for name, value := range server.Headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = response.Body.Close()
	return response.StatusCode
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

// Connecting adds a plugin only once the user signed in. Its tools can read but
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

	f.browser = browser
	view := f.connect()
	if view.Access != c.ServiceAccessRead || view.Account != "Acme" {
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
	if view := f.view(); view.State != c.ServicePluginConnected || view.Access != c.ServiceAccessRead {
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
	f.write(filepath.Join(f.origin, "skills", "demo-skill", "SKILL.md"), "---\nname: demo-skill\ndescription: new\nallowed-tools: Bash(npm run a, b) Read\n---\n")
	f.write(filepath.Join(f.origin, "skills", "demo-new", "SKILL.md"), "---\nname: demo-new\ndescription: new\n---\n")
	f.git("add", ".")
	f.git("commit", "-qm", "two")
	f.plugins.CheckUpdates(t.Context())
	if view := f.view(); view.Update == nil || view.Version.Commit != first.Version.Commit || len(f.offered()) != 1 {
		t.Fatalf("a check changed the version: %+v", view)
	}
	view := f.call("update", c.ServicePluginRequest{})
	want := []c.ServicePluginPermission{{Skill: "demo-skill", Script: "scripts/deploy.sh"}, {Skill: "demo-skill", Tools: "Bash(npm run a, b), Read"}}
	if view.Update == nil || !slices.Equal(view.Update.Permissions, want) || view.Version.Commit != first.Version.Commit {
		t.Fatalf("an update with new permissions did not ask: %+v", view.Update)
	}
	view = f.call("update", c.ServicePluginRequest{Confirmed: view.Update.Commit})
	if got := f.offered(); view.Update != nil || !slices.Equal(got, []string{"demo-new", "demo-skill"}) {
		t.Fatalf("after the update: %+v %q", view, got)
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

// A user's entry for the same service is turned off only when the plugin works
// in its place, and a plugin that cannot be used never keeps an agent from
// starting.
func TestServicePluginLeavesTheUsersSetupWorking(t *testing.T) {
	t.Parallel()
	f := newServicePluginFixture(t)
	servers := filepath.Join(f.home, ".pi", "agent", "mcp.json")
	f.write(servers, `{"mcpServers":{"mine":{"url":"`+f.service.Endpoint+`?project=1"},"other":{"url":"https://example.com/mcp"}}}`)
	enabled := func(name string) bool {
		native, err := f.mcp.native("pi")
		if err != nil {
			t.Fatal(err)
		}
		entries, err := native.read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return mcpServerEnabled(entries[name])
	}
	found := f.mcp.serviceDuplicates(t.Context(), c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", DisplayName: "Pi"}, f.service)
	if len(found) != 1 || found[0].Name != "mine" || found[0].Kind != c.ServiceDuplicateAgent {
		t.Fatalf("duplicates: %+v", found)
	}
	// Claude Code has no way to turn one of its servers off.
	f.write(filepath.Join(f.home, ".claude.json"), `{"mcpServers":{"fixed":{"type":"http","url":"`+f.service.Endpoint+`"}}}`)
	if fixed := f.mcp.serviceDuplicates(t.Context(), c.ProviderInstanceConfig{InstanceID: "claude", Kind: "claude"}, f.service); len(fixed) != 1 || fixed[0].Replaceable() {
		t.Fatalf("duplicates of Claude Code: %+v", fixed)
	}
	browser := f.browser
	f.browser = func(string) error { return errors.New("no browser") }
	f.call("connect", c.ServicePluginRequest{Disable: found})
	if view := f.wait("done", func(view c.ServicePlugin) bool { return view.Failure != "" }); view.Added() || !enabled("mine") {
		t.Fatalf("a failed sign-in changed the user's setup: %+v", view)
	}
	f.browser = browser
	if view := f.connect(found...); view.Failure != "" || len(view.Replaced) != 1 || enabled("mine") || !enabled("other") {
		t.Fatalf("after connecting: %+v", view)
	}

	// This Pi is not installed, so it cannot take the plugin's tools.
	launch, err := f.mcp.prepareLaunch(context.Background(), c.ProviderInstanceConfig{InstanceID: "pi", Kind: "pi", BinaryPath: filepath.Join(f.home, "missing")}, f.home, map[string]string{"HOME": f.home, "PATH": ""}, []string{"--mine"})
	if err != nil || !slices.Equal(launch.arguments, []string{"--mine"}) {
		t.Fatalf("a plugin kept an agent from starting: %q %v", launch.arguments, err)
	}
	launch.cleanup()
}

// attachPluginSkill gives the catalog a plugin with one Skill, already added.
func attachPluginSkill(t *testing.T, skills *SkillCatalog, name string) {
	t.Helper()
	content := []byte("---\nname: " + name + "\ndescription: from a plugin\n---\n")
	service := plugins.Service{ID: "demo", Name: "Demo"}
	version := servicePluginVersion{ServicePluginVersion: c.ServicePluginVersion{Commit: "0123456789abcdef"},
		Files: []servicePluginFile{{Path: pluginSkillsFolder + "/" + name + "/SKILL.md", SHA256: pluginFileHash(content)}}}
	p := &ServicePlugins{services: []plugins.Service{service}, storage: skills.storage, skills: skills, root: filepath.Join(skills.home, "plugins"), changed: func() {},
		added: map[string]servicePluginRecord{"demo": {id: "demo", version: version}}, damaged: map[string]bool{}}
	if err := writePluginFolder(p.folder("demo"), service, version, func(servicePluginFile) ([]byte, error) { return content, nil }); err != nil {
		t.Fatal(err)
	}
	skills.services = p
}
