package runtime

import (
	"context"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// History returns a Project's durable recent Chats, or one Worktree's. The
// cursor uses the indexed ordering and remains valid even when the preceding
// Chat is removed.
func (n *ChatNavigation) History(ctx context.Context, input c.ChatListRead) (c.ChatListResult, error) {
	if !input.Valid() {
		return c.ChatListResult{}, errors.New("invalid Chat history cursor")
	}
	if input.WorktreeID != "" {
		if err := AssertLocalWorktree(n.chats.storage, input.WorktreeID); err != nil {
			return c.ChatListResult{}, err
		}
	}
	size := c.ChatListPageSize
	if input.Limit > 0 {
		size = input.Limit
	}
	rows, err := n.chats.storage.listChatHistory(ctx, input, size+1)
	if err != nil {
		return c.ChatListResult{}, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	result := c.ChatListResult{ChatNavigationSnapshot: c.ChatNavigationSnapshot{
		RuntimeInstanceID: n.events.Watermark().RuntimeInstanceID, Sequence: n.sequence, Items: []c.ChatSummary{},
	}, ProjectID: input.ProjectID, WorktreeID: input.WorktreeID}
	if len(rows) > size {
		result.NextCursor = &c.ChatListCursor{SortAt: rows[size-1].sortAt, ChatID: rows[size-1].id}
		rows = rows[:size]
	}
	for _, row := range rows {
		if row.kind == "terminal" {
			result.Items = append(result.Items, row.terminalChatSummary())
			continue
		}
		item, _, readErr := n.chats.projectAgentSummary(row.thread.String)
		if readErr != nil {
			return c.ChatListResult{}, readErr
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}
