package runtime

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// sshHostLookup is the name known_hosts records a host under.
func sshHostLookup(config *c.SSHResolvedConfig) string {
	if config.HostKeyAlias != nil && *config.HostKeyAlias != "" {
		return *config.HostKeyAlias
	}
	if config.Port != 22 {
		return "[" + config.Hostname + "]:" + strconv.Itoa(config.Port)
	}
	return config.Hostname
}
func sshHostHash(salt []byte, host string) []byte {
	hash := hmac.New(sha1.New, salt)
	hash.Write([]byte(host))
	return hash.Sum(nil)
}

// Node's base64 decoder accepts both alphabets, ignores nonalphabet bytes and
// incomplete tails. Known-host hashes must still decode to exactly SHA-1 length.
func sshLooseBase64(value string) []byte {
	var clean strings.Builder
	for _, ch := range value {
		if ch == '=' {
			break
		}
		switch {
		case ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '+' || ch == '/':
			clean.WriteRune(ch)
		case ch == '-':
			clean.WriteByte('+')
		case ch == '_':
			clean.WriteByte('/')
		}
	}
	text := clean.String()
	if len(text)%4 == 1 {
		text = text[:len(text)-1]
	}
	decoded, _ := base64.RawStdEncoding.DecodeString(text)
	return decoded
}
func sshHostPatternMatches(pattern, host string) bool {
	if strings.HasPrefix(pattern, "|1|") {
		parts := strings.Split(pattern, "|")
		if len(parts) != 4 || parts[2] == "" || parts[3] == "" {
			return false
		}
		expected := sshLooseBase64(parts[3])
		actual := sshHostHash(sshLooseBase64(parts[2]), host)
		return hmac.Equal(expected, actual)
	}
	// Known-host wildcards differ from file globs: dots are ordinary and only
	// * and ? are special. Use UTF-16 positions and JS non-Unicode case folding.
	atom := parseSSHHostPattern(pattern)
	input := sshUTF16Units(host)
	positions := map[int]bool{0: true}
	for _, token := range atom {
		next := map[int]bool{}
		for position := range positions {
			switch token.kind {
			case '*':
				for end := position; end <= len(input); end++ {
					if end > position && sshJSLineTerminator(input[end-1]) {
						break
					}
					next[end] = true
				}
			case '?':
				if position < len(input) && !sshJSLineTerminator(input[position]) {
					next[position+1] = true
				}
			default:
				if position < len(input) && sshGlobRuneEqual(token.literal, input[position], true, false) {
					next[position+1] = true
				}
			}
		}
		positions = next
	}
	return positions[len(input)]
}
func sshJSLineTerminator(ch rune) bool {
	return ch == '\n' || ch == '\r' || ch == '\u2028' || ch == '\u2029'
}
func sshUTF16Units(value string) []rune {
	units := utf16.Encode([]rune(value))
	result := make([]rune, len(units))
	for i, unit := range units {
		result[i] = rune(unit)
	}
	return result
}
func parseSSHHostPattern(pattern string) []sshGlobAtom {
	result := []sshGlobAtom{}
	for _, ch := range sshUTF16Units(pattern) {
		kind := 'l'
		if ch == '*' || ch == '?' {
			kind = ch
		}
		result = append(result, sshGlobAtom{kind: kind, literal: ch})
	}
	return result
}
func sshHostsMatch(patterns, host string) bool {
	included := false
	for _, pattern := range strings.Split(patterns, ",") {
		if strings.HasPrefix(pattern, "!") {
			if sshHostPatternMatches(pattern[1:], host) {
				return false
			}
		} else if sshHostPatternMatches(pattern, host) {
			included = true
		}
	}
	return included
}

func readSSHKnownHosts(path string) (string, error) {
	if path == "none" || path == "/dev/null" {
		return "", nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > 8*1024*1024 {
		return "", errors.New("SSH known_hosts exceeds its read limit.")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 8*1024*1024+1))
	if err != nil {
		return "", err
	}
	if len(raw) > 8*1024*1024 {
		return "", errors.New("SSH known_hosts exceeds its read limit.")
	}
	return strings.ToValidUTF8(string(raw), "�"), nil
}
