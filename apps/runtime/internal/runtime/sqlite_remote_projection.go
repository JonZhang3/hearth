package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// MirrorRemoteWorktree keeps the remote Worktree ID and all its facts while
// substituting the desktop Project/binding owner, as in RemoteWorktrees.
func MirrorRemoteWorktree(binding c.ProjectHostBinding, value c.Worktree) (*c.Worktree, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	worktree, err := c.ParseWorktree(raw)
	if err != nil {
		return nil, err
	}
	worktree.ProjectID = binding.ProjectID
	worktree.BindingID = &binding.ID
	raw, err = json.Marshal(worktree)
	if err != nil {
		return nil, err
	}
	return c.ParseWorktree(raw)
}

// MirrorRemoteProjectProjection is the transactional storage portion of
// RemoteWorktrees.mirrorProject. The router separately owns navigation/script
// refreshes; this method never substitutes local filesystem discovery for SSH.
func (s *SQLiteStorage) MirrorRemoteProjectProjection(binding c.ProjectHostBinding, remote c.ProjectWithWorktrees) (result *c.ProjectWithWorktrees, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mirrorRemoteProjectProjectionLocked(binding, remote)
}
func (s *SQLiteStorage) mirrorRemoteProjectProjectionLocked(binding c.ProjectHostBinding, remote c.ProjectWithWorktrees) (result *c.ProjectWithWorktrees, err error) {
	ctx := context.Background()
	if _, err = s.conn.ExecContext(ctx, `SAVEPOINT project_host_projection`); err != nil {
		return nil, err
	}
	released := false
	defer func() {
		if err != nil && !released {
			if _, rollbackErr := s.conn.ExecContext(ctx, `ROLLBACK TO project_host_projection`); rollbackErr != nil {
				err = rollbackErr
				return
			}
			if _, releaseErr := s.conn.ExecContext(ctx, `RELEASE project_host_projection`); releaseErr != nil {
				err = releaseErr
			}
		}
	}()
	if binding.RootPath != remote.Project.RootPath || binding.VCS != remote.Project.VCS {
		binding.RootPath = remote.Project.RootPath
		binding.VCS = remote.Project.VCS
		binding.UpdatedAt = remote.Project.UpdatedAt
		updated, saveErr := s.saveProjectHostBindingLocked(binding)
		if saveErr != nil {
			return nil, saveErr
		}
		binding = *updated
	}
	local, err := s.getLocalProjectBindingLocked(binding.ProjectID)
	if err != nil {
		return nil, err
	}
	bindings, err := s.listProjectHostBindingsLocked(binding.ProjectID)
	if err != nil {
		return nil, err
	}
	if local == nil && len(bindings) > 0 && bindings[0].ID == binding.ID {
		project, getErr := s.getProjectLocked(binding.ProjectID)
		if getErr != nil {
			return nil, getErr
		}
		if project == nil {
			return nil, sshPromptError("PROJECT_NOT_FOUND", "Project "+binding.ProjectID+" does not exist.")
		}
		project.RootPath = remote.Project.RootPath
		project.VCS = remote.Project.VCS
		project.UpdatedAt = remote.Project.UpdatedAt
		raw, marshalErr := json.Marshal(project)
		if marshalErr != nil {
			return nil, marshalErr
		}
		project, err = c.ParseProject(raw)
		if err != nil {
			return nil, err
		}
		if _, err = s.conn.ExecContext(ctx, `UPDATE projects SET root_path=?,vcs=?,updated_at=? WHERE id=?`, project.RootPath, project.VCS, project.UpdatedAt, project.ID); err != nil {
			return nil, err
		}
	}
	worktrees := []c.Worktree{}
	for _, value := range remote.Worktrees {
		var hidden int
		readErr := s.conn.QueryRowContext(ctx, `SELECT 1 FROM worktrees WHERE binding_id=? AND path=? AND availability='detached'`, binding.ID, value.Path).Scan(&hidden)
		if readErr == nil {
			continue
		}
		if !errors.Is(readErr, sql.ErrNoRows) {
			return nil, readErr
		}
		worktree, mirrorErr := MirrorRemoteWorktree(binding, value)
		if mirrorErr != nil {
			return nil, mirrorErr
		}
		worktrees = append(worktrees, *worktree)
	}
	if err = s.syncWorktreesLocked(binding.ProjectID, worktrees, &binding.ID); err != nil {
		return nil, err
	}
	if _, err = s.conn.ExecContext(ctx, `RELEASE project_host_projection`); err != nil {
		return nil, err
	}
	released = true
	// Read the committed projection after releasing the savepoint, matching the
	// original listProjects lookup. A read failure must not roll back a released scope.
	project, readErr := s.getProjectLocked(binding.ProjectID)
	if readErr != nil {
		return nil, readErr
	}
	if project == nil {
		return nil, nil
	}
	worktrees, readErr = s.listProjectWorktreesLocked(binding.ProjectID)
	if readErr != nil {
		return nil, readErr
	}
	bindings, readErr = s.listProjectHostBindingsLocked(binding.ProjectID)
	if readErr != nil {
		return nil, readErr
	}
	return &c.ProjectWithWorktrees{Project: *project, Worktrees: worktrees, HostBindings: &bindings}, nil
}
func (s *SQLiteStorage) GetProject(id string) (*c.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getProjectLocked(id)
}
func (s *SQLiteStorage) getProjectLocked(id string) (*c.Project, error) {
	var name, root, vcs, icon, created, updated string
	var automatic sql.NullString
	err := s.conn.QueryRowContext(context.Background(), `SELECT name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at FROM projects WHERE id=? AND removed_at IS NULL`, id).Scan(&name, &root, &vcs, &icon, &automatic, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var automaticValue any
	if automatic.Valid && automatic.String != "" {
		automaticValue = json.RawMessage(automatic.String)
	}
	raw, err := json.Marshal(map[string]any{"id": id, "name": name, "rootPath": root, "vcs": vcs, "iconPreference": json.RawMessage(icon), "automaticIcon": automaticValue, "createdAt": created, "updatedAt": updated})
	if err != nil {
		return nil, err
	}
	return c.ParseProject(raw)
}

// BindRemoteProjectProjection commits binding identity and Worktree ownership
// together; a projection failure must never leave a half-bound SSH repository.
func (s *SQLiteStorage) BindRemoteProjectProjection(binding c.ProjectHostBinding, remote c.ProjectWithWorktrees) (result *c.ProjectWithWorktrees, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.transaction(func() error {
		for _, worktree := range remote.Worktrees {
			current, err := s.getWorktreeLocked(worktree.ID)
			if err != nil {
				return err
			}
			if current != nil && (current.BindingID == nil || *current.BindingID != binding.ID) {
				return sshPromptError("PROJECT_HOST_DUPLICATE", "This repository is already bound through another SSH profile.")
			}
		}
		saved, err := s.saveProjectHostBindingLocked(binding)
		if err != nil {
			return err
		}
		if err := s.settleFirstFolderLocked(context.Background(), binding.ProjectID); err != nil {
			return err
		}
		result, err = s.mirrorRemoteProjectProjectionLocked(*saved, remote)
		return err
	})
	return result, err
}

// DetachProjectHostProjection drops only the desktop's binding and its mirrored
// metadata in one transaction. It never deletes the remote checkout or worktrees.
func (s *SQLiteStorage) DetachProjectHostProjection(bindingID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		binding, err := s.getProjectHostBindingLocked(bindingID)
		if err != nil {
			return err
		}
		if binding == nil {
			return sshPromptError("PROJECT_HOST_NOT_FOUND", "The SSH Project binding is unavailable.")
		}
		if binding.Host.Kind != "ssh" {
			return sshPromptError("PROJECT_HOST_INVALID", "Only SSH bindings can be unbound.")
		}
		if _, err := s.conn.ExecContext(context.Background(), "DELETE FROM worktrees WHERE binding_id=?", bindingID); err != nil {
			return err
		}
		if _, err = s.conn.ExecContext(context.Background(), "DELETE FROM project_host_bindings WHERE id=?", bindingID); err != nil {
			return err
		}
		return s.settleFirstFolderLocked(context.Background(), binding.ProjectID)
	})
}
