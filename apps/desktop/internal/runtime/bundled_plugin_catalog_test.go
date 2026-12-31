package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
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
