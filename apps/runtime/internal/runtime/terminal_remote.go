package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// RemoteStandaloneCapability marks a Runtime that runs by itself or for the
// desktop of its computer. Another computer uses it as it is and never replaces it.
const RemoteStandaloneCapability = "standalone"

// RemoteAgentTerminalCapability marks a Relay that starts an agent in a
// Terminal, using the host's own Provider and account.
const RemoteAgentTerminalCapability = "agent-terminal"

// RemoteTerminalLinkCapability marks a Relay that resolves the links its
// Terminals print.
const RemoteTerminalLinkCapability = "terminal-links"

type remoteShellStream struct {
	profile, stream, incarnation string
	provider                     string // The agent the saved Tab names, until it returns to the shell.
	client                       *RemoteRPCClient
}

// HandleHost pins each interactive stream to the Relay that admitted the pane.
// Only an explicit attachment may reconnect. Keystrokes never initiate a login.
func (s *TerminalService) HandleHost(ctx context.Context, req c.Request, relay func(context.Context, string) (*RemoteRPCClient, error)) (any, error) {
	var in c.TerminalRequest
	if err := json.Unmarshal(req.Params, &in); err != nil {
		return nil, err
	}
	if in.ConnectionProfileID == "" {
		return s.handle(ctx, req, in, false)
	}
	if len(req.Host) != 0 || !c.IsRemoteTerminalMethod(req.Method) || req.Method == "terminal.reattach" {
		return nil, errors.New("operation unavailable in SSH Terminal")
	}
	key := terminalKey{in.WorktreeID, in.TabID, in.PaneID}
	params := req.Params
	in.ProviderInstanceID = ""
	var client *RemoteRPCClient
	if req.Method == "terminal.attach" || req.Method == "terminal.close" {
		binding, err := s.storage.ResolveWorktreeBinding(in.WorktreeID)
		if err != nil {
			return nil, err
		}
		if binding.Host.ConnectionProfileID == nil || binding.Host.Kind != "ssh" || *binding.Host.ConnectionProfileID != in.ConnectionProfileID {
			return nil, errors.New("Terminal host no longer owns the Worktree")
		}
		tab, err := s.savedTab(key)
		if err != nil {
			return nil, err
		}
		if len(tab.Panes) != 1 {
			return nil, errors.New("expected one SSH shell pane")
		}
		pane := tab.Panes[0]
		if pane.Target.Kind != "ssh" || pane.Target.ConnectionProfileID != in.ConnectionProfileID || pane.Cwd.Kind != "worktree" || pane.ShellProfileID != nil || req.Method == "terminal.attach" && pane.ID != in.PaneID {
			return nil, errors.New("invalid SSH shell configuration")
		}
		key.pane = pane.ID
		if pane.ProviderInstanceID != nil {
			in.ProviderInstanceID = *pane.ProviderInstanceID
		}
		if params, err = json.Marshal(in); err != nil {
			return nil, err
		}
		if req.Method == "terminal.attach" && s.retired.Contains(key.tab) {
			return nil, sshPromptError("TERMINAL_RETIRED", "The Terminal was closed.")
		}
		client, err = relay(ctx, in.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		if old, ok := s.remoteStreams.Load(key); ok && req.Method == "terminal.attach" && !c.IsScriptRunTab(key.tab) {
			previous := old.(remoteShellStream)
			hello := client.Hello()
			if previous.profile != in.ConnectionProfileID || hello == nil || previous.incarnation != hello.Incarnation {
				return nil, sshPromptError("TERMINAL_SESSION_NOT_FOUND", "The SSH service restarted. Close this Terminal and open a new one.")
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
	if method == "terminal.attach" && !client.BuildCompatible() {
		method = "terminal.reattach"
	}
	if method == "terminal.attach" && in.ProviderInstanceID != "" && !relaySupports(client, RemoteAgentTerminalCapability) {
		return nil, sshPromptError("REMOTE_RELAY_UPGRADE_REQUIRED", "Update the SSH service before starting an agent in a Terminal.")
	}
	links := method == "terminal.link" || method == "terminal.link.check"
	if links && !relaySupports(client, RemoteTerminalLinkCapability) {
		return nil, sshPromptError("REMOTE_RELAY_UPGRADE_REQUIRED", "Update the SSH service before opening Terminal links.")
	}
	value, err := client.Request(ctx, method, params, RemoteRPCOptions{})
	if err != nil {
		return nil, err
	}
	switch req.Method {
	case "terminal.link":
		// A host may name only its own Worktrees.
		if link := value.(c.TerminalLink); link.WorktreeID != "" {
			binding, err := s.storage.ResolveWorktreeBinding(link.WorktreeID)
			if err != nil {
				return nil, err
			}
			if binding == nil || binding.Host.ConnectionProfileID == nil || *binding.Host.ConnectionProfileID != in.ConnectionProfileID {
				return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host named a Worktree it does not own.")
			}
		}
	case "terminal.attach":
		s.remoteStreams.Store(key, remoteShellStream{profile: in.ConnectionProfileID, stream: in.StreamID, incarnation: client.Hello().Incarnation, provider: in.ProviderInstanceID, client: client})
	case "terminal.frame":
		cached, _ := s.remoteStreams.Load(key)
		attached, ok := cached.(remoteShellStream)
		if frame, isFrame := value.(*c.TerminalFrame); ok && isFrame && frame.ReturnedToShell && attached.provider != "" {
			// The agent ended, so opening the Tab again must not start it again.
			if err := s.sessions.returnTerminalToShell(key, attached.provider); err != nil {
				return nil, err
			}
			ended := attached
			ended.provider = ""
			s.remoteStreams.CompareAndSwap(key, attached, ended)
		}
	case "terminal.close":
		if len(value.(*c.TerminalCloseResult).Processes) == 0 {
			s.remoteStreams.Delete(key)
			s.retired.Record(in.TabID)
			if err := s.retired.Persist(s.sessions, in.TabID); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

// HandleRelayShell accepts only an interactive shell in the owning Worktree.
// The Relay retains the PTY and authoritative mirror across SSH channel loss.
func (s *TerminalService) HandleRelayShell(ctx context.Context, req c.Request) (any, error) {
	if !c.IsRemoteTerminalMethod(req.Method) || len(req.Host) != 0 {
		return nil, errors.New("unsupported Relay Terminal operation")
	}
	var in c.TerminalRequest
	if err := json.Unmarshal(req.Params, &in); err != nil {
		return nil, err
	}
	if req.Method == "terminal.reattach" {
		s.mu.Lock()
		defer s.mu.Unlock()
		key := terminalKey{in.WorktreeID, in.TabID, in.PaneID}
		// Check and replace the stream under the same lock as close and ordinary attach.
		if s.paneLocked(key) == nil {
			return nil, sshPromptError("REMOTE_RELAY_UPGRADE_PENDING", "The SSH service must upgrade before starting a new Terminal.")
		}
		return nil, s.attach(ctx, key, in, true)
	}
	return s.handle(ctx, req, in, true)
}
