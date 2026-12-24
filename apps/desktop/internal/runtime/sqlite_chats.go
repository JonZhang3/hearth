package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// chatHistoryRow is one listed Chat. A provider Chat is projected from the
// Thread it presents; an agent Terminal session from the row itself.
type chatHistoryRow struct {
	id, project, worktree, kind, sortAt, createdAt string
	thread, title, providerKind, providerInstance  sql.NullString
	responseAt                                     sql.NullString
}

// chatHistorySelect reads listed Chats. An agent Terminal session without a
// name of its own shows its agent's title, then its Tab's.
const chatHistorySelect = `SELECT chat.id, chat.project_id, chat.worktree_id, chat.kind, chat.sort_at, chat.created_at, chat.active_thread_id,
	CASE WHEN chat.kind = 'terminal' THEN COALESCE(NULLIF(chat.title, ''), recovery.title, view_tab.title) END,
	recovery.agent_kind, recovery.instance, chat.response_at
	FROM chats chat
	LEFT JOIN (SELECT tab_id, worktree_id, agent_kind, json_extract(metadata_json, '$.providerInstanceId') AS instance,
			NULLIF(json_extract(metadata_json, '$.title'), '') AS title,
			ROW_NUMBER() OVER (PARTITION BY worktree_id, tab_id ORDER BY updated_at DESC) AS latest
		FROM terminal_agent_recovery) recovery
		ON chat.kind = 'terminal' AND recovery.worktree_id = chat.worktree_id AND recovery.tab_id = chat.id AND recovery.latest = 1
	LEFT JOIN (SELECT v.view_id, json_extract(t.value, '$.title') AS title FROM chat_views v, json_each(v.snapshot_json, '$.tabs') t
		WHERE v.view_id LIKE 'terminal:%' AND v.view_id = 'terminal:' || json_extract(t.value, '$.id')) view_tab
		ON chat.kind = 'terminal' AND view_tab.view_id = 'terminal:' || chat.id`

// listChatHistory reads one page of a Project's local Chats, or of one
// Worktree's, newest first.
func (s *SQLiteStorage) listChatHistory(ctx context.Context, input c.ChatListRead, size int) ([]chatHistoryRow, error) {
	query := chatHistorySelect + ` WHERE chat.state = 'active'`
	var args []any
	if input.ProjectID != "" {
		// SSH hosts list the Chats of the Worktrees they run. The Tab of an
		// agent Terminal session stays on this computer wherever it runs.
		query += ` AND chat.project_id = ? AND (chat.kind = 'terminal' OR EXISTS (SELECT 1 FROM worktrees w JOIN project_host_bindings b ON b.id = w.binding_id
			WHERE w.id = chat.worktree_id AND b.host_key = 'local'))`
		args = append(args, input.ProjectID)
	} else {
		query += ` AND chat.worktree_id = ?`
		args = append(args, input.WorktreeID)
	}
	if input.Cursor != nil {
		query += ` AND (chat.sort_at, chat.id) < (?, ?)`
		args = append(args, input.Cursor.SortAt, input.Cursor.ChatID)
	}
	query += ` ORDER BY chat.sort_at DESC, chat.id DESC LIMIT ?`
	args = append(args, size)
	return s.queryChatHistory(ctx, query, args...)
}

// readTerminalChat reads one agent Terminal session, or nil when tab is no
// such session.
func (s *SQLiteStorage) readTerminalChat(ctx context.Context, tab string) (*chatHistoryRow, error) {
	rows, err := s.queryChatHistory(ctx, chatHistorySelect+` WHERE chat.id = ? AND chat.kind = 'terminal'`, tab)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (s *SQLiteStorage) queryChatHistory(ctx context.Context, query string, args ...any) ([]chatHistoryRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var result []chatHistoryRow
	for rows.Next() {
		var row chatHistoryRow
		if err = rows.Scan(&row.id, &row.project, &row.worktree, &row.kind, &row.sortAt, &row.createdAt, &row.thread,
			&row.title, &row.providerKind, &row.providerInstance, &row.responseAt); err != nil {
			break
		}
		result = append(result, row)
	}
	return result, errors.Join(err, rows.Err(), rows.Close())
}

// terminalChatSummary lists an agent Terminal session. Only the desktop that
// shows it knows whether its agent still runs, so it is listed as idle.
func (row chatHistoryRow) terminalChatSummary() c.ChatSummary {
	tab := row.id
	summary := c.ChatSummary{
		Kind: "terminal", ChatID: row.id, ProjectID: row.project, WorktreeID: row.worktree, TabID: &tab,
		Title: cmp.Or(row.title.String, "Terminal"), Activity: "idle", CreatedAt: row.createdAt, UpdatedAt: row.sortAt, SortAt: row.sortAt,
	}
	if row.providerKind.Valid {
		summary.ProviderKind = &row.providerKind.String
	}
	if row.providerInstance.Valid && row.providerInstance.String != "" {
		summary.ProviderInstanceID = &row.providerInstance.String
	}
	if row.responseAt.Valid {
		summary.LastResponseAt = &row.responseAt.String
	}
	return summary
}

// CreateTerminalChat lists a new agent Terminal session in its Project.
func (s *SQLiteStorage) CreateTerminalChat(worktree string, tab *c.TerminalTab) error {
	title, source := "", "auto"
	if tab.CustomTitle != nil && *tab.CustomTitle != "" {
		title, source = *tab.CustomTitle, "manual"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `INSERT INTO chats(id, project_id, worktree_id, kind, state, title, title_source, created_at, sort_at)
		SELECT ?1, project_id, id, 'terminal', 'active', ?2, ?3, ?4, `+chatStamp("?4")+` FROM worktrees WHERE id = ?5
		ON CONFLICT(id) DO NOTHING`, tab.ID, title, source, tab.CreatedAt, worktree)
	return err
}

// saveTerminalChatTitleLocked keeps the name the user gave an agent Terminal
// session. Clearing it lets the agent's title show again.
func (s *SQLiteStorage) saveTerminalChatTitleLocked(ctx context.Context, tab *c.TerminalTab) error {
	if tab.CustomTitle != nil && *tab.CustomTitle != "" {
		_, err := s.conn.ExecContext(ctx, `UPDATE chats SET title = ?, title_source = 'manual' WHERE id = ? AND kind = 'terminal'`, *tab.CustomTitle, tab.ID)
		return err
	}
	_, err := s.conn.ExecContext(ctx, `UPDATE chats SET title = '', title_source = 'auto' WHERE id = ? AND kind = 'terminal' AND title_source = 'manual'`, tab.ID)
	return err
}

// TerminalChatEvent is what an agent Terminal session's own hooks report.
type TerminalChatEvent int

const (
	TerminalChatPrompt TerminalChatEvent = iota + 1
	TerminalChatResponse
)

// RecordTerminalChatEvent moves an agent Terminal session to the top of its
// Project when the user prompts its agent, and records when the agent
// answered. It reports the Project, or "" when tab is no such session or
// already records a later event.
func (s *SQLiteStorage) RecordTerminalChatEvent(tab string, event TerminalChatEvent, at time.Time) (string, error) {
	column, stamp := "response_at", at.UTC().Format(time.RFC3339Nano)
	if event != TerminalChatResponse {
		// Compare what is stored: a replayed prompt carries the time it had,
		// past the millisecond the stamp keeps, and must not move the session.
		at = at.Truncate(time.Millisecond)
		column, stamp = "sort_at", at.UTC().Format(c.ChatSortAtFormat)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	var project string
	var current sql.NullString
	err := s.conn.QueryRowContext(ctx, `SELECT project_id, `+column+` FROM chats WHERE id = ? AND kind = 'terminal'`, tab).Scan(&project, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// RFC 3339 drops trailing zeros, so the stamps order as times, not text.
	if current.Valid {
		if previous, parseErr := time.Parse(time.RFC3339Nano, current.String); parseErr == nil && !previous.Before(at) {
			return "", nil
		}
	}
	_, err = s.conn.ExecContext(ctx, `UPDATE chats SET `+column+` = ? WHERE id = ? AND kind = 'terminal'`, stamp, tab)
	return project, err
}

// deleteTerminalChatLocked removes an agent Terminal session whose own view
// was deleted.
func (s *SQLiteStorage) deleteTerminalChatLocked(ctx context.Context, tab string) error {
	_, err := s.conn.ExecContext(ctx, `DELETE FROM chats WHERE id = ? AND kind = 'terminal'`, tab)
	return err
}
