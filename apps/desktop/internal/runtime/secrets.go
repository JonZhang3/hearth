package runtime

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// maskedSecret stands where a secret was.
const maskedSecret = "[REDACTED]"

// secretPatterns match secrets in well-known formats. A pattern's groups are
// what comes before and after the secret, and stay.
var secretPatterns = []*regexp.Regexp{
	// Private keys, including one whose end is missing.
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`),
	// Authorization headers and passwords inside URLs.
	regexp.MustCompile(`(?i)(\b(?:bearer|basic)[ \t]+)[a-z0-9._~+/-]{16,}=*`),
	regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://[^\s/?#:@]*:)[^\s/?#@]+(@)`),
	// Tokens that name their issuer: OpenAI and Anthropic, GitHub, GitLab,
	// Slack, AWS, Google, npm, PyPI and Stripe.
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\b(?:github_pat_|gh[pousr]_)[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`),
	regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{40,}`),
	regexp.MustCompile(`\b[rs]k_(?:live|test)_[A-Za-z0-9]{16,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`),
	// Environment files and the output of env: the whole value counts.
	regexp.MustCompile(`(?m)(^[ \t]*(?:export[ \t]+)?[A-Z0-9_]*(?:API_?KEY|ACCESS_KEY|PRIVATE_KEY|SECRET|TOKEN|PASSWORD|PASSWD)(?:_[A-Z0-9_]*)?=)[^\r\n]{4,}`),
}

// secretAssignment matches any other value given to a secret's name. Source
// code and messages look the same, so the value decides: see secretValue.
var secretAssignment = regexp.MustCompile(`(?i)(\b[a-z0-9_-]*(?:api[_-]?key|access[_-]?key|private[_-]?key|(?:client[_-]?)?secret|(?:auth)?token|password|passwd)["']?[ \t]*[:=][ \t]*["']?)([^\s"',;]{8,})`)

// secretVariable matches the names of environment variables that hold secrets.
var secretVariable = regexp.MustCompile(`(?i)(?:^|_)(?:api_?key|key|token|secret|password|passwd|credentials?)(?:_|$)`)

// secretPathVariable matches the names of those that say where a secret is.
var secretPathVariable = regexp.MustCompile(`(?i)_(?:file|path|dir)$`)

// maskSecrets masks what looks like a secret in text, and the values of the
// environment's own secrets. It reports whether it masked anything. It works
// by known formats, so a secret in any other format stays.
func maskSecrets(text string, environment []string) (string, bool) {
	masked := text
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		if len(value) >= 8 && secretVariable.MatchString(name) && !secretPath(name, value) {
			masked = strings.ReplaceAll(masked, value, maskedSecret)
		}
	}
	for _, pattern := range secretPatterns {
		masked = pattern.ReplaceAllString(masked, "${1}"+maskedSecret+"${2}")
	}
	masked = secretAssignment.ReplaceAllStringFunc(masked, func(match string) string {
		groups := secretAssignment.FindStringSubmatch(match)
		if !secretValue(groups[2]) {
			return match
		}
		return groups[1] + maskedSecret
	})
	return masked, masked != text
}

// secretPath reports a variable that names where a secret is. A secret can
// start with a slash as well, so the value alone does not tell.
func secretPath(name, value string) bool {
	if !filepath.IsAbs(value) {
		return false
	}
	_, err := os.Stat(value)
	return err == nil || secretPathVariable.MatchString(name)
}

// secretValue tells a secret from a word or an expression: it has both letters
// and digits, and none of the signs of code.
func secretValue(value string) bool {
	return strings.ContainsFunc(value, unicode.IsLetter) && strings.ContainsFunc(value, unicode.IsDigit) &&
		!strings.ContainsAny(value, "()[]{}<>")
}
