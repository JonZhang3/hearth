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
	Title              string  `json:"title"`
	Description        string  `json:"description,omitempty"`
	Progress           string  `json:"progress,omitempty"`
	Subtitle           string  `json:"subtitle,omitempty"`
	Status             string  `json:"status"`
	DetailMode         string  `json:"detailMode"`
	CreatedAt          string  `json:"createdAt"`
	UpdatedAt          string  `json:"updatedAt"`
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
	chatSystemMessageOpen  = "<hearth-system>\n"
	chatSystemMessageClose = "\n</hearth-system>"
)

// FormatChatSystemMessage wraps Runtime-authored context so a Provider
// transcript cannot present it as something the user wrote.
func FormatChatSystemMessage(payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return chatSystemMessageOpen + string(raw) + chatSystemMessageClose, nil
}

// IsChatSystemMessage recognizes Runtime-authored input, including input
// replayed from a Provider transcript.
func IsChatSystemMessage(content string) bool {
	return strings.HasPrefix(content, chatSystemMessageOpen) && strings.HasSuffix(content, chatSystemMessageClose)
}
