package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
	"github.com/google/uuid"
)

// buildID names the build that a desktop installs on SSH hosts. Its packaging
// script sets it.
var buildID = "development"

// version is that of the release, which its packaging script sets.
var version = "development"

// remoteAccess is what another computer may do through SSH, with the Projects,
// Chats, files and Terminals of this computer. A method missing here is refused.
type remoteAccess struct {
	rpc     *runtimeRequests
	files   *r.FileService
	service string
	server  *r.RemoteRelayServer
	// providers holds what each agent was like when phones were last told.
	providers map[string]c.ProviderSnapshot
}

// openRemoteAccess serves other computers from the same data and events as the
// desktop of this one. The returned function ends that.
func openRemoteAccess(root, home, service string, rpc *runtimeRequests, files *r.FileService) (*r.RemoteAccess, func() error, error) {
	receipts, err := r.OpenRemoteOperationStore(filepath.Join(root, "operations.sqlite"))
	if err != nil {
		return nil, nil, err
	}
	access := &remoteAccess{rpc: rpc, files: files, service: service, providers: map[string]c.ProviderSnapshot{}}
	access.server, err = r.NewRemoteRelayServer(remoteHello(home, service), receipts, access.handle)
	if err != nil {
		_ = receipts.Close()
		return nil, nil, err
	}
	access.server.EnableChatDeltas(rpc.chats.ReadChatSnapshotEvent)
	stopped := access.server.EnableLifecycle(access.blockers)
	stopEvents := rpc.events.On(access.forward)
	connections := r.NewRemoteAccess(filepath.Join(root, "run"), access.server)
	closed := make(chan struct{})
	go func() {
		select {
		case <-stopped:
			rpc.clients.stop()
		case <-closed:
		}
	}()
	return connections, func() error {
		close(closed)
		connections.Close()
		stopEvents()
		return receipts.Close()
	}, nil
}

func remoteHello(home, service string) c.RemoteRelayHello {
	platform, arch := goruntime.GOOS, goruntime.GOARCH
	if platform == "windows" {
		platform = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	capabilities := []string{
		"shell", "shell-reattach", "turn-diffs", "diff-patch-export", "diff-scopes", "providers", "script-discovery", "projects", "files",
		"source-control", "worktree-management", "chat-archive", "chat-history", "chat-navigation", r.RemoteChatExecutionCapability,
		r.RemoteChatRewindCapability, r.RemoteChatSuggestionCapability, r.RemoteChatComposerCapability, r.RemoteAgentTerminalCapability,
		r.RemoteTerminalLinkCapability, r.RemoteAttachmentFileCapability, r.RemoteBrowserCapability, r.RemoteScriptRunsCapability,
	}
	if service != runtimesocket.ServiceSSH {
		capabilities = append(capabilities, r.RemoteStandaloneCapability)
	}
	return c.RemoteRelayHello{
		Kind: "relay.hello", ProtocolVersion: 1, BuildID: buildID, Incarnation: uuid.NewString(),
		Platform: platform, Arch: arch, HomePath: home, Capabilities: capabilities,
	}
}

// forward passes on what happens on this computer. Events of the SSH hosts that
// it uses itself stay here.
func (a *remoteAccess) forward(envelope c.RuntimeEventEnvelope) {
	event := envelope.Event
	if changed := event.ProviderChanged; changed != nil && event.Origin == "" {
		a.providerChanged(changed.Payload.Snapshot)
		return
	}
	if event.Origin != "" || event.ChatUpdated == nil && event.ChatAgentUpdated == nil && event.ChatNavigation == nil &&
		event.FilesChanged == nil && event.GitChanged == nil && event.ScriptRun == nil {
		return
	}
	a.publish(event)
}

// providerChanged tells phones to read the agents again, unless a check only
// confirmed what was known. The event bus calls it for one event at a time.
func (a *remoteAccess) providerChanged(snapshot c.ProviderSnapshot) {
	snapshot.CheckedAt = ""
	if known, ok := a.providers[snapshot.InstanceID]; ok && reflect.DeepEqual(known, snapshot) {
		return
	}
	a.providers[snapshot.InstanceID] = snapshot
	a.publish(c.RuntimeEvent{Type: c.HostProvidersChanged})
}

func (a *remoteAccess) publish(event c.RuntimeEvent) {
	if _, err := a.server.Events.Publish(event); err != nil {
		log.Printf("Event %s was not sent to other computers: %v", event.Type, err)
	}
}

// blockers names the work that would end if another computer replaced this
// Runtime with its own version.
func (a *remoteAccess) blockers() ([]string, error) {
	blockers := []string{}
	if a.service != runtimesocket.ServiceSSH {
		blockers = append(blockers, "standalone") // It is not theirs to replace.
	}
	if a.rpc.clients.desktopConnected() {
		blockers = append(blockers, "desktop")
	}
	projects, err := a.rpc.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	var worktrees []string
	for _, project := range projects {
		for _, worktree := range project.Worktrees {
			worktrees = append(worktrees, worktree.ID)
		}
	}
	running, err := a.rpc.resources.RelayUpgradeBlockers(context.Background(), worktrees)
	if err != nil {
		return nil, err
	}
	blockers = append(blockers, running...)
	drafts, err := a.rpc.snapshots.ListDirtyDrafts()
	if err != nil {
		return nil, err
	}
	if len(drafts) > 0 {
		blockers = append(blockers, "dirty-draft")
	}
	if a.rpc.chats.ReceivingAttachments() {
		blockers = append(blockers, "attachment-upload")
	}
	return blockers, nil
}

func (a *remoteAccess) handle(ctx context.Context, request c.Request) (any, error) {
	rpc := a.rpc
	if err := rpc.waitUntilReady(ctx, request.Method); err != nil {
		return nil, err
	}
	switch {
	case c.IsRemoteTerminalMethod(request.Method):
		return rpc.terminals.HandleRelayShell(ctx, request)
	case c.IsRemoteChatExecutionMethod(request.Method):
		return rpc.chats.HandleHosted(ctx, request)
	case c.IsRemoteScriptMethod(request.Method):
		return rpc.scripts.HandleHosted(ctx, request)
	case c.IsSourceControlMethod(request.Method):
		return rpc.sourceControl.Handle(ctx, request)
	case c.IsFileRelayMethod(request.Method):
		value, err := a.files.Handle(ctx, request)
		if data, ok := value.([]byte); ok && err == nil && request.Method == "files.preview.read" {
			return r.RemoteBytes(data), nil
		}
		return value, err
	}
	switch request.Method {
	case "provider.list":
		if _, err := c.ParseProviderListRequest(request.Params); err != nil {
			return nil, err
		}
		return rpc.providers.ListOnDemand(ctx)
	case "provider.refresh":
		// A Provider installed since may have added its directory to PATH.
		rpc.path.refresh(ctx)
		return rpc.providerRefresh.Handle(ctx, request)
	case "provider.update":
		return rpc.providerConfiguration.Update(ctx, request)
	case "provider.accounts.list", "provider.accounts.add", "provider.accounts.reauthenticate", "provider.accounts.cancelAdd",
		"provider.accounts.loginProgress", "provider.accounts.loginInput", "provider.accounts.select", "provider.accounts.rename",
		"provider.accounts.arrange", "provider.accounts.remove":
		return rpc.accounts.Handle(request, true)
	case "chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk":
		return rpc.chats.Handle(ctx, request)
	case "chatNavigation.getSnapshot":
		// Changes made since this number are sent again, which does no harm.
		// A later number could hide one.
		watermark := a.server.Events.Watermark()
		snapshot, err := rpc.navigation.Snapshot()
		snapshot.RuntimeInstanceID, snapshot.Sequence = watermark.RuntimeInstanceID, watermark.Sequence
		return snapshot, err
	case "chatNavigation.list":
		var input c.ChatListRead
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return rpc.navigation.History(ctx, input)
	case "project.list":
		return a.localProjects()
	case "project.directory.resolve", "project.directory.list":
		input, err := c.ParseProjectDirectoryInput(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "project.directory.list" {
			return rpc.projects.ListDirectories(ctx, input.Path)
		}
		return rpc.projects.ResolveDirectory(ctx, input.Path, input.Except)
	case "project.create", "project.add", "project.clone", "project.folder.clone", "project.folder.discard":
		return rpc.projects.HandleLocalProjectMutation(ctx, request, a.publish)
	case "project.sync":
		id, err := c.ParseProjectIdentityInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.queue.Run(id, func() (any, error) { return rpc.projects.RefreshLocal(ctx, id) })
	case "project.remove.inspect":
		return rpc.removal.Handle(ctx, request)
	case "script.discover":
		return rpc.scripts.Handle(ctx, request)
	case c.SSHHostPortsMethod:
		return rpc.webServers.HostPorts(ctx)
	case "worktree.createOptions", "worktree.references.search", "worktree.create":
		return rpc.projects.HandleWorktreeCreation(ctx, request, rpc.queue)
	case "worktree.update":
		return a.renameWorktree(request)
	case "worktree.detach.inspect", "worktree.remove.inspect":
		var input c.WorktreeRemoveInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if request.Method == "worktree.detach.inspect" {
			return rpc.projects.InspectWorktreeDetach(ctx, input.WorktreeID, rpc.snapshots, rpc.resources)
		}
		return rpc.projects.InspectWorktreeRemoval(ctx, input.WorktreeID, rpc.snapshots, rpc.resources)
	}
	return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: fmt.Sprintf("Unsupported host method: %s", request.Method)}
}

func (a *remoteAccess) renameWorktree(request c.Request) (any, error) {
	input, err := c.ParseWorktreeUpdateInput(request.Params)
	if err != nil {
		return nil, err
	}
	worktree, err := a.rpc.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, &c.RuntimeError{Code: "WORKTREE_NOT_FOUND", Message: "The Worktree does not exist."}
	}
	return a.rpc.queue.Run(worktree.ProjectID, func() (any, error) {
		if err := r.AssertLocalWorktree(a.rpc.storage, input.WorktreeID); err != nil {
			return nil, err
		}
		return a.rpc.storage.UpdateWorktreeDisplayName(input.WorktreeID, input.DisplayName)
	})
}

// localProjects leaves out what belongs to the SSH hosts of this computer.
func (a *remoteAccess) localProjects() ([]c.ProjectWithWorktrees, error) {
	projects, err := a.rpc.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	result := []c.ProjectWithWorktrees{}
	for _, project := range projects {
		if project.Project.ID == c.StandaloneProjectID {
			continue
		}
		local := project
		local.Worktrees = nil
		for _, worktree := range project.Worktrees {
			if r.AssertLocalWorktree(a.rpc.storage, worktree.ID) == nil {
				local.Worktrees = append(local.Worktrees, worktree)
			}
		}
		if len(local.Worktrees) > 0 {
			result = append(result, local)
		}
	}
	return result, nil
}

// attachRemote joins the input and output of an SSH session to the Runtime of
// this computer.
func attachRemote(ctx context.Context, root, agent string) error {
	connection, err := dialRemote(ctx, root, agent)
	if err != nil {
		return err
	}
	defer func() { _ = connection.Close() }()
	go func() {
		_, _ = io.Copy(connection, os.Stdin)
		// Answers to what the other computer sent may still follow.
		if half, ok := connection.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = connection.Close()
		}
	}()
	_, err = io.Copy(os.Stdout, connection)
	return err
}

// dialRemote prefers a hearth-relay of an earlier version that still has work,
// as its data moves over only after it has ended.
func dialRemote(ctx context.Context, root, agent string) (net.Conn, error) {
	if connection, err := r.AttachLegacyRelay(ctx, r.LegacyRelayRoot(root), agent); err == nil {
		return connection, nil
	}
	connection, _, err := runtimesocket.Dial(ctx, root, runtimesocket.Hello{Channel: runtimesocket.ChannelRemote, PID: os.Getpid(), Agent: agent})
	return connection, err
}
