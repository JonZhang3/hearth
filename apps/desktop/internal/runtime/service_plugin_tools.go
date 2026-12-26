package runtime

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/plugins"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools of a plugin come from its service: Hearth asks for them after a
// sign-in and keeps the answer, so the plugin page shows them offline as well.
// What the user allows is enforced where the agents' calls pass through Hearth
// (mcp_proxy_tools.go), so that it is the same for every agent.

const (
	servicePluginToolsTimeout = 20 * time.Second
	// servicePluginToolLimit and servicePluginToolText bound what a service can
	// make Hearth keep.
	servicePluginToolLimit = 500
	servicePluginToolText  = 1000
)

// servicePluginTool is a tool as the service described it.
type servicePluginTool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
	// AppOnly marks a tool for the service's own interface. No agent gets it.
	AppOnly bool `json:"appOnly,omitempty"`
}

// mergeServiceTools lists what any of the accounts offers. The user decides
// about a tool once for all of them, so one that can change something with one
// account counts as such.
func mergeServiceTools(connections []serviceConnection) []servicePluginTool {
	var merged []servicePluginTool
	for _, connection := range connections {
		for _, tool := range connection.tools {
			i := slices.IndexFunc(merged, func(known servicePluginTool) bool { return known.Name == tool.Name })
			if i < 0 {
				merged = append(merged, tool)
				continue
			}
			merged[i].ReadOnly = merged[i].ReadOnly && tool.ReadOnly
		}
	}
	return merged
}

// servicePluginTools are the tools of a plugin and what the user allows. The
// maps and the list are replaced, never changed, as launches and calls read them.
type servicePluginTools struct {
	List []servicePluginTool `json:"-"` // Each account keeps its own.
	// Groups holds the permission of each group, also for tools the service adds
	// later. Choices holds those of single tools, by name.
	Groups  map[string]string `json:"groups,omitempty"`
	Choices map[string]string `json:"choices,omitempty"`
}

// group tells where a tool belongs. One the service has not described yet may
// change something.
func (t servicePluginTools) group(name string) string {
	if slices.ContainsFunc(t.List, func(tool servicePluginTool) bool { return tool.Name == name && tool.ReadOnly }) {
		return c.ServiceToolsRead
	}
	return c.ServiceToolsWrite
}

// permission is what the agents may do with a tool.
func (t servicePluginTools) permission(name string) string {
	if slices.ContainsFunc(t.List, func(tool servicePluginTool) bool { return tool.Name == name && tool.AppOnly }) {
		return c.ServiceToolOff
	}
	return cmp.Or(t.Choices[name], t.Groups[t.group(name)], c.ServiceToolFollow)
}

// unprompted lists the tools an agent should call without asking by itself: the
// user allowed them, or Hearth asks instead.
func (t servicePluginTools) unprompted() []string {
	var names []string
	for _, tool := range t.List {
		if permission := t.permission(tool.Name); permission == c.ServiceToolAllow || permission == c.ServiceToolAsk {
			names = append(names, tool.Name)
		}
	}
	slices.Sort(names)
	return names
}

// withPermission sets the permission of one tool, or that of a group and with
// it of every tool in it.
func (t servicePluginTools) withPermission(tool, group, permission string) (servicePluginTools, error) {
	if !slices.Contains([]string{c.ServiceToolAllow, c.ServiceToolFollow, c.ServiceToolAsk, c.ServiceToolOff}, permission) {
		return t, servicePluginError("INVALID_REQUEST", "Unknown permission.")
	}
	choices := map[string]string{}
	maps.Copy(choices, t.Choices)
	t.Choices = choices
	if tool != "" {
		if !slices.ContainsFunc(t.List, func(known servicePluginTool) bool { return known.Name == tool }) {
			return t, servicePluginError("INVALID_REQUEST", "Unknown tool.")
		}
		choices[tool] = permission
		return t, nil
	}
	if group != c.ServiceToolsRead && group != c.ServiceToolsWrite {
		return t, servicePluginError("INVALID_REQUEST", "Unknown group of tools.")
	}
	maps.DeleteFunc(choices, func(name, _ string) bool { return t.group(name) == group })
	groups := map[string]string{group: permission}
	for other, set := range t.Groups {
		if other != group {
			groups[other] = set
		}
	}
	t.Groups = groups
	return t, nil
}

// withList takes over what the service offers now. A tool that used to only read
// and can now change something is not allowed to because of an earlier choice.
func (t servicePluginTools) withList(list []servicePluginTool) servicePluginTools {
	next := t
	next.List, next.Choices = list, maps.Clone(t.Choices)
	maps.DeleteFunc(next.Choices, func(name, permission string) bool {
		return permission == c.ServiceToolAllow && t.group(name) == c.ServiceToolsRead && next.group(name) == c.ServiceToolsWrite
	})
	return next
}

// withoutReadOnlyMarks is for when it is unknown which tools only read.
func withoutReadOnlyMarks(list []servicePluginTool) []servicePluginTool {
	list = slices.Clone(list)
	for i := range list {
		list[i].ReadOnly = false
	}
	return list
}

// views describes the tools for the plugin page.
func (t servicePluginTools) views() []c.ServicePluginTool {
	var views []c.ServicePluginTool
	for _, tool := range t.List {
		if !tool.AppOnly {
			views = append(views, c.ServicePluginTool{Name: tool.Name, Title: tool.Title, Description: tool.Description, Group: t.group(tool.Name), Permission: t.permission(tool.Name)})
		}
	}
	return views
}

// title is the name of a tool for people.
func (t servicePluginTools) title(name string) string {
	for _, tool := range t.List {
		if tool.Name == name && tool.Title != "" {
			return tool.Title
		}
	}
	return name
}

// mcpToolAppOnly reports whether a tool's metadata keeps it from the model.
func mcpToolAppOnly(meta map[string]any) bool {
	visibility, ok := chatProviderObject(meta, "ui")["visibility"].([]any)
	return ok && !slices.Contains(visibility, any("model"))
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

// openServiceSession connects Hearth itself to a plugin's MCP server. refused is
// set if the server does not accept token.
func openServiceSession(ctx context.Context, service plugins.Service, readOnly bool, token string, refused *atomic.Bool) (*mcp.ClientSession, func(), error) {
	endpoint, headers := service.Request(readOnly)
	address, err := url.Parse(endpoint)
	if err != nil {
		return nil, nil, err
	}
	base := mcpOAuthHTTPClient(mcpIsLoopback(address.Hostname()))
	client := &http.Client{CheckRedirect: base.CheckRedirect, Transport: roundTripper(func(request *http.Request) (*http.Response, error) {
		request = request.Clone(request.Context())
		for name, value := range headers {
			request.Header.Set(name, value)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := base.Transport.RoundTrip(request)
		if err == nil && response.StatusCode == http.StatusUnauthorized {
			refused.Store(true)
		}
		return response, err
	})}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "hearth", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		base.CloseIdleConnections()
		return nil, nil, err
	}
	return session, func() { _ = session.Close(); base.CloseIdleConnections() }, nil
}

// readConnectionTools asks a plugin's service for its tools, under the limits
// of server.
func (s *McpSettings) readConnectionTools(ctx context.Context, server mcpManagedRecord) ([]servicePluginTool, error) {
	ctx, cancel := context.WithTimeout(ctx, servicePluginToolsTimeout)
	defer cancel()
	token, err := s.managedMcpToken(ctx, server, "")
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, mcpError("MCP_AUTH_REQUIRED")
	}
	var refused atomic.Bool // The service no longer accepts the sign-in.
	defer func() {
		if refused.Load() {
			s.expireConnection(server.ID, token)
		}
	}()
	session, stop, err := openServiceSession(ctx, server.Service, server.ReadOnly, token, &refused)
	if err != nil {
		return nil, err
	}
	defer stop()
	var tools []servicePluginTool
	for found, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if len(tools) == servicePluginToolLimit {
			break
		}
		tool := servicePluginTool{Name: found.Name, Title: found.Title, Description: found.Description, AppOnly: mcpToolAppOnly(found.Meta)}
		if marks := found.Annotations; marks != nil {
			tool.Title, tool.ReadOnly = cmp.Or(tool.Title, marks.Title), marks.ReadOnlyHint
		}
		tool.ReadOnly = tool.ReadOnly || slices.Contains(server.Service.ReadOnlyTools, tool.Name)
		// The page shows one paragraph, and models read far more than that.
		tool.Description, _, _ = strings.Cut(strings.TrimSpace(tool.Description), "\n\n")
		if text := []rune(tool.Description); len(text) > servicePluginToolText {
			tool.Description = string(text[:servicePluginToolText])
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

// refreshTools asks the service again for one account. A failure keeps what is
// known.
func (p *ServicePlugins) refreshTools(ctx context.Context, service plugins.Service, id string) {
	p.mu.Lock()
	asked, ok := p.added[service.ID].connection(id)
	p.mu.Unlock()
	server, _ := p.mcp.connection(ctx, id)
	if !ok || server.OAuth == nil {
		return
	}
	list, err := p.mcp.readConnectionTools(ctx, server)
	if err != nil {
		log.Printf("Read the tools of %s: %v", service.Name, mcpSafeError(err))
		return
	}
	p.checkRepositories(ctx, service, id)
	_, err = p.writes.Run(service.ID, func() (any, error) {
		p.mu.Lock()
		record := p.added[service.ID]
		p.mu.Unlock()
		connection, ok := record.connection(id)
		// The answer only holds for the access it was given for.
		if !ok || connection.access != asked.access || reflect.DeepEqual(connection.tools, list) {
			return nil, nil
		}
		connection.tools = list
		return nil, p.saveServers(ctx, service, record.withConnection(connection))
	})
	if err != nil {
		log.Printf("Save the tools of %s: %v", service.Name, err)
	}
}

// setAccess lets the service change things with an account or keeps it from that.
// The service then offers other tools, and marks them differently.
func (p *ServicePlugins) setAccess(ctx context.Context, service plugins.Service, record servicePluginRecord, id, access string) error {
	if !service.ReadOnlyOption() || access != c.ServiceAccessRead && access != c.ServiceAccessWrite {
		return servicePluginError("INVALID_REQUEST", "Unknown access.")
	}
	connection, ok := record.connection(id)
	if !ok {
		return errServiceAccountUnknown
	}
	connection.access = access
	server, _ := p.mcp.connection(ctx, id)
	server.ReadOnly = connectionServer(service, record.withConnection(connection), id).ReadOnly
	if server.OAuth == nil {
		connection.tools = withoutReadOnlyMarks(connection.tools)
	} else if list, err := p.mcp.readConnectionTools(ctx, server); err == nil {
		connection.tools = list
	} else {
		log.Printf("Read the tools of %s: %v", service.Name, mcpSafeError(err))
		connection.tools = withoutReadOnlyMarks(connection.tools)
	}
	return p.saveServers(ctx, service, record.withConnection(connection))
}

// saveServers stores a change that also concerns the agents that run already.
func (p *ServicePlugins) saveServers(ctx context.Context, service plugins.Service, record servicePluginRecord) error {
	if err := p.save(ctx, service, record); err != nil {
		return err
	}
	p.mcp.configureConnections(ctx, connectionServers(service, record))
	return nil
}

// mcpToolQuestion is a call that waits for the user.
type mcpToolQuestion struct {
	record mcpManagedRecord
	// provider is the instance the call comes from, scope the Chat if that is
	// known, and session the agent's own name for the conversation if it told.
	provider, session string
	scope             mcpLaunchScope
	tool              string
	arguments         json.RawMessage
}

// title names the plugin, the account if there are several, and the tool.
func (q mcpToolQuestion) title() string {
	return q.record.Name + ": " + q.record.Tools.title(q.tool)
}

// details are the arguments, laid out to be read.
func (q mcpToolQuestion) details() string {
	var out bytes.Buffer
	if json.Indent(&out, q.arguments, "", "  ") != nil || out.String() == "{}" || out.String() == "null" {
		return ""
	}
	return out.String()
}

// servicePluginAsk is a question shown outside a Chat.
type servicePluginAsk struct {
	view   c.ServicePluginApproval
	answer chan bool
}

// ask lets the user decide about one call, in its Chat or, where that cannot
// show the question, in a dialog. It waits for the answer or the end of ctx.
func (p *ServicePlugins) ask(ctx context.Context, question mcpToolQuestion) bool {
	if chats := p.skills.chats; chats != nil {
		if allowed, shown := chats.askTool(ctx, question); shown {
			return allowed
		}
	}
	name := question.provider
	if configs, err := p.storage.ListProviders(); err == nil {
		for _, cfg := range configs {
			if cfg.InstanceID == question.provider {
				name = cfg.DisplayName
			}
		}
	}
	ask := &servicePluginAsk{answer: make(chan bool, 1), view: c.ServicePluginApproval{ID: uuid.NewString(), PluginID: question.record.Plugin, PluginName: question.record.Name,
		Tool: question.record.Tools.title(question.tool), Arguments: question.details(), ProviderName: name}}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	p.asks = append(p.asks, ask)
	p.mu.Unlock()
	p.asked()
	defer func() {
		p.mu.Lock()
		p.asks = slices.DeleteFunc(p.asks, func(other *servicePluginAsk) bool { return other == ask })
		p.mu.Unlock()
		p.asked()
	}()
	select {
	case allowed := <-ask.answer:
		return allowed
	case <-ctx.Done():
		return false
	}
}

// approvals lists the questions to show, oldest first.
func (p *ServicePlugins) approvals() []c.ServicePluginApproval {
	p.mu.Lock()
	defer p.mu.Unlock()
	views := []c.ServicePluginApproval{}
	for _, ask := range p.asks {
		views = append(views, ask.view)
	}
	return views
}

// answer passes on what the user decided.
func (p *ServicePlugins) answer(params json.RawMessage) error {
	var in c.ServicePluginAnswer
	if err := json.Unmarshal(params, &in); err != nil {
		return servicePluginError("INVALID_REQUEST", "Invalid answer.")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ask := range p.asks {
		if ask.view.ID == in.ID {
			select {
			case ask.answer <- in.Allow:
			default: // It was answered already.
			}
		}
	}
	return nil
}
