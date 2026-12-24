// Package codex implements the Codex app-server JSONL transport.
package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/jsonlines"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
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
	diagnostics    *providers.OutputTail
	input          io.WriteCloser
	events         *eventQueue
	done           chan struct{}
	stopped        chan struct{}
	gate           chan struct{}
	mu             sync.Mutex
	pending        map[string]chan answer
	serverRequests map[string]bool
	starting       map[string]*turnStart // Unacknowledged turns by thread.
	stopGrace      time.Duration
	failure        error
	next           atomic.Uint64
	closeOnce      sync.Once
}

// DefaultFrameLimit bounds one app-server message.
const DefaultFrameLimit = 16 << 20

// ErrResponseTooLarge fails a request whose response exceeds the frame limit.
// The connection stays usable.
var ErrResponseTooLarge = errors.New("Codex response exceeds the message limit")

func Start(binary providers.Launch, cwd string, environment []string, overrides []string) (*Client, error) {
	return StartWithFrameLimit(binary, cwd, environment, overrides, DefaultFrameLimit)
}

// StartWithFrameLimit starts a Client that accepts messages up to frameLimit.
func StartWithFrameLimit(binary providers.Launch, cwd string, environment []string, overrides []string, frameLimit int) (*Client, error) {
	if !filepath.IsAbs(binary.Path) || !filepath.IsAbs(cwd) {
		return nil, errors.New("Codex executable and cwd must be absolute")
	}
	args := []string{"app-server"}
	for _, override := range append(HomeOverrides(environmentHome(environment)), overrides...) {
		args = append(args, "--config", override)
	}
	cmd := binary.Command(context.Background(), args...)
	cmd.Dir = cwd
	cmd.Env = environment
	diagnostics := &providers.OutputTail{}
	cmd.Stderr = diagnostics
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
	stop, err := startProcess(cmd)
	if err != nil {
		_ = input.Close()
		_ = output.Close()
		_ = writer.Close()
		return nil, err
	}
	_ = writer.Close()
	c := &Client{pid: cmd.Process.Pid, diagnostics: diagnostics, input: input, events: newEventQueue(), done: make(chan struct{}), stopped: make(chan struct{}), gate: make(chan struct{}, 1), pending: make(map[string]chan answer), serverRequests: make(map[string]bool), starting: make(map[string]*turnStart), stopGrace: turnStopGrace}
	c.gate <- struct{}{}
	cleanupDone := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		select {
		case <-c.stopped:
		case <-exited:
		}
		stop(exited)
		close(cleanupDone)
	}()
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer c.events.finish()
		defer func() { _ = output.Close() }()
		if err := c.read(output, frameLimit); err != nil {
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

// Diagnostics is the end of what the app-server wrote to stderr.
func (c *Client) Diagnostics() *providers.OutputTail { return c.diagnostics }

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

// Every Chat of an account shares this connection, so output that is not a
// message, such as a wrapper script's warning, costs only itself. A stream
// with nothing else in it still ends the connection.
const maxStrayFrames = 100

// maxServerRequests bounds the requests that can await an answer at once.
const maxServerRequests = 256

func (c *Client) read(input io.Reader, frameLimit int) error {
	reader := jsonlines.NewReader(input, frameLimit)
	stray := 0
	for {
		frame, err := reader.ReadFrame()
		if err == io.EOF {
			return nil
		}
		var oversized *jsonlines.FrameTooLargeError
		if errors.As(err, &oversized) {
			if frame, err = c.replaceOversized(oversized.Head); err != nil {
				return err
			}
			if frame == nil {
				stray = 0
				continue
			}
		} else if err != nil {
			return err
		} else if len(frame) == 0 {
			continue
		}
		var message Message
		if json.Unmarshal(frame, &message) != nil || !validEnvelope(message) {
			if stray++; stray > maxStrayFrames {
				return errors.New("Codex output is not app-server protocol")
			}
			if stray == 1 {
				log.Print("Skipped Codex app-server output that is not a message")
			}
			continue
		}
		stray = 0
		if message.Method == "" {
			c.answer(message.ID, answer{message: message})
			continue
		}
		c.observeTurn(message)
		if len(message.ID) > 0 {
			id := string(message.ID)
			c.mu.Lock()
			_, duplicate := c.serverRequests[id]
			full := len(c.serverRequests) >= maxServerRequests
			if !duplicate && !full {
				c.serverRequests[id] = true
			}
			c.mu.Unlock()
			if duplicate {
				return errors.New("duplicate Codex server request")
			}
			if full {
				c.reject(message.ID, "Too many requests await an answer")
				continue
			}
		} else if message.Method == "serverRequest/resolved" {
			// Codex settles a request itself, for example when its turn ends.
			var params struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(message.Params, &params) == nil {
				c.mu.Lock()
				delete(c.serverRequests, string(params.RequestID))
				c.mu.Unlock()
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
	}
}

// validEnvelope tells a request, a notification or a response from other JSON.
func validEnvelope(message Message) bool {
	if message.Method != "" {
		return len(message.ID) == 0 || validID(message.ID)
	}
	return validID(message.ID) && (message.Error != nil || len(message.Result) > 0)
}

func (c *Client) answer(id json.RawMessage, reply answer) {
	c.mu.Lock()
	ch := c.pending[string(id)]
	delete(c.pending, string(id))
	c.mu.Unlock()
	if ch != nil {
		ch <- reply
	}
}

// reject refuses a server request that no one will see.
func (c *Client) reject(id json.RawMessage, reason string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.write(ctx, Message{ID: id, Error: &RPCError{Code: -32000, Message: reason}})
	}()
}

// replaceOversized drops a message over the frame limit. Whoever waits for it,
// here or in Codex, gets an error instead. A turn's end must still reach its
// Chat, which would otherwise wait forever, so it returns a frame that fails the
// turn. Output that is not a message comes back as it is, and nil means the
// message is dealt with.
func (c *Client) replaceOversized(head []byte) ([]byte, error) {
	fields := frameHead(head)
	id, method := json.RawMessage(fields["id"]), ""
	_ = json.Unmarshal(fields["method"], &method)
	if !validID(id) {
		id = nil
	}
	switch {
	case method == "" && id == nil:
		return head, nil
	case method == "":
		c.answer(id, answer{err: ErrResponseTooLarge})
	case id != nil:
		c.reject(id, "Request exceeds the message limit")
	case method == "turn/completed":
		thread, turn := fields["params.threadId"], fields["params.turn.id"]
		if thread == nil || turn == nil {
			return nil, errors.New("Codex turn result exceeds the message limit")
		}
		return json.Marshal(map[string]any{"method": method, "params": map[string]any{"threadId": thread, "turn": map[string]any{
			"id": turn, "status": "failed", "error": map[string]string{"message": "Codex ended the turn with a result that exceeds the message limit"}}}})
	}
	log.Printf("Skipped an oversized Codex app-server message %s", method)
	return nil, nil
}

// frameHead reads the plain values in the beginning of a JSON object, keyed by
// their path, up to where it was cut off. Array contents are left out.
func frameHead(head []byte) map[string]json.RawMessage {
	fields := map[string]json.RawMessage{}
	decoder := json.NewDecoder(bytes.NewReader(head))
	decoder.UseNumber()
	var object func(prefix string) bool
	array := func() bool {
		for depth := 1; depth > 0; {
			token, err := decoder.Token()
			if err != nil {
				return false
			}
			switch token {
			case json.Delim('['), json.Delim('{'):
				depth++
			case json.Delim(']'), json.Delim('}'):
				depth--
			}
		}
		return true
	}
	object = func(prefix string) bool {
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return false
			}
			path := prefix + fmt.Sprint(key)
			value, err := decoder.Token()
			if err != nil {
				return false
			}
			switch value {
			case json.Delim('{'):
				if !object(path + ".") {
					return false
				}
			case json.Delim('['):
				if !array() {
					return false
				}
			default:
				fields[path], _ = json.Marshal(value)
			}
		}
		_, err := decoder.Token()
		return err == nil
	}
	if token, err := decoder.Token(); err == nil && token == json.Delim('{') {
		object("")
	}
	return fields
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
	return c.request(ctx, strconv.FormatUint(c.next.Add(1), 10), method, params, result)
}
func (c *Client) request(ctx context.Context, id, method string, params any, result any) error {
	payload, err := json.Marshal(params)
	if err != nil {
		return err
	}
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

// errRequestSettled reports a server request that no longer awaits an answer.
var errRequestSettled = errors.New("Codex server request is no longer owned")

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
		return errRequestSettled
	}
	if rpcError != nil {
		payload = nil
	}
	err = c.write(ctx, Message{ID: id, Result: payload, Error: rpcError})
	c.mu.Lock()
	if err == nil || c.failure != nil {
		delete(c.serverRequests, string(id))
	} else if _, unresolved := c.serverRequests[string(id)]; unresolved {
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
