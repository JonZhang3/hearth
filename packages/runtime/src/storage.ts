import { SidebarStorage } from './sidebar-storage.ts';
import { checkStorageIntegrity } from './storage-maintenance.ts';
import { visibleFileChangeActivities } from '@hearth/core/file-change-evidence';
import { TurnDiffStore } from './turn-diff-store.ts';
import { hasChatDraftContent } from '@hearth/core/chat-draft';
import { extractProposedPlan } from '@hearth/core/chat-plan';
import { createHash, randomUUID } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import { dirname } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import {
  ApplicationSessionSchema,
  CHAT_SNAPSHOT_ACTIVITY_LIMIT,
  CHAT_SNAPSHOT_MESSAGE_LIMIT,
  ChatActivitySchema,
  ChatActivityPageCursorSchema,
  ChatAgentDescriptorSchema,
  ChatAgentExecutionSchema,
  ChatCommandIdSchema,
  ChatComposerSubmissionSchema,
  type ChatComposerSubmission,
  type ChatSendInput,
  type ChatSubmissionRestoreInput,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ChatTurnConfigurationSchema,
  ChatQueuedMessageSchema,
  DEFAULT_COMMIT_MESSAGE_PROMPT,
  ProjectAutomaticIconSchema,
  ProjectIconPreferenceSchema,
  ProjectIdSchema,
  ProjectSchema,
  ProjectHostBindingSchema,
  ProjectHostBindingIdSchema,
  executionHostKey,
  ScriptDefinitionSchema,
  ScriptIdSchema,
  ProviderApplicationSettingsSchema,
  ProviderAccountIdSchema,
  ProviderManagedAccountSummarySchema,
  ProviderInstanceConfigSchema,
  ProviderModelCatalogSchema,
  ProviderSessionSchema,
  ProviderSnapshotCacheSchema,
  SshConnectionProfileIdSchema,
  SshTargetSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  WorkspaceSchema,
  WorkspaceSessionSchema,
  type ApplicationSession,
  type ChatActivity,
  type ChatAgentDescriptor,
  type ChatAgentDetailSnapshot,
  type ChatAgentPageOptions,
  type ChatCommandId,
  type ChatMessage,
  type ChatMessageId,
  type ChatThread,
  type ChatThreadSnapshot,
  type ChatQueuedMessage,
  type ChatQueueActionInput,
  type Project,
  type ProjectHostBinding,
  type ProjectHostBindingId,
  type ExecutionHost,
  type ProjectAutomaticIcon,
  type ProjectIconPreference,
  type ProjectId,
  type ProjectWithWorkspaces,
  type ScriptDefinition,
  type ScriptId,
  type ProviderInstanceConfig,
  type ProviderInstanceId,
  type ProviderAccountId,
  type ProviderManagedAccountSummary,
  type ProviderApplicationSettings,
  type ProviderModelCatalog,
  type ProviderSession,
  type ProviderSnapshotCache,
  type SshConnectionProfileId,
  type SshTarget,
  type ThreadId,
  type TurnId,
  type Workspace,
  type WorkspaceId,
  type WorkspaceSession,
  type TerminalAgentKind,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import { ChatNavigationStorage } from './chat-navigation-storage.ts';
import { isChatSystemMessage } from './chat-system-message.ts';
import { providerHistoryAccountScope } from './provider-history-scope.ts';
import { migrateProjectHosts } from './project-host-migration.ts';

export interface StoredProviderAccount extends ProviderManagedAccountSummary {
  authPath: string;
}

export interface StoredCodexResetAttempt {
  providerInstanceId: ProviderInstanceId;
  accountId: ProviderAccountId | null;
  requestId: string;
  offerRevision: string;
  createdAt: string;
}

/**
 * Identifies former built-in prompts so they can be upgraded without replacing user-authored prompts.
 * The fixed rules now live only in the commit-message prompt builder, so the stored default stays empty.
 */
const RETIRED_DEFAULT_COMMIT_MESSAGE_PROMPTS = new Set([
  [
    'Return one JSON object with exactly two string fields: "subject" and "body".',
    'The subject must be imperative, specific, at most 72 characters, and have no trailing period.',
    'The body may be empty. When present, explain why the change was made instead of repeating the patch. Do not include Git trailers. Do not wrap the JSON in Markdown.',
  ].join('\n'),
  [
    'Write a concise Git commit message that accurately describes the supplied changes.',
    'Explain the reason for the changes when useful, without repeating the patch or adding Git trailers.',
  ].join('\n'),
]);

export interface TerminalAgentRecoveryRecord {
  workspaceId: string;
  tabId: string;
  paneId: string;
  agentKind: TerminalAgentKind;
  metadata?: {
    /** Captures Provider ownership so recovery cannot switch to the currently selected account. */
    providerInstanceId?: ProviderInstanceId;
    providerAccountId?: ProviderAccountId | null;
    customTitle?: string;
    title?: string;
    titleSource?: 'native' | 'prompt';
    titleReadState?: 'pending' | 'consumed';
    modelId?: string;
    lastResponseAt?: string;
  };
  providerSessionId: string;
  sessionFile?: string;
  cwd: string;
  config: Record<string, string>;
  status: 'live' | 'quit' | 'claimed' | 'failed';
  capturedAt: string;
  updatedAt: string;
}

export interface ProviderHistoryBinding {
  providerInstanceId: string;
  providerAccountId: ProviderAccountId | null;
  nativeSessionId: string;
  threadId: ThreadId;
  synchronizedAt: string;
  activatedAt: string | null;
  nativeUpdatedAt: string | null;
  lastSyncError: string | null;
}

export interface ChatCommandReceipt {
  commandId: ChatCommandId;
  threadId: ThreadId;
  sequence: number;
  acceptedAt: string;
  disposition?: 'started' | 'queued';
}

export interface ChatAgentCommand {
  id: string;
  parentThreadId: ThreadId;
  threadId: ThreadId;
  rootThreadId?: ThreadId;
  rootTurnId?: TurnId;
  ownerTurnId?: TurnId;
  kind?: 'task' | 'notification';
  prompt: string;
  status: 'pending' | 'running' | 'done' | 'failed' | 'canceled';
  createdAt: string;
  updatedAt: string;
}

interface ChatAgentCommandRow {
  command_id: string;
  parent_thread_id: string;
  thread_id: string;
  root_thread_id: string | null;
  root_turn_id: string | null;
  owner_turn_id: string | null;
  kind: 'task' | 'notification';
  prompt: string;
  status: ChatAgentCommand['status'];
  created_at: string;
  updated_at: string;
}

const CHAT_AGENT_COMMAND_SELECT =
  'SELECT command_id, parent_thread_id, thread_id, root_thread_id, root_turn_id, owner_turn_id, kind, prompt, status, created_at, updated_at FROM chat_agent_commands';

function chatAgentCommandFromRow(row: ChatAgentCommandRow): ChatAgentCommand {
  return {
    id: row.command_id,
    parentThreadId: ThreadIdSchema.parse(row.parent_thread_id),
    threadId: ThreadIdSchema.parse(row.thread_id),
    ...(row.root_thread_id ? { rootThreadId: ThreadIdSchema.parse(row.root_thread_id) } : {}),
    ...(row.root_turn_id ? { rootTurnId: TurnIdSchema.parse(row.root_turn_id) } : {}),
    ...(row.owner_turn_id ? { ownerTurnId: TurnIdSchema.parse(row.owner_turn_id) } : {}),
    kind: row.kind ?? 'task',
    prompt: row.prompt,
    status: row.status,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

interface ProjectRow {
  id: string;
  name: string;
  root_path: string;
  vcs: string;
  created_at: string;
  updated_at: string;
  work_root_name: string | null;
  icon_preference_json: string;
  automatic_icon_json: string | null;
}

interface ScriptRow {
  working_directory: string;
  id: string;
  project_id: string;
  name: string;
  command: string;
  created_at: string;
  updated_at: string;
}

interface WorkspaceRow {
  id: string;
  project_id: string;
  binding_id: string;
  path: string;
  branch: string | null;
  head: string | null;
  is_main_worktree: number;
  availability: string;
  display_name: string | null;
}

/** Owns the SQLite implementation for durable Hearth product and recovery state. */
export class RuntimeStorage {
  private readonly agentListeners = new Set<
    (agent: ChatAgentDescriptor, item?: ChatMessage | ChatActivity) => void
  >();

  onAgentProjection(
    listener: (agent: ChatAgentDescriptor, item?: ChatMessage | ChatActivity) => void,
  ): () => void {
    this.agentListeners.add(listener);
    return () => {
      this.agentListeners.delete(listener);
    };
  }

  readonly turnDiffs: TurnDiffStore;
  private readonly database: DatabaseSync;
  readonly navigation: ChatNavigationStorage;
  readonly sidebar: SidebarStorage;
  private readonly agentTimelineBackfilled = new Set<ThreadId>();

  private readonly path: string;

  constructor(path: string) {
    this.path = path;
    this.turnDiffs = new TurnDiffStore(path === ':memory:' ? path : `${path}.turn-diffs.sqlite`);
    if (path !== ':memory:') mkdirSync(dirname(path), { recursive: true });
    this.database = new DatabaseSync(path);
    this.database.exec(
      'PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;',
    );
    this.migrate();
    this.database.exec(`
      CREATE INDEX IF NOT EXISTS chat_child_messages_ordinal ON chat_provider_agent_messages(parent_thread_id, agent_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), message_id);
      CREATE INDEX IF NOT EXISTS chat_child_activities_ordinal ON chat_provider_agent_activities(parent_thread_id, agent_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), activity_id);
    `);
    // Additive indexes also benefit existing databases without changing their data format.
    this.database.exec(`
      CREATE INDEX IF NOT EXISTS chat_events_thread_sequence ON chat_events(thread_id, sequence);
      CREATE INDEX IF NOT EXISTS chat_messages_thread_ordinal ON chat_messages(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, message_id);
      CREATE INDEX IF NOT EXISTS chat_activities_thread_ordinal ON chat_activities(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, activity_id);
      CREATE INDEX IF NOT EXISTS chat_agent_execution_turn ON chat_activities(
        thread_id, json_extract(snapshot_json, '$.logicalTurnId'), CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER))
        WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution';
      CREATE INDEX IF NOT EXISTS chat_messages_user_ordinal ON chat_messages(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER))
        WHERE json_extract(snapshot_json, '$.role') = 'user'
          AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification';
    `);
    this.navigation = new ChatNavigationStorage(this.database);
    this.sidebar = new SidebarStorage(this.database);
  }

  /** Stores local integration state; credentials must be encrypted by Main before persistence. */
  readIntegrationState(id: string): unknown {
    const row = this.database
      .prepare('SELECT value_json FROM integration_state WHERE id = ?')
      .get(id) as { value_json: string } | undefined;
    return row ? JSON.parse(row.value_json) : undefined;
  }

  writeIntegrationState(id: string, value: unknown): void {
    this.database
      .prepare(
        'INSERT INTO integration_state(id,value_json) VALUES (?,?) ON CONFLICT(id) DO UPDATE SET value_json=excluded.value_json',
      )
      .run(id, JSON.stringify(value));
  }

  /** Creates the current schema once, without carrying forward any prior version's upgrade path. */
  private migrate(): void {
    // SQLite requires foreign keys disabled before a transaction when rebuilding a referenced table.
    this.database.exec('PRAGMA foreign_keys = OFF');
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.database.exec(`
        CREATE TABLE IF NOT EXISTS schema_migrations (
          version INTEGER PRIMARY KEY,
          applied_at TEXT NOT NULL
        );
      `);

      const appliedVersions = this.database
        .prepare('SELECT version FROM schema_migrations ORDER BY version')
        .all() as Array<{ version: number }>;
      const unsupportedVersions = appliedVersions
        .map(({ version }) => version)
        .filter((version) => version < 1 || version > 25);
      if (unsupportedVersions.length > 0) {
        throw new Error(
          `Unsupported Hearth SQLite schema migration version(s): ${unsupportedVersions.join(', ')}.`,
        );
      }

      if (appliedVersions.length === 0) {
        this.database.exec(`
          CREATE TABLE provider_instances (
            instance_id TEXT PRIMARY KEY,
            kind TEXT NOT NULL,
            display_name TEXT NOT NULL,
            enabled INTEGER NOT NULL,
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE projects (
            id TEXT PRIMARY KEY,
            name TEXT NOT NULL,
            root_path TEXT NOT NULL UNIQUE,
            vcs TEXT NOT NULL CHECK (vcs IN ('git', 'none')),
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            work_root_name TEXT,
            icon_preference_json TEXT NOT NULL DEFAULT '{"kind":"automatic"}',
            automatic_icon_json TEXT
          );
          CREATE TABLE workspaces (
            id TEXT PRIMARY KEY,
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            path TEXT NOT NULL UNIQUE,
            branch TEXT,
            head TEXT,
            is_main_worktree INTEGER NOT NULL,
            availability TEXT NOT NULL CHECK (availability IN ('available', 'unavailable')),
            display_name TEXT
          );
          CREATE TABLE workspace_sessions (
            workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE application_session (
            singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE ssh_targets (
            id TEXT PRIMARY KEY,
            source TEXT NOT NULL CHECK (source IN ('ssh-config', 'manual')),
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE terminal_agent_recovery (
            workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
            tab_id TEXT NOT NULL,
            pane_id TEXT NOT NULL,
            agent_kind TEXT NOT NULL CHECK (agent_kind IN ('codex', 'claude', 'pi', 'opencode')),
            provider_session_id TEXT NOT NULL,
            session_file TEXT,
            cwd TEXT NOT NULL,
            config_json TEXT NOT NULL,
            status TEXT NOT NULL CHECK (status IN ('live', 'quit', 'claimed', 'failed')),
            captured_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            metadata_json TEXT,
            PRIMARY KEY(workspace_id, tab_id, pane_id)
          );
          CREATE TABLE provider_application_settings (
            singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
            settings_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE provider_model_catalogs (
            instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            kind TEXT NOT NULL,
            config_fingerprint TEXT NOT NULL,
            models_json TEXT NOT NULL,
            discovered_at TEXT NOT NULL
          );
          CREATE TABLE provider_snapshot_cache (
            instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            kind TEXT NOT NULL,
            config_fingerprint TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            checked_at TEXT NOT NULL
          );
          CREATE TABLE chat_threads (
            thread_id TEXT PRIMARY KEY,
            workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE chat_messages (
            message_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE INDEX chat_messages_thread_created
            ON chat_messages(thread_id, created_at, message_id);
          CREATE TABLE chat_activities (
            activity_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE INDEX chat_activities_thread_created
            ON chat_activities(thread_id, created_at, activity_id);
          CREATE TABLE chat_events (
            sequence INTEGER PRIMARY KEY AUTOINCREMENT,
            event_id TEXT NOT NULL UNIQUE,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            event_type TEXT NOT NULL,
            payload_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            command_id TEXT
          );
          CREATE INDEX chat_events_command ON chat_events(command_id);
          CREATE TABLE provider_sessions (
            thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE provider_turns (
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            turn_id TEXT NOT NULL,
            status TEXT NOT NULL,
            native_refs_json TEXT,
            created_at TEXT NOT NULL,
            PRIMARY KEY(thread_id, turn_id)
          );
          CREATE TABLE provider_history_imports (
            provider_instance_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            thread_id TEXT NOT NULL UNIQUE REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            synchronized_at TEXT NOT NULL,
            activated_at TEXT,
            native_updated_at TEXT,
            last_sync_error TEXT,
            PRIMARY KEY(provider_instance_id, native_session_id)
          );
          CREATE TABLE provider_history_items (
            provider_instance_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            native_item_key TEXT NOT NULL,
            projection_kind TEXT NOT NULL,
            projection_id TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, native_session_id, native_item_key),
            FOREIGN KEY(provider_instance_id, native_session_id) REFERENCES provider_history_imports(provider_instance_id, native_session_id) ON DELETE CASCADE
          );
          CREATE TABLE chat_command_receipts (
            command_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            result_sequence INTEGER NOT NULL,
            accepted_at TEXT NOT NULL
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (1, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 2)) {
        this.database.exec(`
          CREATE INDEX IF NOT EXISTS chat_threads_parent
            ON chat_threads(json_extract(snapshot_json, '$.parentThreadId'));
          CREATE TABLE IF NOT EXISTS chat_agent_commands (
            command_id TEXT PRIMARY KEY,
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            prompt TEXT NOT NULL,
            status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'done', 'failed', 'canceled')),
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE INDEX IF NOT EXISTS chat_agent_commands_thread_status
            ON chat_agent_commands(thread_id, status, created_at, command_id);
          CREATE TABLE IF NOT EXISTS chat_agent_notifications (
            notification_key TEXT PRIMARY KEY,
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            child_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            created_at TEXT NOT NULL
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (2, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 3)) {
        this.database.exec(`
          CREATE TABLE IF NOT EXISTS chat_provider_agents (
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            agent_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id)
          );
          CREATE INDEX IF NOT EXISTS chat_provider_agents_parent_updated
            ON chat_provider_agents(parent_thread_id, updated_at, agent_id);
          CREATE TABLE IF NOT EXISTS chat_provider_agent_messages (
            parent_thread_id TEXT NOT NULL,
            agent_id TEXT NOT NULL,
            message_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id, message_id),
            FOREIGN KEY(parent_thread_id, agent_id)
              REFERENCES chat_provider_agents(parent_thread_id, agent_id) ON DELETE CASCADE
          );
          CREATE INDEX IF NOT EXISTS chat_provider_agent_messages_order
            ON chat_provider_agent_messages(parent_thread_id, agent_id, created_at, message_id);
          CREATE TABLE IF NOT EXISTS chat_provider_agent_activities (
            parent_thread_id TEXT NOT NULL,
            agent_id TEXT NOT NULL,
            activity_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id, activity_id),
            FOREIGN KEY(parent_thread_id, agent_id)
              REFERENCES chat_provider_agents(parent_thread_id, agent_id) ON DELETE CASCADE
          );
          CREATE INDEX IF NOT EXISTS chat_provider_agent_activities_order
            ON chat_provider_agent_activities(parent_thread_id, agent_id, created_at, activity_id);
          INSERT INTO schema_migrations(version, applied_at) VALUES (3, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 4)) {
        this.database.exec(`
          ALTER TABLE chat_agent_commands ADD COLUMN root_thread_id TEXT;
          ALTER TABLE chat_agent_commands ADD COLUMN root_turn_id TEXT;
          ALTER TABLE chat_agent_commands ADD COLUMN owner_turn_id TEXT;
          ALTER TABLE chat_agent_commands ADD COLUMN kind TEXT NOT NULL DEFAULT 'task'
            CHECK (kind IN ('task', 'notification'));
          CREATE INDEX IF NOT EXISTS chat_agent_commands_owner_turn
            ON chat_agent_commands(parent_thread_id, owner_turn_id, status, created_at, command_id);
          CREATE INDEX IF NOT EXISTS chat_agent_commands_root_turn
            ON chat_agent_commands(root_thread_id, root_turn_id, status, created_at, command_id);
          INSERT INTO schema_migrations(version, applied_at) VALUES (4, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 5)) {
        this.repairSystemInjectedChatHistory();
        this.database.exec(
          "INSERT INTO schema_migrations(version, applied_at) VALUES (5, datetime('now'));",
        );
      }
      if (!appliedVersions.some(({ version }) => version === 6)) {
        this.database.exec(`
          CREATE TABLE provider_accounts (
            account_id TEXT PRIMARY KEY,
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            provider_kind TEXT NOT NULL CHECK (provider_kind IN ('codex', 'claude')),
            snapshot_json TEXT NOT NULL,
            auth_path TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE INDEX provider_accounts_instance_updated
            ON provider_accounts(provider_instance_id, updated_at DESC, account_id);
          CREATE TABLE provider_account_selections (
            provider_instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            account_id TEXT,
            updated_at TEXT NOT NULL
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (6, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 7)) {
        this.database.exec(`
          CREATE TABLE provider_history_imports_v7 (
            provider_instance_id TEXT NOT NULL,
            provider_account_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            thread_id TEXT NOT NULL UNIQUE REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            synchronized_at TEXT NOT NULL,
            activated_at TEXT,
            native_updated_at TEXT,
            last_sync_error TEXT,
            PRIMARY KEY(provider_instance_id, provider_account_id, native_session_id)
          );
          INSERT INTO provider_history_imports_v7(
            provider_instance_id, provider_account_id, native_session_id, thread_id,
            synchronized_at, activated_at, native_updated_at, last_sync_error
          )
          SELECT history.provider_instance_id,
            CASE json_extract(session.snapshot_json, '$.provider')
              WHEN 'codex' THEN COALESCE(json_extract(session.snapshot_json, '$.providerAccountId'), '')
              ELSE '' END,
            history.native_session_id, history.thread_id, history.synchronized_at,
            history.activated_at, history.native_updated_at, history.last_sync_error
          FROM provider_history_imports AS history
          LEFT JOIN provider_sessions AS session ON session.thread_id = history.thread_id;
          CREATE TABLE provider_history_items_v7 (
            provider_instance_id TEXT NOT NULL,
            provider_account_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            native_item_key TEXT NOT NULL,
            projection_kind TEXT NOT NULL,
            projection_id TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, provider_account_id, native_session_id, native_item_key),
            FOREIGN KEY(provider_instance_id, provider_account_id, native_session_id)
              REFERENCES provider_history_imports_v7(provider_instance_id, provider_account_id, native_session_id)
              ON DELETE CASCADE
          );
          INSERT INTO provider_history_items_v7(
            provider_instance_id, provider_account_id, native_session_id,
            native_item_key, projection_kind, projection_id
          )
          SELECT item.provider_instance_id,
            CASE json_extract(session.snapshot_json, '$.provider')
              WHEN 'codex' THEN COALESCE(json_extract(session.snapshot_json, '$.providerAccountId'), '')
              ELSE '' END,
            item.native_session_id, item.native_item_key, item.projection_kind, item.projection_id
          FROM provider_history_items AS item
          JOIN provider_history_imports AS history
            ON history.provider_instance_id = item.provider_instance_id
            AND history.native_session_id = item.native_session_id
          LEFT JOIN provider_sessions AS session ON session.thread_id = history.thread_id;
          DROP TABLE provider_history_items;
          DROP TABLE provider_history_imports;
          ALTER TABLE provider_history_imports_v7 RENAME TO provider_history_imports;
          ALTER TABLE provider_history_items_v7 RENAME TO provider_history_items;
          INSERT INTO schema_migrations(version, applied_at) VALUES (7, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 8)) {
        this.database.exec(`
          CREATE TABLE project_scripts (
            id TEXT PRIMARY KEY,
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            name TEXT NOT NULL,
            command TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE INDEX project_scripts_project_created
            ON project_scripts(project_id, created_at);
          INSERT INTO schema_migrations(version, applied_at) VALUES (8, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 9)) {
        const scriptColumns = this.database
          .prepare('PRAGMA table_info(project_scripts)')
          .all() as Array<{ name: string }>;
        if (scriptColumns.some(({ name }) => name === 'kind')) {
          this.database.exec(`
            CREATE TABLE project_scripts_v9 (
              id TEXT PRIMARY KEY,
              project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
              name TEXT NOT NULL,
              command TEXT NOT NULL,
              created_at TEXT NOT NULL,
              updated_at TEXT NOT NULL
            );
            INSERT INTO project_scripts_v9(id, project_id, name, command, created_at, updated_at)
              SELECT id, project_id, name, command, created_at, updated_at FROM project_scripts;
            DROP TABLE project_scripts;
            ALTER TABLE project_scripts_v9 RENAME TO project_scripts;
            CREATE INDEX project_scripts_project_created
              ON project_scripts(project_id, created_at);
          `);
        }
        this.database.exec(
          "INSERT INTO schema_migrations(version, applied_at) VALUES (9, datetime('now'))",
        );
      }
      if (!appliedVersions.some(({ version }) => version === 10)) {
        this.database.exec(`
          CREATE TABLE provider_codex_reset_attempts (
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            provider_account_id TEXT NOT NULL,
            request_id TEXT NOT NULL,
            offer_revision TEXT NOT NULL,
            created_at TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, provider_account_id)
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (10, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 11)) {
        this.database.exec(`
          CREATE TABLE chat_composer_submissions (
            command_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            message_id TEXT NOT NULL UNIQUE,
            fingerprint TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            original_json TEXT
          );
          CREATE INDEX chat_composer_submissions_thread ON chat_composer_submissions(thread_id);
          INSERT INTO schema_migrations(version, applied_at) VALUES (11, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 12))
        migrateProjectHosts(this.database);
      if (!appliedVersions.some(({ version }) => version === 13)) {
        // Directory identity is host-scoped in bindings; equal paths on different hosts are valid.
        this.database.exec(`
          CREATE TABLE projects_host_scoped (
            id TEXT PRIMARY KEY, name TEXT NOT NULL, root_path TEXT NOT NULL,
            vcs TEXT NOT NULL CHECK (vcs IN ('git', 'none')),
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL, work_root_name TEXT,
            icon_preference_json TEXT NOT NULL DEFAULT '{"kind":"automatic"}', automatic_icon_json TEXT
          );
          INSERT INTO projects_host_scoped SELECT id, name, root_path, vcs, created_at,
            updated_at, work_root_name, icon_preference_json, automatic_icon_json FROM projects;
          DROP TABLE projects;
          ALTER TABLE projects_host_scoped RENAME TO projects;
          INSERT INTO schema_migrations(version, applied_at) VALUES (13, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 14)) {
        this.database.exec(`
          CREATE TABLE detached_remote_workspaces (
            binding_id TEXT NOT NULL REFERENCES project_host_bindings(id) ON DELETE CASCADE,
            path TEXT NOT NULL, PRIMARY KEY(binding_id, path)
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (14, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 15)) {
        this.database.exec(`
          CREATE INDEX chat_threads_branch_root ON chat_threads(json_extract(snapshot_json, '$.branch.rootThreadId'));
          INSERT INTO schema_migrations(version, applied_at) VALUES (15, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 16)) {
        this.database.exec(`
          CREATE TABLE mcp_associations (
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            target TEXT NOT NULL, name TEXT NOT NULL, group_id TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, target, name)
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (16, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 17)) {
        this.database.exec(`
          ALTER TABLE mcp_associations ADD COLUMN fingerprint TEXT;
          CREATE TABLE mcp_edit_operations (id TEXT PRIMARY KEY, state_json TEXT NOT NULL);
          INSERT INTO schema_migrations(version, applied_at) VALUES (17, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 18)) {
        this.database.exec(`CREATE TABLE managed_mcp (id TEXT PRIMARY KEY, encrypted TEXT NOT NULL);
          INSERT INTO schema_migrations(version, applied_at) VALUES (18, datetime('now'));`);
      }
      if (!appliedVersions.some(({ version }) => version === 19)) {
        const rows = this.database
          .prepare(
            "SELECT snapshot_json FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'opencode.diff.updated' ORDER BY updated_at, created_at, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), activity_id",
          )
          .all() as Array<{ snapshot_json: string }>;
        const activities = rows.map((row) =>
          ChatActivitySchema.parse(JSON.parse(row.snapshot_json)),
        );
        const visible = visibleFileChangeActivities(activities);
        this.database.exec(
          "DELETE FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'opencode.diff.updated'",
        );
        const insert = this.database.prepare('INSERT INTO chat_activities VALUES (?,?,?,?,?)');
        for (const activity of visible) {
          const properties = activity.payload.properties as Record<string, unknown>;
          const scope =
            typeof properties.sessionID === 'string'
              ? `session:${properties.sessionID}:diff`
              : undefined;
          const canonical = scope
            ? {
                ...activity,
                id: `${activity.threadId}:session:${scope}`,
                itemId: scope,
                payload: { ...activity.payload, diffScope: scope },
              }
            : activity;
          insert.run(
            canonical.id,
            canonical.threadId,
            JSON.stringify(canonical),
            canonical.createdAt,
            canonical.updatedAt,
          );
        }
        this.database.exec(
          "INSERT INTO schema_migrations(version, applied_at) VALUES (19, datetime('now'))",
        );
      }
      if (!appliedVersions.some(({ version }) => version === 20)) {
        this.database.exec(`
          CREATE TABLE IF NOT EXISTS simulator_thread_state (
            thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (20, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 21)) {
        this.database.exec(`
          CREATE TABLE IF NOT EXISTS simulator_device_generations (
            device_id TEXT PRIMARY KEY,
            generation INTEGER NOT NULL
          );
          INSERT INTO simulator_device_generations(device_id, generation)
          SELECT json_extract(attachment.value, '$.deviceId'),
                 MAX(CAST(json_extract(attachment.value, '$.generation') AS INTEGER))
          FROM simulator_thread_state, json_each(snapshot_json, '$.attachments') AS attachment
          WHERE json_type(attachment.value, '$.deviceId') = 'text'
            AND json_type(attachment.value, '$.generation') = 'integer'
          GROUP BY json_extract(attachment.value, '$.deviceId')
          ON CONFLICT(device_id) DO UPDATE SET generation = MAX(generation, excluded.generation);
          INSERT INTO schema_migrations(version, applied_at) VALUES (21, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 22)) {
        this.database.exec(`
          ALTER TABLE project_scripts ADD COLUMN working_directory TEXT NOT NULL DEFAULT '.';
          INSERT INTO schema_migrations(version, applied_at) VALUES (22, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 23)) {
        this.database.exec(`
          CREATE TABLE IF NOT EXISTS sidebar_project_order (id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE, position INTEGER NOT NULL);
          CREATE TABLE IF NOT EXISTS sidebar_workspace_order (id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, position INTEGER NOT NULL);
          INSERT OR IGNORE INTO sidebar_project_order(id, position) SELECT id, ROW_NUMBER() OVER (ORDER BY created_at, rowid) FROM projects;
          INSERT OR IGNORE INTO sidebar_workspace_order(id, position) SELECT id, ROW_NUMBER() OVER (PARTITION BY project_id ORDER BY is_main_worktree DESC, path) FROM workspaces;
          CREATE TRIGGER IF NOT EXISTS sidebar_project_added AFTER INSERT ON projects BEGIN
            INSERT INTO sidebar_project_order(id, position) VALUES (NEW.id, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_project_order));
          END;
          CREATE TRIGGER IF NOT EXISTS sidebar_workspace_added AFTER INSERT ON workspaces BEGIN
            INSERT INTO sidebar_workspace_order(id, position) VALUES (NEW.id, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_workspace_order));
          END;
          CREATE TABLE IF NOT EXISTS sidebar_pins (
            kind TEXT NOT NULL, target_id TEXT NOT NULL, position INTEGER NOT NULL,
            project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
            workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
            PRIMARY KEY(kind, target_id),
            CHECK ((kind = 'project' AND project_id = target_id AND workspace_id IS NULL)
              OR (kind = 'workspace' AND workspace_id = target_id AND project_id IS NULL))
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (23, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 24)) {
        this.database.exec(`
          CREATE TABLE IF NOT EXISTS integration_state (id TEXT PRIMARY KEY, value_json TEXT NOT NULL);
          INSERT INTO schema_migrations(version, applied_at) VALUES (24, datetime('now'));
        `);
      }
      if (!appliedVersions.some(({ version }) => version === 25)) {
        this.database.exec(`
          CREATE TABLE removed_local_workspaces (
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            path TEXT NOT NULL, PRIMARY KEY(project_id, path)
          );
          INSERT INTO schema_migrations(version, applied_at) VALUES (25, datetime('now'));
        `);
      }
      if (appliedVersions.length < 25 && this.database.prepare('PRAGMA foreign_key_check').get())
        throw new Error('Hearth SQLite migration left invalid foreign key references.');
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    } finally {
      this.database.exec('PRAGMA foreign_keys = ON');
    }
  }

  /** Allocate durable device generations independently of Thread/attachment deletion. */
  nextSimulatorGeneration(deviceId: string, previous = 0): number {
    const row = this.database
      .prepare(
        `
      INSERT INTO simulator_device_generations(device_id, generation) VALUES (?, ?)
      ON CONFLICT(device_id) DO UPDATE SET generation = MAX(generation + 1, excluded.generation)
      RETURNING generation
    `,
      )
      .get(deviceId, previous + 1) as { generation: number };
    return row.generation;
  }

  /** Stores reconnectable intent only; native handles and process identities must remain transient. */
  saveSimulatorState(threadId: string, state: unknown): void {
    this.database
      .prepare(
        'INSERT INTO simulator_thread_state(thread_id, snapshot_json) VALUES (?, ?) ON CONFLICT(thread_id) DO UPDATE SET snapshot_json = excluded.snapshot_json',
      )
      .run(threadId, JSON.stringify(state));
  }

  listSimulatorStates(): Array<{ threadId: string; state: unknown }> {
    const rows = this.database
      .prepare('SELECT thread_id, snapshot_json FROM simulator_thread_state')
      .all() as Array<{ thread_id: string; snapshot_json: string }>;
    return rows.map((row) => ({ threadId: row.thread_id, state: JSON.parse(row.snapshot_json) }));
  }

  /** Repairs historical Provider replays that exposed internal continuation prompts as user turns. */
  private repairSystemInjectedChatHistory(): void {
    const rows = this.database
      .prepare(
        `SELECT message_id, thread_id, snapshot_json FROM chat_messages
         ORDER BY thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, message_id`,
      )
      .all() as Array<{ message_id: string; thread_id: string; snapshot_json: string }>;
    const visibleTurnByThread = new Map<string, TurnId>();
    const visibleTurnStartedAt = new Map<string, string>();
    const continuationOwners = new Map<string, TurnId>();
    const visibleUserCounts = new Map<string, number>();
    const affectedThreads = new Set<string>();
    const updateMessage = this.database.prepare(
      'UPDATE chat_messages SET snapshot_json = ? WHERE message_id = ?',
    );

    for (const row of rows) {
      const message = ChatMessageSchema.parse(JSON.parse(row.snapshot_json));
      const continuationKey = message.turnId ? `${row.thread_id}\0${message.turnId}` : undefined;
      if (message.role === 'user' && isChatSystemMessage(message.content)) {
        affectedThreads.add(row.thread_id);
        const logicalTurnId =
          visibleTurnByThread.get(row.thread_id) ?? message.logicalTurnId ?? message.turnId;
        const repaired = ChatMessageSchema.parse({
          ...message,
          source: 'agent-notification',
          ...(logicalTurnId ? { logicalTurnId } : {}),
        });
        updateMessage.run(JSON.stringify(repaired), row.message_id);
        if (continuationKey && logicalTurnId)
          continuationOwners.set(continuationKey, logicalTurnId);
        continue;
      }
      if (message.role === 'user') {
        const logicalTurnId = message.logicalTurnId ?? message.turnId;
        if (logicalTurnId) {
          visibleTurnByThread.set(row.thread_id, logicalTurnId);
          visibleTurnStartedAt.set(`${row.thread_id}\0${logicalTurnId}`, message.createdAt);
        }
        visibleUserCounts.set(row.thread_id, (visibleUserCounts.get(row.thread_id) ?? 0) + 1);
        continue;
      }
      const logicalTurnId = continuationKey ? continuationOwners.get(continuationKey) : undefined;
      if (!logicalTurnId || message.logicalTurnId === logicalTurnId) continue;
      updateMessage.run(
        JSON.stringify(ChatMessageSchema.parse({ ...message, logicalTurnId })),
        row.message_id,
      );
    }

    const activityRows = this.database
      .prepare('SELECT activity_id, thread_id, snapshot_json FROM chat_activities')
      .all() as Array<{ activity_id: string; thread_id: string; snapshot_json: string }>;
    const updateActivity = this.database.prepare(
      'UPDATE chat_activities SET snapshot_json = ? WHERE activity_id = ?',
    );
    for (const row of activityRows) {
      const activity = ChatActivitySchema.parse(JSON.parse(row.snapshot_json));
      const logicalTurnId = activity.turnId
        ? continuationOwners.get(`${row.thread_id}\0${activity.turnId}`)
        : undefined;
      if (!logicalTurnId || activity.logicalTurnId === logicalTurnId) continue;
      updateActivity.run(
        JSON.stringify(ChatActivitySchema.parse({ ...activity, logicalTurnId })),
        row.activity_id,
      );
    }

    const threadRows = this.database
      .prepare('SELECT thread_id, snapshot_json FROM chat_threads')
      .all() as Array<{ thread_id: string; snapshot_json: string }>;
    const updateThread = this.database.prepare(
      'UPDATE chat_threads SET snapshot_json = ? WHERE thread_id = ?',
    );
    for (const row of threadRows) {
      if (!affectedThreads.has(row.thread_id)) continue;
      const thread = ChatThreadSchema.parse(JSON.parse(row.snapshot_json));
      const latestOwner = thread.latestTurn
        ? continuationOwners.get(`${row.thread_id}\0${thread.latestTurn.turnId}`)
        : undefined;
      const agentOwner = thread.agentTurn
        ? continuationOwners.get(`${row.thread_id}\0${thread.agentTurn.logicalTurnId}`)
        : undefined;
      const repaired = ChatThreadSchema.parse({
        ...thread,
        messageCount: visibleUserCounts.get(row.thread_id) ?? 0,
        latestTurn:
          thread.latestTurn && latestOwner
            ? {
                ...thread.latestTurn,
                turnId: latestOwner,
                requestedAt:
                  visibleTurnStartedAt.get(`${row.thread_id}\0${latestOwner}`) ??
                  thread.latestTurn.requestedAt,
                startedAt:
                  visibleTurnStartedAt.get(`${row.thread_id}\0${latestOwner}`) ??
                  thread.latestTurn.startedAt,
              }
            : thread.latestTurn,
        agentTurn:
          thread.agentTurn && agentOwner
            ? { ...thread.agentTurn, logicalTurnId: agentOwner }
            : thread.agentTurn,
      });
      if (JSON.stringify(repaired) !== JSON.stringify(thread))
        updateThread.run(JSON.stringify(repaired), row.thread_id);
    }
  }

  /** Stores provenance only; credentials remain in each Provider's native configuration. */
  saveMcpAssociation(providerId: string, target: string, name: string, groupId: string): void {
    this.database
      .prepare(
        `INSERT INTO mcp_associations(provider_instance_id,target,name,group_id)
      VALUES (?,?,?,?) ON CONFLICT(provider_instance_id,target,name) DO UPDATE SET group_id=excluded.group_id`,
      )
      .run(providerId, target, name, groupId);
  }
  getMcpAssociation(providerId: string, target: string, name: string): string | undefined {
    return (
      this.database
        .prepare(
          'SELECT group_id FROM mcp_associations WHERE provider_instance_id=? AND target=? AND name=?',
        )
        .get(providerId, target, name) as { group_id: string } | undefined
    )?.group_id;
  }
  listMcpAssociations(): import('./mcp-edit.ts').McpAssociation[] {
    return this.database
      .prepare(
        'SELECT provider_instance_id AS providerId, target, name, group_id AS groupId, fingerprint FROM mcp_associations',
      )
      .all() as unknown as import('./mcp-edit.ts').McpAssociation[];
  }
  fingerprintMcpAssociation(providerId: string, target: string, name: string, value: string): void {
    this.database
      .prepare(
        'UPDATE mcp_associations SET fingerprint=? WHERE provider_instance_id=? AND target=? AND name=?',
      )
      .run(value, providerId, target, name);
  }
  removeMcpAssociation(providerId: string, target: string, name: string): void {
    this.database
      .prepare('DELETE FROM mcp_associations WHERE provider_instance_id=? AND target=? AND name=?')
      .run(providerId, target, name);
  }
  listManagedMcp(): Array<{ id: string; encrypted: string }> {
    return this.database.prepare('SELECT id, encrypted FROM managed_mcp').all() as Array<{
      id: string;
      encrypted: string;
    }>;
  }
  saveManagedMcp(id: string, encrypted: string): void {
    this.database
      .prepare(
        'INSERT INTO managed_mcp(id,encrypted) VALUES (?,?) ON CONFLICT(id) DO UPDATE SET encrypted=excluded.encrypted',
      )
      .run(id, encrypted);
  }
  removeManagedMcp(id: string): void {
    this.database.prepare('DELETE FROM managed_mcp WHERE id=?').run(id);
  }
  listMcpEditOperations(): string[] {
    return (
      this.database.prepare('SELECT state_json FROM mcp_edit_operations').all() as Array<{
        state_json: string;
      }>
    ).map((row) => row.state_json);
  }
  saveMcpEditOperation(id: string, value: string): void {
    this.database
      .prepare(
        'INSERT INTO mcp_edit_operations(id,state_json) VALUES (?,?) ON CONFLICT(id) DO UPDATE SET state_json=excluded.state_json',
      )
      .run(id, value);
  }
  removeMcpEditOperation(id: string): void {
    this.database.prepare('DELETE FROM mcp_edit_operations WHERE id=?').run(id);
  }

  upsertProvider(config: ProviderInstanceConfig): void {
    this.database
      .prepare(
        `
      INSERT INTO provider_instances(instance_id, kind, display_name, enabled, config_json, updated_at)
      VALUES (?, ?, ?, ?, ?, ?)
      ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind, display_name=excluded.display_name,
        enabled=excluded.enabled, config_json=excluded.config_json, updated_at=excluded.updated_at
    `,
      )
      .run(
        config.instanceId,
        config.kind,
        config.displayName,
        config.enabled ? 1 : 0,
        JSON.stringify(config),
        new Date().toISOString(),
      );
  }

  /** Inserts a default Provider without replacing an existing user configuration. */
  insertProviderIfMissing(config: ProviderInstanceConfig): void {
    this.database
      .prepare(
        `
      INSERT OR IGNORE INTO provider_instances(instance_id, kind, display_name, enabled, config_json, updated_at)
      VALUES (?, ?, ?, ?, ?, ?)
    `,
      )
      .run(
        config.instanceId,
        config.kind,
        config.displayName,
        config.enabled ? 1 : 0,
        JSON.stringify(config),
        new Date().toISOString(),
      );
  }

  listProviders(): ProviderInstanceConfig[] {
    const rows = this.database
      .prepare('SELECT config_json FROM provider_instances ORDER BY instance_id')
      .all() as Array<{ config_json: string }>;
    return rows.map((row) => ProviderInstanceConfigSchema.parse(JSON.parse(row.config_json)));
  }

  deleteProvider(instanceId: string): boolean {
    return (
      this.database.prepare('DELETE FROM provider_instances WHERE instance_id = ?').run(instanceId)
        .changes > 0
    );
  }

  /** Returns managed accounts for one Provider instance without exposing their auth paths. */
  listProviderAccounts(instanceId: string): StoredProviderAccount[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json, auth_path FROM provider_accounts
         WHERE provider_instance_id = ? ORDER BY updated_at DESC, account_id`,
      )
      .all(instanceId) as Array<{ snapshot_json: string; auth_path: string }>;
    return rows.flatMap((row) => {
      try {
        return [parseProviderAccountRow(row)];
      } catch {
        return [];
      }
    });
  }

  getProviderAccount(accountId: ProviderAccountId): StoredProviderAccount | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json, auth_path FROM provider_accounts WHERE account_id = ?')
      .get(accountId) as { snapshot_json: string; auth_path: string } | undefined;
    return row ? parseProviderAccountRow(row) : undefined;
  }

  saveProviderAccount(account: StoredProviderAccount): StoredProviderAccount {
    const { authPath, ...candidate } = account;
    const summary = ProviderManagedAccountSummarySchema.parse(candidate);
    if (!authPath.trim()) throw new Error('Provider account auth path is required.');
    this.database
      .prepare(
        `INSERT INTO provider_accounts(
          account_id, provider_instance_id, provider_kind, snapshot_json, auth_path, created_at, updated_at
        ) VALUES (?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(account_id) DO UPDATE SET
          provider_instance_id=excluded.provider_instance_id,
          provider_kind=excluded.provider_kind,
          snapshot_json=excluded.snapshot_json,
          auth_path=excluded.auth_path,
          updated_at=excluded.updated_at`,
      )
      .run(
        summary.accountId,
        summary.providerInstanceId,
        summary.provider,
        JSON.stringify(summary),
        authPath,
        summary.createdAt,
        summary.updatedAt,
      );
    return { ...summary, authPath };
  }

  deleteProviderAccount(accountId: ProviderAccountId): boolean {
    this.database
      .prepare('DELETE FROM provider_codex_reset_attempts WHERE provider_account_id = ?')
      .run(accountId);
    return (
      this.database.prepare('DELETE FROM provider_accounts WHERE account_id = ?').run(accountId)
        .changes > 0
    );
  }

  getCodexResetAttempt(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): StoredCodexResetAttempt | undefined {
    const row = this.database
      .prepare(
        `SELECT request_id, offer_revision, created_at
         FROM provider_codex_reset_attempts
         WHERE provider_instance_id = ? AND provider_account_id = ?`,
      )
      .get(providerInstanceId, accountId ?? '') as
      { request_id: string; offer_revision: string; created_at: string } | undefined;
    return row
      ? {
          providerInstanceId,
          accountId,
          requestId: row.request_id,
          offerRevision: row.offer_revision,
          createdAt: row.created_at,
        }
      : undefined;
  }

  saveCodexResetAttempt(attempt: StoredCodexResetAttempt): void {
    this.database
      .prepare(
        `INSERT INTO provider_codex_reset_attempts(
          provider_instance_id, provider_account_id, request_id, offer_revision, created_at
        ) VALUES (?, ?, ?, ?, ?)
        ON CONFLICT(provider_instance_id, provider_account_id) DO UPDATE SET
          request_id=excluded.request_id,
          offer_revision=excluded.offer_revision,
          created_at=excluded.created_at`,
      )
      .run(
        attempt.providerInstanceId,
        attempt.accountId ?? '',
        attempt.requestId,
        attempt.offerRevision,
        attempt.createdAt,
      );
  }

  deleteCodexResetAttempt(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): void {
    this.database
      .prepare(
        `DELETE FROM provider_codex_reset_attempts
         WHERE provider_instance_id = ? AND provider_account_id = ?`,
      )
      .run(providerInstanceId, accountId ?? '');
  }

  getProviderAccountSelection(instanceId: string): ProviderAccountId | null {
    const row = this.database
      .prepare('SELECT account_id FROM provider_account_selections WHERE provider_instance_id = ?')
      .get(instanceId) as { account_id: string | null } | undefined;
    if (!row?.account_id) return null;
    const parsed = ProviderAccountIdSchema.safeParse(row.account_id);
    return parsed.success ? parsed.data : null;
  }

  saveProviderAccountSelection(
    instanceId: string,
    accountId: ProviderAccountId | null,
  ): ProviderAccountId | null {
    this.database
      .prepare(
        `INSERT INTO provider_account_selections(provider_instance_id, account_id, updated_at)
         VALUES (?, ?, ?)
         ON CONFLICT(provider_instance_id) DO UPDATE SET
           account_id=excluded.account_id, updated_at=excluded.updated_at`,
      )
      .run(instanceId, accountId, new Date().toISOString());
    return accountId;
  }

  /** Returns a validated cached model catalog and ignores malformed durable data. */
  getProviderModelCatalog(instanceId: string): ProviderModelCatalog | undefined {
    const row = this.database
      .prepare(
        'SELECT kind, config_fingerprint, models_json, discovered_at FROM provider_model_catalogs WHERE instance_id = ?',
      )
      .get(instanceId) as
      | { kind: string; config_fingerprint: string; models_json: string; discovered_at: string }
      | undefined;
    if (!row) return undefined;
    try {
      const parsed = ProviderModelCatalogSchema.safeParse({
        instanceId,
        kind: row.kind,
        configFingerprint: row.config_fingerprint,
        models: JSON.parse(row.models_json),
        discoveredAt: row.discovered_at,
      });
      return parsed.success ? parsed.data : undefined;
    } catch {
      return undefined;
    }
  }

  /** Atomically replaces one Provider model catalog after successful discovery. */
  saveProviderModelCatalog(catalog: ProviderModelCatalog): ProviderModelCatalog {
    const value = ProviderModelCatalogSchema.parse(catalog);
    this.database
      .prepare(
        `
        INSERT INTO provider_model_catalogs(instance_id, kind, config_fingerprint, models_json, discovered_at)
        VALUES (?, ?, ?, ?, ?)
        ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind,
          config_fingerprint=excluded.config_fingerprint, models_json=excluded.models_json,
          discovered_at=excluded.discovered_at
      `,
      )
      .run(
        value.instanceId,
        value.kind,
        value.configFingerprint,
        JSON.stringify(value.models),
        value.discoveredAt,
      );
    return value;
  }

  /** Returns a validated full Provider snapshot and ignores malformed durable data. */
  getProviderSnapshotCache(instanceId: string): ProviderSnapshotCache | undefined {
    const row = this.database
      .prepare(
        'SELECT kind, config_fingerprint, snapshot_json, checked_at FROM provider_snapshot_cache WHERE instance_id = ?',
      )
      .get(instanceId) as
      | { kind: string; config_fingerprint: string; snapshot_json: string; checked_at: string }
      | undefined;
    if (!row) return undefined;
    try {
      const parsed = ProviderSnapshotCacheSchema.safeParse({
        instanceId,
        kind: row.kind,
        configFingerprint: row.config_fingerprint,
        snapshot: JSON.parse(row.snapshot_json),
        checkedAt: row.checked_at,
      });
      return parsed.success ? parsed.data : undefined;
    } catch {
      return undefined;
    }
  }

  /** Atomically replaces one cached full Provider snapshot. */
  saveProviderSnapshotCache(cache: ProviderSnapshotCache): ProviderSnapshotCache {
    const value = ProviderSnapshotCacheSchema.parse(cache);
    this.database
      .prepare(
        `
      INSERT INTO provider_snapshot_cache(instance_id, kind, config_fingerprint, snapshot_json, checked_at)
      VALUES (?, ?, ?, ?, ?)
      ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind,
        config_fingerprint=excluded.config_fingerprint, snapshot_json=excluded.snapshot_json,
        checked_at=excluded.checked_at
    `,
      )
      .run(
        value.instanceId,
        value.kind,
        value.configFingerprint,
        JSON.stringify(value.snapshot),
        value.checkedAt,
      );
    return value;
  }

  /** Returns application-wide Provider settings with schema defaults for new profiles. */
  getProviderApplicationSettings(): ProviderApplicationSettings {
    const row = this.database
      .prepare('SELECT settings_json FROM provider_application_settings WHERE singleton_id = 1')
      .get() as { settings_json: string } | undefined;
    if (!row) return ProviderApplicationSettingsSchema.parse({});
    try {
      const settings = ProviderApplicationSettingsSchema.parse(JSON.parse(row.settings_json));
      if (!RETIRED_DEFAULT_COMMIT_MESSAGE_PROMPTS.has(settings.commitMessagePrompt))
        return settings;
      const migrated = { ...settings, commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT };
      try {
        return this.saveProviderApplicationSettings(migrated);
      } catch {
        return migrated;
      }
    } catch {
      return ProviderApplicationSettingsSchema.parse({});
    }
  }

  /** Persists the validated singleton Provider settings document. */
  saveProviderApplicationSettings(
    settings: ProviderApplicationSettings,
  ): ProviderApplicationSettings {
    const value = ProviderApplicationSettingsSchema.parse(settings);
    this.database
      .prepare(
        `
      INSERT INTO provider_application_settings(singleton_id, settings_json, updated_at) VALUES (1, ?, ?)
      ON CONFLICT(singleton_id) DO UPDATE SET settings_json=excluded.settings_json, updated_at=excluded.updated_at
    `,
      )
      .run(JSON.stringify(value), new Date().toISOString());
    return value;
  }

  findProjectByRootPath(rootPath: string): Project | undefined {
    const row = this.database
      .prepare(
        "SELECT p.* FROM projects p JOIN project_host_bindings b ON b.project_id = p.id WHERE b.host_key = 'local' AND b.root_path = ?",
      )
      .get(rootPath) as ProjectRow | undefined;
    return row ? this.decodeProject(row) : undefined;
  }

  /** Keeps Project bindings and their Workspace projections consistent across partial failures. */
  projectHostTransaction<T>(operation: () => T): T {
    this.database.exec('SAVEPOINT project_host_projection');
    try {
      const result = operation();
      this.database.exec('RELEASE project_host_projection');
      return result;
    } catch (error) {
      this.database.exec('ROLLBACK TO project_host_projection');
      this.database.exec('RELEASE project_host_projection');
      throw error;
    }
  }

  getRemoteEventCursor(hostId: string): { incarnation: string; sequence: number } | undefined {
    return this.database
      .prepare('SELECT incarnation, sequence FROM remote_event_cursors WHERE host_id = ?')
      .get(hostId) as { incarnation: string; sequence: number } | undefined;
  }
  saveRemoteEventCursor(hostId: string, incarnation: string, sequence: number): void {
    this.database
      .prepare(
        'INSERT INTO remote_event_cursors(host_id, incarnation, sequence) VALUES (?, ?, ?) ON CONFLICT(host_id) DO UPDATE SET incarnation=excluded.incarnation, sequence=excluded.sequence',
      )
      .run(hostId, incarnation, sequence);
  }

  /** Remote projections explicitly omit the local binding; their paths belong to the SSH host. */
  saveProject(
    project: Omit<Project, 'iconPreference' | 'automaticIcon'> &
      Partial<Pick<Project, 'iconPreference' | 'automaticIcon'>>,
    localBinding = true,
  ): void {
    this.projectHostTransaction(() => {
      const value = ProjectSchema.parse(project);
      this.database
        .prepare(
          `
      INSERT INTO projects(id, name, root_path, vcs, icon_preference_json, automatic_icon_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
      ON CONFLICT(id) DO UPDATE SET name=excluded.name, root_path=excluded.root_path,
        vcs=excluded.vcs, icon_preference_json=excluded.icon_preference_json,
        automatic_icon_json=excluded.automatic_icon_json, updated_at=excluded.updated_at
    `,
        )
        .run(
          value.id,
          value.name,
          value.rootPath,
          value.vcs,
          JSON.stringify(value.iconPreference),
          value.automaticIcon ? JSON.stringify(value.automaticIcon) : null,
          value.createdAt,
          value.updatedAt,
        );
      if (localBinding) this.saveLocalProjectBinding(value);
    });
  }

  /** Updates repository facts without replacing user-owned Project metadata or creating a missing row. */
  updateProjectRepositoryMetadata(
    input: Pick<Project, 'id' | 'rootPath' | 'vcs' | 'updatedAt'>,
    localBinding = true,
  ): Project {
    return this.projectHostTransaction(() => {
      const projectId = ProjectIdSchema.parse(input.id);
      const current = this.getProject(projectId);
      if (!current)
        throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
      const value = ProjectSchema.parse({ ...current, ...input, id: projectId });
      const result = this.database
        .prepare('UPDATE projects SET root_path = ?, vcs = ?, updated_at = ? WHERE id = ?')
        .run(value.rootPath, value.vcs, value.updatedAt, projectId);
      if (result.changes === 0)
        throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
      if (localBinding) this.saveLocalProjectBinding(value);
      return this.getProject(projectId)!;
    });
  }

  /** Updates only the user-facing Project name without changing its filesystem identity. */
  updateProjectName(projectId: ProjectId, name: string): Project {
    const now = new Date().toISOString();
    const result = this.database
      .prepare('UPDATE projects SET name = ?, updated_at = ? WHERE id = ?')
      .run(name, now, projectId);
    if (result.changes === 0)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    return this.getProject(projectId)!;
  }

  /** Updates user-owned Project presentation without touching repository identity. */
  updateProjectPresentation(
    projectId: ProjectId,
    name: string,
    iconPreference: ProjectIconPreference,
  ): Project {
    const preference = ProjectIconPreferenceSchema.parse(iconPreference);
    const now = new Date().toISOString();
    const result = this.database
      .prepare(
        'UPDATE projects SET name = ?, icon_preference_json = ?, updated_at = ? WHERE id = ?',
      )
      .run(name, JSON.stringify(preference), now, projectId);
    if (result.changes === 0)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    return this.getProject(projectId)!;
  }

  /** Records the immutable automatic icon snapshot captured when a Project is first added. */
  updateProjectAutomaticIcon(
    projectId: ProjectId,
    automaticIcon: ProjectAutomaticIcon | null,
  ): Project {
    const value = automaticIcon ? ProjectAutomaticIconSchema.parse(automaticIcon) : null;
    const result = this.database
      .prepare('UPDATE projects SET automatic_icon_json = ? WHERE id = ?')
      .run(value ? JSON.stringify(value) : null, projectId);
    if (result.changes === 0)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
    return this.getProject(projectId)!;
  }

  /** Reserves one stable directory segment for all managed worktrees in a Project. */
  setProjectWorkRootName(projectId: ProjectId, name: string): void {
    const result = this.database
      .prepare('UPDATE projects SET work_root_name = ? WHERE id = ?')
      .run(name, projectId);
    if (result.changes === 0)
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', `Project ${projectId} does not exist.`);
  }

  getProjectWorkRootName(projectId: ProjectId): string | undefined {
    const row = this.database
      .prepare('SELECT work_root_name FROM projects WHERE id = ?')
      .get(projectId) as { work_root_name: string | null } | undefined;
    return row?.work_root_name ?? undefined;
  }

  projectWorkRootNameExists(name: string, exceptProjectId?: ProjectId): boolean {
    const row = exceptProjectId
      ? this.database
          .prepare('SELECT 1 FROM projects WHERE work_root_name = ? AND id <> ?')
          .get(name, exceptProjectId)
      : this.database.prepare('SELECT 1 FROM projects WHERE work_root_name = ?').get(name);
    return Boolean(row);
  }

  /** Deletes only Hearth-owned Project state; filesystem content remains untouched. */
  deleteProject(projectId: ProjectId): boolean {
    return this.database.prepare('DELETE FROM projects WHERE id = ?').run(projectId).changes > 0;
  }

  getProject(projectId: ProjectId): Project | undefined {
    const row = this.database.prepare('SELECT * FROM projects WHERE id = ?').get(projectId) as
      ProjectRow | undefined;
    return row ? this.decodeProject(row) : undefined;
  }

  /** Lists Projects oldest-first, retaining insertion order for equal creation timestamps. */
  listProjects(): ProjectWithWorkspaces[] {
    const rows = this.database
      .prepare('SELECT * FROM projects ORDER BY created_at ASC, rowid ASC')
      .all() as unknown as ProjectRow[];
    return rows.map((row) => ({
      project: this.decodeProject(row),
      workspaces: this.listWorkspaces(ProjectIdSchema.parse(row.id)),
      hostBindings: this.listProjectHostBindings(ProjectIdSchema.parse(row.id)),
    }));
  }

  listWorkspaces(projectId: ProjectId): Workspace[] {
    const rows = this.database
      .prepare('SELECT * FROM workspaces WHERE project_id = ? ORDER BY is_main_worktree DESC, path')
      .all(projectId) as unknown as WorkspaceRow[];
    return rows.map((row) => this.decodeWorkspace(row));
  }

  listScripts(projectId: ProjectId): ScriptDefinition[] {
    const rows = this.database
      .prepare(
        'SELECT * FROM project_scripts WHERE project_id = ? ORDER BY created_at ASC, rowid ASC',
      )
      .all(projectId) as unknown as ScriptRow[];
    return rows.map((row) => this.decodeScript(row));
  }

  getScript(scriptId: ScriptId): ScriptDefinition | undefined {
    const row = this.database
      .prepare('SELECT * FROM project_scripts WHERE id = ?')
      .get(scriptId) as ScriptRow | undefined;
    return row ? this.decodeScript(row) : undefined;
  }

  saveScript(script: ScriptDefinition): ScriptDefinition {
    const value = ScriptDefinitionSchema.parse(script);
    this.database
      .prepare(
        `INSERT INTO project_scripts(id, project_id, name, command, created_at, updated_at, working_directory)
         VALUES (?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT(id) DO UPDATE SET name=excluded.name, command=excluded.command, working_directory=excluded.working_directory,
           updated_at=excluded.updated_at`,
      )
      .run(
        value.id,
        value.projectId,
        value.name,
        value.command,
        value.createdAt,
        value.updatedAt,
        value.workingDirectory ?? '.',
      );
    return value;
  }

  /** Atomically adds a selection; repeat submissions cannot duplicate saved commands. */
  saveNewScripts(scripts: ScriptDefinition[]): { created: ScriptDefinition[]; skipped: number } {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const created: ScriptDefinition[] = [];
      const known = new Map<ProjectId, Set<string>>();
      const key = (script: ScriptDefinition) =>
        `${script.workingDirectory ?? '.'}\0${script.command}`;
      for (const script of scripts) {
        let keys = known.get(script.projectId);
        if (!keys) {
          keys = new Set(this.listScripts(script.projectId).map(key));
          known.set(script.projectId, keys);
        }
        if (!keys.has(key(script))) {
          created.push(this.saveScript(script));
          keys.add(key(script));
        }
      }
      this.database.exec('COMMIT');
      return { created, skipped: scripts.length - created.length };
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  deleteScript(scriptId: ScriptId): boolean {
    return (
      this.database.prepare('DELETE FROM project_scripts WHERE id = ?').run(scriptId).changes > 0
    );
  }

  getWorkspace(workspaceId: WorkspaceId): Workspace | undefined {
    const row = this.database.prepare('SELECT * FROM workspaces WHERE id = ?').get(workspaceId) as
      WorkspaceRow | undefined;
    return row ? this.decodeWorkspace(row) : undefined;
  }

  /** Resolves path identity on one host; omitted hosts refer only to this machine. */
  findWorkspaceByPath(
    path: string,
    host: ExecutionHost = { kind: 'local' },
  ): Workspace | undefined {
    const row = this.database
      .prepare(
        `SELECT w.* FROM workspaces w
      JOIN project_host_bindings b ON b.id = w.binding_id WHERE w.path = ? AND b.host_key = ?`,
      )
      .get(path, executionHostKey(host)) as WorkspaceRow | undefined;
    return row ? this.decodeWorkspace(row) : undefined;
  }

  /** Reconciles one host binding without marking another host's workspaces unavailable. */
  syncWorkspaces(
    projectId: ProjectId,
    workspaces: readonly Workspace[],
    bindingId?: ProjectHostBindingId,
  ): void {
    const binding = bindingId
      ? this.getProjectHostBinding(bindingId)
      : this.getLocalProjectBinding(projectId);
    if (!binding || binding.projectId !== projectId)
      throw new HearthRuntimeError(
        'PROJECT_HOST_NOT_FOUND',
        'The Project host binding does not exist.',
      );
    const values = workspaces.map((workspace) => {
      const value = WorkspaceSchema.parse(workspace);
      if (value.projectId !== projectId || (value.bindingId && value.bindingId !== binding.id))
        throw new HearthRuntimeError(
          'WORKSPACE_HOST_MISMATCH',
          'Workspace does not belong to this Project host.',
        );
      return value;
    });
    this.database.exec('SAVEPOINT workspace_sync');
    try {
      this.database
        .prepare("UPDATE workspaces SET availability = 'unavailable' WHERE binding_id = ?")
        .run(binding.id);
      const statement = this.database.prepare(`
        INSERT INTO workspaces(id, project_id, binding_id, path, branch, head, is_main_worktree, availability, display_name)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(binding_id, path) DO UPDATE SET branch=excluded.branch,
          head=excluded.head, is_main_worktree=excluded.is_main_worktree, availability=excluded.availability
      `);
      for (const value of values)
        statement.run(
          value.id,
          value.projectId,
          binding.id,
          value.path,
          value.branch,
          value.head,
          value.isMainWorktree ? 1 : 0,
          value.availability,
          value.displayName ?? null,
        );
      this.database.exec('RELEASE workspace_sync');
    } catch (error) {
      this.database.exec('ROLLBACK TO workspace_sync');
      this.database.exec('RELEASE workspace_sync');
      throw error;
    }
  }

  /** Stores a host's canonical repository location; host identity cannot change in place. */
  saveProjectHostBinding(binding: ProjectHostBinding): ProjectHostBinding {
    const value = ProjectHostBindingSchema.parse(binding);
    const current = this.getProjectHostBinding(value.id);
    if (
      current &&
      (current.projectId !== value.projectId ||
        executionHostKey(current.host) !== executionHostKey(value.host))
    )
      throw new HearthRuntimeError(
        'PROJECT_HOST_MISMATCH',
        'Project host identity cannot be replaced.',
      );
    this.database
      .prepare(
        `INSERT INTO project_host_bindings(id, project_id, host_key, ssh_target_id, root_path, snapshot_json)
      VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET root_path=excluded.root_path, snapshot_json=excluded.snapshot_json`,
      )
      .run(
        value.id,
        value.projectId,
        executionHostKey(value.host),
        value.host.kind === 'ssh' ? value.host.connectionProfileId : null,
        value.rootPath,
        JSON.stringify(value),
      );
    return value;
  }

  getProjectHostBinding(id: ProjectHostBindingId): ProjectHostBinding | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM project_host_bindings WHERE id = ?')
      .get(id) as { snapshot_json: string } | undefined;
    return row ? ProjectHostBindingSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  listProjectHostBindings(projectId: ProjectId): ProjectHostBinding[] {
    return (
      this.database
        .prepare(
          'SELECT snapshot_json FROM project_host_bindings WHERE project_id = ? ORDER BY rowid',
        )
        .all(projectId) as Array<{ snapshot_json: string }>
    ).map((row) => ProjectHostBindingSchema.parse(JSON.parse(row.snapshot_json)));
  }

  getLocalProjectBinding(projectId: ProjectId): ProjectHostBinding | undefined {
    return this.listProjectHostBindings(projectId).find((binding) => binding.host.kind === 'local');
  }

  hasSshProjectBindings(id: SshConnectionProfileId): boolean {
    return Boolean(
      this.database
        .prepare('SELECT 1 FROM project_host_bindings WHERE ssh_target_id = ? LIMIT 1')
        .get(id),
    );
  }

  /** Unbinding never deletes remote files and requires workspace records to be removed first. */
  deleteProjectHostBinding(id: ProjectHostBindingId): boolean {
    if (this.database.prepare('SELECT 1 FROM workspaces WHERE binding_id = ? LIMIT 1').get(id))
      throw new HearthRuntimeError(
        'PROJECT_HOST_REMOVE_BLOCKED',
        'Remove the host workspaces before unbinding this host.',
      );
    return (
      this.database.prepare('DELETE FROM project_host_bindings WHERE id = ?').run(id).changes > 0
    );
  }

  private saveLocalProjectBinding(project: Project): void {
    const id = ProjectHostBindingIdSchema.parse(`local:${project.id}`);
    const existing = this.getProjectHostBinding(id);
    this.saveProjectHostBinding({
      id,
      projectId: project.id,
      host: { kind: 'local' },
      rootPath: project.rootPath,
      workRootPath: existing?.workRootPath ?? null,
      vcs: project.vcs,
      state: 'ready',
      pathFlavor: process.platform === 'win32' ? 'win32' : 'posix',
      createdAt: project.createdAt,
      updatedAt: project.updatedAt,
    });
  }

  /** Changes only the user-facing Workspace label retained across Git synchronization. */
  updateWorkspaceDisplayName(workspaceId: WorkspaceId, displayName: string): Workspace {
    const result = this.database
      .prepare('UPDATE workspaces SET display_name = ? WHERE id = ?')
      .run(displayName, workspaceId);
    if (result.changes === 0)
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_FOUND',
        `Workspace ${workspaceId} does not exist.`,
      );
    return this.getWorkspace(workspaceId)!;
  }

  /** Remembers user-hidden remote directories across host synchronization and restarts. */
  detachRemoteWorkspace(bindingId: ProjectHostBindingId, path: string): void {
    this.database
      .prepare('INSERT OR IGNORE INTO detached_remote_workspaces(binding_id, path) VALUES (?, ?)')
      .run(bindingId, path);
  }

  restoreRemoteWorkspace(bindingId: ProjectHostBindingId, path: string): void {
    this.database
      .prepare('DELETE FROM detached_remote_workspaces WHERE binding_id = ? AND path = ?')
      .run(bindingId, path);
  }

  isRemoteWorkspaceDetached(bindingId: ProjectHostBindingId, path: string): boolean {
    return Boolean(
      this.database
        .prepare('SELECT 1 FROM detached_remote_workspaces WHERE binding_id = ? AND path = ?')
        .get(bindingId, path),
    );
  }

  /** Atomically hides retained local worktrees so discovery cannot resurrect removed state. */
  removeLocalWorkspace(workspaceId: WorkspaceId, retainDirectory: boolean): void {
    const workspace = this.getWorkspace(workspaceId);
    if (!workspace) return;
    this.projectHostTransaction(() => {
      if (retainDirectory)
        this.database
          .prepare('INSERT OR IGNORE INTO removed_local_workspaces(project_id, path) VALUES (?, ?)')
          .run(workspace.projectId, workspace.path);
      this.deleteWorkspace(workspaceId);
    });
  }

  /** Explicitly opening or recreating a directory restores discovery for that path. */
  restoreLocalWorkspace(path: string): void {
    this.database.prepare('DELETE FROM removed_local_workspaces WHERE path = ?').run(path);
  }

  isLocalWorkspaceRemoved(projectId: ProjectId, path: string): boolean {
    return Boolean(
      this.database
        .prepare('SELECT 1 FROM removed_local_workspaces WHERE project_id = ? AND path = ?')
        .get(projectId, path),
    );
  }

  deleteWorkspace(workspaceId: WorkspaceId): boolean {
    return (
      this.database.prepare('DELETE FROM workspaces WHERE id = ?').run(workspaceId).changes > 0
    );
  }

  getWorkspaceSession(workspaceId: WorkspaceId): WorkspaceSession | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM workspace_sessions WHERE workspace_id = ?')
      .get(workspaceId) as { snapshot_json: string } | undefined;
    if (!row) return undefined;
    try {
      return WorkspaceSessionSchema.parse(JSON.parse(row.snapshot_json));
    } catch (error) {
      throw new Error(`Workspace session ${workspaceId} is invalid.`, {
        cause: error,
      });
    }
  }

  /** Lists valid durable Workspace snapshots for bounded shutdown cleanup. */
  listWorkspaceSessions(): WorkspaceSession[] {
    const rows = this.database
      .prepare('SELECT snapshot_json FROM workspace_sessions')
      .all() as Array<{ snapshot_json: string }>;
    return rows.flatMap((row) => {
      try {
        const parsed = WorkspaceSessionSchema.safeParse(JSON.parse(row.snapshot_json));
        return parsed.success ? [parsed.data] : [];
      } catch {
        return [];
      }
    });
  }

  saveWorkspaceSessions(sessions: readonly WorkspaceSession[]): void {
    if (sessions.length === 0) return;
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const statement = this.database.prepare(`
        INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?)
        ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version,
          snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
      `);
      for (const session of sessions) {
        const value = WorkspaceSessionSchema.parse(session);
        statement.run(
          value.workspaceId,
          value.schemaVersion,
          JSON.stringify(value),
          value.updatedAt,
        );
      }
      for (const workspaceId of new Set(sessions.map((session) => session.workspaceId)))
        this.pruneClosedEmptyChatThreads(undefined, workspaceId);
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Removes unused Chat placeholders while preserving open views and every durable message. */
  private pruneClosedEmptyChatThreads(threadId?: string, workspaceId?: WorkspaceId): void {
    this.database
      .prepare(
        `
      DELETE FROM chat_threads
      WHERE ${threadId ? 'thread_id = ? AND' : workspaceId ? 'workspace_id = ? AND' : ''} json_extract(snapshot_json, '$.messageCount') = 0
        AND json_extract(snapshot_json, '$.archivedAt') IS NULL
        AND json_extract(snapshot_json, '$.archiveOperation') IS NULL
        AND json_extract(snapshot_json, '$.activeTurnId') IS NULL
        AND NOT EXISTS (SELECT 1 FROM chat_messages WHERE chat_messages.thread_id = chat_threads.thread_id)
        AND NOT EXISTS (
          SELECT 1 FROM chat_provider_agents
          WHERE chat_provider_agents.parent_thread_id = chat_threads.thread_id
        )
        AND NOT EXISTS (
          SELECT 1 FROM workspace_sessions, json_each(workspace_sessions.snapshot_json, '$.tabs') AS tab
          WHERE workspace_sessions.workspace_id = chat_threads.workspace_id
            AND json_extract(tab.value, '$.kind') IN ('chat', 'simulator')
            AND json_extract(tab.value, '$.threadId') = chat_threads.thread_id
        );
    `,
      )
      .run(...(threadId ? [threadId] : workspaceId ? [workspaceId] : []));
  }

  getApplicationSession(): ApplicationSession | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM application_session WHERE singleton_id = 1')
      .get() as { snapshot_json: string } | undefined;
    if (!row) return undefined;
    try {
      return ApplicationSessionSchema.parse(JSON.parse(row.snapshot_json));
    } catch {
      return undefined;
    }
  }

  saveApplicationSession(session: ApplicationSession): void {
    const value = ApplicationSessionSchema.parse(session);
    this.database
      .prepare(
        `
      INSERT INTO application_session(singleton_id, schema_version, snapshot_json, updated_at) VALUES (1, ?, ?, ?)
      ON CONFLICT(singleton_id) DO UPDATE SET schema_version=excluded.schema_version,
        snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
    `,
      )
      .run(value.schemaVersion, JSON.stringify(value), value.updatedAt);
  }

  /** Inserts a durable Thread without creating or owning any Workspace resource. */
  createChatThread(thread: ChatThread): ChatThread {
    const value = ChatThreadSchema.parse(thread);
    this.database
      .prepare(
        'INSERT INTO chat_threads(thread_id, workspace_id, snapshot_json, updated_at) VALUES (?, ?, ?, ?)',
      )
      .run(value.id, value.workspaceId, JSON.stringify(value), value.updatedAt);
    this.writeChatEvent(randomUUID(), value.id, 'thread.created', {}, value.createdAt);
    return value;
  }

  /** Creates a Thread and its immutable Workspace Tab binding in one durable transaction. */
  createChatThreadWithWorkspaceSession(thread: ChatThread, session: WorkspaceSession): void {
    const threadValue = ChatThreadSchema.parse(thread);
    const sessionValue = WorkspaceSessionSchema.parse(session);
    if (threadValue.workspaceId !== sessionValue.workspaceId) {
      throw new HearthRuntimeError(
        'CHAT_THREAD_WORKSPACE_MISMATCH',
        'A Chat Thread and its Tab must belong to the same Workspace.',
      );
    }
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.database
        .prepare(
          'INSERT INTO chat_threads(thread_id, workspace_id, snapshot_json, updated_at) VALUES (?, ?, ?, ?)',
        )
        .run(
          threadValue.id,
          threadValue.workspaceId,
          JSON.stringify(threadValue),
          threadValue.updatedAt,
        );
      this.writeChatEvent(
        randomUUID(),
        threadValue.id,
        'thread.created',
        {},
        threadValue.createdAt,
      );
      this.database
        .prepare(
          `
        INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?)
        ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version,
          snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
      `,
        )
        .run(
          sessionValue.workspaceId,
          sessionValue.schemaVersion,
          JSON.stringify(sessionValue),
          sessionValue.updatedAt,
        );
      this.pruneClosedEmptyChatThreads(undefined, sessionValue.workspaceId);
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Atomically rebinds one validated empty Thread and its Tab across Workspace sessions. */
  moveEmptyChatThreadWithWorkspaceSessions(
    thread: ChatThread,
    sourceSession: WorkspaceSession,
    targetSession: WorkspaceSession,
  ): void {
    const threadValue = ChatThreadSchema.parse(thread);
    const sourceValue = WorkspaceSessionSchema.parse(sourceSession);
    const targetValue = WorkspaceSessionSchema.parse(targetSession);
    if (
      sourceValue.workspaceId === targetValue.workspaceId ||
      threadValue.workspaceId !== targetValue.workspaceId
    ) {
      throw new HearthRuntimeError(
        'CHAT_MOVE_WORKSPACE_MISMATCH',
        'The moved Chat and target Workspace must match.',
      );
    }
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const current = this.requireChatThread(threadValue.id);
      if (current.workspaceId !== sourceValue.workspaceId) {
        throw new HearthRuntimeError(
          'CHAT_MOVE_SOURCE_MISMATCH',
          'The Chat no longer belongs to the source Workspace.',
        );
      }
      this.database
        .prepare(
          'UPDATE chat_threads SET workspace_id = ?, snapshot_json = ?, updated_at = ? WHERE thread_id = ?',
        )
        .run(
          threadValue.workspaceId,
          JSON.stringify(threadValue),
          threadValue.updatedAt,
          threadValue.id,
        );
      this.writeChatEvent(
        randomUUID(),
        threadValue.id,
        'thread.workspace-moved',
        { sourceWorkspaceId: sourceValue.workspaceId },
        threadValue.updatedAt,
      );
      const saveSession = this.database.prepare(`
        INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?)
        ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version,
          snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
      `);
      saveSession.run(
        sourceValue.workspaceId,
        sourceValue.schemaVersion,
        JSON.stringify(sourceValue),
        sourceValue.updatedAt,
      );
      saveSession.run(
        targetValue.workspaceId,
        targetValue.schemaVersion,
        JSON.stringify(targetValue),
        targetValue.updatedAt,
      );
      this.pruneClosedEmptyChatThreads(undefined, sourceValue.workspaceId);
      this.pruneClosedEmptyChatThreads(undefined, targetValue.workspaceId);
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Returns the Hearth Thread already bound to one native Provider session. */
  getProviderHistoryThread(
    providerInstanceId: string,
    providerAccountId: ProviderAccountId | null,
    nativeSessionId: string,
  ): ThreadId | undefined {
    const row = this.database
      .prepare(
        'SELECT thread_id FROM provider_history_imports WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ?',
      )
      .get(providerInstanceId, providerHistoryAccountKey(providerAccountId), nativeSessionId) as
      { thread_id: ThreadId } | undefined;
    return row?.thread_id;
  }

  /** Returns the native conversation bound to one Hearth Thread. */
  getProviderHistoryBinding(threadId: ThreadId): ProviderHistoryBinding | undefined {
    const row = this.database
      .prepare(
        `
      SELECT provider_instance_id AS providerInstanceId, provider_account_id AS providerAccountId,
        native_session_id AS nativeSessionId,
        thread_id AS threadId, synchronized_at AS synchronizedAt, activated_at AS activatedAt,
        native_updated_at AS nativeUpdatedAt, last_sync_error AS lastSyncError
      FROM provider_history_imports WHERE thread_id = ?
    `,
      )
      .get(threadId) as
      | (Omit<ProviderHistoryBinding, 'providerAccountId'> & {
          providerAccountId: string;
        })
      | undefined;
    return row
      ? {
          ...row,
          providerAccountId: row.providerAccountId
            ? ProviderAccountIdSchema.parse(row.providerAccountId)
            : null,
        }
      : undefined;
  }

  /** Resolves an existing local projection for one stable native transcript item. */
  getProviderHistoryProjection(
    providerInstanceId: string,
    providerAccountId: ProviderAccountId | null,
    nativeSessionId: string,
    nativeItemKey: string,
    kind: 'message' | 'activity',
  ): string | undefined {
    const row = this.database
      .prepare(
        `SELECT projection_id AS projectionId FROM provider_history_items
      WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ?
        AND native_item_key = ? AND projection_kind = ?`,
      )
      .get(
        providerInstanceId,
        providerHistoryAccountKey(providerAccountId),
        nativeSessionId,
        nativeItemKey,
        kind,
      ) as { projectionId: string } | undefined;
    return row?.projectionId;
  }

  /** Resolves the Hearth Turn that previously recorded one Provider-native Turn identity. */
  getProviderTurnIdByNativeTurn(threadId: ThreadId, nativeTurnId: string): TurnId | undefined {
    const row = this.database
      .prepare(
        `
      SELECT turn_id AS turnId
      FROM provider_turns
      WHERE thread_id = ? AND json_extract(native_refs_json, '$.turnId') = ?
      ORDER BY created_at DESC
      LIMIT 1
    `,
      )
      .get(threadId, nativeTurnId) as { turnId: TurnId } | undefined;
    return row?.turnId;
  }

  /** Persists a failed read without changing the last known-good transcript projection. */
  recordProviderHistorySyncFailure(threadId: ThreadId, message: string): void {
    this.database
      .prepare('UPDATE provider_history_imports SET last_sync_error = ? WHERE thread_id = ?')
      .run(message.slice(0, 2_000), threadId);
  }

  /** Atomically upserts a normalized native transcript and its continuation cursor. */
  importProviderHistory(
    providerInstanceId: string,
    nativeSessionId: string,
    thread: ChatThread,
    providerSession: ProviderSession,
    messages: Array<{ nativeKey: string; value: ChatMessage }>,
    activities: Array<{ nativeKeys: string[]; value: ChatActivity }>,
    nativeUpdatedAt?: string,
  ): ChatThread {
    const threadValue = ChatThreadSchema.parse(thread);
    const sessionValue = ProviderSessionSchema.parse(providerSession);
    const providerAccountId = providerHistoryAccountScope(
      sessionValue.provider,
      sessionValue.providerAccountId,
    );
    const providerAccountKey = providerHistoryAccountKey(providerAccountId);
    // Native history membership is authoritative only for previously mapped projections.
    const currentItems = new Map<string, 'message' | 'activity'>([
      ...messages.map(({ nativeKey }) => [nativeKey, 'message'] as const),
      ...activities.flatMap(({ nativeKeys }) =>
        nativeKeys.map((nativeKey) => [nativeKey, 'activity'] as const),
      ),
    ]);
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const existingThreadId = this.getProviderHistoryThread(
        providerInstanceId,
        providerAccountId,
        nativeSessionId,
      );
      if (existingThreadId && existingThreadId !== threadValue.id)
        throw new HearthRuntimeError(
          'PROVIDER_HISTORY_ALREADY_IMPORTED',
          'The native session is already bound to another Thread.',
        );
      const existing = this.getChatThread(threadValue.id);
      let appendedOrdinal = existing?.nextOrdinal ?? 0;
      if (existing) this.writeChatThread(threadValue);
      else
        this.database
          .prepare(
            'INSERT INTO chat_threads(thread_id, workspace_id, snapshot_json, updated_at) VALUES (?, ?, ?, ?)',
          )
          .run(
            threadValue.id,
            threadValue.workspaceId,
            JSON.stringify(threadValue),
            threadValue.updatedAt,
          );
      this.database
        .prepare(
          `INSERT INTO provider_history_imports(provider_instance_id, provider_account_id, native_session_id, thread_id, synchronized_at, native_updated_at, last_sync_error) VALUES (?, ?, ?, ?, ?, ?, NULL)
        ON CONFLICT(provider_instance_id, provider_account_id, native_session_id) DO UPDATE SET synchronized_at=excluded.synchronized_at,
          native_updated_at=excluded.native_updated_at, last_sync_error=NULL`,
        )
        .run(
          providerInstanceId,
          providerAccountKey,
          nativeSessionId,
          threadValue.id,
          threadValue.updatedAt,
          nativeUpdatedAt ?? null,
        );
      const priorItems = this.database
        .prepare(
          `SELECT native_item_key AS nativeKey, projection_kind AS projectionKind, projection_id AS projectionId
        FROM provider_history_items WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ?`,
        )
        .all(providerInstanceId, providerAccountKey, nativeSessionId) as Array<{
        nativeKey: string;
        projectionKind: 'message' | 'activity';
        projectionId: string;
      }>;
      const retainedProjectionIds = new Set(
        priorItems
          .filter((item) => currentItems.get(item.nativeKey) === item.projectionKind)
          .map(({ projectionId }) => projectionId),
      );
      // Remove stale mapped rows without touching locally observed messages that have no native mapping.
      for (const item of priorItems) {
        if (currentItems.get(item.nativeKey) === item.projectionKind) continue;
        if (!threadValue.branchOperationId && !retainedProjectionIds.has(item.projectionId)) {
          const table = item.projectionKind === 'message' ? 'chat_messages' : 'chat_activities';
          const idColumn = item.projectionKind === 'message' ? 'message_id' : 'activity_id';
          this.database
            .prepare(`DELETE FROM ${table} WHERE ${idColumn} = ? AND thread_id = ?`)
            .run(item.projectionId, threadValue.id);
        }
        this.database
          .prepare(
            `DELETE FROM provider_history_items
          WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ? AND native_item_key = ?`,
          )
          .run(providerInstanceId, providerAccountKey, nativeSessionId, item.nativeKey);
      }
      for (const entry of messages) {
        const mapped = this.database
          .prepare(
            `SELECT projection_id AS projectionId FROM provider_history_items
          WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ? AND native_item_key = ? AND projection_kind = 'message'`,
          )
          .get(providerInstanceId, providerAccountKey, nativeSessionId, entry.nativeKey) as
          { projectionId: string } | undefined;
        const mappedMessage = mapped
          ? this.getChatMessage(ChatMessageIdSchema.parse(mapped.projectionId))
          : undefined;
        const needsTurnCandidate = entry.value.role === 'user' && Boolean(entry.value.turnId);
        const candidates =
          mapped && !needsTurnCandidate
            ? []
            : (this.database
                .prepare(
                  `SELECT snapshot_json FROM chat_messages AS message
          WHERE thread_id = ? AND NOT EXISTS (
            SELECT 1 FROM provider_history_items AS item WHERE item.provider_instance_id = ? AND item.native_session_id = ?
              AND item.provider_account_id = ?
              AND item.projection_kind = 'message' AND item.projection_id = message.message_id
          ) ORDER BY created_at, message_id`,
                )
                .all(
                  threadValue.id,
                  providerInstanceId,
                  nativeSessionId,
                  providerAccountKey,
                ) as Array<{
                snapshot_json: string;
              }>);
        const parsedCandidates = candidates.map(({ snapshot_json }) =>
          ChatMessageSchema.parse(JSON.parse(snapshot_json)),
        );
        const turnCandidate = parsedCandidates.find(
          (message) =>
            entry.value.role === 'user' &&
            message.role === 'user' &&
            Boolean(entry.value.turnId) &&
            message.turnId === entry.value.turnId,
        );
        const candidate =
          turnCandidate ??
          (!mapped
            ? parsedCandidates.find(
                (message) =>
                  Boolean(entry.value.blockId && message.blockId === entry.value.blockId) ||
                  Boolean(
                    entry.value.itemId &&
                    message.itemId === entry.value.itemId &&
                    message.stream === entry.value.stream,
                  ) ||
                  (message.role === entry.value.role &&
                    message.stream === entry.value.stream &&
                    message.content === entry.value.content),
              )
            : undefined);
        const local = candidate ?? mappedMessage;
        const preserveLocalUser = Boolean(
          local &&
          local.role === 'user' &&
          entry.value.role === 'user' &&
          local.turnId &&
          local.turnId === entry.value.turnId,
        );
        const value = ChatMessageSchema.parse(
          local
            ? {
                ...local,
                ...entry.value,
                id: local.id,
                ...(threadValue.branchOperationId ? { ordinal: local.ordinal } : {}),
                turnId: entry.value.turnId ?? local.turnId,
                document: local.document ?? entry.value.document,
                ...(preserveLocalUser
                  ? {
                      content: local.content,
                      document: local.document,
                      interactionMode: local.interactionMode,
                      createdAt: local.createdAt,
                    }
                  : {}),
              }
            : {
                ...entry.value,
                ...(mapped ? { id: mapped.projectionId } : {}),
                ...(threadValue.branchOperationId ? { ordinal: appendedOrdinal++ } : {}),
              },
        );
        this.writeChatMessage(value);
        this.database
          .prepare(
            `INSERT INTO provider_history_items VALUES (?, ?, ?, ?, 'message', ?)
          ON CONFLICT(provider_instance_id, provider_account_id, native_session_id, native_item_key) DO UPDATE SET projection_kind='message', projection_id=excluded.projection_id`,
          )
          .run(providerInstanceId, providerAccountKey, nativeSessionId, entry.nativeKey, value.id);
        if (candidate && mappedMessage && mappedMessage.id !== candidate.id) {
          this.database
            .prepare('DELETE FROM chat_messages WHERE message_id = ? AND thread_id = ?')
            .run(mappedMessage.id, threadValue.id);
        }
      }
      for (const entry of activities) {
        const mapped = entry.nativeKeys.flatMap((nativeKey) => {
          const row = this.database
            .prepare(
              `SELECT projection_id AS projectionId FROM provider_history_items
            WHERE provider_instance_id = ? AND provider_account_id = ? AND native_session_id = ? AND native_item_key = ? AND projection_kind = 'activity'`,
            )
            .get(providerInstanceId, providerAccountKey, nativeSessionId, nativeKey) as
            { projectionId: string } | undefined;
          return row ? [row] : [];
        })[0];
        const candidates = mapped
          ? []
          : (this.database
              .prepare(
                `SELECT snapshot_json FROM chat_activities AS activity
          WHERE thread_id = ? AND NOT EXISTS (
            SELECT 1 FROM provider_history_items AS item WHERE item.provider_instance_id = ? AND item.native_session_id = ?
              AND item.provider_account_id = ?
              AND item.projection_kind = 'activity' AND item.projection_id = activity.activity_id
          ) ORDER BY created_at, activity_id`,
              )
              .all(
                threadValue.id,
                providerInstanceId,
                nativeSessionId,
                providerAccountKey,
              ) as Array<{
              snapshot_json: string;
            }>);
        const candidate = candidates
          .map(({ snapshot_json }) => ChatActivitySchema.parse(JSON.parse(snapshot_json)))
          .find(
            (activity) =>
              Boolean(entry.value.toolCallId && activity.toolCallId === entry.value.toolCallId) ||
              Boolean(entry.value.itemId && activity.itemId === entry.value.itemId) ||
              (activity.kind === entry.value.kind &&
                activity.title === entry.value.title &&
                activity.detail === entry.value.detail),
          );
        const local = candidate ?? (mapped ? this.getChatActivity(mapped.projectionId) : undefined);
        const value = ChatActivitySchema.parse(
          local
            ? {
                ...local,
                ...entry.value,
                id: local.id,
                ...(threadValue.branchOperationId ? { ordinal: local.ordinal } : {}),
                turnId: local.turnId ?? entry.value.turnId,
                interaction: local.interaction ?? entry.value.interaction,
                answerDetails: local.answerDetails ?? entry.value.answerDetails,
              }
            : {
                ...entry.value,
                ...(mapped ? { id: mapped.projectionId } : {}),
                ...(threadValue.branchOperationId ? { ordinal: appendedOrdinal++ } : {}),
              },
        );
        this.database
          .prepare(
            `INSERT INTO chat_activities(activity_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
          ON CONFLICT(activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at`,
          )
          .run(value.id, value.threadId, JSON.stringify(value), value.createdAt, value.updatedAt);
        for (const nativeKey of entry.nativeKeys)
          this.database
            .prepare(
              `INSERT INTO provider_history_items VALUES (?, ?, ?, ?, 'activity', ?)
          ON CONFLICT(provider_instance_id, provider_account_id, native_session_id, native_item_key) DO UPDATE SET projection_kind='activity', projection_id=excluded.projection_id`,
            )
            .run(providerInstanceId, providerAccountKey, nativeSessionId, nativeKey, value.id);
      }
      this.database
        .prepare(
          `INSERT INTO provider_sessions(thread_id, snapshot_json, updated_at) VALUES (?, ?, ?)
        ON CONFLICT(thread_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at`,
        )
        .run(sessionValue.threadId, JSON.stringify(sessionValue), sessionValue.updatedAt);
      const count = this.database
        .prepare('SELECT count(*) AS count FROM chat_messages WHERE thread_id = ?')
        .get(threadValue.id) as { count: number };
      const projection = this.database
        .prepare(
          `SELECT COALESCE(max(ordinal), -1) AS ordinal FROM (
        SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal FROM chat_messages WHERE thread_id = ?
        UNION ALL
        SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal FROM chat_activities WHERE thread_id = ?
      )`,
        )
        .get(threadValue.id, threadValue.id) as { ordinal: number };
      const next = ChatThreadSchema.parse({
        ...threadValue,
        messageCount: count.count,
        nextOrdinal: projection.ordinal + 1,
      });
      this.writeChatThread(next);
      this.writeChatEvent(randomUUID(), next.id, 'thread.history-imported', {}, next.updatedAt);
      this.database.exec('COMMIT');
      return next;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Returns a validated Thread projection and ignores no persisted fields. */
  getChatThread(threadId: ThreadId): ChatThread | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM chat_threads WHERE thread_id = ?')
      .get(threadId) as { snapshot_json: string } | undefined;
    return row
      ? {
          ...ChatThreadSchema.parse(JSON.parse(row.snapshot_json)),
          composerSubmissions: this.listComposerSubmissions(threadId),
        }
      : undefined;
  }

  /** Changes invalidate a cleanup snapshot before any filesystem deletion. */
  attachmentRevision(): number {
    return (this.database.prepare('SELECT total_changes() AS value').get() as { value: number })
      .value;
  }

  /** Enumerates attachment ownership in bounded pages, including histories, drafts and archived Threads. */
  async collectChatAttachmentReferences(
    signal: AbortSignal,
  ): Promise<NonNullable<ChatThread['contextAttachmentReferences']>> {
    const result: NonNullable<ChatThread['contextAttachmentReferences']> = [];
    for (const table of ['chat_threads', 'chat_messages', 'chat_composer_submissions']) {
      const column = table === 'chat_composer_submissions' ? 'original_json' : 'snapshot_json';
      let cursor = 0;
      const query = this.database
        .prepare(`SELECT rowid AS cursor, thread_id, ${column} AS snapshot_json
        FROM ${table} WHERE rowid > ? ORDER BY rowid LIMIT 64`);
      while (!signal.aborted) {
        const rows = query.all(cursor) as Array<{
          cursor: number;
          thread_id: ThreadId;
          snapshot_json: string | null;
        }>;
        if (!rows.length) break;
        for (const row of rows) {
          cursor = row.cursor;
          if (!row.snapshot_json) continue;
          const snapshot = JSON.parse(row.snapshot_json);
          const documents = [
            snapshot,
            snapshot.editDraft,
            snapshot.branchSubmission,
            snapshot.composerDraft,
            ...(snapshot.messageQueue?.items ?? []),
          ];
          result.push(...(snapshot.contextAttachmentReferences ?? []));
          for (const document of documents) {
            const value = document?.document ?? document?.draftDocument;
            if (!value?.images?.length && !value?.files?.length) continue;
            result.push({
              threadId: row.thread_id,
              imageIds: (value.images ?? []).map((item: { id: string }) => item.id),
              fileIds: (value.files ?? []).map((item: { id: string }) => item.id),
            });
          }
        }
        await new Promise<void>((resolve) => setImmediate(resolve));
      }
    }
    return result;
  }

  /** Optional maintenance is cancellable and never part of opening storage. */
  async runMaintenance(signal: AbortSignal): Promise<void> {
    let cursor = 0;
    while (!signal.aborted) {
      const rows = this.database
        .prepare(
          'SELECT rowid AS cursor, thread_id FROM chat_threads WHERE rowid > ? ORDER BY rowid LIMIT 64',
        )
        .all(cursor) as Array<{ cursor: number; thread_id: string }>;
      if (!rows.length) break;
      cursor = rows.at(-1)!.cursor;
      for (const row of rows) this.pruneClosedEmptyChatThreads(row.thread_id);
      await new Promise<void>((resolve) => setImmediate(resolve));
    }
    await checkStorageIntegrity(this.path, signal);
  }

  /** Reads the durable prefix independently of Renderer pagination limits. */
  readChatPrefix(
    threadId: ThreadId,
    beforeOrdinal?: number,
  ): { messages: ChatMessage[]; activities: ChatActivity[] } {
    const read = (table: string) =>
      this.database
        .prepare(
          `SELECT snapshot_json FROM ${table} WHERE thread_id = ? ${beforeOrdinal === undefined ? '' : "AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?"} ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at`,
        )
        .all(threadId, ...(beforeOrdinal === undefined ? [] : [beforeOrdinal])) as Array<{
        snapshot_json: string;
      }>;
    return {
      messages: read('chat_messages').map((row) =>
        ChatMessageSchema.parse(JSON.parse(row.snapshot_json)),
      ),
      activities: read('chat_activities').map((row) =>
        ChatActivitySchema.parse(JSON.parse(row.snapshot_json)),
      ),
    };
  }

  /** Atomically commits a native fork and the selected conversation/Tab binding. */
  commitChatBranch(input: {
    thread?: ChatThread;
    session?: ProviderSession;
    messages?: Array<{ nativeKey?: string; value: ChatMessage }>;
    activities?: Array<{ nativeKeys: string[]; value: ChatActivity }>;
    updatedThreads: ChatThread[];
    workspaceSession: WorkspaceSession;
  }): void {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      if (input.thread) this.createChatThread(input.thread);
      for (const thread of input.updatedThreads) {
        this.requireChatThread(thread.id);
        this.writeChatThread(ChatThreadSchema.parse(thread));
        this.writeChatEvent(
          randomUUID(),
          thread.id,
          'thread.updated',
          {},
          new Date().toISOString(),
        );
      }
      const session = input.session;
      if (session) {
        const value = ProviderSessionSchema.parse(session);
        this.database
          .prepare('INSERT INTO provider_sessions VALUES (?, ?, ?)')
          .run(value.threadId, JSON.stringify(value), value.updatedAt);
        const nativeId =
          value.resumeCursor?.provider === 'codex'
            ? value.resumeCursor.threadId
            : value.resumeCursor?.sessionId;
        if (!nativeId)
          throw new HearthRuntimeError('CHAT_BRANCH_CURSOR', 'The fork has no recovery cursor.');
        const account = providerHistoryAccountKey(
          providerHistoryAccountScope(value.provider, value.providerAccountId),
        );
        this.database
          .prepare(
            `INSERT INTO provider_history_imports(provider_instance_id, provider_account_id, native_session_id, thread_id, synchronized_at, activated_at, native_updated_at, last_sync_error) VALUES (?, ?, ?, ?, ?, ?, ?, NULL)`,
          )
          .run(
            value.providerInstanceId,
            account,
            nativeId,
            value.threadId,
            value.updatedAt,
            value.updatedAt,
            value.updatedAt,
          );
        // Tool calls and results can share a native key after coalescing. Match history
        // reconciliation's mapping policy while keeping every Timeline projection intact.
        const map = this.database.prepare(
          `INSERT INTO provider_history_items VALUES (?, ?, ?, ?, ?, ?)
          ON CONFLICT(provider_instance_id, provider_account_id, native_session_id, native_item_key)
          DO UPDATE SET projection_kind=excluded.projection_kind, projection_id=excluded.projection_id`,
        );
        for (const { nativeKey, value: message } of input.messages ?? []) {
          this.writeChatMessage(ChatMessageSchema.parse(message));
          if (nativeKey)
            map.run(value.providerInstanceId, account, nativeId, nativeKey, 'message', message.id);
        }
        for (const { nativeKeys, value: activity } of input.activities ?? []) {
          const parsed = ChatActivitySchema.parse(activity);
          this.database
            .prepare('INSERT INTO chat_activities VALUES (?, ?, ?, ?, ?)')
            .run(
              parsed.id,
              parsed.threadId,
              JSON.stringify(parsed),
              parsed.createdAt,
              parsed.updatedAt,
            );
          for (const key of nativeKeys)
            map.run(value.providerInstanceId, account, nativeId, key, 'activity', parsed.id);
        }
      }
      const workspace = WorkspaceSessionSchema.parse(input.workspaceSession);
      this.database
        .prepare(
          'INSERT INTO workspace_sessions VALUES (?, ?, ?, ?) ON CONFLICT(workspace_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, schema_version=excluded.schema_version, updated_at=excluded.updated_at',
        )
        .run(
          workspace.workspaceId,
          workspace.schemaVersion,
          JSON.stringify(workspace),
          workspace.updatedAt,
        );
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Loads the newest bounded Timeline window and restores chronological order. */
  getChatSnapshot(
    threadId: ThreadId,
    page?: { turnLimit?: number; beforeCursor?: string; beforeActivityCursor?: string },
  ): ChatThreadSnapshot | undefined {
    const thread = this.getChatThread(threadId);
    if (!thread) return undefined;
    const snapshotSequence = this.getChatThreadSequence(threadId);
    if (page) {
      const turnLimit = Math.max(1, Math.min(100, page.turnLimit ?? 25));
      const beforeOrdinal =
        page.beforeCursor === undefined ? null : Number.parseInt(page.beforeCursor, 10);
      const boundaries = this.database
        .prepare(
          `
        SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal
        FROM chat_messages
        WHERE thread_id = ? AND json_extract(snapshot_json, '$.role') = 'user'
          AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification'
          ${beforeOrdinal === null ? '' : "AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?"}
        ORDER BY ordinal DESC
        LIMIT ?
      `,
        )
        .all(threadId, ...(beforeOrdinal === null ? [] : [beforeOrdinal]), turnLimit) as Array<{
        ordinal: number;
      }>;
      const lowerOrdinal = boundaries.at(-1)?.ordinal ?? 0;
      const hasMore = Boolean(
        this.database
          .prepare(
            `
        SELECT 1 FROM chat_messages
        WHERE thread_id = ? AND json_extract(snapshot_json, '$.role') = 'user'
          AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification'
          AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?
        LIMIT 1
      `,
          )
          .get(threadId, lowerOrdinal),
      );
      const messages = this.database
        .prepare(
          `
        SELECT snapshot_json FROM chat_messages
        WHERE thread_id = ?
          AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) >= ?
          ${beforeOrdinal === null ? '' : "AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?"}
        ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, message_id
        LIMIT ?
      `,
        )
        .all(
          threadId,
          lowerOrdinal,
          ...(beforeOrdinal === null ? [] : [beforeOrdinal]),
          CHAT_SNAPSHOT_MESSAGE_LIMIT,
        ) as Array<{ snapshot_json: string }>;
      const activityCursor = page.beforeActivityCursor;
      const legacyActivityCursor = activityCursor !== undefined && /^\d+$/.test(activityCursor);
      const activityBoundary =
        activityCursor !== undefined && !legacyActivityCursor
          ? ChatActivityPageCursorSchema.parse(JSON.parse(activityCursor))
          : undefined;
      const activities = this.database
        .prepare(
          `
        SELECT snapshot_json, created_at FROM chat_activities
        WHERE thread_id = ?
          AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) >= ?
          ${beforeOrdinal === null ? '' : "AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?"}
          ${activityCursor === undefined ? '' : activityBoundary ? "AND (CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, activity_id) < (?, ?, ?)" : "AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ?"}
        ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC, created_at DESC, activity_id DESC
        LIMIT ?
      `,
        )
        .all(
          threadId,
          lowerOrdinal,
          ...(beforeOrdinal === null ? [] : [beforeOrdinal]),
          ...(activityCursor === undefined
            ? []
            : (activityBoundary ?? [Number.parseInt(activityCursor, 10)])),
          CHAT_SNAPSHOT_ACTIVITY_LIMIT + 1,
        ) as Array<{ snapshot_json: string; created_at: string }>;
      const moreActivities = activities.length > CHAT_SNAPSHOT_ACTIVITY_LIMIT;
      const visibleActivities = activities
        .slice(0, CHAT_SNAPSHOT_ACTIVITY_LIMIT)
        .reverse()
        .map(({ snapshot_json }) => ChatActivitySchema.parse(JSON.parse(snapshot_json)));
      return {
        snapshotSequence,
        thread,
        messages: messages.map(({ snapshot_json }) =>
          ChatMessageSchema.parse(JSON.parse(snapshot_json)),
        ),
        activities: visibleActivities,
        agents: [],
        page: {
          beforeCursor: hasMore ? String(lowerOrdinal) : null,
          hasMore,
          beforeActivityCursor: moreActivities
            ? JSON.stringify([
                visibleActivities[0]!.ordinal,
                activities[CHAT_SNAPSHOT_ACTIVITY_LIMIT - 1]!.created_at,
                visibleActivities[0]!.id,
              ])
            : null,
          activityPageBeforeCursor: page.beforeCursor ?? null,
          threadSequence: snapshotSequence,
        },
      };
    }
    const messages = this.database
      .prepare(
        `
        SELECT snapshot_json
        FROM (
          SELECT snapshot_json, created_at, message_id
          FROM chat_messages
          WHERE thread_id = ?
          ORDER BY created_at DESC, message_id DESC
          LIMIT ?
        )
        ORDER BY created_at ASC, message_id ASC
      `,
      )
      .all(threadId, CHAT_SNAPSHOT_MESSAGE_LIMIT) as Array<{ snapshot_json: string }>;
    const activities = this.database
      .prepare(
        `
        SELECT snapshot_json
        FROM (
          SELECT snapshot_json, created_at, activity_id
          FROM chat_activities
          WHERE thread_id = ?
          ORDER BY created_at DESC, activity_id DESC
          LIMIT ?
        )
        ORDER BY created_at ASC, activity_id ASC
      `,
      )
      .all(threadId, CHAT_SNAPSHOT_ACTIVITY_LIMIT) as Array<{ snapshot_json: string }>;
    return {
      snapshotSequence,
      thread,
      messages: messages.map(({ snapshot_json }) =>
        ChatMessageSchema.parse(JSON.parse(snapshot_json)),
      ),
      activities: activities.map(({ snapshot_json }) =>
        ChatActivitySchema.parse(JSON.parse(snapshot_json)),
      ),
      agents: [],
    };
  }

  /** Returns the latest durable event cursor for one Thread. */
  getChatThreadSequence(threadId: ThreadId): number {
    const row = this.database
      .prepare('SELECT COALESCE(MAX(sequence), 0) AS sequence FROM chat_events WHERE thread_id = ?')
      .get(threadId) as { sequence: number };
    return row.sequence;
  }

  /** Reads one durable Provider-owned child descriptor. */
  getChatProviderAgent(parentThreadId: ThreadId, agentId: string): ChatAgentDescriptor | undefined {
    const row = this.database
      .prepare(
        'SELECT snapshot_json FROM chat_provider_agents WHERE parent_thread_id = ? AND agent_id = ?',
      )
      .get(parentThreadId, agentId) as { snapshot_json: string } | undefined;
    return row ? ChatAgentDescriptorSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Lists Provider-owned children independently from the parent tool-card projection. */
  listChatProviderAgents(parentThreadId: ThreadId): ChatAgentDescriptor[] {
    const rows = this.database
      .prepare(
        'SELECT snapshot_json FROM chat_provider_agents WHERE parent_thread_id = ? ORDER BY created_at, agent_id',
      )
      .all(parentThreadId) as Array<{ snapshot_json: string }>;
    return rows.map(({ snapshot_json }) =>
      ChatAgentDescriptorSchema.parse(JSON.parse(snapshot_json)),
    );
  }

  /** Returns the next stable ordinal shared by one Provider child timeline. */
  getChatProviderAgentNextOrdinal(parentThreadId: ThreadId, agentId: string): number {
    const row = this.database
      .prepare(
        `
        SELECT COALESCE(MAX(ordinal), -1) AS ordinal FROM (
          SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal
          FROM chat_provider_agent_messages WHERE parent_thread_id = ? AND agent_id = ?
          UNION ALL
          SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal
          FROM chat_provider_agent_activities WHERE parent_thread_id = ? AND agent_id = ?
        )
      `,
      )
      .get(parentThreadId, agentId, parentThreadId, agentId) as { ordinal: number };
    return row.ordinal + 1;
  }

  getChatProviderAgentMessage(
    parentThreadId: ThreadId,
    agentId: string,
    messageId: ChatMessage['id'],
  ): ChatMessage | undefined {
    const row = this.database
      .prepare(
        'SELECT snapshot_json FROM chat_provider_agent_messages WHERE parent_thread_id = ? AND agent_id = ? AND message_id = ?',
      )
      .get(parentThreadId, agentId, messageId) as { snapshot_json: string } | undefined;
    return row ? ChatMessageSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  getChatProviderAgentActivity(
    parentThreadId: ThreadId,
    agentId: string,
    activityId: string,
  ): ChatActivity | undefined {
    const row = this.database
      .prepare(
        'SELECT snapshot_json FROM chat_provider_agent_activities WHERE parent_thread_id = ? AND agent_id = ? AND activity_id = ?',
      )
      .get(parentThreadId, agentId, activityId) as { snapshot_json: string } | undefined;
    return row ? ChatActivitySchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Atomically advances one Provider child descriptor and optional timeline item. */
  saveChatProviderAgentProjection(
    agent: ChatAgentDescriptor,
    eventId: string,
    eventType: string,
    item?: ChatMessage | ChatActivity,
  ): void {
    const descriptor = ChatAgentDescriptorSchema.parse(agent);
    const message = item && 'role' in item ? ChatMessageSchema.parse(item) : undefined;
    const activity = item && 'kind' in item ? ChatActivitySchema.parse(item) : undefined;
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const previous = this.getChatProviderAgent(descriptor.parentThreadId, descriptor.id);
      if (
        previous?.agentRunId &&
        previous.agentRunId !== descriptor.agentRunId &&
        ['pending', 'running', 'waiting'].includes(previous.status)
      )
        this.writeChatAgentExecution(
          { ...previous, status: 'interrupted', updatedAt: descriptor.updatedAt },
          previous.agentRunId,
        );
      this.database
        .prepare(
          `
          INSERT INTO chat_provider_agents(parent_thread_id, agent_id, snapshot_json, created_at, updated_at)
          VALUES (?, ?, ?, ?, ?)
          ON CONFLICT(parent_thread_id, agent_id) DO UPDATE SET
            snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
        `,
        )
        .run(
          descriptor.parentThreadId,
          descriptor.id,
          JSON.stringify(descriptor),
          descriptor.createdAt,
          descriptor.updatedAt,
        );
      if (message)
        this.database
          .prepare(
            `
            INSERT INTO chat_provider_agent_messages(parent_thread_id, agent_id, message_id, snapshot_json, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, ?)
            ON CONFLICT(parent_thread_id, agent_id, message_id) DO UPDATE SET
              snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
          `,
          )
          .run(
            descriptor.parentThreadId,
            descriptor.id,
            message.id,
            JSON.stringify(message),
            message.createdAt,
            message.updatedAt,
          );
      if (activity)
        this.database
          .prepare(
            `
            INSERT INTO chat_provider_agent_activities(parent_thread_id, agent_id, activity_id, snapshot_json, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, ?)
            ON CONFLICT(parent_thread_id, agent_id, activity_id) DO UPDATE SET
              snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
          `,
          )
          .run(
            descriptor.parentThreadId,
            descriptor.id,
            activity.id,
            JSON.stringify(activity),
            activity.createdAt,
            activity.updatedAt,
          );
      this.writeChatAgentExecution(
        descriptor,
        descriptor.agentRunId ?? `legacy:${descriptor.originTurnId}`,
      );
      this.writeChatEvent(
        eventId,
        descriptor.parentThreadId,
        eventType,
        { agentId: descriptor.id, itemId: item?.id },
        descriptor.updatedAt,
      );
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
    for (const listener of this.agentListeners) listener(descriptor, message ?? activity);
  }

  hasChatProviderAgentAssistantMessage(parentThreadId: ThreadId, agentId: string): boolean {
    return Boolean(
      this.database
        .prepare(
          `SELECT 1 FROM chat_provider_agent_messages WHERE parent_thread_id = ? AND agent_id = ? AND json_extract(snapshot_json, '$.role') = 'assistant' AND length(trim(json_extract(snapshot_json, '$.content'))) > 0 LIMIT 1`,
        )
        .get(parentThreadId, agentId),
    );
  }

  /** Settlement must include active items outside the visible page. */
  getChatProviderAgentPendingItems(parentThreadId: ThreadId, agentId: string) {
    const rows = (table: string, statuses: string) =>
      this.database
        .prepare(
          `SELECT snapshot_json FROM ${table} WHERE parent_thread_id = ? AND agent_id = ? AND json_extract(snapshot_json, '$.status') IN (${statuses})`,
        )
        .all(parentThreadId, agentId) as { snapshot_json: string }[];
    return {
      messages: rows('chat_provider_agent_messages', "'streaming'").map((row) =>
        ChatMessageSchema.parse(JSON.parse(row.snapshot_json)),
      ),
      activities: rows('chat_provider_agent_activities', "'pending', 'running'").map((row) =>
        ChatActivitySchema.parse(JSON.parse(row.snapshot_json)),
      ),
    };
  }

  /** Reads a stable ordinal window shared by messages and activities. */
  getChatAgentPage(
    parentThreadId: ThreadId,
    agentId: string | undefined,
    options: ChatAgentPageOptions = {},
  ) {
    const direction = options.direction ?? 'tail';
    const limit = Math.min(500, Math.max(1, options.limit ?? 200));
    const owner = `${parentThreadId}:${agentId ?? 'managed'}`;
    let position: [number, string, string] | undefined;
    if (options.cursor) {
      try {
        const cursor = JSON.parse(Buffer.from(options.cursor, 'base64url').toString('utf8'));
        if (
          cursor.owner !== owner ||
          !Number.isSafeInteger(cursor.ordinal) ||
          !['message', 'activity'].includes(cursor.kind) ||
          typeof cursor.id !== 'string'
        )
          throw new Error();
        position = [cursor.ordinal, cursor.kind, cursor.id];
      } catch {
        throw new HearthRuntimeError(
          'INVALID_AGENT_CURSOR',
          'The Agent timeline cursor is invalid.',
        );
      }
    }
    if (direction !== 'tail' && !position)
      throw new HearthRuntimeError('INVALID_AGENT_CURSOR', 'A timeline cursor is required.');
    const where = agentId === undefined ? 'thread_id = ?' : 'parent_thread_id = ? AND agent_id = ?';
    const prefix = agentId === undefined ? 'chat_' : 'chat_provider_agent_';
    const bindings = agentId === undefined ? [parentThreadId] : [parentThreadId, agentId];
    const union = `SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal,
      'message' AS kind, message_id AS id, snapshot_json FROM ${prefix}messages WHERE ${where}
      UNION ALL SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER),
      'activity', activity_id, snapshot_json FROM ${prefix}activities WHERE ${where}`;
    type Row = { ordinal: number; kind: string; id: string; snapshot_json: string };
    const ascending = direction === 'after';
    const predicate =
      direction === 'tail' ? '' : `WHERE (ordinal, kind, id) ${ascending ? '>' : '<'} (?, ?, ?)`;
    const order = ascending ? 'ASC' : 'DESC';
    const rows = this.database
      .prepare(
        `SELECT * FROM (${union}) ${predicate}
      ORDER BY ordinal ${order}, kind ${order}, id ${order} LIMIT ?`,
      )
      .all(...bindings, ...bindings, ...(direction === 'tail' ? [] : position!), limit) as Row[];
    if (!ascending) rows.reverse();
    const encode = (row: Row | undefined) =>
      row
        ? Buffer.from(
            JSON.stringify({ owner, ordinal: row.ordinal, kind: row.kind, id: row.id }),
          ).toString('base64url')
        : null;
    const exists = (row: Row | undefined, comparison: string) =>
      Boolean(
        row &&
        this.database
          .prepare(
            `SELECT 1 FROM (${union}) WHERE (ordinal, kind, id) ${comparison} (?, ?, ?) LIMIT 1`,
          )
          .get(...bindings, ...bindings, row.ordinal, row.kind, row.id),
      );
    return {
      messages: rows
        .filter((row) => row.kind === 'message')
        .map((row) => ChatMessageSchema.parse(JSON.parse(row.snapshot_json))),
      activities: rows
        .filter((row) => row.kind === 'activity')
        .map((row) => ChatActivitySchema.parse(JSON.parse(row.snapshot_json))),
      page: {
        startCursor: encode(rows[0]),
        endCursor: encode(rows.at(-1)),
        hasOlder: exists(rows[0], '<'),
        hasNewer: exists(rows.at(-1), '>'),
      },
    };
  }

  /** Loads the latest durable timeline for one Provider-owned child. */
  getChatProviderAgentSnapshot(
    parentThreadId: ThreadId,
    agentId: string,
    options: ChatAgentPageOptions = {},
  ): ChatAgentDetailSnapshot | undefined {
    const agent = this.getChatProviderAgent(parentThreadId, agentId);
    if (!agent) return undefined;
    return {
      agent,
      snapshotSequence: this.getChatThreadSequence(parentThreadId),
      ...this.getChatAgentPage(parentThreadId, agentId, options),
    };
  }

  /** Lists durable conversations independently from their open views. */
  /** Returns only Threads with interrupted startup work, not settled history. */
  listStartupChatThreads(workspaceId: WorkspaceId): ChatThread[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_threads t
      WHERE workspace_id = ? AND (
        json_array_length(snapshot_json, '$.messageQueue.items') > 0
        OR json_type(snapshot_json, '$.branchSubmission') = 'object'
        OR EXISTS (SELECT 1 FROM chat_composer_submissions s WHERE s.thread_id = t.thread_id
          AND json_extract(s.snapshot_json, '$.status') IN ('preparing', 'starting')))
      ORDER BY thread_id`,
      )
      .all(workspaceId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  listChatThreads(workspaceId: WorkspaceId): ChatThread[] {
    const rows = this.database
      .prepare(
        "SELECT snapshot_json FROM chat_threads WHERE workspace_id = ? ORDER BY json_extract(snapshot_json, '$.createdAt'), thread_id",
      )
      .all(workspaceId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  /** Lists durable logical Turns that were waiting without an active Provider Turn. */
  listWaitingChatAgentTurns(): ChatThread[] {
    const rows = this.database
      .prepare(
        "SELECT snapshot_json FROM chat_threads WHERE json_extract(snapshot_json, '$.status') = 'running' AND json_extract(snapshot_json, '$.activeTurnId') IS NULL AND json_extract(snapshot_json, '$.agentTurn.logicalTurnId') IS NOT NULL",
      )
      .all() as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  /** Lists direct managed children without depending on their Workspace. */
  listChatChildThreads(parentThreadId: ThreadId): ChatThread[] {
    const rows = this.database
      .prepare(
        "SELECT snapshot_json FROM chat_threads WHERE json_extract(snapshot_json, '$.parentThreadId') = ? AND json_extract(snapshot_json, '$.archivedAt') IS NULL ORDER BY json_extract(snapshot_json, '$.createdAt'), thread_id",
      )
      .all(parentThreadId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  enqueueChatAgentCommand(command: ChatAgentCommand): void {
    this.database.exec('SAVEPOINT agent_command_projection');
    try {
      this.database
        .prepare(
          `INSERT INTO chat_agent_commands(command_id, parent_thread_id, thread_id, root_thread_id, root_turn_id, owner_turn_id, kind, prompt, status, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
        )
        .run(
          command.id,
          command.parentThreadId,
          command.threadId,
          command.rootThreadId ?? null,
          command.rootTurnId ?? null,
          command.ownerTurnId ?? null,
          command.kind ?? 'task',
          command.prompt,
          command.status,
          command.createdAt,
          command.updatedAt,
        );
      this.writeManagedAgentExecution(command);
      this.database.exec('RELEASE agent_command_projection');
    } catch (error) {
      this.database.exec('ROLLBACK TO agent_command_projection; RELEASE agent_command_projection');
      throw error;
    }
  }

  nextChatAgentCommand(threadId: ThreadId): ChatAgentCommand | undefined {
    const row = this.database
      .prepare(
        `${CHAT_AGENT_COMMAND_SELECT} WHERE thread_id = ? AND status = 'pending' ORDER BY created_at, command_id LIMIT 1`,
      )
      .get(threadId) as ChatAgentCommandRow | undefined;
    return row ? chatAgentCommandFromRow(row) : undefined;
  }

  activeChatAgentCommand(
    threadId: ThreadId,
    kind?: ChatAgentCommand['kind'],
  ): ChatAgentCommand | undefined {
    const row = this.database
      .prepare(
        `${CHAT_AGENT_COMMAND_SELECT} WHERE thread_id = ? AND status = 'running' AND (? IS NULL OR kind = ?) ORDER BY updated_at DESC, command_id DESC LIMIT 1`,
      )
      .get(threadId, kind ?? null, kind ?? null) as ChatAgentCommandRow | undefined;
    return row ? chatAgentCommandFromRow(row) : undefined;
  }

  listActiveChatAgentCommands(parentThreadId: ThreadId, ownerTurnId: TurnId): ChatAgentCommand[] {
    const rows = this.database
      .prepare(
        `${CHAT_AGENT_COMMAND_SELECT} WHERE parent_thread_id = ? AND owner_turn_id = ? AND status IN ('pending', 'running') ORDER BY created_at, command_id`,
      )
      .all(parentThreadId, ownerTurnId) as unknown as ChatAgentCommandRow[];
    return rows.map(chatAgentCommandFromRow);
  }

  updateChatAgentCommand(id: string, status: ChatAgentCommand['status']): void {
    this.database.exec('SAVEPOINT agent_command_projection');
    try {
      this.database
        .prepare('UPDATE chat_agent_commands SET status = ?, updated_at = ? WHERE command_id = ?')
        .run(status, new Date().toISOString(), id);
      const row = this.database
        .prepare(`${CHAT_AGENT_COMMAND_SELECT} WHERE command_id = ?`)
        .get(id) as ChatAgentCommandRow | undefined;
      if (row) this.writeManagedAgentExecution(chatAgentCommandFromRow(row));
      this.database.exec('RELEASE agent_command_projection');
    } catch (error) {
      this.database.exec('ROLLBACK TO agent_command_projection; RELEASE agent_command_projection');
      throw error;
    }
  }

  cancelChatAgentCommands(threadId: ThreadId): void {
    this.database.exec('SAVEPOINT agent_command_projection');
    try {
      const commands = this.database
        .prepare(
          `${CHAT_AGENT_COMMAND_SELECT} WHERE thread_id = ? AND status IN ('pending', 'running')`,
        )
        .all(threadId) as unknown as ChatAgentCommandRow[];
      this.database
        .prepare(
          "UPDATE chat_agent_commands SET status = 'canceled', updated_at = ? WHERE thread_id = ? AND status IN ('pending', 'running')",
        )
        .run(new Date().toISOString(), threadId);
      for (const row of commands)
        this.writeManagedAgentExecution({
          ...chatAgentCommandFromRow(row),
          status: 'canceled',
          updatedAt: new Date().toISOString(),
        });
      this.database.exec('RELEASE agent_command_projection');
    } catch (error) {
      this.database.exec('ROLLBACK TO agent_command_projection; RELEASE agent_command_projection');
      throw error;
    }
  }

  /** Execution history uses the same ordered, paginated storage as other timeline activities. */
  listChatAgentExecutionActivities(threadId: ThreadId, turnId: TurnId): ChatActivity[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_activities WHERE thread_id = ? AND json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution' AND json_extract(snapshot_json, '$.logicalTurnId') = ? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), activity_id`,
      )
      .all(threadId, turnId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatActivitySchema.parse(JSON.parse(row.snapshot_json)));
  }

  /** Historical entries remain navigable after a managed child is archived or detached. */
  getHistoricalChatAgent(threadId: ThreadId, agentId: string): ChatAgentDescriptor | undefined {
    const row = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_activities WHERE thread_id = ? AND json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution' AND json_extract(snapshot_json, '$.payload.agent.id') = ? ORDER BY updated_at DESC LIMIT 1`,
      )
      .get(threadId, agentId) as { snapshot_json: string } | undefined;
    if (!row) return;
    return ChatAgentExecutionSchema.parse(JSON.parse(row.snapshot_json).payload).agent;
  }

  /** Backfills only executions whose owner and timeline position can be recovered. */
  backfillChatAgentTimeline(threadId: ThreadId): void {
    if (this.agentTimelineBackfilled.has(threadId)) return;
    this.database.exec('SAVEPOINT agent_timeline_backfill');
    try {
      const commands = this.database
        .prepare(
          `${CHAT_AGENT_COMMAND_SELECT} WHERE (parent_thread_id = ? OR root_thread_id = ?) AND kind = 'task' AND owner_turn_id IS NOT NULL ORDER BY created_at, command_id`,
        )
        .all(threadId, threadId) as unknown as ChatAgentCommandRow[];
      for (const row of commands)
        this.writeManagedAgentExecution(chatAgentCommandFromRow(row), true);
      for (const agent of this.listChatProviderAgents(threadId)) {
        if (!agent.originTurnId) continue;
        const runId = agent.agentRunId ?? `legacy:${agent.originTurnId}`;
        if (this.getChatActivity(`agent-execution:${JSON.stringify([threadId, agent.id, runId])}`))
          continue;
        const rows = this.database
          .prepare(
            `SELECT snapshot_json FROM chat_activities WHERE thread_id = ? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ? AND (json_extract(snapshot_json, '$.toolCallId') IN (?, ?) OR json_extract(snapshot_json, '$.payload.toolCallId') IN (?, ?))`,
          )
          .all(
            threadId,
            agent.originTurnId,
            agent.id,
            agent.agentRunId ?? agent.id,
            agent.id,
            agent.agentRunId ?? agent.id,
          ) as Array<{
          snapshot_json: string;
        }>;
        const exactAnchor = rows
          .map((row) => ChatActivitySchema.parse(JSON.parse(row.snapshot_json)))
          .sort((a, b) => a.ordinal - b.ordinal)[0];
        // Some Providers use unrelated session, execution, and tool IDs. Preserve their
        // detail entry at the known owner-turn boundary instead of guessing a tool match.
        const boundary = !exactAnchor
          ? (this.database
              .prepare(
                `SELECT snapshot_json FROM chat_messages WHERE thread_id = ? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ? AND json_extract(snapshot_json, '$.role') = 'user' ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) LIMIT 1`,
              )
              .get(threadId, agent.originTurnId) as { snapshot_json: string } | undefined)
          : undefined;
        const anchor =
          exactAnchor ??
          (boundary ? ChatMessageSchema.parse(JSON.parse(boundary.snapshot_json)) : undefined);
        if (anchor)
          this.writeChatAgentExecution(agent, runId, {
            ordinal: anchor.ordinal,
            createdAt:
              exactAnchor?.createdAt ??
              (agent.createdAt > anchor.createdAt ? agent.createdAt : anchor.createdAt),
          });
      }
      const owner = this.getChatThread(threadId);
      const rows = this.database
        .prepare(
          `SELECT DISTINCT json_extract(snapshot_json, '$.logicalTurnId') AS turn_id FROM chat_activities WHERE thread_id = ? AND json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution'`,
        )
        .all(threadId) as Array<{ turn_id: string }>;
      for (const { turn_id } of rows) {
        const turnId = TurnIdSchema.parse(turn_id);
        if (turnId === owner?.latestTurn?.turnId || turnId === owner?.agentTurn?.logicalTurnId)
          continue;
        if (this.getChatActivity(`agent-summary:${JSON.stringify([threadId, turnId])}`)) continue;
        const executions = this.listChatAgentExecutionActivities(threadId, turnId);
        const end = Math.max(...executions.map((activity) => activity.ordinal));
        const next = this.database
          .prepare(
            `SELECT snapshot_json FROM chat_messages WHERE thread_id = ? AND json_extract(snapshot_json, '$.role') = 'user' AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification' AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) <> ? AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) > ? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) LIMIT 1`,
          )
          .get(threadId, turnId, end) as { snapshot_json: string } | undefined;
        if (!next) continue;
        const message = ChatMessageSchema.parse(JSON.parse(next.snapshot_json));
        this.settleChatAgentTimeline(threadId, {
          turnId,
          ordinal: Math.max(0, message.ordinal - 1),
          completedAt: message.createdAt,
        });
      }
      this.settleChatAgentTimeline(threadId);
      this.database.exec('RELEASE agent_timeline_backfill');
      this.agentTimelineBackfilled.add(threadId);
    } catch (error) {
      this.database.exec('ROLLBACK TO agent_timeline_backfill; RELEASE agent_timeline_backfill');
      throw error;
    }
  }

  /** Refreshes live task presentation after child interaction and tool events. */
  refreshChatAgentExecution(threadId: ThreadId): void {
    const command = this.activeChatAgentCommand(threadId, 'task');
    if (command) this.writeManagedAgentExecution(command);
  }

  /** Recovers only evidence belonging to this command's child turn, never its latest unrelated run. */
  private historicalManagedExecution(
    command: ChatAgentCommand,
    child: ChatThread,
  ): {
    status: ChatAgentDescriptor['status'];
    progress: string | null;
  } {
    const row = this.database
      .prepare(
        `SELECT m.snapshot_json FROM chat_events e JOIN chat_messages m ON m.message_id = json_extract(e.payload_json, '$.messageId') AND m.thread_id = e.thread_id WHERE e.command_id = ? AND e.thread_id = ? AND e.event_type = 'thread.message-sent' LIMIT 1`,
      )
      .get(command.id, child.id) as { snapshot_json: string } | undefined;
    const message = row ? ChatMessageSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
    const turnId = message?.logicalTurnId ?? message?.turnId;
    const interrupted =
      turnId &&
      ((child.latestTurn?.turnId === turnId && child.latestTurn.state === 'interrupted') ||
        Boolean(
          this.database
            .prepare(
              `SELECT 1 FROM chat_messages WHERE thread_id = ? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ? AND json_extract(snapshot_json, '$.interrupted') = 1 LIMIT 1`,
            )
            .get(child.id, turnId),
        ));
    const progress = turnId
      ? (this.database
          .prepare(
            `SELECT json_extract(snapshot_json, '$.title') AS title FROM chat_activities WHERE thread_id = ? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC LIMIT 1`,
          )
          .get(child.id, turnId) as { title: string } | undefined)
      : undefined;
    return {
      status:
        command.status === 'done' ? (interrupted ? 'interrupted' : 'completed') : command.status,
      progress: progress?.title ?? null,
    };
  }

  private writeManagedAgentExecution(command: ChatAgentCommand, historical = false): void {
    if (command.kind !== 'task' || !command.ownerTurnId) return;
    const child = this.getChatThread(command.threadId);
    if (!child) return;
    const historicalResult =
      historical && !['pending', 'running'].includes(command.status)
        ? this.historicalManagedExecution(command, child)
        : undefined;
    const agent = ChatAgentDescriptorSchema.parse({
      id: child.id,
      kind: 'managed',
      workspaceId: child.workspaceId,
      parentThreadId: command.parentThreadId,
      originTurnId: command.ownerTurnId,
      threadId: child.id,
      providerInstanceId: child.providerInstanceId,
      providerKind: null,
      modelId: child.modelId,
      title: child.title,
      description: command.prompt.slice(0, 2000),
      detailMode: 'chat-thread',
      agentRunId: command.id,
      progress: historicalResult
        ? historicalResult.progress
        : (this.getLatestChatActivityTitle(child.id) ?? null),
      status:
        historicalResult?.status ??
        (command.status === 'running' &&
        this.listPendingChatActivities(child.id).some(
          (activity) => activity.kind === 'approval' || activity.kind === 'user-input',
        )
          ? 'waiting'
          : command.status === 'done'
            ? child.status === 'interrupted'
              ? 'interrupted'
              : 'completed'
            : command.status === 'canceled'
              ? 'canceled'
              : command.status),
      createdAt: command.createdAt,
      updatedAt: command.updatedAt,
    });
    const write = (descriptor: ChatAgentDescriptor) => {
      if (!historical) {
        this.writeChatAgentExecution(descriptor, command.id);
        return;
      }
      if (
        this.getChatActivity(
          `agent-execution:${JSON.stringify([descriptor.parentThreadId, descriptor.id, command.id])}`,
        )
      )
        return;
      const row = this.database
        .prepare(
          `SELECT snapshot_json FROM (SELECT snapshot_json, created_at FROM chat_messages WHERE thread_id = ? UNION ALL SELECT snapshot_json, created_at FROM chat_activities WHERE thread_id = ?) WHERE COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ? AND created_at <= ? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC LIMIT 1`,
        )
        .get(
          descriptor.parentThreadId,
          descriptor.parentThreadId,
          descriptor.originTurnId!,
          command.createdAt,
        ) as { snapshot_json: string } | undefined;
      if (!row) return;
      const value = JSON.parse(row.snapshot_json);
      this.writeChatAgentExecution(descriptor, command.id, {
        ordinal: value.ordinal ?? 0,
        createdAt: command.createdAt,
      });
    };
    write(agent);
    if (
      command.rootThreadId &&
      command.rootTurnId &&
      command.rootThreadId !== command.parentThreadId
    )
      write({
        ...agent,
        parentThreadId: command.rootThreadId,
        originTurnId: command.rootTurnId,
        parentAgentId: command.parentThreadId,
      });
  }

  /** Called inside provider projection transactions; preserves the ordinal and prior execution snapshots. */
  private writeChatAgentExecution(
    agent: ChatAgentDescriptor,
    runId: string,
    anchor?: Pick<ChatActivity, 'ordinal' | 'createdAt'>,
  ): void {
    if (!agent.originTurnId) return;
    const thread = this.getChatThread(agent.parentThreadId);
    if (!thread) return;
    const id = `agent-execution:${JSON.stringify([thread.id, agent.id, runId])}`;
    const existing = this.getChatActivity(id);
    const previous = existing ? ChatAgentExecutionSchema.safeParse(existing.payload) : undefined;
    if (
      previous?.success &&
      JSON.stringify(previous.data.agent) ===
        JSON.stringify({ ...agent, updatedAt: previous.data.agent.updatedAt })
    )
      return;
    const continued = previous?.success
      ? previous.data.continued
      : Boolean(
          this.database
            .prepare(
              `SELECT 1 FROM chat_activities WHERE thread_id = ? AND json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution' AND json_extract(snapshot_json, '$.payload.agent.id') = ? LIMIT 1`,
            )
            .get(thread.id, agent.id),
        );
    this.writeAgentTimelineActivity(
      thread,
      ChatActivitySchema.parse({
        id,
        threadId: thread.id,
        turnId: agent.originTurnId,
        logicalTurnId: agent.originTurnId,
        ordinal: existing?.ordinal ?? anchor?.ordinal ?? thread.nextOrdinal,
        kind: 'status',
        eventType: 'chat.agent.execution',
        status: ['pending', 'running', 'waiting'].includes(agent.status)
          ? 'running'
          : agent.status === 'failed'
            ? 'failed'
            : 'done',
        title: agent.title,
        payload: { runId, agent, continued },
        createdAt: existing?.createdAt ?? anchor?.createdAt ?? agent.updatedAt,
        updatedAt: agent.updatedAt,
      }),
      !existing && !anchor,
    );
  }

  private writeAgentTimelineActivity(
    thread: ChatThread,
    activity: ChatActivity,
    allocateOrdinal: boolean,
  ): void {
    this.database
      .prepare(
        `INSERT INTO chat_activities(activity_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at`,
      )
      .run(
        activity.id,
        thread.id,
        JSON.stringify(activity),
        activity.createdAt,
        activity.updatedAt,
      );
    if (allocateOrdinal) this.writeChatThread({ ...thread, nextOrdinal: thread.nextOrdinal + 1 });
    this.writeChatEvent(
      randomUUID(),
      thread.id,
      activity.eventType,
      { activityId: activity.id },
      activity.updatedAt,
    );
  }

  /** Seals a turn's list only after all its work has settled, including notification continuations. */
  settleChatAgentTimeline(
    threadId: ThreadId,
    historicalBoundary?: { turnId: TurnId; ordinal: number; completedAt: string },
  ): ChatActivity | undefined {
    const thread = this.getChatThread(threadId);
    const turn = historicalBoundary ? { ...historicalBoundary, state: 'done' } : thread?.latestTurn;
    if (
      !thread ||
      !turn ||
      turn.state === 'running' ||
      (!historicalBoundary && thread.status === 'running')
    )
      return;
    const id = `agent-summary:${JSON.stringify([threadId, turn.turnId])}`;
    const existing = this.getChatActivity(id);
    if (existing) return existing;
    const activities = this.listChatAgentExecutionActivities(threadId, turn.turnId);
    if (!activities.length) return;
    if (
      activities.some((activity) =>
        ['pending', 'running', 'waiting'].includes(
          ChatAgentExecutionSchema.parse(activity.payload).agent.status,
        ),
      )
    )
      return;
    const latest = new Map<string, unknown>();
    for (const activity of activities) {
      const execution = ChatAgentExecutionSchema.parse(activity.payload);
      latest.set(execution.agent.id, execution);
    }
    const payload = { executions: [...latest.values()] };
    const timestamp = turn.completedAt ?? thread.updatedAt;
    const summary = ChatActivitySchema.parse({
      id,
      threadId,
      turnId: turn.turnId,
      logicalTurnId: turn.turnId,
      ordinal: historicalBoundary?.ordinal ?? thread.nextOrdinal,
      kind: 'status',
      eventType: 'chat.agent.summary',
      status: 'done',
      title: 'Agents',
      payload,
      createdAt: timestamp,
      updatedAt: timestamp,
    });
    this.database.exec('SAVEPOINT agent_turn_summary');
    try {
      this.writeAgentTimelineActivity(thread, summary, !existing && !historicalBoundary);
      this.database.exec('RELEASE agent_turn_summary');
    } catch (error) {
      this.database.exec('ROLLBACK TO agent_turn_summary; RELEASE agent_turn_summary');
      throw error;
    }
    return summary;
  }

  prepareChatAgentCommandsForStartup(): ThreadId[] {
    this.database
      .prepare(
        "UPDATE chat_agent_commands SET status = 'pending', updated_at = ? WHERE status = 'running'",
      )
      .run(new Date().toISOString());
    const rows = this.database
      .prepare(
        "SELECT DISTINCT thread_id FROM chat_agent_commands WHERE status = 'pending' ORDER BY thread_id",
      )
      .all() as Array<{ thread_id: string }>;
    return rows.map(({ thread_id }) => ThreadIdSchema.parse(thread_id));
  }

  claimChatAgentNotification(
    key: string,
    parentThreadId: ThreadId,
    childThreadId: ThreadId,
  ): boolean {
    const result = this.database
      .prepare(
        'INSERT OR IGNORE INTO chat_agent_notifications(notification_key, parent_thread_id, child_thread_id, created_at) VALUES (?, ?, ?, ?)',
      )
      .run(key, parentThreadId, childThreadId, new Date().toISOString());
    return result.changes > 0;
  }

  /** Reads one Message independently from the bounded Timeline window. */
  getChatMessage(messageId: ChatMessage['id']): ChatMessage | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM chat_messages WHERE message_id = ?')
      .get(messageId) as { snapshot_json: string } | undefined;
    return row ? ChatMessageSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Reads the user-send timestamp shared by conversation navigation projections. */
  getLatestChatUserMessageAt(threadId: ThreadId): string | undefined {
    const row = this.database
      .prepare(
        "SELECT MAX(created_at) AS sent_at FROM chat_messages WHERE thread_id = ? AND json_extract(snapshot_json, '$.role') = 'user' AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification'",
      )
      .get(threadId) as { sent_at: string | null };
    return row.sent_at ?? undefined;
  }

  /** Reads the newest assistant body response timestamp without hydrating the Chat timeline. */
  getLatestChatAssistantResponseAt(threadId: ThreadId): string | undefined {
    const row = this.database
      .prepare(
        `
      SELECT COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at) AS response_at
      FROM chat_messages
      WHERE thread_id = ?
        AND json_extract(snapshot_json, '$.role') = 'assistant'
        AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant'
        AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0
      ORDER BY created_at DESC, message_id DESC
      LIMIT 1
    `,
      )
      .get(threadId) as { response_at: string } | undefined;
    return row?.response_at;
  }

  /** Reads the newest non-empty assistant body without hydrating the Chat timeline. */
  getLatestChatAssistantContent(threadId: ThreadId): string | undefined {
    const row = this.database
      .prepare(
        `
      SELECT json_extract(snapshot_json, '$.content') AS content
      FROM chat_messages
      WHERE thread_id = ?
        AND json_extract(snapshot_json, '$.role') = 'assistant'
        AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant'
        AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0
      ORDER BY COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at) DESC,
        created_at DESC,
        message_id DESC
      LIMIT 1
    `,
      )
      .get(threadId) as { content: string } | undefined;
    return row?.content;
  }

  /** Reads the newest Activity title without hydrating the Chat timeline. */
  getLatestChatActivityTitle(threadId: ThreadId): string | undefined {
    const row = this.database
      .prepare(
        `
      SELECT json_extract(snapshot_json, '$.title') AS title
      FROM chat_activities
      WHERE thread_id = ?
      ORDER BY created_at DESC, activity_id DESC
      LIMIT 1
    `,
      )
      .get(threadId) as { title: string | null } | undefined;
    return row?.title ?? undefined;
  }

  /** Returns whether the specified Turn produced a settled structured plan. */
  hasCompletedChatPlan(threadId: ThreadId, turnId: TurnId): boolean {
    return Boolean(
      this.database
        .prepare(
          `
      SELECT 1 FROM chat_activities
      WHERE thread_id = ?
        AND json_extract(snapshot_json, '$.turnId') = ?
        AND json_extract(snapshot_json, '$.kind') = 'plan'
        AND json_extract(snapshot_json, '$.status') IN ('done', 'resolved')
      LIMIT 1
    `,
        )
        .get(threadId, turnId),
    );
  }

  /** Reads one Activity independently from the bounded Timeline window. */
  getChatActivity(activityId: string): ChatActivity | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM chat_activities WHERE activity_id = ?')
      .get(activityId) as { snapshot_json: string } | undefined;
    return row ? ChatActivitySchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Restores native incremental task state even when its last update is outside the Timeline page. */
  getLatestChatTaskList(threadId: ThreadId, eventType: string): ChatActivity | undefined {
    const row = this.database
      .prepare(
        `
      SELECT snapshot_json FROM chat_activities
      WHERE thread_id = ? AND json_extract(snapshot_json, '$.eventType') = ?
        AND json_type(snapshot_json, '$.steps') = 'array'
      ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC
      LIMIT 1
    `,
      )
      .get(threadId, eventType) as { snapshot_json: string } | undefined;
    return row ? ChatActivitySchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Lists every durable Activity for one Turn in presentation order. */
  listChatTurnActivities(threadId: ThreadId, turnId: TurnId): ChatActivity[] {
    const rows = this.database
      .prepare(
        `
      SELECT snapshot_json FROM chat_activities
      WHERE thread_id = ? AND json_extract(snapshot_json, '$.turnId') = ?
      ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, activity_id
    `,
      )
      .all(threadId, turnId) as Array<{ snapshot_json: string }>;
    return rows.map(({ snapshot_json }) => ChatActivitySchema.parse(JSON.parse(snapshot_json)));
  }

  /** Reads the entire logical turn, independently of the paged Renderer timeline. */
  listLogicalTurnActivities(threadId: ThreadId, turnId: TurnId): ChatActivity[] {
    const rows = this.database
      .prepare(
        "SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId'))=? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, activity_id",
      )
      .all(threadId, turnId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatActivitySchema.parse(JSON.parse(row.snapshot_json)));
  }

  /** Lists unresolved Activities that must be settled when a native Session exits. */
  listPendingChatActivities(threadId: ThreadId, turnId?: TurnId): ChatActivity[] {
    const rows = turnId
      ? this.database
          .prepare(
            `
          SELECT snapshot_json FROM chat_activities
          WHERE thread_id = ? AND json_extract(snapshot_json, '$.turnId') = ?
            AND json_extract(snapshot_json, '$.status') IN ('pending', 'running')
          ORDER BY created_at, activity_id
        `,
          )
          .all(threadId, turnId)
      : this.database
          .prepare(
            `
          SELECT snapshot_json FROM chat_activities
          WHERE thread_id = ? AND json_extract(snapshot_json, '$.status') IN ('pending', 'running')
          ORDER BY created_at, activity_id
        `,
          )
          .all(threadId);
    return (rows as Array<{ snapshot_json: string }>).map(({ snapshot_json }) =>
      ChatActivitySchema.parse(JSON.parse(snapshot_json)),
    );
  }

  /** Updates turn settings while preserving the Provider instance bound to an existing session. */
  updateChatThreadConfiguration(
    threadId: ThreadId,
    patch: Pick<
      ChatThread,
      'providerInstanceId' | 'modelId' | 'modelOptions' | 'runtimeMode' | 'interactionMode'
    > &
      Partial<Pick<ChatThread, 'autoAcceptPermissions' | 'providerAccountId'>>,
    options: { allowProviderChange?: boolean } = {},
  ): ChatThread {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const current = this.requireChatThread(threadId);
      const locked =
        (current.status === 'running' || !options.allowProviderChange) &&
        (current.configurationLocked || current.messageCount > 0);
      if (locked && current.providerInstanceId !== patch.providerInstanceId)
        throw new HearthRuntimeError(
          'CHAT_THREAD_CONFIGURATION_LOCKED',
          'Start a new conversation to change Provider instances.',
        );
      if (locked && (current.providerAccountId ?? null) !== (patch.providerAccountId ?? null))
        throw new HearthRuntimeError(
          'CHAT_THREAD_CONFIGURATION_LOCKED',
          'Start a new conversation to change Provider accounts.',
        );
      const updatedAt = new Date().toISOString();
      const next = ChatThreadSchema.parse({
        ...current,
        ...patch,
        // Older running records have no snapshot; freeze their settings before the first edit.
        turnConfiguration:
          current.turnConfiguration ??
          (current.status === 'running' ? ChatTurnConfigurationSchema.parse(current) : undefined),
        providerAccountId: patch.providerAccountId,
        updatedAt,
      });
      this.writeChatThread(next);
      this.writeChatEvent(randomUUID(), next.id, 'thread.configuration-updated', {}, updatedAt);
      this.database.exec('COMMIT');
      return next;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Savepoints keep submission updates atomic both alone and inside command transactions. */
  private composerTransaction<T>(operation: () => T): T {
    this.database.exec('SAVEPOINT composer_submission');
    try {
      const result = operation();
      this.database.exec('RELEASE composer_submission');
      return result;
    } catch (error) {
      this.database.exec('ROLLBACK TO composer_submission');
      this.database.exec('RELEASE composer_submission');
      throw error;
    }
  }

  getComposerSubmission(commandId: ChatCommandId): ChatComposerSubmission | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM chat_composer_submissions WHERE command_id = ?')
      .get(commandId) as { snapshot_json: string } | undefined;
    return row ? ChatComposerSubmissionSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  /** Only unsettled submissions travel with Thread snapshots; terminal receipts remain queryable. */
  listComposerSubmissions(threadId: ThreadId): ChatComposerSubmission[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_composer_submissions
      WHERE thread_id = ? AND (json_extract(snapshot_json, '$.status') IN ('preparing', 'queued', 'starting')
        OR json_extract(snapshot_json, '$.recovery') = 'pending') ORDER BY rowid`,
      )
      .all(threadId) as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatComposerSubmissionSchema.parse(JSON.parse(row.snapshot_json)));
  }

  registerComposerSubmission(input: ChatSendInput): {
    submission: ChatComposerSubmission;
    replayed: boolean;
  } {
    if (!input.composerDraft || input.document?.sourcePlan || input.source === 'agent-notification')
      throw new HearthRuntimeError(
        'CHAT_SUBMISSION_INVALID',
        'Only Composer messages can retain a draft.',
      );
    // Draft revisions may advance while the identical command is being reconciled.
    const fingerprint = createHash('sha256')
      .update(JSON.stringify({ ...input, expectedDraftRevision: undefined }))
      .digest('hex');
    return this.composerTransaction(() => {
      const old = this.database
        .prepare('SELECT fingerprint FROM chat_composer_submissions WHERE command_id = ?')
        .get(input.commandId) as { fingerprint: string } | undefined;
      if (old) {
        if (old.fingerprint !== fingerprint)
          throw new HearthRuntimeError(
            'CHAT_COMMAND_ID_CONFLICT',
            'This command contains different content.',
          );
        return { submission: this.getComposerSubmission(input.commandId)!, replayed: true };
      }
      const thread = this.requireChatThread(input.threadId);
      if (thread.archivedAt || thread.archiveOperation)
        throw new HearthRuntimeError(
          'CHAT_ARCHIVED',
          'Restore this conversation before sending messages.',
        );
      if (
        input.expectedDraftRevision !== undefined &&
        input.expectedDraftRevision !== thread.draftRevision
      )
        throw new HearthRuntimeError(
          'CHAT_DRAFT_REVISION_CONFLICT',
          'The draft changed before submission.',
          true,
        );
      const submission = ChatComposerSubmissionSchema.parse({ ...input, status: 'preparing' });
      this.database
        .prepare(
          `INSERT INTO chat_composer_submissions
        (command_id, thread_id, message_id, fingerprint, snapshot_json, original_json) VALUES (?, ?, ?, ?, ?, ?)`,
        )
        .run(
          input.commandId,
          input.threadId,
          input.messageId,
          fingerprint,
          JSON.stringify(submission),
          JSON.stringify(input),
        );
      this.writeChatThread({
        ...thread,
        draft: '',
        draftDocument: undefined,
        draftRevision: thread.draftRevision + 1,
      });
      this.writeChatEvent(
        randomUUID(),
        input.threadId,
        'submission.preparing',
        {},
        new Date().toISOString(),
      );
      return { submission, replayed: false };
    });
  }

  updateComposerSubmission(
    commandId: ChatCommandId,
    patch: Partial<ChatComposerSubmission>,
  ): ChatComposerSubmission | undefined {
    return this.composerTransaction(() => {
      const current = this.getComposerSubmission(commandId);
      if (!current) return undefined;
      if (
        ['started', 'cancelled'].includes(current.status) &&
        patch.status &&
        patch.status !== current.status
      )
        return current;
      const next = ChatComposerSubmissionSchema.parse({ ...current, ...patch });
      const release =
        next.status === 'started' || next.recovery === 'restored' || next.recovery === 'retained';
      if (release) {
        next.content = '';
        next.document = undefined;
      }
      this.database
        .prepare(
          `UPDATE chat_composer_submissions SET snapshot_json = ?,
        original_json = CASE WHEN ? THEN NULL ELSE original_json END WHERE command_id = ?`,
        )
        .run(JSON.stringify(next), Number(release), commandId);
      this.writeChatEvent(
        randomUUID(),
        next.threadId,
        'submission.updated',
        {},
        new Date().toISOString(),
      );
      return next;
    });
  }

  getComposerSubmissionForMessage(messageId: ChatMessageId): ChatComposerSubmission | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM chat_composer_submissions WHERE message_id = ?')
      .get(messageId) as { snapshot_json: string } | undefined;
    return row ? ChatComposerSubmissionSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  updateComposerMessage(messageId: ChatMessageId, patch: Partial<ChatComposerSubmission>): void {
    const submission = this.getComposerSubmissionForMessage(messageId);
    if (submission) this.updateComposerSubmission(submission.commandId, patch);
  }

  restoreComposerSubmission(input: ChatSubmissionRestoreInput): ChatThread {
    return this.composerTransaction(() => {
      const submission = this.getComposerSubmission(input.commandId);
      const thread = this.requireChatThread(input.threadId);
      if (!submission || submission.threadId !== thread.id)
        throw new HearthRuntimeError('CHAT_SUBMISSION_NOT_FOUND', 'Submission not found.');
      if (submission.recovery !== 'pending') return thread;
      if (!['failed', 'cancelled'].includes(submission.status))
        throw new HearthRuntimeError('CHAT_SUBMISSION_PENDING', 'The submission has not settled.');
      if (input.retain) {
        // Pre-acceptance failures have no Timeline projection yet. Preserve their content
        // there before releasing the backup when a newer draft owns the Composer.
        if (!this.getChatMessage(submission.messageId)) {
          this.writeChatMessage(
            ChatMessageSchema.parse({
              id: submission.messageId,
              threadId: thread.id,
              role: 'user',
              ordinal: thread.nextOrdinal,
              content: submission.content,
              document: submission.document,
              status: 'failed',
              createdAt: submission.createdAt,
              updatedAt: new Date().toISOString(),
            }),
          );
          this.writeChatThread({
            ...thread,
            messageCount: thread.messageCount + 1,
            nextOrdinal: thread.nextOrdinal + 1,
          });
        }
        this.updateComposerSubmission(input.commandId, { recovery: 'retained' });
        return this.requireChatThread(thread.id);
      }
      if (
        thread.draftRevision !== input.expectedDraftRevision ||
        hasChatDraftContent(thread.draft, thread.draftDocument)
      )
        throw new HearthRuntimeError(
          'CHAT_DRAFT_BUSY',
          'The Composer contains a newer draft.',
          true,
        );
      const row = this.database
        .prepare('SELECT original_json FROM chat_composer_submissions WHERE command_id = ?')
        .get(input.commandId) as { original_json: string | null };
      const original = row.original_json
        ? (JSON.parse(row.original_json) as ChatSendInput)
        : undefined;
      if (!original?.composerDraft)
        throw new HearthRuntimeError('CHAT_SUBMISSION_NOT_FOUND', 'Original draft not found.');
      const message = this.getChatMessage(submission.messageId);
      const next = {
        ...thread,
        draft: original.composerDraft.text,
        draftDocument: original.composerDraft.document,
        draftRevision: thread.draftRevision + 1,
        failedComposerMessageIds:
          message && !message.turnId
            ? [...new Set([...(thread.failedComposerMessageIds ?? []), message.id])]
            : thread.failedComposerMessageIds,
      };
      this.writeChatThread(next);
      this.updateComposerSubmission(input.commandId, { recovery: 'restored' });
      return this.requireChatThread(thread.id);
    });
  }

  /** Persists a draft without locking Provider or model selection. */
  updateChatDraft(
    threadId: ThreadId,
    expectedDraftRevision: number,
    draft: string,
    draftDocument?: ChatThread['draftDocument'],
    failedComposerMessageIds?: ChatThread['failedComposerMessageIds'],
  ): ChatThread {
    const current = this.requireChatThread(threadId);
    if (current.draftRevision !== expectedDraftRevision)
      throw new HearthRuntimeError(
        'CHAT_DRAFT_REVISION_CONFLICT',
        'The draft changed before it could be saved.',
        true,
      );
    for (const id of failedComposerMessageIds ?? []) {
      if (current.failedComposerMessageIds?.includes(id)) continue;
      const message = this.getChatMessage(id);
      if (
        message?.threadId !== threadId ||
        message.role !== 'user' ||
        message.source === 'agent-notification' ||
        message.status !== 'failed' ||
        message.turnId
      )
        throw new HearthRuntimeError(
          'CHAT_MESSAGE_NOT_RESTORABLE',
          'Only failed startup messages from this Chat can be restored to the Composer.',
        );
    }
    const next = ChatThreadSchema.parse({
      ...current,
      draft,
      draftDocument,
      failedComposerMessageIds: failedComposerMessageIds?.length
        ? [...new Set([...(current.failedComposerMessageIds ?? []), ...failedComposerMessageIds])]
        : current.failedComposerMessageIds,
      draftRevision: current.draftRevision + 1,
      updatedAt: new Date().toISOString(),
    });
    this.writeChatThread(next);
    this.writeChatEvent(randomUUID(), next.id, 'thread.draft-updated', {}, next.updatedAt);
    return next;
  }

  /** Returns the durable result of an already accepted command. */
  getChatCommandReceipt(commandId: ChatCommandId): ChatCommandReceipt | undefined {
    const row = this.database
      .prepare(
        `
      SELECT r.command_id, r.thread_id, r.result_sequence, r.accepted_at, e.event_type
      FROM chat_command_receipts r LEFT JOIN chat_events e ON e.sequence = r.result_sequence
      WHERE r.command_id = ?
    `,
      )
      .get(commandId) as
      | {
          command_id: string;
          thread_id: string;
          result_sequence: number;
          accepted_at: string;
          event_type: string;
        }
      | undefined;
    return row
      ? {
          commandId: ChatCommandIdSchema.parse(row.command_id),
          threadId: ThreadIdSchema.parse(row.thread_id),
          sequence: row.result_sequence,
          acceptedAt: row.accepted_at,
          disposition: row.event_type === 'thread.message-queued' ? 'queued' : 'started',
        }
      : undefined;
  }

  /** Persists a queue decision and its event in the same transaction as any draft transfer. */
  updateChatMessageQueue(
    threadId: ThreadId,
    update: (thread: ChatThread) => ChatThread,
    queued?: ChatQueuedMessage,
  ): ChatThread {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const current = this.requireChatThread(threadId);
      const next = ChatThreadSchema.parse(update(current));
      this.writeChatThread(next);
      if (queued)
        this.updateComposerMessage(queued.messageId, { status: 'queued', wasQueued: true });
      const event = this.database
        .prepare(
          'INSERT INTO chat_events(event_id, thread_id, event_type, payload_json, created_at, command_id) VALUES (?, ?, ?, ?, ?, ?)',
        )
        .run(
          randomUUID(),
          threadId,
          queued ? 'thread.message-queued' : 'thread.queue-updated',
          JSON.stringify({ messageId: queued?.messageId }),
          new Date().toISOString(),
          queued?.commandId ?? null,
        );
      if (queued)
        this.database
          .prepare(
            'INSERT INTO chat_command_receipts(command_id, thread_id, result_sequence, accepted_at) VALUES (?, ?, ?, ?)',
          )
          .run(queued.commandId, threadId, Number(event.lastInsertRowid), queued.createdAt);
      this.database.exec('COMMIT');
      return next;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Accepts a submission without creating a user Message or changing the active Turn. */
  enqueueChatMessage(
    threadId: ThreadId,
    input: ChatQueuedMessage,
    expectedDraftRevision?: number,
  ): ChatThread {
    const item = ChatQueuedMessageSchema.parse(input);
    return this.updateChatMessageQueue(
      threadId,
      (current) => {
        if (current.archivedAt || current.archiveOperation)
          throw new HearthRuntimeError(
            'CHAT_ARCHIVED',
            'Restore this conversation before sending messages.',
          );
        if (
          current.messageQueue?.items.some((message) => message.messageId === item.messageId) ||
          this.getChatMessage(item.messageId)
        )
          throw new HearthRuntimeError(
            'CHAT_MESSAGE_ALREADY_EXISTS',
            'This message already exists.',
          );
        const clearDraft =
          !this.getComposerSubmission(item.commandId) &&
          (expectedDraftRevision === undefined || current.draftRevision === expectedDraftRevision);
        return {
          ...current,
          messageQueue: {
            ...(current.messageQueue ?? { paused: false }),
            items: [...(current.messageQueue?.items ?? []), item],
          },
          ...(clearDraft
            ? { draft: '', draftDocument: undefined, draftRevision: current.draftRevision + 1 }
            : {}),
        };
      },
      item,
    );
  }

  /** Moves queued content back to an empty draft atomically, or removes it without touching the draft. */
  manageChatMessageQueue(input: ChatQueueActionInput): ChatThread {
    return this.updateChatMessageQueue(input.threadId, (current) => {
      const queue = current.messageQueue ?? { items: [], paused: false };
      if (input.action === 'resume')
        return {
          ...current,
          messageQueue: { ...queue, paused: false, reason: undefined, error: undefined },
        };
      const item = queue.items.find((message) => message.messageId === input.messageId);
      if (!item)
        throw new HearthRuntimeError(
          'CHAT_QUEUE_CHANGED',
          'The queued message has already been removed or sent.',
        );
      if (
        input.action === 'edit' &&
        (hasChatDraftContent(current.draft, current.draftDocument) ||
          current.draftRevision !== input.expectedDraftRevision)
      )
        throw new HearthRuntimeError(
          'CHAT_DRAFT_BUSY',
          'Send or clear the current draft before editing a queued message.',
        );
      this.updateComposerMessage(item.messageId, { status: 'cancelled', recovery: 'retained' });
      return {
        ...current,
        messageQueue: {
          ...queue,
          items: queue.items.filter((message) => message.messageId !== item.messageId),
        },
        ...(input.action === 'edit'
          ? {
              draft: item.content,
              draftDocument: item.document,
              draftRevision: current.draftRevision + 1,
            }
          : {}),
      };
    });
  }

  /** Atomically accepts one turn command and records its idempotency receipt. */
  acceptChatTurnCommand(input: {
    commandId: ChatCommandId;
    messageEventId: string;
    requestEventId: string;
    message: ChatMessage;
    allowRunning?: boolean;
    queuedMessageId?: ChatMessage['id'];
    expectedDraftRevision?: number;
  }): { receipt: ChatCommandReceipt; thread: ChatThread; replayed: boolean } {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const existing = this.getChatCommandReceipt(input.commandId);
      if (existing) {
        if (existing.threadId !== input.message.threadId)
          throw new HearthRuntimeError(
            'CHAT_COMMAND_ID_CONFLICT',
            'The command identifier is already owned by another Thread.',
          );
        const thread = this.requireChatThread(input.message.threadId);
        this.database.exec('COMMIT');
        return { receipt: existing, thread, replayed: true };
      }

      let current = this.requireChatThread(input.message.threadId);
      if (current.archivedAt || current.archiveOperation)
        throw new HearthRuntimeError(
          'CHAT_ARCHIVED',
          'Restore this conversation before sending messages.',
        );
      if (current.status === 'running' && !input.allowRunning)
        throw new HearthRuntimeError(
          'TURN_ALREADY_ACTIVE',
          'Wait for the current turn or stop it before sending another message.',
        );
      if (!current.providerInstanceId || !current.modelId)
        throw new HearthRuntimeError(
          'CHAT_THREAD_CONFIGURATION_REQUIRED',
          'Select a Provider and model before sending.',
        );
      const duplicate = this.database
        .prepare('SELECT thread_id FROM chat_messages WHERE message_id = ?')
        .get(input.message.id) as { thread_id: string } | undefined;
      if (duplicate)
        throw new HearthRuntimeError(
          'CHAT_MESSAGE_ALREADY_EXISTS',
          `Message ${input.message.id} already exists.`,
        );

      if (
        input.queuedMessageId &&
        current.messageQueue?.items[0]?.messageId !== input.queuedMessageId
      )
        throw new HearthRuntimeError('CHAT_QUEUE_CHANGED', 'The next queued message has changed.');

      const submission = this.getComposerSubmissionForMessage(input.message.id);
      if (submission && ['cancelled', 'failed'].includes(submission.status))
        throw new HearthRuntimeError(
          'CHAT_SUBMISSION_CANCELLED',
          'This submission has been cancelled.',
        );
      const sourcePlan = input.message.document?.sourcePlan;
      if (sourcePlan) {
        const owner = this.requireChatThread(ThreadIdSchema.parse(sourcePlan.threadId));
        const request = owner.pendingPlanRequest;
        if (
          owner.workspaceId !== current.workspaceId ||
          owner.archivedAt ||
          owner.archiveOperation ||
          owner.status === 'running' ||
          !request ||
          request.messageId !== sourcePlan.messageId ||
          (sourcePlan.requestId && request.id !== sourcePlan.requestId) ||
          !this.getChatPlan(owner.id)
        )
          throw new HearthRuntimeError(
            'CHAT_PLAN_UNAVAILABLE',
            'This plan is no longer available for execution.',
          );
        const approved = {
          ...owner,
          pendingPlanRequest: undefined,
          implementedPlans: [
            ...(owner.implementedPlans ?? []),
            {
              messageId: sourcePlan.messageId,
              targetThreadId: current.id,
              targetMessageId: input.message.id,
            },
          ],
          updatedAt: input.message.createdAt,
        };
        this.writeChatThread(approved);
        this.writeChatEvent(
          randomUUID(),
          owner.id,
          'plan.resolved',
          {
            requestId: request.id,
            outcome: 'approved',
            targetThreadId: current.id,
            targetMessageId: input.message.id,
          },
          input.message.createdAt,
        );
        if (owner.id === current.id) current = approved;
      }
      if (
        input.message.source !== 'agent-notification' &&
        !input.allowRunning &&
        current.pendingPlanRequest
      ) {
        this.writeChatEvent(
          randomUUID(),
          current.id,
          'plan.resolved',
          { requestId: current.pendingPlanRequest.id, outcome: 'superseded' },
          input.message.createdAt,
        );
        current = { ...current, pendingPlanRequest: undefined };
      }
      this.writeChatMessage(input.message);
      const visibleUserMessage = input.message.source !== 'agent-notification';
      // Queue consumption must never erase a draft entered while the preceding Turn was running.
      const clearDraft =
        visibleUserMessage &&
        // Plan implementation is an independent command, not a submission of the Composer draft.
        !input.message.document?.sourcePlan &&
        !input.queuedMessageId &&
        !this.getComposerSubmissionForMessage(input.message.id) &&
        (input.expectedDraftRevision === undefined ||
          input.expectedDraftRevision === current.draftRevision);
      const next = ChatThreadSchema.parse({
        ...current,
        title:
          visibleUserMessage &&
          !current.manualTitle &&
          current.messageCount === 0 &&
          current.title === 'New Chat'
            ? Array.from(input.message.content.replace(/\s+/gu, ' ').trim())
                .slice(0, 80)
                .join('') || current.title
            : current.title,
        ...(visibleUserMessage && current.messageCount === 0
          ? {
              titleRead: {
                messageId: input.message.id,
                ...(input.message.logicalTurnId || input.message.turnId
                  ? { turnId: input.message.logicalTurnId ?? input.message.turnId }
                  : {}),
                consumed: false,
                status: 'pending',
                attempts: 0,
              },
            }
          : {}),
        messageCount: current.messageCount + (visibleUserMessage ? 1 : 0),
        nextOrdinal: Math.max(current.nextOrdinal, input.message.ordinal + 1),
        configurationLocked: true,
        status: 'running',
        turnConfiguration:
          input.allowRunning && current.turnConfiguration
            ? current.turnConfiguration
            : ChatTurnConfigurationSchema.parse(current),
        draft: clearDraft ? '' : current.draft,
        draftDocument: clearDraft ? undefined : current.draftDocument,
        draftRevision: current.draftRevision + (clearDraft ? 1 : 0),
        messageQueue:
          input.queuedMessageId && current.messageQueue
            ? { ...current.messageQueue, items: current.messageQueue.items.slice(1) }
            : current.messageQueue && !current.messageQueue.items.length && visibleUserMessage
              ? { items: [], paused: false }
              : current.messageQueue,
        updatedAt: input.message.updatedAt,
      });
      this.writeChatThread(next);
      this.database
        .prepare(
          `
        INSERT INTO chat_events(event_id, thread_id, event_type, payload_json, created_at, command_id)
        VALUES (?, ?, ?, ?, ?, ?)
      `,
        )
        .run(
          input.messageEventId,
          next.id,
          'thread.message-sent',
          JSON.stringify({ messageId: input.message.id }),
          input.message.createdAt,
          input.commandId,
        );
      const eventResult = this.database
        .prepare(
          `
        INSERT INTO chat_events(event_id, thread_id, event_type, payload_json, created_at, command_id)
        VALUES (?, ?, ?, ?, ?, ?)
      `,
        )
        .run(
          input.requestEventId,
          next.id,
          'thread.turn-start-requested',
          JSON.stringify({ messageId: input.message.id }),
          input.message.createdAt,
          input.commandId,
        );
      this.updateComposerMessage(input.message.id, { status: 'starting' });
      const sequence = Number(eventResult.lastInsertRowid);
      this.database
        .prepare(
          `
        INSERT INTO chat_command_receipts(command_id, thread_id, result_sequence, accepted_at)
        VALUES (?, ?, ?, ?)
      `,
        )
        .run(input.commandId, next.id, sequence, input.message.createdAt);
      // Accepting the first local message permanently transfers history ownership to Hearth.
      this.database
        .prepare(
          `
        UPDATE provider_history_imports
        SET activated_at = COALESCE(activated_at, ?)
        WHERE thread_id = ?
      `,
        )
        .run(input.message.createdAt, next.id);
      this.database.exec('COMMIT');
      return {
        receipt: {
          commandId: input.commandId,
          threadId: next.id,
          sequence,
          acceptedAt: input.message.createdAt,
          disposition: 'started',
        },
        thread: next,
        replayed: false,
      };
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Replaces one Message projection and the associated Thread projection atomically. */
  saveChatMessageProjection(
    thread: ChatThread,
    message: ChatMessage,
    eventId: string,
    eventType: string,
  ): void {
    const threadValue = ChatThreadSchema.parse(thread);
    const messageValue = ChatMessageSchema.parse(message);
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const existing = this.database
        .prepare('SELECT 1 FROM chat_messages WHERE message_id = ?')
        .get(messageValue.id);
      this.writeChatMessage(messageValue);
      if (messageValue.role === 'user') {
        if (messageValue.turnId)
          this.updateComposerMessage(messageValue.id, { status: 'started', recovery: undefined });
        else if (messageValue.status === 'failed')
          this.updateComposerMessage(messageValue.id, { status: 'failed', recovery: 'pending' });
      }

      const next = existing
        ? threadValue
        : ChatThreadSchema.parse({ ...threadValue, messageCount: threadValue.messageCount + 1 });
      this.writeChatThread(next);
      this.writeChatEvent(
        eventId,
        threadValue.id,
        eventType,
        { messageId: messageValue.id },
        messageValue.updatedAt,
      );
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Replaces one activity projection and advances its Thread projection atomically. */
  saveChatActivityProjection(thread: ChatThread, activity: ChatActivity, eventId: string): void {
    const threadValue = ChatThreadSchema.parse(thread);
    const activityValue = ChatActivitySchema.parse(activity);
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.database
        .prepare(
          `
        INSERT INTO chat_activities(activity_id, thread_id, snapshot_json, created_at, updated_at)
        VALUES (?, ?, ?, ?, ?)
        ON CONFLICT(activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
      `,
        )
        .run(
          activityValue.id,
          activityValue.threadId,
          JSON.stringify(activityValue),
          activityValue.createdAt,
          activityValue.updatedAt,
        );
      this.writeChatThread(threadValue);
      this.writeChatEvent(
        eventId,
        threadValue.id,
        activityValue.eventType,
        { activityId: activityValue.id },
        activityValue.updatedAt,
      );
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Lists durable archive entries and interrupted archive operations without loading messages. */
  /** Only archive operations whose native phase already committed need startup reconciliation. */
  listStartupArchivedChatThreads(): ChatThread[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_threads
      WHERE COALESCE(json_extract(snapshot_json, '$.branch.active'), 1) = 1
        AND json_extract(snapshot_json, '$.archiveOperation.nativeDone') = 1`,
      )
      .all() as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  listArchivedChatThreads(includeOperations = false): ChatThread[] {
    const rows = this.database
      .prepare(
        `SELECT snapshot_json FROM chat_threads WHERE COALESCE(json_extract(snapshot_json, '$.branch.active'), 1) = 1 AND (json_extract(snapshot_json, '$.archivedAt') IS NOT NULL ${includeOperations ? "OR json_extract(snapshot_json, '$.archiveOperation') IS NOT NULL" : ''}) ORDER BY json_extract(snapshot_json, '$.archivedAt') DESC`,
      )
      .all() as Array<{ snapshot_json: string }>;
    return rows.map((row) => ChatThreadSchema.parse(JSON.parse(row.snapshot_json)));
  }

  /** Commits the archive projection and Tab removal together. */
  commitChatArchive(thread: ChatThread, session?: WorkspaceSession): void {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.saveChatThread(thread);
      if (thread.branch)
        for (const member of this.listChatThreads(thread.workspaceId)) {
          if (member.id !== thread.id && member.branch?.rootThreadId === thread.branch.rootThreadId)
            this.saveChatThread({
              ...member,
              archivedAt: thread.archivedAt,
              archiveOperation: null,
            });
        }
      if (session)
        this.database
          .prepare(
            'INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(workspace_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at, schema_version=excluded.schema_version',
          )
          .run(
            session.workspaceId,
            session.schemaVersion,
            JSON.stringify(WorkspaceSessionSchema.parse(session)),
            session.updatedAt,
          );
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Atomically removes a local conversation and its views without contacting the Provider. */
  removeChat(threadId: ThreadId, session: WorkspaceSession): void {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.requireChatThread(threadId);
      const owner = this.requireChatThread(threadId);
      const members = owner.branch
        ? this.listChatThreads(owner.workspaceId).filter(
            (member) => member.branch?.rootThreadId === owner.branch!.rootThreadId,
          )
        : [owner];
      for (const child of members.flatMap((member) => this.listChatChildThreads(member.id))) {
        const detached = { ...child, parentThreadId: null, updatedAt: new Date().toISOString() };
        this.writeChatThread(detached);
        this.database
          .prepare(
            `UPDATE chat_agent_commands
          SET parent_thread_id = thread_id, root_thread_id = thread_id,
            root_turn_id = NULL, owner_turn_id = NULL, updated_at = ?
          WHERE thread_id = ? AND status IN ('pending', 'running')`,
          )
          .run(detached.updatedAt, child.id);
        this.writeChatEvent(randomUUID(), child.id, 'thread.updated', {}, detached.updatedAt);
      }
      const root = this.requireChatThread(threadId).branch?.rootThreadId ?? threadId;
      this.database
        .prepare(
          "DELETE FROM chat_threads WHERE thread_id = ? OR json_extract(snapshot_json, '$.branch.rootThreadId') = ?",
        )
        .run(root, root);
      this.database
        .prepare(
          'INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(workspace_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at, schema_version=excluded.schema_version',
        )
        .run(
          session.workspaceId,
          session.schemaVersion,
          JSON.stringify(WorkspaceSessionSchema.parse(session)),
          session.updatedAt,
        );
      this.database.exec('COMMIT');
      for (const member of members) void this.turnDiffs.delete(member.id).catch(() => undefined);
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Permanently deletes only an archived local conversation and its cascading child records. */
  deleteArchivedChat(threadId: ThreadId): void {
    const thread = this.getChatThread(threadId);
    if (!thread?.archivedAt || thread.archiveOperation)
      throw new HearthRuntimeError(
        'CHAT_DELETE_NOT_ARCHIVED',
        'Only settled archived conversations can be deleted.',
      );
    const root = thread.branch?.rootThreadId ?? threadId;
    const members = this.listChatThreads(thread.workspaceId).filter(
      (member) => member.id === root || member.branch?.rootThreadId === root,
    );
    this.database
      .prepare(
        "DELETE FROM chat_threads WHERE thread_id = ? OR json_extract(snapshot_json, '$.branch.rootThreadId') = ?",
      )
      .run(root, root);
    for (const member of members) void this.turnDiffs.delete(member.id).catch(() => undefined);
  }

  /** Removes a confirmed remote deletion without touching a different host's Thread. */
  deleteRemoteChatMirror(threadId: ThreadId, hostId: SshConnectionProfileId): void {
    const root = this.getChatThread(threadId)?.branch?.rootThreadId ?? threadId;
    this.database
      .prepare(
        `
      DELETE FROM chat_threads WHERE (thread_id = ? OR json_extract(snapshot_json, '$.branch.rootThreadId') = ?) AND workspace_id IN (
        SELECT w.id FROM workspaces w JOIN project_host_bindings b ON b.id = w.binding_id
        WHERE b.ssh_target_id = ?
      )
    `,
      )
      .run(root, root, hostId);
  }

  /** Persists an updated Thread state without mutating its fixed identity. */
  saveChatThread(thread: ChatThread): ChatThread {
    const value = ChatThreadSchema.parse({
      ...thread,
      messageQueue:
        thread.messageQueue && (thread.archivedAt || thread.archiveOperation)
          ? { ...thread.messageQueue, paused: true, reason: 'archived' }
          : thread.messageQueue,
    });
    const current = this.requireChatThread(value.id);
    if (current.workspaceId !== value.workspaceId)
      throw new HearthRuntimeError(
        'CHAT_THREAD_WORKSPACE_IMMUTABLE',
        'A Thread cannot move to another Workspace.',
      );
    this.writeChatThread(value);
    this.writeChatEvent(randomUUID(), value.id, 'thread.updated', {}, value.updatedAt);
    return value;
  }

  /** Detaches a managed child and transfers queued work out of its former parent Turn. */
  detachChatAgent(thread: ChatThread): ChatThread {
    const value = ChatThreadSchema.parse(thread);
    const current = this.requireChatThread(value.id);
    if (current.workspaceId !== value.workspaceId)
      throw new HearthRuntimeError(
        'CHAT_THREAD_WORKSPACE_IMMUTABLE',
        'A Thread cannot move to another Workspace.',
      );
    if (!current.parentThreadId)
      throw new HearthRuntimeError('CHAT_AGENT_NOT_FOUND', 'The managed Agent is unavailable.');
    this.database.exec('BEGIN IMMEDIATE');
    try {
      // Retire only projections outside the detached subtree; internal work continues.
      const subtree = new Set<ThreadId>([value.id]);
      const pending = [value.id];
      for (let index = 0; index < pending.length; index++) {
        for (const child of this.listChatChildThreads(pending[index]!)) {
          if (subtree.has(child.id)) continue;
          subtree.add(child.id);
          pending.push(child.id);
        }
      }
      for (const childId of subtree) {
        const records = this.database
          .prepare(
            `SELECT snapshot_json FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution' AND json_extract(snapshot_json, '$.payload.agent.threadId') = ?`,
          )
          .all(childId) as Array<{ snapshot_json: string }>;
        for (const record of records) {
          const execution = ChatAgentExecutionSchema.parse(
            JSON.parse(record.snapshot_json).payload,
          );
          if (
            !subtree.has(execution.agent.parentThreadId) &&
            ['pending', 'running', 'waiting'].includes(execution.agent.status)
          )
            this.writeChatAgentExecution(
              { ...execution.agent, status: 'canceled', updatedAt: value.updatedAt },
              execution.runId,
            );
        }
        if (childId !== value.id)
          this.database
            .prepare(
              `UPDATE chat_agent_commands SET root_thread_id = ?, root_turn_id = ? WHERE thread_id = ? AND status IN ('pending', 'running')`,
            )
            .run(value.id, value.agentTurn?.logicalTurnId ?? null, childId);
      }
      this.writeChatThread(value);
      this.database
        .prepare(
          `UPDATE chat_agent_commands
          SET parent_thread_id = thread_id, root_thread_id = thread_id,
            root_turn_id = NULL, owner_turn_id = NULL, updated_at = ?
          WHERE thread_id = ? AND status IN ('pending', 'running')`,
        )
        .run(value.updatedAt, value.id);
      this.writeChatEvent(randomUUID(), value.id, 'thread.updated', {}, value.updatedAt);
      this.database.exec('COMMIT');
      return value;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  getSession(threadId: ThreadId): ProviderSession | undefined {
    const row = this.database
      .prepare('SELECT snapshot_json FROM provider_sessions WHERE thread_id = ?')
      .get(threadId) as { snapshot_json: string } | undefined;
    return row ? ProviderSessionSchema.parse(JSON.parse(row.snapshot_json)) : undefined;
  }

  saveSession(session: ProviderSession): void {
    const value = ProviderSessionSchema.parse(session);
    const providerAccountId = providerHistoryAccountScope(value.provider, value.providerAccountId);
    const providerAccountKey = providerHistoryAccountKey(providerAccountId);
    const nativeSessionId =
      value.resumeCursor?.provider === 'codex'
        ? value.resumeCursor.threadId
        : value.resumeCursor?.sessionId;
    this.database.exec('BEGIN IMMEDIATE');
    try {
      const binding = this.getProviderHistoryBinding(value.threadId);
      const bindingChanged = Boolean(
        nativeSessionId &&
        binding &&
        (binding.providerInstanceId !== value.providerInstanceId ||
          binding.providerAccountId !== providerAccountId ||
          binding.nativeSessionId !== nativeSessionId),
      );
      if (nativeSessionId) {
        const owner = this.getProviderHistoryThread(
          value.providerInstanceId,
          providerAccountId,
          nativeSessionId,
        );
        if (owner && owner !== value.threadId)
          throw new HearthRuntimeError(
            'PROVIDER_HISTORY_ALREADY_IMPORTED',
            'The native session is already bound to another Thread.',
          );
      }
      if (bindingChanged) {
        // Native item keys are scoped to one session identity. A restored fork must rebuild them from its own transcript.
        this.database
          .prepare('DELETE FROM provider_history_imports WHERE thread_id = ?')
          .run(value.threadId);
      }
      this.database
        .prepare(
          `
        INSERT INTO provider_sessions(thread_id, snapshot_json, updated_at) VALUES (?, ?, ?)
        ON CONFLICT(thread_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
      `,
        )
        .run(value.threadId, JSON.stringify(value), value.updatedAt);
      if (nativeSessionId && (!binding || bindingChanged))
        this.database
          .prepare(
            `
        INSERT INTO provider_history_imports(
          provider_instance_id, provider_account_id, native_session_id, thread_id, synchronized_at,
          activated_at, native_updated_at, last_sync_error
        ) VALUES (?, ?, ?, ?, '1970-01-01T00:00:00.000Z', ?, NULL, NULL)
      `,
          )
          .run(
            value.providerInstanceId,
            providerAccountKey,
            nativeSessionId,
            value.threadId,
            value.updatedAt,
          );
      if (value.status === 'ready' || value.status === 'running')
        this.database
          .prepare(
            'UPDATE provider_history_imports SET activated_at = COALESCE(activated_at, ?) WHERE thread_id = ?',
          )
          .run(value.updatedAt, value.threadId);
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  saveTurn(
    threadId: ThreadId,
    turnId: TurnId,
    status: string,
    createdAt: string,
    nativeRefs?: Record<string, string>,
  ): void {
    this.database
      .prepare(
        `
      INSERT INTO provider_turns(thread_id, turn_id, status, native_refs_json, created_at) VALUES (?, ?, ?, ?, ?)
      ON CONFLICT(thread_id, turn_id) DO UPDATE SET status=excluded.status, native_refs_json=COALESCE(excluded.native_refs_json, provider_turns.native_refs_json)
    `,
      )
      .run(threadId, turnId, status, nativeRefs ? JSON.stringify(nativeRefs) : null, createdAt);
  }

  /** Returns the latest normalized state for one Provider turn. */
  getTurnStatus(threadId: ThreadId, turnId: TurnId): string | undefined {
    const row = this.database
      .prepare('SELECT status FROM provider_turns WHERE thread_id = ? AND turn_id = ?')
      .get(threadId, turnId) as { status: string } | undefined;
    return row?.status;
  }

  listRecoverableSessions(): ProviderSession[] {
    const rows = this.database
      .prepare(
        `SELECT s.snapshot_json FROM provider_sessions s
      LEFT JOIN chat_threads t ON t.thread_id = s.thread_id
      WHERE json_extract(s.snapshot_json, '$.status') <> 'stopped'
        AND NOT EXISTS (SELECT 1 FROM provider_history_imports i WHERE i.thread_id = s.thread_id AND i.activated_at IS NULL)
        AND json_extract(t.snapshot_json, '$.archivedAt') IS NULL
        AND json_extract(t.snapshot_json, '$.archiveOperation') IS NULL
      ORDER BY s.updated_at`,
      )
      .all() as Array<{ snapshot_json: string }>;
    return rows.map(({ snapshot_json }) => ProviderSessionSchema.parse(JSON.parse(snapshot_json)));
  }

  listSessions(): ProviderSession[] {
    const rows = this.database
      .prepare('SELECT snapshot_json FROM provider_sessions ORDER BY updated_at')
      .all() as Array<{ snapshot_json: string }>;
    return rows.map(({ snapshot_json }) => ProviderSessionSchema.parse(JSON.parse(snapshot_json)));
  }

  listSshTargets(): SshTarget[] {
    const rows = this.database
      .prepare('SELECT config_json FROM ssh_targets ORDER BY updated_at DESC, id')
      .all() as Array<{ config_json: string }>;
    return rows.map((row) => SshTargetSchema.parse(JSON.parse(row.config_json)));
  }

  getSshTarget(id: SshConnectionProfileId): SshTarget | undefined {
    const row = this.database
      .prepare('SELECT config_json FROM ssh_targets WHERE id = ?')
      .get(id) as { config_json: string } | undefined;
    return row ? SshTargetSchema.parse(JSON.parse(row.config_json)) : undefined;
  }

  saveSshTarget(target: SshTarget): SshTarget {
    const value = SshTargetSchema.parse(target);
    this.database
      .prepare(
        `
        INSERT INTO ssh_targets(id, source, config_json, updated_at) VALUES (?, ?, ?, ?)
        ON CONFLICT(id) DO UPDATE SET source=excluded.source, config_json=excluded.config_json, updated_at=excluded.updated_at
      `,
      )
      .run(value.id, value.source, JSON.stringify(value), value.updatedAt);
    return value;
  }

  deleteSshTarget(id: SshConnectionProfileId): boolean {
    const value = SshConnectionProfileIdSchema.parse(id);
    return this.database.prepare('DELETE FROM ssh_targets WHERE id = ?').run(value).changes > 0;
  }

  getTerminalAgentRecovery(
    workspaceId: string,
    tabId: string,
    paneId: string,
  ): TerminalAgentRecoveryRecord | undefined {
    const row = this.database
      .prepare(
        `
      SELECT * FROM terminal_agent_recovery WHERE workspace_id = ? AND tab_id = ? AND pane_id = ?
    `,
      )
      .get(workspaceId, tabId, paneId) as Record<string, unknown> | undefined;
    return row ? this.decodeTerminalAgentRecovery(row) : undefined;
  }

  saveTerminalAgentRecovery(record: TerminalAgentRecoveryRecord): void {
    this.database
      .prepare(
        `
      INSERT INTO terminal_agent_recovery(
        workspace_id, tab_id, pane_id, agent_kind, provider_session_id, session_file,
        cwd, config_json, status, captured_at, updated_at, metadata_json
      ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      ON CONFLICT(workspace_id, tab_id, pane_id) DO UPDATE SET
        agent_kind=excluded.agent_kind, provider_session_id=excluded.provider_session_id,
        session_file=excluded.session_file, cwd=excluded.cwd, config_json=excluded.config_json,
        status=excluded.status, captured_at=excluded.captured_at, updated_at=excluded.updated_at,
        metadata_json=CASE WHEN provider_session_id=excluded.provider_session_id AND agent_kind=excluded.agent_kind THEN COALESCE(excluded.metadata_json, metadata_json) ELSE excluded.metadata_json END
    `,
      )
      .run(
        record.workspaceId,
        record.tabId,
        record.paneId,
        record.agentKind,
        record.providerSessionId,
        record.sessionFile ?? null,
        record.cwd,
        JSON.stringify(record.config),
        record.status,
        record.capturedAt,
        record.updatedAt,
        record.metadata ? JSON.stringify(record.metadata) : null,
      );
  }

  deleteTerminalAgentRecovery(workspaceId: string, tabId: string, paneId?: string): void {
    if (paneId) {
      this.database
        .prepare(
          `
        DELETE FROM terminal_agent_recovery WHERE workspace_id = ? AND tab_id = ? AND pane_id = ?
      `,
        )
        .run(workspaceId, tabId, paneId);
      return;
    }
    this.database
      .prepare(
        `
      DELETE FROM terminal_agent_recovery WHERE workspace_id = ? AND tab_id = ?
    `,
      )
      .run(workspaceId, tabId);
  }

  private requireChatThread(threadId: ThreadId): ChatThread {
    const thread = this.getChatThread(threadId);
    if (!thread)
      throw new HearthRuntimeError('CHAT_THREAD_NOT_FOUND', `Thread ${threadId} does not exist.`);
    return thread;
  }

  private writeChatThread(thread: ChatThread): void {
    this.database
      .prepare(
        `
      UPDATE chat_threads SET snapshot_json = ?, updated_at = ? WHERE thread_id = ?
    `,
      )
      .run(
        JSON.stringify({ ...thread, composerSubmissions: undefined }),
        thread.updatedAt,
        thread.id,
      );
  }

  private writeChatMessage(message: ChatMessage): void {
    this.database
      .prepare(
        `
      INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at)
      VALUES (?, ?, ?, ?, ?)
      ON CONFLICT(message_id) DO UPDATE SET snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at
    `,
      )
      .run(
        message.id,
        message.threadId,
        JSON.stringify(message),
        message.createdAt,
        message.updatedAt,
      );
  }

  /** Reads only the plan explicitly awaiting a decision, independent of Timeline pagination. */
  getChatPlan(threadId: ThreadId): ChatMessage | undefined {
    const request = this.getChatThread(threadId)?.pendingPlanRequest;
    if (!request) return undefined;
    const message = this.getChatMessage(request.messageId);
    return message?.threadId === threadId &&
      (message.logicalTurnId ?? message.turnId) === request.turnId &&
      message.role === 'assistant' &&
      message.status === 'done' &&
      !message.interrupted &&
      (message.proposedPlan ? message.content.trim() : extractProposedPlan(message.content))
      ? message
      : undefined;
  }

  /** Creates at most one request per live completed turn, including after replay or restart. */
  createChatPlanRequest(
    threadId: ThreadId,
    turnId: TurnId,
    completedThread?: ChatThread,
  ): ChatThread {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      let thread = this.requireChatThread(threadId);
      if (completedThread) thread = this.saveChatThread(completedThread);
      const eventId = `plan-request:${threadId}:${turnId}`;
      if (
        thread.status === 'idle' &&
        !thread.activeTurnId &&
        !thread.agentTurn &&
        thread.latestTurn?.turnId === turnId &&
        thread.latestTurn.state === 'done' &&
        thread.turnConfiguration?.interactionMode === 'plan' &&
        !this.hasChatEvent(eventId)
      ) {
        const rows = this.database
          .prepare(
            `SELECT snapshot_json FROM chat_messages
          WHERE thread_id = ? AND COALESCE(json_extract(snapshot_json, '$.logicalTurnId'), json_extract(snapshot_json, '$.turnId')) = ?
          AND json_extract(snapshot_json, '$.role') = 'assistant'
          AND (json_extract(snapshot_json, '$.proposedPlan') = 1 OR instr(json_extract(snapshot_json, '$.content'), '<proposed_plan>') > 0)
          ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC`,
          )
          .all(threadId, turnId);
        const plan = rows
          .map((row) => ChatMessageSchema.parse(JSON.parse(String(row.snapshot_json))))
          .find(
            (message) =>
              message.status === 'done' &&
              !message.interrupted &&
              (message.proposedPlan
                ? message.content.trim()
                : extractProposedPlan(message.content)),
          );
        if (plan) {
          if (thread.pendingPlanRequest)
            this.writeChatEvent(
              randomUUID(),
              threadId,
              'plan.resolved',
              { requestId: thread.pendingPlanRequest.id, outcome: 'superseded' },
              thread.updatedAt,
            );
          thread = {
            ...thread,
            pendingPlanRequest: { id: randomUUID(), messageId: plan.id, turnId },
          };
          this.writeChatThread(thread);
          this.writeChatEvent(
            eventId,
            threadId,
            'plan.requested',
            { request: thread.pendingPlanRequest },
            thread.updatedAt,
          );
        }
      }
      this.database.exec('COMMIT');
      return thread;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Closing an obsolete request is harmless and cannot consume a newer proposal. */
  dismissChatPlanRequest(
    threadId: ThreadId,
    messageId: ChatMessageId,
    requestId?: string,
  ): ChatThread {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      let thread = this.requireChatThread(threadId);
      const request = thread.pendingPlanRequest;
      if (request?.messageId === messageId && (!requestId || request.id === requestId)) {
        thread = {
          ...thread,
          pendingPlanRequest: undefined,
          dismissedPlanMessageIds: [...(thread.dismissedPlanMessageIds ?? []), messageId].slice(
            -100,
          ),
          updatedAt: new Date().toISOString(),
        };
        this.writeChatThread(thread);
        this.writeChatEvent(
          randomUUID(),
          threadId,
          'plan.resolved',
          { requestId: request.id, outcome: 'dismissed' },
          thread.updatedAt,
        );
      }
      this.database.exec('COMMIT');
      return thread;
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  /** Rejects replayed projection events before applying their text or output deltas. */
  hasChatEvent(eventId: string): boolean {
    return Boolean(
      this.database.prepare('SELECT 1 FROM chat_events WHERE event_id = ?').get(eventId),
    );
  }

  private writeChatEvent(
    eventId: string,
    threadId: ThreadId,
    eventType: string,
    payload: Record<string, unknown>,
    createdAt: string,
  ): void {
    this.database
      .prepare(
        `
      INSERT OR IGNORE INTO chat_events(event_id, thread_id, event_type, payload_json, created_at) VALUES (?, ?, ?, ?, ?)
    `,
      )
      .run(eventId, threadId, eventType, JSON.stringify(payload), createdAt);
  }

  private decodeTerminalAgentRecovery(row: Record<string, unknown>): TerminalAgentRecoveryRecord {
    return {
      workspaceId: String(row.workspace_id),
      tabId: String(row.tab_id),
      paneId: String(row.pane_id),
      agentKind: row.agent_kind as TerminalAgentKind,
      providerSessionId: String(row.provider_session_id),
      ...(row.session_file ? { sessionFile: String(row.session_file) } : {}),
      ...(row.metadata_json ? { metadata: JSON.parse(String(row.metadata_json)) } : {}),
      cwd: String(row.cwd),
      config: JSON.parse(String(row.config_json)) as Record<string, string>,
      status: row.status as TerminalAgentRecoveryRecord['status'],
      capturedAt: String(row.captured_at),
      updatedAt: String(row.updated_at),
    };
  }

  close(): void {
    void this.turnDiffs.close().catch(() => undefined);
    this.database.close();
  }

  private decodeProject(row: ProjectRow): Project {
    return ProjectSchema.parse({
      id: row.id,
      name: row.name,
      rootPath: row.root_path,
      vcs: row.vcs,
      iconPreference: JSON.parse(row.icon_preference_json),
      automaticIcon: row.automatic_icon_json ? JSON.parse(row.automatic_icon_json) : null,
      createdAt: row.created_at,
      updatedAt: row.updated_at,
    });
  }

  private decodeScript(row: ScriptRow): ScriptDefinition {
    return ScriptDefinitionSchema.parse({
      id: ScriptIdSchema.parse(row.id),
      projectId: ProjectIdSchema.parse(row.project_id),
      name: row.name,
      command: row.command,
      workingDirectory: row.working_directory,
      createdAt: row.created_at,
      updatedAt: row.updated_at,
    });
  }

  private decodeWorkspace(row: WorkspaceRow): Workspace {
    return WorkspaceSchema.parse({
      id: WorkspaceIdSchema.parse(row.id),
      projectId: ProjectIdSchema.parse(row.project_id),
      bindingId: ProjectHostBindingIdSchema.parse(row.binding_id),
      path: row.path,
      branch: row.branch,
      head: row.head,
      isMainWorktree: row.is_main_worktree === 1,
      availability: row.availability,
      displayName: row.display_name,
    });
  }
}

function parseProviderAccountRow(row: {
  snapshot_json: string;
  auth_path: string;
}): StoredProviderAccount {
  const summary = ProviderManagedAccountSummarySchema.parse(JSON.parse(row.snapshot_json));
  return { ...summary, authPath: row.auth_path };
}

function providerHistoryAccountKey(providerAccountId: ProviderAccountId | null): string {
  return providerAccountId ?? '';
}
