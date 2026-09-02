import { mkdirSync } from 'node:fs';
import { dirname } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { ApplicationSessionSchema, DEFAULT_COMMIT_MESSAGE_PROMPT, PersistedWorkspaceSessionSchema, ProjectIdSchema, ProjectSchema, ProviderApplicationSettingsSchema, ProviderInstanceConfigSchema, ProviderModelCatalogSchema, SshConnectionProfileIdSchema, SshTargetSchema, WorkspaceIdSchema, WorkspaceSchema, WorkspaceSessionSchema, type ApplicationSession, type Project, type ProjectId, type ProjectWithWorkspaces, type ProviderInstanceConfig, type ProviderApplicationSettings, type ProviderModelCatalog, type PersistedWorkspaceSession, type SshConnectionProfileId, type SshTarget, type Workspace, type WorkspaceId, type WorkspaceSession, type TerminalAgentKind } from '@hearth/contracts';

/** Identifies the former built-in prompt so it can be upgraded without replacing user-authored prompts. */
const LEGACY_DEFAULT_COMMIT_MESSAGE_PROMPT = [
  'Return one JSON object with exactly two string fields: "subject" and "body".',
  'The subject must be imperative, specific, at most 72 characters, and have no trailing period.',
  'The body may be empty. When present, explain why the change was made instead of repeating the patch. Do not include Git trailers. Do not wrap the JSON in Markdown.',
].join('\n');

export interface TerminalAgentRecoveryRecord {
  workspaceId: string;
  tabId: string;
  paneId: string;
  agentKind: TerminalAgentKind;
  providerSessionId: string;
  sessionFile?: string;
  cwd: string;
  config: Record<string, string>;
  status: 'live' | 'quit' | 'claimed' | 'failed';
  capturedAt: string;
  updatedAt: string;
}

interface ProjectRow {
  id: string;
  name: string;
  root_path: string;
  vcs: string;
  created_at: string;
  updated_at: string;
}

interface WorkspaceRow {
  id: string;
  project_id: string;
  path: string;
  branch: string | null;
  head: string | null;
  is_main_worktree: number;
  availability: string;
}

/** Owns the SQLite implementation for durable Hearth product and recovery state. */
export class RuntimeStorage {
  private readonly database: DatabaseSync;

  constructor(path: string) {
    if (path !== ':memory:') mkdirSync(dirname(path), { recursive: true });
    this.database = new DatabaseSync(path);
    this.database.exec('PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;');
    this.migrate();
  }

  /** Applies ordered schema migrations without replacing valid persisted product data. */
  private migrate(): void {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.database.exec(`
        CREATE TABLE IF NOT EXISTS schema_migrations (
          version INTEGER PRIMARY KEY,
          applied_at TEXT NOT NULL
        );
      `);

      const appliedVersions = this.database.prepare('SELECT version FROM schema_migrations ORDER BY version').all() as Array<{ version: number }>;
      const unsupportedVersions = appliedVersions.map(({ version }) => version).filter((version) => version !== 1 && version !== 2 && version !== 3);
      const hasVersionOne = appliedVersions.some(({ version }) => version === 1);
      const hasVersionTwo = appliedVersions.some(({ version }) => version === 2);
      const hasVersionThree = appliedVersions.some(({ version }) => version === 3);
      if (unsupportedVersions.length > 0 || (hasVersionTwo && !hasVersionOne) || (hasVersionThree && !hasVersionTwo)) {
        throw new Error(`Unsupported Hearth SQLite schema migration version(s): ${unsupportedVersions.join(', ')}.`);
      }

      const currentTableCount = this.database
        .prepare(
          `
          SELECT COUNT(*) AS count
          FROM sqlite_master
          WHERE type = 'table' AND name IN (
            'provider_instances', 'projects', 'workspaces', 'workspace_sessions',
            'application_session', 'ssh_targets', 'terminal_agent_recovery'
          )
        `,
        )
        .get() as { count: number };
      // An early pre-release v1 database may contain only Provider and experimental chat tables.
      if (!hasVersionOne || currentTableCount.count !== 7) {
        this.database.exec(`
          DROP TABLE IF EXISTS runtime_events;
          DROP TABLE IF EXISTS turns;
          DROP TABLE IF EXISTS session_bindings;
          DROP TABLE IF EXISTS threads;

          CREATE TABLE IF NOT EXISTS provider_instances (
            instance_id TEXT PRIMARY KEY,
            kind TEXT NOT NULL,
            display_name TEXT NOT NULL,
            enabled INTEGER NOT NULL,
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE IF NOT EXISTS projects (
            id TEXT PRIMARY KEY,
            name TEXT NOT NULL,
            root_path TEXT NOT NULL UNIQUE,
            vcs TEXT NOT NULL CHECK (vcs IN ('git', 'none')),
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE IF NOT EXISTS workspaces (
            id TEXT PRIMARY KEY,
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            path TEXT NOT NULL UNIQUE,
            branch TEXT,
            head TEXT,
            is_main_worktree INTEGER NOT NULL,
            availability TEXT NOT NULL CHECK (availability IN ('available', 'unavailable'))
          );
          CREATE TABLE IF NOT EXISTS workspace_sessions (
            workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE IF NOT EXISTS application_session (
            singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE IF NOT EXISTS ssh_targets (
            id TEXT PRIMARY KEY,
            source TEXT NOT NULL CHECK (source IN ('ssh-config', 'manual')),
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );
          CREATE TABLE IF NOT EXISTS terminal_agent_recovery (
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
            PRIMARY KEY(workspace_id, tab_id, pane_id)
          );
          INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (1, datetime('now'));
        `);
      }

      this.database.exec(`
        CREATE TABLE IF NOT EXISTS provider_application_settings (
          singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
          settings_json TEXT NOT NULL,
          updated_at TEXT NOT NULL
        );
        INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (2, datetime('now'));
      `);

      this.database.exec(`
        CREATE TABLE IF NOT EXISTS provider_model_catalogs (
          instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
          kind TEXT NOT NULL,
          config_fingerprint TEXT NOT NULL,
          models_json TEXT NOT NULL,
          discovered_at TEXT NOT NULL
        );
      `);
      if (!hasVersionThree) {
        const rows = this.database.prepare('SELECT instance_id, config_json FROM provider_instances').all() as Array<{ instance_id: string; config_json: string }>;
        const update = this.database.prepare('UPDATE provider_instances SET config_json = ? WHERE instance_id = ?');
        for (const row of rows) {
          const config = ProviderInstanceConfigSchema.parse(JSON.parse(row.config_json));
          update.run(JSON.stringify(config), row.instance_id);
        }
      }
      this.database.exec(`INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (3, datetime('now'));`);
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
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
      .run(config.instanceId, config.kind, config.displayName, config.enabled ? 1 : 0, JSON.stringify(config), new Date().toISOString());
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
      .run(config.instanceId, config.kind, config.displayName, config.enabled ? 1 : 0, JSON.stringify(config), new Date().toISOString());
  }

  listProviders(): ProviderInstanceConfig[] {
    const rows = this.database.prepare('SELECT config_json FROM provider_instances ORDER BY instance_id').all() as Array<{ config_json: string }>;
    return rows.map((row) => ProviderInstanceConfigSchema.parse(JSON.parse(row.config_json)));
  }

  deleteProvider(instanceId: string): boolean {
    return this.database.prepare('DELETE FROM provider_instances WHERE instance_id = ?').run(instanceId).changes > 0;
  }

  /** Returns a validated cached model catalog and ignores malformed durable data. */
  getProviderModelCatalog(instanceId: string): ProviderModelCatalog | undefined {
    const row = this.database
      .prepare('SELECT kind, config_fingerprint, models_json, discovered_at FROM provider_model_catalogs WHERE instance_id = ?')
      .get(instanceId) as { kind: string; config_fingerprint: string; models_json: string; discovered_at: string } | undefined;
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
      .prepare(`
        INSERT INTO provider_model_catalogs(instance_id, kind, config_fingerprint, models_json, discovered_at)
        VALUES (?, ?, ?, ?, ?)
        ON CONFLICT(instance_id) DO UPDATE SET kind=excluded.kind,
          config_fingerprint=excluded.config_fingerprint, models_json=excluded.models_json,
          discovered_at=excluded.discovered_at
      `)
      .run(value.instanceId, value.kind, value.configFingerprint, JSON.stringify(value.models), value.discoveredAt);
    return value;
  }

  /** Returns application-wide Provider settings with schema defaults for new profiles. */
  getProviderApplicationSettings(): ProviderApplicationSettings {
    const row = this.database.prepare('SELECT settings_json FROM provider_application_settings WHERE singleton_id = 1').get() as { settings_json: string } | undefined;
    if (!row) return ProviderApplicationSettingsSchema.parse({});
    try {
      const settings = ProviderApplicationSettingsSchema.parse(JSON.parse(row.settings_json));
      if (settings.commitMessagePrompt !== LEGACY_DEFAULT_COMMIT_MESSAGE_PROMPT) return settings;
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
  saveProviderApplicationSettings(settings: ProviderApplicationSettings): ProviderApplicationSettings {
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
    const row = this.database.prepare('SELECT * FROM projects WHERE root_path = ?').get(rootPath) as ProjectRow | undefined;
    return row ? this.decodeProject(row) : undefined;
  }

  saveProject(project: Project): void {
    const value = ProjectSchema.parse(project);
    this.database
      .prepare(
        `
      INSERT INTO projects(id, name, root_path, vcs, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
      ON CONFLICT(id) DO UPDATE SET name=excluded.name, root_path=excluded.root_path,
        vcs=excluded.vcs, updated_at=excluded.updated_at
    `,
      )
      .run(value.id, value.name, value.rootPath, value.vcs, value.createdAt, value.updatedAt);
  }

  getProject(projectId: ProjectId): Project | undefined {
    const row = this.database.prepare('SELECT * FROM projects WHERE id = ?').get(projectId) as ProjectRow | undefined;
    return row ? this.decodeProject(row) : undefined;
  }

  listProjects(): ProjectWithWorkspaces[] {
    const rows = this.database.prepare('SELECT * FROM projects ORDER BY updated_at DESC, name').all() as unknown as ProjectRow[];
    return rows.map((row) => ({
      project: this.decodeProject(row),
      workspaces: this.listWorkspaces(ProjectIdSchema.parse(row.id)),
    }));
  }

  listWorkspaces(projectId: ProjectId): Workspace[] {
    const rows = this.database.prepare('SELECT * FROM workspaces WHERE project_id = ? ORDER BY is_main_worktree DESC, path').all(projectId) as unknown as WorkspaceRow[];
    return rows.map((row) => this.decodeWorkspace(row));
  }

  getWorkspace(workspaceId: WorkspaceId): Workspace | undefined {
    const row = this.database.prepare('SELECT * FROM workspaces WHERE id = ?').get(workspaceId) as WorkspaceRow | undefined;
    return row ? this.decodeWorkspace(row) : undefined;
  }

  findWorkspaceByPath(path: string): Workspace | undefined {
    const row = this.database.prepare('SELECT * FROM workspaces WHERE path = ?').get(path) as WorkspaceRow | undefined;
    return row ? this.decodeWorkspace(row) : undefined;
  }

  /** Replaces observed worktree facts while retaining missing rows as unavailable. */
  syncWorkspaces(projectId: ProjectId, workspaces: readonly Workspace[]): void {
    this.database.exec('BEGIN IMMEDIATE');
    try {
      this.database.prepare("UPDATE workspaces SET availability = 'unavailable' WHERE project_id = ?").run(projectId);
      const statement = this.database.prepare(`
        INSERT INTO workspaces(id, project_id, path, branch, head, is_main_worktree, availability)
        VALUES (?, ?, ?, ?, ?, ?, ?)
        ON CONFLICT(path) DO UPDATE SET project_id=excluded.project_id, branch=excluded.branch,
          head=excluded.head, is_main_worktree=excluded.is_main_worktree, availability=excluded.availability
      `);
      for (const workspace of workspaces) {
        const value = WorkspaceSchema.parse(workspace);
        statement.run(value.id, value.projectId, value.path, value.branch, value.head, value.isMainWorktree ? 1 : 0, value.availability);
      }
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  getWorkspaceSession(workspaceId: WorkspaceId): PersistedWorkspaceSession | undefined {
    const row = this.database.prepare('SELECT snapshot_json FROM workspace_sessions WHERE workspace_id = ?').get(workspaceId) as { snapshot_json: string } | undefined;
    if (!row) return undefined;
    try {
      return PersistedWorkspaceSessionSchema.parse(JSON.parse(row.snapshot_json));
    } catch (error) {
      throw new Error(`Workspace session ${workspaceId} is invalid.`, {
        cause: error,
      });
    }
  }

  /** Lists valid durable Workspace snapshots for bounded shutdown cleanup. */
  listWorkspaceSessions(): PersistedWorkspaceSession[] {
    const rows = this.database.prepare('SELECT snapshot_json FROM workspace_sessions').all() as Array<{ snapshot_json: string }>;
    return rows.flatMap((row) => {
      try {
        const parsed = PersistedWorkspaceSessionSchema.safeParse(JSON.parse(row.snapshot_json));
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
        statement.run(value.workspaceId, value.schemaVersion, JSON.stringify(value), value.updatedAt);
      }
      this.database.exec('COMMIT');
    } catch (error) {
      this.database.exec('ROLLBACK');
      throw error;
    }
  }

  getApplicationSession(): ApplicationSession | undefined {
    const row = this.database.prepare('SELECT snapshot_json FROM application_session WHERE singleton_id = 1').get() as { snapshot_json: string } | undefined;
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

  listSshTargets(): SshTarget[] {
    const rows = this.database.prepare('SELECT config_json FROM ssh_targets ORDER BY updated_at DESC, id').all() as Array<{ config_json: string }>;
    return rows.map((row) => SshTargetSchema.parse(JSON.parse(row.config_json)));
  }

  getSshTarget(id: SshConnectionProfileId): SshTarget | undefined {
    const row = this.database.prepare('SELECT config_json FROM ssh_targets WHERE id = ?').get(id) as { config_json: string } | undefined;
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

  getTerminalAgentRecovery(workspaceId: string, tabId: string, paneId: string): TerminalAgentRecoveryRecord | undefined {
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
        cwd, config_json, status, captured_at, updated_at
      ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      ON CONFLICT(workspace_id, tab_id, pane_id) DO UPDATE SET
        agent_kind=excluded.agent_kind, provider_session_id=excluded.provider_session_id,
        session_file=excluded.session_file, cwd=excluded.cwd, config_json=excluded.config_json,
        status=excluded.status, captured_at=excluded.captured_at, updated_at=excluded.updated_at
    `,
      )
      .run(record.workspaceId, record.tabId, record.paneId, record.agentKind, record.providerSessionId, record.sessionFile ?? null, record.cwd, JSON.stringify(record.config), record.status, record.capturedAt, record.updatedAt);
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

  private decodeTerminalAgentRecovery(row: Record<string, unknown>): TerminalAgentRecoveryRecord {
    return {
      workspaceId: String(row.workspace_id),
      tabId: String(row.tab_id),
      paneId: String(row.pane_id),
      agentKind: row.agent_kind as TerminalAgentKind,
      providerSessionId: String(row.provider_session_id),
      ...(row.session_file ? { sessionFile: String(row.session_file) } : {}),
      cwd: String(row.cwd),
      config: JSON.parse(String(row.config_json)) as Record<string, string>,
      status: row.status as TerminalAgentRecoveryRecord['status'],
      capturedAt: String(row.captured_at),
      updatedAt: String(row.updated_at),
    };
  }

  close(): void {
    this.database.close();
  }

  private decodeProject(row: ProjectRow): Project {
    return ProjectSchema.parse({
      id: row.id,
      name: row.name,
      rootPath: row.root_path,
      vcs: row.vcs,
      createdAt: row.created_at,
      updatedAt: row.updated_at,
    });
  }

  private decodeWorkspace(row: WorkspaceRow): Workspace {
    return WorkspaceSchema.parse({
      id: WorkspaceIdSchema.parse(row.id),
      projectId: ProjectIdSchema.parse(row.project_id),
      path: row.path,
      branch: row.branch,
      head: row.head,
      isMainWorktree: row.is_main_worktree === 1,
      availability: row.availability,
    });
  }
}
