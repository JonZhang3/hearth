package i18n

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
	"testing"
)

// Host diagnostics may contain credentials. Only curated localized messages may
// reach the dialog, including when the Runtime returns an unfamiliar error.
func TestUserErrorDoesNotPublishHostSecrets(t *testing.T) {
	tr := Translator{Locale: "zh-CN"}
	secret := "private-password-that-must-not-be-shown"
	for _, reason := range []error{errors.New(secret), &c.RuntimeError{Code: "SSH_AUTHENTICATION_FAILED", Message: secret}, &c.RuntimeError{Code: "ENOSPC", Message: secret}} {
		output := tr.UserError(reason, "userErrors.ssh")
		if output == "" || strings.Contains(output, secret) || strings.Contains(output, "SSH_AUTHENTICATION_FAILED") {
			t.Fatal("host diagnostic crossed the presentation boundary")
		}
	}
	// A storage failure must not be misrepresented as rejected authentication.
	auth := tr.UserError(&c.RuntimeError{Code: "SSH_AUTHENTICATION_FAILED", Message: secret}, "userErrors.ssh")
	disk := tr.UserError(&c.RuntimeError{Code: "ENOSPC", Message: secret}, "userErrors.ssh")
	if auth == disk {
		t.Fatal("storage failure was presented as an authentication rejection")
	}
}

// A Chat send that never started returns to the Composer with one sentence
// saying what to fix. A missing Provider executable must not read as a missing
// file, and an occupied or removed session must not read as a generic retry.
func TestChatSendFailureNamesTheCauseWithoutProviderOutput(t *testing.T) {
	tr := Translator{Locale: "en"}
	raw := "Codex RPC -32603: internal detail /Users/someone/.codex/sessions"
	cases := map[string]error{
		"userErrors.chatProviderLaunch":   errors.New(`exec: "codex": executable file not found in $PATH`),
		"userErrors.chatSessionOccupied":  errors.New("PROVIDER_SESSION_OCCUPIED: The Provider session has another writer."),
		"userErrors.chatSessionArchived":  &c.RuntimeError{Code: "PROVIDER_SESSION_ARCHIVED", Message: "Another app archived this conversation."},
		"userErrors.chatModelUnavailable": &c.RuntimeError{Code: "PROVIDER_MODEL_UNAVAILABLE", Message: "The selected Provider or model is not ready."},
		"userErrors.auth":                 errors.New("HTTP 401 Unauthorized"),
		"userErrors.chatSend":             errors.New(raw),
	}
	for key, reason := range cases {
		output := tr.UserError(reason, "userErrors.chatSend")
		if output != catalog.Format("en", key, nil) || strings.Contains(output, "RPC") || strings.Contains(output, "/Users/") {
			t.Fatalf("%v was presented as %q, want the %s copy", reason, output, key)
		}
	}
}
