package runtime

import (
	"context"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (a *RemoteChatArchive) historyOwner(workspace string) (archiveOwner, error) {
	if workspace == "" || workspace == "standalone" {
		return archiveOwner{}, nil
	}
	binding, err := a.local.storage.ResolveWorkspaceBinding(workspace)
	if err != nil {
		return archiveOwner{}, err
	}
	if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
		return archiveOwner{}, nil
	}
	return archiveOwner{host: *binding.Host.ConnectionProfileID, workspace: workspace}, nil
}

func (a *RemoteChatArchive) requestHistory(ctx context.Context, owner archiveOwner, method string, params json.RawMessage) (any, error) {
	client, err := a.relay(ctx, owner.host)
	if err != nil {
		return nil, err
	}
	value, err := client.Request(ctx, method, params, RemoteRPCOptions{})
	if err != nil {
		return nil, err
	}
	return value, a.confirmOwner(owner)
}

// confirmOwner rejects a Relay reply when the Workspace changed hosts while the
// request was in flight.
func (a *RemoteChatArchive) confirmOwner(owner archiveOwner) error {
	current, err := a.historyOwner(owner.workspace)
	if err != nil {
		return err
	}
	if current != owner {
		return sshPromptError("WORKSPACE_HOST_MISMATCH", "The selected host no longer owns this Workspace.")
	}
	return nil
}

// ReadHistory keeps remote cursors opaque and checks that every row belongs to
// the same Workspace before admitting it to desktop navigation.
func (a *RemoteChatArchive) ReadHistory(ctx context.Context, navigation *AgentNavigation, input c.AgentHistoryRead) (c.AgentHistoryResult, error) {
	if !input.Valid() {
		return c.AgentHistoryResult{}, errors.New("invalid Workspace history cursor")
	}
	owner, err := a.historyOwner(input.WorkspaceID)
	if err != nil {
		return c.AgentHistoryResult{}, err
	}
	if owner.host == "" {
		return navigation.History(ctx, input)
	}
	params, _ := json.Marshal(input)
	raw, err := a.requestHistory(ctx, owner, "workspaceSession.agentHistory", params)
	if err != nil {
		return c.AgentHistoryResult{}, err
	}
	result := raw.(*c.AgentHistoryResult)
	next := c.AgentHistoryRead{WorkspaceID: result.WorkspaceID, Cursor: result.NextCursor}
	if result.WorkspaceID != owner.workspace || !next.Valid() {
		return c.AgentHistoryResult{}, errors.New("SSH Relay returned a different Workspace or invalid history cursor")
	}
	session, err := a.local.sessions.GetWorkspace(owner.workspace)
	if err != nil {
		return c.AgentHistoryResult{}, err
	}
	client, err := a.relay(ctx, owner.host)
	hostRun := err == nil && relaySupports(client, RemoteChatExecutionCapability)
	for i := range result.Items {
		item := &result.Items[i]
		if item.WorkspaceID != owner.workspace || item.Kind != "chat" || item.ThreadID == "" {
			return c.AgentHistoryResult{}, errors.New("SSH Relay returned a Chat belonging to another Workspace")
		}
		projectRemoteHistoryChat(item, session, hostRun)
	}
	navigation.mu.Lock()
	result.RuntimeInstanceID = navigation.chats.events.Watermark().RuntimeInstanceID
	result.Sequence = navigation.sequence
	navigation.mu.Unlock()
	return *result, nil
}

// The Relay owns transcript history. The desktop owns tab placement. A Relay
// that runs Chats keeps its archive and edit actions; older Relays only serve
// read-only history.
func projectRemoteHistoryChat(item *c.WorkspaceAgentSummary, session *c.WorkspaceSession, hostRun bool) {
	if !hostRun {
		item.CanArchive = nil
		item.ReadOnly = true
	}
	item.TabID = nil
	for _, tab := range session.Tabs {
		if chat, ok := tab.(*c.ChatTab); ok && chat.ThreadID == item.ThreadID {
			item.TabID = &chat.ID
			break
		}
	}
}

// A desktop-owned thread can have a tab in an SSH Workspace. Its stored
// ownership takes precedence over routing by the Workspace alone.
func (a *RemoteChatArchive) historyThreadOwner(ctx context.Context, workspace, thread string) (archiveOwner, error) {
	if thread == "" {
		return archiveOwner{}, errors.New("Chat thread identity required")
	}
	localWorkspace, err := a.local.storage.chatThreadWorkspace(ctx, thread)
	if err != nil {
		return archiveOwner{}, err
	}
	if localWorkspace != "" {
		if workspace != "" && workspace != localWorkspace {
			return archiveOwner{}, sshPromptError("WORKSPACE_HOST_MISMATCH", "The selected Workspace does not own this Chat.")
		}
		return archiveOwner{}, nil
	}
	if workspace == "" {
		// A read without a Workspace finds a host-run Chat by its Tab placement.
		return a.threadOwner(thread, "")
	}
	return a.historyOwner(workspace)
}

func (a *RemoteChatArchive) handleHistoryChat(ctx context.Context, request c.Request) (any, bool, error) {
	var input c.ChatTabOpenInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, true, err
	}
	owner, err := a.historyThreadOwner(ctx, input.WorkspaceID, input.ThreadID)
	if err != nil || owner.host == "" {
		return nil, err != nil, err
	}
	params := map[string]json.RawMessage{}
	if request.Method == "chat.thread.get" {
		if err := json.Unmarshal(request.Params, &params); err != nil {
			return nil, true, err
		}
	}
	params["workspaceId"], _ = json.Marshal(owner.workspace)
	params["threadId"], _ = json.Marshal(input.ThreadID)
	raw, _ := json.Marshal(params)
	value, err := a.requestHistory(ctx, owner, "chat.thread.get", raw)
	if err != nil {
		return nil, true, err
	}
	snapshot := value.(*c.ChatThreadSnapshot)
	if snapshot.Thread.WorkspaceID != owner.workspace || snapshot.Thread.ID != input.ThreadID || snapshot.Thread.ArchivedAt != nil {
		return nil, true, sshPromptError("CHAT_THREAD_NOT_FOUND", "The Chat is unavailable in this Workspace.")
	}
	if client, err := a.relay(ctx, owner.host); err == nil && relaySupports(client, RemoteChatExecutionCapability) {
		// The host runs this Chat; it is not a read-only transcript.
		snapshot.Execution = c.ChatExecutionHostRun
		a.remember(input.ThreadID, owner)
	} else {
		snapshot.Execution = c.ChatExecutionHostHistory
	}
	if request.Method == "chat.thread.get" {
		return snapshot, true, nil
	}
	if input.TabID == "" || input.TargetGroupID == "" || input.OpenMode != "preview" && input.OpenMode != "pinned" {
		return nil, true, errors.New("invalid Chat tab open request")
	}
	a.local.sessions.mu.Lock()
	defer a.local.sessions.drainNotifications()
	defer a.local.sessions.mu.Unlock()
	workspace, err := a.local.storage.GetWorkspace(owner.workspace)
	if err != nil {
		return nil, true, err
	}
	if workspace == nil || workspace.Availability != "available" {
		return nil, true, sshPromptError("WORKSPACE_NOT_AVAILABLE", "The selected Workspace is unavailable.")
	}
	current, err := a.historyOwner(owner.workspace)
	if err != nil || current != owner {
		return nil, true, sshPromptError("WORKSPACE_HOST_MISMATCH", "The selected host no longer owns this Workspace.")
	}
	result, err := a.local.openChatSnapshotLocked(input, snapshot)
	return result, true, err
}

func (a *RemoteChatArchive) handleHistoryImage(ctx context.Context, request c.Request) (any, bool, error) {
	var input c.ChatImageReadInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, true, err
	}
	owner, err := a.historyThreadOwner(ctx, input.WorkspaceID, input.ThreadID)
	if err != nil || owner.host == "" {
		return nil, err != nil, err
	}
	part := c.ChatImageChunkInput{ChatImageReadInput: input}
	if !part.Valid() {
		return nil, true, errors.New("invalid Chat image reference")
	}
	image := make([]byte, 0, input.Image.SizeBytes)
	for part.Offset < input.Image.SizeBytes {
		raw, _ := json.Marshal(part)
		result, err := a.requestHistory(ctx, owner, "chat.attachments.readImageChunk", raw)
		if err != nil {
			return nil, true, err
		}
		data := result.([]byte)
		if len(data) != min(c.ChatImageRelayChunkBytes, input.Image.SizeBytes-part.Offset) {
			return nil, true, errors.New("SSH Relay returned an incomplete Chat image")
		}
		image = append(image, data...)
		part.Offset += len(data)
	}
	return image, true, nil
}
