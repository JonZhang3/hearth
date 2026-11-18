package runtime

import (
	"context"
	"database/sql"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ListProjects preserves original creation/rowid order and includes every local
// and SSH binding. Main-worktree identity comes from storage, never branch name.
func (s *SQLiteStorage) ListProjects() ([]c.ProjectWithWorkspaces, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT id,name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at FROM projects ORDER BY created_at ASC,rowid ASC`)
	if err != nil {
		return nil, err
	}
	projects := []c.ProjectWithWorkspaces{}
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
		projects = append(projects, c.ProjectWithWorkspaces{Project: *project})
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
		workspaces, err := s.listProjectWorkspacesLocked(projects[i].Project.ID)
		if err != nil {
			return nil, err
		}
		bindings, err := s.listProjectHostBindingsLocked(projects[i].Project.ID)
		if err != nil {
			return nil, err
		}
		projects[i].Workspaces = workspaces
		projects[i].HostBindings = &bindings
	}
	return projects, nil
}
func (s *SQLiteStorage) listProjectWorkspacesLocked(projectID string) ([]c.Workspace, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT id,project_id,binding_id,path,branch,head,is_main_worktree,availability,display_name FROM workspaces WHERE project_id=? ORDER BY is_main_worktree DESC,path`, projectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	workspaces := []c.Workspace{}
	for rows.Next() {
		var id, project, path, availability string
		var binding, branch, head, display any
		var main int
		if err := rows.Scan(&id, &project, &binding, &path, &branch, &head, &main, &availability, &display); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(map[string]any{"id": id, "projectId": project, "bindingId": binding, "path": path, "branch": branch, "head": head, "isMainWorktree": main == 1, "availability": availability, "displayName": display})
		if err != nil {
			return nil, err
		}
		workspace, err := c.ParseWorkspace(raw)
		if err != nil {
			return nil, err
		}
		workspaces = append(workspaces, *workspace)
	}
	return workspaces, rows.Err()
}
func (s *SQLiteStorage) listProjectHostBindingsLocked(projectID string) ([]c.ProjectHostBinding, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM project_host_bindings WHERE project_id=? ORDER BY rowid`, projectID)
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
