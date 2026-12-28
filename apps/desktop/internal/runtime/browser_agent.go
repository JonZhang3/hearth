package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const browserRoutingInstruction = "For requests to use Hearth Browser, use Hearth's browser tools. Use browser_tabs to find an already open page by title or URL, then browser_observe with its tab_id. Ask which page if several candidates match. Use browser_open with an explicit action: new creates a tab, navigate changes the specified tab. Use browser_act with refs from that page. If a tool is missing or fails, report its error. Use another browser or desktop automation only if the user asks for it."

// A Terminal Agent has no Hearth system prompt, so its MCP server introduces
// the browser before routing to it.
const terminalBrowserInstruction = "This terminal runs inside the Hearth app. " + browserToolsInstruction

const browserToolsInstruction = "These tools control Hearth Browser, Hearth's in-app browser. When the user asks to open, view or use a web page, or mentions the in-app or built-in browser, use these tools instead of shell commands such as open or another browser. " + browserRoutingInstruction

const browserUnavailableInstruction = "The Hearth Browser tools are unavailable in this Chat. If the user asks to use the in-app browser or the current Hearth browser tab, say it is unavailable. Use another browser or desktop automation only if the user asks for it."

// Browser tool ownership comes from the active Provider binding, not its naming convention.
type browserToolSource struct {
	server string
	tools  map[string]bool
}

func (source browserToolSource) tool(provider string, item map[string]any) string {
	if len(source.tools) == 0 {
		return ""
	}
	var tool string
	name := chatProviderString(item, "command", "toolName")
	switch provider {
	case "codex":
		if item["type"] == "mcpToolCall" && chatProviderString(item, "server") == source.server {
			tool = strings.TrimPrefix(chatProviderString(item, "tool"), "mcp__"+source.server+"__")
		}
	case "claude", "antigravity", "grok":
		if method, ok := strings.CutPrefix(name, "mcp__"+source.server+"__"); ok {
			tool = method
		}
	case "opencode":
		if method, ok := strings.CutPrefix(name, source.server+"_"); ok {
			tool = method
		}
	case "pi":
		tool = name
	}
	if source.tools[tool] {
		return tool
	}
	return ""
}

func (s *ChatService) browserPolicy(thread c.ChatThread) string {
	if thread.ID == "" || thread.IsSideChat() || thread.CreatedBy == "agent" {
		return ""
	}
	if s.browserHost == nil && !s.remoteBrowserTools {
		return browserUnavailableInstruction
	}
	return browserRoutingInstruction
}

func browserAgentTools(localFiles bool) []agentTool {
	makeTool := func(name, description string, props map[string]any, required ...string) agentTool {
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
		if len(required) != 0 {
			schema["required"] = required
		}
		return agentTool{Name: name, Description: description, Schema: schema}
	}
	str := map[string]string{"type": "string"}
	number := map[string]string{"type": "integer"}
	delta := map[string]any{"type": "integer", "minimum": -10000, "maximum": 10000}
	choice := func(values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values}
	}
	expect := map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
		"text": str, "url_changed": map[string]string{"type": "boolean"}, "element_state": choice("disabled", "enabled", "removed"),
	}}
	condition := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"condition"}, "properties": map[string]any{
		"condition": choice("url", "text_appears", "text_disappears", "element_visible", "element_gone"),
		"text":      str, "ref": str, "timeout_ms": map[string]any{"type": "integer", "minimum": 1, "maximum": 20000, "default": 8000},
	}}
	tools := []agentTool{
		makeTool("browser_tabs", "List accessible Hearth Browser tabs with ID, URL, title and selection state (default), or close a tab you opened with action close and its tab_id.", map[string]any{
			"action": choice("list", "close"), "tab_id": str,
		}),
		makeTool("browser_open", "Call browser_tabs first and reuse an open page that matches by title or URL. Use new with a URL only when no open page fits, navigate with URL and tab_id, or back, forward or reload with tab_id.", map[string]any{
			"action": choice("new", "navigate", "back", "forward", "reload"), "tab_id": str, "url": str,
		}, "action"),
		makeTool("browser_observe", "Read a snapshot of interactive elements (default), the page's visible text, a screenshot or a dialog in a tab. Text returns a chunk with next_offset; pass it as offset to continue. Use scope_ref and wait only with snapshots, text or screenshots. Use mode and since only with snapshots.", map[string]any{
			"tab_id": str, "format": choice("snapshot", "text", "screenshot", "dialog"),
			"scope_ref": str, "mode": choice("compact", "full"), "since": str, "wait": condition,
			"offset": map[string]any{"type": "integer", "minimum": 0},
		}),
		makeTool("browser_act", "Act on an element by ref. Hover moves the pointer over it. Press accepts key, such as Escape or Control+a, and sends it to the focused element of tab_id when ref is omitted. Scroll accepts a signed delta_x or delta_y, select accepts an exact option value. Dialog actions require tab_id.", map[string]any{
			"action": choice("click", "hover", "type", "fill", "press", "scroll", "check", "uncheck", "select", "accept_dialog", "cancel_dialog", "fill_dialog"),
			"tab_id": str, "ref": str, "text": str, "key": str, "value": str, "delta_x": delta, "delta_y": delta, "expect": expect,
		}, "action"),
		makeTool("browser_inspect", "Read tab diagnostics and viewport. Use set_viewport with width and height, or reset_viewport to restore fill mode.", map[string]any{
			"action": choice("read", "set_viewport", "reset_viewport"), "tab_id": str, "width": number, "height": number,
		}, "tab_id"),
	}
	if localFiles {
		tools = append(tools, makeTool("browser_files", "For upload, pass the file input ref. Hearth opens a file picker for the user to choose a file for that page. For download, pass the triggering link or button as ref, or wait for a download from this tab.", map[string]any{
			"action": choice("upload", "download"), "tab_id": str, "ref": str,
		}, "action", "tab_id"))
	}
	return tools
}

// dispatchBrowserTool translates public observations and actions to host operations.
func dispatchBrowserTool(ctx context.Context, host c.BrowserAgentHost, req c.BrowserAgentRequest) *mcp.CallToolResult {
	args := map[string]json.RawMessage{}
	if len(req.Arguments) > 0 && json.Unmarshal(req.Arguments, &args) != nil {
		return browserToolError("Expected browser tool arguments as an object")
	}
	readString := func(key string) string {
		var value string
		_ = json.Unmarshal(args[key], &value)
		return value
	}
	switch req.Tool {
	case "browser_tabs", "browser_files", "browser_inspect":
	case "browser_open":
		switch readString("action") {
		case "new", "navigate", "back", "forward", "reload":
		default:
			return browserToolError("Specify action: new, navigate, back, forward or reload")
		}
	case "browser_observe":
		switch format := readString("format"); {
		case args["format"] == nil || format == "snapshot":
			req.Tool = "browser_snapshot"
		case format == "text":
			req.Tool = "browser_text"
		case format == "screenshot":
			req.Tool = "browser_screenshot"
		case format == "dialog":
			if args["wait"] != nil || args["scope_ref"] != nil {
				return browserToolError("wait and scope_ref apply only to snapshots and screenshots")
			}
			req.Tool = "browser_dialog"
		default:
			return browserToolError("Expected format snapshot, text, screenshot or dialog")
		}
		if req.Tool != "browser_snapshot" && (args["mode"] != nil || args["since"] != nil) {
			return browserToolError("mode and since apply only to snapshots")
		}
		if req.Tool != "browser_text" && args["offset"] != nil {
			return browserToolError("offset applies only to text")
		}
		delete(args, "format")
	case "browser_act":
		switch action := readString("action"); action {
		case "click", "hover", "type", "fill", "press", "scroll", "check", "uncheck", "select", "accept_dialog", "cancel_dialog", "fill_dialog":
			req.Tool = "browser_" + action
		default:
			return browserToolError("Unknown browser action")
		}
		if req.Tool == "browser_select" {
			var value *string
			if json.Unmarshal(args["value"], &value) != nil || value == nil {
				return browserToolError("select requires an explicit option value")
			}
		}
		switch req.Tool {
		case "browser_type", "browser_fill", "browser_fill_dialog":
			var value *string
			if json.Unmarshal(args["text"], &value) != nil || value == nil {
				return browserToolError("This action requires text")
			}
		default:
			if args["text"] != nil {
				return browserToolError("text applies only to type, fill and fill_dialog")
			}
		}
		delete(args, "action")
	default:
		return browserToolError("Unknown browser tool")
	}
	req.Arguments, _ = json.Marshal(args)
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
	var turnID string
	if execution != nil {
		turn = execution.browserContext
		route = execution.browserRoute
		turnID = execution.logicalTurn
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
	request := c.BrowserAgentRequest{Owner: thread.ID, WorktreeID: thread.WorktreeID, Tool: tool, TurnID: turnID, Arguments: args}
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
		localBrowserRequest(view, &request)
	}
	s.sessions.mu.Unlock()
	if err != nil || view == nil {
		return c.BrowserAgentResult{Error: "This Chat view is unavailable"}
	}
	return s.browserHost(ctx, request)
}

// localBrowserRequest gives a local Agent the browser context of the view it
// works in: the user's Browser tabs, the selected one and the profile.
func localBrowserRequest(view *c.ChatView, request *c.BrowserAgentRequest) {
	request.ViewID = view.ViewID
	request.LocalChat = !request.RemoteNetwork
	request.ProfileScopeID = ""
	request.SelectedTabID = ""
	request.Tabs = nil
	if !request.LocalChat {
		return
	}
	request.ProfileScopeID = view.Browser.ProfileScopeID
	request.SelectedTabID = selectedChatBrowserTab(view)
	if request.Tool == "browser_tabs" {
		for _, item := range view.Tabs {
			if tab, ok := item.(*c.BrowserTab); ok {
				request.Tabs = append(request.Tabs, c.BrowserAgentTab{
					ID: tab.ID, Title: tab.Title, URL: tab.URL, Selected: tab.ID == request.SelectedTabID,
				})
			}
		}
	}
}

func selectedChatBrowserTab(view *c.ChatView) string {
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

func (s *ChatViewStore) browserAgentTab(input c.BrowserAgentTabInput) (*c.BrowserTab, error) {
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
			if input.Metadata == nil && !input.Reveal && !input.Close {
				return tab, nil
			}
			next, err := s.hydrateLocked(view)
			if err != nil {
				return nil, err
			}
			if input.Close {
				if next, err = core.RemoveViewTab(next, input.TabID); err != nil {
					return nil, err
				}
				_, err = s.updateLocked(next)
				return tab, err
			}
			copy := *tab
			if input.Metadata != nil {
				copy.URL, copy.Title, copy.FaviconURL = input.Metadata.URL, input.Metadata.Title, input.Metadata.FaviconURL
				if input.Metadata.Zoom != nil {
					copy.Zoom = *input.Metadata.Zoom
				}
				if input.Metadata.Viewport != nil {
					copy.Viewport = *input.Metadata.Viewport
				}
				next.Tabs[index] = &copy
			}
			if input.Reveal {
				// The Chat's own view shows the page even while another view is
				// presented; the presented view does not change.
				revealed, err := core.RevealViewSidebarTab(next, input.TabID)
				if err != nil {
					return nil, err
				}
				if revealed == next && input.Metadata == nil {
					return tab, nil
				}
				next = revealed
			}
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
	profile := "private"
	if input.LocalChat {
		profile = "default"
	}
	tab := &c.BrowserTab{
		ViewTabBase: c.ViewTabBase{ID: input.TabID, Kind: "browser", Title: "New Browser", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:  input.WorktreeID, URL: "about:blank", ProfileID: profile,
		Viewport: c.BrowserViewport{Mode: "fill"}, Zoom: 1, ColorScheme: "system",
	}
	next, err := core.InsertViewSidebarTab(current, tab)
	if err != nil {
		return nil, err
	}
	// An Agent shows its page in the Chat's own view but never takes focus.
	if current.ActiveTabID != nil {
		next.ActiveTabID = current.ActiveTabID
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
