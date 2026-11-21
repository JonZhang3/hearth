package contracts

// ChatAgent identifies a child within its parent conversation. Provider children
// have no writable Hearth thread, even when the native ID resembles a thread ID.
type ChatAgent struct {
	ID                 string  `json:"id"`
	Kind               string  `json:"kind"`
	WorkspaceID        string  `json:"workspaceId"`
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
	WorkspaceID    string    `json:"workspaceId"`
	ThreadID       string    `json:"threadId"`
	AgentID        string    `json:"agentId"`
	SubscriptionID string    `json:"subscriptionId"`
	BaseSequence   int64     `json:"baseSequence"`
	Sequence       int64     `json:"sequence"`
	Agent          ChatAgent `json:"agent"`
	Invalidate     bool      `json:"invalidate"`
}
