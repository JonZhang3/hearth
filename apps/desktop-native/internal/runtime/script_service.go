package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ScriptService keeps the UI on the original transport-neutral command methods.
// Remote Workspace discovery must be routed to its host, never to a local path.
type ScriptService struct {
	storage *SQLiteStorage
	relay   func(context.Context, string) (*RemoteRPCClient, error)
}

// AttachRelay routes read-only discovery to the Workspace's owning host.
func (s *ScriptService) AttachRelay(relay func(context.Context, string) (*RemoteRPCClient, error)) {
	s.relay = relay
}

func NewScriptService(storage *SQLiteStorage) *ScriptService {
	if storage == nil {
		panic("script service requires storage")
	}
	return &ScriptService{storage: storage}
}
func (s *ScriptService) Handle(ctx context.Context, request c.Request) (any, error) {
	switch request.Method {
	case "script.list":
		var input struct {
			ProjectID string `json:"projectId"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return s.storage.ListScripts(input.ProjectID)
	case "script.create":
		input, err := c.ParseScriptCreateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.storage.CreateScript(*input)
	case "script.createMany":
		input, err := c.ParseScriptCreateManyInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.storage.CreateScripts(*input)
	case "script.discover":
		id, err := c.ParseWorkspaceSessionGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		binding, err := s.storage.ResolveWorkspaceBinding(id)
		if err != nil {
			return nil, err
		}
		workspace, err := s.storage.GetWorkspace(id)
		if err != nil {
			return nil, err
		}
		if workspace == nil || workspace.Availability != "available" {
			return nil, sshPromptError("WORKSPACE_NOT_AVAILABLE", "The Workspace is unavailable.")
		}
		if binding.Host.Kind != "local" {
			if s.relay == nil || binding.Host.ConnectionProfileID == nil {
				return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "This operation must run on the Workspace SSH host.")
			}
			client, err := s.relay(ctx, *binding.Host.ConnectionProfileID)
			if err != nil {
				return nil, err
			}
			return client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{})
		}
		return DiscoverScriptCommands(ctx, workspace.Path)
	}
	return nil, sshPromptError("METHOD_NOT_FOUND", "Unknown command method.")
}
