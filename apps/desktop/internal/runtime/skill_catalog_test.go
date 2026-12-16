package runtime

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Shared installations must not create separate preferences. A disabled
// Skill stays disabled after restart, and its old ID must not read a new file.
func TestSkillCatalogSharedOwnershipAndPersistence(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write := func(dir, name string, body string) string {
		t.Helper()
		path := filepath.Join(home, dir, name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := write(".agents/skills", "shared", "---\nname: shared\ndescription: shared example\n---\n# Shared\n")
	write(".claude/skills/synced", "synced", "---\nname: synced\n---\n")
	shadow := write(".claude/plugins/cache", "shadow", "---\nname: shared\n---\n")
	write(".claude/skills", "large", strings.Repeat("x", maxSkillBytes+1))
	write("repo/.agents/skills", "project", "---\nname: project\n---\n")
	local := filepath.Join(home, ".config", "opencode", "skills")
	if err := os.MkdirAll(local, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(path), filepath.Join(local, "shared")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	db := filepath.Join(home, "hearth.sqlite")
	storage, err := OpenSQLiteStorage(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	for _, kind := range []string{"claude", "opencode", "codex", "pi"} {
		cfg := c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: true, BinaryPath: filepath.Join(home, "missing-"+kind), LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
		if err = storage.UpsertProvider(cfg); err != nil {
			t.Fatal(err)
		}
	}
	plugin, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(plugin.PluginIDs(), func() []string { return nil }, false)
	newCatalog := func() *SkillCatalog {
		return NewSkillCatalog(storage, home, func() map[string]string { return map[string]string{"HOME": home} }, plugin, policy, func() {})
	}
	catalog := newCatalog()
	rpc := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(params)
		return catalog.Handle(context.Background(), c.Request{Method: "provider.skills." + method, Params: raw})
	}
	get := func() c.SkillInventory {
		t.Helper()
		v, err := rpc("list", map[string]bool{"forceReload": true})
		if err != nil {
			t.Fatal(err)
		}
		return v.(c.SkillInventory)
	}
	// Removed and turned-off copies that Skill managers keep are not installed Skills.
	write(".claude/skills/.trash/1", "removed", "---\nname: removed\n---\n")
	write(".claude/skills/_disabled", "parked", "---\nname: parked\n---\n")
	initial := get()
	if slices.ContainsFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "removed" || skill.Name == "parked" }) {
		t.Fatal("a removed Skill was listed as installed")
	}
	if len(initial.Failures) != 2 {
		t.Fatalf("expected partial failure: %+v", initial.Failures)
	}
	if slices.ContainsFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "large" || skill.Name == "project" }) {
		t.Fatal("unsafe file or project leaked into Settings")
	}
	index := slices.IndexFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "shared" })
	if index < 0 {
		t.Fatal("missing shared skill")
	}
	skill := initial.Skills[index]
	if len(skill.Providers) < 2 || !skill.Enabled {
		t.Fatalf("incorrect shared ownership: %+v", skill)
	}
	if _, err = rpc("setEnabled", map[string]any{"skillId": skill.ID, "enabled": false}); err != nil {
		t.Fatal(err)
	}
	// The list shows one row per name, so its switch covers hidden copies too.
	if !catalog.disabled()(shadow) {
		t.Fatal("a copy the list does not show stayed enabled")
	}
	claude := c.ProviderInstanceConfig{InstanceID: "claude-isolated", Kind: "claude", DisplayName: "Isolated Claude", Enabled: true, BinaryPath: "claude", LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
	privateHome := filepath.Join(home, "private-account")
	claude.HomePath = &privateHome
	write("private-account/.claude/skills", "private", "---\nname: private\n---\n")
	if err = storage.UpsertProvider(claude); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(get().Skills, func(item c.DiscoveredSkill) bool {
		return item.Name == "private" && len(item.Providers) == 1 && item.Providers[0].InstanceID == claude.InstanceID
	}) {
		t.Fatal("provider-specific Skills leaked across instances")
	}
	env, err := BuildProviderEnvironment(claude, catalog.environment(), nil, home, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.expandComposerSkills(context.Background(), claude, env, home, "/shared", "/shared", nil); err == nil {
		t.Fatal("a stale Composer invocation could still use the disabled shared Skill")
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err = OpenSQLiteStorage(db)
	if err != nil {
		t.Fatal(err)
	}
	catalog = newCatalog()
	if !slices.ContainsFunc(get().Skills, func(item c.DiscoveredSkill) bool { return item.ID == skill.ID && !item.Enabled }) {
		t.Fatal("disabled skill was not restored")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = rpc("resolveNativeTarget", map[string]string{"skillId": skill.ID}); err == nil {
		t.Fatal("resolved stale target")
	}
	if _, err = rpc("read", map[string]string{"skillId": "../../unowned"}); err == nil {
		t.Fatal("read unowned path")
	}
}

// The user decides what to turn off from the description, so it must read as
// the author wrote it, also in files that are not strict YAML.
func TestSkillFrontmatterReadsDescriptions(t *testing.T) {
	t.Parallel()
	for header, want := range map[string]string{
		"description: >\n  first line\n  second line\nname: x":                "first line second line",
		"description: |-\n  first line\n\n  second line\nname: x":             "first line second line",
		"description: first line\n  second line\nname: x":                     "first line second line",
		"description: Use when: the user asks\nname: x":                       "Use when: the user asks",
		"description: \"It's \\\"quoted\\\"\"\nname: x":                       `It's "quoted"`,
		"metadata:\n  description: nested\nbad: [\ndescription: own\nname: x": "own",
		"  name: x\n\n  description: >\n    first line\n    second line":      "first line second line",
	} {
		fields := skillFrontmatter("---\n" + header + "\n---\n# Body\ndescription: body\n")
		if fields["description"] != want || fields["name"] != "x" {
			t.Errorf("%q read as %q", header, fields)
		}
	}
}

// disabledSkillFixture installs an enabled and a disabled Skill where every
// Provider loads them, and returns a service whose launches apply the setting.
func disabledSkillFixture(t *testing.T) (*ChatService, *SQLiteStorage, string, map[string]string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) string {
		t.Helper()
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	storage, err := OpenSQLiteStorage(filepath.Join(home, "hearth.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	write(".agents/skills/kept-skill/SKILL.md", "---\nname: kept-skill\ndescription: kept\n---\n")
	off := write(".agents/skills/off-skill/SKILL.md", "---\nname: off-skill\ndescription: off\n---\n")
	// Claude reads only its own directory. A link there has its own name.
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"kept-skill": "kept-skill", "off-skill-link": "off-skill"} {
		if err := os.Symlink(filepath.Join(home, ".agents", "skills", target), filepath.Join(home, ".claude", "skills", link)); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	plugin := ".claude/plugins/cache/market/tools/1.0.0/"
	write(plugin+".claude-plugin/plugin.json", `{"name":"tools"}`)
	pluginSkill := write(plugin+"skills/off-plugin/SKILL.md", "---\nname: other\n---\n")
	synced := write(".claude/skills/synced/account/off-synced/SKILL.md", "---\nname: off-synced\n---\n")
	// A removed copy never counts as the enabled one.
	write(".claude/skills/.trash/off-skill/SKILL.md", "---\nname: off-skill\ndescription: off\n---\n")
	write(".claude/skills/_disabled/parked/SKILL.md", "---\nname: parked\ndescription: parked\n---\n")
	for _, path := range []string{off, pluginSkill, synced} {
		if err := storage.providers.SetSkillDisabled(skillID("path\x00"+path), path, true); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}
	service := &ChatService{skills: &SkillCatalog{storage: storage, home: home, environment: func() map[string]string { return env }}}
	return service, storage, off, env
}

// A disabled Skill must not reach the model, and turning it off must not
// loosen what the user's own launch settings restrict.
func TestDisabledSkillsApplyToProviderLaunch(t *testing.T) {
	t.Parallel()
	service, storage, off, env := disabledSkillFixture(t)
	home := env["HOME"]
	apply := func(kind string, env map[string]string, args ...string) mcpLaunch {
		t.Helper()
		launch := mcpLaunch{arguments: args, cleanup: func() {}}
		if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind}, home, env, &launch); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(launch.cleanup)
		return launch
	}
	type claudeSettings struct {
		Env            map[string]string
		Permissions    struct{ Deny []string }
		SkillOverrides map[string]string
	}
	readClaude := func(raw []byte) claudeSettings {
		t.Helper()
		var settings claudeSettings
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	claude := apply("claude", env, "--settings", `{"permissions":{"deny":["Bash"]},"skillOverrides":{"mine":"off"}}`).arguments
	if len(claude) != 2 || claude[0] != "--settings" {
		t.Fatalf("Claude reads only its last settings: %q", claude)
	}
	settings := readClaude([]byte(claude[1]))
	want := map[string]string{"mine": "off", "off-skill-link": "off", "anthropic-skills:off-synced": "off"}
	if !slices.Equal(settings.Permissions.Deny, []string{"Bash", "Skill(tools:off-plugin)"}) || !maps.Equal(settings.SkillOverrides, want) {
		t.Fatalf("Claude launch settings: %s", claude[1])
	}
	// A settings file is found from the home directory, and what it holds
	// must not show up in the process list.
	if err := os.WriteFile(filepath.Join(home, "private.json"), []byte(`{"env":{"ANTHROPIC_API_KEY":"secret"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	launch := mcpLaunch{arguments: []string{"--settings=~/private.json"}, cleanup: func() {}}
	if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: "claude"}, t.TempDir(), env, &launch); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(launch.arguments, " "), "secret") {
		t.Fatalf("a secret became a process argument: %q", launch.arguments)
	}
	file := launch.arguments[len(launch.arguments)-1]
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if settings := readClaude(raw); settings.Env["ANTHROPIC_API_KEY"] != "secret" || settings.SkillOverrides["off-skill-link"] != "off" {
		t.Fatalf("Claude settings file: %s", raw)
	}
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("other users can read the settings: %v %v", info, err)
	}
	launch.cleanup()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("the settings outlived the launch")
	}

	// OpenCode applies the last matching rule, so the user's rules must keep
	// their order, and it accepts comments and trailing commas.
	openCode := maps.Clone(env)
	user := "{\n  // mine\n  \"permission\": {\"skill\": \"deny\", \"bash\": {\"git push *\": \"allow\", \"git *\": \"deny\"},},\n}"
	openCode["OPENCODE_CONFIG_CONTENT"] = user
	apply("opencode", openCode)
	denied := `"skill**": {"off-skill":"deny","off-synced":"deny","parked":"deny"}`
	if got, want := openCode["OPENCODE_CONFIG_CONTENT"], strings.Replace(user, `"deny"},}`, `"deny"},`+"\n  "+denied+`,}`, 1); got != want {
		t.Fatalf("OpenCode configuration:\n%s\nwant:\n%s", got, want)
	}
	openCode["OPENCODE_CONFIG_CONTENT"] = `{"permission":"ask"}`
	apply("opencode", openCode)
	if got := openCode["OPENCODE_CONFIG_CONTENT"]; !strings.Contains(got, `{"*":"ask",`) || !strings.Contains(got, denied) {
		t.Fatalf("OpenCode configuration: %s", got)
	}
	openCode["OPENCODE_PERMISSION"] = `{"*":"allow"}`
	apply("opencode", openCode)
	if got := openCode["OPENCODE_PERMISSION"]; got != `{"*":"allow","skill**":{"off-skill":"deny","off-synced":"deny","parked":"deny"}}` {
		t.Fatalf("a later rule allows the Skill again: %s", got)
	}

	// OpenCode knows Skills by name. A project's own Skill of that name stays.
	project := t.TempDir()
	own := filepath.Join(project, ".opencode", "skills", "off-skill")
	if err := os.MkdirAll(own, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "SKILL.md"), []byte("---\nname: off-skill\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	names, err := service.skills.openCodeDenied(t.Context(), c.ProviderInstanceConfig{Kind: "opencode"}, project, env)
	if err != nil || !slices.Equal(names, []string{"off-synced", "parked"}) {
		t.Fatalf("denied in the project: %q %v", names, err)
	}

	// A kept process still offers the Skill, so a change must replace it. The
	// shared Codex service stays, as replacing it waits for other Chats.
	cfg := c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi"}
	host := &codexHost{home: home, skills: service.skills}
	thread := &codexLoadedThread{settings: codexSettingsStamp(filepath.Join(home, "config.toml")), skills: service.skills.disabledRevision()}
	if host.changedLocked(thread) {
		t.Fatal("an unchanged thread would reload")
	}
	before, shared := service.piLaunchFingerprint(cfg, home, env, home), service.codexLaunchFingerprint(cfg, home, env, home)
	if err := storage.providers.SetSkillDisabled(skillID("path\x00"+off), off, false); err != nil {
		t.Fatal(err)
	}
	if service.piLaunchFingerprint(cfg, home, env, home) == before || !host.changedLocked(thread) {
		t.Fatal("a process launched with other disabled Skills would be reused")
	}
	if service.codexLaunchFingerprint(cfg, home, env, home) != shared {
		t.Fatal("turning a Skill on holds up every Chat of the account")
	}
}

// A Skill turned off in an earlier version is known only by a hash until it is
// found. It must stay off meanwhile, without opening Settings first.
func TestEarlierDisabledSkillsApplyToProviderLaunch(t *testing.T) {
	t.Parallel()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".agents", "skills", "old", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("---\nname: old\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(home, "config.toml")
	if err := os.WriteFile(settings, []byte("[skills]\nlegacy_disabled_ids = ["+mcpJSON(skillID("path\x00"+path))+"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := newProviderSettingsStore(settings, home)
	if err := store.Error(); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": home}
	catalog := &SkillCatalog{storage: &SQLiteStorage{providers: store}, home: home, environment: func() map[string]string { return env }}
	for _, kind := range []string{"codex", "pi"} {
		launch := mcpLaunch{cleanup: func() {}}
		if err := catalog.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind}, home, env, &launch); err != nil {
			t.Fatal(err)
		}
		defer launch.cleanup()
		sent := strings.Join(launch.codex, "")
		if kind == "pi" && len(launch.arguments) == 2 {
			raw, _ := os.ReadFile(launch.arguments[1])
			sent = string(raw)
		}
		if !strings.Contains(sent, mcpJSON(path)) {
			t.Fatalf("%s was not told about the disabled Skill: %q", kind, sent)
		}
	}
}

// The installed CLIs must leave a disabled Skill out of the request they send.
func TestInstalledProvidersHideDisabledSkills(t *testing.T) {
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
			service, _, _, env := disabledSkillFixture(t)
			home, cwd := env["HOME"], t.TempDir()
			var mu sync.Mutex
			var sent strings.Builder
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				sent.Write(raw)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"fixture"}}`))
			}))
			defer model.Close()
			var args []string
			switch kind {
			case "claude":
				args = []string{"--print", "--model", "sonnet", "hi"}
				// Claude resolves this path itself, and Hearth has to merge the file.
				if err := os.WriteFile(filepath.Join(home, "mine.json"), []byte(`{"cleanupPeriodDays":30}`), 0600); err != nil {
					t.Fatal(err)
				}
				env["ANTHROPIC_BASE_URL"], env["ANTHROPIC_API_KEY"], env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = model.URL, "fixture", "1"
			case "codex":
				args = []string{"exec", "--skip-git-repo-check"}
				for _, value := range []string{`model_provider="fixture"`, `features.enable_request_compression=false`, `model_providers.fixture={name="fixture",base_url=` + mcpJSON(model.URL+"/v1") + `,wire_api="responses",request_max_retries=0,stream_max_retries=0}`} {
					args = append(args, "--config", value)
				}
			case "opencode":
				args = []string{"run", "--model", "fixture/m", "hi"}
				env["OPENCODE_DISABLE_AUTOUPDATE"], env["OPENCODE_PERMISSION"] = "1", `{"*":"allow"}`
				env["OPENCODE_CONFIG_CONTENT"] = "// mine\n" + mcpJSON(map[string]any{"provider": map[string]any{"fixture": map[string]any{"npm": "@ai-sdk/openai-compatible", "options": map[string]string{"baseURL": model.URL + "/v1", "apiKey": "fixture"}, "models": map[string]any{"m": map[string]string{"name": "m"}}}}})
			case "pi":
				args = []string{"--print", "--no-session", "--model", "fixture/m", "hi"}
				env["PI_SKIP_VERSION_CHECK"] = "1"
				models := mcpJSON(map[string]any{"providers": map[string]any{"fixture": map[string]any{"baseUrl": model.URL + "/v1", "api": "openai-completions", "apiKey": "fixture", "models": []map[string]string{{"id": "m"}}}}})
				dir := filepath.Join(home, ".pi", "agent")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(env map[string]string, extra ...string) string {
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				mu.Lock()
				sent.Reset()
				mu.Unlock()
				all := append(slices.Clone(extra), args...)
				if kind == "codex" {
					all = append(append(slices.Clone(args), extra...), "hi")
				}
				cmd := exec.CommandContext(ctx, binary, all...)
				cmd.Dir, cmd.Env = cwd, probeEnvironmentEntries(env)
				out, _ := cmd.CombinedOutput() // The fixture model refuses every request.
				mu.Lock()
				defer mu.Unlock()
				if !strings.Contains(sent.String(), "kept-skill") {
					t.Fatalf("the CLI did not offer its Skills: %s", out)
				}
				return sent.String()
			}
			if !strings.Contains(run(env), "off-skill") {
				t.Fatal("the fixture Skill is not loaded by default")
			}
			launch := mcpLaunch{cleanup: func() {}}
			if kind == "claude" {
				launch.arguments = []string{"--settings=~/mine.json"}
			}
			if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, BinaryPath: binary}, cwd, env, &launch); err != nil {
				t.Fatal(err)
			}
			defer launch.cleanup()
			extra := launch.arguments
			for _, value := range launch.codex {
				extra = append(extra, "--config", value)
			}
			if strings.Contains(run(env, extra...), "off-skill") {
				t.Fatal("the model was offered a disabled Skill")
			}
			if kind == "claude" {
				// The Composer must not suggest what the Chat would refuse.
				listed, err := service.skills.nativeComposerResources(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, BinaryPath: binary}, cwd, env, nil)
				has := func(name string) bool {
					return slices.ContainsFunc(listed, func(item c.ChatResource) bool { return item.Name == name })
				}
				if err != nil || !has("kept-skill") || has("off-skill-link") {
					t.Fatalf("Composer Skills: %+v %v", listed, err)
				}
			}
			if kind == "opencode" && strings.Contains(run(env), "parked") {
				t.Fatal("the model was offered a removed Skill")
			}
		})
	}
}

// Turning a Skill on or off must neither hold up other Chats until a running
// turn ends nor disturb that turn.
func TestDisabledSkillChangeKeepsRunningOpenCode(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Provider CLI check")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode unavailable")
	}
	service, storage, off, env := disabledSkillFixture(t)
	service.resources = NewWorktreeResources()
	defer service.openCodeHosts.stop("")
	cfg := c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", BinaryPath: binary, Enabled: true}
	env["OPENCODE_DISABLE_AUTOUPDATE"], env["OPENCODE_DISABLE_MODELS_FETCH"] = "1", "1"
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	acquire := func() (openCodeRequest, func(), <-chan struct{}) {
		t.Helper()
		var done <-chan struct{}
		request, release, err := service.acquireOpenCodeWorktree(ctx, cfg, cwd, env, &done)
		if err != nil {
			t.Fatal(err)
		}
		return request, release, done
	}
	running, releaseRunning, runningDone := acquire()
	var session struct{ ID string }
	if _, err := running(ctx, "POST", "/session", map[string]string{}, &session); err != nil {
		t.Fatal(err)
	}
	if err := storage.providers.SetSkillDisabled(skillID("path\x00"+off), off, false); err != nil {
		t.Fatal(err)
	}
	next, releaseNext, nextDone := acquire()
	if nextDone == runningDone {
		t.Fatal("the change did not reach the next turn")
	}
	var same struct{ ID string }
	if _, err := next(ctx, "GET", "/session/"+session.ID, nil, &same); err != nil || same.ID != session.ID {
		t.Fatalf("the next turn lost the conversation: %v", err)
	}
	if _, err := running(ctx, "GET", "/session/"+session.ID, nil, &same); err != nil {
		t.Fatalf("the change disturbed a running turn: %v", err)
	}
	releaseRunning()
	releaseNext()
	// The server that still denies the Skill serves Chats again after the change back.
	if err := storage.providers.SetSkillDisabled(skillID("path\x00"+off), off, true); err != nil {
		t.Fatal(err)
	}
	_, releaseLast, lastDone := acquire()
	defer releaseLast()
	if lastDone != runningDone {
		t.Fatal("the server that already has these Skills was not used again")
	}
}

// The selected Pi installation must own both discovery and every invoked Skill.
func TestPiComposerUsesSelectedWorktreeSkills(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in isolated Pi CLI check")
	}
	binary, err := exec.LookPath("pi")
	if err != nil {
		t.Skip("Pi CLI unavailable")
	}
	home, worktree := t.TempDir(), t.TempDir()
	relative := "selected-agent"
	for _, name := range []string{"first", "second"} {
		dir := filepath.Join(worktree, relative, "skills", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: Fixture skill\n---\nInstruction owned by " + name
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH"), "PI_CODING_AGENT_DIR": filepath.Join(worktree, relative)}
	db, _ := sqliteFixture(t)
	catalog := NewSkillCatalog(db, home, func() map[string]string { return env }, nil, nil, nil)
	cfg := c.ProviderInstanceConfig{Kind: "pi", InstanceID: "selected", BinaryPath: binary, AgentDir: &relative}
	for _, tc := range []struct{ body, command string }{
		{"/skill:first do this", "skill:first"}, {"use /skill:first and /skill:second", ""},
	} {
		prompt, command, err := catalog.resolveComposerInvocation(t.Context(), cfg, worktree, env, c.ChatSendInput{Content: tc.body}, tc.body)
		if err != nil || command != tc.command || command == "" && (!strings.Contains(prompt, "Instruction owned by first") || !strings.Contains(prompt, "Instruction owned by second")) {
			t.Fatalf("wrong skill dispatch: %q %q %v", prompt, command, err)
		}
	}
	// A draft may outlive its Skill. Re-discovery must not execute the removed instruction.
	if err := os.Remove(filepath.Join(worktree, relative, "skills", "first", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	body := "/skill:first run"
	if _, _, err := catalog.resolveComposerInvocation(t.Context(), cfg, worktree, env, c.ChatSendInput{Content: body}, body); err == nil {
		t.Fatal("a removed Skill was still executable")
	}
	if env["PI_CODING_AGENT_DIR"] != filepath.Join(worktree, relative) || env["PI_SKIP_VERSION_CHECK"] != "" {
		t.Fatal("discovery changed the launch environment")
	}
}
