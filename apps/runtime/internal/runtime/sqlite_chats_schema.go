package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Chat is a Project's conversation: a provider Chat with its Threads, or an
// agent Terminal session. chats holds what lists and orders them. A provider
// Chat's columns follow the Thread it presents, its active version; triggers
// keep them in the transaction that changes that Thread, its messages,
// activities or Provider session. Its side chats, forks and Agent Threads
// belong to it through chat_threads.chat_id but do not move it.
const chatsSchema = `
CREATE TABLE chats (
  id               TEXT PRIMARY KEY,
  project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  worktree_id      TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  kind             TEXT NOT NULL CHECK (kind IN ('provider', 'terminal')),
  state            TEXT NOT NULL CHECK (state IN ('draft', 'active', 'archived')),
  title            TEXT NOT NULL DEFAULT '',
  title_source     TEXT NOT NULL DEFAULT 'auto' CHECK (title_source IN ('auto', 'manual')),
  active_thread_id TEXT,
  created_at       TEXT NOT NULL,
  sort_at          TEXT NOT NULL,
  response_at      TEXT,
  archived_at      TEXT,
  working          INTEGER NOT NULL DEFAULT 0,
  attention        INTEGER NOT NULL DEFAULT 0,
  starting         INTEGER NOT NULL DEFAULT 0,
  CHECK ((state = 'archived') = (archived_at IS NOT NULL)),
  CHECK ((kind = 'provider') = (active_thread_id IS NOT NULL))
);
CREATE INDEX chats_project_order ON chats(project_id, state, sort_at DESC, id DESC);
CREATE INDEX chats_worktree_order ON chats(worktree_id, state, sort_at DESC, id DESC);
CREATE INDEX chats_active_thread ON chats(active_thread_id);
`

// chatThreadOwners lists the Chat of each Thread the condition selects: the
// Thread reached by following existing parents and edit-version roots, which
// is a Chat of its own.
const chatThreadOwners = `
WITH RECURSIVE step(thread_id, next) AS (
  SELECT t.thread_id, COALESCE(
    (SELECT p.thread_id FROM chat_threads p WHERE p.thread_id = json_extract(t.snapshot_json, '$.parentThreadId') AND p.thread_id != t.thread_id),
    (SELECT r.thread_id FROM chat_threads r WHERE r.thread_id = json_extract(t.snapshot_json, '$.branch.rootThreadId') AND r.thread_id != t.thread_id))
  FROM chat_threads t
), walk(thread_id, at, depth) AS (
  SELECT thread_id, thread_id, 0 FROM chat_threads WHERE %[1]s
  UNION ALL
  SELECT walk.thread_id, step.next, walk.depth + 1 FROM walk JOIN step ON step.thread_id = walk.at
  WHERE step.next IS NOT NULL AND walk.depth < 64
)
SELECT thread_id, at AS chat_id FROM walk w
WHERE depth = (SELECT MAX(depth) FROM walk x WHERE x.thread_id = w.thread_id)`

// Provider Chat columns computed from the Thread it presents.
const (
	chatStateOf = `CASE WHEN json_extract(%[1]s, '$.archivedAt') IS NOT NULL THEN 'archived'
    WHEN json_extract(%[1]s, '$.messageCount') > 0 OR json_extract(%[1]s, '$.rewinds') > 0 THEN 'active' ELSE 'draft' END`
	chatSortOf = `COALESCE(
    (SELECT MAX(created_at) FROM chat_messages WHERE thread_id = %[1]s AND json_extract(snapshot_json, '$.role') = 'user'),
    (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = %[1]s))`
	chatResponseOf = `(SELECT COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at)
    FROM chat_messages WHERE thread_id = %[1]s AND json_extract(snapshot_json, '$.role') = 'assistant'
      AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant'
      AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0
    ORDER BY created_at DESC, message_id DESC LIMIT 1)`
	chatAttentionOf = `EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
    WHERE a.thread_id = %[1]s AND (
      (json_extract(a.snapshot_json, '$.status') IN ('pending', 'running') AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
        AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
      OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
        AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
        AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId'))))`
	chatStartingOf   = `EXISTS(SELECT 1 FROM provider_sessions s WHERE s.thread_id = %[1]s AND json_extract(s.snapshot_json, '$.status') = 'starting')`
	assistantContent = `json_extract(NEW.snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(NEW.snapshot_json, '$.stream'), 'assistant') = 'assistant'
    AND length(trim(COALESCE(json_extract(NEW.snapshot_json, '$.content'), ''))) > 0`
)

// chatStamp writes a time expression as c.ChatSortAtFormat, or as it is when
// it is no time SQLite reads.
func chatStamp(expr string) string {
	return `COALESCE(strftime('%Y-%m-%dT%H:%M:%fZ', ` + expr + `), ` + expr + `)`
}

func chatSQL(template string, args ...string) string {
	replacements := make([]string, 0, 2*len(args))
	for i, arg := range args {
		replacements = append(replacements, "%["+string(rune('1'+i))+"]s", arg)
	}
	return strings.NewReplacer(replacements...).Replace(template)
}

// chatsTriggers keep a provider Chat's columns with the Thread it presents.
func chatsTriggers() string {
	recompute := func(thread, snapshot string) string {
		return `UPDATE chats SET state = ` + chatSQL(chatStateOf, snapshot) + `,
      archived_at = json_extract(` + snapshot + `, '$.archivedAt'),
      working = json_extract(` + snapshot + `, '$.status') = 'running',
      response_at = ` + chatSQL(chatResponseOf, thread) + `,
      attention = ` + chatSQL(chatAttentionOf, thread) + `,
      starting = ` + chatSQL(chatStartingOf, thread) + `,
      sort_at = ` + chatStamp(chatSQL(chatSortOf, thread)) + `
    WHERE active_thread_id = ` + thread + `;`
	}
	// A version of the Chat, not a side chat, fork or Agent Thread.
	version := `(NEW.thread_id = NEW.chat_id OR json_extract(NEW.snapshot_json, '$.branch.rootThreadId') = NEW.chat_id)`
	selects := `json_extract(NEW.snapshot_json, '$.branch.active') = 1 AND ` + version
	attention := `UPDATE chats SET attention = ` + chatSQL(chatAttentionOf, "%[1]s") + ` WHERE active_thread_id = %[1]s;`
	starting := `UPDATE chats SET starting = ` + chatSQL(chatStartingOf, "%[1]s") + ` WHERE active_thread_id = %[1]s;`
	sort := `UPDATE chats SET sort_at = ` + chatStamp(chatSQL(chatSortOf, "%[1]s")) + ` WHERE active_thread_id = %[1]s;`
	return `
CREATE TRIGGER chats_version_insert AFTER INSERT ON chat_threads WHEN NEW.chat_id != NEW.thread_id AND ` + selects + ` BEGIN
  UPDATE chats SET active_thread_id = NEW.thread_id WHERE id = NEW.chat_id;
  ` + recompute("NEW.thread_id", "NEW.snapshot_json") + `
END;

CREATE TRIGGER chats_thread_update AFTER UPDATE OF snapshot_json ON chat_threads
WHEN (` + selects + ` AND json_extract(OLD.snapshot_json, '$.branch.active') IS NOT 1)
  OR json_extract(OLD.snapshot_json, '$.archivedAt') IS NOT json_extract(NEW.snapshot_json, '$.archivedAt')
  OR json_extract(OLD.snapshot_json, '$.messageCount') IS NOT json_extract(NEW.snapshot_json, '$.messageCount')
  OR json_extract(OLD.snapshot_json, '$.status') IS NOT json_extract(NEW.snapshot_json, '$.status')
  OR json_extract(OLD.snapshot_json, '$.latestTurn.state') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.state')
  OR json_extract(OLD.snapshot_json, '$.latestTurn.turnId') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.turnId')
  OR json_extract(OLD.snapshot_json, '$.activeTurnId') IS NOT json_extract(NEW.snapshot_json, '$.activeTurnId')
  OR json_extract(OLD.snapshot_json, '$.interactionMode') IS NOT json_extract(NEW.snapshot_json, '$.interactionMode')
BEGIN
  UPDATE chats SET active_thread_id = NEW.thread_id WHERE id = NEW.chat_id AND ` + selects + `;
  ` + recompute("NEW.thread_id", "NEW.snapshot_json") + `
END;

-- An unsent Chat moves with its last draft activity, as before its first message.
CREATE TRIGGER chats_empty_sort_update AFTER UPDATE OF snapshot_json ON chat_threads
WHEN json_extract(OLD.snapshot_json, '$.messageCount') = 0 AND json_extract(NEW.snapshot_json, '$.messageCount') = 0
  AND json_extract(OLD.snapshot_json, '$.draftRevision') IS json_extract(NEW.snapshot_json, '$.draftRevision')
  AND json_extract(OLD.snapshot_json, '$.updatedAt') IS NOT json_extract(NEW.snapshot_json, '$.updatedAt')
BEGIN
  UPDATE chats SET sort_at = ` + chatStamp(`COALESCE(json_extract(NEW.snapshot_json, '$.updatedAt'), json_extract(NEW.snapshot_json, '$.createdAt'))`) + `
    WHERE active_thread_id = NEW.thread_id AND state = 'draft';
END;

-- Removing a Chat's own Thread removes the Chat and the Threads it still holds.
CREATE TRIGGER chats_thread_delete AFTER DELETE ON chat_threads WHEN OLD.chat_id = OLD.thread_id BEGIN
  DELETE FROM chats WHERE id = OLD.chat_id;
END;

CREATE TRIGGER chats_user_insert AFTER INSERT ON chat_messages WHEN json_extract(NEW.snapshot_json, '$.role') = 'user' BEGIN
  ` + chatSQL(sort, "NEW.thread_id") + `
END;
CREATE TRIGGER chats_user_update AFTER UPDATE ON chat_messages WHEN json_extract(NEW.snapshot_json, '$.role') = 'user' BEGIN
  ` + chatSQL(sort, "NEW.thread_id") + `
END;
-- A message removed with its Thread leaves the Chat's order to that removal.
CREATE TRIGGER chats_user_delete AFTER DELETE ON chat_messages WHEN json_extract(OLD.snapshot_json, '$.role') = 'user'
  AND EXISTS (SELECT 1 FROM chat_threads WHERE thread_id = OLD.thread_id) BEGIN
  ` + chatSQL(sort, "OLD.thread_id") + `
END;

CREATE TRIGGER chats_response_insert AFTER INSERT ON chat_messages WHEN ` + assistantContent + ` BEGIN
  UPDATE chats SET response_at = COALESCE(json_extract(NEW.snapshot_json, '$.lastContentAt'), NEW.created_at) WHERE active_thread_id = NEW.thread_id;
END;
CREATE TRIGGER chats_response_update AFTER UPDATE ON chat_messages
WHEN ` + assistantContent + ` AND length(trim(COALESCE(json_extract(OLD.snapshot_json, '$.content'), ''))) = 0 BEGIN
  UPDATE chats SET response_at = COALESCE(json_extract(NEW.snapshot_json, '$.lastContentAt'), NEW.created_at) WHERE active_thread_id = NEW.thread_id;
END;

CREATE TRIGGER chats_activity_insert AFTER INSERT ON chat_activities
WHEN json_extract(NEW.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
  ` + chatSQL(attention, "NEW.thread_id") + `
END;
CREATE TRIGGER chats_activity_update AFTER UPDATE ON chat_activities
WHEN json_extract(NEW.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
  ` + chatSQL(attention, "NEW.thread_id") + `
END;
CREATE TRIGGER chats_activity_delete AFTER DELETE ON chat_activities
WHEN json_extract(OLD.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
  ` + chatSQL(attention, "OLD.thread_id") + `
END;

CREATE TRIGGER chats_session_insert AFTER INSERT ON provider_sessions BEGIN
  ` + chatSQL(starting, "NEW.thread_id") + `
END;
CREATE TRIGGER chats_session_update AFTER UPDATE ON provider_sessions BEGIN
  ` + chatSQL(starting, "NEW.thread_id") + `
END;
CREATE TRIGGER chats_session_delete AFTER DELETE ON provider_sessions BEGIN
  ` + chatSQL(starting, "OLD.thread_id") + `
END;
`
}

// insertChatThreadLocked stores a new Thread in the Chat it belongs to: its
// parent's, its edit-version root's, or a new Chat of its own in the Thread's
// Worktree. A Thread of an existing Chat runs in that Chat's Worktree, unless it
// is an Agent Thread with a Worktree of its own.
func (s *SQLiteStorage) insertChatThreadLocked(ctx context.Context, thread *c.ChatThread, raw string, updatedAt string) error {
	var parent string
	if thread.ParentThreadID != nil {
		parent = *thread.ParentThreadID
	}
	var branch struct {
		Root string `json:"rootThreadId"`
	}
	_ = json.Unmarshal(thread.Branch, &branch)
	var chat string
	var own *string // The Worktree of an Agent Thread that does not share its Chat's.
	err := s.conn.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT chat_id FROM chat_threads WHERE thread_id=?1 AND thread_id!=?3),
		(SELECT chat_id FROM chat_threads WHERE thread_id=?2 AND thread_id!=?3), ?3)`, parent, branch.Root, thread.ID).Scan(&chat)
	if err != nil {
		return err
	}
	if chat == thread.ID {
		result, err := s.conn.ExecContext(ctx, `INSERT INTO chats(id, project_id, worktree_id, kind, state, active_thread_id, created_at, sort_at, archived_at, working)
		  SELECT ?1, w.project_id, w.id, 'provider', `+chatSQL(chatStateOf, "?2")+`, ?1,
		    COALESCE(json_extract(?2, '$.createdAt'), ?3),
		    `+chatStamp(`COALESCE(json_extract(?2, '$.updatedAt'), json_extract(?2, '$.createdAt'), ?3)`)+`,
		    json_extract(?2, '$.archivedAt'), json_extract(?2, '$.status') = 'running'
		  FROM worktrees w WHERE w.id = ?4`, thread.ID, raw, updatedAt, thread.WorktreeID)
		if err != nil {
			return err
		}
		if inserted, _ := result.RowsAffected(); inserted != 1 {
			return fmt.Errorf("Worktree %q is unavailable", thread.WorktreeID)
		}
	} else {
		var worktree string
		if err = s.conn.QueryRowContext(ctx, `SELECT worktree_id FROM chats WHERE id = ?`, chat).Scan(&worktree); err != nil {
			return err
		}
		if worktree != thread.WorktreeID {
			if thread.CreatedBy != "agent" {
				return fmt.Errorf("Thread %q must run in its Chat's Worktree", thread.ID)
			}
			own = &thread.WorktreeID
		}
	}
	_, err = s.conn.ExecContext(ctx, `INSERT INTO chat_threads(thread_id,chat_id,snapshot_json,updated_at,worktree_id) VALUES(?,?,`+storedChatThread+`,?,?)`, thread.ID, chat, raw, updatedAt, own)
	return err
}

// refreshChatsTriggers installs the current Chat triggers in place of those
// an earlier build of this version installed, and writes each listed time as
// c.ChatSortAtFormat, so Chats order by time whichever build stored them.
func (s *SQLiteStorage) refreshChatsTriggers(ctx context.Context) error {
	rows, err := s.conn.QueryContext(ctx, `SELECT name, sql FROM sqlite_schema WHERE type = 'trigger' AND name LIKE 'chats\_%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	triggers := chatsTriggers()
	var names []string
	current := true
	for rows.Next() {
		var name, statement string
		if err = rows.Scan(&name, &statement); err != nil {
			break
		}
		names = append(names, name)
		// SQLite keeps each trigger's statement as it was written.
		current = current && strings.Contains(triggers, statement+";")
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	if current && len(names) == strings.Count(triggers, "CREATE TRIGGER ") {
		return nil
	}
	return s.transaction(func() error {
		for _, name := range names {
			if _, err := s.conn.ExecContext(ctx, `DROP TRIGGER "`+name+`"`); err != nil {
				return err
			}
		}
		if _, err := s.conn.ExecContext(ctx, chatsTriggers()); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `UPDATE chats SET sort_at = `+chatStamp("sort_at")+` WHERE sort_at IS NOT `+chatStamp("sort_at"))
		return err
	})
}

// rehomeChatThreadsLocked moves the Threads of thread's Chat that no longer
// descend from it, such as Agent Threads whose parent is being removed, to the
// Chats they now belong to, so removing the Chat does not remove them.
func (s *SQLiteStorage) rehomeChatThreadsLocked(ctx context.Context, thread string) error {
	var chat string
	if err := s.conn.QueryRowContext(ctx, `SELECT chat_id FROM chat_threads WHERE thread_id = ?`, thread).Scan(&chat); err != nil {
		return err
	}
	statements := []string{
		`CREATE TEMP TABLE chat_thread_owner AS ` + chatSQL(chatThreadOwners, "chat_id = ?1"),
		// A Thread waiting on the user stays flagged in its new Chat. The
		// alias differs from the ones the flag queries use inside.
		`INSERT INTO chats(id, project_id, worktree_id, kind, state, active_thread_id, created_at, sort_at, response_at, archived_at, working, attention, starting)
		  SELECT moved.thread_id, chat.project_id, COALESCE(moved.worktree_id, chat.worktree_id), 'provider', ` + chatSQL(chatStateOf, "moved.snapshot_json") + `, moved.thread_id,
		    COALESCE(json_extract(moved.snapshot_json, '$.createdAt'), moved.updated_at), ` + chatStamp(chatSQL(chatSortOf, "moved.thread_id")) + `,
		    ` + chatSQL(chatResponseOf, "moved.thread_id") + `,
		    json_extract(moved.snapshot_json, '$.archivedAt'), json_extract(moved.snapshot_json, '$.status') = 'running',
		    ` + chatSQL(chatAttentionOf, "moved.thread_id") + `, ` + chatSQL(chatStartingOf, "moved.thread_id") + `
		  FROM temp.chat_thread_owner o JOIN chat_threads moved ON moved.thread_id = o.thread_id JOIN chats chat ON chat.id = ?1
		  WHERE o.chat_id = o.thread_id AND moved.chat_id != moved.thread_id`,
		`UPDATE chat_threads SET chat_id = (SELECT o.chat_id FROM temp.chat_thread_owner o WHERE o.thread_id = chat_threads.thread_id)
		  WHERE chat_id = ?1 AND thread_id IN (SELECT thread_id FROM temp.chat_thread_owner WHERE chat_id != ?1)`,
		// A Worktree of its own is now its Chat's.
		`UPDATE chat_threads SET worktree_id = NULL WHERE worktree_id = (SELECT worktree_id FROM chats WHERE id = chat_threads.chat_id)
		  AND thread_id IN (SELECT thread_id FROM temp.chat_thread_owner WHERE chat_id != ?1)`,
		// An Agent Thread's own view goes with it.
		`UPDATE chat_views SET chat_id = (SELECT t.chat_id FROM chat_threads t WHERE t.thread_id = chat_views.view_id)
		  WHERE chat_id = ?1 AND EXISTS (SELECT 1 FROM chat_threads t WHERE t.thread_id = chat_views.view_id AND t.chat_id != ?1)`,
		`DROP TABLE temp.chat_thread_owner`,
	}
	for _, statement := range statements {
		if _, err := s.conn.ExecContext(ctx, statement, chat); err != nil {
			_, _ = s.conn.ExecContext(ctx, `DROP TABLE IF EXISTS temp.chat_thread_owner`)
			return err
		}
	}
	return nil
}
