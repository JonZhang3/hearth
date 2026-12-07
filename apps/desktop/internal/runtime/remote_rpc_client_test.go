package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func remoteClientFixture(t *testing.T) (*RemoteRPCClient, net.Conn, c.RemoteRelayHello) {
	t.Helper()
	local, peer := net.Pipe()
	client := NewRemoteRPCClient(local, remoteTestCodec{}, time.Second)
	hello := relayTestHello()
	t.Cleanup(func() { client.Close(); _ = peer.Close() })
	relayTestWrite(t, peer, hello)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	return client, peer, hello
}
func relayTestControl(t *testing.T, peer net.Conn) c.RemoteRelayControl {
	t.Helper()
	control, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil {
		t.Fatal(err)
	}
	return *control
}

// Replayed duplicates must not repeat product side effects. ACK only the
// delivered cursor, and invalidate old projections when a journal gap occurs.
func TestRemoteRPCEventReplayOwnership(t *testing.T) {
	t.Parallel()
	client, peer, hello := remoteClientFixture(t)
	delivered := make(chan uint64, 8)
	var gaps atomic.Int32
	client.OnEvent(func(event c.RuntimeEventEnvelope) { delivered <- event.Sequence })
	if err := client.ResumeEvents(&RemoteEventCursor{Incarnation: hello.Incarnation, Sequence: 3}, func() { gaps.Add(1) }); err != nil {
		t.Fatal(err)
	}
	resume := relayTestControl(t, peer)
	if resume.Kind != "relay.resume" || resume.Sequence != 3 || resume.Incarnation != hello.Incarnation || resume.ChatDelta {
		t.Fatal(resume)
	}
	for _, sequence := range []uint64{3, 4, 4, 2} {
		relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: hello.Incarnation, Sequence: sequence, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
		ack := relayTestControl(t, peer)
		want := float64(4)
		if sequence == 3 {
			want = 3
		}
		if ack.Kind != "relay.ack" || ack.Sequence != want {
			t.Fatal(ack)
		}
	}
	if len(delivered) != 1 || <-delivered != 4 {
		t.Fatal("duplicate replay repeated side effects")
	}
	relayTestWrite(t, peer, c.RemoteRelayControl{Kind: "relay.gap", Sequence: 9})
	relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: hello.Incarnation, Sequence: 9, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
	ack := relayTestControl(t, peer)
	if ack.Sequence != 9 || gaps.Load() != 1 || len(delivered) != 0 {
		t.Fatal("gap did not invalidate replay cursor")
	}
	if err := client.ResumeEvents(&RemoteEventCursor{Incarnation: uuid.NewString(), Sequence: 99}, func() { gaps.Add(1) }); err != nil {
		t.Fatal(err)
	}
	resume = relayTestControl(t, peer)
	if resume.Sequence != 0 || gaps.Load() != 2 {
		t.Fatal("old incarnation cursor reused")
	}
}

// Events from another relay incarnation cannot mutate the local projection or
// confirm outstanding work. Terminate the channel and preserve operation receipts.
func TestRemoteRPCWrongIncarnationRejectsPendingWork(t *testing.T) {
	t.Parallel()
	client, peer, _ := remoteClientFixture(t)
	var delivered atomic.Int32
	closed := make(chan struct{}, 1)
	client.OnEvent(func(c.RuntimeEventEnvelope) { delivered.Add(1) })
	client.OnClose(func() { closed <- struct{}{} })
	done := make(chan error, 1)
	go func() {
		_, err := client.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
		done <- err
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil {
		t.Fatal(err)
	}
	relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: uuid.NewString(), Sequence: 1, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
	select {
	case err := <-done:
		assertRemoteReceipt(t, err, request.ID)
	case <-time.After(time.Second):
		t.Fatal("request not rejected")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("channel not closed")
	}
	if delivered.Load() != 0 || !client.IsClosed() {
		t.Fatal("foreign incarnation accepted")
	}
}

// A successful framed response must pass through the method result decoder;
// removing a listener before delivery must stop its product side effects.
func TestRemoteRPCComposedResponseAndUnsubscribe(t *testing.T) {
	t.Parallel()
	client, peer, hello := remoteClientFixture(t)
	var delivered atomic.Int32
	stop := client.OnEvent(func(c.RuntimeEventEnvelope) { delivered.Add(1) })
	stop()
	done := make(chan any, 1)
	failed := make(chan error, 1)
	go func() {
		value, err := client.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			failed <- err
		} else {
			done <- value
		}
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil {
		t.Fatal(err)
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(`"confirmed"`)})
	select {
	case value := <-done:
		if value != "confirmed" {
			t.Fatal(value)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("response not delivered")
	}
	relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: hello.Incarnation, Sequence: 1, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
	relayTestControl(t, peer)
	if delivered.Load() != 0 {
		t.Fatal("removed listener invoked")
	}
}

// A failed durable observer must not ACK an event. Otherwise reconnection could
// skip a change that never reached local persistence or its product projection.
func TestRemoteRPCObserverFailurePreventsAcknowledgement(t *testing.T) {
	t.Parallel()
	client, peer, hello := remoteClientFixture(t)
	closed := make(chan struct{}, 1)
	client.OnEventChecked(func(c.RuntimeEventEnvelope) error { return errors.New("cursor storage unavailable") })
	client.OnClose(func() { closed <- struct{}{} })
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: hello.Incarnation, Sequence: 1, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("failed observer left replay active")
	}
	var byteBuffer [1]byte
	if n, err := peer.Read(byteBuffer[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("expected the connection to close without an acknowledgement, got %d bytes and %v", n, err)
	}
	client.mu.Lock()
	sequence := client.eventSequence
	client.mu.Unlock()
	if sequence != 0 {
		t.Fatal("failed observation advanced replay cursor")
	}
}

// ACKed progress must be durable: a later connection resumes from the stored
// cursor rather than replaying an already-applied product event after restart.
func TestRemoteRPCAcknowledgedCursorPersistsForReconnect(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Remote", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	client, peer, hello := remoteClientFixture(t)
	client.OnEventChecked(func(event c.RuntimeEventEnvelope) error {
		return storage.SaveRemoteEventCursor(target.ID, event.RuntimeInstanceID, event.Sequence)
	})
	relayTestWrite(t, peer, c.RuntimeEventEnvelope{Kind: "event", RuntimeInstanceID: hello.Incarnation, Sequence: 7, Event: c.RuntimeEvent{Type: "sidebar.changed"}})
	if ack := relayTestControl(t, peer); ack.Sequence != 7 {
		t.Fatal(ack)
	}
	client.Close()
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	cursor, err := reopened.GetRemoteEventCursor(target.ID)
	if err != nil || cursor == nil {
		t.Fatal(cursor, err)
	}
	local, nextPeer := net.Pipe()
	defer func() { _ = nextPeer.Close() }()
	next := NewRemoteRPCClient(local, remoteTestCodec{}, time.Second)
	defer next.Close()
	relayTestWrite(t, nextPeer, hello)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := next.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if err := next.ResumeEvents(cursor, func() { t.Error("same incarnation unexpectedly invalidated") }); err != nil {
		t.Fatal(err)
	}
	if resume := relayTestControl(t, nextPeer); resume.Sequence != 7 || resume.Incarnation != hello.Incarnation {
		t.Fatal("durable cursor not resumed", resume)
	}
}

// Invalid desktop policy must never reach a remote service. After rejection,
// a valid lifecycle request must still work on the same authenticated channel.
func TestRemoteRPCFormalCodecRejectsInvalidPolicyBeforeSend(t *testing.T) {
	t.Parallel()
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	defer client.Close()
	hello := relayTestHello()
	hello.Capabilities = []string{"relay-lifecycle", "source-control"}
	relayTestWrite(t, peer, hello)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []json.RawMessage{json.RawMessage(`null`), json.RawMessage(`{"owner":"","revision":1,"disabled":[]}`), json.RawMessage(`{"owner":"desktop","revision":9007199254740992,"disabled":[]}`)} {
		if _, err := client.Request(ctx, "sshRelay.status", json.RawMessage(`{}`), RemoteRPCOptions{PluginPolicy: policy}); err == nil {
			t.Fatal("invalid desktop policy accepted")
		}
	}
	if _, err := client.Request(ctx, "unported.method", json.RawMessage(`{}`), RemoteRPCOptions{}); err == nil {
		t.Fatal("unported method admitted without contracts")
	}
	// A healthy transport must not dispatch operations missing from this host's handshake.
	for _, method := range []string{"files.read", "project.add", "worktree.update", "chat.manage", "chat.thread.get", "provider.update", "git.exportPatch", "git.turnChanges", "git.turnDiffFiles", "git.diff"} {
		_, err := client.Request(ctx, method, json.RawMessage(`{"source":{"kind":"chat-activity","turnId":"turn"}}`), RemoteRPCOptions{})
		requireSSHCode(t, err, "REMOTE_METHOD_UNAVAILABLE")
	}
	_, err := client.Request(ctx, "script.discover", json.RawMessage(`{"worktreeId":"worktree"}`), RemoteRPCOptions{})
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_REQUIRED")
	done := make(chan any, 1)
	failed := make(chan error, 1)
	go func() {
		value, err := client.Request(ctx, "sshRelay.status", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			failed <- err
		} else {
			done <- value
		}
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil || request.Method != "sshRelay.status" || len(request.PluginPolicy) != 0 {
		t.Fatal("invalid request reached host", request, err)
	}
	raw, _ := json.Marshal(c.RemoteRelayStatus{BuildID: hello.BuildID, Incarnation: hello.Incarnation, Blockers: []string{"running-terminal"}, ActiveRequests: 1})
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: raw})
	select {
	case value := <-done:
		status, ok := value.(*c.RemoteRelayStatus)
		if !ok || status.Incarnation != hello.Incarnation || len(status.Blockers) != 1 || status.Blockers[0] != "running-terminal" {
			t.Fatal("lifecycle blockers lost", value)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("valid request failed after policy rejection")
	}
}

// Remote discovery must be attributed to its authenticated connection, never
// the event's claimed host, and use the desktop sequence consumed by UI stores.
func TestRemoteProviderEventsPreserveDesktopOwnership(t *testing.T) {
	t.Parallel()
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, RelayRPCCodec{}, time.Second)
	defer client.Close()
	hello := relayTestHello()
	relayTestWrite(t, peer, hello)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	desktop, _ := NewRuntimeEventBus("desktop")
	if _, err := desktop.Publish(c.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
		t.Fatal(err)
	}
	owner := NewRemoteProviderEvents(desktop)
	defer owner.Close()
	detach, err := owner.Bind("connected-host", client)
	if err != nil {
		t.Fatal(err)
	}
	oldBinding := owner.bindings["connected-host"]
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"fresh","name":"Fresh"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	remote, _ := NewRuntimeEventBus(hello.Incarnation)
	envelope, err := PublishProviderProbe(remote, c.ProviderInstanceConfig{InstanceID: "p", Kind: "codex"}, CommittedProviderProbe{Snapshot: *snapshot, ApplicationSettings: c.ProviderApplicationSettings{DisabledSkillIDs: []string{}}}, c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}})
	if err != nil {
		t.Fatal(err)
	}
	spoof := "wrong-host"
	envelope.Event.ProviderChanged.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &spoof}
	envelope.Sequence = 100
	received := make(chan c.RuntimeEventEnvelope, 2)
	desktop.On(func(value c.RuntimeEventEnvelope) {
		_ = desktop.Watermark()
		// Rebinding during local delivery must not replay the in-flight remote event.
		if _, err := owner.Bind("connected-host", client); err != nil {
			t.Error(err)
		}
		received <- value
	})
	relayTestWrite(t, peer, envelope)
	relayTestControl(t, peer)
	select {
	case event := <-received:
		changed := event.Event.ProviderChanged
		if event.RuntimeInstanceID != "desktop" || event.Sequence != 2 || changed == nil || changed.Host == nil || *changed.Host.ConnectionProfileID != "connected-host" || changed.EventID != envelope.Event.ProviderChanged.EventID {
			t.Fatal("remote identity/sequence escaped into desktop", event)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Rebinding the same transport still replaces subscription authority. A saved
	// callback from the old subscription cannot emit again or detach the new one.
	detachNew, err := owner.Bind("connected-host", client)
	if err != nil {
		t.Fatal(err)
	}
	defer detachNew()
	detach()
	if err = owner.receive("connected-host", oldBinding, envelope); err != nil {
		t.Fatal(err)
	}
	if desktop.Watermark().Sequence != 2 {
		t.Fatal("replaced subscription published stale discovery")
	}
	envelope.Sequence = 101
	relayTestWrite(t, peer, envelope)
	relayTestControl(t, peer)
	select {
	case event := <-received:
		if event.Sequence != 3 {
			t.Fatal("new subscription was detached by stale owner")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	owner.Close()
	if _, err = owner.Bind("connected-host", client); err == nil {
		t.Fatal("closed bridge accepted new binding")
	}
}

// A busy old Relay must allow an existing shell to exit before it can upgrade.
func TestRelayUpgradeCanDrainExistingShell(t *testing.T) {
	t.Parallel()
	codec := RelayRPCCodec{}
	hello := relayTestHello()
	hello.Capabilities = append(hello.Capabilities, "shell")
	for _, method := range []string{"terminal.input", "terminal.frame", "terminal.close"} {
		if err := codec.checkRelayMethod(method, nil, false, &hello); err != nil {
			t.Fatalf("old shell could not drain via %s: %v", method, err)
		}
	}
	requireSSHCode(t, codec.checkRelayMethod("terminal.reattach", nil, false, &hello), "REMOTE_METHOD_UNAVAILABLE")
	hello.Capabilities = append(hello.Capabilities, "shell-reattach")
	if err := codec.checkRelayMethod("terminal.reattach", nil, false, &hello); err != nil {
		t.Fatal(err)
	}
	requireSSHCode(t, codec.checkRelayMethod("terminal.attach", nil, false, &hello), "REMOTE_RELAY_UPGRADE_PENDING")
	hello = relayTestHello()
	requireSSHCode(t, codec.checkRelayMethod("terminal.close", nil, false, &hello), "REMOTE_METHOD_UNAVAILABLE")
}

func TestRelayBrowserCallCannotEscapeItsTurn(t *testing.T) {
	t.Parallel()
	client, peer, _ := remoteClientFixture(t)
	called := make(chan c.BrowserAgentRequest, 1)
	client.registerBrowserRoute("turn", relayBrowserRoute{
		owner: "chat", worktree: "worktree",
		host: func(_ context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
			called <- req
			return c.BrowserAgentResult{Text: "page observed"}
		},
	})
	var enable relayBrowserFrame
	if err := json.Unmarshal(relayTestRead(t, peer), &enable); err != nil || enable.Kind != "browser.enable" {
		t.Fatalf("desktop did not negotiate browser callbacks: %v, %v", enable, err)
	}
	call := func(id, owner, tool string) c.BrowserAgentResult {
		t.Helper()
		relayTestWrite(t, peer, relayBrowserFrame{Kind: "browser.request", ID: id, Route: "turn",
			Request: &c.BrowserAgentRequest{Owner: owner, WorktreeID: "worktree", Tool: tool}})
		var reply relayBrowserFrame
		if err := json.Unmarshal(relayTestRead(t, peer), &reply); err != nil || reply.ID != id || reply.Result == nil {
			t.Fatalf("unexpected browser response: %v, %v", reply, err)
		}
		return *reply.Result
	}
	if got := call("1", "different-chat", "browser_open"); got.Error == "" {
		t.Fatal("the remote turn could operate a different local page")
	}
	if got := call("2", "chat", "browser_snapshot"); got.Text != "page observed" {
		t.Fatal(got)
	}
	if req := <-called; req.Owner != "chat" {
		t.Fatal(req)
	}
	if got := call("3", "chat", "finish"); got.Error != "" {
		t.Fatal(got)
	}
	if got := call("4", "chat", "browser_click"); got.Error == "" {
		t.Fatal("a completed remote turn could still operate the page")
	}
}
