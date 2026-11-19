package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// A malformed pagination cursor must not publish an incomplete model catalog as
// authoritative, which would hide valid choices or invalidate saved configuration.
func TestModelCatalogPaginationCannotPublishPartialResults(t *testing.T) {
	_, err := readModels(context.Background(), func(_ context.Context, _ string, _ any, result any) error {
		return json.Unmarshal([]byte(`{"data":[{"model":"visible"}],"nextCursor":"repeat"}`), result)
	})
	if err == nil {
		t.Fatal("looping catalog was published")
	}
}

// Hidden models are not selectable; fast-mode choices must preserve the native
// tier ID instead of submitting a display label to Codex.
func TestModelCatalogPreservesSelectableNativeOptions(t *testing.T) {
	calls := 0
	models, err := readModels(context.Background(), func(_ context.Context, _ string, params any, result any) error {
		calls++
		if calls == 1 {
			return json.Unmarshal([]byte(`{"data":[{"model":"hidden","hidden":true},{"model":"gpt","displayName":"old"}],"nextCursor":"next"}`), result)
		}
		if params.(map[string]any)["cursor"] != "next" {
			t.Fatal("pagination cursor lost")
		}
		return json.Unmarshal([]byte(`{"data":[{"model":"gpt","displayName":"current","isDefault":true,"supportedReasoningEfforts":["low",{"reasoningEffort":"high"}],"defaultReasoningEffort":"high","serviceTiers":[{"id":"priority","name":"Fast"},"standard"],"supportedServiceTiers":[{"id":"priority","name":"Fast"}]}]}`), result)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "gpt" || models[0].Name != "current" || !models[0].IsDefault {
		t.Fatal("hidden or obsolete model became selectable")
	}
	if len(models[0].ServiceTiers) != 1 || models[0].ServiceTiers[0] != "priority" || models[0].DefaultReasoningEffort != "high" {
		t.Fatal("native execution options were changed")
	}
}

// An absent account must not imply authentication or authorization to start a turn.
func TestAbsentAccountDoesNotClaimAuthenticated(t *testing.T) {
	if mapAccount(accountResult{}).Status != "unknown" {
		t.Fatal("missing account treated as authenticated")
	}
	auth := mapAccount(accountResult{RequiresOpenAIAuth: true})
	if auth.Status != "unauthenticated" || auth.LoginCommand == "" {
		t.Fatal("required login was hidden")
	}
}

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
	if err != nil || auth.Status != "unauthenticated" || auth.LoginCommand != "codex login" {
		t.Fatal("required login was hidden", err)
	}
	set(`{"account":{"type":"chatgpt","email":"\ufeff member@example.com \ufeff","planType":"plus","accessToken":"must-not-escape"},"futureField":{}}`)
	auth, err = client.Account(ctx)
	if err != nil || auth.Status != "authenticated" || auth.Account != "member@example.com" || auth.Label != "ChatGPT Plus Subscription" {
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

// Slow optional metadata must not suppress the other discovery result, while
// catalog errors and caller cancellation must never become successful emptiness.
func TestProbeMetadataKeepsIndependentDiscoveryBudgets(t *testing.T) {
	client := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Request(ctx, "fixture/account", json.RawMessage(`{"account":{"type":"apiKey"}}`), nil); err != nil {
		t.Fatal(err)
	}
	mode := func(value string) {
		t.Helper()
		if err := client.Request(ctx, "fixture/discovery", value, nil); err != nil {
			t.Fatal(err)
		}
	}
	mode("paired")
	models, auth, err := client.ProbeMetadata(ctx)
	if err != nil || len(models) != 1 || models[0].ID != "paired-model" || auth == nil || auth.Status != "authenticated" {
		t.Fatal("model/account reads were not concurrent", err)
	}
	mode("slow-model")
	models, auth, err = client.probeMetadata(ctx, 30*time.Millisecond, time.Second)
	if err != nil || models == nil || len(models) != 0 || auth == nil || auth.Status != "authenticated" {
		t.Fatal("slow catalog discarded account or failed probe", err)
	}
	mode("slow-account")
	models, auth, err = client.probeMetadata(ctx, time.Second, 30*time.Millisecond)
	if err != nil || len(models) != 1 || auth != nil {
		t.Fatal("slow account discarded models or invented auth", err)
	}
	mode("failed-model")
	if _, _, err := client.probeMetadata(ctx, time.Second, time.Second); err == nil {
		t.Fatal("catalog failure became an authoritative empty list")
	}
	mode("hang")
	cancelled, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	defer stop()
	if _, _, err := client.probeMetadata(cancelled, time.Second, time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("caller cancellation became successful discovery", err)
	}
}
