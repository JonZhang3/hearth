package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const browserRoutingInstruction = "For requests to use the in-app browser, Hearth Browser, or the current Hearth browser tab, use Hearth's `browser_*` tools. In a local Chat, use `browser_observe` to inspect its selected browser tab. Use `browser_open` for requested navigation and `browser_act` to interact with an element from the observation. If the needed Hearth browser tool is missing or fails, report that and any error it returned. Use another browser or desktop automation only if the user asks for it."

const browserUnavailableInstruction = "The Hearth Browser tools are unavailable in this Chat. If the user asks to use the in-app browser or the current Hearth browser tab, say it is unavailable. Use another browser or desktop automation only if the user asks for it."

func (s *ChatService) browserPolicy(thread c.ChatThread) string {
	if thread.ID == "" || thread.IsSideChat() || thread.CreatedBy == "agent" {
		return ""
	}
	if s.browserHost == nil && !s.remoteBrowserTools {
		return browserUnavailableInstruction
	}
	return browserRoutingInstruction
}

func browserAgentTools() []agentTool {
	makeTool := func(name, description string, props map[string]any, required ...string) agentTool {
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(required) != 0 {
			schema["required"] = required
		}
		return agentTool{Name: name, Description: description, Schema: schema}
	}
	str := map[string]any{"type": "string"}
	expect := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
		"text": str, "url_changed": map[string]string{"type": "boolean"}, "element_state": map[string]any{"enum": []string{"disabled", "enabled", "removed"}},
	}}
	return []agentTool{
		makeTool("browser_open", "Navigate to an HTTP(S) URL in the current Chat’s Hearth in-app browser. Use this for requests to open a site in Hearth.", map[string]any{"url": str}, "url"),
		makeTool("browser_observe", "Read the page and element refs (default snapshot), or request a screenshot. Both accept scope_ref. Only snapshots accept mode and since.", map[string]any{
			"format":    map[string]any{"type": "string", "enum": []string{"snapshot", "screenshot"}},
			"scope_ref": str, "mode": map[string]any{"type": "string", "enum": []string{"compact", "full"}}, "since": str,
		}),
		makeTool("browser_act", "Click or type into an element by snapshot ref. Supply text only for type. Use expect to check the result. Observe before retrying an uncertain action.", map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"click", "type"}}, "ref": str, "text": str, "expect": expect,
		}, "action", "ref"),
	}
}

// dispatchBrowserTool keeps the public catalog independent of Desktop and Relay operations.
func dispatchBrowserTool(ctx context.Context, host c.BrowserAgentHost, req c.BrowserAgentRequest) *mcp.CallToolResult {
	if req.Tool != "browser_open" {
		args := map[string]json.RawMessage{}
		if len(req.Arguments) > 0 && json.Unmarshal(req.Arguments, &args) != nil {
			return browserToolError("Expected browser tool arguments as an object")
		}
		switch req.Tool {
		case "browser_observe":
			format := "snapshot"
			if value, ok := args["format"]; ok {
				format = ""
				_ = json.Unmarshal(value, &format)
			}
			switch format {
			case "snapshot":
				req.Tool = "browser_snapshot"
			case "screenshot":
				if args["mode"] != nil || args["since"] != nil {
					return browserToolError("mode and since apply only to snapshots")
				}
				req.Tool = "browser_screenshot"
			default:
				return browserToolError("Expected format snapshot or screenshot")
			}
			delete(args, "format")
		case "browser_act":
			var action string
			_ = json.Unmarshal(args["action"], &action)
			switch action {
			case "click":
				if args["text"] != nil {
					return browserToolError("text applies only to the type action")
				}
				req.Tool = "browser_click"
			case "type":
				var value *string
				if json.Unmarshal(args["text"], &value) != nil || value == nil {
					return browserToolError("The type action requires text")
				}
				req.Tool = "browser_type"
			default:
				return browserToolError("Expected action click or type")
			}
			delete(args, "action")
		default:
			return browserToolError("Unknown browser tool")
		}
		req.Arguments, _ = json.Marshal(args)
	}
	return browserToolResult(host(ctx, req))
}

func browserToolError(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}

func browserToolResult(result c.BrowserAgentResult) *mcp.CallToolResult {
	if result.Error != "" {
		return browserToolError(result.Error)
	}
	if len(result.Image) > 0 {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: result.Image, MIMEType: "image/jpeg"}}}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: result.Text}}}
}

// AttachBrowserHost connects Chat browser tools to the local Workbench.
func (s *ChatService) AttachBrowserHost(host c.BrowserAgentHost) { s.browserHost = host }

func (s *ChatService) callChatBrowser(ctx context.Context, thread c.ChatThread, tool string, args json.RawMessage) *mcp.CallToolResult {
	s.mu.Lock()
	execution := s.live[thread.ID]
	var turn context.Context
	var route c.BrowserAgentHost
	if execution != nil {
		turn = execution.browserContext
		route = execution.browserRoute
	}
	s.mu.Unlock()
	if turn == nil || turn.Err() != nil {
		return browserToolError("This Chat has no active browser-capable turn")
	}
	call, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	stop := context.AfterFunc(turn, cancel)
	defer stop()
	if turn.Err() != nil {
		return browserToolError("The browser turn ended")
	}
	request := c.BrowserAgentRequest{Owner: thread.ID, WorktreeID: thread.WorktreeID, Tool: tool, Arguments: args}
	if route != nil {
		return dispatchBrowserTool(call, route, request)
	}
	return dispatchBrowserTool(call, s.localChatBrowser, request)
}

func (s *ChatService) localChatBrowser(ctx context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
	if s.browserHost == nil {
		return c.BrowserAgentResult{Error: "This Chat has no desktop browser connection"}
	}
	s.sessions.mu.Lock()
	view, err := s.sessions.viewForThreadLocked(request.WorktreeID, request.Owner)
	if err == nil && view != nil {
		request.ViewID = view.ViewID
		request.SelectedTabID = selectedChatBrowserTab(view)
	}
	s.sessions.mu.Unlock()
	if err != nil || view == nil {
		return c.BrowserAgentResult{Error: "This Chat view is unavailable"}
	}
	return s.browserHost(ctx, request)
}

func selectedChatBrowserTab(view *c.WorktreeSession) string {
	for _, selected := range []*string{view.ActiveTabID, view.Sidebar.ActiveTabID} {
		if selected == nil {
			continue
		}
		for _, item := range view.Tabs {
			if tab, ok := item.(*c.BrowserTab); ok && tab.ID == *selected {
				return tab.ID
			}
		}
	}
	return ""
}

func (s *SessionSnapshotStore) browserAgentTab(input c.BrowserAgentTabInput) (*c.BrowserTab, error) {
	s.mu.Lock()
	defer s.drainNotifications()
	defer s.mu.Unlock()
	if err := s.loadWorktreeLocked(input.WorktreeID); err != nil {
		return nil, err
	}
	view := s.views[input.ViewID]
	if view == nil || view.WorktreeID != input.WorktreeID {
		return nil, errors.New("Browser view is unavailable")
	}
	for index, item := range view.Tabs {
		if tab, ok := item.(*c.BrowserTab); ok && tab.ID == input.TabID {
			if input.Metadata == nil {
				return tab, nil
			}
			next, err := s.hydrateLocked(view)
			if err != nil {
				return nil, err
			}
			copy := *tab
			copy.URL, copy.Title, copy.FaviconURL = input.Metadata.URL, input.Metadata.Title, input.Metadata.FaviconURL
			if input.Metadata.Zoom != nil {
				copy.Zoom = *input.Metadata.Zoom
			}
			if input.Metadata.Viewport != nil {
				copy.Viewport = *input.Metadata.Viewport
			}
			next.Tabs[index] = &copy
			next, err = normalizeSession(next)
			if err != nil {
				return nil, err
			}
			_, err = s.updateLocked(next)
			return &copy, err
		}
	}
	if !input.Create || s.tabOwnerLocked(input.WorktreeID, input.TabID, "") != "" {
		return nil, errors.New("Browser tab is unavailable")
	}
	current, err := s.hydrateLocked(view)
	if err != nil {
		return nil, err
	}
	tab := &c.BrowserTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: input.TabID, Kind: "browser", Title: "New Browser", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      input.WorktreeID, URL: "about:blank", ProfileID: "private",
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
	next, err := core.InsertWorktreeSidebarTab(current, tab)
	if err != nil {
		return nil, err
	}
	if !input.Select || s.active[input.WorktreeID] != input.ViewID {
		next.Sidebar.Visible = current.Sidebar.Visible
		next.Sidebar.ActiveTabID = current.Sidebar.ActiveTabID
		if current.ActiveTabID != nil {
			next.ActiveTabID = current.ActiveTabID
		}
	}
	next, err = normalizeSession(next)
	if err != nil {
		return nil, err
	}
	_, err = s.updateLocked(next)
	return tab, err
}

func decodeBrowserTabInput(raw json.RawMessage) (c.BrowserAgentTabInput, error) {
	var input c.BrowserAgentTabInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&input)
	if err == nil && (input.WorktreeID == "" || input.ViewID == "" || input.TabID == "") {
		err = errors.New("Missing browser tab identity")
	}
	return input, err
}
