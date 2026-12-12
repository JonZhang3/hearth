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

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const maxTurnEvidenceBytes = 12_000_000

type storedTurnEvidence struct {
	path, hash, summary string
	zip                 []byte
	size                int
}

// Prepare the compressed evidence before entering the Chat write transaction.
func prepareTurnEvidence(files []c.SourceControlDiff) ([]storedTurnEvidence, error) {
	if len(files) == 0 {
		return nil, nil
	}
	items := make([]storedTurnEvidence, 0, len(files))
	paths := make(map[string]int, len(files))
	for _, file := range files {
		raw, err := json.Marshal(file)
		if err != nil {
			return nil, err
		}
		if len(raw) > maxTurnEvidenceBytes {
			file = c.SourceControlDiff{Path: file.Path, State: "missing"}
			raw, _ = json.Marshal(file)
		}
		digest := sha256.Sum256(raw)
		var zipped bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&zipped, gzip.BestSpeed)
		_, err = writer.Write(raw)
		if err = errors.Join(err, writer.Close()); err != nil {
			return nil, err
		}
		summary, _ := json.Marshal(c.SourceControlDiff{Path: file.Path, State: file.State, PreviousPath: file.PreviousPath, Additions: file.Additions, Deletions: file.Deletions})
		item := storedTurnEvidence{file.Path, hex.EncodeToString(digest[:]), string(summary), zipped.Bytes(), len(raw)}
		if index, exists := paths[file.Path]; exists {
			items[index] = item
		} else {
			paths[file.Path] = len(items)
			items = append(items, item)
		}
	}
	return items, nil
}

// replaceTurnEvidenceLocked shares the owning Chat transaction.
func (s *SQLiteStorage) replaceTurnEvidenceLocked(thread, turn string, items []storedTurnEvidence) error {
	ctx := context.Background()
	rows, err := s.conn.QueryContext(ctx, `SELECT path,hash FROM chat_turn_evidence WHERE thread_id=? AND turn_id=?`, thread, turn)
	if err != nil {
		return err
	}
	current := make(map[string]string)
	for rows.Next() {
		var path, hash string
		if err := rows.Scan(&path, &hash); err != nil {
			_ = rows.Close()
			return err
		}
		current[path] = hash
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var replaced []string
	for _, item := range items {
		previous := current[item.path]
		delete(current, item.path)
		if previous == item.hash {
			continue
		}
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence_blobs VALUES(?,?,?) ON CONFLICT(hash) DO NOTHING`, item.hash, item.zip, item.size); err != nil {
			return err
		}
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence VALUES(?,?,?,?,?)
			ON CONFLICT(thread_id,turn_id,path) DO UPDATE SET hash=excluded.hash,summary=excluded.summary`, thread, turn, item.path, item.hash, item.summary); err != nil {
			return err
		}
		if previous != "" {
			replaced = append(replaced, previous)
		}
	}
	for path := range current {
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM chat_turn_evidence WHERE thread_id=? AND turn_id=? AND path=?`, thread, turn, path); err != nil {
			return err
		}
	}
	// Updates do not fire the delete trigger. Collect their old blobs once all
	// new references have been added, keeping evidence shared by other Chats.
	for _, hash := range replaced {
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM chat_turn_evidence_blobs
			WHERE hash=? AND NOT EXISTS (SELECT 1 FROM chat_turn_evidence WHERE hash=?)`, hash, hash); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStorage) readStoredTurnEvidence(ctx context.Context, worktree string, src c.GitDiffSource, list bool) ([]c.SourceControlDiff, bool, error) {
	s.mu.Lock()
	var owned bool
	err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM chat_turn_evidence e JOIN chat_threads t ON t.thread_id=e.thread_id
		WHERE e.thread_id=? AND e.turn_id=? AND t.chat_id IN (SELECT id FROM chats WHERE worktree_id=?))`, src.ThreadID, *src.TurnID, worktree).Scan(&owned)
	if err != nil || !owned {
		s.mu.Unlock()
		return nil, false, err
	}
	if list {
		defer s.mu.Unlock()
		rows, err := s.conn.QueryContext(ctx, `SELECT summary FROM chat_turn_evidence WHERE thread_id=? AND turn_id=? ORDER BY path`, src.ThreadID, *src.TurnID)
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
	err = s.conn.QueryRowContext(ctx, `SELECT b.bytes,b.hash,b.raw_size FROM chat_turn_evidence f JOIN chat_turn_evidence_blobs b ON b.hash=f.hash WHERE f.thread_id=? AND f.turn_id=? AND f.path=?`, src.ThreadID, *src.TurnID, src.Path).Scan(&zipped, &hash, &size)
	// Scan copies the blob into zipped. Decoding it no longer needs the connection.
	s.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	if size < 0 || size > maxTurnEvidenceBytes || len(zipped) > maxTurnEvidenceBytes+64*1024 {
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
