package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Invalid app-server identity fields must fail discovery instead of falsely
// claiming authentication; a bad response must not poison later valid requests.
func TestAccountProtocolRejectsMalformedAuthenticationMetadata(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	set := func(raw string) {
		t.Helper()
		var result json.RawMessage
		if err := client.Request(ctx, "fixture/account", json.RawMessage(raw), &result); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`null`, `[]`, `{"requiresOpenaiAuth":null}`, `{"requiresOpenaiAuth":"true"}`, `{"account":[]}`, `{"account":{"type":null}}`, `{"account":{"email":null}}`, `{"account":{"planType":null}}`, `{"account":{"type":7}}`} {
		set(raw)
		if auth, err := client.Account(ctx); err == nil || auth.Status == "authenticated" {
			t.Fatalf("malformed authentication accepted: %s", raw)
		}
	}
	set(`{"account":null,"requiresOpenaiAuth":true}`)
	auth, err := client.Account(ctx)
	if err != nil || auth.Status != "unauthenticated" || auth.LoginCommand == "" {
		t.Fatal("required login was hidden", err)
	}
	set(`{"account":{"type":"chatgpt","email":"member@example.com","planType":"plus","accessToken":"must-not-escape"},"futureField":{}}`)
	auth, err = client.Account(ctx)
	if err != nil || auth.Status != "authenticated" {
		t.Fatal("valid account metadata lost after malformed response", err)
	}
	raw, _ := json.Marshal(auth)
	if strings.Contains(string(raw), "must-not-escape") {
		t.Fatal("unknown credential field escaped account boundary")
	}
	set(`{}`)
	auth, err = client.Account(ctx)
	if err != nil || auth.Status != "unknown" {
		t.Fatal("absent account claimed authentication", err)
	}
}
