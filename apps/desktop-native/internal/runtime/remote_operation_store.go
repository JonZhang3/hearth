package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
	"time"
	"unicode/utf16"
)

// RemoteOperationStore durably reserves mutation IDs before their side effects.
// An interrupted reservation is outcome-unknown, never permission to execute again.
type RemoteOperationStore struct {
	mu sync.Mutex
	db *sql.DB
}

func OpenRemoteOperationStore(path string) (*RemoteOperationStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS operation_receipts(id TEXT PRIMARY KEY,request_hash TEXT NOT NULL,response_json TEXT,created_at INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS relay_events(sequence INTEGER PRIMARY KEY,envelope_json TEXT NOT NULL,bytes INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS relay_event_cursor ON relay_events(json_extract(envelope_json,'$.runtimeInstanceId'),CAST(json_extract(envelope_json,'$.sequence') AS INTEGER));`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &RemoteOperationStore{db: db}, nil
}
func (s *RemoteOperationStore) Close() error { return s.db.Close() }
func (s *RemoteOperationStore) Begin(request c.Request) (*c.Response, error) {
	if len(utf16.Encode([]rune(request.ID))) > 128 {
		return nil, sshPromptError("REMOTE_REQUEST_INVALID", "Remote operation IDs cannot exceed 128 characters.")
	}
	var compact bytes.Buffer
	encoder := json.NewEncoder(&compact)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}{request.Method, request.Params}); err != nil {
		return nil, err
	}
	canonical := bytes.TrimSuffix(compact.Bytes(), []byte{'\n'})

	sum := sha256.Sum256(canonical)
	hash := hex.EncodeToString(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	var previous string
	var response sql.NullString
	err := s.db.QueryRow("SELECT request_hash,response_json FROM operation_receipts WHERE id=?", request.ID).Scan(&previous, &response)
	if err == nil {
		if previous != hash {
			return nil, sshPromptError("REMOTE_OPERATION_CONFLICT", "This operation ID belongs to a different request.")
		}
		if response.Valid {
			var result c.Response
			if err := json.Unmarshal([]byte(response.String), &result); err != nil {
				return nil, err
			}
			return &result, nil
		}
		return nil, &c.RuntimeError{Code: "REMOTE_OUTCOME_UNKNOWN", Message: "This operation is pending or its outcome was not recorded. Reconcile host state before retrying.", Details: map[string]any{"operationId": request.ID}}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := s.db.Exec("DELETE FROM operation_receipts WHERE created_at < ? AND response_json IS NOT NULL", time.Now().Add(-30*24*time.Hour).UnixMilli()); err != nil {
		return nil, err
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM operation_receipts").Scan(&count); err != nil {
		return nil, err
	}
	if count >= 100000 {
		return nil, sshPromptError("REMOTE_RECEIPT_LIMIT", "The host operation receipt limit has been reached.")
	}
	_, err = s.db.ExecContext(context.Background(), "INSERT INTO operation_receipts(id,request_hash,created_at) VALUES(?,?,?)", request.ID, hash, time.Now().UnixMilli())
	return nil, err
}
func (s *RemoteOperationStore) Complete(response c.Response) error {
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if len(raw) > MaxRemoteFrameBytes {
		return sshPromptError("REMOTE_RESULT_TOO_LARGE", "Remote operation result exceeds its size limit.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.Exec("UPDATE operation_receipts SET response_json=? WHERE id=? AND response_json IS NULL", string(raw), response.ID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return fmt.Errorf("remote operation receipt was not pending")
	}
	return nil
}

// AppendEvent commits an envelope before subscribers can acknowledge its cursor.
func (s *RemoteOperationStore) AppendEvent(event c.RuntimeEventEnvelope) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if len(raw) > MaxRemoteFrameBytes {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec("INSERT INTO relay_events(envelope_json,bytes) VALUES(?,?)", string(raw), len(raw)); err != nil {
		return err
	}
	for {
		var count, size int
		if err := s.db.QueryRow("SELECT count(*),coalesce(sum(bytes),0) FROM relay_events").Scan(&count, &size); err != nil {
			return err
		}
		if count <= 100000 && size <= 64*1024*1024 {
			return nil
		}
		if _, err := s.db.Exec("DELETE FROM relay_events WHERE sequence IN (SELECT sequence FROM relay_events ORDER BY sequence LIMIT 256)"); err != nil {
			return err
		}
	}
}
func (s *RemoteOperationStore) ReadEvents(incarnation string, after uint64, limit int) ([]c.RuntimeEventEnvelope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT envelope_json FROM relay_events WHERE json_extract(envelope_json,'$.runtimeInstanceId')=? AND CAST(json_extract(envelope_json,'$.sequence') AS INTEGER)>? ORDER BY CAST(json_extract(envelope_json,'$.sequence') AS INTEGER) LIMIT ?", incarnation, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []c.RuntimeEventEnvelope{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		event, err := c.ParseRuntimeEventEnvelope([]byte(raw))
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}
