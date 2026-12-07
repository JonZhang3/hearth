package contracts

import "slices"

// ApplyChatDelta uses the committed sequence for one Chat, independent of the
// Runtime event bus cursor. Published snapshots and deltas remain immutable.
func ApplyChatDelta(snapshot *ChatThreadSnapshot, event *ChatUpdatedEvent) (*ChatThreadSnapshot, bool) {
	if snapshot == nil || event == nil || event.BaseSequence == nil || snapshot.SnapshotSequence != *event.BaseSequence ||
		event.Sequence <= snapshot.SnapshotSequence || snapshot.Thread.ID != event.ThreadID ||
		snapshot.Thread.WorktreeID != event.WorktreeID || event.Thread.ID != event.ThreadID || event.Thread.WorktreeID != event.WorktreeID {
		return snapshot, false
	}
	next := *snapshot
	next.Thread.UpdatedAt = event.Thread.UpdatedAt
	next.Thread.Usage = event.Thread.Usage
	next.Thread.LatestTurn = event.Thread.LatestTurn
	next.SnapshotSequence = event.Sequence
	messages, ok := replaceChatDeltaRows(snapshot.Messages, event.Messages, func(row ChatMessage) string {
		return row.ID
	})
	if !ok {
		return snapshot, false
	}
	activities, ok := replaceChatDeltaRows(snapshot.Activities, event.Activities, func(row ChatActivity) string {
		return row.ID
	})
	if !ok {
		return snapshot, false
	}
	next.Messages, next.Activities = messages, activities
	if next.Page != nil {
		page := *next.Page
		page.ThreadSequence = event.Sequence
		next.Page = &page
	}
	return &next, true
}

func replaceChatDeltaRows[T any](rows, changes []T, key func(T) string) ([]T, bool) {
	if len(changes) == 0 {
		return rows, true
	}
	result := slices.Clone(rows)
	for _, change := range changes {
		id := key(change)
		index := -1
		for i := len(result) - 1; i >= 0; i-- {
			if key(result[i]) == id {
				index = i
				break
			}
		}
		if index < 0 {
			return nil, false
		}
		result[index] = change
	}
	return result, true
}
