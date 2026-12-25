package i18n

import (
	"errors"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A rule whose key is missing would show the key itself to the person.
func TestEveryErrorRuleHasAText(t *testing.T) {
	for _, rules := range [][]userErrorRule{simulatorRules, fileRules, gitRemoteRules, chatSendRules, userErrorRules} {
		for _, rule := range rules {
			for _, locale := range catalog.Languages() {
				if _, _, ok := catalog.Message(locale, rule.key); !ok {
					t.Errorf("%s has no text for %s", locale, rule.key)
				}
			}
		}
	}
}

// Details are shown and copied, for example into a bug report, so they must not
// carry what Git, SSH or an agent printed about credentials.
func TestErrorDetailsHideCredentials(t *testing.T) {
	const secret = "S3cretValue99"
	for _, message := range []string{
		"fatal: unable to access 'https://jon:" + secret + "@example.com/a.git/': gone",
		"fatal: unable to access 'https://" + secret + "@example.com/a.git/': gone",
		"Authorization: Basic " + secret,
		"sent Bearer " + secret + " to the server",
		`{"api_key": "` + secret + `", "model": "x"}`,
		"GITHUB_TOKEN=" + secret + " is invalid",
		"--password '" + secret + "' rejected",
		"password: " + secret,
		"key sk-ant-" + secret + " was refused",
		"ghp_" + secret,
	} {
		explained := Translator{Locale: "en"}.ExplainError(errors.New(message), "errors.generic")
		if !explained.Unexplained || explained.Detail == "" {
			t.Errorf("%q has no details", message)
		}
		if strings.Contains(explained.Detail, secret) {
			t.Errorf("details show a credential: %q", explained.Detail)
		}
	}
}

func TestErrorNamesWhatTheRuntimeReported(t *testing.T) {
	tr := Translator{Locale: "en"}
	failure := &c.RuntimeError{Code: "WORKTREE_BRANCH_EXISTS", Message: "The branch already exists.", Details: map[string]any{"branch": "feature/login"}}
	if text := tr.UserError(failure, "userErrors.project"); !strings.Contains(text, "feature/login") {
		t.Errorf("text does not name the branch: %q", text)
	}
	// An SSH host with an earlier Hearth service sends no details.
	failure.Details = nil
	if explained := tr.ExplainError(failure, "userErrors.project"); explained.Unexplained || strings.Contains(explained.Text, "{") {
		t.Errorf("explained without details = %+v", explained)
	}
}
