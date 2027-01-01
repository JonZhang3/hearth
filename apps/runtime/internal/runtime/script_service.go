package runtime

import (
	"context"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// ScriptService keeps the UI on the original transport-neutral command methods.
// Remote Worktree discovery must be routed to its host, never to a local path.
type ScriptService struct {
	storage *SQLiteStorage
	relay   func(context.Context, string) (*RemoteRPCClient, error)
	// connected is relay without connecting.
	connected func(string) *RemoteRPCClient
	runs      *scriptRuns
	// outputs releases what finished commands printed; nil on an SSH host.
	outputs *commandOutputs
	chats   *ChatService
	ports   *WebServerMonitor
}

// AttachPorts lets the service report the ports running commands listen on.
func (s *ScriptService) AttachPorts(ports *WebServerMonitor) { s.ports = ports }

// AttachChats lets the results of commands run from a reply reach its Chat.
// Runs must be attached before.
func (s *ScriptService) AttachChats(chats *ChatService) {
	s.chats = chats
	chats.notificationUnsent = s.runs.handoverLost
}

// AttachRelay routes discovery and runs to the Worktree's owning host.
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
	if c.IsRemoteScriptMethod(request.Method) {
		var target struct {
			WorktreeID string `json:"worktreeId"`
		}
		if err := json.Unmarshal(request.Params, &target); err != nil {
			return nil, err
		}
		profile, err := s.profile(target.WorktreeID)
		if err != nil {
			return nil, err
		}
		if profile != "" {
			value, err := s.forward(ctx, profile, request)
			if runs, listed := value.([]c.ScriptRun); listed && s.outputs != nil {
				// Commands can have ended there while this computer did not listen.
				for _, run := range runs {
					s.outputs.follow(run)
				}
			}
			return value, err
		}
	}
	switch request.Method {
	case "script.run.list", "script.run.start", "script.run.stop", "script.run.handOver", "script.run.release", "script.run.stopAll":
		return s.handleRun(ctx, request)
	case "script.run.ports":
		id, err := c.ParseChatViewGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		if s.runs == nil || s.ports == nil {
			return []c.ScriptRunPorts{}, nil
		}
		return s.ports.CommandPorts(ctx, id, s.runs.terminals.commandProcesses(id))
	case "script.availability":
		id, err := c.ParseChatViewGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.availability(id)
	case "script.directory.check":
		var input c.ScriptDirectoryInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return s.checkDirectory(input)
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
	case "script.update":
		var input c.ScriptUpdateInput
		if err := json.Unmarshal(request.Params, &input); err != nil || input.ID == "" {
			return nil, sshPromptError("SCRIPT_INVALID", "Choose a command to edit.")
		}
		return s.storage.UpdateScript(input.ID, input.ScriptCreateInput)
	case "script.delete":
		var input struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil || input.ID == "" {
			return nil, sshPromptError("SCRIPT_INVALID", "Choose a command to delete.")
		}
		return nil, s.storage.DeleteScript(input.ID)
	case "script.createMany":
		input, err := c.ParseScriptCreateManyInput(request.Params)
		if err != nil {
			return nil, err
		}
		return s.storage.CreateScripts(*input)
	case "script.discover":
		id, err := c.ParseChatViewGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		binding, err := s.storage.ResolveWorktreeBinding(id)
		if err != nil {
			return nil, err
		}
		worktree, err := s.storage.GetWorktree(id)
		if err != nil {
			return nil, err
		}
		if worktree == nil || worktree.Availability != "available" {
			return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The Worktree is unavailable.")
		}
		if binding.Host.Kind != "local" {
			if s.relay == nil || binding.Host.ConnectionProfileID == nil {
				return nil, sshPromptError("REMOTE_EXECUTION_REQUIRED", "This operation must run on the Worktree SSH host.")
			}
			client, err := s.relay(ctx, *binding.Host.ConnectionProfileID)
			if err != nil {
				return nil, err
			}
			return client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{})
		}
		return DiscoverScriptCommands(ctx, worktree.Path)
	}
	return nil, sshPromptError("METHOD_NOT_FOUND", "Unknown command method.")
}
