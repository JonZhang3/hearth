package runtime

import (
	"context"
	"strings"
)

// chatThreadsSchema replaces the version 1 chat_threads: a Thread belongs to
// a Chat and runs in the Chat's Worktree, so it keeps no Worktree of its own.
const chatThreadsSchema = `
CREATE TABLE chat_threads_new (
  thread_id     TEXT PRIMARY KEY,
  chat_id       TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  snapshot_json TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  revision      INTEGER NOT NULL DEFAULT 0
);
`

// worktreesSchema replaces the version 1 worktrees: a checkout the user hid
// from the Sidebar but kept on disk is detached, so adding it again revives
// it with its Chats. A removed one is gone for good.
const worktreesSchema = `
CREATE TABLE worktrees_new (
  id               TEXT PRIMARY KEY,
  project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  binding_id       TEXT NOT NULL REFERENCES project_host_bindings(id),
  path             TEXT NOT NULL,
  branch           TEXT,
  head             TEXT,
  is_main_worktree INTEGER NOT NULL,
  availability     TEXT NOT NULL CHECK (availability IN ('available', 'unavailable', 'detached', 'removed')),
  display_name     TEXT
);
`

// migrateChatOwnership makes Chats a Project's conversations instead of a
// Worktree's:
//   - provider Chats come from their Threads and agent Terminal sessions from
//     their views, ordered and flagged as the navigation index ordered them;
//   - each Thread belongs to its Chat, and runs in the Chat's Worktree;
//   - each view belongs to its Chat, and each Worktree presents the view it
//     presented, as the one it opened last;
//   - the most recently used of the Worktrees' new-chat pages becomes the one
//     draft. The others stay unsent Chats; one without a draft is pruned like
//     any closed empty Chat;
//   - a Worktree the user hid while keeping its checkout is detached, instead
//     of removed and listed apart;
//   - a stored Codex tool row keeps its command steps and result blocks only
//     in its decoded presentation.
func migrateChatOwnership(ctx context.Context, s *SQLiteStorage) error {
	// No trigger reads worktrees yet, so only its own indexes need making again.
	for _, statement := range []string{
		worktreesSchema,
		`INSERT INTO worktrees_new(id, project_id, binding_id, path, branch, head, is_main_worktree, availability, display_name)
		  SELECT w.id, w.project_id, w.binding_id, w.path, w.branch, w.head, w.is_main_worktree,
		    CASE WHEN w.availability = 'removed' AND (
		      EXISTS (SELECT 1 FROM removed_local_worktrees r WHERE r.project_id = w.project_id AND r.path = w.path)
		      OR EXISTS (SELECT 1 FROM detached_remote_worktrees d WHERE d.binding_id = w.binding_id AND d.path = w.path))
		      AND NOT EXISTS (SELECT 1 FROM worktrees l WHERE l.binding_id = w.binding_id AND l.path = w.path AND l.availability != 'removed')
		    THEN 'detached' ELSE w.availability END,
		    w.display_name
		  FROM worktrees w`,
		// A path hidden more than once keeps only its latest identity detached.
		`UPDATE worktrees_new SET availability = 'removed' WHERE availability = 'detached' AND rowid NOT IN (
		  SELECT MAX(rowid) FROM worktrees_new WHERE availability = 'detached' GROUP BY binding_id, path)`,
		`DROP TABLE worktrees`,
		`ALTER TABLE worktrees_new RENAME TO worktrees`,
		`CREATE INDEX worktrees_project_binding ON worktrees(project_id, binding_id)`,
		`CREATE UNIQUE INDEX worktrees_live_path ON worktrees(binding_id, path) WHERE availability != 'removed'`,
		`DROP TABLE removed_local_worktrees`,
		`DROP TABLE detached_remote_worktrees`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for _, trigger := range []string{"insert", "update", "empty_sort_update", "version_insert", "version_update", "version_delete",
		"activity_INSERT", "activity_UPDATE", "activity_DELETE", "session_INSERT", "session_UPDATE", "session_DELETE",
		"response_INSERT", "response_UPDATE", "user_INSERT", "user_UPDATE", "user_DELETE"} {
		if _, err := s.conn.ExecContext(ctx, `DROP TRIGGER IF EXISTS chat_navigation_`+trigger); err != nil {
			return err
		}
	}
	if _, err := s.conn.ExecContext(ctx, `DROP TRIGGER IF EXISTS chat_branch_navigation_version`); err != nil {
		return err
	}
	// Rebuilding chat_threads drops its own indexes and triggers, and renaming
	// the new table checks every trigger that reads it, so they are set aside
	// and made again.
	type object struct{ kind, name, sql string }
	rows, err := s.conn.QueryContext(ctx, `SELECT type, name, sql FROM sqlite_schema
		WHERE type IN ('index', 'trigger') AND sql IS NOT NULL AND (tbl_name = 'chat_threads' OR sql LIKE '%chat_threads%')
		ORDER BY type, name`)
	if err != nil {
		return err
	}
	var kept []object
	for rows.Next() {
		var o object
		if err = rows.Scan(&o.kind, &o.name, &o.sql); err != nil {
			break
		}
		kept = append(kept, o)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return err
	}
	statements := []string{}
	for _, o := range kept {
		statements = append(statements, `DROP `+strings.ToUpper(o.kind)+` "`+o.name+`"`)
	}
	statements = append(statements,
		chatsSchema,
		`CREATE TEMP TABLE chat_thread_owner AS `+chatSQL(chatThreadOwners, "1"),
		// Each Chat presents its selected edit version, or its own Thread.
		`CREATE TEMP TABLE chat_presented AS
		  SELECT r.thread_id AS chat_id, COALESCE((
		    SELECT v.thread_id FROM chat_threads v JOIN temp.chat_thread_owner vo ON vo.thread_id = v.thread_id
		    WHERE vo.chat_id = r.thread_id AND v.thread_id != r.thread_id
		      AND json_extract(v.snapshot_json, '$.branch.rootThreadId') = r.thread_id
		      AND json_extract(v.snapshot_json, '$.branch.active') = 1
		    ORDER BY json_extract(v.snapshot_json, '$.branch.selectedAt') DESC LIMIT 1), r.thread_id) AS thread_id
		  FROM chat_threads r JOIN temp.chat_thread_owner o ON o.thread_id = r.thread_id WHERE o.chat_id = r.thread_id`,
		`INSERT INTO chats(id, project_id, worktree_id, kind, state, active_thread_id, created_at, sort_at, response_at, archived_at, working, attention, starting)
		  SELECT r.thread_id, w.project_id, r.worktree_id, 'provider', `+chatSQL(chatStateOf, "a.snapshot_json")+`, a.thread_id,
		    COALESCE(json_extract(r.snapshot_json, '$.createdAt'), r.updated_at),
		    `+chatStamp(`COALESCE(n.sort_at, json_extract(a.snapshot_json, '$.updatedAt'), json_extract(a.snapshot_json, '$.createdAt'), a.updated_at)`)+`,
		    n.response_at, json_extract(a.snapshot_json, '$.archivedAt'),
		    COALESCE(n.working, 0), COALESCE(n.attention, 0), COALESCE(n.starting, 0)
		  FROM temp.chat_presented p
		  JOIN chat_threads r ON r.thread_id = p.chat_id
		  JOIN chat_threads a ON a.thread_id = p.thread_id
		  JOIN worktrees w ON w.id = r.worktree_id
		  LEFT JOIN chat_navigation n ON n.thread_id = a.thread_id`,
		`DROP TABLE temp.chat_presented`,
		// An agent Terminal session started from a Project's "+" menu has its
		// own view, named after its Terminal Tab. It was ordered by when the
		// Tab opened; its title is the one the user gave it.
		`INSERT INTO chats(id, project_id, worktree_id, kind, state, title, title_source, created_at, sort_at)
		  SELECT tab.id, w.project_id, v.worktree_id, 'terminal', 'active',
		    COALESCE(trim(tab.title), ''), CASE WHEN length(trim(COALESCE(tab.title, ''))) > 0 THEN 'manual' ELSE 'auto' END,
		    tab.created_at, `+chatStamp(`COALESCE((SELECT MAX(updated_at) FROM terminal_agent_recovery r WHERE r.worktree_id = v.worktree_id AND r.tab_id = tab.id), tab.created_at)`)+`
		  FROM worktree_views v JOIN worktrees w ON w.id = v.worktree_id
		  JOIN (SELECT json_extract(t.value, '$.id') AS id, json_extract(t.value, '$.customTitle') AS title,
		          json_extract(t.value, '$.createdAt') AS created_at, v2.view_id
		        FROM worktree_views v2, json_each(v2.snapshot_json, '$.tabs') t
		        WHERE v2.view_id LIKE 'terminal:%' AND json_extract(t.value, '$.kind') = 'terminal') tab
		    ON tab.view_id = v.view_id AND v.view_id = 'terminal:' || tab.id
		  WHERE NOT EXISTS (SELECT 1 FROM chats WHERE chats.id = tab.id)`,
		// A Thread missing from the walk keeps its own identity as its Chat,
		// so it fails the foreign key check rather than disappear.
		chatThreadsSchema,
		`INSERT INTO chat_threads_new(thread_id, chat_id, snapshot_json, updated_at, revision)
		  SELECT t.thread_id, COALESCE(o.chat_id, t.thread_id), json_remove(t.snapshot_json, '$.worktreeId'), t.updated_at,
		    COALESCE((SELECT MAX(e.sequence) FROM chat_events e WHERE e.thread_id = t.thread_id), 0)
		  FROM chat_threads t LEFT JOIN temp.chat_thread_owner o ON o.thread_id = t.thread_id`,
		`DROP TABLE temp.chat_thread_owner`,
		// A Thread keeps only its latest revision. The counter goes on from the
		// highest sequence chat_events gave, even one whose Thread is gone.
		chatRevisionSchema,
		`INSERT INTO chat_revision(singleton_id, value) SELECT 1, MAX(
		  COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'chat_events'), 0),
		  COALESCE((SELECT MAX(sequence) FROM chat_events), 0))`,
		`DROP TABLE chat_events`,
		`DROP TABLE chat_threads`,
		`ALTER TABLE chat_threads_new RENAME TO chat_threads`,
		`CREATE INDEX chat_threads_chat ON chat_threads(chat_id)`)
	for _, o := range kept {
		statements = append(statements, o.sql)
	}
	statements = append(statements,
		`DROP INDEX IF EXISTS chat_navigation_order`,
		`DROP INDEX IF EXISTS chat_navigation_working`,
		`DROP INDEX IF EXISTS chat_navigation_attention`,
		`DROP INDEX IF EXISTS chat_navigation_starting`,
		`DROP TABLE chat_navigation`,
		`DROP TABLE chat_navigation_schema`,
		`DROP TABLE chat_navigation_versions`,
		// The Chat triggers read these through the Thread a Chat presents.
		`DROP INDEX IF EXISTS chat_navigation_user_message`,
		`DROP INDEX IF EXISTS chat_navigation_assistant`,
		`DROP INDEX IF EXISTS chat_navigation_pending`,
		`DROP INDEX IF EXISTS chat_navigation_activity`,
		`CREATE INDEX chat_messages_user_created ON chat_messages(thread_id, created_at DESC) WHERE json_extract(snapshot_json, '$.role') = 'user'`,
		`CREATE INDEX chat_messages_assistant_created ON chat_messages(thread_id, created_at DESC, message_id DESC) WHERE json_extract(snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0`,
		`CREATE INDEX chat_activities_kind_turn ON chat_activities(thread_id, json_extract(snapshot_json, '$.kind'), json_extract(snapshot_json, '$.turnId'))`,
		// Every history read lists the pending requests of its whole Thread.
		`CREATE INDEX chat_activities_pending_request ON chat_activities(thread_id, created_at, activity_id)
		  WHERE json_extract(snapshot_json, '$.status') = 'pending' AND json_extract(snapshot_json, '$.kind') IN ('approval', 'user-input')`,
		chatViewsSchema,
		`INSERT INTO chat_views(view_id, chat_id, worktree_id, schema_version, snapshot_json, updated_at, opened_at)
		  SELECT v.view_id, `+chatSQL(chatOfView, "v.view_id")+`, v.worktree_id, v.schema_version, v.snapshot_json, v.updated_at,
		    CASE WHEN a.view_id IS NOT NULL THEN strftime('%Y-%m-%dT%H:%M:%fZ', 'now') END
		  FROM worktree_views v LEFT JOIN worktree_active_views a ON a.worktree_id = v.worktree_id AND a.view_id = v.view_id`,
		`INSERT INTO chat_view_threads(view_id, thread_id) SELECT view_id, thread_id FROM worktree_view_threads
		  WHERE view_id IN (SELECT view_id FROM chat_views)`,
		`DROP TABLE worktree_view_threads`,
		`DROP TABLE worktree_active_views`,
		`DROP TABLE worktree_views`,
		chatDraftSchema,
		`INSERT INTO chat_draft(singleton_id, thread_id)
		  SELECT 1, l.thread_id FROM chat_landing l JOIN chat_threads t ON t.thread_id = l.thread_id
		  WHERE COALESCE(json_extract(t.snapshot_json, '$.messageCount'), 0) = 0 AND json_extract(t.snapshot_json, '$.archivedAt') IS NULL
		  ORDER BY t.updated_at DESC, l.thread_id LIMIT 1`,
		`DROP TABLE chat_landing`,
		chatsTriggers())
	for _, statement := range statements {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return compactCodexToolRows(ctx, s)
}

// compactCodexToolRows applies omitDecodedCodexTool to the rows and the side
// chat versions stored before it. Their meaning is unchanged, so this records
// no side chat version: opening the database reinstalls the trigger.
func compactCodexToolRows(ctx context.Context, s *SQLiteStorage) error {
	const codex = `json_extract(snapshot_json, '$.payload.type') IN ('commandExecution', 'mcpToolCall', 'dynamicToolCall')`
	statements := []string{
		`DROP TRIGGER IF EXISTS chat_activities_side_UPDATE`,
		`UPDATE chat_activities SET snapshot_json = ` + codexToolCopies + ` WHERE ` + codex,
	}
	var versions bool
	if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'chat_side_versions')`).Scan(&versions); err != nil {
		return err
	}
	if versions {
		statements = append(statements, `UPDATE chat_side_versions SET snapshot_json = `+codexToolCopies+`
		  WHERE source = 'chat_activities' AND snapshot_json IS NOT NULL AND `+codex)
	}
	for _, statement := range statements {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
