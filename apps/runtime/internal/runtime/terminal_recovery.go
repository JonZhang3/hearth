package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

var terminalRecoverySessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,255}$`)

type terminalRecoveryMetadata struct {
	ProviderInstanceID string  `json:"providerInstanceId"`
	ProviderAccountID  *string `json:"providerAccountId"`
	Title              string  `json:"title,omitempty"`
	TitleSource        string  `json:"titleSource,omitempty"`
}

type terminalRecovery struct {
	kind, session, file, cwd string
	config                   map[string]string
	metadata                 terminalRecoveryMetadata
}

// Runtime resolves the Provider session from its pane-keyed record.
func (s *SQLiteStorage) terminalRecovery(ctx context.Context, key terminalKey) (*terminalRecovery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var recovery terminalRecovery
	var config string
	var metadata, file sql.NullString
	err := s.conn.QueryRowContext(ctx, `SELECT agent_kind, provider_session_id, session_file, cwd, config_json, metadata_json
		FROM terminal_agent_recovery WHERE worktree_id=? AND tab_id=? AND pane_id=?`, key.worktree, key.tab, key.pane).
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

func (s *SQLiteStorage) saveTerminalRecovery(key terminalKey, recovery terminalRecovery) error {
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
		(worktree_id, tab_id, pane_id, agent_kind, provider_session_id, session_file, cwd, config_json, status, captured_at, updated_at, metadata_json)
		VALUES(?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, 'live', ?, ?, ?)
		ON CONFLICT(worktree_id, tab_id, pane_id) DO UPDATE SET
			agent_kind=excluded.agent_kind, provider_session_id=excluded.provider_session_id, session_file=excluded.session_file,
			cwd=excluded.cwd, config_json=excluded.config_json, status=excluded.status, captured_at=excluded.captured_at,
			updated_at=excluded.updated_at, metadata_json=excluded.metadata_json`,
		key.worktree, key.tab, key.pane, recovery.kind, recovery.session, recovery.file, recovery.cwd, config, now, now, metadata)
	return err
}

func (s *SQLiteStorage) deleteTerminalRecovery(key terminalKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `DELETE FROM terminal_agent_recovery
		WHERE worktree_id=? AND tab_id=? AND (?='' OR pane_id=?)`, key.worktree, key.tab, key.pane, key.pane)
	return err
}

func terminalRecoveryConfig(config c.ProviderInstanceConfig, directory string) map[string]string {
	key := map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR", "opencode": "OPENCODE_CONFIG_DIR", "pi": "PI_CODING_AGENT_DIR", "antigravity": "directory", "grok": "GROK_HOME"}[config.Kind]
	scope := map[string]string{key: directory}
	if config.Kind == "opencode" && config.ServerURL != nil {
		hash := sha256.Sum256([]byte(*config.ServerURL))
		scope["serverFingerprint"] = hex.EncodeToString(hash[:])
	}
	return scope
}

// The hook endpoint authenticates the pane first. Capture only its current
// top-level session, and don't replace recovery with a guessed session.
type terminalRecoveryCapture struct {
	storage                *SQLiteStorage
	key                    terminalKey
	base                   terminalRecovery
	piRoot, piExplicitFile string
	last                   *terminalRecovery
}

func (c *terminalRecoveryCapture) update(activity terminalActivity) error {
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

func (c *terminalRecoveryCapture) clear() error {
	if c.last == nil {
		return nil
	}
	if err := c.storage.deleteTerminalRecovery(c.key); err != nil {
		return err
	}
	c.last = nil
	return nil
}

func (r *terminalRecovery) resumeArgs(piRoot, piExplicitFile string) ([]string, error) {
	if terminalRecoverySessionID.MatchString(r.session) {
		switch r.kind {
		case "codex":
			return []string{"resume", r.session}, nil
		case "claude":
			return []string{"--resume", r.session}, nil
		case "opencode":
			return []string{"--session", r.session}, nil
		case "antigravity":
			return []string{"--conversation", r.session}, nil
		case "grok":
			return []string{"--resume", r.session}, nil
		case "pi":
			if validPiRecoveryFile(piRoot, piExplicitFile, r.file, r.session) {
				return []string{"--session", filepath.Clean(r.file)}, nil
			}
		}
	}
	return nil, terminalRecoveryUnavailable()
}

// terminalConversationWritten reports whether the agent wrote the saved
// session's conversation where the account it starts on reads it. Pi's
// session file is checked when its resume arguments are built.
func terminalConversationWritten(r *terminalRecovery, env map[string]string, home, cwd, directory string) bool {
	switch r.kind {
	case "claude":
		return len(claudeSessionFiles(env, home, cwd, r.session)) > 0
	case "codex":
		if !terminalRecoverySessionID.MatchString(r.session) {
			return true
		}
		for _, pattern := range []string{filepath.Join("sessions", "*", "*", "*"), "archived_sessions"} {
			// Codex compresses the sessions it has not touched for a while.
			for _, extension := range []string{".jsonl", ".jsonl.zst"} {
				if matches, _ := filepath.Glob(filepath.Join(directory, pattern, "rollout-*"+r.session+"*"+extension)); len(matches) > 0 {
					return true
				}
			}
		}
		return false
	case "antigravity":
		// Given a session it does not have, it begins another without a word.
		_, err := os.Stat(filepath.Join(directory, "conversations", r.session+".db"))
		return terminalRecoverySessionID.MatchString(r.session) && err == nil
	case "grok":
		return len(grokSessionFiles(directory, r.session)) > 0
	}
	return true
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
