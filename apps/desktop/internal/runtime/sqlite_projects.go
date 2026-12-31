package runtime

import (
	"context"
	"database/sql"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ListProjects preserves original creation/rowid order and includes every local
// and SSH binding. Main-worktree identity comes from storage, never branch name.
// The hidden Project of Chats without one comes last.
func (s *SQLiteStorage) ListProjects() ([]c.ProjectWithWorktrees, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT id,name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at FROM projects WHERE removed_at IS NULL ORDER BY id=? ASC,created_at ASC,rowid ASC`, c.StandaloneProjectID)
	if err != nil {
		return nil, err
	}
	projects := []c.ProjectWithWorktrees{}
	for rows.Next() {
		var id, name, root, vcs, icon, created, updated string
		var automatic sql.NullString
		if err := rows.Scan(&id, &name, &root, &vcs, &icon, &automatic, &created, &updated); err != nil {
			_ = rows.Close()
			return nil, err
		}
		var automaticValue any
		if automatic.Valid && automatic.String != "" {
			automaticValue = json.RawMessage(automatic.String)
		}
		raw, err := json.Marshal(map[string]any{"id": id, "name": name, "rootPath": root, "vcs": vcs, "iconPreference": json.RawMessage(icon), "automaticIcon": automaticValue, "createdAt": created, "updatedAt": updated})
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		project, err := c.ParseProject(raw)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		projects = append(projects, c.ProjectWithWorktrees{Project: *project})
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	for i := range projects {
		worktrees, err := s.listProjectWorktreesLocked(projects[i].Project.ID)
		if err != nil {
			return nil, err
		}
		bindings, err := s.listProjectHostBindingsLocked(projects[i].Project.ID)
		if err != nil {
			return nil, err
		}
		projects[i].Worktrees = worktrees
		projects[i].HostBindings = &bindings
	}
	return projects, nil
}

// listProjectWorktreesLocked lists a Project's Worktrees, the main checkouts first and
// of those the one new Chats start in.
func (s *SQLiteStorage) listProjectWorktreesLocked(projectID string) ([]c.Worktree, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT id,project_id,binding_id,path,branch,head,is_main_worktree,`+presentedAvailability+`,`+presentedName+`,owner_worktree_id FROM worktrees WHERE project_id=? ORDER BY is_main_worktree DESC,
		CASE WHEN is_main_worktree THEN (SELECT position FROM project_host_bindings b WHERE b.id=worktrees.binding_id) END,path`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	worktrees := []c.Worktree{}
	for rows.Next() {
		var id, project, path, availability string
		var binding, branch, head, display, owner any
		var main int
		if err := rows.Scan(&id, &project, &binding, &path, &branch, &head, &main, &availability, &display, &owner); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(map[string]any{"id": id, "projectId": project, "bindingId": binding, "path": path, "branch": branch, "head": head, "isMainWorktree": main == 1, "availability": availability, "displayName": display, "ownerWorktreeId": owner})
		if err != nil {
			return nil, err
		}
		worktree, err := c.ParseWorktree(raw)
		if err != nil {
			return nil, err
		}
		worktrees = append(worktrees, *worktree)
	}
	return worktrees, rows.Err()
}
func (s *SQLiteStorage) listProjectHostBindingsLocked(projectID string) ([]c.ProjectHostBinding, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM project_host_bindings WHERE project_id=? ORDER BY position, rowid`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	bindings := []c.ProjectHostBinding{}
	for rows.Next() {
		var snapshot string
		if err := rows.Scan(&snapshot); err != nil {
			return nil, err
		}
		binding, err := c.ParseProjectHostBinding([]byte(snapshot))
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, *binding)
	}
	return bindings, rows.Err()
}
