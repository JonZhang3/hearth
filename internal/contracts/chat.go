package contracts

import (
	"encoding/json"
	"path"
)

// ChatThread retains the original persisted conversation, including independent
// draft revisions and Provider-native history boundaries. Opaque structured
// documents remain lossless until their owning feature interprets them.
// DefaultChatTitle is a Chat's title until it has one of its own.
// ChatFailureOpenCodeFreeUsageLimit identifies an exhausted free quota in a turn.failed activity.
const ChatFailureOpenCodeFreeUsageLimit = "opencode-free-usage-limit"

// ChatFailureOpenCodeOutcomeUnknown marks a submission whose execution could not be verified.
const ChatFailureOpenCodeOutcomeUnknown = "opencode-outcome-unknown"

// ChatWarningPluginsMissing is the reason of a warning that a turn runs without
// the tools of the user's plugins.
const ChatWarningPluginsMissing = "plugins-missing"

// Causes any Provider can have, as the reason of a turn.failed activity. A
// usage limit can also carry resetsAt, the time it ends.
const (
	ChatFailureUsageLimit     = "usage-limit"
	ChatFailureSignIn         = "sign-in"
	ChatFailureSessionMissing = "session-missing"
	ChatFailureProviderStart  = "provider-start"
	ChatFailureProviderBusy   = "provider-busy"
)

const DefaultChatTitle = "New Chat"

type ChatThread struct {
	ID                    string          `json:"id"`
	WorktreeID            string          `json:"worktreeId"`
	ParentThreadID        *string         `json:"parentThreadId"`
	CreatedBy             string          `json:"createdBy"`
	Title                 string          `json:"title"`
	ManualTitle           bool            `json:"manualTitle"`
	TitleRead             json.RawMessage `json:"titleRead,omitempty"`
	NativeTitle           bool            `json:"nativeTitle,omitempty"`
	ArchivedAt            *string         `json:"archivedAt"`
	ArchiveOperation      json.RawMessage `json:"archiveOperation"`
	ProviderInstanceID    *string         `json:"providerInstanceId"`
	ProviderAccountID     json.RawMessage `json:"providerAccountId,omitempty"`
	ModelID               *string         `json:"modelId"`
	ModelOptions          map[string]any  `json:"modelOptions"`
	RuntimeMode           string          `json:"runtimeMode"`
	InteractionMode       string          `json:"interactionMode"`
	AutoAcceptPermissions bool            `json:"autoAcceptPermissions"`
	MessageCount          int             `json:"messageCount"`
	NextOrdinal           int             `json:"nextOrdinal"`
	ConfigurationLocked   bool            `json:"configurationLocked"`
	Status                string          `json:"status"`
	ActiveTurnID          *string         `json:"activeTurnId"`
	LatestTurn            *ChatLatestTurn `json:"latestTurn"`
	LastAcceptedModelID   *string         `json:"lastAcceptedModelId,omitempty"`
	// LastAcceptedAccountID is the account of the last accepted message, empty
	// for the Provider's own sign-in.
	LastAcceptedAccountID *string `json:"lastAcceptedAccountId,omitempty"`
	// LastAcceptedProviderID is the Provider instance of the last accepted
	// message, which the Chat's Provider session belongs to.
	LastAcceptedProviderID *string         `json:"lastAcceptedProviderId,omitempty"`
	TurnConfiguration      json.RawMessage `json:"turnConfiguration,omitempty"`
	AgentTurn              json.RawMessage `json:"agentTurn"`
	// AgentRun is what a managed child's last finished Turn came to.
	AgentRun                    *ChatAgentRun   `json:"agentRun,omitempty"`
	ContextAttachmentReferences json.RawMessage `json:"contextAttachmentReferences,omitempty"`
	Branch                      json.RawMessage `json:"branch,omitempty"`
	EditDraft                   json.RawMessage `json:"editDraft,omitempty"`
	HistoryExcludedMessageKeys  []string        `json:"historyExcludedMessageKeys,omitempty"`
	// Rewinds counts how often the end of the conversation was taken back.
	// Rows read before a rewind may no longer belong to the Chat.
	Rewinds            int              `json:"rewinds,omitempty"`
	BranchRequestKey   string           `json:"branchRequestKey,omitempty"`
	PendingPlanRequest json.RawMessage  `json:"pendingPlanRequest,omitempty"`
	PlanExecution      json.RawMessage  `json:"planExecution,omitempty"`
	PlanHandOff        *ChatPlanHandOff `json:"planHandOff,omitempty"`
	// SkippedPlan is an unfinished plan about which the user decided nothing. The
	// Chat's agent learns of it with the user's next message.
	SkippedPlan              *ChatUnfinishedPlan      `json:"skippedPlan,omitempty"`
	ImplementedPlans         json.RawMessage          `json:"implementedPlans,omitempty"`
	DismissedPlanMessageIDs  []string                 `json:"dismissedPlanMessageIds,omitempty"`
	Usage                    json.RawMessage          `json:"usage,omitempty"`
	Draft                    string                   `json:"draft"`
	DraftDocument            json.RawMessage          `json:"draftDocument,omitempty"`
	FailedComposerMessageIDs []string                 `json:"failedComposerMessageIds,omitempty"`
	ComposerSubmissions      []ChatComposerSubmission `json:"composerSubmissions,omitempty"`
	DraftRevision            int64                    `json:"draftRevision"`
	MessageQueue             *ChatMessageQueue        `json:"messageQueue,omitempty"`
	ComposerBlock            string                   `json:"composerBlock,omitempty"`
	// PlacedElsewhere marks a Chat whose Tab placement belongs to another
	// Runtime: the desktop that handed it to this SSH host. Version operations
	// change only the Threads; that desktop places their Tabs.
	PlacedElsewhere bool `json:"placedElsewhere,omitempty"`
	// SuggestionsOff keeps, on an SSH host, that the desktop's user turned
	// prompt suggestions off, which the host's own settings cannot say.
	SuggestionsOff bool `json:"suggestionsOff,omitempty"`
	// SideIndex numbers a side chat among its parent's side chats, from 1.
	SideIndex int `json:"sideIndex,omitempty"`
	// Profile is the role a child works as, as it was when the child began, except
	// for its picture; see AgentProfile.
	Profile *AgentProfile `json:"profile,omitempty"`
	// SideMode is the ChatSideMode* capability of a side chat's session.
	SideMode string `json:"sideMode,omitempty"`
	// Checkout is what an unsent Chat wants checked out before it starts.
	Checkout  *ChatCheckout `json:"checkout,omitempty"`
	CreatedAt string        `json:"createdAt"`
	UpdatedAt string        `json:"updatedAt"`
}

// ChatCheckout is what an unsent Chat's first message has checked out, on the
// host the Chat is on then: a new Worktree, or another branch in its Worktree.
type ChatCheckout struct {
	// NewWorktree has the Chat start in a Worktree of its own.
	NewWorktree bool `json:"newWorktree,omitempty"`
	// Ref is the full name of the branch the new Worktree starts from, empty
	// for the repository's default, or of the one to switch the Worktree to.
	Ref string `json:"ref,omitempty"`
	// WorktreeID is the new Worktree once created, until the Chat moves there.
	WorktreeID string `json:"worktreeId,omitempty"`
	// OperationID names a creation whose outcome its SSH host has not told.
	OperationID string `json:"operationId,omitempty"`
	// Paths are the files and directories of the draft the new Worktree was
	// asked to have, or, once created, is known to have.
	Paths []string `json:"paths,omitempty"`
}

const (
	// ChatCheckoutPlanMethod sets or clears an unsent Chat's Checkout.
	ChatCheckoutPlanMethod = "chat.checkout.plan"
	// ChatCheckoutPrepareMethod carries it out. The Chat then moves to a new
	// Worktree like to any other.
	ChatCheckoutPrepareMethod = "chat.checkout.prepare"
)

type ChatCheckoutInput struct {
	ThreadID string `json:"threadId"`
	// Checkout is read when planning; nil starts the Chat in what is there.
	Checkout *ChatCheckout `json:"checkout,omitempty"`
}

// ChatCheckoutResult holds the Worktree created, or what the switch left.
type ChatCheckoutResult struct {
	Created  *WorktreeCreateResult  `json:"created,omitempty"`
	Switched *SourceControlMutation `json:"switched,omitempty"`
	Snapshot *ChatThreadSnapshot    `json:"snapshot,omitempty"`
}

type ChatLatestTurn struct {
	TurnID             string  `json:"turnId"`
	State              string  `json:"state"`
	RequestedAt        string  `json:"requestedAt"`
	StartedAt          *string `json:"startedAt"`
	CompletedAt        *string `json:"completedAt"`
	AssistantMessageID *string `json:"assistantMessageId"`
	// Stage is the ChatTurnStage* step a running Turn waits on before its
	// Provider starts it, or empty. It means nothing once StartedAt is set or
	// the Turn stops running, and may then keep its last value.
	Stage string `json:"stage,omitempty"`
}

// The steps a Turn can wait on before its Provider starts it.
const (
	ChatTurnStageLaunching = "launching" // the Provider's process starts
	ChatTurnStageLoading   = "loading"   // the Provider prepares the project, installing what its plugins need
	ChatTurnStageOpening   = "opening"   // the Provider creates the Chat's session
	ChatTurnStageResuming  = "resuming"  // the Provider loads the Chat's session
	// The Provider converts the history of an earlier version, which it does
	// once. A colon and the percentage done can follow.
	ChatTurnStageMigrating = "migrating"
)

type ChatMessage struct {
	// CodexImageNames lists display names in native image order, without importing image bytes.
	CodexImageNames []string `json:"codexImageNames,omitempty"`
	// AcceptedModelID identifies the model at this position when forking history.
	AcceptedModelID string `json:"acceptedModelId,omitempty"`
	// AcceptedProviderID is the Provider instance that model was used with.
	AcceptedProviderID string `json:"acceptedProviderId,omitempty"`
	// AgentContext identifies what the Provider's session learned with this message
	// about the Project's folders and the models for certain work. It is empty if it
	// learned nothing new. Stored messages know it by the name of its first content.
	AgentContext    string          `json:"agentModels,omitempty"`
	ID              string          `json:"id"`
	ThreadID        string          `json:"threadId"`
	TurnID          string          `json:"turnId,omitempty"`
	LogicalTurnID   string          `json:"logicalTurnId,omitempty"`
	ItemID          string          `json:"itemId,omitempty"`
	NativeRefs      json.RawMessage `json:"nativeRefs,omitempty"`
	EditBoundary    json.RawMessage `json:"editBoundary,omitempty"`
	BlockID         string          `json:"blockId,omitempty"`
	Ordinal         int             `json:"ordinal"`
	VersionKey      string          `json:"versionKey,omitempty"`
	TurnTiming      json.RawMessage `json:"turnTiming,omitempty"`
	Role            string          `json:"role"`
	Direct          bool            `json:"direct,omitempty"`
	SentDuringTurn  bool            `json:"sentDuringTurn,omitempty"`
	ReceiptUnknown  bool            `json:"receiptUnknown,omitempty"`
	Source          string          `json:"source"`
	Stream          string          `json:"stream"`
	Content         string          `json:"content"`
	Document        json.RawMessage `json:"document,omitempty"`
	InteractionMode string          `json:"interactionMode,omitempty"`
	Status          string          `json:"status"`
	Interrupted     bool            `json:"interrupted,omitempty"`
	Phase           string          `json:"phase,omitempty"`
	ProposedPlan    bool            `json:"proposedPlan,omitempty"`
	CreatedAt       string          `json:"createdAt"`
	UpdatedAt       string          `json:"updatedAt"`
	LastContentAt   string          `json:"lastContentAt,omitempty"`
}

const ChatModelChanged = "chat.model.changed"

// ChatProviderChanged notes a Chat that went on with another Provider
// instance, in a session of its own.
const ChatProviderChanged = "chat.provider.changed"

// ChatAccountChanged notes a Chat that moved to another account, "automatic"
// in its payload when the one it ran on reached its limit;
// ChatAccountsExhausted notes that no account could take over.
const (
	ChatAccountChanged    = "chat.account.changed"
	ChatAccountsExhausted = "chat.account.exhausted"
)

// ConfigurationNotice reports a note of what the person changed for the message
// at its position, rather than of work in the conversation.
func (a *ChatActivity) ConfigurationNotice() bool {
	return a.EventType == ChatModelChanged || a.EventType == ChatProviderChanged || a.EventType == ChatAccountChanged && a.Payload["automatic"] != true
}

// HasConversationActivity excludes configuration history when checking whether
// an unsent Chat has started work with a Provider.
func (s *ChatThreadSnapshot) HasConversationActivity() bool {
	for i := range s.Activities {
		if !s.Activities[i].ConfigurationNotice() {
			return true
		}
	}
	return false
}

// ChatToolAction and ChatToolResultKind describe display semantics shared by providers.
type ChatToolAction string
type ChatToolResultKind string
type ChatToolStatus string

const (
	ChatToolRunning     ChatToolStatus = "running"
	ChatToolDone        ChatToolStatus = "done"
	ChatToolFailed      ChatToolStatus = "failed"
	ChatToolDeclined    ChatToolStatus = "declined"
	ChatToolInterrupted ChatToolStatus = "interrupted"
)

// ChatPermissionRequest describes the scope shown before a provider grant.
type ChatPermissionRequest struct {
	Directory  string          `json:"directory,omitempty"`
	Network    json.RawMessage `json:"network,omitempty"`
	FileSystem json.RawMessage `json:"fileSystem,omitempty"`
}

// ChatCommandAction describes a provider's best-effort interpretation of a command.
type ChatCommandAction struct {
	Type    string `json:"type"`
	Command string `json:"command,omitempty"`
	Path    string `json:"path,omitempty"`
	Name    string `json:"name,omitempty"`
	Query   string `json:"query,omitempty"`
}

// ChatToolChange is the current patch to one file within a single invocation.
type ChatToolChange struct {
	PreviousPath string `json:"previousPath,omitempty"`
	Path         string `json:"path"`
	Diff         string `json:"diff,omitempty"`
}

// ChatToolPresentation is the provider-neutral presentation of a tool invocation.
type ChatToolPresentation struct {
	Actions    []ChatCommandAction `json:"actions,omitempty"`
	Changes    []ChatToolChange    `json:"changes,omitempty"`
	Action     ChatToolAction      `json:"action"`
	Standalone bool                `json:"standalone,omitempty"`
	Terminal   bool                `json:"terminal,omitempty"`
	Results    []ChatToolResult    `json:"results,omitempty"`
}

// ChatToolResult retains the native order and representation of a result block.
type ChatToolResult struct {
	File  *ChatAttachment    `json:"file,omitempty"`
	Image *ChatAttachment    `json:"image,omitempty"`
	Kind  ChatToolResultKind `json:"kind"`
	Text  string             `json:"text,omitempty"`
	URI   string             `json:"uri,omitempty"`
}

// ChatHookRun records a lifecycle hook separately from agent tool invocations.
type ChatHookRun struct {
	ID            string          `json:"id"`
	Event         string          `json:"event"`
	Source        string          `json:"source,omitempty"`
	Status        string          `json:"status"`
	StatusMessage string          `json:"statusMessage,omitempty"`
	Entries       []ChatHookEntry `json:"entries,omitempty"`
}

// ChatHookEntry retains user-visible output and its original severity.
type ChatHookEntry struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// ChatToolPhase carries provider-supplied activity headings for one turn.
type ChatToolPhase struct {
	ID      string `json:"id"`
	Summary string `json:"summary,omitempty"`
	Past    string `json:"past,omitempty"`
}

// ChatToolGroupSummary describes exactly the calls covered by a retrospective title.
type ChatToolGroupSummary struct {
	Title   string   `json:"title"`
	CallIDs []string `json:"callIds"`
}

type ChatActivity struct {
	GroupSummary  *ChatToolGroupSummary `json:"groupSummary,omitempty"`
	Phase         *ChatToolPhase        `json:"activityPhase,omitempty"`
	Hook          *ChatHookRun          `json:"hook,omitempty"`
	Tool          *ChatToolPresentation `json:"tool,omitempty"`
	ID            string                `json:"id"`
	ThreadID      string                `json:"threadId"`
	TurnID        string                `json:"turnId,omitempty"`
	NativeTurnID  string                `json:"nativeTurnId,omitempty"`
	LogicalTurnID string                `json:"logicalTurnId,omitempty"`
	ItemID        string                `json:"itemId,omitempty"`
	RequestID     string                `json:"requestId,omitempty"`
	ToolCallID    string                `json:"toolCallId,omitempty"`
	// BrowserTool is the unqualified method of a verified Hearth Browser invocation.
	BrowserTool   string          `json:"browserTool,omitempty"`
	Ordinal       int             `json:"ordinal"`
	Kind          string          `json:"kind"`
	EventType     string          `json:"eventType"`
	Status        string          `json:"status"`
	Title         string          `json:"title"`
	Detail        string          `json:"detail,omitempty"`
	Payload       map[string]any  `json:"payload"`
	Interaction   json.RawMessage `json:"interaction,omitempty"`
	AnswerDetails json.RawMessage `json:"answerDetails,omitempty"`
	Steps         json.RawMessage `json:"steps,omitempty"`
	CreatedAt     string          `json:"createdAt"`
	UpdatedAt     string          `json:"updatedAt"`
	// OutputOmitted marks a finished tool whose transcript page left out its
	// output and the rest of a long command. Reading the activity alone returns all of it.
	OutputOmitted bool `json:"outputOmitted,omitempty"`
}

// IsTurnDiff marks the durable file summary shared by all Chat providers.
func (a ChatActivity) IsTurnDiff() bool {
	return a.EventType == ChatTurnDiffUpdated || a.EventType == "codex.diff.updated"
}

const ChatTurnDiffUpdated = "turn.diff.updated"

type ChatComposerSubmission struct {
	CommandID  string          `json:"commandId"`
	MessageID  string          `json:"messageId"`
	ThreadID   string          `json:"threadId"`
	Status     string          `json:"status"`
	WasQueued  bool            `json:"wasQueued"`
	Dispatched bool            `json:"dispatched"`
	Recovery   string          `json:"recovery,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  string          `json:"createdAt"`
	Content    string          `json:"content"`
	Document   json.RawMessage `json:"document,omitempty"`
}
type ChatQueuedMessage struct {
	Source    string          `json:"source,omitempty"`
	CommandID string          `json:"commandId"`
	MessageID string          `json:"messageId"`
	Content   string          `json:"content"`
	Document  json.RawMessage `json:"document,omitempty"`
	CreatedAt string          `json:"createdAt"`
	// PastedTextCount is snapshot metadata from the original Composer draft.
	PastedTextCount int `json:"pastedTextCount,omitempty"`
}
type ChatMessageQueue struct {
	Items  []ChatQueuedMessage `json:"items"`
	Paused bool                `json:"paused"`
	Reason string              `json:"reason,omitempty"`
	Error  string              `json:"error,omitempty"`
}
type ChatThreadSnapshot struct {
	ImportedHistory     bool            `json:"importedHistory,omitempty"`
	SnapshotSequence    int64           `json:"snapshotSequence"`
	Thread              ChatThread      `json:"thread"`
	Messages            []ChatMessage   `json:"messages"`
	Activities          []ChatActivity  `json:"activities"`
	Agents              []ChatAgent     `json:"agents"`
	SideChats           []ChatSideChat  `json:"sideChats,omitempty"`
	ActivePlan          *ChatMessage    `json:"activePlan,omitempty"`
	PendingInteractions []ChatActivity  `json:"pendingInteractions,omitempty"`
	Capabilities        map[string]bool `json:"capabilities,omitempty"`
	// Execution says where the Chat runs; empty means this Runtime runs it.
	Execution ChatExecution      `json:"execution,omitempty"`
	Page      *ChatPage          `json:"page,omitempty"`
	Questions *ChatQuestionIndex `json:"questions,omitempty"`
}

// ChatQuestionIndex lists persisted user prompts independently of transcript pages.
type ChatQuestionIndex struct {
	Items      []ChatQuestionIndexItem `json:"items"`
	NextCursor *ChatQuestionCursor     `json:"nextCursor,omitempty"`
}

type ChatQuestionIndexItem struct {
	MessageID string `json:"messageId"`
	Ordinal   int    `json:"ordinal"`
	Preview   string `json:"preview"`
}

// ChatQuestionCursor continues the index after a stable message position.
type ChatQuestionCursor struct {
	Ordinal   int    `json:"ordinal"`
	MessageID string `json:"messageId"`
}

// ChatHistoryRead selects a transcript page or the prompt index for a Chat.
type ChatHistoryRead struct {
	ThreadID             string              `json:"threadId"`
	WorktreeID           string              `json:"worktreeId,omitempty"`
	TurnLimit            int                 `json:"turnLimit,omitempty"`
	BeforeCursor         *string             `json:"beforeCursor,omitempty"`
	BeforeActivityCursor *string             `json:"beforeActivityCursor,omitempty"`
	QuestionsOnly        bool                `json:"questionsOnly,omitempty"`
	QuestionsAfter       *ChatQuestionCursor `json:"questionsAfter,omitempty"`
	AtMessageID          string              `json:"atMessageId,omitempty"`
	FromMessageID        string              `json:"fromMessageId,omitempty"`
	// ActivityID reads that one activity with its output, and no transcript page.
	ActivityID string `json:"activityId,omitempty"`
	// PastedTextID reads the one message holding that pasted block.
	PastedTextID string `json:"pastedTextId,omitempty"`
}

// ChatExecution places a Chat the desktop does not hold.
type ChatExecution string

const (
	// ChatExecutionHostHistory is a read-only transcript from an SSH host.
	ChatExecutionHostHistory ChatExecution = "host-history"
	// ChatExecutionHostRun is a Chat its SSH host runs on the desktop's behalf.
	ChatExecutionHostRun ChatExecution = "host-run"
	// ChatExecutionWorktreeRemoved is a read-only transcript whose Worktree
	// has been removed; the Chat outlives its checkout.
	ChatExecutionWorktreeRemoved ChatExecution = "worktree-removed"
	// ChatExecutionWorktreeMissing is a read-only transcript whose local
	// checkout is gone from disk; the Chat runs again once it returns.
	ChatExecutionWorktreeMissing ChatExecution = "worktree-missing"
	// ChatExecutionAgent is the read-only transcript of a child agent, which
	// can still be at work.
	ChatExecutionAgent ChatExecution = "agent"
)

// TranscriptOnly reports whether the desktop may only read the Chat.
func (e ChatExecution) TranscriptOnly() bool {
	return e == ChatExecutionHostHistory || e == ChatExecutionWorktreeRemoved || e == ChatExecutionWorktreeMissing || e == ChatExecutionAgent
}

type ChatPage struct {
	TargetMessageID          string  `json:"targetMessageId,omitempty"`
	NextMessageID            string  `json:"nextMessageId,omitempty"`
	BeforeCursor             *string `json:"beforeCursor"`
	HasMore                  bool    `json:"hasMore"`
	BeforeActivityCursor     *string `json:"beforeActivityCursor"`
	ActivityPageBeforeCursor *string `json:"activityPageBeforeCursor"`
	ThreadSequence           int64   `json:"threadSequence"`
}
type ChatTabCreateInput struct {
	ProviderAccountID     json.RawMessage `json:"providerAccountId,omitempty"`
	WorktreeID            string          `json:"worktreeId"`
	ProviderInstanceID    *string         `json:"providerInstanceId,omitempty"`
	ModelID               *string         `json:"modelId,omitempty"`
	ModelOptions          map[string]any  `json:"modelOptions,omitempty"`
	RuntimeMode           string          `json:"runtimeMode"`
	InteractionMode       string          `json:"interactionMode"`
	AutoAcceptPermissions bool            `json:"autoAcceptPermissions"`
	TabID                 string          `json:"tabId"`
	TargetGroupID         string          `json:"targetGroupId"`
	OpenMode              string          `json:"openMode"`
	// Landing asks for the Worktree's new-chat page: an empty Chat with no Tab,
	// reused until its first message. Tab, group and open mode are ignored.
	Landing bool `json:"landing,omitempty"`
}
type ChatTabCreateResult struct {
	ChatView *ChatView           `json:"worktreeSession"`
	Snapshot *ChatThreadSnapshot `json:"snapshot"`
}
type ChatEmptyTabMoveInput struct {
	ThreadID         string `json:"threadId"`
	TabID            string `json:"tabId"`
	TargetWorktreeID string `json:"targetWorktreeId"`
	TargetGroupID    string `json:"targetGroupId"`
	// Checkout is what the Chat plans in the target; a move drops what it
	// planned before.
	Checkout *ChatCheckout `json:"checkout,omitempty"`
}
type ChatEmptyTabMoveResult struct {
	SourceView          *ChatView           `json:"sourceChatView"`
	TargetView          *ChatView           `json:"targetChatView"`
	Snapshot            *ChatThreadSnapshot `json:"snapshot"`
	ReplacedTargetTabID *string             `json:"replacedTargetTabId,omitempty"`
}
type ChatMessageEditDraft struct {
	MessageID string          `json:"messageId"`
	Content   string          `json:"content"`
	Document  json.RawMessage `json:"document,omitempty"`
}

// ChatRewindMethod takes a Chat back to before one of the user's messages.
const ChatRewindMethod = "chat.message.rewind"

// ChatRewindInput removes a user message and everything after it from the
// conversation, for the Provider too. Edit is sent in its place; without one
// the message replaces the Composer's draft. A retry with the same OperationID
// has no further effect.
type ChatRewindInput struct {
	ThreadID    string          `json:"threadId"`
	MessageID   string          `json:"messageId"`
	OperationID string          `json:"operationId"`
	Edit        *ChatRewindEdit `json:"edit,omitempty"`
}

type ChatRewindEdit struct {
	Content  string          `json:"content"`
	Document json.RawMessage `json:"document,omitempty"`
}

// ExpectedDraft holds the previously persisted edit, or JSON null for a new edit.
// Older callers that omit it retain their original unconditional update behavior.
type ChatEditDraftUpdateInput struct {
	ThreadID      string                `json:"threadId"`
	Draft         *ChatMessageEditDraft `json:"draft"`
	ExpectedDraft json.RawMessage       `json:"expectedDraft"`
}

type ChatDraftUpdateInput struct {
	ThreadID                 string          `json:"threadId"`
	Draft                    string          `json:"draft"`
	Document                 json.RawMessage `json:"document,omitempty"`
	ExpectedDraftRevision    int64           `json:"expectedDraftRevision"`
	FailedComposerMessageIDs []string        `json:"failedComposerMessageIds,omitempty"`
}

// ChatUpdatedEvent replaces the recent transcript unless BaseSequence is set.
// A delta replaces changed rows in a snapshot at exactly BaseSequence.
type ChatUpdatedEvent struct {
	BaseSequence        *int64         `json:"baseSequence,omitempty"`
	Agents              []ChatAgent    `json:"agents,omitempty"`
	SideChats           []ChatSideChat `json:"sideChats,omitempty"`
	Type                string         `json:"type"`
	EventID             string         `json:"eventId"`
	CreatedAt           string         `json:"createdAt"`
	WorktreeID          string         `json:"worktreeId"`
	ThreadID            string         `json:"threadId"`
	Sequence            int64          `json:"sequence"`
	Thread              ChatThread     `json:"thread"`
	Messages            []ChatMessage  `json:"messages,omitempty"`
	Activities          []ChatActivity `json:"activities,omitempty"`
	PendingInteractions []ChatActivity `json:"pendingInteractions"`
	ActivePlan          *ChatMessage   `json:"activePlan,omitempty"`
	Invalidate          bool           `json:"invalidate,omitempty"`
}

type ChatSendMode string

const (
	ChatSendIndependent ChatSendMode = ""
	ChatSendDirect      ChatSendMode = "direct"
	ChatSendQueue       ChatSendMode = "queue"
)

type ChatSendInput struct {
	CommandID             string          `json:"commandId"`
	ThreadID              string          `json:"threadId"`
	MessageID             string          `json:"messageId"`
	Content               string          `json:"content"`
	Source                string          `json:"source,omitempty"`
	Document              json.RawMessage `json:"document,omitempty"`
	CreatedAt             string          `json:"createdAt"`
	Mode                  ChatSendMode    `json:"mode,omitempty"`
	ExpectedDraftRevision *int64          `json:"expectedDraftRevision,omitempty"`
	ComposerDraft         *struct {
		Text     string          `json:"text"`
		Document json.RawMessage `json:"document,omitempty"`
	} `json:"composerDraft,omitempty"`
}
type ChatTurnStartResult struct {
	Snapshot    *ChatThreadSnapshot `json:"snapshot,omitempty"`
	CommandID   string              `json:"commandId"`
	Sequence    int64               `json:"sequence"`
	Disposition string              `json:"disposition,omitempty"`
	// WorktreeID is where the Chat runs: the first message of a Chat without
	// a Project moves it into its own folder.
	WorktreeID string `json:"worktreeId,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ChatThreadConfigurationInput uses the original configuration mutation contract.
// Account omission preserves ownership; explicit null chooses the system account.
type ChatThreadConfigurationInput struct {
	ThreadID              string          `json:"threadId"`
	ProviderInstanceID    string          `json:"providerInstanceId"`
	ProviderAccountID     json.RawMessage `json:"providerAccountId,omitempty"`
	ModelID               string          `json:"modelId"`
	ModelOptions          map[string]any  `json:"modelOptions,omitempty"`
	RuntimeMode           *string         `json:"runtimeMode,omitempty"`
	InteractionMode       *string         `json:"interactionMode,omitempty"`
	AutoAcceptPermissions *bool           `json:"autoAcceptPermissions,omitempty"`
}

// ParseChatThreadConfigurationInput enforces the original selection and nullable
// account boundary before a mutation can affect future Provider execution.
func ParseChatThreadConfigurationInput(data []byte) (*ChatThreadConfigurationInput, error) {
	o := readSchemaObject(data)
	value := &ChatThreadConfigurationInput{ThreadID: o.text("threadId", 1, -1), ProviderInstanceID: o.text("providerInstanceId", 1, -1), ModelID: o.text("modelId", 1, -1), RuntimeMode: o.optionalEnum("runtimeMode", providerRuntimeModeValues...), InteractionMode: o.optionalEnum("interactionMode", "default", "plan")}
	if raw, ok := o.fields["providerAccountId"]; ok {
		if !o.isNull("providerAccountId") {
			_ = o.text("providerAccountId", 1, -1)
		}
		value.ProviderAccountID = append(json.RawMessage{}, raw...)
	}
	if raw, ok := o.fields["autoAcceptPermissions"]; ok && len(raw) > 0 {
		enabled := o.boolean("autoAcceptPermissions")
		value.AutoAcceptPermissions = &enabled
	}
	if raw, ok := o.fields["modelOptions"]; ok {
		selectionRaw, _ := json.Marshal(map[string]any{"instanceId": value.ProviderInstanceID, "model": value.ModelID, "options": json.RawMessage(raw)})
		selection, err := ParseModelSelection(selectionRaw)
		o.accept("modelOptions", err)
		if selection != nil {
			value.ModelOptions = selection.Options
		}
	}
	return value, o.err
}

// ChatTabOpenInput opens an existing Thread without creating or rebinding it.
type ChatTabOpenInput struct {
	WorktreeID    string `json:"worktreeId"`
	ThreadID      string `json:"threadId"`
	TabID         string `json:"tabId"`
	TargetGroupID string `json:"targetGroupId"`
	OpenMode      string `json:"openMode"`
}

// ChatMirrorArchive records an existing Provider archive locally without changing the Provider.
const ChatMirrorArchive = "mirror-archive"

// ChatMirrorRemove removes a Chat locally only while its Provider session is
// still deleted.
const ChatMirrorRemove = "mirror-remove"

// ChatManageInput names a durable conversation rather than its tab.
type ChatManageInput struct {
	Action   string `json:"action"`
	ThreadID string `json:"threadId"`
	Title    string `json:"title,omitempty"`
}

type ChatManageResult struct {
	Thread   ChatThread `json:"thread"`
	ChatView *ChatView  `json:"worktreeSession"`
	// ClosedThreadIDs includes versions and side Chats closed by archive or removal.
	ClosedThreadIDs []string `json:"closedThreadIds,omitempty"`
}

// ParseChatManageInput accepts the Chat management actions a Relay serves for
// the Chats it runs or archives.
func ParseChatManageInput(raw []byte) (ChatManageInput, error) {
	o := readSchemaObject(raw)
	input := ChatManageInput{ThreadID: o.text("threadId", 1, -1), Action: o.oneOf("action", "rename", "archive", ChatMirrorArchive, "restore", "remove", ChatMirrorRemove)}
	if input.Action == "rename" {
		input.Title = o.text("title", 1, -1)
	}
	return input, o.err
}

// ParseArchivedChatRestoreInput permits only the archive action exposed by Relay.
func ParseArchivedChatRestoreInput(raw []byte) (ChatManageInput, error) {
	o := readSchemaObject(raw)
	input := ChatManageInput{ThreadID: o.text("threadId", 1, -1), Action: o.oneOf("action", "restore")}
	return input, o.err
}

type ArchivedChat struct {
	Thread       ChatThread `json:"thread"`
	ProjectID    string     `json:"projectId"`
	ProjectName  string     `json:"projectName"`
	WorktreeName string     `json:"worktreeName"`
	ProviderName string     `json:"providerName"`
	ProviderKind *string    `json:"providerKind"`
}
type ArchivedChatListInput struct {
	// ConnectedOnly reports an SSH host that is not connected as a failure
	// instead of connecting it. The desktop Runtime consumes it.
	ConnectedOnly bool `json:"connectedOnly,omitempty"`
}
type ArchivedChatListResult struct {
	Items    []ArchivedChat            `json:"items"`
	Failures []ArchivedChatHostFailure `json:"failures"`
}
type ArchivedChatHostFailure struct {
	ConnectionProfileID string `json:"connectionProfileId"`
	Code                string `json:"code"`
	Message             string `json:"message"`
}

type ArchivedChatDeleteInput struct {
	ThreadIDs []string `json:"threadIds"`
}

type ArchivedChatDeleteFailure struct {
	ThreadID string `json:"threadId"`
	Message  string `json:"message"`
}

type ArchivedChatDeleteResult struct {
	Deleted  []string                    `json:"deleted"`
	Failures []ArchivedChatDeleteFailure `json:"failures"`
}

func ParseArchivedChatDeleteInput(raw []byte) (ArchivedChatDeleteInput, error) {
	o := readSchemaObject(raw)
	ids := o.stringArray("threadIds", -1, 1, -1)
	if len(ids) == 0 {
		o.fail("threadIds", "expected at least one Chat ID")
	}
	return ArchivedChatDeleteInput{ThreadIDs: ids}, o.err
}

// ChatPathMatch is a file or directory found for a Chat, in its Worktree or in another
// folder of its Project.
type ChatPathMatch struct {
	// Path is relative to the folder, and empty for the folder itself.
	Path string `json:"path"`
	Kind string `json:"kind"`
	// Folder names the folder when the Project has several.
	Folder string `json:"folder,omitempty"`
	// Target is the full path of what is not inside the Chat's Worktree.
	Target string `json:"target,omitempty"`
}

// Name is how the Chat refers to the match: by its path in the Worktree, or by one that
// starts with the name of the folder.
func (match ChatPathMatch) Name() string {
	if match.Target == "" {
		return match.Path
	}
	return path.Join(match.Folder, match.Path)
}

// ChatContextChat is the kind of a ChatFileContext that references another Chat.
const ChatContextChat = "chat"

// NewChatReference makes the document entry that references another Chat.
func NewChatReference(id, thread, title string) ChatFileContext {
	return ChatFileContext{ID: id, Kind: ChatContextChat, Label: title, Text: "Chat: " + title, ThreadID: thread}
}

// ValidChatReference reports whether the entry can name another Chat to an agent.
func (reference ChatFileContext) ValidChatReference() bool {
	return reference.Kind == ChatContextChat && reference.ThreadID != "" && len(reference.ThreadID) <= 256 &&
		reference.Label != "" && len([]rune(reference.Label)) <= 512
}

// ChatContextPlugin is the kind of a ChatFileContext that picks a plugin.
const ChatContextPlugin = "plugin"

// NewPluginReference makes the document entry that picks an account of a plugin
// for a message. The label names the account if the plugin has several.
func NewPluginReference(id, plugin, account, label string) ChatFileContext {
	return ChatFileContext{ID: id, Kind: ChatContextPlugin, Label: label, Text: "Plugin: " + label, PluginID: plugin, PluginAccountID: account}
}

// ValidPluginReference reports whether the entry can name a plugin to an agent.
func (reference ChatFileContext) ValidPluginReference() bool {
	return reference.Kind == ChatContextPlugin && reference.PluginID != "" && len(reference.PluginID) <= 64 &&
		reference.PluginAccountID != "" && len(reference.PluginAccountID) <= 64 &&
		reference.Label != "" && len([]rune(reference.Label)) <= 512
}

// ChatContextAgent is the kind of a ChatFileContext that asks for an agent.
const ChatContextAgent = "agent"

// NewAgentReference makes the document entry that asks for an agent to work on a
// message. Without a model or an effort the agent works with its default one.
func NewAgentReference(id, instance, model, effort, label string) ChatFileContext {
	return ChatFileContext{ID: id, Kind: ChatContextAgent, Label: label, Text: "Agent: " + label, ProviderInstanceID: instance, ModelID: model, ReasoningEffort: effort}
}

// NewProfileReference makes the document entry that asks for a role. It names the
// role alone: the settings say which model the role works with once it starts.
func NewProfileReference(id string, role AgentModel) ChatFileContext {
	reference := NewAgentReference(id, role.Model.InstanceID, "", "", role.Name)
	reference.ProfileID, reference.Profile, reference.Avatar = role.ID, role.Name, role.Avatar
	return reference
}

// ValidAgentReference reports whether the entry can name an agent to another one.
func (reference ChatFileContext) ValidAgentReference() bool {
	return reference.Kind == ChatContextAgent && reference.ProviderInstanceID != "" && len(reference.ProviderInstanceID) <= 256 &&
		len(reference.ModelID) <= 256 && len(reference.ReasoningEffort) <= 64 && len([]rune(reference.Profile)) <= AgentModelNameLimit && len(reference.ProfileID) <= 200 && len(reference.Avatar) <= 80 && reference.Label != "" && len([]rune(reference.Label)) <= 512
}

// Named reports whether the entry stands for something this computer has by its
// name: another Chat, a plugin or an agent. It belongs to no Worktree, and its
// label is free text, unlike a path.
func (reference ChatFileContext) Named() bool {
	return reference.Kind == ChatContextChat || reference.Kind == ChatContextPlugin || reference.Kind == ChatContextAgent
}

// Methods that find the Chats a message can reference. Only this computer's
// Chats are found, so they are never routed to an SSH host.
const (
	ChatReferenceSearchMethod = "chat.references.search"
	ChatReferenceStateMethod  = "chat.references.state"
)

// ChatReferenceSearchInput looks for Chats to reference from a Chat in WorktreeID.
type ChatReferenceSearchInput struct {
	ThreadID   string `json:"threadId"`
	WorktreeID string `json:"worktreeId"`
	Query      string `json:"query"`
}

// ChatReferenceMatch is a Chat that can be referenced and opened.
type ChatReferenceMatch struct {
	ThreadID   string `json:"threadId"`
	WorktreeID string `json:"worktreeId"`
	Title      string `json:"title"`
	SortAt     string `json:"sortAt"`
}

// ChatFileContext is the document entry for a Worktree path reference, a Browser
// selection, another Chat, a plugin, or an agent.
type ChatFileContext struct {
	ID                 string                 `json:"id"`
	Kind               string                 `json:"kind"`
	Label              string                 `json:"label"`
	Text               string                 `json:"text"`
	PathKind           string                 `json:"pathKind,omitempty"`
	Path               string                 `json:"path,omitempty"`     // The full path of a "file" that is not inside the Chat's Worktree.
	ThreadID           string                 `json:"threadId,omitempty"` // The Chat that a "chat" reference names.
	PluginID           string                 `json:"pluginId,omitempty"` // The plugin that a "plugin" reference names.
	PluginAccountID    string                 `json:"pluginAccountId,omitempty"`
	ProviderInstanceID string                 `json:"providerInstanceId,omitempty"` // The agent that an "agent" reference names.
	ModelID            string                 `json:"modelId,omitempty"`            // Empty for the agent's default model.
	ReasoningEffort    string                 `json:"reasoningEffort,omitempty"`    // Empty for the default effort of the agent's model.
	Profile            string                 `json:"profile,omitempty"`            // The role asked for by its name, empty for a plain agent.
	ProfileID          string                 `json:"profileId,omitempty"`          // The role's ID, which finds its current picture.
	Avatar             string                 `json:"avatar,omitempty"`             // The role's picture when it was picked.
	BrowserAnnotation  *ChatBrowserAnnotation `json:"browserAnnotation,omitempty"`
}

// ChatBrowserAnnotation is the portable part of a Browser selection attached to a draft.
type ChatBrowserAnnotation struct {
	CaptureID string `json:"captureId,omitempty"`
	// IncludeDetails sends the targets' Details to the agent.
	IncludeDetails bool                      `json:"includeDetails,omitempty"`
	DrawingLabels  []string                  `json:"drawingLabels,omitempty"`
	Changes        []BrowserAnnotationChange `json:"changes,omitempty"`
	Sources        []BrowserAnnotationSource `json:"sources,omitempty"`
	Version        int                       `json:"version,omitempty"`
	Comment        string                    `json:"comment"`
	TargetLabel    string                    `json:"targetLabel"`
	BaseText       string                    `json:"baseText"`
	ImageID        string                    `json:"imageId,omitempty"`
	PageURL        string                    `json:"pageUrl,omitempty"`
	PageTitle      string                    `json:"pageTitle,omitempty"`
	Viewport       *struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"viewport,omitempty"`
	SourceTabID string          `json:"sourceTabId,omitempty"`
	Selection   json.RawMessage `json:"selection,omitempty"`
}

// BrowserAnnotationTarget describes a captured selection without renderer state.
type BrowserAnnotationTarget struct {
	Kind     string                            `json:"kind"`
	Tag      string                            `json:"tag,omitempty"`
	Type     string                            `json:"type,omitempty"`
	Role     string                            `json:"role,omitempty"`
	Name     string                            `json:"name,omitempty"`
	Text     string                            `json:"text,omitempty"`
	Expanded string                            `json:"expanded,omitempty"`
	Checked  string                            `json:"checked,omitempty"`
	Selected string                            `json:"selected,omitempty"`
	Disabled bool                              `json:"disabled,omitempty"`
	Selector string                            `json:"selector,omitempty"`
	Path     []string                          `json:"path,omitempty"`
	Quote    string                            `json:"quote,omitempty"`
	FrameURL string                            `json:"frameURL,omitempty"`
	Nearby   string                            `json:"nearby,omitempty"`
	Bounds   struct{ X, Y, Width, Height int } `json:"bounds"`
	Class    string                            `json:"class,omitempty"`
	// Attributes holds the few that help find the element in source.
	Attributes map[string]string `json:"attributes,omitempty"`
	// Components names the React components around the element, outermost first.
	Components []string                        `json:"components,omitempty"`
	Details    *BrowserAnnotationTargetDetails `json:"details,omitempty"`
}

// BrowserAnnotationTargetDetails is bulky page context, sent to the agent
// only for an annotation with IncludeDetails.
type BrowserAnnotationTargetDetails struct {
	Path     string   `json:"path,omitempty"`
	Siblings []string `json:"siblings,omitempty"`
	Styles   []string `json:"styles,omitempty"`
	HTML     string   `json:"html,omitempty"`
}

// BrowserAnnotationChange records the requested preview independently of page content.
type BrowserAnnotationChange struct {
	Target   int    `json:"target"`
	Property string `json:"property"`
	Before   string `json:"before"`
	After    string `json:"after"`
}

// BrowserAnnotationSource is a location verified inside the owning Worktree.
type BrowserAnnotationSource struct {
	Target int    `json:"target"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
}

// ChatPlanRequest is the durable authority to act on one completed plan.
type ChatPlanRequest struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId"`
	TurnID    string `json:"turnId"`
	// Unfinished is there when the user gave the plan to an agent that did not
	// complete it, so the decision is how to go on.
	Unfinished *ChatUnfinishedPlan `json:"unfinished,omitempty"`
}

// ChatUnfinishedPlan tells who was to carry out a plan and how that ended.
type ChatUnfinishedPlan struct {
	AgentID string `json:"agentId"`
	Agent   string `json:"agent"`
	// Started is false for an agent that never got to work.
	Started bool `json:"started"`
	// Reason says why it failed, empty for one that was stopped.
	Reason string `json:"reason,omitempty"`
	// UsageLimit is set when the agent's quota is used up, so it can't go on now.
	UsageLimit bool `json:"usageLimit,omitempty"`
}

// ChatPlanHandOff is a plan that an agent of the user's choice carries out in the Turn.
type ChatPlanHandOff struct {
	TurnID string `json:"turnId"`
	// Request is the decision it came from, which comes back if the agent fails.
	Request ChatPlanRequest `json:"request"`
	AgentID string          `json:"agentId"`
	Agent   string          `json:"agent"`
	// Outcome is what the agent's last Turn came to: done, failed or canceled. It is
	// empty while the agent has not reported.
	Outcome    string `json:"outcome,omitempty"`
	Started    bool   `json:"started,omitempty"`
	Reason     string `json:"reason,omitempty"`
	UsageLimit bool   `json:"usageLimit,omitempty"`
}

// ChatPlanHandOffMethod gives a plan that waits for the user's decision to an agent. It
// is not routed to SSH hosts.
const ChatPlanHandOffMethod = "chat.plan.handOff"

// ChatPlanHandOffInput is the user's message that gives a plan to an agent. Its document
// references that agent. Continue lets the one that did not finish go on instead.
type ChatPlanHandOffInput struct {
	ThreadID  string          `json:"threadId"`
	RequestID string          `json:"requestId"`
	MessageID string          `json:"messageId"`
	Content   string          `json:"content"`
	Document  json.RawMessage `json:"document,omitempty"`
	Continue  bool            `json:"continue,omitempty"`
}

// ChatTaskStep is a Provider task snapshot item scoped to its logical turn.
type ChatTaskStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// ChatProviderSessionUnarchiveMethod restores a Chat's native Provider session
// that another client of the same Provider archived. It takes {"threadId"} and
// returns the refreshed ChatSessionAccess.
const ChatProviderSessionUnarchiveMethod = "chat.providerSession.unarchive"

// ChatProviderPrewarmMethod starts a local Chat's Provider while its draft is
// being written, so the send that follows skips launch. It never fails.
const ChatProviderPrewarmMethod = "chat.provider.prewarm"

// ChatSessionAccess is a read-only observation of the native writer boundary.
// Status is "available", "occupied", "account_missing", "unknown", or, when
// another Provider client changed the native session, "archived" or "missing".
type ChatSessionAccess struct {
	Status    string `json:"status"`
	CheckedAt string `json:"checkedAt"`
}
