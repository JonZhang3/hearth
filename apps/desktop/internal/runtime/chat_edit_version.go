package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type chatEditBoundary struct {
	Provider       string `json:"provider"`
	SourceThreadID string `json:"sourceThreadId"`
	SessionID      string `json:"sessionId"`
	Kind           string `json:"kind"`
	NativeID       string `json:"nativeId,omitempty"`
}
type chatVersionBranch struct {
	Root       string            `json:"rootThreadId"`
	Path       map[string]string `json:"path"`
	Active     bool              `json:"active"`
	SelectedAt string            `json:"selectedAt"`
}
type chatVersionChoice struct {
	MessageKey      string   `json:"messageKey"`
	CurrentThreadID string   `json:"currentThreadId"`
	Choices         []string `json:"choices"`
}
type chatVersionSubmission struct {
	SourceThreadID string          `json:"sourceThreadId"`
	MessageID      string          `json:"messageId"`
	MessageKey     string          `json:"messageKey"`
	Content        string          `json:"content"`
	Document       json.RawMessage `json:"document,omitempty"`
	Dispatched     bool            `json:"dispatched,omitempty"`
}

type chatEditVersionInput struct {
	ThreadID, MessageID, OperationID, TabID, TargetGroupID string
	sourceCursor                                           string
	replyPrefix                                            []c.ChatMessage
	// discardFork removes the Provider fork when the version is not saved.
	discardFork func()
	Edit        *struct {
		Content  string
		Document json.RawMessage
	}
}

// Retries may pass through different JSON encoders or a storage round trip.
func sameEditDocument(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var left, right map[string]any
	return (len(a) == 0 || json.Unmarshal(a, &left) == nil) && (len(b) == 0 || json.Unmarshal(b, &right) == nil) && reflect.DeepEqual(left, right)
}

func versionBranch(t c.ChatThread) chatVersionBranch {
	var branch chatVersionBranch
	_ = json.Unmarshal(t.Branch, &branch)
	if branch.Root == "" {
		branch.Root = t.ID
	}
	if branch.Path == nil {
		branch.Path = map[string]string{}
	}
	return branch
}

func chatVersionBusy(t *c.ChatThread) bool {
	return t.Status == "running" || t.ActiveTurnID != nil || t.BranchOperationID != "" || t.ComposerBlock != "" ||
		t.MessageQueue != nil && len(t.MessageQueue.Items) > 0
}

func (s *SQLiteStorage) latestEditableMessageLocked(thread *c.ChatThread, id string) (*c.ChatMessage, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_messages WHERE thread_id=?
 AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification'
 AND (json_extract(snapshot_json,'$.status')<>'failed' OR json_extract(snapshot_json,'$.turnId') IS NOT NULL)
 ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT 1`, thread.ID).Scan(&raw)
	var message c.ChatMessage
	if err != nil || json.Unmarshal([]byte(raw), &message) != nil || message.ID != id {
		return nil, sshPromptError("CHAT_EDIT_STALE", "Only the latest user message can be edited.")
	}
	return &message, nil
}

// Serialize edits and navigation across versions sharing the same original Chat.
// Provider dialogs can hold this reservation while other families continue.
func (service *ChatService) lockChatVersion(ctx context.Context, threadID string) (func(), error) {
	s := service.storage
	s.mu.Lock()
	thread, err := s.chatThreadLocked(threadID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	root := versionBranch(*thread).Root
	for {
		service.mu.Lock()
		done := service.versionOperations[root]
		if done == nil {
			if service.versionOperations == nil {
				service.versionOperations = make(map[string]chan struct{})
			}
			done = make(chan struct{})
			service.versionOperations[root] = done
			service.mu.Unlock()
			return func() {
				service.mu.Lock()
				delete(service.versionOperations, root)
				close(done)
				service.mu.Unlock()
			}, nil
		}
		service.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (service *ChatService) branchEditedMessage(ctx context.Context, input chatEditVersionInput) (*c.ChatTabCreateResult, error) {
	service.releaseIdleProvider(input.ThreadID)
	operation, uuidErr := uuid.Parse(input.OperationID)
	if uuidErr != nil || operation.String() != input.OperationID || input.TabID == "" || input.OperationID == input.ThreadID {
		return nil, errors.New("invalid Chat edit operation")
	}
	if input.Edit != nil {
		if len(input.Edit.Content) > 256*1024 || !hasChatSubmissionContent(input.Edit.Content, input.Edit.Document) {
			return nil, errors.New("empty or oversized Chat edit")
		}
		if _, err := chatProviderPrompt(c.ChatSendInput{Content: input.Edit.Content, Document: input.Edit.Document}); err != nil {
			return nil, err
		}
	}
	release, err := service.lockChatVersion(ctx, input.ThreadID)
	if err != nil {
		return nil, err
	}
	defer release()
	source, err := service.storage.ReadChatSnapshot(input.ThreadID, 2, nil)
	if err != nil {
		return nil, err
	}
	if existing, err := service.storage.ReadChatSnapshot(input.OperationID, 1, nil); err == nil {
		if existing.Thread.ParentThreadID == nil || *existing.Thread.ParentThreadID != input.ThreadID ||
			existing.Thread.BranchRequestKey != input.MessageID {
			return nil, errors.New("Chat edit identity belongs to an unrelated operation")
		}
		if input.Edit == nil && len(existing.Thread.Branch) == 0 {
			return service.openReplyFork(existing.Thread, input)
		}
		if input.Edit == nil {
			return nil, errors.New("Chat fork identity already in use")
		}
		var saved chatVersionSubmission
		if json.Unmarshal(existing.Thread.BranchSubmission, &saved) != nil || saved.Content != input.Edit.Content || !sameEditDocument(saved.Document, input.Edit.Document) {
			return nil, errors.New("Chat edit operation was already used for different content")
		}
		return service.resumeEditedVersion(ctx, existing.Thread, input.TabID)
	}
	thread := source.Thread
	if thread.IsSideChat() {
		// A version of a side chat would become a top-level Chat.
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Messages in a side chat can't be edited or forked.")
	}
	if !thread.PlacedElsewhere {
		worktreeSession, err := service.sessions.GetWorktree(thread.WorktreeID)
		if err != nil {
			return nil, err
		}
		if input.Edit == nil {
			if !slices.ContainsFunc(worktreeSession.TabGroups, func(group c.ViewTabGroup) bool { return group.ID == input.TargetGroupID }) || core.HasViewTab(worktreeSession, input.TabID) {
				return nil, errors.New("The target Tab Group or Tab is unavailable")
			}
		} else if !slices.ContainsFunc(worktreeSession.Tabs, func(tab c.ViewTab) bool {
			chat, ok := tab.(*c.ChatTab)
			return ok && chat.ID == input.TabID && chat.ThreadID == thread.ID
		}) {
			return nil, errors.New("The Chat Tab is unavailable")
		}
	}
	if thread.ArchivedAt != nil || chatVersionBusy(&thread) || len(source.PendingInteractions) > 0 {
		return nil, sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before editing a message.")
	}
	service.storage.mu.Lock()
	var message *c.ChatMessage
	if input.Edit == nil {
		message, err = service.storage.forkReplyLocked(thread, input.MessageID)
	} else {
		message, err = service.storage.latestEditableMessageLocked(&thread, input.MessageID)
	}
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	session, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return nil, err
	}
	var boundary chatEditBoundary
	if input.Edit == nil {
		boundary, input.replyPrefix, err = service.replyForkBoundary(ctx, thread, *message, session)
		if err != nil {
			return nil, err
		}
	} else {
		if err := json.Unmarshal(message.EditBoundary, &boundary); err != nil {
			return nil, sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The message has no confirmed native edit boundary.")
		}
		kinds := map[string]string{"codex": "before-turn", "opencode": "before-message", "claude": "through-message", "pi": "before-entry"}
		expected, known := kinds[boundary.Provider]
		if !known || boundary.SourceThreadID != thread.ID || boundary.SessionID == "" || boundary.Kind != "empty" && (boundary.Kind != expected || boundary.NativeID == "") {
			return nil, sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The message has no confirmed native edit boundary.")
		}
	}
	if thread.ProviderInstanceID == nil || session == nil || session.ResumeCursor == nil ||
		(session.NativeSessionID != boundary.SessionID && (session.NativeSessionID != "" || session.ResumeCursor.ThreadID != boundary.SessionID)) || session.Provider != boundary.Provider || session.ResumeCursor.Provider != session.Provider || !equalChatAccounts(session.ProviderAccountID, thread.ProviderAccountID) || session.ProviderInstanceID != *thread.ProviderInstanceID {
		return nil, sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The edit boundary no longer belongs to this conversation.")
	}
	input.sourceCursor = session.ResumeCursor.ThreadID
	worktree, err := service.historyWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Path != session.CWD {
		return nil, errors.New("Chat edit Worktree changed")
	}
	timeout := 30 * time.Second
	if boundary.Provider == "pi" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if boundary.Provider != "codex" {
		if boundary.Kind == "empty" {
			// The edited first message starts a new conversation without inheriting the source cursor.
			return service.commitEditedVersion(ctx, thread, *message, nil, "", input)
		}
		if boundary.Provider == "claude" {
			session.ClaudeFork = &boundary
			session.LastAssistantUUID = boundary.NativeID
			return service.commitEditedVersion(ctx, thread, *message, session, uuid.NewString(), input)
		}
		if strings.ContainsAny(boundary.SessionID, "/\\?#%") {
			return nil, errors.New("Invalid OpenCode session identity")
		}
		if service.registry == nil {
			return nil, errors.New("Provider Registry unavailable")
		}
		config, err := service.registry.Config(session.ProviderInstanceID)
		if err != nil {
			return nil, err
		}
		if config == nil || !config.Enabled || config.Kind != boundary.Provider {
			return nil, errors.New("Chat fork owner is unavailable")
		}
		owned, env, home, err := service.chatLaunchEnvironment(thread, *config, worktree.Path)
		if err != nil {
			return nil, err
		}
		config = &owned
		if config.Kind == "pi" {
			if service.providerSessionAccess(ctx, *session, *config, env, home) != "available" {
				return nil, piSessionOwnershipError()
			}
			child, id, err := service.forkPiVersion(ctx, thread, *config, worktree.Path, env, *session, boundary, input.OperationID)
			if err != nil {
				return nil, err
			}
			session.NativeSessionID = id
			return service.commitEditedVersion(ctx, thread, *message, session, child, input)
		}
		conn, closeClient, err := service.openCodeWorktree(ctx, *config, worktree.Path, env)
		if err != nil {
			return nil, err
		}
		defer closeClient()
		child, err := conn.fork(ctx, boundary.SessionID, boundary.NativeID, worktree.Path)
		if err != nil {
			return nil, err
		}
		return service.commitEditedVersion(ctx, thread, *message, session, child, input)
	}
	selection := session.ModelSelection
	if selection == nil {
		return nil, errors.New("Chat edit model is unavailable")
	}
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		return nil, err
	}
	// Fork in the account's shared app-server, which may have the source
	// loaded, and keep the version loaded there with its own MCP servers.
	launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		return nil, err
	}
	defer host.release()
	options := codex.ThreadOptions{CWD: worktree.Path, RuntimeMode: thread.RuntimeMode, Selection: selection}
	if boundary.Kind == "before-turn" {
		options.ForkID, options.BeforeTurnID = boundary.SessionID, boundary.NativeID
	}
	if boundary.Kind == "through-turn" {
		options.ForkID, options.LastTurnID = boundary.SessionID, boundary.NativeID
	}
	owner := c.ChatThread{ID: input.OperationID}
	opened, err := service.openCodexThread(ctx, host, launch, owner, options)
	if err != nil {
		return nil, err
	}
	if opened.Thread.ID == boundary.SessionID {
		return nil, errors.New("Provider did not create a separate Chat")
	}
	// If the version cannot be saved, no Chat owns the fork, which would
	// remain as an empty conversation.
	input.discardFork = func() { host.discard(opened.Thread.ID) }
	return service.commitEditedVersion(ctx, thread, *message, session, opened.Thread.ID, input)
}

// Route extension dialogs to the source while Pi prepares the independent child.
func (service *ChatService) forkPiVersion(ctx context.Context, thread c.ChatThread, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, session chatNativeSession, boundary chatEditBoundary, operation string) (string, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	execution := &chatExecution{actionQuestions: true, cancel: cancel, done: make(chan struct{}), input: c.ChatSendInput{ThreadID: thread.ID}, logicalTurn: operation, worktreeID: thread.WorktreeID, providerInstanceID: cfg.InstanceID}
	questions := service.piActionQuestions(execution, thread, cfg)
	_ = json.Unmarshal(thread.ProviderAccountID, &execution.providerAccountID)
	service.mu.Lock()
	if service.closed || service.live[thread.ID] != nil {
		service.mu.Unlock()
		return "", "", errors.New("Chat is busy")
	}
	service.live[thread.ID] = execution
	service.mu.Unlock()
	defer close(execution.done)
	defer service.releaseExecution(thread.ID, execution)
	defer questions.expirePiQuestions()
	operationKind := "fork"
	if boundary.Kind == "clone" {
		operationKind = "clone"
	}
	return forkPiChat(ctx, cfg, cwd, env, session.ResumeCursor.ThreadID, boundary.SessionID, boundary.NativeID, operationKind, questions)
}

func (service *ChatService) commitEditedVersion(ctx context.Context, source c.ChatThread, message c.ChatMessage, native *chatNativeSession, forkID string, input chatEditVersionInput) (*c.ChatTabCreateResult, error) {
	now := chatNow()
	key := message.VersionKey
	if key == "" {
		key = message.ID
	}
	branch := versionBranch(source)
	branch.Active, branch.SelectedAt = false, now
	branch.Path[key] = input.OperationID
	child := source
	child.CreatedBy = "user"
	child.ID, child.ParentThreadID, child.BranchRequestKey = input.OperationID, &source.ID, message.ID
	child.CreatedAt, child.UpdatedAt = now, now
	child.Branch, _ = json.Marshal(branch)
	child.EditDraft, child.BranchSubmission, child.AgentTurn, child.PendingPlanRequest = nil, nil, nil, nil
	child.ComposerSubmissions, child.FailedComposerMessageIDs, child.MessageQueue = nil, nil, nil
	child.ActiveTurnID, child.LatestTurn = nil, nil
	child.TitleRead, child.TurnConfiguration, child.Usage = nil, nil, nil
	child.PlanExecution, child.PendingPlanRequest = nil, nil
	child.Status, child.Draft, child.DraftDocument, child.DraftRevision = "idle", "", nil, 0
	child.NextOrdinal, child.MessageCount = message.Ordinal, 0
	cutoff := message.Ordinal
	if input.Edit == nil {
		cutoff++
		child.NextOrdinal = cutoff
		child.Branch = nil
		child.Title = limitHistoryText(source.Title, 145) + " (fork)"
	} else {
		child.BranchSubmission, _ = json.Marshal(chatVersionSubmission{SourceThreadID: source.ID, MessageID: message.ID, MessageKey: key, Content: input.Edit.Content, Document: input.Edit.Document})
	}

	if native != nil {
		native.ThreadID, native.ResumeCursor.ThreadID, native.CreatedAt, native.UpdatedAt, native.Status = child.ID, forkID, now, now, "ready"
		native.ActiveTurnID = ""
		if native.Provider != "pi" {
			native.NativeSessionID = forkID
		}
	}
	var boundaries map[string]chatEditBoundary
	if input.Edit == nil && native != nil && native.Provider != "claude" {
		var err error
		boundaries, err = service.verifyReplyFork(ctx, source, *native, input.replyPrefix)
		if err != nil {
			if native.Provider == "pi" {
				err = errors.Join(err, os.Remove(forkID))
			}
			return nil, err
		}
	}
	s := service.storage
	// Copy files before the transaction: it holds the database, which must not
	// wait for a file of any size. It copies what this missed and reports what
	// cannot be copied.
	_, statErr := os.Lstat(service.chatAttachmentDirectory(child.ID))
	copyingAttachments := errors.Is(statErr, os.ErrNotExist)
	if prior, err := s.versionDocuments(ctx, source, cutoff); err == nil {
		if input.Edit != nil {
			prior = append(prior, input.Edit.Document)
		}
		_ = service.copyVersionAttachments(source.ID, child.ID, prior)
	}
	s.mu.Lock()
	var documents []json.RawMessage
	err := s.transaction(func() error {
		current, e := s.chatThreadLocked(source.ID)
		if e != nil {
			return e
		}
		if current.ArchivedAt != nil || chatVersionBusy(current) {
			return errors.New("Chat became unavailable while preparing the edit")
		}
		if input.sourceCursor != "" {
			owner, err := s.readChatNativeSessionLocked(source.ID)
			if err != nil {
				return err
			}
			if owner == nil || owner.ResumeCursor == nil || owner.ResumeCursor.ThreadID != input.sourceCursor || current.ProviderInstanceID == nil || owner.ProviderInstanceID != *current.ProviderInstanceID || !equalChatAccounts(owner.ProviderAccountID, current.ProviderAccountID) {
				return errors.New("The source Provider session changed during the fork")
			}
		}
		var latest *c.ChatMessage
		if input.Edit == nil {
			latest, e = s.forkReplyLocked(*current, message.ID)
		} else {
			latest, e = s.latestEditableMessageLocked(current, message.ID)
		}
		if e != nil {
			return e
		}
		if versionBranch(*current).Root != branch.Root || !bytes.Equal(latest.EditBoundary, message.EditBoundary) {
			return errors.New("The Chat version or its edit boundary changed while preparing the edit")
		}
		var rows *sql.Rows
		rows, e = s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<? ORDER BY json_extract(snapshot_json,'$.ordinal')`, source.ID, cutoff)
		if e != nil {
			return e
		}
		var prior []c.ChatMessage
		for rows.Next() {
			var raw []byte
			var item c.ChatMessage
			if e = rows.Scan(&raw); e == nil {
				e = json.Unmarshal(raw, &item)
			}
			if e != nil {
				_ = rows.Close()
				return e
			}
			if !slices.Contains(current.FailedComposerMessageIDs, item.ID) {
				prior = append(prior, item)
			}
		}
		e = rows.Err()
		_ = rows.Close()
		if e != nil {
			return e
		}
		child.LastAcceptedModelID, e = s.forkModelBaseline(ctx, current, prior)
		if e != nil {
			return e
		}
		child.MessageCount = len(prior)
		raw, _ := json.Marshal(child)
		if e = s.insertChatThreadLocked(ctx, &child, string(raw), now); e != nil {
			return e
		}
		for _, item := range prior {
			documents = append(documents, item.Document)
			if input.Edit == nil && item.Role == "user" {
				var old chatEditBoundary
				_ = json.Unmarshal(item.EditBoundary, &old)
				item.EditBoundary = nil
				if next, ok := boundaries[old.Kind+old.NativeID]; ok {
					item.EditBoundary, _ = json.Marshal(next)
				}
			}
			if item.Role == "user" && len(item.NativeRefs) > 0 {
				origin, err := s.codexRolloutOriginLocked(ctx, item, source.WorktreeID)
				if err == nil {
					var refs map[string]any
					if err = json.Unmarshal(item.NativeRefs, &refs); err != nil {
						return err
					}
					refs["rollout"] = origin
					item.NativeRefs, err = json.Marshal(refs)
					if err != nil {
						return err
					}
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if item.VersionKey == "" {
				item.VersionKey = item.ID
			}
			item.ID, item.ThreadID = uuid.NewString(), child.ID
			raw, _ = json.Marshal(item)
			if _, e = s.conn.ExecContext(ctx, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?)`, item.ID, child.ID, raw, item.CreatedAt, item.UpdatedAt); e != nil {
				return e
			}
		}
		rows, e = s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<?`, source.ID, cutoff)
		if e != nil {
			return e
		}
		var activities []c.ChatActivity
		for rows.Next() {
			var raw []byte
			var item c.ChatActivity
			if e = rows.Scan(&raw); e == nil {
				e = json.Unmarshal(raw, &item)
			}
			if e != nil {
				_ = rows.Close()
				return e
			}
			activities = append(activities, item)
		}
		e = rows.Err()
		_ = rows.Close()
		if e != nil {
			return e
		}
		for _, item := range activities {
			doc, err := toolAttachments(item)
			if err != nil {
				return err
			}
			if doc != nil {
				documents = append(documents, doc)
			}
			item.ID, item.ThreadID = uuid.NewString(), child.ID
			raw, e = marshalChatActivity(item)
			if e != nil {
				return e
			}
			if _, e = s.conn.ExecContext(ctx, `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?)`, item.ID, child.ID, raw, item.CreatedAt, item.UpdatedAt); e != nil {
				return e
			}
			if item.IsTurnDiff() && item.LogicalTurnID != "" {
				// The new version owns a reference to the same immutable evidence.
				if _, e = s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence
					SELECT ?,turn_id,path,hash,summary FROM chat_turn_evidence
					WHERE thread_id=? AND turn_id=? ON CONFLICT DO NOTHING`, child.ID, source.ID, item.LogicalTurnID); e != nil {
					return e
				}
			}
		}
		if input.Edit != nil {
			documents = append(documents, input.Edit.Document)
		}
		copyingAttachments = true
		if e = service.copyVersionAttachments(source.ID, child.ID, documents); e != nil {
			return e
		}
		if native != nil {
			raw, _ = json.Marshal(native)
			if _, e = s.conn.ExecContext(ctx, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, child.ID, raw, now); e != nil {
				return e
			}
		}
		if input.Edit == nil {
			_, e = s.writeChatThreadLocked(&child)
			return e
		}
		original := versionBranch(*current)
		original.Active = true
		if _, exists := original.Path[key]; !exists {
			original.Path[key] = source.ID
		}
		current.Branch, _ = json.Marshal(original)
		message.VersionKey = key
		raw, _ = json.Marshal(message)
		if _, e = s.conn.ExecContext(ctx, `UPDATE chat_messages SET snapshot_json=? WHERE message_id=? AND thread_id=?`, raw, message.ID, source.ID); e != nil {
			return e
		}
		if _, e = s.writeChatThreadLocked(current); e != nil {
			return e
		}
		_, e = s.writeChatThreadLocked(&child)
		return e
	})
	if err != nil && copyingAttachments {
		err = errors.Join(err, os.RemoveAll(service.chatAttachmentDirectory(child.ID)))
	}
	s.mu.Unlock()
	if err != nil {
		// The published Pi session belongs to the new branch only after commit.
		if native != nil && native.Provider == "pi" {
			err = errors.Join(err, os.Remove(forkID))
		}
		if input.discardFork != nil {
			input.discardFork()
		}
		return nil, err
	}
	if input.Edit == nil {
		return service.openReplyFork(child, input)
	}
	return service.resumeEditedVersion(ctx, child, input.TabID)
}

// Use the last accepted user message inside the copied prefix. Older transcripts
// may only identify that model in a switch notice or the last Turn's settings.
func (s *SQLiteStorage) forkModelBaseline(ctx context.Context, source *c.ChatThread, prior []c.ChatMessage) (*string, error) {
	for i := len(prior) - 1; i >= 0; i-- {
		user := prior[i]
		if user.Role != "user" || user.Status != "done" {
			continue
		}
		if user.AcceptedModelID != "" {
			return &user.AcceptedModelID, nil
		}
		if latest := source.LatestTurn; latest != nil && latest.TurnID != "" && latest.TurnID == user.TurnID {
			var frozen struct{ ModelID string }
			if json.Unmarshal(source.TurnConfiguration, &frozen) == nil && frozen.ModelID != "" {
				return &frozen.ModelID, nil
			}
		}
		var model string
		// A switch is persisted at the accepted user's ordinal. Notices in
		// other turns cannot establish the model of an older, unmarked turn.
		err := s.conn.QueryRowContext(ctx, `SELECT json_extract(snapshot_json,'$.payload.current')
			FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')=?
			AND json_extract(snapshot_json,'$.ordinal')=? AND json_type(snapshot_json,'$.payload.current')='text' LIMIT 1`,
			source.ID, c.ChatModelChanged, user.Ordinal).Scan(&model)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return &model, err
	}
	return nil, nil
}

// toolAttachments lists the files a tool returned, or nothing.
func toolAttachments(item c.ChatActivity) (json.RawMessage, error) {
	if item.Tool == nil {
		return nil, nil
	}
	var media chatAttachments
	for _, b := range item.Tool.Results {
		if b.Image != nil {
			media.Images = append(media.Images, *b.Image)
		}
		if b.File != nil {
			media.Files = append(media.Files, *b.File)
		}
	}
	if len(media.Images)+len(media.Files) == 0 {
		return nil, nil
	}
	return json.Marshal(media)
}

// versionDocuments reads what a version keeps of its source's attachments.
func (s *SQLiteStorage) versionDocuments(ctx context.Context, source c.ChatThread, cutoff int) ([]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var documents []json.RawMessage
	read := func(query string, add func(raw []byte) error) error {
		rows, err := s.conn.QueryContext(ctx, query, source.ID, cutoff)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			if err := add(raw); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := read(`SELECT snapshot_json FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<?`, func(raw []byte) error {
		var item c.ChatMessage
		err := json.Unmarshal(raw, &item)
		if !slices.Contains(source.FailedComposerMessageIDs, item.ID) {
			documents = append(documents, item.Document)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	err = read(`SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<? AND json_type(snapshot_json,'$.tool')='object'`, func(raw []byte) error {
		var item c.ChatActivity
		if err := json.Unmarshal(raw, &item); err != nil {
			return err
		}
		doc, err := toolAttachments(item)
		if doc != nil {
			documents = append(documents, doc)
		}
		return err
	})
	return documents, err
}

// copyVersionAttachments gives a version its own copy of each attachment it
// does not have yet.
func (service *ChatService) copyVersionAttachments(from, to string, documents []json.RawMessage) error {
	seen := map[string]bool{}
	for _, raw := range documents {
		var doc chatAttachments
		_ = json.Unmarshal(raw, &doc)
		for _, item := range append(doc.Files, doc.Images...) {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			if err := service.copyVersionAttachment(from, to, item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (service *ChatService) copyVersionAttachment(from, to string, item c.ChatAttachment) error {
	root, err := os.OpenRoot(service.chatAttachmentDirectory(from))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if source, err := chatAttachmentReference(root, item.ID); err != nil {
		return err
	} else if source != "" {
		// The new version refers to the same file, whether or not it still exists.
		if err := os.MkdirAll(service.chatAttachmentDirectory(to), 0700); err != nil {
			return err
		}
		target, err := os.OpenRoot(service.chatAttachmentDirectory(to))
		if err != nil {
			return err
		}
		defer func() { _ = target.Close() }()
		if err := target.Mkdir(item.ID, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if copied, err := chatAttachmentReference(target, item.ID); err == nil && copied == source {
			return nil
		}
		return writeAttachmentReference(target, item.ID, source)
	}
	target := filepath.Join(service.chatAttachmentDirectory(to), item.ID, item.Name)
	if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() && info.Size() == int64(item.SizeBytes) {
		return nil
	}
	file, err := openChatAttachment(root, item, 0)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	dir := filepath.Join(service.chatAttachmentDirectory(to), item.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Agents are given the path of a stored copy and can change the file, so
	// versions never share one. Only a complete copy gets its name.
	pending := filepath.Join(dir, "."+uuid.NewString())
	defer func() { _ = os.Remove(pending) }()
	if cloneFile(filepath.Join(root.Name(), item.ID, item.Name), pending) != nil {
		out, err := os.OpenFile(pending, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		// Linux shares the blocks here where the file system can.
		_, err = io.Copy(out, file)
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
	}
	if info, err := os.Lstat(pending); err != nil {
		return err
	} else if info.Size() != int64(item.SizeBytes) {
		return errAttachmentChanged
	}
	return os.Rename(pending, target)
}

func (service *ChatService) resumeEditedVersion(ctx context.Context, child c.ChatThread, tab string) (*c.ChatTabCreateResult, error) {
	var saved chatVersionSubmission
	if child.ParentThreadID == nil || json.Unmarshal(child.BranchSubmission, &saved) != nil || saved.SourceThreadID != *child.ParentThreadID || saved.MessageID == "" {
		return nil, errors.New("The edited Chat submission is missing")
	}
	var namespace = uuid.MustParse(child.ID)
	command := c.ChatSendInput{ThreadID: child.ID, CommandID: child.ID, MessageID: uuid.NewSHA1(namespace, []byte("edited-user-message")).String(), CreatedAt: child.CreatedAt, Content: saved.Content, Document: saved.Document}
	// Keep the source editor mounted until the Provider accepts the revised message.
	// A local command receipt alone cannot distinguish a fork that failed to start.
	if !child.PlacedElsewhere {
		worktree, err := service.sessions.GetWorktree(child.WorktreeID)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(worktree.Tabs, func(item c.ViewTab) bool {
			current, ok := item.(*c.ChatTab)
			return ok && current.ID == tab && (current.ThreadID == saved.SourceThreadID || current.ThreadID == child.ID)
		}) {
			return nil, errors.New("The Chat Tab is unavailable")
		}
	}
	// A previous Runtime may already have accepted the same operation using an
	// older Composer payload. Its durable message owns the original dispatch.
	service.storage.mu.Lock()
	existing, err := service.storage.chatMessageLocked(command.MessageID)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if existing == nil {
		if _, err := service.StartTurn(command); err != nil {
			return nil, err
		}
	}
	service.mu.Lock()
	execution := service.live[child.ID]
	service.mu.Unlock()
	if execution != nil && execution.input.CommandID == command.CommandID {
		select {
		case <-execution.started:
		case <-execution.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	service.storage.mu.Lock()
	message, err := service.storage.chatMessageLocked(command.MessageID)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if message == nil || message.ThreadID != child.ID || message.TurnID == "" {
		return nil, sshPromptError("CHAT_EDIT_START_FAILED", "The revised message could not start. The original conversation and edit are retained.")
	}
	return service.bindChatVersion(ctx, child.WorktreeID, tab, *child.ParentThreadID, child.ID, "")
}

func (service *ChatService) bindChatVersion(ctx context.Context, worktree, tab, from, to, key string) (*c.ChatTabCreateResult, error) {
	service.sessions.mu.Lock()
	defer service.sessions.drainNotifications()
	defer service.sessions.mu.Unlock()
	s := service.storage
	s.mu.Lock()
	source, err := s.chatThreadLocked(from)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// A Chat placed elsewhere changes only its Threads; its Tab owner rebinds.
	var sessionCopy *c.ChatView
	var replacement *c.ChatTab
	if !source.PlacedElsewhere {
		session, err := service.sessions.getWorktreeLocked(worktree)
		if err != nil {
			return nil, err
		}
		if sessionCopy, replacement, err = rebindChatTab(session, tab, from, to); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	err = s.transaction(func() error {
		origin, e := s.chatThreadLocked(from)
		if e != nil {
			return e
		}
		target, e := s.chatThreadLocked(to)
		if e != nil {
			return e
		}
		a, b := versionBranch(*origin), versionBranch(*target)
		if a.Root != b.Root || origin.WorktreeID != worktree || target.WorktreeID != worktree ||
			origin.ArchivedAt != nil || target.ArchivedAt != nil || key != "" && (chatVersionBusy(origin) || chatVersionBusy(target) || len(origin.EditDraft) > 0 && string(origin.EditDraft) != "null" || a.Path[key] == "" || b.Path[key] == "") {
			return errors.New("The selected version is unavailable")
		}
		if replacement != nil {
			replacement.Title = target.Title
		}
		if from != to {
			if key == "" {
				var submitted chatVersionSubmission
				if json.Unmarshal(target.BranchSubmission, &submitted) != nil || submitted.SourceThreadID != origin.ID {
					return errors.New("The edited Chat submission changed")
				}
				submitted.Dispatched = true
				target.BranchSubmission, _ = json.Marshal(submitted)
				var edit c.ChatMessageEditDraft
				if json.Unmarshal(origin.EditDraft, &edit) == nil && edit.MessageID == submitted.MessageID && edit.Content == submitted.Content && sameEditDocument(edit.Document, submitted.Document) {
					origin.EditDraft = nil
				}
			}
			a.Active, b.Active, b.SelectedAt = false, true, chatNow()
			origin.Branch, _ = json.Marshal(a)
			target.Branch, _ = json.Marshal(b)
			if _, e = s.writeChatThreadLocked(origin); e != nil {
				return e
			}
			if _, e = s.writeChatThreadLocked(target); e != nil {
				return e
			}
		}
		if sessionCopy == nil {
			return nil
		}
		return s.writeChatViewLocked(ctx, sessionCopy, chatNow())
	})
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if sessionCopy != nil {
		service.sessions.commitPersistedLocked(sessionCopy)
	}
	snapshot, err := service.storage.ReadChatSnapshot(to, 25, nil)
	return &c.ChatTabCreateResult{ChatView: sessionCopy, Snapshot: snapshot}, err
}

// rebindChatTab returns a copy of session in which a Chat Tab shows Thread to
// instead of from. tab names the Tab; when empty, the Tab showing from is used.
// The returned Tab belongs to the copy so the caller can update its title. A
// Thread may be shown by only one Tab.
func rebindChatTab(session *c.ChatView, tab, from, to string) (*c.ChatView, *c.ChatTab, error) {
	if tab == "" {
		if source := chatTabForThread(session, from); source != nil {
			tab = source.ID
		}
	}
	index := slices.IndexFunc(session.Tabs, func(item c.ViewTab) bool {
		chat, ok := item.(*c.ChatTab)
		return ok && chat.ID == tab && (chat.ThreadID == from || chat.ThreadID == to)
	})
	if index < 0 {
		return nil, nil, errors.New("The Chat Tab is unavailable")
	}
	if slices.ContainsFunc(session.Tabs, func(item c.ViewTab) bool {
		chat, ok := item.(*c.ChatTab)
		return ok && chat.ID != tab && chat.ThreadID == to
	}) {
		return nil, nil, errors.New("The selected Chat version is already open")
	}
	next := *session
	next.Tabs = slices.Clone(session.Tabs)
	replacement := *session.Tabs[index].(*c.ChatTab)
	replacement.ThreadID = to
	next.Tabs[index] = &replacement
	return &next, &replacement, nil
}

func (s *SQLiteStorage) readChatVersionsLocked(thread c.ChatThread) (json.RawMessage, error) {
	branch := versionBranch(thread)
	if len(branch.Path) == 0 {
		return nil, nil
	}
	rows, err := s.conn.QueryContext(context.Background(), `SELECT `+chatSQL(chatThreadJSON, "t")+` FROM chat_threads t WHERE `+chatSQL(chatThreadInWorktree, "t")+` AND json_extract(t.snapshot_json,'$.branch.rootThreadId')=? ORDER BY json_extract(t.snapshot_json,'$.createdAt'),t.thread_id`, thread.WorktreeID, branch.Root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := map[string][]string{}
	for rows.Next() {
		var raw []byte
		var item c.ChatThread
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if item.ArchivedAt != nil {
			continue
		}
		for key := range versionBranch(item).Path {
			groups[key] = append(groups[key], item.ID)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var result []chatVersionChoice
	for key := range branch.Path {
		if choices := groups[key]; len(choices) > 1 {
			result = append(result, chatVersionChoice{key, thread.ID, choices})
		}
	}
	if len(result) == 0 {
		return nil, nil
	}
	slices.SortFunc(result, func(a, b chatVersionChoice) int { return strings.Compare(a.MessageKey, b.MessageKey) })
	return json.Marshal(result)
}
