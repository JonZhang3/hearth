package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// grokEfforts are the reasoning efforts from the least to the most. Grok lists them in
// different orders.
var grokEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// readGrokCatalog asks Grok who is signed in and for its models. Only a session tells
// their reasoning efforts, and Grok saves every session, so this one is deleted.
func readGrokCatalog(ctx context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (c.ProviderAuth, []c.ProviderModel, error) {
	auth := c.ProviderAuth{Status: "unknown"}
	// An empty folder has no project settings that Grok would load.
	folder, err := os.MkdirTemp("", "hearth-grok-*")
	if err != nil {
		return auth, []c.ProviderModel{}, err
	}
	defer func() { _ = os.RemoveAll(folder) }()
	options.Cwd = folder
	process, finish, err := startGrokReader(ctx, config, options)
	if err != nil {
		return auth, []c.ProviderModel{}, err
	}
	defer finish()
	err = process.open(ctx, folder, "")
	var failure chatFailure
	if errors.As(err, &failure) && failure.reason == c.ChatFailureSignIn {
		return c.ProviderAuth{Status: "unauthenticated", LoginCommand: "grok login"}, []c.ProviderModel{}, nil
	}
	if err != nil {
		return auth, []c.ProviderModel{}, err
	}
	defer func() {
		// The time for the catalog may be over.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = process.call(ctx, "_x.ai/session/delete", map[string]string{"sessionId": process.session, "cwd": folder}, nil)
	}()
	var who struct{ MethodID, Email, TeamName string }
	if err := process.call(ctx, "_x.ai/auth/info", map[string]any{}, &who); err != nil {
		return auth, []c.ProviderModel{}, err
	}
	auth.Status = "not_required" // The settings can name models that need no sign-in.
	if who.MethodID != "" || who.Email != "" {
		auth = c.ProviderAuth{Status: "authenticated", Account: who.Email, Label: who.TeamName}
	}
	models, err := process.models(ctx, "reasoning_effort")
	if err != nil {
		return auth, models, err
	}
	windows, err := process.contextWindows(ctx)
	if err != nil {
		return auth, models, err
	}
	for i := range models {
		slices.SortStableFunc(models[i].ReasoningEfforts, func(a, b string) int { return slices.Index(grokEfforts, a) - slices.Index(grokEfforts, b) })
		if window := windows[models[i].ID]; window > 0 {
			models[i].ContextWindowTokens = &window
		}
	}
	return auth, models, nil
}

// contextWindows are the sizes of the models' contexts, by model.
func (p *grokProcess) contextWindows(ctx context.Context) (map[string]float64, error) {
	var listed struct {
		Result struct {
			AvailableModels []struct {
				ModelID string
				Meta    struct{ TotalContextTokens float64 } `json:"_meta"`
			}
		}
	}
	if err := p.call(ctx, "_x.ai/models/list", map[string]any{}, &listed); err != nil {
		return nil, err
	}
	windows := map[string]float64{}
	for _, model := range listed.Result.AvailableModels {
		windows[model.ModelID] = model.Meta.TotalContextTokens
	}
	return windows, nil
}

// readGrokUsage asks Grok how much of its plan the account has used. One kind of Grok
// answers on its command line, the other its agent.
func (s *ProviderUsage) readGrokUsage(ctx context.Context, execution *ProviderAccountExecution, result *c.ProviderAccountUsage) error {
	env, err := s.executionEnvironment(execution)
	if err != nil {
		return err
	}
	options := providers.ProbeCommandOptions{Cwd: s.accounts.executions.cwd, Env: probeEnvironmentEntries(env), Kind: execution.Config.Kind}
	if answer, err := providers.RunProbeCommandResult(ctx, execution.Config.BinaryPath, []string{"usage", "--json"}, options); err == nil && answer.ExitCode == 0 {
		result.Session, result.Weekly = grokQuotaWindows([]byte(answer.Stdout))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Session == nil && result.Weekly == nil {
		process, finish, err := startGrokReader(ctx, execution.Config, options)
		if err != nil {
			return errProviderUsageUnavailable
		}
		defer finish()
		var billing json.RawMessage
		var refused *acpError
		switch err := process.call(ctx, "_x.ai/billing", map[string]any{}, &billing); {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &refused):
			return errProviderUsageUnavailable // Such as without a plan or a sign-in.
		case err != nil:
			return errProviderQuotaConnection
		}
		result.Session, result.Weekly = grokQuotaWindows(billing)
	}
	if result.Session == nil && result.Weekly == nil {
		return errProviderUsageUnavailable
	}
	return nil
}

// grokQuotaWindows reads the limits of a plan from either answer, wherever they stand
// in it. A plan limits a week or a month, so the longest limit takes the weekly slot.
func grokQuotaWindows(answer []byte) (session, weekly *c.ProviderUsageWindow) {
	var report any
	if json.Unmarshal(answer, &report) != nil {
		return nil, nil
	}
	const day = 24 * 60
	var read func(value any)
	read = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, entry := range value {
				read(entry)
			}
		case map[string]any:
			for _, entry := range value {
				read(entry)
			}
			used, period, reset := value["usedPercent"], chatProviderString(value, "period"), value["resetsAtMs"]
			if reset == nil {
				reset = value["resetsAt"]
			}
			if used == nil {
				used, period, reset = grokPlanUse(value)
			}
			if _, known := usageNumber(used); !known {
				return
			}
			minutes := 7 * day
			switch period = strings.ToLower(period); {
			case strings.Contains(period, "month"):
				minutes = 30 * day
			case strings.Contains(period, "dai"), strings.Contains(period, "day"):
				minutes = day
			case strings.Contains(period, "hour"), strings.Contains(period, "session"):
				minutes = 5 * 60
			}
			slot := &weekly
			if minutes < 7*day {
				slot = &session
			}
			if window := usageWindow(used, reset, minutes); *slot == nil || window.UsedPercent > (*slot).UsedPercent {
				*slot = window
			}
		}
	}
	read(report)
	return session, weekly
}

// grokPlanUse reads how much of a plan is used, in percent, from the settings of its
// billing, with the period of the limit and its end.
func grokPlanUse(billing map[string]any) (used any, period string, reset any) {
	current := chatProviderObject(billing, "currentPeriod")
	period, reset = chatProviderString(current, "type"), current["end"]
	if used = billing["creditUsagePercent"]; used != nil {
		return used, period, reset
	}
	amount := func(name string) float64 {
		value, _ := usageNumber(chatProviderObject(billing, name)["val"])
		return value
	}
	if limit := amount("monthlyLimit"); limit > 0 && billing["used"] != nil {
		if reset == nil {
			reset = billing["billingPeriodEnd"]
		}
		return amount("used") / limit * 100, "monthly", reset
	}
	// A plan of which nothing is used has a period without a percentage. So has a
	// free account, whose limit Grok does not tell, and one that pays by use.
	tier := strings.ToLower(chatProviderString(billing, "subscriptionTier"))
	begin, end := usageTime(current["start"]), usageTime(current["end"])
	if tier != "" && !strings.HasSuffix(tier, "free") && begin != nil && end != nil && begin.Before(*end) && amount("used") <= 0 && amount("onDemandUsed") <= 0 {
		used = 0.0
	}
	return used, period, reset
}

// grokTextEffort is the effort nearest to a model's that Grok's command line takes. It
// refuses those below low and above xhigh, which a session offers for some models.
func grokTextEffort(effort string) string {
	level := slices.Index(grokEfforts, effort)
	return grokEfforts[min(max(level, slices.Index(grokEfforts, "low")), slices.Index(grokEfforts, "xhigh"))]
}

// generateGrokText asks Grok for one answer without tools or project files. Grok saves
// a session for it, which is deleted. It remembers each folder it ran in, so every
// request uses the same one.
func generateGrokText(ctx context.Context, config c.ProviderInstanceConfig, selection *c.ModelSelection, storage string, env map[string]string, system, prompt string) (string, error) {
	cwd := filepath.Join(filepath.Dir(storage), "grok", "text")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		return "", err
	}
	// A command line would show the prompt to every program and limit its size.
	file, err := os.CreateTemp("", "hearth-grok-prompt-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.WriteString(prompt)
	if err = errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	args := []string{"--prompt-file", file.Name(), "--output-format", "json", "--system-prompt-override", system, "--tools", "todo_write", "--max-turns", "1",
		"--no-memory", "--no-subagents", "--no-plan", "--disable-web-search", "--model", selection.Model}
	if effort := core.GetReasoningEffort(selection); effort != "" {
		args = append(args, "--reasoning-effort", grokTextEffort(effort))
	}
	output, err := runProviderTextOutput(ctx, config.BinaryPath, cwd, env, args, "")
	var answer struct{ Text, SessionID string }
	_ = json.Unmarshal([]byte(output), &answer)
	discardGrokSession(config, cwd, env, answer.SessionID)
	switch text := strings.TrimSpace(answer.Text); {
	case err != nil:
		return "", err
	case text == "":
		return "", errors.New("Grok Build did not answer the text request")
	case len(text) > 8192:
		return "", errors.New("Text response exceeds limit")
	default:
		return text, nil
	}
}
