package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

const RemoteBrowserCapability = "browser-agent"

func finishBrowserRoute(route c.BrowserAgentHost, thread, worktree string) {
	if route != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		route(ctx, c.BrowserAgentRequest{Owner: thread, WorktreeID: worktree, Tool: "finish"})
	}
}

type relayBrowserRouteKey struct{}

// relayStartsTurn tells whether a request starts a Turn, whose browser tools
// reach the desktop that sent it.
func relayStartsTurn(method string, params json.RawMessage) bool {
	if method != c.ChatRewindMethod {
		return method == "chat.turn.start"
	}
	var input c.ChatRewindInput
	return json.Unmarshal(params, &input) == nil && input.Edit != nil
}

type relayBrowserFrame struct {
	Kind    string                 `json:"kind"`
	ID      string                 `json:"id,omitempty"`
	Route   string                 `json:"route,omitempty"`
	Request *c.BrowserAgentRequest `json:"request,omitempty"`
	Result  *c.BrowserAgentResult  `json:"result,omitempty"`
}

type relayBrowserHost struct {
	ctx     context.Context
	send    func(any) error
	mu      sync.Mutex
	pending map[string]chan c.BrowserAgentResult
}

func (h *relayBrowserHost) call(route string, ctx context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
	if h.ctx.Err() != nil || ctx.Err() != nil {
		return c.BrowserAgentResult{Error: "The desktop browser connection ended"}
	}
	id := uuid.NewString()
	reply := make(chan c.BrowserAgentResult, 1)
	h.mu.Lock()
	if len(h.pending) >= 32 {
		h.mu.Unlock()
		return c.BrowserAgentResult{Error: "The desktop browser is busy"}
	}
	h.pending[id] = reply
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()
	if err := h.send(relayBrowserFrame{Kind: "browser.request", ID: id, Route: route, Request: &req}); err != nil {
		return c.BrowserAgentResult{Error: "The desktop browser connection ended"}
	}
	select {
	case result := <-reply:
		return result
	case <-h.ctx.Done():
		return c.BrowserAgentResult{Error: "The desktop browser connection ended"}
	case <-ctx.Done():
		_ = h.send(relayBrowserFrame{Kind: "browser.cancel", ID: id})
		return c.BrowserAgentResult{Error: ctx.Err().Error()}
	}
}

func (h *relayBrowserHost) receive(raw json.RawMessage) error {
	var frame relayBrowserFrame
	if json.Unmarshal(raw, &frame) != nil || frame.ID == "" || frame.Result == nil {
		return errors.New("Invalid browser response")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if reply := h.pending[frame.ID]; reply != nil {
		delete(h.pending, frame.ID)
		reply <- *frame.Result
	}
	return nil
}

type relayBrowserRoute struct {
	host     c.BrowserAgentHost
	owner    string
	worktree string
}

func (client *RemoteRPCClient) registerBrowserRoute(id string, route relayBrowserRoute) bool {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.closed || len(client.browserRoutes) >= 64 {
		return false
	}
	if client.browserRoutes == nil {
		if err := client.link.Send(relayBrowserFrame{Kind: "browser.enable"}); err != nil {
			return false
		}
		client.browserRoutes = make(map[string]relayBrowserRoute)
	}
	if _, exists := client.browserRoutes[id]; !exists {
		client.browserRoutes[id] = route
	}
	return true
}

func (client *RemoteRPCClient) forgetBrowserRoute(id string) {
	client.mu.Lock()
	delete(client.browserRoutes, id)
	client.mu.Unlock()
}

func (client *RemoteRPCClient) receiveBrowser(raw json.RawMessage) (bool, error) {
	var frame relayBrowserFrame
	if json.Unmarshal(raw, &frame) != nil || (frame.Kind != "browser.request" && frame.Kind != "browser.cancel") {
		return false, nil
	}
	if frame.ID == "" {
		return true, errors.New("Invalid browser request identity")
	}
	client.mu.Lock()
	if frame.Kind == "browser.cancel" {
		cancel := client.browserCalls[frame.ID]
		client.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return true, nil
	}
	route := client.browserRoutes[frame.Route]
	request := frame.Request
	if route.host == nil || request == nil || !relayBrowserTool(request.Tool) || len(request.Arguments) > 128<<10 || request.Owner != route.owner || request.WorktreeID != route.worktree ||
		client.browserCalls[frame.ID] != nil || len(client.browserCalls) >= 32 {
		client.mu.Unlock()
		return true, client.link.Send(relayBrowserFrame{Kind: "browser.response", ID: frame.ID, Result: &c.BrowserAgentResult{Error: "Browser call is not bound to this Chat turn"}})
	}
	if request.Tool == "finish" {
		delete(client.browserRoutes, frame.Route)
	}
	if client.browserCalls == nil {
		client.browserCalls = make(map[string]context.CancelFunc)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	client.browserCalls[frame.ID] = cancel
	client.mu.Unlock()
	go func() {
		defer cancel()
		result := c.BrowserAgentResult{}
		if request.Tool != "finish" {
			result = route.host(ctx, *request)
		}
		client.mu.Lock()
		delete(client.browserCalls, frame.ID)
		client.mu.Unlock()
		_ = client.link.Send(relayBrowserFrame{Kind: "browser.response", ID: frame.ID, Result: &result})
	}()
	return true, nil
}

func relayBrowserTool(tool string) bool {
	switch tool {
	case "browser_tabs", "browser_open", "browser_snapshot", "browser_text", "browser_screenshot", "browser_dialog", "browser_inspect",
		"browser_click", "browser_hover", "browser_type", "browser_fill", "browser_press", "browser_scroll", "browser_check", "browser_uncheck", "browser_select",
		"browser_accept_dialog", "browser_cancel_dialog", "browser_fill_dialog", "finish":
		return true
	default:
		return false
	}
}

// EnableRemoteBrowserTools registers browser tools on the Relay. Each turn
// still requires a callback from the specific desktop that started it.
func (s *ChatService) EnableRemoteBrowserTools() { s.remoteBrowserTools = true }

func (e *RemoteChatExecution) browserRoute(client *RemoteRPCClient, owner archiveOwner, thread string) relayBrowserRoute {
	client.mu.Lock()
	defer client.mu.Unlock()
	if existing := client.browserSessions[thread]; existing.host != nil {
		return existing
	}
	if client.browserSessions == nil {
		client.browserSessions = make(map[string]relayBrowserRoute)
	}
	connection := uuid.NewString()
	lifetime, detach := context.WithCancel(context.Background())
	release := func() {
		detach()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		e.local.browserHost(ctx, c.BrowserAgentRequest{Owner: thread, Tool: "release", ConnectionID: connection})
	}
	client.closeListeners = append(client.closeListeners, &remoteCloseListener{active: true, receive: func() { go release() }})
	route := relayBrowserRoute{owner: thread, worktree: owner.worktree, host: func(ctx context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
		if err := e.archive.confirmOwner(owner); err != nil {
			return c.BrowserAgentResult{Error: "This SSH Worktree is no longer bound to the browser call"}
		}
		if lifetime.Err() != nil {
			return c.BrowserAgentResult{Error: "The remote browser connection ended"}
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(lifetime, cancel)
		defer stop()
		request.RemoteNetwork, request.RemoteForward, request.ConnectionID = true, nil, connection
		if request.Tool == "browser_open" {
			var args struct {
				URL    string `json:"url"`
				Action string `json:"action"`
			}
			if json.Unmarshal(request.Arguments, &args) != nil {
				return c.BrowserAgentResult{Error: "Invalid browser navigation"}
			}
			if args.Action != "new" && args.Action != "navigate" {
				return e.local.localChatBrowser(ctx, request)
			}
			target, err := url.Parse(args.URL)
			if err != nil || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
				return c.BrowserAgentResult{Error: "An HTTP(S) URL is required"}
			}
			host := strings.ToLower(target.Hostname())
			host = strings.TrimSuffix(host, ".")
			ip := net.ParseIP(host)
			if host == "localhost" || ip != nil && ip.IsLoopback() {
				port := target.Port()
				if port == "" {
					if target.Scheme == "https" {
						port = "443"
					} else {
						port = "80"
					}
				}
				number, err := strconv.Atoi(port)
				if err != nil || number < 1 || number > 65535 {
					return c.BrowserAgentResult{Error: "Invalid remote browser port"}
				}
				request.RemoteForward = &c.SSHForwardInput{ConnectionProfileID: owner.host, RemoteHost: host, RemotePort: number}
			}
		}
		return e.local.localChatBrowser(ctx, request)
	}}
	client.browserSessions[thread] = route
	return route
}
