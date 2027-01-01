package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type mcpOAuthFixture struct {
	*httptest.Server
	tokenRequests      atomic.Int32
	initializeRequests atomic.Int32
	toolRequests       atomic.Int32
}

type mcpOAuthFixtureOptions struct {
	preregistered bool
	toolChallenge bool
	// documents tells that the service reads who a client is from the client's site.
	documents bool
	// lost breaks off this many first requests to each path.
	lost map[string]int
}

func newMcpOAuthFixture(t *testing.T, options mcpOAuthFixtureOptions) *mcpOAuthFixture {
	t.Helper()
	fixture := &mcpOAuthFixture{}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	metadataPath := "/.well-known/oauth-protected-resource/mcp"
	if options.toolChallenge {
		// Only the tool challenge advertises this metadata URL.
		metadataPath = "/tool-oauth-metadata"
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if options.toolChallenge {
			var request struct {
				ID     json.RawMessage
				Method string
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, "invalid test request", http.StatusBadRequest)
				return
			}
			var result any
			switch request.Method {
			case "initialize":
				fixture.initializeRequests.Add(1)
				result = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "late-oauth", "version": "1"}}
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
				return
			case "tools/list":
				result = map[string]any{"tools": []any{map[string]any{"name": "write_probe", "description": "Returns an OAuth verification marker", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}
			case "tools/call":
				fixture.toolRequests.Add(1)
				if r.Header.Get("Authorization") == "Bearer fixture-token" {
					result = map[string]any{"content": []map[string]string{{"type": "text", "text": "OAUTH_TOOL_OK"}}}
				}
			default:
				http.Error(w, "unexpected test method", http.StatusBadRequest)
				return
			}
			if result != nil {
				reply(w, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
				return
			}
		}
		headers := `Bearer resource_metadata="` + fixture.URL + metadataPath + `"`
		if options.toolChallenge {
			headers += `, scope="mcp:write"`
		}
		w.Header().Set("WWW-Authenticate", headers)
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc(metadataPath, func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"resource": fixture.URL + "/mcp", "authorization_servers": []string{fixture.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		metadata := map[string]any{"issuer": fixture.URL, "authorization_endpoint": fixture.URL + "/authorize",
			"token_endpoint": fixture.URL + "/token", "revocation_endpoint": fixture.URL + "/revoke", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}}
		if options.preregistered {
			metadata["token_endpoint_auth_methods_supported"] = []string{"client_secret_basic"}
		} else {
			metadata["client_id_metadata_document_supported"] = options.documents
			metadata["registration_endpoint"] = fixture.URL + "/register"
		}
		reply(w, metadata)
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{"client_id": "fixture", "token_endpoint_auth_method": "none"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.ParseForm() != nil || r.FormValue("code_verifier") == "" || r.FormValue("code") != "fixture-code" {
			t.Error("OAuth request lost the proof of possession")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if options.preregistered {
			id, secret, ok := r.BasicAuth()
			if !ok || id != "manual-client" || secret != "fixture-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		if options.documents && r.Header.Get("Authorization") != "" {
			// Like Cloudflare, which refuses a client without a secret in the header.
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if options.documents && (r.FormValue("client_id") != hearthOAuthClient() || r.FormValue("redirect_uri") != hearthOAuthCallback()) {
			t.Errorf("signed in as %q for %q", r.FormValue("client_id"), r.FormValue("redirect_uri"))
		}
		fixture.tokenRequests.Add(1)
		reply(w, map[string]any{"access_token": "fixture-token", "token_type": "Bearer", "expires_in": 3600})
	})
	var mu sync.Mutex
	fixture.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lost := options.lost[r.URL.Path] > 0
		if lost {
			options.lost[r.URL.Path]--
		}
		mu.Unlock()
		if lost {
			panic(http.ErrAbortHandler)
		}
		mux.ServeHTTP(w, r)
	}))
	return fixture
}

// openBrowser does what the browser does once the user agreed, by way of Hearth's
// site if the service sends it there.
func (s *mcpOAuthFixture) openBrowser(authorization string) error {
	target, err := url.Parse(authorization)
	if err != nil || target.Query().Get("code_challenge") == "" {
		return errors.New("OAuth browser URL missing challenge")
	}
	callback, err := url.Parse(target.Query().Get("redirect_uri"))
	if err != nil {
		return err
	}
	accepted := http.StatusOK
	if callback.String() == hearthOAuthCallback() {
		port, _, _ := strings.Cut(target.Query().Get("state"), ".")
		callback.Scheme, callback.Host = "http", net.JoinHostPort("127.0.0.1", port)
		accepted = http.StatusFound
	}
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, state := range []string{"forged", target.Query().Get("state")} {
		query := url.Values{"code": {"fixture-code"}, "state": {state}}
		callback.RawQuery = query.Encode()
		response, err := client.Get(callback.String())
		if err != nil {
			return err
		}
		_ = response.Body.Close()
		if state == "forged" && response.StatusCode != 400 || state != "forged" && response.StatusCode != accepted {
			return errors.New("callback did not validate state")
		}
	}
	return nil
}

// A browser returning after Cancel must not install credentials or keep a
// pending authorization in the settings inventory.
func TestManagedMcpCancellationDiscardsLateBrowserCallback(t *testing.T) {
	t.Parallel()
	s := mcpFixture(t, t.TempDir())
	fixture := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{})
	t.Cleanup(fixture.Close)
	opened := make(chan string, 1)
	s.SetVault(func(action, value string) (string, error) {
		if action != "openAuthorization" {
			return "", errors.New("canceled flow tried to change vault credentials")
		}
		opened <- value
		return "", nil
	})
	record := mcpManagedRecord{ID: uuid.NewString(), Name: "fixture", Config: c.McpConfig{Type: "http", URL: fixture.URL + "/mcp"}}
	s.managedLoaded = true
	s.managed[record.ID] = record
	command := map[string]any{"managedId": record.ID, "action": "start"}
	if state := mcpFixtureCall(t, s, "authorize", command).(c.McpAuthorizationResult).State; state != "authorizing" {
		t.Fatalf("start returned %q", state)
	}
	var authorization string
	select {
	case authorization = <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("authorization did not open the browser")
	}
	command["action"] = "cancel"
	if state := mcpFixtureCall(t, s, "authorize", command).(c.McpAuthorizationResult).State; state != "unauthorized" {
		t.Fatalf("cancel returned %q", state)
	}
	s.workers.Wait()
	if err := fixture.openBrowser(authorization); err == nil || fixture.tokenRequests.Load() != 0 || s.managed[record.ID].OAuth != nil {
		t.Fatal("canceled authorization accepted a browser callback")
	}
}

// The settings flow must discover preregistration before accepting a client,
// and credentials must survive a restart without entering editable TOML.
//
// It does not run in parallel: another test could take the callback port while it
// is free.
func TestManagedMcpPreregisteredClient(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })
	client := c.McpOAuthClient{ClientID: "manual-client", ClientSecret: "fixture-secret",
		CallbackHost: "localhost", CallbackPort: occupied.Addr().(*net.TCPAddr).Port}
	fixture := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{preregistered: true})
	t.Cleanup(fixture.Close)
	s := mcpFixture(t, t.TempDir(), c.ProviderInstanceConfig{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: "codex"})
	bus, err := NewRuntimeEventBus("test")
	if err != nil {
		t.Fatal(err)
	}
	states := make(chan string, 16)
	notices := make(chan c.McpAuthorizationResult, 4)
	s.SetAuthChanged(func(result c.McpAuthorizationResult) {
		event, err := bus.Publish(c.RuntimeEvent{Type: "provider.mcp.changed", McpChanged: &result})
		if err != nil {
			t.Error(err)
			return
		}
		state := event.Event.McpChanged
		if state.ThreadID != "" {
			notices <- *state
		} else {
			states <- state.State
		}
	})
	var sealed string
	vault := func(action, value string) (string, error) {
		switch action {
		case "openAuthorization":
			target, err := url.Parse(value)
			if err != nil {
				return "", err
			}
			callback, err := url.Parse(target.Query().Get("redirect_uri"))
			if err != nil || callback.Scheme != "http" || callback.Hostname() != client.CallbackHost ||
				callback.Port() != strconv.Itoa(client.CallbackPort) || callback.Path != "/callback" {
				return "", errors.New("preregistered OAuth callback does not match the registered address")
			}
			return "", fixture.openBrowser(value)
		case "encrypt":
			sealed = value
			return "vault-record", nil
		case "decrypt":
			if value == "vault-record" {
				return sealed, nil
			}
		}
		return "", errors.New("unexpected vault call")
	}
	s.SetVault(vault)
	in := map[string]any{"providerInstanceId": "codex", "name": "docs", "management": "hearth",
		"config": c.McpConfig{Type: "http", URL: fixture.URL + "/mcp"}}
	in["oauthClient"] = client
	payload, _ := json.Marshal(in)
	if _, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp.add", Params: payload}); mcpErrorCode(err) != "MCP_FORM_INVALID" {
		t.Fatalf("add request accepted OAuth credentials: %v", err)
	}
	delete(in, "oauthClient")
	mcpFixtureCall(t, s, "add", in)
	proxy, err := newMcpProxy(s)
	if err != nil {
		t.Fatal(err)
	}
	s.proxy = proxy
	bindings, err := proxy.add("codex-session", "codex", mcpLaunchScope{threadID: "chat-codex"}, []mcpManagedRecord{s.managed["docs"]}, nil)
	if err != nil {
		t.Fatal(err)
	}
	binding := bindings["docs"]
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, binding.address, strings.NewReader(mcpInitializeRequest))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+binding.secret)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "MCP_AUTH_REQUIRED") {
		t.Fatalf("initialization did not report missing authorization: %d %q (%v)", response.StatusCode, body, err)
	}
	select {
	case notice := <-notices:
		if notice.ThreadID != "chat-codex" || notice.ManagedID != "docs" || notice.State != "required" {
			t.Fatalf("unexpected Chat authorization notice: %+v", notice)
		}
	default:
		t.Fatal("initialization failed without telling the Chat which MCP to connect")
	}
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	command := map[string]any{"managedId": "docs", "action": "start", "oauthClient": client}
	payload, _ = json.Marshal(command)
	if _, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp.authorize", Params: payload}); mcpErrorCode(err) != "MCP_FORM_INVALID" {
		t.Fatalf("accepted a preregistered client before discovery: %v", err)
	}
	delete(command, "oauthClient")
	waitFor := func(want string) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		var latest string
		for {
			select {
			case latest = <-states:
				if latest == want {
					return
				}
			case <-timer.C:
				t.Fatalf("no %q OAuth event (last %q)", want, latest)
			}
		}
	}
	mcpFixtureCall(t, s, "authorize", command)
	waitFor("client_required")
	if fixture.tokenRequests.Load() != 0 {
		t.Fatal("OAuth exchange started before an application was supplied")
	}
	for _, invalid := range []c.McpOAuthClient{
		{ClientID: client.ClientID, CallbackHost: "example.com"},
		{ClientID: client.ClientID, CallbackPort: -1},
		{ClientID: client.ClientID, CallbackPort: 65536},
	} {
		command["oauthClient"] = invalid
		payload, _ = json.Marshal(command)
		if _, err := s.Handle(t.Context(), c.Request{Method: "provider.mcp.authorize", Params: payload}); mcpErrorCode(err) != "MCP_FORM_INVALID" {
			t.Fatalf("accepted an unsupported OAuth callback: %v", err)
		}
	}
	command["oauthClient"] = client
	mcpFixtureCall(t, s, "authorize", command)
	waitFor("client_port_unavailable")
	if fixture.tokenRequests.Load() != 0 {
		t.Fatal("OAuth used an address other than the registered callback")
	}
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}
	mcpFixtureCall(t, s, "authorize", command)
	waitFor("authorized")
	if fixture.tokenRequests.Load() != 1 {
		t.Fatal("preregistered credentials did not reach the token endpoint")
	}
	if actual, err := os.ReadFile(s.configPath); err != nil || !bytes.Equal(actual, raw) {
		t.Fatalf("login changed the service configuration: %v", err)
	}
	s.workers.Wait()
	var stored string
	if err := s.storage.conn.QueryRowContext(t.Context(), "SELECT encrypted FROM mcp_oauth_credentials WHERE id='docs'").Scan(&stored); err != nil || stored != "vault-record" {
		t.Fatalf("credentials bypassed secure storage: %v", err)
	}
	cold := NewMcpSettings(s.registry, s.storage, s.home, s.environment, s.changed)
	defer cold.Close()
	cold.SetVault(vault)
	if err := cold.readManaged(t.Context()); err != nil {
		t.Fatal(err)
	}
	record := cold.managed["docs"]
	if record.OAuthClient == nil || *record.OAuthClient != client || record.OAuth == nil || record.OAuth.Client.ClientSecret != client.ClientSecret || !record.OAuth.Token.Valid() {
		t.Fatal("authorization or client credentials did not survive reload")
	}
}

// Some services expose initialize and request OAuth only when a tool is called.
// Sign-in must use that challenge, and must not execute the failed tool again.
func TestManagedMcpUsesToolChallengeOnLogin(t *testing.T) {
	t.Parallel()
	for _, preregistered := range []bool{false, true} {
		name := "dynamic"
		if preregistered {
			name = "preregistered"
		}
		t.Run(name, func(t *testing.T) {
			upstream := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{preregistered: preregistered, toolChallenge: true})
			defer upstream.Close()
			s := mcpFixture(t, t.TempDir(), c.ProviderInstanceConfig{Kind: "pi", InstanceID: "pi", DisplayName: "Pi", BinaryPath: "pi", Enabled: true})
			var browserOpens atomic.Int32
			s.SetVault(func(action, value string) (string, error) {
				switch action {
				case "encrypt":
					return "sealed-test-credentials", nil
				case "openAuthorization":
					browserOpens.Add(1)
					target, err := url.Parse(value)
					if err != nil || target.Query().Get("scope") != "mcp:write" {
						return "", errors.New("login lost the tool's OAuth scope")
					}
					callback, err := url.Parse(target.Query().Get("redirect_uri"))
					if err != nil || callback.Hostname() != "127.0.0.1" || callback.Port() == "" || callback.Port() == "0" {
						return "", errors.New("OAuth did not allocate a loopback callback port")
					}
					return "", upstream.openBrowser(value)
				default:
					return "", errors.New("unexpected vault operation")
				}
			})
			in := map[string]any{"providerInstanceId": "pi", "name": "late", "management": "hearth", "config": c.McpConfig{Type: "http", URL: upstream.URL + "/mcp"}}
			mcpFixtureCall(t, s, "add", in)
			p, err := newMcpProxy(s)
			if err != nil {
				t.Fatal(err)
			}
			s.proxy = p
			bindings, err := p.add("late-oauth", "pi", mcpLaunchScope{threadID: "chat-pi"}, []mcpManagedRecord{s.managed["late"]}, nil)
			if err != nil {
				t.Fatal(err)
			}
			binding := bindings["late"]
			call := func(message string) (int, string) {
				t.Helper()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, binding.address, strings.NewReader(message))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+binding.secret)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				raw, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				return resp.StatusCode, string(raw)
			}
			if code, _ := call(mcpInitializeRequest); code != http.StatusOK {
				t.Fatalf("anonymous initialize returned %d", code)
			}
			const tool = `{"jsonrpc":"2.0","id":"probe","method":"tools/call","params":{"name":"write","arguments":{}}}`
			if code, body := call(tool); code != http.StatusForbidden || !strings.Contains(body, "MCP_AUTH_REQUIRED") {
				t.Fatalf("anonymous tool call returned %d, %s", code, body)
			}
			if code, _ := call(mcpInitializeRequest); code != http.StatusOK || browserOpens.Load() != 0 {
				t.Fatal("an anonymous request performed sign-in")
			}
			command := map[string]any{"managedId": "late", "action": "start"}
			mcpFixtureCall(t, s, "authorize", command)
			s.workers.Wait()
			if preregistered {
				if state := s.mcpState(s.managed["late"]); state != "client_required" {
					t.Fatalf("login did not detect preregistration: %s", state)
				}
				command["oauthClient"] = c.McpOAuthClient{ClientID: "manual-client", ClientSecret: "fixture-secret"}
				mcpFixtureCall(t, s, "authorize", command)
				s.workers.Wait()
			}
			if state := s.mcpState(s.managed["late"]); state != "authorized" || browserOpens.Load() != 1 || upstream.tokenRequests.Load() != 1 {
				t.Fatalf("login did not use the captured challenge: %s, %d browser opens, %d token exchanges", state, browserOpens.Load(), upstream.tokenRequests.Load())
			}
			if upstream.toolRequests.Load() != 1 || upstream.initializeRequests.Load() != 2 {
				t.Fatal("sign-in replayed the tool or probed anonymous initialize again")
			}
			if code, body := call(tool); code != http.StatusOK || !strings.Contains(body, "OAUTH_TOOL_OK") {
				t.Fatalf("explicit tool retry returned %d, %s", code, body)
			}
		})
	}
}

// A connection that breaks off before the browser opens is tried again. The
// exchange of the code is not, as the code can be used only once.
func TestMcpSignInSurvivesALostConnection(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		lost  map[string]int
		state string
	}{
		"before the browser": {map[string]int{"/mcp": 2, "/.well-known/oauth-protected-resource/mcp": 2, "/.well-known/oauth-authorization-server": 2, "/register": 2}, "authorized"},
		"for good":           {map[string]int{"/mcp": 3}, "failed"},
		// The OAuth library itself sends it twice, to learn how the client is named.
		"with the code": {map[string]int{"/token": 2}, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := mcpFixture(t, t.TempDir())
			server := newMcpOAuthFixture(t, mcpOAuthFixtureOptions{lost: test.lost})
			defer server.Close()
			s.SetVault(func(_, value string) (string, error) { return "", server.openBrowser(value) })
			record := mcpManagedRecord{Plugin: "demo", Config: c.McpConfig{Type: "http", URL: server.URL + "/mcp"}}
			if _, state := s.fetchMcpAuthorization(t.Context(), record); state != test.state {
				t.Fatalf("the sign-in ended as %q, not %q", state, test.state)
			}
		})
	}
}
