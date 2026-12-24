package contracts

import (
	"encoding/json"
	"errors"
)

// TerminalScrollbackBytes is the shared budget for the PTY and its view.
const TerminalScrollbackBytes = 16 << 20

// TerminalRequest identifies a persisted terminal pane. Launch settings
// are resolved by the Runtime from its Worktree and pane configuration.
type TerminalRequest struct {
	ConnectionProfileID     string              `json:"connectionProfileId,omitempty"`
	WorktreeID              string              `json:"worktreeId"`
	TabID                   string              `json:"tabId"`
	PaneID                  string              `json:"paneId,omitempty"`
	StreamID                string              `json:"streamId,omitempty"`
	Data                    []byte              `json:"data,omitempty"`
	Link                    string              `json:"link,omitempty"`
	FileTabID               string              `json:"fileTabId,omitempty"`
	FileOffset              int64               `json:"fileOffset,omitempty"`
	FileLength              int                 `json:"fileLength,omitempty"`
	FileBaseline            *FileDiskBaseline   `json:"fileBaseline,omitempty"`
	ExpectedPath            string              `json:"expectedPath,omitempty"`
	Signal                  string              `json:"signal,omitempty"`
	Cols                    int                 `json:"cols,omitempty"`
	Rows                    int                 `json:"rows,omitempty"`
	CellWidth               int                 `json:"cellWidth,omitempty"`
	CellHeight              int                 `json:"cellHeight,omitempty"`
	ConfirmedRunningProcess bool                `json:"confirmedRunningProcess,omitempty"`
	Colors                  *TerminalColors     `json:"colors,omitempty"`
	Targets                 []TerminalTarget    `json:"targets,omitempty"`
	Annotation              *TerminalAnnotation `json:"annotation,omitempty"`
	// ProviderAccountID is the account an agent Terminal continues on; nil
	// is the Provider's own sign-in.
	ProviderAccountID *string `json:"providerAccountId,omitempty"`
	// ProviderInstanceID is the agent an SSH host starts in a new pane. The
	// desktop Runtime sets it from the saved Tab, which the host never sees.
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
}

// TerminalAnnotation is Browser feedback pasted, but not submitted, into a
// ready agent. Images hold the screenshots the contexts name by ImageID.
type TerminalAnnotation struct {
	Contexts []ChatFileContext         `json:"contexts"`
	Images   []TerminalAnnotationImage `json:"images,omitempty"`
}

type TerminalAnnotationImage struct {
	ID   string `json:"id"`
	Data []byte `json:"data"`
}

// TerminalTarget identifies one local Terminal tab in a bulk operation.
type TerminalTarget struct {
	WorktreeID string `json:"worktreeId"`
	TabID      string `json:"tabId"`
	Title      string `json:"title,omitempty"`
}

// TerminalBusyTab is a Chat's Terminal with processes still running,
// which end if the Chat's view is deleted.
type TerminalBusyTab struct {
	TerminalTarget
	// ConnectionProfileID names the SSH host it runs on, whose processes are
	// not read.
	ConnectionProfileID string                 `json:"connectionProfileId,omitempty"`
	Processes           []TerminalCloseProcess `json:"processes"`
}

// TerminalTermination reports the result for one confirmed target.
type TerminalTermination struct {
	TerminalTarget
	Error string `json:"error,omitempty"`
}

// TerminalBatchResult lists the committed tab retirements and the live
// sessions that have exited. Remaining tabs are eligible for a later retry.
type TerminalBatchResult struct {
	ClosedTabs         []TerminalTarget `json:"closedTabs"`
	ExitedSessions     int              `json:"exitedSessions"`
	RemainingTabs      int              `json:"remainingTabs"`
	PersistencePending bool             `json:"persistencePending,omitempty"`
}

// TerminalLink is a checked local target for a user-activated link.
type TerminalLink struct {
	Kind         string `json:"kind"`
	URL          string `json:"url,omitempty"`
	Path         string `json:"path,omitempty"`
	WorktreeID   string `json:"worktreeId,omitempty"`
	RelativePath string `json:"relativePath,omitempty"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
}

// TerminalColors sets the defaults used by the PTY emulator when a
// running program queries the terminal's colors.
type TerminalColors struct {
	Background [3]uint8     `json:"background"`
	Foreground [3]uint8     `json:"foreground"`
	Cursor     [3]uint8     `json:"cursor"`
	Palette    [16][3]uint8 `json:"palette"`
}

// TerminalCloseResult lists the panes that need confirmation. An empty
// result means the Runtime has already closed and retired the tab.
type TerminalCloseResult struct {
	Processes []TerminalCloseProcess `json:"processes,omitempty"`
}

type TerminalCloseProcess struct {
	ProcessName string `json:"processName,omitempty"`
	Cwd         string `json:"cwd"`
}

// TerminalFrame is one ordered mirror update, with the grid size that
// must be applied before feeding its VT bytes.
type TerminalFrame struct {
	Data            []byte `json:"data"`
	Cols            int    `json:"cols"`
	Rows            int    `json:"rows"`
	CellWidth       int    `json:"cellWidth"`
	CellHeight      int    `json:"cellHeight"`
	Exited          bool   `json:"exited"`
	ExitCode        int    `json:"exitCode"`
	AgentKind       string `json:"agentKind,omitempty"`
	AgentActivity   string `json:"agentActivity,omitempty"`
	AgentTitle      string `json:"agentTitle,omitempty"`
	ReturnedToShell bool   `json:"returnedToShell,omitempty"`
	// AgentInstance is the Provider instance the pane's agent runs, and
	// AgentAccount the account it signed in as; nil is the Provider's own
	// sign-in.
	AgentInstance string  `json:"agentInstance,omitempty"`
	AgentAccount  *string `json:"agentAccount,omitempty"`
}

// SSH shells expose only the operations owned by the remote terminal.
func IsRemoteTerminalMethod(method string) bool {
	switch method {
	case "terminal.reattach", "terminal.attach", "terminal.close", "terminal.input", "terminal.frame", "terminal.resize", "terminal.theme", "terminal.clear", "terminal.signal", "terminal.link", "terminal.link.check":
		return true
	}
	return false
}

func parseRemoteTerminalInput(method string, raw []byte) (TerminalRequest, error) {
	var in TerminalRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, err
	}
	if in.WorktreeID == "" || in.TabID == "" || len(in.TabID) > 128 || len(in.PaneID) > 128 || len(in.StreamID) > 64 || (method != "terminal.close" && (in.PaneID == "" || in.StreamID == "")) || len(in.Data) > 64<<10 {
		return in, errors.New("invalid remote Terminal request")
	}
	return in, nil
}

// TerminalAgentBusy reports an activity that restarting the agent would cut.
func TerminalAgentBusy(activity string) bool {
	return activity == "working" || activity == "waiting-input" || activity == "waiting-permission"
}
