package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// RemoteChatExecutionCapability marks a Relay whose Chat service accepts
// adopted Threads and runs their Provider turns on the SSH host.
const RemoteChatExecutionCapability = "chat-execution"

// RemoteAttachmentFileCapability marks a Relay that names a staging file for an
// attachment too large for its own channel.
const RemoteAttachmentFileCapability = "chat-attachment-files"

// RemoteChatComposerCapability marks a Relay that answers
// c.IsRemoteChatComposerMethod for the Chats it runs.
const RemoteChatComposerCapability = "chat-composer"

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
	return &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: id, Kind: "chat", Title: thread.Title, Status: "ready", CreatedAt: thread.CreatedAt}, WorktreeID: thread.WorktreeID, ThreadID: thread.ID}
}

// chatTabForThread returns the Tab placing a Chat in a Worktree session.
// readyChatTabForThread is a Thread's Chat Tab once it is ready, not one
// still being created.
func readyChatTabForThread(session *c.ChatView, thread string) *c.ChatTab {
	if chat := chatTabForThread(session, thread); chat != nil && chat.Status == "ready" {
		return chat
	}
	return nil
}

func chatTabForThread(session *c.ChatView, thread string) *c.ChatTab {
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
			if err = s.insertChatThreadLocked(ctx, &thread, string(raw), thread.UpdatedAt); err != nil {
				return err
			}
			if _, err = s.advanceChatRevisionLocked(ctx, thread.ID, sequence+1); err != nil {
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
	if err := service.keepDesktopChoices(request.Params); err != nil {
		return nil, err
	}
	return service.Handle(ctx, request)
}

// keepDesktopChoices keeps the desktop's settings with the Chat, so they also
// govern the messages this host sends by itself.
func (service *ChatService) keepDesktopChoices(params json.RawMessage) error {
	var choices c.ChatRemoteChoices
	if json.Unmarshal(params, &choices) != nil || choices.ThreadID == "" || choices.SuggestionsOff == nil {
		return nil
	}
	service.storage.mu.Lock()
	thread, err := service.storage.chatThreadLocked(choices.ThreadID)
	service.storage.mu.Unlock()
	if err != nil || thread.SuggestionsOff == *choices.SuggestionsOff {
		return err
	}
	if err := service.storage.mutateChat(choices.ThreadID, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.SuggestionsOff = *choices.SuggestionsOff
		return nil
	}); err != nil {
		return err
	}
	_, err = service.publish(choices.ThreadID)
	return err
}

// withDesktopChoices adds the desktop's settings to a request that can start a
// Turn on the host.
func (e *RemoteChatExecution) withDesktopChoices(params json.RawMessage) (json.RawMessage, error) {
	var input map[string]json.RawMessage
	if err := json.Unmarshal(params, &input); err != nil {
		return nil, err
	}
	input["suggestionsOff"] = json.RawMessage(strconv.FormatBool(!e.local.suggestionsEnabled()))
	return json.Marshal(input)
}

// releaseAdoptedChatThread removes the desktop copy once its SSH host owns the
// Thread. Only an unsent copy in the expected Worktree may be removed.
func (s *SQLiteStorage) releaseAdoptedChatThread(id, worktree string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	draft, err := s.draftChatLocked(context.Background())
	if err != nil {
		return err
	}
	if err := s.transaction(func() error {
		_, err := s.conn.ExecContext(context.Background(), `DELETE FROM chat_threads WHERE thread_id=? AND chat_id IN (SELECT id FROM chats WHERE worktree_id=?)
 AND NOT EXISTS (SELECT 1 FROM chat_messages WHERE chat_messages.thread_id=chat_threads.thread_id)`, id, worktree)
		return err
	}); err != nil {
		return err
	}
	if draft == id {
		s.handedDraft = id
	}
	return nil
}

// RemoteChatExecution routes Chat operations for SSH Worktrees. An unsent
// Chat stays on the desktop so drafts survive while the host is offline; its
// first send hands it to the Relay, which then owns transcript and execution.
// The desktop keeps only the Tab that places it.
type RemoteChatExecution struct {
	local   *ChatService
	archive *RemoteChatArchive // Resolves and confirms the owning host.
	relay   func(context.Context, string) (*RemoteRPCClient, error)
	// transport opens SSH channels beside the Relay's, for large attachments.
	transport func(host string) (SSHTransport, error)
	mu        sync.Mutex
	threads   map[string]*sync.Mutex
}

func NewRemoteChatExecution(local *ChatService, archive *RemoteChatArchive, relay func(context.Context, string) (*RemoteRPCClient, error)) *RemoteChatExecution {
	return &RemoteChatExecution{local: local, archive: archive, relay: relay, threads: map[string]*sync.Mutex{}}
}

// AttachTransport lets large attachments use SSH channels of their own.
func (e *RemoteChatExecution) AttachTransport(transport func(host string) (SSHTransport, error)) {
	e.transport = transport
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
	if request.Method == c.ChatSkillsListMethod {
		return e.skills(ctx, request)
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
	if request.Method == "chat.attachments.importLocal" {
		// The host owns the Chat now, and its draft need not wait for the upload.
		return nil, false, nil
	}
	value, err := e.routeAdopted(ctx, request, owner, thread)
	return value, true, err
}

// routeAdopted serves a request for a Chat its host owns.
func (e *RemoteChatExecution) routeAdopted(ctx context.Context, request c.Request, owner archiveOwner, thread string) (any, error) {
	switch request.Method {
	case "chat.turn.start", c.ChatRewindMethod, "chat.queue.action", "chat.session.retry":
		params, err := e.withDesktopChoices(request.Params)
		if err != nil {
			return nil, err
		}
		request.Params = params
	}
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
	case "chat.branch.create":
		return e.forkReply(ctx, request, owner)
	case c.ChatRewindMethod:
		client, err := e.relay(ctx, owner.host)
		if err != nil {
			return nil, err
		}
		if !relaySupports(client, RemoteChatRewindCapability) {
			return nil, sshPromptError("REMOTE_RELAY_UPGRADE_REQUIRED", "Update the SSH service before using this Chat.")
		}
		// The Composer waits for the answer, which can take as long as a dialog.
		return e.forwardWithin(ctx, piRewindLimit+time.Minute, owner, request.ID, request.Method, request.Params, thread)
	case c.ChatSuggestionMethod, c.ChatSuggestionCancelMethod:
		client, err := e.relay(ctx, owner.host)
		if err != nil {
			return nil, err
		}
		if !relaySupports(client, RemoteChatSuggestionCapability) || !e.local.suggestionsEnabled() {
			return c.ChatSuggestion{}, nil
		}
	case "chat.manage":
		return e.manage(ctx, request, owner, thread)
	case c.ChatSideCreateMethod:
		var input c.ChatSideCreateInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		value, err := e.forwardWithin(ctx, sideForkLimit+30*time.Second, owner, request.ID, request.Method, request.Params, input.OperationID)
		if err == nil {
			e.archive.remember(input.OperationID, owner)
		}
		return value, err
	case "chat.mcp.status":
		return e.forward(ctx, owner, request.ID, request.Method, request.Params, "")
	}
	if c.IsRemoteChatAgentMethod(request.Method) {
		// Agent results describe child Chats, not the parent identity.
		return e.forward(ctx, owner, request.ID, request.Method, request.Params, "")
	}
	return e.forward(ctx, owner, request.ID, request.Method, request.Params, thread)
}

// skills lists what the Composer offers for an SSH Worktree, read from its
// host. A Chat the desktop still holds is unknown there, so only its Worktree
// and Provider are named.
func (e *RemoteChatExecution) skills(ctx context.Context, request c.Request) (any, bool, error) {
	var input struct {
		WorktreeID         string `json:"worktreeId"`
		ProviderInstanceID string `json:"providerInstanceId"`
		ThreadID           string `json:"threadId,omitempty"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, false, nil
	}
	owner, err := e.archive.historyOwner(input.WorktreeID)
	if err != nil || owner.host == "" {
		return nil, err != nil, err
	}
	if input.ThreadID != "" {
		held, err := e.local.storage.chatThreadWorktree(ctx, input.ThreadID)
		if err != nil {
			return nil, true, err
		}
		if held != "" {
			input.ThreadID = ""
		}
	}
	client, err := e.relay(ctx, owner.host)
	if err != nil {
		return nil, true, err
	}
	if !relaySupports(client, RemoteChatComposerCapability) {
		return []c.ChatResource{}, true, nil
	}
	params, err := json.Marshal(input)
	if err != nil {
		return nil, true, err
	}
	value, err := e.forward(ctx, owner, request.ID, request.Method, params, "")
	return value, true, err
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
	result.ChatView = nil
	mirrored := input.Action == c.ChatMirrorArchive && result.Thread.ArchivedAt != nil ||
		input.Action == c.ChatMirrorRemove && len(result.ClosedThreadIDs) > 0
	if input.Action != "archive" && input.Action != "remove" && !mirrored {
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
			return e.local.storage.deleteChatViewsLocked(ctx, []string{view.ViewID})
		})
		e.local.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		sessions.forgetViewsLocked([]string{view.ViewID}, true)
	}
	// A side chat shows in its parent's view, which returns to the list.
	views, err := sessions.viewsLocked(owner.worktree)
	if err != nil {
		return nil, err
	}
	for _, view := range views {
		updated, err := sessions.viewAfterChatRemovalLocked(view, map[string]bool{thread: true}, input.Action == "remove" || input.Action == c.ChatMirrorRemove)
		if err != nil {
			return nil, err
		}
		if updated == nil {
			continue
		}
		e.local.storage.mu.Lock()
		err = e.local.storage.transaction(func() error {
			return e.local.storage.writeChatViewLocked(ctx, updated, chatNow())
		})
		e.local.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		sessions.commitPersistedLocked(updated)
	}
	session, err := sessions.getWorktreeLocked(owner.worktree)
	if err != nil {
		return nil, err
	}
	result.ChatView = session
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
			if next, err = core.RemoveViewTab(next, tab.TabIdentity().ID); err != nil {
				return nil, err
			}
		}
	}
	if next == session {
		return result, nil
	}
	e.local.storage.mu.Lock()
	err = e.local.storage.transaction(func() error {
		return e.local.storage.writeChatViewLocked(ctx, next, next.UpdatedAt)
	})
	e.local.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sessions.commitPersistedLocked(next)
	result.ChatView = next
	return result, nil
}

// forkReply forks a reply on the host, then opens the new Chat on the desktop,
// which owns Tab placement. The Tab is checked before the host changes anything.
func (e *RemoteChatExecution) forkReply(ctx context.Context, request c.Request, owner archiveOwner) (any, error) {
	var input struct{ TabID, OperationID string }
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	target := input.OperationID
	session, err := e.local.sessions.GetWorktree(owner.worktree)
	if err != nil {
		return nil, err
	}
	// A fork is a new Chat with its own view, so only its Tab identity is checked.
	if chatTabForThread(session, target) == nil && core.HasViewTab(session, input.TabID) {
		return nil, errors.New("The target Tab Group or Tab is unavailable")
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
	if result.ChatView, err = sessions.activateLocked(view); err != nil {
		return nil, err
	}
	return result, nil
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
	if err := checkoutSettled(&thread); err != nil {
		return err
	}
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
	return e.forwardWithin(ctx, 90*time.Second, owner, id, method, params, thread)
}

func (e *RemoteChatExecution) forwardWithin(ctx context.Context, timeout time.Duration, owner archiveOwner, id, method string, params json.RawMessage, thread string) (any, error) {
	client, err := e.relay(ctx, owner.host)
	if err != nil {
		return nil, err
	}
	browserRegistered := false
	if relayStartsTurn(method, params) && e.local.browserHost != nil && relaySupports(client, RemoteBrowserCapability) {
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
		e.archive.rememberSideChats(snapshot, owner)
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

// chatDocumentReferencesLocal reports whether a draft references what only this
// computer has: other Chats and plugins.
func chatDocumentReferencesLocal(raw json.RawMessage) bool {
	return slices.ContainsFunc(core.ReadChatDocument("", raw).Contexts, func(reference c.ChatFileContext) bool {
		return reference.Kind == c.ChatContextChat || reference.Kind == c.ChatContextPlugin
	})
}

// remoteAttachmentUploads holds files a desktop is sending to this host until
// it commits them. Uploads are bounded in number and expire when abandoned.
type remoteAttachmentUploads struct {
	mu    sync.Mutex
	items map[string]*remoteAttachmentUpload
	sweep *time.Timer // runs while items holds any
}

type remoteAttachmentUpload struct {
	thread  string
	size    int
	data    []byte
	staged  bool // arrives in a staging file rather than in data
	touched time.Time
}

const (
	maxRemoteAttachmentUploads = 4 // of each kind; only relayed ones hold memory
	// A desktop gives up on a file that stops moving for attachmentUploadStall,
	// so one idle for longer than attachmentUploadIdle has lost its desktop.
	attachmentUploadStall = 2 * time.Minute
	attachmentUploadIdle  = 5 * time.Minute
)

func attachmentUploadLost() error {
	return sshPromptError("CHAT_ATTACHMENT_UPLOAD_LOST", "The attachment upload was interrupted. Add the file again.")
}

// reserveAttachmentUploadLocked admits one more upload of the item's kind after
// dropping abandoned ones.
func (service *ChatService) reserveAttachmentUploadLocked(id string, item *remoteAttachmentUpload) error {
	u := &service.uploads
	service.dropAbandonedUploadsLocked()
	count := 0
	for _, other := range u.items {
		if other.staged == item.staged {
			count++
		}
	}
	if count >= maxRemoteAttachmentUploads {
		return sshPromptError("REMOTE_BUSY", "Too many attachments are uploading. Try again shortly.")
	}
	if u.items == nil {
		u.items = map[string]*remoteAttachmentUpload{}
	}
	item.touched = time.Now()
	u.items[id] = item
	if u.sweep == nil {
		u.sweep = time.AfterFunc(time.Minute, service.sweepAttachmentUploads)
	}
	return nil
}

// sweepAttachmentUploads frees what lost desktops left until none is uploading.
func (service *ChatService) sweepAttachmentUploads() {
	u := &service.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	service.dropAbandonedUploadsLocked()
	if len(u.items) == 0 {
		u.sweep = nil
		return
	}
	u.sweep.Reset(time.Minute)
}

// ReceivingAttachments reports whether a desktop is sending a file to this
// host. No request is active while it writes one over its own SSH channel.
func (service *ChatService) ReceivingAttachments() bool {
	u := &service.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	service.dropAbandonedUploadsLocked()
	return len(u.items) > 0
}

func (service *ChatService) dropAbandonedUploadsLocked() {
	for id, item := range service.uploads.items {
		active := item.touched
		if item.staged {
			// The desktop writes the file itself, so only the file shows progress.
			if written := service.stagedUploadWritten(item.thread, id); written.After(active) {
				active = written
			}
		}
		if time.Since(active) <= attachmentUploadIdle {
			continue
		}
		delete(service.uploads.items, id)
		if item.staged {
			if err := service.removeStagedUpload(item.thread, id); err != nil {
				log.Printf("Remove an abandoned attachment upload: %v", err)
			}
		}
	}
}

// stagedUploadWritten is when the upload's file last grew, or zero without one.
func (service *ChatService) stagedUploadWritten(thread, id string) time.Time {
	_, path, err := stagedUpload(id)
	if err != nil {
		return time.Time{}
	}
	dir, err := service.openChatAttachmentDirectory(thread)
	if err != nil {
		return time.Time{}
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Lstat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func (service *ChatService) uploadAttachmentChunk(input c.ChatAttachmentUploadChunk) error {
	if !input.Valid() {
		return errors.New("invalid Chat attachment chunk")
	}
	u := &service.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	item := u.items[input.UploadID]
	if item == nil {
		if input.Offset != 0 {
			return attachmentUploadLost()
		}
		item = &remoteAttachmentUpload{thread: input.ThreadID, size: input.Size}
		if err := service.reserveAttachmentUploadLocked(input.UploadID, item); err != nil {
			return err
		}
	}
	switch {
	case item.thread != input.ThreadID || item.size != input.Size || item.staged:
		return errors.New("Chat attachment upload ownership mismatch")
	case input.Offset < len(item.data):
		// A retried chunk the host already holds.
	case input.Offset == len(item.data):
		item.data = append(item.data, input.Data...)
	default:
		return attachmentUploadLost()
	}
	item.touched = time.Now()
	return nil
}

// stagedUpload names the file an upload arrives in. A restart removes the
// directory with the other pending attachments.
func stagedUpload(id string) (dir, file string, err error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return "", "", errors.New("invalid Chat attachment upload")
	}
	dir = ".pending-" + id
	return dir, filepath.Join(dir, "upload"), nil
}

// beginAttachmentUpload creates the file that the desktop fills over its own
// SSH channel.
func (service *ChatService) beginAttachmentUpload(ctx context.Context, input c.ChatAttachmentUploadBegin) (*c.ChatAttachmentUploadTarget, error) {
	staged, path, err := stagedUpload(input.UploadID)
	if err != nil || input.Size <= 0 {
		return nil, errors.New("invalid Chat attachment upload")
	}
	if worktree, err := service.storage.chatThreadWorktree(ctx, input.ThreadID); err != nil {
		return nil, err
	} else if worktree == "" {
		return nil, errors.New("Chat is unavailable")
	}
	u := &service.uploads
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.items[input.UploadID] != nil {
		return nil, errors.New("invalid Chat attachment upload")
	}
	if err := service.reserveAttachmentUploadLocked(input.UploadID, &remoteAttachmentUpload{thread: input.ThreadID, size: input.Size, staged: true}); err != nil {
		return nil, err
	}
	err = func() error {
		data, err := os.OpenRoot(filepath.Dir(service.storage.path))
		if err != nil {
			return err
		}
		defer func() { _ = data.Close() }()
		if err := data.MkdirAll(chatAttachmentPath(input.ThreadID), 0700); err != nil {
			return err
		}
		dir, err := openOwnedAttachmentDirectory(data, chatAttachmentPath(input.ThreadID))
		if err != nil {
			return err
		}
		defer func() { _ = dir.Close() }()
		if err := dir.Mkdir(staged, 0700); err != nil {
			return err
		}
		return writeAttachmentFile(dir, path, nil)
	}()
	if err != nil {
		delete(u.items, input.UploadID)
		return nil, errors.Join(err, service.removeStagedUpload(input.ThreadID, input.UploadID))
	}
	return &c.ChatAttachmentUploadTarget{Path: filepath.Join(service.chatAttachmentDirectory(input.ThreadID), path)}, nil
}

func (service *ChatService) removeStagedUpload(thread, id string) error {
	staged, _, err := stagedUpload(id)
	if err != nil {
		return err
	}
	dir, err := service.openChatAttachmentDirectory(thread)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.RemoveAll(staged)
}

func (service *ChatService) cancelAttachmentUpload(input c.ChatAttachmentUploadBegin) error {
	u := &service.uploads
	u.mu.Lock()
	item := u.items[input.UploadID]
	if item == nil || item.thread != input.ThreadID {
		u.mu.Unlock()
		return nil
	}
	delete(u.items, input.UploadID)
	u.mu.Unlock()
	if !item.staged {
		return nil
	}
	return service.removeStagedUpload(input.ThreadID, input.UploadID)
}

func (service *ChatService) commitAttachmentUpload(input c.ChatAttachmentUploadCommit) (*c.ChatAttachment, error) {
	u := &service.uploads
	u.mu.Lock()
	item := u.items[input.UploadID]
	if item == nil || item.thread != input.ThreadID || item.size != input.Size || !item.staged && len(item.data) != input.Size {
		u.mu.Unlock()
		return nil, attachmentUploadLost()
	}
	delete(u.items, input.UploadID)
	u.mu.Unlock()
	imported := c.ChatLocalAttachmentImport{ThreadID: input.ThreadID, BatchID: input.BatchID, Replacement: input.Replacement, SeparateMessage: input.SeparateMessage, Name: input.Name, Data: item.data}
	if !item.staged {
		return service.importChatAttachment(imported)
	}
	result, err := service.importStagedUpload(imported, input.UploadID, int64(input.Size))
	return result, errors.Join(err, service.removeStagedUpload(input.ThreadID, input.UploadID))
}

func (service *ChatService) importStagedUpload(input c.ChatLocalAttachmentImport, id string, size int64) (*c.ChatAttachment, error) {
	_, path, err := stagedUpload(id)
	if err != nil {
		return nil, err
	}
	dir, err := service.openChatAttachmentDirectory(input.ThreadID)
	if err != nil {
		return nil, attachmentUploadLost()
	}
	defer func() { _ = dir.Close() }()
	file, err := dir.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, attachmentUploadLost()
	}
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Size() != size) {
		err = attachmentUploadLost()
	}
	var header []byte
	if err == nil {
		header, err = attachmentHeader(file, size)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	return service.storeChatAttachment(input, attachmentContent{header: header, size: size, store: func(dir *os.Root, pending string) error {
		return dir.Rename(path, filepath.Join(pending, input.Name))
	}})
}

// uploadAttachment sends one desktop file to the host owning the Chat, which
// cannot read the desktop's disk and so keeps a copy.
func (e *RemoteChatExecution) uploadAttachment(ctx context.Context, owner archiveOwner, requestID string, input c.ChatLocalAttachmentImport) (any, error) {
	var source io.ReaderAt = bytes.NewReader(input.Data)
	size := int64(len(input.Data))
	if input.Path != "" {
		if !filepath.IsAbs(input.Path) || len(input.Data) != 0 {
			return nil, errors.New("invalid Chat attachment")
		}
		file, length, err := openAttachmentSource(input.Path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		source, size = file, length
	}
	if size <= 0 || !validAttachmentName(input.Name) {
		return nil, errors.New("invalid Chat attachment")
	}
	header, err := attachmentHeader(source, size)
	if err != nil {
		return nil, err
	}
	if c.ChatImageAttachment(http.DetectContentType(header)) && size > c.ChatImageAttachmentLimit {
		return nil, errors.New("Chat image exceeds 10 MiB")
	}
	upload := uuid.NewString()
	transfer, progress, done := e.local.copies.begin(ctx, input.BatchID)
	defer done()
	if e.streamsAttachment(transfer, owner.host, size) {
		err = e.streamAttachment(transfer, owner, requestID, input.ThreadID, upload, source, size, progress)
	} else {
		err = e.relayAttachment(transfer, owner, requestID, input.ThreadID, upload, source, size, progress)
	}
	if err != nil {
		e.cancelUpload(ctx, owner, requestID, input.ThreadID, upload)
		if transfer.Err() != nil {
			err = transfer.Err()
		}
		return nil, err
	}
	// The whole file has arrived. Stopping now would leave its outcome unknown,
	// so the commit does not end with the transfer, whose progress stays whole.
	commit, err := json.Marshal(c.ChatAttachmentUploadCommit{ThreadID: input.ThreadID, UploadID: upload, BatchID: input.BatchID, Replacement: input.Replacement, SeparateMessage: input.SeparateMessage, Name: input.Name, Size: int(size)})
	if err != nil {
		return nil, err
	}
	// The host writes the file to its disk before it answers.
	flush := 90*time.Second + time.Duration(size/(10<<20))*time.Second
	flush = min(flush, time.Duration(c.RemoteRequestMaxTimeoutMS)*time.Millisecond)
	return e.forwardWithin(ctx, flush, owner, requestID, c.ChatAttachmentUploadCommitMethod, commit, input.ThreadID)
}

// streamsAttachment reports whether a file goes over an SSH channel of its own.
// A host that cannot take one there still takes what fits through its Relay.
func (e *RemoteChatExecution) streamsAttachment(ctx context.Context, host string, size int64) bool {
	if size <= c.ChatAttachmentRelayLimit || size > c.ChatFileAttachmentLimit {
		return size > c.ChatAttachmentRelayLimit
	}
	client, err := e.relay(ctx, host)
	return err != nil || e.transport != nil && relaySupports(client, RemoteAttachmentFileCapability)
}

// cancelUpload asks the host to free a failed upload. A host that cannot be
// reached drops it once it is idle.
func (e *RemoteChatExecution) cancelUpload(ctx context.Context, owner archiveOwner, requestID, thread, upload string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	client, err := e.relay(ctx, owner.host)
	if err != nil || !relaySupports(client, RemoteAttachmentFileCapability) {
		return
	}
	identity, err := json.Marshal(c.ChatAttachmentUploadBegin{ThreadID: thread, UploadID: upload})
	if err == nil {
		_, _ = e.forward(ctx, owner, requestID+":cancel", c.ChatAttachmentUploadCancelMethod, identity, thread)
	}
}

// relayAttachment sends the file in chunks through the Relay.
func (e *RemoteChatExecution) relayAttachment(ctx context.Context, owner archiveOwner, requestID, thread, upload string, source io.ReaderAt, size int64, progress *attachmentCopy) error {
	for offset := int64(0); offset < size; offset += c.ChatImageRelayChunkBytes {
		data := make([]byte, min(c.ChatImageRelayChunkBytes, size-offset))
		if count, err := source.ReadAt(data, offset); count < len(data) {
			if err == io.EOF {
				err = errAttachmentChanged
			}
			return err
		}
		chunk, err := json.Marshal(c.ChatAttachmentUploadChunk{ThreadID: thread, UploadID: upload, Offset: int(offset), Size: int(size), Data: data})
		if err != nil {
			return err
		}
		if _, err := e.forward(ctx, owner, requestID+":chunk:"+strconv.FormatInt(offset, 10), c.ChatAttachmentUploadChunkMethod, chunk, thread); err != nil {
			return err
		}
		progress.copied.Add(int64(len(data)))
	}
	return nil
}

// streamAttachment writes the file to the host over an SSH channel of its own.
func (e *RemoteChatExecution) streamAttachment(ctx context.Context, owner archiveOwner, requestID, thread, upload string, source io.ReaderAt, size int64, progress *attachmentCopy) error {
	client, err := e.relay(ctx, owner.host)
	if err != nil {
		return err
	}
	if e.transport == nil || !relaySupports(client, RemoteAttachmentFileCapability) {
		return sshPromptError("CHAT_ATTACHMENT_UPLOAD_SIZE", "The file is too large to upload to this SSH host.")
	}
	transport, err := e.transport(owner.host)
	if err != nil {
		return err
	}
	identity, err := json.Marshal(c.ChatAttachmentUploadBegin{ThreadID: thread, UploadID: upload, Size: int(size)})
	if err != nil {
		return err
	}
	value, err := e.forward(ctx, owner, requestID+":begin", c.ChatAttachmentUploadBeginMethod, identity, thread)
	if err != nil {
		return err
	}
	target := value.(*c.ChatAttachmentUploadTarget).Path
	moving, stop := context.WithCancel(ctx)
	defer stop()
	stall := time.AfterFunc(attachmentUploadStall, stop)
	defer stall.Stop()
	contents := copyReader{moving, io.NewSectionReader(source, 0, size), func(count int) {
		progress.copied.Add(int64(count))
		stall.Reset(attachmentUploadStall)
	}}
	if _, err = relayCommand(moving, transport, remoteWriteCommand(client.Hello().Platform, target), contents); err != nil && ctx.Err() == nil {
		log.Printf("Upload attachment over SSH: %v", err)
		err = attachmentUploadLost()
	}
	return err
}

// remoteWriteCommand replaces path, which the host named, with its input.
func remoteWriteCommand(platform, path string) string {
	if platform == "win32" {
		return powershellCommand(`$file=[IO.File]::Open('` + strings.ReplaceAll(path, "'", "''") + `',[IO.FileMode]::Create);try{[Console]::OpenStandardInput().CopyTo($file)}finally{$file.Dispose()}`)
	}
	return "/bin/sh -c " + posixQuote("cat > "+posixQuote(path))
}
