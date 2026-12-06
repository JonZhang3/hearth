package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

// hostTransport is the one app-server a Host serves Chats from. *Client
// implements it; tests substitute an in-memory transport.
type hostTransport interface {
	Events() <-chan Message
	Done() <-chan struct{}
	StartTurn(context.Context, TurnOptions) (TurnResult, error)
	InterruptTurn(context.Context, string, string) error
	Respond(context.Context, json.RawMessage, any, *RPCError) error
	Close()
}

// Limits for events that arrive before any Chat owns their thread, such as a
// Codex sub-agent's first events racing the parent's announcement of it.
const (
	hostPendingThreads = 64
	hostPendingTTL     = 30 * time.Second
	// hostRememberedThreads bounds the threads whose release or sub-agent
	// lineage a long-running app-server keeps.
	hostRememberedThreads = 1024
)

// Host shares one Codex app-server among many Chats. A single reader routes
// each event and server request by its threadId to the Subscription that owns
// the thread, so one Chat never observes another Chat's turns, approvals or
// tool calls. A Codex sub-agent thread belongs to the Chat whose thread
// announced it. Events without a thread, such as rate limits, go to Global.
type Host struct {
	client     *Client
	transport  hostTransport
	pendingTTL time.Duration

	mu           sync.Mutex
	owners       map[string]*Subscription
	pending      map[string]*pendingThread
	pendingBytes int
	// released threads had an owner that left. What they send until the
	// next owner arrives finishes the last owner's work, such as the end of
	// a compaction, and must not reach the next one as its own.
	released map[string]bool
	// lineage maps each sub-agent thread to the Chat thread that announced
	// it, so a sub-agent that works again in a later Turn reaches that
	// Chat before the parent announces it anew.
	lineage map[string]string
	// remembered orders the threads in released and lineage, oldest first,
	// so they hold at most hostRememberedThreads.
	remembered []string
	// closing holds the waiters for threads expected to report thread/closed.
	closing map[string][]chan struct{}
	global  *eventQueue
	done    chan struct{}
	closed  bool
}

type pendingThread struct {
	messages []Message
	since    time.Time
	bytes    int
	overflow bool
}

// NewHost takes exclusive consumption of client's events.
func NewHost(client *Client) *Host {
	h := newHost(client, hostPendingTTL)
	h.client = client
	return h
}

func newHost(transport hostTransport, pendingTTL time.Duration) *Host {
	h := &Host{transport: transport, pendingTTL: pendingTTL, owners: map[string]*Subscription{}, pending: map[string]*pendingThread{}, released: map[string]bool{}, lineage: map[string]string{}, closing: map[string][]chan struct{}{},
		global: newEventQueue(), done: make(chan struct{})}
	go h.route()
	return h
}

// Client is the app-server for requests that are not a Chat's turn, such as
// starting, resuming or forking threads.
func (h *Host) Client() *Client { return h.client }

// Global delivers events that belong to no thread without delaying any Chat.
func (h *Host) Global() <-chan Message { return h.global.events }

// Done closes when the app-server is gone; every Subscription has ended.
func (h *Host) Done() <-chan struct{} { return h.done }

// Close stops the app-server and with it every Chat it serves.
func (h *Host) Close() {
	h.global.discard()
	h.transport.Close()
}

// Subscribe makes thread, and the sub-agent threads it announces, owned by
// the returned Subscription. Events that arrived before are delivered first.
func (h *Host) Subscribe(thread string) (*Subscription, error) {
	if thread == "" {
		return nil, errors.New("Provider thread identity required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.New("Codex app-server is closed")
	}
	if h.owners[thread] != nil {
		return nil, errors.New("Codex thread already belongs to a Chat")
	}
	s := &Subscription{host: h, root: thread, events: newEventQueue(), done: make(chan struct{})}
	h.owners[thread] = s
	delete(h.released, thread)
	h.flushLocked(thread, s)
	return s, nil
}

// AwaitClosed returns a channel that closes once the app-server reports
// thread/closed for thread, as after the last client unsubscribes from it.
// Call it before the request that closes the thread; stop forgets the wait.
func (h *Host) AwaitClosed(thread string) (closed <-chan struct{}, stop func()) {
	waiter := make(chan struct{})
	h.mu.Lock()
	h.closing[thread] = append(h.closing[thread], waiter)
	h.mu.Unlock()
	return waiter, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.closing[thread] = slices.DeleteFunc(h.closing[thread], func(w chan struct{}) bool { return w == waiter })
		if len(h.closing[thread]) == 0 {
			delete(h.closing, thread)
		}
	}
}

// Owned reports whether a Chat's operation currently receives the thread's
// events, as a running Turn does.
func (h *Host) Owned(thread string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.owners[thread] != nil
}

func (h *Host) route() {
	sweep := time.NewTicker(max(h.pendingTTL/4, 10*time.Millisecond))
	defer sweep.Stop()
	events := h.transport.Events()
	for {
		select {
		case message, ok := <-events:
			if !ok {
				h.shutdown()
				return
			}
			h.dispatch(message)
		case <-sweep.C:
			h.expire(time.Now())
		}
	}
}

func (h *Host) dispatch(message Message) {
	thread := messageThread(message)
	if thread == "" {
		if err := h.global.push(message); err != nil {
			h.refuse(message)
		}
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if message.Method == "thread/closed" {
		for _, waiter := range h.closing[thread] {
			close(waiter)
		}
		delete(h.closing, thread)
	}
	owner := h.owners[thread]
	if owner == nil {
		// A sub-agent from an earlier Turn works for its Chat's current one.
		if root := h.lineage[thread]; root != "" && h.owners[root] != nil {
			owner = h.owners[root]
			h.owners[thread] = owner
			delete(h.released, thread)
		}
	}
	if owner == nil && h.released[thread] {
		h.refuse(message)
		return
	}
	if owner == nil {
		h.holdLocked(thread, message)
		return
	}
	h.deliverLocked(owner, message)
	// A sub-agent is announced on its parent's thread before its own events;
	// it joins the parent's Chat, with whatever it already sent.
	for _, child := range announcedThreads(message) {
		if owner.ended {
			break
		}
		if child != thread && h.owners[child] == nil {
			h.owners[child] = owner
			delete(h.released, child)
			if h.lineage[child] != owner.root {
				h.lineage[child] = owner.root
				h.rememberLocked(child)
			}
			h.flushLocked(child, owner)
		}
	}
}

// rememberLocked records that thread has release or lineage state, and forgets
// the oldest such thread beyond hostRememberedThreads. A thread forgotten
// this way is held until a Chat claims it, as a thread never seen would be.
func (h *Host) rememberLocked(thread string) {
	h.remembered = append(h.remembered, thread)
	for len(h.remembered) > hostRememberedThreads {
		oldest := h.remembered[0]
		h.remembered = h.remembered[1:]
		if !slices.Contains(h.remembered, oldest) {
			delete(h.released, oldest)
			delete(h.lineage, oldest)
		}
	}
}

func (h *Host) holdLocked(thread string, message Message) {
	pending := h.pending[thread]
	if pending == nil {
		if len(h.pending) >= hostPendingThreads {
			h.refuse(message)
			return
		}
		pending = &pendingThread{since: time.Now()}
		h.pending[thread] = pending
	}
	size := eventMessageBytes(message)
	if pending.overflow || len(pending.messages) >= eventQueueMaxEvents || h.pendingBytes+size > eventQueueMaxBytes {
		pending.overflow = true
		h.refuse(message)
		return
	}
	pending.messages = append(pending.messages, message)
	pending.bytes += size
	h.pendingBytes += size
}

func (h *Host) flushLocked(thread string, owner *Subscription) {
	pending := h.pending[thread]
	delete(h.pending, thread)
	if pending == nil {
		return
	}
	h.pendingBytes -= pending.bytes
	for _, message := range pending.messages {
		h.deliverLocked(owner, message)
	}
	if pending.overflow {
		h.endLocked(owner, errEventQueueOverflow)
	}
}

// A slow Chat never blocks the shared reader or the other subscriptions.
func (h *Host) deliverLocked(owner *Subscription, message Message) {
	if owner.ended {
		h.refuse(message)
		return
	}
	if err := owner.events.push(message); err != nil {
		h.endLocked(owner, err)
		h.refuse(message)
	}
}

// expire drops events no Chat claimed in time. A server request among them is
// answered, so the app-server does not wait on it forever.
func (h *Host) expire(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for thread, pending := range h.pending {
		if now.Sub(pending.since) < h.pendingTTL {
			continue
		}
		delete(h.pending, thread)
		h.pendingBytes -= pending.bytes
		for _, message := range pending.messages {
			h.refuse(message)
		}
	}
}

func (h *Host) refuse(message Message) {
	if len(message.ID) == 0 || message.Method == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.transport.Respond(ctx, message.ID, nil, &RPCError{Code: -32000, Message: "No Hearth Chat owns this Codex thread"})
	}()
}

func (h *Host) unsubscribe(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.endLocked(s, errors.New("Codex session closed"))
}

func (h *Host) endLocked(s *Subscription, err error) {
	if s.ended {
		return
	}
	s.ended, s.err = true, err
	for thread, owner := range h.owners {
		if owner == s {
			delete(h.owners, thread)
			h.released[thread] = true
			h.rememberLocked(thread)
		}
	}
	s.events.finish()
	close(s.done)
}

func (h *Host) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	err := eventTransportError(h.transport)
	for _, owner := range h.owners {
		h.endLocked(owner, err)
	}
	clear(h.pending)
	h.pendingBytes = 0
	clear(h.released)
	clear(h.lineage)
	h.remembered = nil
	h.global.finish()
	close(h.done)
}

// Subscription is one Chat's view of a shared app-server. It carries the
// Chat's thread and its sub-agents, and implements a Session's transport.
type Subscription struct {
	host   *Host
	root   string
	events *eventQueue
	done   chan struct{}
	ended  bool // Protected by host.mu.
	err    error
}

func (s *Subscription) ThreadID() string       { return s.root }
func (s *Subscription) Events() <-chan Message { return s.events.events }
func (s *Subscription) Done() <-chan struct{}  { return s.done }

// Err reports the reason the subscription stopped receiving events.
func (s *Subscription) Err() error {
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	return s.err
}
func (s *Subscription) StartTurn(ctx context.Context, options TurnOptions) (TurnResult, error) {
	if options.ThreadID != s.root {
		return TurnResult{}, errors.New("turn belongs to another Chat")
	}
	if err := s.Err(); err != nil {
		return TurnResult{}, err
	}
	return s.host.transport.StartTurn(ctx, options)
}
func (s *Subscription) InterruptTurn(ctx context.Context, thread, turn string) error {
	if thread != s.root {
		return errors.New("turn belongs to another Chat")
	}
	return s.host.transport.InterruptTurn(ctx, thread, turn)
}
func (s *Subscription) Respond(ctx context.Context, id json.RawMessage, result any, rpcError *RPCError) error {
	return s.host.transport.Respond(ctx, id, result, rpcError)
}

// Drain stops routing to this subscription and lets its consumer read the
// messages already accepted, including any terminal event.
func (s *Subscription) Drain() { s.host.unsubscribe(s) }

// Close ends this Chat's subscription and releases messages no consumer needs.
func (s *Subscription) Close() {
	s.Drain()
	s.events.discard()
}

// NewHostSession runs a Chat's turns on a shared app-server.
func NewHostSession(s *Subscription) *Session { return startSession(s, s.root, true) }

// messageThread is the thread an event or server request belongs to.
func messageThread(message Message) string {
	var params struct {
		ThreadID string `json:"threadId"`
		Thread   struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if len(message.Params) == 0 || json.Unmarshal(message.Params, &params) != nil {
		return ""
	}
	if params.ThreadID != "" {
		return params.ThreadID
	}
	if message.Method == "thread/started" {
		return params.Thread.ID
	}
	return ""
}

// announcedThreads lists the sub-agent threads an item introduces.
func announcedThreads(message Message) []string {
	var params struct {
		Item struct {
			Type              string   `json:"type"`
			AgentThreadID     string   `json:"agentThreadId"`
			ReceiverThreadIDs []string `json:"receiverThreadIds"`
		} `json:"item"`
	}
	if len(message.Params) == 0 || json.Unmarshal(message.Params, &params) != nil {
		return nil
	}
	if params.Item.Type != "subAgentActivity" && params.Item.Type != "collabAgentToolCall" {
		return nil
	}
	threads := params.Item.ReceiverThreadIDs
	if params.Item.AgentThreadID != "" {
		threads = append(threads, params.Item.AgentThreadID)
	}
	return threads
}
