package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"golang.org/x/text/unicode/norm"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const legacyClaudeKeychainService = "Claude Code-credentials"

type accountSecurityResult struct {
	status int
	stdout string
}

// ClaudeAccountKeychain keeps credential operations inside Runtime. Secrets are
// passed to security's interactive stdin, never argv or diagnostic messages.
type ClaudeAccountKeychain struct {
	platform string
	username func() string
	run      func([]string, *string) accountSecurityResult
}

func NewClaudeAccountKeychain() *ClaudeAccountKeychain {
	return &ClaudeAccountKeychain{platform: runtime.GOOS, username: claudeAccountKeychainUser, run: runAccountSecurity}
}
func claudeAccountKeychainService(path string) string {
	digest := sha256.Sum256([]byte(norm.NFC.String(path)))
	return legacyClaudeKeychainService + "-" + hex.EncodeToString(digest[:])[:8]
}
func (k *ClaudeAccountKeychain) services(path string) []string {
	if k.platform != "darwin" {
		return nil
	}
	first := claudeAccountKeychainService(path)
	result := []string{first}
	if canonical, err := filepath.EvalSymlinks(path); err == nil {
		if absolute, err := filepath.Abs(canonical); err == nil {
			canonical = absolute
		}
		if service := claudeAccountKeychainService(canonical); service != first {
			result = append(result, service)
		}
	}
	return result
}

var accountKeychainUserPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func claudeAccountKeychainUser() string {
	value := os.Getenv("USER")
	if value == "" {
		value = os.Getenv("USERNAME")
	}
	if value == "" {
		if current, err := user.Current(); err == nil {
			value = current.Username
		}
	}
	if !accountKeychainUserPattern.MatchString(value) {
		return "claude-code-user"
	}
	return value
}
func runAccountSecurity(args []string, input *string) accountSecurityResult {
	if runtime.GOOS != "darwin" {
		return accountSecurityResult{status: -1}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/security", args...)
	if input != nil {
		command.Stdin = strings.NewReader(*input)
	}
	output, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return accountSecurityResult{status: exit.ExitCode(), stdout: string(output)}
		}
		return accountSecurityResult{status: -1}
	}
	return accountSecurityResult{stdout: string(output)}
}

// ExistsService mirrors status-only checks; it does not fetch credential bytes.
func (k *ClaudeAccountKeychain) ExistsService(service string) bool {
	return k.platform == "darwin" && k.run([]string{"find-generic-password", "-s", service}, nil).status == 0
}
func (k *ClaudeAccountKeychain) ReadManaged(path string) *string {
	for _, service := range k.services(path) {
		result := k.run([]string{"find-generic-password", "-s", service, "-a", k.username(), "-w"}, nil)
		if value := trimAccountText(result.stdout); result.status == 0 && value != "" {
			return &value
		}
	}
	return nil
}
func (k *ClaudeAccountKeychain) WriteManaged(path, credential string) error {
	services := k.services(path)
	if len(services) == 0 {
		return nil
	}
	if strings.ContainsAny(credential, "\r\n") {
		return errors.New("Could not restore managed Claude credentials.")
	}
	quote := func(value string) string {
		return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
	}
	input := "add-generic-password -U -s " + quote(services[0]) + " -a " + quote(k.username()) + " -w " + quote(credential) + "\n"
	if k.run([]string{"-i"}, &input).status != 0 {
		return errors.New("Could not restore managed Claude credentials.")
	}
	return nil
}
func (k *ClaudeAccountKeychain) DeleteManaged(path string) {
	for _, service := range k.services(path) {
		k.run([]string{"delete-generic-password", "-s", service, "-a", k.username()}, nil)
	}
}

// HasManagedCredential preserves file precedence and otherwise checks every
// scoped Keychain service concurrently, including the canonical-path alias.
func (k *ClaudeAccountKeychain) HasManagedCredential(path string) bool {
	if _, err := os.Stat(filepath.Join(path, ".credentials.json")); err == nil {
		return true
	}
	services := k.services(path)
	results := make(chan bool, len(services))
	for _, service := range services {
		go func() { results <- k.ExistsService(service) }()
	}
	found := false
	for range services {
		if <-results {
			found = true
		}
	}
	return found
}
