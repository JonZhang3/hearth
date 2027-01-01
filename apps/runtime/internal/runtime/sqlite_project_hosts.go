package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

func executionHostKey(host c.ExecutionHost) string {
	if host.Kind == "ssh" && host.ConnectionProfileID != nil {
		return "ssh:" + *host.ConnectionProfileID
	}
	return host.Kind
}

func (s *SQLiteStorage) saveProjectHostBindingLocked(binding c.ProjectHostBinding) (*c.ProjectHostBinding, error) {
	raw, err := json.Marshal(binding)
	if err != nil {
		return nil, err
	}
	value, err := c.ParseProjectHostBinding(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(value)
	if err != nil {
		return nil, err
	}
	current, err := s.getProjectHostBindingLocked(value.ID)
	if err != nil {
		return nil, err
	}
	if current != nil && (current.ProjectID != value.ProjectID || executionHostKey(current.Host) != executionHostKey(value.Host)) {
		return nil, sshPromptError("PROJECT_HOST_MISMATCH", "Project host identity cannot be replaced.")
	}
	var sshTarget any
	if value.Host.Kind == "ssh" {
		sshTarget = *value.Host.ConnectionProfileID
	}
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO project_host_bindings(id, project_id, host_key, ssh_target_id, root_path, snapshot_json) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET root_path=excluded.root_path, snapshot_json=excluded.snapshot_json`, value.ID, value.ProjectID, executionHostKey(value.Host), sshTarget, value.RootPath, string(raw))
	if err != nil {
		return nil, err
	}
	return value, nil
}
func (s *SQLiteStorage) GetProjectHostBinding(id string) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getProjectHostBindingLocked(id)
}
func (s *SQLiteStorage) getProjectHostBindingLocked(id string) (*c.ProjectHostBinding, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM project_host_bindings WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c.ParseProjectHostBinding([]byte(raw))
}
func (s *SQLiteStorage) ListProjectHostBindings(projectID string) ([]c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listProjectHostBindingsLocked(projectID)
}

// GetLocalProjectBinding is the folder on this computer that new Chats of a
// Project start in: the first of its local folders, or nil.
func (s *SQLiteStorage) GetLocalProjectBinding(projectID string) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getLocalProjectBindingLocked(projectID)
}
func (s *SQLiteStorage) getLocalProjectBindingLocked(projectID string) (*c.ProjectHostBinding, error) {
	bindings, err := s.listProjectHostBindingsLocked(projectID)
	if err != nil {
		return nil, err
	}
	for _, binding := range bindings {
		if binding.Host.Kind == "local" {
			return &binding, nil
		}
	}
	return nil, nil
}

func (s *SQLiteStorage) GetWorktree(id string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getWorktreeLocked(id)
}
func (s *SQLiteStorage) getWorktreeLocked(id string) (*c.Worktree, error) {
	var project, path, availability string
	var binding, branch, head, display, owner any
	var main int
	err := s.conn.QueryRowContext(context.Background(), `SELECT project_id,binding_id,path,branch,head,is_main_worktree,`+presentedAvailability+`,`+presentedName+`,owner_worktree_id FROM worktrees WHERE id=?`, id).Scan(&project, &binding, &path, &branch, &head, &main, &availability, &display, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(map[string]any{"id": id, "projectId": project, "bindingId": binding, "path": path, "branch": branch, "head": head, "isMainWorktree": main == 1, "availability": availability, "displayName": display, "ownerWorktreeId": owner})
	if err != nil {
		return nil, err
	}
	return c.ParseWorktree(raw)
}

// ResolveWorktreeBinding keeps the original synchronous read boundary under
// one storage lock. An explicit missing/mismatched binding never falls back.
func (s *SQLiteStorage) ResolveWorktreeBinding(id string) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveWorktreeBindingLocked(id)
}

func (s *SQLiteStorage) resolveWorktreeBindingLocked(id string) (*c.ProjectHostBinding, error) {
	worktree, err := s.getWorktreeLocked(id)
	if err != nil {
		return nil, err
	}
	if worktree == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	var binding *c.ProjectHostBinding
	if worktree.BindingID != nil && *worktree.BindingID != "" {
		binding, err = s.getProjectHostBindingLocked(*worktree.BindingID)
	} else {
		binding, err = s.getLocalProjectBindingLocked(worktree.ProjectID)
	}
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.ProjectID != worktree.ProjectID {
		return nil, sshPromptError("WORKTREE_HOST_UNRESOLVED", "The Worktree execution host cannot be resolved.")
	}
	return binding, nil
}

// UpdateWorktreeDisplayName changes application metadata only, retaining the
// branch, directory, Worktree identity and all session ownership.
func (s *SQLiteStorage) UpdateWorktreeDisplayName(id, name string) (*c.Worktree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.conn.ExecContext(context.Background(), `UPDATE worktrees SET display_name=? WHERE id=?`, name, id)
	if err != nil {
		return nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "Worktree "+id+" does not exist.")
	}
	return s.getWorktreeLocked(id)
}

// presentedAvailability reads a Worktree's availability as Hearth presents it, in a
// statement that reads from worktrees without an alias. A checkout the user hid from the
// Sidebar is detached only in storage, so adding it again revives it; everywhere else it is
// removed.
//
// So is a checkout on this computer that is gone and has nothing of the user's: no Chat, no
// unsaved file and no other repository's checkout beside it. Storage keeps it, since its
// disk may only be unmounted: it returns as it was. While the Project's own folder is
// missing too, all its checkouts stay, as the folder can be linked again.
const presentedAvailability = `CASE WHEN availability='detached' THEN 'removed'
	WHEN availability='unavailable' AND is_main_worktree=0
		AND EXISTS(SELECT 1 FROM project_host_bindings b JOIN worktrees main ON main.binding_id=b.id
			WHERE b.id=worktrees.binding_id AND b.host_key='local' AND main.is_main_worktree=1 AND main.availability='available')
		AND NOT EXISTS(SELECT 1 FROM chats WHERE chats.worktree_id=worktrees.id)
		AND NOT EXISTS(SELECT 1 FROM chat_threads WHERE chat_threads.worktree_id=worktrees.id)
		AND NOT EXISTS(SELECT 1 FROM worktree_file_tabs f WHERE f.worktree_id=worktrees.id
			AND CASE WHEN json_valid(f.snapshot_json) THEN json_extract(f.snapshot_json,'$.dirtyDraftContent') IS NOT NULL ELSE 1 END)
		AND NOT EXISTS(SELECT 1 FROM worktrees beside WHERE beside.owner_worktree_id=worktrees.id AND beside.id!=worktrees.id AND beside.availability='available')
	THEN 'removed' ELSE availability END`

// presentedName reads a Worktree's own name. The main checkout is the Project's folder
// itself, so it goes by its directory. Names that older versions or SSH hosts gave one
// stay in storage and are not shown.
const presentedName = `CASE WHEN is_main_worktree THEN NULL ELSE display_name END`
