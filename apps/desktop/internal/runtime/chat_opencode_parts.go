package runtime

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Decode the same native ToolPart for live updates, recovery and imported messages.
func applyOpenCodeTool(a *c.ChatActivity, part map[string]any) {
	state := chatProviderObject(part, "state")
	meta := chatProviderObject(state, "metadata")
	input := chatProviderObject(state, "input")
	name := chatProviderString(part, "tool")
	a.Title = name
	payload := a.Payload
	tool := a.Tool
	tool.Terminal = a.Status != "running" && a.Status != "pending" && a.Status != "unknown"
	target := chatProviderString(input, "filePath", "path")
	switch name {
	case "read":
		if display := chatProviderObject(meta, "display"); display["type"] == "directory" {
			if path := chatProviderString(display, "path"); path != "" {
				target = path
			}
			tool.Action = "listFiles"
			tool.Actions = []c.ChatCommandAction{{Type: "listFiles", Path: target}}
			payload["itemType"] = "file-list"
		}
	case "webfetch":
		tool.Action = "open-page"
		target = chatProviderString(input, "url")
		payload["webSearch"] = map[string]any{"operation": "openPage", "url": target}
	case "websearch":
		payload["webSearch"] = map[string]any{"operation": "search", "query": input["query"]}
	case "skill":
		tool.Action = "use-skill"
		target = chatProviderString(input, "name", "id")
	case "lsp":
		target = strings.TrimSpace(chatProviderString(input, "operation") + " " + target)
	case "task", "subagent":
		tool.Action = "agent"
		target = chatProviderString(input, "description")
		if id := chatProviderString(meta, "sessionId", "sessionID"); id != "" {
			payload["agentId"] = id
			tool.Results = append(tool.Results, c.ChatToolResult{Kind: "agent", URI: id, Text: id})
		}
	}
	payload["action"] = string(tool.Action)
	if target != "" {
		payload["target"] = target
	}
	output := chatProviderString(state, "output", "error")
	shell := name == "bash" || name == "shell"
	if shell {
		if state["status"] == "running" && output == "" {
			output = chatProviderString(meta, "output")
		}
		if code, ok := meta["exit"].(float64); ok && state["status"] == "completed" {
			payload["exitCode"] = code
			if code != 0 {
				a.Status = "failed"
			}
		}
		if path := chatProviderString(meta, "outputPath"); path != "" && meta["truncated"] == true {
			tool.Results = append(tool.Results, c.ChatToolResult{Kind: "file", URI: path})
		}
	}
	a.Detail = output
	delete(payload, "result")
	if shell {
		payload["aggregatedOutput"] = output
	}
	for _, raw := range historyRows(state["attachments"]) {
		file := accountObject(raw)
		uri := chatProviderString(file, "url")
		mime := chatProviderString(file, "mime")
		label := chatProviderString(file, "filename")
		if label == "" {
			label = filepath.Base(target)
			if label == "." {
				label = mime
			}
		}
		b := c.ChatToolResult{Kind: "text", Text: strings.TrimSpace(label + " " + mime)}
		if c.ChatImageAttachment(mime) && (strings.HasPrefix(uri, "data:image/") || strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "http://")) {
			b.Kind, b.URI, b.Text = "image", uri, label
		} else if strings.HasPrefix(uri, "data:") && !c.ChatImageAttachment(mime) {
			b.Kind, b.URI, b.Text = "file", uri, label
		} else if u, err := url.Parse(uri); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") {
			b.Kind, b.URI = "file", u.Path
			if c.ChatImageAttachment(mime) {
				b.Kind = "image-file"
			}
		} else if strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "http://") {
			b.Kind, b.URI = "link", uri
		}
		tool.Results = append(tool.Results, b)
	}
	if len(tool.Results) > 0 && output != "" {
		kind := c.ChatToolResultKind("text")
		if shell {
			kind = "terminal"
		} else {
			a.Detail = ""
		}
		tool.Results = append([]c.ChatToolResult{{Kind: kind, Text: output}}, tool.Results...)
	}
	if tool.Action != "edit" {
		return
	}
	for _, raw := range historyRows(meta["files"]) {
		f := accountObject(raw)
		path := chatProviderString(f, "movePath", "filePath", "relativePath", "file")
		if path != "" {
			change := c.ChatToolChange{Path: path, Diff: chatProviderString(f, "patch")}
			if chatProviderString(f, "movePath") != "" {
				change.PreviousPath = chatProviderString(f, "filePath")
			}
			tool.Changes = append(tool.Changes, change)
		}
	}
	if len(tool.Changes) == 0 && target != "" {
		diff := chatProviderString(meta, "diff")
		if diff == "" {
			diff = chatProviderString(chatProviderObject(meta, "filediff"), "patch")
		}
		tool.Changes = []c.ChatToolChange{{Path: target, Diff: diff}}
	}
}

func openCodeEditedParts(part map[string]any) []c.SourceControlDiff {
	var files []c.SourceControlDiff
	if part["type"] == "patch" {
		for _, v := range historyRows(part["files"]) {
			if path, ok := v.(string); ok {
				files = append(files, c.SourceControlDiff{Path: path})
			}
		}
		return files
	}
	state := chatProviderObject(part, "state")
	if state["status"] != "completed" {
		return nil
	}
	switch part["tool"] {
	case "edit", "write":
		if path := chatProviderString(chatProviderObject(state, "input"), "filePath", "path"); path != "" {
			files = append(files, c.SourceControlDiff{Path: path})
		}
	case "apply_patch", "patch":
		for _, v := range historyRows(chatProviderObject(state, "metadata")["files"]) {
			f := accountObject(v)
			path := chatProviderString(f, "filePath", "relativePath", "file")
			file := c.SourceControlDiff{Path: path}
			if dst := chatProviderString(f, "movePath"); dst != "" {
				file.PreviousPath, file.Path = path, dst
			}
			files = append(files, file)
		}
	}
	return files
}

func openCodeTodos(state map[string]any) any {
	if todos := chatProviderObject(state, "metadata")["todos"]; todos != nil {
		return todos
	}
	return chatProviderObject(state, "input")["todos"]
}

func applyOpenCodeAnswers(a *c.ChatActivity, state map[string]any) {
	answers, _ := json.Marshal(chatProviderObject(state, "metadata")["answers"])
	if storeOrderedAnswers(a, answers) {
		a.Status = "resolved"
	} else if state["status"] == "error" {
		a.Status = "failed"
		a.Detail = chatProviderString(state, "error")
	}
}
