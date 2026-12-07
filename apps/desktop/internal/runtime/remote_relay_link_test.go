package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"image"
	"image/png"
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
	return c.RemoteRelayHello{Kind: "relay.hello", ProtocolVersion: 1, BuildID: "test", Incarnation: uuid.NewString(), Platform: "linux", Arch: "arm64", HomePath: "/home/test", Capabilities: []string{"relay-lifecycle", "projects", "worktree-management", "files", "providers", "script-discovery"}}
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
// worktree restoration, and a timeout must preserve existing remote sessions.
func TestRemoteRelayHealthOwnership(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
func TestRemoteServiceAuthenticationAndReplay(t *testing.T) {
	t.Parallel()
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
	service, err := StartRemoteService(root, server)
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
	if duplicate, err := StartRemoteService(root, server); err == nil {
		_ = duplicate.Close()
		t.Fatal("second service stole the endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	params, _ := json.Marshal(c.ProjectAddInput{Path: projectRoot, Mode: "folder"})
	id := "reconnect-operation"
	attach := func() *RemoteRPCClient {
		t.Helper()
		channel, err := AttachRemoteService(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		client := NewRemoteRPCClient(channel, RelayRPCCodec{}, time.Second)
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

func TestRelayChatReplayNegotiatesDeltaAndLegacySnapshot(t *testing.T) {
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer receipts.Close()
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) {
		return nil, errors.New("unexpected remote request")
	})
	if err != nil {
		t.Fatal(err)
	}
	thread := c.ChatThread{ID: "chat", WorktreeID: "worktree", Status: "running"}
	reply := c.ChatMessage{ID: "reply", ThreadID: thread.ID, Role: "assistant", Content: "full reply"}
	server.EnableChatDeltas(func(id string) (c.RuntimeEvent, error) {
		if id != thread.ID {
			return c.RuntimeEvent{}, errors.New("wrong Chat")
		}
		return chatSnapshotEvent(&c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 9,
			Messages: []c.ChatMessage{{ID: "prompt", ThreadID: thread.ID, Role: "user"}, reply}}), nil
	})
	base := int64(4)
	if _, err := server.Events.Publish(c.RuntimeEvent{Type: "chat.updated", ChatUpdated: &c.ChatUpdatedEvent{
		Type: "chat.updated", EventID: "delta", Thread: thread, ThreadID: thread.ID, WorktreeID: thread.WorktreeID,
		BaseSequence: &base, Sequence: 9, Messages: []c.ChatMessage{reply},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, optedIn := range []bool{false, true} {
		local, peer := net.Pipe()
		done := make(chan error, 1)
		go func() { done <- server.Serve(local) }()
		hello, err := c.ParseRemoteRelayHello(relayTestRead(t, peer))
		if err != nil || !slices.Contains(hello.Capabilities, c.RemoteChatDeltaCapability) {
			peer.Close()
			t.Fatalf("Chat delta negotiation unavailable: %+v, %v", hello, err)
		}
		relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.resume", Incarnation: hello.Incarnation, ChatDelta: optedIn})
		event, err := c.ParseRuntimeEventEnvelope(relayTestRead(t, peer))
		peer.Close()
		<-done
		if err != nil || event.Sequence != 1 || event.Event.ChatUpdated == nil {
			t.Fatalf("reconnecting client lost its replay cursor: %+v, %v", event, err)
		}
		update := event.Event.ChatUpdated
		wantRows := 2
		if optedIn {
			wantRows = 1
		}
		if (update.BaseSequence != nil) != optedIn || len(update.Messages) != wantRows {
			t.Fatalf("replay delivered an incompatible transcript format: %+v", update)
		}
	}
}

// File mutations and byte grants belong to the authenticated Worktree host.
// A reconnect receipt must not duplicate a copy, an owner cannot read another
// owner's grant, and host failure must never expose a same-named desktop file.
func TestRemoteFileFlowsPreserveHostAndResourceOwnership(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	desktopStore, _ := sqliteFixture(t)
	hostStore, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, desktopStore, "worktree")
	seedSQLiteWorktrees(t, hostStore, "worktree")
	desktopRoot, hostRoot := t.TempDir(), t.TempDir()
	sqliteExec(t, desktopStore, `UPDATE worktrees SET path=? WHERE id='worktree'`, desktopRoot)
	sqliteExec(t, hostStore, `UPDATE worktrees SET path=? WHERE id='worktree'`, hostRoot)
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
	hostFiles := NewFileService(hostStore, NewWorktreeResources())
	defer hostFiles.Close()
	hostSessions, err := NewSessionSnapshotStore(hostStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostSessions.Close() }()
	hostEvents, _ := NewRuntimeEventBus("archive-host")
	defer hostEvents.Close()
	hostChats := NewChatService(hostStore, hostSessions, hostEvents, nil, NewWorktreeResources())
	defer hostChats.Close()
	hostNavigation, err := NewAgentNavigation(hostChats)
	if err != nil {
		t.Fatal(err)
	}
	defer hostNavigation.Close()
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("remote-history-%d", i)
		seedSQLiteThread(t, hostStore, "worktree", id, map[string]any{"title": id, "messageCount": 1})
	}
	// Base64 for an image of this size cannot fit in one Relay frame.
	imageData := make([]byte, c.ChatImageAttachmentLimit)
	copy(imageData, "\x89PNG\r\n\x1a\n")
	imageData[len(imageData)-1] = 0x7f
	image, err := hostChats.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: "remote-history-0", Name: "proof.png", Data: imageData})
	if err != nil {
		t.Fatal(err)
	}
	stamp := chatNow()
	for _, id := range []string{"remote-archive-restore", "remote-archive-delete"} {
		seedSQLiteThread(t, hostStore, "worktree", id, map[string]any{"archivedAt": stamp})
		seedSQLiteThread(t, desktopStore, "worktree", id, map[string]any{"archivedAt": stamp})
	}
	seedSQLiteWorktrees(t, hostStore, "unowned")
	seedSQLiteThread(t, hostStore, "unowned", "unowned-archive", map[string]any{"archivedAt": stamp})
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "chat-archive", "chat-history")
	cancelledPreview := make(chan *c.FilePreviewResource, 1)
	previewClosed := make(chan struct{}, 1)
	const canceledOwner = "canceled-chat-image"
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		switch request.Method {
		case "chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk":
			return hostChats.Handle(ctx, request)
		case "worktreeSession.agentHistory":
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
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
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
	desktopChats := NewChatService(desktopStore, desktopSessions, desktopEvents, nil, NewWorktreeResources())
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
	history, err := archives.ReadHistory(ctx, desktopNavigation, c.AgentHistoryRead{WorktreeID: "worktree"})
	if err != nil || len(history.Items) != 8 || history.NextCursor == nil || history.RuntimeInstanceID != "archive-desktop" {
		t.Fatalf("desktop did not read the owning Relay's first history page: %+v, %v", history, err)
	}
	older, err := archives.ReadHistory(ctx, desktopNavigation, c.AgentHistoryRead{WorktreeID: "worktree", Cursor: history.NextCursor})
	if err != nil || len(older.Items) != 1 || older.NextCursor != nil || older.Items[0].ThreadID == history.Items[7].ThreadID {
		t.Fatalf("remote pagination repeated or lost history: %+v, %v", older, err)
	}
	chatSession, err := desktopSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	chatInput := c.ChatTabOpenInput{WorktreeID: "worktree", ThreadID: older.Items[0].ThreadID, TabID: "desktop-history", TargetGroupID: chatSession.FocusedGroupID, OpenMode: "pinned"}
	rawOpen, _ := json.Marshal(chatInput)
	chatResult, chatHandled, err := archives.Handle(ctx, c.Request{Method: "chat.tab.open", Params: rawOpen})
	if err != nil || !chatHandled {
		t.Fatalf("could not open the remote Chat: %v", err)
	}
	openedChat := chatResult.(*c.ChatTabCreateResult)
	if len(openedChat.WorktreeSession.Tabs) != 1 || openedChat.WorktreeSession.Tabs[0].TabIdentity().ID != "desktop-history" ||
		openedChat.Snapshot.Execution != c.ChatExecutionHostHistory || sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id LIKE 'remote-history-%'`) != 0 {
		t.Fatalf("opening remote history leaked transcript ownership into the desktop: %+v", openedChat)
	}
	_, _, err = archives.Handle(ctx, c.Request{Method: "chat.thread.get", Params: json.RawMessage(`{"worktreeId":"worktree","threadId":"unowned-archive"}`)})
	if err == nil {
		t.Fatal("the Relay exposed a different Worktree's Chat")
	}
	imageInput := c.ChatImageReadInput{WorktreeID: "worktree", ThreadID: "remote-history-0", Image: *image}
	rawImage, _ := json.Marshal(imageInput)
	gotImage, handledImage, err := archives.Handle(ctx, c.Request{Method: "chat.attachments.readImage", Params: rawImage})
	if err != nil || !handledImage || !bytes.Equal(gotImage.([]byte), imageData) {
		t.Fatalf("failed to read the complete Relay-owned attachment: %v", err)
	}
	wrongScope := c.ChatImageChunkInput{ChatImageReadInput: imageInput}
	wrongScope.WorktreeID = "unowned"
	rawChunk, _ := json.Marshal(wrongScope)
	if _, err := client.Request(ctx, "chat.attachments.readImageChunk", rawChunk, RemoteRPCOptions{}); err == nil {
		t.Fatal("a different Worktree could read the attachment")
	}
	archiveOffline = true
	created, err := desktopChats.CreateTab(c.ChatTabCreateInput{
		WorktreeID: "worktree", TabID: "desktop-draft", TargetGroupID: chatSession.FocusedGroupID,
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
		t.Fatalf("archive must list each owned remote Chat once and exclude unowned Worktree: %+v, %v", list, err)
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
	desktopFiles := NewFileService(desktopStore, NewWorktreeResources())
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
	value, err := call("host-read", "files.read", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt"})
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
	copyInput := c.FileRequest{WorktreeID: "worktree", SourceRelativePath: "owned.txt", DestinationDirectoryRelativePath: ""}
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
	opened, err := call("preview-open", "files.preview.open", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt", OwnerID: "window-a", Download: true})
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
	openParams, _ := json.Marshal(c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt", OwnerID: canceledOwner, Download: true})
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
	if _, err = call("read-after-cancel", "files.read", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt"}); err != nil {
		t.Fatalf("cancelling the image interrupted other Worktree requests: %v", err)
	}
	if _, err = call("native-target", "files.resolveNativeTarget", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt", Purpose: "open"}); err == nil {
		t.Fatal("remote absolute path became a desktop shell grant")
	}
	// A busy old Relay must still let the editor save a pending draft to its owning host.
	client.SetBuildCompatible(false)
	_, err = call("pending-copy", "files.copyEntry", copyInput)
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_PENDING")
	value, err = call("recover-read", "files.read", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt"})
	if err != nil {
		t.Fatal(err)
	}
	disk := value.(*c.FileReadResult)
	_, err = call("recover-save", "files.writeTextConditional", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt", Content: "recovered draft", Baseline: &c.FileDiskBaseline{Kind: "existing", ETag: disk.ETag, Size: &disk.Size, Mtime: &disk.Mtime}})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(hostRoot, "owned.txt"))
	if err != nil || string(saved) != "recovered draft" {
		t.Fatal("old Relay lost the editor draft", err)
	}
	offline = true
	if _, err = call("offline-read", "files.read", c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt"}); err == nil {
		t.Fatal("offline host silently fell back to desktop filesystem")
	}
	raw, err = os.ReadFile(filepath.Join(desktopRoot, "owned.txt"))
	if err != nil || string(raw) != "desktop private" {
		t.Fatal("remote operation touched desktop data", string(raw), err)
	}
}

// An upgrade must preserve recoverable drafts and cannot admit a new host
// mutation once the old incarnation has acknowledged retirement.
func TestRemoteServiceUpgradePreservesDirtyWork(t *testing.T) {
	t.Parallel()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) { return []c.ProjectWithWorktrees{}, nil })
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
	client := NewRemoteRPCClient(left, RelayRPCCodec{}, time.Second)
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

// An SSH Worktree Chat must run its Provider turn on its host. The first send
// hands the unsent desktop Chat to that host, so the desktop keeps no copy it
// could run; a retried send cannot duplicate the Chat or its message, and the
// desktop accepts host updates only for Chats that host owns.
func TestSSHChatRunsOnItsHostAfterFirstSend(t *testing.T) {
	t.Parallel()
	if os.Getenv("GOOS") == "windows" || filepath.Separator != '/' {
		t.Skip("Fixture app server uses a POSIX shell.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	desktopStore, _ := sqliteFixture(t)
	hostStore, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, desktopStore, "worktree")
	seedSQLiteWorktrees(t, hostStore, "worktree")
	hostRoot := t.TempDir()
	const ts = "2026-11-23T12:00:00.000Z"
	sqliteExec(t, hostStore, `UPDATE worktrees SET path=? WHERE id='worktree'`, hostRoot)
	hostBinding, _ := json.Marshal(c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: hostRoot, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: ts, UpdatedAt: ts})
	sqliteExec(t, hostStore, `UPDATE project_host_bindings SET snapshot_json=?,root_path=? WHERE id='binding'`, string(hostBinding), hostRoot)
	target, err := NewSSHTargetManager(desktopStore).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "host.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: hostRoot, VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: ts, UpdatedAt: ts}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, desktopStore, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(binding.Host), target.ID)

	// The host's Codex answers one turn; a second turn/start would be recorded.
	codex := filepath.Join(t.TempDir(), "codex")
	turns := filepath.Join(t.TempDir(), "turns")
	turnInput := filepath.Join(t.TempDir(), "input.json")
	fixture := `#!/bin/sh
while IFS= read -r line; do
	case "$line" in *'"id":'*) ;; *) continue;; esac
	case "$line" in
		*'"method":"thread/start"'*) endpoint=${line#*'"url":"http://'}; origin=http://${endpoint%%/*}; value='{"thread":{"id":"codex-remote"}}';;
		*'"method":"mcpServerStatus/list"'*) name=${line#*'"serverName":"'}; name=${name%%'"'*}; value='{"data":[{"name":"'$name'","httpOrigin":"'$origin'","runtimeStatus":"ready"}]}';;
		*'"method":"thread/fork"'*) endpoint=${line#*'"url":"http://'}; origin=http://${endpoint%%/*}; value='{"thread":{"id":"codex-fork"}}';;
		*'"method":"thread/read"'*) tid=${line#*'"threadId":"'}; tid=${tid%%'"'*}; value='{"thread":{"id":"'$tid'","cwd":"` + hostRoot + `","turns":[{"id":"turn-1","items":[{"id":"prompt","type":"userMessage","content":[{"type":"text","text":"Run on the host"}]},{"id":"answer","type":"agentMessage","text":"Answer from the host"}]}]}}';;
		*'"method":"turn/start"'*) value='{"turn":{"id":"turn-1"}}'; printf x >> "` + turns + `"; printf '%s\n' "$line" > "` + turnInput + `";;
		*) value='{}';;
	esac
	id=${line#*'"id":'}
	id=${id%%[,\}]*}
	printf '{"id":%s,"result":%s}\n' "$id" "$value"
	case "$line" in
		*'"method":"turn/start"'*)
			printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"codex-remote","turnId":"turn-1","itemId":"answer","delta":"Answer from"}}'
			printf '%s\n' '{"method":"item/agentMessage/delta","params":{"threadId":"codex-remote","turnId":"turn-1","itemId":"answer","delta":" the host"}}'
			printf '%s\n' '{"method":"item/completed","params":{"threadId":"codex-remote","turnId":"turn-1","item":{"id":"answer","type":"agentMessage","text":"Answer from the host"}}}'
			printf '%s\n' '{"method":"turn/completed","params":{"threadId":"codex-remote","turn":{"id":"turn-1","status":"completed"}}}';;
	esac
done
`
	if err := os.WriteFile(codex, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: codex, HomePath: &home, EnvironmentVariables: json.RawMessage(`{}`), LaunchArgs: []string{}}
	if err := hostStore.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := NewProviderRegistryState(hostStore, []c.ProviderInstanceConfig{config}, "en")
	if err != nil {
		t.Fatal(err)
	}
	ready := codexProbeBase(config)
	ready.Status, ready.Installed, ready.Auth.Status = "ready", true, "authenticated"
	ready.Models = []c.ProviderModel{{ID: "fixture", Name: "Fixture", IsDefault: true, Availability: "available", ReasoningEfforts: []string{}, ServiceTiers: []string{}}}
	adapter := &ProviderProbeAdapter{InstanceID: "codex", Checking: func() c.ProviderSnapshot { return codexProbeBase(config) }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return ready, nil }}
	if err = registry.ReplaceAdapter(config, adapter, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ProbeTasks().Probe(ctx, adapter); err != nil {
		t.Fatal(err)
	}

	hostSessions, err := NewSessionSnapshotStore(hostStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostSessions.Close() }()
	hostEvents, _ := NewRuntimeEventBus("chat-host")
	defer hostEvents.Close()
	hostChats := NewChatService(hostStore, hostSessions, hostEvents, registry, NewWorktreeResources())
	defer hostChats.Close()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "chat-archive", "chat-history", RemoteChatExecutionCapability)
	server, err := NewRemoteRelayServer(hello, receipts, hostChats.HandleHosted)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Events.Close()
	server.EnableChatDeltas(hostChats.ReadChatSnapshotEvent)
	hostEvents.On(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.ChatUpdated != nil {
			_, _ = server.Events.Publish(envelope.Event)
		}
	})
	local, peer := net.Pipe()
	go func() { _ = server.Serve(peer); _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	defer client.Close()
	if _, err = client.Ready(ctx); err != nil {
		t.Fatal(err)
	}

	desktopSessions, err := NewSessionSnapshotStore(desktopStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desktopSessions.Close() }()
	desktopEvents, _ := NewRuntimeEventBus("chat-desktop")
	defer desktopEvents.Close()
	desktopChats := NewChatService(desktopStore, desktopSessions, desktopEvents, nil, NewWorktreeResources())
	defer desktopChats.Close()
	relay := func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			return nil, errors.New("wrong Chat host")
		}
		return client, nil
	}
	archives := NewRemoteChatArchive(desktopChats, relay)
	execution := NewRemoteChatExecution(desktopChats, archives, relay)
	answers := make(chan c.ChatUpdatedEvent, 64)
	desktopEvents.On(func(envelope c.RuntimeEventEnvelope) {
		if event := envelope.Event.ChatUpdated; event != nil {
			answers <- *event
		}
	})
	client.OnEventChecked(func(envelope c.RuntimeEventEnvelope) error {
		if event := envelope.Event.ChatUpdated; event != nil && execution.AcceptHostChatEvent(target.ID, event) {
			_, err := desktopEvents.Publish(envelope.Event)
			return err
		}
		return nil
	})
	if err := client.ResumeEvents(nil, func() {}); err != nil {
		t.Fatal(err)
	}

	// The desktop creates the Chat and keeps its draft while unsent.
	session, err := desktopSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	created, err := desktopChats.CreateTab(c.ChatTabCreateInput{WorktreeID: "worktree", TabID: "chat-tab", TargetGroupID: session.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	thread := created.Snapshot.Thread.ID
	sqliteExec(t, desktopStore, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.providerInstanceId','codex','$.modelId','fixture') WHERE thread_id=?`, thread)
	handle := func(method string, params any) (any, error) {
		raw, _ := json.Marshal(params)
		request := c.Request{Kind: "request", ID: uuid.NewString(), Method: method, Params: raw}
		value, handled, err := execution.Handle(ctx, request)
		if !handled && err == nil {
			value, err = desktopChats.Handle(ctx, request)
		}
		return value, err
	}
	drafted, err := handle("chat.draft.update", c.ChatDraftUpdateInput{ThreadID: thread, Draft: "Run on the host", ExpectedDraftRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	revision := drafted.(*c.ChatThreadSnapshot).Thread.DraftRevision
	shownSequence := drafted.(*c.ChatThreadSnapshot).SnapshotSequence

	// A file attached to the SSH Chat lands on its host intact, even when it
	// spans several Relay frames; attaching hands the Chat to the host.
	payload := bytes.Repeat([]byte("hearth ssh attachment\n"), c.ChatImageRelayChunkBytes/22+4096)
	value, err := handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: "notes.txt", Data: payload})
	if err != nil {
		t.Fatal(err)
	}
	attached := value.(*c.ChatAttachment)
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	batch := c.ChatAttachmentBatch{ThreadID: thread, BatchID: uuid.NewString(), Commit: true}
	value, err = handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, BatchID: batch.BatchID, Name: "annotation.png", Data: pixels.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	mark := *value.(*c.ChatAttachment)
	if _, err = handle("chat.attachments.finishBatch", batch); err != nil {
		t.Fatal(err)
	}
	refs := []c.ChatFileContext{{ID: "target", Kind: "browser", Label: "button", BrowserAnnotation: &c.ChatBrowserAnnotation{Version: 2, ImageID: mark.ID, TargetLabel: "button", Comment: "Move the marked button", Selection: json.RawMessage(`[{"kind":"element","tag":"button","type":"submit","selector":"#save"}]`)}}}
	document, _ := json.Marshal(map[string]any{"files": []c.ChatAttachment{*attached}, "images": []c.ChatAttachment{mark}, "contexts": refs})
	if attached.SizeBytes != len(payload) || hostChats.validateChatAttachments(c.ChatSendInput{ThreadID: thread, Document: document}) != nil {
		t.Fatal("the host does not hold the attached file", attached)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(desktopStore.path), chatAttachmentPath(thread))); !os.IsNotExist(err) {
		t.Fatal("the attachment was kept on the desktop")
	}
	send := c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: thread, MessageID: uuid.NewString(), Content: "Run on the host", Document: document, CreatedAt: chatNow(), Mode: c.ChatSendDirect, ExpectedDraftRevision: &revision}
	value, err = handle("chat.turn.start", send)
	if err != nil {
		t.Fatal(err)
	}
	started := value.(*c.ChatTurnStartResult)
	if started.Snapshot != nil && (started.Snapshot.Execution != c.ChatExecutionHostRun || started.Snapshot.SnapshotSequence <= shownSequence) {
		t.Fatalf("host snapshot would be ignored or read-only: %+v", started.Snapshot)
	}
	if worktree, err := desktopStore.chatThreadWorktree(ctx, thread); err != nil || worktree != "" {
		t.Fatal("desktop kept a copy of the Chat it handed to its host", worktree, err)
	}
	if hosted, err := hostStore.ReadChatSnapshot(thread, 1, nil); err != nil || hosted.Thread.WorktreeID != "worktree" {
		t.Fatal("host did not adopt the Chat", err)
	}
	answered, streamed := false, false
	for !answered {
		select {
		case event := <-answers:
			for _, message := range event.Messages {
				if event.ThreadID == thread && message.Role == "assistant" && message.Content == "Answer from the host" {
					streamed = streamed || event.BaseSequence != nil
					answered = answered || event.BaseSequence == nil && message.Status == "done"
				}
			}
		case <-ctx.Done():
			t.Fatal("the host's answer did not reach the desktop")
		}
	}
	if !streamed {
		t.Fatal("the negotiated SSH host did not deliver the live reply delta before completion")
	}
	wire, err := os.ReadFile(turnInput)
	if err != nil {
		t.Fatal(err)
	}
	var startedTurn struct {
		Params struct {
			Input []struct{ Type, Text string }
		}
	}
	if err := json.Unmarshal(wire, &startedTurn); err != nil {
		t.Fatal(err)
	}
	foundText, foundImage := false, false
	for _, part := range startedTurn.Params.Input {
		foundText = foundText || strings.Contains(part.Text, `tag="button" type="submit"`) &&
			strings.Contains(part.Text, "Screenshot: attached image 1")
		foundImage = foundImage || part.Type == "image" || part.Type == "localImage"
	}
	if !foundText || !foundImage {
		t.Fatal("host turn lost structured target or image")
	}
	// A restart re-reads the Chat by its Tab, without a Worktree hint.
	read, handled, err := archives.Handle(ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "chat.thread.get", Params: json.RawMessage(`{"threadId":"` + thread + `"}`)})
	if err != nil || !handled || read.(*c.ChatThreadSnapshot).Execution != c.ChatExecutionHostRun {
		t.Fatal("desktop could not read the host's Chat", err)
	}

	// A send whose reply was lost is retried with the same identities.
	if _, err = handle("chat.turn.start", send); err != nil {
		t.Fatal(err)
	}
	hosted, err := hostStore.ReadChatSnapshot(thread, 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	users := 0
	for _, message := range hosted.Messages {
		if message.Role == "user" {
			if !message.Direct {
				t.Fatal("Relay lost the direct submission mode")
			}
			if !bytes.Contains(message.Document, []byte(mark.ID)) || !bytes.Contains(message.Document, []byte("Move the marked button")) {
				t.Fatal("host history lost the annotation or its pixels")
			}
			users++
		}
	}
	started2, _ := os.ReadFile(turns)
	if users != 1 || len(started2) != 1 {
		t.Fatalf("retried send duplicated work: %d user messages, %d Provider turns", users, len(started2))
	}

	// Forking the host's reply creates the branch there; the desktop places its Tab.
	var reply c.ChatMessage
	for _, message := range hosted.Messages {
		if message.Role == "assistant" {
			reply = message
		}
	}
	forkTab := uuid.NewString()
	value, err = handle("chat.branch.create", map[string]string{"threadId": thread, "messageId": reply.ID, "operationId": uuid.NewString(), "tabId": forkTab, "targetGroupId": session.FocusedGroupID})
	if err != nil {
		t.Fatal("reply fork on the host:", err)
	}
	forked := value.(*c.ChatTabCreateResult)
	if forked.Snapshot.Thread.ID == thread || !slices.ContainsFunc(forked.WorktreeSession.Tabs, func(item c.WorktreeTab) bool {
		chat, ok := item.(*c.ChatTab)
		return ok && chat.ID == forkTab && chat.ThreadID == forked.Snapshot.Thread.ID
	}) {
		t.Fatal("the desktop did not place the forked Chat", forked.Snapshot.Thread.ID)
	}
	if _, err := hostStore.ReadChatSnapshot(forked.Snapshot.Thread.ID, 1, nil); err != nil {
		t.Fatal("the fork was not created on the host", err)
	}
	if worktree, _ := desktopStore.chatThreadWorktree(ctx, forked.Snapshot.Thread.ID); worktree != "" {
		t.Fatal("the desktop holds a copy of the fork")
	}

	// A child agent the host's Provider starts belongs to the host; the desktop
	// reads it through the parent Chat.
	raw, _ = json.Marshal(map[string]any{"parentThreadId": thread, "title": "Check", "prompt": "Inspect the host"})
	created2, err := hostChats.Handle(ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "chat.agents.create", Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	child := created2.(c.ChatAgent)
	value, err = handle("chat.agents.read", map[string]string{"parentThreadId": thread, "agentId": child.ID})
	if err != nil || value.(*c.ChatAgentDetail).Agent.ID != child.ID {
		t.Fatal("desktop could not read the host's child agent", err)
	}
	if execution.AcceptHostAgentEvent("another-host", &c.ChatAgentUpdatedEvent{WorktreeID: "worktree", ThreadID: thread, AgentID: child.ID}) {
		t.Fatal("another host updated this Chat's agent")
	}

	// An unsent SSH Chat holding only an attachment survives the host's
	// cleanup of Tab-less empty Chats.
	empty, err := desktopChats.CreateTab(c.ChatTabCreateInput{WorktreeID: "worktree", TabID: uuid.NewString(), TargetGroupID: session.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: empty.Snapshot.Thread.ID, Name: "only.txt", Data: []byte("attachment only")}); err != nil {
		t.Fatal(err)
	}
	hostSession, err := hostSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = hostSessions.UpdateWorktree(hostSession); err != nil {
		t.Fatal(err)
	}
	if err = hostSessions.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := hostStore.ReadChatSnapshot(empty.Snapshot.Thread.ID, 1, nil); err != nil {
		t.Fatal("the host discarded an unsent Chat that holds an attachment", err)
	}

	// Switching a Tab to a Chat another Tab already shows is refused locally,
	// so the host's active version never diverges from what the desktop shows.
	if _, err = handle("chat.version.select", map[string]string{"threadId": thread, "messageKey": reply.ID, "variantThreadId": forked.Snapshot.Thread.ID}); err == nil || !strings.Contains(err.Error(), "already open") {
		t.Fatal("a version switch to an open Chat was not refused on the desktop", err)
	}

	// Renaming and archiving a host-run Chat act on the host; archiving also
	// closes the desktop Tab that shows it.
	if _, err = handle("chat.manage", c.ChatManageInput{Action: "rename", ThreadID: thread, Title: "Host chat"}); err != nil {
		t.Fatal(err)
	}
	if renamed, err := hostStore.ReadChatSnapshot(thread, 1, nil); err != nil || renamed.Thread.Title != "Host chat" {
		t.Fatal("rename did not reach the host", err)
	}
	fork := forked.Snapshot.Thread.ID
	if _, err = handle("chat.manage", c.ChatManageInput{Action: "archive", ThreadID: fork}); err != nil {
		t.Fatal(err)
	}
	if archived, err := hostStore.ReadChatSnapshot(fork, 1, nil); err != nil || archived.Thread.ArchivedAt == nil {
		t.Fatal("archive did not reach the host", err)
	}
	if placed, _ := desktopSessions.GetWorktree("worktree"); chatTabForThread(placed, fork) != nil {
		t.Fatal("the archived Chat's desktop Tab stayed open")
	}

	foreign := c.ChatUpdatedEvent{ThreadID: thread, WorktreeID: "worktree", Thread: c.ChatThread{ID: thread, WorktreeID: "worktree"}}
	if execution.AcceptHostChatEvent("another-host", &foreign) {
		t.Fatal("another host updated this Chat")
	}
	seedSQLiteThread(t, desktopStore, "worktree", "desktop-held", nil)
	held := c.ChatUpdatedEvent{ThreadID: "desktop-held", WorktreeID: "worktree", Thread: c.ChatThread{ID: "desktop-held", WorktreeID: "worktree"}}
	if execution.AcceptHostChatEvent(target.ID, &held) {
		t.Fatal("host overwrote a Chat the desktop holds")
	}

	// Once the Worktree is bound to another host, nothing reaches the old host
	// through its cached ownership.
	other, err := NewSSHTargetManager(desktopStore).Add(c.SSHTargetFields{Label: "Other", Source: "manual", Host: "other.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	moved := binding
	moved.Host.ConnectionProfileID = &other.ID
	raw, _ = json.Marshal(moved)
	sqliteExec(t, desktopStore, `UPDATE project_host_bindings SET snapshot_json=?,host_key=?,ssh_target_id=? WHERE id='binding'`, string(raw), executionHostKey(moved.Host), other.ID)
	before, err := hostStore.ReadChatSnapshot(thread, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = handle("chat.draft.update", c.ChatDraftUpdateInput{ThreadID: thread, Draft: "stale owner", ExpectedDraftRevision: before.Thread.DraftRevision})
	requireSSHCode(t, err, "WORKTREE_HOST_MISMATCH")
	if after, _ := hostStore.ReadChatSnapshot(thread, 1, nil); after.Thread.Draft != before.Thread.Draft {
		t.Fatal("a cached owner sent a draft to the host that no longer owns the Worktree")
	}
}
