package runtime

import (
	"errors"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type agentWatch struct {
	agent    c.ChatAgent
	expires  time.Time
	sequence int64
}

func (s *ChatService) watchAgent(q chatAgentRequest, a c.ChatAgent, remove bool) error {
	if q.SubscriptionID == "" || len(q.SubscriptionID) > 128 {
		return errors.New("Invalid agent subscription")
	}
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	now := time.Now()
	for id, w := range s.watches {
		if !w.expires.After(now) {
			delete(s.watches, id)
		}
	}
	if s.watches == nil {
		s.watches = map[string]agentWatch{}
	}
	w, ok := s.watches[q.SubscriptionID]
	if ok && (w.agent.ID != q.AgentID || w.agent.ParentThreadID != q.ParentThreadID) {
		return errors.New("Agent subscription belongs to another view")
	}
	if remove {
		delete(s.watches, q.SubscriptionID)
		return nil
	}
	w.agent = a
	w.expires = now.Add(90 * time.Second)
	s.watches[q.SubscriptionID] = w
	return nil
}

func (s *ChatService) publishAgentWatches(snapshot *c.ChatThreadSnapshot) {
	s.publishChatWatches(snapshot, false)
}

func (s *ChatService) publishStreamingAgentWatches(thread c.ChatThread, sequence int64) {
	if thread.CreatedBy == "agent" {
		s.publishChatWatches(&c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: sequence}, true)
	}
}

func (s *ChatService) publishChatWatches(snapshot *c.ChatThreadSnapshot, managedOnly bool) {
	s.watchMu.Lock()
	var drain func()
	now := time.Now()
	for id, w := range s.watches {
		if !w.expires.After(now) {
			delete(s.watches, id)
			continue
		}
		if managedOnly && w.agent.Kind != "managed" {
			continue
		}
		source := w.agent.ParentThreadID
		if w.agent.Kind == "managed" {
			source = w.agent.ID
		}
		if source != snapshot.Thread.ID || w.sequence >= snapshot.SnapshotSequence {
			continue
		}
		agents := snapshot.Agents
		if w.agent.Kind == "managed" {
			// Detaching an ancestor retires access to its entire managed subtree.
			s.storage.mu.Lock()
			owner, err := s.storage.chatThreadLocked(w.agent.ParentThreadID)
			if err == nil && owner.ArchivedAt == nil {
				agents, err = s.storage.chatAgentsLocked(owner.ID)
			} else {
				agents = nil
			}
			s.storage.mu.Unlock()
			if err != nil {
				delete(s.watches, id)
				continue
			}
		}
		idx := slices.IndexFunc(agents, func(a c.ChatAgent) bool { return a.ID == w.agent.ID && a.Kind == w.agent.Kind })
		if idx < 0 {
			delete(s.watches, id)
			continue
		}
		w.agent = agents[idx]
		e := &c.ChatAgentUpdatedEvent{Type: "chat.agent.updated", EventID: uuid.NewString(), CreatedAt: chatNow(), ThreadID: w.agent.ParentThreadID, WorktreeID: w.agent.WorktreeID, AgentID: w.agent.ID, SubscriptionID: id, BaseSequence: w.sequence, Sequence: snapshot.SnapshotSequence, Agent: w.agent, Invalidate: true}
		if _, run, err := s.events.queue(c.RuntimeEvent{Type: e.Type, ChatAgentUpdated: e}); err == nil {
			if run != nil {
				drain = run
			}
			w.sequence = e.Sequence
			s.watches[id] = w
		}
	}
	s.watchMu.Unlock()
	if drain != nil {
		drain()
	}
}

// publishAgentRow republishes the Chats above a child once what their row for
// it shows changes: what the child asks, which the user answers there, or the
// tool call it is at.
func (s *ChatService) publishAgentRow(thread c.ChatThread) {
	if thread.CreatedBy != "agent" || thread.ParentThreadID == nil {
		return
	}
	shown := ""
	if thread.Status == "running" && thread.LatestTurn != nil {
		s.storage.mu.Lock()
		requests, err := s.storage.pendingInteractionsLocked(thread.ID)
		var doing *c.ChatActivity
		if err == nil {
			doing, err = s.storage.agentDoingLocked(thread.ID, thread.LatestTurn.TurnID)
		}
		s.storage.mu.Unlock()
		if err != nil {
			return
		}
		for _, request := range requests {
			shown += request.ID + "\n"
		}
		if doing != nil {
			shown += doing.ID
		}
	}
	var previous any
	if shown == "" {
		previous, _ = s.agentRows.LoadAndDelete(thread.ID)
	} else {
		previous, _ = s.agentRows.Swap(thread.ID, shown)
	}
	if previous == nil && shown == "" || previous == any(shown) {
		return
	}
	seen := map[string]bool{thread.ID: true}
	for parent := thread.ParentThreadID; parent != nil && !seen[*parent]; {
		seen[*parent] = true
		above, err := s.publish(*parent)
		if err != nil || above.Thread.CreatedBy != "agent" {
			return
		}
		parent = above.Thread.ParentThreadID
	}
}
