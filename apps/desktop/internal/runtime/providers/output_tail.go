package providers

import (
	"regexp"
	"strings"
	"sync"
)

const outputTailLimit = 4096

// OutputTail keeps the end of what a Provider CLI writes to stderr, which is
// where one that cannot start says why.
type OutputTail struct {
	mu   sync.Mutex
	data []byte
	cut  bool // Earlier output was dropped, perhaps within a line.
}

func (t *OutputTail) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, data...)
	if extra := len(t.data) - outputTailLimit; extra > 0 {
		t.data, t.cut = append(t.data[:0], t.data[extra:]...), true
	}
	return len(data), nil
}

var outputStyle = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// outputSecrets find credentials by scheme, by the prefix a service gives its
// keys, by the name of the setting or header, and in a URL. The first group
// stays, so the message still tells which credential it is about.
var outputSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b((?:bearer|basic)\s+)[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`\b(sk[-_]|rk[-_]|gsk_|xai-|AIza|ya29\.|gh[opsur]_|github_pat_|glpat-|hf_|r8_|AKIA|ASIA|pplx-|nvapi-|csk-|fw_|xox[abeoprs]-|eyJ)[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)((?:api[ _-]?key|[_-]key|[_-]token|\btoken|secret|password|passwd|authorization|credentials?)["']?(?:\s+provided)?\s*[:=]\s*["']?)[^\s"',;:=…]{8,}`),
	regexp.MustCompile(`(://[^/\s:@]*:)[^/\s@]+@`),
}

// String returns the last lines without styling or credentials.
func (t *OutputTail) String() string {
	t.mu.Lock()
	text := DecodeUTF8Text(t.data)
	if t.cut {
		// What is left of a cut line can be a credential without its name.
		_, text, _ = strings.Cut(text, "\n")
	}
	t.mu.Unlock()
	text = outputStyle.ReplaceAllString(text, "")
	for _, secret := range outputSecrets {
		text = secret.ReplaceAllString(text, "${1}…")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(strings.Join(lines[max(0, len(lines)-8):], "\n"))
}
