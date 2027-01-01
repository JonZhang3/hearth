package app

import (
	"encoding/json"
	"fmt"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ChatNotificationTransition is keyed by Thread, never by the selected view.
// Background conversations participate even when their message view is unmounted.
type ChatNotificationTransition struct {
	WorktreeID, ThreadID, Activity, ID string
	Sequence                           int64
	Snapshot                           c.ChatThreadSnapshot
}

type ChatNotificationTracker struct {
	latest    map[string]ChatNotificationTransition
	snapshots map[string]c.ChatThreadSnapshot
}

func NewChatNotificationTracker() *ChatNotificationTracker {
	return &ChatNotificationTracker{latest: map[string]ChatNotificationTransition{}, snapshots: map[string]c.ChatThreadSnapshot{}}
}

// UpdateTranscript retains content without deriving execution or completion
// authority from a persisted transcript or the desktop's wall clock.
func (t *ChatNotificationTracker) UpdateTranscript(event c.ChatUpdatedEvent) {
	if event.ThreadID == "" || event.Thread.ID != event.ThreadID || event.WorktreeID != event.Thread.WorktreeID || event.Thread.IsSideChat() {
		return
	}
	previous, ok := t.snapshots[event.ThreadID]
	if ok && previous.SnapshotSequence > event.Sequence {
		return
	}
	if event.Thread.ArchivedAt != nil {
		if current, ok := t.latest[event.ThreadID]; ok && current.Sequence > event.Sequence {
			return
		}
		delete(t.latest, event.ThreadID)
		delete(t.snapshots, event.ThreadID)
		return
	}
	if event.BaseSequence != nil {
		next, applied := c.ApplyChatDelta(&previous, &event)
		if !ok || !applied {
			return
		}
		t.snapshots[event.ThreadID] = *next
	} else {
		t.snapshots[event.ThreadID] = c.ChatThreadSnapshot{Thread: event.Thread, Messages: event.Messages, Activities: event.Activities, PendingInteractions: event.PendingInteractions, SnapshotSequence: event.Sequence}
	}
	if current, ok := t.latest[event.ThreadID]; ok {
		current.Snapshot = t.snapshots[event.ThreadID]
		t.latest[event.ThreadID] = current
	}
}

// ObserveSummary follows the canonical Runtime navigation upsert. Initial
// snapshots seed presentation silently; only status transitions notify.
func (t *ChatNotificationTracker) ObserveSummary(summary c.ChatSummary, active, notify bool) (ChatNotificationTransition, bool) {
	if summary.Kind != "chat" || summary.Sequence == nil {
		return ChatNotificationTransition{}, false
	}
	previous, seen := t.latest[summary.ThreadID]
	if seen && *summary.Sequence < previous.Sequence {
		return previous, false
	}
	// A remote host no longer counts a Chat as active once its turn is done, as it
	// does not know the Tab here.
	done := seen && summary.Activity == "done" && summary.TabID != nil
	if !active && !done {
		delete(t.latest, summary.ThreadID)
		delete(t.snapshots, summary.ThreadID)
		return ChatNotificationTransition{}, false
	}
	snapshot := t.snapshots[summary.ThreadID]
	snapshot.Thread.ID = summary.ThreadID
	snapshot.Thread.WorktreeID = summary.WorktreeID
	snapshot.Thread.Title = summary.Title
	snapshot.Thread.ModelID = summary.ModelID
	snapshot.Thread.ProviderInstanceID = summary.ProviderInstanceID
	next := ChatNotificationTransition{WorktreeID: summary.WorktreeID, ThreadID: summary.ThreadID, Activity: summary.Activity, Sequence: *summary.Sequence, Snapshot: snapshot}
	next.ID = fmt.Sprintf("chat:%s:%d:%s", next.ThreadID, next.Sequence, next.Activity)
	t.latest[next.ThreadID] = next
	return next, notify && previous.Activity != next.Activity && (next.Activity == "done" || next.Activity == "waiting-input" || next.Activity == "waiting-permission")
}
func (t *ChatNotificationTracker) Remove(key string) {
	if id, ok := strings.CutPrefix(key, "chat:"); ok {
		delete(t.latest, id)
		delete(t.snapshots, id)
	}
}

// ResetSummaries invalidates dispatch authority while retaining transcript data.
func (t *ChatNotificationTracker) ResetSummaries() { clear(t.latest) }
func (t *ChatNotificationTracker) InvalidateWorktree(worktree string) {
	for key, value := range t.latest {
		if value.WorktreeID == worktree {
			delete(t.latest, key)
		}
	}
}

// Current revalidates delayed dispatch against the latest metadata and activity.
func (t *ChatNotificationTracker) Current(observed ChatNotificationTransition) (ChatNotificationTransition, bool) {
	current, ok := t.latest[observed.ThreadID]
	return current, ok && current.WorktreeID == observed.WorktreeID && current.Activity == observed.Activity && current.Sequence >= observed.Sequence
}

// NotificationInteractionMessage uses Provider copy instead of Runtime activity titles.
func NotificationInteractionMessage(activity c.ChatActivity) string {
	var interaction struct {
		Description string `json:"description"`
		Questions   []struct {
			Title string `json:"title"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(activity.Interaction, &interaction)
	if description := strings.TrimSpace(interaction.Description); description != "" {
		return description
	}
	result := ""
	for _, question := range interaction.Questions {
		if title := strings.TrimSpace(question.Title); title != "" && title != "Response" {
			if result != "" {
				result += "\n"
			}
			result += title
		}
	}
	return result
}

// Lookup exposes current activity without granting notification dispatch authority.
func (t *ChatNotificationTracker) Lookup(threadID string) (ChatNotificationTransition, bool) {
	value, ok := t.latest[threadID]
	return value, ok
}
