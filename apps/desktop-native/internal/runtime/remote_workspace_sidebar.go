package runtime

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (s *RemoteProjectBindings) workspaceSidebarRelay(ctx context.Context, binding *c.ProjectHostBinding) (*RemoteRPCClient, error) {
	if binding == nil || binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil || binding.RemoteProjectID == nil {
		return nil, sshPromptError("PROJECT_HOST_INVALID", "The SSH Workspace binding is unavailable.")
	}
	relay, err := s.hosts.Relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, err
	}
	if !relay.BuildCompatible() || relay.Hello() == nil || !slices.Contains(relay.Hello().Capabilities, "native-workspace-management") {
		return nil, sshPromptError("REMOTE_RELAY_UPGRADE_REQUIRED", "The SSH host needs an updated Relay for Workspace management.")
	}
	return relay, nil
}

func (s *RemoteProjectBindings) HandleWorkspaceCreation(ctx context.Context, request c.Request, local *ProjectAdder) (any, error) {
	var target c.WorkspaceReferenceInput
	if err := json.Unmarshal(request.Params, &target); err != nil {
		return nil, err
	}
	if target.BindingID == "" {
		return local.HandleWorkspaceCreation(ctx, request, s.queue)
	}
	binding, err := s.storage.GetProjectHostBinding(target.BindingID)
	if err != nil {
		return nil, err
	}
	if binding == nil || binding.ProjectID != target.ProjectID {
		return nil, sshPromptError("WORKSPACE_HOST_MISMATCH", "The selected host does not own this Project.")
	}
	if binding.Host.Kind == "local" {
		return local.HandleWorkspaceCreation(ctx, request, s.queue)
	}
	remoteCall := func() (any, error) {
		current, err := s.storage.GetProjectHostBinding(binding.ID)
		if err != nil {
			return nil, err
		}
		relay, err := s.workspaceSidebarRelay(ctx, current)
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
		if request.Method == "workspace.create" {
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
		if request.Method != "workspace.create" {
			return value, nil
		}
		result := value.(*c.WorkspaceCreateResult)
		if result.Project.Project.ID != *current.RemoteProjectID {
			return nil, sshPromptError("WORKSPACE_HOST_MISMATCH", "The SSH host returned a different Project.")
		}
		if err := s.storage.RestoreRemoteWorkspace(current.ID, result.Workspace.Path); err != nil {
			return nil, err
		}
		project, err := s.storage.MirrorRemoteProjectProjection(*current, result.Project)
		if err != nil {
			return nil, err
		}
		workspace, err := MirrorRemoteWorkspace(*current, result.Workspace)
		if err != nil {
			return nil, err
		}
		return &c.WorkspaceCreateResult{Project: *project, Workspace: *workspace, Warning: result.Warning}, nil
	}
	if request.Method == "workspace.create" {
		return s.queue.Run(target.ProjectID, remoteCall)
	}
	return remoteCall()
}

func (s *RemoteProjectBindings) HandleWorkspaceDetach(ctx context.Context, id string, commit bool) (any, error) {
	w, err := s.storage.GetWorkspace(id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKSPACE_NOT_FOUND", "The Workspace does not exist.")
	}
	return s.queue.Run(w.ProjectID, func() (any, error) {
		binding, err := s.storage.ResolveWorkspaceBinding(id)
		if err != nil {
			return nil, err
		}
		relay, err := s.workspaceSidebarRelay(ctx, binding)
		if err != nil {
			return nil, err
		}
		params, _ := json.Marshal(c.WorkspaceRemoveInput{WorkspaceID: id})
		result, err := relay.Request(ctx, "workspace.detach.inspect", params, RemoteRPCOptions{})
		if err != nil {
			return nil, err
		}
		inspection := result.(*c.WorkspaceRemoveInspection)
		if err := appendLocalWorkspaceBlockers(ctx, inspection, s.sessions, s.resources); err != nil {
			return nil, err
		}
		if !commit {
			return inspection, nil
		}
		if len(inspection.Blockers) > 0 {
			return nil, sshPromptError("PROJECT_HOST_REMOVE_BLOCKED", "Resolve the Workspace state before detaching.")
		}
		ids := []string{id}
		if err := s.resources.CloseWorkspaceFiles(ctx, ids); err != nil {
			return nil, err
		}
		if err := s.storage.detachSidebarWorkspace(ctx, id, binding.ID, w.Path); err != nil {
			return nil, err
		}
		if err := s.sessions.ForgetWorkspaces(ids, nil); err != nil {
			return nil, err
		}
		s.resources.ForgetNavigation(ids)
		projects, err := s.storage.ListProjects()
		return &c.WorkspaceRemoveResult{Projects: projects}, err
	})
}

func (s *SQLiteStorage) detachSidebarWorkspace(ctx context.Context, id, binding, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, `INSERT OR IGNORE INTO detached_remote_workspaces(binding_id,path) VALUES(?,?)`, binding, path); err != nil {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `DELETE FROM workspaces WHERE id=? AND binding_id=?`, id, binding)
		return err
	})
}

func (p *ProjectAdder) InspectWorkspaceDetach(ctx context.Context, id string, sessions *SessionSnapshotStore, resources *WorkspaceResources) (*c.WorkspaceRemoveInspection, error) {
	w, err := p.storage.GetWorkspace(id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, sshPromptError("WORKSPACE_NOT_FOUND", "The Workspace does not exist.")
	}
	if err := AssertLocalWorkspace(p.storage, id); err != nil {
		return nil, err
	}
	in := &c.WorkspaceRemoveInspection{WorkspaceID: id, Path: w.Path, Branch: w.Branch, MergeStatus: "unknown", Blockers: []string{}}
	return in, appendLocalWorkspaceBlockers(ctx, in, sessions, resources)
}

func appendLocalWorkspaceBlockers(ctx context.Context, in *c.WorkspaceRemoveInspection, sessions *SessionSnapshotStore, resources *WorkspaceResources) error {
	blockers, err := resources.Blockers(ctx, []string{in.WorkspaceID})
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
	if !slices.Contains(in.Blockers, "dirty-draft") && slices.ContainsFunc(drafts, func(d c.WorkspaceDirtyDraftRef) bool { return d.WorkspaceID == in.WorkspaceID }) {
		in.Blockers = append(in.Blockers, "dirty-draft")
	}
	return nil
}
