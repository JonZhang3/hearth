package runtime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
