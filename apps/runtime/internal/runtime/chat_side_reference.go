package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Each accepted question owns a frozen view until dispatch settles. Entries
// live outside the public timeline and queued questions survive a restart.
// A question's cut numbers it among the questions of its parent; versions
// name the range of cuts that saw them.
const sideReferenceTables = `
CREATE TABLE IF NOT EXISTS chat_side_references (
 cut INTEGER PRIMARY KEY AUTOINCREMENT, command_id TEXT UNIQUE NOT NULL,
 thread_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE,
 parent_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE, failed_ids TEXT, retry_revision INTEGER
);
CREATE INDEX IF NOT EXISTS chat_side_references_thread ON chat_side_references(thread_id);
CREATE INDEX IF NOT EXISTS chat_side_references_parent ON chat_side_references(parent_id,cut);
CREATE TABLE IF NOT EXISTS chat_side_versions (
 parent_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE, source TEXT NOT NULL, item_id TEXT NOT NULL,
 first_cut INTEGER NOT NULL, last_cut INTEGER NOT NULL, snapshot_json TEXT,
 PRIMARY KEY(parent_id,source,item_id,last_cut)
) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS chat_side_release_cut AFTER DELETE ON chat_side_references BEGIN
 DELETE FROM chat_side_versions WHERE parent_id=OLD.parent_id AND OLD.cut BETWEEN first_cut AND last_cut
 AND NOT EXISTS (SELECT 1 FROM chat_side_references WHERE parent_id=OLD.parent_id AND cut BETWEEN first_cut AND last_cut);
END;`

// Preserve an item's previous value only on its first mutation after a question.
// All outstanding questions that saw that value share one version. A NULL
// version hides an item inserted after those questions were accepted.
func sideReferenceSchema() string {
	schema := sideReferenceTables
	for _, item := range []struct{ table, key string }{{"chat_messages", "message_id"}, {"chat_activities", "activity_id"}} {
		for _, change := range []struct{ event, timing, row, snapshot string }{
			{"INSERT", "AFTER", "NEW", "NULL"}, {"UPDATE", "BEFORE", "OLD", "OLD.snapshot_json"}, {"DELETE", "BEFORE", "OLD", "OLD.snapshot_json"},
		} {
			sql := strings.NewReplacer("@table", item.table, "@key", item.key, "@event", change.event, "@timing", change.timing, "@row", change.row, "@snapshot", change.snapshot)
			schema += sql.Replace(`
CREATE TRIGGER IF NOT EXISTS @table_side_@event @timing @event ON @table
WHEN EXISTS (SELECT 1 FROM chat_side_references WHERE parent_id=@row.thread_id)
BEGIN
 INSERT INTO chat_side_versions(parent_id,source,item_id,first_cut,last_cut,snapshot_json)
 SELECT @row.thread_id,'@table',@row.@key,min(cut),max(cut),@snapshot FROM chat_side_references
 WHERE parent_id=@row.thread_id AND cut>coalesce((SELECT max(last_cut) FROM chat_side_versions
 WHERE parent_id=@row.thread_id AND source='@table' AND item_id=@row.@key),0)
 HAVING count(*)>0;
END;`)
		}
	}
	return schema
}

// captureSideReferenceLocked runs inside the submission transaction, before
// any later tool delta or streamed message can replace a parent's projection.
func (s *SQLiteStorage) captureSideReferenceLocked(thread *c.ChatThread, input c.ChatSendInput) error {
	parent := *thread.ParentThreadID
	command := input.CommandID
	ctx := context.Background()
	// Recovery restores the original draft. Its unchanged revision identifies a
	// retry even though the composer assigns a fresh command and message ID.
	if input.ExpectedDraftRevision != nil && input.ComposerDraft != nil {
		result, err := s.conn.ExecContext(ctx, `UPDATE chat_side_references SET command_id=?,retry_revision=NULL
		WHERE thread_id=? AND parent_id=? AND retry_revision=? AND EXISTS
		(SELECT 1 FROM chat_composer_submissions sub WHERE sub.command_id=chat_side_references.command_id
		AND json_extract(sub.snapshot_json,'$.content')=? AND coalesce(json_extract(sub.snapshot_json,'$.document'),'null')=coalesce(json(nullif(?,'')),'null'))`,
			command, thread.ID, parent, *input.ExpectedDraftRevision, input.Content, string(input.Document))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n > 0 {
			return err
		}
	}
	_, err := s.conn.ExecContext(ctx, `INSERT INTO chat_side_references(command_id,thread_id,parent_id,failed_ids)
 SELECT ?,?,thread_id,json_extract(snapshot_json,'$.failedComposerMessageIds') FROM chat_threads WHERE thread_id=?`, command, thread.ID, parent)
	return err
}

const liveReferenceItems = `WITH boundary AS (SELECT thread_id AS parent_id,json_extract(snapshot_json,'$.failedComposerMessageIds') AS failed_ids FROM chat_threads WHERE thread_id=?),
messages AS (SELECT message_id,snapshot_json FROM chat_messages JOIN boundary ON thread_id=parent_id),
activities AS (SELECT activity_id,snapshot_json FROM chat_activities JOIN boundary ON thread_id=parent_id) ` + referenceProjection

// Untouched items can still be read directly from the parent. An item's first
// mutation after the cutoff recorded exactly the version this question saw.
func frozenReferenceSource(table, key string) string {
	return fmt.Sprintf(`SELECT %[2]s,snapshot_json FROM %[1]s JOIN boundary ON thread_id=parent_id
 WHERE NOT EXISTS (SELECT 1 FROM versions WHERE source='%[1]s' AND item_id=%[2]s)
 UNION ALL SELECT item_id,snapshot_json FROM versions WHERE source='%[1]s' AND snapshot_json IS NOT NULL`, table, key)
}

var frozenReferenceItems = `WITH boundary AS (SELECT cut AS id,parent_id,failed_ids FROM chat_side_references WHERE command_id=?),
versions AS NOT MATERIALIZED (SELECT v.* FROM chat_side_versions v JOIN boundary b ON v.parent_id=b.parent_id AND b.id BETWEEN first_cut AND last_cut),
messages AS (` + frozenReferenceSource("chat_messages", "message_id") + `),
activities AS (` + frozenReferenceSource("chat_activities", "activity_id") + `) ` + referenceProjection

// referenceToolDetail is what an activity says of itself, such as the output of a
// command, wherever its Provider's events left it.
const referenceToolDetail = `coalesce(nullif(json_extract(snapshot_json,'$.detail'),''), json_extract(snapshot_json,'$.payload.detail'),
	             json_extract(snapshot_json,'$.payload.outputDelta'), json_extract(snapshot_json,'$.payload.aggregatedOutput'),
	             json_extract(snapshot_json,'$.payload.data.item.aggregatedOutput'),
	             json_extract(snapshot_json,'$.payload.data.params.item.aggregatedOutput'))`

// referenceProjection makes one list of what was said and done in a Chat. An
// entry's body is all of it; a tool call's summary names only what was called,
// and its files are those it changed. The list of a Turn's changed files is no
// call, and has nothing to read.
const referenceProjection = `SELECT 'message:' || message_id AS id, CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) AS ordinal,
	 CASE WHEN json_extract(snapshot_json,'$.source')='agent-notification' THEN 'agent-notification' ELSE json_extract(snapshot_json,'$.role') END AS kind, coalesce(json_extract(snapshot_json,'$.source'),'') AS source, coalesce(json_extract(snapshot_json,'$.status'),'') AS status,
	 concat_ws(char(10), nullif(json_extract(snapshot_json,'$.content'),''),
     (SELECT group_concat('Image: ' || coalesce(json_extract(value,'$.name'),'image'),char(10)) FROM json_each(snapshot_json,'$.document.images')),
     (SELECT group_concat('File: ' || coalesce(json_extract(value,'$.name'),'file'),char(10)) FROM json_each(snapshot_json,'$.document.files')),
     (SELECT group_concat('Context: ' || json_extract(value,'$.label') ||
        CASE WHEN json_extract(value,'$.kind')='` + c.ChatContextChat + `' THEN ' (Hearth chat, threadId: ' || json_extract(value,'$.threadId') || ')' ELSE '' END,char(10)) FROM json_each(snapshot_json,'$.document.contexts')),
     CASE WHEN coalesce(json_array_length(snapshot_json,'$.document.images'),0)=0 THEN
        (SELECT group_concat('Image: ' || value,char(10)) FROM json_each(snapshot_json,'$.codexImageNames')) END) AS body,
	 '' AS summary, NULL AS files, json_extract(snapshot_json,'$.createdAt') AS created FROM messages
	 WHERE message_id NOT IN (
	      SELECT value FROM boundary,json_each(boundary.failed_ids)
	 ) AND (json_extract(snapshot_json,'$.role')='user' OR
	 (json_extract(snapshot_json,'$.role')='assistant' AND coalesce(nullif(json_extract(snapshot_json,'$.stream'),''),'assistant')='assistant'))
	 UNION ALL
	 SELECT 'activity:' || activity_id, CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER),json_extract(snapshot_json,'$.kind'),'',
	 coalesce(json_extract(snapshot_json,'$.status'),''),
	 trim(concat_ws(char(10),
	    json_extract(snapshot_json,'$.title'), json_extract(snapshot_json,'$.payload.target'),
	    CASE WHEN json_extract(snapshot_json,'$.kind')='user-input' THEN json_extract(snapshot_json,'$.interaction.questions') END,
	    CASE WHEN json_extract(snapshot_json,'$.kind')='user-input' THEN json_extract(snapshot_json,'$.payload.answers') END,
	    CASE WHEN json_extract(snapshot_json,'$.kind')='approval' THEN json_extract(snapshot_json,'$.interaction.description') END,
	    CASE WHEN json_extract(snapshot_json,'$.kind')='tool' THEN json_extract(snapshot_json,'$.payload.input') END,
	    ` + referenceToolDetail + `,
	    CASE WHEN json_extract(snapshot_json,'$.payload.type') IN ('mcpToolCall','dynamicToolCall') AND json_array_length(snapshot_json,'$.tool.results')>0
	         THEN (SELECT group_concat(coalesce(nullif(json_extract(value,'$.text'),''),json_extract(value,'$.uri')),char(10)) FROM json_each(snapshot_json,'$.tool.results'))
	         ELSE coalesce(json_extract(snapshot_json,'$.payload.result'),json_extract(snapshot_json,'$.payload.output')) END,
	    json_extract(snapshot_json,'$.payload.error'), json_extract(snapshot_json,'$.payload.decision'),
	    CASE WHEN json_extract(snapshot_json,'$.payload.exitCode') IS NOT NULL
	         THEN 'Exit code: ' || json_extract(snapshot_json,'$.payload.exitCode') END)),
	 concat_ws(': ',nullif(json_extract(snapshot_json,'$.title'),''),nullif(nullif(json_extract(snapshot_json,'$.payload.target'),''),json_extract(snapshot_json,'$.title'))),
	 (SELECT json_group_array(json_extract(value,'$.path')) FROM json_each(snapshot_json,'$.tool.changes')),
	 json_extract(snapshot_json,'$.createdAt')
	 FROM activities WHERE json_extract(snapshot_json,'$.kind') IN ('tool','approval','user-input','error')
	 AND coalesce(json_extract(snapshot_json,'$.eventType'),'')<>'` + c.ChatTurnDiffUpdated + `'`

// Verify the frozen reader belongs to this question before dispatch.
func (s *SQLiteStorage) checkSideReference(thread c.ChatThread, command string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var one int
	return s.conn.QueryRowContext(context.Background(), `SELECT 1 FROM chat_side_references WHERE thread_id=? AND command_id=? AND parent_id=?`, thread.ID, command, *thread.ParentThreadID).Scan(&one)
}

// recordHistoryBoundary keeps the last reply of a session, which ends what comes
// before the Chat's next message. It is empty if that place is unknown.
func (s *SQLiteStorage) recordHistoryBoundary(ctx context.Context, thread, session, assistant string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=json_set(snapshot_json,
 '$.lastAssistantUuid',?)
 WHERE thread_id=? AND json_extract(snapshot_json,'$.resumeCursor.threadId')=?`, assistant, thread, session)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("Provider session changed before completion")
	}
	return err
}

// settleClaudeRewind records that the session itself now ends where the Chat
// went back to, so resuming it needs no cut.
func (s *SQLiteStorage) settleClaudeRewind(ctx context.Context, thread, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=json_remove(snapshot_json,'$.claudeRewind')
 WHERE thread_id=? AND json_extract(snapshot_json,'$.resumeCursor.threadId')=?`, thread, session)
	return err
}
