package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type claudeCatalogAccount struct {
	Email, SubscriptionType, APIProvider, AuthMethod string
}

type claudeCatalogModel struct {
	Value, ResolvedModel, DisplayName                                                         string
	Disabled, SupportsEffort, SupportsAdaptiveThinking, SupportsFastMode, SupportsThinkingOff bool
	SupportedEffortLevels                                                                     []string
}

// Probe only the initialization control exchange. No prompt or persistent session
// is created and the child is always reaped when the Registry cancels the query.
func readClaudeCatalog(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (c.ProviderAuth, []c.ProviderModel, error) {
	auth := c.ProviderAuth{Status: "unknown"}
	var evidence struct {
		claudeCatalogAccount
		LoggedIn *bool
		Account  claudeCatalogAccount
	}
	if output, err := providers.RunProbeCommandResult(parent, config.BinaryPath, []string{"auth", "status", "--json"}, options); err == nil {
		_ = json.Unmarshal([]byte(output.Stdout), &evidence)
	}
	if evidence.LoggedIn != nil && !*evidence.LoggedIn {
		return c.ProviderAuth{Status: "unauthenticated", LoginCommand: "claude auth login"}, []c.ProviderModel{}, nil
	}
	if evidence.LoggedIn != nil {
		auth = claudeCatalogAuth(evidence.Account, evidence.claudeCatalogAccount)
	}
	init, err := readClaudeInitialization(parent, config, options)
	if err != nil {
		return auth, nil, err
	}
	if evidence.LoggedIn != nil {
		auth = claudeCatalogAuth(init.Account, evidence.Account, evidence.claudeCatalogAccount)
	}
	models := mapClaudeCatalog(init.Models)
	if len(models) == 0 {
		return auth, nil, errors.New("Claude returned no models")
	}
	return auth, models, nil
}

type claudeSlashCommand struct {
	Name, Description, ArgumentHint string
	Aliases                         []string
}
type claudeInitialization struct {
	Account  claudeCatalogAccount
	Models   []claudeCatalogModel
	Commands []claudeSlashCommand
}

func readClaudeInitialization(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (claudeInitialization, error) {
	var init claudeInitialization
	err := readClaudeControl(parent, config, options, "initialize", &init)
	return init, err
}

// errClaudeControlRejected also means a Claude Code too old for the request.
var errClaudeControlRejected = errors.New("Claude rejected the metadata request")

func readClaudeControl(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions, subtype string, result any) error {
	return withClaudeControls(parent, config, options, "user,project,local", func(request func(string, any) error) error {
		if subtype != "initialize" {
			if err := request("initialize", nil); err != nil {
				return err
			}
		}
		return request(subtype, result)
	})
}

func withClaudeControls(parent context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions, settingsSources string, run func(func(string, any) error) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	args := []string{"--output-format", "stream-json", "--verbose", "--input-format", "stream-json", "--no-session-persistence", "--setting-sources", settingsSources, "--allowedTools", ""}
	cmd, in, out, err := startCatalogCommand(ctx, config.BinaryPath, append(args, config.LaunchArgs...), options)
	if err != nil {
		return err
	}
	defer func() { cancel(); _ = in.Close(); _ = cmd.Wait() }()
	encoder := json.NewEncoder(in)
	sequence := 0
	request := func(kind string, dest any) error {
		sequence++
		id := fmt.Sprintf("hearth-provider-%s-%d", kind, sequence)
		if err := encoder.Encode(map[string]any{"type": "control_request", "request_id": id, "request": map[string]string{"subtype": kind}}); err != nil {
			return err
		}
		for out.Scan() {
			var msg struct {
				Type     string
				Response struct {
					RequestID string `json:"request_id"`
					Subtype   string
					Response  json.RawMessage
				}
			}
			if json.Unmarshal(out.Bytes(), &msg) != nil || msg.Type != "control_response" || msg.Response.RequestID != id {
				continue
			}
			if msg.Response.Subtype != "success" {
				return errClaudeControlRejected
			}
			if dest != nil {
				return json.Unmarshal(msg.Response.Response, dest)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if out.Err() != nil {
			return out.Err()
		}
		return errors.New("Claude closed its metadata stream")
	}
	return run(request)
}

func claudeCatalogAuth(accounts ...claudeCatalogAccount) c.ProviderAuth {
	auth := c.ProviderAuth{Status: "authenticated"}
	for _, account := range accounts {
		if auth.Account == "" {
			auth.Account = account.Email
		}
		if auth.Label != "" {
			continue
		}
		if account.SubscriptionType != "" {
			subscription := account.SubscriptionType
			switch strings.ToLower(subscription) {
			case "pro":
				subscription = "Claude Pro"
			case "max5":
				subscription = "Claude Max 5x"
			case "max20":
				subscription = "Claude Max 20x"
			case "team":
				subscription = "Claude Team"
			case "enterprise":
				subscription = "Claude Enterprise"
			}
			if !strings.HasPrefix(strings.ToLower(subscription), "claude ") {
				subscription = "Claude " + subscription
			}
			if !strings.HasSuffix(strings.ToLower(subscription), " subscription") {
				subscription += " Subscription"
			}
			auth.Label = subscription
		}
	}
	return auth
}

func mapClaudeCatalog(raw []claudeCatalogModel) []c.ProviderModel {
	models := make([]c.ProviderModel, 0, len(raw))
	seen := map[string]bool{}
	defaultID := ""
	for _, item := range raw {
		if item.Value == "default" {
			defaultID = item.ResolvedModel
			break
		}
	}
	anthropic := "anthropic"
	for _, item := range raw {
		if item.Disabled || item.Value == "" || item.Value == "default" || strings.HasPrefix(item.Value, "cc-update-required") {
			continue
		}
		id := item.ResolvedModel
		if id == "" && strings.HasPrefix(item.Value, "claude-") {
			id = item.Value
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		name := item.DisplayName
		if name == "" {
			name = id
		}
		efforts, tiers := []string{}, []string{}
		defaultEffort := ""
		if item.SupportsEffort {
			for _, effort := range item.SupportedEffortLevels {
				if slices.Contains(claudeEffortLevels, effort) {
					efforts = append(efforts, effort)
				}
			}
			if len(efforts) > 0 {
				defaultEffort = efforts[0]
				if slices.Contains(efforts, "high") {
					defaultEffort = "high"
				}
				if item.SupportsThinkingOff {
					efforts = append([]string{core.ReasoningEffortOff}, efforts...)
				}
			}
		}
		if item.SupportsFastMode {
			tiers = append(tiers, "fast")
		}
		reasoning := len(efforts) > 0
		models = append(models, c.ProviderModel{ID: id, Name: name, Provider: &anthropic, Reasoning: &reasoning, IsDefault: id == defaultID, ReasoningEfforts: efforts, DefaultReasoningEffort: defaultEffort, SupportsAutoReasoning: item.SupportsAdaptiveThinking, ServiceTiers: tiers, Availability: "available"})
	}
	return models
}
