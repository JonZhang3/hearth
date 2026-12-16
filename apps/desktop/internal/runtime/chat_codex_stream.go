package runtime

import (
	"context"
	"encoding/json"
	"log"
	"maps"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
)

const (
	codexContentFlushInterval = 80 * time.Millisecond
	codexContentBatchSize     = 2048
	// Each update of a command's output stores and publishes all of it so far,
	// so a command that prints constantly updates less often, in larger parts.
	codexOutputFlushInterval = 200 * time.Millisecond
	codexOutputBatchSize     = 64 << 10
)

type codexContentKey struct {
	method, thread, turn, item string
	contentIndex, summaryIndex int
}

func (key codexContentKey) batch() (time.Duration, int) {
	if key.method == "item/commandExecution/outputDelta" {
		return codexOutputFlushInterval, codexOutputBatchSize
	}
	return codexContentFlushInterval, codexContentBatchSize
}

type codexContentDelta struct {
	ThreadID     string `json:"threadId"`
	TurnID       string `json:"turnId"`
	ItemID       string `json:"itemId"`
	ContentIndex int    `json:"contentIndex"`
	SummaryIndex int    `json:"summaryIndex"`
	Delta        string `json:"delta"`
}

func codexTextDelta(event codex.Message) (delta codexContentDelta, ok bool) {
	if len(event.ID) != 0 {
		return delta, false
	}
	switch event.Method {
	case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta", "item/plan/delta",
		"item/commandExecution/outputDelta":
		err := json.Unmarshal(event.Params, &delta)
		return delta, err == nil && delta.ItemID != "" && delta.Delta != ""
	default:
		return delta, false
	}
}

// projectCodexStream projects the first fragment of each text stream and
// command output promptly.
// Only adjacent fragments can join a batch, so text reaches storage before a
// later approval, item snapshot, or terminal event takes effect.
// It returns once events end or stop closes.
func projectCodexStream(events <-chan codex.Message, stop <-chan struct{}, project func(codex.Message) error) error {
	seen := make(map[codexContentKey]bool)
	var key codexContentKey
	var delta codexContentDelta
	var text []byte
	timer := time.NewTimer(codexContentFlushInterval)
	timer.Stop()
	defer timer.Stop()
	var due <-chan time.Time
	flush := func() error {
		if len(text) == 0 {
			return nil
		}
		timer.Stop()
		due = nil
		delta.Delta = string(text)
		params, err := json.Marshal(delta)
		text = text[:0]
		if err != nil {
			return err
		}
		return project(codex.Message{Method: key.method, Params: params})
	}

	for {
		select {
		case <-stop:
			return flush()
		case <-due:
			if err := flush(); err != nil {
				return err
			}
		case event, ok := <-events:
			if !ok {
				return flush()
			}
			part, isDelta := codexTextDelta(event)
			if !isDelta {
				if err := flush(); err != nil {
					return err
				}
				if err := project(event); err != nil {
					return err
				}
				continue
			}

			next := codexContentKey{
				method: event.Method, thread: part.ThreadID, turn: part.TurnID, item: part.ItemID,
				contentIndex: part.ContentIndex, summaryIndex: part.SummaryIndex,
			}
			if key != next {
				if err := flush(); err != nil {
					return err
				}
			}
			if !seen[next] {
				seen[next] = true
				if err := project(event); err != nil {
					return err
				}
				continue
			}
			interval, size := next.batch()
			if len(text) == 0 {
				key, delta = next, part
				timer.Reset(interval)
				due = timer.C
			}
			text = append(text, part.Delta...)
			if len(text) >= size {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}

// codexTurnEnd keeps the end of a Turn while sub-agents still work in it. Codex
// ends the Chat's own turn without waiting for them, so their results would
// come after the Turn and reach no one.
type codexTurnEnd struct {
	thread string // The Chat's own thread.
	// Owned by the projection.
	agents map[string]string // Sub-agent threads with a running turn, as projected.
	answer bool              // The Chat's own turn completed, and only sub-agents went on.

	mu       sync.Mutex
	event    *codex.Message // The end of the Chat's own turn.
	released bool
	release  chan struct{} // Closed once event need not wait any longer.
}

func newCodexTurnEnd(thread string, agents map[string]string) *codexTurnEnd {
	return &codexTurnEnd{thread: thread, agents: maps.Clone(agents), release: make(chan struct{})}
}

// observe follows the sub-agents' turns. They are tracked as the projection
// reaches them, so a Turn never ends ahead of what its sub-agents reported.
func (end *codexTurnEnd) observe(event codex.Message) {
	turn, running, ok := event.ThreadTurn()
	thread := event.Thread()
	switch {
	case !ok || thread == end.thread:
	case running:
		end.agents[thread] = turn
	case turn == "" || end.agents[thread] == turn:
		delete(end.agents, thread)
	}
}

// keep holds back event. After an answer, the Turn lasts until the sub-agents
// have ended or a message waits; otherwise until they have been stopped.
func (end *codexTurnEnd) keep(event codex.Message, answer bool) {
	end.mu.Lock()
	defer end.mu.Unlock()
	end.event, end.answer = &event, answer
}

// yield ends a Turn that is held back with its sub-agents still working, as a
// message waits for the next one. They go on and belong to that Turn.
func (end *codexTurnEnd) yield() {
	end.mu.Lock()
	defer end.mu.Unlock()
	if end.event != nil && end.answer && !end.released {
		end.released = true
		close(end.release)
	}
}

// take returns the event held back, if any.
func (end *codexTurnEnd) take() *codex.Message {
	end.mu.Lock()
	defer end.mu.Unlock()
	event := end.event
	end.event = nil
	return event
}

func (end *codexTurnEnd) holding() bool {
	end.mu.Lock()
	defer end.mu.Unlock()
	return end.event != nil
}

// codexTurnEnded returns how the turn of a thread ended, or an empty status
// for any other event.
func codexTurnEnded(event codex.Message, thread, turn string) string {
	if event.Method != "turn/completed" || event.Thread() != thread {
		return ""
	}
	var params struct{ Turn struct{ ID, Status string } }
	if json.Unmarshal(event.Params, &params) != nil || params.Turn.ID != turn {
		return ""
	}
	return params.Turn.Status
}

// stopCodexAgents ends the sub-agents an earlier Turn left working when the
// Turn that took them over ends before it receives what they send.
func (service *ChatService) stopCodexAgents(execution *chatExecution, id string) {
	native, err := service.storage.readChatNativeSession(id)
	if err != nil || native == nil || native.Provider != "codex" || native.ResumeCursor == nil {
		return
	}
	root := native.ResumeCursor.ThreadID
	host := service.codexHosts.working(root)
	if host == nil {
		return
	}
	if execution.providerAgents, err = service.storage.codexAgentIDs(id); err != nil {
		log.Printf("Codex sub-agents of Chat %s: %v", id, err)
	}
	subscription, err := host.Subscribe(root)
	if err != nil {
		log.Printf("Codex sub-agents of Chat %s were not stopped: %v", id, err)
		return
	}
	session := codex.NewHostSession(subscription)
	defer session.Close()
	ctx, cancel := context.WithTimeout(context.Background(), codexAbandonGrace)
	defer cancel()
	if err := session.Stop(ctx); err != nil {
		log.Printf("Codex sub-agents of Chat %s were not confirmed stopped: %v", id, err)
		execution.reportStopFailure(err)
	}
	subscription.Drain()
	service.settleCodexAgents(execution, root, session)
}

// settleCodexAgents shows what sub-agents reported to a Turn Codex never began.
// A queued message that did not become a Turn leaves it to the next one.
func (service *ChatService) settleCodexAgents(execution *chatExecution, root string, session *codex.Session) {
	if execution.queueItem != nil && !execution.queueCommitted {
		session.HandBack()
		return
	}
	for event := range session.Events() {
		if event.Thread() == root || event.Method == "item/tool/call" {
			continue
		}
		if err := service.projectCodex(execution, root, event); err != nil {
			log.Printf("Codex sub-agents of Chat %s: %v", execution.input.ThreadID, err)
			return
		}
	}
}
