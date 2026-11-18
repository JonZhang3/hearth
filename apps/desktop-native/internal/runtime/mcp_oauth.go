package runtime

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

type mcpOAuthSession struct {
	Client oauth2.Config `json:"client"`
	Token  *oauth2.Token `json:"token"`
}

// UnmarshalJSON also restores tokens held in an Electron-owned decrypted v10
// record. Discovery and redirect metadata remain private to the Runtime.
func (session *mcpOAuthSession) UnmarshalJSON(raw []byte) error {
	type own mcpOAuthSession
	var parsed struct {
		own
		Tokens       *oauth2.Token `json:"tokens"`
		ExpiresAt    int64         `json:"expiresAt"`
		LegacyClient struct {
			ID         string `json:"client_id"`
			Secret     string `json:"client_secret"`
			AuthMethod string `json:"token_endpoint_auth_method"`
		} `json:"-"`
		Discovery struct {
			Metadata struct {
				TokenEndpoint string `json:"token_endpoint"`
			} `json:"authorizationServerMetadata"`
		} `json:"discovery"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return err
	}
	*session = mcpOAuthSession(parsed.own)
	if session.Token != nil || parsed.Tokens == nil {
		return nil
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	_ = json.Unmarshal(fields["client"], &parsed.LegacyClient)
	session.Token = parsed.Tokens
	if parsed.ExpiresAt > 0 {
		session.Token.Expiry = time.UnixMilli(parsed.ExpiresAt)
	}
	session.Client.ClientID, session.Client.ClientSecret = parsed.LegacyClient.ID, parsed.LegacyClient.Secret
	session.Client.Endpoint.TokenURL = parsed.Discovery.Metadata.TokenEndpoint
	switch parsed.LegacyClient.AuthMethod {
	case "client_secret_basic":
		session.Client.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
	case "none", "client_secret_post":
		session.Client.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	return nil
}

func (s *McpSettings) cancelMcpAuth(id string) {
	if job := s.authJobs[id]; job.id != "" {
		job.cancel()
		delete(s.authJobs, id)
	}
}

func (s *McpSettings) authorizeManaged(ctx context.Context, in mcpSettingsInput) (c.McpAuthorizationResult, error) {
	result := c.McpAuthorizationResult{ManagedID: in.ManagedID}
	if !mcpUUID(in.ManagedID) {
		return result, mcpError("MCP_FORM_INVALID")
	}
	loadErr := s.readManaged(ctx)
	record, ok := s.managed[in.ManagedID]
	if !ok && loadErr != nil {
		return result, loadErr
	}
	if !ok {
		return result, mcpError("MCP_EDIT_EXPIRED")
	}
	switch in.Action {
	case "start":
		if s.vault == nil {
			return result, mcpError("MCP_SECURE_STORAGE_UNAVAILABLE")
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
				s.runMcpAuthorization(authCtx, record, job.id)
			})
		}
	case "cancel":
		s.cancelMcpAuth(record.ID)
	case "revoke":
		s.cancelMcpAuth(record.ID)
		record.OAuth, record.Verified, record.AuthGeneration = nil, false, uuid.NewString()
		record.Revision = uuid.NewString()
		if err := s.saveManaged(ctx, record); err != nil {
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
func (s *McpSettings) runMcpAuthorization(ctx context.Context, record mcpManagedRecord, jobID string) {
	credentials, state := s.fetchMcpAuthorization(ctx, record)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.authJobs[record.ID].id != jobID {
		return
	}
	delete(s.authJobs, record.ID)
	current, ok := s.managed[record.ID]
	if !ok || !mcpConnectionMatches(current, record) {
		return
	}
	if state == "authorized" || state == "configured" {
		if credentials != nil {
			current.OAuth = credentials
		}
		current.Verified = true
		saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := s.saveManaged(saveCtx, current)
		cancel()
		if err != nil {
			state = "failed"
		}
	}
	if state == "failed" && current.OAuth != nil {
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
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address.String(), strings.NewReader(mcpInitializeRequest))
	if err != nil {
		return nil, "failed"
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range record.Config.Headers {
		request.Header.Set(name, value)
	}
	resp, err := client.Do(request)
	if err != nil {
		return nil, "failed"
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_ = resp.Body.Close()
		if session := resp.Header.Get("Mcp-Session-Id"); session != "" {
			cleanup, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(cleanup, http.MethodDelete, address.String(), nil)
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
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return nil, "failed"
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(strings.NewReader(""))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, "failed"
	}
	defer func() { _ = listener.Close() }()
	redirect := "http://" + listener.Addr().String() + "/oauth/" + rand.Text()
	var credentials *mcpOAuthSession
	options := &auth.AuthorizationCodeHandlerConfig{
		RedirectURL: redirect, Client: client, RequestRefreshToken: true, AcceptUnadvertisedIss: true,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			return s.mcpAuthorizationCallback(ctx, listener, redirect, args.URL)
		},
		NewTokenSource: func(_ context.Context, config *oauth2.Config, token *oauth2.Token) (oauth2.TokenSource, error) {
			if token.AccessToken == "" || !strings.EqualFold(token.Type(), "Bearer") {
				return nil, errors.New("OAuth token is unsupported")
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
	}
	handler, err := auth.NewAuthorizationCodeHandler(options)
	if err != nil {
		return nil, "failed"
	}
	if err = handler.Authorize(ctx, request, resp); err != nil {
		if record.OAuthClient == nil && strings.Contains(err.Error(), "no configured client registration methods") {
			return nil, "client_required"
		}
		return nil, "failed"
	}
	if credentials == nil {
		return nil, "failed"
	}
	return credentials, "authorized"
}

const mcpInitializeRequest = `{"jsonrpc":"2.0","id":"hearth-discovery","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"Hearth","version":"1"}}}`

func (s *McpSettings) mcpAuthorizationCallback(ctx context.Context, listener net.Listener, redirect, authorization string) (*auth.AuthorizationResult, error) {
	address, err := url.Parse(authorization)
	if err != nil || !mcpSecureURL(address) {
		return nil, errors.New("OAuth authorization URL is invalid")
	}
	state := address.Query().Get("state")
	local, _ := url.Parse(redirect)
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
		if code == "" {
			http.Error(w, "Authorization canceled", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "Authorization received. You can return to Hearth.")
		}
		_ = http.NewResponseController(w).Flush()
		result <- &auth.AuthorizationResult{Code: code, State: candidate, Iss: query.Get("iss")}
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
		}
		return nil, errors.New("OAuth endpoint is unavailable")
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
	if _, present := record.Providers[provider]; !ok || !present || !mcpConnectionMatches(record, binding) {
		return "", mcpError("MCP_AUTH_REQUIRED")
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
		if s.authStates[id] != "required" {
			s.authStates[id] = "required"
			s.emitMcpState(record)
		}
		return "", mcpError("MCP_AUTH_REQUIRED")
	}
	client := mcpOAuthHTTPClient(mcpIsLoopback(address.Hostname()))
	defer client.CloseIdleConnections()
	token, err := session.Client.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, client), session.Token).Token()
	if err != nil || !strings.EqualFold(token.Type(), "Bearer") {
		if s.authStates[id] != "required" {
			s.authStates[id] = "required"
			s.emitMcpState(record)
		}
		return "", mcpError("MCP_AUTH_REQUIRED")
	}
	record.OAuth = &mcpOAuthSession{Client: session.Client, Token: token}
	if err = s.saveManaged(ctx, record); err != nil {
		return "", err
	}
	delete(s.authStates, id)
	s.emitMcpState(record)
	return token.AccessToken, nil
}

func mcpConnectionMatches(current, binding mcpManagedRecord) bool {
	return current.AuthGeneration == binding.AuthGeneration && mcpConfigEquals(current.Config, binding.Config) && mcpSameOAuth(current.OAuthClient, binding.OAuthClient)
}
