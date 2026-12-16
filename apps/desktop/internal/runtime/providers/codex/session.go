package codex

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Session owns one app-server event stream and one root thread. Runtime must
// consume Events and durably project them before publishing UI completion.
// Child-thread events are retained for the Sub Agent adapter, not root completion.
type Session struct {
	userInputs map[string]*pendingUserInput
	approvals  map[string]*pendingApproval
	client     sessionTransport
	threadID   string
	// subAgents is set when the transport carries the root thread's Codex
	// sub-agents too, as a shared app-server's Subscription does. Their
	// approvals and questions are then this Session's to answer.
	subAgents bool
	mu        sync.Mutex
	active    *submission
	turn      string // The last turn Codex acknowledged.
	stopped   bool   // Stop was called since.
	failure   error
	events    *eventQueue
	done      chan struct{}
}

type sessionTransport interface {
	Events() <-chan Message
	Done() <-chan struct{}
	StartTurn(context.Context, TurnOptions) (TurnResult, error)
	InterruptTurn(context.Context, string, string) error
	Respond(context.Context, json.RawMessage, any, *RPCError) error
	Close()
}

type stopOperation struct {
	done chan struct{}
	err  error
}

type submission struct {
	id             string
	cancel         context.CancelFunc
	started        chan struct{}
	earlyCompleted map[string]bool
	terminal       bool
	startErr       error // Why Start failed.
	stopping       bool
	stop           *stopOperation
}

func newSession(client sessionTransport, threadID string) *Session {
	return startSession(client, threadID, false)
}

func startSession(client sessionTransport, threadID string, subAgents bool) *Session {
	s := &Session{client: client, threadID: threadID, subAgents: subAgents, events: newEventQueue(), done: make(chan struct{})}
	go s.pump()
	return s
}

// ThreadID identifies the provider thread that owns this live session.
func (s *Session) ThreadID() string { return s.threadID }

func (s *Session) Events() <-chan Message { return s.events.events }
func (s *Session) Done() <-chan struct{}  { return s.done }
func (s *Session) Err() error             { s.mu.Lock(); defer s.mu.Unlock(); return s.failure }

func terminalStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "interrupted"
}

func (s *Session) pump() {
	defer close(s.done)
	defer s.events.finish()
	for message := range s.client.Events() {
		if len(message.ID) > 0 && message.Method != "" {
			switch message.Method {
			case "item/tool/call", "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "mcpServer/elicitation/request", "item/tool/requestUserInput":
			default:
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := s.client.Respond(ctx, message.ID, nil, &RPCError{Code: -32601, Message: "Unsupported Hearth request: " + message.Method})
				cancel()
				// Codex can settle a request, as when its turn ends, before
				// the refusal is sent.
				if err != nil && !errors.Is(err, errRequestSettled) {
					s.fail(err)
					s.client.Close()
					return
				}
				continue
			}
		}
		if err := s.observe(message); err != nil {
			s.fail(err)
			s.client.Close()
			return
		}
		if err := s.events.push(message); err != nil {
			if err != errEventQueueClosed {
				s.fail(err)
				if subscription, ok := s.client.(*Subscription); ok {
					// Stop intake and decline requests this Session never
					// forwarded, so the shared Host can keep serving Chats.
					subscription.Drain()
					subscription.host.refuse(message)
					for unread := range subscription.Events() {
						subscription.host.refuse(unread)
					}
				} else {
					s.client.Close()
				}
			}
			return
		}
	}
	s.fail(eventTransportError(s.client))
}

func eventTransportError(transport any) error {
	if source, ok := transport.(interface{ Err() error }); ok {
		if err := source.Err(); err != nil {
			return err
		}
	}
	return errors.New("Codex session transport closed")
}
func (s *Session) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure == nil {
		s.failure = err
	}
	if s.active != nil {
		s.active.cancel()
	}
}
func (s *Session) observe(message Message) error {
	if err := s.observeRequests(message); err != nil {
		// Only the root thread's requests are this Session's protocol to
		// enforce. A sub-agent's malformed request stays unanswered instead
		// of ending the Chat's Turn.
		if thread := messageThread(message); thread != "" && thread != s.threadID {
			return nil
		}
		return err
	}
	if message.Method != "turn/completed" {
		return nil
	}
	var params struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	if params.ThreadID != s.threadID {
		return nil
	}
	if params.Turn.ID == "" || !terminalStatus(params.Turn.Status) {
		return errors.New("invalid Codex turn completion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.active
	if active == nil {
		return nil
	}
	switch active.id {
	case "":
		if len(active.earlyCompleted) >= 256 {
			return errors.New("too many uncorrelated Codex completions")
		}
		active.earlyCompleted[params.Turn.ID] = true
	case params.Turn.ID:
		active.terminal = true
		if !active.stopping {
			s.active = nil
		}
	}
	return nil
}

// Start rejects overlap. A terminal notification can precede the RPC reply; it
// only releases this submission after the returned turn identity matches it.
func (s *Session) Start(ctx context.Context, options TurnOptions) (TurnResult, error) {
	s.mu.Lock()
	if s.failure != nil {
		err := s.failure
		s.mu.Unlock()
		return TurnResult{}, err
	}
	if options.ThreadID != "" && options.ThreadID != s.threadID {
		s.mu.Unlock()
		return TurnResult{}, errors.New("turn belongs to another session")
	}
	if s.active != nil {
		s.mu.Unlock()
		return TurnResult{}, errors.New("Codex session already has an active submission")
	}
	ctx, cancel := context.WithCancel(ctx)
	active := &submission{cancel: cancel, started: make(chan struct{}), earlyCompleted: make(map[string]bool)}
	s.active, s.turn, s.stopped = active, "", false
	s.mu.Unlock()
	defer cancel()
	options.ThreadID = s.threadID
	result, err := s.client.StartTurn(ctx, options)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		select {
		case <-s.client.Done():
			if s.failure == nil {
				s.failure = err
			}
		default:
		}
		if !active.stopping {
			s.active = nil
		}
		active.terminal, active.startErr = true, err
	} else {
		active.id, s.turn = result.Turn.ID, result.Turn.ID
		active.terminal = active.earlyCompleted[active.id] || terminalStatus(result.Turn.Status)
		if active.terminal && !active.stopping {
			s.active = nil
		}
	}
	clear(active.earlyCompleted)
	close(active.started)
	return result, err
}

// Stop cannot race a new submission into the old stop operation. Before an
// acknowledgement it cancels Start, which ends whatever Codex started; after
// acknowledgement it interrupts the exact turn and retains the active slot until completion.
// It then ends the sub-agents and background commands that Codex leaves running.
func (s *Session) Stop(ctx context.Context) error {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	if err := s.stopTurn(ctx); err != nil {
		return err
	}
	transport, ok := s.client.(interface{ StopAgents(context.Context) error })
	if !ok {
		return nil
	}
	err := transport.StopAgents(ctx)
	if err != nil {
		s.fail(err)
		s.client.Close()
	}
	return err
}

func (s *Session) stopTurn(ctx context.Context) error {
	s.mu.Lock()
	active := s.active
	if active == nil {
		s.mu.Unlock()
		return nil
	}
	if active.stopping {
		operation := active.stop
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-operation.done:
			return operation.err
		}
	}
	active.stopping = true
	operation := &stopOperation{done: make(chan struct{})}
	active.stop = operation
	id := active.id
	if id == "" {
		active.cancel()
	}
	s.mu.Unlock()
	var err error
	if id == "" {
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-active.started:
			// The response may have won the race with cancellation inside
			// Client.Request. In that case Start succeeded and still needs an
			// exact interrupt; canceling its context alone has no effect now.
			s.mu.Lock()
			if !active.terminal {
				id = active.id
			}
			if errors.Is(active.startErr, ErrTurnNotStopped) {
				err = active.startErr
			}
			s.mu.Unlock()
		}
	}
	if err == nil && id != "" {
		stop, cancel := context.WithTimeout(ctx, turnStopGrace)
		err = interruptStarted(stop, s.client.InterruptTurn, s.threadID, id, func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return active.terminal
		})
		cancel()
	}
	if err != nil {
		s.fail(err)
		s.client.Close()
	}
	s.mu.Lock()
	active.stopping = false
	operation.err = err
	if active.terminal && s.active == active {
		s.active = nil
	}
	close(operation.done)
	s.mu.Unlock()
	return err
}

// HandBack ends a Session whose sub-agents go on. What they asked without an
// answer, and what Events did not deliver yet, waits for the Chat's next Turn.
func (s *Session) HandBack() {
	subscription, ok := s.client.(*Subscription)
	if !ok {
		return
	}
	subscription.Drain()
	var unread, asked []Message
	seen := map[string]bool{}
	for message := range s.Events() {
		if message.Thread() != s.threadID {
			unread = append(unread, message)
			if message.request() {
				seen[string(message.ID)] = true
			}
		}
	}
	s.mu.Lock()
	for id, pending := range s.approvals {
		if !pending.resolved && pending.response == nil && pending.request.ThreadID != s.threadID && !seen[id] {
			pending.resolved = true
			asked = append(asked, pending.message)
		}
	}
	for id, pending := range s.userInputs {
		if !pending.resolved && pending.response == nil && pending.request.ThreadID != s.threadID && !seen[id] {
			pending.resolved = true
			asked = append(asked, pending.message)
		}
	}
	s.mu.Unlock()
	subscription.host.handBack(s.threadID, append(asked, unread...))
}

func (s *Session) Close() {
	s.events.discard()
	s.fail(errors.New("Codex session closed"))
	s.client.Close()
	<-s.done
}

// AnswerToolCall replies to an item/tool/call request for a DynamicTool.
// A failed tool reports its error to the model as unsuccessful output.
func (s *Session) AnswerToolCall(ctx context.Context, id json.RawMessage, text string, success bool) error {
	return s.client.Respond(ctx, id, map[string]any{"contentItems": []map[string]string{{"type": "inputText", "text": text}}, "success": success}, nil)
}

func (s *Session) observeRequests(message Message) error {
	if err := s.observeRequestResolved(message); err != nil {
		return err
	}
	if err := s.observeUserInput(message); err != nil {
		return err
	}
	return s.observeApproval(message)
}

// answers reports whether a server request from thread is this Session's to
// answer: one from its root thread, or from a sub-agent its transport carries.
func (s *Session) answers(thread string) bool {
	return thread == s.threadID || s.subAgents && thread != ""
}

// actionableLocked reports whether a request may be answered now. A root
// request belongs to the active root Turn; a sub-agent's requests come from
// its own turns, which can outlast it.
func (s *Session) actionableLocked(thread, turn string) bool {
	if s.failure != nil || s.stopped || s.turn == "" {
		return false
	}
	return thread != s.threadID || s.active != nil && !s.active.terminal && turn == s.turn
}
