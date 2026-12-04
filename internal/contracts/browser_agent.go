package contracts

import (
	"context"
	"encoding/json"
)

// BrowserAgentRequest carries Hearth's resolved caller identity over its private host channel.
type BrowserAgentRequest struct {
	Owner, WorktreeID, ViewID string
	// SelectedTabID identifies the local Chat view's selected Browser tab.
	SelectedTabID string
	Tool          string
	RemoteNetwork bool
	ConnectionID  string
	RemoteForward *SSHForwardInput
	Arguments     json.RawMessage
}

type BrowserAgentResult struct {
	Text  string `json:"text,omitempty"`
	Image []byte `json:"image,omitempty"`
	Error string `json:"error,omitempty"`
}

type BrowserAgentHost func(context.Context, BrowserAgentRequest) BrowserAgentResult

type BrowserAgentTabInput struct {
	WorktreeID, ViewID, TabID string
	Create, Select            bool
	Metadata                  *BrowserAgentTabMetadata
}

// BrowserAgentTabMetadata persists page state in the View that owns the tab.
type BrowserAgentTabMetadata struct {
	URL, Title string
	FaviconURL *string
	Zoom       *float64
	Viewport   *BrowserViewport
}
