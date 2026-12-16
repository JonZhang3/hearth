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
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/klauspost/compress/zstd"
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
		if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + path): path}, true); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}
	service := &ChatService{skills: &SkillCatalog{storage: storage, home: home, environment: func() map[string]string { return env }}}
	return service, storage, off, env
}

// skillCatalogRequests serves the fixture's catalog to the Claude instance only,
// so that no test starts an Agent installed on this computer.
func skillCatalogRequests(t *testing.T, service *ChatService, storage *SQLiteStorage) func(method string, params any) (any, error) {
	t.Helper()
	for _, kind := range []string{"claude", "opencode", "codex", "pi"} {
		if err := storage.UpsertProvider(c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: kind == "claude", BinaryPath: filepath.Join(service.skills.home, "missing"), LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	service.skills.changed = func() {}
	return func(method string, params any) (any, error) {
		raw, _ := json.Marshal(params)
		return service.skills.Handle(context.Background(), c.Request{Method: "provider.skills." + method, Params: raw})
	}
}

func listedSkill(t *testing.T, value any, err error, name string) c.DiscoveredSkill {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	skills := value.(c.SkillInventory).Skills
	index := slices.IndexFunc(skills, func(skill c.DiscoveredSkill) bool { return skill.Name == name })
	if index < 0 {
		return c.DiscoveredSkill{}
	}
	return skills[index]
}

// A group's switch must change every Skill it covers or none, and no other.
func TestSkillGroupSwitchChangesExactlyItsSkills(t *testing.T) {
	t.Parallel()
	service, storage, off, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	kept := filepath.Join(env["HOME"], ".agents", "skills", "kept-skill", "SKILL.md")
	ids := []string{skillID("path\x00" + off), skillID("path\x00" + kept)}
	if _, err := rpc("setEnabled", map[string]any{"skillIds": append(slices.Clone(ids), "gone"), "enabled": false}); err == nil || service.skills.disabled()(kept) {
		t.Fatalf("a group with a missing Skill was changed in part: %v", err)
	}
	for _, enabled := range []bool{true, false} {
		if _, err := rpc("setEnabled", map[string]any{"skillIds": ids, "enabled": enabled}); err != nil {
			t.Fatal(err)
		}
		disabled := service.skills.disabled()
		if disabled(off) == enabled || disabled(kept) == enabled {
			t.Fatalf("the group was not switched to %v", enabled)
		}
	}
	if disabled, _ := storage.providers.disabledSkills(); len(disabled) != 4 {
		t.Fatalf("a Skill outside the group changed: %q", disabled)
	}
}

// Deleting a Skill takes only its own directory, links and install record. The
// user's other Skills, and a checkout they only linked, stay.
func TestSkillRemovalKeepsEverythingElse(t *testing.T) {
	t.Parallel()
	service, storage, off, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	home, dir := env["HOME"], filepath.Dir(off)
	checkout := filepath.Join(home, "src", "my-skill")
	if err := os.MkdirAll(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "SKILL.md"), []byte("---\nname: my-skill\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(checkout, filepath.Join(home, ".claude", "skills", "my-skill")); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(home, ".agents", ".skill-lock.json")
	const others = `{
  "version": 3,
  "skills": {
    "kept-skill": {
      "source": "a/b",
      "sourceType": "github",
      "extra": [
        1
      ]
    }%s
  },
  "dismissed": {
    "x": true
  }
}`
	if err := os.WriteFile(lock, []byte(strings.Replace(others, "%s", `,
    "off-skill": {"source": "a/b", "sourceType": "github"}`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := rpc("list", nil)
	for _, name := range []string{"my-skill", "off-synced", "other"} {
		skill := listedSkill(t, value, err, name)
		if skill.ID == "" || skill.Removal != nil {
			t.Fatalf("%s is not the user's installed copy but can be deleted: %+v", name, skill)
		}
		if _, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID}); err == nil {
			t.Fatalf("%s was released for deletion", name)
		}
	}
	skill := listedSkill(t, value, err, "off-skill")
	if _, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID, "removal": c.SkillRemoval{Directories: []string{"~/.claude/skills/off-skill"}}}); err == nil {
		t.Fatal("a directory the user was not asked about was released for deletion")
	}
	prepared, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID, "removal": skill.Removal})
	if err != nil {
		t.Fatal(err)
	}
	paths := prepared.(map[string][]string)["paths"]
	if !slices.Equal(paths, []string{dir}) {
		t.Fatalf("deletes %q", paths)
	}
	for _, path := range []string{dir, filepath.Join(home, "src", "absent"), filepath.Join(home, ".agents", "skills")} {
		if _, err := rpc("finishRemoval", map[string]any{"paths": []string{path}}); err == nil {
			t.Fatalf("cleaned up after %s, which was not deleted", path)
		}
	}
	link := filepath.Join(home, ".claude", "skills", "off-skill-link")
	if _, err := os.Readlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(home, "trash")); err != nil {
		t.Fatal(err)
	}
	value, err = rpc("finishRemoval", map[string]any{"paths": paths})
	if listedSkill(t, value, err, "off-skill").ID != "" {
		t.Fatal("the deleted Skill is still listed")
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("a link to the deleted Skill is left: %v", err)
	}
	for _, name := range []string{"kept-skill", "my-skill"} {
		if _, err := os.Stat(filepath.Join(home, ".claude", "skills", name, "SKILL.md")); err != nil {
			t.Fatalf("another Skill was touched: %v", err)
		}
	}
	if raw, err := os.ReadFile(lock); err != nil || string(raw) != strings.Replace(others, "%s", "", 1) {
		t.Fatalf("install record: %v\n%s", err, raw)
	}
	if disabled, _ := storage.providers.disabledSkills(); slices.Contains(disabled, off) || len(disabled) != 2 {
		t.Fatalf("disabled Skills: %q", disabled)
	}
}

// Deleting a directory takes the Skills inside it along, and can leave a copy
// that Agents still load. The user must be told before confirming, and nothing
// may keep referring to what is gone.
func TestSkillRemovalReportsNestedAndKeptSkills(t *testing.T) {
	t.Parallel()
	service, storage, _, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	home := env["HOME"]
	claude, codex, shared := filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".agents", "skills")
	checkout := filepath.Join(home, "src", "bundle")
	for dir, name := range map[string]string{
		filepath.Join(shared, "bundle"): "bundle", filepath.Join(shared, "bundle", "qa"): "qa", checkout: "bundle",
	} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\n---\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(codex, 0700); err != nil {
		t.Fatal(err)
	}
	// Claude's link leads to the Skill through the one in Codex's directory.
	chain := [][2]string{
		{filepath.Join(shared, "bundle"), filepath.Join(codex, "bundle")}, {filepath.Join(codex, "bundle"), filepath.Join(claude, "bundle")},
		{filepath.Join(shared, "bundle", "qa"), filepath.Join(claude, "qa")}, {checkout, filepath.Join(claude, "bundle-dev")},
	}
	for _, link := range chain {
		if err := os.Symlink(link[0], link[1]); err != nil {
			t.Fatal(err)
		}
	}
	value, err := rpc("list", nil)
	skill := listedSkill(t, value, err, "bundle")
	want := &c.SkillRemoval{Directories: []string{"~/.agents/skills/bundle"}, Includes: []string{"qa"}, Keeps: []string{"~/src/bundle"}}
	if !reflect.DeepEqual(skill.Removal, want) {
		t.Fatalf("the user is told %+v, want %+v", skill.Removal, want)
	}
	if _, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID, "removal": c.SkillRemoval{Directories: want.Directories}}); err == nil {
		t.Fatal("a Skill inside the directory was released for deletion unseen")
	}
	prepared, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID, "removal": skill.Removal})
	if err != nil {
		t.Fatal(err)
	}
	paths := prepared.(map[string][]string)["paths"]
	if len(paths) != 1 {
		t.Fatalf("deletes %q", paths)
	}
	if err := os.Rename(paths[0], filepath.Join(home, "trash")); err != nil {
		t.Fatal(err)
	}
	value, err = rpc("finishRemoval", map[string]any{"paths": paths})
	if listedSkill(t, value, err, "bundle").ID == "" {
		t.Fatal("the copy that stays is not listed")
	}
	for _, link := range chain[:3] {
		if _, err := os.Lstat(link[1]); !os.IsNotExist(err) {
			t.Fatalf("a link to the deleted Skill is left: %s %v", link[1], err)
		}
	}
	if _, err := os.Stat(filepath.Join(claude, "bundle-dev", "SKILL.md")); err != nil {
		t.Fatalf("the copy that stays was touched: %v", err)
	}
}

// A Skill offered for cleanup as unused must not have a use that Hearth missed
// or forgot: Agents append to sessions, and delete old ones.
func TestSkillUsageSurvivesAppendedAndDeletedSessions(t *testing.T) {
	t.Parallel()
	service, storage, off, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	home := env["HOME"]
	cache := filepath.Join(home, "caches", "skill-usage.json")
	session := filepath.Join(home, ".claude", "projects", "p", "s.jsonl")
	rollout := filepath.Join(home, ".codex", "sessions", "2026", "01", "02", "r.jsonl")
	for _, path := range []string{session, rollout} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	appendLine := func(path, text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err = f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	// restart reads the sessions as a newly started Runtime does.
	restart := func() func(name string) string {
		t.Helper()
		service.skills.TrackUsage(t.Context(), cache)
		value, err := rpc("list", nil)
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !value.(c.SkillInventory).UsageReady; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the sessions were never read")
			}
			if value, err = rpc("list", nil); err != nil {
				t.Fatal(err)
			}
		}
		return func(name string) string { return listedSkill(t, value, nil, name).LastUsedAt }
	}
	claude := func(day, name string) string {
		return `{"type":"assistant","timestamp":"2026-01-` + day + `T00:00:00.000Z","message":{"role":"assistant","content":[{"type":"tool_use","name":"Skill","input":{"skill":"` + name + `"}}]}}`
	}
	// Text that shows a call, such as a printed session, is not a use.
	quoted, _ := json.Marshal(claude("09", "off-synced"))
	appendLine(session, `{"type":"user","timestamp":"2026-01-09T00:00:00Z","message":{"role":"user","content":[{"type":"tool_result","content":`+string(quoted)+`}]}}`+"\n"+claude("02", "kept-skill")+"\n")
	used := restart()
	if used("kept-skill") != "2026-01-02T00:00:00Z" || used("off-synced") != "" {
		t.Fatalf("first read: kept %q, synced %q", used("kept-skill"), used("off-synced"))
	}
	// Claude is still writing the last line when it is first read.
	line := claude("05", "kept-skill") + "\n"
	appendLine(session, strings.Repeat("x", maxSkillUseLine+10)+"\n"+line[:40])
	if used = restart(); used("kept-skill") != "2026-01-02T00:00:00Z" {
		t.Fatalf("unfinished line: %q", used("kept-skill"))
	}
	appendLine(session, line[40:])
	appendLine(rollout, `{"type":"response_item","timestamp":"2026-01-07T00:00:00Z","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"cat `+off+`\"}"}}`+"\n")
	if used = restart(); used("kept-skill") != "2026-01-05T00:00:00Z" || used("off-skill") != "2026-01-07T00:00:00Z" {
		t.Fatalf("appended uses: kept %q, off %q", used("kept-skill"), used("off-skill"))
	}
	// Claude records the name of the link a Skill is installed under.
	appendLine(session, claude("08", "off-skill-link")+"\n")
	// Codex compresses old sessions. Paths can be quoted or escaped for spaces.
	spaced := filepath.Join(home, ".claude", "skills", "my spaced")
	if err := os.MkdirAll(spaced, 0700); err != nil {
		t.Fatal(err)
	}
	spacedFile := filepath.Join(spaced, "SKILL.md")
	if err := os.WriteFile(spacedFile, []byte("---\nname: spaced\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Unpacking a Skill keeps its old date, but it was installed just now.
	old := time.Now().AddDate(-1, 0, 0)
	if err := os.Chtimes(spacedFile, old, old); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		value, err := rpc("list", nil)
		added, _ := time.Parse(time.RFC3339, listedSkill(t, value, err, "spaced").AddedAt)
		if time.Since(added) > time.Hour {
			t.Fatalf("a Skill installed now was added %s", added)
		}
	}
	for _, item := range [][2]string{{"10", `cat '` + spacedFile + `'`}, {"11", "cat " + strings.ReplaceAll(spacedFile, " ", `\ `)}} {
		day, command := item[0], item[1]
		arguments, _ := json.Marshal(map[string]string{"cmd": command})
		line, _ := json.Marshal(map[string]any{"type": "response_item", "timestamp": "2026-01-" + day + "T00:00:00Z", "payload": map[string]string{"type": "function_call", "name": "exec_command", "arguments": string(arguments)}})
		encoder, _ := zstd.NewWriter(nil)
		path := filepath.Join(filepath.Dir(rollout), day+".jsonl.zst")
		if err := os.WriteFile(path, encoder.EncodeAll(append(line, '\n'), nil), 0600); err != nil {
			t.Fatal(err)
		}
		if used = restart(); used("spaced") != "2026-01-"+day+"T00:00:00Z" {
			t.Fatalf("compressed session with %s: %q", command, used("spaced"))
		}
	}
	if used("off-skill") != "2026-01-08T00:00:00Z" {
		t.Fatalf("use by its link's name: %q", used("off-skill"))
	}
	// A source that can never be read must not hide the rest, but be named.
	broken := filepath.Join(filepath.Dir(rollout), "broken.jsonl.zst")
	if err := os.WriteFile(broken, []byte("not compressed"), 0600); err != nil {
		t.Fatal(err)
	}
	used = restart()
	value, err := rpc("list", nil)
	if err != nil || used("spaced") == "" || len(value.(c.SkillInventory).UsageFailures) != 1 {
		t.Fatalf("an unreadable session: %v %+v", err, value.(c.SkillInventory).UsageFailures)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(session); err != nil {
		t.Fatal(err)
	}
	if used = restart(); used("kept-skill") != "2026-01-05T00:00:00Z" {
		t.Fatalf("a use was forgotten with its session: %q", used("kept-skill"))
	}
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
	// Claude resolves some of its paths against the file's directory.
	conf := filepath.Join(home, "my [conf]")
	if err := os.Mkdir(conf, 0700); err != nil {
		t.Fatal(err)
	}
	private := `{"env":{"ANTHROPIC_API_KEY":"secret"},"permissions":{"deny":["Read(/secret/**)","Edit(//etc/x)","Read(./a)","Bash(/bin/x)"]},` +
		`"sandbox":{"filesystem":{"denyRead":["keys","/abs","~/h"]},"credentials":{"files":[{"path":"./token","mode":"deny"}]}}}`
	if err := os.WriteFile(filepath.Join(conf, "private.json"), []byte(private), 0600); err != nil {
		t.Fatal(err)
	}
	launch := mcpLaunch{arguments: []string{"--settings=~/my [conf]/private.json"}, cleanup: func() {}}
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
	if runtime.GOOS != "windows" {
		var paths struct {
			Permissions struct{ Deny []string }
			Sandbox     struct {
				Filesystem  struct{ DenyRead []string }
				Credentials struct{ Files []struct{ Path string } }
			}
		}
		if err := json.Unmarshal(raw, &paths); err != nil {
			t.Fatal(err)
		}
		rules := []string{"Read(/" + home + "/my ?conf?/secret/**)", "Edit(//etc/x)", "Read(./a)", "Bash(/bin/x)"}
		if !slices.Equal(paths.Permissions.Deny[:4], rules) || !slices.Equal(paths.Sandbox.Filesystem.DenyRead, []string{conf + "/keys", "/abs", "~/h"}) || paths.Sandbox.Credentials.Files[0].Path != conf+"/token" {
			t.Fatalf("the copy restricts other files than the original: %s", raw)
		}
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
	denied := `"skill**":{"off-skill":"deny","off-synced":"deny","parked":"deny"}`
	if got, want := openCode["OPENCODE_CONFIG_CONTENT"], `{"permission":{"skill":"deny","bash":{"git push *": "allow", "git *": "deny"},`+denied+`}}`; strings.ReplaceAll(got, ": ", ":") != strings.ReplaceAll(want, ": ", ":") {
		t.Fatalf("OpenCode configuration:\n%s\nwant:\n%s", got, want)
	}
	openCode["OPENCODE_CONFIG_CONTENT"] = `{"permission":"ask"}`
	apply("opencode", openCode)
	if got := openCode["OPENCODE_CONFIG_CONTENT"]; got != `{"permission":{"*":"ask",`+denied+`}}` {
		t.Fatalf("OpenCode configuration: %s", got)
	}
	openCode["OPENCODE_PERMISSION"] = `{"*":"allow"}`
	apply("opencode", openCode)
	if got := openCode["OPENCODE_PERMISSION"]; got != `{"*":"allow","skill**":{"off-skill":"deny","off-synced":"deny","parked":"deny"}}` {
		t.Fatalf("a later rule allows the Skill again: %s", got)
	}

	// An agent's own rules come after the general ones and would allow the
	// Skill again, wherever the agent is configured.
	project := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(project, ".git", "HEAD"), "")
	write(filepath.Join(project, ".opencode", "agent", "team", "writer.md"), "---\npermission: allow\n---\n")
	write(filepath.Join(project, "opencode.jsonc"), `{"mode":{"old":{"permission":{"skill":"allow"}}},} // mine`)
	agents := maps.Clone(env)
	agents["OPENCODE_CONFIG_CONTENT"] = `{"agent":{"build":{"permission":"allow"}}}`
	launch = mcpLaunch{cleanup: func() {}}
	if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: "opencode"}, project, agents, &launch); err != nil {
		t.Fatal(err)
	}
	if got, want := agents["OPENCODE_CONFIG_CONTENT"], `{"agent":{"build":{"permission":{"*":"allow",`+denied+`}},"team/writer":{"permission":{`+denied+`}}},"permission":{`+denied+`},"mode":{"old":{"permission":{`+denied+`}}}}`; got != want {
		t.Fatalf("OpenCode agents:\n%s\nwant:\n%s", got, want)
	}

	// OpenCode knows Skills by name. An enabled one of that name stays, in any
	// directory OpenCode loads, and so does one also linked from the trash.
	deniedIn := func(cwd string) []string {
		t.Helper()
		rules, err := service.skills.openCodeDenied(t.Context(), c.ProviderInstanceConfig{Kind: "opencode"}, cwd, env)
		if err != nil {
			t.Fatal(err)
		}
		return rules.denied
	}
	const skill = "---\nname: off-skill\n---\n"
	for _, own := range []string{
		filepath.Join(project, ".opencode", "skills"), filepath.Join(project, ".claude", "skills"),
		filepath.Join(home, ".config", "opencode", "skill"), filepath.Join(home, ".opencode", "skills"),
	} {
		write(filepath.Join(own, "mine", "SKILL.md"), skill)
		if names := deniedIn(filepath.Join(project, "sub")); !slices.Equal(names, []string{"off-synced", "parked"}) {
			t.Fatalf("denied with an enabled copy in %s: %q", own, names)
		}
		if err := os.RemoveAll(own); err != nil {
			t.Fatal(err)
		}
	}
	checkout := filepath.Join(home, "src", "linked")
	write(filepath.Join(checkout, "SKILL.md"), "---\nname: linked\n---\n")
	write(filepath.Join(home, ".claude", "skills", ".trash", "2", "note"), "")
	for _, link := range []string{".trash/2/linked", "linked"} {
		if err := os.Symlink(checkout, filepath.Join(home, ".claude", "skills", filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	if names := deniedIn(project); !slices.Equal(names, []string{"off-skill", "off-synced", "parked"}) {
		t.Fatalf("a Skill linked again after its removal is denied: %q", names)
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
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + off): off}, false); err != nil {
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
				if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), []byte(`{"agent":{"build":{"permission":{"skill":"allow"}}}}`), 0600); err != nil {
					t.Fatal(err)
				}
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
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + off): off}, false); err != nil {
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
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + off): off}, true); err != nil {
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
