package runtime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// chatFailure is a failed Turn whose cause the user can act on.
type chatFailure struct {
	error
	reason   string    // One of the contract's ChatFailure values.
	resetsAt time.Time // When a usage limit ends, if the Provider said so.
}

// Limits a larger plan does not lift: those of one model, and those an
// organization sets. The Provider's own words tell what does.
var chatLimitBeyondPlan = regexp.MustCompile(`(?i)usage limit for |spend (?:cap|limit)|your (?:opus|sonnet|haiku|fable) limit|\b(?:admin|owner|org|organization|workspace)\b`)

func (f chatFailure) Unwrap() error { return f.error }

// providerStartFailure marks err as a CLI that did not start, with what the
// CLI wrote about it.
func providerStartFailure(err error, output *providers.OutputTail) error {
	return chatFailure{error: withProviderOutput(err, output), reason: c.ChatFailureProviderStart}
}

func withProviderOutput(err error, output *providers.OutputTail) error {
	if text := output.String(); text != "" {
		return fmt.Errorf("%w: %s", err, text)
	}
	return err
}

// chatFailurePayload tells the Chat view why a Turn failed.
func chatFailurePayload(failure error) map[string]any {
	var known chatFailure
	var typed *c.RuntimeError
	var missing *exec.Error
	var launch *os.PathError
	switch {
	case errors.Is(failure, errOpenCodeFreeUsageLimit):
		return map[string]any{"reason": c.ChatFailureOpenCodeFreeUsageLimit}
	case errors.Is(failure, errOpenCodeOutcomeUnknown):
		return map[string]any{"reason": c.ChatFailureOpenCodeOutcomeUnknown}
	case errors.Is(failure, errClaudeSessionMissing), errors.As(failure, &typed) && typed.Code == "PROVIDER_SESSION_MISSING":
		return map[string]any{"reason": c.ChatFailureSessionMissing}
	case errors.As(failure, &known):
		payload := map[string]any{"reason": known.reason}
		if !known.resetsAt.IsZero() {
			payload["resetsAt"] = known.resetsAt.UTC().Format(time.RFC3339)
		}
		if known.reason == c.ChatFailureUsageLimit && chatLimitBeyondPlan.MatchString(known.Error()) {
			payload["beyondPlan"] = true
		}
		return payload
	case errors.Is(failure, providers.ErrExecutableNotFound), errors.As(failure, &missing), errors.As(failure, &launch) && launch.Op == "fork/exec":
		return map[string]any{"reason": c.ChatFailureProviderStart}
	}
	return map[string]any{}
}

// Pi and OpenCode pass on what a model's own service said. These are the
// phrasings of the services they support; anything else keeps no reason.
var chatFailureTexts = []struct {
	reason  string
	pattern *regexp.Regexp
}{
	{c.ChatFailureUsageLimit, regexp.MustCompile(`(?i)usage limit|insufficient[ _](?:quota|balance|credits|funds)|quota exceeded|exceeded your current quota|credit balance is too low|out of (?:credits|budget)|payment required|^402\b`)},
	{c.ChatFailureSignIn, regexp.MustCompile(`(?i)no api key|(?:invalid|incorrect|missing)[ _](?:x-)?api[ _-]?key|authentication[ _](?:error|failed)|not logged in|token (?:has |is )?expired|^401\b|\b(?:HTTP|status(?: code)?:?) 401\b|\bunauthori[sz]ed\b`)},
	{c.ChatFailureProviderBusy, regexp.MustCompile(`(?i)overloaded|rate.?limit|too many requests|service.?unavailable|temporarily unavailable|^(?:429|5\d\d)\b|\b(?:HTTP|status(?: code)?:?) (?:429|5\d\d)\b`)},
}

// Pi words a ChatGPT limit this way.
var chatFailureWait = regexp.MustCompile(`(?i)try again in ~?(\d{1,6}) ?min`)

// readChatFailure recognizes the cause in a service's own message.
func readChatFailure(err error, message string, now time.Time) error {
	for _, text := range chatFailureTexts {
		if !text.pattern.MatchString(message) {
			continue
		}
		failure := chatFailure{error: err, reason: text.reason}
		if wait := chatFailureWait.FindStringSubmatch(message); wait != nil && text.reason == c.ChatFailureUsageLimit {
			minutes, _ := strconv.Atoi(wait[1])
			failure.resetsAt = now.Add(time.Duration(minutes) * time.Minute)
		}
		return failure
	}
	return err
}

// claudeTurnFailure reads the cause from Claude's last reply, which carries the
// error in a failed Turn, and from the limit it announced. limit can be nil.
func claudeTurnFailure(err error, result, reply, limit map[string]any) error {
	status, _ := result["api_error_status"].(float64)
	if info := chatProviderObject(chatProviderObject(reply, "api_error_params"), "rate_limit_info"); info != nil {
		limit = info
	}
	cause := chatProviderString(reply, "error")
	switch {
	case cause == "billing_error":
		return chatFailure{error: err, reason: c.ChatFailureUsageLimit}
	case cause == "rate_limit" && limit["status"] == "rejected":
		failure := chatFailure{error: err, reason: c.ChatFailureUsageLimit}
		if resets, ok := limit["resetsAt"].(float64); ok && resets > 0 {
			failure.resetsAt = time.Unix(int64(resets), 0)
		}
		return failure
	case cause == "authentication_failed" && status != 403:
		// Signing in again does not lift a refusal, which has the same name.
		return chatFailure{error: err, reason: c.ChatFailureSignIn}
	case cause == "rate_limit", cause == "overloaded", cause == "server_error", status == 429, status >= 500:
		return chatFailure{error: err, reason: c.ChatFailureProviderBusy}
	}
	return err
}

// Codex gives the end of a limit in local time, with the date on another day:
// "try again at 5:52 AM." or "try again at Dec 23rd, 2026 5:52 AM.".
var codexRetryTime = regexp.MustCompile(`[Tt]ry again at (?:([A-Z][a-z]{2} \d{1,2})(?:st|nd|rd|th)(, \d{4}) )?(\d{1,2}:\d{2} [AP]M)`)

// codexLimitEnd is zero when Codex gave no time.
func codexLimitEnd(message string, now time.Time) time.Time {
	match := codexRetryTime.FindStringSubmatch(message)
	if match == nil {
		return time.Time{}
	}
	day := match[1] + match[2]
	if day == "" {
		day = now.Format("Jan 2, 2006")
	}
	end, _ := time.ParseInLocation("Jan 2, 2006 3:04 PM", day+" "+match[3], now.Location())
	return end
}

// codexTurnFailure reads the cause Codex gives a failed Turn. info is a name,
// or an object of one name with the HTTP status. resetsAt tells when the
// account's limits end, for a message without a time. It can be nil.
func codexTurnFailure(message string, info any, resetsAt func() time.Time, now time.Time) error {
	err := errors.New(message)
	name, _ := info.(string)
	status := 0.0
	if detail, ok := info.(map[string]any); ok {
		for _, value := range detail {
			status, _ = accountObject(value)["httpStatusCode"].(float64)
		}
	}
	switch name {
	case "usageLimitExceeded":
		failure := chatFailure{error: err, reason: c.ChatFailureUsageLimit, resetsAt: codexLimitEnd(message, now)}
		if failure.resetsAt.IsZero() && resetsAt != nil {
			failure.resetsAt = resetsAt()
		}
		return failure
	case "apiKeySpendLimitExceeded", "projectSpendLimitExceeded", "organizationSpendLimitExceeded":
		return chatFailure{error: err, reason: c.ChatFailureUsageLimit}
	case "unauthorized":
		return chatFailure{error: err, reason: c.ChatFailureSignIn}
	case "rateLimitExceeded", "serverOverloaded", "policyCapacityUnavailable", "internalServerError":
		return chatFailure{error: err, reason: c.ChatFailureProviderBusy}
	}
	switch {
	case status == 401:
		return chatFailure{error: err, reason: c.ChatFailureSignIn}
	case status == 429, status >= 500:
		return chatFailure{error: err, reason: c.ChatFailureProviderBusy}
	}
	return err
}
