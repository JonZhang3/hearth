package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"net"
	"path/filepath"
	"testing"
	"time"
)

type remoteTestCodec struct{}

func (remoteTestCodec) ValidateRequest(request c.Request) (c.Request, error) {
	if request.ID == "" || request.Method != "fixture.operation" || !json.Valid(request.Params) {
		return request, errors.New("invalid fixture operation")
	}
	return request, nil
}
func (remoteTestCodec) DecodeResult(_ string, raw json.RawMessage) (any, error) {
	var value string
	err := json.Unmarshal(raw, &value)
	return value, err
}
func remoteTestOwner(t *testing.T) (*RemoteRPCRequests, *RemoteRelayLink, net.Conn) {
	t.Helper()
	local, peer := net.Pipe()
	initialized := make(chan struct{})
	var owner *RemoteRPCRequests
	link := NewRemoteRelayLink(local, time.Second, func(raw json.RawMessage) error {
		<-initialized
		if !owner.Receive(raw) {
			return errors.New("unexpected message")
		}
		return nil
	}, func(error) { <-initialized; owner.Fail() })
	owner = NewRemoteRPCRequests(remoteTestCodec{}, func(ctx context.Context) error { _, err := link.Ready(ctx); return err }, link.Send)
	close(initialized)
	relayTestWrite(t, peer, relayTestHello())
	t.Cleanup(func() { link.Close(); _ = peer.Close() })
	return owner, link, peer
}
func assertRemoteReceipt(t *testing.T, err error, id string) {
	t.Helper()
	var detail *c.RuntimeError
	if !errors.As(err, &detail) || detail.Code != "REMOTE_OUTCOME_UNKNOWN" || detail.Retryable || detail.Details["operationId"] != id {
		t.Fatalf("lost operation receipt: %#v", err)
	}
}

// A canceled request may have committed remotely. Send cancellation once, retain
// its receipt and ignore a late response; never silently retry the operation.
func TestRemoteRPCCancellationPreservesUnknownOutcome(t *testing.T) {
	t.Parallel()
	owner, _, peer := remoteTestOwner(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	id := "durable-operation"
	go func() {
		_, err := owner.Request(ctx, "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{ID: &id})
		done <- err
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil || request.ID != id {
		t.Fatal(request, err)
	}
	if _, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{ID: &id}); err == nil {
		t.Fatal("duplicate request admitted")
	}
	cancel()
	assertRemoteReceipt(t, <-done, id)
	control, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil || control.Kind != "relay.cancel" || control.ID != id {
		t.Fatal(control, err)
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: id, OK: true, Result: json.RawMessage(`"late"`)})
	if err := peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1)
	if _, err = peer.Read(buffer); err == nil {
		t.Fatal("operation was replayed")
	}
}

func TestCanceledWorktreePreviewClosesLateRelayGrant(t *testing.T) {
	t.Parallel()
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, NativeRemoteRPCCodec{}, time.Second)
	defer client.Close()
	relayTestWrite(t, peer, relayTestHello())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	params, _ := json.Marshal(c.FileRequest{WorktreeID: "worktree", RelativePath: "a.png", OwnerID: "image-owner"})
	go func() {
		_, err := client.Request(ctx, c.FilePreviewOpenMethod, params, RemoteRPCOptions{})
		done <- err
	}()
	var open c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &open); err != nil {
		t.Fatal(err)
	}
	cancel()
	control, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil || control.Kind != "relay.cancel" || control.ID != open.ID {
		t.Fatalf("Relay did not receive cancellation for the image: %+v, %v", control, err)
	}
	assertRemoteReceipt(t, <-done, open.ID)
	const resourceID = "47319b5c-867e-42a5-8d98-72e83ba80eed"
	grant, _ := json.Marshal(c.FilePreviewResource{ResourceID: resourceID, Version: "one", MimeType: "image/png", Size: 5})
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: open.ID, OK: true, Result: grant})
	closeRequest, err := c.ParseMigratedRelayRequest(relayTestRead(t, peer))
	if err != nil || closeRequest.Method != "files.preview.close" {
		t.Fatalf("late Relay grant was not closed: %+v, %v", closeRequest, err)
	}
	target, err := c.ParseFileRequest(closeRequest.Method, closeRequest.Params)
	if err != nil || target.ResourceID != resourceID || target.OwnerID != "image-owner" {
		t.Fatalf("close lost the original grant and owner: %+v, %v", target, err)
	}
}

// Channel loss must reject every admitted operation with its own receipt,
// independent of the socket error; an unsubmitted canceled call is distinguishable.
func TestRemoteRPCDisconnectAndPreCanceledRequests(t *testing.T) {
	t.Parallel()
	owner, link, peer := remoteTestOwner(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := owner.Request(ctx, "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
	requireSSHCode(t, err, "REMOTE_REQUEST_CANCELED")
	done := make(chan error, 1)
	go func() {
		_, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
		done <- err
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil {
		t.Fatal(err)
	}
	link.Close()
	assertRemoteReceipt(t, <-done, request.ID)
	_, err = owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
	requireSSHCode(t, err, "SSH_CONNECTION_LOST")
}

// Host failures carry recovery details; malformed responses must not settle the
// wrong operation, and a result must still pass the method-specific decoder.
func TestRemoteRPCResponseContractAndTimeout(t *testing.T) {
	t.Parallel()
	owner, _, peer := remoteTestOwner(t)
	done := make(chan error, 1)
	go func() {
		_, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
		done <- err
	}()
	var request c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil {
		t.Fatal(err)
	}
	if owner.Receive(json.RawMessage(`{"kind":"response","id":"` + request.ID + `","ok":false,"error":{"code":"bad"}}`)) {
		t.Fatal("malformed response accepted")
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: false, Error: &c.RuntimeError{Code: "HOST_REFUSED", Message: "Approval required", Details: map[string]any{"operationId": request.ID}}})
	var detail *c.RuntimeError
	if err := <-done; !errors.As(err, &detail) || detail.Code != "HOST_REFUSED" || detail.Details["operationId"] != request.ID {
		t.Fatal(err)
	}
	timeout := 20 * time.Millisecond
	go func() {
		_, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{Timeout: &timeout})
		done <- err
	}()
	if err := json.Unmarshal(relayTestRead(t, peer), &request); err != nil {
		t.Fatal(err)
	}
	assertRemoteReceipt(t, <-done, request.ID)
	control, err := c.ParseRemoteRelayControl(relayTestRead(t, peer))
	if err != nil || control.Kind != "relay.cancel" {
		t.Fatal(control, err)
	}
}

// A slow host must not allow unbounded pending operations. Reject new work
// before sending it, then release every admitted caller on channel loss.
func TestRemoteRPCPendingLimitAndInvalidOptions(t *testing.T) {
	t.Parallel()
	sent := make(chan c.Request, 128)
	owner := NewRemoteRPCRequests(remoteTestCodec{}, func(context.Context) error { return nil }, func(value any) error {
		if request, ok := value.(c.Request); ok {
			sent <- request
		}
		return nil
	})
	zero := time.Duration(0)
	empty := ""
	for _, options := range []RemoteRPCOptions{{ID: &empty}, {Timeout: &zero}} {
		if _, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), options); err == nil {
			t.Fatal("explicit invalid option became a default")
		}
	}
	done := make(chan error, 128)
	for i := 0; i < 128; i++ {
		go func() {
			_, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
			done <- err
		}()
	}
	ids := map[string]bool{}
	for i := 0; i < 128; i++ {
		select {
		case request := <-sent:
			ids[request.ID] = true
		case <-time.After(time.Second):
			t.Fatal("admitted request not sent")
		}
	}
	_, err := owner.Request(context.Background(), "fixture.operation", json.RawMessage(`{}`), RemoteRPCOptions{})
	requireSSHCode(t, err, "REMOTE_BUSY")
	owner.Fail()
	for i := 0; i < 128; i++ {
		var detail *c.RuntimeError
		err := <-done
		if !errors.As(err, &detail) {
			t.Fatal(err)
		}
		id, _ := detail.Details["operationId"].(string)
		if !ids[id] {
			t.Fatal("receipt belongs to another request")
		}
		assertRemoteReceipt(t, err, id)
		delete(ids, id)
	}
}

// Explicit remote Provider reads retain the host and operation ownership even
// when local Providers share the same instance IDs. Compatibility failures must
// stop routing before any remote request or local fallback can execute.
func TestRemoteProviderReadsPreserveHostAndReceipt(t *testing.T) {
	t.Parallel()
	local, peer := net.Pipe()
	defer func() { _ = peer.Close() }()
	client := NewRemoteRPCClient(local, NativeRemoteRPCCodec{}, time.Second)
	defer client.Close()
	relayTestWrite(t, peer, relayTestHello())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	router := NewRemoteProviderRouter(func(_ context.Context, id string) (*RemoteRPCClient, error) {
		if id != "remote-a" {
			t.Fatalf("wrong host selected: %s", id)
		}
		return client, nil
	})
	request := c.Request{Kind: "request", ID: "provider-operation", Method: "provider.accounts.list", Params: json.RawMessage(`{}`), Host: json.RawMessage(`{"kind":"ssh","connectionProfileId":"remote-a"}`), PluginPolicy: json.RawMessage(`{"owner":"desktop-a","revision":7,"disabled":["private-plugin"]}`)}
	type routed struct {
		value   any
		handled bool
		err     error
	}
	done := make(chan routed, 1)
	go func() { value, handled, err := router.Route(ctx, request); done <- routed{value, handled, err} }()
	var forwarded c.Request
	if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
		t.Fatal(err)
	}
	if forwarded.ID != request.ID || len(forwarded.Host) != 0 || forwarded.Method != request.Method {
		t.Fatal("receipt or translated host lost", forwarded)
	}
	policy, err := c.ParsePluginPolicy(forwarded.PluginPolicy)
	if err != nil || policy.Owner != "desktop-a" || policy.Revision != 7 {
		t.Fatal("plugin policy ownership lost", err)
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(`[{"providerInstanceId":"remote-codex","provider":"codex","accounts":[],"activeAccountId":null,"systemDefault":{"authStatus":"unknown"}}]`)})
	select {
	case result := <-done:
		if result.err != nil || !result.handled {
			t.Fatal("remote read failed", result.err)
		}
		accounts, ok := result.value.([]c.ProviderAccountState)
		if !ok || len(accounts) != 1 || accounts[0].ProviderInstanceID != "remote-codex" {
			t.Fatal("remote account result lost", result.value)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	request.Method = "provider.accounts.select"
	request.ID = "switch-operation"
	request.Params = json.RawMessage(`{"providerInstanceId":"remote-codex","accountId":"12345678-1234-4234-8234-123456789abc"}`)
	go func() { value, handled, err := router.Route(ctx, request); done <- routed{value, handled, err} }()
	if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
		t.Fatal(err)
	}
	selection, err := c.ParseProviderAccountSelectionInput(forwarded.Params)
	if err != nil || selection.AccountID == nil || forwarded.ID != request.ID || len(forwarded.Host) != 0 {
		t.Fatal("remote switch lost selection or receipt", err)
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(`{"providerInstanceId":"remote-codex","provider":"codex","accounts":[],"activeAccountId":"12345678-1234-4234-8234-123456789abc","systemDefault":{"authStatus":"unknown"}}`)})
	select {
	case result := <-done:
		state, ok := result.value.(*c.ProviderAccountState)
		if result.err != nil || !result.handled || !ok || state.ActiveAccountID == nil || *state.ActiveAccountID != *selection.AccountID {
			t.Fatal("remote selected account response lost", result.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	request.ID = "failed-switch"
	go func() { value, handled, err := router.Route(ctx, request); done <- routed{value, handled, err} }()
	relayTestRead(t, peer)
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: false, Error: &c.RuntimeError{Code: "ACCOUNT_UNAVAILABLE", Message: "Account unavailable"}})
	select {
	case result := <-done:
		if !result.handled {
			t.Fatal("failed remote switch eligible for local fallback")
		}
		requireSSHCode(t, result.err, "ACCOUNT_UNAVAILABLE")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	request.Method = "provider.accounts.remove"
	request.ID = "remove-operation"
	go func() { value, handled, err := router.Route(ctx, request); done <- routed{value, handled, err} }()
	if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
		t.Fatal(err)
	}
	target, err := c.ParseProviderAccountTargetInput(forwarded.Params)
	if err != nil || target.AccountID != *selection.AccountID || forwarded.ID != request.ID || len(forwarded.Host) != 0 {
		t.Fatal("remote removal lost target or receipt", err)
	}
	relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(`{"providerInstanceId":"remote-codex","provider":"codex","accounts":[],"activeAccountId":null,"systemDefault":{"authStatus":"unknown"}}`)})
	select {
	case result := <-done:
		state, ok := result.value.(*c.ProviderAccountState)
		if result.err != nil || !result.handled || !ok || state.ActiveAccountID != nil {
			t.Fatal("remote removal result lost", result.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	for _, scenario := range []struct{ method, params, response string }{
		{"provider.accounts.add", `{"providerInstanceId":"remote-codex"}`, `{"status":"completed","state":{"providerInstanceId":"remote-codex","provider":"codex","accounts":[],"activeAccountId":null,"systemDefault":{"authStatus":"unknown"}}}`},
		{"provider.accounts.reauthenticate", `{"providerInstanceId":"remote-codex","accountId":"12345678-1234-4234-8234-123456789abc"}`, `{"status":"cancelled"}`},
		{"provider.accounts.loginProgress", `{"providerInstanceId":"remote-codex"}`, `{"text":"remote progress","active":true}`},
		{"provider.accounts.loginInput", `{"providerInstanceId":"remote-codex","value":"isolated-code"}`, `null`},
		{"provider.accounts.cancelAdd", `{"providerInstanceId":"remote-codex"}`, `{"cancelled":true}`},
	} {
		request.Method = scenario.method
		request.ID = scenario.method + "-receipt"
		request.Params = json.RawMessage(scenario.params)
		go func() { value, handled, err := router.Route(ctx, request); done <- routed{value, handled, err} }()
		if err := json.Unmarshal(relayTestRead(t, peer), &forwarded); err != nil {
			t.Fatal(err)
		}
		if forwarded.ID != request.ID || forwarded.Method != request.Method || len(forwarded.Host) != 0 || string(forwarded.Params) != scenario.params {
			t.Fatal("remote login control lost host translation, params or receipt")
		}
		relayTestWrite(t, peer, c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(scenario.response)})
		select {
		case result := <-done:
			if result.err != nil || !result.handled {
				t.Fatal("remote login control failed", result.err)
			}
			raw, err := json.Marshal(result.value)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.ParseMigratedRelayResult(scenario.method, raw); err != nil {
				t.Fatal("remote login result invalid", err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	client.SetBuildCompatible(false)
	_, handled, err := router.Route(ctx, request)
	if !handled {
		t.Fatal("incompatible remote read eligible for local fallback")
	}
	requireSSHCode(t, err, "REMOTE_RELAY_UPGRADE_PENDING")
	request.Host = json.RawMessage(`{"kind":"local"}`)
	_, handled, err = router.Route(ctx, request)
	if err != nil || handled {
		t.Fatal("local read sent to remote", err)
	}
	request.Host = json.RawMessage(`{"kind":"ssh"}`)
	if _, _, err = router.Route(ctx, request); err == nil {
		t.Fatal("missing host accepted")
	}
}

// Untrusted clone URLs must not admit Git helper/option/password injection or
// derive a checkout name that can escape its explicitly selected parent.
func TestRemoteProjectCloneAdmission(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{"?", "#", "--upload-pack=evil", "ext::sh -c evil", "https://user:password@example.test/repo.git", "https://example.test/%2e%2e.git", "git@example.test:../CON.git", "https://example.test/repo%2foutside.git"} {
		if _, err := c.ProjectCloneDirectory(remote); err == nil {
			t.Fatalf("unsafe remote accepted: %q", remote)
		}
	}
	for _, remote := range []string{"https://example.test/team/repo.git", "git@example.test:team/repo.git", "ssh://git@example.test/team/repo.git"} {
		name, err := c.ProjectCloneDirectory(remote)
		if err != nil || name != "repo" {
			t.Fatalf("valid remote rejected or renamed: %q %q %v", remote, name, err)
		}
	}
	codec := NativeRemoteRPCCodec{}
	raw := json.RawMessage(`{"path":"/remote/repository","mode":"detect"}`)
	if _, err := codec.ValidateRequest(c.Request{Kind: "request", ID: "bind-receipt", Method: "project.add", Params: raw}); err != nil {
		t.Fatal(err)
	}
	if _, err := codec.DecodeResult("project.remove.inspect", json.RawMessage(`{"projectId":"project","blockers":["made-up"]}`)); err == nil {
		t.Fatal("invalid blocker accepted from remote host")
	}
}

// Reconnecting after a crash must not repeat a side effect whose result was not
// recorded; completed operations must return their original response unchanged.
func TestRemoteOperationReceiptsSurviveRestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "receipts.sqlite")
	store, err := OpenRemoteOperationStore(path)
	if err != nil {
		t.Fatal(err)
	}
	request := c.Request{Kind: "request", ID: "explicit-operation", Method: "project.clone", Params: json.RawMessage(`{"remoteUrl":"git@example.test:repo.git"}`)}
	if prior, err := store.Begin(request); err != nil || prior != nil {
		t.Fatal(prior, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenRemoteOperationStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.Begin(request); err == nil {
		t.Fatal("pending receipt admitted duplicate clone")
	} else {
		requireSSHCode(t, err, "REMOTE_OUTCOME_UNKNOWN")
	}
	response := c.Response{Kind: "response", ID: request.ID, OK: true, Result: json.RawMessage(`{"persisted":"original result"}`)}
	if err := store.Complete(response); err != nil {
		t.Fatal(err)
	}
	prior, err := store.Begin(request)
	if err != nil || prior == nil || string(prior.Result) != string(response.Result) {
		t.Fatal("completed result not replayed", prior, err)
	}
	request.Params = json.RawMessage(`{"remoteUrl":"git@example.test:another.git"}`)
	if _, err := store.Begin(request); err == nil {
		t.Fatal("receipt reused for different request")
	} else {
		requireSSHCode(t, err, "REMOTE_OPERATION_CONFLICT")
	}
}
