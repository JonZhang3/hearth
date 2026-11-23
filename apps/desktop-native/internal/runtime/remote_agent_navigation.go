package runtime

import (
	"context"
	"encoding/json"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

func (h *NativeRemoteHosts) requestAgentRefresh(host string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.attachments[host]; a != nil {
		select {
		case a.refresh <- struct{}{}:
		default:
		}
	}
}

func (h *NativeRemoteHosts) forgetWorkspaceAgents(ids []string) {
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	for _, id := range ids {
		for _, rows := range h.remoteRows {
			for key, w := range rows {
				if w.WorkspaceID == id {
					delete(rows, key)
				}
			}
		}
		if h.navigation != nil {
			h.navigation.ForgetWorkspace(id)
		}
	}
}

func (h *NativeRemoteHosts) currentAttachment(host string, a *nativeHostAttachment) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed && h.attachments[host] == a
}

func (h *NativeRemoteHosts) receiveAgentEvent(host string, a *nativeHostAttachment, e c.RuntimeEventEnvelope) error {
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	if !h.currentAttachment(host, a) || e.Sequence <= a.snapshotSequence {
		return nil
	}
	if a.reading {
		a.duringRead = append(a.duringRead, e)
	}
	return h.projectAgentEvent(host, e.Event.AgentNavigation)
}

// A snapshot can arrive after newer events on the same channel. Fold those
// changes into the active set before replacing this host's projection.
func (h *NativeRemoteHosts) refreshAgentNavigation(ctx context.Context, host string, a *nativeHostAttachment, client *RemoteRPCClient) error {
	h.agentMu.Lock()
	a.reading = true
	h.agentMu.Unlock()
	value, err := client.Request(ctx, "workspaceSession.agentSnapshot", json.RawMessage(`{}`), RemoteRPCOptions{})
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	newer := a.duringRead
	a.reading = false
	a.duringRead = nil
	if err != nil || !h.currentAttachment(host, a) {
		return err
	}
	snapshot := value.(*c.AgentNavigationSnapshot)
	if snapshot.RuntimeInstanceID != client.Hello().Incarnation {
		return sshPromptError("REMOTE_PROTOCOL_ERROR", "The Agent snapshot belongs to another Relay.")
	}
	items := map[string]c.WorkspaceAgentSummary{}
	for _, item := range snapshot.Items {
		items[item.Key()] = item
	}
	for _, event := range newer {
		if event.Sequence <= snapshot.Sequence {
			continue
		}
		applyHostAgentChanges(items, event.Event.AgentNavigation.Changes)
	}
	changes := []c.AgentNavigationChange{}
	active := true
	for key, w := range h.remoteRows[host] {
		if _, ok := items[key]; !ok {
			changes = append(changes, c.AgentNavigationChange{Operation: "remove", Key: key, WorkspaceID: w.WorkspaceID})
		}
	}
	for _, item := range items {
		changes = append(changes, c.AgentNavigationChange{Operation: "upsert", Summary: &item, Active: &active})
	}
	if err := h.projectAgentEvent(host, &c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: changes}); err != nil {
		return err
	}
	a.snapshotSequence = snapshot.Sequence
	return nil
}

func (h *NativeRemoteHosts) watchAgentNavigation(host string, a *nativeHostAttachment, client *RemoteRPCClient) {
	defer h.workers.Done()
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	detach := client.OnClose(cancel)
	defer detach()
	for !client.IsClosed() && ctx.Err() == nil {
		if err := h.refreshAgentNavigation(ctx, host, a, client); err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			case <-a.refresh:
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-a.refresh:
		}
	}
}

func applyHostAgentChanges(items map[string]c.WorkspaceAgentSummary, changes []c.AgentNavigationChange) {
	for _, change := range changes {
		switch change.Operation {
		case "upsert":
			if *change.Active {
				items[change.Summary.Key()] = *change.Summary
			} else {
				delete(items, change.Summary.Key())
			}
		case "remove":
			if items[change.Key].WorkspaceID == change.WorkspaceID {
				delete(items, change.Key)
			}
		case "invalidate":
			for key, item := range items {
				if item.WorkspaceID == change.WorkspaceID {
					delete(items, key)
				}
			}
		}
	}
}

// A dropped channel cannot attest that a previously observed execution is still live.
func (h *NativeRemoteHosts) unconfirmHostAgents(host string) {
	active, live := true, false
	changes := []c.AgentNavigationChange{}
	for _, item := range h.remoteRows[host] {
		if item.ExecutionLive != nil && *item.ExecutionLive {
			item.ExecutionLive = &live
			changes = append(changes, c.AgentNavigationChange{Operation: "upsert", Active: &active, Summary: &item})
		}
	}
	if len(changes) > 0 {
		_ = h.projectAgentEvent(host, &c.AgentNavigationEvent{Type: "agent.navigation.changed", EventID: uuid.NewString(), CreatedAt: chatNow(), Changes: changes})
	}
}
