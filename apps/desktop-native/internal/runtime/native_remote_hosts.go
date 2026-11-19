package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"sync"
)

type nativeHostAttachment struct {
	done   chan struct{}
	client *RemoteRPCClient
	err    error
}

// NativeRemoteHosts owns one shared attachment per SSH connection. Caller
// cancellation stops waiting, while Runtime/transport lifetime owns deployment.
type NativeRemoteHosts struct {
	workers     sync.WaitGroup
	mu          sync.Mutex
	ctx         context.Context
	cancel      context.CancelFunc
	closed      bool
	connections *SSHConnectionManager
	installer   *NativeRelayInstaller
	storage     *SQLiteStorage
	events      *RuntimeEventBus
	attachments map[string]*nativeHostAttachment
	bindings    *RemoteProjectBindings
	navigation  *AgentNavigation
}

func (h *NativeRemoteHosts) AttachAgentNavigation(navigation *AgentNavigation) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.navigation = navigation
}

func (h *NativeRemoteHosts) projectAgentEvent(host string, event *c.AgentNavigationEvent) error {
	h.mu.Lock()
	navigation := h.navigation
	h.mu.Unlock()
	if navigation == nil {
		return nil
	}
	filtered := *event
	filtered.Changes = nil
	for _, change := range event.Changes {
		id := change.WorkspaceID
		if change.Summary != nil {
			id = change.Summary.WorkspaceID
		}
		workspace, err := h.storage.GetWorkspace(id)
		if err != nil {
			return err
		}
		if workspace == nil || workspace.BindingID == nil {
			continue
		}
		binding, err := h.storage.GetProjectHostBinding(*workspace.BindingID)
		if err != nil {
			return err
		}
		if binding != nil && binding.Host.Kind == "ssh" && binding.Host.ConnectionProfileID != nil && *binding.Host.ConnectionProfileID == host {
			if change.Summary != nil && change.Summary.Kind == "chat" {
				session, err := navigation.chats.sessions.GetWorkspace(id)
				if err != nil {
					return err
				}
				summary := *change.Summary
				projectRemoteHistoryChat(&summary, session)
				change.Summary = &summary
			}
			filtered.Changes = append(filtered.Changes, change)
		}
	}
	if len(filtered.Changes) > 0 {
		return navigation.ApplyRemote(filtered)
	}
	return nil
}

func NewNativeRemoteHosts(connections *SSHConnectionManager, installer *NativeRelayInstaller, storage *SQLiteStorage, events *RuntimeEventBus) *NativeRemoteHosts {
	if connections == nil || installer == nil || storage == nil || events == nil {
		panic("native SSH hosts require real connection, deployment, storage and event owners")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &NativeRemoteHosts{ctx: ctx, cancel: cancel, connections: connections, installer: installer, storage: storage, events: events, attachments: map[string]*nativeHostAttachment{}}
}
func (h *NativeRemoteHosts) AttachBindings(bindings *RemoteProjectBindings) {
	if bindings == nil {
		panic("Project bindings are required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bindings != nil {
		panic("Project bindings already attached")
	}
	h.bindings = bindings
}
func (h *NativeRemoteHosts) Label(id string) (string, error) { return h.connections.Label(id) }
func (h *NativeRemoteHosts) Relay(ctx context.Context, id string) (*RemoteRPCClient, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, sshPromptError("RUNTIME_CLOSED", "SSH Workspace routing is closed.")
	}
	attachment := h.attachments[id]
	if attachment == nil {
		attachment = &nativeHostAttachment{done: make(chan struct{})}
		h.attachments[id] = attachment
		h.workers.Add(1)
		go h.attach(id, attachment)
	}
	h.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-attachment.done:
		return attachment.client, attachment.err
	}
}
func (h *NativeRemoteHosts) attach(id string, attachment *nativeHostAttachment) {
	defer h.workers.Done()
	var client *RemoteRPCClient
	operation := func() error {
		if _, err := h.connections.Connect(h.ctx, id); err != nil {
			return err
		}
		transport, err := h.connections.RequireTransport(id)
		if err != nil {
			return err
		}
		client, err = h.installer.Connect(h.ctx, transport)
		if err != nil {
			return err
		}
		h.mu.Lock()
		closed := h.closed
		h.mu.Unlock()
		if closed {
			client.Close()
			return sshPromptError("RUNTIME_CLOSED", "SSH Workspace routing is closed.")
		}
		current, err := h.connections.RequireTransport(id)
		if err != nil || current != transport {
			client.Close()
			return sshPromptError("SSH_CONNECTION_STALE", "This SSH connection attempt is no longer current.")
		}
		stop := transport.OnClose(func() { client.Close() })
		client.OnClose(func() {
			stop()
			h.mu.Lock()
			if h.attachments[id] == attachment {
				delete(h.attachments, id)
			}
			h.mu.Unlock()
		})
		client.OnEventChecked(func(envelope c.RuntimeEventEnvelope) error {
			// Translate execution ownership while preserving the remote event cursor.
			event := envelope.Event
			if event.CloneProgress != nil {
				value := *event.CloneProgress
				value.Host = &c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &id}
				event.CloneProgress = &value
			}
			if event.AgentNavigation != nil {
				if err := h.projectAgentEvent(id, event.AgentNavigation); err != nil {
					return err
				}
			} else {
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
		if err := client.ResumeEvents(cursor, nil); err != nil {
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
	close(attachment.done)
	h.mu.Unlock()
}
func (h *NativeRemoteHosts) ConnectHost(ctx context.Context, id string) error {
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
func (h *NativeRemoteHosts) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.cancel()
	entries := []*nativeHostAttachment{}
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
