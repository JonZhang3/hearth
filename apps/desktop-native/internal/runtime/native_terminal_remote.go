package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type remoteShellStream struct {
	profile, stream, incarnation string
	client                       *RemoteRPCClient
}

// HandleHost pins each interactive stream to the Relay that admitted the pane.
// Only an explicit attachment may reconnect. Keystrokes never initiate a login.
func (s *NativeTerminalService) HandleHost(ctx context.Context, req c.Request, relay func(context.Context, string) (*RemoteRPCClient, error)) (any, error) {
	var in c.NativeTerminalRequest
	if err := json.Unmarshal(req.Params, &in); err != nil {
		return nil, err
	}
	if in.ConnectionProfileID == "" {
		return s.handle(ctx, req, in, false)
	}
	if len(req.Host) != 0 || !c.IsRemoteTerminalMethod(req.Method) || req.Method == "nativeTerminal.reattach" {
		return nil, errors.New("operation unavailable in SSH Terminal")
	}
	key := nativeTerminalKey{in.WorkspaceID, in.TabID, in.PaneID}
	var client *RemoteRPCClient
	if req.Method == "nativeTerminal.attach" || req.Method == "nativeTerminal.close" {
		binding, err := s.storage.ResolveWorkspaceBinding(in.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if binding.Host.ConnectionProfileID == nil || binding.Host.Kind != "ssh" || *binding.Host.ConnectionProfileID != in.ConnectionProfileID {
			return nil, errors.New("Terminal host no longer owns the Workspace")
		}
		tab, err := s.savedTab(key)
		if err != nil {
			return nil, err
		}
		if len(tab.Panes) != 1 {
			return nil, errors.New("expected one SSH shell pane")
		}
		pane := tab.Panes[0]
		if pane.Target.Kind != "ssh" || pane.Target.ConnectionProfileID != in.ConnectionProfileID || pane.Cwd.Kind != "workspace" || pane.ProviderInstanceID != nil || pane.ShellProfileID != nil || req.Method == "nativeTerminal.attach" && pane.ID != in.PaneID {
			return nil, errors.New("invalid SSH shell configuration")
		}
		key.pane = pane.ID
		if req.Method == "nativeTerminal.attach" && s.retired.Contains(key.workspace, key.tab) {
			return nil, sshPromptError("TERMINAL_RETIRED", "The Terminal was closed.")
		}
		client, err = relay(ctx, in.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		if old, ok := s.remoteStreams.Load(key); ok && req.Method == "nativeTerminal.attach" {
			previous := old.(remoteShellStream)
			hello := client.Hello()
			if previous.profile != in.ConnectionProfileID || hello == nil || previous.incarnation != hello.Incarnation {
				return nil, errors.New("The SSH service restarted. Close this Terminal and open a new one.")
			}
		}
	} else {
		cached, ok := s.remoteStreams.Load(key)
		if !ok {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "The SSH Terminal is disconnected.")
		}
		attached := cached.(remoteShellStream)
		if attached.profile != in.ConnectionProfileID || attached.stream != in.StreamID || attached.client.IsClosed() {
			return nil, sshPromptError("SSH_CONNECTION_LOST", "The SSH Terminal is disconnected. Reconnect to its host and retry.")
		}
		client = attached.client
	}
	method := req.Method
	if method == "nativeTerminal.attach" && !client.BuildCompatible() {
		method = "nativeTerminal.reattach"
	}
	value, err := client.Request(ctx, method, req.Params, RemoteRPCOptions{})
	if err != nil {
		return nil, err
	}
	switch req.Method {
	case "nativeTerminal.attach":
		s.remoteStreams.Store(key, remoteShellStream{profile: in.ConnectionProfileID, stream: in.StreamID, incarnation: client.Hello().Incarnation, client: client})
	case "nativeTerminal.close":
		if len(value.(*c.NativeTerminalCloseResult).Processes) == 0 {
			s.remoteStreams.Delete(key)
			s.retired.Record(in.WorkspaceID, in.TabID)
			if err := s.retired.PersistWorkspace(s.sessions, in.WorkspaceID); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

// HandleRelayShell accepts only an interactive shell in the owning Workspace.
// The Relay retains the PTY and authoritative mirror across SSH channel loss.
func (s *NativeTerminalService) HandleRelayShell(ctx context.Context, req c.Request) (any, error) {
	if !c.IsRemoteTerminalMethod(req.Method) || len(req.Host) != 0 {
		return nil, errors.New("unsupported Relay Terminal operation")
	}
	var in c.NativeTerminalRequest
	if err := json.Unmarshal(req.Params, &in); err != nil {
		return nil, err
	}
	if req.Method == "nativeTerminal.reattach" {
		s.mu.Lock()
		defer s.mu.Unlock()
		key := nativeTerminalKey{in.WorkspaceID, in.TabID, in.PaneID}
		// Check and replace the stream under the same lock as close and ordinary attach.
		if s.panes[key] == nil {
			return nil, sshPromptError("REMOTE_RELAY_UPGRADE_PENDING", "The SSH service must upgrade before starting a new Terminal.")
		}
		return nil, s.attach(ctx, key, in.StreamID, in.Colors, true)
	}
	return s.handle(ctx, req, in, true)
}
