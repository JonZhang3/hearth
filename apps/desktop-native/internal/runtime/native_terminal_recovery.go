package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var terminalRecoverySessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$`)

type nativeTerminalRecoveryMetadata struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	ProviderAccountID  *string `json:"providerAccountId"`
	Title              string  `json:"title,omitempty"`
	TitleSource        string  `json:"titleSource,omitempty"`
}

type nativeTerminalRecovery struct {
	kind, session, file, cwd string
	config                   map[string]string
	metadata                 nativeTerminalRecoveryMetadata
}

// Read the same pane-keyed record as Electron. Runtime owns the lookup rather
// than accepting a Provider session ID or a file path from the desktop.
func (s *SQLiteStorage) terminalRecovery(ctx context.Context, key nativeTerminalKey) (*nativeTerminalRecovery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var recovery nativeTerminalRecovery
	var config string
	var metadata, file sql.NullString
	err := s.conn.QueryRowContext(ctx, `SELECT agent_kind, provider_session_id, session_file, cwd, config_json, metadata_json
		FROM terminal_agent_recovery WHERE workspace_id=? AND tab_id=? AND pane_id=?`, key.workspace, key.tab, key.pane).
		Scan(&recovery.kind, &recovery.session, &file, &recovery.cwd, &config, &metadata)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	recovery.file = file.String
	if err := json.Unmarshal([]byte(config), &recovery.config); err != nil {
		return nil, err
	}
	if metadata.Valid {
		if err := json.Unmarshal([]byte(metadata.String), &recovery.metadata); err != nil {
			return nil, err
		}
	}
	return &recovery, nil
}

func (s *SQLiteStorage) saveTerminalRecovery(key nativeTerminalKey, recovery nativeTerminalRecovery) error {
	config, err := json.Marshal(recovery.config)
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(recovery.metadata)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO terminal_agent_recovery
		(workspace_id, tab_id, pane_id, agent_kind, provider_session_id, session_file, cwd, config_json, status, captured_at, updated_at, metadata_json)
		VALUES(?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, 'live', ?, ?, ?)
		ON CONFLICT(workspace_id, tab_id, pane_id) DO UPDATE SET
			agent_kind=excluded.agent_kind, provider_session_id=excluded.provider_session_id, session_file=excluded.session_file,
			cwd=excluded.cwd, config_json=excluded.config_json, status=excluded.status, captured_at=excluded.captured_at,
			updated_at=excluded.updated_at, metadata_json=excluded.metadata_json`,
		key.workspace, key.tab, key.pane, recovery.kind, recovery.session, recovery.file, recovery.cwd, config, now, now, metadata)
	return err
}

func (s *SQLiteStorage) deleteTerminalRecovery(key nativeTerminalKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM terminal_agent_recovery
		WHERE workspace_id=? AND tab_id=? AND (?='' OR pane_id=?)`, key.workspace, key.tab, key.pane, key.pane)
	return err
}

func terminalRecoveryConfig(config c.ProviderInstanceConfig, directory string) map[string]string {
	key := map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR", "opencode": "OPENCODE_CONFIG_DIR", "pi": "PI_CODING_AGENT_DIR"}[config.Kind]
	scope := map[string]string{key: directory}
	if config.Kind == "opencode" && config.ServerURL != nil {
		hash := sha256.Sum256([]byte(*config.ServerURL))
		scope["serverFingerprint"] = hex.EncodeToString(hash[:])
	}
	return scope
}

// The hook endpoint authenticates the pane first. Capture only its current
// top-level session, and don't replace recovery with a guessed session.
type nativeTerminalRecoveryCapture struct {
	storage                *SQLiteStorage
	key                    nativeTerminalKey
	base                   nativeTerminalRecovery
	piRoot, piExplicitFile string
	last                   *nativeTerminalRecovery
}

func (c *nativeTerminalRecoveryCapture) update(activity nativeTerminalActivity) error {
	if activity.kind != c.base.kind || activity.session == "" {
		return nil
	}
	if activity.ended || !terminalRecoverySessionID.MatchString(activity.session) {
		return c.clear()
	}
	if c.last != nil && c.last.session == activity.session && c.last.file == activity.sessionFile &&
		c.last.metadata.Title == activity.title.text && (c.last.metadata.TitleSource == "native") == activity.title.native {
		return nil
	}
	next := c.base
	next.session = activity.session
	next.file = activity.sessionFile
	if next.kind == "pi" && !validPiRecoveryFile(c.piRoot, c.piExplicitFile, next.file, next.session) {
		return c.clear()
	}
	next.metadata.Title = activity.title.text
	if activity.title.native {
		next.metadata.TitleSource = "native"
	} else if activity.title.text != "" {
		next.metadata.TitleSource = "prompt"
	}
	if err := c.storage.saveTerminalRecovery(c.key, next); err != nil {
		return err
	}
	c.last = &next
	return nil
}

func (c *nativeTerminalRecoveryCapture) clear() error {
	if c.last == nil {
		return nil
	}
	if err := c.storage.deleteTerminalRecovery(c.key); err != nil {
		return err
	}
	c.last = nil
	return nil
}

func (r *nativeTerminalRecovery) resumeArgs(piRoot, piExplicitFile string) ([]string, error) {
	if terminalRecoverySessionID.MatchString(r.session) {
		switch r.kind {
		case "codex":
			return []string{"resume", r.session}, nil
		case "claude":
			return []string{"--resume", r.session}, nil
		case "opencode":
			return []string{"--session", r.session}, nil
		case "pi":
			if validPiRecoveryFile(piRoot, piExplicitFile, r.file, r.session) {
				return []string{"--session", filepath.Clean(r.file)}, nil
			}
		}
	}
	return nil, terminalRecoveryUnavailable()
}

func terminalRecoveryUnavailable() error {
	return sshPromptError("TERMINAL_RECOVERY_UNAVAILABLE", "The saved Provider terminal session is unavailable.")
}

func validPiRecoveryFile(root, explicitFile, file, session string) bool {
	root, relative, ok := terminalTranscriptLocation(root, explicitFile, file)
	if !ok {
		return false
	}
	valid := false
	readNativeTitleRecords(root, relative, 0, func(record map[string]any) bool {
		valid = hookText(record, "type") == "session" && hookText(record, "id") == session
		return valid
	}, func(map[string]any) bool { return false })
	return valid
}
