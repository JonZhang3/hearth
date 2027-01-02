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
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const maxTurnEvidenceBytes = 12_000_000

type storedTurnEvidence struct {
	checkout, path, hash, summary string
	zip                           []byte
	size                          int
	exact                         bool // See turnFileExact.
}

// turnFileExact tells whether the change of a file in a turn is known to the line. A turn
// with any other file shows no changes at all, rather than a part of them. Its files are
// stored all the same, for the agent that goes on with the Chat.
func turnFileExact(file c.SourceControlDiff) bool {
	return slices.Contains([]string{"text", "patch", c.SourceControlDiffExpired}, file.State) && file.Additions != nil && file.Deletions != nil
}

func exactTurnEvidence(items []storedTurnEvidence) bool {
	return !slices.ContainsFunc(items, func(item storedTurnEvidence) bool { return !item.exact })
}

// Prepare the compressed evidence before entering the Chat write transaction.
func prepareTurnEvidence(files []c.SourceControlDiff) ([]storedTurnEvidence, error) {
	if len(files) == 0 {
		return nil, nil
	}
	items := make([]storedTurnEvidence, 0, len(files))
	paths := make(map[turnPlace]int, len(files))
	for _, file := range files {
		content := file
		if file.State == c.SourceControlDiffExpired {
			content = c.SourceControlDiff{State: file.State} // One body serves every such file.
		}
		raw, err := json.Marshal(content)
		if err != nil {
			return nil, err
		}
		if len(raw) > maxTurnEvidenceBytes {
			file = c.SourceControlDiff{Path: file.Path, Checkout: file.Checkout, State: "missing"}
			raw, _ = json.Marshal(file)
		}
		digest := sha256.Sum256(raw)
		var zipped bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&zipped, gzip.BestSpeed)
		_, err = writer.Write(raw)
		if err = errors.Join(err, writer.Close()); err != nil {
			return nil, err
		}
		summary, _ := json.Marshal(c.SourceControlDiff{Path: file.Path, Checkout: file.Checkout, State: file.State, PreviousPath: file.PreviousPath, Additions: file.Additions, Deletions: file.Deletions})
		place := turnPlace{file.Checkout, file.Path}
		item := storedTurnEvidence{file.Checkout, file.Path, hex.EncodeToString(digest[:]), string(summary), zipped.Bytes(), len(raw), turnFileExact(file)}
		if index, exists := paths[place]; exists {
			items[index] = item
		} else {
			paths[place] = len(items)
			items = append(items, item)
		}
	}
	return items, nil
}

// withoutDiffContent leaves the paths and line counts of files. A file whose changes were
// never known stays as it is.
func withoutDiffContent(files []c.SourceControlDiff) []c.SourceControlDiff {
	for i, file := range files {
		if file.State != "missing" {
			files[i] = c.SourceControlDiff{Path: file.Path, Checkout: file.Checkout, State: c.SourceControlDiffExpired, PreviousPath: file.PreviousPath, Additions: file.Additions, Deletions: file.Deletions}
		}
	}
	return files
}

// expireTurnEvidenceLocked drops the content that the turns of a Chat other than the given
// one hold, so that the storage does not grow with the length of the Chat. Their paths and
// line counts remain.
func (s *SQLiteStorage) expireTurnEvidenceLocked(thread, latest string) error {
	ctx := context.Background()
	rows, err := s.conn.QueryContext(ctx, `SELECT turn_id,summary FROM chat_turn_evidence WHERE thread_id=?1 AND turn_id IN (
		SELECT turn_id FROM chat_turn_evidence WHERE thread_id=?1 AND turn_id<>?2 AND json_extract(summary,'$.state') NOT IN ('missing',?3))`,
		thread, latest, c.SourceControlDiffExpired)
	if err != nil {
		return err
	}
	turns := map[string][]c.SourceControlDiff{}
	for rows.Next() {
		var turn, summary string
		var file c.SourceControlDiff
		if err := errors.Join(rows.Scan(&turn, &summary), json.Unmarshal([]byte(summary), &file)); err != nil {
			_ = rows.Close()
			return err
		}
		turns[turn] = append(turns[turn], file)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for turn, files := range turns {
		evidence, err := prepareTurnEvidence(withoutDiffContent(files))
		if err != nil {
			return err
		}
		if err := s.replaceTurnEvidenceLocked(thread, turn, evidence); err != nil {
			return err
		}
	}
	return nil
}

// replaceTurnEvidenceLocked shares the owning Chat transaction.
func (s *SQLiteStorage) replaceTurnEvidenceLocked(thread, turn string, items []storedTurnEvidence) error {
	ctx := context.Background()
	rows, err := s.conn.QueryContext(ctx, `SELECT checkout,path,hash,summary FROM chat_turn_evidence WHERE thread_id=? AND turn_id=?`, thread, turn)
	if err != nil {
		return err
	}
	type reference struct{ hash, summary string }
	current := make(map[turnPlace]reference)
	for rows.Next() {
		var place turnPlace
		var item reference
		if err := rows.Scan(&place.checkout, &place.path, &item.hash, &item.summary); err != nil {
			_ = rows.Close()
			return err
		}
		current[place] = item
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var replaced []string
	for _, item := range items {
		place := turnPlace{item.checkout, item.path}
		previous := current[place]
		delete(current, place)
		if previous == (reference{item.hash, item.summary}) {
			continue
		}
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence_blobs VALUES(?,?,?) ON CONFLICT(hash) DO NOTHING`, item.hash, item.zip, item.size); err != nil {
			return err
		}
		if _, err := s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence VALUES(?,?,?,?,?,?)
			ON CONFLICT(thread_id,turn_id,checkout,path) DO UPDATE SET hash=excluded.hash,summary=excluded.summary`, thread, turn, item.checkout, item.path, item.hash, item.summary); err != nil {
			return err
		}
		if previous.hash != "" && previous.hash != item.hash {
			replaced = append(replaced, previous.hash)
		}
	}
	for place := range current {
		if _, err := s.conn.ExecContext(ctx, `DELETE FROM chat_turn_evidence WHERE thread_id=? AND turn_id=? AND checkout=? AND path=?`, thread, turn, place.checkout, place.path); err != nil {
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

// latestChangedTurn names the last turn of a Chat whose changes are shown, or none.
func (s *SQLiteStorage) latestChangedTurn(ctx context.Context, thread string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var turn string
	err := s.conn.QueryRowContext(ctx, `SELECT e.turn_id FROM chat_turn_evidence e
		JOIN chat_activities a ON a.thread_id=e.thread_id AND json_extract(a.snapshot_json,'$.logicalTurnId')=e.turn_id
		WHERE e.thread_id=? AND json_extract(a.snapshot_json,'$.eventType') IN ('`+c.ChatTurnDiffUpdated+`','codex.diff.updated')
		AND NOT EXISTS (SELECT 1 FROM chat_turn_evidence o WHERE o.thread_id=e.thread_id AND o.turn_id=e.turn_id
			AND (json_extract(o.summary,'$.additions') IS NULL OR json_extract(o.summary,'$.deletions') IS NULL))
		ORDER BY CAST(json_extract(a.snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT 1`, thread).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return turn, err
}

func (s *SQLiteStorage) readStoredTurnEvidence(ctx context.Context, worktree string, src c.GitDiffSource, list bool) ([]c.SourceControlDiff, bool, error) {
	s.mu.Lock()
	var owned bool
	err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM chat_turn_evidence e JOIN chat_threads t ON t.thread_id=e.thread_id
		WHERE e.thread_id=? AND e.turn_id=? AND `+chatSQL(chatThreadInWorktree, "t")+`)`, src.ThreadID, *src.TurnID, worktree).Scan(&owned)
	if err != nil || !owned {
		s.mu.Unlock()
		return nil, false, err
	}
	if list {
		defer s.mu.Unlock()
		rows, err := s.conn.QueryContext(ctx, `SELECT summary FROM chat_turn_evidence WHERE thread_id=? AND turn_id=? ORDER BY checkout,path`, src.ThreadID, *src.TurnID)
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
	err = s.conn.QueryRowContext(ctx, `SELECT b.bytes,b.hash,b.raw_size FROM chat_turn_evidence f JOIN chat_turn_evidence_blobs b ON b.hash=f.hash WHERE f.thread_id=? AND f.turn_id=? AND f.checkout=? AND f.path=?`, src.ThreadID, *src.TurnID, src.Checkout, src.Path).Scan(&zipped, &hash, &size)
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
	if file.State == c.SourceControlDiffExpired {
		file.Path, file.Checkout = src.Path, src.Checkout
	}
	if file.Path != src.Path || file.Checkout != src.Checkout || !sourcePath(file.Path) {
		return nil, true, errors.New("Turn evidence does not match the requested file")
	}
	return []c.SourceControlDiff{file}, true, nil
}
