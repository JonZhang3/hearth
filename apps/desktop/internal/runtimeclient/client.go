package runtimeclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/jsonlines"
	"github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/mcphost"
	"github.com/google/uuid"
)

type reply struct {
	response contracts.Response
	err      error
}

// Client owns one supervised runtime and fails every pending call on disconnect.
type Client struct {
	supervisor   *clientSupervisor
	cmd          *exec.Cmd
	input        io.WriteCloser
	writeGate    chan struct{}
	stopped      chan struct{}
	mu           sync.Mutex
	pending      map[string]chan reply
	closed       error
	done         chan struct{}
	closeOnce    sync.Once
	eventWake    chan struct{}
	eventQueue   []contracts.RuntimeEventEnvelope
	listeners    []*eventListener
	lastSequence uint64
	hasSequence  bool
	delivering   bool
}

func Start(executable string, args ...string) (*Client, error) {
	return start(executable, nil, nil, args...)
}

// StartWithMcpHost keeps storage and browser operations on a separate inherited pipe.
func StartWithMcpHost(executable string, host func(string, string) (string, error), args ...string) (*Client, error) {
	return start(executable, host, nil, args...)
}

func start(executable string, host func(string, string) (string, error), browser contracts.BrowserAgentHost, args ...string) (*Client, error) {
	cmd := exec.Command(executable, args...)
	leaveTerminal(cmd)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	type hostPipe struct {
		childIn, childOut, hostIn, hostOut *os.File
		serve                              func(io.ReadCloser, io.WriteCloser)
	}
	var pipes []hostPipe
	connect := func(flag string, serve func(io.ReadCloser, io.WriteCloser)) error {
		childIn, hostOut, err := os.Pipe()
		if err != nil {
			return err
		}
		hostIn, childOut, err := os.Pipe()
		if err != nil {
			_ = childIn.Close()
			_ = hostOut.Close()
			return err
		}
		pipes = append(pipes, hostPipe{childIn, childOut, hostIn, hostOut, serve})
		return attachHostPipe(cmd, flag, childIn, childOut)
	}
	if host != nil {
		err = connect("mcp-host", func(in io.ReadCloser, out io.WriteCloser) { mcphost.Serve(in, out, host) })
	}
	if err == nil && browser != nil {
		err = connect("browser-host", func(in io.ReadCloser, out io.WriteCloser) { mcphost.ServeBrowser(in, out, browser) })
	}
	if err == nil {
		err = cmd.Start()
	}
	for _, pipe := range pipes {
		_ = pipe.childIn.Close()
		_ = pipe.childOut.Close()
		if err == nil {
			go pipe.serve(pipe.hostIn, pipe.hostOut)
		} else {
			_ = pipe.hostIn.Close()
			_ = pipe.hostOut.Close()
		}
	}
	if err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	c := &Client{cmd: cmd, input: input, pending: make(map[string]chan reply), done: make(chan struct{}), stopped: make(chan struct{}), writeGate: make(chan struct{}, 1)}
	c.writeGate <- struct{}{}
	c.eventWake = make(chan struct{}, 1)
	go c.dispatchEvents()
	go func() {
		err := c.read(output)
		if err != nil {
			_ = cmd.Process.Kill()
		}
		waitErr := cmd.Wait()
		if err == nil {
			err = waitErr
			var exited *exec.ExitError
			if errors.As(waitErr, &exited) {
				if storageErr := contracts.RuntimeStorageStartupError(exited.ExitCode()); storageErr != nil {
					err = storageErr
				}
			}
		}
		if err == nil {
			err = io.EOF
		}
		c.fail(err)
		close(c.done)
	}()
	return c, nil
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
	if err != nil && c.cmd != nil {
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

// Close requests EOF shutdown and bounds teardown if the child stops responding.
func (c *Client) Close() {
	if c.supervisor != nil {
		c.closeOnce.Do(func() {
			c.supervisor.cancel()
			c.supervisor.connection.Close()
			close(c.stopped)
			<-c.done
		})
		return
	}
	c.closeOnce.Do(func() {
		c.fail(errors.New("runtime client closed"))
		_ = c.input.Close()
		select {
		case <-c.done:
		case <-time.After(3 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
	})
}
