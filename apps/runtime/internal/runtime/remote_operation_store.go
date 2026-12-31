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
	// running holds the operations this process carries out. Any other pending
	// one ended with the process before it.
	running map[string]bool
}

func OpenRemoteOperationStore(path string) (*RemoteOperationStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// Earlier services also kept their events here.
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS operation_receipts(id TEXT PRIMARY KEY,request_hash TEXT NOT NULL,response_json TEXT,created_at INTEGER NOT NULL);
 DROP TABLE IF EXISTS relay_events;`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &RemoteOperationStore{db: db, running: map[string]bool{}}, nil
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
		details := map[string]any{"operationId": request.ID}
		if !s.running[request.ID] {
			details["interrupted"] = true
		}
		return nil, &c.RuntimeError{Code: "REMOTE_OUTCOME_UNKNOWN", Message: "This operation is pending or its outcome was not recorded. Reconcile host state before retrying.", Details: details}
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
	if err == nil {
		s.running[request.ID] = true
	}
	return nil, err
}
func (s *RemoteOperationStore) Complete(response c.Response) error {
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.running, response.ID)
	}()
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
