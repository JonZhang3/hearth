package codex

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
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
	EndBackgroundCommands(context.Context, string) error
	Respond(context.Context, json.RawMessage, any, *RPCError) error
	Close()
}

// Limits for events that arrive before any Chat owns their thread, such as a
// Codex sub-agent's first events racing the parent's announcement of it.
const (
	hostPendingThreads = 64
	hostPendingTTL     = 30 * time.Second
	// A sub-agent's results wait for its Chat's next Turn however long that
	// takes. Those of all sub-agents fit the queue of the Subscription that
	// receives them, with room left for what Codex sends meanwhile.
	hostBacklogEvents = eventQueueMaxEvents / 2
	hostBacklogBytes  = eventQueueMaxBytes / 2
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
	// turns holds the turn each thread is running.
	turns map[string]string
	// stopped Chat threads had their work ended. A sub-agent that begins a
	// turn after that, such as one just started, is interrupted too.
	stopped map[string]bool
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
	messages []pendingMessage
	since    time.Time
	bytes    int
	overflow bool
}

type pendingMessage struct {
	Message
	since time.Time
}

// passing tells whether a message loses its worth once time passes: text whose
// finished item repeats it.
func (message Message) passing() bool {
	return len(message.ID) == 0 && strings.HasSuffix(strings.ToLower(message.Method), "delta")
}

func (message Message) request() bool { return len(message.ID) > 0 && message.Method != "" }

// NewHost takes exclusive consumption of client's events.
func NewHost(client *Client) *Host {
	h := newHost(client, hostPendingTTL)
	h.client = client
	return h
}

func newHost(transport hostTransport, pendingTTL time.Duration) *Host {
	h := &Host{transport: transport, pendingTTL: pendingTTL, owners: map[string]*Subscription{}, pending: map[string]*pendingThread{}, released: map[string]bool{}, lineage: map[string]string{}, turns: map[string]string{}, stopped: map[string]bool{}, closing: map[string][]chan struct{}{},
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
	return h.subscribe(thread, false)
}

// SubscribeAlone is Subscribe for an operation that has no use for what the
// sub-agents report, such as a compaction. It stays for the Chat's next Turn.
func (h *Host) SubscribeAlone(thread string) (*Subscription, error) {
	return h.subscribe(thread, true)
}

func (h *Host) subscribe(thread string, alone bool) (*Subscription, error) {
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
	s := &Subscription{host: h, root: thread, alone: alone, events: newEventQueue(), done: make(chan struct{})}
	h.owners[thread] = s
	delete(h.released, thread)
	delete(h.stopped, thread)
	h.flushLocked(thread, s)
	// Sub-agents of an earlier Turn may have gone on without one.
	for child := range h.pending {
		if !alone && h.lineage[child] == thread && h.owners[child] == nil {
			h.adoptLocked(child, s)
		}
	}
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
	root := h.lineage[thread]
	h.trackLocked(thread, root, message)
	owner := h.owners[thread]
	if owner == nil && root != "" && h.owners[root] != nil && !h.owners[root].alone {
		// A sub-agent from an earlier Turn works for its Chat's current one.
		owner = h.owners[root]
		h.adoptLocked(thread, owner)
	}
	if owner == nil {
		// A sub-agent left working goes on for its Chat's next Turn.
		if h.released[thread] && (root == "" || h.stopped[root]) {
			h.refuse(message)
			return
		}
		if root != "" {
			h.holdAgentLocked(root, thread, pendingMessage{message, time.Now()})
			return
		}
		h.holdLocked(thread, message)
		return
	}
	h.acceptLocked(thread, owner, message)
}

// acceptLocked delivers a thread's message to its Chat. A sub-agent is
// announced on its parent's thread before its own events; it joins the
// parent's Chat, with whatever it already sent.
func (h *Host) acceptLocked(thread string, owner *Subscription, message Message) {
	h.deliverLocked(owner, message)
	for _, child := range announcedThreads(message) {
		if owner.ended || owner.alone {
			break
		}
		if child != thread && h.owners[child] == nil {
			if h.lineage[child] != owner.root {
				h.lineage[child] = owner.root
				h.rememberLocked(child)
			}
			h.adoptLocked(child, owner)
		}
	}
}

// adoptLocked gives a sub-agent's thread to its Chat's current operation.
func (h *Host) adoptLocked(child string, owner *Subscription) {
	h.owners[child] = owner
	delete(h.released, child)
	h.flushLocked(child, owner)
}

// trackLocked follows which turn a thread is running.
func (h *Host) trackLocked(thread, root string, message Message) {
	turn, running, ok := message.ThreadTurn()
	switch {
	case !ok:
	case running:
		h.turns[thread] = turn
		if h.stopped[root] {
			go h.endAgentTurn(thread, turn)
		}
	case turn == "" || h.turns[thread] == turn:
		delete(h.turns, thread)
	}
}

// endAgentTurn ends a turn a sub-agent began after its Chat was stopped.
func (h *Host) endAgentTurn(thread, turn string) {
	ctx, cancel := context.WithTimeout(context.Background(), turnStopGrace)
	defer cancel()
	err := h.transport.InterruptTurn(ctx, thread, turn)
	if err == nil {
		err = h.transport.EndBackgroundCommands(ctx, thread)
	}
	if err != nil {
		log.Printf("Codex sub-agent turn %s of a stopped Chat: %v", turn, err)
	}
}

// agentsLocked lists the sub-agent threads of a Chat's thread.
func (h *Host) agentsLocked(root string) []string {
	var agents []string
	for child, owner := range h.lineage {
		if owner == root {
			agents = append(agents, child)
		}
	}
	return agents
}

func (h *Host) agentTurns(root string) map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	turns := map[string]string{}
	for _, child := range h.agentsLocked(root) {
		if turn := h.turns[child]; turn != "" {
			turns[child] = turn
		}
	}
	return turns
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
			delete(h.stopped, oldest)
		}
	}
}

func (h *Host) holdLocked(thread string, message Message) {
	pending := h.pending[thread]
	if pending == nil {
		unclaimed := 0
		for id := range h.pending {
			if h.lineage[id] == "" {
				unclaimed++
			}
		}
		if unclaimed >= hostPendingThreads {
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
	pending.messages = append(pending.messages, pendingMessage{message, time.Now()})
	pending.bytes += size
	h.pendingBytes += size
}

// holdAgentLocked keeps what a sub-agent sends while its Chat has no Turn. The
// oldest of it gives way when there is too much: the end of its work tells the
// Chat most, and losing the rest must not end the Turn that reads it.
func (h *Host) holdAgentLocked(root, thread string, message pendingMessage) {
	for _, child := range announcedThreads(message.Message) {
		if child == thread || child == root || h.lineage[child] != "" {
			continue
		}
		h.lineage[child] = root
		h.rememberLocked(child)
		if pending := h.pending[child]; pending != nil && pending.overflow {
			h.dropLocked(child, func(int, pendingMessage) bool { return true })
		}
	}
	size := eventMessageBytes(message.Message)
	full := func() (largest string, full bool) {
		events, bytes, most := 0, 0, 0
		for id, pending := range h.pending {
			if h.lineage[id] == "" {
				continue
			}
			events, bytes = events+len(pending.messages), bytes+pending.bytes
			if pending.bytes > most {
				largest, most = id, pending.bytes
			}
		}
		return largest, events >= hostBacklogEvents || bytes+size > hostBacklogBytes
	}
	if _, over := full(); over {
		if message.passing() {
			return
		}
		for id := range h.pending {
			if h.lineage[id] != "" {
				h.dropLocked(id, func(_ int, held pendingMessage) bool { return held.passing() })
			}
		}
	}
	for largest, over := full(); over; largest, over = full() {
		if largest == "" {
			h.refuse(message.Message)
			return
		}
		oldest := len(h.pending[largest].messages)/4 + 1
		h.dropLocked(largest, func(i int, _ pendingMessage) bool { return i < oldest })
	}
	pending := h.pending[thread]
	if pending == nil {
		pending = &pendingThread{since: message.since}
		h.pending[thread] = pending
	}
	pending.messages = append(pending.messages, message)
	pending.bytes += size
	h.pendingBytes += size
}

// dropLocked removes the held messages of thread that match, refusing the
// requests among them.
func (h *Host) dropLocked(thread string, match func(int, pendingMessage) bool) {
	pending := h.pending[thread]
	kept := pending.messages[:0:0]
	for i, message := range pending.messages {
		if !match(i, message) {
			kept = append(kept, message)
			continue
		}
		size := eventMessageBytes(message.Message)
		pending.bytes -= size
		h.pendingBytes -= size
		h.refuse(message.Message)
	}
	if pending.messages = kept; len(kept) == 0 {
		delete(h.pending, thread)
	}
}

// handBack returns messages of root's sub-agents that its Turn ended without
// settling, ahead of what they sent since, for the Chat's next Turn.
func (h *Host) handBack(root string, messages []Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	later := map[string][]pendingMessage{}
	now := time.Now()
	for _, message := range messages {
		thread := messageThread(message)
		if h.lineage[thread] != root || h.owners[thread] != nil {
			h.refuse(message)
			continue
		}
		if _, moved := later[thread]; !moved {
			later[thread] = nil
			if pending := h.pending[thread]; pending != nil {
				later[thread] = pending.messages
				h.pendingBytes -= pending.bytes
				delete(h.pending, thread)
			}
		}
		h.holdAgentLocked(root, thread, pendingMessage{message, now})
	}
	for thread, messages := range later {
		for _, message := range messages {
			h.holdAgentLocked(root, thread, message)
		}
	}
}

func (h *Host) flushLocked(thread string, owner *Subscription) {
	pending := h.pending[thread]
	delete(h.pending, thread)
	if pending == nil {
		return
	}
	h.pendingBytes -= pending.bytes
	for _, message := range pending.messages {
		h.acceptLocked(thread, owner, message.Message)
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
// answered, so the app-server does not wait on it forever. What a sub-agent of
// a Chat finished stays for the Chat's next Turn.
func (h *Host) expire(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for thread, pending := range h.pending {
		if now.Sub(pending.since) < h.pendingTTL {
			continue
		}
		agent := h.lineage[thread] != ""
		h.dropLocked(thread, func(_ int, message pendingMessage) bool {
			return !agent || (message.request() || message.passing()) && now.Sub(message.since) >= h.pendingTTL
		})
	}
}

func (h *Host) refuse(message Message) {
	if !message.request() {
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
	clear(h.turns)
	clear(h.stopped)
	h.remembered = nil
	h.global.finish()
	close(h.done)
}

// Subscription is one Chat's view of a shared app-server. It carries the
// Chat's thread and its sub-agents, and implements a Session's transport.
type Subscription struct {
	host   *Host
	root   string
	alone  bool // The sub-agents' events are not part of it.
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

// AgentTurns lists the sub-agents of this Chat that are working, with the turn
// each is running.
func (s *Subscription) AgentTurns() map[string]string { return s.host.agentTurns(s.root) }

// Working tells whether sub-agents of a Chat's thread are running a turn.
func (h *Host) Working(thread string) bool { return len(h.agentTurns(thread)) > 0 }

// StopAgents ends what the Chat's own turn leaves behind when it is
// interrupted: the turns of its sub-agents, and the commands it and they run in
// the background. It returns ErrTurnNotStopped unless Codex confirms the end.
func (s *Subscription) StopAgents(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, turnStopGrace)
	defer cancel()
	h := s.host
	h.mu.Lock()
	h.stopped[s.root] = true
	h.rememberLocked(s.root)
	threads := append(h.agentsLocked(s.root), s.root)
	h.mu.Unlock()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	interrupted := map[string]bool{}
	for {
		turns := h.agentTurns(s.root)
		if len(turns) == 0 {
			break
		}
		for thread, turn := range turns {
			if !interrupted[turn] {
				interrupted[turn] = h.transport.InterruptTurn(ctx, thread, turn) == nil
			}
		}
		select {
		case <-h.done:
			return nil // Everything ended with the app-server.
		case <-ctx.Done():
			return ErrTurnNotStopped
		case <-tick.C:
		}
	}
	for _, thread := range threads {
		var rejected *RPCError
		// A refusal comes from a thread that is no longer loaded, or a Codex
		// that cannot end its background commands.
		if err := h.transport.EndBackgroundCommands(ctx, thread); err != nil && !errors.As(err, &rejected) {
			select {
			case <-h.done:
				return nil
			default:
			}
			log.Printf("Codex background commands of thread %s: %v", thread, err)
			return ErrTurnNotStopped
		}
	}
	return nil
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

// ThreadTurn tells whether a message begins or ends a turn of its thread. A
// thread that closes or fails ends whichever turn it ran, and names none.
func (message Message) ThreadTurn() (turn string, running, ok bool) {
	switch message.Method {
	case "turn/started", "turn/completed", "thread/status/changed":
	case "thread/closed":
		return "", false, true
	default:
		return "", false, false
	}
	var params struct {
		Turn   struct{ ID string }
		Status struct{ Type string }
	}
	if json.Unmarshal(message.Params, &params) != nil {
		return "", false, false
	}
	if message.Method == "thread/status/changed" {
		return "", false, params.Status.Type == "notLoaded" || params.Status.Type == "systemError"
	}
	return params.Turn.ID, message.Method == "turn/started", params.Turn.ID != ""
}

// Thread is the thread the message belongs to, or empty for none.
func (message Message) Thread() string { return messageThread(message) }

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
