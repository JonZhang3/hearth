package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// AgentNavigation projects execution ownership independently of mounted views.
// Its watermark follows accepted navigation publications, not queued unrelated
// events whose listeners may not yet have run on another goroutine.
type AgentNavigation struct {
	mu       sync.Mutex
	chats    *ChatService
	events   *RuntimeEventBus
	active   map[string]c.WorktreeAgentSummary
	sequence uint64
	detach   []func()
	closed   bool
	failures map[string]error
}

// NewAgentNavigation attaches before Chat accepts commands, so lifecycle
// publications cannot race installation of the canonical navigation owner.
func NewAgentNavigation(chats *ChatService) (*AgentNavigation, error) {
	return NewHostAgentNavigation(chats, chats.events)
}

// NewHostAgentNavigation publishes snapshots and navigation deltas on the same host clock.
func NewHostAgentNavigation(chats *ChatService, events *RuntimeEventBus) (*AgentNavigation, error) {
	n := &AgentNavigation{chats: chats, events: events, active: map[string]c.WorktreeAgentSummary{}, failures: map[string]error{}}
	chats.navigationRefresh = n.refreshThread
	chats.navigationRemove = n.removeThread
	n.detach = append(n.detach, chats.events.On(func(e c.RuntimeEventEnvelope) {
		// A Chat run by an SSH host has no local row; that host's navigation
		// events describe it.
		if e.Event.ChatUpdated != nil && e.Event.ChatUpdated.BaseSequence == nil && e.Event.Origin == "" {
			_ = n.refreshThread(e.Event.ChatUpdated.ThreadID)
		}
	}))
	n.detach = append(n.detach, chats.sessions.OnWorktreeChanged(func(worktree string) { _ = n.refreshWorktree(worktree) }))
	worktrees, err := chats.sessions.ListWorktrees()
	if err != nil {
		n.Close()
		return nil, err
	}
	for _, w := range worktrees {
		if err = n.refreshWorktree(w.WorktreeID); err != nil {
			n.Close()
			return nil, err
		}
	}
	return n, nil
}
func (n *AgentNavigation) Close() {
	for _, detach := range n.detach {
		detach()
	}
	n.mu.Lock()
	n.closed = true
	clear(n.active)
	n.mu.Unlock()
}
func (n *AgentNavigation) refreshWorktree(id string) error {
	threads, err := n.chats.storage.ListChatThreads(id)
	if err != nil {
		return err
	}
	for _, t := range threads {
		if err = n.refreshThread(t.ID); err != nil {
			return err
		}
	}
	return nil
}
func (n *AgentNavigation) refreshThread(id string) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	summary, active, err := n.chats.projectAgentSummary(id)
	if err != nil {
		n.failures[id] = err
		// Invalidate the cached owner even when persistence cannot be read. A lost
		// execution must not leave a device assertion alive until a later UI read.
		previous, exists := n.active["chat:"+id]
		delete(n.active, "chat:"+id)
		var drain func()
		if exists {
			version := int64(0)
			envelope, release, publishErr := n.events.queue(c.RuntimeEvent{Type: "agent.navigation.changed", AgentNavigation: &c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: []c.AgentNavigationChange{{Operation: "invalidate", WorktreeID: previous.WorktreeID, Version: &version}}}})
			if publishErr == nil {
				n.sequence = envelope.Sequence
				drain = release
			}
		}
		n.mu.Unlock()
		if drain != nil {
			drain()
		}
		return err
	}
	delete(n.failures, id)
	key := "chat:" + id
	previous, exists := n.active[key]
	if active {
		n.active[key] = summary
	} else {
		delete(n.active, key)
	}
	// A view-free completion is still an upsert with active=false, allowing
	// consumers to remove it without mistaking history for a current execution.
	if exists && active {
		a, _ := json.Marshal(previous)
		b, _ := json.Marshal(summary)
		if string(a) == string(b) {
			n.mu.Unlock()
			return nil
		}
	}
	change := c.AgentNavigationChange{Operation: "upsert", Summary: &summary, Active: &active}
	envelope, drain, err := n.events.queue(c.RuntimeEvent{Type: "agent.navigation.changed", AgentNavigation: &c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: []c.AgentNavigationChange{change}}})
	if err == nil {
		n.sequence = envelope.Sequence
	}
	n.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
func (n *AgentNavigation) Snapshot() (c.AgentNavigationSnapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, failure := range n.failures {
		return c.AgentNavigationSnapshot{}, failure
	}
	watermark := n.events.Watermark()
	items := make([]c.WorktreeAgentSummary, 0, len(n.active))
	for _, item := range n.active {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b c.WorktreeAgentSummary) int { return strings.Compare(a.Key(), b.Key()) })
	// Protect cached pointers from in-process consumers just as the RPC codec does.
	raw, _ := json.Marshal(items)
	_ = json.Unmarshal(raw, &items)
	return c.AgentNavigationSnapshot{RuntimeInstanceID: watermark.RuntimeInstanceID, Sequence: n.sequence, Items: items}, nil
}

// ApplyRemote publishes the Relay's admitted projection at a local watermark,
// so a subsequent snapshot cannot clear remote active rows as if they were stale.
func (n *AgentNavigation) ApplyRemote(event c.AgentNavigationEvent) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	changes := make([]c.AgentNavigationChange, 0, len(event.Changes))
	for _, change := range event.Changes {
		key, worktree := change.Key, change.WorktreeID
		if change.Summary != nil {
			key, worktree = change.Summary.Key(), change.Summary.WorktreeID
		}
		if item, exists := n.active[key]; exists && item.WorktreeID != worktree {
			continue
		}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		n.mu.Unlock()
		return nil
	}
	event.Changes = changes
	envelope, drain, err := n.events.queue(c.RuntimeEvent{Type: event.Type, AgentNavigation: &event})
	if err == nil {
		for _, change := range event.Changes {
			switch change.Operation {
			case "upsert":
				key := change.Summary.Key()
				if *change.Active {
					n.active[key] = *change.Summary
				} else {
					delete(n.active, key)
				}
			case "remove":
				if existing := n.active[change.Key]; existing.WorktreeID == change.WorktreeID {
					delete(n.active, change.Key)
				}
			case "invalidate":
				for key, item := range n.active {
					if item.WorktreeID == change.WorktreeID {
						delete(n.active, key)
					}
				}
			}
		}
		n.sequence = envelope.Sequence
	}
	n.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
func (service *ChatService) projectAgentSummary(id string) (c.WorktreeAgentSummary, bool, error) {
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return c.WorktreeAgentSummary{}, false, err
	}
	t := snapshot.Thread
	w, err := service.sessions.GetWorktree(t.WorktreeID)
	if err != nil {
		return c.WorktreeAgentSummary{}, false, err
	}
	var tabID *string
	for _, tab := range w.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == id {
			v := chat.ID
			tabID = &v
			break
		}
	}
	_, live := service.navigationLive.Load(id)
	var completion *string
	if value, ok := service.navigationCompletions.Load(id); ok {
		v := value.(string)
		completion = &v
	}
	activity := "idle"
	if completion != nil {
		activity = "done"
	}
	if t.Status == "interrupted" {
		activity = "interrupted"
	}
	if t.Status == "failed" || t.Status == "recovery-failed" {
		activity = "failed"
	}
	if len(t.PendingPlanRequest) > 0 && string(t.PendingPlanRequest) != "null" {
		activity = "plan-ready"
	}
	if t.Status == "running" {
		activity = "working"
		if live && (t.LatestTurn == nil || t.LatestTurn.StartedAt == nil) {
			activity = "connecting"
		}
	}
	permission, input := false, false
	for _, a := range snapshot.PendingInteractions {
		if t.ActiveTurnID != nil && a.TurnID != *t.ActiveTurnID {
			continue
		}
		permission = permission || a.Kind == "approval"
		input = input || a.Kind == "user-input"
	}
	if input {
		activity = "waiting-input"
	}
	if permission {
		activity = "waiting-permission"
	}
	sortAt, lastResponse, kind, err := service.storage.readAgentNavigationMetadata(t)
	if err != nil {
		return c.WorktreeAgentSummary{}, false, err
	}
	canArchive := t.MessageCount > 0 && t.ActiveTurnID == nil && t.Status != "running" && activity != "connecting" && !permission && !input
	summary := c.WorktreeAgentSummary{Kind: "chat", ExecutionLive: &live, WorktreeID: t.WorktreeID, Title: t.Title, ProviderKind: kind, ModelID: t.ModelID, ProviderInstanceID: t.ProviderInstanceID, Activity: activity, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, LastResponseAt: lastResponse, CompletionID: completion, CanArchive: &canArchive, SortAt: sortAt, TabID: tabID, ThreadID: id, Sequence: &snapshot.SnapshotSequence}
	// An unsent Chat joins navigation with its first message, like Codex.
	// A side chat is presented beside its parent, never as a top-level Chat.
	active := !t.IsSideChat() && t.ArchivedAt == nil && (t.MessageCount > 0 || activity != "idle") && (tabID != nil || slices.Contains([]string{"connecting", "working", "waiting-input", "waiting-permission", "plan-ready"}, activity))
	return summary, active, nil
}
func (s *SQLiteStorage) readAgentNavigationMetadata(thread c.ChatThread) (sortAt string, response, kind *string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Provider identity is durable and is available before the first CLI probe.
	var user *string
	err = s.conn.QueryRowContext(context.Background(), `SELECT
		MAX(CASE WHEN json_extract(snapshot_json,'$.role')='user' THEN created_at END),
		MAX(CASE WHEN json_extract(snapshot_json,'$.role')='assistant' AND COALESCE(json_extract(snapshot_json,'$.stream'),'assistant')='assistant' AND length(trim(COALESCE(json_extract(snapshot_json,'$.content'),'')))>0 THEN created_at END),
		(SELECT kind FROM provider_instances WHERE instance_id=?)
		FROM chat_messages WHERE thread_id=?`, thread.ProviderInstanceID, thread.ID).Scan(&user, &response, &kind)
	sortAt = thread.UpdatedAt
	if user != nil {
		sortAt = *user
	}
	return sortAt, response, kind, err
}

func (n *AgentNavigation) removeThread(worktree, id string) {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	key := "chat:" + id
	delete(n.active, key)
	delete(n.failures, id)
	envelope, drain, err := n.events.queue(c.RuntimeEvent{
		Type: "agent.navigation.changed", AgentNavigation: &c.AgentNavigationEvent{
			Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(),
			Changes: []c.AgentNavigationChange{{Operation: "remove", WorktreeID: worktree, Key: key}},
		},
	})
	if err == nil {
		n.sequence = envelope.Sequence
	}
	n.mu.Unlock()
	if err == nil {
		drain()
	}
}

// ForgetWorktree releases the cached active projection after durable removal.
func (n *AgentNavigation) ForgetWorktree(worktree string) {
	n.mu.Lock()
	var ids []string
	for _, item := range n.active {
		if item.WorktreeID == worktree && item.Kind == "chat" {
			ids = append(ids, item.ThreadID)
		}
	}
	n.mu.Unlock()
	for _, id := range ids {
		n.removeThread(worktree, id)
	}
	version := int64(0)
	_ = n.ApplyRemote(c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(),
		Changes: []c.AgentNavigationChange{{Operation: "invalidate", WorktreeID: worktree, Version: &version}},
	})
}
