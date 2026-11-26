package contracts

import (
	"encoding/json"
	"errors"
)

// NativeTerminalScrollbackBytes is the shared budget for the PTY and its view.
const NativeTerminalScrollbackBytes = 16 << 20

// NativeTerminalRequest identifies a persisted terminal pane. Launch settings
// are resolved by the Runtime from its Worktree and pane configuration.
type NativeTerminalRequest struct {
	ConnectionProfileID string `json:"connectionProfileId,omitempty"`
	WorktreeID          string `json:"worktreeId"`
	TabID               string `json:"tabId"`
	// ThreadID names the Chat whose Terminals nativeTerminal.inspectChat reads.
	ThreadID                string                    `json:"threadId,omitempty"`
	PaneID                  string                    `json:"paneId,omitempty"`
	StreamID                string                    `json:"streamId,omitempty"`
	Data                    []byte                    `json:"data,omitempty"`
	Link                    string                    `json:"link,omitempty"`
	FileTabID               string                    `json:"fileTabId,omitempty"`
	ExpectedPath            string                    `json:"expectedPath,omitempty"`
	Signal                  string                    `json:"signal,omitempty"`
	Cols                    int                       `json:"cols,omitempty"`
	Rows                    int                       `json:"rows,omitempty"`
	CellWidth               int                       `json:"cellWidth,omitempty"`
	CellHeight              int                       `json:"cellHeight,omitempty"`
	ConfirmedRunningProcess bool                      `json:"confirmedRunningProcess,omitempty"`
	Colors                  *NativeTerminalColors     `json:"colors,omitempty"`
	Targets                 []NativeTerminalTarget    `json:"targets,omitempty"`
	Annotation              *NativeTerminalAnnotation `json:"annotation,omitempty"`
}

// NativeTerminalAnnotation is the prompt and ordered PNGs staged for a ready agent.
type NativeTerminalAnnotation struct {
	Prompt      string   `json:"prompt"`
	Screenshots [][]byte `json:"screenshots"`
}

// NativeTerminalTarget identifies one local Terminal tab in a bulk operation.
type NativeTerminalTarget struct {
	WorktreeID string `json:"worktreeId"`
	TabID      string `json:"tabId"`
	Title      string `json:"title,omitempty"`
}

// NativeTerminalBusyTab is a Chat's Terminal with processes still running,
// which end if the Chat's view is deleted.
type NativeTerminalBusyTab struct {
	NativeTerminalTarget
	Processes []NativeTerminalCloseProcess `json:"processes"`
}

// NativeTerminalTermination reports the result for one confirmed target.
type NativeTerminalTermination struct {
	NativeTerminalTarget
	Error string `json:"error,omitempty"`
}

// NativeTerminalBatchResult lists the committed tab retirements and the live
// sessions that have exited. Remaining tabs are eligible for a later retry.
type NativeTerminalBatchResult struct {
	ClosedTabs         []NativeTerminalTarget `json:"closedTabs"`
	ExitedSessions     int                    `json:"exitedSessions"`
	RemainingTabs      int                    `json:"remainingTabs"`
	PersistencePending bool                   `json:"persistencePending,omitempty"`
}

// NativeTerminalLink is a checked local target for a user-activated link.
type NativeTerminalLink struct {
	Kind         string `json:"kind"`
	URL          string `json:"url,omitempty"`
	Path         string `json:"path,omitempty"`
	WorktreeID   string `json:"worktreeId,omitempty"`
	RelativePath string `json:"relativePath,omitempty"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
}

// NativeTerminalColors sets the defaults used by the PTY emulator when a
// running program queries the terminal's colors.
type NativeTerminalColors struct {
	Background [3]uint8     `json:"background"`
	Foreground [3]uint8     `json:"foreground"`
	Cursor     [3]uint8     `json:"cursor"`
	Palette    [16][3]uint8 `json:"palette"`
}

// NativeTerminalCloseResult lists the panes that need confirmation. An empty
// result means the Runtime has already closed and retired the tab.
type NativeTerminalCloseResult struct {
	Processes []NativeTerminalCloseProcess `json:"processes,omitempty"`
}

type NativeTerminalCloseProcess struct {
	ProcessName string `json:"processName,omitempty"`
	Cwd         string `json:"cwd"`
}

// NativeTerminalFrame is one ordered mirror update, with the grid size that
// must be applied before feeding its VT bytes.
type NativeTerminalFrame struct {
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
}

// SSH shells expose only the operations owned by the remote terminal.
func IsRemoteTerminalMethod(method string) bool {
	switch method {
	case "nativeTerminal.reattach", "nativeTerminal.attach", "nativeTerminal.close", "nativeTerminal.input", "nativeTerminal.frame", "nativeTerminal.resize", "nativeTerminal.theme", "nativeTerminal.clear", "nativeTerminal.signal":
		return true
	}
	return false
}

func parseRemoteTerminalInput(method string, raw []byte) (NativeTerminalRequest, error) {
	var in NativeTerminalRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return in, err
	}
	if in.WorktreeID == "" || in.TabID == "" || len(in.TabID) > 128 || len(in.PaneID) > 128 || len(in.StreamID) > 64 || (method != "nativeTerminal.close" && (in.PaneID == "" || in.StreamID == "")) || len(in.Data) > 64<<10 {
		return in, errors.New("invalid remote Terminal request")
	}
	return in, nil
}
