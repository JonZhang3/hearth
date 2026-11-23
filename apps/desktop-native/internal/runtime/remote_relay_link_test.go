package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func relayTestHello() c.RemoteRelayHello {
	return c.RemoteRelayHello{Kind: "relay.hello", ProtocolVersion: 1, BuildID: "test", Incarnation: uuid.NewString(), Platform: "linux", Arch: "arm64", HomePath: "/home/test", Capabilities: []string{"relay-lifecycle", "native-projects", "native-workspace-management", "native-files", "native-providers", "script-discovery"}}
}
func relayTestRead(t *testing.T, peer net.Conn) json.RawMessage {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var value json.RawMessage
	decoder := NewRemoteFrameDecoder(func(raw json.RawMessage) error { value = raw; return nil })
	for value == nil {
		buffer := make([]byte, 1)
		n, err := peer.Read(buffer)
		if err != nil {
			t.Fatal(err)
		}
		if err = decoder.Feed(buffer[:n]); err != nil {
			t.Fatal(err)
		}
	}
	return value
}
func relayTestWrite(t *testing.T, peer net.Conn, value any) {
	t.Helper()
	frame, err := EncodeRemoteFrame(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err = peer.Write(frame); err != nil {
		t.Fatal(err)
	}
}

// Health probes must match their own nonce; an unrelated pong cannot authorize
// workspace restoration, and a timeout must preserve existing remote sessions.
func TestRemoteRelayHealthOwnership(t *testing.T) {
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	closed := make(chan error, 1)
	link := NewRemoteRelayLink(local, time.Second, func(json.RawMessage) error { return nil }, func(err error) { closed <- err })
	defer link.Close()
	hello := relayTestHello()
	relayTestWrite(t, peer, hello)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	received, err := link.Ready(ctx)
	if err != nil || received.Incarnation != hello.Incarnation {
		t.Fatal(received, err)
	}
	done := make(chan error, 1)
	go func() { done <- link.CheckHealth(ctx, time.Second) }()
	ping, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil || ping.Kind != "relay.ping" {
		t.Fatal(ping, err)
	}
	relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.pong", ID: uuid.NewString()})
	select {
	case err := <-done:
		t.Fatal("unrelated pong satisfied probe:", err)
	default:
	}
	relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.pong", ID: ping.ID})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	go func() { done <- link.CheckHealth(ctx, 20*time.Millisecond) }()
	relayTestRead(t, peer)
	requireSSHCode(t, <-done, "REMOTE_SERVICE_UNRESPONSIVE")
	if link.IsClosed() {
		t.Fatal("health timeout destroyed existing sessions")
	}
	go func() { done <- link.CheckHealth(ctx, time.Second) }()
	relayTestRead(t, peer)
	link.Close()
	requireSSHCode(t, <-done, "SSH_CONNECTION_LOST")
	select {
	case err := <-closed:
		if err == nil {
			t.Fatal("close callback did not report the lost connection")
		}
	case <-ctx.Done():
		t.Fatal("close callback missing")
	}
}

// Missing services, invalid/truncated handshakes and handshake timeouts must
// fail readiness instead of leaving a host indefinitely marked as connecting.
func TestRemoteRelayHandshakeFailures(t *testing.T) {
	for _, kind := range []string{"absent", "unresponsive", "timeout", "truncated"} {
		local, peer := net.Pipe()
		closed := make(chan error, 1)
		link := NewRemoteRelayLink(local, 20*time.Millisecond, func(json.RawMessage) error { return nil }, func(err error) { closed <- err })
		switch kind {
		case "absent", "unresponsive":
			relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.unavailable", Reason: kind})
		case "truncated":
			if _, err := peer.Write([]byte{0, 0}); err != nil {
				t.Fatal(err)
			}
			_ = peer.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if _, err := link.Ready(ctx); err == nil {
			t.Fatal("failed handshake accepted")
		}
		select {
		case err := <-closed:
			if err == nil {
				t.Fatal("close callback did not report the lost connection")
			}
		case <-ctx.Done():
			t.Fatal("failed handshake retained channel")
		}
		cancel()
		link.Close()
		_ = peer.Close()
	}
}

// Bounded writes protect the Runtime when an authenticated peer stops reading;
// queued data must not be silently discarded or permit unbounded allocation.
func TestRemoteRelayWriteBackpressureBound(t *testing.T) {
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	link := NewRemoteRelayLink(local, time.Second, func(json.RawMessage) error { return nil }, func(error) {})
	defer link.Close()
	relayTestWrite(t, peer, relayTestHello())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := link.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 6*1024*1024)
	// Two frames fit under the queue bound; a third cannot be admitted while
	// the first write is blocked at the peer.
	for i := range payload {
		payload[i] = 'a'
	}
	if err := link.Send(string(payload)); err != nil {
		t.Fatal(err)
	}
	if err := link.Send(string(payload)); err != nil {
		t.Fatal(err)
	}
	requireSSHCode(t, link.Send(string(payload)), "REMOTE_BUSY")
	link.Close()
	if err := link.Send(nil); err == nil {
		t.Fatal("closed link accepted write")
	}
}

// An unauthenticated local process must not mutate host metadata; authenticated
// SSH reconnects must replay accepted mutations without creating duplicate Projects.
func TestNativeRemoteServiceAuthenticationAndReplay(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSQLiteStorage(filepath.Join(root, "host.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	receipts, err := OpenRemoteOperationStore(filepath.Join(root, "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	projectRoot := t.TempDir()
	adder := NewProjectAdder(storage, projectRoot, t.TempDir(), nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce, admissionOnce sync.Once
	finish := func() { releaseOnce.Do(func() { close(release) }) }
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(ctx context.Context, request c.Request) (any, error) {
		admissionOnce.Do(func() { close(entered) })
		<-release
		input, err := c.ParseProjectAddInput(request.Params)
		if err != nil {
			return nil, err
		}
		return adder.Add(ctx, *input)
	})
	if err != nil {
		t.Fatal(err)
	}
	server.EnableLifecycle(func() ([]string, error) { return []string{}, nil })
	service, err := StartNativeRemoteService(root, server)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { finish(); _ = service.Close() }()
	intruder, err := net.DialTimeout("tcp4", service.endpoint.Address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := EncodeRemoteFrame(map[string]string{"kind": "relay.attach", "token": "wrong-token"})
	if _, err := intruder.Write(raw); err != nil {
		t.Fatal(err)
	}
	_ = intruder.SetReadDeadline(time.Now().Add(time.Second))
	buffer := make([]byte, 1)
	if _, err := intruder.Read(buffer); err == nil {
		t.Fatal("invalid token gained an RPC channel")
	}
	_ = intruder.Close()
	projects, err := storage.ListProjects()
	if err != nil || len(projects) != 0 {
		t.Fatal("unauthenticated attachment changed host metadata")
	}
	if duplicate, err := StartNativeRemoteService(root, server); err == nil {
		_ = duplicate.Close()
		t.Fatal("second service stole the endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	params, _ := json.Marshal(c.ProjectAddInput{Path: projectRoot, Mode: "folder"})
	id := "reconnect-operation"
	attach := func() *RemoteRPCClient {
		t.Helper()
		channel, err := AttachNativeRemoteService(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		client := NewRemoteRPCClient(channel, NativeRemoteRPCCodec{}, time.Second)
		t.Cleanup(client.Close)
		if _, err := client.Ready(ctx); err != nil {
			t.Fatal(err)
		}
		return client
	}
	first := attach()
	failed := make(chan error, 1)
	go func() { _, err := first.Request(ctx, "project.add", params, RemoteRPCOptions{ID: &id}); failed <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	first.Close()
	assertRemoteReceipt(t, <-failed, id)
	second := attach()
	result, err := second.Request(ctx, "sshRelay.stopIfIdle", json.RawMessage(`{}`), RemoteRPCOptions{})
	if err != nil {
		t.Fatal(err)
	}
	stop := result.(*c.RemoteRelayStopResult)
	if stop.Stopped || stop.ActiveRequests < 1 {
		t.Fatal("disconnected mutation lost upgrade protection", stop)
	}
	finish()
	server.waitRequests()
	value, err := second.Request(ctx, "project.add", params, RemoteRPCOptions{ID: &id})
	if err != nil {
		t.Fatal(err)
	}
	added := value.(*c.ProjectAddResult)
	projects, err = storage.ListProjects()
	if err != nil || len(projects) != 1 || projects[0].Project.ID != added.Project.Project.ID {
		t.Fatal("accepted operation duplicated its Project", projects, err)
	}
}

// File mutations and byte grants belong to the authenticated Workspace host.
// A reconnect receipt must not duplicate a copy, an owner cannot read another
// owner's grant, and host failure must never expose a same-named desktop file.
func TestRemoteFileFlowsPreserveHostAndResourceOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	desktopStore, _ := sqliteFixture(t)
	hostStore, _ := sqliteFixture(t)
	seedSQLiteWorkspaces(t, desktopStore, "workspace")
	seedSQLiteWorkspaces(t, hostStore, "workspace")
	desktopRoot, hostRoot := t.TempDir(), t.TempDir()
	sqliteExec(t, desktopStore, `UPDATE workspaces SET path=? WHERE id='workspace'`, desktopRoot)
	sqliteExec(t, hostStore, `UPDATE workspaces SET path=? WHERE id='workspace'`, hostRoot)
	hostBinding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: hostRoot, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	hostBindingJSON, _ := json.Marshal(hostBinding)
	sqliteExec(t, hostStore, `UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'`, string(hostBindingJSON), hostRoot)
	target, err := NewSSHTargetManager(desktopStore).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "host.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: hostRoot, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, desktopStore, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(binding.Host), target.ID)
	for p, content := range map[string]string{filepath.Join(desktopRoot, "owned.txt"): "desktop private", filepath.Join(hostRoot, "owned.txt"): "host bytes"} {
		if err = os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{desktopRoot, hostRoot} {
		if _, err := projectGit(ctx, 1<<20, true, "-C", root, "init"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(desktopRoot, "local-only.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	hostFiles := NewFileService(hostStore, NewWorkspaceResources())
	defer hostFiles.Close()
	hostSessions, err := NewSessionSnapshotStore(hostStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostSessions.Close() }()
	hostEvents, _ := NewRuntimeEventBus("archive-host")
	defer hostEvents.Close()
	hostChats := NewChatService(hostStore, hostSessions, hostEvents, nil, NewWorkspaceResources())
	defer hostChats.Close()
	hostNavigation, err := NewAgentNavigation(hostChats)
	if err != nil {
		t.Fatal(err)
	}
	defer hostNavigation.Close()
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("remote-history-%d", i)
		seedSQLiteThread(t, hostStore, "workspace", id, map[string]any{"title": id, "messageCount": 1})
	}
	// Base64 for an image of this size cannot fit in one Relay frame.
	imageData := make([]byte, c.ChatImageAttachmentLimit)
	copy(imageData, "\x89PNG\r\n\x1a\n")
	imageData[len(imageData)-1] = 0x7f
	image, err := hostChats.importNativeChatAttachment(c.ChatNativeAttachmentImport{ThreadID: "remote-history-0", Name: "proof.png", Data: imageData})
	if err != nil {
		t.Fatal(err)
	}
	stamp := chatNow()
	for _, id := range []string{"remote-archive-restore", "remote-archive-delete"} {
		seedSQLiteThread(t, hostStore, "workspace", id, map[string]any{"archivedAt": stamp})
		seedSQLiteThread(t, desktopStore, "workspace", id, map[string]any{"archivedAt": stamp})
	}
	seedSQLiteWorkspaces(t, hostStore, "unowned")
	seedSQLiteThread(t, hostStore, "unowned", "unowned-archive", map[string]any{"archivedAt": stamp})
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "native-chat-archive", "native-chat-history")
	cancelledPreview := make(chan *c.FilePreviewResource, 1)
	previewClosed := make(chan struct{}, 1)
	const canceledOwner = "canceled-chat-image"
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk":
			return hostChats.Handle(ctx, request)
		case "workspaceSession.agentHistory":
			var input c.AgentHistoryRead
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return hostNavigation.History(ctx, input)
		}
		value, err := hostFiles.Handle(ctx, request)
		if err == nil && (request.Method == c.FilePreviewOpenMethod || request.Method == "files.preview.close") {
			input, _ := c.ParseFileRequest(request.Method, request.Params)
			if input.OwnerID == canceledOwner {
				if request.Method == c.FilePreviewOpenMethod {
					cancelledPreview <- value.(*c.FilePreviewResource)
					<-ctx.Done()
				} else {
					previewClosed <- struct{}{}
				}
			}
		}
		if err == nil && request.Method == "files.preview.read" {
			return RemoteBytes(value.([]byte)), nil
		}
		return value, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Events.Close()
	local, peer := net.Pipe()
	go func() { _ = server.Serve(peer); _ = peer.Close() }()
	client := NewRemoteRPCClient(local, NativeRemoteRPCCodec{}, time.Second)
	defer client.Close()
	if _, err = client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	desktopSessions, err := NewSessionSnapshotStore(desktopStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desktopSessions.Close() }()
	desktopEvents, _ := NewRuntimeEventBus("archive-desktop")
	defer desktopEvents.Close()
	desktopChats := NewChatService(desktopStore, desktopSessions, desktopEvents, nil, NewWorkspaceResources())
	defer desktopChats.Close()
	archiveOffline := false
	archives := NewRemoteChatArchive(desktopChats, func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			return nil, errors.New("wrong archive owner")
		}
		if archiveOffline {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "Offline")
		}
		return client, nil
	})
	desktopNavigation, err := NewAgentNavigation(desktopChats)
	if err != nil {
		t.Fatal(err)
	}
	defer desktopNavigation.Close()
	history, err := archives.ReadHistory(ctx, desktopNavigation, c.AgentHistoryRead{WorkspaceID: "workspace"})
	if err != nil || len(history.Items) != 8 || history.NextCursor == nil || history.RuntimeInstanceID != "archive-desktop" {
		t.Fatalf("desktop did not read the owning Relay's first history page: %+v, %v", history, err)
	}
	older, err := archives.ReadHistory(ctx, desktopNavigation, c.AgentHistoryRead{WorkspaceID: "workspace", Cursor: history.NextCursor})
	if err != nil || len(older.Items) != 1 || older.NextCursor != nil || older.Items[0].ThreadID == history.Items[7].ThreadID {
		t.Fatalf("remote pagination repeated or lost history: %+v, %v", older, err)
	}
	chatSession, err := desktopSessions.GetWorkspace("workspace")
	if err != nil {
		t.Fatal(err)
	}
	chatInput := c.ChatTabOpenInput{WorkspaceID: "workspace", ThreadID: older.Items[0].ThreadID, TabID: "desktop-history", TargetGroupID: chatSession.FocusedGroupID, OpenMode: "pinned"}
	rawOpen, _ := json.Marshal(chatInput)
	chatResult, chatHandled, err := archives.Handle(ctx, c.Request{Method: "chat.tab.open", Params: rawOpen})
	if err != nil || !chatHandled {
		t.Fatalf("could not open the remote Chat: %v", err)
	}
	openedChat := chatResult.(*c.ChatTabCreateResult)
	if len(openedChat.WorkspaceSession.Tabs) != 1 || openedChat.WorkspaceSession.Tabs[0].TabIdentity().ID != "desktop-history" ||
		!openedChat.Snapshot.Capabilities["remoteHistory"] || sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id LIKE 'remote-history-%'`) != 0 {
		t.Fatalf("opening remote history leaked transcript ownership into the desktop: %+v", openedChat)
	}
	_, _, err = archives.Handle(ctx, c.Request{Method: "chat.thread.get", Params: json.RawMessage(`{"workspaceId":"workspace","threadId":"unowned-archive"}`)})
	if err == nil {
		t.Fatal("the Relay exposed a different Workspace's Chat")
	}
	imageInput := c.ChatImageReadInput{WorkspaceID: "workspace", ThreadID: "remote-history-0", Image: *image}
	rawImage, _ := json.Marshal(imageInput)
	gotImage, handledImage, err := archives.Handle(ctx, c.Request{Method: "chat.attachments.readImage", Params: rawImage})
	if err != nil || !handledImage || !bytes.Equal(gotImage.([]byte), imageData) {
		t.Fatalf("failed to read the complete Relay-owned attachment: %v", err)
	}
	wrongScope := c.ChatImageChunkInput{ChatImageReadInput: imageInput}
	wrongScope.WorkspaceID = "unowned"
	rawChunk, _ := json.Marshal(wrongScope)
	if _, err := client.Request(ctx, "chat.attachments.readImageChunk", rawChunk, RemoteRPCOptions{}); err == nil {
		t.Fatal("a different Workspace could read the attachment")
	}
	archiveOffline = true
	created, err := desktopChats.CreateTab(c.ChatTabCreateInput{
		WorkspaceID: "workspace", TabID: "desktop-draft", TargetGroupID: chatSession.FocusedGroupID,
	})
	if err != nil {
		t.Fatal(err)
	}
	localThread := created.Snapshot.Thread
	if _, err := desktopStore.UpdateChatDraft(c.ChatDraftUpdateInput{
		ThreadID: localThread.ID, ExpectedDraftRevision: localThread.DraftRevision, Draft: "desktop only",
	}); err != nil {
		t.Fatal(err)
	}
	localOpen := chatInput
	localOpen.ThreadID, localOpen.TabID = localThread.ID, "reopen"
	rawLocal, _ := json.Marshal(localOpen)
	for _, method := range []string{"chat.thread.get", "chat.tab.open"} {
		request := c.Request{Method: method, Params: rawLocal}
		if _, handled, err := archives.Handle(ctx, request); err != nil || handled {
			t.Fatalf("%s sent a desktop-owned draft to the offline Relay: %v", method, err)
		}
		result, err := desktopChats.Handle(ctx, request)
		if err != nil {
			t.Fatalf("%s failed to resolve the existing desktop Chat: %v", method, err)
		}
		var snapshot *c.ChatThreadSnapshot
		switch result := result.(type) {
		case *c.ChatThreadSnapshot:
			snapshot = result
		case *c.ChatTabCreateResult:
			snapshot = result.Snapshot
		}
		if snapshot == nil || snapshot.Thread.ID != localThread.ID || snapshot.Thread.Draft != "desktop only" {
			t.Fatalf("%s did not recover the same desktop-owned draft", method)
		}
	}
	archiveOffline = false
	list, err := archives.list(ctx)
	if err != nil || len(list.Failures) != 0 || len(list.Items) != 2 {
		t.Fatalf("archive must list each owned remote Chat once and exclude unowned Workspace: %+v, %v", list, err)
	}
	archiveOffline = true
	partial, err := archives.list(ctx)
	if err != nil || len(partial.Items) != 0 || len(partial.Failures) != 1 || partial.Failures[0].ConnectionProfileID != target.ID {
		t.Fatalf("an unavailable host must report incomplete archives without showing mirrors: %+v, %v", partial, err)
	}
	failed := archives.delete(ctx, c.ArchivedChatDeleteInput{ThreadIDs: []string{"remote-archive-delete"}})
	if len(failed.Deleted) != 0 || len(failed.Failures) != 1 ||
		sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='remote-archive-delete'`) != 1 {
		t.Fatalf("offline deletion must leave the mirror available for recovery: %+v", failed)
	}
	archiveOffline = false
	_, handled, err := archives.Handle(ctx, c.Request{Method: "chat.manage", Params: json.RawMessage(`{"action":"restore","threadId":"remote-archive-restore"}`)})
	if err != nil || !handled || sqliteCount(t, hostStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='remote-archive-restore' AND json_extract(snapshot_json,'$.archivedAt') IS NULL`) != 1 ||
		sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='remote-archive-restore' AND json_extract(snapshot_json,'$.archivedAt') IS NULL`) != 1 {
		t.Fatalf("restore did not honor the owning Relay and its local projection: %v", err)
	}
	// Remote deletion cannot fall back to a local mirror or a different host.
	deleted := archives.delete(ctx, c.ArchivedChatDeleteInput{ThreadIDs: []string{"remote-archive-delete", "unowned-archive"}})
	if len(deleted.Deleted) != 1 || deleted.Deleted[0] != "remote-archive-delete" || len(deleted.Failures) != 1 ||
		sqliteCount(t, hostStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='unowned-archive'`) != 1 ||
		sqliteCount(t, hostStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='remote-archive-delete'`) != 0 ||
		sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='remote-archive-delete'`) != 0 {
		t.Fatalf("remote archive deletion violated host ownership: %+v", deleted)
	}
	desktopFiles := NewFileService(desktopStore, NewWorkspaceResources())
	defer desktopFiles.Close()
	offline := false
	router := NewFileHostRouter(desktopStore, desktopFiles, func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			t.Fatal("wrong host selected")
		}
		if offline {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "Offline")
		}
		return client, nil
	})
	defer router.Close()
	call := func(id, method string, input c.FileRequest) (any, error) {
		raw, _ := json.Marshal(input)
		return router.Handle(ctx, c.Request{Kind: "request", ID: id, Method: method, Params: raw})
	}
	value, err := call("host-read", "files.read", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt"})
	if err != nil || value.(*c.FileReadResult).Content != "host bytes" {
		t.Fatal("remote read used desktop identity", value, err)
	}
	// The Chat's remote binding must govern suggestions as well as opened files.
	chats := &ChatService{storage: desktopStore, pathSearch: router}
	rawSearch, _ := json.Marshal(map[string]string{"threadId": localThread.ID, "query": ""})
	value, err = chats.Handle(ctx, c.Request{Kind: "request", ID: "host-chat-paths", Method: "chat.files.search",
		Params: rawSearch})
	if err != nil {
		t.Fatal(err)
	}
	matches := value.([]c.ChatPathMatch)
	if len(matches) != 1 || matches[0] != (c.ChatPathMatch{Path: "owned.txt", Kind: "file"}) {
		t.Fatalf("Chat search leaked paths from the desktop host: %#v", matches)
	}
	copyInput := c.FileRequest{WorkspaceID: "workspace", SourceRelativePath: "owned.txt", DestinationDirectoryRelativePath: ""}
	first, err := call("copy-receipt", "files.copyEntry", copyInput)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := call("copy-receipt", "files.copyEntry", copyInput)
	if err != nil || first.(*c.FileMutationResult).RelativePath != replay.(*c.FileMutationResult).RelativePath {
		t.Fatal("copy receipt was not replayed", replay, err)
	}
	entries, err := os.ReadDir(hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	copies := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "owned copy") {
			copies++
		}
	}
	if copies != 1 {
		t.Fatal("replayed copy produced additional host files", copies)
	}
	opened, err := call("preview-open", "files.preview.open", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt", OwnerID: "window-a", Download: true})
	if err != nil {
		t.Fatal(err)
	}
	resource := opened.(*c.FilePreviewResource)
	readInput := c.FileRequest{ResourceID: resource.ResourceID, Version: resource.Version, OwnerID: "window-b", Length: 4}
	if _, err = call("intruder", "files.preview.read", readInput); err == nil {
		t.Fatal("another owner read the remote grant")
	}
	readInput.OwnerID = "window-a"
	value, err = call("preview-read", "files.preview.read", readInput)
	if err != nil || string(value.([]byte)) != "host" {
		t.Fatal("remote preview bytes lost ownership or encoding", value, err)
	}
	if _, err = call("close-owner", "files.preview.closeOwner", c.FileRequest{OwnerID: "window-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err = hostFiles.ReadPreview(ctx, "window-a", resource.ResourceID, resource.Version, 0, 4); err == nil {
		t.Fatal("owner close leaked an accepted host resource")
	}
	openCtx, cancelOpen := context.WithCancel(ctx)
	defer cancelOpen()
	cancelDone := make(chan error, 1)
	openParams, _ := json.Marshal(c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt", OwnerID: canceledOwner, Download: true})
	go func() {
		_, err := router.Handle(openCtx, c.Request{Kind: "request", ID: "cancel-preview", Method: c.FilePreviewOpenMethod, Params: openParams})
		cancelDone <- err
	}()
	select {
	case resource = <-cancelledPreview:
	case <-ctx.Done():
		t.Fatal("the canceled image never reached its Relay")
	}
	cancelOpen()
	select {
	case err := <-cancelDone:
		assertRemoteReceipt(t, err, "cancel-preview")
	case <-ctx.Done():
		t.Fatal("canceled image still occupied the host request")
	}
	select {
	case <-previewClosed:
	case <-ctx.Done():
		t.Fatal("Relay did not close the descriptor acquired before cancellation")
	}
	if _, err = hostFiles.ReadPreview(ctx, canceledOwner, resource.ResourceID, resource.Version, 0, 4); err == nil {
		t.Fatal("canceled image kept its descriptor alive")
	}
	if _, err = call("read-after-cancel", "files.read", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt"}); err != nil {
		t.Fatalf("cancelling the image interrupted other Workspace requests: %v", err)
	}
	if _, err = call("native-target", "files.resolveNativeTarget", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt", Purpose: "open"}); err == nil {
		t.Fatal("remote absolute path became a desktop shell grant")
	}
	// A busy old Relay must still let the editor save a pending draft to its owning host.
	client.SetBuildCompatible(false)
	_, err = call("pending-copy", "files.copyEntry", copyInput)
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_PENDING")
	value, err = call("recover-read", "files.read", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt"})
	if err != nil {
		t.Fatal(err)
	}
	disk := value.(*c.FileReadResult)
	_, err = call("recover-save", "files.writeTextConditional", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt", Content: "recovered draft", Baseline: &c.FileDiskBaseline{Kind: "existing", ETag: disk.ETag, Size: &disk.Size, Mtime: &disk.Mtime}})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(hostRoot, "owned.txt"))
	if err != nil || string(saved) != "recovered draft" {
		t.Fatal("old Relay lost the editor draft", err)
	}
	offline = true
	if _, err = call("offline-read", "files.read", c.FileRequest{WorkspaceID: "workspace", RelativePath: "owned.txt"}); err == nil {
		t.Fatal("offline host silently fell back to desktop filesystem")
	}
	raw, err = os.ReadFile(filepath.Join(desktopRoot, "owned.txt"))
	if err != nil || string(raw) != "desktop private" {
		t.Fatal("remote operation touched desktop data", string(raw), err)
	}
}

// An upgrade must preserve recoverable drafts and cannot admit a new host
// mutation once the old incarnation has acknowledged retirement.
func TestNativeRemoteServiceUpgradePreservesDirtyWork(t *testing.T) {
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) { return []c.ProjectWithWorkspaces{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	dirty := true
	var lock sync.Mutex
	retired := server.EnableLifecycle(func() ([]string, error) {
		lock.Lock()
		defer lock.Unlock()
		if dirty {
			return []string{"dirty-draft"}, nil
		}
		return []string{}, nil
	})
	left, right := net.Pipe()
	go func() { _ = server.Serve(right) }()
	client := NewRemoteRPCClient(left, NativeRemoteRPCCodec{}, time.Second)
	defer func() { client.Close(); server.waitRequests() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	stop := func() *c.RemoteRelayStopResult {
		t.Helper()
		value, err := client.Request(ctx, "sshRelay.stopIfIdle", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return value.(*c.RemoteRelayStopResult)
	}
	if result := stop(); result.Stopped || !slices.Contains(result.Blockers, "dirty-draft") {
		t.Fatal("upgrade ignored a dirty draft", result)
	}
	if _, err := client.Request(ctx, "project.list", json.RawMessage(`{}`), RemoteRPCOptions{}); err != nil {
		t.Fatal("blocked retirement made the old service unusable", err)
	}
	lock.Lock()
	dirty = false
	lock.Unlock()
	for !stop().Stopped {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
	}
	select {
	case <-retired:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := client.Request(ctx, "project.list", json.RawMessage(`{}`), RemoteRPCOptions{}); err == nil {
		t.Fatal("retired incarnation admitted new work")
	}
}
