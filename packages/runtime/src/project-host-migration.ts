import type { DatabaseSync } from 'node:sqlite';

/** Rebuilds path identity without renaming parent tables referenced by existing sessions. */
export function migrateProjectHosts(database: DatabaseSync): void {
  database.exec(`
    CREATE TABLE remote_event_cursors(host_id TEXT PRIMARY KEY REFERENCES ssh_targets(id) ON DELETE CASCADE, incarnation TEXT NOT NULL, sequence INTEGER NOT NULL);
    CREATE TABLE project_host_bindings (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
      host_key TEXT NOT NULL,
      ssh_target_id TEXT REFERENCES ssh_targets(id) ON DELETE RESTRICT,
      root_path TEXT NOT NULL,
      snapshot_json TEXT NOT NULL,
      UNIQUE(project_id, host_key),
      UNIQUE(host_key, root_path)
    );
    INSERT INTO project_host_bindings(id, project_id, host_key, root_path, snapshot_json)
      SELECT 'local:' || id, id, 'local', root_path,
        json_object('id', 'local:' || id, 'projectId', id,
          'host', json_object('kind', 'local'), 'rootPath', root_path,
          'workRootPath', NULL, 'vcs', vcs, 'state', 'ready',
          'pathFlavor', CASE WHEN substr(root_path, 2, 1) = ':' OR substr(root_path, 1, 2) = char(92) || char(92)
            THEN 'win32' ELSE 'posix' END,
          'createdAt', created_at, 'updatedAt', updated_at)
      FROM projects;
    CREATE TABLE workspaces_host_migration (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
      binding_id TEXT NOT NULL REFERENCES project_host_bindings(id),
      path TEXT NOT NULL,
      branch TEXT,
      head TEXT,
      is_main_worktree INTEGER NOT NULL,
      availability TEXT NOT NULL CHECK (availability IN ('available', 'unavailable')),
      display_name TEXT,
      UNIQUE(binding_id, path)
    );
    INSERT INTO workspaces_host_migration
      SELECT id, project_id, 'local:' || project_id, path, branch, head,
        is_main_worktree, availability, display_name FROM workspaces;
    DROP TABLE workspaces;
    ALTER TABLE workspaces_host_migration RENAME TO workspaces;
    CREATE INDEX workspaces_project_binding ON workspaces(project_id, binding_id);
    INSERT INTO schema_migrations(version, applied_at) VALUES (12, datetime('now'));
  `);
}
