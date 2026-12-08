package i18n

import (
	"errors"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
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
