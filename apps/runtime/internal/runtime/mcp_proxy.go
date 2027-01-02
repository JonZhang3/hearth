package runtime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const mcpFrameLimit = 8 << 20

// mcpProxyBindings is how many servers all running agents can use together.
// Each Chat has its own binding per server, and an idle one costs no connection.
const mcpProxyBindings = 1024

// All agents share these. Requests that find no free slot wait in the queue.
const (
	mcpProxyRequests = 32
	mcpProxyControls = 4
	mcpProxyStreams  = 32
	mcpProxyQueue    = 128
)

type mcpProxy struct {
	owner                                       *McpSettings
	server                                      *http.Server
	client                                      *http.Client
	host                                        string
	mu                                          sync.Mutex
	closed                                      bool
	routes                                      map[string]*mcpProxyBinding
	requests, controls, streams, readers, queue chan struct{}
	cleanup                                     sync.WaitGroup
	buffered                                    int64
}

type mcpProxyBinding struct {
	record                    mcpManagedRecord
	provider, session, secret string
	scope                     mcpLaunchScope
	enabled                   bool
	env                       map[string]string
	ctx                       context.Context
	cancel                    context.CancelFunc
	upstreamSessions          map[string]bool
	ordinary, control, stream int
	// waiting ends the wait of each tool call that needs the user's answer, by
	// mcpCallKey.
	waiting map[string]context.CancelFunc
	// unprompted are the tools the agent was told not to ask about.
	unprompted []string
}

type mcpSessionBinding struct {
	name, preferred, alias, address, secret string
	// command starts a server that the agent runs itself. It has no address.
	command []string
}

func newMcpProxy(owner *McpSettings) (*mcpProxy, error) {
	address, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 32
	transport.MaxIdleConnsPerHost = 4
	transport.MaxConnsPerHost = mcpProxyRequests + mcpProxyControls + mcpProxyStreams
	transport.ResponseHeaderTimeout = 30 * time.Second
	proxy := &mcpProxy{owner: owner, host: address.Addr().String(), routes: map[string]*mcpProxyBinding{},
		client:   &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		requests: make(chan struct{}, mcpProxyRequests), controls: make(chan struct{}, mcpProxyControls), streams: make(chan struct{}, mcpProxyStreams), readers: make(chan struct{}, 40), queue: make(chan struct{}, mcpProxyQueue)}
	proxy.server = &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() { _ = proxy.server.Serve(address) }()
	return proxy, nil
}

// add opens a route to each record for one launch, and returns them by record ID.
func (p *mcpProxy) add(session, provider string, scope mcpLaunchScope, records []mcpManagedRecord, env map[string]string) (map[string]mcpSessionBinding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.routes)+len(records) > mcpProxyBindings {
		return nil, mcpError("MCP_LIMIT_EXCEEDED")
	}
	bindings := map[string]mcpSessionBinding{}
	for _, record := range records {
		if record.Config.Type == "stdio" { // The agent starts it itself.
			bindings[record.ID] = mcpSessionBinding{name: record.providerName(), preferred: record.alias()}
			continue
		}
		id, secret := rand.Text(), rand.Text()
		ctx, cancel := context.WithCancel(context.Background())
		enabled, _ := record.provider(provider)
		p.routes[id] = &mcpProxyBinding{record: record, provider: provider, session: session, secret: secret, scope: scope, enabled: enabled,
			env: maps.Clone(env), ctx: ctx, cancel: cancel, upstreamSessions: map[string]bool{}, waiting: map[string]context.CancelFunc{}}
		bindings[record.ID] = mcpSessionBinding{name: record.providerName(), preferred: record.alias(), address: "http://" + p.host + "/mcp/" + id, secret: secret}
	}
	return bindings, nil
}

// noteUnprompted records, for a launch that tells the agent not to ask about the
// tools the user allowed, which those were.
func (p *mcpProxy) noteUnprompted(session string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, binding := range p.routes {
		if binding.session == session {
			binding.unprompted = binding.record.Tools.unprompted()
		}
	}
}

func (p *mcpProxy) removeRecord(id string) {
	p.remove(func(binding *mcpProxyBinding) bool { return binding.record.ID == id })
}
func (p *mcpProxy) removeProvider(id, provider string) {
	p.remove(func(binding *mcpProxyBinding) bool { return binding.record.ID == id && binding.provider == provider })
}
func (p *mcpProxy) release(id string) {
	p.remove(func(binding *mcpProxyBinding) bool { return binding.session == id })
}

func (p *mcpProxy) remove(match func(*mcpProxyBinding) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for route, binding := range p.routes {
		if !match(binding) {
			continue
		}
		delete(p.routes, route)
		binding.cancel()
		sessions := maps.Clone(binding.upstreamSessions)
		p.cleanup.Go(func() { p.deleteUpstream(binding, sessions) })
	}
}

func (p *mcpProxy) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.remove(func(*mcpProxyBinding) bool { return true })
	_ = p.server.Close()
	p.cleanup.Wait()
	p.client.CloseIdleConnections()
}

func (p *mcpProxy) deleteUpstream(binding *mcpProxyBinding, sessions map[string]bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for session := range sessions {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, binding.record.Config.URL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Mcp-Session-Id", session)
		// Use only the binding's prior credentials for best-effort teardown.
		if err = mcpUpstreamHeaders(req, binding); err != nil {
			return
		}
		if req.Header.Get("Authorization") == "" && binding.record.OAuth != nil && binding.record.OAuth.Token.Valid() {
			binding.record.OAuth.Token.SetAuthHeader(req)
		}
		resp, err := p.client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}
}

func mcpUpstreamHeaders(req *http.Request, binding *mcpProxyBinding) error {
	config := binding.record.Config
	if binding.record.Hearthmate != "" {
		resolved, state, name := binding.record.resolved(binding.env)
		if state != "" {
			return &c.RuntimeError{Code: "MCP_ENV_MISSING", Message: "Missing value " + name}
		}
		config = resolved
	}
	for name, value := range config.Headers {
		req.Header.Set(name, value)
	}
	for name, key := range config.EnvHeads {
		value, ok := binding.env[key]
		if !ok {
			return &c.RuntimeError{Code: "MCP_ENV_MISSING", Message: "Missing environment variable " + key}
		}
		req.Header.Set(name, value)
	}
	if key := config.Bearer; key != "" {
		value, ok := binding.env[key]
		if !ok {
			return &c.RuntimeError{Code: "MCP_ENV_MISSING", Message: "Missing environment variable " + key}
		}
		req.Header.Set("Authorization", "Bearer "+value)
	}
	for _, header := range []string{"Connection", "Proxy-Authorization", "Proxy-Connection", "Forwarded", "X-Forwarded-For", "Transfer-Encoding", "Content-Length", "Host", "Idempotency-Key", "X-Idempotency-Key"} {
		req.Header.Del(header)
	}
	return nil
}

func (p *mcpProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != p.host || r.Header.Get("Origin") != "" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/mcp/")
	if !ok || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	p.mu.Lock()
	binding := p.routes[id]
	session := r.Header.Get("Mcp-Session-Id")
	if binding == nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+binding.secret)) != 1 ||
		!binding.enabled || binding.ctx.Err() != nil || session != "" && !binding.upstreamSessions[session] {
		p.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(binding.ctx, cancel)
	defer stop()

	var body []byte
	releaseBuffer := func() {}
	var initialize, toolCall, toolList bool
	var plugin mcpPluginMessage // Set for a plugin's service.
	kind := "ordinary"
	switch r.Method {
	case http.MethodGet:
		kind = "stream"
	case http.MethodDelete:
		kind = "control"
	case http.MethodPost:
		if r.ContentLength > mcpFrameLimit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		bytes := r.ContentLength
		if bytes < 0 {
			bytes = mcpFrameLimit
		}
		if !mcpAcquire(p.readers) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var allowed bool
		releaseBuffer, allowed = p.reserveMcpBody(bytes)
		if !allowed {
			mcpRelease(p.readers)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		defer releaseBuffer()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, bytes+1))
		mcpRelease(p.readers)
		if err != nil || int64(len(body)) > bytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		// The answer can take longer than the request may.
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})

		var message struct {
			Method string
			ID     *json.RawMessage
			Result json.RawMessage
			Error  json.RawMessage
		}
		if json.Unmarshal(body, &message) == nil {
			initialize = message.Method == "initialize"
			toolCall = message.Method == "tools/call"
			if strings.HasPrefix(message.Method, "notifications/") || message.Method == "" && message.ID != nil && (message.Result != nil || message.Error != nil) {
				kind = "control"
			}
		}
		if binding.record.Plugin != "" {
			plugin, err = parseMcpPluginMessage(body)
			if name := r.Header.Get("Mcp-Name"); err != nil || plugin.method == "tools/call" && name != "" && name != plugin.tool {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body = plugin.body
			initialize, toolCall, toolList = plugin.method == "initialize", plugin.method == "tools/call", plugin.method == "tools/list"
			if plugin.method == "notifications/cancelled" {
				p.cancelWaiting(binding, session, plugin.canceled)
			}
			if toolCall {
				// Before it takes a slot, as the user may be away.
				if w = p.permitTool(ctx, w, binding, session, plugin); w == nil {
					return
				}
				if waited, ok := w.(*mcpWaitingWriter); ok {
					defer waited.finish()
				}
				if p.owner.usedTool != nil {
					p.owner.usedTool(p.pluginCall(binding, plugin))
				}
			}
		}
	}
	if !p.acquire(ctx, binding, kind) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer p.releaseSlot(binding, kind)
	var requestBody io.Reader
	if len(body) > 0 {
		requestBody = &mcpRequestBody{reader: *bytes.NewReader(body), release: releaseBuffer}
	}
	address, serviceHeaders := p.owner.upstreamRequest(binding.record)
	upstream, err := http.NewRequestWithContext(ctx, r.Method, address, requestBody)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if len(body) > 0 {
		upstream.ContentLength = int64(len(body))
	}

	if requestBody != nil {
		defer func() { _ = upstream.Body.Close() }()
	}
	if err = mcpUpstreamHeaders(upstream, binding); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for name, value := range serviceHeaders {
		upstream.Header.Set(name, value)
	}
	var oauthToken string
	_, explicitAuthorization := upstream.Header["Authorization"]
	if !explicitAuthorization {
		oauthToken, err = p.owner.managedMcpToken(ctx, binding.record, binding.provider)
		if err != nil {
			if mcpErrorCode(err) != "MCP_AUTH_REQUIRED" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			p.owner.notifyExpiredMcpAuthorization(binding)
			http.Error(w, "MCP_AUTH_REQUIRED", http.StatusForbidden)
			return
		}
		if oauthToken != "" {
			upstream.Header.Set("Authorization", "Bearer "+oauthToken)
		}
	}
	// Let net/http decompress using its built-in gzip decoder. Tool POST bodies
	// lack GetBody and Idempotency-Key so the transport cannot replay them.
	upstream.Header.Del("Accept-Encoding")
	for _, name := range []string{"Accept", "Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id", "Mcp-Name", "Mcp-Method"} {
		if value := r.Header.Get(name); value != "" {
			upstream.Header.Set(name, value)
		}
	}
	response, err := p.client.Do(upstream)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		var challenge *mcpOAuthChallenge
		if (initialize || toolCall) && !explicitAuthorization {
			challenge = mcpResponseOAuthChallenge(response)
		}
		if toolCall && binding.record.Plugin != "" && challenge != nil && challenge.status == http.StatusForbidden {
			// Only this call needs more than the user granted.
			p.owner.requireMcpPermission(binding, oauthToken, challenge)
			answerMcpTool(w, plugin.id, mcpToolPermissionText)
			return
		}
		connectable := !explicitAuthorization && (response.StatusCode == http.StatusUnauthorized || challenge != nil)
		p.owner.requireMcpAuthorization(binding, oauthToken, explicitAuthorization, challenge, connectable)
		http.Error(w, "MCP_AUTH_REQUIRED", http.StatusForbidden)
		return
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		next := response.Header.Get("Mcp-Session-Id")
		p.mu.Lock()
		accepted := true
		if next != "" {
			accepted = len(next) <= 1024 && (binding.upstreamSessions[next] || len(binding.upstreamSessions) < 32) && binding.ctx.Err() == nil
			if accepted {
				binding.upstreamSessions[next] = true
			}
		}
		if r.Method == http.MethodDelete && session != "" {
			delete(binding.upstreamSessions, session)
		}
		p.mu.Unlock()
		if !accepted {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if initialize {
			p.owner.markMcpConfigured(binding.record)
		}
	}
	if response.ContentLength > mcpFrameLimit && !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	for _, name := range []string{"Content-Type", "Mcp-Session-Id", "Mcp-Protocol-Version"} {
		for _, value := range response.Header.Values(name) {
			w.Header().Add(name, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	controller := http.NewResponseController(w)
	if (toolList || toolCall && binding.record.Plugin != "") && response.StatusCode == http.StatusOK {
		events := strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream")
		edit := p.owner.currentRecord(binding.record).permittedTools
		if toolCall {
			edit = func(data []byte) []byte {
				data, challenge := takeMcpToolChallenge(data)
				if challenge != nil {
					p.owner.requireMcpPermission(binding, oauthToken, challenge)
				}
				return data
			}
		}
		if copyMcpAnswer(w, response.Body, events, edit) != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		_ = controller.Flush()
		copyMcpEvents(w, controller, response.Body)
	} else {
		_ = controller.SetWriteDeadline(time.Now().Add(45 * time.Second))
		if count, err := io.Copy(w, io.LimitReader(response.Body, mcpFrameLimit)); err == nil && count == mcpFrameLimit {
			var next [1]byte
			if n, _ := response.Body.Read(next[:]); n > 0 {
				panic(http.ErrAbortHandler)
			}
		}
	}
}

type mcpRequestBody struct {
	mu      sync.Mutex
	reader  bytes.Reader
	release func()
}

func (b *mcpRequestBody) Read(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reader.Read(data)
}

func (b *mcpRequestBody) Close() error {
	b.mu.Lock()
	b.reader = bytes.Reader{}
	b.mu.Unlock()
	// net/http owns this buffer after Do; release it when the transport closes Body.
	b.release()
	return nil
}

func (p *mcpProxy) reserveMcpBody(size int64) (func(), bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.buffered+size > 32<<20 {
		return func() {}, false
	}
	p.buffered += size
	return sync.OnceFunc(func() {
		p.mu.Lock()
		p.buffered -= size
		p.mu.Unlock()
	}), true
}

func (p *mcpProxy) acquire(ctx context.Context, binding *mcpProxyBinding, kind string) bool {
	if kind == "ordinary" && !mcpAcquire(p.requests) {
		if !mcpAcquire(p.queue) {
			return false
		}
		defer mcpRelease(p.queue)
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case p.requests <- struct{}{}:
		case <-ctx.Done():
			return false
		case <-timer.C:
			return false
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if binding.ctx.Err() != nil || ctx.Err() != nil {
		if kind == "ordinary" {
			mcpRelease(p.requests)
		}
		return false
	}
	switch kind {
	case "control":
		if binding.control >= 4 || !mcpAcquire(p.controls) {
			return false
		}
		binding.control++
	case "stream":
		if binding.stream >= 4 || !mcpAcquire(p.streams) {
			return false
		}
		binding.stream++
	default:
		if binding.ordinary >= 4 {
			mcpRelease(p.requests)
			return false
		}
		binding.ordinary++
	}
	return true
}

func (p *mcpProxy) releaseSlot(binding *mcpProxyBinding, kind string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch kind {
	case "control":
		binding.control--
		mcpRelease(p.controls)
	case "stream":
		binding.stream--
		mcpRelease(p.streams)
	default:
		binding.ordinary--
		mcpRelease(p.requests)
	}
}

func mcpAcquire(slot chan struct{}) bool {
	select {
	case slot <- struct{}{}:
		return true
	default:
		return false
	}
}
func mcpRelease(slot chan struct{}) { <-slot }

func copyMcpEvents(w io.Writer, controller *http.ResponseController, source io.Reader) {
	reader := bufio.NewReaderSize(source, 16<<10)
	size := 0
	for {
		data, err := reader.ReadSlice('\n')
		size += len(data)
		if size > mcpFrameLimit {
			return
		}
		_ = controller.SetWriteDeadline(time.Now().Add(45 * time.Second))
		if _, writeErr := w.Write(data); writeErr != nil {
			return
		}
		if len(data) == 1 && data[0] == '\n' || len(data) == 2 && data[0] == '\r' && data[1] == '\n' {
			size = 0
			if controller.Flush() != nil {
				return
			}
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

// upstreamRequest is where a request goes and the headers a plugin's service
// needs, with the limits in force now. A change of access reaches the agents
// that are already running.
func (s *McpSettings) upstreamRequest(record mcpManagedRecord) (string, map[string]string) {
	if record.Plugin == "" {
		return record.Config.URL, nil
	}
	return record.Service.Request(s.currentRecord(record).ReadOnly)
}

func (s *McpSettings) requireMcpAuthorization(binding *mcpProxyBinding, oauthToken string, explicitAuthorization bool, challenge *mcpOAuthChallenge, connectable bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record := binding.record
	current, ok := s.managed[record.ID]
	enabled, _ := current.provider(binding.provider)
	if !ok || !enabled || !mcpConnectionMatches(current, record) {
		return
	}
	// A response to a request sent before sign-in or token refresh must
	// not put the new authorization back into a required state.
	if !explicitAuthorization && current.OAuth != nil && current.OAuth.Token != nil && current.OAuth.Token.AccessToken != oauthToken {
		return
	}
	if challenge != nil {
		current.OAuthChallenge = challenge
		s.managed[record.ID] = current
	}
	state := s.authStates[record.ID]
	if state != "required" && !mcpOAuthClientNeeded(state) && s.authJobs[record.ID].id == "" {
		s.authStates[record.ID] = "required"
		s.emitMcpState(current)
	}
	if connectable {
		s.notifyChatMcpAuthorization(binding, current)
	}
}

// requireMcpPermission notes that a call to a plugin's service needs more than
// the user granted, and asks for it in the Chat. The sign-in is still good, so
// everything it does allow goes on working.
func (s *McpSettings) requireMcpPermission(binding *mcpProxyBinding, oauthToken string, challenge *mcpOAuthChallenge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.managed[binding.record.ID]
	// The user can have granted it since the call was sent.
	if !ok || current.OAuth == nil || current.OAuth.Token == nil || current.OAuth.Token.AccessToken != oauthToken {
		return
	}
	current.OAuthChallenge = challenge
	s.managed[current.ID] = current
	if s.authChanged == nil {
		return
	}
	// Once for the plugin's page, and once for the Chat if it is known.
	state := c.McpAuthorizationResult{ManagedID: current.ID, Name: current.Name, State: "permission", PluginID: current.Plugin}
	s.authChanged(state)
	if binding.scope != (mcpLaunchScope{}) {
		state.ThreadID = binding.scope.threadID
		if binding.scope.sharedProvider {
			state.ProviderInstanceID = binding.provider
		}
		s.authChanged(state)
	}
}

func (s *McpSettings) notifyExpiredMcpAuthorization(binding *mcpProxyBinding) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.managed[binding.record.ID]
	enabled, _ := current.provider(binding.provider)
	if ok && enabled && mcpConnectionMatches(current, binding.record) &&
		s.authStates[current.ID] == "required" {
		s.notifyChatMcpAuthorization(binding, current)
	}
}

func (s *McpSettings) notifyChatMcpAuthorization(binding *mcpProxyBinding, current mcpManagedRecord) {
	if binding.scope == (mcpLaunchScope{}) || s.authChanged == nil {
		return
	}
	state := c.McpAuthorizationResult{ThreadID: binding.scope.threadID, ManagedID: current.ID, Name: current.Name, State: "required", PluginID: current.Plugin, HearthmateID: current.Hearthmate}
	if binding.scope.sharedProvider {
		state.ProviderInstanceID = binding.provider
	}
	s.authChanged(state)
}

func (s *McpSettings) markMcpConfigured(record mcpManagedRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.managed[record.ID]
	if !ok || !mcpConnectionMatches(current, record) || s.authJobs[record.ID].id != "" ||
		current.OAuthChallenge != nil || mcpOAuthClientNeeded(s.authStates[record.ID]) || current.OAuth != nil || current.Verified {
		return
	}
	current.Verified = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.saveManagedAuth(ctx, current); err != nil {
		return
	}
	if s.authStates[record.ID] != "configured" {
		s.authStates[record.ID] = "configured"
		s.emitMcpState(current)
	}
}

func mcpAddressUsable(value string) bool {
	address, err := url.Parse(value)
	return err == nil && address.User == nil && address.Hostname() != "" && (address.Scheme == "http" || address.Scheme == "https")
}
