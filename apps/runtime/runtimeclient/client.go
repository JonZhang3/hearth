package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/jsonlines"
	"github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type reply struct {
	response contracts.Response
	err      error
}

// Client is a connection to a Runtime and fails every pending call on disconnect.
type Client struct {
	supervisor *clientSupervisor
	process    *runtimeProcess
	// requestStop asks the Runtime to end. It is nil if closing the
	// connection ends it.
	requestStop func() error
	// service names what else started the Runtime. Such a Runtime does not end
	// with this program.
	service      string
	build        string
	input        io.WriteCloser
	writeGate    chan struct{}
	stopped      chan struct{}
	mu           sync.Mutex
	pending      map[string]chan reply
	closed       error
	disconnected chan struct{}
	done         chan struct{}
	closeOnce    sync.Once
	eventWake    chan struct{}
	eventQueue   []contracts.RuntimeEventEnvelope
	listeners    []*eventListener
	lastSequence uint64
	hasSequence  bool
	delivering   bool
}

// connectionGrace is how long a lost connection waits for the Runtime's exit
// status before the client gives up on it.
const connectionGrace = 2 * time.Second

// newClient talks to process over input and output.
func newClient(input io.WriteCloser, output io.Reader, process *runtimeProcess) *Client {
	c := &Client{process: process, input: input, pending: make(map[string]chan reply), disconnected: make(chan struct{}), done: make(chan struct{}), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
	c.writeGate <- struct{}{}
	c.eventWake = make(chan struct{}, 1)
	go c.dispatchEvents()
	go func() {
		err := c.read(output)
		close(c.disconnected)
		select {
		case <-process.exited:
			if failure := contracts.RuntimeStorageStartupError(process.exitCode()); err == nil && failure != nil {
				err = failure
			}
		case <-time.After(connectionGrace):
		}
		if err == nil {
			err = io.EOF
		}
		c.fail(err)
		close(c.done)
	}()
	return c
}

func (c *Client) read(output io.Reader) error {
	reader := jsonlines.NewReader(output, contracts.MaxRPCFrameBytes)
	for {
		frame, err := reader.ReadFrame()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var response contracts.Response
		if err := json.Unmarshal(frame, &response); err != nil {
			return err
		}
		if response.Kind == "event" {
			// Ignore invalid or unknown event payloads and stale
			// sequence numbers without breaking otherwise valid response correlation.
			if event, err := contracts.ParseRuntimeEventEnvelope(frame); err == nil {
				c.enqueueEvent(event)
			}
			continue
		}
		if response.Kind != "response" || response.ID == "" || (!response.OK && response.Error == nil) {
			return errors.New("invalid runtime response")
		}
		c.mu.Lock()
		ch := c.pending[response.ID]
		delete(c.pending, response.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- reply{response: response}
		}
	}
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed != nil {
		return
	}
	c.closed = err
	c.eventQueue = nil
	c.listeners = nil
	close(c.stopped)
	_ = c.input.Close()
	for id, ch := range c.pending {
		ch <- reply{err: err}
		delete(c.pending, id)
	}
}

func (c *Client) Request(ctx context.Context, method string, params any, result any) error {
	wait, err := c.beginRequest(ctx, method, params)
	if err != nil {
		return err
	}
	return wait(result)
}

// RequestWithIndependentWrite lets cancellation stop waiting for the write gate
// or for the response. Once a JSONL frame starts, it gets its own transport
// deadline so canceling one operation cannot interrupt the shared byte stream.
func (c *Client) RequestWithIndependentWrite(ctx context.Context, method string, params any, result any) error {
	return c.requestWithFrameTimeout(ctx, method, params, result, 2*time.Second)
}

func (c *Client) requestWithFrameTimeout(ctx context.Context, method string, params any, result any, frameTimeout time.Duration) error {
	wait, err := c.beginRequestWithReplyContext(ctx, ctx, method, params, nil, frameTimeout)
	if err != nil {
		return err
	}
	return wait(result)
}

// RequestWrite bounds dispatch but keeps ownership until the Runtime replies
// or the process exits. A local wait timeout cannot confirm a write finished.
func (c *Client) RequestWrite(ctx context.Context, method string, params any, result any) error {
	if c.supervisor != nil {
		child, err := c.supervisor.connection.Require(ctx)
		if err != nil {
			return err
		}
		return child.RequestWrite(ctx, method, params, result)
	}
	wait, err := c.beginRequestWithReplyContext(ctx, context.WithoutCancel(ctx), method, params, nil, 0)
	if err == nil {
		err = wait(result)
	}
	if err != nil && c.process != nil {
		select {
		case <-c.stopped:
			<-c.done
		default:
		}
	}
	return err
}

// beginRequest writes the frame before returning a single-use response waiter.
// Internal callers must always invoke the waiter, including for fire-and-forget
// notifications, so pending ownership is released on response or cancellation.
func (c *Client) beginRequest(ctx context.Context, method string, params any) (func(any) error, error) {
	return c.beginHostRequest(ctx, method, params, nil)
}

func (c *Client) beginHostRequest(ctx context.Context, method string, params any, host json.RawMessage) (func(any) error, error) {
	return c.beginRequestWithReplyContext(ctx, ctx, method, params, host, 0)
}

func (c *Client) beginRequestWithReplyContext(ctx, replyCtx context.Context, method string, params any, host json.RawMessage, frameTimeout time.Duration) (func(any) error, error) {
	if c.supervisor != nil {
		current, err := c.supervisor.connection.Require(ctx)
		if err != nil {
			return nil, err
		}
		return current.beginRequestWithReplyContext(ctx, replyCtx, method, params, host, frameTimeout)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	// IDs also own durable SSH receipts and must remain unique after restart.
	id := uuid.NewString()
	ch := make(chan reply, 1)
	c.mu.Lock()
	if c.closed != nil {
		err = c.closed
		c.mu.Unlock()
		return nil, err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err = c.write(ctx, contracts.Request{Kind: "request", ID: id, Method: method, Params: payload, Host: host}, frameTimeout); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	sendCancellation := func() {
		cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.write(cancelCtx, contracts.Request{Kind: "cancel", ID: id}, frameTimeout)
	}
	stopCancellation := func() bool { return false }
	if contracts.RuntimeCancelable(method) {
		stopCancellation = context.AfterFunc(ctx, sendCancellation)
	}
	return func(result any) error {
		defer stopCancellation()
		select {
		case <-replyCtx.Done():
			if stopCancellation() {
				go sendCancellation()
			}
			if method == contracts.FilePreviewOpenMethod {
				// Keep the reply on this child until the open settles. A grant
				// already in transit still needs its matching close.
				go c.closeAbandonedPreview(ch, payload, frameTimeout)
			} else {
				c.mu.Lock()
				delete(c.pending, id)
				c.mu.Unlock()
			}
			return replyCtx.Err()
		case answer := <-ch:
			if answer.err != nil {
				return answer.err
			}
			if !answer.response.OK {
				return answer.response.Error
			}
			if result == nil {
				return nil
			}
			if err := json.Unmarshal(answer.response.Result, result); err != nil {
				return fmt.Errorf("%s result: %w", method, err)
			}
			return nil
		}
	}, nil
}

func (c *Client) closeAbandonedPreview(ch <-chan reply, payload []byte, frameTimeout time.Duration) {
	answer := <-ch
	if answer.err != nil || !answer.response.OK {
		return
	}
	var resource contracts.FilePreviewResource
	var input contracts.FileRequest
	if json.Unmarshal(answer.response.Result, &resource) != nil || resource.ResourceID == "" || json.Unmarshal(payload, &input) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = c.requestWithFrameTimeout(ctx, "files.preview.close", contracts.FileRequest{OwnerID: input.OwnerID, ResourceID: resource.ResourceID}, nil, frameTimeout)
}

// write keeps cancellation responsive even when a child stops reading stdin.
// A partially written frame cannot be retried safely: interrupting that write
// closes the transport and fails every caller instead of sending corrupt JSONL.
func (c *Client) write(ctx context.Context, request contracts.Request, frameTimeout time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopped:
		return errors.New("runtime transport closed")
	case <-c.writeGate:
	}
	if err := ctx.Err(); err != nil {
		c.writeGate <- struct{}{}
		return err
	}
	frameCtx := ctx
	if frameTimeout != 0 {
		var cancel context.CancelFunc
		frameCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), frameTimeout)
		defer cancel()
	}
	done := make(chan error, 1)
	go func() {
		err := json.NewEncoder(c.input).Encode(request)
		c.writeGate <- struct{}{}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			c.fail(err)
		}
		return err
	case <-frameCtx.Done():
		c.fail(fmt.Errorf("runtime write interrupted: %w", frameCtx.Err()))
		return frameCtx.Err()
	case <-c.stopped:
		return errors.New("runtime transport closed")
	}
}

// sendStop asks the Runtime to end once accepted requests have settled.
func (c *Client) sendStop() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return c.write(ctx, contracts.Request{Kind: "request", ID: uuid.NewString(), Method: "runtime.stop", Params: json.RawMessage("{}")}, 0)
}

// Disconnected closes as soon as the connection ends, before Done, which waits
// for the Runtime's exit status.
func (c *Client) Disconnected() <-chan struct{} { return c.disconnected }

// Done closes when the connection is gone for good.
func (c *Client) Done() <-chan struct{} { return c.done }

// SetKeepRunning tells the Runtime whether to go on when no desktop is
// connected and no Chat is at work.
func (c *Client) SetKeepRunning(ctx context.Context, keep bool) error {
	return c.Request(ctx, "runtime.background", contracts.RuntimeBackground{KeepRunning: keep}, nil)
}

// Presented tells the Runtime that the desktop's window is there, which ends the
// program that showed the Runtime in the background.
func (c *Client) Presented(ctx context.Context) error {
	return c.Request(ctx, "runtime.presented", struct{}{}, nil)
}

// Runtime tells which process serves an unsupervised client, what started it
// and which build it is.
func (c *Client) Runtime() (pid int, service, build string) {
	return c.process.pid, c.service, c.build
}

// Independent tells that a system service or another computer started the
// Runtime, which goes on without any desktop.
func (c *Client) Independent() bool {
	if c.supervisor != nil {
		c.mu.Lock()
		child := c.supervisor.forwarding
		c.mu.Unlock()
		return child != nil && child.Independent()
	}
	return c.service != ""
}

// Stop ends the Runtime, whatever started it, and waits until it has ended.
func (c *Client) Stop() error {
	if err := c.sendStop(); err != nil {
		return err
	}
	select {
	case <-c.process.exited:
		return nil
	case <-time.After(30 * time.Second):
		return errors.New("Hearth is still ending its work")
	}
}

// Close ends the Runtime, unless it is independent, and bounds teardown if it
// stops responding.
func (c *Client) Close() { c.end(true) }

// Detach disconnects and leaves the Runtime running.
func (c *Client) Detach() { c.end(false) }

func (c *Client) end(stop bool) {
	if c.supervisor != nil {
		c.closeOnce.Do(func() {
			c.supervisor.detach.Store(!stop)
			c.supervisor.cancel()
			c.supervisor.connection.Close()
			close(c.stopped)
			<-c.done
		})
		return
	}
	stop = stop && c.service == ""
	c.closeOnce.Do(func() {
		if stop && c.requestStop != nil {
			_ = c.requestStop()
		}
		c.fail(errors.New("runtime client closed"))
		_ = c.input.Close()
		if !stop {
			return
		}
		select {
		case <-c.process.exited:
		case <-time.After(3 * time.Second):
			_ = c.process.kill()
			<-c.process.exited
		}
		<-c.done
	})
}
