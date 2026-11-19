package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
	"strings"
	"sync"
	"time"
)

// RemoteWorkspaceStatus shares error recovery state across remote operations.
// Successful routing clears only a previously reported error for that Workspace.
type RemoteWorkspaceStatus struct {
	mu         sync.Mutex
	events     *RuntimeEventBus
	failed     map[string]bool
	effects    []c.SSHConnectionEvent
	delivering bool
}

func NewRemoteWorkspaceStatus(events *RuntimeEventBus) *RemoteWorkspaceStatus {
	if events == nil {
		panic("remote status requires Runtime events")
	}
	return &RemoteWorkspaceStatus{events: events, failed: map[string]bool{}}
}
func (s *RemoteWorkspaceStatus) finish(workspace, host string, handled bool, err error) {
	var detail *c.SSHError
	if err != nil {
		var runtimeErr *c.RuntimeError
		if !errors.As(err, &runtimeErr) || (!strings.HasPrefix(runtimeErr.Code, "SSH_") && !strings.HasPrefix(runtimeErr.Code, "REMOTE_")) {
			return
		}
		detail = &c.SSHError{Code: runtimeErr.Code, Message: runtimeErr.Message}
	}
	s.mu.Lock()
	if detail == nil {
		if !handled || !s.failed[workspace] {
			s.mu.Unlock()
			return
		}
		delete(s.failed, workspace)
	} else {
		s.failed[workspace] = true
	}
	event := c.SSHConnectionEvent{Type: "ssh.workspace.status", WorkspaceID: workspace, ConnectionProfileID: host, Error: detail}
	s.effects = append(s.effects, event)
	if s.delivering {
		s.mu.Unlock()
		return
	}
	s.delivering = true
	for len(s.effects) > 0 {
		next := s.effects[0]
		s.effects = s.effects[1:]
		s.mu.Unlock()
		if _, publishErr := s.events.Publish(c.RuntimeEvent{Type: next.Type, SSH: &next}); publishErr != nil {
			panic(publishErr)
		}
		s.mu.Lock()
	}
	s.delivering = false
	s.mu.Unlock()
}

type RemoteWorkspaceUpdateStorage interface {
	WorkspaceExecutionStorage
	UpdateWorkspaceDisplayName(string, string) (*c.Workspace, error)
}

// RemoteWorkspaceUpdateRouter is the workspace.update branch of the original
// remote router. Relay lookup remains owned by the shared host connection layer.
type RemoteWorkspaceUpdateRouter struct {
	storage RemoteWorkspaceUpdateStorage
	relay   func(context.Context, string) (*RemoteRPCClient, error)
	status  *RemoteWorkspaceStatus
}

func NewRemoteWorkspaceUpdateRouter(storage RemoteWorkspaceUpdateStorage, relay func(context.Context, string) (*RemoteRPCClient, error), status *RemoteWorkspaceStatus) *RemoteWorkspaceUpdateRouter {
	if storage == nil || relay == nil || status == nil {
		panic("remote Workspace updates require storage, Relay and status owners")
	}
	return &RemoteWorkspaceUpdateRouter{storage, relay, status}
}
func (r *RemoteWorkspaceUpdateRouter) RouteWorkspaceUpdate(ctx context.Context, request c.Request) (workspace *c.Workspace, handled bool, err error) {
	if request.Method != "workspace.update" {
		return nil, false, errors.New("unsupported remote Workspace update")
	}
	input, err := c.ParseWorkspaceUpdateInput(request.Params)
	if err != nil {
		return nil, false, err
	}
	binding, err := r.storage.ResolveWorkspaceBinding(input.WorkspaceID)
	if err != nil {
		return nil, false, err
	}
	if binding.Host.Kind == "ssh" {
		defer func() { r.status.finish(input.WorkspaceID, *binding.Host.ConnectionProfileID, handled, err) }()
	}
	if len(request.Host) > 0 {
		var requested c.ExecutionHost
		if json.Unmarshal(request.Host, &requested) != nil {
			return nil, false, errors.New("invalid requested execution host")
		}
		if requested.Kind != binding.Host.Kind || executionHostKey(requested) != executionHostKey(binding.Host) {
			return nil, false, sshPromptError("WORKSPACE_HOST_MISMATCH", "The requested host differs from the Workspace owner.")
		}
	}
	if binding.Host.Kind != "ssh" {
		return nil, false, nil
	}
	client, err := r.relay(ctx, *binding.Host.ConnectionProfileID)
	if err != nil {
		return nil, false, err
	}
	if !client.BuildCompatible() {
		code := "REMOTE_RELAY_UPGRADE_REQUIRED"
		hello := client.Hello()
		if hello != nil && slices.Contains(hello.Capabilities, "relay-lifecycle") {
			code = "REMOTE_RELAY_UPGRADE_PENDING"
		}
		return nil, false, sshPromptError(code, "Complete the existing remote sessions before using features that require a newer service.")
	}
	params, err := json.Marshal(input)
	if err != nil {
		return nil, false, err
	}
	timeout := 120 * time.Second
	result, err := client.Request(ctx, "workspace.update", params, RemoteRPCOptions{ID: &request.ID, Timeout: &timeout, PluginPolicy: request.PluginPolicy})
	if err != nil {
		return nil, false, err
	}
	// Revalidate the translated result before touching a local mirror, just as
	// mirrorWorkspace parses the host value before replacing Project ownership.
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, false, err
	}
	remote, err := c.ParseWorkspace(raw)
	if err != nil {
		return nil, false, err
	}
	workspace, err = MirrorRemoteWorkspace(*binding, *remote)
	if err != nil {
		return nil, false, err
	}
	name := ""
	if workspace.DisplayName != nil && *workspace.DisplayName != nil {
		name = **workspace.DisplayName
	}
	if _, err = r.storage.UpdateWorkspaceDisplayName(workspace.ID, name); err != nil {
		return nil, false, err
	}
	return workspace, true, nil
}
