package runtime

import "context"

// migrateSideAndAgentTables keeps each side chat question in one row and each
// Agent notification in the command queue. Every question keeps its cut, so
// the versions it saw still belong to it, and cuts given before are never
// given again. A child whose Turn already notified its parent does not
// notify it twice.
func migrateSideAndAgentTables(ctx context.Context, s *SQLiteStorage) error {
	side := []string{
		`CREATE TEMP TABLE side_references_copy AS
		  SELECT c.id AS cut, r.command_id, r.thread_id, r.parent_id, c.failed_ids, r.retry_revision
		  FROM chat_side_references r JOIN chat_side_cuts c ON c.command_id = r.command_id AND c.parent_id = r.parent_id`,
		`CREATE TEMP TABLE side_cut_sequence AS
		  SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'chat_side_cuts'), 0) AS seq`,
		// Opening the database installs the triggers that read the new table.
		`DROP TRIGGER IF EXISTS chat_side_release_cut`,
		`DROP TRIGGER IF EXISTS chat_messages_side_INSERT`,
		`DROP TRIGGER IF EXISTS chat_messages_side_UPDATE`,
		`DROP TRIGGER IF EXISTS chat_messages_side_DELETE`,
		`DROP TRIGGER IF EXISTS chat_activities_side_INSERT`,
		`DROP TRIGGER IF EXISTS chat_activities_side_UPDATE`,
		`DROP TRIGGER IF EXISTS chat_activities_side_DELETE`,
		`DROP TABLE chat_side_cuts`,
		`DROP TABLE chat_side_references`,
		sideReferenceTables,
		`INSERT INTO chat_side_references(cut, command_id, thread_id, parent_id, failed_ids, retry_revision)
		  SELECT cut, command_id, thread_id, parent_id, failed_ids, retry_revision FROM temp.side_references_copy`,
		`DELETE FROM sqlite_sequence WHERE name = 'chat_side_references'`,
		`INSERT INTO sqlite_sequence(name, seq)
		  SELECT 'chat_side_references', max(seq, coalesce((SELECT max(cut) FROM chat_side_references), 0)) FROM temp.side_cut_sequence`,
		`DROP TABLE temp.side_references_copy`,
		`DROP TABLE temp.side_cut_sequence`,
	}
	// Side chat tables are created on open, so a database that never opened
	// at version 1 has none and gets the new ones then.
	var opened bool
	if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'chat_side_cuts')`).Scan(&opened); err != nil {
		return err
	}
	statements := []string{
		// A notification's key is its command ID. Notifications already sent
		// keep their key as a settled command, which no reader lists.
		`INSERT OR IGNORE INTO chat_agent_commands(command_id, parent_thread_id, thread_id, prompt, status, created_at, updated_at, root_thread_id, kind)
		  SELECT notification_key, parent_thread_id, parent_thread_id, '', 'done', created_at, created_at, parent_thread_id, 'notification'
		  FROM chat_agent_notifications`,
		`DROP TABLE chat_agent_notifications`,
	}
	if opened {
		statements = append(side, statements...)
	}
	for _, statement := range statements {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
