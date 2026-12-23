package contracts

import (
	"bytes"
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

// ScriptNotRunningCode is why a command's output Terminal has nothing to show:
// the command has not run since its Runtime started.
const ScriptNotRunningCode = "SCRIPT_NOT_RUNNING"

// ScriptAvailability says whether a Project command can start in one
// Worktree, as starting it would decide.
type ScriptAvailability struct {
	ScriptID string `json:"scriptId"`
	// DirectoryMissing marks a working directory the Worktree does not have.
	DirectoryMissing bool `json:"directoryMissing,omitempty"`
}

// ScriptDirectoryInput names a working directory, relative to a Worktree,
// that a command may start in.
type ScriptDirectoryInput struct {
	WorktreeID string `json:"worktreeId"`
	Directory  string `json:"directory"`
}

// ScriptDirectoryResult says whether a command could not start in the
// directory. It is false when the Worktree cannot answer.
type ScriptDirectoryResult struct {
	Missing bool `json:"missing"`
}

// ListeningPort is a TCP port a command or other Worktree process listens on.
type ListeningPort struct {
	Port int `json:"port"`
	// Host reaches the port from this computer: localhost, or the one
	// address it listens on.
	Host string `json:"host"`
	// URL is set once the port is known to serve a web page.
	URL string `json:"url,omitempty"`
}

// ScriptRunPorts lists the ports one running command listens on, by port.
type ScriptRunPorts struct {
	ScriptID string          `json:"scriptId"`
	Ports    []ListeningPort `json:"ports"`
}

// ScriptRunInput names a command in a Worktree.
type ScriptRunInput struct {
	WorktreeID string `json:"worktreeId"`
	ScriptID   string `json:"scriptId"`
}

// ScriptHostRunInput starts a command on the SSH host that owns the Worktree,
// which does not hold the Project's commands.
type ScriptHostRunInput struct {
	ScriptRunInput
	Name             string `json:"name"`
	Command          string `json:"command"`
	WorkingDirectory string `json:"workingDirectory"`
}

// ScriptHostAvailabilityInput asks a host which commands' working directories
// its Worktree has.
type ScriptHostAvailabilityInput struct {
	WorktreeID string                `json:"worktreeId"`
	Scripts    []ScriptHostDirectory `json:"scripts"`
}
type ScriptHostDirectory struct {
	ScriptID  string `json:"scriptId"`
	Directory string `json:"directory"`
}

// IsRemoteScriptMethod names what a host does for the commands and pages of
// its Worktrees.
func IsRemoteScriptMethod(method string) bool {
	switch method {
	case "script.run.start", "script.run.stop", "script.run.stopAll", "script.run.list", "script.run.ports", "script.availability", "script.directory.check", "worktree.webServers":
		return true
	}
	return false
}

func parseRemoteScriptRequest(method string, data []byte) (json.RawMessage, error) {
	var value any
	var err error
	switch method {
	case "script.run.start":
		o := readSchemaObject(data)
		input := ScriptHostRunInput{ScriptRunInput: ScriptRunInput{WorktreeID: o.text("worktreeId", 1, -1), ScriptID: o.text("scriptId", 1, -1)}, Name: o.text("name", 1, -1), Command: o.text("command", 1, -1)}
		directory, invalid := NormalizeScriptWorkingDirectory(o.text("workingDirectory", 0, 1024))
		o.accept("workingDirectory", invalid)
		input.WorkingDirectory = directory
		value, err = input, o.err
	case "script.run.stop":
		value, err = ParseScriptRunInput(data)
	case "script.availability":
		var input ScriptHostAvailabilityInput
		if err = json.Unmarshal(data, &input); err == nil {
			for i := range input.Scripts {
				if input.Scripts[i].Directory, err = NormalizeScriptWorkingDirectory(input.Scripts[i].Directory); err != nil {
					break
				}
			}
		}
		value = input
	case "script.directory.check":
		var input ScriptDirectoryInput
		err = json.Unmarshal(data, &input)
		value = input
	default:
		var id string
		id, err = ParseChatViewGetInput(data)
		value = map[string]string{"worktreeId": id}
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func parseRemoteScriptResult(method string, data []byte) (any, error) {
	switch method {
	case "script.run.start":
		return parseScriptRun(data)
	case "script.run.stop":
		// Nothing had run.
		if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return nil, nil
		}
		return parseScriptRun(data)
	case "script.run.stopAll":
		return nil, nil
	case "script.run.list":
		var raw []json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, err
		}
		runs := make([]ScriptRun, 0, len(raw))
		for _, entry := range raw {
			run, err := parseScriptRun(entry)
			if err != nil {
				return nil, err
			}
			runs = append(runs, *run)
		}
		return runs, nil
	case "script.run.ports":
		result := []ScriptRunPorts{}
		err := json.Unmarshal(data, &result)
		return result, err
	case "script.availability":
		result := []ScriptAvailability{}
		err := json.Unmarshal(data, &result)
		return result, err
	case "script.directory.check":
		var result ScriptDirectoryResult
		err := json.Unmarshal(data, &result)
		return result, err
	case "worktree.webServers":
		result := WorktreeWebServers{Servers: []WorktreeWebServer{}}
		err := json.Unmarshal(data, &result)
		return result, err
	}
	return nil, fmt.Errorf("unsupported command operation %s", method)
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
