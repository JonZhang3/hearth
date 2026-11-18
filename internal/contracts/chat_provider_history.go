package contracts

// ProviderHistorySession is metadata for a Provider session in a Workspace.
type ProviderHistorySession struct {
	SessionKey         string  `json:"sessionKey"`
	ProviderInstanceID string  `json:"providerInstanceId"`
	ProviderAccountID  *string `json:"providerAccountId"`
	ProviderKind       string  `json:"providerKind"`
	ProviderName       string  `json:"providerName"`
	Title              string  `json:"title"`
	CreatedAt          string  `json:"createdAt"`
	UpdatedAt          string  `json:"updatedAt"`
	MessageCount       *int    `json:"messageCount,omitempty"`
	ModelID            string  `json:"modelId,omitempty"`
	ImportedThreadID   string  `json:"importedThreadId,omitempty"`
}

type ProviderHistoryFailure struct {
	ProviderInstanceID string `json:"providerInstanceId"`
	ProviderName       string `json:"providerName"`
	Message            string `json:"message"`
}

type ProviderHistoryList struct {
	Sessions []ProviderHistorySession `json:"sessions"`
	Failures []ProviderHistoryFailure `json:"failures"`
}

type ProviderHistoryRequest struct {
	WorkspaceID        string `json:"workspaceId"`
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
	SessionKey         string `json:"sessionKey,omitempty"`
	TabID              string `json:"tabId,omitempty"`
	TargetGroupID      string `json:"targetGroupId,omitempty"`
}

type ProviderHistoryPreviewMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
}

type ProviderHistoryPreview struct {
	FirstPrompt    *ProviderHistoryPreviewMessage  `json:"firstPrompt,omitempty"`
	RecentMessages []ProviderHistoryPreviewMessage `json:"recentMessages"`
	MessageCount   int                             `json:"messageCount"`
	ModelID        string                          `json:"modelId,omitempty"`
}
