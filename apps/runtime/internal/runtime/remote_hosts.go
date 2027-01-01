package runtime

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"log"
	"slices"
	"sync"
	"time"
)

type hostAttachment struct {
	refresh          chan struct{}
	snapshotSequence uint64
	reading          bool
	duringRead       []c.RuntimeEventEnvelope
	done             chan struct{}
	client           *RemoteRPCClient
	err              error
	// hostRun is set once the Relay is attached: it runs Chats rather than
	// only serving read-only history. Protected by RemoteHosts.mu.
	hostRun bool
}

// RemoteHosts owns one shared attachment per SSH connection. Caller
// cancellation stops waiting, while Runtime/transport lifetime owns deployment.
type RemoteHosts struct {
	workers     sync.WaitGroup
	mu          sync.Mutex
	ctx         context.Context
	cancel      context.CancelFunc
	closed      bool
	connections *SSHConnectionManager
	installer   *RelayInstaller
	storage     *SQLiteStorage
	events      *RuntimeEventBus
	attachments map[string]*hostAttachment
	bindings    *RemoteProjectBindings
	navigation  *ChatNavigation
	agentMu     sync.Mutex
	remoteRows  map[string]map[string]c.ChatSummary
	chats       *RemoteChatExecution
	files       *FileHostRouter
}

// AttachFiles keeps the files a host watches watched across its services.
func (h *RemoteHosts) AttachFiles(files *FileHostRouter) {
	h.mu.Lock()
	h.files = files
	h.mu.Unlock()
}

// AttachChatExecution admits Relay Chat updates only for Chats that host owns.
// Without it, Relay Chat updates are dropped.
func (h *RemoteHosts) AttachChatExecution(execution *RemoteChatExecution) {
	h.mu.Lock()
	h.chats = execution
	h.mu.Unlock()
}

func (h *RemoteHosts) AttachChatNavigation(navigation *ChatNavigation) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.navigation = navigation
}

func (h *RemoteHosts) projectAgentEvent(host string, event *c.ChatNavigationEvent) error {
	h.mu.Lock()
	navigation := h.navigation
	attachment := h.attachments[host]
	hostRun := attachment != nil && attachment.hostRun
	h.mu.Unlock()
	if navigation == nil {
		return nil
	}
	filtered := *event
	filtered.Changes = nil
	for _, change := range event.Changes {
		id := change.WorktreeID
		if change.Summary != nil {
			id = change.Summary.WorktreeID
		}
		worktree, err := h.storage.GetWorktree(id)
		if err != nil {
			return err
		}
		if worktree == nil || worktree.BindingID == nil {
			continue
		}
		binding, err := h.storage.GetProjectHostBinding(*worktree.BindingID)
		if err != nil {
			return err
		}
		if binding != nil && binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == host {
			if change.Summary != nil && change.Summary.Kind == "chat" {
				session, err := navigation.chats.sessions.GetWorktree(id)
				if err != nil {
					return err
				}
				summary := *change.Summary
				projectRemoteHistoryChat(&summary, session, hostRun)
				change.Summary = &summary
			}
			filtered.Changes = append(filtered.Changes, change)
		}
	}
	if len(filtered.Changes) == 0 {
		return nil
	}
	if err := navigation.ApplyRemote(filtered); err != nil {
		return err
	}
	if h.remoteRows == nil {
		h.remoteRows = make(map[string]map[string]c.ChatSummary)
	}
	if h.remoteRows[host] == nil {
		h.remoteRows[host] = make(map[string]c.ChatSummary)
	}
	applyHostAgentChanges(h.remoteRows[host], filtered.Changes)
	return nil
}

func NewRemoteHosts(connections *SSHConnectionManager, installer *RelayInstaller, storage *SQLiteStorage, events *RuntimeEventBus) *RemoteHosts {
	if connections == nil || installer == nil || storage == nil || events == nil {
		panic("native SSH hosts require real connection, deployment, storage and event owners")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &RemoteHosts{ctx: ctx, cancel: cancel, connections: connections, installer: installer, storage: storage, events: events, attachments: map[string]*hostAttachment{}}
}
func (h *RemoteHosts) AttachBindings(bindings *RemoteProjectBindings) {
	if bindings == nil {
		panic("Project bindings are required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bindings != nil {
		panic("Project bindings already attached")
	}
	bindings.refreshAgents = h.requestAgentRefresh
	bindings.forgetAgents = h.forgetWorktreeAgents
	h.bindings = bindings
}

// RestoreHost reattaches a host once its dropped connection is back, so its
// Chats, files and Terminals continue without a request having to ask first.
func (h *RemoteHosts) RestoreHost(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.workers.Go(func() {
		if err := h.ConnectHost(h.ctx, id); err != nil && h.ctx.Err() == nil {
			log.Printf("Restore SSH host: %v", err)
		}
	})
}
func (h *RemoteHosts) Label(id string) (string, error) { return h.connections.Label(id) }
func (h *RemoteHosts) Relay(ctx context.Context, id string) (*RemoteRPCClient, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, sshPromptError("RUNTIME_CLOSED", "SSH Worktree routing is closed.")
	}
	attachment := h.attachments[id]
	if attachment == nil {
		attachment = h.startAttachLocked(id, nil)
	}
	h.mu.Unlock()
	return attachment.wait(ctx)
}

// startAttachLocked attaches a host's Relay, over transport when it is set and
// otherwise over the host's connection, which it opens if there is none.
func (h *RemoteHosts) startAttachLocked(id string, transport SSHTransport) *hostAttachment {
	attachment := &hostAttachment{done: make(chan struct{}), refresh: make(chan struct{}, 1)}
	h.attachments[id] = attachment
	h.workers.Add(1)
	go h.attach(id, attachment, transport)
	return attachment
}

func (a *hostAttachment) wait(ctx context.Context) (*RemoteRPCClient, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.done:
		return a.client, a.err
	}
}

// ConnectedRelay returns the Relay of a host that is connected, attaching it
// over that connection if need be. It never connects a host or asks for a
// sign-in, so a host that wants one for each channel must be attached already.
func (h *RemoteHosts) ConnectedRelay(ctx context.Context, id string) (*RemoteRPCClient, error) {
	transport, err := h.connections.RequireTransport(id)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	attachment := h.attachments[id]
	if attachment == nil {
		if h.closed {
			h.mu.Unlock()
			return nil, sshPromptError("RUNTIME_CLOSED", "SSH Worktree routing is closed.")
		}
		if ssh, ok := transport.(*OpenSSHTransport); ok && !ssh.sharesSignIn() {
			h.mu.Unlock()
			return nil, sshPromptError("SSH_CONNECTION_REQUIRED", "Connect the SSH target before accessing its worktrees.")
		}
		attachment = h.startAttachLocked(id, transport)
	}
	h.mu.Unlock()
	return attachment.wait(ctx)
}

// Connected returns the host's Relay while it is attached, without connecting.
func (h *RemoteHosts) Connected(id string) *RemoteRPCClient {
	h.mu.Lock()
	attachment := h.attachments[id]
	h.mu.Unlock()
	if attachment == nil {
		return nil
	}
	select {
	case <-attachment.done:
		if attachment.err == nil && attachment.client != nil && !attachment.client.IsClosed() {
			return attachment.client
		}
	default:
	}
	return nil
}
func (h *RemoteHosts) attach(id string, attachment *hostAttachment, expected SSHTransport) {
	defer h.workers.Done()
	var client *RemoteRPCClient
	var transport SSHTransport
	operation := func() error {
		if expected == nil {
			if _, err := h.connections.Connect(h.ctx, id); err != nil {
				return err
			}
		}
		var err error
		transport, err = h.connections.RequireTransport(id)
		if err != nil {
			return err
		}
		if expected != nil && expected != transport {
			return sshPromptError("SSH_CONNECTION_STALE", "This SSH connection is no longer current.")
		}
		client, err = h.installer.Connect(h.ctx, transport)
		if err != nil {
			return err
		}
		h.mu.Lock()
		attachment.hostRun = relaySupports(client, RemoteChatExecutionCapability)
		h.mu.Unlock()
		h.mu.Lock()
		closed := h.closed
		h.mu.Unlock()
		if closed {
			client.Close()
			return sshPromptError("RUNTIME_CLOSED", "SSH Worktree routing is closed.")
		}
		current, err := h.connections.RequireTransport(id)
		if err != nil || current != transport {
			client.Close()
			return sshPromptError("SSH_CONNECTION_STALE", "This SSH connection attempt is no longer current.")
		}
		stop := transport.OnClose(func() { client.Close() })
		client.OnClose(func() {
			stop()
			h.agentMu.Lock()
			defer h.agentMu.Unlock()
			h.mu.Lock()
			current := h.attachments[id] == attachment
			if current {
				delete(h.attachments, id)
			}
			h.mu.Unlock()
			if current {
				h.unconfirmHostAgents(id)
			}

		})
		client.OnEventChecked(func(envelope c.RuntimeEventEnvelope) error {
			// Translate execution ownership while preserving the remote event cursor.
			event := envelope.Event
			// Recovery signals are generated by this Runtime for its own attachment.
			if event.ChatResyncHost != "" {
				return errors.New("unexpected Chat recovery signal from SSH Relay")
			}
			if event.CloneProgress != nil {
				value := *event.CloneProgress
				value.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}
				event.CloneProgress = &value
			}
			if event.ChatNavigation != nil {
				if err := h.receiveAgentEvent(id, attachment, envelope); err != nil {
					return err
				}
			} else if event.ChatUpdated != nil || event.ChatAgentUpdated != nil {
				h.mu.Lock()
				chats := h.chats
				h.mu.Unlock()
				admit := chats != nil && (event.ChatUpdated != nil && chats.AcceptHostChatEvent(id, event.ChatUpdated) ||
					event.ChatAgentUpdated != nil && chats.AcceptHostAgentEvent(id, event.ChatAgentUpdated))
				if admit {
					event.Origin = id
					if _, err := h.events.Publish(event); err != nil {
						return err
					}
				}
			} else {
				event.Origin = id
				if _, err := h.events.Publish(event); err != nil {
					return err
				}
			}
			return h.storage.SaveRemoteEventCursor(id, envelope.RuntimeInstanceID, envelope.Sequence)
		})
		cursor, err := h.storage.GetRemoteEventCursor(id)
		if err != nil {
			client.Close()
			return err
		}
		if err := client.ResumeEvents(cursor, func() {
			h.requestAgentRefresh(id)
			select {
			case <-attachment.done:
				h.resyncHostChats(id)
			default: // The end of this attachment announces it.
			}
		}); err != nil {
			client.Close()
			return err
		}
		return nil
	}
	err := operation()
	if err == nil && client.IsClosed() {
		err = sshPromptError("SSH_CONNECTION_LOST", "The SSH relay closed during attachment.")
	}
	if err != nil && client != nil {
		client.Close()
	}
	h.mu.Lock()
	if err != nil {
		if h.attachments[id] == attachment {
			delete(h.attachments, id)
		}
	}
	attachment.client = client
	attachment.err = err
	if err == nil && !h.closed && slices.Contains(client.Hello().Capabilities, "chat-navigation") {
		h.workers.Add(1)
		go h.watchChatNavigation(id, attachment, client)
	}
	close(attachment.done)
	files := h.files
	h.mu.Unlock()
	if err == nil {
		// What was read before this attachment may have failed, and no event
		// says so: even a gap-free replay can be empty.
		h.resyncHostChats(id)
	}
	if err == nil && files != nil {
		files.Restore(h.ctx, id, client)
	}
	if err == nil && !client.BuildCompatible() && slices.Contains(client.Hello().Capabilities, "relay-lifecycle") {
		h.upgradeWhenIdle(id, attachment, transport)
	}
}

func (h *RemoteHosts) resyncHostChats(id string) {
	_, _ = h.events.Publish(c.RuntimeEvent{Type: "chat.resync", ChatResyncHost: id})
}

// Keep recovery requests on the old incarnation until the host can
// atomically retire it. A disconnected SSH profile must never be redialed by a timer.
func (h *RemoteHosts) upgradeWhenIdle(id string, old *hostAttachment, transport SSHTransport) {
	client := old.client
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	detach := client.OnClose(cancel)
	defer detach()
	delay := time.Second
	for !client.IsClosed() {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = 15 * time.Second
		result, err := client.Request(ctx, "sshRelay.status", json.RawMessage(`{}`), RemoteRPCOptions{})
		if err != nil {
			continue
		}
		status := result.(*c.RemoteRelayStatus)
		if len(status.Blockers) != 0 || status.ActiveRequests != 0 {
			continue
		}
		// Work may have started after status. Keep its channel if retirement loses the race.
		stopped, err := retireRelayIfIdle(h.ctx, client)
		if err != nil || !stopped {
			continue
		}
		h.mu.Lock()
		if current := h.attachments[id]; h.closed || (current != nil && current != old) {
			h.mu.Unlock()
			return
		}
		h.startAttachLocked(id, transport)
		h.mu.Unlock()
		return
	}
}

func (h *RemoteHosts) ConnectHost(ctx context.Context, id string) error {
	if _, err := h.Relay(ctx, id); err != nil {
		return err
	}
	h.mu.Lock()
	bindings := h.bindings
	h.mu.Unlock()
	if bindings == nil {
		return errors.New("remote Project bindings are not attached")
	}
	projects, err := h.storage.ListProjects()
	if err != nil {
		return err
	}
	for _, project := range projects {
		if project.HostBindings == nil {
			continue
		}
		for _, binding := range *project.HostBindings {
			if binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == id {
				if _, err := bindings.Sync(ctx, binding.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func (h *RemoteHosts) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.cancel()
	entries := []*hostAttachment{}
	for _, entry := range h.attachments {
		entries = append(entries, entry)
	}
	h.mu.Unlock()
	h.workers.Wait()
	for _, entry := range entries {
		<-entry.done
		if entry.client != nil {
			entry.client.Close()
		}
	}
}
