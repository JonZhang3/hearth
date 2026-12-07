// Package codex implements the Codex app-server JSONL transport.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/jsonlines"
)

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("Codex RPC %d: %s", e.Code, e.Message) }

type Message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}
type answer struct {
	message Message
	err     error
}

// Client owns one app-server. Events include notifications and server requests;
// the event queue preserves their order independently of RPC replies.
// Production turns must wait for process-tree ownership and lifecycle integration.
type Client struct {
	pid            int
	input          io.WriteCloser
	events         *eventQueue
	done           chan struct{}
	stopped        chan struct{}
	gate           chan struct{}
	mu             sync.Mutex
	pending        map[string]chan answer
	serverRequests map[string]bool
	failure        error
	next           atomic.Uint64
	closeOnce      sync.Once
}

func Start(binary, cwd string, environment []string, overrides []string) (*Client, error) {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(cwd) {
		return nil, errors.New("Codex executable and cwd must be absolute")
	}
	args := []string{"app-server"}
	for _, override := range overrides {
		args = append(args, "--config", override)
	}
	cmd := exec.Command(binary, args...)
	configureProcess(cmd)
	cmd.Dir = cwd
	cmd.Env = environment
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Own the read descriptor independently of Cmd.Wait so transport EOF is
	// observable even if the server stays alive after closing its output.
	output, writer, err := os.Pipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		_ = writer.Close()
		return nil, err
	}
	_ = writer.Close()
	c := &Client{pid: cmd.Process.Pid, input: input, events: newEventQueue(), done: make(chan struct{}), stopped: make(chan struct{}), gate: make(chan struct{}, 1), pending: make(map[string]chan answer), serverRequests: make(map[string]bool)}
	c.gate <- struct{}{}
	cleanupDone := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		select {
		case <-c.stopped:
		case <-exited:
		}
		stopProcess(cmd)
		close(cleanupDone)
	}()
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer c.events.finish()
		defer func() { _ = output.Close() }()
		if err := c.read(output); err != nil {
			c.fail(err)
		} else {
			c.fail(io.EOF)
		}
	}()
	go func() {
		err := cmd.Wait()
		close(exited)
		<-readDone
		if err == nil {
			err = io.EOF
		}
		c.fail(err)
		<-cleanupDone
		close(c.done)
	}()
	return c, nil
}
func (c *Client) Events() <-chan Message { return c.events.events }
func (c *Client) Done() <-chan struct{}  { return c.done }

// Err reports why the Client's transport ended.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failure
}
func (c *Client) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return
	}
	c.failure = err
	close(c.stopped)
	_ = c.input.Close()
	for id, ch := range c.pending {
		ch <- answer{err: err}
		delete(c.pending, id)
	}
	clear(c.serverRequests)
}
func (c *Client) read(input io.Reader) error {
	reader := jsonlines.NewReader(input, 16*1024*1024)
	for {
		frame, err := reader.ReadFrame()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if len(frame) == 0 {
			continue
		}
		var message Message
		if err := json.Unmarshal(frame, &message); err != nil {
			return fmt.Errorf("invalid Codex frame: %w", err)
		}
		if message.Method != "" {
			if len(message.ID) > 0 {
				if !validID(message.ID) {
					return errors.New("invalid server request identity")
				}
				c.mu.Lock()
				_, duplicate := c.serverRequests[string(message.ID)]
				tooMany := len(c.serverRequests) >= 256
				c.serverRequests[string(message.ID)] = true
				c.mu.Unlock()
				if duplicate || tooMany {
					return errors.New("duplicate Codex server request")
				}
			}
			select {
			case <-c.stopped:
				return nil
			default:
			}
			if err := c.events.push(message); err != nil {
				return err
			}
			continue
		}
		if !validID(message.ID) || (message.Error == nil && len(message.Result) == 0) {
			return errors.New("invalid Codex response envelope")
		}
		c.mu.Lock()
		ch := c.pending[string(message.ID)]
		delete(c.pending, string(message.ID))
		c.mu.Unlock()
		if ch != nil {
			ch <- answer{message: message}
		}
	}
}
func validID(id json.RawMessage) bool {
	if len(id) == 0 || string(id) == "null" {
		return false
	}
	var number json.Number
	if json.Unmarshal(id, &number) == nil {
		_, err := strconv.ParseInt(number.String(), 10, 64)
		return err == nil
	}
	var text string
	return json.Unmarshal(id, &text) == nil
}
func (c *Client) write(ctx context.Context, message Message) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopped:
		return errors.New("Codex transport closed")
	case <-c.gate:
	}
	if err := ctx.Err(); err != nil {
		c.gate <- struct{}{}
		return err
	}
	result := make(chan error, 1)
	go func() { err := json.NewEncoder(c.input).Encode(message); c.gate <- struct{}{}; result <- err }()
	select {
	case err := <-result:
		if err != nil {
			c.fail(err)
		}
		return err
	case <-ctx.Done():
		c.fail(ctx.Err())
		return ctx.Err()
	case <-c.stopped:
		return errors.New("Codex transport closed")
	}
}
func (c *Client) Request(ctx context.Context, method string, params any, result any) error {
	payload, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := strconv.FormatUint(c.next.Add(1), 10)
	ch := make(chan answer, 1)
	c.mu.Lock()
	if c.failure != nil {
		err = c.failure
		c.mu.Unlock()
		return err
	}
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, id); c.mu.Unlock() }()
	if err := c.write(ctx, Message{ID: json.RawMessage(id), Method: method, Params: payload}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case reply := <-ch:
		if reply.err != nil {
			return reply.err
		}
		if reply.message.Error != nil {
			return reply.message.Error
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(reply.message.Result, result)
	}
}
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	payload, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(ctx, Message{Method: method, Params: payload})
}

// Respond accepts only an outstanding server request owned by this process.
func (c *Client) Respond(ctx context.Context, id json.RawMessage, result any, rpcError *RPCError) error {
	payload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	c.mu.Lock()
	owned := c.serverRequests[string(id)]
	if owned {
		c.serverRequests[string(id)] = false
	}
	c.mu.Unlock()
	if !owned {
		return errors.New("Codex server request is no longer owned")
	}
	if rpcError != nil {
		payload = nil
	}
	err = c.write(ctx, Message{ID: id, Result: payload, Error: rpcError})
	c.mu.Lock()
	if err == nil || c.failure != nil {
		delete(c.serverRequests, string(id))
	} else {
		c.serverRequests[string(id)] = true
	}
	c.mu.Unlock()
	return err
}
func (c *Client) Initialize(ctx context.Context) error {
	if err := c.Request(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "hearth", "title": "Hearth", "version": "1.0.0"}, "capabilities": map[string]any{"experimentalApi": true}}, nil); err != nil {
		return err
	}
	return c.Notify(ctx, "initialized", map[string]any{})
}

// PID identifies the locally owned App Server process.
func (c *Client) PID() int { return c.pid }

func (c *Client) Close() {
	c.closeOnce.Do(func() {
		c.events.discard()
		c.retire(errors.New("Codex client closed"))
	})
}

// retire stops a process with uncertain execution while preserving events
// already read from it. The owner can discard them when it closes the Client.
func (c *Client) retire(err error) {
	c.fail(err)
	<-c.done
}
