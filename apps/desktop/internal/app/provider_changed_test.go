package app

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Providers with the same instance ID on different hosts must never overwrite
// each other's readiness or the local application selection.
func TestProviderChangedPreservesHostOwnership(t *testing.T) {
	hostA, hostB, bindingA, bindingB := "host-a", "host-b", "binding-a", "binding-b"
	entry := c.ProviderSettingsEntry{Config: c.ProviderSettingsConfig{InstanceID: "codex"}, Snapshot: &c.ProviderSnapshot{DisplayName: "original"}}
	state := ProviderEventState{Entries: []c.ProviderSettingsEntry{entry}, ApplicationSettings: c.ProviderApplicationSettings{DefaultChatModel: &c.ModelSelection{InstanceID: "codex", Model: "local-model"}}, WorktreeEntries: map[string][]c.ProviderSettingsEntry{
		"a": {entry}, "b": {entry},
	}}
	projects := []c.ProjectWithWorktrees{{HostBindings: &[]c.ProjectHostBinding{
		{ID: bindingA, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostA}},
		{ID: bindingB, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostB}},
	}, Worktrees: []c.Worktree{{ID: "a", BindingID: &bindingA}, {ID: "uncached", BindingID: &bindingA}, {ID: "b", BindingID: &bindingB}}}}
	event := c.ProviderChangedEvent{ProviderInstanceID: "codex", Host: &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostA}, Payload: c.ProviderChangedPayload{Snapshot: c.ProviderSnapshot{DisplayName: "discovered"}, TerminalLaunchable: true}}
	event.Payload.ApplicationSettings.DefaultChatModel = &c.ModelSelection{InstanceID: "codex", Model: "remote-model"}
	changed, reload := ApplyProviderChanged(state, projects, event)
	if changed.ApplicationSettings.DefaultChatModel.Model != "local-model" {
		t.Fatal("remote event replaced local default model")
	}
	if reload == nil || reload.ID != "a" || changed.HostRevisions[hostA] != 1 || changed.HostRevisions[hostB] != 0 {
		t.Fatal("wrong host reload or revision")
	}
	if changed.Entries[0].Snapshot.DisplayName != "original" || changed.WorktreeEntries["b"][0].Snapshot.DisplayName != "original" {
		t.Fatal("remote event changed a different host")
	}
	if !changed.WorktreeEntries["a"][0].TerminalLaunchable || changed.WorktreeEntries["a"][0].Snapshot.DisplayName != "discovered" {
		t.Fatal("matching worktree did not receive discovery")
	}
	if _, exists := changed.WorktreeEntries["uncached"]; exists {
		t.Fatal("event invented a partially loaded worktree list")
	}
	if state.WorktreeEntries["a"][0].Snapshot.DisplayName != "original" {
		t.Fatal("event mutated previous state")
	}
	event.Host = nil
	local, reload := ApplyProviderChanged(changed, projects, event)
	if local.ApplicationSettings.DefaultChatModel.Model != "remote-model" {
		t.Fatal("local event did not update application settings")
	}
	if reload != nil || local.Entries[0].Snapshot.DisplayName != "discovered" || local.WorktreeEntries["b"][0].Snapshot.DisplayName != "original" {
		t.Fatal("local event lost its ownership boundary")
	}
	event.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostB}
	empty, reload := ApplyProviderChanged(ProviderEventState{}, nil, event)
	if reload != nil || empty.HostRevisions[hostB] != 1 {
		t.Fatal("early discovery must invalidate in-flight host reads without fabricating a worktree")
	}
}
