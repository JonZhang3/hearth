package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// pi-subagents returns an async directory before it knows the child journal.
// The status file is replaced atomically and can outlive the parent CLI.
type piAsyncRun struct {
	id, directory string
	grouped       bool
	last          [sha256.Size]byte
}

func piAgentStatus(value string) string {
	switch value {
	case "complete":
		return "completed"
	case "partial", "rejected":
		return "failed"
	case "paused":
		return "interrupted"
	case "cancelled", "aborted":
		return "canceled"
	}
	return agentStatus(value)
}

func piTerminalStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "canceled" || status == "interrupted"
}

func (p *chatProviderTurn) piRunResult(call, mode string, details map[string]any, aliases map[string]string) error {
	id := chatProviderString(details, "runId", "asyncId")
	owner := call
	if id != "" {
		if known := aliases[id]; known != "" {
			owner = known
		} else {
			aliases[id] = owner
		}
	}
	grouped := mode == "parallel" || mode == "chain"
	dir := chatProviderString(details, "asyncDir")
	if id != "" && filepath.IsAbs(dir) {
		if p.piFiles.runs == nil {
			p.piFiles.runs = make(map[string]*piAsyncRun)
		}
		if p.piFiles.directories == nil {
			p.piFiles.directories = make(map[string]string)
		}
		p.piFiles.directories[dir] = owner
		if p.piFiles.runs[owner] == nil {
			p.piFiles.runs[owner] = &piAsyncRun{id: id, directory: dir, grouped: grouped}
		}
		if !p.execution.providerAgents[owner] {
			if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, announce: true}); err != nil {
				return err
			}
		}
	}
	if rows, ok := details["results"].([]any); ok {
		if err := p.piRunSteps(owner, grouped, rows, "", false); err != nil {
			return err
		}
	}
	completions, _ := details["completions"].([]any)
	for _, v := range completions {
		row, _ := v.(map[string]any)
		known := aliases[chatProviderString(row, "runId")]
		if known == "" {
			continue
		}
		rows, _ := row["results"].([]any)
		run := p.piFiles.runs[known]
		if err := p.piRunSteps(known, run != nil && run.grouped, rows, "", false); err != nil {
			return err
		}
	}
	return nil
}

func (p *chatProviderTurn) piRunSteps(owner string, grouped bool, rows []any, runStatus string, polled bool) error {
	grouped = grouped || len(rows) > 1
	if grouped && !p.execution.providerAgents[owner] {
		if polled {
			return nil
		}
		if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, announce: true}); err != nil {
			return err
		}
	}
	for i, v := range rows {
		row, _ := v.(map[string]any)
		title := chatProviderString(row, "agent")
		if title == "" {
			continue
		}
		u := providerAgentUpdate{id: owner, title: title, description: chatProviderString(row, "task"), announce: true, transcript: polled, progress: chatProviderString(row, "finalOutput"), status: piAgentStatus(chatProviderString(row, "status"))}
		if grouped {
			if n, ok := row["index"].(float64); ok {
				i = int(n)
			}
			u.id = fmt.Sprintf("%s:%d", owner, i)
			u.parent = owner
		}
		if u.status == "" || !grouped && !piTerminalStatus(u.status) {
			if code, ok := row["exitCode"].(float64); ok {
				u.status = "completed"
				if code != 0 {
					u.status = "failed"
				}
			} else if success, ok := row["success"].(bool); ok {
				u.status = "completed"
				if !success {
					u.status = "failed"
				}
			}
		}
		// A group and its steps have independent lifecycles. A queued step
		// can coexist with a failed sibling while the group is still running.
		if runStatus != "" && (u.status == "" || !grouped && (runStatus != "completed" || !piTerminalStatus(u.status))) {
			u.status = runStatus
		}
		if u.progress != "" {
			u.body = u.progress
			u.messageID = u.id + ":result"
		}
		if err := p.service.projectAgent(p.execution, "pi", u); err != nil {
			return err
		}
		p.piFiles.bind(u.id, "", chatProviderString(row, "sessionFile"))
	}
	return nil
}

func (p *chatProviderTurn) pollPiRun(owner string, run *piAsyncRun) bool {
	path := filepath.Join(run.directory, "status.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false
	}
	f, err := os.OpenFile(path, fileReadFlags(), 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return false
	}
	digest := sha256.Sum256(data)
	if run.last == digest {
		return false
	}
	var status struct {
		RunID, ToolCallID, SessionID, Cwd, State string
		Steps                                    []any
	}
	if json.Unmarshal(data, &status) != nil || status.RunID != run.id ||
		status.ToolCallID != "" && status.ToolCallID != owner ||
		status.SessionID != "" && !sameHistoryPath(status.SessionID, p.piFiles.parentSession) ||
		status.Cwd != "" && !sameHistoryPath(status.Cwd, p.workspace) {
		return false
	}
	state := piAgentStatus(status.State)
	if state == "" {
		state = "running"
	}
	if err := p.piRunSteps(owner, run.grouped, status.Steps, state, true); err != nil {
		return true
	}
	if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, status: state, transcript: true}); err != nil {
		return true
	}
	run.last = digest
	return piTerminalStatus(state)
}

func (p *chatProviderTurn) piRunNotification(message map[string]any, aliases map[string]string) error {
	body := historyText(message["content"])
	// The plural headline always says "completed", even for mixed outcomes.
	// Match structured receipts to runs announced in this turn.
	if runs, ok := chatProviderObject(message, "details")["runs"].([]any); ok {
		for _, value := range runs {
			row, _ := value.(map[string]any)
			id, dir := chatProviderString(row, "runId"), chatProviderString(row, "asyncDir")
			owner := aliases[id]
			if id == "" {
				owner = p.piFiles.directories[dir]
			}
			if owner == "" || dir != "" && p.piFiles.directories[dir] != owner {
				continue
			}
			state := piAgentStatus(chatProviderString(row, "status"))
			if !piTerminalStatus(state) {
				continue
			}
			var progress string
			if len(runs) == 1 {
				progress = body
			}
			if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, status: state, progress: progress}); err != nil {
				return err
			}
			if run := p.piFiles.runs[owner]; run != nil && !run.grouped && row["sessionLabel"] == "Session file" {
				p.piFiles.bind(owner, "", chatProviderString(row, "sessionValue"))
			}
		}
		return nil
	}
	lines := strings.Split(body, "\n")
	var state, owner string
	for _, prefix := range []string{"Background task ", "Detached foreground task "} {
		if rest, ok := strings.CutPrefix(lines[0], prefix); ok {
			word, _, _ := strings.Cut(rest, " ")
			state = piAgentStatus(strings.TrimRight(word, ":."))
		}
	}
	if !piTerminalStatus(state) {
		return nil
	}
	for _, line := range lines {
		if dir, ok := strings.CutPrefix(line, "Retention-managed async directory: "); ok {
			owner = p.piFiles.directories[dir]
			if owner != "" {
				if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, status: state, progress: body}); err != nil {
					return err
				}
			}
		} else if path, ok := strings.CutPrefix(line, "Session file: "); ok && owner != "" {
			if run := p.piFiles.runs[owner]; run == nil || run.grouped {
				continue
			}
			p.piFiles.bind(owner, "", path)
		}
	}
	return nil
}
