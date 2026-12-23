package runtime

import (
	"context"
	"encoding/json"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteScriptRunsCapability marks a Relay that runs Project commands and
// reports the ports and pages of its Worktrees.
const RemoteScriptRunsCapability = "script-runs"

// AttachConnected finds a host's Relay only while it is connected, for reads
// that must not start a sign-in.
func (s *ScriptService) AttachConnected(connected func(string) *RemoteRPCClient) {
	s.connected = connected
}

// profile names the SSH host a Worktree is on, or nothing for this computer.
func (s *ScriptService) profile(worktree string) (string, error) {
	binding, err := s.storage.ResolveWorktreeBinding(worktree)
	if err != nil {
		return "", err
	}
	if binding.Host.Kind == "local" {
		return "", nil
	}
	if s.relay == nil || binding.Host.ConnectionProfileID == nil {
		return "", sshPromptError("REMOTE_EXECUTION_REQUIRED", "This operation must run on the Worktree SSH host.")
	}
	return *binding.Host.ConnectionProfileID, nil
}

// forward sends an operation on a Worktree's runs to the host that owns the
// Worktree. Commands are saved on this computer, so what the host needs of
// them goes along; it keeps the processes.
func (s *ScriptService) forward(ctx context.Context, profile string, request c.Request) (any, error) {
	params := any(request.Params)
	switch request.Method {
	case "script.run.start":
		input, err := c.ParseScriptRunInput(request.Params)
		if err != nil {
			return nil, err
		}
		_, script, err := s.runnable(input)
		if err != nil {
			return nil, err
		}
		params = c.ScriptHostRunInput{ScriptRunInput: input, Name: script.Name, Command: script.Command, WorkingDirectory: script.WorkingDirectory}
	case "script.availability":
		id, err := c.ParseChatViewGetInput(request.Params)
		if err != nil {
			return nil, err
		}
		worktree, err := s.storage.GetWorktree(id)
		if err != nil || worktree == nil {
			return []c.ScriptAvailability{}, err
		}
		scripts, err := s.storage.ListScripts(worktree.ProjectID)
		if err != nil {
			return nil, err
		}
		input := c.ScriptHostAvailabilityInput{WorktreeID: id, Scripts: []c.ScriptHostDirectory{}}
		for _, script := range scripts {
			input.Scripts = append(input.Scripts, c.ScriptHostDirectory{ScriptID: script.ID, Directory: script.WorkingDirectory})
		}
		params = input
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	client, err := s.relay(ctx, profile)
	if err != nil {
		return nil, err
	}
	return client.Request(ctx, request.Method, raw, RemoteRPCOptions{})
}

// HandleHosted serves the desktop's requests on the host that owns the
// Worktree.
func (s *ScriptService) HandleHosted(ctx context.Context, request c.Request) (any, error) {
	switch request.Method {
	case "script.run.start":
		var input c.ScriptHostRunInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		worktree, err := s.runWorktree(input.WorktreeID)
		if err != nil {
			return nil, err
		}
		return s.startRun(input.ScriptRunInput, worktree, c.ScriptCreateInput{Name: input.Name, Command: input.Command, WorkingDirectory: input.WorkingDirectory})
	case "script.availability":
		var input c.ScriptHostAvailabilityInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return s.directoriesAvailable(input.WorktreeID, input.Scripts)
	case "worktree.webServers":
		var input c.WorktreeWebServersRequest
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return s.ports.Servers(ctx, input)
	}
	return s.Handle(ctx, request)
}

// WebServers lists a Worktree's pages where they run.
func (s *ScriptService) WebServers(ctx context.Context, request c.Request) (any, error) {
	var input c.WorktreeWebServersRequest
	if len(request.Host) != 0 || json.Unmarshal(request.Params, &input) != nil {
		return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid web server request."}
	}
	profile, err := s.profile(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if profile == "" {
		return s.ports.Servers(ctx, input)
	}
	// Pages are looked for unasked, which must never start a sign-in.
	if client := s.connected(profile); client != nil {
		return client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{})
	}
	return c.WorktreeWebServers{Servers: []c.WorktreeWebServer{}}, nil
}

// running lists a Worktree's live runs. Those on a host that is not connected
// are out of reach and stay as they are.
func (s *ScriptService) running(ctx context.Context, worktree string) ([]c.ScriptRun, error) {
	runs := s.runs.list(worktree)
	if client := s.connectedHost(worktree); client != nil {
		params, err := json.Marshal(map[string]string{"worktreeId": worktree})
		if err != nil {
			return nil, err
		}
		value, err := client.Request(ctx, "script.run.list", params, RemoteRPCOptions{})
		if err != nil {
			return nil, err
		}
		runs = value.([]c.ScriptRun)
	}
	live := []c.ScriptRun{}
	for _, run := range runs {
		if run.State != "exited" {
			live = append(live, run)
		}
	}
	return live, nil
}

func (s *ScriptService) stopAll(ctx context.Context, worktree string) error {
	if client := s.connectedHost(worktree); client != nil {
		params, err := json.Marshal(map[string]string{"worktreeId": worktree})
		if err != nil {
			return err
		}
		_, err = client.Request(ctx, "script.run.stopAll", params, RemoteRPCOptions{})
		return err
	}
	return s.runs.stopAll(ctx, worktree)
}

func (s *ScriptService) connectedHost(worktree string) *RemoteRPCClient {
	profile, err := s.profile(worktree)
	if err != nil || profile == "" || s.connected == nil {
		return nil
	}
	client := s.connected(profile)
	if client == nil || !relaySupports(client, RemoteScriptRunsCapability) {
		return nil
	}
	return client
}
