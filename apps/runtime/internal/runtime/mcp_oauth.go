package runtime

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/JonZhang3/hearth/internal/deployment"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// hearthOAuthClient is what Hearth is called at a service that reads who a
// client is from the client's own site: the address of a file of apps/web. The
// sign-ins belong to this address, so a change ends them. Only the desktop uses
// it: another part of Hearth that keeps sign-ins itself needs one of its own.
func hearthOAuthClient() string { return deployment.SiteURL + "/oauth/desktop/client.json" }

// hearthOAuthCallback is where a service sends the browser after a sign-in to a
// plugin, so that its consent page shows Hearth's domain. The site sends the
// browser on to the port of this computer that the state begins with, see
// apps/web/src/routes/oauth.desktop.callback.ts. Without such a state it shows a
// page that leads back to the app.
func hearthOAuthCallback() string { return deployment.SiteURL + "/oauth/desktop/callback" }

type mcpOAuthSession struct {
	Client oauth2.Config `json:"client"`
	Token  *oauth2.Token `json:"token"`
}

// An upstream OAuth challenge is retained in memory for explicit sign-in.
// No request, upstream response body, or per-session header is retained.
type mcpOAuthChallenge struct {
	status  int
	headers []string
}

func mcpResponseOAuthChallenge(resp *http.Response) *mcpOAuthChallenge {
	headers := resp.Header.Values("WWW-Authenticate")
	size := 0
	for _, value := range headers {
		size += len(value)
	}
	if size > 16<<10 {
		return nil
	}
	challenges, err := oauthex.ParseWWWAuthenticate(headers)
	if err != nil {
		return nil
	}
	for _, challenge := range challenges {
		if challenge.Scheme == "bearer" && (resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden && challenge.Params["error"] == "insufficient_scope") {
			return &mcpOAuthChallenge{status: resp.StatusCode, headers: slices.Clone(headers)}
		}
	}
	return nil
}

func (s *McpSettings) cancelMcpAuth(id string) {
	if job := s.authJobs[id]; job.id != "" {
		job.cancel()
		delete(s.authJobs, id)
	}
}

func mcpOAuthClientNeeded(state string) bool {
	return state == "client_required" || state == "client_failed" || state == "client_port_unavailable"
}

func (s *McpSettings) authorizeManaged(ctx context.Context, in mcpSettingsInput) (c.McpAuthorizationResult, error) {
	result := c.McpAuthorizationResult{ManagedID: in.ManagedID}
	if in.ManagedID == "" {
		return result, mcpError("MCP_FORM_INVALID")
	}
	loadErr := s.readManaged(ctx)
	record, ok := s.managed[in.ManagedID]
	if !ok && loadErr != nil {
		return result, loadErr
	}
	if !ok || record.Plugin != "" { // The page of a plugin signs in to it.
		return result, mcpError("MCP_EDIT_EXPIRED")
	}
	if record.Hearthmate != "" {
		if state, _ := s.hindrance(record, s.environment()); state != "" {
			return result, mcpError("MCP_EDIT_EXPIRED") // The page shows what is missing.
		}
	}
	switch in.Action {
	case "start":
		if s.vault == nil {
			return result, mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
		}
		client, err := readMcpOAuthClient(in.OAuthClient)
		if err != nil {
			return result, err
		}
		if client != nil && !mcpOAuthClientNeeded(s.authStates[record.ID]) {
			return result, mcpError("MCP_FORM_INVALID")
		}
		if s.authJobs[record.ID].id == "" {
			if len(s.authJobs) >= 8 {
				return result, mcpError("MCP_LIMIT_EXCEEDED")
			}
			authCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			job := mcpAuthJob{uuid.NewString(), cancel}
			s.authJobs[record.ID] = job
			s.workers.Go(func() {
				defer cancel()
				s.runMcpAuthorization(authCtx, record, job.id, client)
			})
		}
	case "cancel":
		s.cancelMcpAuth(record.ID)
	case "revoke":
		s.cancelMcpAuth(record.ID)
		record.OAuth, record.OAuthChallenge, record.Verified, record.AuthGeneration = nil, nil, false, uuid.NewString()
		if err := s.saveManagedAuth(ctx, record); err != nil {
			return result, err
		}
		if s.proxy != nil {
			s.proxy.removeRecord(record.ID)
		}
		delete(s.authStates, record.ID)
	default:
		return result, mcpError("MCP_FORM_INVALID")
	}
	result.Name, result.State = record.Name, s.mcpState(record)
	s.emitMcpState(record)
	return result, nil
}

// Authorization is an explicit connection probe and never replays a tool request.
func (s *McpSettings) runMcpAuthorization(ctx context.Context, record mcpManagedRecord, jobID string, client *c.McpOAuthClient) {
	candidate := record
	if client != nil {
		candidate.OAuthClient = client
	}
	credentials, state := s.fetchMcpAuthorization(ctx, candidate)
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.readManaged(ctx)
	if s.authJobs[record.ID].id != jobID {
		return
	}
	delete(s.authJobs, record.ID)
	current, ok := s.managed[record.ID]
	if !ok || !mcpConnectionMatches(current, record) {
		return
	}
	// A concurrent tool can discover a challenge during an anonymous probe.
	if state == "configured" && current.OAuthChallenge != nil {
		state = "required"
	}
	if state == "authorized" || state == "configured" {
		if credentials != nil {
			if current.OAuth != nil && !core.SameValue(current.OAuthClient, candidate.OAuthClient) {
				current.AuthGeneration = uuid.NewString()
			}
			current.OAuth = credentials
			current.OAuthChallenge = nil
			current.OAuthClient = candidate.OAuthClient
		}
		current.Verified = true
		saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := s.saveManagedAuth(saveCtx, current)
		cancel()
		if err != nil {
			state = "failed"
			current = s.managed[record.ID]
		}
	}
	if state == "failed" && candidate.OAuthClient != nil {
		s.authStates[current.ID] = "client_failed"
	} else if state == "failed" && current.OAuth != nil {
		delete(s.authStates, current.ID)
	} else {
		s.authStates[record.ID] = state
	}
	s.emitMcpState(current)
}

func (s *McpSettings) fetchMcpAuthorization(ctx context.Context, record mcpManagedRecord) (*mcpOAuthSession, string) {
	address, err := url.Parse(record.Config.URL)
	if err != nil || address.User != nil || !mcpSecureURL(address) {
		return nil, "failed"
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(address.Hostname()))
	defer client.CloseIdleConnections()
	retry := &mcpRetryTransport{Transport: client.Transport.(*http.Transport)}
	client.Transport = retry
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address.String(), strings.NewReader(mcpInitializeRequest))
	if err != nil {
		return nil, "failed"
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if err := mcpUpstreamHeaders(request, &mcpProxyBinding{record: record, env: s.environment()}); err != nil {
		return nil, "failed"
	}
	var resp *http.Response
	if challenge := record.OAuthChallenge; challenge != nil {
		// The SDK only needs the protected resource URL and the original
		// challenge to discover OAuth. Sending initialize here can succeed
		// anonymously and conceal the authentication required by tools.
		resp = &http.Response{
			StatusCode: challenge.status,
			Header:     http.Header{"Www-Authenticate": slices.Clone(challenge.headers)},
			Body:       http.NoBody,
		}
	} else {
		var state string
		resp, state = probeMcpAuthorization(ctx, client, request)
		if resp == nil {
			return nil, state
		}
	}
	host, port := "127.0.0.1", 0
	path := "/oauth/" + rand.Text()
	// Only the services of plugins are known to accept a callback on a domain. The
	// administrator of another service may have to allow each domain first.
	// A Runtime that was not built by the packaging scripts has no site.
	relayed := deployment.SiteURL != "" && record.Plugin != "" && record.OAuthClient == nil
	if relayed {
		path = "/oauth/desktop/callback"
	} else if record.OAuthClient != nil {
		// Preregistered clients need a stable callback path. Only the advertised host is configurable.
		path = "/callback"
		port = record.OAuthClient.CallbackPort
		if record.OAuthClient.CallbackHost == "localhost" {
			host = "localhost"
		}
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if port != 0 {
			return nil, "client_port_unavailable"
		}
		return nil, "failed"
	}
	defer func() { _ = listener.Close() }()
	local := "http://" + net.JoinHostPort(host, strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)) + path
	redirect := local
	if relayed {
		redirect = hearthOAuthCallback()
	}
	var credentials *mcpOAuthSession
	options := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL: redirect, Client: client, RequestRefreshToken: true, AcceptUnadvertisedIss: true,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			retry.stopped.Store(true) // The code that comes back can be used only once.
			return s.mcpAuthorizationCallback(ctx, listener, local, args.URL, relayed)
		},
		NewTokenSource: func(_ context.Context, config *oauth2.Config, token *oauth2.Token) (oauth2.TokenSource, error) {
			if token.AccessToken == "" || !strings.EqualFold(token.Type(), "Bearer") {
				return nil, errors.New("OAuth token is unsupported")
			}
			if config.ClientID == hearthOAuthClient() {
				// It has no secret, so its name goes into the request itself. The SDK
				// leaves that open, and each renewal would try the wrong way first.
				config.Endpoint.AuthStyle = oauth2.AuthStyleInParams
			}
			credentials = &mcpOAuthSession{Client: *config, Token: token}
			return oauth2.StaticTokenSource(token), nil
		},
	}
	if record.OAuthClient != nil {
		manual := record.OAuthClient
		options.PreregisteredClient = &oauthex.ClientCredentials{ClientID: manual.ClientID}
		if manual.ClientSecret != "" {
			options.PreregisteredClient.ClientSecretAuth = &oauthex.ClientSecretAuth{ClientSecret: manual.ClientSecret}
		}
		if manual.Scope != "" {
			options.ScopeFilter = func([]string) []string { return strings.Fields(manual.Scope) }
		}
	} else {
		options.DynamicClientRegistrationConfig = &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Hearth", RedirectURIs: []string{redirect}, GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		}}
		if relayed {
			// Preferred over a registration where the service supports it.
			options.ClientIDMetadataDocumentConfig = &auth.ClientIDMetadataDocumentConfig{URL: hearthOAuthClient()}
		}
	}
	handler, err := auth.NewAuthorizationCodeHandler(options)
	if err != nil {
		return nil, "failed"
	}
	if err = handler.Authorize(ctx, request, resp); err != nil {
		if record.OAuthClient == nil && strings.Contains(err.Error(), "no configured client registration methods") {
			return nil, "client_required"
		}
		if refused := (*oauth2.RetrieveError)(nil); errors.As(err, &refused) {
			// Its text can hold the whole answer to a request for tokens.
			err = fmt.Errorf("no token: %s %s", refused.Response.Status, refused.ErrorCode)
		}
		log.Printf("Sign in to %s: %v", address.Host, err)
		return nil, "failed"
	}
	if credentials == nil {
		return nil, "failed"
	}
	return credentials, "authorized"
}

func probeMcpAuthorization(ctx context.Context, client *http.Client, request *http.Request) (*http.Response, string) {
	resp, err := client.Do(request)
	if err != nil {
		log.Printf("Sign in to %s: %v", request.URL.Host, err)
		return nil, "failed"
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if session := resp.Header.Get("Mcp-Session-Id"); session != "" {
			cleanup, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(cleanup, http.MethodDelete, request.URL.String(), nil)
			if err == nil {
				req.Header = request.Header.Clone()
				req.Header.Set("Mcp-Session-Id", session)
				response, err := client.Do(req)
				if err == nil {
					_ = response.Body.Close()
				}
			}
		}
		return nil, "configured"
	}
	if _, explicitAuthorization := request.Header["Authorization"]; explicitAuthorization ||
		resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return nil, "failed"
	}
	resp.Body = http.NoBody
	return resp, ""
}

const mcpInitializeRequest = `{"jsonrpc":"2.0","id":"hearth-discovery","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"Hearth","version":"1"}}}`

// mcpAuthorizationCallback opens the service's sign-in page and waits for the
// browser to come back to callback, which listener serves. For a relayed sign-in the
// browser comes by way of Hearth's site, and goes back there for its last page.
func (s *McpSettings) mcpAuthorizationCallback(ctx context.Context, listener net.Listener, callback, authorization string, relayed bool) (*auth.AuthorizationResult, error) {
	address, err := url.Parse(authorization)
	if err != nil || !mcpSecureURL(address) {
		return nil, errors.New("OAuth authorization URL is invalid")
	}
	requested := address.Query().Get("state")
	local, _ := url.Parse(callback)
	state := requested
	if relayed && state != "" {
		// The site learns the port from the state, the one value that the service
		// returns unchanged.
		state = local.Port() + "." + state
		query := address.Query()
		query.Set("state", state)
		address.RawQuery = query.Encode()
		authorization = address.String()
	}
	var used atomic.Bool
	result := make(chan *auth.AuthorizationResult, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet || r.Host != local.Host || r.URL.Path != local.Path {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		candidate := query.Get("state")
		if state == "" || len(query["state"]) != 1 || len(query["code"]) > 1 || subtle.ConstantTimeCompare([]byte(state), []byte(candidate)) != 1 {
			http.Error(w, "Invalid authorization response", http.StatusBadRequest)
			return
		}
		code := query.Get("code")
		if (code == "" && query.Get("error") == "") || used.Swap(true) {
			http.Error(w, "Authorization response unavailable", http.StatusConflict)
			return
		}
		if relayed {
			http.Redirect(w, r, hearthOAuthCallback(), http.StatusFound)
		} else if code == "" {
			http.Error(w, "Authorization canceled", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "Authorization received. You can return to Hearth.")
		}
		_ = http.NewResponseController(w).Flush()
		result <- &auth.AuthorizationResult{Code: code, State: requested, Iss: query.Get("iss")}
	})}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()
	if _, err = s.vault("openAuthorization", authorization); err != nil {
		return nil, err
	}
	select {
	case value := <-result:
		if value.Code == "" {
			return nil, errors.New("OAuth authorization canceled")
		}
		return value, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func mcpIsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func mcpSecureURL(address *url.URL) bool {
	return address != nil && address.Hostname() != "" && address.User == nil &&
		(address.Scheme == "https" || address.Scheme == "http" && mcpIsLoopback(address.Hostname()))
}

// mcpRetryTransport sends a request again when its connection fails or breaks off,
// until stopped. Only requests that may arrive twice can go through it before then.
type mcpRetryTransport struct {
	*http.Transport
	stopped atomic.Bool
}

func (t *mcpRetryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	const attempts = 3
	for attempt := 1; ; attempt++ {
		resp, err := t.Transport.RoundTrip(request)
		if err == nil || attempt == attempts || t.stopped.Load() || request.Body != nil && request.GetBody == nil {
			return resp, err
		}
		select {
		case <-request.Context().Done():
			return nil, err
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
		request = request.Clone(request.Context())
		if request.GetBody != nil {
			if request.Body, err = request.GetBody(); err != nil {
				return nil, err
			}
		}
	}
}

func mcpOAuthHTTPClient(allowLoopback bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 8
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Timeout: 5 * time.Second}
		unavailable := errors.New("OAuth endpoint is unavailable")
		for _, ip := range addresses {
			ip = ip.Unmap()
			valid := ip.IsGlobalUnicast() && !ip.IsPrivate() && !mcpCarrierNAT.Contains(ip) || allowLoopback && ip.IsLoopback()
			if !valid {
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			unavailable = err
		}
		return nil, unavailable
	}
	return &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var mcpCarrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func (s *McpSettings) managedMcpToken(ctx context.Context, binding mcpManagedRecord, provider string) (string, error) {
	// The single record owner serializes refresh and prevents credentials from
	// being written back after revocation, replacement, or Provider detach.
	s.mu.Lock()
	defer s.mu.Unlock()
	id := binding.ID
	record, ok := s.managed[id]
	_, present := record.provider(provider)
	current := ok && present && mcpConnectionMatches(record, binding)
	if !current {
		// An in-flight binding retains its original endpoint and credentials.
		// Explicit revocation cancels the binding in the proxy.
		record = binding
	}
	session := record.OAuth
	if session == nil || session.Token == nil {
		return "", nil
	}
	if session.Token.Valid() {
		return session.Token.AccessToken, nil
	}
	address, err := url.Parse(record.Config.URL)
	if err != nil {
		return "", mcpError("MCP_AUTH_REQUIRED")
	}
	endpoint, err := url.Parse(session.Client.Endpoint.TokenURL)
	if err != nil || !mcpSecureURL(endpoint) {
		if current && s.authStates[id] != "required" {
			s.authStates[id] = "required"
			s.emitMcpState(record)
		}
		return "", mcpError("MCP_AUTH_REQUIRED")
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(address.Hostname()))
	defer client.CloseIdleConnections()
	token, err := session.Client.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client), session.Token).Token()
	if mcpRefreshUnavailable(err) {
		return "", mcpError("MCP_OPERATION_FAILED")
	}
	if err != nil || !strings.EqualFold(token.Type(), "Bearer") {
		if current && s.authStates[id] != "required" {
			s.authStates[id] = "required"
			s.emitMcpState(record)
		}
		return "", mcpError("MCP_AUTH_REQUIRED")
	}
	if !current {
		return token.AccessToken, nil
	}
	record.OAuth = &mcpOAuthSession{Client: session.Client, Token: token}
	if err = s.saveManagedAuth(ctx, record); err != nil {
		return "", err
	}
	delete(s.authStates, id)
	s.emitMcpState(record)
	return token.AccessToken, nil
}

// mcpRefreshUnavailable reports whether a token could not be renewed for a reason
// that says nothing about the sign-in, such as a lost network connection.
func mcpRefreshUnavailable(err error) bool {
	var network *url.Error
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && refused.Response != nil {
		status := refused.Response.StatusCode
		return status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout
	}
	return errors.As(err, &network)
}

func mcpConnectionMatches(current, binding mcpManagedRecord) bool {
	return current.AuthGeneration == binding.AuthGeneration && mcpConfigEquals(current.Config, binding.Config)
}
