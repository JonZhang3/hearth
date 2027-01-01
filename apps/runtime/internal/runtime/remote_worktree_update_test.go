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
// after a later successful operation for that Worktree.
func TestRemoteWorktreeRenameThroughRelay(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: "/remote", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(binding.Host), target.ID)
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	defer client.Close()
	relayTestWrite(t, peer, relayTestHello())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	events, _ := NewRuntimeEventBus("worktree-update")
	router := NewRemoteWorktreeUpdateRouter(storage, func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			t.Error("wrong Relay selected")
		}
		return client, nil
	}, NewRemoteWorktreeStatus(events))
	service := NewWorktreeUpdateService(storage, router, &KeyedOperationQueue{})
	request := c.Request{Kind: "request", ID: "rename-operation", Method: "worktree.update", PluginPolicy: json.RawMessage(`{"owner":"desktop-a","revision":7,"disabled":["private-plugin"]}`), Params: json.RawMessage(`{"worktreeId":"worktree","displayName":"  New remote name  "}`)}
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
	before, _ := storage.GetWorktree("worktree")
	if before.DisplayName != nil && *before.DisplayName != nil {
		t.Fatal("unconfirmed remote rename changed mirror")
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: false, Error: &c.RuntimeError{Code: "SSH_CONNECTION_LOST", Message: "Host unavailable"}})
	requireSSHCode(t, <-failed, "SSH_CONNECTION_LOST")
	result := make(chan *c.Worktree, 1)
	go func() {
		worktree, err := service.Handle(ctx, request)
		if err != nil {
			failed <- err
		} else {
			result <- worktree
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
	case worktree := <-result:
		if worktree.ProjectID != "project" || *worktree.BindingID != "binding" || **worktree.DisplayName != name {
			t.Fatal(worktree)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("rename not settled")
	}
	saved, _ := storage.GetWorktree("worktree")
	if **saved.DisplayName != name {
		t.Fatal("confirmed name not persisted")
	}
	wrong := request
	wrong.Host = json.RawMessage(`{"kind":"local"}`)
	_, err = service.Handle(ctx, wrong)
	requireSSHCode(t, err, "WORKTREE_HOST_MISMATCH")
	client.SetBuildCompatible(false)
	_, err = service.Handle(ctx, request)
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_PENDING")
}

type projectTestRelay struct{ client *RemoteRPCClient }

func (r projectTestRelay) Relay(context.Context, string) (*RemoteRPCClient, error) {
	return r.client, nil
}

// offlineTestRelay is a host that cannot be reached.
type offlineTestRelay struct{ projectTestRelay }

func (offlineTestRelay) Relay(context.Context, string) (*RemoteRPCClient, error) {
	return nil, sshPromptError("SSH_HOST_UNREACHABLE", "The host cannot be reached.")
}

func (r projectTestRelay) Label(string) (string, error) { return "Host", nil }

func TestRemoteProjectAddRetainsIdentityAndScansOnOwningHost(t *testing.T) {
	t.Parallel()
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
	remoteSessions, err := NewChatViewStore(remote, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = remoteSessions.Close() }()
	remoteResources := NewWorktreeResources()
	remoteQueue := &KeyedOperationQueue{}
	remoteSource := NewSourceControlService(NewFileService(remote, remoteResources))
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "source-control")
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "project.directory.resolve":
			input, err := c.ParseProjectDirectoryInput(request.Params)
			if err != nil {
				return nil, err
			}
			return adder.ResolveDirectory(ctx, input.Path, input.Except)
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
		case "worktree.createOptions", "worktree.references.search", "worktree.create":
			return adder.HandleWorktreeCreation(ctx, request, remoteQueue)
		case "git.branch":
			return remoteSource.Handle(ctx, request)
		case "worktree.remove.inspect":
			var input c.WorktreeRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return adder.InspectWorktreeRemoval(ctx, input.WorktreeID, remoteSessions, remoteResources)
		case "worktree.detach.inspect":
			var input c.WorktreeRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return adder.InspectWorktreeDetach(ctx, input.WorktreeID, remoteSessions, remoteResources)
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
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, 10*time.Second)
	defer func() {
		client.Close()
		_ = peer.Close()
		if err := <-serverDone; err != nil && !errors.Is(err, io.ErrClosedPipe) {
			t.Error(err)
		}
	}()
	client.SetBuildCompatible(true)
	snapshots, err := NewChatViewStore(desktop, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshots.Close() }()
	bindings := NewRemoteProjectBindings(desktop, projectTestRelay{client}, &KeyedOperationQueue{}, snapshots, NewWorktreeResources())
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
	if first.WorktreeID == nil || second.WorktreeID == nil ||
		first.Project.Project.ID != second.Project.Project.ID || *first.WorktreeID != *second.WorktreeID {
		t.Fatal("reopening a remote checkout duplicated its Project or Worktree", first, second)
	}
	if localBinding, err := desktop.GetLocalProjectBinding(first.Project.Project.ID); err != nil || localBinding != nil {
		t.Fatal("remote checkout received a local binding", localBinding, err)
	}
	commands := NewScriptService(desktop)
	commands.AttachRelay(projectTestRelay{client}.Relay)
	params, _ := json.Marshal(map[string]string{"worktreeId": *first.WorktreeID})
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
	var linkedWorktree *c.Worktree
	for _, worktree := range registered.Project.Worktrees {
		if !worktree.IsMainWorktree {
			linkedWorktree = &worktree
		}
	}
	if linkedWorktree == nil || linkedWorktree.BindingID == nil {
		t.Fatal("the linked checkout was not mirrored")
	}
	if err := desktop.detachSidebarWorktree(t.Context(), linkedWorktree.ID, *linkedWorktree.BindingID, linkedWorktree.Path); err != nil {
		t.Fatal(err)
	}
	// A retry after the desktop response is lost must restore the same
	// checkout. Reopening later must still reuse it after the detach record is gone.
	reopenID := uuid.NewString()
	for _, operationID := range []string{reopenID, reopenID, uuid.NewString()} {
		reopened := add(linked, "detect", operationID)
		if reopened.WorktreeID == nil || *reopened.WorktreeID != linkedWorktree.ID ||
			reopened.Project.Project.ID != registered.Project.Project.ID {
			t.Fatal("reopening selected a different Project or Worktree", reopened)
		}
	}

	// Another client can register a managed checkout before this desktop has
	// mirrored it. Opening by path must find that Worktree on the Relay.
	otherPath := filepath.Join(workRoot, "other-client")
	git("-C", repo, "worktree", "add", "-b", "other-client", otherPath)
	remoteProject, err := remote.FindLocalProjectByPath(canonicalProjectPath(repo))
	if err != nil || remoteProject == nil {
		t.Fatal("Relay Project is unavailable", err)
	}
	if _, err := adder.Sync(t.Context(), remoteProject.ID); err != nil {
		t.Fatal(err)
	}
	otherWorktree, err := remote.FindLocalWorktreeByPath(canonicalProjectPath(otherPath))
	if err != nil || otherWorktree == nil {
		t.Fatal("Relay did not register the other client's checkout", err)
	}
	if mirrored, err := desktop.GetWorktree(otherWorktree.ID); err != nil || mirrored != nil {
		t.Fatal("fixture unexpectedly mirrored the other client's checkout", err)
	}
	opened := add(otherPath, "detect", uuid.NewString())
	if opened.WorktreeID == nil || *opened.WorktreeID != otherWorktree.ID ||
		opened.Project.Project.ID != registered.Project.Project.ID {
		t.Fatal("opening by path did not reuse the Relay's checkout", opened)
	}

	// A folder of the host can be in several Projects, each with one of its own there.
	mixed := func(path string) *c.ProjectWithWorktrees {
		t.Helper()
		project := newProject("mixed")
		here := project
		here.RootPath, here.VCS = t.TempDir(), "none"
		if err := desktop.addProjectFolders(here, []newFolder{{binding: newLocalFolder("local:"+here.ID, here)}}); err != nil {
			t.Fatal(err)
		}
		bound, err := bindings.Bind(t.Context(), c.ProjectHostBindInput{ProjectID: here.ID, ConnectionProfileID: target.ID, OperationID: uuid.NewString(), Source: c.ProjectHostSource{Kind: "existing", Path: path}})
		if err != nil {
			t.Fatal(err)
		}
		return bound
	}
	if both := mixed(repo); len(*both.HostBindings) != 2 || *(*both.HostBindings)[1].RemoteProjectID == *(*registered.Project.HostBindings)[0].RemoteProjectID {
		t.Fatalf("two Projects share one on the host: %+v", both.HostBindings)
	}
	if again := add(repo, "detect", uuid.NewString()); again.Project.Project.ID != registered.Project.Project.ID {
		t.Fatal("adding the folder again did not lead to its Project", again.Project)
	}
	lone := t.TempDir()
	git("init", "-b", "main", lone)
	git("-C", lone, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "fixture")
	among := mixed(lone)
	alone := add(lone, "detect", uuid.NewString())
	if alone.Project.Project.ID == among.Project.ID || len(*alone.Project.HostBindings) != 1 {
		t.Fatal("a folder of a Project is no Project by itself", alone.Project)
	}
	if again := add(lone, "detect", uuid.NewString()); again.Project.Project.ID != alone.Project.Project.ID {
		t.Fatal("adding the folder again did not lead to its Project", again.Project)
	}

	create := c.WorktreeCreateInput{
		OperationID: uuid.NewString(), ProjectID: registered.Project.Project.ID, BindingID: *linkedWorktree.BindingID,
		Name: "from-remote", BranchName: "from-remote", BaseRef: "refs/heads/main",
	}
	createParams, _ := json.Marshal(create)
	value, err := bindings.HandleWorktreeCreation(t.Context(), c.Request{Method: "worktree.create", Params: createParams}, nil)
	if err != nil {
		t.Fatal(err)
	}
	created := value.(*c.WorktreeCreateResult).Worktree
	if created.ProjectID != create.ProjectID || created.BindingID == nil || *created.BindingID != create.BindingID {
		t.Fatal("created Worktree lost its SSH owner", created)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatal("Relay did not create the checkout", err)
	}

	// A Chat asked for a Worktree and never heard back. Sending again, with
	// another file named by then, must find the one the host created, wait for
	// one it is still creating, and ask anew only when nothing can come of it.
	for _, name := range []string{"asked", "named"} {
		if err := os.WriteFile(filepath.Join(repo, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("-C", repo, "add", ".")
	git("-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "files")
	chats := sqliteChatService(t, desktop, snapshots)
	landing, err := chats.createTab(context.Background(), c.ChatTabCreateInput{WorktreeID: *registered.WorktreeID, Landing: true})
	if err != nil {
		t.Fatal(err)
	}
	chat := landing.Snapshot.Thread
	if _, err := desktop.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: chat.ID, Draft: "Go", ExpectedDraftRevision: chat.DraftRevision,
		Document: json.RawMessage(`{"contexts":[{"id":"file","kind":"file","label":"named","pathKind":"file"}]}`)}); err != nil {
		t.Fatal(err)
	}
	asked := c.WorktreeCreateInput{OperationID: uuid.NewString(), ProjectID: create.ProjectID, BindingID: create.BindingID, BaseRef: "refs/heads/main", RequiredPaths: []string{"asked"}}
	askedParams, _ := json.Marshal(asked)
	if value, err = bindings.HandleWorktreeCreation(t.Context(), c.Request{Method: "worktree.create", Params: askedParams}, nil); err != nil {
		t.Fatal(err)
	}
	unheard := value.(*c.WorktreeCreateResult).Worktree
	source := NewSourceControlService(NewFileService(desktop, NewWorktreeResources()))
	prepare := func(host *RemoteProjectBindings) (*c.ChatCheckoutResult, error) {
		t.Helper()
		if err := desktop.mutateChat(chat.ID, func(thread *c.ChatThread, _ *chatWrite) error {
			thread.Checkout = &c.ChatCheckout{NewWorktree: true, Ref: asked.BaseRef, OperationID: asked.OperationID, Paths: asked.RequiredPaths}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		params, _ := json.Marshal(c.ChatCheckoutInput{ThreadID: chat.ID})
		return host.PrepareChatCheckout(t.Context(), c.Request{ID: uuid.NewString(), Method: c.ChatCheckoutPrepareMethod, Params: params}, nil, chats,
			func(ctx context.Context, request c.Request) (any, error) {
				return source.HandleHost(ctx, request, projectTestRelay{client}.Relay)
			})
	}
	remembers := func() {
		t.Helper()
		snapshot, err := desktop.ReadChatSnapshot(chat.ID, 1, nil)
		if err != nil || snapshot.Thread.Checkout == nil || snapshot.Thread.Checkout.OperationID != asked.OperationID {
			t.Fatalf("the Chat forgot a Worktree its host may have created: %v", err)
		}
	}
	if result, err := prepare(bindings); err != nil || result.Created.Worktree.ID != unheard.ID {
		t.Fatalf("the Worktree the host created was not found: %v", err)
	}
	offline := NewRemoteProjectBindings(desktop, offlineTestRelay{}, &KeyedOperationQueue{}, snapshots, NewWorktreeResources())
	if _, err := prepare(offline); err == nil {
		t.Fatal("a Worktree was created on a host that cannot be reached")
	}
	remembers()
	if _, err := receipts.db.Exec(`UPDATE operation_receipts SET response_json=NULL WHERE id=?`, asked.OperationID); err != nil {
		t.Fatal(err)
	}
	receipts.mu.Lock()
	receipts.running[asked.OperationID] = true
	receipts.mu.Unlock()
	_, err = prepare(bindings)
	requireSSHCode(t, err, "REMOTE_OUTCOME_UNKNOWN")
	remembers()
	receipts.mu.Lock()
	delete(receipts.running, asked.OperationID)
	receipts.mu.Unlock()
	fresh, err := prepare(bindings)
	if err != nil || fresh.Created.Worktree.ID == unheard.ID {
		t.Fatalf("a creation its host never finished blocks the Chat for good: %v", err)
	}

	release := remoteResources.RegisterExecution(created.ID, "test-terminal", "terminal")
	if _, err := bindings.HandleWorktreeDetach(t.Context(), created.ID, true); err == nil {
		t.Fatal("detach did not protect the live remote terminal")
	}
	release()
	if _, err := bindings.HandleWorktreeDetach(t.Context(), created.ID, true); err != nil {
		t.Fatal(err)
	}
	// The detached Worktree stays as a tombstone so its Chats survive.
	if restored, err := desktop.GetWorktree(created.ID); err != nil || restored == nil || restored.Availability != "removed" {
		t.Fatal("detach did not retire the Worktree while keeping its identity", restored, err)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatal("detach removed the remote checkout", err)
	}
	if _, err := bindings.Sync(t.Context(), create.BindingID); err != nil {
		t.Fatal(err)
	}
	if restored, err := desktop.GetWorktree(created.ID); err != nil || restored == nil || restored.Availability != "removed" {
		t.Fatal("sync resurrected a detached Worktree", restored, err)
	}
	remoteResources.SetAgentActivity(linkedWorktree.ID, "remote-agent", "working")
	_, err = bindings.UnbindProject(t.Context(), create.BindingID)
	requireSSHCode(t, err, "PROJECT_HOST_REMOVE_BLOCKED")
	remoteResources.SetAgentActivity(linkedWorktree.ID, "remote-agent", "idle")
	if _, err := bindings.UnbindProject(t.Context(), create.BindingID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatal("unbinding removed the checkout", err)
	}
}
