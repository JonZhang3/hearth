package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// memoryTransport is an app-server whose events the test writes directly.
type memoryTransport struct {
	events    chan Message
	done      chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	responses map[string]*RPCError
	closed    bool
}

func newMemoryTransport() *memoryTransport {
	return &memoryTransport{events: make(chan Message, 4096), done: make(chan struct{}), responses: map[string]*RPCError{}}
}
func (m *memoryTransport) Events() <-chan Message { return m.events }
func (m *memoryTransport) Done() <-chan struct{}  { return m.done }
func (m *memoryTransport) StartTurn(context.Context, TurnOptions) (TurnResult, error) {
	return TurnResult{}, nil
}
func (m *memoryTransport) InterruptTurn(context.Context, string, string) error { return nil }
func (m *memoryTransport) Respond(_ context.Context, id json.RawMessage, _ any, rpcError *RPCError) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.responses[string(id)] = rpcError
	return nil
}
func (m *memoryTransport) Close() {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()
		close(m.events)
		close(m.done)
	})
}
func (m *memoryTransport) response(id string) (*RPCError, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	answer, ok := m.responses[id]
	return answer, ok
}

func threadEvent(method, thread string, extra string) Message {
	return Message{Method: method, Params: json.RawMessage(fmt.Sprintf(`{"threadId":%q%s}`, thread, extra))}
}

func received(t *testing.T, s *Subscription, want int) []Message {
	t.Helper()
	var got []Message
	timeout := time.After(2 * time.Second)
	for len(got) < want {
		select {
		case m, ok := <-s.Events():
			if !ok {
				t.Fatalf("subscription for %s ended after %d events", s.root, len(got))
			}
			got = append(got, m)
		case <-timeout:
			t.Fatalf("subscription for %s received %d of %d events", s.root, len(got), want)
		}
	}
	return got
}

func quiet(t *testing.T, s *Subscription) {
	t.Helper()
	select {
	case m := <-s.Events():
		t.Fatalf("subscription for %s received another Chat's event %s %s", s.root, m.Method, m.Params)
	case <-time.After(100 * time.Millisecond):
	}
}

// Chats sharing an app-server must each see only their own thread's events
// and server requests, in order. A crossed event would write one Chat's turn,
// approval or tool call into another Chat.
func TestHostKeepsEachChatsEventsApart(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	a, err := host.Subscribe("chat-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := host.Subscribe("chat-b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Subscribe("chat-a"); err == nil {
		t.Fatal("a second Chat took over an owned thread")
	}
	for i := range 5 {
		transport.events <- threadEvent("item/agentMessage/delta", "chat-a", fmt.Sprintf(`,"n":%d`, i))
		transport.events <- threadEvent("item/agentMessage/delta", "chat-b", fmt.Sprintf(`,"n":%d`, i))
	}
	approval := threadEvent("item/commandExecution/requestApproval", "chat-b", "")
	approval.ID = json.RawMessage(`"approval-b"`)
	transport.events <- approval
	transport.events <- Message{Method: "account/rateLimits/updated", Params: json.RawMessage(`{}`)}
	for _, s := range []*Subscription{a, b} {
		events := received(t, s, 5)
		for i, m := range events {
			var params struct {
				ThreadID string `json:"threadId"`
				N        int    `json:"n"`
			}
			if json.Unmarshal(m.Params, &params) != nil || params.ThreadID != s.root || params.N != i {
				t.Fatalf("%s received %s out of order or from another Chat", s.root, m.Params)
			}
		}
	}
	if m := received(t, b, 1)[0]; string(m.ID) != `"approval-b"` {
		t.Fatalf("the approval reached the wrong Chat: %+v", m)
	}
	quiet(t, a)
	select {
	case m := <-host.Global():
		if m.Method != "account/rateLimits/updated" {
			t.Fatalf("unexpected global event %s", m.Method)
		}
	case <-time.After(time.Second):
		t.Fatal("an event without a thread was not delivered globally")
	}
}

// A Codex sub-agent works for the Chat that started it. Its events, including
// those that arrive before the parent announces it, belong to that Chat only.
func TestHostRoutesSubAgentsToTheirChat(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	parent, err := host.Subscribe("parent")
	if err != nil {
		t.Fatal(err)
	}
	other, err := host.Subscribe("other")
	if err != nil {
		t.Fatal(err)
	}
	transport.events <- threadEvent("thread/status/changed", "child", "")
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	call := threadEvent("item/tool/call", "child", `,"tool":"create_agent"`)
	call.ID = json.RawMessage(`"tool-call"`)
	transport.events <- call
	transport.events <- threadEvent("item/started", "child", `,"item":{"type":"collabAgentToolCall","receiverThreadIds":["grandchild"]}`)
	transport.events <- threadEvent("turn/completed", "grandchild", `,"turn":{"id":"t","status":"completed"}`)
	events := received(t, parent, 5)
	want := []string{"parent", "child", "child", "child", "grandchild"}
	for i, m := range events {
		if thread := messageThread(m); thread != want[i] {
			t.Fatalf("event %d belongs to %s, want %s", i, thread, want[i])
		}
	}
	if string(events[2].ID) != `"tool-call"` {
		t.Fatalf("the sub-agent's tool call did not reach its Chat: %+v", events[2])
	}
	quiet(t, other)
}

// A burst for one Chat must preserve its entire reply and completion without
// delaying another Chat on the same app-server.
func TestHostIsolatesAStalledChat(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	stalled, err := host.Subscribe("stalled")
	if err != nil {
		t.Fatal(err)
	}
	healthy, err := host.Subscribe("healthy")
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	defer healthy.Close()
	const fragments = 1500
	for i := range fragments {
		transport.events <- threadEvent("item/agentMessage/delta", "stalled", fmt.Sprintf(`,"index":%d`, i))
	}
	transport.events <- threadEvent("turn/completed", "stalled", `,"turn":{"id":"turn","status":"completed"}`)
	transport.events <- threadEvent("item/agentMessage/delta", "healthy", "")
	received(t, healthy, 1)
	for i, event := range received(t, stalled, fragments+1) {
		if i == fragments {
			if event.Method != "turn/completed" {
				t.Fatalf("completion lost after the burst: %s", event.Method)
			}
			break
		}
		want := threadEvent("item/agentMessage/delta", "stalled", fmt.Sprintf(`,"index":%d`, i))
		if event.Method != want.Method || string(event.Params) != string(want.Params) {
			t.Fatalf("reply fragment %d out of order: %+v", i, event)
		}
	}
	transport.mu.Lock()
	closed := transport.closed
	transport.mu.Unlock()
	if closed {
		t.Fatal("one stalled Chat closed the shared app-server")
	}
	session := NewHostSession(healthy)
	session.Close()
	if _, err := host.Subscribe("after"); err != nil {
		t.Fatalf("closing one Chat's session stopped the shared app-server: %v", err)
	}
}

// A server request for a thread no Chat owns must be answered once it is
// abandoned; otherwise the shared app-server would wait on it forever.
func TestHostAnswersRequestsNoChatOwns(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, 50*time.Millisecond)
	defer host.Close()
	request := threadEvent("item/tool/call", "unknown", "")
	request.ID = json.RawMessage(`"orphan"`)
	transport.events <- request
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if answer, ok := transport.response(`"orphan"`); ok {
			if answer == nil {
				t.Fatal("an orphaned request was accepted")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("an orphaned request was never answered")
}

// When a Chat's operation ends before its thread goes quiet, as a compaction
// can, the rest belongs to that operation. Handing a late turn/completed to
// the Chat's next Turn would report that Turn finished before it ran.
func TestHostNeverHandsAnOperationsEndToTheNextOne(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	compaction, err := host.Subscribe("chat")
	if err != nil {
		t.Fatal(err)
	}
	transport.events <- threadEvent("item/completed", "chat", `,"item":{"type":"contextCompaction"}`)
	received(t, compaction, 1)
	compaction.Close()
	transport.events <- threadEvent("turn/completed", "chat", `,"turn":{"id":"compaction","status":"completed"}`)
	// The router handles events in order; once this arrives, the late one has too.
	transport.events <- Message{Method: "account/rateLimits/updated", Params: json.RawMessage(`{}`)}
	select {
	case <-host.Global():
	case <-time.After(time.Second):
		t.Fatal("router stalled")
	}
	turn, err := host.Subscribe("chat")
	if err != nil {
		t.Fatal(err)
	}
	quiet(t, turn)
	transport.events <- threadEvent("turn/started", "chat", `,"turn":{"id":"next"}`)
	if m := received(t, turn, 1)[0]; m.Method != "turn/started" {
		t.Fatalf("the next Turn received %s", m.Method)
	}
}

// A Codex sub-agent outlives the Turn that started it, and the Chat's next
// Turn can ask it for more work. What it sends before the parent mentions it
// again still belongs to that Chat: dropping it would lose its output and
// refuse its approval requests.
func TestHostKeepsASubAgentWithItsChatAcrossTurns(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	first, err := host.Subscribe("parent")
	if err != nil {
		t.Fatal(err)
	}
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	received(t, first, 1)
	first.Close()
	next, err := host.Subscribe("parent")
	if err != nil {
		t.Fatal(err)
	}
	approval := threadEvent("item/commandExecution/requestApproval", "child", "")
	approval.ID = json.RawMessage(`"child-approval"`)
	transport.events <- approval
	if m := received(t, next, 1)[0]; string(m.ID) != `"child-approval"` {
		t.Fatalf("the sub-agent's request reached the next Turn as %+v", m)
	}
	if answer, answered := transport.response(`"child-approval"`); answered {
		t.Fatalf("the sub-agent's request was refused: %+v", answer)
	}
}

// Sustained output can exhaust one Chat's backlog budget, but it cannot
// keep allocating memory or end other subscriptions on the same Host.
func TestHostBoundsAnOverloadedChat(t *testing.T) {
	transport := newMemoryTransport()
	host := newHost(transport, time.Minute)
	defer host.Close()
	stalled, err := host.Subscribe("stalled")
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	healthy, err := host.Subscribe("healthy")
	if err != nil {
		t.Fatal(err)
	}
	defer healthy.Close()
	output := threadEvent("item/commandExecution/outputDelta", "stalled", `,"delta":"`+strings.Repeat("x", 1024*1024)+`"`)
	for range eventQueueMaxBytes/(1024*1024) + 2 {
		host.dispatch(output)
	}
	if !errors.Is(stalled.Err(), errEventQueueOverflow) {
		t.Fatalf("overloaded subscription did not report delivery failure: %v", stalled.Err())
	}
	host.dispatch(threadEvent("turn/completed", "healthy", `,"turn":{"id":"turn","status":"completed"}`))
	if event := received(t, healthy, 1)[0]; event.Method != "turn/completed" {
		t.Fatalf("healthy Chat lost its terminal event: %s", event.Method)
	}
	if _, err := stalled.StartTurn(t.Context(), TurnOptions{ThreadID: "stalled"}); !errors.Is(err, errEventQueueOverflow) {
		t.Fatalf("an overloaded subscription admitted another turn: %v", err)
	}
}
