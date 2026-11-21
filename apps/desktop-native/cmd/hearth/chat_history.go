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
	restoring       bool
	generation      uint64
	loaded          map[[2]string]bool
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
	if previous.Thread.ID != next.Thread.ID || !bytes.Equal(previous.Thread.Branch, next.Thread.Branch) ||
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
				nextKey := chatPageKey(nextBefore, nextActivity)
				history.failed = result.Page.HasMore && result.Page.BeforeCursor == nil ||
					(nextBefore != nil || nextActivity != nil) && (nextKey == chatPageKey(before, activity) || history.loaded[nextKey])
			}
			if !history.failed {
				// Capture the current reading position on arrival: the reader may have
				// moved since the request started. Row zero is the pagination header.
				var anchor string
				var top float64
				if row, inset, ready := view.timeline.ScrollAnchor(); ready && !view.timeline.AtEnd() {
					rows := view.timelineProjection().rows
					index := max(0, row-1)
					if index < len(rows) {
						anchor = rows[index].id
						top = -inset
						if row == 0 {
							top += view.timeline.RowsHeight(0, 1)
						}
						top += chatRowTopPadding(index, anchor, view.sendAnchor)
					}
				}
				if history.loaded == nil {
					history.loaded = make(map[[2]string]bool)
				}
				history.loaded[chatPageKey(before, activity)] = true
				history.messages = mergeChatHistory(result.Messages, history.messages, func(item c.ChatMessage) string { return item.ID })
				history.activities = mergeChatHistory(result.Activities, history.activities, func(item c.ChatActivity) string { return item.ID })
				history.page = result.Page
				if anchor != "" {
					rows := view.timelineProjection().rows
					if index := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.id == anchor }); index >= 0 {
						top -= chatRowTopPadding(index, anchor, view.sendAnchor)
						if b, a := history.nextPage(view.snapshot); b != nil || a != nil {
							index++
						}
						view.timeline.PreserveRowTop(index, top)
						history.restoring = true
					}
				}
			}
			d.window.Invalidate()
		})
	}()
}

func chatPageKey(before, activity *string) (key [2]string) {
	if before != nil {
		key[0] = *before
	}
	if activity != nil {
		key[1] = *activity
	}
	return key
}
