package runtime

import (
	"encoding/json"
	"net/url"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// Pi sends the same result envelope as a live snapshot and a JSONL toolResult.
func applyPiToolResult(a *c.ChatActivity, result map[string]any) {
	if a.Tool == nil || result == nil {
		return
	}
	details := chatProviderObject(result, "details")
	var blocks []c.ChatToolResult
	var output []string
	for _, part := range historyBlocks(result["content"]) {
		switch part["type"] {
		case "text":
			body := chatProviderString(part, "text")
			if body != "" {
				blocks = append(blocks, c.ChatToolResult{Kind: "text", Text: body})
				output = append(output, body)
			}
		case "image":
			mime, data := chatProviderString(part, "mimeType"), chatProviderString(part, "data")
			if c.ChatImageAttachment(mime) && data != "" {
				blocks = append(blocks, c.ChatToolResult{Kind: "image", URI: "data:" + mime + ";base64," + data})
			}
		case "file", "resource_link":
			uri := chatProviderString(part, "url", "uri")
			name := chatProviderString(part, "name", "filename")
			switch {
			case strings.HasPrefix(uri, "data:") && part["type"] == "file" && name != "":
				blocks = append(blocks, c.ChatToolResult{Kind: "file", Text: name, URI: uri})
			case strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://"):
				blocks = append(blocks, c.ChatToolResult{Kind: "link", Text: name, URI: uri})
			default:
				if u, err := url.Parse(uri); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") && u.User == nil && u.Path != "" {
					blocks = append(blocks, c.ChatToolResult{Kind: "file", Text: name, URI: u.Path})
				} else if name != "" {
					blocks = append(blocks, c.ChatToolResult{Kind: "text", Text: name})
				}
			}
		default:
			raw, err := json.Marshal(privateChatPayload(part))
			if err == nil {
				blocks = append(blocks, c.ChatToolResult{Kind: "json", Text: string(raw)})
			}
		}
	}
	if value := result["structuredContent"]; value != nil {
		if raw, err := json.Marshal(privateChatValue(value)); err == nil {
			blocks = append(blocks, c.ChatToolResult{Kind: "json", Text: string(raw)})
		}
	}
	if code, ok := details["exitCode"].(float64); ok && a.Tool.Terminal {
		a.Payload["exitCode"] = code
		if code != 0 && a.Status == "done" {
			a.Status = "failed"
		}
	}
	if details["cancelled"] == true && a.Tool.Terminal {
		a.Status = "interrupted"
	}
	if chatProviderObject(details, "truncation")["truncated"] == true || details["truncated"] == true {
		a.Payload["detailTruncated"] = true
	}
	if path := chatProviderString(details, "fullOutputPath"); path != "" {
		blocks = append(blocks, c.ChatToolResult{Kind: "file", URI: path})
	}
	if a.Tool.Action == "edit" && a.Status == "done" {
		if path := chatProviderString(chatProviderObject(a.Payload, "input"), "path", "Path", "file_path"); path != "" {
			a.Tool.Changes = []c.ChatToolChange{{Path: path, Diff: chatProviderString(details, "patch", "diff")}}
		}
	}
	a.Detail = strings.Join(output, "\n")
	delete(a.Payload, "result")
	if len(blocks) > len(output) {
		if a.Tool.Action == "run" {
			for i := range blocks {
				if blocks[i].Kind == "text" {
					blocks[i].Kind = "terminal"
				}
			}
		} else {
			a.Detail = ""
		}
		a.Tool.Results = blocks
	}
}

// piFileEdit is the change that a call of the tools edit and write made. before is what
// the file of a write held.
func piFileEdit(args, result map[string]any, before *string) fileEdit {
	edit := fileEdit{Path: chatProviderString(args, "path")}
	if text, ok := args["content"].(string); ok {
		edit.Before, edit.After = before, &text
	} else {
		edit.Parts = patchTextEdits(chatProviderString(chatProviderObject(result, "details"), "patch"))
	}
	return edit
}
