package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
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
	if err := createAccountLink(filepath.Dir(path), filepath.Join(local, "shared")); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(home, "hearth.sqlite")
	storage, err := OpenSQLiteStorage(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	for _, kind := range []string{"claude", "opencode", "codex", "pi"} {
		cfg := c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: true, BinaryPath: filepath.Join(home, "missing-"+kind), LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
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
	claude := c.ProviderInstanceConfig{InstanceID: "claude-isolated", Kind: "claude", DisplayName: "Isolated Claude", Enabled: true, BinaryPath: "claude", LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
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
		if err := createAccountLink(filepath.Join(home, ".agents", "skills", target), filepath.Join(home, ".claude", "skills", link)); err != nil {
			t.Fatal(err)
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
	// Claude takes its home from USERPROFILE on Windows.
	env := map[string]string{"HOME": home, "USERPROFILE": home, "PATH": os.Getenv("PATH")}
	service := &ChatService{skills: &SkillCatalog{storage: storage, home: home, environment: func() map[string]string { return env }}}
	return service, storage, off, env
}

// skillCatalogRequests serves the fixture's catalog to the Claude instance only,
// so that no test starts an Agent installed on this computer.
func skillCatalogRequests(t *testing.T, service *ChatService, storage *SQLiteStorage) func(method string, params any) (any, error) {
	t.Helper()
	for _, kind := range []string{"claude", "opencode", "codex", "pi"} {
		if err := storage.UpsertProvider(c.ProviderInstanceConfig{InstanceID: kind, Kind: kind, DisplayName: kind, Enabled: kind == "claude", BinaryPath: filepath.Join(service.skills.home, "missing"), LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}); err != nil {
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
	if err := createAccountLink(checkout, filepath.Join(home, ".claude", "skills", "my-skill")); err != nil {
		t.Fatal(err)
	}
	// Other applications link to the same Skill, and keep things of their own.
	windsurf, kiro := filepath.Join(home, ".codeium", "windsurf", "skills"), filepath.Join(home, ".kiro", "skills")
	for link, target := range map[string]string{
		filepath.Join(windsurf, "off-skill"):  dir,
		filepath.Join(kiro, "off-skill"):      filepath.Join("..", "..", ".codeium", "windsurf", "skills", "off-skill"),
		filepath.Join(kiro, "kept-skill"):     filepath.Join("..", "..", ".agents", "skills", "kept-skill"),
		filepath.Join(windsurf, "my-skill"):   checkout,
		filepath.Join(windsurf, "own", "ref"): dir,
	} {
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		// A junction, which Windows links with instead, has no relative target.
		if !filepath.IsAbs(target) && !accountFileLinks() {
			target = filepath.Join(filepath.Dir(link), target)
		}
		if err := createAccountLink(target, link); err != nil {
			t.Fatal(err)
		}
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
	if want := []string{"~/.claude/skills/off-skill-link", "~/.codeium/windsurf/skills/off-skill", "~/.kiro/skills/off-skill"}; !slices.Equal(skill.Removal.Links, want) {
		t.Fatalf("asks about the links %q", skill.Removal.Links)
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
	for _, link := range []string{link, filepath.Join(windsurf, "off-skill"), filepath.Join(kiro, "off-skill")} {
		if _, err := os.Lstat(link); !os.IsNotExist(err) {
			t.Fatalf("a link to the deleted Skill is left: %v", err)
		}
	}
	for _, link := range []string{filepath.Join(kiro, "kept-skill"), filepath.Join(windsurf, "my-skill"), filepath.Join(windsurf, "own", "ref")} {
		if _, err := os.Readlink(link); err != nil {
			t.Fatalf("another application's link was touched: %v", err)
		}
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
		if err := createAccountLink(link[0], link[1]); err != nil {
			t.Fatal(err)
		}
	}
	value, err := rpc("list", nil)
	skill := listedSkill(t, value, err, "bundle")
	want := &c.SkillRemoval{Directories: []string{"~/.agents/skills/bundle"}, Links: []string{"~/.claude/skills/bundle", "~/.claude/skills/qa", "~/.codex/skills/bundle"}, Includes: []string{"qa"}, Keeps: []string{"~/src/bundle"}}
	if !reflect.DeepEqual(skill.Removal, want) {
		t.Fatalf("the user is told %+v, want %+v", skill.Removal, want)
	}
	if _, err := rpc("prepareRemoval", map[string]any{"skillId": skill.ID, "removal": c.SkillRemoval{Directories: want.Directories, Links: want.Links}}); err == nil {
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

// skillUpdateOrigin makes a repository for installed Skills, with helpers to
// run Git in it and to write and read files.
func skillUpdateOrigin(t *testing.T, service *ChatService, origin string) (git func(...string) string, write func(path, text string), read func(string) string) {
	t.Helper()
	git = func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", origin, "-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write = func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read = func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if err := os.MkdirAll(origin, 0700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("config", "uploadpack.allowFilter", "true")
	git("config", "uploadpack.allowAnySHA1InWant", "true")
	// The repository stands in for GitHub. Git may be set to refuse file URLs.
	write(filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(origin))), ".gitconfig"), "[protocol \"file\"]\n\tallow = always\n")
	service.skills.updates.origin = "file://" + filepath.ToSlash(filepath.Dir(filepath.Dir(origin))) + "/"
	return git, write, read
}

// The skills CLI copies what a link in the repository leads to and, from the
// root of some repositories, SKILL.md alone. An update must install the same,
// or it reports changes nobody made and brings files nobody installed. One
// that fails must leave every copy and the record as they were.
func TestSkillUpdateMatchesTheInstaller(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	service, storage, off, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	home, dir := env["HOME"], filepath.Dir(off)
	origin := filepath.Join(home, "origin", "a", "b.git")
	git, write, read := skillUpdateOrigin(t, service, origin)
	const first, second, kept = "---\nname: off-skill\n---\none\n", "---\nname: off-skill\n---\ntwo\n", "---\nname: kept-skill\n---\n"
	write(filepath.Join(origin, "SKILL.md"), kept+"one\n")
	write(filepath.Join(origin, "docs", "guide", "a.md"), "guide\n")
	write(filepath.Join(origin, "docs", "b.md"), "shared\n")
	write(filepath.Join(origin, "skills", "off", "SKILL.md"), first)
	for link, target := range map[string]string{
		"shared.md": "../../docs/b.md", "guide": "../../docs/guide", "loop": ".", "gone.md": "missing.md", "evil.md": filepath.Join(home, "secret"),
	} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(origin, "skills", "off", link)); err != nil {
			t.Skip(err)
		}
	}
	commit := func() {
		t.Helper()
		git("add", "-A")
		git("commit", "-q", "-m", "x")
	}
	commit()
	root, shared := filepath.Join(home, ".agents", "skills", "kept-skill"), filepath.Join(dir, "shared.md")
	lock := filepath.Join(home, ".agents", ".skill-lock.json")
	write(lock, `{"version":3,"skills":{
		"off-skill":{"source":"a/b","sourceType":"github","skillPath":"skills/off/SKILL.md","skillFolderHash":"`+git("rev-parse", "HEAD:skills/off")+`"},
		"kept-skill":{"source":"a/b","sourceType":"github","skillPath":"SKILL.md","skillFolderHash":"`+git("rev-parse", "HEAD^{tree}")+`"}}}`)
	other := filepath.Join(home, ".codex", "skills", "off-skill")
	for _, dir := range []string{dir, other} {
		write(filepath.Join(dir, "SKILL.md"), first)
		write(filepath.Join(dir, "shared.md"), "shared\n")
		write(filepath.Join(dir, "guide", "a.md"), "guide\n")
	}
	write(filepath.Join(root, "SKILL.md"), kept+"one\n")
	check := func(name string) c.DiscoveredSkill {
		t.Helper()
		value, err := rpc("checkUpdates", map[string]any{"forceReload": true})
		skill := listedSkill(t, value, err, name)
		if skill.Update == nil {
			t.Fatalf("%s has no update status", name)
		}
		return skill
	}

	write(filepath.Join(origin, "skills", "off", "SKILL.md"), second)
	write(filepath.Join(origin, "src", "main.go"), "package main\n")
	commit()
	if skill := check("kept-skill"); skill.Update.Status != "current" {
		t.Fatalf("files that are not installed count as an update: %+v", skill.Update)
	}
	skill := check("off-skill")
	if skill.Update.Status != "available" || len(skill.Update.Modified) != 0 || skill.Update.Unverified {
		t.Fatalf("linked files count as local changes: %+v", skill.Update)
	}
	write(filepath.Join(dir, "node_modules", "x", "1.js"), "1\n")
	write(filepath.Join(dir, "node_modules", "y", "2.js"), "2\n")
	write(filepath.Join(dir, "guide", "a.md"), "mine\n")
	if skill = check("off-skill"); !slices.Equal(skill.Update.Modified, []string{"~/.agents/skills/off-skill/node_modules"}) || !skill.Update.Unverified {
		t.Fatalf("a file whose old version is unknown, and a directory of the user's: %+v", skill.Update)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		// The first copy can be replaced, and the second cannot.
		if err := os.Chmod(filepath.Dir(other), 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(other), 0700) })
		before := read(lock)
		if _, err := rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update}); err == nil {
			t.Fatal("an update that could not finish succeeded")
		}
		if read(off) != first || read(filepath.Join(dir, "guide", "a.md")) != "mine\n" || read(filepath.Join(other, "SKILL.md")) != first || read(lock) != before {
			t.Fatal("a failed update changed the Skill")
		}
		if err := os.Chmod(filepath.Dir(other), 0700); err != nil {
			t.Fatal(err)
		}
	}
	value, err := rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update})
	if skill = listedSkill(t, value, err, "off-skill"); skill.Update.Status != "current" {
		t.Fatalf("after the update: %+v", skill.Update)
	}
	for _, dir := range []string{dir, other} {
		if read(filepath.Join(dir, "SKILL.md")) != second || read(filepath.Join(dir, "shared.md")) != "shared\n" || read(filepath.Join(dir, "guide", "a.md")) != "guide\n" {
			t.Fatal("the new version is not complete")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
			t.Fatalf("installed more than the installer does: %v %v", entries, err)
		}
	}
	if info, err := os.Lstat(shared); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("a link was installed: %v", err)
	}
	for _, left := range []string{".agents", ".codex"} {
		if left, _ := filepath.Glob(filepath.Join(home, left, ".hearth-skill-*")); len(left) != 0 {
			t.Fatalf("left behind: %q", left)
		}
	}

	write(filepath.Join(origin, "SKILL.md"), kept+"two\n")
	commit()
	skill = check("kept-skill")
	if skill.Update.Status != "available" || len(skill.Update.Modified) != 0 {
		t.Fatalf("a newer version at the root: %+v", skill.Update)
	}
	if _, err := rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update}); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 || read(filepath.Join(root, "SKILL.md")) != kept+"two\n" {
		t.Fatalf("installed the repository into the Skill: %v %v", entries, err)
	}

	// The user deletes a Skill while the repositories are read.
	environment, calls := service.skills.environment, 0
	service.skills.environment = func() map[string]string {
		if calls++; calls == 2 {
			if err := os.RemoveAll(dir); err != nil {
				t.Error(err)
			}
			if err := os.RemoveAll(other); err != nil {
				t.Error(err)
			}
		}
		return environment()
	}
	value, err = rpc("checkUpdates", map[string]any{"forceReload": true})
	if skill := listedSkill(t, value, err, "off-skill"); calls < 2 || skill.ID != "" {
		t.Fatalf("a deleted Skill came back: %+v", skill)
	}
}

// An update replaces files the user may have changed. It must install exactly
// the repository's version, never overwrite a change the user was not asked
// about, and keep the Skill and everything else as it is when it fails.
func TestSkillUpdateKeepsLocalChanges(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	service, storage, off, env := disabledSkillFixture(t)
	rpc := skillCatalogRequests(t, service, storage)
	home, dir := env["HOME"], filepath.Dir(off)
	origin := filepath.Join(home, "origin", "a", "b.git")
	git, write, read := skillUpdateOrigin(t, service, origin)
	const first, second = "---\nname: off-skill\n---\none\n", "---\nname: off-skill\n---\ntwo\n"
	write(filepath.Join(origin, "skills", "off", "SKILL.md"), first)
	write(filepath.Join(origin, "skills", "off", "old.md"), "old\n")
	commit := func() {
		t.Helper()
		git("add", "-A")
		git("commit", "-q", "-m", "x")
	}
	commit()
	installed := git("rev-parse", "HEAD:skills/off")
	lock := filepath.Join(home, ".agents", ".skill-lock.json")
	write(lock, `{"version":3,"skills":{"off-skill":{"source":"a/b","sourceType":"github","skillPath":"skills/off/SKILL.md","skillFolderHash":"`+installed+`","extra":1},"gone":{"source":"a/b","sourceType":"github"}}}`)
	write(off, first)
	write(filepath.Join(dir, "old.md"), "old\n")
	check := func() c.DiscoveredSkill {
		t.Helper()
		value, err := rpc("checkUpdates", map[string]any{"forceReload": true})
		skill := listedSkill(t, value, err, "off-skill")
		if skill.Update == nil {
			t.Fatal("the installed Skill has no update status")
		}
		return skill
	}
	if skill := check(); skill.Update.Status != "current" {
		t.Fatalf("the installed version is the latest: %+v", skill.Update)
	}

	write(filepath.Join(origin, "skills", "off", "SKILL.md"), second)
	write(filepath.Join(origin, "skills", "off", "scripts", "run.sh"), "run\n")
	if err := os.Chmod(filepath.Join(origin, "skills", "off", "scripts", "run.sh"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(origin, "skills", "off", "old.md")); err != nil {
		t.Fatal(err)
	}
	commit()
	skill := check()
	if skill.Update.Status != "available" || len(skill.Update.Modified) != 0 || skill.Update.Unverified {
		t.Fatalf("a newer version without local changes: %+v", skill.Update)
	}
	// Another installer brought the same version without Hearth's record. Those
	// files are not the user's changes.
	write(off, second)
	write(filepath.Join(dir, "scripts", "run.sh"), "run\n")
	if err := os.Remove(filepath.Join(dir, "old.md")); err != nil {
		t.Fatal(err)
	}
	if skill := check(); skill.Update.Status != "current" {
		t.Fatalf("the files are the latest version: %+v", skill.Update)
	}
	write(off, first)
	if err := os.RemoveAll(filepath.Join(dir, "scripts")); err != nil {
		t.Fatal(err)
	}
	if skill = check(); skill.Update.Status != "available" {
		t.Fatalf("the files are an older version: %+v", skill.Update)
	}
	// The user edits the Skill after the check that found no changes.
	write(filepath.Join(dir, "old.md"), "mine\n")
	write(filepath.Join(dir, "notes.md"), "mine\n")
	if _, err := rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update}); err == nil {
		t.Fatal("overwrote a change the user was not asked about")
	}
	if read(off) != first || read(filepath.Join(dir, "notes.md")) != "mine\n" {
		t.Fatal("a refused update changed the Skill")
	}
	value, err := rpc("list", nil)
	skill = listedSkill(t, value, err, "off-skill")
	if !slices.Equal(skill.Update.Modified, []string{"~/.agents/skills/off-skill/notes.md", "~/.agents/skills/off-skill/old.md"}) {
		t.Fatalf("local changes: %+v", skill.Update)
	}
	// A link in the repository could lead to any file on this computer. Windows
	// makes one only with Developer Mode.
	if accountFileLinks() {
		if err := os.Symlink(filepath.Join(home, "secret"), filepath.Join(origin, "skills", "off", "evil.md")); err != nil {
			t.Fatal(err)
		}
		commit()
	}
	// Codex is turned off, but the installer's record covers its copy as well.
	other := filepath.Join(home, ".codex", "skills", "off-skill", "SKILL.md")
	write(other, first)
	value, err = rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update})
	skill = listedSkill(t, value, err, "off-skill")
	if skill.Update.Status != "current" || skill.Enabled {
		t.Fatalf("after the update: enabled %v, %+v", skill.Enabled, skill.Update)
	}
	if read(off) != second || read(other) != second {
		t.Fatal("the new version was not installed")
	}
	if info, err := os.Stat(filepath.Join(dir, "scripts", "run.sh")); err != nil || runtime.GOOS != "windows" && info.Mode()&0100 == 0 {
		t.Fatalf("a script cannot run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.md")); !os.IsNotExist(err) {
		t.Fatal("a file the new version dropped is left")
	}
	if _, err := os.Lstat(filepath.Join(dir, "evil.md")); !os.IsNotExist(err) {
		t.Fatalf("installed a link out of the Skill: %v", err)
	}
	var record struct {
		Skills map[string]struct {
			SkillFolderHash string
			Extra           int
		}
	}
	if err := json.Unmarshal([]byte(read(lock)), &record); err != nil {
		t.Fatal(err)
	}
	if got := record.Skills["off-skill"]; got.SkillFolderHash != git("rev-parse", "HEAD:skills/off") || got.Extra != 1 || len(record.Skills) != 2 {
		t.Fatalf("install record: %s", read(lock))
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".agents", ".hearth-skill-*")); len(left) != 0 {
		t.Fatalf("left behind: %q", left)
	}

	// Without a recorded version nobody knows what the user changed.
	write(lock, strings.Replace(read(lock), record.Skills["off-skill"].SkillFolderHash, "", 1))
	if skill := check(); skill.Update.Status != "current" {
		t.Fatalf("the files are the latest version: %+v", skill.Update)
	}
	if err := os.RemoveAll(filepath.Dir(other)); err != nil {
		t.Fatal(err)
	}
	write(off, first)
	if skill := check(); skill.Update.Status != "available" || !skill.Update.Unverified {
		t.Fatalf("unknown local changes: %+v", skill.Update)
	}
	// A Skill moved within its repository has no update, but is not current.
	write(lock, strings.Replace(read(lock), "skills/off/", "moved/", 1))
	if skill := check(); skill.Update.Status != "error" || skill.Update.Reason != skillRemotePathMissing {
		t.Fatalf("a moved Skill: %+v", skill.Update)
	}
	// The directory leads to a checkout the user works in.
	write(lock, strings.Replace(read(lock), "moved/", "skills/off/", 1))
	checkout := filepath.Join(home, "src", "off-skill")
	write(filepath.Join(checkout, "SKILL.md"), first)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := createAccountLink(checkout, dir); err != nil {
		t.Fatal(err)
	}
	skill = check()
	if _, err := rpc("update", map[string]any{"skillId": skill.ID, "update": skill.Update}); err == nil || skill.Update.Status != "unsupported" || read(filepath.Join(checkout, "SKILL.md")) != first {
		t.Fatalf("replaced the user's checkout: %v %+v", err, skill.Update)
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
	// codex is a line of a rollout in which Codex runs command.
	codex := func(day, command string) string {
		arguments, _ := json.Marshal(map[string]string{"cmd": command})
		line, _ := json.Marshal(map[string]any{"type": "response_item", "timestamp": "2026-01-" + day + "T00:00:00Z", "payload": map[string]string{"type": "function_call", "name": "exec_command", "arguments": string(arguments)}})
		return string(line) + "\n"
	}
	appendLine(rollout, codex("07", "cat "+off))
	if used = restart(); used("kept-skill") != "2026-01-05T00:00:00Z" || used("off-skill") != "2026-01-07T00:00:00Z" {
		t.Fatalf("appended uses: kept %q, off %q", used("kept-skill"), used("off-skill"))
	}
	// OpenCode 2 records the folder, whatever name the Skill gives itself.
	named := filepath.Join(home, ".agents", "skills", "pdf-tools", "SKILL.md")
	database := filepath.Join(home, ".local", "share", "opencode", "opencode.db")
	for _, path := range []string{named, database} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(named, []byte("---\nname: pdf\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE session_part(type TEXT, data TEXT, time_created INTEGER, time_updated INTEGER);
		INSERT INTO session_part VALUES('tool','{"name":"skill","state":{"input":{"id":"pdf-tools"}}}',1767744000000,1767744000000)`)
	if err = cmp.Or(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	if used = restart(); used("pdf") != "2026-01-07T00:00:00Z" {
		t.Fatalf("use by its folder's name: %q", used("pdf"))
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
	escaped := "cat " + strings.ReplaceAll(spacedFile, " ", `\ `)
	if runtime.GOOS == "windows" { // A backslash escapes no space there.
		escaped = `type "` + spacedFile + `"`
	}
	for _, item := range [][2]string{{"10", `cat '` + spacedFile + `'`}, {"11", escaped}} {
		day, command := item[0], item[1]
		encoder, _ := zstd.NewWriter(nil)
		path := filepath.Join(filepath.Dir(rollout), day+".jsonl.zst")
		if err := os.WriteFile(path, encoder.EncodeAll([]byte(codex(day, command)), nil), 0600); err != nil {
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
		if err := createAccountLink(checkout, filepath.Join(home, ".claude", "skills", filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	if names := deniedIn(project); !slices.Equal(names, []string{"off-skill", "off-synced", "parked"}) {
		t.Fatalf("a Skill linked again after its removal is denied: %q", names)
	}

	// Antigravity gets a folder that excludes a Skill by the name of its folder. One
	// it cannot exclude, or that shares the name with an enabled one, is named.
	antigravityLaunch := func(cwd string) (exclude []string, rule string, added bool) {
		t.Helper()
		launch := mcpLaunch{cleanup: func() {}}
		if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: "antigravity", InstanceID: "antigravity"}, cwd, env, &launch); err != nil {
			t.Fatal(err)
		}
		folders, _ := filepath.Glob(filepath.Join(home, "antigravity", "*"))
		if len(folders) != 1 {
			t.Fatalf("one project has the folders %q", folders)
		}
		if added = len(launch.arguments) > 0; added && !slices.Equal(launch.arguments, []string{"--add-dir", folders[0]}) {
			t.Fatalf("Antigravity arguments: %q", launch.arguments)
		}
		raw, err := os.ReadFile(filepath.Join(folders[0], ".agents", "skills.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct{ Exclude []string }
		if err := json.Unmarshal(raw, &manifest); err != nil || manifest.Exclude == nil {
			t.Fatalf("Antigravity manifest %s: %v", raw, err)
		}
		text, err := os.ReadFile(filepath.Join(folders[0], ".agents", "rules", "hearth.md"))
		if err != nil {
			t.Fatal(err)
		}
		return manifest.Exclude, string(text), added
	}
	antigravityProject := t.TempDir()
	if exclude, rule, added := antigravityLaunch(antigravityProject); !added || !slices.Equal(exclude, []string{"off-skill"}) || strings.Contains(rule, "turned off") {
		t.Fatalf("Antigravity leaves out %q with the rule %q", exclude, rule)
	}
	cliSkill := filepath.Join(home, ".gemini", "skills", "cli-only", "SKILL.md")
	write(cliSkill, "---\nname: cli-only\n---\n")
	cliSkill = skillPath(cliSkill)
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + cliSkill): cliSkill}, true); err != nil {
		t.Fatal(err)
	}
	same := filepath.Join(antigravityProject, ".agents", "skills", "off-skill")
	write(filepath.Join(same, "SKILL.md"), "---\nname: off-skill\n---\n")
	if exclude, rule, _ := antigravityLaunch(antigravityProject); len(exclude) != 0 || !strings.Contains(rule, cliSkill) || !strings.Contains(rule, off) || strings.Contains(rule, same) {
		t.Fatalf("Antigravity leaves out %q with the rule %q", exclude, rule)
	}
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + cliSkill): cliSkill, skillID("path\x00" + off): off}, false); err != nil {
		t.Fatal(err)
	}
	// Sessions go on reading the folder they were given.
	if exclude, rule, added := antigravityLaunch(antigravityProject); added || len(exclude) != 0 || strings.Contains(rule, "turned off") {
		t.Fatalf("without a disabled Skill, Antigravity leaves out %q with the rule %q", exclude, rule)
	}
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + off): off}, true); err != nil {
		t.Fatal(err)
	}

	// No argument of Grok's leaves out a Skill, so its instructions name each one
	// that is off, in any folder it reads.
	grokRules := func() string {
		t.Helper()
		launch := mcpLaunch{cleanup: func() {}}
		if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: "grok", InstanceID: "grok"}, antigravityProject, env, &launch); err != nil {
			t.Fatal(err)
		}
		return strings.Join(launch.rules, "\n")
	}
	if rules := grokRules(); !strings.Contains(rules, off) || strings.Contains(rules, same) {
		t.Fatalf("Grok is told %q", rules)
	}

	// A kept process still offers the Skill, so a change must replace it. The
	// shared Codex service stays, as replacing it waits for other Chats.
	cfg := c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi"}
	host := &codexHost{home: home, skills: service.skills}
	thread := &codexLoadedThread{settings: codexSettingsStamp(filepath.Join(home, "config.toml")), launched: hearthmateRevision(service.skills, nil, "")}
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

// OpenCode 2 names a Skill after its folder and lists disabled ones too. One
// whose own name differs must not come back, nor be offered twice.
func TestOpenCode2ComposerMatchesSkillsByFolder(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	service, storage, _, env := disabledSkillFixture(t)
	service.skills.chats, service.resources = service, NewWorktreeResources()
	t.Cleanup(func() { service.openCodeHosts.stop("") })
	for folder, name := range map[string]string{"pdf-tools": "pdf", "secret-tools": "secret"} {
		path := filepath.Join(env["HOME"], ".agents", "skills", folder, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("---\nname: "+name+"\ndescription: d\n---\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if name == "secret" {
			if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + path): path}, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := newOpenCode2Fixture(t)
	f.set("/api/skill", `[{"id":"pdf-tools","name":"pdf"},{"id":"secret-tools","name":"secret"}]`)
	listed, err := service.skills.composerResourcesFor(t.Context(), c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "opencode", ServerURL: &f.url}, t.TempDir(), env, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, item := range listed {
		if strings.HasPrefix(item.Name, "pdf") || strings.HasPrefix(item.Name, "secret") {
			names = append(names, item.Name)
		}
	}
	if !slices.Equal(names, []string{"pdf-tools"}) {
		t.Fatalf("offered %v", names)
	}
}

// installedProviderPrompt sets a real CLI up, in home and env, to send one prompt
// to the model at a local address. It returns the arguments that do so, and
// whether the CLI is OpenCode 2.
func installedProviderPrompt(t *testing.T, kind, binary, home, cwd string, env map[string]string, model string) ([]string, bool) {
	t.Helper()
	var args []string
	openCode2 := false
	switch kind {
	case "claude":
		args = []string{"--print", "--model", "sonnet", "hi"}
		// Claude resolves this path itself, and Hearth has to merge the file.
		if err := os.WriteFile(filepath.Join(home, "mine.json"), []byte(`{"cleanupPeriodDays":30}`), 0600); err != nil {
			t.Fatal(err)
		}
		env["ANTHROPIC_BASE_URL"], env["ANTHROPIC_API_KEY"], env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = model, "fixture", "1"
	case "codex":
		args = []string{"exec", "--skip-git-repo-check"}
		for _, value := range []string{`model_provider="fixture"`, `features.enable_request_compression=false`, `model_providers.fixture={name="fixture",base_url=` + mcpJSON(model+"/v1") + `,wire_api="responses",request_max_retries=0,stream_max_retries=0}`} {
			args = append(args, "--config", value)
		}
	case "opencode":
		args = []string{"run", "--model", "fixture/m", "hi"}
		var err error
		if openCode2, err = openCodeBinaryVersion2(t.Context(), c.ProviderInstanceConfig{Kind: kind, BinaryPath: binary}, cwd, env); err != nil {
			t.Fatal(err)
		}
		if openCode2 {
			args = []string{"run", "--standalone", "--model", "fixture/m", "hi"}
		}
		env["OPENCODE_DISABLE_AUTOUPDATE"], env["OPENCODE_PERMISSION"] = "1", `{"*":"allow"}`
		if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), []byte(`{"agent":{"build":{"permission":{"skill":"allow"}}}}`), 0600); err != nil {
			t.Fatal(err)
		}
		env["OPENCODE_CONFIG_CONTENT"] = "// mine\n" + mcpJSON(map[string]any{"provider": map[string]any{"fixture": map[string]any{"npm": "@ai-sdk/openai-compatible", "options": map[string]string{"baseURL": model + "/v1", "apiKey": "fixture"}, "models": map[string]any{"m": map[string]string{"name": "m"}}}}})
	case "pi":
		args = []string{"--print", "--no-session", "--model", "fixture/m", "hi"}
		env["PI_SKIP_VERSION_CHECK"] = "1"
		models := mcpJSON(map[string]any{"providers": map[string]any{"fixture": map[string]any{"baseUrl": model + "/v1", "api": "openai-completions", "apiKey": "fixture", "models": []map[string]string{{"id": "m"}}}}})
		dir := filepath.Join(home, ".pi", "agent")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return args, openCode2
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
			args, openCode2 := installedProviderPrompt(t, kind, binary, home, cwd, env, model.URL)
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
			attachPluginSkill(t, service.skills, "plugin-skill")
			launch := mcpLaunch{cleanup: func() {}, openCode2: openCode2}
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
			offered := run(env, extra...)
			if strings.Contains(offered, "off-skill") {
				t.Fatal("the model was offered a disabled Skill")
			}
			if !strings.Contains(offered, "plugin-skill") {
				t.Fatal("the model was not offered a plugin's Skill")
			}
			if kind == "claude" {
				// The Composer must not suggest what the Chat would refuse.
				listed, _, err := service.skills.nativeComposerResources(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, BinaryPath: binary}, cwd, env, nil)
				has := func(name string) bool {
					return slices.ContainsFunc(listed, func(item c.ChatResource) bool { return item.Name == name })
				}
				if err != nil || !has("kept-skill") || !has("demo:plugin-skill") || has("off-skill-link") {
					t.Fatalf("Composer Skills: %+v %v", listed, err)
				}
			}
			if kind == "opencode" && strings.Contains(run(env), "parked") {
				t.Fatal("the model was offered a removed Skill")
			}

			// A role's own Skills come along, in place of others of the same name.
			folder, _ := hearthmateSkillRequests(t, service, service.skills.storage, home)
			for path, text := range map[string]string{
				filepath.Join(home, ".agents", "skills", "kept-skill"): "name: kept-skill\ndescription: for everyone",
				filepath.Join(folder, "kept-skill"):                    "name: kept-skill\ndescription: for the mate",
				filepath.Join(folder, "skill-creator"):                 "name: skill-creator\ndescription: in place of Codex's",
				filepath.Join(folder, "周报"):                            "name: 周报\ndescription: weekly",
			} {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("---\n"+text+"\n---\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			mate := mcpLaunch{cleanup: func() {}, openCode2: openCode2}
			if err := service.skills.applyDisabled(t.Context(), c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, BinaryPath: binary, Hearthmate: "mate"}, cwd, env, &mate); err != nil {
				t.Fatal(err)
			}
			defer mate.cleanup()
			own, others := "for the mate", "for everyone"
			if kind == "codex" {
				// It leaves out the descriptions for a model it does not know.
				own, others = "hearthmates/mate/skills", "/.agents/skills`"
				// Only a thread of the app-server brings them, beside others without.
				settings := "model_provider=\"fixture\"\n[features]\nenable_request_compression=false\n[model_providers.fixture]\nname=\"fixture\"\nbase_url=" + mcpJSON(model.URL+"/v1") + "\nwire_api=\"responses\"\nrequest_max_retries=0\nstream_max_retries=0\n"
				if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(settings), 0o600); err != nil {
					t.Fatal(err)
				}
				service.resources = NewWorktreeResources()
				t.Cleanup(service.shutdownCodexHosts)
				chat := func(hearthmate string) string {
					config := c.ProviderInstanceConfig{Kind: kind, InstanceID: kind, BinaryPath: binary, Hearthmate: hearthmate}
					launch := codexHostLaunch{config: config, usageConfig: config, env: env, home: home}
					host, err := service.acquireCodexHost(t.Context(), launch)
					if err != nil {
						t.Fatal(err)
					}
					defer host.release()
					opened, err := service.openCodexThread(t.Context(), host, launch, c.ChatThread{ID: uuid.NewString()}, codex.ThreadOptions{CWD: cwd, RuntimeMode: "codex-default"})
					if err != nil {
						t.Fatal(err)
					}
					mu.Lock()
					sent.Reset()
					mu.Unlock()
					if _, err := host.host.Client().StartTurn(t.Context(), codex.TurnOptions{ThreadID: opened.Thread.ID, RuntimeMode: "codex-default", Input: []codex.TurnInput{{Type: "text", Text: "hi"}}}); err != nil {
						t.Fatal(err)
					}
					for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
						mu.Lock()
						text := sent.String()
						mu.Unlock()
						if strings.Contains(text, "kept-skill") {
							return text
						}
					}
					t.Fatal("Codex did not offer its Skills")
					return ""
				}
				offered = chat("mate")
				if strings.Count(offered, "- skill-creator:") != 1 {
					t.Error("the role was offered Codex's own Skill beside its one of the same name")
				}
				if other := chat(""); strings.Contains(other, own) || !strings.Contains(other, others) {
					t.Error("another Chat was offered the role's Skills")
				}
			} else {
				offered = run(env, mate.arguments...)
			}
			for text, want := range map[string]bool{own: true, "周报": true, others: false, "plugin-skill": true} {
				if strings.Contains(offered, text) != want {
					t.Errorf("the role was offered %q: %v", text, !want)
				}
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
	acquire := func() (openCodeConnection, func(), <-chan struct{}) {
		t.Helper()
		var done <-chan struct{}
		conn, release, err := service.acquireOpenCodeWorktree(ctx, cfg, cwd, env, &done)
		if err != nil {
			t.Fatal(err)
		}
		return conn, release, done
	}
	running, releaseRunning, runningDone := acquire()
	path := "/session"
	if running.v2 {
		path = "/api/session"
	}
	var session struct {
		ID   string
		Data struct{ ID string }
	}
	if _, err := running.request(ctx, "POST", path, map[string]any{}, &session); err != nil {
		t.Fatal(err)
	}
	session.ID = mcpFirst(session.ID, session.Data.ID)
	if err := storage.providers.SetSkillsDisabled(map[string]string{skillID("path\x00" + off): off}, false); err != nil {
		t.Fatal(err)
	}
	next, releaseNext, nextDone := acquire()
	if nextDone == runningDone {
		t.Fatal("the change did not reach the next turn")
	}
	same, err := next.session(ctx, session.ID)
	if err != nil || same.ID != session.ID {
		t.Fatalf("the next turn lost the conversation: %v", err)
	}
	if _, err := running.session(ctx, session.ID); err != nil {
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

// Reading a repository takes several connections. One that breaks off must not
// end the download, while an address that never answers must end it.
func TestSkillRepositorySurvivesALostConnection(t *testing.T) {
	t.Parallel()
	programs, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip(err)
	}
	backend := filepath.Join(strings.TrimSpace(string(programs)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip(err)
	}
	service, _, _, env := disabledSkillFixture(t)
	origin := filepath.Join(env["HOME"], "origin", "a", "b.git")
	git, write, _ := skillUpdateOrigin(t, service, origin)
	write(filepath.Join(origin, "skills", "one", "SKILL.md"), "one\n")
	git("add", "-A")
	git("commit", "-q", "-m", "x")
	var requests, reachable atomic.Int32
	reachable.Store(1)
	handler := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + filepath.Join(env["HOME"], "origin"), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The first fetch, and a later one for the files.
		if n := requests.Add(1); reachable.Load() == 0 || n == 1 || n == 5 {
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	service.skills.updates.origin = server.URL + "/"
	read := func() error {
		repo, err := service.skills.openSkillRepository(t.Context(), skillLockEntry{Source: "a/b"})
		if err != nil {
			return err
		}
		defer repo.close()
		files, _, err := repo.files(t.Context(), repo.commit, "skills")
		if err != nil {
			return err
		}
		contents, err := repo.contents(t.Context(), files)
		if err == nil && (len(files) != 1 || string(contents[files[0].id]) != "one\n") {
			t.Errorf("read %v", files)
		}
		return err
	}
	if err := read(); err != nil || requests.Load() < 6 {
		t.Fatalf("a lost connection ended the download after %d requests: %v", requests.Load(), err)
	}
	reachable.Store(0)
	requests.Store(10)
	if err := read(); err == nil || skillUpdateReason(err) != skillNetworkFailed || requests.Load() != 10+skillGitAttempts {
		t.Fatalf("%d requests without a connection: %v", requests.Load()-10, err)
	}
}
