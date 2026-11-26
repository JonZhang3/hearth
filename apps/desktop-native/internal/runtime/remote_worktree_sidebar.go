package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *RemoteProjectBindings) worktreeSidebarRelay(ctx context.Context, binding *c.ProjectHostBinding) (*RemoteRPCClient, error) {
	if binding == nil || binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil || binding.RemoteProjectID == nil {
		return nil, sshPromptError("PROJECT_HOST_INVALID", "The SSH Worktree binding is unavailable.")
	}
	return s.hosts.Relay(ctx, *binding.Host.ConnectionProfileID)
}

func (s *RemoteProjectBindings) HandleWorktreeCreation(ctx context.Context, request c.Request, local *ProjectAdder) (any, error) {
	var target c.WorktreeReferenceInput
	if err := json.Unmarshal(request.Params, &target); err != nil {
		return nil, err
	}
	if target.BindingID == "" {
		return local.HandleWorktreeCreation(ctx, request, s.queue)
	}
	binding, err := s.storage.GetProjectHostBinding(target.BindingID)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.ProjectID != target.ProjectID {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected host does not own this Project.")
	}
	if binding.Host.Kind == "local" {
		return local.HandleWorktreeCreation(ctx, request, s.queue)
	}
	remoteCall := func() (any, error) {
		current, err := s.storage.GetProjectHostBinding(binding.ID)
		if err != nil {
			return nil, err
		}
		relay, err := s.worktreeSidebarRelay(ctx, current)
		if err != nil {
			return nil, err
		}
		var translated map[string]json.RawMessage
		if err = json.Unmarshal(request.Params, &translated); err != nil {
			return nil, err
		}
		translated["projectId"], _ = json.Marshal(*current.RemoteProjectID)
		delete(translated, "bindingId")
		params, _ := json.Marshal(translated)
		timeout := 120 * time.Second
		options := RemoteRPCOptions{Timeout: &timeout, PluginPolicy: request.PluginPolicy}
		if request.Method == "worktree.create" {
			var operation string
			if raw := translated["operationId"]; len(raw) > 0 {
				_ = json.Unmarshal(raw, &operation)
			}
			if operation != "" {
				options.ID = &operation
			}
		}
		value, err := relay.Request(ctx, request.Method, params, options)
		if err != nil {
			return nil, err
		}
		if request.Method != "worktree.create" {
			return value, nil
		}
		result := value.(*c.WorktreeCreateResult)
		if result.Project.Project.ID != *current.RemoteProjectID {
			return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Project.")
		}
		if err := s.storage.RestoreRemoteWorktree(current.ID, result.Worktree.Path); err != nil {
			return nil, err
		}
		project, err := s.storage.MirrorRemoteProjectProjection(*current, result.Project)
		if err != nil {
			return nil, err
		}
		worktree, err := MirrorRemoteWorktree(*current, result.Worktree)
		if err != nil {
			return nil, err
		}
		return &c.WorktreeCreateResult{Project: *project, Worktree: *worktree, Warning: result.Warning}, nil
	}
	if request.Method == "worktree.create" {
		return s.queue.Run(target.ProjectID, remoteCall)
	}
	return remoteCall()
}

func (s *RemoteProjectBindings) HandleWorktreeDetach(ctx context.Context, id string, commit bool) (any, error) {
	w, err := s.storage.GetWorktree(id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	return s.queue.Run(w.ProjectID, func() (any, error) {
		binding, err := s.storage.ResolveWorktreeBinding(id)
		if err != nil {
			return nil, err
		}
		relay, err := s.worktreeSidebarRelay(ctx, binding)
		if err != nil {
			return nil, err
		}
		params, _ := json.Marshal(c.WorktreeRemoveInput{WorktreeID: id})
		result, err := relay.Request(ctx, "worktree.detach.inspect", params, RemoteRPCOptions{})
		if err != nil {
			return nil, err
		}
		inspection := result.(*c.WorktreeRemoveInspection)
		if err := appendLocalWorktreeBlockers(ctx, inspection, s.sessions, s.resources); err != nil {
			return nil, err
		}
		if !commit {
			return inspection, nil
		}
		if len(inspection.Blockers) > 0 {
			return nil, sshPromptError("PROJECT_HOST_REMOVE_BLOCKED", "Resolve the Worktree state before detaching.")
		}
		ids := []string{id}
		if err := s.resources.CloseWorktreeFiles(ctx, ids); err != nil {
			return nil, err
		}
		if err := s.storage.detachSidebarWorktree(ctx, id, binding.ID, w.Path); err != nil {
			return nil, err
		}
		if err := s.sessions.ForgetWorktrees(ids, nil); err != nil {
			return nil, err
		}
		s.resources.ForgetNavigation(ids)
		if s.forgetAgents != nil {
			s.forgetAgents(ids)
		}
		projects, err := s.storage.ListProjects()
		return &c.WorktreeRemoveResult{Projects: projects}, err
	})
}

func (s *SQLiteStorage) detachSidebarWorktree(ctx context.Context, id, binding, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, `INSERT OR IGNORE INTO detached_remote_worktrees(binding_id,path) VALUES(?,?)`, binding, path); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `UPDATE worktrees SET availability='removed' WHERE id=? AND binding_id=?`, id, binding)
		return err
	})
}

func (p *ProjectAdder) InspectWorktreeDetach(ctx context.Context, id string, sessions *SessionSnapshotStore, resources *WorktreeResources) (*c.WorktreeRemoveInspection, error) {
	w, err := p.storage.GetWorktree(id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKTREE_NOT_FOUND", "The Worktree does not exist.")
	}
	if err := AssertLocalWorktree(p.storage, id); err != nil {
		return nil, err
	}
	in := &c.WorktreeRemoveInspection{WorktreeID: id, Path: w.Path, Branch: w.Branch, MergeStatus: "unknown", Blockers: []string{}}
	return in, appendLocalWorktreeBlockers(ctx, in, sessions, resources)
}

func appendLocalWorktreeBlockers(ctx context.Context, in *c.WorktreeRemoveInspection, sessions *SessionSnapshotStore, resources *WorktreeResources) error {
	blockers, err := resources.Blockers(ctx, []string{in.WorktreeID})
	if err != nil {
		return err
	}
	for _, b := range blockers {
		if !slices.Contains(in.Blockers, b) {
			in.Blockers = append(in.Blockers, b)
		}
	}
	drafts, err := sessions.ListDirtyDrafts()
	if err != nil {
		return err
	}
	if !slices.Contains(in.Blockers, "dirty-draft") && slices.ContainsFunc(drafts, func(d c.WorktreeDirtyDraftRef) bool { return d.WorktreeID == in.WorktreeID }) {
		in.Blockers = append(in.Blockers, "dirty-draft")
	}
	return nil
}
