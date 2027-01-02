package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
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
	// ended are the sub-agents whose report the Chat's agent has not read yet, and
	// unread counts the answers of the model until it has: the one under way when the
	// last of them ended, and the next.
	ended  []string
	unread int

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
	// Codex tells the usage after each answer of the model and the tools it ran.
	if event.Method == "thread/tokenUsage/updated" && thread == end.thread && end.unread > 0 {
		if end.unread--; end.unread == 0 {
			end.ended = nil
		}
	}
	switch {
	case !ok || thread == end.thread:
	case running:
		end.agents[thread] = turn
	case turn == "" || end.agents[thread] == turn:
		delete(end.agents, thread)
		end.ended, end.unread = append(end.ended, thread), 2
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

// reportCodexAgents gives the Chat's agent the reports of sub-agents that ended without
// it reading them, so its Turn goes on with them once Codex has ended its own. Codex
// itself never begins a turn for a report. It does not even add one to the next message
// of the user, as that is answered first.
func (service *ChatService) reportCodexAgents(execution *chatExecution, ended []string) {
	if len(ended) == 0 {
		return
	}
	storage, id := service.storage, execution.input.ThreadID
	storage.mu.Lock()
	defer storage.mu.Unlock()
	agents, err := storage.chatAgentsLocked(id)
	for _, agent := range agents {
		if !slices.Contains(ended, agent.ID) {
			continue
		}
		result := agentResult{Kind: "agent-notification", Agent: agent.Title, Outcome: "was interrupted"}
		switch agent.Status {
		case "completed":
			result.Outcome = "finished"
		case "failed":
			result.Outcome = "failed"
		}
		err = storage.conn.QueryRowContext(context.Background(), `SELECT trim(json_extract(snapshot_json,'$.content')) FROM chat_provider_agent_messages
			WHERE parent_thread_id=? AND agent_id=? AND json_extract(snapshot_json,'$.role')='assistant' AND json_extract(snapshot_json,'$.stream')='assistant'
			ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT 1`, id, agent.ID).Scan(&result.Report)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err != nil {
			break
		}
		result.trim(agentReportLimit)
		// Codex's turn names the report, so it reaches the agent once.
		if _, err = storage.notifyAgentOwnerLocked(chatAgentTask{parent: id, owner: execution.logicalTurn}, "codex:"+execution.nativeTurnID+":"+agent.ID, result); err != nil {
			break
		}
	}
	if err != nil {
		log.Printf("Reports of Codex sub-agents to Chat %s: %v", id, err)
	}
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

// codexRetryNotice shows that Codex tries a failed request again. Codex reports
// each attempt and then goes on without saying that one succeeded.
type codexRetryNotice struct {
	thread, turn string
	shown        bool
}

// Codex counts its attempts only in the message: "Reconnecting... 2/5".
var codexRetryAttempt = regexp.MustCompile(`(\d+)/(\d+)\s*$`)

// follow returns what event changes in the notice.
func (r *codexRetryNotice) follow(event codex.Message) *codex.Message {
	var params struct {
		ThreadID  string `json:"threadId"`
		TurnID    string `json:"turnId"`
		WillRetry bool   `json:"willRetry"`
		Error     struct {
			Message           string `json:"message"`
			AdditionalDetails string `json:"additionalDetails"`
		} `json:"error"`
	}
	failed := event.Method == "error"
	if !failed && (!r.shown || !strings.HasPrefix(event.Method, "item/") && event.Method != "turn/completed") {
		return nil
	}
	if json.Unmarshal(event.Params, &params) != nil || params.ThreadID != r.thread || failed && (params.TurnID != r.turn || !params.WillRetry) {
		return nil
	}
	item := map[string]any(nil)
	if failed {
		item = map[string]any{"type": "retry", "attempt": 1, "message": params.Error.AdditionalDetails}
		if attempt := codexRetryAttempt.FindStringSubmatch(params.Error.Message); attempt != nil {
			item["attempt"], _ = strconv.Atoi(attempt[1])
			item["maxAttempts"], _ = strconv.Atoi(attempt[2])
		} else if params.Error.AdditionalDetails == "" {
			item["message"] = params.Error.Message
		}
	}
	r.shown = failed
	raw, _ := json.Marshal(map[string]any{"threadId": r.thread, "turnId": r.turn, "itemId": "codex:retry", "item": item})
	return &codex.Message{Method: "provider.retry", Params: raw}
}
