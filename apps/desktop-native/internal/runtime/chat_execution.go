package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

type chatExecution struct {
	managedChild                          bool
	providerAgents                        map[string]bool
	piTerminalAt                          map[string]time.Time
	actionQuestions                       bool // A standalone Composer action routes its dialogs through the owning Chat.
	mu                                    sync.Mutex
	projectionMu                          sync.Mutex
	client                                *codex.Client
	session                               *codex.Session
	providerReply                         func(context.Context, string, string, map[string][]string) error
	cancel                                context.CancelFunc
	done                                  chan struct{}
	started                               chan struct{} // Closed once the Provider accepts this edited turn.
	startedOnce                           sync.Once
	logicalTurn                           string
	input                                 c.ChatSendInput
	stoppedAt                             time.Time
	stopDone                              chan struct{}
	stopErr                               error
	messages                              map[string]*c.ChatMessage
	activities                            map[string]*c.ChatActivity
	worktreeID                            string
	providerInstanceID                    string
	providerAccountID                     string
	turnBaseline                          *sourceTurnBaseline
	turnPatch                             string
	turnCaptureActive, turnCaptureOverlap atomic.Bool
	timing                                *chatTurnTiming
}

// stopped tells whether the user stopped this turn.
func (e *chatExecution) stopped() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.stoppedAt.IsZero()
}

func (e *chatExecution) confirmVersionStart() {
	if e.started != nil {
		e.startedOnce.Do(func() { close(e.started) })
	}
}

type chatNativeSession struct {
	// Claude forks materialize on the child CLI's first launch. Clear the source only after its independent cursor is confirmed.
	ClaudeFork            *chatEditBoundary `json:"claudeFork,omitempty"`
	LastAssistantUUID     string            `json:"lastAssistantUuid,omitempty"`
	NativeSessionID       string            `json:"nativeSessionId,omitempty"`
	ThreadID              string            `json:"threadId"`
	ProviderInstanceID    string            `json:"providerInstanceId"`
	ProviderAccountID     json.RawMessage   `json:"providerAccountId,omitempty"`
	Provider              string            `json:"provider"`
	Status                string            `json:"status"`
	CWD                   string            `json:"cwd"`
	RuntimeMode           string            `json:"runtimeMode"`
	AutoAcceptPermissions bool              `json:"autoAcceptPermissions,omitempty"`
	ModelSelection        *c.ModelSelection `json:"modelSelection,omitempty"`
	ResumeCursor          *struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	} `json:"resumeCursor,omitempty"`
	ActiveTurnID string `json:"activeTurnId,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	LastError    string `json:"lastError,omitempty"`
}

// StartTurn registers the command durably before slow Provider startup. A retry
// of an accepted command observes the same submission, never another execution.
func (service *ChatService) StartTurn(input c.ChatSendInput) (*c.ChatTurnStartResult, error) {
	trimmed := strings.TrimSpace(input.Content)
	input.Document = core.TrimChatDocument(input.Content, trimmed, input.Document)
	input.Content = trimmed
	if input.CommandID == "" || len(input.CommandID) > 256 || input.ThreadID == "" || input.MessageID == "" || core.ChatMessageTooLong(input.Content) {
		return nil, errors.New("invalid Chat submission")
	}
	if _, err := time.Parse(time.RFC3339Nano, input.CreatedAt); err != nil {
		return nil, errors.New("invalid Chat submission timestamp")
	}
	if input.Source == "" {
		input.Source = "user"
	}
	if input.Source != "user" && input.Source != "agent-notification" {
		return nil, errors.New("invalid Chat message source")
	}
	sourcePlan, err := readChatPlanSource(input.Document)
	if err != nil {
		return nil, err
	}
	original := input
	prompt, err := chatProviderPrompt(input)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(prompt) == "" && !hasChatSubmissionContent(input.Content, input.Document) {
		return nil, errors.New("invalid Chat submission")
	}
	if err := service.synchronizeHistoryBeforeSend(input.ThreadID); err != nil {
		return nil, err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.closed {
		return nil, errors.New("Chat service closed")
	}
	queued, replayed := false, false
	worktreeID := ""
	logical := uuid.NewString()
	err = service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
		worktreeID = thread.WorktreeID
		if thread.IsSideChat() && thread.SideMode == c.ChatSideModeExpired {
			return errSideChatExpired
		}
		for _, submission := range thread.ComposerSubmissions {
			if submission.CommandID == input.CommandID {
				if submission.MessageID != input.MessageID || (sourcePlan == nil && submission.Content != input.Content) {
					return sshPromptError("CHAT_COMMAND_ID_CONFLICT", "The command already belongs to another submission.")
				}
				var fingerprint string
				if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT fingerprint FROM chat_composer_submissions WHERE command_id=? AND thread_id=?`, input.CommandID, input.ThreadID).Scan(&fingerprint); err == nil {
					normalized := input
					normalized.ExpectedDraftRevision = nil
					raw, err := json.Marshal(normalized)
					if err != nil {
						return err
					}
					if fingerprint != fmt.Sprintf("%x", sha256.Sum256(raw)) {
						return sshPromptError("CHAT_COMMAND_ID_CONFLICT", "This command contains different content.")
					}
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				replayed = true
				queued = submission.WasQueued
				return nil
			}
		}
		var commandOwner string
		if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT thread_id FROM chat_command_receipts WHERE command_id=?`, input.CommandID).Scan(&commandOwner); err == nil {
			return sshPromptError("CHAT_COMMAND_ID_CONFLICT", "The command already belongs to another submission.")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var messageExists bool
		if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE message_id=?)`, input.MessageID).Scan(&messageExists); err != nil {
			return err
		}
		if messageExists {
			return sshPromptError("CHAT_MESSAGE_ID_CONFLICT", "The message already belongs to another submission.")
		}
		if thread.ArchivedAt != nil || thread.ArchiveOperation != nil && string(thread.ArchiveOperation) != "null" {
			return sshPromptError("CHAT_ARCHIVED", "Restore the Chat before sending a message.")
		}
		binding, err := service.storage.resolveWorktreeBindingLocked(thread.WorktreeID)
		if err != nil {
			return err
		}
		if binding.Host.Kind != "local" {
			return sshPromptError("REMOTE_EXECUTION_REQUIRED", "This Chat must run on its Worktree host.")
		}
		if thread.ComposerBlock == "active-writer" {
			return sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer.")
		}
		if input.ExpectedDraftRevision != nil && *input.ExpectedDraftRevision != thread.DraftRevision {
			return sshPromptError("CHAT_DRAFT_REVISION_CONFLICT", "The draft changed before it could be sent.")
		}
		if err := service.validateChatAttachments(input); err != nil {
			return err
		}
		if thread.ProviderInstanceID == nil || thread.ModelID == nil {
			return sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "Select an available Provider and model before sending.")
		}
		if chatDraftNativeCommand(input) != "" {
			var stored []byte
			if err := service.storage.conn.QueryRowContext(context.Background(), `SELECT config_json FROM provider_instances WHERE instance_id=?`, *thread.ProviderInstanceID).Scan(&stored); err != nil {
				return err
			}
			var config c.ProviderInstanceConfig
			if json.Unmarshal(stored, &config) != nil || !config.Enabled || config.Kind != "opencode" && config.Kind != "pi" && config.Kind != "claude" {
				return sshPromptError("CHAT_COMMAND_UNSUPPORTED", "This Provider cannot run the selected command in Native Chat.")
			}
		}
		queued = service.live[thread.ID] != nil || thread.Status == "running" || thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0
		if queued && (!input.AllowQueue || sourcePlan != nil) {
			return sshPromptError("CHAT_TURN_RUNNING", "The Chat already has an active Turn.")
		}
		if sourcePlan != nil {
			if input.ComposerDraft != nil || input.ExpectedDraftRevision != nil {
				return errors.New("Plan implementation cannot consume a Composer draft")
			}
			input.Content, err = service.storage.reserveChatPlanLocked(thread, sourcePlan, input.MessageID)
			if err != nil {
				return err
			}
		} else if len(thread.PlanExecution) != 0 {
			return errors.New("Plan implementation is still running")
		} else if !queued {
			thread.PendingPlanRequest = nil
		}
		submission := c.ChatComposerSubmission{CommandID: input.CommandID, MessageID: input.MessageID, ThreadID: thread.ID, Status: "preparing", Content: input.Content, Document: input.Document, CreatedAt: input.CreatedAt, WasQueued: queued}
		if queued {
			submission.Status = "queued"
			if thread.MessageQueue == nil {
				thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{}}
			}
			thread.MessageQueue.Items = append(thread.MessageQueue.Items, c.ChatQueuedMessage{CommandID: input.CommandID, MessageID: input.MessageID, Content: input.Content, Document: input.Document, CreatedAt: input.CreatedAt})
		} else {
			if input.Source == "user" && thread.MessageQueue != nil && len(thread.MessageQueue.Items) == 0 {
				thread.MessageQueue = nil
			}
			if thread.MessageCount == 0 && !thread.ManualTitle && thread.Title == c.DefaultChatTitle {
				content := input.Content
				if thread.IsSideChat() {
					// A side chat keeps its first message's first line as its name.
					content = firstChatLine(content)
				} else {
					thread.TitleRead, _ = json.Marshal(nativeChatTitleState{MessageID: input.MessageID, TurnID: logical, Status: "pending"})
				}
				title := []rune(strings.Join(strings.FieldsFunc(content, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' }), " "))
				if len(title) > 80 {
					title = title[:80]
				}
				// The cut can end on the space between two words.
				if trimmed := strings.TrimSpace(string(title)); trimmed != "" {
					thread.Title = trimmed
				}
			}
			if service.accounts != nil && thread.MessageCount == 0 && !thread.ConfigurationLocked && len(thread.ProviderAccountID) == 0 {
				if err := service.storage.bindDefaultChatAccount(thread); err != nil {
					return err
				}
			}
			beginChatTurnConfiguration(thread)
			thread.Status = "running"
			thread.ActiveTurnID = &logical
			thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: input.CreatedAt}
			thread.ConfigurationLocked = true
			versionKey := ""
			if input.CommandID == thread.ID && len(thread.BranchSubmission) > 0 {
				var saved chatVersionSubmission
				if json.Unmarshal(thread.BranchSubmission, &saved) == nil {
					versionKey = saved.MessageKey
				}
			}
			write.Messages = append(write.Messages, c.ChatMessage{ID: input.MessageID, ThreadID: thread.ID, Ordinal: thread.NextOrdinal, VersionKey: versionKey, LogicalTurnID: logical, Role: "user", Source: input.Source, Stream: "assistant", Content: input.Content, Document: input.Document, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: input.CreatedAt, UpdatedAt: chatNow()})
			thread.NextOrdinal++
			thread.MessageCount++
		}
		if !queued {
			if _, err := service.storage.conn.ExecContext(context.Background(), `UPDATE provider_history_imports SET activated_at=? WHERE thread_id=? AND activated_at IS NULL`, chatNow(), thread.ID); err != nil {
				return err
			}
		}
		thread.ComposerSubmissions = append(thread.ComposerSubmissions, submission)
		write.CommandID = input.CommandID
		write.Original = &original
		if input.ComposerDraft != nil {
			thread.Draft = ""
			thread.DraftDocument = nil
			thread.DraftRevision++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !queued && !replayed {
		service.resources.SetAgentActivity(worktreeID, input.ThreadID, "connecting")
	}
	snapshot, err := service.publish(input.ThreadID)
	if err != nil {
		if !queued && !replayed {
			service.resources.SetAgentActivity(worktreeID, input.ThreadID, "idle")
		}
		return nil, err
	}
	disposition := "preparing"
	if queued {
		disposition = "queued"
	}
	if !queued && !replayed {
		ctx, cancel := context.WithCancel(context.Background())
		execution := &chatExecution{managedChild: snapshot.Thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: logical, input: input, worktreeID: snapshot.Thread.WorktreeID, providerInstanceID: *snapshot.Thread.ProviderInstanceID, timing: newChatTurnTiming(input.ThreadID)}
		if input.CommandID == input.ThreadID && len(snapshot.Thread.BranchSubmission) > 0 {
			execution.started = make(chan struct{})
		}
		_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &execution.providerAccountID)
		service.live[input.ThreadID] = execution
		service.navigationCompletions.Delete(input.ThreadID)
		service.navigationLive.Store(input.ThreadID, true)
		if service.navigationRefresh != nil {
			_ = service.navigationRefresh(input.ThreadID)
		}
		service.publishPlanOwner(input)
		go service.runTurn(ctx, execution, snapshot.Thread)
	}
	result := &c.ChatTurnStartResult{CommandID: input.CommandID, Sequence: snapshot.SnapshotSequence, Disposition: disposition}
	if input.ComposerDraft != nil {
		result.Snapshot = snapshot
	}
	return result, nil
}

func environmentMap() map[string]string {
	result := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			result[name] = value
		}
	}
	return result
}

// Resolve the frozen Chat account for every Provider operation, including resumed sessions.
func (service *ChatService) chatLaunchEnvironment(thread c.ChatThread, config c.ProviderInstanceConfig, cwd string) (c.ProviderInstanceConfig, map[string]string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return config, nil, "", err
	}
	var overrides map[string]*string
	if len(thread.ProviderAccountID) > 0 && string(thread.ProviderAccountID) != "null" {
		var id *string
		if service.accounts == nil || json.Unmarshal(thread.ProviderAccountID, &id) != nil || id == nil {
			return config, nil, "", errors.New("The Chat Provider account is not available")
		}
		owned, err := service.accounts.Resolve(config, &id)
		if err != nil || owned.AccountID == nil || *owned.AccountID != *id {
			return config, nil, "", errors.New("The Chat Provider account is not available")
		}
		config, overrides = owned.Config, owned.EnvironmentOverrides
	}
	env, err := BuildProviderEnvironment(config, environmentMap(), overrides, home, cwd)
	if err != nil {
		return config, nil, "", err
	}
	if config.Kind == "pi" {
		env["PI_CODING_AGENT_DIR"] = providerPiAgentDir(config, home, cwd)
	}

	return config, env, home, nil
}

// chatLaunchTarget is everything a turn or a warm-up needs to start a Chat's
// Provider: the resolved Worktree, configuration, model and environment.
type chatLaunchTarget struct {
	worktree     *c.Worktree
	config       c.ProviderInstanceConfig
	selection    *c.ModelSelection
	env          map[string]string
	home         string
	native       *chatNativeSession
	usageConfig  c.ProviderInstanceConfig
	usageAccount *string
	accountID    string // The Chat's Provider account, empty for the default one.
}

func (service *ChatService) resolveChatLaunch(thread c.ChatThread) (*chatLaunchTarget, error) {
	worktree, err := service.storage.GetWorktree(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	binding, err := service.storage.ResolveWorktreeBinding(thread.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" || binding == nil || binding.Host.Kind != "local" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "This Chat requires an available execution host.")
	}
	if service.registry == nil {
		return nil, errors.New("Provider Registry unavailable")
	}
	if thread.ProviderInstanceID == nil || thread.ModelID == nil {
		return nil, sshPromptError("PROVIDER_NOT_READY", "This Provider's native Chat adapter is not ready.")
	}
	config, err := service.registry.Config(*thread.ProviderInstanceID)
	if err != nil {
		return nil, err
	}
	if config == nil || !config.Enabled {
		return nil, sshPromptError("PROVIDER_NOT_READY", "This Provider's native Chat adapter is not ready.")
	}
	target := &chatLaunchTarget{worktree: worktree, usageConfig: *config}
	_ = json.Unmarshal(thread.ProviderAccountID, &target.usageAccount)
	if target.usageAccount != nil {
		target.accountID = *target.usageAccount
	}
	view, err := service.registry.Capture()
	if err != nil {
		return nil, err
	}
	target.selection = view.resolveNativeChatLaunch(c.ModelSelection{InstanceID: *thread.ProviderInstanceID, Model: *thread.ModelID, Options: thread.ModelOptions}, config.Kind)
	if target.selection == nil {
		return nil, sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The selected Provider or model is not ready.")
	}
	target.config, target.env, target.home, err = service.chatLaunchEnvironment(thread, *config, worktree.Path)
	if err != nil {
		return nil, err
	}
	if target.native, err = service.storage.readChatNativeSession(thread.ID); err != nil {
		return nil, err
	}
	if n := target.native; n != nil && (n.CWD != worktree.Path || n.ProviderInstanceID != target.config.InstanceID || n.Provider != target.config.Kind || !equalChatAccounts(n.ProviderAccountID, thread.ProviderAccountID)) {
		return nil, errors.New("Provider session ownership mismatch")
	}
	return target, nil
}

func (service *ChatService) runTurn(ctx context.Context, execution *chatExecution, thread c.ChatThread) {
	defer close(execution.done)
	defer service.releaseExecution(thread.ID, execution)
	var client *codex.Client
	finish := func(err error) { service.finishExecution(execution, thread.ID, err) }
	target, err := service.resolveChatLaunch(thread)
	if err != nil {
		finish(err)
		return
	}
	worktree, config, selection, env, home, native := target.worktree, &target.config, target.selection, target.env, target.home, target.native
	usageConfig, usageAccount := target.usageConfig, target.usageAccount
	execution.timing.mark("prepare")

	if native != nil {
		lease, err := acquireChatWriter(*native, *config)
		if err != nil {
			finish(err)
			return
		}
		if lease != nil {
			defer func() { _ = lease.Close() }()
		}
		access := "available"
		if !isTemporarySideChat(thread) {
			// A temporary side chat's fork has no rollout; its process holds it.
			access = providerSessionAccess(ctx, *native, *config, env, home)
		}
		if access == "occupied" {
			finish(sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer."))
			return
		}
		// Another client of the Provider archived or deleted this session. Resuming
		// it would fail inside the Provider; fail the turn with a typed error so the
		// Chat view re-inspects and shows the restore notice instead.
		access = service.confirmSessionAccess(thread.ID, access)
		if access == "archived" {
			finish(sshPromptError("PROVIDER_SESSION_ARCHIVED", "Another app archived this conversation. Restore it before sending."))
			return
		}
		if access == "missing" {
			finish(sshPromptError("PROVIDER_SESSION_MISSING", "Another app deleted this conversation."))
			return
		}
		if config.Kind == "pi" && native.ResumeCursor != nil && access != "available" {
			finish(piSessionOwnershipError())
			return
		}
	}
	execution.timing.mark("access")
	if config.Kind != "codex" {
		failure := service.runOtherChatProvider(ctx, execution, thread, *config, selection, worktree.Path, env, home)
		if config.Kind == "claude" && errors.Is(failure, errChatTurnComplete) {
			service.usage.refreshAfterClaudeTurn(config.InstanceID, usageAccount)
		}
		finish(failure)
		return
	}
	fingerprint := service.codexLaunchFingerprint(*config, worktree.Path, env, home)
	resume := ""
	if native != nil && native.ResumeCursor != nil {
		resume = native.ResumeCursor.ThreadID
	}
	temporary := isTemporarySideChat(thread)
	var process *codexProcess
	if temporary {
		// Only the process that forked a temporary side chat holds it.
		if process, err = service.takeTemporarySide(ctx, thread, fingerprint, resume); err != nil {
			finish(err)
			return
		}
	} else {
		process, _ = service.providerProcesses.checkout(ctx, thread.ID, fingerprint).(*codexProcess)
	}
	// A kept process serves only the session it loaded; another cursor
	// launches fresh, as one client cannot hold two session pumps.
	if !temporary && process != nil && process.session != nil && process.session.ThreadID() != resume {
		go process.close()
		process = nil
	}
	if process == nil {
		if process, err = service.startCodexProcess(ctx, thread, *config, worktree.Path, env, usageConfig, usageAccount); err != nil {
			finish(err)
			return
		}
		execution.timing.mark("launch")
	} else {
		execution.timing.mark("reuse")
	}
	client = process.client
	// Only a turn that completes cleanly hands the process back for reuse.
	retained := false
	defer func() {
		if retained {
			return
		}
		if temporary && ctx.Err() == nil && process.alive() {
			// A failed or stopped Turn leaves the temporary side chat usable.
			service.keepTemporarySide(thread, *config, fingerprint, process)
			return
		}
		go process.close()
	}()
	execution.mu.Lock()
	execution.client = client
	execution.mu.Unlock()
	abort := context.AfterFunc(ctx, client.Close)
	defer abort()

	var opened codex.ThreadResult
	if temporary {
		// An ephemeral fork cannot be resumed; its turns start on it directly.
		opened.Thread.ID = resume
	} else if opened, err = client.OpenThread(ctx, codex.ThreadOptions{CWD: worktree.Path, ResumeID: resume, RuntimeMode: thread.RuntimeMode, Selection: selection}); err != nil {
		finish(err)
		return
	}
	execution.timing.mark("resume")
	if native == nil {
		native = &chatNativeSession{ThreadID: thread.ID, ProviderInstanceID: config.InstanceID, Provider: "codex", ProviderAccountID: thread.ProviderAccountID, CWD: worktree.Path, RuntimeMode: thread.RuntimeMode, CreatedAt: chatNow()}
	}
	native.Status = "ready"
	native.ModelSelection = selection
	native.UpdatedAt = chatNow()
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{Provider: "codex", ThreadID: opened.Thread.ID}
	if err = service.storage.writeChatNativeSession(native); err != nil {
		finish(err)
		return
	}
	if process.session == nil || process.session.ThreadID() != opened.Thread.ID {
		if process.session != nil {
			// A resumed cursor names a different thread; the old session's
			// event pump cannot share this client with a new one.
			finish(errors.New("Codex resumed a different Chat session"))
			return
		}
		if process.session, err = codex.NewSession(client, opened.Thread.ID); err != nil {
			finish(err)
			return
		}
	}
	session := process.session
	service.mu.Lock()
	execution.turnCaptureActive.Store(true)
	for _, other := range service.live {
		if other != execution && other.worktreeID == execution.worktreeID && other.turnCaptureActive.Load() {
			execution.turnCaptureOverlap.Store(true)
			other.turnCaptureOverlap.Store(true)
		}
	}
	service.mu.Unlock()
	defer execution.turnCaptureActive.Store(false)
	execution.turnBaseline = captureSourceTurnBaseline(ctx, worktree.Path)
	execution.timing.mark("baseline")
	// Consume before Start: the Provider may publish a terminal event before the
	// RPC response. The projection owner serializes those events independently.
	projected := make(chan error, 1)
	go func() {
		defer close(projected)
		for event := range session.Events() {
			if event.Method == "account/rateLimits/updated" {
				service.usage.ingestCodexLimits(usageConfig, usageAccount, event.Params)
			}
			if err := service.projectCodex(execution, opened.Thread.ID, event); err != nil {
				projected <- err
				if !errors.Is(err, errChatTurnComplete) {
					client.Close()
				}
				return
			}
		}
		projected <- session.Err()
	}()
	stopProjection := func() {
		client.Close()
		// Drain the projection worker while retaining the caller's error.
		for range projected {
		}
	}
	prompt, err := chatProviderPrompt(execution.input)
	if err == nil && service.skills != nil {
		var skills []string
		for _, span := range core.ReadChatDocument(execution.input.Content, execution.input.Document).Inline {
			if span.Invocation != "" {
				skills = append(skills, span.Invocation)
			}
		}
		prompt, err = service.skills.expandComposerSkills(ctx, *config, env, worktree.Path, prompt, execution.input.Content, nil, skills...)
	}
	if err != nil {
		stopProjection()
		finish(err)
		return
	}
	turnInput, err := service.resolveNativeChatAttachments(execution.input, prompt)
	if err != nil {
		stopProjection()
		finish(err)
		return
	}
	execution.timing.mark("prompt")
	result, err := session.Start(ctx, codex.TurnOptions{ThreadID: opened.Thread.ID, RuntimeMode: thread.RuntimeMode, Selection: selection, InteractionMode: thread.InteractionMode, Input: turnInput})
	if err != nil {
		stopProjection()
		finish(err)
		return
	}
	execution.timing.started("start")
	execution.mu.Lock()
	execution.session = session
	execution.mu.Unlock()
	err = service.storage.mutateChat(thread.ID, func(current *c.ChatThread, write *chatWrite) error {
		message, err := service.storage.chatMessageLocked(execution.input.MessageID)
		if err != nil {
			return err
		}
		if message != nil && message.ThreadID == thread.ID {
			recordAcceptedChatModel(current, write, message, thread.ModelID)
			message.Status = "done"
			if result.Turn.ID != "" && message.Source != "agent-notification" {
				boundary := chatEditBoundary{Provider: "codex", SourceThreadID: thread.ID, SessionID: opened.Thread.ID, Kind: "before-turn", NativeID: result.Turn.ID}
				var earlier bool
				if err := service.storage.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification' AND json_extract(snapshot_json,'$.ordinal')<?)`, thread.ID, message.Ordinal).Scan(&earlier); err == nil && !earlier {
					boundary.Kind, boundary.NativeID = "empty", ""
				}
				message.EditBoundary, _ = json.Marshal(boundary)
			}
			message.TurnID = execution.logicalTurn
			message.LogicalTurnID = execution.logicalTurn
			message.UpdatedAt = chatNow()
			write.Messages = append(write.Messages, *message)
		}
		for i := range current.ComposerSubmissions {
			if current.ComposerSubmissions[i].CommandID == execution.input.CommandID {
				current.ComposerSubmissions[i].Status = "started"
				current.ComposerSubmissions[i].Dispatched = true
			}
		}
		if current.LatestTurn != nil && current.LatestTurn.TurnID == execution.logicalTurn && current.LatestTurn.State == "running" {
			now := chatNow()
			if current.LatestTurn.StartedAt == nil {
				current.LatestTurn.StartedAt = &now
			}
		}
		return nil
	})
	if err != nil {
		stopProjection()
		finish(err)
		return
	}
	execution.confirmVersionStart()
	_, _ = service.publish(thread.ID)
	service.scheduleNativeChatTitle(*native, execution.logicalTurn, true)
	_ = result
	select {
	case err = <-projected:
		if completed, ok := service.navigationCompletions.Load(thread.ID); ok && completed == execution.logicalTurn {
			service.scheduleNativeChatTitle(*native, execution.logicalTurn, false)
		}
		// Hand the process back before finishing, so a queued follow-up that
		// finishing dispatches can already reuse it.
		if errors.Is(err, errChatTurnComplete) && !execution.stopped() && ctx.Err() == nil {
			if temporary {
				retained = true
				service.keepTemporarySide(thread, *config, fingerprint, process)
			} else if rollout := process.rolloutFor(ctx, env, home, opened.Thread.ID); rollout != "" {
				retained = true
				service.providerProcesses.checkin(&pooledProcess{threadID: thread.ID, instanceID: config.InstanceID, accountID: execution.providerAccountID, fingerprint: fingerprint, sessionFile: rollout, process: process}, providerKeepTTL)
			}
		}
		finish(err)
	case <-ctx.Done():
		stopProjection()
		finish(ctx.Err())
	}
}

func (s *SQLiteStorage) readChatNativeSession(id string) (*chatNativeSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readChatNativeSessionLocked(id)
}

func (s *SQLiteStorage) readChatNativeSessionLocked(id string) (*chatNativeSession, error) {
	var raw string
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM provider_sessions WHERE thread_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var value chatNativeSession
	err = json.Unmarshal([]byte(raw), &value)
	return &value, err
}

// chatHasAssistantMessage reports whether a Provider turn of the Chat produced
// an assistant message.
func (s *SQLiteStorage) chatHasAssistantMessage(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exists bool
	err := s.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='assistant')`, id).Scan(&exists)
	return exists, err
}

func (s *SQLiteStorage) writeChatNativeSession(value *chatNativeSession) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.conn.ExecContext(context.Background(), `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?) ON CONFLICT(thread_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, value.ThreadID, string(raw), value.UpdatedAt)
	return err
}

// Close waits for owned execution processes before Runtime storage teardown.
func (service *ChatService) Close() {
	service.mu.Lock()
	service.closed = true
	for _, cancel := range service.piTranscriptReaders {
		cancel()
	}
	for _, task := range service.titles {
		task.cancel()
	}
	values := []*chatExecution{}
	for _, execution := range service.live {
		values = append(values, execution)
		execution.cancel()
	}
	service.mu.Unlock()
	for _, execution := range values {
		<-execution.done
	}
	service.providerProcesses.closeAll()
	service.titleWork.Wait()
	service.piTranscriptWork.Wait()
}

// Revoked configurations must not keep previously launched processes running.
func (service *ChatService) cancelProviderExecutions(instanceID string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	for _, execution := range service.live {
		if execution.providerInstanceID == instanceID {
			execution.cancel()
		}
	}
	go service.providerProcesses.discard(func(p *pooledProcess) bool { return p.instanceID == instanceID })
	for e, cancel := range service.piTranscriptReaders {
		if e.providerInstanceID == instanceID {
			cancel()
		}
	}
	for _, task := range service.titles {
		if task.provider == instanceID {
			task.cancel()
		}
	}
}

// CloseAccountExecutions stops active Chat turns before their credentials are removed.
func (service *ChatService) CloseAccountExecutions(instanceID, accountID string) error {
	service.mu.Lock()
	var owned []<-chan struct{}
	for _, execution := range service.live {
		if execution.providerInstanceID == instanceID && execution.providerAccountID == accountID {
			owned = append(owned, execution.done)
			execution.cancel()
		}
	}
	for _, task := range service.titles {
		if task.provider == instanceID && task.account == accountID {
			owned = append(owned, task.done)
			task.cancel()
		}
	}
	service.mu.Unlock()
	service.providerProcesses.discard(func(p *pooledProcess) bool { return p.instanceID == instanceID && p.accountID == accountID })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, done := range owned {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (service *ChatService) Interrupt(ctx context.Context, id string) error {
	service.mu.Lock()
	execution := service.live[id]
	if execution == nil {
		service.mu.Unlock()
		return nil
	}
	execution.mu.Lock()
	first := execution.stopDone == nil
	if first {
		execution.stoppedAt = time.Now()
		execution.stopDone = make(chan struct{})
	}
	stopDone, session := execution.stopDone, execution.session
	execution.mu.Unlock()
	service.mu.Unlock()
	if first {
		var err error
		if session == nil {
			execution.cancel()
		} else {
			err = session.Stop(ctx)
		}
		execution.mu.Lock()
		execution.stopErr = err
		close(stopDone)
		execution.mu.Unlock()
	}
	select {
	case <-stopDone:
		if execution.stopErr != nil {
			return execution.stopErr
		}
	case <-ctx.Done():
		return ctx.Err()
	}

	select {
	case <-execution.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// chatProviderPrompt applies the same separation of visible text and attached
// context as the original Chat dispatcher.
func chatProviderPrompt(input c.ChatSendInput) (string, error) {
	var document struct {
		Contexts   []c.ChatFileContext
		Images     []c.ChatAttachment
		Files      []c.ChatAttachment
		SourcePlan json.RawMessage
	}
	if len(input.Document) > 0 {
		if err := json.Unmarshal(input.Document, &document); err != nil {
			return "", err
		}
	}
	if len(document.Images) > c.ChatDraftImageLimit || len(document.Files) > 100 ||
		len(document.Contexts) > 100 {
		return "", sshPromptError("CHAT_CONTEXT_NOT_READY", "This Chat context cannot be dispatched by the native adapter yet.")
	}
	var parts []string
	if input.Content != "" {
		parts = append(parts, input.Content)
	}
	for _, reference := range document.Contexts {
		if reference.Kind == "browser" && reference.BrowserAnnotation != nil {
			annotation := reference.BrowserAnnotation
			if annotation.TargetLabel == "" || core.UTF16Length(annotation.TargetLabel) > 512 ||
				core.UTF16Length(annotation.Comment) > 16_384 || core.UTF16Length(annotation.BaseText) > 64_000 ||
				core.UTF16Length(reference.Text) > 256*1024 {
				return "", errors.New("invalid Browser annotation")
			}
			parts = append(parts, browserAnnotationPrompt(reference, document.Images))
			continue
		}
		if reference.Kind == "browser" {
			body, element := strings.CutPrefix(reference.Text, "Browser element:\nURL: ")
			page, rest, ok := strings.Cut(body, "\n")
			selector, _, _ := strings.Cut(rest, "\n")
			if !ok || !element || reference.Label == "" || core.UTF16Length(reference.Label) > 4096 || selector != "Selector: "+reference.Label || core.UTF16Length(reference.Text) > 24*1024 {
				return "", errors.New("invalid Browser element reference")
			}
			parts = append(parts, "Browser element:\nURL: "+safeChatAnnotationURL(page)+"\n"+rest)
			continue
		}
		if reference.Kind != "file" || reference.Label == "" || len([]rune(reference.Label)) > 512 || !safeFileRelative(reference.Label) ||
			reference.PathKind != "file" && reference.PathKind != "directory" {
			return "", sshPromptError("CHAT_CONTEXT_NOT_READY", "This Chat context cannot be dispatched by the native adapter yet.")
		}
		prefix := "File: "
		if reference.PathKind == "directory" {
			prefix = "Directory: "
		}
		parts = append(parts, prefix+reference.Label)
	}
	return strings.Join(parts, "\n\n"), nil
}

var browserAnnotationURLLine = regexp.MustCompile(`(?m)^URL:[ \t]*([^\r\n]+)`)

func safeChatAnnotationURL(value string) string {
	if value == "about:blank" {
		return value
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = nil, "", "", "", false
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func browserAnnotationPrompt(reference c.ChatFileContext, images []c.ChatAttachment) string {
	a := reference.BrowserAnnotation
	value := browserAnnotationURLLine.ReplaceAllStringFunc(reference.Text, func(line string) string {
		safe := safeChatAnnotationURL(strings.TrimSpace(strings.TrimPrefix(line, "URL:")))
		if safe == "" {
			safe = "unavailable"
		}
		return "URL: " + safe
	})
	page := safeChatAnnotationURL(a.PageURL)
	if page == "" {
		return value
	}
	u, _ := url.Parse(page)
	heading := u.EscapedPath()
	if heading == "" {
		heading = "/"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "## Browser feedback: %s\nURL: %s", heading, page)
	if a.PageTitle != "" {
		fmt.Fprintf(&out, "\nTitle: %s", a.PageTitle)
	}
	if a.Viewport != nil && a.Viewport.Width > 0 && a.Viewport.Height > 0 {
		fmt.Fprintf(&out, "\nViewport: %dx%d", a.Viewport.Width, a.Viewport.Height)
	}
	fmt.Fprintf(&out, "\n\n### 1. %s\n%s", a.TargetLabel, value)
	for i, image := range images {
		if a.ImageID == image.ID {
			fmt.Fprintf(&out, "\nScreenshot: attached image %d", i+1)
			break
		}
	}
	return out.String()
}

func chatDraftNativeCommand(input c.ChatSendInput) string {
	var doc struct{ NativeCommand string }
	if json.Unmarshal(input.Document, &doc) != nil || doc.NativeCommand == "" ||
		core.UTF16Length(doc.NativeCommand) > 256 || strings.ContainsAny(doc.NativeCommand, " \t\r\n/") {
		return ""
	}
	token := "/" + doc.NativeCommand
	if input.Content == token || strings.HasPrefix(input.Content, token+" ") {
		return doc.NativeCommand
	}
	return ""
}

// Freeze the currently selected account in the same transaction as the first
// turn. A legacy thread with existing turns keeps its previously used account.
func (s *SQLiteStorage) bindDefaultChatAccount(thread *c.ChatThread) error {
	var id string
	err := s.conn.QueryRowContext(context.Background(), `SELECT a.account_id FROM provider_account_selections s
		JOIN provider_accounts a ON a.account_id=s.account_id AND a.provider_instance_id=s.provider_instance_id
		WHERE s.provider_instance_id=?`, *thread.ProviderInstanceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		thread.ProviderAccountID = json.RawMessage("null")
		return nil
	}
	if err != nil {
		return err
	}
	thread.ProviderAccountID, err = json.Marshal(id)
	return err
}
