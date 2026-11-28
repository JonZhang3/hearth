package runtime

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type mcpOAuthFixture struct {
	*httptest.Server
	tokenRequests atomic.Int32
}

func newMcpOAuthFixture(t *testing.T) *mcpOAuthFixture {
	t.Helper()
	fixture := &mcpOAuthFixture{}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+fixture.URL+`/.well-known/oauth-protected-resource/mcp"`)
		w.WriteHeader(http.StatusUnauthorized)
	})
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"resource": fixture.URL + "/mcp", "authorization_servers": []string{fixture.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"issuer": fixture.URL, "authorization_endpoint": fixture.URL + "/authorize",
			"token_endpoint": fixture.URL + "/token", "registration_endpoint": fixture.URL + "/register",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}})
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
		fixture.tokenRequests.Add(1)
		reply(w, map[string]any{"access_token": "fixture-token", "token_type": "Bearer", "expires_in": 3600})
	})
	fixture.Server = httptest.NewServer(mux)
	return fixture
}

func (s *mcpOAuthFixture) openBrowser(authorization string) error {
	target, err := url.Parse(authorization)
	if err != nil || target.Query().Get("code_challenge") == "" {
		return errors.New("OAuth browser URL missing challenge")
	}
	callback, err := url.Parse(target.Query().Get("redirect_uri"))
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: time.Second}
	for _, state := range []string{"forged", target.Query().Get("state")} {
		query := url.Values{"code": {"fixture-code"}, "state": {state}}
		callback.RawQuery = query.Encode()
		response, err := client.Get(callback.String())
		if err != nil {
			return err
		}
		_ = response.Body.Close()
		if state == "forged" && response.StatusCode != 400 || state != "forged" && response.StatusCode != 200 {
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
	fixture := newMcpOAuthFixture(t)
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
