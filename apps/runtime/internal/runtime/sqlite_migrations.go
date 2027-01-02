package runtime

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
)

// sqliteMigration upgrades a database from version-1 to version. It runs in
// the migration's transaction with foreign keys off; the runner checks them
// before committing.
type sqliteMigration struct {
	version int
	apply   func(ctx context.Context, s *SQLiteStorage) error
}

// sqliteMigrations upgrade the v1 schema in order. Each one is permanent:
// a database it upgraded can only be opened by a build that knows it.
var sqliteMigrations = []sqliteMigration{
	{version: 2, apply: func(ctx context.Context, s *SQLiteStorage) error {
		if err := migrateChatOwnership(ctx, s); err != nil {
			return err
		}
		if err := migrateSideAndAgentTables(ctx, s); err != nil {
			return err
		}
		return migrateProviderSettings(ctx, s)
	}},
	{version: 3, apply: migrateSharedCodexHistory},
	{version: 4, apply: migrateProviderAccountRotation},
	{version: 5, apply: migrateChatReplacedItems},
	{version: 6, apply: migrateChatPastSessions},
	{version: 7, apply: migrateTerminalRecoveryKinds},
	{version: 8, apply: migrateProjectProviderAccounts},
	{version: 9, apply: migrateServicePlugins},
	{version: 10, apply: migrateAgentWorktrees},
	{version: 11, apply: migrateProjectFolders},
	{version: 12, apply: migrateWorktreeFolders},
	{version: 13, apply: migrateDetachedAgents},
}

// migrateDetachedAgents gives the agents that the user detached earlier Chats of their
// own. They stayed in the Chat of their former parent, where no list shows them.
func migrateDetachedAgents(ctx context.Context, s *SQLiteStorage) error {
	rows, err := s.conn.QueryContext(ctx, `SELECT MIN(thread_id) FROM chat_threads WHERE chat_id!=thread_id AND json_extract(snapshot_json,'$.parentThreadId') IS NULL
		AND json_extract(snapshot_json,'$.branch.rootThreadId') IS NULL GROUP BY chat_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var detached []string // One of each Chat, as moving it moves the others.
	for rows.Next() {
		var thread string
		if err := rows.Scan(&thread); err != nil {
			return err
		}
		detached = append(detached, thread)
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, thread := range detached {
		if err := s.rehomeChatThreadsLocked(ctx, thread); err != nil {
			return err
		}
	}
	return nil
}

// migrateWorktreeFolders lets a Worktree hold checkouts of several repositories.
// A Worktree with a folder for them names itself as the owner, the further
// checkouts in it name that one. Older Worktrees have none.
func migrateWorktreeFolders(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `ALTER TABLE worktrees ADD COLUMN owner_worktree_id TEXT REFERENCES worktrees(id) ON DELETE SET NULL`)
	return err
}

// migrateProjectFolders lets a Project have several folders on this computer, and
// several Projects have the same one.
// Each one is a binding; the first is where new Chats start. A saved command
// can name the folder it runs in; without one it runs in any. What a turn changed
// names the checkout of each file, as two of them can hold the same path. It is empty
// for the Chat's own, which the Chat may leave for another.
func migrateProjectFolders(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE project_host_bindings_new (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  host_key TEXT NOT NULL,
  ssh_target_id TEXT REFERENCES ssh_targets(id) ON DELETE RESTRICT,
  root_path TEXT NOT NULL,
  snapshot_json TEXT NOT NULL,
  position INTEGER NOT NULL DEFAULT 0,
  UNIQUE(project_id, host_key, root_path)
);
INSERT INTO project_host_bindings_new(id, project_id, host_key, ssh_target_id, root_path, snapshot_json)
  SELECT id, project_id, host_key, ssh_target_id, root_path, snapshot_json FROM project_host_bindings ORDER BY rowid;
DROP TABLE project_host_bindings;
ALTER TABLE project_host_bindings_new RENAME TO project_host_bindings;
CREATE INDEX project_host_bindings_project ON project_host_bindings(project_id, position);
CREATE UNIQUE INDEX project_host_bindings_ssh ON project_host_bindings(project_id, host_key) WHERE host_key != 'local';
ALTER TABLE project_scripts ADD COLUMN binding_id TEXT REFERENCES project_host_bindings(id) ON DELETE SET NULL;
DROP TRIGGER chat_turn_evidence_collect;
CREATE TABLE chat_turn_evidence_new (
  thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
  turn_id TEXT NOT NULL,
  checkout TEXT NOT NULL,
  path TEXT NOT NULL,
  hash TEXT NOT NULL REFERENCES chat_turn_evidence_blobs(hash),
  summary TEXT NOT NULL,
  PRIMARY KEY (thread_id, turn_id, checkout, path)
);
INSERT INTO chat_turn_evidence_new SELECT thread_id, turn_id, '', path, hash, summary FROM chat_turn_evidence;
DROP TABLE chat_turn_evidence;
ALTER TABLE chat_turn_evidence_new RENAME TO chat_turn_evidence;
CREATE INDEX chat_turn_evidence_hash ON chat_turn_evidence(hash);
CREATE TRIGGER chat_turn_evidence_collect AFTER DELETE ON chat_turn_evidence
WHEN NOT EXISTS (SELECT 1 FROM chat_turn_evidence WHERE hash = OLD.hash)
BEGIN
  DELETE FROM chat_turn_evidence_blobs WHERE hash = OLD.hash;
END;`)
	return err
}

// migrateAgentWorktrees lets an Agent Thread run in a Worktree of its own. A
// Thread without one runs in its Chat's.
func migrateAgentWorktrees(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `ALTER TABLE chat_threads ADD COLUMN worktree_id TEXT REFERENCES worktrees(id) ON DELETE SET NULL;
DROP INDEX chat_threads_chat;
CREATE INDEX chat_threads_chat ON chat_threads(chat_id, worktree_id);
CREATE INDEX chat_threads_worktree ON chat_threads(worktree_id) WHERE worktree_id IS NOT NULL;`)
	return err
}

// migrateServicePlugins adds the plugins, the accounts of online services that
// Hearth is signed in to for them, and which of those a Chat used. The sign-in
// itself is sealed in mcp_oauth_credentials under the connection's id. A
// service does not always tell whose account it is, so that is not unique. An
// account the user removed leaves its uses, which nothing shows; they go with
// the Chat.
func migrateServicePlugins(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE connections (
  id TEXT PRIMARY KEY,
  service TEXT NOT NULL,
  host TEXT NOT NULL,
  account_id TEXT NOT NULL,
  account_name TEXT NOT NULL,
  default_access TEXT NOT NULL DEFAULT 'none' CHECK (default_access IN ('none', 'read', 'write')),
  tools_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL
);
CREATE TABLE service_plugins (
  id TEXT PRIMARY KEY,
  version_json TEXT NOT NULL,
  previous_json TEXT,
  disabled_skills_json TEXT NOT NULL,
  own_servers_json TEXT NOT NULL,
  tools_json TEXT NOT NULL DEFAULT '{}',
  added_at TEXT NOT NULL
);
CREATE TABLE chat_plugin_uses (
  thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
  connection_id TEXT NOT NULL,
  used_at INTEGER NOT NULL,
  PRIMARY KEY(thread_id, connection_id)
);`)
	return err
}

// migrateProjectProviderAccounts adds the account new work of a Project starts
// on. A Project without a row follows the instance's default account; a row
// without an account names the Provider's own sign-in.
func migrateProjectProviderAccounts(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE project_provider_accounts (
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  provider_instance_id TEXT NOT NULL,
  account_id TEXT REFERENCES provider_accounts(account_id) ON DELETE CASCADE,
  PRIMARY KEY(project_id, provider_instance_id)
);
CREATE INDEX project_provider_accounts_account ON project_provider_accounts(account_id);`)
	return err
}

// migrateTerminalRecoveryKinds lets the Terminal session of every Provider kind
// be stored, so it goes on after a restart.
func migrateTerminalRecoveryKinds(ctx context.Context, s *SQLiteStorage) error {
	const columns = "worktree_id, tab_id, pane_id, agent_kind, provider_session_id, session_file, cwd, config_json, status, captured_at, updated_at, metadata_json"
	_, err := s.conn.ExecContext(ctx, `ALTER TABLE terminal_agent_recovery RENAME TO terminal_agent_recovery_old;
CREATE TABLE terminal_agent_recovery (
  worktree_id TEXT NOT NULL REFERENCES worktrees(id) ON DELETE CASCADE,
  tab_id TEXT NOT NULL,
  pane_id TEXT NOT NULL,
  agent_kind TEXT NOT NULL,
  provider_session_id TEXT NOT NULL,
  session_file TEXT,
  cwd TEXT NOT NULL,
  config_json TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('live', 'quit', 'claimed', 'failed')),
  captured_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  metadata_json TEXT,
  PRIMARY KEY(worktree_id, tab_id, pane_id)
);
INSERT INTO terminal_agent_recovery(`+columns+`) SELECT `+columns+` FROM terminal_agent_recovery_old;
DROP TABLE terminal_agent_recovery_old;`)
	return err
}

// migrateChatPastSessions adds where a Chat that goes on with another Provider
// keeps the session it leaves. ended_ordinal is the first position in the Chat
// that is not part of that session.
func migrateChatPastSessions(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE chat_past_sessions (
  id INTEGER PRIMARY KEY,
  thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
  ended_ordinal INTEGER NOT NULL,
  snapshot_json TEXT NOT NULL,
  ended_at TEXT NOT NULL
);
CREATE INDEX chat_past_sessions_thread ON chat_past_sessions(thread_id, ended_ordinal);`)
	return err
}

// migrateChatReplacedItems adds where a rewind moves what it takes out of a
// Chat. Nothing shows these rows; they go with the Chat.
func migrateChatReplacedItems(ctx context.Context, s *SQLiteStorage) error {
	_, err := s.conn.ExecContext(ctx, `CREATE TABLE chat_replaced_items (
  item_id TEXT PRIMARY KEY,
  thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
  operation_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  snapshot_json TEXT NOT NULL,
  replaced_at TEXT NOT NULL
);
CREATE INDEX chat_replaced_items_operation ON chat_replaced_items(thread_id, operation_id);`)
	return err
}

// migrateProviderAccountRotation lets every account kind be stored, and adds
// the order accounts are switched in with when each can be used again.
func migrateProviderAccountRotation(ctx context.Context, s *SQLiteStorage) error {
	for _, statement := range []string{
		`CREATE TEMP TABLE provider_accounts_copy AS SELECT account_id, provider_instance_id, provider_kind, snapshot_json, auth_path, created_at, updated_at, selected FROM provider_accounts`,
		`DROP TABLE provider_accounts`,
		`CREATE TABLE provider_accounts (
            account_id TEXT PRIMARY KEY,
            provider_instance_id TEXT NOT NULL,
            provider_kind TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            auth_path TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            selected INTEGER NOT NULL DEFAULT 0 CHECK (selected IN (0, 1))
          )`,
		`CREATE INDEX provider_accounts_instance_updated ON provider_accounts(provider_instance_id, updated_at DESC, account_id)`,
		`CREATE UNIQUE INDEX provider_accounts_selected ON provider_accounts(provider_instance_id) WHERE selected = 1`,
		`INSERT INTO provider_accounts SELECT * FROM temp.provider_accounts_copy`,
		`DROP TABLE temp.provider_accounts_copy`,
		// account_key is the account's ID, or empty for the Provider's own
		// sign-in, which has no row in provider_accounts.
		`CREATE TABLE provider_account_rotation (
            provider_instance_id TEXT NOT NULL,
            account_key TEXT NOT NULL,
            position INTEGER NOT NULL,
            paused INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1)),
            cooldown_until TEXT,
            PRIMARY KEY(provider_instance_id, account_key)
          )`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// migrateSharedCodexHistory files Codex imports under their instance alone.
// Managed Codex accounts used to keep their own sessions, so imports were
// filed by account too; the accounts now share the instance's sessions. An
// import that already exists unscoped keeps that one.
func migrateSharedCodexHistory(ctx context.Context, s *SQLiteStorage) error {
	for _, statement := range []string{
		`UPDATE OR IGNORE provider_history_imports SET provider_account_id='' WHERE provider_account_id<>''`,
		`DELETE FROM provider_history_imports WHERE provider_account_id<>''`,
		`UPDATE OR IGNORE provider_history_items SET provider_account_id='' WHERE provider_account_id<>''`,
		`DELETE FROM provider_history_items WHERE provider_account_id<>''`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// sqliteCurrentVersion is the version a fresh database is created at and
// every older database is upgraded to.
func sqliteCurrentVersion() int {
	return sqliteMigrations[len(sqliteMigrations)-1].version
}

// migrateSQLite upgrades a database at stored to the current version. An
// on-disk database is first copied beside itself, so the previous build's
// data survives a failed or unwanted upgrade. Each step commits on its own:
// a failure keeps every step before it and leaves the failed one undone.
func (s *SQLiteStorage) migrateSQLite(ctx context.Context, stored int) error {
	current := sqliteCurrentVersion()
	if stored == current {
		return nil
	}
	if stored < sqliteVersion || stored > current {
		return fmt.Errorf("%w: version %d", ErrStorageVersion, stored)
	}
	if s.path != "" && s.path != ":memory:" {
		if err := s.backupSQLite(ctx, fmt.Sprintf("%s.v%d.backup", s.path, stored)); err != nil {
			return fmt.Errorf("back up the database before upgrading it: %w", err)
		}
	}
	for _, migration := range sqliteMigrations {
		if migration.version <= stored {
			continue
		}
		if err := s.applySQLiteMigration(ctx, migration); err != nil {
			return fmt.Errorf("upgrade the database to version %d: %w", migration.version, err)
		}
	}
	return nil
}

// backupSQLite writes a consistent copy of the database. A copy left by an
// earlier attempt describes the same version, so it is replaced.
func (s *SQLiteStorage) backupSQLite(ctx context.Context, path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := s.conn.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func (s *SQLiteStorage) applySQLiteMigration(ctx context.Context, migration sqliteMigration) (err error) {
	// SQLite ignores this pragma inside a transaction.
	if _, err = s.conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer func() {
		_, restore := s.conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
		err = errors.Join(err, restore)
	}()
	return s.transaction(func() error {
		// A violation already present is not this step's to repair; one it
		// introduces fails it.
		before, err := s.sqliteForeignKeyViolations(ctx)
		if err != nil {
			return err
		}
		if err := migration.apply(ctx, s); err != nil {
			return err
		}
		after, err := s.sqliteForeignKeyViolations(ctx)
		if err != nil {
			return err
		}
		for violation := range after {
			if !before[violation] {
				return fmt.Errorf("%w: %s", ErrStorageCorrupt, violation)
			}
		}
		var integrity string
		if err := s.conn.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity); err != nil {
			return err
		}
		if integrity != "ok" {
			return fmt.Errorf("%w: %s", ErrStorageCorrupt, integrity)
		}
		_, err = s.conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", migration.version))
		return err
	})
}

// sqliteForeignKeyViolations names each row that references a missing row.
func (s *SQLiteStorage) sqliteForeignKeyViolations(ctx context.Context) (map[string]bool, error) {
	rows, err := s.conn.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	violations := map[string]bool{}
	for rows.Next() {
		var table, parent string
		var row, key any
		if err := rows.Scan(&table, &row, &parent, &key); err != nil {
			return nil, err
		}
		violations[fmt.Sprintf("%s row %v references a missing %s row", table, row, parent)] = true
	}
	return violations, rows.Err()
}
