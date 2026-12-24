package runtime

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type SSHHostKey struct {
	Lookup      string `json:"lookup"`
	Algorithm   string `json:"algorithm"`
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint"`
}
type SSHHostTrust struct {
	Status string     `json:"status"`
	Key    SSHHostKey `json:"key"`
}

var sshKeyAlgorithm = regexp.MustCompile(`^[a-zA-Z0-9@._+\-]+$`)

// DescribeSSHHostKey identifies the actual SSH wire key, never an unauthenticated
// scan or independently fetched key. The port and HostKeyAlias follow OpenSSH.
func DescribeSSHHostKey(config *c.SSHResolvedConfig, wire []byte) (SSHHostKey, error) {
	if len(wire) < 4 || len(wire) > 64*1024 {
		return SSHHostKey{}, errors.New("Invalid SSH host key size.")
	}
	length := int(binary.BigEndian.Uint32(wire[:4]))
	if length < 1 || length > 256 || length+4 > len(wire) {
		return SSHHostKey{}, errors.New("Invalid SSH host key algorithm.")
	}
	// Node's ASCII decoder clears each byte's high bit.
	algorithm := make([]byte, length)
	for i, value := range wire[4 : 4+length] {
		algorithm[i] = value & 0x7f
	}
	if !sshKeyAlgorithm.Match(algorithm) {
		return SSHHostKey{}, errors.New("Invalid SSH host key algorithm.")
	}
	sum := sha256.Sum256(wire)
	return SSHHostKey{Lookup: sshHostLookup(config), Algorithm: string(algorithm), Key: base64.StdEncoding.EncodeToString(wire), Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])}, nil
}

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

// EvaluateSSHHostTrust never converts mismatches/revocations to a confirmation.
func EvaluateSSHHostTrust(key SSHHostKey, contents []string, strictPolicy string) (SSHHostTrust, error) {
	matched, trusted, authority := false, false, false
	for _, content := range contents {
		for _, line := range strings.Split(content, "\n") {
			fields := strings.FieldsFunc(strings.Trim(line, sshWhitespace), func(ch rune) bool { return strings.ContainsRune(sshWhitespace, ch) })
			if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
				continue
			}
			marker := ""
			if strings.HasPrefix(fields[0], "@") {
				marker = fields[0]
				fields = fields[1:]
			}
			if len(fields) < 3 || !sshHostsMatch(fields[0], key.Lookup) {
				continue
			}
			if marker == "@revoked" {
				if fields[2] == key.Key {
					return SSHHostTrust{}, sshPromptError("SSH_HOST_KEY_REVOKED", "This SSH host key is revoked.")
				}
				continue
			}
			if marker == "@cert-authority" {
				authority = true
				continue
			}
			if marker != "" {
				return SSHHostTrust{}, sshPromptError("SSH_HOST_TRUST_UNSUPPORTED", "The known_hosts marker requires system OpenSSH verification.")
			}
			matched = true
			if fields[2] == key.Key && fields[1] == key.Algorithm {
				trusted = true
			}
		}
	}
	if trusted {
		return SSHHostTrust{Status: "trusted", Key: key}, nil
	}
	if matched {
		return SSHHostTrust{}, sshPromptError("SSH_HOST_KEY_CHANGED", "The SSH host key changed. Update the trusted key independently before reconnecting.")
	}
	if authority || strings.Contains(key.Algorithm, "-cert-") {
		return SSHHostTrust{}, sshPromptError("SSH_HOST_TRUST_UNSUPPORTED", "SSH host certificates require system OpenSSH verification.")
	}
	if strings.EqualFold(strictPolicy, "yes") || strings.EqualFold(strictPolicy, "true") {
		return SSHHostTrust{}, sshPromptError("SSH_HOST_KEY_REQUIRED", "OpenSSH policy requires a previously trusted SSH host key.")
	}
	return SSHHostTrust{Status: "unknown", Key: key}, nil
}

// SSHHostTrustStore keeps application confirmations separate from user files.
type SSHHostTrustStore struct {
	path string
	mu   sync.Mutex
}

func NewSSHHostTrustStore(path string) *SSHHostTrustStore { return &SSHHostTrustStore{path: path} }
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
func (s *SSHHostTrustStore) Inspect(config *c.SSHResolvedConfig, wire []byte) (SSHHostTrust, error) {
	files := append(append(append([]string{}, config.UserKnownHostsFiles...), config.GlobalKnownHostsFiles...), s.path)
	seen := map[string]bool{}
	unique := []string{}
	for _, file := range files {
		if !seen[file] {
			seen[file] = true
			unique = append(unique, file)
		}
	}
	if len(unique) > 32 {
		return SSHHostTrust{}, errors.New("Too many SSH known_hosts files.")
	}
	contents := make([]string, len(unique))
	for i, file := range unique {
		value, err := readSSHKnownHosts(file)
		if err != nil {
			return SSHHostTrust{}, err
		}
		contents[i] = value
	}
	key, err := DescribeSSHHostKey(config, wire)
	if err != nil {
		return SSHHostTrust{}, err
	}
	return EvaluateSSHHostTrust(key, contents, config.StrictHostKeyChecking)
}
func (s *SSHHostTrustStore) Confirm(key SSHHostKey) (err error) {
	if key.Lookup == "" || strings.ContainsRune(key.Lookup, 0) || strings.ContainsAny(key.Lookup, sshWhitespace) {
		return errors.New("Invalid SSH host lookup.")
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	salt := make([]byte, 20)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	host := "|1|" + base64.StdEncoding.EncodeToString(salt) + "|" + base64.StdEncoding.EncodeToString(sshHostHash(salt, key.Lookup))
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := os.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err = file.Chmod(0600); err != nil {
		return err
	}
	if _, err = io.WriteString(file, host+" "+key.Algorithm+" "+key.Key+"\n"); err != nil {
		return err
	}
	return file.Sync()
}
