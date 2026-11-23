package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// A remote rename commits only after the host confirms it. Preserve operation
// identity, remap Project ownership, surface remote errors and clear them only
// after a later successful operation for that Workspace.
func TestRemoteWorkspaceRenameThroughRelay(t *testing.T) {
	storage, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, storage, "workspace")
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: "/remote", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(binding.Host), target.ID)
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, NativeRemoteRPCCodec{}, time.Second)
	defer client.Close()
	relayTestWrite(t, peer, relayTestHello())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	events, _ := NewRuntimeEventBus("workspace-update")
	statuses := make(chan c.SSHConnectionEvent, 4)
	events.On(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.SSH != nil {
			statuses <- *envelope.Event.SSH
		}
	})
	router := NewRemoteWorkspaceUpdateRouter(storage, func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			t.Error("wrong Relay selected")
		}
		return client, nil
	}, NewRemoteWorkspaceStatus(events))
	service := NewWorkspaceUpdateService(storage, router, &KeyedOperationQueue{})
	request := c.Request{Kind: "request", ID: "rename-operation", Method: "workspace.update", PluginPolicy: json.RawMessage(`{"owner":"desktop-a","revision":7,"disabled":["private-plugin"]}`), Params: json.RawMessage(`{"workspaceId":"workspace","displayName":"  New remote name  "}`)}
	failed := make(chan error, 1)
	go func() { _, err := service.Handle(ctx, request); failed <- err }()
	var forwarded c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
		t.Fatal(err)
	}
	policy, policyErr := c.ParsePluginPolicy(forwarded.PluginPolicy)
	if policyErr != nil || policy.Owner != "desktop-a" || policy.Revision != 7 || len(policy.Disabled) != 1 || policy.Disabled[0] != "private-plugin" {
		t.Fatal("desktop policy ownership lost", policy, policyErr)
	}
	if forwarded.ID != request.ID || len(forwarded.Host) != 0 {
		t.Fatal("remote receipt/host translation lost", forwarded)
	}
	before, _ := storage.GetWorkspace("workspace")
	if before.DisplayName != nil && *before.DisplayName != nil {
		t.Fatal("unconfirmed remote rename changed mirror")
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: false, Error: &c.RuntimeError{Code: "SSH_CONNECTION_LOST", Message: "Host unavailable"}})
	requireSSHCode(t, <-failed, "SSH_CONNECTION_LOST")
	select {
	case event := <-statuses:
		if event.WorkspaceID != "workspace" || event.Error == nil {
			t.Fatal(event)
		}
	case <-ctx.Done():
		t.Fatal("remote error not published")
	}
	result := make(chan *c.Workspace, 1)
	go func() {
		workspace, err := service.Handle(ctx, request)
		if err != nil {
			failed <- err
		} else {
			result <- workspace
		}
	}()
	if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
		t.Fatal(err)
	}
	name := "New remote name"
	namePointer := &name
	remote := *before
	remote.ProjectID = "host-project"
	remoteBinding := "host-binding"
	remote.BindingID = &remoteBinding
	remote.DisplayName = &namePointer
	raw, _ = json.Marshal(remote)
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: raw})
	select {
	case workspace := <-result:
		if workspace.ProjectID != "project" || *workspace.BindingID != "binding" || **workspace.DisplayName != name {
			t.Fatal(workspace)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("rename not settled")
	}
	saved, _ := storage.GetWorkspace("workspace")
	if **saved.DisplayName != name {
		t.Fatal("confirmed name not persisted")
	}
	select {
	case event := <-statuses:
		if event.Error != nil || event.WorkspaceID != "workspace" {
			t.Fatal(event)
		}
	case <-ctx.Done():
		t.Fatal("recovery not published")
	}
	wrong := request
	wrong.Host = json.RawMessage(`{"kind":"local"}`)
	_, err = service.Handle(ctx, wrong)
	requireSSHCode(t, err, "WORKSPACE_HOST_MISMATCH")
	client.SetBuildCompatible(false)
	_, err = service.Handle(ctx, request)
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_PENDING")
}

type projectTestRelay struct{ client *RemoteRPCClient }

func (r projectTestRelay) Relay(context.Context, string) (*RemoteRPCClient, error) {
	return r.client, nil
}
func (r projectTestRelay) Label(string) (string, error) { return "Host", nil }

func TestRemoteProjectAddRetainsIdentityAndScansOnOwningHost(t *testing.T) {
	desktop, _ := sqliteFixture(t)
	remote, _ := sqliteFixture(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"remote-project","version":"1.0.0","scripts":{"build":"echo test"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	target, err := NewSSHTargetManager(desktop).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	workRoot := t.TempDir()
	adder := NewProjectAdder(remote, root, workRoot, nil)
	remoteScripts := NewScriptService(remote)
	remoteSessions, err := NewSessionSnapshotStore(remote, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remoteSessions.Close() }()
	remoteResources := NewWorkspaceResources()
	remoteQueue := &KeyedOperationQueue{}
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "native-agent-navigation")
	snapshotStarted := make(chan struct{})
	snapshotReply := make(chan c.AgentNavigationSnapshot, 1)
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "workspaceSession.agentSnapshot":
			close(snapshotStarted)
			select {
			case reply := <-snapshotReply:
				return reply, nil
			case <-t.Context().Done():
				return nil, t.Context().Err()
			}
		case "project.directory.resolve":
			path, err := c.ParseProjectDirectoryInput(request.Params)
			if err != nil {
				return nil, err
			}
			return adder.ResolveDirectory(path)
		case "project.add":
			input, err := c.ParseProjectAddInput(request.Params)
			if err != nil {
				return nil, err
			}
			return adder.Add(ctx, *input)
		case "project.sync":
			id, err := c.ParseProjectIdentityInput(request.Params)
			if err != nil {
				return nil, err
			}
			return adder.RefreshLocal(ctx, id)
		case "script.discover":
			return remoteScripts.Handle(ctx, request)
		case "workspace.createOptions", "workspace.references.search", "workspace.create":
			return adder.HandleWorkspaceCreation(ctx, request, remoteQueue)
		case "workspace.remove.inspect":
			var input c.WorkspaceRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return adder.InspectWorkspaceRemoval(ctx, input.WorkspaceID, remoteSessions, remoteResources)
		case "workspace.detach.inspect":
			var input c.WorkspaceRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return adder.InspectWorkspaceDetach(ctx, input.WorkspaceID, remoteSessions, remoteResources)
		default:
			return nil, fmt.Errorf("unexpected method: %s", request.Method)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	local, peer := net.Pipe()
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(peer) }()
	client := NewRemoteRPCClient(local, NativeRemoteRPCCodec{}, 10*time.Second)
	defer func() {
		client.Close()
		_ = peer.Close()
		if err := <-serverDone; err != nil && !errors.Is(err, io.ErrClosedPipe) {
			t.Error(err)
		}
	}()
	client.SetBuildCompatible(true)
	snapshots, err := NewSessionSnapshotStore(desktop, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshots.Close() }()
	bindings := NewRemoteProjectBindings(desktop, projectTestRelay{client}, &KeyedOperationQueue{}, snapshots, NewWorkspaceResources())
	add := func(path, mode, operationID string) *c.ProjectAddResult {
		t.Helper()
		raw, _ := json.Marshal(c.ProjectAddInput{Path: path, Mode: mode})
		value, err := bindings.Add(t.Context(), c.RemoteProjectAddInput{
			Source: c.RemoteProjectAddSource{Kind: "existing", Input: raw}, ConnectionProfileID: target.ID, OperationID: operationID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return value.(*c.ProjectAddResult)
	}
	if result := add(root, "detect", uuid.NewString()); result.Status != "confirmation-required" {
		t.Fatal("non-Git remote path silently skipped confirmation", result)
	}
	firstID := uuid.NewString()
	first := add(root, "folder", firstID)
	second := add(root, "folder", firstID)
	if first.WorkspaceID == nil || second.WorkspaceID == nil ||
		first.Project.Project.ID != second.Project.Project.ID || *first.WorkspaceID != *second.WorkspaceID {
		t.Fatal("reopening a remote checkout duplicated its Project or Workspace", first, second)
	}
	if localBinding, err := desktop.GetLocalProjectBinding(first.Project.Project.ID); err != nil || localBinding != nil {
		t.Fatal("remote checkout received a local binding", localBinding, err)
	}
	commands := NewScriptService(desktop)
	commands.AttachRelay(projectTestRelay{client}.Relay)
	params, _ := json.Marshal(map[string]string{"workspaceId": *first.WorkspaceID})
	result, err := commands.Handle(t.Context(), c.Request{Method: "script.discover", Params: params})
	if err != nil || len(result.(*c.ScriptDiscoverResult).Candidates) == 0 {
		t.Fatal("remote folder command discovery did not use its owning relay", result, err)
	}

	repo := t.TempDir()
	linked := filepath.Join(workRoot, "linked")
	git := func(args ...string) {
		t.Helper()
		if _, err := projectGit(t.Context(), 1024*1024, true, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main", repo)
	git("-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "fixture")
	git("-C", repo, "worktree", "add", "-b", "linked", linked)
	registered := add(repo, "detect", uuid.NewString())
	var linkedWorkspace *c.Workspace
	for _, workspace := range registered.Project.Workspaces {
		if !workspace.IsMainWorktree {
			linkedWorkspace = &workspace
		}
	}
	if linkedWorkspace == nil || linkedWorkspace.BindingID == nil {
		t.Fatal("the linked checkout was not mirrored")
	}
	if err := desktop.detachSidebarWorkspace(t.Context(), linkedWorkspace.ID, *linkedWorkspace.BindingID, linkedWorkspace.Path); err != nil {
		t.Fatal(err)
	}
	// A retry after the desktop response is lost must restore the same
	// checkout. Reopening later must still reuse it after the detach record is gone.
	reopenID := uuid.NewString()
	for _, operationID := range []string{reopenID, reopenID, uuid.NewString()} {
		reopened := add(linked, "detect", operationID)
		if reopened.WorkspaceID == nil || *reopened.WorkspaceID != linkedWorkspace.ID ||
			reopened.Project.Project.ID != registered.Project.Project.ID {
			t.Fatal("reopening selected a different Project or Workspace", reopened)
		}
	}

	// Another client can register a managed checkout before this desktop has
	// mirrored it. Opening by path must find that Workspace on the Relay.
	otherPath := filepath.Join(workRoot, "other-client")
	git("-C", repo, "worktree", "add", "-b", "other-client", otherPath)
	remoteProject, err := remote.FindLocalProjectByPath(canonicalProjectPath(repo))
	if err != nil || remoteProject == nil {
		t.Fatal("Relay Project is unavailable", err)
	}
	if _, err := adder.Sync(t.Context(), remoteProject.ID); err != nil {
		t.Fatal(err)
	}
	otherWorkspace, err := remote.FindLocalWorkspaceByPath(canonicalProjectPath(otherPath))
	if err != nil || otherWorkspace == nil {
		t.Fatal("Relay did not register the other client's checkout", err)
	}
	if mirrored, err := desktop.GetWorkspace(otherWorkspace.ID); err != nil || mirrored != nil {
		t.Fatal("fixture unexpectedly mirrored the other client's checkout", err)
	}
	opened := add(otherPath, "detect", uuid.NewString())
	if opened.WorkspaceID == nil || *opened.WorkspaceID != otherWorkspace.ID ||
		opened.Project.Project.ID != registered.Project.Project.ID {
		t.Fatal("opening by path did not reuse the Relay's checkout", opened)
	}
	create := c.WorkspaceCreateInput{
		OperationID: uuid.NewString(), ProjectID: registered.Project.Project.ID, BindingID: *linkedWorkspace.BindingID,
		Name: "from-remote", BranchName: "from-remote", BaseRef: "refs/heads/main",
	}
	createParams, _ := json.Marshal(create)
	value, err := bindings.HandleWorkspaceCreation(t.Context(), c.Request{Method: "workspace.create", Params: createParams}, nil)
	if err != nil {
		t.Fatal(err)
	}
	created := value.(*c.WorkspaceCreateResult).Workspace
	if created.ProjectID != create.ProjectID || created.BindingID == nil || *created.BindingID != create.BindingID {
		t.Fatal("created Workspace lost its SSH owner", created)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatal("Relay did not create the checkout", err)
	}
	events, _ := NewRuntimeEventBus("remote-navigation")
	chats := NewChatService(desktop, snapshots, events, nil, NewWorkspaceResources())
	navigation, err := NewAgentNavigation(chats)
	if err != nil {
		t.Fatal(err)
	}
	defer navigation.Close()
	attachment := &nativeHostAttachment{}
	hosts := &NativeRemoteHosts{storage: desktop, navigation: navigation, attachments: map[string]*nativeHostAttachment{target.ID: attachment}}
	bindings.forgetAgents = hosts.forgetWorkspaceAgents
	active, seq, tab := true, int64(1), "remote-tab"
	now := chatNow()
	event := c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: now, Changes: []c.AgentNavigationChange{{
		Operation: "upsert", Active: &active, Summary: &c.WorkspaceAgentSummary{
			Kind: "terminal", ExecutionLive: &active, WorkspaceID: created.ID, TabID: &tab, PaneID: "remote-pane",
			Title: "Remote Terminal", Activity: "working", CreatedAt: now, UpdatedAt: now, StatusSequence: &seq,
		},
	}}}
	if err := hosts.projectAgentEvent("different-host", &event); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 0 {
		t.Fatal("a different host published an active row", snapshot, err)
	}
	if err := hosts.projectAgentEvent(target.ID, &event); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 1 || snapshot.Items[0].WorkspaceID != created.ID {
		t.Fatal("snapshot lost the Relay's active row", snapshot, err)
	}
	hosts.unconfirmHostAgents(target.ID)
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 1 || snapshot.Items[0].ExecutionLive == nil || *snapshot.Items[0].ExecutionLive {
		t.Fatal("offline Agent retained live execution ownership", snapshot, err)
	}
	// A late snapshot must not resurrect a stopped Agent, even when its tab
	// still exists in the host's persisted session.
	refreshed := make(chan error, 1)
	go func() { refreshed <- hosts.refreshAgentNavigation(t.Context(), target.ID, attachment, client) }()
	select {
	case <-snapshotStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("host never received navigation snapshot request")
	}
	item := *event.Changes[0].Summary
	removed := c.AgentNavigationEvent{Type: event.Type, EventID: uuid.NewString(), CreatedAt: now, Changes: []c.AgentNavigationChange{{Operation: "remove", WorkspaceID: created.ID, Key: item.Key()}}}
	if err := hosts.receiveAgentEvent(target.ID, attachment, c.RuntimeEventEnvelope{Sequence: 12, Event: c.RuntimeEvent{AgentNavigation: &removed}}); err != nil {
		t.Fatal(err)
	}
	snapshotReply <- c.AgentNavigationSnapshot{RuntimeInstanceID: hello.Incarnation, Sequence: 11, Items: []c.WorkspaceAgentSummary{item}}
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 0 {
		t.Fatal("late snapshot resurrected a stopped Agent", snapshot, err)
	}
	if err := hosts.receiveAgentEvent(target.ID, attachment, c.RuntimeEventEnvelope{Sequence: 13, Event: c.RuntimeEvent{AgentNavigation: &event}}); err != nil {
		t.Fatal(err)
	}
	release := remoteResources.RegisterExecution(created.ID, "test-terminal", "terminal")
	if _, err := bindings.HandleWorkspaceDetach(t.Context(), created.ID, true); err == nil {
		t.Fatal("detach did not protect the live remote terminal")
	}
	release()
	if _, err := bindings.HandleWorkspaceDetach(t.Context(), created.ID, true); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 0 {
		t.Fatal("a detached Workspace retained an active row", snapshot, err)
	}
	if restored, err := desktop.GetWorkspace(created.ID); err != nil || restored != nil {
		t.Fatal("detached Workspace survived in the desktop projection", err)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatal("detach removed the remote checkout", err)
	}
	if _, err := bindings.Sync(t.Context(), create.BindingID); err != nil {
		t.Fatal(err)
	}
	if restored, err := desktop.GetWorkspace(created.ID); err != nil || restored != nil {
		t.Fatal("sync resurrected a detached Workspace", err)
	}
	item.WorkspaceID = linkedWorkspace.ID
	event.Changes[0].Summary = &item
	if err := hosts.projectAgentEvent(target.ID, &event); err != nil {
		t.Fatal(err)
	}
	remoteResources.SetAgentActivity(item.WorkspaceID, item.Key(), "working")
	_, err = bindings.UnbindProject(t.Context(), create.BindingID)
	requireSSHCode(t, err, "PROJECT_HOST_REMOVE_BLOCKED")
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 1 {
		t.Fatal("blocked unbind discarded the Agent", snapshot, err)
	}
	remoteResources.SetAgentActivity(item.WorkspaceID, item.Key(), "idle")
	if _, err := bindings.UnbindProject(t.Context(), create.BindingID); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := navigation.Snapshot(); err != nil || len(snapshot.Items) != 0 {
		t.Fatal("unbound host retained a sidebar Agent", snapshot, err)
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatal("unbinding removed the checkout", err)
	}

}
