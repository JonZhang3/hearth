package app

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"testing"
	"time"
)

// Providers with the same instance ID on different hosts must never overwrite
// each other's readiness or the local application selection.
func TestProviderChangedPreservesHostOwnership(t *testing.T) {
	hostA, hostB, bindingA, bindingB := "host-a", "host-b", "binding-a", "binding-b"
	entry := c.ProviderSettingsEntry{Config: c.ProviderSettingsConfig{InstanceID: "codex"}, Snapshot: &c.ProviderSnapshot{DisplayName: "original"}}
	state := ProviderEventState{Entries: []c.ProviderSettingsEntry{entry}, ApplicationSettings: c.ProviderApplicationSettings{DefaultChatModel: &c.ModelSelection{InstanceID: "codex", Model: "local-model"}}, WorkspaceEntries: map[string][]c.ProviderSettingsEntry{
		"a": {entry}, "b": {entry},
	}}
	projects := []c.ProjectWithWorkspaces{{HostBindings: &[]c.ProjectHostBinding{
		{ID: bindingA, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostA}},
		{ID: bindingB, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostB}},
	}, Workspaces: []c.Workspace{{ID: "a", BindingID: &bindingA}, {ID: "uncached", BindingID: &bindingA}, {ID: "b", BindingID: &bindingB}}}}
	event := c.ProviderChangedEvent{ProviderInstanceID: "codex", Host: &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostA}, Payload: c.ProviderChangedPayload{Snapshot: c.ProviderSnapshot{DisplayName: "discovered"}, TerminalLaunchable: true}}
	event.Payload.ApplicationSettings.DefaultChatModel = &c.ModelSelection{InstanceID: "codex", Model: "remote-model"}
	changed, reload := ApplyProviderChanged(state, projects, event)
	if changed.ApplicationSettings.DefaultChatModel.Model != "local-model" {
		t.Fatal("remote event replaced local default model")
	}
	if reload == nil || reload.ID != "a" || changed.HostRevisions[hostA] != 1 || changed.HostRevisions[hostB] != 0 {
		t.Fatal("wrong host reload or revision")
	}
	if changed.Entries[0].Snapshot.DisplayName != "original" || changed.WorkspaceEntries["b"][0].Snapshot.DisplayName != "original" {
		t.Fatal("remote event changed a different host")
	}
	if !changed.WorkspaceEntries["a"][0].TerminalLaunchable || changed.WorkspaceEntries["a"][0].Snapshot.DisplayName != "discovered" {
		t.Fatal("matching workspace did not receive discovery")
	}
	if _, exists := changed.WorkspaceEntries["uncached"]; exists {
		t.Fatal("event invented a partially loaded workspace list")
	}
	if state.WorkspaceEntries["a"][0].Snapshot.DisplayName != "original" {
		t.Fatal("event mutated previous state")
	}
	event.Host = nil
	local, reload := ApplyProviderChanged(changed, projects, event)
	if local.ApplicationSettings.DefaultChatModel.Model != "remote-model" {
		t.Fatal("local event did not update application settings")
	}
	if reload != nil || local.Entries[0].Snapshot.DisplayName != "discovered" || local.WorkspaceEntries["b"][0].Snapshot.DisplayName != "original" {
		t.Fatal("local event lost its ownership boundary")
	}
	event.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &hostB}
	empty, reload := ApplyProviderChanged(ProviderEventState{}, nil, event)
	if reload != nil || empty.HostRevisions[hostB] != 1 {
		t.Fatal("early discovery must invalidate in-flight host reads without fabricating a workspace")
	}
}

type providerLoadReply struct {
	entries  []c.ProviderSettingsEntry
	accounts []c.ProviderAccountState
	err      error
}
type providerLoadFixture struct {
	entries  chan chan providerLoadReply
	accounts chan chan providerLoadReply
}

func (f *providerLoadFixture) ListHostProviders(ctx context.Context, host c.ExecutionHost) ([]c.ProviderSettingsEntry, error) {
	reply := make(chan providerLoadReply, 1)
	select {
	case f.entries <- reply:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case result := <-reply:
		return result.entries, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (f *providerLoadFixture) ListHostProviderAccounts(ctx context.Context, host c.ExecutionHost) ([]c.ProviderAccountState, error) {
	reply := make(chan providerLoadReply, 1)
	select {
	case f.accounts <- reply:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case result := <-reply:
		return result.accounts, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Discovery during a host read must invalidate the whole entries/accounts pair;
// failed account reads must never commit a partially refreshed Provider list.
func TestWorkspaceProviderLoadRejectsStaleAndPartialResponses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fixture := &providerLoadFixture{entries: make(chan chan providerLoadReply, 8), accounts: make(chan chan providerLoadReply, 8)}
	host, binding := "remote", "binding"
	workspace := c.Workspace{ID: "workspace", ProjectID: "project", BindingID: &binding}
	projects := []c.ProjectWithWorkspaces{{Project: c.Project{ID: "project"}, HostBindings: &[]c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}}}, Workspaces: []c.Workspace{workspace, {ID: "sibling", ProjectID: "project", BindingID: &binding}}}}
	state := NewWorkspaceProviderState(ctx, fixture, func() []c.ProjectWithWorkspaces { return projects })
	result := make(chan error, 1)
	go func() { result <- state.Load(ctx, workspace) }()
	next := func(ch chan chan providerLoadReply) chan providerLoadReply {
		t.Helper()
		select {
		case reply := <-ch:
			return reply
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return nil
		}
	}
	oldEntries, oldAccounts := next(fixture.entries), next(fixture.accounts)
	canceled, stopWaiting := context.WithCancel(ctx)
	stopWaiting()
	if err := state.Load(canceled, workspace); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter: %v", err)
	}
	select {
	case <-fixture.entries:
		t.Fatal("joining workspace started another host read")
	default:
	}
	select {
	case <-fixture.accounts:
		t.Fatal("joining workspace started another account read")
	default:
	}
	state.ApplyChanged(c.ProviderChangedEvent{Host: &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &host}, ProviderInstanceID: "codex"})
	oldEntries <- providerLoadReply{entries: []c.ProviderSettingsEntry{{Config: c.ProviderSettingsConfig{InstanceID: "stale"}}}}
	oldAccounts <- providerLoadReply{accounts: []c.ProviderAccountState{{ProviderInstanceID: "stale"}}}
	freshEntries, freshAccounts := next(fixture.entries), next(fixture.accounts)
	before, _ := state.Snapshot()
	if _, exists := before.WorkspaceEntries[workspace.ID]; exists {
		t.Fatal("stale response became visible")
	}
	freshEntries <- providerLoadReply{entries: []c.ProviderSettingsEntry{{Config: c.ProviderSettingsConfig{InstanceID: "fresh"}}}}
	freshAccounts <- providerLoadReply{accounts: []c.ProviderAccountState{{ProviderInstanceID: "fresh"}}}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	snapshot, accounts := state.Snapshot()
	if snapshot.WorkspaceEntries["sibling"][0].Config.InstanceID != "fresh" || accounts[workspace.ID][0].ProviderInstanceID != "fresh" {
		t.Fatal("host siblings did not commit the same fresh response")
	}
	go func() { result <- state.Load(ctx, workspace) }()
	failedEntries, failedAccounts := next(fixture.entries), next(fixture.accounts)
	failedEntries <- providerLoadReply{entries: []c.ProviderSettingsEntry{{Config: c.ProviderSettingsConfig{InstanceID: "partial"}}}}
	failedAccounts <- providerLoadReply{err: errors.New("account lookup failed")}
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("account failure was hidden")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	snapshot, accounts = state.Snapshot()
	if snapshot.WorkspaceEntries[workspace.ID][0].Config.InstanceID != "fresh" || accounts[workspace.ID][0].ProviderInstanceID != "fresh" {
		t.Fatal("partial response replaced settled host state")
	}
}
