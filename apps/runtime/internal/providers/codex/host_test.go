package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
	actions   []string
	closed    bool
}

func newMemoryTransport() *memoryTransport {
	return &memoryTransport{events: make(chan Message, 4096), done: make(chan struct{}), responses: map[string]*RPCError{}}
}
func (m *memoryTransport) Events() <-chan Message { return m.events }
func (m *memoryTransport) Done() <-chan struct{}  { return m.done }
func (m *memoryTransport) StartTurn(context.Context, TurnOptions) (TurnResult, error) {
	var result TurnResult
	result.Turn.ID = "turn"
	return result, nil
}
func (m *memoryTransport) InterruptTurn(_ context.Context, thread, turn string) error {
	m.record("interrupt " + thread + " " + turn)
	return nil
}
func (m *memoryTransport) EndBackgroundCommands(_ context.Context, thread string) error {
	m.record("clean " + thread)
	return nil
}
func (m *memoryTransport) record(action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, action)
}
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

func hostFixture(t *testing.T, pendingTTL time.Duration) (*memoryTransport, *Host) {
	t.Helper()
	transport := newMemoryTransport()
	host := newHost(transport, pendingTTL)
	t.Cleanup(host.Close)
	return transport, host
}

func subscribe(t *testing.T, host *Host, root string) *Subscription {
	t.Helper()
	s, err := host.Subscribe(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func threadEvent(method, thread string, extra string) Message {
	return Message{Method: method, Params: json.RawMessage(fmt.Sprintf(`{"threadId":%q%s}`, thread, extra))}
}

// requestEvent is a server request: a thread event that awaits an answer.
func requestEvent(method, thread, id, extra string) Message {
	m := threadEvent(method, thread, extra)
	m.ID = json.RawMessage(id)
	return m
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
	transport, host := hostFixture(t, time.Minute)
	a := subscribe(t, host, "chat-a")
	b := subscribe(t, host, "chat-b")
	if _, err := host.Subscribe("chat-a"); err == nil {
		t.Fatal("a second Chat took over an owned thread")
	}
	for i := range 5 {
		transport.events <- threadEvent("item/agentMessage/delta", "chat-a", fmt.Sprintf(`,"n":%d`, i))
		transport.events <- threadEvent("item/agentMessage/delta", "chat-b", fmt.Sprintf(`,"n":%d`, i))
	}
	transport.events <- requestEvent("item/commandExecution/requestApproval", "chat-b", `"approval-b"`, "")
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
	transport, host := hostFixture(t, time.Minute)
	parent := subscribe(t, host, "parent")
	other := subscribe(t, host, "other")
	transport.events <- threadEvent("thread/status/changed", "child", "")
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	transport.events <- requestEvent("item/tool/call", "child", `"tool-call"`, `,"tool":"create_agent"`)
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
	transport, host := hostFixture(t, time.Minute)
	stalled := subscribe(t, host, "stalled")
	healthy := subscribe(t, host, "healthy")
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
	transport, _ := hostFixture(t, 50*time.Millisecond)
	transport.events <- requestEvent("item/tool/call", "unknown", `"orphan"`, "")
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
	transport, host := hostFixture(t, time.Minute)
	compaction := subscribe(t, host, "chat")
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
	turn := subscribe(t, host, "chat")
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
	transport, host := hostFixture(t, time.Minute)
	first := subscribe(t, host, "parent")
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	received(t, first, 1)
	first.Close()
	next := subscribe(t, host, "parent")
	transport.events <- requestEvent("item/commandExecution/requestApproval", "child", `"child-approval"`, "")
	if m := received(t, next, 1)[0]; string(m.ID) != `"child-approval"` {
		t.Fatalf("the sub-agent's request reached the next Turn as %+v", m)
	}
	if answer, answered := transport.response(`"child-approval"`); answered {
		t.Fatalf("the sub-agent's request was refused: %+v", answer)
	}
}

// A sub-agent can finish between two Turns, when no operation receives events.
// Its result still belongs to the Chat and must reach the next Turn, however
// late that comes, whatever else the sub-agent wrote, and though the Chat
// compacted its context in between. What it asks must be answered in time.
func TestHostKeepsSubAgentResultsForTheNextTurn(t *testing.T) {
	transport, host := hostFixture(t, 50*time.Millisecond)
	first := subscribe(t, host, "parent")
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	transport.events <- threadEvent("turn/started", "child", `,"turn":{"id":"work"}`)
	received(t, first, 2)
	first.Close()
	for range eventQueueMaxEvents + 1 {
		transport.events <- threadEvent("item/agentMessage/delta", "child", `,"delta":"r"`)
	}
	for range eventQueueMaxEvents + 1 {
		transport.events <- threadEvent("item/completed", "child", `,"item":{"type":"commandExecution"}`)
	}
	transport.events <- requestEvent("item/tool/requestUserInput", "child", `"ask"`, "")
	transport.events <- threadEvent("item/completed", "child", `,"item":{"type":"agentMessage","text":"result"}`)
	transport.events <- threadEvent("turn/completed", "child", `,"turn":{"id":"work","status":"completed"}`)
	transport.events <- Message{Method: "account/rateLimits/updated", Params: json.RawMessage(`{}`)}
	<-host.Global()
	compaction, err := host.SubscribeAlone("parent")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	quiet(t, compaction)
	compaction.Close()
	if answer, _ := transport.response(`"ask"`); answer == nil {
		t.Fatal("the sub-agent waits for an answer no one can give")
	}
	turn := subscribe(t, host, "parent")
	for before := ""; ; {
		m := received(t, turn, 1)[0]
		if m.Method == "turn/completed" {
			if !strings.Contains(before, `"result"`) {
				t.Fatalf("the next Turn received %s before the end", before)
			}
			return
		}
		before = string(m.Params)
	}
}

// A sub-agent can ask for approval just as its Chat's Turn ends for another
// message. The next Turn must be able to answer, or the sub-agent waits forever
// and that Turn with it. What was answered already must not be asked again.
func TestSessionHandsOpenRequestsToTheNextTurn(t *testing.T) {
	transport, host := hostFixture(t, time.Minute)
	first := NewHostSession(subscribe(t, host, "parent"))
	defer first.Close()
	if _, err := first.Start(t.Context(), TurnOptions{}); err != nil {
		t.Fatal(err)
	}
	ask := func(id string) Message {
		return requestEvent("item/commandExecution/requestApproval", "child", id, `,"turnId":"work","itemId":"command"`)
	}
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	for _, id := range []string{`"answered"`, `"shown"`, `"unread"`} {
		transport.events <- ask(id)
	}
	for range 3 {
		<-first.Events()
	}
	for deadline := time.Now().Add(2 * time.Second); len(first.PendingApprovals()) < 3; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the sub-agent's requests are %+v", first.PendingApprovals())
		}
	}
	if _, err := first.DecideApproval(t.Context(), `"answered"`, "work", "accept"); err != nil {
		t.Fatal(err)
	}
	first.HandBack()
	first.Close()
	next := subscribe(t, host, "parent")
	if asked := received(t, next, 2); string(asked[0].ID) != `"shown"` || string(asked[1].ID) != `"unread"` {
		t.Fatalf("the next Turn is asked %+v", asked)
	}
	quiet(t, next)
	if _, answered := transport.response(`"shown"`); answered {
		t.Fatal("a request was refused as its Turn ended")
	}
}

// A sub-agent just started can begin its turn after its Chat was stopped. It
// must be ended too, or it goes on changing files that no one watches.
func TestHostStopsASubAgentThatStartsLate(t *testing.T) {
	transport, host := hostFixture(t, time.Minute)
	chat := subscribe(t, host, "parent")
	transport.events <- threadEvent("item/started", "parent", `,"item":{"type":"subAgentActivity","agentThreadId":"child"}`)
	received(t, chat, 1)
	if err := chat.StopAgents(t.Context()); err != nil {
		t.Fatal(err)
	}
	chat.Close()
	transport.events <- threadEvent("turn/started", "child", `,"turn":{"id":"late"}`)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		transport.mu.Lock()
		actions := slices.Clone(transport.actions)
		transport.mu.Unlock()
		if i := slices.Index(actions, "interrupt child late"); i >= 0 && slices.Contains(actions[i:], "clean child") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the late sub-agent was left running: %q", actions)
		}
	}
}
