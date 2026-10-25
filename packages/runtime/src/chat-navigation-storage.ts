import type { DatabaseSync } from 'node:sqlite';
import {
  AGENT_HISTORY_PAGE_SIZE,
  type AgentHistoryCursor,
  ChatThreadSchema,
  ProviderSessionSchema,
  ProviderKindSchema,
  type ProviderKind,
  type ChatThread,
  type ProviderSession,
  type WorkspaceId,
} from '@hearth/contracts';

export interface ChatNavigationRow {
  thread: ChatThread;
  session?: ProviderSession;
  providerKind?: ProviderKind | null;
  permission: boolean;
  input: boolean;
  planReady: boolean;
  lastResponseAt: string | null;
  sortAt: string;
}

const pending = "json_extract(snapshot_json, '$.status') IN ('pending', 'running')";
const assistant =
  "json_extract(snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0";
// Conversation ranking follows user sends; response timestamps remain presentation metadata.
const userMessage = "json_extract(snapshot_json, '$.role') = 'user'";
const userSortAt =
  'COALESCE((SELECT MAX(created_at) FROM chat_messages WHERE thread_id = chat_navigation.thread_id AND ' +
  userMessage +
  "), (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = chat_navigation.thread_id))";
const attention = `EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
  WHERE a.thread_id = chat_navigation.thread_id AND (
    (${pending.replaceAll('snapshot_json', 'a.snapshot_json')} AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
      AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
    OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
      AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
      AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId'))))`;
const workspaceRootThread = `(
  json_extract(t.snapshot_json, '$.parentThreadId') IS NULL OR NOT EXISTS (
    SELECT 1 FROM chat_threads parent
    WHERE parent.thread_id = json_extract(t.snapshot_json, '$.parentThreadId')
      AND json_extract(parent.snapshot_json, '$.workspaceId') = json_extract(t.snapshot_json, '$.workspaceId')
  )
)`;

/** Keeps the ordered navigation projection in SQLite; triggers share source transactions. */
export class ChatNavigationStorage {
  private readonly db: DatabaseSync;
  private readonly statements = new Map<string, ReturnType<DatabaseSync['prepare']>>();
  constructor(db: DatabaseSync) {
    this.db = db;
    db.exec(`CREATE TABLE IF NOT EXISTS chat_navigation_schema (version INTEGER PRIMARY KEY);
      CREATE TEMP TABLE IF NOT EXISTS chat_navigation_open (thread_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL);
      CREATE INDEX IF NOT EXISTS temp.chat_navigation_open_workspace ON chat_navigation_open(workspace_id);`);
    if (!db.prepare('SELECT version FROM chat_navigation_schema WHERE version = 2').get()) {
      db.exec('BEGIN IMMEDIATE');
      try {
        db.exec(`
      CREATE TABLE IF NOT EXISTS chat_navigation (
        thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
        workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
        archived INTEGER NOT NULL, has_messages INTEGER NOT NULL,
        working INTEGER NOT NULL, attention INTEGER NOT NULL DEFAULT 0, starting INTEGER NOT NULL DEFAULT 0,
        sort_at TEXT NOT NULL, response_at TEXT
      );
      CREATE INDEX IF NOT EXISTS chat_navigation_order ON chat_navigation(workspace_id, archived, sort_at DESC, thread_id DESC);
      CREATE INDEX IF NOT EXISTS chat_navigation_user_message ON chat_messages(thread_id, created_at DESC) WHERE ${userMessage};
      CREATE TABLE IF NOT EXISTS chat_navigation_schema (version INTEGER PRIMARY KEY);
      DROP TRIGGER IF EXISTS chat_navigation_insert;
      DROP TRIGGER IF EXISTS chat_navigation_update;
      DROP TRIGGER IF EXISTS chat_navigation_empty_sort_update;
      DROP TRIGGER IF EXISTS chat_navigation_version_update;
      DROP TRIGGER IF EXISTS chat_navigation_response_INSERT;
      DROP TRIGGER IF EXISTS chat_navigation_response_UPDATE;
      CREATE INDEX IF NOT EXISTS chat_navigation_working ON chat_navigation(working) WHERE working = 1;
      CREATE INDEX IF NOT EXISTS chat_navigation_attention ON chat_navigation(attention) WHERE attention = 1;
      CREATE INDEX IF NOT EXISTS chat_navigation_starting ON chat_navigation(starting) WHERE starting = 1;
      CREATE INDEX IF NOT EXISTS chat_navigation_assistant ON chat_messages(thread_id, created_at DESC, message_id DESC) WHERE ${assistant};
      CREATE INDEX IF NOT EXISTS chat_navigation_pending ON chat_activities(thread_id, json_extract(snapshot_json, '$.kind'), json_extract(snapshot_json, '$.turnId')) WHERE ${pending};
      CREATE INDEX IF NOT EXISTS chat_navigation_activity ON chat_activities(thread_id, json_extract(snapshot_json, '$.kind'), json_extract(snapshot_json, '$.turnId'));
      CREATE TABLE IF NOT EXISTS chat_navigation_versions (workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, version INTEGER NOT NULL);
      CREATE TEMP TABLE IF NOT EXISTS chat_navigation_open (thread_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL);
      CREATE INDEX IF NOT EXISTS temp.chat_navigation_open_workspace ON chat_navigation_open(workspace_id);
      CREATE TRIGGER IF NOT EXISTS chat_navigation_insert AFTER INSERT ON chat_threads BEGIN
        INSERT INTO chat_navigation(thread_id, workspace_id, archived, has_messages, working, sort_at)
        VALUES (NEW.thread_id, NEW.workspace_id, json_extract(NEW.snapshot_json, '$.archivedAt') IS NOT NULL,
          json_extract(NEW.snapshot_json, '$.messageCount') > 0, json_extract(NEW.snapshot_json, '$.status') = 'running', COALESCE(json_extract(NEW.snapshot_json, '$.updatedAt'), json_extract(NEW.snapshot_json, '$.createdAt')));
      END;
      CREATE TRIGGER IF NOT EXISTS chat_navigation_update AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.branch.active') IS NOT json_extract(NEW.snapshot_json, '$.branch.active')
        OR OLD.workspace_id IS NOT NEW.workspace_id
        OR json_extract(OLD.snapshot_json, '$.archivedAt') IS NOT json_extract(NEW.snapshot_json, '$.archivedAt')
        OR json_extract(OLD.snapshot_json, '$.messageCount') IS NOT json_extract(NEW.snapshot_json, '$.messageCount')
        OR json_extract(OLD.snapshot_json, '$.status') IS NOT json_extract(NEW.snapshot_json, '$.status')
        OR json_extract(OLD.snapshot_json, '$.latestTurn.state') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.state')
        OR json_extract(OLD.snapshot_json, '$.latestTurn.turnId') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.turnId')
        OR json_extract(OLD.snapshot_json, '$.activeTurnId') IS NOT json_extract(NEW.snapshot_json, '$.activeTurnId')
        OR json_extract(OLD.snapshot_json, '$.interactionMode') IS NOT json_extract(NEW.snapshot_json, '$.interactionMode')
      BEGIN
        UPDATE chat_navigation SET workspace_id = NEW.workspace_id,
          archived = json_extract(NEW.snapshot_json, '$.archivedAt') IS NOT NULL,
          has_messages = json_extract(NEW.snapshot_json, '$.messageCount') > 0,
          working = json_extract(NEW.snapshot_json, '$.status') = 'running' WHERE thread_id = NEW.thread_id;
        UPDATE chat_navigation SET response_at = (SELECT COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at)
          FROM chat_messages WHERE thread_id = NEW.thread_id AND ${assistant} ORDER BY created_at DESC, message_id DESC LIMIT 1) WHERE thread_id = NEW.thread_id;
        UPDATE chat_navigation SET attention = ${attention},
          sort_at = ${userSortAt} WHERE thread_id = NEW.thread_id;
      END;
      -- Draft autosaves update thread metadata without changing conversation ranking.
      CREATE TRIGGER IF NOT EXISTS chat_navigation_empty_sort_update AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.messageCount') = 0
        AND json_extract(NEW.snapshot_json, '$.messageCount') = 0
        AND json_extract(OLD.snapshot_json, '$.draftRevision') IS json_extract(NEW.snapshot_json, '$.draftRevision')
        AND json_extract(OLD.snapshot_json, '$.updatedAt') IS NOT json_extract(NEW.snapshot_json, '$.updatedAt')
      BEGIN
        UPDATE chat_navigation SET sort_at = COALESCE(json_extract(NEW.snapshot_json, '$.updatedAt'), json_extract(NEW.snapshot_json, '$.createdAt'))
          WHERE thread_id = NEW.thread_id AND has_messages = 0;
      END;
      CREATE TRIGGER IF NOT EXISTS chat_navigation_version_insert AFTER INSERT ON chat_navigation BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;
      CREATE TRIGGER IF NOT EXISTS chat_branch_navigation_version AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.branch.active') IS NOT json_extract(NEW.snapshot_json, '$.branch.active') BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;
      CREATE TRIGGER IF NOT EXISTS chat_navigation_version_update AFTER UPDATE ON chat_navigation
      WHEN OLD.workspace_id IS NOT NEW.workspace_id OR OLD.archived != NEW.archived OR OLD.has_messages != NEW.has_messages OR OLD.sort_at != NEW.sort_at
      BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
        INSERT INTO chat_navigation_versions(workspace_id, version)
          SELECT OLD.workspace_id, 1 WHERE OLD.workspace_id IS NOT NEW.workspace_id
          ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;
      CREATE TRIGGER IF NOT EXISTS chat_navigation_version_delete AFTER DELETE ON chat_navigation BEGIN
        UPDATE chat_navigation_versions SET version = version + 1 WHERE workspace_id = OLD.workspace_id;
      END;
    `);
        for (const operation of ['INSERT', 'UPDATE', 'DELETE']) {
          const row = operation === 'DELETE' ? 'OLD' : 'NEW';
          db.exec(`CREATE TRIGGER IF NOT EXISTS chat_navigation_activity_${operation} AFTER ${operation} ON chat_activities
        WHEN json_extract(${row}.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
          UPDATE chat_navigation SET attention = ${attention} WHERE thread_id = ${row}.thread_id;
        END;
        CREATE TRIGGER IF NOT EXISTS chat_navigation_session_${operation} AFTER ${operation} ON provider_sessions BEGIN
          UPDATE chat_navigation SET starting = EXISTS(SELECT 1 FROM provider_sessions s WHERE s.thread_id = chat_navigation.thread_id AND json_extract(s.snapshot_json, '$.status') = 'starting') WHERE thread_id = ${row}.thread_id;
        END;`);
        }
        // Response projection is independent of the user-message ordering key.
        for (const operation of ['INSERT', 'UPDATE'])
          db.exec(`CREATE TRIGGER IF NOT EXISTS chat_navigation_response_${operation} AFTER ${operation} ON chat_messages
      WHEN ${assistant.replaceAll('snapshot_json', 'NEW.snapshot_json')} AND ${operation === 'INSERT' ? '1' : "length(trim(COALESCE(json_extract(OLD.snapshot_json, '$.content'), ''))) = 0"}
      BEGIN UPDATE chat_navigation SET response_at = COALESCE(json_extract(NEW.snapshot_json, '$.lastContentAt'), NEW.created_at) WHERE thread_id = NEW.thread_id; END;`);
        for (const operation of ['INSERT', 'UPDATE', 'DELETE']) {
          const row = operation === 'DELETE' ? 'OLD' : 'NEW';
          db.exec(`CREATE TRIGGER IF NOT EXISTS chat_navigation_user_${operation} AFTER ${operation} ON chat_messages
        WHEN json_extract(${row}.snapshot_json, '$.role') = 'user' BEGIN
          UPDATE chat_navigation SET sort_at = ${userSortAt} WHERE thread_id = ${row}.thread_id;
        END;`);
        }
        db.exec('COMMIT');
      } catch (error) {
        db.exec('ROLLBACK');
        throw error;
      }
    }
    // Repair projections written before cross-Workspace Chat moves synchronized navigation ownership.
    db.exec(`UPDATE chat_navigation
      SET workspace_id = (SELECT workspace_id FROM chat_threads WHERE chat_threads.thread_id = chat_navigation.thread_id)
      WHERE workspace_id IS NOT (SELECT workspace_id FROM chat_threads WHERE chat_threads.thread_id = chat_navigation.thread_id);`);
    // Bounded batches are also the migration checkpoint: committed rows are never rehydrated.
    const missing = db.prepare(
      'SELECT t.thread_id FROM chat_threads t LEFT JOIN chat_navigation n USING(thread_id) WHERE t.thread_id > ? AND n.thread_id IS NULL ORDER BY t.thread_id LIMIT 250',
    );
    let checkpoint = '';
    for (;;) {
      const batch = missing.all(checkpoint) as { thread_id: string }[];
      if (!batch.length) break;
      db.exec('BEGIN IMMEDIATE');
      try {
        for (const { thread_id } of batch) {
          db.prepare(
            `INSERT INTO chat_navigation(thread_id, workspace_id, archived, has_messages, working, sort_at)
            SELECT thread_id, workspace_id, json_extract(snapshot_json, '$.archivedAt') IS NOT NULL,
              json_extract(snapshot_json, '$.messageCount') > 0, json_extract(snapshot_json, '$.status') = 'running', json_extract(snapshot_json, '$.createdAt') FROM chat_threads WHERE thread_id = ?`,
          ).run(thread_id);
          this.refreshFacts(thread_id);
          this.refreshResponse(thread_id, true);
          db.prepare(`UPDATE chat_navigation SET sort_at = ${userSortAt} WHERE thread_id = ?`).run(
            thread_id,
          );
        }
        db.exec('COMMIT');
        checkpoint = batch.at(-1)!.thread_id;
      } catch (error) {
        db.exec('ROLLBACK');
        throw error;
      }
    }

    // Upgrade existing projections atomically once; source conversations are never rewritten.
    if (!db.prepare('SELECT version FROM chat_navigation_schema WHERE version = 1').get()) {
      db.exec('BEGIN IMMEDIATE');
      try {
        db.exec(
          `DROP INDEX IF EXISTS chat_navigation_history; UPDATE chat_navigation SET sort_at = ${userSortAt}; INSERT INTO chat_navigation_schema VALUES (1);`,
        );
        db.exec('COMMIT');
      } catch (error) {
        db.exec('ROLLBACK');
        throw error;
      }
    }
    db.exec('INSERT OR IGNORE INTO chat_navigation_schema VALUES (2)');
  }

  /** Updates status membership only on semantic events, not text deltas. */
  refreshFacts(threadId: string): void {
    this.statement(
      `UPDATE chat_navigation SET
      attention = ${attention},
      starting = EXISTS(SELECT 1 FROM provider_sessions WHERE thread_id = ? AND json_extract(snapshot_json, '$.status') = 'starting')
      WHERE thread_id = ?`,
    ).run(threadId, threadId);
  }

  /** Coalesces response metadata without changing conversation ordering. */
  refreshResponse(threadId: string, _settle: boolean): void {
    this.statement(
      `UPDATE chat_navigation SET response_at = (SELECT COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at)
      FROM chat_messages WHERE thread_id = ? AND ${assistant} ORDER BY created_at DESC, message_id DESC LIMIT 1) WHERE thread_id = ?`,
    ).run(threadId, threadId);
  }

  /** Replaces the small set of open bindings without persisting view state in history. */
  setOpen(workspaceId: WorkspaceId, threadIds: readonly string[]): void {
    this.statement('DELETE FROM chat_navigation_open WHERE workspace_id = ?').run(workspaceId);
    const insert = this.statement('INSERT OR REPLACE INTO chat_navigation_open VALUES (?, ?)');
    for (const id of threadIds) insert.run(id, workspaceId);
    this.statement(
      'INSERT INTO chat_navigation_versions VALUES (?, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1',
    ).run(workspaceId);
  }

  /** Reads the generation used to notify Renderer projections of ordering changes. */
  version(workspaceId: WorkspaceId): number {
    return (
      (
        this.statement('SELECT version FROM chat_navigation_versions WHERE workspace_id = ?').get(
          workspaceId,
        ) as { version: number } | undefined
      )?.version ?? 0
    );
  }

  /** Reuses the fixed SQL shapes to avoid compiling and collecting a statement per update. */
  private statement(sql: string): ReturnType<DatabaseSync['prepare']> {
    let statement = this.statements.get(sql);
    if (!statement) {
      statement = this.db.prepare(sql);
      if (this.statements.size >= 16) this.statements.delete(this.statements.keys().next().value!);
      this.statements.set(sql, statement);
    }
    return statement;
  }

  /** Hydrates one Workspace's Chat summaries in one ordered query. */
  private read(where: string, args: (string | number)[], limit?: number): ChatNavigationRow[] {
    const rows = this.statement(
      `SELECT t.snapshot_json AS thread, s.snapshot_json AS session, p.kind AS provider_kind, n.sort_at, n.response_at,
      EXISTS(SELECT 1 FROM chat_activities a WHERE a.thread_id = t.thread_id AND ${pending} AND json_extract(a.snapshot_json, '$.kind') = 'approval' AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId'))) AS permission,
      EXISTS(SELECT 1 FROM chat_activities a WHERE a.thread_id = t.thread_id AND ${pending} AND json_extract(a.snapshot_json, '$.kind') = 'user-input' AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId'))) AS input,
      (json_extract(t.snapshot_json, '$.pendingPlanRequest.id') IS NOT NULL) AS plan
      FROM chat_navigation n JOIN chat_threads t USING(thread_id) LEFT JOIN provider_sessions s USING(thread_id)
      LEFT JOIN chat_navigation_open o ON o.thread_id = n.thread_id AND o.workspace_id = n.workspace_id
      LEFT JOIN provider_instances p ON p.instance_id = json_extract(t.snapshot_json, '$.providerInstanceId')
      WHERE COALESCE(json_extract(t.snapshot_json, '$.branch.active'), 1) = 1 AND n.archived = 0 AND ${workspaceRootThread} AND (n.has_messages = 1 OR o.thread_id IS NOT NULL) AND ${where}
      ORDER BY n.sort_at DESC, n.thread_id DESC ${limit === undefined ? '' : 'LIMIT ?'}`,
    ).all(...args, ...(limit === undefined ? [] : [limit])) as {
      thread: string;
      session: string | null;
      provider_kind: string | null;
      sort_at: string;
      response_at: string | null;
      permission: number;
      input: number;
      plan: number;
    }[];
    return rows.map((row) => ({
      thread: ChatThreadSchema.parse(JSON.parse(row.thread)),
      session: row.session ? ProviderSessionSchema.parse(JSON.parse(row.session)) : undefined,
      providerKind: row.provider_kind ? ProviderKindSchema.parse(row.provider_kind) : null,
      permission: Boolean(row.permission),
      input: Boolean(row.input),
      planReady: Boolean(row.plan),
      lastResponseAt: row.response_at,
      sortAt: row.sort_at,
    }));
  }

  /** Hydrates one changed Thread without enumerating its Workspace. */
  get(threadId: string): ChatNavigationRow | undefined {
    return this.read('n.thread_id = ?', [threadId], 1)[0];
  }

  /** The indexed candidate union avoids scanning settled history to discover active sessions. */
  listActive(): ChatNavigationRow[] {
    return this.read(
      `n.thread_id IN (SELECT thread_id FROM chat_navigation WHERE working = 1 UNION SELECT thread_id FROM chat_navigation WHERE attention = 1 UNION SELECT thread_id FROM chat_navigation WHERE starting = 1 UNION SELECT thread_id FROM chat_navigation_open)`,
      [],
    );
  }

  /** Uses the ranking index and a lookahead row instead of hydrating the full Workspace. */
  listPage(
    workspaceId: WorkspaceId,
    cursor?: AgentHistoryCursor,
  ): {
    rows: ChatNavigationRow[];
    nextCursor: AgentHistoryCursor | null;
  } {
    const candidates = this.read(
      'n.workspace_id = ?' + (cursor ? ' AND (n.sort_at, n.thread_id) < (?, ?)' : ''),
      cursor ? [workspaceId, cursor.sortAt, cursor.threadId] : [workspaceId],
      AGENT_HISTORY_PAGE_SIZE + 1,
    );
    const rows = candidates.slice(0, AGENT_HISTORY_PAGE_SIZE);
    const last = rows.at(-1);
    return {
      rows,
      nextCursor:
        candidates.length > AGENT_HISTORY_PAGE_SIZE && last
          ? { sortAt: last.sortAt, threadId: last.thread.id }
          : null,
    };
  }

  /** Reads every eligible Chat for one Workspace in the same order used by the Sidebar. */
  list(workspaceId: WorkspaceId): ChatNavigationRow[] {
    return this.read('n.workspace_id = ?', [workspaceId]);
  }
}
