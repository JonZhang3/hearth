package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/JonZhang3/hearth/internal/contracts"
)

type accountResult struct {
	Account *struct {
		Type     string `json:"type"`
		Email    string `json:"email"`
		PlanType string `json:"planType"`
	} `json:"account"`
	RequiresOpenAIAuth bool `json:"requiresOpenaiAuth"`
}

// UnmarshalJSON matches the original loose account schema: unknown fields are
// ignored, but present optional scalars cannot be null or the wrong JSON type.
// Rejecting malformed identity keeps discovery from inventing authenticated state.
func (result *accountResult) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return fmt.Errorf("invalid Codex account response object")
	}
	if value, exists := fields["requiresOpenaiAuth"]; exists {
		var flag bool
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &flag) != nil {
			return fmt.Errorf("invalid Codex requiresOpenaiAuth field")
		}
	}
	if value, exists := fields["account"]; exists && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		var account map[string]json.RawMessage
		if json.Unmarshal(value, &account) != nil || account == nil {
			return fmt.Errorf("invalid Codex account object")
		}
		for _, key := range []string{"type", "email", "planType"} {
			if field, exists := account[key]; exists {
				var text string
				if bytes.Equal(bytes.TrimSpace(field), []byte("null")) || json.Unmarshal(field, &text) != nil {
					return fmt.Errorf("invalid Codex account %s field", key)
				}
			}
		}
	}
	type plainAccountResult accountResult
	var decoded plainAccountResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*result = accountResult(decoded)
	return nil
}

// Account exposes only the same safe metadata as the existing desktop contract.
// No account object means unknown unless Codex explicitly requires authentication.
func (c *Client) Account(ctx context.Context) (contracts.ProviderAuth, error) {
	var result accountResult
	if err := c.Request(ctx, "account/read", map[string]any{}, &result); err != nil {
		return contracts.ProviderAuth{}, err
	}
	return mapAccount(result), nil
}
func mapAccount(result accountResult) contracts.ProviderAuth {
	if result.Account == nil {
		if result.RequiresOpenAIAuth {
			return contracts.ProviderAuth{Status: "unauthenticated", LoginCommand: "codex login"}
		}
		return contracts.ProviderAuth{Status: "unknown"}
	}
	auth := contracts.ProviderAuth{Status: "authenticated"}
	switch result.Account.Type {
	case "chatgpt":
		auth.Account = strings.TrimFunc(result.Account.Email, func(r rune) bool {
			return strings.ContainsRune("\u0009\u000a\u000b\u000c\u000d\u0020\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff", r)
		})
		auth.Label = planLabels[result.Account.PlanType]
	case "apiKey":
		auth.Label = "OpenAI API Key"
	case "amazonBedrock":
		auth.Label = "Amazon Bedrock"
	}
	return auth
}

var planLabels = map[string]string{
	"free": "ChatGPT Free Subscription", "go": "ChatGPT Go Subscription", "plus": "ChatGPT Plus Subscription", "pro": "ChatGPT Pro 20x Subscription", "prolite": "ChatGPT Pro 5x Subscription", "team": "ChatGPT Team Subscription", "self_serve_business_usage_based": "ChatGPT Business Subscription", "business": "ChatGPT Business Subscription", "enterprise_cbp_usage_based": "ChatGPT Enterprise Subscription", "enterprise": "ChatGPT Enterprise Subscription", "edu": "ChatGPT Edu Subscription", "unknown": "ChatGPT Subscription",
}
