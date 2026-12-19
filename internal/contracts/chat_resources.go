package contracts

// ChatResourcesRequest names a Chat by its Thread, or an agent Terminal
// session by its Terminal Tab.
type ChatResourcesRequest struct {
	WorktreeID string `json:"worktreeId"`
	ThreadID   string `json:"threadId,omitempty"`
	TabID      string `json:"tabId,omitempty"`
	// Versions includes the other versions of the Chat, as archiving or
	// removing it does.
	Versions bool `json:"versions,omitempty"`
	// Archive also refuses what archiving the Chat refuses.
	Archive bool `json:"archive,omitempty"`
	// ServiceIDs names the services to stop.
	ServiceIDs []string `json:"serviceIds,omitempty"`
	// DiscardDrafts closes the Chat even when only its view shows a file with
	// unsaved changes.
	DiscardDrafts bool `json:"discardDrafts,omitempty"`
}

// ChatService is a background task of a Chat: a process that listens on ports,
// or a long-running command its agent started that listens on none.
type ChatService struct {
	// ID names the process for as long as it lives; a reused PID differs.
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Ports []ListeningPort `json:"ports"`
	// Unattributed marks a service of the Worktree whose Chat is unknown.
	// Closing a Chat leaves it running.
	Unattributed bool `json:"unattributed,omitempty"`
	// StartedAt is when a command without ports started, in Unix milliseconds.
	StartedAt int64 `json:"startedAt,omitempty"`
}

// ChatEnding is what goes away with a Chat's view.
type ChatEnding struct {
	// TabIDs lists the Tabs no other view shows.
	TabIDs     []string          `json:"tabIds"`
	DirtyFiles []*FileTab        `json:"dirtyFiles"`
	Terminals  []TerminalBusyTab `json:"terminals"`
	Services   []ChatService     `json:"services"`
}
