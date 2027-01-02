package runtime

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/ownership"
)

//go:embed sqlite_schema_v1.sql
var sqliteSchemaV1 string

const (
	// sqliteVersion is the version sqlite_schema_v1.sql creates; sqliteMigrations
	// upgrade it to sqliteCurrentVersion.
	sqliteVersion       = 1
	sqliteApplicationID = 0x48525448 // HRTH
)

var (
	ErrStorageVersion = errors.New("unsupported Hearth database version")
	ErrStorageCorrupt = errors.New("Hearth database is invalid or damaged")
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

// sqliteWriteErrorCode maps primary and extended driver codes, and what the
// operating system says about a file, to the RPC contract.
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
	if code := fileErrorCode(err); code != "" {
		return code
	}
	return "RUNTIME_ERROR"
}

// SQLiteStorage owns a single connection so Runtime transactions stay serialized.
// Close the ChatViewStore first.
// This currently implements snapshot persistence, not the entire RuntimeStorage API.
type SQLiteStorage struct {
	mu     sync.Mutex
	db     *sql.DB
	conn   *sql.Conn
	closed bool
	path   string
	// providers and providerCache keep Provider configuration and probe
	// results in files beside the database.
	providers     *ProviderSettingsStore
	providerCache *providerSnapshotCacheFiles
	// resending names, per Chat whose prompt goes on to the next account, the
	// message that carries it. Until that Turn starts, the Chat's work counts
	// as still going on. Protected by mu.
	resending map[string]string
	// held names the Worktrees whose branch is being switched, where no Chat
	// may start. Protected by mu.
	held map[string]chan struct{}
	// handedDraft is the draft last handed to its SSH host, until the
	// new-chat page has another one. Protected by mu.
	handedDraft string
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
	stored := sqliteVersion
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
		if stored, err = validateExistingSchema(sqliteFileURL(path, "ro")); err != nil {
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
		err = s.migrateSQLite(ctx, stored)
	}
	if err == nil {
		err = s.refreshChatsTriggers(ctx)
	}
	var exportErr error
	if err == nil {
		// A failed retry keeps the tables for the next start.
		exportErr = s.finishProviderSettingsExport(ctx, func() (func(), error) { return func() {}, nil })
	}
	if err == nil {
		_, err = s.conn.ExecContext(ctx, sideReferenceSchema())
	}
	if err == nil {
		_, err = s.conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS mcp_oauth_credentials (id TEXT PRIMARY KEY, encrypted TEXT NOT NULL)")
	}
	if err == nil {
		_, err = s.conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS ssh_forwards (id TEXT PRIMARY KEY, config_json TEXT NOT NULL)")
	}
	if err == nil {
		// Earlier user forks of managed threads inherited their source's owner.
		_, err = s.conn.ExecContext(ctx, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.createdBy','user')
			WHERE json_extract(snapshot_json,'$.createdBy')='agent' AND length(json_extract(snapshot_json,'$.branchRequestKey'))>0`)
	}
	if err == nil {
		// An agent Terminal session listed just before its view was first
		// saved ended with the process that listed it.
		_, err = s.conn.ExecContext(ctx, `DELETE FROM chats WHERE kind = 'terminal' AND NOT EXISTS (SELECT 1 FROM chat_views WHERE chat_views.chat_id = chats.id)`)
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	s.openProviderFiles()
	if exportErr != nil {
		s.providers.setExportError(exportErr, func() error {
			return s.finishProviderSettingsExport(context.Background(), func() (func(), error) {
				s.mu.Lock()
				if s.closed {
					s.mu.Unlock()
					return nil, errors.New("storage closed")
				}
				return s.mu.Unlock, nil
			})
		})
	}
	return s, nil
}

// openProviderFiles places config.toml and the probe caches in the database's
// directory; an in-memory database keeps them in memory too.
func (s *SQLiteStorage) openProviderFiles() {
	if s.path == ":memory:" || s.path == "" {
		s.providers = newProviderSettingsStore("", "")
		s.providerCache = newProviderSnapshotCacheFiles("")
		return
	}
	home, _ := os.UserHomeDir()
	root := filepath.Dir(s.path)
	s.providers = newProviderSettingsStore(filepath.Join(root, "config.toml"), home)
	if err := s.providers.migrateHearthmates(); err != nil {
		// They keep working from config.toml, and the next start tries again.
		log.Printf("Hearthmates stay in config.toml: %v", err)
	}
	s.providerCache = newProviderSnapshotCacheFiles(filepath.Join(root, "caches", "providers"))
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
	if err == nil {
		err = s.migrateSQLite(context.Background(), sqliteVersion)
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

// Verify an existing database before changing its journal mode or opening it
// for writes, and report the version migrateSQLite upgrades it from.
func validateExistingSchema(dsn string) (int, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	var applicationID, stored int
	err = db.QueryRowContext(ctx, "SELECT application_id,user_version FROM pragma_application_id(),pragma_user_version()").Scan(&applicationID, &stored)
	if err != nil {
		return 0, err
	}
	if applicationID != sqliteApplicationID || stored < sqliteVersion || stored > sqliteCurrentVersion() {
		return 0, fmt.Errorf("%w: application %#x, version %d", ErrStorageVersion, applicationID, stored)
	}
	var evidenceColumns int
	err = db.QueryRowContext(ctx, `SELECT count(*)
		FROM sqlite_schema AS t JOIN pragma_table_info(t.name) AS col
		WHERE t.type = 'table' AND (
			(t.name = 'chat_turn_evidence' AND col.name COLLATE NOCASE IN ('thread_id','turn_id','path','hash','summary'))
			OR (t.name = 'chat_turn_evidence_blobs' AND col.name COLLATE NOCASE IN ('hash','bytes','raw_size'))
		)`).Scan(&evidenceColumns)
	if err != nil {
		return 0, err
	}
	if evidenceColumns != 8 {
		return 0, ErrStorageCorrupt
	}
	if stored != sqliteVersion {
		return stored, nil
	}
	// Version 1 databases also carry the navigation index's own version.
	var hasVersion bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('chat_navigation_schema') WHERE name='version' COLLATE NOCASE)").Scan(&hasVersion); err != nil {
		return 0, err
	}
	if !hasVersion {
		return 0, ErrStorageCorrupt
	}
	var navigation int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM chat_navigation_schema WHERE version = 2").Scan(&navigation); err != nil {
		return 0, err
	}
	if navigation != 1 {
		return 0, ErrStorageCorrupt
	}
	return stored, nil
}

func (s *SQLiteStorage) installSchema(schema string) error {
	return s.transaction(func() error {
		_, err := s.conn.ExecContext(context.Background(), schema)
		return err
	})
}

// ListChatViews returns a Worktree's views and the one it opened last.
// Invalid snapshots are reported, so corrupted drafts cannot be silently
// overwritten by an empty view.
func (s *SQLiteStorage) ListChatViews(id string) ([]*c.ChatView, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	views, err := s.scanChatViewsLocked(ctx, true, "SELECT view_id, snapshot_json FROM chat_views WHERE worktree_id = ? ORDER BY view_id", id)
	if err != nil {
		return nil, "", err
	}
	active, err := s.openedChatViewLocked(ctx, id)
	if err != nil {
		return nil, "", err
	}
	return views, active, nil
}

// ListAllChatViews skips invalid snapshots. ListChatViews reports them.
func (s *SQLiteStorage) ListAllChatViews() ([]*c.ChatView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanChatViewsLocked(context.Background(), false, "SELECT view_id, snapshot_json FROM chat_views ORDER BY worktree_id, view_id")
}

func (s *SQLiteStorage) scanChatViewsLocked(ctx context.Context, strict bool, query string, args ...any) ([]*c.ChatView, error) {
	rows, err := s.conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []*c.ChatView{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		session, err := c.ParseChatView([]byte(raw))
		if err != nil {
			if strict {
				return nil, fmt.Errorf("worktree view %s is invalid: %w", id, err)
			}
			continue
		}
		result = append(result, session)
	}
	return result, rows.Err()
}

// ListWorktreeFiles returns a Worktree's shared File Tabs with their drafts.
func (s *SQLiteStorage) ListWorktreeFiles(id string) ([]*c.FileTab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), "SELECT tab_id, snapshot_json FROM worktree_file_tabs WHERE worktree_id = ? ORDER BY tab_id", id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []*c.FileTab{}
	for rows.Next() {
		var tab, raw string
		if err := rows.Scan(&tab, &raw); err != nil {
			return nil, err
		}
		file, err := c.ParseFileTab([]byte(raw))
		if err != nil {
			return nil, fmt.Errorf("file tab %s is invalid: %w", tab, err)
		}
		result = append(result, file)
	}
	return result, rows.Err()
}

// SaveChatViews commits views, removals, active views, shared File Tabs
// and closed-empty-Chat pruning together. A failure in any part rolls back
// the entire batch.
func (s *SQLiteStorage) SaveChatViews(sessions []*c.ChatView, removed []string, active map[string]string, files []worktreeFileWrite) error {
	if len(sessions) == 0 && len(removed) == 0 && len(active) == 0 && len(files) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		worktrees := []string{}
		for _, input := range sessions {
			raw, err := json.Marshal(input)
			if err != nil {
				return err
			}
			value, err := c.ParseChatView(raw)
			if err != nil {
				return err
			}
			if err = s.writeChatViewLocked(ctx, value, value.UpdatedAt); err != nil {
				return err
			}
			if !slices.Contains(worktrees, value.WorktreeID) {
				worktrees = append(worktrees, value.WorktreeID)
			}
		}
		if err := s.deleteChatViewsLocked(ctx, removed); err != nil {
			return err
		}
		opened := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		for worktree, view := range active {
			if err := s.openChatViewLocked(ctx, worktree, view, opened); err != nil {
				return err
			}
		}
		for _, file := range files {
			if err := s.writeWorktreeFileLocked(ctx, file); err != nil {
				return err
			}
		}
		for _, id := range worktrees {
			if err := s.pruneClosedEmptyChatThreads(id); err != nil {
				return err
			}
		}
		return nil
	})
}

// writeChatViewLocked upserts one view inside the caller's
// transaction. Runtime-owned changes, such as Chat Tab rebinding that ordinary
// session updates reject, use it directly; updatedAt is the row timestamp.
//
// A File Tab's draft is stored once, with the Worktree's shared File Tabs,
// so the view keeps the Tab without it.
func (s *SQLiteStorage) writeChatViewLocked(ctx context.Context, session *c.ChatView, updatedAt string) error {
	raw, err := json.Marshal(withoutFileDrafts(session))
	if err != nil {
		return err
	}
	if _, err = s.conn.ExecContext(ctx, `INSERT INTO chat_views(view_id,chat_id,worktree_id,schema_version,snapshot_json,updated_at) VALUES(?1,`+chatSQL(chatOfView, "?1")+`,?2,?3,?4,?5)
		ON CONFLICT(view_id) DO UPDATE SET chat_id=excluded.chat_id,worktree_id=excluded.worktree_id,schema_version=excluded.schema_version,snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`,
		session.ViewID, session.WorktreeID, session.SchemaVersion, string(raw), updatedAt); err != nil {
		return err
	}
	if _, err = s.conn.ExecContext(ctx, `DELETE FROM chat_view_threads WHERE view_id=?`, session.ViewID); err != nil {
		return err
	}
	for _, thread := range presentedThreads(session) {
		if _, err = s.conn.ExecContext(ctx, `INSERT OR IGNORE INTO chat_view_threads(view_id,thread_id) VALUES(?,?)`, session.ViewID, thread); err != nil {
			return err
		}
	}
	if own, ok := session.TerminalViewTab(); ok {
		for _, item := range session.Tabs {
			if tab, terminal := item.(*c.TerminalTab); terminal && tab.ID == own {
				return s.saveTerminalChatTitleLocked(ctx, tab)
			}
		}
	}
	return nil
}

// writeWorktreeFileLocked saves or, without a Tab, deletes one shared File
// Tab inside the caller's transaction.
func (s *SQLiteStorage) writeWorktreeFileLocked(ctx context.Context, file worktreeFileWrite) error {
	if file.tab == nil {
		_, err := s.conn.ExecContext(ctx, `DELETE FROM worktree_file_tabs WHERE worktree_id=? AND tab_id=?`, file.worktree, file.id)
		return err
	}
	raw, err := json.Marshal(file.tab)
	if err != nil {
		return err
	}
	_, err = s.conn.ExecContext(ctx, `INSERT INTO worktree_file_tabs(worktree_id,tab_id,snapshot_json) VALUES(?,?,?) ON CONFLICT(worktree_id,tab_id) DO UPDATE SET snapshot_json=excluded.snapshot_json`, file.worktree, file.id, string(raw))
	return err
}

// presentedThreads lists the Chats and simulators a view presents.
func presentedThreads(session *c.ChatView) []string {
	var threads []string
	for _, tab := range session.Tabs {
		switch tab := tab.(type) {
		case *c.ChatTab:
			threads = append(threads, tab.ThreadID)
		case *c.SimulatorTab:
			if tab.ThreadID != nil {
				threads = append(threads, *tab.ThreadID)
			}
		}
	}
	return threads
}

// deleteChatViewsLocked removes views inside the caller's transaction,
// such as an archived Chat's.
func (s *SQLiteStorage) deleteChatViewsLocked(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM chat_views WHERE view_id=?`, id); err != nil {
			return err
		}
		// An agent Terminal session ends with its own view.
		if tab, ok := (&c.ChatView{ViewID: id}).TerminalViewTab(); ok {
			if err := s.deleteTerminalChatLocked(ctx, tab); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *SQLiteStorage) pruneClosedEmptyChatThreads(worktreeID string) error {
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM chat_threads
 WHERE chat_id IN (SELECT id FROM chats WHERE worktree_id = ?) AND json_extract(snapshot_json, '$.messageCount') = 0
 AND COALESCE(json_extract(snapshot_json, '$.rewinds'), 0) = 0
 AND COALESCE(json_extract(snapshot_json, '$.createdBy'), 'user') NOT IN ('agent', 'side')
 AND COALESCE(json_extract(snapshot_json, '$.placedElsewhere'), 0) = 0
 AND NOT EXISTS (SELECT 1 FROM chat_threads child WHERE json_extract(child.snapshot_json,'$.parentThreadId')=chat_threads.thread_id AND json_extract(child.snapshot_json,'$.createdBy')='agent')
 AND COALESCE(json_extract(snapshot_json, '$.draft'), '') = ''
 AND COALESCE(json_array_length(snapshot_json, '$.draftDocument.pastedTexts'), 0) = 0
 AND json_extract(snapshot_json, '$.archivedAt') IS NULL
 AND json_extract(snapshot_json, '$.archiveOperation') IS NULL
 AND json_extract(snapshot_json, '$.activeTurnId') IS NULL
 AND NOT EXISTS (SELECT 1 FROM chat_messages WHERE chat_messages.thread_id = chat_threads.thread_id)
 AND NOT EXISTS (SELECT 1 FROM chat_provider_agents WHERE chat_provider_agents.parent_thread_id = chat_threads.thread_id)
 AND NOT EXISTS (SELECT 1 FROM chat_view_threads WHERE chat_view_threads.thread_id = chat_threads.thread_id)
 AND NOT EXISTS (SELECT 1 FROM chat_draft WHERE chat_draft.thread_id = chat_threads.thread_id)`, worktreeID)
	return err
}

// GetApplicationSession treats malformed optional navigation as absent, matching
// the original recovery policy without weakening Worktree draft validation.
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
