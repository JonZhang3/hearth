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
	"runtime"
	"slices"
	"strings"
	"sync"

	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

//go:embed sqlite_schema_v1.sql
var sqliteSchemaV1 string

const (
	nativeSQLiteVersion       = 1
	nativeSQLiteApplicationID = 0x48525448 // HRTH
)

var (
	ErrStorageVersion = errors.New("unsupported Hearth Native database version")
	ErrStorageCorrupt = errors.New("Hearth Native database is invalid or damaged")
)

// ClassifyStorageError exposes actionable storage failures without returning database content.
func ClassifyStorageError(err error) error {
	var driverError *sqlite.Error
	if errors.As(err, &driverError) {
		switch driverError.Code() & 0xff {
		case sqlitelib.SQLITE_CORRUPT, sqlitelib.SQLITE_NOTADB:
			return ErrStorageCorrupt
		}
	}
	return err
}

// sqliteWriteErrorCode maps primary and extended driver codes to the RPC contract.
func sqliteWriteErrorCode(err error) string {
	var driverError *sqlite.Error
	if errors.As(err, &driverError) {
		switch driverError.Code() & 0xff {
		case sqlitelib.SQLITE_FULL:
			return "SQLITE_FULL"
		case sqlitelib.SQLITE_READONLY:
			return "SQLITE_READONLY"
		case sqlitelib.SQLITE_PERM:
			return "SQLITE_PERM"
		}
	}
	return "RUNTIME_ERROR"
}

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

// OpenSQLiteStorage opens or creates the schema used by the desktop Runtime and SSH Relay.
// Unsupported versions are rejected before opening the database for writes.
func OpenSQLiteStorage(path string) (_ *SQLiteStorage, openErr error) {
	defer func() { openErr = ClassifyStorageError(openErr) }()
	if path == "" {
		return nil, fmt.Errorf("SQLite path is required")
	}
	dsn := path
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
			return nil, err
		}
		path = absolute
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err := initializeMissingSQLiteDatabase(path); err != nil {
				return nil, err
			}
			info, err = os.Lstat(path)
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, ErrStorageCorrupt
		}
		if err := validateExistingSchema(sqliteFileURL(path, "ro")); err != nil {
			return nil, err
		}
		dsn = sqliteFileURL(path, "rw")
	}
	s, err := connectSQLiteStorage(dsn)
	if err != nil {
		return nil, err
	}
	s.path = path
	ctx := context.Background()
	if _, err = s.conn.ExecContext(ctx, "PRAGMA journal_mode = WAL; PRAGMA synchronous = FULL; PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;"); err == nil && path == ":memory:" {
		err = s.installSchema(sqliteSchemaV1)
	}
	if err == nil {
		// Earlier user forks of managed threads inherited their source's owner.
		_, err = s.conn.ExecContext(ctx, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.createdBy','user')
			WHERE json_extract(snapshot_json,'$.createdBy')='agent' AND length(json_extract(snapshot_json,'$.branchRequestKey'))>0`)
	}
	if err == nil {
		// Open-tab filtering remains connection-local.
		_, err = s.conn.ExecContext(ctx, "CREATE TEMP TABLE IF NOT EXISTS chat_navigation_open (thread_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL); CREATE INDEX IF NOT EXISTS temp.chat_navigation_open_workspace ON chat_navigation_open(workspace_id);")
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func sqliteFileURL(path, mode string) string {
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	return (&url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=" + mode}).String()
}

func connectSQLiteStorage(dsn string) (*SQLiteStorage, error) {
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
	return &SQLiteStorage{db: db, conn: conn}, nil
}

// The caller observed a missing main file. A concurrent opener may have
// published it and enabled WAL before we reach the journal checks.
func initializeMissingSQLiteDatabase(path string) error {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			_, mainErr := os.Lstat(path)
			if errors.Is(mainErr, os.ErrNotExist) {
				return ErrStorageCorrupt
			}
			return mainErr
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	err := createSQLiteDatabase(path, sqliteSchemaV1)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

// Build and close a private rollback-journal database before publishing it.
// Publish with an exclusive rename so an open racing us keeps its database.
func createSQLiteDatabase(path, schema string) error {
	parent := filepath.Dir(path)
	file, err := os.CreateTemp(parent, ".hearth-sqlite-init-*")
	if err != nil {
		return err
	}
	staged := file.Name()
	defer func() { _ = os.Remove(staged) }()
	if err := file.Close(); err != nil {
		return err
	}
	s, err := connectSQLiteStorage(sqliteFileURL(staged, "rw"))
	if err != nil {
		return err
	}
	if _, err = s.conn.ExecContext(context.Background(), "PRAGMA journal_mode = DELETE; PRAGMA synchronous = FULL; PRAGMA foreign_keys = ON;"); err == nil {
		err = s.installSchema(schema)
	}
	if err = errors.Join(err, s.Close()); err != nil {
		return err
	}
	err = publishSQLiteDatabase(staged, path)
	if errors.Is(err, errors.ErrUnsupported) {
		err = publishSQLiteDatabaseWithLock(staged, path)
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return syncStorageDirectory(root, ".")
}

// Some volumes support atomic rename but lack the exclusive rename flag.
// On those volumes serialize Hearth publishers and check for a database while
// holding the lock. The staged database stays private until the rename.
func publishSQLiteDatabaseWithLock(staged, path string) error {
	lock, err := ownership.Acquire(filepath.Join(filepath.Dir(path), ".sqlite-init"))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if _, err := os.Lstat(path); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(staged, path)
}

func syncStorageDirectory(root *os.Root, name string) error {
	if runtime.GOOS == "windows" {
		// Windows does not support syncing a directory via os.File.Sync.
		return nil
	}
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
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

// Verify an existing database before changing its journal mode or opening it for writes.
func validateExistingSchema(dsn string) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	var applicationID, storedVersion int
	err = db.QueryRowContext(ctx, "SELECT application_id,user_version FROM pragma_application_id(),pragma_user_version()").Scan(&applicationID, &storedVersion)
	if err != nil {
		return err
	}
	if applicationID != nativeSQLiteApplicationID || storedVersion != nativeSQLiteVersion {
		return fmt.Errorf("%w: application %#x, version %d", ErrStorageVersion, applicationID, storedVersion)
	}
	var evidenceColumns int
	err = db.QueryRowContext(ctx, `SELECT count(*)
		FROM sqlite_schema AS t JOIN pragma_table_info(t.name) AS col
		WHERE t.type = 'table' AND (
			(t.name = 'chat_turn_evidence' AND col.name COLLATE NOCASE IN ('thread_id','turn_id','path','hash','summary'))
			OR (t.name = 'chat_turn_evidence_blobs' AND col.name COLLATE NOCASE IN ('hash','bytes','raw_size'))
		)`).Scan(&evidenceColumns)
	if err != nil {
		return err
	}
	if evidenceColumns != 8 {
		return ErrStorageCorrupt
	}
	var hasVersion bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('chat_navigation_schema') WHERE name='version' COLLATE NOCASE)").Scan(&hasVersion); err != nil {
		return err
	}
	if !hasVersion {
		return ErrStorageCorrupt
	}
	var navigation int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM chat_navigation_schema WHERE version = 2").Scan(&navigation); err != nil {
		return err
	}
	if navigation != 1 {
		return ErrStorageCorrupt
	}
	return nil
}

func (s *SQLiteStorage) installSchema(schema string) error {
	return s.transaction(func() error {
		_, err := s.conn.ExecContext(context.Background(), schema)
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
			if err = s.writeWorkspaceSessionLocked(context.Background(), value, value.UpdatedAt); err != nil {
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

// writeWorkspaceSessionLocked upserts one Workspace session inside the caller's
// transaction. Runtime-owned changes, such as Chat Tab rebinding that ordinary
// session updates reject, use it directly; updatedAt is the row timestamp.
func (s *SQLiteStorage) writeWorkspaceSessionLocked(ctx context.Context, session *c.WorkspaceSession, updatedAt string) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	_, err = s.conn.ExecContext(ctx, `INSERT INTO workspace_sessions(workspace_id,schema_version,snapshot_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(workspace_id) DO UPDATE SET schema_version=excluded.schema_version,snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, session.WorkspaceID, session.SchemaVersion, string(raw), updatedAt)
	return err
}

func (s *SQLiteStorage) pruneClosedEmptyChatThreads(workspaceID string) error {
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM chat_threads
 WHERE workspace_id = ? AND json_extract(snapshot_json, '$.messageCount') = 0
 AND COALESCE(json_extract(snapshot_json, '$.createdBy'), 'user') <> 'agent'
 AND COALESCE(json_extract(snapshot_json, '$.placedElsewhere'), 0) = 0
 AND NOT EXISTS (SELECT 1 FROM chat_threads child WHERE json_extract(child.snapshot_json,'$.parentThreadId')=chat_threads.thread_id AND json_extract(child.snapshot_json,'$.createdBy')='agent')
 AND COALESCE(json_extract(snapshot_json, '$.draft'), '') = ''
 AND COALESCE(json_array_length(snapshot_json, '$.draftDocument.pastedTexts'), 0) = 0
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
