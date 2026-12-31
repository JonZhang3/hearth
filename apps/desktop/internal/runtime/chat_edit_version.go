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
type chatForkInput struct {
	ThreadID, MessageID, OperationID, TabID, TargetGroupID string
	sourceCursor                                           string
	replyPrefix                                            []c.ChatMessage
	// discardFork removes the Provider fork when the Chat is not saved.
	discardFork func()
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
	return t.Status == "running" || t.ActiveTurnID != nil || t.ComposerBlock != "" ||
		t.MessageQueue != nil && len(t.MessageQueue.Items) > 0
}

// Serialize rewinds and forks across the Threads sharing the same original Chat.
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

// forkReply opens a new Chat that continues from one of the replies.
func (service *ChatService) forkReply(ctx context.Context, input chatForkInput) (*c.ChatTabCreateResult, error) {
	service.releaseIdleProvider(input.ThreadID)
	operation, uuidErr := uuid.Parse(input.OperationID)
	if uuidErr != nil || operation.String() != input.OperationID || input.TabID == "" || input.OperationID == input.ThreadID {
		return nil, errors.New("invalid Chat fork operation")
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
			return nil, errors.New("Chat fork identity belongs to an unrelated operation")
		}
		if len(existing.Thread.Branch) == 0 {
			return service.openReplyFork(existing.Thread, input)
		}
		return nil, errors.New("Chat fork identity already in use")
	}
	thread := source.Thread
	if thread.IsSideChat() {
		// A fork of a side chat would become a top-level Chat.
		return nil, sshPromptError("CHAT_SIDE_UNSUPPORTED", "Messages in a side chat can't be edited or forked.")
	}
	if !thread.PlacedElsewhere {
		worktreeSession, err := service.sessions.GetWorktree(thread.WorktreeID)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(worktreeSession.TabGroups, func(group c.ViewTabGroup) bool { return group.ID == input.TargetGroupID }) || core.HasViewTab(worktreeSession, input.TabID) {
			return nil, errors.New("The target Tab Group or Tab is unavailable")
		}
	}
	if thread.ArchivedAt != nil || chatVersionBusy(&thread) || len(source.PendingInteractions) > 0 {
		return nil, sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before forking the Chat.")
	}
	if err := service.bringMovedSession(ctx, thread.ID); err != nil {
		return nil, err
	}
	service.storage.mu.Lock()
	message, err := service.storage.forkReplyLocked(thread, input.MessageID)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	session, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return nil, err
	}
	boundary, prefix, err := service.replyForkBoundary(ctx, thread, *message, session)
	if err != nil {
		return nil, err
	}
	input.replyPrefix = prefix
	if thread.ProviderInstanceID == nil || session == nil || session.ResumeCursor == nil ||
		(session.NativeSessionID != boundary.SessionID && (session.NativeSessionID != "" || session.ResumeCursor.ThreadID != boundary.SessionID)) || session.Provider != boundary.Provider || session.ResumeCursor.Provider != session.Provider || session.ProviderInstanceID != *thread.ProviderInstanceID {
		return nil, sshPromptError("CHAT_EDIT_BOUNDARY_UNAVAILABLE", "The reply no longer belongs to this conversation.")
	}
	input.sourceCursor = session.ResumeCursor.ThreadID
	worktree, err := service.historyWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Path != session.CWD {
		return nil, errors.New("Chat fork Worktree changed")
	}
	timeout := 30 * time.Second
	switch boundary.Provider {
	case "pi":
		timeout = 5 * time.Minute
	case "antigravity", "grok":
		timeout = sideForkLimit // It starts its MCP servers for the copy and to read it.
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if boundary.Provider != "codex" {
		if boundary.Provider == "claude" {
			session.ClaudeFork = &boundary
			session.ClaudeRewind, session.LastAssistantUUID = "", boundary.NativeID
			return service.commitReplyFork(ctx, thread, *message, session, uuid.NewString(), input)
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
			return service.commitReplyFork(ctx, thread, *message, session, child, input)
		}
		if config.Kind == "antigravity" {
			child, err := service.forkAntigravity(ctx, thread, *config, worktree.Path, env, boundary.SessionID, boundary.NativeID)
			if err != nil {
				return nil, err
			}
			session.LastAssistantUUID = boundary.NativeID
			input.discardFork = func() { discardAntigravitySession(*config, worktree.Path, env, home, child) }
			return service.commitReplyFork(ctx, thread, *message, session, child, input)
		}
		if config.Kind == "grok" {
			child, err := forkGrok(ctx, *config, worktree.Path, env, boundary.SessionID, boundary.NativeID)
			if err != nil {
				return nil, err
			}
			input.discardFork = func() { discardGrokSession(*config, worktree.Path, env, child) }
			return service.commitReplyFork(ctx, thread, *message, session, child, input)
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
		return service.commitReplyFork(ctx, thread, *message, session, child, input)
	}
	selection := session.ModelSelection
	if selection == nil {
		return nil, errors.New("Chat fork model is unavailable")
	}
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		return nil, err
	}
	// Fork in the account's shared app-server, which may have the source
	// loaded, and keep the fork loaded there with its own MCP servers.
	launch := codexHostLaunch{config: target.config, usageConfig: target.usageConfig, usageAccount: target.usageAccount, env: target.env, home: target.home}
	host, err := service.acquireCodexHost(ctx, launch)
	if err != nil {
		return nil, err
	}
	defer host.release()
	options := codex.ThreadOptions{CWD: worktree.Path, RuntimeMode: thread.RuntimeMode, Selection: selection}
	if boundary.Kind == "through-turn" {
		options.ForkID, options.LastTurnID = boundary.SessionID, boundary.NativeID
	}
	owner := c.ChatThread{ID: input.OperationID, Profile: thread.Profile}
	opened, err := service.openCodexThread(ctx, host, launch, owner, options)
	if err != nil {
		return nil, err
	}
	if opened.Thread.ID == boundary.SessionID {
		return nil, errors.New("Provider did not create a separate Chat")
	}
	// If the Chat cannot be saved, no Chat owns the fork, which would
	// remain as an empty conversation.
	input.discardFork = func() { host.discard(opened.Thread.ID) }
	return service.commitReplyFork(ctx, thread, *message, session, opened.Thread.ID, input)
}

// Route extension dialogs to the source while Pi prepares the independent child.
func (service *ChatService) forkPiVersion(ctx context.Context, thread c.ChatThread, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, session chatNativeSession, boundary chatEditBoundary, operation string) (string, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	service.mu.Lock()
	execution, err := service.holdChatLocked(thread, operation, cancel)
	service.mu.Unlock()
	if err != nil {
		return "", "", err
	}
	defer service.releaseChat(execution)
	return service.forkHeldPi(ctx, execution, thread, cfg, cwd, env, session, boundary)
}

func (service *ChatService) forkHeldPi(ctx context.Context, execution *chatExecution, thread c.ChatThread, cfg c.ProviderInstanceConfig, cwd string, env map[string]string, session chatNativeSession, boundary chatEditBoundary) (string, string, error) {
	questions := service.piActionQuestions(execution, thread, cfg)
	defer questions.expirePiQuestions()
	operationKind := "fork"
	if boundary.Kind == "clone" {
		operationKind = "clone"
	}
	return forkPiChat(ctx, cfg, cwd, env, session.ResumeCursor.ThreadID, boundary.SessionID, boundary.NativeID, operationKind, questions)
}

func (service *ChatService) commitReplyFork(ctx context.Context, source c.ChatThread, message c.ChatMessage, native *chatNativeSession, forkID string, input chatForkInput) (*c.ChatTabCreateResult, error) {
	now := chatNow()
	child := source
	child.CreatedBy = "user"
	child.ID, child.ParentThreadID, child.BranchRequestKey = input.OperationID, &source.ID, message.ID
	child.CreatedAt, child.UpdatedAt = now, now
	child.EditDraft, child.AgentTurn, child.PendingPlanRequest = nil, nil, nil
	child.ComposerSubmissions, child.FailedComposerMessageIDs, child.MessageQueue = nil, nil, nil
	child.ActiveTurnID, child.LatestTurn = nil, nil
	child.TitleRead, child.TurnConfiguration, child.Usage = nil, nil, nil
	child.PlanExecution, child.PendingPlanRequest, child.PlanHandOff, child.SkippedPlan = nil, nil, nil, nil
	child.Status, child.Draft, child.DraftDocument, child.DraftRevision = "idle", "", nil, 0
	// The fork keeps everything up to and including the reply.
	cutoff := message.Ordinal + 1
	child.NextOrdinal, child.MessageCount = cutoff, 0
	child.Branch, child.Rewinds = nil, 0
	child.Title = limitText(source.Title, 145) + " (fork)"

	if native != nil {
		native.ThreadID, native.ResumeCursor.ThreadID, native.CreatedAt, native.UpdatedAt, native.Status = child.ID, forkID, now, now, "ready"
		native.ActiveTurnID = ""
		if native.Provider != "pi" {
			native.NativeSessionID = forkID
		}
	}
	var boundaries map[string]chatEditBoundary
	if native != nil && native.Provider != "claude" {
		var err error
		boundaries, err = service.verifyReplyFork(ctx, source, *native, input.replyPrefix)
		if err != nil {
			if native.Provider == "pi" {
				err = errors.Join(err, os.Remove(forkID))
			}
			if input.discardFork != nil {
				input.discardFork()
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
			return errors.New("Chat became unavailable while preparing the fork")
		}
		if input.sourceCursor != "" {
			owner, err := s.readChatNativeSessionLocked(source.ID)
			if err != nil {
				return err
			}
			if owner == nil || owner.ResumeCursor == nil || owner.ResumeCursor.ThreadID != input.sourceCursor || current.ProviderInstanceID == nil || owner.ProviderInstanceID != *current.ProviderInstanceID {
				return errors.New("The source Provider session changed during the fork")
			}
		}
		latest, e := s.forkReplyLocked(*current, message.ID)
		if e != nil {
			return e
		}
		if !bytes.Equal(latest.EditBoundary, message.EditBoundary) {
			return errors.New("The reply changed while preparing the fork")
		}
		prior, e := s.chatMessagesBeforeLocked(ctx, source.ID, cutoff)
		if e != nil {
			return e
		}
		prior = slices.DeleteFunc(prior, func(item c.ChatMessage) bool { return slices.Contains(current.FailedComposerMessageIDs, item.ID) })
		child.LastAcceptedProviderID = acceptedChatProvider(prior)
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
			if item.Role == "user" {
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
			item.ID, item.ThreadID = uuid.NewString(), child.ID
			raw, _ = json.Marshal(item)
			if _, e = s.conn.ExecContext(ctx, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?)`, item.ID, child.ID, raw, item.CreatedAt, item.UpdatedAt); e != nil {
				return e
			}
		}
		rows, e := s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.ordinal')<?`, source.ID, cutoff)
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
				// The fork owns a reference to the same immutable evidence.
				if _, e = s.conn.ExecContext(ctx, `INSERT INTO chat_turn_evidence
					SELECT ?,turn_id,checkout,path,hash,summary FROM chat_turn_evidence
					WHERE thread_id=? AND turn_id=? ON CONFLICT DO NOTHING`, child.ID, source.ID, item.LogicalTurnID); e != nil {
					return e
				}
			}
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
		_, e = s.writeChatThreadLocked(&child)
		return e
	})
	if err != nil && copyingAttachments {
		err = errors.Join(err, os.RemoveAll(service.chatAttachmentDirectory(child.ID)))
	}
	s.mu.Unlock()
	if err != nil {
		// The published Pi session belongs to the new Chat only after commit.
		if native != nil && native.Provider == "pi" {
			err = errors.Join(err, os.Remove(forkID))
		}
		if input.discardFork != nil {
			input.discardFork()
		}
		return nil, err
	}
	return service.openReplyFork(child, input)
}

// acceptedChatProvider is the Provider instance that accepted the last of a
// Chat's messages, or nil when they do not tell.
func acceptedChatProvider(messages []c.ChatMessage) *string {
	for _, message := range slices.Backward(messages) {
		if message.Role == "user" && message.AcceptedProviderID != "" {
			return &message.AcceptedProviderID
		}
	}
	return nil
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
