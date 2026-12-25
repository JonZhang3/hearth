package runtime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

const codexResetURL = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"

func (s *ProviderUsage) executionEnvironment(execution *ProviderAccountExecution) (map[string]string, error) {
	owner := s.accounts.executions
	return BuildProviderEnvironment(execution.Config, owner.environment(), execution.EnvironmentOverrides, owner.home, owner.cwd)
}

// readCodexUsage also returns the limits as Codex reported them, which later
// updates are merged into.
func (s *ProviderUsage) readCodexUsage(ctx context.Context, execution *ProviderAccountExecution, result *c.ProviderAccountUsage) (map[string]any, error) {
	config := execution.Config
	env, err := s.executionEnvironment(execution)
	if err != nil {
		return nil, err
	}
	home := s.codexHome(env)
	credentials := readCodexResetCredentials(home)
	entries := probeEnvironmentEntries(env)
	cwd := s.accounts.executions.cwd
	var client *codex.Client
	err = providers.LaunchProviderProcess(config.BinaryPath, cwd, entries, func(path providers.Launch) error {
		var startErr error
		client, startErr = codex.Start(path, cwd, entries, nil)
		return startErr
	})
	if err != nil {
		return nil, errProviderUsageUnavailable
	}
	stop := context.AfterFunc(ctx, client.Close)
	defer func() { stop(); client.Close() }()
	go func() {
		for range client.Events() {
		}
	}()
	if client.Initialize(ctx) != nil {
		return nil, errors.New("Codex quota connection failed.")
	}
	var limits map[string]any
	if client.Request(ctx, "account/rateLimits/read", nil, &limits) != nil {
		return nil, errors.New("Codex quota request failed.")
	}
	snapshot := accountObject(accountObject(limits["rateLimitsByLimitId"])["codex"])
	if snapshot == nil {
		snapshot = accountObject(limits["rateLimits"])
	}
	result.Session, result.Weekly = codexQuotaWindows(snapshot)
	var identity map[string]any
	if client.Request(ctx, "account/read", struct{}{}, &identity) == nil {
		result.PlanType = firstAccountString(accountString(identity, "planType"), accountString(accountObject(identity["account"]), "planType"))
	}
	credits := parseQuotaCredits(accountObject(limits["rateLimitResetCredits"]), false)
	current := readCodexResetCredentials(home)
	if current.identity != credentials.identity {
		return nil, errors.New("Codex account changed while reading quota.")
	}
	if current.identity != "" && (credits == nil || (credits.AvailableCount > 0 && (len(credits.AvailableCredits) < credits.AvailableCount || credits.NextExpiresAt == nil))) {
		if data, err := s.codexResetRequest(ctx, current, ""); err == nil {
			credits = parseQuotaCredits(data, true)
		}
	}
	if credits != nil {
		credits.OfferRevision = current.identity + ":"
		result.ResetCredits = withQuotaOffer(*credits, result.Session, result.Weekly)
	}
	if result.Session == nil && result.Weekly == nil && result.ResetCredits == nil {
		return nil, errProviderUsageUnavailable
	}
	return snapshot, nil
}

// mergeCodexLimits adds an update to the last known limits. Codex leaves out of
// an update what it has no news of, also by sending null.
func mergeCodexLimits(known, update map[string]any) map[string]any {
	merged := maps.Clone(known)
	if merged == nil {
		merged = map[string]any{}
	}
	for _, key := range []string{"primary", "secondary"} {
		window := accountObject(update[key])
		if window == nil {
			continue
		}
		next := maps.Clone(accountObject(merged[key]))
		if next == nil {
			next = map[string]any{}
		}
		for name, value := range window {
			if value != nil {
				next[name] = value
			}
		}
		merged[key] = next
	}
	return merged
}

// codexQuotaWindows places Codex's short window in the session slot and its
// long window in the weekly slot. Plans differ in window length: ChatGPT Free
// reports a single 30-day primary window. A window of another length prefers
// the session slot when shorter than a week and the weekly slot otherwise, and
// takes the other slot when its preferred one is filled, so no reported window
// is dropped. WindowMinutes keeps its real length for the label.
func codexQuotaWindows(limits map[string]any) (session, weekly *c.ProviderUsageWindow) {
	type reported struct {
		window  map[string]any
		minutes float64
	}
	var other []reported
	for _, key := range []string{"primary", "secondary"} {
		window := accountObject(limits[key])
		duration, ok := usageNumber(window["windowDurationMins"])
		if !ok || duration <= 0 {
			continue
		}
		switch {
		case math.Abs(duration-300) <= 1:
			session = usageWindow(window["usedPercent"], window["resetsAt"], 300)
		case math.Abs(duration-10080) <= 1:
			weekly = usageWindow(window["usedPercent"], window["resetsAt"], 10080)
		default:
			other = append(other, reported{window, duration})
		}
	}
	slices.SortStableFunc(other, func(a, b reported) int { return cmp.Compare(a.minutes, b.minutes) })
	for _, item := range other {
		value := usageWindow(item.window["usedPercent"], item.window["resetsAt"], int(math.Round(item.minutes)))
		preferred, fallback := &weekly, &session
		if item.minutes < 10080 {
			preferred, fallback = &session, &weekly
		}
		if *preferred == nil {
			*preferred = value
		} else if *fallback == nil {
			*fallback = value
		}
	}
	// The panel lists the session slot first, so keep the shorter window there.
	if session != nil && weekly != nil && session.WindowMinutes > weekly.WindowMinutes {
		session, weekly = weekly, session
	}
	return session, weekly
}

func withQuotaOffer(value c.CodexResetCredits, session, weekly *c.ProviderUsageWindow) *c.CodexResetCredits {
	// A confirm action applies only to the exact offer the user saw.
	identity, _, bound := strings.Cut(value.OfferRevision, ":")
	if !bound || identity == "" {
		value.OfferRevision = ""
		return &value
	}
	value.OfferRevision = ""
	data, _ := json.Marshal([]any{value, session, weekly})
	value.OfferRevision = fmt.Sprintf("%s:%x", identity, sha256.Sum256(data))
	return &value
}

func (s *ProviderUsage) codexHome(env map[string]string) string {
	if path := env["CODEX_HOME"]; path != "" {
		return ExpandProviderHome(path, s.home(env), s.accounts.executions.cwd)
	}
	return filepath.Join(s.home(env), ".codex")
}

func (s *ProviderUsage) home(env map[string]string) string {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if path := env[name]; path != "" {
			return path
		}
	}
	return s.accounts.executions.home
}

// readClaudeUsage asks Claude Code itself, which renews its own sign-in. The
// process serves only this question, so it must not run the user's hooks or
// start their MCP servers. Claude keeps only the last --settings.
func (s *ProviderUsage) readClaudeUsage(ctx context.Context, execution *ProviderAccountExecution, result *c.ProviderAccountUsage) error {
	env, err := s.executionEnvironment(execution)
	if err != nil {
		return err
	}
	claudeLaunchEnvironment(env)
	config := execution.Config
	options := providers.ProbeCommandOptions{Cwd: s.accounts.executions.cwd, Kind: config.Kind, Env: probeEnvironmentEntries(env)}
	config.LaunchArgs = append(slices.Clone(config.LaunchArgs), "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`)
	var usage struct {
		Plan      *string        `json:"subscription_type"`
		Available bool           `json:"rate_limits_available"`
		Limits    map[string]any `json:"rate_limits"`
	}
	if err := readClaudeControl(ctx, config, options, "get_usage", &usage); err != nil {
		switch {
		case errors.Is(err, errClaudeControlRejected):
			return errors.New("Update Claude Code to see its usage.")
		case ctx.Err() != nil:
			return ctx.Err()
		}
		return errClaudeUsageUnread
	}
	if !usage.Available {
		return errProviderUsageUnavailable
	}
	if usage.Limits == nil {
		// Claude Code is signed in but got no answer from Anthropic.
		return errProviderQuotaConnection
	}
	parseWindow := func(name string, duration int) *c.ProviderUsageWindow {
		window := accountObject(usage.Limits[name])
		return usageWindow(window["utilization"], window["resets_at"], duration)
	}
	result.Session, result.Weekly = parseWindow("five_hour", 300), parseWindow("seven_day", 10080)
	if result.PlanType = usage.Plan; usage.Plan != nil && strings.EqualFold(*usage.Plan, "max") {
		// Only the sign-in status tells Max 5x from 20x.
		var status struct{ PlanTier string }
		if output, err := providers.RunProbeCommandResult(ctx, config.BinaryPath, []string{"auth", "status", "--json"}, options); err == nil && json.Unmarshal([]byte(output.Stdout), &status) == nil {
			result.PlanType = claudePlanType(*usage.Plan, status.PlanTier)
		}
	}
	return nil
}

func claudePlanType(plan, tier string) *string {
	for _, size := range []string{"20", "5"} {
		if strings.Contains(strings.ToLower(tier), size+"x") {
			plan = "max" + size
			break
		}
	}
	return &plan
}

func usageNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, !math.IsNaN(number) && !math.IsInf(number, 0)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		return parsed, err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
	default:
		return 0, false
	}
}

// readAntigravityUsage asks the CLI, as its terms keep its sign-in to itself. Each
// group of models may have limits of its own; the one with the least left shows.
func (s *ProviderUsage) readAntigravityUsage(ctx context.Context, execution *ProviderAccountExecution, result *c.ProviderAccountUsage) error {
	env, err := s.executionEnvironment(execution)
	if err != nil {
		return err
	}
	options := providers.ProbeCommandOptions{Cwd: s.accounts.executions.cwd, Env: probeEnvironmentEntries(env), Kind: execution.Config.Kind}
	answer, err := providers.RunProbeCommandResult(ctx, execution.Config.BinaryPath, append(slices.Clone(execution.Config.LaunchArgs), "usage", "--json"), options)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return errProviderUsageUnavailable
	case answer.ExitCode != 0 && strings.Contains(answer.Stderr, "not available"): // As with an API key.
		return errProviderUsageUnavailable
	case answer.ExitCode != 0:
		return errProviderQuotaConnection
	}
	result.Session, result.Weekly = antigravityQuotaWindows([]byte(answer.Stdout), result.UpdatedAt)
	if result.Session == nil && result.Weekly == nil {
		return errProviderUsageUnavailable
	}
	return nil
}

// antigravityQuotaWindows reads the answer of `agy usage --json`. A limit that is
// not metered has no remaining fraction.
func antigravityQuotaWindows(answer []byte, now time.Time) (session, weekly *c.ProviderUsageWindow) {
	var report struct {
		Command struct {
			Data struct {
				Groups []struct {
					Buckets []struct {
						Name, Window      string
						Disabled          bool
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
					}
				}
			}
		}
	}
	if json.Unmarshal(answer, &report) != nil {
		return nil, nil
	}
	for _, group := range report.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if bucket.Disabled || bucket.RemainingFraction == nil {
				continue
			}
			window := usageWindow((1-*bucket.RemainingFraction)*100, bucket.ResetTime, 300)
			slot := &session
			if strings.Contains(strings.ToLower(bucket.Window+" "+bucket.Name), "week") || window.ResetsAt != nil && window.ResetsAt.Sub(now) > 24*time.Hour {
				window.WindowMinutes, slot = 7*24*60, &weekly
			}
			if *slot == nil || window.UsedPercent > (*slot).UsedPercent {
				*slot = window
			}
		}
	}
	return session, weekly
}

func usageTime(value any) *time.Time {
	if seconds, ok := usageNumber(value); ok {
		if math.Abs(seconds) > 10_000_000_000 {
			parsed := time.UnixMilli(int64(seconds)).UTC()
			return &parsed
		}
		parsed := time.Unix(int64(seconds), 0).UTC()
		return &parsed
	}
	if value, ok := value.(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return &parsed
		}
	}
	return nil
}

func usageWindow(used, reset any, duration int) *c.ProviderUsageWindow {
	percent, ok := usageNumber(used)
	if !ok {
		return nil
	}
	return &c.ProviderUsageWindow{UsedPercent: math.Max(0, math.Min(100, percent)), WindowMinutes: duration, ResetsAt: usageTime(reset)}
}

func parseQuotaCredits(value map[string]any, backend bool) *c.CodexResetCredits {
	if value == nil {
		return nil
	}
	count, granted, expires := "availableCount", "grantedAt", "expiresAt"
	if backend {
		count, granted, expires = "available_count", "granted_at", "expires_at"
	}
	available, reported := usageNumber(value[count])
	if !reported && !backend {
		return nil
	}
	out := &c.CodexResetCredits{NextExpiresAt: usageTime(value["nextExpiresAt"]), AvailableCredits: []c.CodexResetCredit{}}
	rows, _ := value["credits"].([]any)
	for _, row := range rows {
		credit := accountObject(row)
		if status := accountString(credit, "status"); status == nil || !strings.EqualFold(*status, "available") {
			continue
		}
		out.AvailableCredits = append(out.AvailableCredits, c.CodexResetCredit{GrantedAt: usageTime(credit[granted]), ExpiresAt: usageTime(credit[expires])})
	}
	slices.SortStableFunc(out.AvailableCredits, func(a, b c.CodexResetCredit) int {
		switch {
		case a.ExpiresAt == nil && b.ExpiresAt == nil:
			return 0
		case a.ExpiresAt == nil:
			return 1
		case b.ExpiresAt == nil:
			return -1
		default:
			return a.ExpiresAt.Compare(*b.ExpiresAt)
		}
	})
	if out.NextExpiresAt == nil && len(out.AvailableCredits) > 0 {
		out.NextExpiresAt = out.AvailableCredits[0].ExpiresAt
	}
	out.AvailableCount = len(out.AvailableCredits)
	if reported {
		out.AvailableCount = int(math.Max(0, math.Min(math.Floor(available), math.MaxInt32)))
	}
	return out
}

// errClaudeUsageUnread is a Claude Code that did not run or ended early, such as
// while it updates.
var errClaudeUsageUnread = errors.New("Claude Code could not be asked for its usage.")
var errProviderQuotaConnection = errors.New("Provider quota connection failed.")

type providerQuotaHTTPError int

// providerUsageTransient reports a failure worth retrying while the last good
// reading stays visible: no connection, throttling, or a Provider outage.
// Credential and access failures are shown instead.
func providerUsageTransient(err error) bool {
	var status providerQuotaHTTPError
	if errors.As(err, &status) {
		return status == 429 || status >= 500
	}
	return errors.Is(err, errProviderQuotaConnection) || errors.Is(err, errClaudeUsageUnread) || errors.Is(err, context.DeadlineExceeded)
}

func (e providerQuotaHTTPError) Error() string {
	return fmt.Sprintf("Provider quota request returned HTTP %d.", int(e))
}

func (s *ProviderUsage) requestQuotaJSON(request *http.Request) (map[string]any, error) {
	response, err := s.http.Do(request)
	if err != nil {
		return nil, errProviderQuotaConnection
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, providerQuotaHTTPError(response.StatusCode)
	}
	var data map[string]any
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&data) != nil || data == nil {
		return nil, errors.New("Provider returned an invalid quota response.")
	}
	return data, nil
}

type codexResetCredentials struct {
	token, accountID, identity string
}

func readCodexResetCredentials(home string) codexResetCredentials {
	path := filepath.Join(home, "auth.json")
	info, _ := os.Lstat(path)
	if info == nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return codexResetCredentials{}
	}
	tokens := accountObject(readClaudeStateObject(path)["tokens"])
	token := accountString(tokens, "access_token")
	if token == nil {
		return codexResetCredentials{}
	}
	claims := decodeAccountClaims(token)
	scoped := accountObject(claims["https://api.openai.com/auth"])
	user := firstAccountString(accountString(scoped, "chatgpt_user_id"), accountString(claims, "sub"))
	account := accountString(tokens, "account_id")
	worktree := firstAccountString(account, accountString(scoped, "chatgpt_account_id"), accountString(claims, "chatgpt_account_id"))
	// An opaque credential can replay only while the exact credential is still present.
	binding := []string{"token", *token}
	if worktree != nil {
		binding = append(binding, *worktree)
	}
	if user != nil && worktree != nil {
		binding = []string{"account", *user, *worktree}
	}
	raw, _ := json.Marshal(binding)
	digest := sha256.Sum256(raw)
	credentials := codexResetCredentials{token: *token, identity: fmt.Sprintf("%x", digest[:16])}
	if account != nil {
		credentials.accountID = *account
	}
	return credentials
}

func (s *ProviderUsage) codexResetRequest(ctx context.Context, credentials codexResetCredentials, requestID string) (map[string]any, error) {
	method, url := http.MethodGet, codexResetURL
	var body io.Reader
	if requestID != "" {
		method, url = http.MethodPost, codexResetURL+"/consume"
		data, _ := json.Marshal(map[string]string{"redeem_request_id": requestID})
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+credentials.token)
	request.Header.Set("User-Agent", "codex-cli")
	request.Header.Set("OpenAI-Beta", "codex-1")
	request.Header.Set("originator", "Hearth")
	if credentials.accountID != "" {
		request.Header.Set("ChatGPT-Account-Id", credentials.accountID)
	}
	if requestID != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	return s.requestQuotaJSON(request)
}
