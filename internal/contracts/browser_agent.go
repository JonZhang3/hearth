package contracts

import (
	"context"
	"encoding/json"
)

// HearthBrowserMCPServer names the dedicated browser tool integration.
const HearthBrowserMCPServer = "hearth_browser"

// BrowserAgentRequest carries Hearth's resolved caller identity over its private host channel.
type BrowserAgentRequest struct {
	Owner, WorktreeID, ViewID string
	// ProfileScopeID is resolved by Runtime for a local Chat's browser storage.
	ProfileScopeID string
	// SelectedTabID identifies the local Chat view's selected Browser tab.
	SelectedTabID string
	LocalChat     bool
	Tabs          []BrowserAgentTab
	Tool          string
	// TurnID names the Chat turn that issued the call, or is empty for a
	// Terminal Agent.
	TurnID string
	// RemoteNetwork marks an Agent on the Worktree's SSH host. It may not
	// reach files on this computer through a page.
	RemoteNetwork bool
	ConnectionID  string
	Arguments     json.RawMessage
}

// BrowserAgentTab is the metadata visible to an Agent for one Browser tab.
type BrowserAgentTab struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Selected bool   `json:"selected"`
}

type BrowserAgentResult struct {
	Text  string `json:"text,omitempty"`
	Image []byte `json:"image,omitempty"`
	Error string `json:"error,omitempty"`
}

type BrowserAgentHost func(context.Context, BrowserAgentRequest) BrowserAgentResult

type BrowserAgentTabInput struct {
	WorktreeID, ViewID, TabID string
	// Create adds the tab to its view and shows it there. Reveal opens the
	// view's hidden right Sidebar on the tab. Close removes the tab from the
	// view that owns it.
	Create, LocalChat, Reveal, Close bool
	Metadata                         *BrowserAgentTabMetadata
}

// BrowserAgentTabMetadata persists page state in the View that owns the tab.
type BrowserAgentTabMetadata struct {
	URL, Title string
	FaviconURL *string
	Zoom       *float64
	Viewport   *BrowserViewport
}
