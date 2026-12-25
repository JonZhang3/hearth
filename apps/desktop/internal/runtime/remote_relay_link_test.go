package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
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

// An unauthenticated local process must not mutate host metadata; authenticated
// SSH reconnects must replay accepted mutations without creating duplicate Projects.
func TestRemoteServiceAuthenticationAndReplay(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unlock, err := LockRemoteService(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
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
	taken, stopWaiting := context.WithCancel(ctx)
	stopWaiting()
	if _, err := LockRemoteService(taken, root); err == nil {
		t.Fatal("second service opened the running service's data")
	}
	params, _ := json.Marshal(c.ProjectAddInput{Path: projectRoot, Mode: "folder"})
	id := "reconnect-operation"
	attach := func() *RemoteRPCClient {
		t.Helper()
		channel, err := AttachRemoteService(ctx, root, "")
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
	defer func() { _ = receipts.Close() }()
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
			_ = peer.Close()
			t.Fatalf("Chat delta negotiation unavailable: %+v, %v", hello, err)
		}
		relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.resume", Incarnation: hello.Incarnation, ChatDelta: optedIn})
		event, err := c.ParseRuntimeEventEnvelope(relayTestRead(t, peer))
		_ = peer.Close()
		if serveErr := <-done; serveErr != nil {
			t.Logf("relay connection stopped: %v", serveErr)
		}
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

// A host keeps only so many events for desktops that are away. One that comes
// back later must learn that some are gone, or it would show old state as
// current, and must still receive the rest.
func TestRelayTellsAReturningDesktopOfEventsItDropped(t *testing.T) {
	t.Parallel()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) {
		return nil, errors.New("unexpected remote request")
	})
	if err != nil {
		t.Fatal(err)
	}
	thread := c.ChatThread{ID: "chat", WorktreeID: "worktree", Status: "running"}
	server.log.limit = 4096
	content := strings.Repeat("x", server.log.limit/4)
	const published = 6
	for sequence := range int64(published) {
		if _, err := server.Events.Publish(c.RuntimeEvent{Type: "chat.updated", ChatUpdated: &c.ChatUpdatedEvent{
			Type: "chat.updated", EventID: fmt.Sprint(sequence), Thread: thread, ThreadID: thread.ID, WorktreeID: thread.WorktreeID,
			Sequence: sequence, Messages: []c.ChatMessage{{ID: "reply", ThreadID: thread.ID, Role: "assistant", Content: content}},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	go func() { _ = server.Serve(local) }()
	hello, err := c.ParseRemoteRelayHello(relayTestRead(t, peer))
	if err != nil {
		t.Fatal(err)
	}
	relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.resume", Incarnation: hello.Incarnation, Sequence: 1})
	gap, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil || gap.Kind != "relay.gap" {
		t.Fatal("dropped events were not reported", gap, err)
	}
	for sequence := uint64(gap.Sequence) + 1; sequence <= published; sequence++ {
		event, err := c.ParseRuntimeEventEnvelope(relayTestRead(t, peer))
		if err != nil || event.Sequence != sequence {
			t.Fatal("a kept event was lost", sequence, event.Sequence, err)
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
	hostSessions, err := NewChatViewStore(hostStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostSessions.Close() }()
	hostEvents, _ := NewRuntimeEventBus("archive-host")
	defer hostEvents.Close()
	hostChats := NewChatService(hostStore, hostSessions, hostEvents, nil, NewWorktreeResources())
	defer hostChats.Close()
	for _, id := range []string{"remote-history-0", "remote-history-1"} {
		seedSQLiteThread(t, hostStore, "worktree", id, map[string]any{"title": id, "messageCount": 1})
	}
	// The smallest image whose base64 cannot fit in one Relay frame.
	imageData := make([]byte, MaxRemoteFrameBytes/4*3+1)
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
	desktopSessions, err := NewChatViewStore(desktopStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desktopSessions.Close() }()
	desktopEvents, _ := NewRuntimeEventBus("archive-desktop")
	defer desktopEvents.Close()
	desktopChats := NewChatService(desktopStore, desktopSessions, desktopEvents, nil, NewWorktreeResources())
	defer desktopChats.Close()
	archiveOffline := false
	archiveRelay := func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			return nil, errors.New("wrong archive owner")
		}
		if archiveOffline {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "Offline")
		}
		return client, nil
	}
	archives := NewRemoteChatArchive(desktopChats, archiveRelay, archiveRelay)
	chatSession, err := desktopSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	chatInput := c.ChatTabOpenInput{WorktreeID: "worktree", ThreadID: "remote-history-1", TabID: "desktop-history", TargetGroupID: chatSession.FocusedGroupID, OpenMode: "pinned"}
	rawOpen, _ := json.Marshal(chatInput)
	chatResult, chatHandled, err := archives.Handle(ctx, c.Request{Method: "chat.tab.open", Params: rawOpen})
	if err != nil || !chatHandled {
		t.Fatalf("could not open the remote Chat: %v", err)
	}
	openedChat := chatResult.(*c.ChatTabCreateResult)
	if openedChat.Snapshot.Execution != c.ChatExecutionHostHistory || sqliteCount(t, desktopStore, `SELECT COUNT(*) FROM chat_threads WHERE thread_id LIKE 'remote-history-%'`) != 0 {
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
	list, err := archives.list(ctx, c.ArchivedChatListInput{})
	if err != nil || len(list.Failures) != 0 || len(list.Items) != 2 {
		t.Fatalf("archive must list each owned remote Chat once and exclude unowned Worktree: %+v, %v", list, err)
	}
	archiveOffline = true
	partial, err := archives.list(ctx, c.ArchivedChatListInput{})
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
	// Deleting a remote entry is final, so it happens on its host alone, and a
	// link is removed itself, never the files outside the Worktree it leads to.
	outside := filepath.Join(t.TempDir(), "kept.txt")
	if err := os.WriteFile(outside, []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{desktopRoot, hostRoot} {
		if err := os.MkdirAll(filepath.Join(root, "old", "nested"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := createAccountLink(filepath.Dir(outside), filepath.Join(root, "old", "nested", "link")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := call("delete", "files.deleteEntry", c.FileRequest{WorktreeID: "worktree", RelativePath: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(hostRoot, "old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the entry is still on its host", err)
	}
	if _, err := os.Stat(filepath.Join(desktopRoot, "old", "nested")); err != nil {
		t.Fatal("deleting a remote entry removed the desktop's own", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("deleting a folder followed a link out of the Worktree", err)
	}
	for _, path := range []string{"", ".", "a/..", "../owned.txt"} {
		if _, err := call("delete-"+path, "files.deleteEntry", c.FileRequest{WorktreeID: "worktree", RelativePath: path}); err == nil {
			t.Fatalf("deleting %q was accepted", path)
		}
	}
	// Entries on this computer go to its Trash instead.
	localRouter := NewFileHostRouter(hostStore, hostFiles, nil)
	defer localRouter.Close()
	params, _ := json.Marshal(c.FileRequest{WorktreeID: "worktree", RelativePath: "owned.txt"})
	if _, err := localRouter.Handle(ctx, c.Request{Method: "files.deleteEntry", Params: params}); err == nil {
		t.Fatal("a local file was deleted for good")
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
// mutation once the old incarnation has acknowledged retirement. A suggestion
// the desktop waits for is no work to preserve.
func TestRemoteServiceUpgradePreservesDirtyWork(t *testing.T) {
	t.Parallel()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, RemoteChatExecutionCapability)
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		if request.Method == c.ChatSuggestionMethod {
			<-ctx.Done()
			return c.ChatSuggestion{}, nil
		}
		return []c.ProjectWithWorktrees{}, nil
	})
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
	suggested := make(chan struct{})
	go func() {
		defer close(suggested)
		if _, err := client.Request(ctx, c.ChatSuggestionMethod, json.RawMessage(`{"threadId":"chat","turnId":"turn"}`), RemoteRPCOptions{}); err != nil {
			t.Error(err)
		}
	}()
	for waiting := false; !waiting && ctx.Err() == nil; time.Sleep(time.Millisecond) {
		server.mu.Lock()
		waiting = server.waiting == 1
		server.mu.Unlock()
	}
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
	select {
	case <-suggested:
	case <-ctx.Done():
		t.Fatal("the stopped service still waits for a suggestion")
	}
}

// A person who was shown an idle service did not agree to end what someone
// started on it since. The change must wait for them, and the service live on.
func TestServiceChangeSparesWorkStartedMeanwhile(t *testing.T) {
	t.Parallel()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	entered, release := make(chan struct{}, 2), make(chan struct{})
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) {
		entered <- struct{}{}
		<-release
		return []c.ProjectWithWorktrees{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var running atomic.Bool
	running.Store(true)
	retired := server.EnableLifecycle(func() ([]string, error) {
		if running.Load() {
			return []string{"running-agent"}, nil
		}
		return []string{}, nil
	})
	left, right := net.Pipe()
	go func() { _ = server.Serve(right) }()
	go func() { <-retired; _ = right.Close() }() // As its process would.
	client := NewRemoteRPCClient(left, RelayRPCCodec{}, time.Second)
	defer func() { client.Close(); server.waitRequests() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	requireSSHCode(t, endIdleService(ctx, client), sshServiceBusy)
	if client.IsClosed() {
		t.Fatal("the service ended with its work")
	}
	// A request in progress is no work to ask about: the change follows it.
	running.Store(false)
	listed := make(chan error, 1)
	go func() {
		_, err := client.Request(ctx, "project.list", json.RawMessage(`{}`), RemoteRPCOptions{})
		listed <- err
	}()
	<-entered
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if err := endIdleService(ctx, client); err != nil {
		t.Fatal(err)
	}
	if err := <-listed; err != nil {
		t.Fatal("the change cut a request off", err)
	}
}

// sshChatFixture links a desktop Runtime to an SSH host Runtime over a Relay.
// The host's Codex answers one turn and records every turn/start.
type sshChatFixture struct {
	ctx                     context.Context
	desktopStore, hostStore *SQLiteStorage
	hostSessions            *ChatViewStore
	desktopChats, hostChats *ChatService
	archives                *RemoteChatArchive
	execution               *RemoteChatExecution
	target                  *c.SSHTarget
	binding                 c.ProjectHostBinding
	session                 *c.ChatView
	answers                 chan c.ChatUpdatedEvent
	turns, turnInput        string
}

func newSSHChatFixture(t *testing.T) *sshChatFixture {
	t.Helper()
	if os.Getenv("GOOS") == "windows" || filepath.Separator != '/' {
		t.Skip("Fixture app server uses a POSIX shell.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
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
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: codex, HomePath: &home, EnvironmentVariables: []c.ProviderEnvironmentVariable{}, LaunchArgs: []string{}}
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

	hostSessions, err := NewChatViewStore(hostStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hostSessions.Close() })
	// A Turn that is still ending records its events, so the receipts close last.
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = receipts.Close() })
	hostEvents, _ := NewRuntimeEventBus("chat-host")
	t.Cleanup(hostEvents.Close)
	hostChats := NewChatService(hostStore, hostSessions, hostEvents, registry, NewWorktreeResources())
	t.Cleanup(hostChats.Close)
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "chat-archive", "chat-history", RemoteChatExecutionCapability, RemoteChatRewindCapability, RemoteChatSuggestionCapability, RemoteAttachmentFileCapability, RemoteChatComposerCapability)
	hostNavigation, err := NewHostChatNavigation(hostChats, hostEvents)
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewRemoteRelayServer(hello, receipts, func(ctx context.Context, request c.Request) (any, error) {
		if request.Method == "chatNavigation.list" {
			var input c.ChatListRead
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return hostNavigation.History(ctx, input)
		}
		return hostChats.HandleHosted(ctx, request)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Events.Close)
	server.EnableChatDeltas(hostChats.ReadChatSnapshotEvent)
	hostEvents.On(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.ChatUpdated != nil {
			_, _ = server.Events.Publish(envelope.Event)
		}
	})
	local, peer := net.Pipe()
	go func() { _ = server.Serve(peer); _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	t.Cleanup(client.Close)
	if _, err = client.Ready(ctx); err != nil {
		t.Fatal(err)
	}

	desktopSessions, err := NewChatViewStore(desktopStore, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desktopSessions.Close() })
	desktopEvents, _ := NewRuntimeEventBus("chat-desktop")
	t.Cleanup(desktopEvents.Close)
	desktopChats := NewChatService(desktopStore, desktopSessions, desktopEvents, nil, NewWorktreeResources())
	t.Cleanup(desktopChats.Close)
	relay := func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != target.ID {
			return nil, errors.New("wrong Chat host")
		}
		return client, nil
	}
	archives := NewRemoteChatArchive(desktopChats, relay, relay)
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

	session, err := desktopSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	return &sshChatFixture{ctx: ctx, desktopStore: desktopStore, hostStore: hostStore, hostSessions: hostSessions,
		desktopChats: desktopChats, hostChats: hostChats, archives: archives, execution: execution, target: target, binding: binding,
		session: session, answers: answers, turns: turns, turnInput: turnInput}
}

// handle routes a desktop request as the Runtime does: host-owned Chats go to
// their host, the rest stay on the desktop.
func (f *sshChatFixture) handle(method string, params any) (any, error) {
	raw, _ := json.Marshal(params)
	request := c.Request{Kind: "request", ID: uuid.NewString(), Method: method, Params: raw}
	value, handled, err := f.execution.Handle(f.ctx, request)
	if !handled && err == nil {
		value, err = f.desktopChats.Handle(f.ctx, request)
	}
	return value, err
}

func (f *sshChatFixture) newChat(t *testing.T) string {
	t.Helper()
	created, err := f.desktopChats.CreateTab(c.ChatTabCreateInput{WorktreeID: "worktree", TabID: uuid.NewString(), TargetGroupID: f.session.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	return created.Snapshot.Thread.ID
}

// A file attached to an unsent SSH Chat lands on its host intact, even when it
// spans several Relay frames. Attaching hands the Chat to the host, which
// keeps it through its cleanup of Tab-less empty Chats.
func TestSSHChatAttachmentSpanningRelayFramesLandsOnItsHost(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	thread := f.newChat(t)
	payload := bytes.Repeat([]byte("hearth ssh attachment\n"), c.ChatImageRelayChunkBytes/22+4096)
	value, err := f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: "notes.txt", Data: payload})
	if err != nil {
		t.Fatal(err)
	}
	attached := value.(*c.ChatAttachment)
	document, _ := json.Marshal(map[string]any{"files": []c.ChatAttachment{*attached}})
	if attached.SizeBytes != len(payload) || f.hostChats.validateChatAttachments(c.ChatSendInput{ThreadID: thread, Document: document}) != nil {
		t.Fatal("the host does not hold the attached file", attached)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.desktopStore.path), chatAttachmentPath(thread))); !os.IsNotExist(err) {
		t.Fatal("the attachment was kept on the desktop")
	}
	hostSession, err := f.hostSessions.GetWorktree("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.hostSessions.UpdateWorktree(hostSession); err != nil {
		t.Fatal(err)
	}
	if err = f.hostSessions.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.hostStore.ReadChatSnapshot(thread, 1, nil); err != nil {
		t.Fatal("the host discarded an unsent Chat that holds an attachment", err)
	}
	// A host without the channel for large files takes every size its Relay can.
	if f.execution.streamsAttachment(f.ctx, f.target.ID, c.ChatFileAttachmentLimit) {
		t.Fatal("the host is refused a file that its Relay can take")
	}
	// A file that lost its end while it was sent must not be filled up to size.
	if err := f.execution.relayAttachment(f.ctx, archiveOwner{}, "shrunk", thread, uuid.NewString(), strings.NewReader("short"), 10, &attachmentCopy{}); !errors.Is(err, errAttachmentChanged) {
		t.Fatal("a shortened file was sent as whole", err)
	}
}

// What was opened beside the new-chat page belongs to the Chat its first
// message starts, also when that message hands the Chat to an SSH host.
// Losing it would leave a running Terminal outside the Chat that opened it.
func TestSSHChatKeepsTheTerminalsOfItsNewChatPage(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	sessions := f.desktopChats.sessions
	created, err := f.desktopChats.CreateTab(c.ChatTabCreateInput{WorktreeID: "worktree", Landing: true})
	if err != nil {
		t.Fatal(err)
	}
	thread := created.Snapshot.Thread.ID
	page, err := core.InsertViewSidebarTab(created.ChatView, testTerminalTab("shell"))
	if err != nil {
		t.Fatal(err)
	}
	if page, err = sessions.UpdateWorktree(page); err != nil {
		t.Fatal(err)
	}
	if _, err := f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: "notes.txt", Data: []byte("notes")}); err != nil {
		t.Fatal(err)
	}
	open, _ := json.Marshal(c.ChatTabOpenInput{WorktreeID: "worktree", ThreadID: thread, TabID: "chat", TargetGroupID: page.FocusedGroupID, OpenMode: "pinned"})
	value, handled, err := f.archives.Handle(f.ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "chat.tab.open", Params: open})
	if err != nil || !handled {
		t.Fatal("the handed-over Chat did not open", handled, err)
	}
	view := value.(*c.ChatTabCreateResult).ChatView
	if view.ViewID != thread || !core.HasViewTab(view, "shell") {
		t.Fatal("the Terminal stayed behind on the new-chat page", view.ViewID)
	}
}

// localShellTransport runs the host's commands on this machine.
type localShellTransport struct{ commands atomic.Int32 }

func (*localShellTransport) Kind() string { return "test" }
func (*localShellTransport) Forward(string, int) (SSHChannel, error) {
	return nil, errors.New("unused")
}
func (*localShellTransport) Close()                {}
func (*localShellTransport) OnClose(func()) func() { return func() {} }
func (t *localShellTransport) Exec(command string) (SSHChannel, error) {
	t.commands.Add(1)
	cmd := exec.Command("/bin/sh", "-c", command)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	return &localShellChannel{Reader: output, WriteCloser: input, cmd: cmd}, cmd.Start()
}

type localShellChannel struct {
	io.Reader
	io.WriteCloser
	cmd *exec.Cmd
}

func (c *localShellChannel) CloseWrite() error { return c.Close() }
func (c *localShellChannel) Wait() error       { return c.cmd.Wait() }

// A file too large for the Relay reaches the host whole over its own channel,
// or not at all, and an interrupted one leaves nothing behind.
func TestSSHChatLargeAttachmentLandsOnItsHostWhole(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture host is a POSIX shell")
	}
	t.Parallel()
	f := newSSHChatFixture(t)
	thread := f.newChat(t)
	source := filepath.Join(t.TempDir(), "it's large.bin")
	file, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	const size = c.ChatFileAttachmentLimit + 3
	if _, err = file.WriteAt([]byte("end"), size-3); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	attach := func() (any, error) {
		return f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: filepath.Base(source), Path: source})
	}
	var failure *c.RuntimeError
	if _, err := attach(); !errors.As(err, &failure) || failure.Code != "CHAT_ATTACHMENT_UPLOAD_SIZE" {
		t.Fatal("a host without its own channel accepted the file", err)
	}
	transport := &localShellTransport{}
	f.execution.AttachTransport(func(string) (SSHTransport, error) { return transport, nil })
	value, err := attach()
	if err != nil {
		t.Fatal(err)
	}
	item := value.(*c.ChatAttachment)
	root, err := f.hostChats.openChatAttachmentDirectory(thread)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	stored, err := openChatAttachment(root, *item, 0)
	if err != nil || item.SizeBytes != size || transport.commands.Load() != 1 {
		t.Fatal("the host does not hold the large file", err, item)
	}
	tail := make([]byte, 3)
	_, err = stored.ReadAt(tail, size-3)
	_ = stored.Close()
	if err != nil || string(tail) != "end" {
		t.Fatal("the host holds a damaged file", err)
	}
	f.execution.AttachTransport(func(string) (SSHTransport, error) { return interruptedTransport{transport}, nil })
	if _, err := attach(); !errors.As(err, &failure) || failure.Code != "CHAT_ATTACHMENT_UPLOAD_LOST" {
		t.Fatal("a partial file was attached", err)
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil || len(entries) != 1 {
		t.Fatal("an interrupted upload left its file on the host", err, entries)
	}
	// The person stops a file that the host has ceased to take in.
	f.execution.AttachTransport(func(string) (SSHTransport, error) { return stuckTransport{transport}, nil })
	batch, stopped := uuid.NewString(), make(chan error, 1)
	go func() {
		_, err := f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, BatchID: batch, Name: "stuck.bin", Path: source})
		stopped <- err
	}()
	for wait := true; wait; {
		_, err := f.handle(c.ChatAttachmentProgressMethod, c.ChatAttachmentProgressInput{BatchID: batch, Cancel: true})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-stopped:
			if !errors.Is(err, context.Canceled) {
				t.Fatal("a stopped upload was attached", err)
			}
			wait = false
		case <-time.After(20 * time.Millisecond):
		}
	}
	if entries, err = fs.ReadDir(root.FS(), "."); err != nil || len(entries) != 1 {
		t.Fatal("a stopped upload left its file on the host", err, entries)
	}
}

// A desktop that vanished mid-upload must not keep the host from accepting
// attachments, nor leave its partial files there; one still writing keeps going.
func TestSSHHostFreesUploadsOfALostDesktop(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	thread := f.newChat(t)
	if _, err := f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: "first.txt", Data: []byte("first")}); err != nil {
		t.Fatal(err)
	}
	begin := func() (string, error) {
		target, err := f.hostChats.beginAttachmentUpload(f.ctx, c.ChatAttachmentUploadBegin{ThreadID: thread, UploadID: uuid.NewString(), Size: 10})
		if err != nil {
			return "", err
		}
		return target.Path, nil
	}
	var paths []string
	for range maxRemoteAttachmentUploads {
		path, err := begin()
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	if _, err := f.handle("chat.attachments.importLocal", c.ChatLocalAttachmentImport{ThreadID: thread, Name: "small.txt", Data: []byte("small")}); err != nil {
		t.Fatal("large uploads keep the host from taking a small file", err)
	}
	if !f.hostChats.ReceivingAttachments() {
		t.Fatal("the host may stop while a desktop sends it a file")
	}
	lost := time.Now().Add(-2 * attachmentUploadIdle)
	f.hostChats.uploads.mu.Lock()
	for _, item := range f.hostChats.uploads.items {
		item.touched = lost
	}
	f.hostChats.uploads.mu.Unlock()
	for _, path := range paths[1:] {
		if err := os.Chtimes(path, lost, lost); err != nil {
			t.Fatal(err)
		}
	}
	f.hostChats.sweepAttachmentUploads()
	for i, path := range paths {
		if _, err := os.Stat(path); (err == nil) != (i == 0) {
			t.Fatal("the host kept a lost upload or dropped one being written", i, err)
		}
	}
	if _, err := begin(); err != nil {
		t.Fatal("lost uploads still block the host", err)
	}
}

type stuckTransport struct{ *localShellTransport }

func (t stuckTransport) Exec(string) (SSHChannel, error) {
	return t.localShellTransport.Exec("sleep 1")
}

type interruptedTransport struct{ *localShellTransport }

func (t interruptedTransport) Exec(string) (SSHChannel, error) {
	return t.localShellTransport.Exec("head -c 10 >/dev/null; exit 1")
}

// An SSH Worktree Chat must run its Provider turn on its host. The first send
// hands the unsent desktop Chat to that host, so the desktop keeps no copy it
// could run; a retried send cannot duplicate the Chat or its message, and the
// desktop accepts host updates only for Chats that host owns.
func TestSSHChatRunsOnItsHostAfterFirstSend(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	ctx, desktopStore, hostStore, hostChats, execution, target := f.ctx, f.desktopStore, f.hostStore, f.hostChats, f.execution, f.target
	thread := f.newChat(t)
	sqliteExec(t, desktopStore, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.providerInstanceId','codex','$.modelId','fixture') WHERE thread_id=?`, thread)
	handle := f.handle
	// The desktop keeps the Chat's draft while unsent.
	drafted, err := handle("chat.draft.update", c.ChatDraftUpdateInput{ThreadID: thread, Draft: "Run on the host", ExpectedDraftRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	revision := drafted.(*c.ChatThreadSnapshot).Thread.DraftRevision
	shownSequence := drafted.(*c.ChatThreadSnapshot).SnapshotSequence

	// Attachments hand the Chat to its host; the multi-frame case is
	// TestSSHChatAttachmentSpanningRelayFramesLandsOnItsHost.
	payload := []byte("hearth ssh attachment\n")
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
		case event := <-f.answers:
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
	wire, err := os.ReadFile(f.turnInput)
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
	foundImage := false
	for _, part := range startedTurn.Params.Input {
		foundImage = foundImage || part.Type == "image" || part.Type == "localImage"
	}
	if !foundImage {
		t.Fatal("host turn lost the annotation image")
	}
	// A restart re-reads the Chat by its Tab, without a Worktree hint.
	read, handled, err := f.archives.Handle(ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "chat.thread.get", Params: json.RawMessage(`{"threadId":"` + thread + `"}`)})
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
	started2, _ := os.ReadFile(f.turns)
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
	value, err = handle("chat.branch.create", map[string]string{"threadId": thread, "messageId": reply.ID, "operationId": uuid.NewString(), "tabId": forkTab, "targetGroupId": f.session.FocusedGroupID})
	if err != nil {
		t.Fatal("reply fork on the host:", err)
	}
	forked := value.(*c.ChatTabCreateResult)
	if forked.Snapshot.Thread.ID == thread {
		t.Fatal("the fork reused the original Chat", forked.Snapshot.Thread.ID)
	}
	if _, err := hostStore.ReadChatSnapshot(forked.Snapshot.Thread.ID, 1, nil); err != nil {
		t.Fatal("the fork was not created on the host", err)
	}
	if worktree, _ := desktopStore.chatThreadWorktree(ctx, forked.Snapshot.Thread.ID); worktree != "" {
		t.Fatal("the desktop holds a copy of the fork")
	}
	// The Chat list has no row for a fork, so the host's navigation lists it,
	// also while it is idle and no Tab here places it.
	if summary, active, err := hostChats.projectAgentSummary(forked.Snapshot.Thread.ID); err != nil || !active || summary.Activity != "idle" {
		t.Fatalf("the host does not list the idle fork: %+v, %v, %v", summary, active, err)
	}
	if _, active, err := hostChats.projectAgentSummary(thread); err != nil || active {
		t.Fatal("the host lists a Chat twice, in its history and as active", active, err)
	}

	// Editing a message takes the Chat back on its host, which sends it there.
	// The user turned suggestions off meanwhile; the host must not pay for one.
	if hosted.Thread.SuggestionsOff {
		t.Fatal("the host has suggestions off before the user turned them off")
	}
	if _, _, err := desktopStore.patchProviderApplicationSettings(c.ProviderApplicationSettingsPatch{"promptSuggestions": json.RawMessage("false")}); err != nil {
		t.Fatal(err)
	}
	value, err = handle(c.ChatRewindMethod, c.ChatRewindInput{ThreadID: thread, MessageID: send.MessageID, OperationID: uuid.NewString(), Edit: &c.ChatRewindEdit{Content: "Run it again"}})
	if err != nil {
		t.Fatal("edit on the host:", err)
	}
	if edited := value.(*c.ChatThreadSnapshot); edited.Execution != c.ChatExecutionHostRun || len(edited.Messages) == 0 || edited.Messages[0].Content != "Run it again" {
		t.Fatalf("the desktop shows the Chat as it was before the edit: %+v", edited)
	}
	for running := true; running; time.Sleep(5 * time.Millisecond) {
		hosted, err := hostStore.ReadChatSnapshot(thread, 25, nil)
		if err != nil || ctx.Err() != nil {
			t.Fatal("the edited message was not answered", err, ctx.Err())
		}
		running = hosted.Thread.Status == "running"
		if !hosted.Thread.SuggestionsOff {
			t.Fatal("the host still suggests messages for the edited Chat")
		}
	}
	if sent, _ := os.ReadFile(f.turns); len(sent) != 2 {
		t.Fatalf("the host's Provider got %d messages", len(sent))
	}

	// A child agent the host's Provider starts belongs to the host; the desktop
	// reads it through the parent Chat.
	raw, _ := json.Marshal(map[string]any{"parentThreadId": thread, "title": "Check", "prompt": "Inspect the host"})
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

	// Renaming and archiving a host-run Chat act on the host.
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
	moved := f.binding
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

// The Sidebar lists the Chats of every connected SSH host unasked. That must
// not connect a host, which could ask for a sign-in, and what is done to a
// listed Chat must happen on its host although no Tab here names it.
func TestSidebarHistoryOfSSHHosts(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	seedSQLiteThread(t, f.hostStore, "worktree", "unopened", map[string]any{"title": "Unopened", "messageCount": 1})
	navigation, err := NewChatNavigation(f.desktopChats)
	if err != nil {
		t.Fatal(err)
	}
	read := c.ChatListRead{WorktreeID: "worktree", ConnectedOnly: true}

	events, _ := NewRuntimeEventBus("sidebar-hosts")
	t.Cleanup(events.Close)
	dials := 0
	reached := make(chan struct{}, 8)
	connections := NewSSHConnectionManager(&connectionTestTargets{}, events, "unused", func(context.Context, SSHExecutionTarget, c.SSHResolvedConfig, string, func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		dials++
		return &connectionTestTransport{kind: "ssh2", exec: func(string) (SSHChannel, error) {
			reached <- struct{}{}
			return nil, errors.New("no service")
		}}, nil
	})
	t.Cleanup(connections.Close)
	hosts := NewRemoteHosts(connections, NewRelayInstaller(t.TempDir()), f.desktopStore, events)
	t.Cleanup(hosts.Close)
	unasked := NewRemoteChatArchive(f.desktopChats, hosts.Relay, hosts.ConnectedRelay)
	_, err = unasked.ReadHistory(f.ctx, navigation, read)
	requireSSHCode(t, err, "SSH_CONNECTION_REQUIRED")
	// Opening the archived Chats asks for no host either: it is reported beside
	// what this computer holds.
	raw, _ := json.Marshal(c.ArchivedChatListInput{ConnectedOnly: true})
	listed, _, err := unasked.Handle(f.ctx, c.Request{Method: "chat.archived.list", Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	if failures := listed.(c.ArchivedChatListResult).Failures; len(failures) != 1 || failures[0].Code != "SSH_CONNECTION_REQUIRED" {
		t.Fatalf("the host that is not connected was not reported: %+v", failures)
	}
	if dials != 0 {
		t.Fatal("listing Chats connected a host nobody asked to connect")
	}
	// A port forward connects a host without its service, which keeps the Chats.
	if _, err := connections.Connect(f.ctx, f.target.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := unasked.ReadHistory(f.ctx, navigation, read); err == nil || len(reached) == 0 || dials != 1 {
		t.Fatalf("the service was not looked for over the open connection: %v, %d dials", err, dials)
	}

	history, err := f.archives.ReadHistory(f.ctx, navigation, read)
	if err != nil || len(history.Items) != 1 || history.Items[0].ThreadID != "unopened" {
		t.Fatalf("the connected host's Chat is not listed: %+v, %v", history.Items, err)
	}
	if _, err := f.handle("chat.manage", c.ChatManageInput{Action: "archive", ThreadID: "unopened"}); err != nil {
		t.Fatal(err)
	}
	if archived, err := f.hostStore.ReadChatSnapshot("unopened", 1, nil); err != nil || archived.Thread.ArchivedAt == nil {
		t.Fatal("archiving a listed Chat did not reach its host", err)
	}
}

// A read whose result cannot fit in a frame fails alone: ending the channel
// would also cut off the Terminals and Chats that share it.
func TestRemoteRelayOversizedResultKeepsChannel(t *testing.T) {
	t.Parallel()
	receipts, err := OpenRemoteOperationStore(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = receipts.Close() }()
	server, err := NewRemoteRelayServer(relayTestHello(), receipts, func(context.Context, c.Request) (any, error) {
		return c.SourceControlDiff{Path: "a", State: "text", ChangeType: "modified", Original: strings.Repeat("a", MaxRemoteFrameBytes)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	go func() { _ = server.Serve(local) }()
	relayTestRead(t, peer)
	params, _ := json.Marshal(map[string]any{"worktreeId": "worktree", "source": map[string]any{"kind": "status", "area": "unstaged", "path": "a"}})
	id := uuid.NewString()
	relayTestWrite(t, peer, c.Request{Kind: "request", ID: id, Method: "git.diff", Params: params})
	var response c.Response
	if err := json.Unmarshal(relayTestRead(t, peer), &response); err != nil || response.ID != id || response.OK || response.Error == nil {
		t.Fatalf("oversized result was not refused: %v, %v", response.Error, err)
	}
	ping := uuid.NewString()
	relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.ping", ID: ping})
	if pong, err := c.ParseRemoteRelayControl(relayTestRead(t, peer)); err != nil || pong.Kind != "relay.pong" || pong.ID != ping {
		t.Fatal("the channel did not survive:", pong, err)
	}
}

// A host service that is replaced, by an update or a restart, forgets what it
// watched. The files a view shows must keep following the host, or the person
// edits and commits against a listing that silently went stale.
func TestFileWatchesOutliveTheirHostService(t *testing.T) {
	t.Parallel()
	f := newSSHHostFixture(t)
	service := func(storage *SQLiteStorage) (*FileService, <-chan c.RuntimeEvent) {
		bus, err := NewRuntimeEventBus(uuid.NewString())
		if err != nil {
			t.Fatal(err)
		}
		changes := make(chan c.RuntimeEvent, 64)
		bus.On(func(envelope c.RuntimeEventEnvelope) {
			select {
			case changes <- envelope.Event:
			default:
			}
		})
		files := NewFileService(storage, NewWorktreeResources())
		files.AttachFileEvents(bus)
		t.Cleanup(func() { files.Close(); bus.Close() })
		return files, changes
	}
	await := func(changes <-chan c.RuntimeEvent, why string, match func(*c.FileChangedEvent) bool) {
		t.Helper()
		for {
			select {
			case event := <-changes:
				if event.FilesChanged != nil && event.FilesChanged.WorktreeID == "worktree" && match(event.FilesChanged) {
					return
				}
			case <-f.ctx.Done():
				t.Fatal(why)
			}
		}
	}
	desktop, announced := service(f.desktopStore)
	old, _ := service(f.hostStore)
	client := f.connect(t, "files", old.Handle)
	router := NewFileHostRouter(f.desktopStore, desktop, func(context.Context, string) (*RemoteRPCClient, error) { return client, nil })
	defer router.Close()
	params, _ := json.Marshal(c.FileRequest{WorktreeID: "worktree"})
	if _, err := router.Handle(f.ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "files.watch", Params: params}); err != nil {
		t.Fatal(err)
	}

	client.Close()
	old.Close()
	replacement, seen := service(f.hostStore)
	var watching atomic.Int32
	client = f.connect(t, "files", func(ctx context.Context, request c.Request) (any, error) {
		value, err := replacement.Handle(ctx, request)
		if err == nil && request.Method == "files.watch" {
			watching.Add(1)
		} else if err == nil && request.Method == "files.unwatch" {
			watching.Add(-1)
		}
		return value, err
	})
	// The desktop asks for another watch before the first is carried over. Each
	// must be known once, or the host would watch on after both ended.
	if _, err := router.Handle(f.ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "files.watch", Params: params}); err != nil {
		t.Fatal(err)
	}
	router.Restore(f.ctx, f.target.ID, client)
	if watching.Load() != 2 {
		t.Fatalf("the new host service knows %d watches, want 2", watching.Load())
	}
	await(announced, "changes missed during the replacement were not announced", func(event *c.FileChangedEvent) bool { return event.Overflow })
	if err := os.WriteFile(filepath.Join(f.hostRoot, "later.txt"), []byte("later"), 0o600); err != nil {
		t.Fatal(err)
	}
	await(seen, "the new host service does not watch the Worktree", func(event *c.FileChangedEvent) bool {
		return event.Overflow || slices.ContainsFunc(event.Changes, func(change c.FileChange) bool { return change.RelativePath == "later.txt" })
	})
	for range 2 {
		if _, err := router.Handle(f.ctx, c.Request{Kind: "request", ID: uuid.NewString(), Method: "files.unwatch", Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	if watching.Load() != 0 {
		t.Fatalf("the host keeps %d watches that ended", watching.Load())
	}
}

// Skills and side chats of a Chat on an SSH host are the host's. The Composer
// offers what its Agent there can use, before and after the first message. A
// side chat forks on the host, stays reachable by its identity alone after the
// desktop restarts, and closing it leaves the main Chat's view open.
func TestSSHChatSkillsAndSideChatsBelongToItsHost(t *testing.T) {
	t.Parallel()
	f := newSSHChatFixture(t)
	hostRoot, desktopHome := f.binding.RootPath, t.TempDir()
	for root, name := range map[string]string{hostRoot: "host-skill", desktopHome: "desktop-skill"} {
		folder := filepath.Join(root, ".agents", "skills", name)
		if err := os.MkdirAll(folder, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: Test\n---\nBody\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	environment := func() map[string]string { return map[string]string{"PATH": os.Getenv("PATH")} }
	f.hostChats.AttachSkills(NewSkillCatalog(f.hostStore, t.TempDir(), environment, nil, nil, func() {}))
	f.desktopChats.AttachSkills(NewSkillCatalog(f.desktopStore, desktopHome, environment, nil, nil, func() {}))
	thread := f.newChat(t)
	sqliteExec(t, f.desktopStore, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.providerInstanceId','codex','$.modelId','fixture') WHERE thread_id=?`, thread)
	offered := func(when string) {
		t.Helper()
		value, err := f.handle(c.ChatSkillsListMethod, map[string]string{"worktreeId": "worktree", "providerInstanceId": "codex", "threadId": thread})
		if err != nil {
			t.Fatal(when, err)
		}
		names := map[string]bool{}
		for _, item := range value.([]c.ChatResource) {
			names[item.Name] = true
		}
		if !names["host-skill"] || names["desktop-skill"] {
			t.Fatalf("%s the Composer offers %v", when, names)
		}
	}
	offered("before sending")
	if _, err := f.handle("chat.turn.start", c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: thread, MessageID: uuid.NewString(), Content: "Run on the host", CreatedAt: chatNow(), Mode: c.ChatSendDirect}); err != nil {
		t.Fatal(err)
	}
	for running := true; running; time.Sleep(5 * time.Millisecond) {
		hosted, err := f.hostStore.ReadChatSnapshot(thread, 25, nil)
		if err != nil || f.ctx.Err() != nil {
			t.Fatal("the host did not answer", err, f.ctx.Err())
		}
		running = hosted.Thread.Status == "running"
	}
	offered("after sending")

	side := uuid.NewString()
	value, err := f.handle(c.ChatSideCreateMethod, c.ChatSideCreateInput{ThreadID: thread, OperationID: side})
	if err != nil {
		t.Fatal(err)
	}
	opened := value.(*c.ChatThreadSnapshot)
	if !opened.Thread.IsSideChat() || opened.Thread.ID != side || opened.Execution != c.ChatExecutionHostRun {
		t.Fatalf("side chat: %+v", opened)
	}
	if held, _ := f.desktopStore.chatThreadWorktree(f.ctx, side); held != "" {
		t.Fatal("the desktop holds a copy of the side chat")
	}
	sessions := f.desktopChats.sessions
	sessions.mu.Lock()
	view, err := sessions.viewForThreadLocked("worktree", thread)
	sessions.mu.Unlock()
	if err != nil || view == nil {
		t.Fatal("the main Chat has no view", err)
	}
	tab := &c.SideChatTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "side-chat", Title: "Side", Status: "ready", CreatedAt: chatNow()}, WorktreeID: "worktree", ParentThreadID: thread, ThreadID: side}
	shown, err := core.InsertViewSidebarTab(view, tab)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(shown); err != nil {
		t.Fatal(err)
	}
	// A restarted desktop knows the side chat only from the Tab that shows it.
	f.archives.mu.Lock()
	f.archives.owners = map[string]archiveOwner{}
	f.archives.mu.Unlock()
	if _, err = f.handle("chat.draft.update", c.ChatDraftUpdateInput{ThreadID: side, Draft: "Why?", ExpectedDraftRevision: 0}); err != nil {
		t.Fatal("the side chat lost its host:", err)
	}
	if hosted, err := f.hostStore.ReadChatSnapshot(side, 1, nil); err != nil || hosted.Thread.Draft != "Why?" {
		t.Fatal("the draft did not reach the host", err)
	}
	if _, err = f.handle("chat.manage", c.ChatManageInput{Action: "archive", ThreadID: side}); err != nil {
		t.Fatal(err)
	}
	sessions.mu.Lock()
	view, err = sessions.viewForThreadLocked("worktree", thread)
	sessions.mu.Unlock()
	if err != nil || view == nil {
		t.Fatal("closing the side chat closed the main Chat's view", err)
	}
	for _, item := range view.Tabs {
		if item, ok := item.(*c.SideChatTab); ok && item.ThreadID != "" {
			t.Fatal("the view still shows the closed side chat")
		}
	}
	if parent, err := f.hostStore.ReadChatSnapshot(thread, 1, nil); err != nil || parent.Thread.ArchivedAt != nil {
		t.Fatal("closing the side chat archived the main Chat", err)
	}
}

// Every desktop version installs its own service on a host. Cleaning up must
// not remove the one that runs, nor the one another desktop still uses.
func TestHostKeepsTheRunningAndPreviousServices(t *testing.T) {
	bin := t.TempDir()
	build := func(digit string, age time.Duration) string {
		name := strings.Repeat(digit, 64)
		path := filepath.Join(bin, name)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		installed := time.Now().Add(-age)
		if err := os.Chtimes(path, installed, installed); err != nil {
			t.Fatal(err)
		}
		return name
	}
	running, previous, stale := build("a", 3*time.Hour), build("b", time.Hour), build("c", 2*time.Hour)
	foreign := filepath.Join(bin, "notes")
	if err := os.Mkdir(foreign, 0700); err != nil {
		t.Fatal(err)
	}
	pruneRelayBuilds(bin, running)
	for _, name := range []string{running, previous, "notes"} {
		if !fileExists(filepath.Join(bin, name)) {
			t.Fatalf("removed %s, which is still in use", name)
		}
	}
	if fileExists(filepath.Join(bin, stale)) {
		t.Fatal("an abandoned service stays on the host")
	}
}

// Terminals and Agents on a host create the user's files, so they must get the
// permissions the user's own shell gives them: files only their owner can read
// break a shared checkout or a web server. The service's own files stay private.
func TestHostServiceCreatesFilesWithTheUsersPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the host is a POSIX shell")
	}
	home, build := t.TempDir(), strings.Repeat("a", 64)
	root := filepath.Join(home, ".hearth", "remote")
	service := filepath.Join(root, "bin", build, "hearth-relay")
	if err := os.MkdirAll(filepath.Dir(service), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service, []byte("#!/bin/sh\necho made > \"$HOME/made.tmp\" && mv \"$HOME/made.tmp\" \"$HOME/made\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	start := exec.Command("/bin/sh", "-c", "umask 002; /bin/sh -c "+posixQuote(posixRelayPrelude(build)+posixRelayStart))
	start.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	if output, err := start.CombinedOutput(); err != nil {
		t.Fatal(string(output), err)
	}
	made := filepath.Join(home, "made")
	for deadline := time.Now().Add(10 * time.Second); !fileExists(made); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the service did not start")
		}
	}
	for path, want := range map[string]os.FileMode{made: 0664, root: 0700, filepath.Join(root, "service.log"): 0600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s has permissions %o, want %o", path, info.Mode().Perm(), want)
		}
	}
}
