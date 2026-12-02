package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// RemoteChatExecutionCapability marks a Relay whose Chat service accepts
// adopted Threads and runs their Provider turns on the SSH host.
const RemoteChatExecutionCapability = "chat-execution"

// AdoptRemoteThread is the Relay side of the first send from an SSH Worktree.
// The desktop held the unsent Thread; from here the host owns its transcript and
// execution. A repeated adoption of the same Thread returns the current state so
// a desktop that lost the reply can finish its handoff.
func (service *ChatService) AdoptRemoteThread(input c.ChatRemoteAdoptInput) (*c.ChatThreadSnapshot, error) {
	if err := input.Valid(); err != nil {
		return nil, err
	}
	thread := input.Thread
	worktree, err := service.storage.GetWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	binding, err := service.storage.ResolveWorktreeBinding(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The Worktree is unavailable on this host.")
	}
	if thread.ProviderInstanceID != nil {
		if service.registry == nil {
			return nil, sshPromptError("PROVIDER_NOT_READY", "This host has no Provider Registry.")
		}
		config, err := service.registry.Config(*thread.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		if config == nil || !config.Enabled {
			return nil, sshPromptError("PROVIDER_NOT_READY", "The selected Provider is unavailable on this host.")
		}
	}
	// Keep identity, configuration and the draft with its revision; execution
	// state starts fresh on the host.
	thread.Status = "idle"
	thread.ComposerSubmissions = nil
	thread.FailedComposerMessageIDs = nil
	thread.MessageQueue = nil
	thread.ComposerBlock = ""
	thread.EditDraft = nil
	thread.UpdatedAt = chatNow()
	if thread.ModelOptions == nil {
		thread.ModelOptions = map[string]any{}
	}
	// The desktop places this Chat's Tab; the host keeps no Tab for it.
	thread.PlacedElsewhere = true
	if err := service.storage.AdoptChatThread(thread, input.Sequence); err != nil {
		return nil, err
	}
	return service.publish(thread.ID)
}

func newChatTab(id string, thread c.ChatThread) *c.ChatTab {
	return &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: thread.Title, Status: "ready", CreatedAt: thread.CreatedAt}, WorktreeID: thread.WorktreeID, ThreadID: thread.ID}
}

// chatTabForThread returns the Tab placing a Chat in a Worktree session.
// readyChatTabForThread is a Thread's Chat Tab once it is ready, not one
// still being created.
func readyChatTabForThread(session *c.WorktreeSession, thread string) *c.ChatTab {
	if chat := chatTabForThread(session, thread); chat != nil && chat.Status == "ready" {
		return chat
	}
	return nil
}

func chatTabForThread(session *c.WorktreeSession, thread string) *c.ChatTab {
	for _, item := range session.Tabs {
		if chat, ok := item.(*c.ChatTab); ok && chat.ThreadID == thread {
			return chat
		}
	}
	return nil
}

// AdoptChatThread inserts a Thread handed over by another host. Its first event
// continues after sequence so the new owner's snapshots supersede the ones the
// desktop already showed.
func (s *SQLiteStorage) AdoptChatThread(thread c.ChatThread, sequence int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		ctx := context.Background()
		owner, err := s.chatThreadWorktreeLocked(ctx, thread.ID)
		if err != nil {
			return err
		}
		if owner != "" && owner != thread.WorktreeID {
			return sshPromptError("CHAT_THREAD_ID_CONFLICT", "The Chat already belongs to another Worktree.")
		}
		if owner == "" {
			raw, err := json.Marshal(thread)
			if err != nil {
				return err
			}
			if _, err = s.conn.ExecContext(ctx, `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES(?,?,?,?)`, thread.ID, thread.WorktreeID, string(raw), thread.UpdatedAt); err != nil {
				return err
			}
			if _, err = s.conn.ExecContext(ctx, `INSERT INTO chat_events(sequence,event_id,thread_id,event_type,payload_json,created_at)
 VALUES(MAX(?+1,(SELECT COALESCE(MAX(sequence),0)+1 FROM chat_events)),?,?,'thread.adopted','{}',?)`, sequence, uuid.NewString(), thread.ID, thread.UpdatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// HandleHosted serves Chat requests from the desktop that hands Chats to this
// host, including the handover itself.
func (service *ChatService) HandleHosted(ctx context.Context, request c.Request) (any, error) {
	if request.Method == c.ChatRemoteAdoptMethod {
		var input c.ChatRemoteAdoptInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.AdoptRemoteThread(input)
	}
	return service.Handle(ctx, request)
}

// releaseAdoptedChatThread removes the desktop copy once its SSH host owns the
// Thread. Only an unsent copy in the expected Worktree may be removed.
func (s *SQLiteStorage) releaseAdoptedChatThread(id, worktree string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		_, err := s.conn.ExecContext(context.Background(), `DELETE FROM chat_threads WHERE thread_id=? AND worktree_id=?
 AND NOT EXISTS (SELECT 1 FROM chat_messages WHERE chat_messages.thread_id=chat_threads.thread_id)`, id, worktree)
		return err
	})
}

// RemoteChatExecution routes Chat operations for SSH Worktrees. An unsent
// Chat stays on the desktop so drafts survive while the host is offline; its
// first send hands it to the Relay, which then owns transcript and execution.
// The desktop keeps only the Tab that places it.
type RemoteChatExecution struct {
	local   *ChatService
	archive *RemoteChatArchive // Resolves and confirms the owning host.
	relay   func(context.Context, string) (*RemoteRPCClient, error)
	mu      sync.Mutex
	threads map[string]*sync.Mutex
}

func NewRemoteChatExecution(local *ChatService, archive *RemoteChatArchive, relay func(context.Context, string) (*RemoteRPCClient, error)) *RemoteChatExecution {
	return &RemoteChatExecution{local: local, archive: archive, relay: relay, threads: map[string]*sync.Mutex{}}
}

func (e *RemoteChatExecution) threadLock(id string) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	lock := e.threads[id]
	if lock == nil {
		lock = &sync.Mutex{}
		e.threads[id] = lock
	}
	return lock
}

// adoptsOnRequest lists requests that hand an unsent SSH Chat to its host.
func adoptsOnRequest(method string) bool {
	return method == "chat.turn.start" || method == "chat.attachments.importLocal"
}

// hostManaged reports a rename, archive or removal request. Restoring an
// archived Chat is resolved by RemoteChatArchive from the archive listing.
func hostManaged(request c.Request) bool {
	if request.Method != "chat.manage" {
		return false
	}
	var input c.ChatManageInput
	return json.Unmarshal(request.Params, &input) == nil && input.Action != "restore"
}

// Handle returns handled=false for Chats the desktop itself owns.
func (e *RemoteChatExecution) Handle(ctx context.Context, request c.Request) (any, bool, error) {
	if request.Method == "chat.thread.states" {
		return e.states(ctx, request)
	}
	if !c.IsRemoteChatExecutionMethod(request.Method) && request.Method != "chat.files.search" && !adoptsOnRequest(request.Method) && !hostManaged(request) {
		return nil, false, nil
	}
	var identity struct {
		ThreadID       string `json:"threadId"`
		ParentThreadID string `json:"parentThreadId"`
		WorktreeID     string `json:"worktreeId"`
	}
	if err := json.Unmarshal(request.Params, &identity); err != nil {
		return nil, false, nil
	}
	if c.IsRemoteChatAgentMethod(request.Method) {
		// Child agents belong to the host running their parent Chat.
		identity.ThreadID = identity.ParentThreadID
	}
	if identity.ThreadID == "" {
		return nil, false, nil
	}
	worktree, err := e.local.storage.chatThreadWorktree(ctx, identity.ThreadID)
	if err != nil {
		return nil, true, err
	}
	if worktree != "" {
		owner, err := e.archive.historyOwner(worktree)
		if err != nil || owner.host == "" {
			// A local Worktree's Chat needs no routing.
			return nil, err != nil, err
		}
		if value, held, err := e.handleDesktopHeld(ctx, request, identity.ThreadID, owner); held || err != nil {
			return value, true, err
		}
	}
	owner, err := e.archive.threadOwner(identity.ThreadID, identity.WorktreeID)
	if err != nil || owner.host == "" {
		return nil, err != nil, err
	}
	// A cached owner may predate a binding change; nothing is sent to a host
	// that no longer owns the Worktree. forward checks again after the reply.
	if err := e.archive.confirmOwner(owner); err != nil {
		return nil, true, err
	}
	value, err := e.routeAdopted(ctx, request, owner, identity.ThreadID)
	return value, true, err
}

// handleDesktopHeld serves an unsent Chat the desktop still holds for an SSH
// Worktree. The Thread lock keeps a draft write from landing on the local copy
// while it is being handed over. held=false means the handover finished first.
func (e *RemoteChatExecution) handleDesktopHeld(ctx context.Context, request c.Request, thread string, owner archiveOwner) (any, bool, error) {
	lock := e.threadLock(thread)
	lock.Lock()
	defer lock.Unlock()
	if worktree, err := e.local.storage.chatThreadWorktree(ctx, thread); err != nil || worktree == "" {
		return nil, false, err
	}
	if !adoptsOnRequest(request.Method) {
		value, err := e.local.Handle(ctx, request)
		return value, true, err
	}
	// Sending, or attaching a file the host must hold, hands the Chat over.
	if err := e.adopt(ctx, thread, owner); err != nil {
		return nil, true, err
	}
	value, err := e.routeAdopted(ctx, request, owner, thread)
	return value, true, err
}

// routeAdopted serves a request for a Chat its host owns.
func (e *RemoteChatExecution) routeAdopted(ctx context.Context, request c.Request, owner archiveOwner, thread string) (any, error) {
	switch request.Method {
	case "chat.files.search":
		var input struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return e.local.searchWorktreePaths(ctx, request.ID, owner.worktree, input.Query)
	case "chat.attachments.importLocal":
		var input c.ChatLocalAttachmentImport
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return e.uploadAttachment(ctx, owner, request.ID, input)
	case "chat.branch.create", "chat.version.select":
		return e.changeVersion(ctx, request, owner, thread)
	case "chat.manage":
		return e.manage(ctx, request, owner, thread)
	}
	if c.IsRemoteChatAgentMethod(request.Method) {
		// Agent results describe child Chats, not the parent identity.
		return e.forward(ctx, owner, request.ID, request.Method, request.Params, "")
	}
	return e.forward(ctx, owner, request.ID, request.Method, request.Params, thread)
}

// manage renames, archives or removes a Chat on its host. Archiving or removing
// also closes the desktop Tabs that show it, which the host does not hold.
func (e *RemoteChatExecution) manage(ctx context.Context, request c.Request, owner archiveOwner, thread string) (any, error) {
	var input c.ChatManageInput
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	value, err := e.forward(ctx, owner, request.ID, request.Method, request.Params, "")
	if err != nil {
		return nil, err
	}
	result := value.(*c.ChatManageResult)
	if result.Thread.ID != thread || result.Thread.WorktreeID != owner.worktree {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Chat.")
	}
	result.WorktreeSession = nil
	mirroredArchive := input.Action == c.ChatMirrorArchive && result.Thread.ArchivedAt != nil
	if input.Action != "archive" && input.Action != "remove" && !mirroredArchive {
		return result, nil
	}
	sessions := e.local.sessions
	sessions.mu.Lock()
	defer sessions.drainNotifications()
	defer sessions.mu.Unlock()
	// The archived Chat's own view goes with it.
	if view, err := sessions.viewForThreadLocked(owner.worktree, thread); err != nil {
		return nil, err
	} else if view != nil {
		e.local.storage.mu.Lock()
		err = e.local.storage.transaction(func() error {
			return e.local.storage.deleteWorktreeViewsLocked(ctx, []string{view.ViewID})
		})
		e.local.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		sessions.forgetViewsLocked([]string{view.ViewID}, true)
	}
	session, err := sessions.getWorktreeLocked(owner.worktree)
	if err != nil {
		return nil, err
	}
	result.WorktreeSession = session
	next := session
	for _, tab := range session.Tabs {
		match := false
		switch tab := tab.(type) {
		case *c.ChatTab:
			match = tab.ThreadID == thread
		case *c.SubagentTab:
			match = tab.ParentThreadID == thread
		}
		if match {
			if next, err = core.RemoveWorktreeTabFromSession(next, tab.TabIdentity().ID); err != nil {
				return nil, err
			}
		}
	}
	if next == session {
		return result, nil
	}
	e.local.storage.mu.Lock()
	err = e.local.storage.transaction(func() error {
		return e.local.storage.writeWorktreeSessionLocked(ctx, next, next.UpdatedAt)
	})
	e.local.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sessions.commitPersistedLocked(next)
	result.WorktreeSession = next
	return result, nil
}

// changeVersion runs a message edit, reply fork or version switch on the host,
// then applies the same Tab change to the desktop, which owns Tab placement.
// The desktop change is checked before the host changes anything.
func (e *RemoteChatExecution) changeVersion(ctx context.Context, request c.Request, owner archiveOwner, source string) (any, error) {
	var input struct {
		TabID, TargetGroupID, OperationID, VariantThreadID string
		Edit                                               json.RawMessage
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	fork := request.Method == "chat.branch.create" && (len(input.Edit) == 0 || string(input.Edit) == "null")
	target := input.OperationID
	if request.Method == "chat.version.select" {
		target = input.VariantThreadID
	}
	plan := func(session *c.WorktreeSession, thread c.ChatThread) (*c.WorktreeSession, error) {
		return planVersionTab(session, fork, input.TabID, input.TargetGroupID, source, thread)
	}
	session, err := e.local.sessions.GetWorktree(owner.worktree)
	if err != nil {
		return nil, err
	}
	// The host has not created the result yet; a valid placeholder checks placement.
	// A fork is a new Chat with its own view, so only its Tab identity is checked.
	if fork {
		if chatTabForThread(session, target) == nil && slices.ContainsFunc(session.Tabs, func(tab c.WorktreeTab) bool { return tab.TabIdentity().ID == input.TabID }) {
			return nil, errors.New("The target Tab Group or Tab is unavailable")
		}
	} else if _, err := plan(session, c.ChatThread{ID: target, WorktreeID: owner.worktree, Title: c.DefaultChatTitle, CreatedAt: chatNow()}); err != nil {
		return nil, err
	}
	value, err := e.forward(ctx, owner, request.ID, request.Method, request.Params, "")
	if err != nil {
		return nil, err
	}
	result := value.(*c.ChatTabCreateResult)
	if result.Snapshot.Thread.ID != target || result.Snapshot.Thread.WorktreeID != owner.worktree {
		return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Chat.")
	}
	result.Snapshot.Execution = c.ChatExecutionHostRun
	e.archive.remember(target, owner)
	sessions := e.local.sessions
	sessions.mu.Lock()
	defer sessions.drainNotifications()
	defer sessions.mu.Unlock()
	current, err := sessions.getWorktreeLocked(owner.worktree)
	if err != nil {
		return nil, err
	}
	if fork {
		view, err := sessions.viewForThreadLocked(owner.worktree, target)
		if err != nil {
			return nil, err
		}
		if view == nil {
			if view, err = sessions.newViewLocked(owner.worktree, target); err != nil {
				return nil, err
			}
			if view, err = insertChatTabFirst(view, newChatTab(input.TabID, result.Snapshot.Thread)); err != nil {
				return nil, err
			}
			sessions.putViewLocked(view)
		}
		if result.WorktreeSession, err = sessions.activateLocked(view); err != nil {
			return nil, err
		}
		return result, nil
	}
	next, err := plan(current, result.Snapshot.Thread)
	if err != nil {
		return nil, err
	}
	if next != nil {
		e.local.storage.mu.Lock()
		err = e.local.storage.transaction(func() error {
			return e.local.storage.writeWorktreeSessionLocked(ctx, next, chatNow())
		})
		e.local.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		sessions.commitPersistedLocked(next)
		current = next
	}
	result.WorktreeSession = current
	return result, nil
}

// planVersionTab returns the desktop session that shows target after a version
// change, or nil when a retried operation already shows it. A fork opens a new
// Tab in group; an edit or version switch rebinds the Tab showing source.
func planVersionTab(session *c.WorktreeSession, fork bool, tab, group, source string, target c.ChatThread) (*c.WorktreeSession, error) {
	if shown := chatTabForThread(session, target.ID); shown != nil {
		if fork || chatTabForThread(session, source) == nil && (tab == "" || shown.ID == tab) {
			return nil, nil
		}
	}
	if fork {
		next, err := core.InsertWorktreeTab(session, newChatTab(tab, target), group)
		if err == nil && next == session {
			err = errors.New("The target Tab Group or Tab is unavailable")
		}
		return next, err
	}
	next, rebound, err := rebindChatTab(session, tab, source, target.ID)
	if err != nil {
		return nil, err
	}
	rebound.Title = target.Title
	return next, nil
}

// adopt hands the unsent desktop Chat to its host and releases the local copy.
// Every step can be retried: adoption returns the existing Thread, and the host
// deduplicates a following turn by its command ID.
func (e *RemoteChatExecution) adopt(ctx context.Context, id string, owner archiveOwner) error {
	snapshot, err := e.local.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return err
	}
	thread := snapshot.Thread
	// Files attached before host-run Chats existed live on the desktop.
	if chatDocumentHasAttachments(thread.DraftDocument) {
		return sshPromptError("REMOTE_METHOD_UNAVAILABLE", "Remove the attachments from this draft and add them again to send it to the SSH host.")
	}
	if native, err := e.local.storage.readChatNativeSession(thread.ID); err != nil {
		return err
	} else if native != nil {
		return sshPromptError("REMOTE_EXECUTION_REQUIRED", "This Chat already has a Provider session on the desktop.")
	}
	client, err := e.relay(ctx, owner.host)
	if err != nil {
		return err
	}
	if !relaySupports(client, RemoteChatExecutionCapability) {
		return sshPromptError("REMOTE_RELAY_UPGRADE_REQUIRED", "Update the SSH service before using this Chat.")
	}
	input := c.ChatRemoteAdoptInput{Thread: thread, Sequence: snapshot.SnapshotSequence}
	if err := input.Valid(); err != nil {
		return sshPromptError("CHAT_REMOTE_ADOPT_UNAVAILABLE", err.Error())
	}
	params, err := json.Marshal(input)
	if err != nil {
		return err
	}
	if _, err := e.forward(ctx, owner, uuid.NewString(), c.ChatRemoteAdoptMethod, params, thread.ID); err != nil {
		return err
	}
	if err := e.local.storage.releaseAdoptedChatThread(thread.ID, owner.worktree); err != nil {
		return err
	}
	e.archive.remember(thread.ID, owner)
	return nil
}

// forward sends one Chat operation to the owning host and admits only results
// for that Chat in that Worktree.
func (e *RemoteChatExecution) forward(ctx context.Context, owner archiveOwner, id, method string, params json.RawMessage, thread string) (any, error) {
	client, err := e.relay(ctx, owner.host)
	if err != nil {
		return nil, err
	}
	timeout := 90 * time.Second
	browserRegistered := false
	if method == "chat.turn.start" && e.local.browserHost != nil && relaySupports(client, RemoteBrowserCapability) {
		browserRegistered = client.registerBrowserRoute(id, e.browserRoute(client, owner, thread))
	}
	value, err := client.Request(ctx, method, params, RemoteRPCOptions{Timeout: &timeout, ID: &id})
	if browserRegistered && err != nil {
		client.forgetBrowserRoute(id)
	}
	if err != nil {
		return nil, err
	}
	if err := e.archive.confirmOwner(owner); err != nil {
		return nil, err
	}
	check := func(snapshot *c.ChatThreadSnapshot) error {
		if snapshot == nil {
			return nil
		}
		if snapshot.Thread.ID != thread || snapshot.Thread.WorktreeID != owner.worktree {
			return sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Chat.")
		}
		snapshot.Execution = c.ChatExecutionHostRun
		return nil
	}
	switch result := value.(type) {
	case *c.ChatThreadSnapshot:
		return result, check(result)
	case *c.ChatTurnStartResult:
		return result, check(result.Snapshot)
	}
	return value, nil
}

func relaySupports(client *RemoteRPCClient, capability string) bool {
	hello := client.Hello()
	return hello != nil && slices.Contains(hello.Capabilities, capability)
}

// states answers desktop-held Threads locally and asks each host for the rest,
// preserving the requested order.
func (e *RemoteChatExecution) states(ctx context.Context, request c.Request) (any, bool, error) {
	var input struct {
		ThreadIDs []string `json:"threadIds"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, false, nil
	}
	remote := map[archiveOwner][]string{}
	hosted := map[string]bool{}
	for _, id := range input.ThreadIDs {
		worktree, err := e.local.storage.chatThreadWorktree(ctx, id)
		if err != nil {
			return nil, true, err
		}
		if worktree != "" {
			continue
		}
		owner, err := e.archive.threadOwner(id, "")
		if err != nil {
			return nil, true, err
		}
		if owner.host != "" {
			remote[owner] = append(remote[owner], id)
			hosted[id] = true
		}
	}
	if len(remote) == 0 {
		return nil, false, nil
	}
	values := map[string]c.ChatThread{}
	var localIDs []string
	for _, id := range input.ThreadIDs {
		if !hosted[id] {
			localIDs = append(localIDs, id)
		}
	}
	if len(localIDs) > 0 {
		params, _ := json.Marshal(map[string][]string{"threadIds": localIDs})
		value, err := e.local.Handle(ctx, c.Request{Kind: "request", ID: request.ID, Method: request.Method, Params: params})
		if err != nil {
			return nil, true, err
		}
		for _, thread := range value.([]c.ChatThread) {
			values[thread.ID] = thread
		}
	}
	for owner, ids := range remote {
		params, _ := json.Marshal(map[string][]string{"threadIds": ids})
		value, err := e.forward(ctx, owner, request.ID+":"+owner.host, request.Method, params, "")
		if err != nil {
			return nil, true, err
		}
		for _, thread := range value.([]c.ChatThread) {
			if thread.WorktreeID != owner.worktree || !slices.Contains(ids, thread.ID) {
				return nil, true, sshPromptError("WORKTREE_HOST_MISMATCH", "The SSH host returned a different Chat.")
			}
			values[thread.ID] = thread
		}
	}
	result := make([]c.ChatThread, 0, len(input.ThreadIDs))
	for _, id := range input.ThreadIDs {
		if thread, ok := values[id]; ok {
			result = append(result, thread)
		}
	}
	return result, true, nil
}

// hostOwns reports whether host runs the Chat: its Worktree is bound to that
// host and the desktop holds no Thread with the same identity.
func (e *RemoteChatExecution) hostOwns(host, worktree, thread string) (archiveOwner, bool) {
	owner, err := e.archive.historyOwner(worktree)
	if err != nil || owner.host != host {
		return owner, false
	}
	held, err := e.local.storage.chatThreadWorktree(context.Background(), thread)
	return owner, err == nil && held == ""
}

// AcceptHostChatEvent admits a Relay Chat update only for a Chat that host runs.
func (e *RemoteChatExecution) AcceptHostChatEvent(host string, event *c.ChatUpdatedEvent) bool {
	if event == nil || event.ThreadID == "" || event.Thread.ID != event.ThreadID || event.Thread.WorktreeID != event.WorktreeID {
		return false
	}
	owner, owns := e.hostOwns(host, event.WorktreeID, event.ThreadID)
	if owns {
		e.archive.remember(event.ThreadID, owner)
	}
	return owns
}

// AcceptHostAgentEvent admits a child-agent update only when its parent Chat
// runs on that host.
func (e *RemoteChatExecution) AcceptHostAgentEvent(host string, event *c.ChatAgentUpdatedEvent) bool {
	if event == nil || event.ThreadID == "" {
		return false
	}
	_, owns := e.hostOwns(host, event.WorktreeID, event.ThreadID)
	return owns
}

func chatDocumentHasAttachments(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var doc chatAttachments
	return json.Unmarshal(raw, &doc) == nil && len(doc.Images)+len(doc.Files) > 0
}

// remoteAttachmentUploads holds files a desktop is sending to this host until
// it commits them. Uploads are bounded in number and expire when abandoned.
type remoteAttachmentUploads struct {
	mu    sync.Mutex
	items map[string]*remoteAttachmentUpload
}

type remoteAttachmentUpload struct {
	thread  string
	size    int
	data    []byte
	touched time.Time
}

const maxRemoteAttachmentUploads = 4

func (service *ChatService) uploadAttachmentChunk(input c.ChatAttachmentUploadChunk) error {
	if !input.Valid() {
		return errors.New("invalid Chat attachment chunk")
	}
	u := &service.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	for id, item := range u.items {
		if now.Sub(item.touched) > 10*time.Minute {
			delete(u.items, id)
		}
	}
	item := u.items[input.UploadID]
	if item == nil {
		if input.Offset != 0 {
			return sshPromptError("CHAT_ATTACHMENT_UPLOAD_LOST", "The attachment upload was interrupted. Add the file again.")
		}
		if len(u.items) >= maxRemoteAttachmentUploads {
			return sshPromptError("REMOTE_BUSY", "Too many attachments are uploading. Try again shortly.")
		}
		if u.items == nil {
			u.items = map[string]*remoteAttachmentUpload{}
		}
		item = &remoteAttachmentUpload{thread: input.ThreadID, size: input.Size}
		u.items[input.UploadID] = item
	}
	switch {
	case item.thread != input.ThreadID || item.size != input.Size:
		return errors.New("Chat attachment upload ownership mismatch")
	case input.Offset < len(item.data):
		// A retried chunk the host already holds.
	case input.Offset == len(item.data):
		item.data = append(item.data, input.Data...)
	default:
		return sshPromptError("CHAT_ATTACHMENT_UPLOAD_LOST", "The attachment upload was interrupted. Add the file again.")
	}
	item.touched = now
	return nil
}

func (service *ChatService) commitAttachmentUpload(input c.ChatAttachmentUploadCommit) (*c.ChatAttachment, error) {
	u := &service.uploads
	u.mu.Lock()
	item := u.items[input.UploadID]
	if item == nil || item.thread != input.ThreadID || len(item.data) != input.Size {
		u.mu.Unlock()
		return nil, sshPromptError("CHAT_ATTACHMENT_UPLOAD_LOST", "The attachment upload was interrupted. Add the file again.")
	}
	delete(u.items, input.UploadID)
	u.mu.Unlock()
	return service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: input.ThreadID, BatchID: input.BatchID, Replacement: input.Replacement, SeparateMessage: input.SeparateMessage, Name: input.Name, Data: item.data})
}

// uploadAttachment sends one desktop file to the host owning the Chat.
func (e *RemoteChatExecution) uploadAttachment(ctx context.Context, owner archiveOwner, requestID string, input c.ChatLocalAttachmentImport) (any, error) {
	if len(input.Data) == 0 || len(input.Data) > c.ChatFileAttachmentLimit {
		return nil, errors.New("invalid Chat attachment")
	}
	upload := uuid.NewString()
	for offset := 0; offset < len(input.Data); offset += c.ChatImageRelayChunkBytes {
		end := min(offset+c.ChatImageRelayChunkBytes, len(input.Data))
		chunk, err := json.Marshal(c.ChatAttachmentUploadChunk{ThreadID: input.ThreadID, UploadID: upload, Offset: offset, Size: len(input.Data), Data: input.Data[offset:end]})
		if err != nil {
			return nil, err
		}
		if _, err := e.forward(ctx, owner, requestID+":chunk:"+strconv.Itoa(offset), c.ChatAttachmentUploadChunkMethod, chunk, input.ThreadID); err != nil {
			return nil, err
		}
	}
	commit, err := json.Marshal(c.ChatAttachmentUploadCommit{ThreadID: input.ThreadID, UploadID: upload, BatchID: input.BatchID, Replacement: input.Replacement, SeparateMessage: input.SeparateMessage, Name: input.Name, Size: len(input.Data)})
	if err != nil {
		return nil, err
	}
	return e.forward(ctx, owner, requestID, c.ChatAttachmentUploadCommitMethod, commit, input.ThreadID)
}
