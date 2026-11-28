package runtime

import (
	"bytes"
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func bundledCatalogFixture() []BundledPluginFile {
	return []BundledPluginFile{{Path: "plugin/plugin.json", Content: `{"name":"plugin","version":"1.0.0","description":"Test","skills":"./skills/","hearth":{"id":"hearth.plugin","invocation":"command"}}`}, {Path: "plugin/skills/command/SKILL.md", Content: "Fixture instructions"}}
}

// Stable component identity must remain unambiguous; malformed bundles must not
// redirect component lookup outside their own root or omit the invoked resource.
func TestBundledPluginCatalogRejectsUnsafeOrAmbiguousOwnership(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/plugin/plugin.json", "C:/plugin/plugin.json", "plugin/../outside", "plugin\\outside", "plugin//skills/a", "plugin/skills/./a", "plugin/unsupported"} {
		files := append(bundledCatalogFixture(), BundledPluginFile{Path: path, Content: "invalid"})
		if _, err := NewBundledPluginCatalog(files); err == nil {
			t.Fatalf("invalid resource path admitted: %q", path)
		}
	}
	files := bundledCatalogFixture()
	if _, err := NewBundledPluginCatalog(files[:1]); err == nil {
		t.Fatal("missing skill resource admitted")
	}
	duplicate := append(bundledCatalogFixture(), BundledPluginFile{Path: "other/plugin.json", Content: strings.ReplaceAll(files[0].Content, `"name":"plugin"`, `"name":"other"`)}, BundledPluginFile{Path: "other/skills/command/SKILL.md", Content: "Other"})
	if _, err := NewBundledPluginCatalog(duplicate); err == nil {
		t.Fatal("ambiguous plugin identity admitted")
	}
	files[0].Content = strings.Replace(files[0].Content, `"version":"1.0.0"`, `"version":"1.0.0","unrecognized":true`, 1)
	if _, err := NewBundledPluginCatalog(files); err == nil {
		t.Fatal("unknown manifest instruction accepted")
	}
}

// Catalog reads must resolve current per-owner policy and never expose mutable
// shared manifest data to a caller changing UI/resource metadata.
func TestBundledPluginCatalogUsesLivePolicyAndStableMetadata(t *testing.T) {
	t.Parallel()
	files := bundledCatalogFixture()
	catalog, err := NewBundledPluginCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(catalog.PluginIDs(), func() []string { return nil }, true)
	ctx, err := policy.WithPolicy(context.Background(), c.PluginPolicy{Owner: "desktop", Revision: 0, Disabled: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := catalog.Read(ctx, policy, "hearth.plugin")
	if err != nil || !entry.Enabled || entry.Components[0].ID != "hearth.plugin/skills/command" {
		t.Fatal(entry, err)
	}
	entry.Components[0].ID = "mutated"
	entry.Markdown = "changed"
	*entry.DisplayName = "changed"
	files[1].Content = "changed source"
	again, err := catalog.Read(ctx, policy, "hearth.plugin")
	if err != nil || again.Markdown != "Fixture instructions" || *again.DisplayName != "plugin" || again.Components[0].ID == "mutated" {
		t.Fatal("caller changed bundle ownership", err)
	}
	if err := policy.Sync(c.PluginPolicy{Owner: "desktop", Revision: 1, Disabled: []string{"hearth.plugin"}}); err != nil {
		t.Fatal(err)
	}
	if catalog.List(ctx, policy)[0].Enabled {
		t.Fatal("catalog ignored updated policy")
	}
	if catalog.List(context.Background(), policy)[0].Enabled {
		t.Fatal("policy-free relay advertised plugin enabled")
	}
	_, err = catalog.Read(ctx, policy, "absent")
	requireSSHCode(t, err, "PLUGIN_NOT_FOUND")
}

// Quoted examples, code and generated resource text are not user authorization
// to run a plugin. Only an explicit invocation in the original prompt can expand it.
func TestPluginExpansionRequiresOriginalUserInvocation(t *testing.T) {
	t.Parallel()
	catalog, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(catalog.PluginIDs(), func() []string { return nil }, false)
	ctx := context.Background()
	invocation := "/hearth-plugin:command"
	for _, prompt := range []string{
		"ordinary request", "> " + invocation, "`" + invocation + "`",
		"```text\n" + invocation + "\n```", "~~~\n" + invocation + "\n~~~",
		"prefix" + invocation, "`example`" + invocation, invocation + "/other",
	} {
		generated := "Generated instructions: " + invocation
		result, err := catalog.Expand(ctx, policy, prompt, &generated)
		if err != nil || result != generated {
			t.Fatalf("unauthorized expansion for %q: %q, %v", prompt, result, err)
		}
	}
	prompt := invocation + "\n" + invocation + "\nuser task"
	result, err := catalog.Expand(ctx, policy, prompt, nil)
	if err != nil || strings.Count(result, "Fixture instructions") != 1 || !strings.HasSuffix(result, prompt) {
		t.Fatal("explicit skill was lost, duplicated or replaced the user request", result, err)
	}
	calls := catalog.Calls(prompt)
	if len(calls) != 1 || calls[0].PluginID != "hearth.plugin" || calls[0].ComponentID != "hearth.plugin/skills/command" {
		t.Fatal("invocation resolved to wrong owner", calls)
	}
}

// A queued selection must obey current policy; stable component identities must
// be validated even after the same plugin has already appeared in the call list.
func TestPluginExpansionRechecksPolicyAndComponentOwnership(t *testing.T) {
	t.Parallel()
	catalog, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(catalog.PluginIDs(), func() []string { return nil }, true)
	ctx, err := policy.WithPolicy(context.Background(), c.PluginPolicy{Owner: "desktop", Revision: 1, Disabled: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	calls := catalog.Calls("/hearth-plugin:command")
	_, err = catalog.ExpandCalls(ctx, policy, append(calls, PluginCall{PluginID: "hearth.plugin", ComponentID: "another-plugin/skills/command"}), "user task")
	if err == nil {
		t.Fatal("foreign component accepted after duplicate plugin")
	}
	_, err = catalog.ExpandCalls(ctx, policy, []PluginCall{{PluginID: "absent", ComponentID: calls[0].ComponentID}}, "user task")
	requireSSHCode(t, err, "PLUGIN_NOT_FOUND")
	if err = policy.Sync(c.PluginPolicy{Owner: "desktop", Revision: 2, Disabled: []string{"hearth.plugin"}}); err != nil {
		t.Fatal(err)
	}
	_, err = catalog.ExpandCalls(ctx, policy, calls, "user task")
	requireSSHCode(t, err, "PLUGIN_DISABLED")
	_, err = catalog.Expand(ctx, policy, "/hearth-plugin:command", nil)
	requireSSHCode(t, err, "PLUGIN_DISABLED")
	_, err = catalog.ExpandCalls(context.Background(), policy, calls, "user task")
	requireSSHCode(t, err, "PLUGIN_DISABLED")
}

// Existing CLI sessions own their snapshot paths. Upgrades must create a new
// snapshot without rewriting old instructions; tampering must fail closed.
func TestPluginSnapshotsPreserveSessionsAndRejectModifiedResources(t *testing.T) {
	t.Parallel()
	files := bundledCatalogFixture()
	files = append(files, BundledPluginFile{Path: "plugin/icon.png", Content: "AAEC/w=="})
	catalog, err := NewBundledPluginCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	root, err := catalog.Materialize(base)
	if err != nil {
		t.Fatal(err)
	}
	again, err := catalog.Materialize(base)
	if err != nil || again != root {
		t.Fatal("unchanged resource lost stable path", again, err)
	}
	icon, err := os.ReadFile(filepath.Join(root, "plugin/icon.png"))
	if err != nil || !bytes.Equal(icon, []byte{0, 1, 2, 255}) {
		t.Fatal("icon resource corrupted", icon, err)
	}
	oldSkill := filepath.Join(root, "plugin/skills/command/SKILL.md")
	files[1].Content = "Updated instructions"
	updated, err := NewBundledPluginCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	next, err := updated.Materialize(base)
	if err != nil || next == root {
		t.Fatal("upgrade reused old session snapshot", next, err)
	}
	previous, err := os.ReadFile(oldSkill)
	if err != nil || string(previous) != "Fixture instructions" {
		t.Fatal("upgrade changed existing session instructions", err)
	}
	if err := os.WriteFile(oldSkill, []byte("changed outside registry"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = catalog.Materialize(base)
	requireSSHCode(t, err, "PLUGIN_RESOURCE_CHANGED")
	previous, err = os.ReadFile(oldSkill)
	if err != nil || string(previous) != "changed outside registry" {
		t.Fatal("registry overwrote conflicting snapshot", err)
	}
}

// Providers must receive the same Skill resource the catalog advertises.
func TestPluginCatalogMaterializesAdvertisedSkills(t *testing.T) {
	t.Parallel()
	catalog, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(catalog.PluginIDs(), func() []string { return nil }, false)
	entries := catalog.List(context.Background(), policy)
	if len(entries) == 0 {
		t.Fatal("fixture plugin catalog is empty")
	}
	root, err := catalog.Materialize(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		detail, err := catalog.Read(context.Background(), policy, entry.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, component := range entry.Components {
			skill, err := os.ReadFile(filepath.Join(root, entry.Name, "skills", component.Invocation, "SKILL.md"))
			if err != nil || string(skill) != detail.Markdown {
				t.Fatal("advertised skill has no matching packaged resource", entry.ID, err)
			}
			calls := catalog.Calls("/hearth-" + entry.Name + ":" + component.Invocation)
			expanded, err := catalog.ExpandCalls(context.Background(), policy, calls, "user task")
			if err != nil || !strings.Contains(expanded, detail.Markdown) {
				t.Fatal("packaged skill cannot expand", entry.ID, err)
			}
		}
	}
}

// Resource discovery must respect the requesting desktop's live policy, so the
// Composer cannot offer another desktop's disabled skill or lose stable ownership.
func TestPluginResourcesRespectDesktopPolicyAndOwnership(t *testing.T) {
	t.Parallel()
	catalog, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPluginPolicyState(catalog.PluginIDs(), func() []string { return nil }, true)
	enabled, err := policy.WithPolicy(context.Background(), c.PluginPolicy{Owner: "enabled", Revision: 0, Disabled: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := policy.WithPolicy(context.Background(), c.PluginPolicy{Owner: "disabled", Revision: 0, Disabled: catalog.PluginIDs()})
	if err != nil {
		t.Fatal(err)
	}
	resources := catalog.Resources(enabled, policy)
	if len(resources) != 1 {
		t.Fatal("enabled skill missing", resources)
	}
	resource := resources[0]
	calls := catalog.Calls("/" + resource.Invocation)
	if resource.PluginOwner == nil || len(calls) != 1 || calls[0].PluginID != resource.PluginOwner.PluginID || calls[0].ComponentID != resource.PluginOwner.ComponentID {
		t.Fatal("discovery selected a different component", resource, calls)
	}
	if len(catalog.Resources(disabled, policy)) != 0 || len(catalog.Resources(context.Background(), policy)) != 0 {
		t.Fatal("disabled or unowned relay skill advertised")
	}
	*resource.DisplayName = "mutated"
	if *catalog.Resources(enabled, policy)[0].DisplayName == "mutated" {
		t.Fatal("caller corrupted shared catalog metadata")
	}
	if err := policy.Sync(c.PluginPolicy{Owner: "enabled", Revision: 1, Disabled: catalog.PluginIDs()}); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Resources(enabled, policy)) != 0 {
		t.Fatal("resource discovery used stale policy")
	}
}

// Local preference updates must persist before publishing a new desktop policy;
// failures and unknown IDs must not advertise completion or overwrite relay state.
func TestPluginSettingsPreserveLocalAndRemotePolicyOwnership(t *testing.T) {
	t.Parallel()
	catalog, err := NewBundledPluginCatalog(bundledCatalogFixture())
	if err != nil {
		t.Fatal(err)
	}
	persisted := []string{"uninstalled", "uninstalled"}
	failSave := false
	var changes []c.PluginPolicy
	var settings *PluginSettings
	settings = NewPluginSettings(catalog, func() []string { return persisted }, func(ids []string) error {
		if failSave {
			return errors.New("disk full")
		}
		persisted = append([]string{}, ids...)
		return nil
	}, func() { changes = append(changes, settings.Snapshot()) }, false)
	before := settings.Snapshot()
	summaries, err := settings.SetEnabled(context.Background(), "hearth.plugin", false)
	if err != nil || summaries[0].Enabled {
		t.Fatal(summaries, err)
	}
	after := settings.Snapshot()
	if after.Owner != before.Owner || after.Revision != 1 || len(changes) != 1 || !reflect.DeepEqual(after.Disabled, []string{"uninstalled", "hearth.plugin"}) || !reflect.DeepEqual(changes[0], after) {
		t.Fatal("save/revision/notification ownership mismatch", after, changes)
	}
	after.Disabled[0] = "mutated"
	if settings.Snapshot().Disabled[0] != "uninstalled" {
		t.Fatal("snapshot exposed stored preferences")
	}
	failSave = true
	_, err = settings.SetEnabled(context.Background(), "hearth.plugin", true)
	if err == nil || settings.Snapshot().Revision != 1 || len(changes) != 1 {
		t.Fatal("failed save published success", err)
	}
	_, err = settings.SetEnabled(context.Background(), "unknown", true)
	requireSSHCode(t, err, "PLUGIN_NOT_FOUND")
	remote, err := settings.Policy().WithPolicy(context.Background(), c.PluginPolicy{Owner: "remote-desktop", Revision: 7, Disabled: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.List(remote, settings.Policy())[0].Enabled || catalog.List(context.Background(), settings.Policy())[0].Enabled {
		t.Fatal("remote policy overwrote local preference")
	}
	failSave = false
	_, err = settings.SetEnabled(context.Background(), "hearth.plugin", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := settings.Snapshot(); got.Revision != 2 || !reflect.DeepEqual(got.Disabled, []string{"uninstalled"}) {
		t.Fatal("enable lost unrelated preferences", got)
	}
	restarted := NewPluginSettings(catalog, func() []string { return persisted }, func([]string) error { return nil }, func() {}, false)
	if restarted.Snapshot().Owner == before.Owner || restarted.Snapshot().Revision != 0 {
		t.Fatal("new desktop reused old revision owner")
	}
}

// Concurrent settings requests must not lose another plugin's disabled choice or
// publish duplicate revisions when a policy snapshot is read during a save.
func TestPluginSettingsSerializeConcurrentChoices(t *testing.T) {
	t.Parallel()
	files := bundledCatalogFixture()
	for _, file := range bundledCatalogFixture() {
		files = append(files, BundledPluginFile{Path: strings.ReplaceAll(file.Path, "plugin/", "other/"), Content: strings.ReplaceAll(file.Content, "plugin", "other")})
	}
	catalog, err := NewBundledPluginCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	persisted := []string{}
	revisions := []uint64{}
	var settings *PluginSettings
	settings = NewPluginSettings(catalog, func() []string { return persisted }, func(ids []string) error { persisted = ids; return nil }, func() { revisions = append(revisions, settings.Snapshot().Revision) }, false)
	var workers sync.WaitGroup
	for _, id := range catalog.PluginIDs() {
		workers.Go(func() {
			for range 10 {
				if _, err := settings.SetEnabled(context.Background(), id, false); err != nil {
					t.Error(err)
				}
				_ = settings.Snapshot()
				_ = catalog.Resources(context.Background(), settings.Policy())
			}
		})
	}
	workers.Wait()
	got := settings.Snapshot()
	if got.Revision != 20 || len(got.Disabled) != 2 || len(revisions) != 20 {
		t.Fatal("concurrent update lost", got, revisions)
	}
	for index, revision := range revisions {
		if revision != uint64(index+1) {
			t.Fatal("notification order changed", revisions)
		}
	}
}
