package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Shared installations must not create separate preferences. A disabled
// Skill stays disabled after restart, and its old ID must not read a new file.
func TestSkillCatalogSharedOwnershipAndPersistence(t *testing.T) {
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
	write(".claude/plugins/cache", "shadow", "---\nname: shared\n---\n")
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
		if err = storage.InsertProviderIfMissing(cfg); err != nil {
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
	initial := get()
	if len(initial.Failures) != 2 {
		t.Fatalf("expected partial failure: %+v", initial.Failures)
	}
	if slices.ContainsFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "large" || skill.Name == "project" }) {
		t.Fatal("unsafe file or project leaked into Settings")
	}
	if !slices.ContainsFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "synced" && skill.Scope == "builtin" }) {
		t.Fatal("Claude synced skill misclassified")
	}
	if !slices.ContainsFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.PluginOwner != nil }) {
		t.Fatal("bundled component missing")
	}
	index := slices.IndexFunc(initial.Skills, func(skill c.DiscoveredSkill) bool { return skill.Name == "shared" })
	if index < 0 {
		t.Fatal("missing shared skill")
	}
	skill := initial.Skills[index]
	if len(skill.Providers) < 2 || skill.Scope != "personal" || !skill.Enabled {
		t.Fatalf("incorrect shared ownership: %+v", skill)
	}
	if _, err = rpc("setEnabled", map[string]any{"skillId": skill.ID, "enabled": false}); err != nil {
		t.Fatal(err)
	}
	claude := c.ProviderInstanceConfig{InstanceID: "claude-isolated", Kind: "claude", DisplayName: "Isolated Claude", Enabled: true, BinaryPath: "claude", LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
	privateHome := filepath.Join(home, "private-account")
	claude.HomePath = &privateHome
	write("private-account/.claude/skills", "private", "---\nname: private\n---\n")
	if err = storage.InsertProviderIfMissing(claude); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(get().Skills, func(item c.DiscoveredSkill) bool {
		return item.Name == "private" && len(item.Providers) == 1 && item.Providers[0].InstanceID == claude.InstanceID
	}) {
		t.Fatal("provider-specific Skills leaked across instances")
	}
	if _, err = catalog.expandComposerSkills(context.Background(), claude, home, "/shared", "/shared"); err == nil {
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
