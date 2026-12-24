package runtime

import (
	"context"
	"encoding/json"
	"errors"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func (a *RemoteChatArchive) historyOwner(worktree string) (archiveOwner, error) {
	if worktree == "" || worktree == "standalone" {
		return archiveOwner{}, nil
	}
	binding, err := a.local.storage.ResolveWorktreeBinding(worktree)
	if err != nil {
		return archiveOwner{}, err
	}
	if binding.Host.Kind != "ssh" || binding.Host.ConnectionProfileID == nil {
		return archiveOwner{}, nil
	}
	return archiveOwner{host: *binding.Host.ConnectionProfileID, worktree: worktree}, nil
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

// confirmOwner rejects a Relay reply when the Worktree changed hosts while the
// request was in flight.
func (a *RemoteChatArchive) confirmOwner(owner archiveOwner) error {
	current, err := a.historyOwner(owner.worktree)
	if err != nil {
		return err
	}
	if current != owner {
		return sshPromptError("WORKTREE_HOST_MISMATCH", "The selected host no longer owns this Worktree.")
	}
	return nil
}

// ReadHistory keeps remote cursors opaque and checks that every row of an SSH
// Worktree's history belongs to that Worktree before admitting it to desktop
// navigation.
func (a *RemoteChatArchive) ReadHistory(ctx context.Context, navigation *ChatNavigation, input c.ChatListRead) (c.ChatListResult, error) {
	if !input.Valid() {
		return c.ChatListResult{}, errors.New("invalid Chat history cursor")
	}
	// A Project's history lists the Chats this desktop keeps; an SSH host
	// keeps those of the Worktrees it runs.
	if input.ProjectID != "" {
		return navigation.History(ctx, input)
	}
	owner, err := a.historyOwner(input.WorktreeID)
	if err != nil {
		return c.ChatListResult{}, err
	}
	if owner.host == "" {
		return navigation.History(ctx, input)
	}
	relay := a.relay
	if input.ConnectedOnly {
		relay = a.connected
	}
	client, err := relay(ctx, owner.host)
	if err != nil {
		return c.ChatListResult{}, err
	}
	input.ConnectedOnly = false
	params, _ := json.Marshal(input)
	raw, err := client.Request(ctx, "chatNavigation.list", params, RemoteRPCOptions{})
	if err != nil {
		return c.ChatListResult{}, err
	}
	if err := a.confirmOwner(owner); err != nil {
		return c.ChatListResult{}, err
	}
	result := raw.(*c.ChatListResult)
	next := c.ChatListRead{WorktreeID: result.WorktreeID, Cursor: result.NextCursor}
	if result.WorktreeID != owner.worktree || !next.Valid() {
		return c.ChatListResult{}, errors.New("SSH Relay returned a different Worktree or invalid history cursor")
	}
	session, err := a.local.sessions.GetWorktree(owner.worktree)
	if err != nil {
		return c.ChatListResult{}, err
	}
	hostRun := relaySupports(client, RemoteChatExecutionCapability)
	for i := range result.Items {
		item := &result.Items[i]
		if item.WorktreeID != owner.worktree || item.Kind != "chat" || item.ThreadID == "" {
			return c.ChatListResult{}, errors.New("SSH Relay returned a Chat belonging to another Worktree")
		}
		projectRemoteHistoryChat(item, session, hostRun)
		// A listed Chat can be renamed, archived or removed without a Tab that
		// names its host.
		a.remember(item.ThreadID, owner)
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
func projectRemoteHistoryChat(item *c.ChatSummary, session *c.ChatView, hostRun bool) {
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

// A desktop-owned thread can have a tab in an SSH Worktree. Its stored
// ownership takes precedence over routing by the Worktree alone.
func (a *RemoteChatArchive) historyThreadOwner(ctx context.Context, worktree, thread string) (archiveOwner, error) {
	if thread == "" {
		return archiveOwner{}, errors.New("Chat thread identity required")
	}
	localWorktree, err := a.local.storage.chatThreadWorktree(ctx, thread)
	if err != nil {
		return archiveOwner{}, err
	}
	if localWorktree != "" {
		if worktree != "" && worktree != localWorktree {
			return archiveOwner{}, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected Worktree does not own this Chat.")
		}
		return archiveOwner{}, nil
	}
	if worktree == "" {
		// A read without a Worktree finds a host-run Chat by its Tab placement.
		return a.threadOwner(thread, "")
	}
	return a.historyOwner(worktree)
}

func (a *RemoteChatArchive) handleHistoryChat(ctx context.Context, request c.Request) (any, bool, error) {
	var input c.ChatTabOpenInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, true, err
	}
	owner, err := a.historyThreadOwner(ctx, input.WorktreeID, input.ThreadID)
	if err != nil || owner.host == "" {
		return nil, err != nil, err
	}
	params := map[string]json.RawMessage{}
	if request.Method == "chat.thread.get" {
		if err := json.Unmarshal(request.Params, &params); err != nil {
			return nil, true, err
		}
	}
	params["worktreeId"], _ = json.Marshal(owner.worktree)
	params["threadId"], _ = json.Marshal(input.ThreadID)
	raw, _ := json.Marshal(params)
	value, err := a.requestHistory(ctx, owner, "chat.thread.get", raw)
	if err != nil {
		return nil, true, err
	}
	snapshot := value.(*c.ChatThreadSnapshot)
	if snapshot.Thread.WorktreeID != owner.worktree || snapshot.Thread.ID != input.ThreadID || snapshot.Thread.ArchivedAt != nil {
		return nil, true, sshPromptError("CHAT_THREAD_NOT_FOUND", "The Chat is unavailable in this Worktree.")
	}
	if client, err := a.relay(ctx, owner.host); err == nil && relaySupports(client, RemoteChatExecutionCapability) {
		// The host runs this Chat; it is not a read-only transcript.
		snapshot.Execution = c.ChatExecutionHostRun
		a.remember(input.ThreadID, owner)
		a.rememberSideChats(snapshot, owner)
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
	worktree, err := a.local.storage.GetWorktree(owner.worktree)
	if err != nil {
		return nil, true, err
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, true, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
	}
	current, err := a.historyOwner(owner.worktree)
	if err != nil || current != owner {
		return nil, true, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected host no longer owns this Worktree.")
	}
	result, err := a.local.openChatSnapshotLocked(input, snapshot)
	return result, true, err
}

func (a *RemoteChatArchive) handleHistoryImage(ctx context.Context, request c.Request) (any, bool, error) {
	var input c.ChatImageReadInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, true, err
	}
	owner, err := a.historyThreadOwner(ctx, input.WorktreeID, input.ThreadID)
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
