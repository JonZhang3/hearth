package runtime

import (
	"context"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const agentHistoryPageSize = 8

// History returns durable recent conversations. The cursor uses the indexed
// ordering and remains valid even when the preceding conversation is removed.
func (n *AgentNavigation) History(ctx context.Context, input c.AgentHistoryRead) (c.AgentHistoryResult, error) {
	if !input.Valid() {
		return c.AgentHistoryResult{}, errors.New("invalid Workspace history cursor")
	}
	if err := AssertLocalWorkspace(n.chats.storage, input.WorkspaceID); err != nil {
		return c.AgentHistoryResult{}, err
	}
	store := n.chats.storage
	store.mu.Lock()
	query := `SELECT nav.thread_id, nav.sort_at FROM chat_navigation nav JOIN chat_threads thread USING(thread_id)
		WHERE nav.workspace_id=? AND nav.archived=0 AND nav.has_messages=1
		AND coalesce(json_extract(thread.snapshot_json,'$.branch.active'),1)=1
		AND NOT EXISTS(SELECT 1 FROM chat_threads parent
			WHERE parent.thread_id=json_extract(thread.snapshot_json,'$.parentThreadId')
			AND parent.workspace_id=thread.workspace_id)`
	args := []any{input.WorkspaceID}
	if input.Cursor != nil {
		query += " AND (nav.sort_at, nav.thread_id) < (?,?)"
		args = append(args, input.Cursor.SortAt, input.Cursor.ThreadID)
	}
	query += " ORDER BY nav.sort_at DESC, nav.thread_id DESC LIMIT ?"
	args = append(args, agentHistoryPageSize+1)
	rows, err := store.conn.QueryContext(ctx, query, args...)
	var cursors []c.AgentHistoryCursor
	if err == nil {
		for rows.Next() {
			var cursor c.AgentHistoryCursor
			if err = rows.Scan(&cursor.ThreadID, &cursor.SortAt); err != nil {
				break
			}
			cursors = append(cursors, cursor)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
	}
	store.mu.Unlock()
	if err != nil {
		return c.AgentHistoryResult{}, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	result := c.AgentHistoryResult{AgentNavigationSnapshot: c.AgentNavigationSnapshot{
		RuntimeInstanceID: n.chats.events.Watermark().RuntimeInstanceID, Sequence: n.sequence, Items: []c.WorkspaceAgentSummary{},
	}, WorkspaceID: input.WorkspaceID}
	if len(cursors) > agentHistoryPageSize {
		result.NextCursor = &cursors[agentHistoryPageSize-1]
		cursors = cursors[:agentHistoryPageSize]
	}
	for _, cursor := range cursors {
		item, _, readErr := n.chats.projectAgentSummary(cursor.ThreadID)
		if readErr != nil {
			return c.AgentHistoryResult{}, readErr
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}
