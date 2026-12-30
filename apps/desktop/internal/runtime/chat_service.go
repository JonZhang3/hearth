package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// ChatService owns conversation mutations; UI widgets never write SQLite or
// reconstruct a Thread from whichever Worktree happens to be visible.
type ChatService struct {
	omitToolOutput bool
	watchMu        sync.Mutex
	watches        map[string]agentWatch
	agentMu        sync.Mutex
	navigationLive sync.Map
	// toolQuestions holds the chatProviderReply for each question of askTool.
	toolQuestions sync.Map
	// agentSummaries holds, per Chat, the settled Turn whose Agent summary
	// needs no further check.
	agentSummaries        sync.Map
	navigationRefresh     func(string) error
	navigationRemove      func(string, string)
	navigationCompletions sync.Map
	storage               *SQLiteStorage
	sessions              *ChatViewStore
	events                *RuntimeEventBus
	registry              *ProviderRegistryState
	remoteProviders       *RemoteProviderRouter
	mu                    sync.Mutex
	live                  map[string]*chatExecution
	direct                map[string][]chatDirectInput
	directAdmissions      map[string]int
	closed                bool
	titles                map[string]*providerTextTask
	suggestions           map[string]*chatSuggestion // By Chat.
	textWork              sync.WaitGroup             // Titles and suggestions.
	piTranscriptReaders   map[*chatExecution]context.CancelFunc
	piTranscriptWork      sync.WaitGroup
	resources             *WorktreeResources
	skills                *SkillCatalog
	pathSearch            *FileHostRouter
	chatFolders           string // Holds the folders of Chats without a Project.
	// notificationUnsent learns the ID of a message Hearth wrote for the agent
	// that its Provider did not take.
	notificationUnsent func(messageID string)
	// moveFileAccess lets the files outside a Worktree that a moved view shows
	// still be read from its new Worktree.
	moveFileAccess      func(from string, view *c.ChatView)
	accounts            *ProviderAccountExecutions
	accountLimits       func(instance string, account *string, resetsAt *string, backend string) (ProviderAccountLimit, error)
	usage               *ProviderUsage
	mcp                 *McpSettings
	browserHost         c.BrowserAgentHost
	toolServer          agentToolServer // Terminals use it for their browser tools too.
	remoteBrowserTools  bool
	queuedBrowserRoutes map[string]c.BrowserAgentHost
	providerProcesses   providerProcessPool
	worktrees           *agentWorktrees          // Nil where children share their parent's.
	lineProcesses       sync.Map                 // The running *lineProcess of every Chat.
	piStepLimit         time.Duration            // Zero means the default.
	versionOperations   map[string]chan struct{} // Protected by mu, keyed by version family.
	uploads             remoteAttachmentUploads
	copies              attachmentCopies
	// sideSummaries holds the last side chat summary each parent presented,
	// keyed by side chat Thread ID, so streaming does not republish parents.
	sideSummaries sync.Map
	// agentRows holds what each working child's row in its parent last showed.
	agentRows sync.Map
	// codexHosts are the shared Codex app-servers, one per account.
	// Bound transient rollout decoding memory when several image rows enter the viewport.
	codexImageReads chan struct{}
	codexHosts      codexHosts
	openCodeHosts   openCodeHosts
	// sessionMoves brings each Chat's moved session along once.
	sessionMoves KeyedOperationQueue
	// hooks gives the OpenCode servers of Chats the plugin that names the
	// session of what their commands start.
	hooks *AgentHooks
}

func (s *ChatService) AttachAgentHooks(hooks *AgentHooks) { s.hooks = hooks }

func NewChatService(storage *SQLiteStorage, sessions *ChatViewStore, events *RuntimeEventBus, registry *ProviderRegistryState, resources *WorktreeResources) *ChatService {
	if storage == nil || sessions == nil || events == nil || resources == nil {
		panic("Chat requires persistence, Worktree ownership and events")
	}
	service := &ChatService{codexImageReads: make(chan struct{}, 2), providerProcesses: providerProcessPool{pressure: systemMemoryPressure}, storage: storage, sessions: sessions, events: events, registry: registry, resources: resources, live: map[string]*chatExecution{}, titles: map[string]*providerTextTask{}, suggestions: map[string]*chatSuggestion{}}
	service.providerProcesses.woke = service.startProviderWake
	resources.mu.Lock()
	resources.releaseChats = func(ids []string) {
		service.providerProcesses.discard(func(p *pooledProcess) bool { return slices.Contains(ids, p.worktreeID) })
		service.unloadCodexThreads(ids)
	}
	resources.mu.Unlock()
	return service
}

// unloadCodexThreads lets the shared app-servers go of the idle threads of the
// Chats in Worktrees, which are loaded for the folder they were in.
func (service *ChatService) unloadCodexThreads(worktrees []string) {
	raw, _ := json.Marshal(worktrees)
	threads, err := service.storage.codexThreadsIn(string(raw))
	if err != nil {
		log.Printf("Listing the Codex threads of %v: %v", worktrees, err)
		return
	}
	service.codexHosts.mu.Lock()
	hosts := slices.Collect(maps.Values(service.codexHosts.hosts))
	service.codexHosts.mu.Unlock()
	for _, host := range hosts {
		for _, thread := range threads {
			host.mu.Lock()
			loaded := host.loaded[thread] != nil
			host.mu.Unlock()
			if loaded && !host.host.Owned(thread) {
				host.unload(thread)
			}
		}
	}
}

// codexThreadsIn lists the Codex threads the Chats of Worktrees go on with. The
// Worktrees come as a JSON array.
func (s *SQLiteStorage) codexThreadsIn(worktrees string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT json_extract(s.snapshot_json,'$.resumeCursor.threadId') FROM provider_sessions s JOIN chat_threads t ON t.thread_id=s.thread_id
		WHERE json_extract(s.snapshot_json,'$.provider')='codex' AND json_extract(s.snapshot_json,'$.resumeCursor.threadId') IS NOT NULL
		AND `+chatSQL(chatThreadWorktreeID, "t")+` IN (SELECT value FROM json_each(?))`, worktrees)
	if err != nil {
		return nil, err
	}
	return scanStrings(rows)
}

// AttachSkills connects the desktop's shared Skill catalog before serving RPC.
func (service *ChatService) AttachSkills(skills *SkillCatalog) {
	service.skills = skills
	if skills != nil {
		skills.chats = service
	}
}

// AttachAccounts connects account-owned credentials to new Chat executions.
func (service *ChatService) AttachAccounts(accounts *ProviderAccountExecutions) {
	service.accounts = accounts
}

// OmitToolOutput lets transcript pages and updates leave out large finished
// tool outputs and the rest of long commands, which the Desktop reads when a row is expanded. A Relay keeps
// them: an older desktop behind it could not read them back.
func (service *ChatService) OmitToolOutput() { service.omitToolOutput = true }

// AttachProviderUsage enables account-scoped quotas from live Chat sessions.
func (service *ChatService) AttachProviderUsage(usage *ProviderUsage) { service.usage = usage }

// AttachPathSearch routes Composer searches to the Worktree's owning host.
func (service *ChatService) AttachPathSearch(router *FileHostRouter) { service.pathSearch = router }

// readPresentedChat reads the latest transcript page for the Desktop to show.
func (service *ChatService) readPresentedChat(id string) (*c.ChatThreadSnapshot, error) {
	return service.storage.readChatHistory(c.ChatHistoryRead{ThreadID: id, TurnLimit: 25}, nil, nil, "", service.omitToolOutput)
}

func (service *ChatService) publish(id string) (*c.ChatThreadSnapshot, error) {
	service.settleAgentSummary(id)
	snapshot, err := service.readPresentedChat(id)
	if err != nil {
		return nil, err
	}
	_, err = service.events.Publish(chatSnapshotEvent(snapshot))
	if err == nil {
		service.publishAgentWatches(snapshot)
		service.publishSideChatParent(snapshot.Thread)
		service.publishAgentRow(snapshot.Thread)
	}
	return snapshot, err
}

func chatSnapshotEvent(snapshot *c.ChatThreadSnapshot) c.RuntimeEvent {
	return c.RuntimeEvent{Type: "chat.updated", ChatUpdated: &c.ChatUpdatedEvent{Type: "chat.updated", EventID: uuid.NewString(), CreatedAt: chatNow(),
		WorktreeID: snapshot.Thread.WorktreeID, ThreadID: snapshot.Thread.ID, Sequence: snapshot.SnapshotSequence, Thread: snapshot.Thread,
		Messages: snapshot.Messages, Activities: snapshot.Activities, Agents: snapshot.Agents, SideChats: snapshot.SideChats,
		PendingInteractions: snapshot.PendingInteractions, ActivePlan: snapshot.ActivePlan, Invalidate: true}}
}

// ReadChatSnapshotEvent supplies the existing replacement format to old Relay peers.
func (service *ChatService) ReadChatSnapshotEvent(id string) (c.RuntimeEvent, error) {
	snapshot, err := service.storage.ReadChatSnapshot(id, 25, nil)
	if err != nil {
		return c.RuntimeEvent{}, err
	}
	return chatSnapshotEvent(snapshot), nil
}

func (service *ChatService) CreateTab(input c.ChatTabCreateInput) (*c.ChatTabCreateResult, error) {
	return service.createTab(context.Background(), input)
}

func (service *ChatService) createTab(ctx context.Context, input c.ChatTabCreateInput) (*c.ChatTabCreateResult, error) {
	if input.WorktreeID == "" || !input.Landing && (input.TabID == "" || input.TargetGroupID == "") {
		return nil, errors.New("Chat requires Worktree, Tab and group identities")
	}
	if (input.ProviderInstanceID == nil) != (input.ModelID == nil) || input.ModelID == nil && len(input.ModelOptions) > 0 {
		return nil, errors.New("Provider and model must be selected together")
	}
	if input.RuntimeMode == "" {
		input.RuntimeMode = "provider-default"
	}
	if input.InteractionMode == "" {
		input.InteractionMode = "default"
	}
	if input.InteractionMode != "default" && input.InteractionMode != "plan" {
		return nil, errors.New("invalid interaction mode")
	}
	if input.OpenMode == "" || input.Landing {
		input.OpenMode = "pinned"
	}
	if input.OpenMode != "pinned" && input.OpenMode != "preview" {
		return nil, errors.New("invalid Chat open mode")
	}
	worktree, err := service.storage.GetWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree == nil || worktree.Availability != "available" {
		return nil, sshPromptError("WORKTREE_NOT_AVAILABLE", "The selected Worktree is unavailable.")
	}
	host, err := ResolveWorktreeHost(service.storage, input.WorktreeID)
	if err != nil {
		return nil, err
	}
	var selection *c.ModelSelection
	var provider *c.ProviderSnapshot
	var accounts []c.ProviderAccountState
	if (host.Kind == "local" && service.registry != nil) || (host.Kind == "ssh" && input.ProviderInstanceID != nil) {
		var view ProviderSelectionView
		view, accounts, err = service.chatHostProviders(ctx, host, input.ProviderAccountID)
		if err != nil {
			return nil, err
		}
		if input.ProviderInstanceID != nil {
			candidate := c.ModelSelection{InstanceID: *input.ProviderInstanceID, Model: *input.ModelID, Options: input.ModelOptions}
			if !view.KnownSelection(candidate, true) {
				return nil, sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The selected model is unavailable.")
			}
			for _, entry := range view {
				if entry.InstanceID == candidate.InstanceID && entry.Snapshot != nil {
					for _, model := range entry.Snapshot.Models {
						if model.ID == candidate.Model {
							normalized := core.NormalizeModelSelection(candidate, model)
							selection = &normalized
						}
					}
				}
			}
		} else {
			settings, err := service.storage.GetProviderApplicationSettings()
			if err != nil {
				return nil, err
			}
			if settings.DefaultChatModel != nil {
				preferred := *settings.DefaultChatModel
				if entry := view.find(preferred.InstanceID); entry != nil && entry.Snapshot != nil {
					// Match explicit Chat selection for adapters that verify execution at launch.
					selection = view.resolveChatLaunch(preferred, entry.Snapshot.Kind)
				}
			}
			if selection == nil {
				selection = view.FirstOperationalSelection(false)
			}
		}
		if selection != nil {
			for _, entry := range view {
				if entry.InstanceID == selection.InstanceID {
					provider = entry.Snapshot
				}
			}
		}
	} else if input.ProviderInstanceID != nil {
		return nil, sshPromptError("PROVIDER_NOT_READY", "The Provider is not ready.")
	}
	mode := input.RuntimeMode
	if provider == nil || provider.RuntimeModes == nil || !slices.Contains(*provider.RuntimeModes, mode) || mode == "provider-default" {
		mode = "provider-default"
		if provider != nil && provider.DefaultRuntimeMode != nil {
			mode = *provider.DefaultRuntimeMode
		}
	}
	interaction := input.InteractionMode
	if provider == nil || provider.SupportsPlan == nil || !*provider.SupportsPlan {
		interaction = "default"
	}
	now := chatNow()
	thread := c.ChatThread{ID: uuid.NewString(), WorktreeID: input.WorktreeID, CreatedBy: "user", Title: c.DefaultChatTitle, ModelOptions: map[string]any{}, RuntimeMode: mode, InteractionMode: interaction, Status: "idle", CreatedAt: now, UpdatedAt: now}
	if selection != nil {
		thread.ProviderInstanceID = &selection.InstanceID
		thread.ModelID = &selection.Model
		thread.ModelOptions = selection.Options
		if thread.ModelOptions == nil {
			thread.ModelOptions = map[string]any{}
		}
	}
	if len(input.ProviderAccountID) > 0 && string(input.ProviderAccountID) != "null" {
		var accountID string
		if thread.ProviderInstanceID == nil || json.Unmarshal(input.ProviderAccountID, &accountID) != nil || accountID == "" {
			return nil, errors.New("Invalid Chat Provider account")
		}
		if host.Kind == "ssh" {
			if !hostOwnsChatAccount(accounts, *thread.ProviderInstanceID, accountID) {
				return nil, sshPromptError("PROVIDER_ACCOUNT_REMOVED", "The selected Provider account is unavailable.")
			}
		} else {
			account, err := service.storage.GetProviderAccount(accountID)
			if err != nil {
				return nil, err
			}
			if account == nil || account.Summary.ProviderInstanceID != *thread.ProviderInstanceID {
				return nil, errors.New("Chat account belongs to another Provider")
			}
		}
	}
	thread.ProviderAccountID = input.ProviderAccountID
	thread.AutoAcceptPermissions = input.AutoAcceptPermissions && provider != nil && provider.SupportsAutoAcceptPermissions != nil && *provider.SupportsAutoAcceptPermissions
	if input.Landing {
		draft, err := service.reusableDraft()
		if err != nil {
			return nil, err
		}
		// A draft whose page cannot follow it, to or from another host, away
		// from a checkout that is gone, or from a page with a changed file
		// left open, goes alone and keeps what was typed; the page stays with
		// its files. One that refers to its Worktree's files gives way to a
		// new draft and stays an unsent Chat.
		if draft != nil && draft.Snapshot.Thread.WorktreeID != input.WorktreeID &&
			(!service.draftMovable(draft.Snapshot.Thread.WorktreeID, input.WorktreeID) || service.sessions.DraftPageDirty(draft.Snapshot.Thread.WorktreeID)) {
			return service.rehomeDraft(draft.Snapshot.Thread.ID, thread)
		}
		if draft != nil {
			if draft.Snapshot.Thread.WorktreeID != input.WorktreeID {
				thread := draft.Snapshot.Thread
				return nil, &c.RuntimeError{Code: "CHAT_DRAFT_ELSEWHERE", Message: "The new Chat is open in another Worktree.",
					Details: map[string]any{"threadId": thread.ID, "worktreeId": thread.WorktreeID}}
			}
			return service.configureLanding(draft, thread)
		}
		return service.landOnNewDraft(thread)
	}
	// Serialize against all Worktree snapshot mutations, not just Chat creates.
	service.sessions.mu.Lock()
	var saved *c.ChatView
	err = func() error {
		all, err := service.sessions.aggregateLocked(input.WorktreeID)
		if err != nil {
			return err
		}
		if core.HasViewTab(all, input.TabID) {
			return sshPromptError("VIEW_TAB_ALREADY_EXISTS", "The Tab already exists.")
		}
		// A new Chat gets its own view, presented in place of the current one.
		view, err := service.sessions.newViewLocked(input.WorktreeID, thread.ID)
		if err != nil {
			return err
		}
		tab := &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: input.TabID, Kind: "chat", Title: thread.Title, Status: "ready", CreatedAt: now}, WorktreeID: thread.WorktreeID, ThreadID: thread.ID}
		if view, err = core.InsertViewTab(view, tab, ""); err != nil {
			return err
		}
		if err = service.storage.CreateChatWithSession(thread, view); err != nil {
			return err
		}
		service.sessions.commitPersistedLocked(view)
		saved, err = service.sessions.activateLocked(view)
		return err
	}()
	service.sessions.mu.Unlock()
	service.sessions.drainNotifications()
	if err != nil {
		return nil, err
	}
	snapshot, err := service.publish(thread.ID)
	return &c.ChatTabCreateResult{ChatView: saved, Snapshot: snapshot}, err
}

// configureLanding gives a reused new-chat page the selection a new Chat would
// start with when it still has none, as when Providers were not ready yet at
// startup. A typed draft is kept.
func (service *ChatService) configureLanding(landing *c.ChatTabCreateResult, fresh c.ChatThread) (*c.ChatTabCreateResult, error) {
	current := landing.Snapshot.Thread
	if current.ProviderInstanceID != nil || fresh.ProviderInstanceID == nil {
		return landing, nil
	}
	err := service.storage.mutateChat(current.ID, func(thread *c.ChatThread, _ *chatWrite) error {
		if thread.ProviderInstanceID != nil || thread.MessageCount != 0 {
			return nil
		}
		thread.ProviderInstanceID, thread.ModelID, thread.ModelOptions = fresh.ProviderInstanceID, fresh.ModelID, fresh.ModelOptions
		thread.ProviderAccountID = fresh.ProviderAccountID
		thread.RuntimeMode, thread.InteractionMode = fresh.RuntimeMode, fresh.InteractionMode
		thread.AutoAcceptPermissions = fresh.AutoAcceptPermissions
		return nil
	})
	if err != nil {
		return nil, err
	}
	snapshot, err := service.publish(current.ID)
	landing.Snapshot = snapshot
	return landing, err
}

// draftMovable reports whether the draft can move between the Worktrees:
// both available and on this host.
func (service *ChatService) draftMovable(source, target string) bool {
	for _, id := range []string{source, target} {
		worktree, err := service.storage.GetWorktree(id)
		if err != nil || worktree == nil || worktree.Availability != "available" {
			return false
		}
		binding, err := service.storage.ResolveWorktreeBinding(id)
		if err != nil || binding == nil || binding.Host.Kind != "local" {
			return false
		}
	}
	return true
}

// reusableDraft returns the draft, the new-chat page, while it is still an
// unsent Chat without a Tab, or nil once it has been used or opened.
func (service *ChatService) reusableDraft() (*c.ChatTabCreateResult, error) {
	id, err := service.storage.DraftChat()
	if err != nil || id == "" {
		return nil, err
	}
	snapshot, err := service.storage.ReadChatSnapshot(id, 25, nil)
	if err != nil {
		return nil, err
	}
	t := snapshot.Thread
	worktree := t.WorktreeID
	if t.MessageCount != 0 || t.ArchivedAt != nil || t.ActiveTurnID != nil || len(t.ComposerSubmissions) > 0 {
		return nil, nil
	}
	// A Chat some view already presents is no longer an unsent page.
	all, err := service.sessions.GetWorktree(worktree)
	if err != nil {
		return nil, err
	}
	if chatTabForThread(all, id) != nil {
		return nil, nil
	}
	session, err := service.sessions.GetActiveView(worktree)
	if err != nil {
		return nil, err
	}
	return &c.ChatTabCreateResult{ChatView: session, Snapshot: snapshot}, nil
}

// Handle exposes migrated Chat RPC methods and the native Composer catalog
// projection. Unsupported operations fail rather than reporting placeholder success.
func (service *ChatService) Handle(ctx context.Context, request c.Request) (any, error) {
	var identity c.ChatHistoryRead
	if err := json.Unmarshal(request.Params, &identity); err != nil {
		return nil, err
	}
	if strings.HasPrefix(request.Method, "chat.agents.") {
		return service.handleAgent(ctx, request)
	}
	switch request.Method {
	case "chat.files.search":
		var input struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.searchComposerPaths(ctx, request.ID, identity.ThreadID, input.Query)
	case c.ChatReferenceSearchMethod:
		var input c.ChatReferenceSearchInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if core.UTF16Length(input.Query) > 512 {
			return nil, sshPromptError("INVALID_REQUEST", "The reference query is too long.")
		}
		return service.storage.searchChatReferences(ctx, input)
	case c.ChatReferenceStateMethod:
		return service.storage.readChatReference(ctx, identity.ThreadID)
	case "chat.mcp.status":
		return service.composerMCPStatus(ctx, identity.ThreadID)
	case c.ChatSuggestionMethod, c.ChatSuggestionCancelMethod:
		var input c.ChatSuggestionInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if request.Method == c.ChatSuggestionCancelMethod {
			service.cancelSuggestion(input)
			return nil, nil
		}
		return service.suggestMessage(ctx, input)
	case "chat.thread.compact":
		return service.startComposerCompaction(identity.ThreadID)
	case "chat.history.readFile", "chat.history.listFiles":
		var input c.HistoryFileRequest
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.historyFiles(ctx, input, request.Method == "chat.history.listFiles")
	case "chat.history.readToolImage":
		var input c.ChatToolImageRead
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.readCodexToolImage(ctx, input)
	case "chat.history.readCodexImage":
		var input c.CodexHistoryImageRead
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.readCodexHistoryImage(ctx, input)
	case "chat.attachments.readImage":
		var input c.ChatImageReadInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.readChatImage(input.ThreadID, input.Image)
	case c.ChatAttachmentStateMethod:
		var input c.ChatImageReadInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.chatAttachmentState(input.ThreadID, input.Image), nil
	case "chat.attachments.readImageChunk":
		var input c.ChatImageChunkInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.readChatImageChunk(ctx, input)
	case c.ChatAttachmentUploadChunkMethod:
		var input c.ChatAttachmentUploadChunk
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return nil, service.uploadAttachmentChunk(input)
	case c.ChatAttachmentUploadBeginMethod:
		var input c.ChatAttachmentUploadBegin
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.beginAttachmentUpload(ctx, input)
	case c.ChatAttachmentUploadCancelMethod:
		var input c.ChatAttachmentUploadBegin
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return nil, service.cancelAttachmentUpload(input)
	case c.ChatAttachmentUploadCommitMethod:
		var input c.ChatAttachmentUploadCommit
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.commitAttachmentUpload(input)
	case "chat.attachments.finishBatch":
		var input c.ChatAttachmentBatch
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return nil, service.finishAttachmentBatch(input)
	case "chat.attachments.importLocal":
		var input c.ChatLocalAttachmentImport
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.importLocalAttachment(ctx, input)
	case c.ChatAttachmentProgressMethod:
		var input c.ChatAttachmentProgressInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.copies.progress(input), nil
	case c.ChatSkillsListMethod:
		if service.skills == nil {
			return []c.ChatResource{}, nil
		}
		return service.skills.composerResources(ctx, request, service.accounts)
	case "chat.providerHistory.list", "chat.providerHistory.preview", "chat.providerHistory.import":
		var input c.ProviderHistoryRequest
		if err := json.Unmarshal(request.Params, &input); err != nil || input.WorktreeID == "" {
			return nil, errors.New("Invalid Provider history request.")
		}
		switch request.Method {
		case "chat.providerHistory.list":
			return service.listProviderHistory(ctx, input.WorktreeID)
		case "chat.providerHistory.preview":
			return service.previewProviderHistory(ctx, input)
		default:
			return service.importProviderHistory(ctx, input)
		}
	case c.ChatProviderPrewarmMethod:
		var input struct{ ThreadID string }
		if err := json.Unmarshal(request.Params, &input); err != nil || input.ThreadID == "" {
			return nil, errors.New("Invalid Chat session identity.")
		}
		go service.prewarmChat(input.ThreadID)
		return true, nil
	case "chat.sessionAccess.inspect", "chat.session.retry", c.ChatProviderSessionUnarchiveMethod:
		var input struct{ ThreadID string }
		if err := json.Unmarshal(request.Params, &input); err != nil || input.ThreadID == "" {
			return nil, errors.New("Invalid Chat session identity.")
		}
		switch request.Method {
		case "chat.session.retry":
			return service.retryChatWriter(ctx, input.ThreadID)
		case c.ChatProviderSessionUnarchiveMethod:
			return service.unarchiveProviderSession(ctx, input.ThreadID)
		}
		return service.inspectChatSessionAccess(ctx, input.ThreadID)
	case "chat.configuration.catalog":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return service.ConfigurationCatalog()
	case "chat.thread.updateConfiguration":
		input, err := c.ParseChatThreadConfigurationInput(request.Params)
		if err != nil {
			return nil, err
		}
		return service.updateConfiguration(ctx, *input)
	case "chat.approval.respond", "chat.userInput.respond":
		return service.respondInteraction(ctx, request)
	case "chat.submission.restore":
		var input struct {
			ThreadID              string `json:"threadId"`
			CommandID             string `json:"commandId"`
			ExpectedDraftRevision *int64 `json:"expectedDraftRevision"`
			Retain                bool   `json:"retain"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if input.ThreadID == "" || input.CommandID == "" || input.ExpectedDraftRevision == nil {
			return nil, errors.New("submission identities and revision required")
		}
		return service.RestoreSubmission(input.ThreadID, input.CommandID, *input.ExpectedDraftRevision, input.Retain)
	case "chat.tab.moveEmpty":
		var input c.ChatEmptyTabMoveInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.MoveEmptyTab(input)
	case c.ChatCheckoutPlanMethod:
		var input c.ChatCheckoutInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.planCheckout(input)
	case "chat.plan.dismiss":
		var input struct {
			RequestID string `json:"requestId"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.dismissChatPlan(identity.ThreadID, input.RequestID)
	case "chat.turn.start":
		var input c.ChatSendInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		route, _ := ctx.Value(relayBrowserRouteKey{}).(c.BrowserAgentHost)
		return service.startTurn(input, route, nil, nil)
	case "chat.turn.interrupt":
		if identity.ThreadID == "" {
			return nil, errors.New("Thread identity required")
		}
		return nil, service.Interrupt(ctx, identity.ThreadID)
	case "chat.queue.action":
		var input struct {
			ThreadID              string `json:"threadId"`
			Action                string `json:"action"`
			MessageID             string `json:"messageId"`
			ExpectedDraftRevision *int64 `json:"expectedDraftRevision"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.queueAction(input.ThreadID, input.Action, input.MessageID, input.ExpectedDraftRevision)
	case "chat.archived.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return service.Archived(ctx)
	case "chat.archived.delete":
		input, err := c.ParseArchivedChatDeleteInput(request.Params)
		if err != nil {
			return nil, err
		}
		return service.DeleteArchived(ctx, input), nil
	case "chat.manage":
		var input c.ChatManageInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.Manage(ctx, input)
	case "chat.tab.open":
		var input c.ChatTabOpenInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.OpenTab(input)
	case "chat.tab.create":
		var input c.ChatTabCreateInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.createTab(ctx, input)
	case "chat.thread.get":
		if identity.ThreadID == "" {
			return nil, errors.New("Thread identity required")
		}
		if identity.TurnLimit == 0 {
			identity.TurnLimit = 25
		}
		if identity.TurnLimit < 1 || identity.TurnLimit > 100 {
			return nil, errors.New("invalid Chat turn limit")
		}
		var before *int64
		if identity.BeforeCursor != nil {
			value, err := strconv.ParseInt(*identity.BeforeCursor, 10, 64)
			if err != nil || value < 0 {
				return nil, errors.New("invalid Chat cursor")
			}
			before = &value
		}
		var activity *chatActivityCursor
		if identity.BeforeActivityCursor != nil {
			var err error
			activity, err = parseChatActivityCursor(*identity.BeforeActivityCursor)
			if err != nil {
				return nil, err
			}
		}
		target := identity.AtMessageID
		if target == "" {
			target = identity.FromMessageID
		}
		if identity.AtMessageID != "" && identity.FromMessageID != "" ||
			(identity.QuestionsOnly || target != "") && before != nil ||
			(identity.QuestionsOnly || identity.AtMessageID != "") && activity != nil ||
			identity.QuestionsOnly && target != "" ||
			identity.ActivityID != "" && (identity.QuestionsOnly || identity.QuestionsAfter != nil || target != "" || before != nil || activity != nil) ||
			identity.PastedTextID != "" && (identity.ActivityID != "" || identity.QuestionsOnly || identity.QuestionsAfter != nil || target != "" || before != nil || activity != nil) ||
			identity.QuestionsAfter != nil && (!identity.QuestionsOnly || identity.QuestionsAfter.Ordinal < 0 || identity.QuestionsAfter.MessageID == "") {
			return nil, errors.New("conflicting Chat history selectors")
		}
		snapshot, err := service.storage.readChatHistory(identity, before, activity, target, service.omitToolOutput)
		if err == nil && identity.WorktreeID != "" && snapshot.Thread.WorktreeID != identity.WorktreeID {
			return nil, sshPromptError("WORKTREE_HOST_MISMATCH", "The selected Worktree does not own this Chat.")
		}
		if err == nil {
			worktree, readErr := service.storage.GetWorktree(snapshot.Thread.WorktreeID)
			if readErr != nil {
				return nil, readErr
			}
			execution, readErr := worktreeTranscriptExecution(service.storage, worktree)
			if readErr != nil {
				return nil, readErr
			}
			// A Turn that outlived its checkout can still be stopped.
			if execution != "" && snapshot.Thread.Status != "running" {
				snapshot.Execution = execution
			}
		}
		return snapshot, err
	case "chat.draft.update":
		var input c.ChatDraftUpdateInput
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(request.Params, &fields); err != nil {
			return nil, err
		}
		if _, ok := fields["expectedDraftRevision"]; !ok {
			return nil, errors.New("draft revision required")
		}
		thread, err := service.storage.UpdateChatDraft(input)
		if err != nil {
			return nil, err
		}
		return service.publish(thread.ID)
	case "chat.thread.states":
		var input struct {
			ThreadIDs []string `json:"threadIds"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if len(input.ThreadIDs) > 200 {
			return nil, errors.New("too many Threads")
		}
		values := []c.ChatThread{}
		for _, id := range input.ThreadIDs {
			snapshot, err := service.storage.ReadChatSnapshot(id, 1, nil)
			if err != nil {
				return nil, err
			}
			values = append(values, snapshot.Thread)
		}
		return values, nil
	case "chat.branch.create":
		var input chatForkInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.forkReply(ctx, input)
	case c.ChatSideCreateMethod:
		var input c.ChatSideCreateInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.CreateSideChat(ctx, input)
	case c.ChatSideDetachMethod:
		if identity.ThreadID == "" {
			return nil, errors.New("side chat identity required")
		}
		return service.DetachSideChat(identity.ThreadID)
	case c.ChatRewindMethod:
		var input c.ChatRewindInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return service.RewindChat(ctx, input)
	case "chat.editDraft.update":
		var input c.ChatEditDraftUpdateInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if input.Draft != nil && (input.Draft.MessageID == "" || len([]rune(input.Draft.Content)) > 256*1024) {
			return nil, errors.New("edit draft too long")
		}
		err := service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
			if thread.ArchivedAt != nil {
				return sshPromptError("CHAT_ARCHIVED", "Restore the Chat before editing it.")
			}
			// Older clients omit the precondition. A present null means the
			// editor started before any edit draft existed.
			current, err := json.Marshal(thread.EditDraft)
			if err != nil {
				return err
			}
			if input.ExpectedDraft != nil && !bytes.Equal(input.ExpectedDraft, current) {
				return sshPromptError("CHAT_DRAFT_REVISION_CONFLICT", "The edit draft changed before it could be saved.")
			}
			if input.Draft == nil {
				thread.EditDraft = nil
			} else {
				if chatVersionBusy(thread) {
					return sshPromptError("CHAT_THREAD_BUSY", "Stop the current Turn before editing a message.")
				}
				if _, _, err := service.storage.rewindableMessageLocked(thread, input.Draft.MessageID); err != nil {
					return err
				}
				thread.EditDraft, err = json.Marshal(input.Draft)
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return service.publish(input.ThreadID)
	default:
		return nil, errors.New("unported Chat operation: " + request.Method)
	}
}

type chatWrite struct {
	streaming      bool
	recovering     bool
	Messages       []c.ChatMessage
	Activities     []c.ChatActivity
	CommandID      string
	Original       *c.ChatSendInput
	EvidenceTurnID string
	Evidence       []storedTurnEvidence
}

// mutateChat keeps event sequencing and all visible projections in one commit.
func (s *SQLiteStorage) mutateChat(id string, mutate func(*c.ChatThread, *chatWrite) error) error {
	return s.mutateChatWithDelta(id, mutate, nil)
}

// Populate the delta from the same transaction as the changed rows. The caller
// may publish it only after this method returns successfully.
func (s *SQLiteStorage) mutateChatWithDelta(id string, mutate func(*c.ChatThread, *chatWrite) error, delta *c.ChatUpdatedEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		thread, err := s.chatThreadLocked(id)
		if err != nil {
			return err
		}
		wasRunning := thread.LatestTurn != nil && thread.LatestTurn.State == "running"
		idle := thread.Status != "running"
		write := &chatWrite{}
		if err = mutate(thread, write); err != nil {
			return err
		}
		if done := s.held[thread.WorktreeID]; done != nil && idle && thread.Status == "running" {
			return &chatsHeld{sshPromptError("GIT_SWITCH_RUNNING", "The branch of this Worktree is being switched."), done}
		}
		streaming := delta != nil && write.streaming && thread.ArchivedAt == nil && thread.Status == "running"
		if streaming {
			var base int64
			if err := s.conn.QueryRowContext(context.Background(), chatRevisionOf, id).Scan(&base); err != nil {
				return err
			}
			delta.BaseSequence = &base
			delta.Messages = write.Messages
		}
		if write.EvidenceTurnID != "" {
			if err := s.replaceTurnEvidenceLocked(id, write.EvidenceTurnID, write.Evidence); err != nil {
				return err
			}
			if len(write.Evidence) > 0 {
				if err := s.expireTurnEvidenceLocked(id, write.EvidenceTurnID); err != nil {
					return err
				}
			}
		}
		for _, message := range write.Messages {
			if message.ThreadID != id {
				return errors.New("message Thread ownership mismatch")
			}
			raw, err := json.Marshal(message)
			if err != nil {
				return err
			}
			result, err := s.conn.ExecContext(context.Background(), `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(message_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at WHERE chat_messages.thread_id=excluded.thread_id`, message.ID, id, string(raw), message.CreatedAt, message.UpdatedAt)
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil {
				return err
			} else if count != 1 {
				return errors.New("Chat record identity belongs to another Thread")
			}
		}
		for _, activity := range write.Activities {
			if activity.ThreadID != id {
				return errors.New("activity Thread ownership mismatch")
			}
			raw, err := s.marshalToolActivity(activity)
			if err != nil {
				return err
			}
			if streaming {
				// Decode the persisted representation, including externalized tool media.
				var row c.ChatActivity
				if err := json.Unmarshal(raw, &row); err != nil {
					return err
				}
				delta.Activities = append(delta.Activities, row)
			}
			result, err := s.conn.ExecContext(context.Background(), `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at WHERE chat_activities.thread_id=excluded.thread_id`, activity.ID, id, string(raw), activity.CreatedAt, activity.UpdatedAt)
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil {
				return err
			} else if count != 1 {
				return errors.New("Chat record identity belongs to another Thread")
			}
		}
		if wasRunning && thread.CreatedBy == "agent" && thread.LatestTurn != nil && thread.LatestTurn.State != "running" {
			if err := s.enqueueAgentResultLocked(thread); err != nil {
				return err
			}
		}
		thread.UpdatedAt = chatNow()
		sequence, err := s.writeChatThreadLocked(thread)
		if streaming && err == nil {
			delta.Type, delta.EventID, delta.CreatedAt = "chat.updated", uuid.NewString(), thread.UpdatedAt
			delta.ThreadID, delta.WorktreeID, delta.Sequence = id, thread.WorktreeID, sequence
			// The delta only carries Thread fields that a streaming write can change.
			delta.Thread = c.ChatThread{ID: id, WorktreeID: thread.WorktreeID, ParentThreadID: thread.ParentThreadID,
				CreatedBy: thread.CreatedBy, Status: thread.Status, LatestTurn: thread.LatestTurn, Usage: thread.Usage, UpdatedAt: thread.UpdatedAt}
		}
		if err == nil && thread.IsSideChat() && thread.Status != "running" {
			// The timeline no longer needs settled references. Queued and
			// recoverable submissions still own their original cutoff.
			_, err = s.conn.ExecContext(context.Background(), `DELETE FROM chat_side_references
			WHERE thread_id=? AND coalesce(retry_revision,-1)<>? AND command_id NOT IN (
 SELECT json_extract(value,'$.commandId') FROM chat_threads,json_each(snapshot_json,'$.messageQueue.items') WHERE thread_id=?
 ) AND command_id NOT IN (
			 SELECT command_id FROM chat_composer_submissions WHERE thread_id=? AND
			 (json_extract(snapshot_json,'$.status') IN ('queued','preparing','starting') OR json_extract(snapshot_json,'$.recovery')='pending'))`,
				id, thread.DraftRevision, id, id)
		}
		if err == nil && write.CommandID != "" {
			_, err = s.conn.ExecContext(context.Background(), `INSERT INTO chat_command_receipts(command_id,thread_id,result_sequence,accepted_at) VALUES(?,?,?,?)`, write.CommandID, id, sequence, thread.UpdatedAt)
		}
		if err == nil && write.Original != nil {
			raw, marshalErr := json.Marshal(write.Original)
			if marshalErr != nil {
				return marshalErr
			}
			normalized := *write.Original
			normalized.ExpectedDraftRevision = nil
			fingerprintRaw, marshalErr := json.Marshal(normalized)
			if marshalErr != nil {
				return marshalErr
			}
			_, err = s.conn.ExecContext(context.Background(), `UPDATE chat_composer_submissions SET original_json=?,fingerprint=? WHERE command_id=? AND thread_id=?`, string(raw), fmt.Sprintf("%x", sha256.Sum256(fingerprintRaw)), write.Original.CommandID, id)
		}
		return err
	})
}

// AttachMcpSettings connects the application-owned MCP session service.
func (service *ChatService) AttachMcpSettings(settings *McpSettings) { service.mcp = settings }
