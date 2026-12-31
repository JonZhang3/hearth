package contracts

import (
	"encoding/json"
	"strings"
)

// ChatAgent identifies a child within its parent conversation. Provider children
// have no writable Hearth thread, even when the native ID resembles a thread ID.
type ChatAgent struct {
	ID                 string  `json:"id"`
	Kind               string  `json:"kind"`
	WorktreeID         string  `json:"worktreeId"`
	ParentThreadID     string  `json:"parentThreadId"`
	ParentAgentID      *string `json:"parentAgentId"`
	ThreadID           *string `json:"threadId"`
	OriginTurnID       *string `json:"originTurnId"`
	AgentRunID         string  `json:"agentRunId,omitempty"`
	ProviderInstanceID *string `json:"providerInstanceId"`
	ProviderKind       *string `json:"providerKind"`
	ModelID            *string `json:"modelId"`
	// Profile is the role the child works as, if any, without its instructions,
	// which the parent never reads.
	Profile     *AgentProfile `json:"profile,omitempty"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Progress    string        `json:"progress,omitempty"`
	Subtitle    string        `json:"subtitle,omitempty"`
	Status      string        `json:"status"`
	// Request is the oldest thing a waiting child needs the user for, and
	// Requests how many there are. The child's own Chat takes the answer.
	Request    *ChatActivity `json:"request,omitempty"`
	Requests   int           `json:"requests,omitempty"`
	Run        *ChatAgentRun `json:"run,omitempty"`
	DetailMode string        `json:"detailMode"`
	CreatedAt  string        `json:"createdAt"`
	UpdatedAt  string        `json:"updatedAt"`
}

// ChatAgentRun is how a managed child's latest Turn goes or went, for the row
// its parent shows. The child's own Chat has all of it.
type ChatAgentRun struct {
	TurnID      string  `json:"turnId"`
	StartedAt   *string `json:"startedAt,omitempty"`
	CompletedAt *string `json:"completedAt,omitempty"`
	// Doing is the latest tool call of a child at work.
	Doing *ChatActivity `json:"doing,omitempty"`
	// Report is the start of what a finished child said last.
	Report  string         `json:"report,omitempty"`
	Failure *ChatActivity  `json:"failure,omitempty"`
	Images  []ChatActivity `json:"images,omitempty"`
	// Workspace is what a child with a Worktree of its own left there.
	Workspace *ChatAgentWorkspace `json:"workspace,omitempty"`
}

// ChatAgentWorkspace is the state of a child's own Worktree when its Turn ended.
type ChatAgentWorkspace struct {
	// Branch is empty when the child left the Worktree on no branch.
	Branch string `json:"branch,omitempty"`
	Path   string `json:"path"`
	// Commits counts those its parent's Worktree does not have.
	Commits     int `json:"commits"`
	Uncommitted int `json:"uncommittedFiles"`
	// Others are the other repositories of the Project that the child changed there.
	Others []ChatAgentWorkspace `json:"otherRepositories,omitempty"`
}

// Work adds up what no parent has yet, in all repositories.
func (w ChatAgentWorkspace) Work() (commits, uncommitted int) {
	commits, uncommitted = w.Commits, w.Uncommitted
	for _, other := range w.Others {
		commits, uncommitted = commits+other.Commits, uncommitted+other.Uncommitted
	}
	return commits, uncommitted
}

type ChatAgentPage struct {
	StartCursor *string `json:"startCursor"`
	EndCursor   *string `json:"endCursor"`
	HasOlder    bool    `json:"hasOlder"`
	HasNewer    bool    `json:"hasNewer"`
}
type ChatAgentDetail struct {
	Page             ChatAgentPage  `json:"page"`
	Agent            ChatAgent      `json:"agent"`
	Children         []ChatAgent    `json:"children"`
	ParentAgent      *ChatAgent     `json:"parentAgent,omitempty"`
	Messages         []ChatMessage  `json:"messages"`
	Activities       []ChatActivity `json:"activities"`
	SnapshotSequence int64          `json:"snapshotSequence"`
}

// ChatAgentUpdatedEvent invalidates one leased view of a child transcript.
type ChatAgentUpdatedEvent struct {
	Type           string    `json:"type"`
	EventID        string    `json:"eventId"`
	CreatedAt      string    `json:"createdAt"`
	WorktreeID     string    `json:"worktreeId"`
	ThreadID       string    `json:"threadId"`
	AgentID        string    `json:"agentId"`
	SubscriptionID string    `json:"subscriptionId"`
	BaseSequence   int64     `json:"baseSequence"`
	Sequence       int64     `json:"sequence"`
	Agent          ChatAgent `json:"agent"`
	Invalidate     bool      `json:"invalidate"`
}

// ChatAgentTurn keeps a parent's logical Turn open while Agents it started
// work, so their results continue that Turn instead of starting new ones.
type ChatAgentTurn struct {
	LogicalTurnID string `json:"logicalTurnId"`
	Phase         string `json:"phase"`
}

const (
	ChatAgentTurnWaiting    = "waiting-agents"
	ChatAgentTurnContinuing = "continuation-running"
)

// AgentTurnState reads the logical Turn the Chat keeps open for its Agents.
func (t ChatThread) AgentTurnState() (ChatAgentTurn, bool) {
	var turn ChatAgentTurn
	if len(t.AgentTurn) == 0 || json.Unmarshal(t.AgentTurn, &turn) != nil || turn.LogicalTurnID == "" {
		return ChatAgentTurn{}, false
	}
	return turn, true
}

const (
	// ChatSystemMessageOpen begins every message that FormatChatSystemMessage wrote.
	ChatSystemMessageOpen  = "<hearth-system>\n"
	chatSystemMessageClose = "\n</hearth-system>"
)

// FormatChatSystemMessage wraps Runtime-authored context so a Provider
// transcript cannot present it as something the user wrote.
func FormatChatSystemMessage(payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return ChatSystemMessageOpen + string(raw) + chatSystemMessageClose, nil
}

// ReadChatSystemMessage decodes the payload of a message FormatChatSystemMessage
// wrote.
func ReadChatSystemMessage(content string, payload any) error {
	body := strings.TrimSuffix(strings.TrimPrefix(content, ChatSystemMessageOpen), chatSystemMessageClose)
	return json.Unmarshal([]byte(body), payload)
}

// IsChatSystemMessage recognizes Runtime-authored input, including input
// replayed from a Provider transcript.
func IsChatSystemMessage(content string) bool {
	return strings.HasPrefix(content, ChatSystemMessageOpen) && strings.HasSuffix(content, chatSystemMessageClose)
}

// ChatSystemMessagePayload is the SQL expression for the JSON inside a system
// message whose content is the expression given.
func ChatSystemMessagePayload(content string) string {
	return "replace(replace(" + content + ",'" + ChatSystemMessageOpen + "',''),'" + chatSystemMessageClose + "','')"
}

// CommandResultKind marks the system message that holds a CommandResult.
const CommandResultKind = "command-result"

// CommandResult is what an agent reads of a command the person ran from its
// reply.
type CommandResult struct {
	Kind          string `json:"kind"`
	Note          string `json:"note"`
	Command       string `json:"command"`
	ExitCode      int    `json:"exitCode"`
	Output        string `json:"output"`
	SecretsMasked bool   `json:"secretsMasked,omitempty"`
}

// ReadCommandResult reads the result a system message hands to an agent.
func ReadCommandResult(content string) (CommandResult, bool) {
	var result CommandResult
	if !IsChatSystemMessage(content) {
		return result, false
	}
	return result, ReadChatSystemMessage(content, &result) == nil && result.Kind == CommandResultKind
}

// AgentUserMessages is the document entry with which Hearth adds the user's own words
// to a message that one agent writes to another. It is there even without any, as it
// tells such a message from one the user wrote.
type AgentUserMessages struct {
	// ThreadID is the Chat the user wrote them in.
	ThreadID string `json:"threadId,omitempty"`
	// Items are in the order the user wrote them.
	Items []AgentUserMessage `json:"items"`
	// Omitted counts the earlier ones that did not fit.
	Omitted int `json:"omitted,omitempty"`
}

// AgentUserMessage is something the user wrote in the main chat.
type AgentUserMessage struct {
	// ID is that of the message, or of the question the user answered.
	ID string `json:"id"`
	// Question is what the text answers, empty for a message.
	Question string `json:"question,omitempty"`
	Text     string `json:"text"`
	// Attachments names the images and files of the message, also those that the
	// agent does not get.
	Attachments []string `json:"attachments,omitempty"`
}
