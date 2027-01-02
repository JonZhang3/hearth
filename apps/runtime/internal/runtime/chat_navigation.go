package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// ChatNavigation projects execution ownership independently of mounted views.
// Its watermark follows accepted navigation publications, not queued unrelated
// events whose listeners may not yet have run on another goroutine.
type ChatNavigation struct {
	mu     sync.Mutex
	chats  *ChatService
	events *RuntimeEventBus
	active map[string]c.ChatSummary
	// terminalPanes holds each agent Terminal session's panes that run an
	// agent, by Tab and pane.
	terminalPanes map[string]map[string]TerminalAgentStatus
	// instance tells this Runtime's Terminal completions from those of an
	// earlier one, whose status sequences started from the same numbers.
	instance string
	// terminalRetries holds the sessions waiting to publish again after
	// their read failed.
	terminalRetries map[string]bool
	sequence        uint64
	detach          []func()
	closed          bool
	failures        map[string]error
}

// NewChatNavigation attaches before Chat accepts commands, so lifecycle
// publications cannot race installation of the canonical navigation owner.
func NewChatNavigation(chats *ChatService) (*ChatNavigation, error) {
	return NewHostChatNavigation(chats, chats.events)
}

// NewHostChatNavigation publishes snapshots and navigation deltas on the same host clock.
func NewHostChatNavigation(chats *ChatService, events *RuntimeEventBus) (*ChatNavigation, error) {
	n := &ChatNavigation{chats: chats, events: events, active: map[string]c.ChatSummary{}, terminalPanes: map[string]map[string]TerminalAgentStatus{}, failures: map[string]error{}, instance: uuid.NewString()}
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
func (n *ChatNavigation) Close() {
	for _, detach := range n.detach {
		detach()
	}
	n.mu.Lock()
	n.closed = true
	clear(n.active)
	n.mu.Unlock()
}
func (n *ChatNavigation) refreshWorktree(id string) error {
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
func (n *ChatNavigation) refreshThread(id string) error {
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
			envelope, release, publishErr := n.events.queue(c.RuntimeEvent{Type: "chat.navigation.changed", ChatNavigation: &c.ChatNavigationEvent{Type: "chat.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: []c.ChatNavigationChange{{Operation: "invalidate", WorktreeID: previous.WorktreeID, Version: &version}}}})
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
	change := c.ChatNavigationChange{Operation: "upsert", Summary: &summary, Active: &active}
	envelope, drain, err := n.events.queue(c.RuntimeEvent{Type: "chat.navigation.changed", ChatNavigation: &c.ChatNavigationEvent{Type: "chat.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: []c.ChatNavigationChange{change}}})
	if err == nil {
		n.sequence = envelope.Sequence
	}
	n.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
func (n *ChatNavigation) Snapshot() (c.ChatNavigationSnapshot, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, failure := range n.failures {
		return c.ChatNavigationSnapshot{}, failure
	}
	watermark := n.events.Watermark()
	items := make([]c.ChatSummary, 0, len(n.active))
	for _, item := range n.active {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b c.ChatSummary) int { return strings.Compare(a.Key(), b.Key()) })
	// Protect cached pointers from in-process consumers just as the RPC codec does.
	raw, _ := json.Marshal(items)
	_ = json.Unmarshal(raw, &items)
	return c.ChatNavigationSnapshot{RuntimeInstanceID: watermark.RuntimeInstanceID, Sequence: n.sequence, Items: items}, nil
}

// LiveChats counts the Chats that are at work or wait for the user.
func (n *ChatNavigation) LiveChats() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, item := range n.active {
		if item.ExecutionLive != nil && *item.ExecutionLive && slices.Contains([]string{"connecting", "working", "waiting-input", "waiting-permission"}, item.Activity) {
			count++
		}
	}
	return count
}

// ApplyRemote publishes the Relay's admitted projection at a local watermark,
// so a subsequent snapshot cannot clear remote active rows as if they were stale.
func (n *ChatNavigation) ApplyRemote(event c.ChatNavigationEvent) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	changes := make([]c.ChatNavigationChange, 0, len(event.Changes))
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
	envelope, drain, err := n.events.queue(c.RuntimeEvent{Type: event.Type, ChatNavigation: &event})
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
func (service *ChatService) projectAgentSummary(id string) (c.ChatSummary, bool, error) {
	snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return c.ChatSummary{}, false, err
	}
	t := snapshot.Thread
	w, err := service.sessions.GetWorktree(t.WorktreeID)
	if err != nil {
		return c.ChatSummary{}, false, err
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
	// A child's request is shown and answered in the Chat the user started. That
	// Chat waits for the user, and tells so once, while the child is at work.
	if t.CreatedBy == "agent" && t.ParentThreadID != nil {
		permission, input = false, false
	}
	for _, a := range snapshot.Agents {
		if t.CreatedBy == "agent" {
			break
		}
		if a.Request != nil {
			permission = permission || a.Request.Kind == "approval"
			input = input || a.Request.Kind == "user-input"
		}
	}
	if input {
		activity = "waiting-input"
	}
	if permission {
		activity = "waiting-permission"
	}
	metadata, err := service.storage.readChatNavigationMetadata(t)
	if err != nil {
		return c.ChatSummary{}, false, err
	}
	canArchive := (t.MessageCount > 0 || t.Rewinds > 0) && t.ActiveTurnID == nil && t.Status != "running" && activity != "connecting" && !permission && !input
	summary := c.ChatSummary{Kind: "chat", ChatID: metadata.chat, ProjectID: metadata.project, ExecutionLive: &live, WorktreeID: t.WorktreeID, Title: t.Title, ProviderKind: metadata.kind, ModelID: t.ModelID, ProviderInstanceID: t.ProviderInstanceID, Activity: activity, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, LastResponseAt: metadata.response, CompletionID: completion, CanArchive: &canArchive, SortAt: metadata.sortAt, TabID: tabID, ThreadID: id, Sequence: &snapshot.SnapshotSequence, Archived: t.ArchivedAt != nil}
	if t.CreatedBy == "agent" {
		summary.ParentThreadID = t.ParentThreadID
	}
	if t.Status == "running" {
		summary.Steps = chatStepProgress(snapshot)
	}
	// An unsent Chat joins navigation with its first message, like Codex, and
	// stays there when that message is taken back.
	// A side chat is presented beside its parent, never as a top-level Chat.
	// A fork has no row of its own in the Chat list, so its Tab keeps it here.
	// On an SSH host that Tab is on the desktop, and the host stands in for it.
	placed := tabID != nil || t.PlacedElsewhere && !metadata.listed && t.CreatedBy != "agent" && len(t.Branch) == 0
	active := !t.IsSideChat() && t.ArchivedAt == nil && (t.MessageCount > 0 || t.Rewinds > 0 || activity != "idle") && (placed || slices.Contains([]string{"connecting", "working", "waiting-input", "waiting-permission", "plan-ready"}, activity))
	return summary, active, nil
}

// chatStepProgress counts the steps of the to-do list of the running Turn. It is
// nil without one. Steps that the agent dropped do not count.
func chatStepProgress(snapshot *c.ChatThreadSnapshot) *c.ChatStepProgress {
	turn := snapshot.Thread.ActiveTurnID
	for _, a := range slices.Backward(snapshot.Activities) {
		if a.Kind != "plan" || len(a.Steps) == 0 || turn != nil && a.TurnID != *turn && a.LogicalTurnID != *turn {
			continue
		}
		var steps []c.ChatTaskStep
		_ = json.Unmarshal(a.Steps, &steps)
		progress := &c.ChatStepProgress{}
		for _, step := range steps {
			if step.Status != "cancelled" {
				progress.Total++
			}
			if step.Status == "completed" {
				progress.Done++
			}
		}
		if progress.Total == 0 {
			return nil
		}
		return progress
	}
	return nil
}

// chatNavigationMetadata is what a Chat summary reads beside its Thread.
type chatNavigationMetadata struct {
	chat, project, sortAt string
	response, kind        *string
	// listed reports whether the Chat list has a row that presents the Thread.
	listed bool
}

// readChatNavigationMetadata reads the Chat a Thread belongs to and, when the
// Thread is the version that Chat presents, where the Chat is listed.
func (s *SQLiteStorage) readChatNavigationMetadata(thread c.ChatThread) (chatNavigationMetadata, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Provider identity is durable and is available before the first CLI probe.
	var user, sortAt, chat, project sql.NullString
	var result chatNavigationMetadata
	err := s.conn.QueryRowContext(context.Background(), `SELECT
		MAX(CASE WHEN json_extract(m.snapshot_json,'$.role')='user' THEN m.created_at END),
		MAX(CASE WHEN json_extract(m.snapshot_json,'$.role')='assistant' AND COALESCE(json_extract(m.snapshot_json,'$.stream'),'assistant')='assistant' AND length(trim(COALESCE(json_extract(m.snapshot_json,'$.content'),'')))>0 THEN m.created_at END),
		(SELECT chat.id FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE t.thread_id=?2),
		(SELECT chat.project_id FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE t.thread_id=?2),
		(SELECT sort_at FROM chats WHERE active_thread_id=?2)
		FROM chat_messages m WHERE m.thread_id=?2`, thread.ProviderInstanceID, thread.ID).Scan(&user, &result.response, &chat, &project, &sortAt)
	if thread.ProviderInstanceID != nil {
		if config, ok := s.providers.Instance(*thread.ProviderInstanceID); ok {
			result.kind = &config.Kind
		}
	}
	result.chat, result.project, result.sortAt = chat.String, project.String, thread.UpdatedAt
	if user.Valid {
		result.sortAt = user.String
	}
	// A Chat without a row is listed by its own time, in the form the chats
	// table writes, so the two sort by time as text.
	result.sortAt = c.ChatSortAt(result.sortAt)
	if sortAt.Valid {
		result.sortAt, result.listed = sortAt.String, true
	}
	return result, err
}

func (n *ChatNavigation) removeThread(worktree, id string) {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	key := "chat:" + id
	delete(n.active, key)
	delete(n.failures, id)
	envelope, drain, err := n.events.queue(c.RuntimeEvent{
		Type: "chat.navigation.changed", ChatNavigation: &c.ChatNavigationEvent{
			Type: "chat.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(),
			Changes: []c.ChatNavigationChange{{Operation: "remove", WorktreeID: worktree, Key: key}},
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
func (n *ChatNavigation) ForgetWorktree(worktree string) {
	n.mu.Lock()
	var ids []string
	for key, item := range n.active {
		if item.WorktreeID != worktree {
			continue
		}
		if item.Kind == "chat" {
			ids = append(ids, item.ThreadID)
		} else if item.TabID != nil {
			// The invalidation below takes its Terminal sessions too.
			delete(n.active, key)
			delete(n.terminalPanes, *item.TabID)
		}
	}
	n.mu.Unlock()
	for _, id := range ids {
		n.removeThread(worktree, id)
	}
	version := int64(0)
	_ = n.ApplyRemote(c.ChatNavigationEvent{Type: "chat.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(),
		Changes: []c.ChatNavigationChange{{Operation: "invalidate", WorktreeID: worktree, Version: &version}},
	})
}

// RecordTerminalChatEvent moves an agent Terminal session when its agent is
// prompted or answers, and tells the desktop where it is now listed.
func (n *ChatNavigation) RecordTerminalChatEvent(tab string, event TerminalChatEvent, at time.Time) error {
	project, err := n.chats.storage.RecordTerminalChatEvent(tab, event, at)
	if err != nil || project == "" {
		return err
	}
	row, err := n.chats.storage.readTerminalChat(context.Background(), tab)
	if err != nil || row == nil {
		return err
	}
	key := c.TerminalChatKey(tab)
	n.mu.Lock()
	summary := row.terminalChatSummary()
	live, active := n.active[key]
	if active {
		summary.PaneID, summary.Activity, summary.StatusSequence, summary.ProviderKind = live.PaneID, live.Activity, live.StatusSequence, live.ProviderKind
		summary.CompletionID, summary.AgentMessage, summary.AgentPanes = live.CompletionID, live.AgentMessage, live.AgentPanes
		if row.title.String == "" {
			summary.Title = live.Title
		}
		n.active[key] = summary
	}
	return n.publishTerminalLocked(summary, active)
}

// SetTerminalAgentStatus lists an agent Terminal session as active while an
// agent in one of its panes reports, so the desktop learns when it finishes
// or waits even where no view shows the Terminal. Each pane keeps its own
// state; the session shows the one that most needs the user.
//
// A report is never sent again, so the pane's state is kept before the session
// is read. When the read fails, the session is published from the panes' state
// once it can be read.
func (n *ChatNavigation) SetTerminalAgentStatus(status TerminalAgentStatus) error {
	n.mu.Lock()
	panes := n.terminalPanes[status.Tab]
	if status.Activity == "" {
		delete(panes, status.Pane)
	} else {
		if panes == nil {
			panes = map[string]TerminalAgentStatus{}
			n.terminalPanes[status.Tab] = panes
		}
		panes[status.Pane] = status
	}
	if len(panes) == 0 {
		delete(n.terminalPanes, status.Tab)
	}
	n.mu.Unlock()
	err := n.publishTerminalPanes(status.Tab)
	if err != nil {
		n.retryTerminalPanes(status.Tab, time.Second)
	}
	return err
}

// retryTerminalPanes publishes a session whose read failed, later and less
// often while it keeps failing. One retry waits per session.
func (n *ChatNavigation) retryTerminalPanes(tab string, delay time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.terminalRetries[tab] {
		return
	}
	if n.terminalRetries == nil {
		n.terminalRetries = map[string]bool{}
	}
	n.terminalRetries[tab] = true
	time.AfterFunc(delay, func() {
		n.mu.Lock()
		delete(n.terminalRetries, tab)
		n.mu.Unlock()
		if n.publishTerminalPanes(tab) != nil {
			n.retryTerminalPanes(tab, min(2*delay, time.Minute))
		}
	})
}

// publishTerminalPanes publishes an agent Terminal session as its panes'
// current state shows it.
func (n *ChatNavigation) publishTerminalPanes(tab string) error {
	row, err := n.chats.storage.readTerminalChat(context.Background(), tab)
	if err != nil {
		return err
	}
	key := c.TerminalChatKey(tab)
	n.mu.Lock()
	panes := n.terminalPanes[tab]
	summary, listed := n.active[key]
	if row == nil {
		// The session is gone, or was never an agent Terminal session.
		delete(n.terminalPanes, tab)
		delete(n.active, key)
		if !listed {
			n.mu.Unlock()
			return nil
		}
		return n.publishTerminalChangeLocked(c.ChatNavigationChange{Operation: "remove", WorktreeID: summary.WorktreeID, Key: key})
	}
	summary = row.terminalChatSummary()
	if len(panes) == 0 {
		delete(n.active, key)
		if !listed {
			n.mu.Unlock()
			return nil
		}
		return n.publishTerminalLocked(summary, false)
	}
	var shown TerminalAgentStatus
	summary.AgentPanes = nil
	for _, id := range slices.Sorted(maps.Keys(panes)) {
		pane := panes[id]
		summary.AgentPanes = append(summary.AgentPanes, c.TerminalAgentPane{PaneID: pane.Pane, Activity: pane.Activity, StatusSequence: pane.Sequence, ProviderKind: pane.Kind, AgentMessage: pane.Message})
		if shown.Pane == "" || terminalAttention(pane) < terminalAttention(shown) ||
			terminalAttention(pane) == terminalAttention(shown) && pane.Sequence > shown.Sequence {
			shown = pane
		}
	}
	sequence, kind := shown.Sequence, shown.Kind
	summary.PaneID, summary.Activity, summary.StatusSequence, summary.ProviderKind = shown.Pane, shown.Activity, &sequence, &kind
	summary.AgentMessage, summary.CompletionID = shown.Message, nil
	if shown.Activity == "done" {
		// Like a Chat's turn, each completion is seen once: it shows until
		// the user looks at the Terminal.
		completion := fmt.Sprintf("%s:%s:%d", n.instance, shown.Pane, shown.Sequence)
		summary.CompletionID = &completion
	}
	if (row == nil || row.title.String == "") && shown.Title != "" {
		summary.Title = shown.Title
	}
	n.active[key] = summary
	return n.publishTerminalLocked(summary, true)
}

// terminalAttention orders the states of a Terminal's panes as the Sidebar
// orders Chats' states: a lower value first, the latest of equals.
func terminalAttention(status TerminalAgentStatus) int {
	order := []string{"waiting-permission", "waiting-input", "failed", "working", "connecting", "done"}
	if i := slices.Index(order, status.Activity); i >= 0 {
		return i
	}
	return len(order)
}

// publishTerminalLocked publishes an agent Terminal session and unlocks n.
func (n *ChatNavigation) publishTerminalLocked(summary c.ChatSummary, active bool) error {
	return n.publishTerminalChangeLocked(c.ChatNavigationChange{Operation: "upsert", Summary: &summary, Active: &active})
}

// publishTerminalChangeLocked publishes a change of an agent Terminal session
// and unlocks n.
func (n *ChatNavigation) publishTerminalChangeLocked(change c.ChatNavigationChange) error {
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	envelope, drain, err := n.events.queue(c.RuntimeEvent{Type: "chat.navigation.changed", ChatNavigation: &c.ChatNavigationEvent{
		Type: "chat.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(),
		Changes: []c.ChatNavigationChange{change},
	}})
	if err == nil {
		n.sequence = envelope.Sequence
	}
	n.mu.Unlock()
	if drain != nil {
		drain()
	}
	return err
}
