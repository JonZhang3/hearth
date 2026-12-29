package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"runtime"
	"time"
)

// FindLocalProjectByPath finds a Project in the Sidebar that has the folder at path,
// alone or among others.
func (s *SQLiteStorage) FindLocalProjectByPath(path string) (*c.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT p.id FROM projects p JOIN project_host_bindings b ON b.project_id=p.id WHERE b.host_key='local' AND b.root_path=? AND p.removed_at IS NULL`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getProjectLocked(id)
}

// projectOfFolders finds the Project that has the folders at roots on this computer and
// no other, one in the Sidebar before a removed one. It is empty if there is none. The
// Projects in except do not count.
func (s *SQLiteStorage) projectOfFolders(roots, except []string) (id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.conn.QueryRowContext(context.Background(), `SELECT p.id FROM projects p JOIN project_host_bindings b ON b.project_id=p.id
		WHERE p.id<>?1 AND p.id NOT IN (SELECT value FROM json_each(?2)) GROUP BY p.id
		HAVING count(*)=json_array_length(?3) AND count(*)=sum(b.host_key='local' AND b.root_path IN (SELECT value FROM json_each(?3)))
		ORDER BY p.removed_at IS NOT NULL, p.rowid LIMIT 1`, c.StandaloneProjectID, jsonStrings(except), jsonStrings(roots)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// projectOfHiddenCheckout finds the Project in the Sidebar that hides its checkout at
// path. It is empty if there is none. The Projects in except do not count.
func (s *SQLiteStorage) projectOfHiddenCheckout(path string, except []string) (id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.conn.QueryRowContext(context.Background(), `SELECT p.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id JOIN projects p ON p.id=w.project_id
		WHERE b.host_key='local' AND w.path=? AND w.availability='detached' AND p.removed_at IS NULL AND p.id NOT IN (SELECT value FROM json_each(?)) ORDER BY p.rowid LIMIT 1`, path, jsonStrings(except)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// jsonStrings is a list of texts as a statement takes it for json_each.
func jsonStrings(values []string) string {
	raw, _ := json.Marshal(append([]string{}, values...))
	return string(raw)
}

// restoreProject shows a removed Project in the Sidebar again, so its Worktrees
// keep their identities and its Chats return with it.
func (s *SQLiteStorage) restoreProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		result, err := s.conn.ExecContext(context.Background(), `UPDATE projects SET removed_at=NULL WHERE id=? AND removed_at IS NOT NULL`, id)
		if err != nil {
			return err
		}
		if restored, err := result.RowsAffected(); err != nil || restored == 0 {
			return err
		}
		_, err = s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO sidebar_project_order(id, position) VALUES (?, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_project_order))`, id)
		return err
	})
}

// SaveLocalProjectMetadata preserves user-owned presentation on repository
// refresh, and commits the matching local binding in the same transaction.
func (s *SQLiteStorage) SaveLocalProjectMetadata(value c.Project, existing bool) error {
	return s.saveLocalProject(value, existing, nil, nil)
}

// SaveLocalProject is SaveLocalProjectMetadata together with the Project's
// Worktrees as Git lists them: either both are saved or neither, so a Project
// never stays behind without its Worktrees.
func (s *SQLiteStorage) SaveLocalProject(value c.Project, existing bool, worktrees []c.Worktree) error {
	return s.saveLocalFolder(value, existing, nil, worktrees)
}

// saveLocalFolder is SaveLocalProject for the folder of the Project named, or
// for its first one. The value's path and version control are the folder's.
func (s *SQLiteStorage) saveLocalFolder(value c.Project, existing bool, folder *c.ProjectHostBinding, worktrees []c.Worktree) error {
	return s.saveLocalProject(value, existing, folder, func(folder *c.ProjectHostBinding) error {
		return s.syncLocalWorktreesLocked(folder, worktrees)
	})
}

// saveLocalProject runs then, if there is one, in the same transaction.
func (s *SQLiteStorage) saveLocalProject(value c.Project, existing bool, folder *c.ProjectHostBinding, then func(*c.ProjectHostBinding) error) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	parsed, err := c.ParseProject(raw)
	if err != nil {
		return err
	}
	value = *parsed
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		// A Project shows the path and version control of its first folder.
		first, err := s.getLocalProjectBindingLocked(value.ID)
		if err != nil {
			return err
		}
		if folder == nil {
			folder = first
		}
		if existing {
			current, err := s.getProjectLocked(value.ID)
			if err != nil {
				return err
			}
			if current == nil {
				return sshPromptError("PROJECT_NOT_FOUND", "The Project does not exist.")
			}
			if first == nil || folder.ID == first.ID {
				if _, err = s.conn.ExecContext(context.Background(), `UPDATE projects SET root_path=?,vcs=?,updated_at=? WHERE id=?`, value.RootPath, value.VCS, value.UpdatedAt, value.ID); err != nil {
					return err
				}
			}
		} else {
			icon, _ := json.Marshal(value.IconPreference)
			_, err := s.conn.ExecContext(context.Background(), `INSERT INTO projects(id,name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at) VALUES(?,?,?,?,?,NULL,?,?)`, value.ID, value.Name, value.RootPath, value.VCS, string(icon), value.CreatedAt, value.UpdatedAt)
			if err != nil {
				return err
			}
		}
		binding := newLocalFolder("local:"+value.ID, value)
		if folder != nil {
			binding.ID, binding.CreatedAt, binding.WorkRootPath = folder.ID, folder.CreatedAt, folder.WorkRootPath
		}
		if _, err = s.saveProjectHostBindingLocked(binding); err != nil || then == nil {
			return err
		}
		return then(&binding)
	})
}

// newLocalFolder is the binding of a Project's folder on this computer. The
// value's path and version control are the folder's.
func newLocalFolder(id string, value c.Project) c.ProjectHostBinding {
	binding := c.ProjectHostBinding{ID: id, ProjectID: value.ID, Host: c.ExecutionHost{Kind: "local"}, RootPath: value.RootPath, VCS: value.VCS, State: "ready", PathFlavor: "posix", CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
	if runtime.GOOS == "windows" {
		binding.PathFlavor = "win32"
	}
	return binding
}

// FindLocalWorktreeByPath finds the Worktree at path of a Project that is not in
// except. A Chat's own folder, or the home directory, is no Project and may still be
// added as one.
func (s *SQLiteStorage) FindLocalWorktreeByPath(path string, except ...string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id WHERE b.host_key='local' AND w.path=? AND w.availability!='removed' AND w.project_id!=? AND w.project_id NOT IN (SELECT value FROM json_each(?))`, path, c.StandaloneProjectID, jsonStrings(except)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getWorktreeLocked(id)
}

// localWorktreeOwner is the Worktree at path in the named Project, or else in
// another one the Sidebar still shows. Removed Projects claim nothing.
func (s *SQLiteStorage) localWorktreeOwner(project, path string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT w.id FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id JOIN projects p ON p.id=w.project_id
		WHERE b.host_key='local' AND w.path=?1 AND w.availability!='removed' AND w.project_id!=?3 AND (w.project_id=?2 OR p.removed_at IS NULL AND w.availability!='detached')
		ORDER BY w.project_id=?2 DESC LIMIT 1`, path, project, c.StandaloneProjectID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getWorktreeLocked(id)
}

// IsLocalWorktreeDetached reports whether the user hid the Project's checkout
// at path from the Sidebar while it stayed on disk.
func (s *SQLiteStorage) IsLocalWorktreeDetached(project, path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found int
	err := s.conn.QueryRowContext(context.Background(), `SELECT 1 FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id
		WHERE b.host_key='local' AND w.project_id=? AND w.path=? AND w.availability='detached'`, project, path).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ownsWorktreeRoot tells whether another Project in the Sidebar makes its Worktrees in
// the directory name of the work root.
func (s *SQLiteStorage) ownsWorktreeRoot(project, name string) (owned bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM projects WHERE work_root_name=? COLLATE NOCASE AND id<>? AND removed_at IS NULL)`, name, project).Scan(&owned)
	return owned, err
}

// ReviveLocalWorktree shows a hidden checkout of the Project again under its own identity, so
// the Chats that ran there run again. The next discovery sets its availability.
func (s *SQLiteStorage) ReviveLocalWorktree(project, path string) error {
	return s.settleDetachedLocalWorktree(project, path, "unavailable")
}

// RetireLocalWorktree ends a hidden checkout's identity before a new one is
// created at its path: the old one is gone, and its Chats stay read-only.
func (s *SQLiteStorage) RetireLocalWorktree(path string) error {
	return s.settleDetachedLocalWorktree("", path, "removed")
}

// settleDetachedLocalWorktree changes the hidden checkout at path of one Project, or of
// any if project is empty.
func (s *SQLiteStorage) settleDetachedLocalWorktree(project, path, availability string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// All repositories of a Worktree were hidden together.
	_, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability=? WHERE availability='detached' AND coalesce(owner_worktree_id,id) IN (
		SELECT coalesce(w.owner_worktree_id,w.id) FROM worktrees w JOIN project_host_bindings b ON b.id=w.binding_id
		WHERE w.path=? AND ? IN ('',w.project_id) AND w.availability='detached' AND b.host_key='local')`, availability, path, project)
	return err
}

// SyncLocalWorktrees records the Worktrees of a Project's first folder. It
// retains missing rows and all existing display names/IDs.
// A Git refresh must not delete recoverable sessions or rename a user's worktree.
func (s *SQLiteStorage) SyncLocalWorktrees(project string, values []c.Worktree) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		binding, err := s.getLocalProjectBindingLocked(project)
		if err != nil {
			return err
		}
		if binding == nil {
			return sshPromptError("PROJECT_HOST_NOT_FOUND", "The Project host binding does not exist.")
		}
		return s.syncLocalWorktreesLocked(binding, values)
	})
}

// syncLocalWorktreesLocked runs inside the caller's transaction.
func (s *SQLiteStorage) syncLocalWorktreesLocked(binding *c.ProjectHostBinding, values []c.Worktree) error {
	project := binding.ProjectID
	for _, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err = c.ParseWorktree(raw); err != nil {
			return err
		}
		if value.ProjectID != project || value.BindingID != nil && *value.BindingID != binding.ID {
			return sshPromptError("WORKTREE_HOST_MISMATCH", "Worktree does not belong to this Project host.")
		}
	}
	if _, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET availability='unavailable' WHERE binding_id=? AND availability NOT IN ('removed','detached')`, binding.ID); err != nil {
		return err
	}
	for _, v := range values {
		var display any
		if v.DisplayName != nil {
			display = *v.DisplayName
		}
		_, err := s.conn.ExecContext(context.Background(), `INSERT INTO worktrees(id,project_id,binding_id,path,branch,head,is_main_worktree,availability,display_name) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(binding_id,path) WHERE availability!='removed' DO UPDATE SET branch=excluded.branch,head=excluded.head,is_main_worktree=excluded.is_main_worktree,availability=CASE worktrees.availability WHEN 'detached' THEN 'detached' ELSE excluded.availability END`, v.ID, project, binding.ID, v.Path, v.Branch, v.Head, v.IsMainWorktree, v.Availability, display)
		if err != nil {
			return err
		}
	}
	return nil
}

// UpdateProjectPresentation changes labels and icon preference, never paths,
// worktree identities, automatic icon snapshots or resource ownership.
func (s *SQLiteStorage) UpdateProjectPresentation(input c.ProjectUpdateInput) (*c.ProjectWithWorktrees, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProjectUpdateInput(raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	project, err := s.getProjectLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	if project == nil || project.ID == c.StandaloneProjectID {
		return nil, sshPromptError("PROJECT_NOT_FOUND", "Project "+value.ProjectID+" does not exist.")
	}
	icon := project.IconPreference
	if value.IconPreference != nil {
		icon = *value.IconPreference
	}
	encoded, _ := json.Marshal(icon)
	if _, err = s.conn.ExecContext(context.Background(), `UPDATE projects SET name=?,icon_preference_json=?,updated_at=? WHERE id=?`, value.Name, string(encoded), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), value.ProjectID); err != nil {
		return nil, err
	}
	project, err = s.getProjectLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	worktrees, err := s.listProjectWorktreesLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	bindings, err := s.listProjectHostBindingsLocked(value.ProjectID)
	if err != nil {
		return nil, err
	}
	return &c.ProjectWithWorktrees{Project: *project, Worktrees: worktrees, HostBindings: &bindings}, nil
}
