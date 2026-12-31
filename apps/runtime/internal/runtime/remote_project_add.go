package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// Add imports the host's authoritative Project and selects the requested
// checkout, while retaining any existing desktop Project identity.
func (s *RemoteProjectBindings) Add(ctx context.Context, input c.RemoteProjectAddInput) (any, error) {
	return s.queue.Run("ssh-add:"+input.ConnectionProfileID, func() (any, error) {
		relay, err := s.hosts.Relay(ctx, input.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		label, err := s.hosts.Label(input.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		timeout := 180 * time.Second
		options := RemoteRPCOptions{ID: &input.OperationID, Timeout: &timeout}
		method := "project." + input.Source.Kind
		selectedPath := ""
		var remoteProjectID *string
		source := input.Source.Input
		if input.Source.Kind == "existing" {
			method = "project.add"
			add, err := c.ParseProjectAddInput(input.Source.Input)
			if err != nil {
				return nil, err
			}
			// A folder in a Project with others can be a Project by itself too. The host has a
			// Project of its own for each.
			if add.Except, err = s.storage.boundRemoteProjects(input.ConnectionProfileID, true); err != nil {
				return nil, err
			}
			params, err := json.Marshal(c.ProjectDirectoryInput{Path: add.Path, Except: add.Except})
			if err != nil {
				return nil, err
			}
			value, err := relay.Request(ctx, "project.directory.resolve", params, RemoteRPCOptions{})
			if err != nil {
				return nil, err
			}
			dir := value.(*c.RemoteProjectDirectory)
			selectedPath = dir.Path
			existing, err := s.storage.findRemoteProjectAtCheckout(input.ConnectionProfileID, selectedPath)
			if err != nil {
				return nil, err
			}
			if existing != nil {
				remoteProjectID = existing.RemoteProjectID
			} else if add.Mode == "detect" {
				remoteProjectID = dir.ProjectID
			}
			if source, err = json.Marshal(add); err != nil {
				return nil, err
			}
		}
		params := source
		if remoteProjectID != nil {
			method = "project.sync"
			params, _ = json.Marshal(map[string]string{"projectId": *remoteProjectID})
			// Refreshing a known checkout uses a separate RPC ID because a previous
			// attempt may have completed project.add before its response was lost.
			options.ID = nil
		}
		value, err := relay.Request(ctx, method, params, options)
		if err != nil {
			return nil, err
		}
		var remote *c.ProjectWithWorktrees
		switch result := value.(type) {
		case *c.ProjectAddResult:
			if result.Status != "added" {
				return result, nil
			}
			remote = result.Project
		case *c.ProjectWithWorktrees:
			remote = result
		}
		if remote == nil {
			return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH host returned an invalid Project.")
		}
		pathFlavor := "posix"
		if hello := relay.Hello(); hello != nil && hello.Platform == "win32" {
			pathFlavor = "win32"
		}
		selected := slices.IndexFunc(remote.Worktrees, func(w c.Worktree) bool { return w.Path == selectedPath })
		if remoteProjectID != nil && (selected < 0 || remote.Worktrees[selected].Availability != "available") {
			return nil, sshPromptError("WORKTREE_NOT_FOUND", "The requested checkout is no longer available on the SSH host.")
		}
		if selected < 0 {
			selected = slices.IndexFunc(remote.Worktrees, func(w c.Worktree) bool { return w.IsMainWorktree })
		}
		if selected < 0 {
			return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH Project has no Worktree to activate.")
		}
		worktree := remote.Worktrees[selected]
		binding := c.ProjectHostBinding{
			Host:     c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &input.ConnectionProfileID},
			RootPath: remote.Project.RootPath, VCS: remote.Project.VCS, State: "ready", PathFlavor: pathFlavor,
			Label: &label, RemoteProjectID: &remote.Project.ID,
		}
		project, err := s.storage.importRemoteProject(binding, *remote, worktree.Path)
		if err != nil {
			return nil, err
		}
		if s.refreshAgents != nil {
			s.refreshAgents(input.ConnectionProfileID)
		}
		return &c.ProjectAddResult{Status: "added", Project: project, WorktreeID: &worktree.ID}, nil
	})
}

// boundRemoteProjects lists the Projects of an SSH host that Projects here have a folder
// of. With shared it is only those whose Project here has other folders.
func (s *SQLiteStorage) boundRemoteProjects(profile string, shared bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT DISTINCT json_extract(b.snapshot_json,'$.remoteProjectId') AS remote FROM project_host_bindings b
		WHERE b.ssh_target_id=?1 AND remote IS NOT NULL
		AND (NOT ?2 OR EXISTS(SELECT 1 FROM project_host_bindings other WHERE other.project_id=b.project_id AND other.id!=b.id)) ORDER BY remote`, profile, shared)
	if err != nil {
		return nil, err
	}
	return scanStrings(rows)
}

// findRemoteProjectAtCheckout finds the Project's only folder that has a checkout at path
// on an SSH host, or nil.
func (s *SQLiteStorage) findRemoteProjectAtCheckout(profile, path string) (*c.ProjectHostBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.conn.QueryRowContext(context.Background(), `
		SELECT b.id FROM project_host_bindings b
		WHERE b.ssh_target_id=? AND (
			EXISTS (SELECT 1 FROM worktrees w WHERE w.binding_id=b.id AND w.path=? AND w.availability!='removed')
		) AND NOT EXISTS (SELECT 1 FROM project_host_bindings other WHERE other.project_id=b.project_id AND other.id!=b.id)
		ORDER BY EXISTS (SELECT 1 FROM worktrees w WHERE w.binding_id=b.id AND w.path=? AND w.availability NOT IN ('removed','detached')) DESC, b.id
		LIMIT 1`, profile, path, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.getProjectHostBindingLocked(id)
}

func (s *SQLiteStorage) importRemoteProject(binding c.ProjectHostBinding, remote c.ProjectWithWorktrees, selectedPath string) (result *c.ProjectWithWorktrees, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	err = s.transaction(func() error {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		binding.UpdatedAt = now
		err := s.conn.QueryRowContext(ctx, `SELECT id,project_id,json_extract(snapshot_json,'$.createdAt') FROM project_host_bindings b WHERE root_path=? AND ssh_target_id=?
			AND NOT EXISTS (SELECT 1 FROM project_host_bindings other WHERE other.project_id=b.project_id AND other.id!=b.id)`, binding.RootPath, *binding.Host.ConnectionProfileID).Scan(&binding.ID, &binding.ProjectID, &binding.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			binding.ID, binding.ProjectID, binding.CreatedAt = uuid.NewString(), uuid.NewString(), now
			icon, _ := json.Marshal(remote.Project.IconPreference)
			_, err = s.conn.ExecContext(ctx, `INSERT INTO projects(id,name,root_path,vcs,icon_preference_json,automatic_icon_json,created_at,updated_at) VALUES(?,?,?,?,?,NULL,?,?)`,
				binding.ProjectID, remote.Project.Name, binding.RootPath, binding.VCS, string(icon), now, now)
		}
		if err != nil {
			return err
		}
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
		// Adding a hidden checkout again revives it; the projection below sets its availability.
		if _, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET availability='unavailable' WHERE binding_id=? AND path=? AND availability='detached'`, saved.ID, selectedPath); err != nil {
			return err
		}
		result, err = s.mirrorRemoteProjectProjectionLocked(*saved, remote)
		return err
	})
	return result, err
}
