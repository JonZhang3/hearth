package main

import (
	"bytes"
	"context"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
)

// Recall the latest message sent by the user, even when the transcript also
// contains newer notifications or older pages appended out of ordinal order.
func latestChatComposerText(messages []c.ChatMessage) string {
	var latest *c.ChatMessage
	for i := range messages {
		message := &messages[i]
		if message.Role == "user" && message.Source == "user" && (latest == nil || message.Ordinal >= latest.Ordinal) {
			latest = message
		}
	}
	if latest == nil || strings.TrimSpace(latest.Content) == "" {
		return ""
	}
	return strings.TrimRight(latest.Content, "\r\n")
}

type chatHistoryState struct {
	messages        []c.ChatMessage
	activities      []c.ChatActivity
	page            *c.ChatPage
	loading, failed bool
	generation      uint64
}

func (h *chatHistoryState) nextPage(snapshot *c.ChatThreadSnapshot) (before, activity *string) {
	page := h.page
	if page == nil {
		page = snapshot.Page
	}
	if page == nil {
		return nil, nil
	}
	if page.BeforeActivityCursor != nil {
		return page.ActivityPageBeforeCursor, page.BeforeActivityCursor
	}
	if page.HasMore {
		return page.BeforeCursor, nil
	}
	return nil, nil
}

func (h *chatHistoryState) retainRolledRows(previous, next *c.ChatThreadSnapshot) {
	if previous == nil {
		return
	}
	if !bytes.Equal(previous.Thread.Branch, next.Thread.Branch) ||
		!slices.Equal(previous.Thread.HistoryExcludedMessageKeys, next.Thread.HistoryExcludedMessageKeys) {
		*h = chatHistoryState{generation: h.generation + 1}
		return
	}
	// Runtime sends a rolling window of turns. Preserve the rows it moved past
	// while this view was open, so live traffic cannot drop the reading anchor.
	if len(previous.Messages) == 0 || len(next.Messages) == 0 {
		return
	}
	floor := next.Messages[0].Ordinal
	if floor <= previous.Messages[0].Ordinal || previous.Messages[len(previous.Messages)-1].Ordinal < floor {
		return
	}
	if h.page == nil {
		h.page = previous.Page
	}
	for _, item := range previous.Messages {
		if item.Ordinal < floor {
			h.messages = append(h.messages, item)
		}
	}
	for _, item := range previous.Activities {
		if item.Ordinal < floor {
			h.activities = append(h.activities, item)
		}
	}
}

func (h *chatHistoryState) transcript(snapshot *c.ChatThreadSnapshot) *c.ChatThreadSnapshot {
	if len(h.messages) == 0 && len(h.activities) == 0 {
		return snapshot
	}
	transcript := *snapshot
	transcript.Messages = mergeChatHistory(h.messages, snapshot.Messages, func(item c.ChatMessage) string { return item.ID })
	transcript.Activities = mergeChatHistory(h.activities, snapshot.Activities, func(item c.ChatActivity) string { return item.ID })
	return &transcript
}

func mergeChatHistory[T any](older, current []T, identity func(T) string) []T {
	result := slices.Clone(current)
	seen := make(map[string]bool, len(current)+len(older))
	for _, item := range current {
		seen[identity(item)] = true
	}
	for _, item := range older {
		id := identity(item)
		if !seen[id] {
			result = append(result, item)
			seen[id] = true
		}
	}
	return result
}

func (d *desktop) loadEarlierChat(view *chatView) {
	history := &view.history
	before, activity := history.nextPage(view.snapshot)
	if (before == nil && activity == nil) || history.loading {
		return
	}
	threadID, workspace, generation := view.snapshot.Thread.ID, view.workspaceID, history.generation
	history.loading, history.failed = true, false
	go func() {
		result, err := d.client.ReadEarlierChat(context.Background(), workspace, threadID, before, activity)
		mygo.RunOnMain(func() {
			if history.generation != generation || d.chat.views[threadID] != view {
				return
			}
			history.loading = false
			history.failed = err != nil || result == nil || result.Thread.ID != threadID || result.Page == nil
			if !history.failed {
				nextBefore, nextActivity := (&chatHistoryState{page: result.Page}).nextPage(view.snapshot)
				history.failed = result.Page.HasMore && result.Page.BeforeCursor == nil ||
					(nextBefore != nil || nextActivity != nil) && sameChatCursor(nextBefore, before) && sameChatCursor(nextActivity, activity)
			}
			if !history.failed {
				// MyGo preserves an existing keyed row during prepend. The
				// loading header also has a key, so keep the first transcript
				// row instead when the header is the current anchor.
				var firstEntry string
				if row, _, ready := view.timeline.ScrollAnchor(); ready && row == 0 && !view.timeline.AtEnd() {
					if entries := view.projectedChatRows(); len(entries) > 0 {
						firstEntry = entries[0].id
					}
				}
				history.messages = slices.Concat(result.Messages, history.messages)
				history.activities = slices.Concat(result.Activities, history.activities)
				history.page = result.Page
				if firstEntry != "" {
					entries := view.projectedChatRows()
					if index := slices.IndexFunc(entries, func(entry chatTurnRow) bool { return entry.id == firstEntry }); index >= 0 {
						if before, activity := history.nextPage(view.snapshot); before != nil || activity != nil {
							index++
						}
						view.timeline.RestoreScrollAnchor(index, 0)
					}
				}
			}
			d.window.Invalidate()
		})
	}()
}

func sameChatCursor(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (view *chatView) projectedChatRows() []chatTurnRow {
	transcript := view.history.transcript(view.snapshot)
	return projectChatTurnRows(transcript, chatTimelineEntries(transcript), view.stopping)
}
