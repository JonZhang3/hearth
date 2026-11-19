package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"slices"
	"time"
)

// RemoteProjectHosts owns authenticated relay deployment and projection refreshes.
// A successful binding must use the chosen host; local filesystem fallback is forbidden.
type RemoteProjectHosts interface {
	Relay(context.Context, string) (*RemoteRPCClient, error)
	Label(string) (string, error)
}
type RemoteProjectBindings struct {
	storage   *SQLiteStorage
	hosts     RemoteProjectHosts
	queue     *KeyedOperationQueue
	sessions  *SessionSnapshotStore
	resources *WorkspaceResources
}

func NewRemoteProjectBindings(storage *SQLiteStorage, hosts RemoteProjectHosts, queue *KeyedOperationQueue, sessions *SessionSnapshotStore, resources *WorkspaceResources) *RemoteProjectBindings {
	if storage == nil || hosts == nil || queue == nil || sessions == nil || resources == nil {
		panic("remote bindings require storage, authenticated hosts and Project mutation ownership")
	}
	return &RemoteProjectBindings{storage: storage, hosts: hosts, queue: queue, sessions: sessions, resources: resources}
}
func (s *RemoteProjectBindings) Bind(ctx context.Context, input c.ProjectHostBindInput) (*c.ProjectWithWorkspaces, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	parsed, err := c.ParseProjectHostBindInput(raw)
	if err != nil {
		return nil, err
	}
	input = *parsed
	result, err := s.queue.Run(input.ProjectID, func() (any, error) {
		project, err := s.storage.GetProject(input.ProjectID)
		if err != nil {
			return nil, err
		}
		if project == nil {
			return nil, sshPromptError("PROJECT_NOT_FOUND", "The logical Project does not exist.")
		}
		relay, err := s.hosts.Relay(ctx, input.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		if !relay.BuildCompatible() {
			code := "REMOTE_RELAY_UPGRADE_REQUIRED"
			if hello := relay.Hello(); hello != nil && slices.Contains(hello.Capabilities, "relay-lifecycle") {
				code = "REMOTE_RELAY_UPGRADE_PENDING"
			}
			return nil, sshPromptError(code, "Complete the existing remote sessions before using features that require a newer service.")
		}
		var remote *c.ProjectWithWorkspaces
		if input.Source.Kind == "existing" {
			params, _ := json.Marshal(c.ProjectAddInput{Path: input.Source.Path, Mode: "detect"})
			timeout := 120 * time.Second
			value, err := relay.Request(ctx, "project.add", params, RemoteRPCOptions{ID: &input.OperationID, Timeout: &timeout})
			if err != nil {
				return nil, err
			}
			added, ok := value.(*c.ProjectAddResult)
			if !ok || added.Status != "added" || added.Project == nil {
				return nil, sshPromptError("REMOTE_REPOSITORY_REQUIRED", "Select a Git repository on the SSH host.")
			}
			remote = added.Project
		} else {
			params, _ := json.Marshal(input.Source.Input)
			timeout := 180 * time.Second
			value, err := relay.Request(ctx, "project.clone", params, RemoteRPCOptions{ID: &input.OperationID, Timeout: &timeout})
			if err != nil {
				return nil, err
			}
			var ok bool
			remote, ok = value.(*c.ProjectWithWorkspaces)
			if !ok || remote == nil {
				return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH host returned an invalid Project.")
			}
		}
		if remote.Project.VCS != "git" {
			return nil, sshPromptError("REMOTE_REPOSITORY_REQUIRED", "SSH workspaces require a Git repository.")
		}
		bindings, err := s.storage.ListProjectHostBindings(input.ProjectID)
		if err != nil {
			return nil, err
		}
		now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
		label, err := s.hosts.Label(input.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		binding := c.ProjectHostBinding{ID: uuid.NewString(), ProjectID: input.ProjectID, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &input.ConnectionProfileID}, RootPath: remote.Project.RootPath, VCS: "git", State: "ready", PathFlavor: "posix", Label: &label, RemoteProjectID: &remote.Project.ID, CreatedAt: now, UpdatedAt: now}
		for _, existing := range bindings {
			if existing.Host.Kind == "ssh" && existing.Host.ConnectionProfileID != nil && *existing.Host.ConnectionProfileID == input.ConnectionProfileID {
				if existing.RootPath != remote.Project.RootPath {
					return nil, sshPromptError("PROJECT_HOST_ALREADY_BOUND", "This Project already has a different repository on this SSH host.")
				}
				binding.ID = existing.ID
				binding.CreatedAt = existing.CreatedAt
				break
			}
		}
		if hello := relay.Hello(); hello != nil && hello.Platform == "win32" {
			binding.PathFlavor = "win32"
		}
		result, err := s.storage.BindRemoteProjectProjection(binding, *remote)
		if err != nil {
			return nil, err
		}
		return result, nil
	})
	if err != nil {
		return nil, err
	}
	return result.(*c.ProjectWithWorkspaces), nil
}
func (s *RemoteProjectBindings) Sync(ctx context.Context, bindingID string) (*c.ProjectWithWorkspaces, error) {
	binding, err := s.storage.GetProjectHostBinding(bindingID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, sshPromptError("PROJECT_HOST_NOT_FOUND", "The SSH Project binding is unavailable.")
	}
	result, err := s.queue.Run(binding.ProjectID, func() (any, error) {
		current, err := s.storage.GetProjectHostBinding(bindingID)
		if err != nil {
			return nil, err
		}
		if current == nil || current.Host.Kind != "ssh" || current.Host.ConnectionProfileID == nil || current.RemoteProjectID == nil {
			return nil, sshPromptError("PROJECT_HOST_INVALID", "The SSH Project binding is incomplete.")
		}
		relay, err := s.hosts.Relay(ctx, *current.Host.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		params, _ := json.Marshal(map[string]string{"projectId": *current.RemoteProjectID})
		value, err := relay.Request(ctx, "project.sync", params, RemoteRPCOptions{})
		if err != nil {
			return nil, err
		}
		remote, ok := value.(*c.ProjectWithWorkspaces)
		if !ok || remote == nil {
			return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH host returned an invalid Project.")
		}
		result, err := s.storage.MirrorRemoteProjectProjection(*current, *remote)
		if err != nil {
			return nil, err
		}
		return result, nil
	})
	if err != nil {
		return nil, err
	}
	return result.(*c.ProjectWithWorkspaces), nil
}

func (s *RemoteProjectBindings) RemoteBlockers(ctx context.Context, binding c.ProjectHostBinding) ([]string, error) {
	if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil || binding.RemoteProjectID == nil {
		return []string{}, nil
	}
	relay, err := s.hosts.Relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, err
	}
	params, _ := json.Marshal(map[string]string{"projectId": *binding.RemoteProjectID})
	value, err := relay.Request(ctx, "project.remove.inspect", params, RemoteRPCOptions{})
	if err != nil {
		return nil, err
	}
	inspection, ok := value.(*c.ProjectRemoveInspection)
	if !ok || inspection == nil {
		return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH host returned an invalid removal inspection.")
	}
	return inspection.Blockers, nil
}

// Unbind is called within ProjectRemoval's existing Project queue admission.
// It must not recursively enqueue on the same owner and deadlock removal.
func (s *RemoteProjectBindings) Unbind(ctx context.Context, binding c.ProjectHostBinding) error {
	_, err := s.unbind(ctx, binding)
	return err
}
func (s *RemoteProjectBindings) UnbindProject(ctx context.Context, bindingID string) (*c.ProjectWithWorkspaces, error) {
	binding, err := s.storage.GetProjectHostBinding(bindingID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, sshPromptError("PROJECT_HOST_NOT_FOUND", "The SSH Project binding is unavailable.")
	}
	value, err := s.queue.Run(binding.ProjectID, func() (any, error) {
		current, err := s.storage.GetProjectHostBinding(bindingID)
		if err != nil {
			return nil, err
		}
		if current == nil {
			return nil, sshPromptError("PROJECT_HOST_NOT_FOUND", "The SSH Project binding is unavailable.")
		}
		return s.unbind(ctx, *current)
	})
	if err != nil {
		return nil, err
	}
	return value.(*c.ProjectWithWorkspaces), nil
}
func (s *RemoteProjectBindings) unbind(ctx context.Context, binding c.ProjectHostBinding) (*c.ProjectWithWorkspaces, error) {
	if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
		return nil, sshPromptError("PROJECT_HOST_INVALID", "Only SSH bindings can be unbound.")
	}
	relay, err := s.hosts.Relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, err
	}
	projects, err := s.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, project := range projects {
		if project.Project.ID == binding.ProjectID {
			for _, workspace := range project.Workspaces {
				if workspace.BindingID != nil && *workspace.BindingID == binding.ID {
					ids = append(ids, workspace.ID)
				}
			}
		}
	}
	drafts, err := s.sessions.ListDirtyDrafts()
	if err != nil {
		return nil, err
	}
	for _, draft := range drafts {
		if slices.Contains(ids, draft.WorkspaceID) {
			return nil, sshPromptError("PROJECT_HOST_REMOVE_BLOCKED", "Resolve the Workspace drafts before unbinding this host.")
		}
	}
	blocked := false
	if binding.VCS != "git" {
		blockers, err := s.RemoteBlockers(ctx, binding)
		if err != nil {
			return nil, err
		}
		blocked = len(blockers) > 0
	} else {
		for _, id := range ids {
			params, _ := json.Marshal(map[string]string{"workspaceId": id})
			value, err := relay.Request(ctx, "workspace.remove.inspect", params, RemoteRPCOptions{})
			if err != nil {
				return nil, err
			}
			inspection, ok := value.(*c.WorkspaceRemoveInspection)
			if !ok || inspection == nil {
				return nil, sshPromptError("REMOTE_PROTOCOL_ERROR", "The SSH host returned an invalid Workspace inspection.")
			}
			for _, blocker := range inspection.Blockers {
				if blocker != "main-worktree" && blocker != "dirty-files" {
					blocked = true
				}
			}
		}
	}
	if blocked {
		return nil, sshPromptError("PROJECT_HOST_REMOVE_BLOCKED", "End the Workspace sessions before unbinding this host.")
	}
	if err := s.resources.CloseWorkspaceFiles(ctx, ids); err != nil {
		return nil, err
	}
	if err := s.storage.DetachProjectHostProjection(binding.ID); err != nil {
		return nil, err
	}
	if err := s.sessions.ForgetWorkspaces(ids, nil); err != nil {
		return nil, err
	}
	s.resources.ForgetNavigation(ids)
	projects, err = s.storage.ListProjects()
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		if project.Project.ID == binding.ProjectID {
			return &project, nil
		}
	}
	return nil, sshPromptError("PROJECT_NOT_FOUND", "The logical Project does not exist.")
}
