package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"sync"
	"time"
)

// RemoteRPCCodec must apply the original method-specific request and result
// contracts. Binary-result decoding belongs only to the corresponding method.
type RemoteRPCCodec interface {
	ValidateRequest(c.Request) (c.Request, error)
	DecodeResult(string, json.RawMessage) (any, error)
}
type remoteRPCResult struct {
	raw json.RawMessage
	err error
}
type remoteRPCPending struct {
	result       chan remoteRPCResult
	previewOwner string
	abandoned    bool
}
type RemoteRPCOptions struct {
	ID           *string
	Timeout      *time.Duration
	PluginPolicy json.RawMessage
}

// RemoteRPCRequests owns in-flight operation receipts for one relay channel.
// The channel owner forwards responses to Receive and terminal failure to Fail.
// No request is replayed when a new channel incarnation is created.
type RemoteRPCRequests struct {
	mu      sync.Mutex
	codec   RemoteRPCCodec
	ready   func(context.Context) error
	send    func(any) error
	closed  bool
	pending map[string]*remoteRPCPending
}

func NewRemoteRPCRequests(codec RemoteRPCCodec, ready func(context.Context) error, send func(any) error) *RemoteRPCRequests {
	if codec == nil || ready == nil || send == nil {
		panic("remote requests require method contracts and channel ownership")
	}
	return &RemoteRPCRequests{codec: codec, ready: ready, send: send, pending: map[string]*remoteRPCPending{}}
}
func remoteOutcomeUnknown(id, message string) error {
	return &c.RuntimeError{Code: "REMOTE_OUTCOME_UNKNOWN", Message: message, Details: map[string]any{"operationId": id}}
}
func (r *RemoteRPCRequests) Request(ctx context.Context, method string, params json.RawMessage, options RemoteRPCOptions) (any, error) {
	readyCtx := context.Background()
	if method == c.FilePreviewOpenMethod {
		readyCtx = ctx
	}
	if err := r.ready(readyCtx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, relayLinkError("SSH_CONNECTION_LOST", "The SSH relay is disconnected.")
	}
	if ctx.Err() != nil {
		r.mu.Unlock()
		return nil, sshPromptError("REMOTE_REQUEST_CANCELED", "The request was canceled.")
	}
	if len(r.pending) >= 128 {
		r.mu.Unlock()
		return nil, relayLinkError("REMOTE_BUSY", "The SSH relay request limit has been reached.")
	}
	id := uuid.NewString()
	if options.ID != nil {
		id = *options.ID
	}
	if r.pending[id] != nil {
		r.mu.Unlock()
		return nil, sshPromptError("REMOTE_REQUEST_DUPLICATE", "This operation is already in flight.")
	}
	request, err := r.codec.ValidateRequest(c.Request{Kind: "request", ID: id, Method: method, Params: params, PluginPolicy: options.PluginPolicy})
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	timeout := 30 * time.Second
	if options.Timeout != nil {
		timeout = *options.Timeout
	}
	if timeout < time.Millisecond || timeout > time.Duration(c.RemoteRequestMaxTimeoutMS)*time.Millisecond {
		r.mu.Unlock()
		return nil, sshPromptError("REMOTE_REQUEST_INVALID", "Remote request timeout is outside its limits.")
	}
	pending := &remoteRPCPending{result: make(chan remoteRPCResult, 1)}
	if method == c.FilePreviewOpenMethod {
		input, err := c.ParseFileRequest(method, request.Params)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		pending.previewOwner = input.OwnerID
	}
	r.pending[id] = pending
	r.mu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	// Send must queue the frame without blocking on the peer (RemoteRelayLink.Send).
	if err = r.send(request); err != nil {
		r.settle(id, pending, remoteRPCResult{err: err})
	}
	var result remoteRPCResult
	select {
	case result = <-pending.result:
	case <-ctx.Done():
		r.cancel(id, pending, "The SSH request was canceled; its remote outcome is unverified.")
		result = <-pending.result
	case <-timer.C:
		r.cancel(id, pending, "The SSH request timed out; verify its outcome before retrying.")
		result = <-pending.result
	}
	if result.err != nil {
		return nil, result.err
	}
	return r.codec.DecodeResult(method, result.raw)
}
func (r *RemoteRPCRequests) settle(id string, expected *remoteRPCPending, result remoteRPCResult) bool {
	r.mu.Lock()
	pending := r.pending[id]
	if pending == nil || (expected != nil && expected != pending) {
		r.mu.Unlock()
		return false
	}
	delete(r.pending, id)
	abandoned := pending.abandoned
	if !abandoned {
		pending.result <- result
	}
	r.mu.Unlock()
	if abandoned && result.err == nil {
		var preview c.FilePreviewResource
		if json.Unmarshal(result.raw, &preview) == nil && preview.ResourceID != "" {
			params, _ := json.Marshal(c.FileRequest{OwnerID: pending.previewOwner, ResourceID: preview.ResourceID})
			_ = r.send(c.Request{Kind: "request", ID: uuid.NewString(), Method: "files.preview.close", Params: params})
		}
	}
	return true
}
func (r *RemoteRPCRequests) cancel(id string, pending *remoteRPCPending, message string) {
	canceled := remoteRPCResult{err: remoteOutcomeUnknown(id, message)}
	if pending.previewOwner != "" {
		r.mu.Lock()
		active := r.pending[id] == pending
		if active {
			// Keep correlation until the Relay confirms cancellation or a
			// late grant can be closed on the issuing channel.
			pending.abandoned = true
			pending.result <- canceled
		}
		r.mu.Unlock()
		if active {
			_ = r.send(c.RemoteRelayControl{Kind: "relay.cancel", ID: id})
		}
	} else if r.settle(id, pending, canceled) {
		_ = r.send(c.RemoteRelayControl{Kind: "relay.cancel", ID: id})
	}
}

// Receive returns false for non-responses, allowing the event owner to validate
// them. Unknown response IDs are ignored, as late results cannot own new work.
func (r *RemoteRPCRequests) Receive(raw json.RawMessage) bool {
	response, err := c.ParseRuntimeResponse(raw)
	if err != nil {
		return false
	}
	result := remoteRPCResult{raw: response.Result}
	if !response.OK {
		// The original Relay client forwards details but omits provider metadata.
		response.Error.Provider = nil
		result.err = response.Error
	}
	r.settle(response.ID, nil, result)
	return true
}
func (r *RemoteRPCRequests) Fail() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	for id, pending := range r.pending {
		if !pending.abandoned {
			pending.result <- remoteRPCResult{err: remoteOutcomeUnknown(id, "The connection ended before the host confirmed this request.")}
		}
	}
	clear(r.pending)
}
