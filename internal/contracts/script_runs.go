package contracts

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ScriptRun is a Project command running, or last run, in one Worktree. A
// Worktree runs each command at most once at a time, and every Chat's view of
// that Worktree shows the same run.
type ScriptRun struct {
	WorktreeID string `json:"worktreeId"`
	ScriptID   string `json:"scriptId"`
	Name       string `json:"name"`
	// State is starting, running, stopping or exited.
	State    string `json:"state"`
	ExitCode *int   `json:"exitCode,omitempty"`
	// Stopped marks a run the person stopped, whose exit code is no failure.
	Stopped   bool    `json:"stopped,omitempty"`
	TabID     string  `json:"tabId"`
	StartedAt string  `json:"startedAt"`
	EndedAt   *string `json:"endedAt,omitempty"`
}

// ScriptRunTabID names the shared Terminal that shows a command's output in a
// Worktree. It is the same in every view, so they all show one process.
func ScriptRunTabID(scriptID string) string { return "script:" + scriptID }

// ScriptRunScriptID names the command whose output a Tab shows, when it is a
// command's output Terminal.
func ScriptRunScriptID(tabID string) (string, bool) {
	id, ok := strings.CutPrefix(tabID, "script:")
	return id, ok && id != ""
}

// ScriptRunPaneID is the single pane of a command's output Terminal.
const ScriptRunPaneID = "command"

// IsScriptRunTab reports a Terminal Tab that shows a command's output.
func IsScriptRunTab(tabID string) bool { return strings.HasPrefix(tabID, "script:") }

// ScriptRunInput names a command in a Worktree.
type ScriptRunInput struct {
	WorktreeID string `json:"worktreeId"`
	ScriptID   string `json:"scriptId"`
}

func ParseScriptRunInput(data []byte) (ScriptRunInput, error) {
	o := readSchemaObject(data)
	input := ScriptRunInput{WorktreeID: o.text("worktreeId", 1, -1), ScriptID: o.text("scriptId", 1, -1)}
	return input, o.err
}

func parseScriptRun(data []byte) (*ScriptRun, error) {
	var run ScriptRun
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, err
	}
	if run.WorktreeID == "" || run.ScriptID == "" || run.TabID != ScriptRunTabID(run.ScriptID) ||
		!strings.Contains("|starting|running|stopping|exited|", "|"+run.State+"|") {
		return nil, fmt.Errorf("invalid command run")
	}
	return &run, nil
}
