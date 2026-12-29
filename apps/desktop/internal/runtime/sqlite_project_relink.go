package runtime

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// movedPath is where path is after the folder old became next. A path outside
// that folder stays as it is.
func movedPath(path, old, next string) string {
	if path == old {
		return next
	}
	if rest, inside := strings.CutPrefix(path, strings.TrimSuffix(old, string(filepath.Separator))+string(filepath.Separator)); inside {
		return filepath.Join(next, rest)
	}
	return path
}

// projectOccupant is the Project that holds a folder another one moves to.
type projectOccupant struct {
	id, name string
	removed  bool
	// used tells that it has something of the person's: a conversation, a text
	// not sent yet, a command, or other folders.
	used bool
}

// refusal tells that its folder can't be taken for something else.
func (o *projectOccupant) refusal() error {
	code := "PROJECT_PATH_IN_USE"
	if o.removed {
		code = "PROJECT_PATH_IN_USE_REMOVED"
	}
	return &c.RuntimeError{Code: code, Message: "This folder is already the Project " + o.name + ".", Details: map[string]any{"name": o.name}}
}

// projectOccupantAt is the Project that has the folder root, unless that is the
// binding named, or nil.
func (s *SQLiteStorage) projectOccupantAt(root, except string) (*projectOccupant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found projectOccupant
	err := s.conn.QueryRowContext(context.Background(), `SELECT p.id,p.name,p.removed_at IS NOT NULL,
		EXISTS(SELECT 1 FROM project_scripts WHERE project_id=p.id)
		OR EXISTS(SELECT 1 FROM project_host_bindings other WHERE other.project_id=p.id AND other.id!=b.id)
		OR EXISTS(SELECT 1 FROM chats WHERE project_id=p.id AND kind='terminal')
		OR EXISTS(SELECT 1 FROM chats JOIN chat_threads t ON t.chat_id=chats.id WHERE chats.project_id=p.id
			AND (coalesce(json_extract(t.snapshot_json,'$.draft'),'')<>'' OR EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=t.thread_id)))
		FROM projects p JOIN project_host_bindings b ON b.project_id=p.id
		WHERE b.host_key='local' AND b.root_path=? AND b.id!=?`, root, except).Scan(&found.id, &found.name, &found.removed, &found.used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &found, err
}

// RelinkLocalProject moves a Project's folder to root and its Worktrees to
// paths, by their ID, with where the Agent sessions of their Chats and Terminals
// run. Every identity stays. The unused Project replaced, if any, gives way in
// the same transaction.
func (s *SQLiteStorage) RelinkLocalProject(folder, root string, paths map[string]string, replaced string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	return s.transaction(func() error {
		binding, err := s.getProjectHostBindingLocked(folder)
		if err != nil {
			return err
		}
		if binding == nil {
			return sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
		}
		first, err := s.getLocalProjectBindingLocked(binding.ProjectID)
		if err != nil {
			return err
		}
		if replaced != "" {
			// The Worktrees name their binding, so they go before it.
			for _, statement := range []string{`DELETE FROM worktrees WHERE project_id=?`, `DELETE FROM projects WHERE id=?`} {
				if _, err := s.conn.ExecContext(ctx, statement, replaced); err != nil {
					return err
				}
			}
		}
		binding.RootPath, binding.UpdatedAt = root, chatNow()
		if first.ID == binding.ID {
			if _, err := s.conn.ExecContext(ctx, `UPDATE projects SET root_path=?,updated_at=? WHERE id=?`, root, binding.UpdatedAt, binding.ProjectID); err != nil {
				return err
			}
		}
		if _, err := s.saveProjectHostBindingLocked(*binding); err != nil {
			return err
		}
		for id, path := range paths {
			worktree, err := s.getWorktreeLocked(id)
			if err != nil {
				return err
			}
			if worktree == nil {
				return sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
			}
			// A Worktree that once was at this place is gone.
			if _, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET availability='removed' WHERE binding_id=? AND path=? AND id!=?`, binding.ID, path, id); err != nil {
				return err
			}
			if _, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET path=? WHERE id=?`, path, id); err != nil {
				return err
			}
			if err := s.moveAgentSessionsLocked(ctx, id, worktree.Path, path); err != nil {
				return err
			}
		}
		return nil
	})
}

// moveAgentSessionsLocked records that a Worktree's folder moved with the
// sessions its Chats and Terminals had there. What OpenCode and Pi keep of a
// Chat's session is brought along when the Chat next needs it. Grok can't open a
// session from another folder: the next message begins one that gets the whole
// conversation. In a Terminal none of the three goes on, so it starts anew.
func (s *SQLiteStorage) moveAgentSessionsLocked(ctx context.Context, worktree, old, next string) error {
	here := `thread_id IN (` + strings.Replace(chatThreadsOfWorktree, "?", "?1", 1) + `)`
	for _, table := range []string{"provider_sessions", "chat_past_sessions"} {
		if _, err := s.conn.ExecContext(ctx, `UPDATE `+table+` SET snapshot_json=json_set(snapshot_json,'$.cwd',?3) WHERE `+here+` AND json_extract(snapshot_json,'$.cwd')=?2`, worktree, old, next); err != nil {
			return err
		}
		if _, err := s.conn.ExecContext(ctx, `UPDATE `+table+` SET snapshot_json=json_set(snapshot_json,'$.moved',json('true')) WHERE `+here+`
			AND json_extract(snapshot_json,'$.provider') IN ('opencode','pi') AND coalesce(json_extract(snapshot_json,'$.resumeCursor.threadId'),'')<>''`, worktree); err != nil {
			return err
		}
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT thread_id FROM provider_sessions WHERE `+here+` AND json_extract(snapshot_json,'$.provider')='grok'`, worktree)
	if err != nil {
		return err
	}
	ended, err := scanStrings(rows)
	if err != nil {
		return err
	}
	for _, thread := range ended {
		if err := s.dropChatSessionLocked(thread); err != nil {
			return err
		}
	}
	for _, statement := range []string{
		`UPDATE chat_past_sessions SET snapshot_json=json_set(snapshot_json,'$.diverged',json('true')) WHERE ` + here + ` AND json_extract(snapshot_json,'$.provider')='grok'`,
		`DELETE FROM terminal_agent_recovery WHERE worktree_id=?1 AND agent_kind IN ('grok','opencode','pi')`,
	} {
		if _, err := s.conn.ExecContext(ctx, statement, worktree); err != nil {
			return err
		}
	}
	_, err = s.conn.ExecContext(ctx, `UPDATE terminal_agent_recovery SET cwd=?3 WHERE worktree_id=?1 AND cwd=?2`, worktree, old, next)
	return err
}

// scanStrings reads and closes rows of one text column.
func scanStrings(rows *sql.Rows) ([]string, error) {
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
