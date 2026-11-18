package runtime

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Open the same sidecar format as Electron; native snapshots and previously
// recorded evidence can coexist. It is separate from the transcript so large
// historical text is never repeated in every Chat event.
func (s *SQLiteStorage) turnEvidenceDB(readOnly bool) (*sql.DB, error) {
	if s.path == "" || s.path == ":memory:" {
		return nil, os.ErrNotExist
	}
	path := s.path + ".turn-diffs.sqlite"
	if readOnly {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	location := url.URL{Scheme: "file", Path: path}
	if readOnly {
		location.RawQuery = "mode=ro"
	}
	db, err := sql.Open("sqlite", location.String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

func (s *SQLiteStorage) removeChatTurnEvidence(threadID string) {
	if s.path == "" || s.path == ":memory:" {
		return
	}
	if _, err := os.Stat(s.path + ".turn-diffs.sqlite"); err != nil {
		return
	}
	db, err := s.turnEvidenceDB(false)
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, "PRAGMA foreign_keys=ON; PRAGMA busy_timeout=1000"); err == nil {
		_, _ = conn.ExecContext(ctx, "DELETE FROM turns WHERE thread=?", threadID)
	}
}

func (s *SQLiteStorage) writeTurnEvidence(ctx context.Context, workspace, thread, turn string, files []c.SourceControlDiff) error {
	db, err := s.turnEvidenceDB(false)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=1000;
	CREATE TABLE IF NOT EXISTS blobs (hash TEXT PRIMARY KEY, bytes BLOB NOT NULL, raw_size INTEGER NOT NULL);
	CREATE TABLE IF NOT EXISTS turns (workspace TEXT NOT NULL, thread TEXT NOT NULL, turn TEXT NOT NULL, time INTEGER NOT NULL, PRIMARY KEY(thread,turn));
	CREATE TABLE IF NOT EXISTS files (thread TEXT NOT NULL, turn TEXT NOT NULL, path TEXT NOT NULL, hash TEXT NOT NULL, summary TEXT NOT NULL, PRIMARY KEY(thread,turn,path), FOREIGN KEY(thread,turn) REFERENCES turns(thread,turn) ON DELETE CASCADE);`)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO turns VALUES(?,?,?,?)`, workspace, thread, turn, time.Now().UnixMilli()); err != nil {
		return err
	}
	var owner string
	if err = tx.QueryRowContext(ctx, `SELECT workspace FROM turns WHERE thread=? AND turn=?`, thread, turn).Scan(&owner); err != nil {
		return err
	}
	if owner != workspace {
		return errors.New("Turn evidence belongs to another Workspace")
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM files WHERE thread=? AND turn=?`, thread, turn); err != nil {
		return err
	}
	for _, file := range files {
		raw, err := json.Marshal(file)
		if err != nil {
			return err
		}
		if len(raw) > 12_000_000 {
			file = c.SourceControlDiff{Path: file.Path, State: "missing"}
			raw, _ = json.Marshal(file)
		}
		digest := sha256.Sum256(raw)
		hash := hex.EncodeToString(digest[:])
		var zipped bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&zipped, gzip.BestSpeed)
		_, err = writer.Write(raw)
		if closeErr := writer.Close(); err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO blobs VALUES(?,?,?)`, hash, zipped.Bytes(), len(raw)); err != nil {
			return err
		}
		summary, _ := json.Marshal(c.SourceControlDiff{Path: file.Path, State: file.State, PreviousPath: file.PreviousPath, Additions: file.Additions, Deletions: file.Deletions})
		if _, err = tx.ExecContext(ctx, `INSERT INTO files VALUES(?,?,?,?,?) ON CONFLICT(thread,turn,path) DO UPDATE SET hash=excluded.hash,summary=excluded.summary`, thread, turn, file.Path, hash, string(summary)); err != nil {
			return err
		}
	}
	// Preserve baseline blobs owned by Electron's collector if that table exists.
	var baselineTable int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='baselines'`).Scan(&baselineTable); err != nil {
		return err
	}
	gc := `DELETE FROM blobs WHERE hash NOT IN (SELECT hash FROM files)`
	if baselineTable > 0 {
		gc += ` AND hash NOT IN (SELECT hash FROM baselines)`
	}
	if _, err = tx.ExecContext(ctx, gc); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLiteStorage) readStoredTurnEvidence(ctx context.Context, workspace string, src c.GitDiffSource, list bool) ([]c.SourceControlDiff, bool, error) {
	db, err := s.turnEvidenceDB(true)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = db.Close() }()
	var owner string
	err = db.QueryRowContext(ctx, `SELECT workspace FROM turns WHERE thread=? AND turn=?`, src.ThreadID, *src.TurnID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) || owner != "" && owner != workspace {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if list {
		rows, err := db.QueryContext(ctx, `SELECT summary FROM files WHERE thread=? AND turn=? ORDER BY path`, src.ThreadID, *src.TurnID)
		if err != nil {
			return nil, true, err
		}
		defer func() { _ = rows.Close() }()
		files := []c.SourceControlDiff{}
		for rows.Next() {
			var raw string
			if err = rows.Scan(&raw); err != nil {
				return nil, true, err
			}
			var file c.SourceControlDiff
			if err = json.Unmarshal([]byte(raw), &file); err != nil {
				return nil, true, err
			}
			if sourcePath(file.Path) {
				files = append(files, file)
			}
		}
		return files, true, rows.Err()
	}
	var zipped []byte
	var hash string
	var size int
	err = db.QueryRowContext(ctx, `SELECT b.bytes,b.hash,b.raw_size FROM files f JOIN blobs b ON b.hash=f.hash WHERE f.thread=? AND f.turn=? AND f.path=?`, src.ThreadID, *src.TurnID, src.Path).Scan(&zipped, &hash, &size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	if size < 0 || size > 12_000_000 || len(zipped) > 12_000_000 {
		return nil, true, errors.New("Turn evidence exceeds the storage limit")
	}
	reader, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = reader.Close() }()
	raw, err := io.ReadAll(io.LimitReader(reader, int64(size)+1))
	if err != nil {
		return nil, true, err
	}
	digest := sha256.Sum256(raw)
	if len(raw) != size || hex.EncodeToString(digest[:]) != hash {
		return nil, true, errors.New("Turn evidence checksum did not match")
	}
	var file c.SourceControlDiff
	if err = json.Unmarshal(raw, &file); err != nil {
		return nil, true, err
	}
	if file.Path != src.Path || !sourcePath(file.Path) {
		return nil, true, errors.New("Turn evidence does not match the requested file")
	}
	return []c.SourceControlDiff{file}, true, nil
}
