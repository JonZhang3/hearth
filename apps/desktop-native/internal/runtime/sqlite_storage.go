package runtime

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
	_ "modernc.org/sqlite"
)

//go:embed sqlite_schema_v25.sql
var sqliteSchemaV25 string

// SQLiteStorage owns a single connection, matching the original synchronous
// RuntimeStorage transaction boundary. Close the SessionSnapshotStore first.
// This currently implements snapshot persistence, not the entire RuntimeStorage API.
type SQLiteStorage struct {
	mu     sync.Mutex
	db     *sql.DB
	conn   *sql.Conn
	closed bool
	path   string
}

var _ SessionStorage = (*SQLiteStorage)(nil)

// OpenSQLiteStorage initializes the original complete fresh schema or opens an
// existing current-version database. Historical data migrations are not yet ported;
// their versions are rejected without marking unapplied transformations complete.
// It never starts Providers, creates Projects/Workspaces, or opens a UI window.
func OpenSQLiteStorage(path string) (*SQLiteStorage, error) {
	if path == "" {
		return nil, fmt.Errorf("SQLite path is required")
	}
	dsn := path
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(absolute), 0755); err != nil {
			return nil, err
		}
		path = absolute
		uriPath := filepath.ToSlash(absolute)
		if !strings.HasPrefix(uriPath, "/") {
			uriPath = "/" + uriPath
		}
		dsn = (&url.URL{Scheme: "file", Path: uriPath}).String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &SQLiteStorage{db: db, conn: conn, path: path}
	if _, err = conn.ExecContext(context.Background(), "PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;"); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err = s.initializeSchema(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}
func (s *SQLiteStorage) transaction(fn func() error) (err error) {
	if _, err = s.conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_, rollback := s.conn.ExecContext(context.Background(), "ROLLBACK")
			err = errors.Join(err, rollback)
		}
	}()
	if err = fn(); err != nil {
		return err
	}
	_, err = s.conn.ExecContext(context.Background(), "COMMIT")
	return err
}
func (s *SQLiteStorage) initializeSchema() error {
	return s.transaction(func() error {
		var count int
		if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if _, err := s.conn.ExecContext(context.Background(), sqliteSchemaV25); err != nil {
				return err
			}
			var invalidReferences int
			if err := s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM pragma_foreign_key_check").Scan(&invalidReferences); err != nil {
				return err
			}
			if invalidReferences != 0 {
				return fmt.Errorf("Hearth SQLite initialization left invalid foreign key references")
			}
		} else {
			rows, err := s.conn.QueryContext(context.Background(), "SELECT version FROM schema_migrations ORDER BY version")
			if err != nil {
				return fmt.Errorf("read Hearth schema version: %w", err)
			}
			versions := []int{}
			for rows.Next() {
				var version int
				if err = rows.Scan(&version); err != nil {
					_ = rows.Close()
					return err
				}
				versions = append(versions, version)
			}
			err = rows.Err()
			_ = rows.Close()
			if err != nil {
				return err
			}
			for _, version := range versions {
				if version < 1 || version > 25 {
					return fmt.Errorf("unsupported Hearth SQLite schema migration version: %d", version)
				}
			}
			for version := 1; version <= 25; version++ {
				if !slices.Contains(versions, version) {
					return fmt.Errorf("Hearth SQLite data migration %d has not yet been implemented in native storage", version)
				}
			}
			var navigation int
			if err = s.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM chat_navigation_schema WHERE version = 2").Scan(&navigation); err != nil {
				return fmt.Errorf("native navigation schema migration is required: %w", err)
			}
			if navigation != 1 {
				return fmt.Errorf("native navigation schema migration is required")
			}
		}
		// The original navigation owner keeps open-tab filtering connection-local.
		_, err := s.conn.ExecContext(context.Background(), "CREATE TEMP TABLE IF NOT EXISTS chat_navigation_open (thread_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL); CREATE INDEX IF NOT EXISTS temp.chat_navigation_open_workspace ON chat_navigation_open(workspace_id);")
		return err
	})
}

// GetWorkspaceSession reports invalid requested recovery instead of substituting
// an empty Workspace, so corrupted drafts cannot be silently overwritten.
func (s *SQLiteStorage) GetWorkspaceSession(id string) (*c.WorkspaceSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.conn.QueryRowContext(context.Background(), "SELECT snapshot_json FROM workspace_sessions WHERE workspace_id = ?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err := c.ParseWorkspaceSession([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("workspace session %s is invalid: %w", id, err)
	}
	return session, nil
}

// ListWorkspaceSessions follows the original bounded-cleanup behavior: invalid
// snapshots are omitted here, while explicit GetWorkspaceSession reports them.
func (s *SQLiteStorage) ListWorkspaceSessions() ([]*c.WorkspaceSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), "SELECT snapshot_json FROM workspace_sessions")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []*c.WorkspaceSession{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if session, err := c.ParseWorkspaceSession([]byte(raw)); err == nil {
			result = append(result, session)
		}
	}
	return result, rows.Err()
}

// SaveWorkspaceSessions commits snapshots and closed-empty-Chat pruning together.
// A failure in any row or pruning operation rolls back the entire batch.
func (s *SQLiteStorage) SaveWorkspaceSessions(sessions []*c.WorkspaceSession) error {
	if len(sessions) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		workspaces := []string{}
		for _, input := range sessions {
			raw, err := json.Marshal(input)
			if err != nil {
				return err
			}
			value, err := c.ParseWorkspaceSession(raw)
			if err != nil {
				return err
			}
			raw, err = json.Marshal(value)
			if err != nil {
				return err
			}
			if _, err = s.conn.ExecContext(context.Background(), `INSERT INTO workspace_sessions(workspace_id, schema_version, snapshot_json, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version, snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at`, value.WorkspaceID, value.SchemaVersion, string(raw), value.UpdatedAt); err != nil {
				return err
			}
			if !slices.Contains(workspaces, value.WorkspaceID) {
				workspaces = append(workspaces, value.WorkspaceID)
			}
		}
		for _, id := range workspaces {
			if err := s.pruneClosedEmptyChatThreads(id); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *SQLiteStorage) pruneClosedEmptyChatThreads(workspaceID string) error {
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM chat_threads
 WHERE workspace_id = ? AND json_extract(snapshot_json, '$.messageCount') = 0
 AND json_extract(snapshot_json, '$.archivedAt') IS NULL
 AND json_extract(snapshot_json, '$.archiveOperation') IS NULL
 AND json_extract(snapshot_json, '$.activeTurnId') IS NULL
 AND NOT EXISTS (SELECT 1 FROM chat_messages WHERE chat_messages.thread_id = chat_threads.thread_id)
 AND NOT EXISTS (SELECT 1 FROM chat_provider_agents WHERE chat_provider_agents.parent_thread_id = chat_threads.thread_id)
 AND NOT EXISTS (
   SELECT 1 FROM workspace_sessions, json_each(workspace_sessions.snapshot_json, '$.tabs') AS tab
   WHERE workspace_sessions.workspace_id = chat_threads.workspace_id
   AND json_extract(tab.value, '$.kind') IN ('chat', 'simulator')
   AND json_extract(tab.value, '$.threadId') = chat_threads.thread_id
 )`, workspaceID)
	return err
}

// GetApplicationSession treats malformed optional navigation as absent, matching
// the original recovery policy without weakening Workspace draft validation.
func (s *SQLiteStorage) GetApplicationSession() (*c.ApplicationSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.conn.QueryRowContext(context.Background(), "SELECT snapshot_json FROM application_session WHERE singleton_id = 1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := c.ParseApplicationSession([]byte(raw))
	if err != nil {
		return nil, nil
	}
	return value, nil
}

// SaveApplicationSession validates before replacing the singleton navigation row.
func (s *SQLiteStorage) SaveApplicationSession(input *c.ApplicationSession) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	value, err := c.ParseApplicationSession(raw)
	if err != nil {
		return err
	}
	raw, err = json.Marshal(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO application_session(singleton_id, schema_version, snapshot_json, updated_at) VALUES (1, ?, ?, ?) ON CONFLICT(singleton_id) DO UPDATE SET schema_version=excluded.schema_version, snapshot_json=excluded.snapshot_json, updated_at=excluded.updated_at`, value.SchemaVersion, string(raw), value.UpdatedAt)
	return err
}

// Close releases the owned connection after the Runtime has flushed its stores.
func (s *SQLiteStorage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.conn.Close(), s.db.Close())
}
