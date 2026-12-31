package runtime

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/zalando/go-keyring"
)

// Antigravity keeps one sign-in per computer: in the system's keyring, through the
// same library as Hearth, or in a file where there is no keyring. Since 1.5.30 it
// has two places for it in either, and a flag file names the one it reads.
const (
	antigravityKeyringService = "gemini"
	antigravityKeyringUser    = "antigravity"
	antigravityLoginFile      = "antigravity-oauth-token"
	// antigravityUnifiedSuffix marks the second place, of a "unified" sign-in.
	antigravityUnifiedSuffix = "-unified"
	antigravityUnifiedFlag   = "antigravity-unified-session"
	// antigravityKeyringPause is how long the CLI stays with its file after the
	// keyring did not answer, from the time of its marker file.
	antigravityKeyringPause = time.Hour
	// antigravityKeyringTimeout ends a wait for a keyring that is locked or asks
	// the person something.
	antigravityKeyringTimeout = 5 * time.Second
)

var (
	errAntigravityKeyringSilent = errors.New("the system keyring did not answer")
	errAntigravityLoginMoved    = errors.New("Antigravity's launch arguments keep its sign-in in a folder of their own.")
	errAntigravityLoginChanged  = errors.New("Antigravity's sign-in changed meanwhile. Try again.")
)

// antigravityLogin is a sign-in as the CLI stores it. Its text holds the
// person's tokens: it goes only to the CLI's own store and to Hearth's vault.
type antigravityLogin struct {
	text           string
	unified        bool
	subject, email string // Who it belongs to, as far as it says. They only label it.
	// grant tells one sign-in from another without revealing it. Renewing the
	// access token keeps it; signing in again changes it.
	grant string
}

// parseAntigravityLogin reads a stored sign-in, nil for none. One in a form Hearth
// does not know is kept as it is, so that replacing it loses nothing.
func parseAntigravityLogin(text string) *antigravityLogin {
	var stored struct {
		Token struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
			ID      string `json:"id_token"`
		} `json:"token"`
		ID      string `json:"id_token"`
		Email   string `json:"id_token_email"`
		Unified bool   `json:"unified"`
	}
	if text == "" {
		return nil
	}
	_ = json.Unmarshal([]byte(text), &stored)
	login := &antigravityLogin{text: text, unified: stored.Unified, email: stored.Email}
	token := cmp.Or(stored.ID, stored.Token.ID)
	claims := decodeAccountClaims(&token)
	if subject := accountString(claims, "sub"); subject != nil {
		login.subject = *subject
	}
	if email := accountString(claims, "email"); email != nil {
		login.email = *email
	}
	if validSystemAccountEmail(&login.email) == nil {
		login.email = ""
	}
	digest := sha256.Sum256([]byte(cmp.Or(stored.Token.Refresh, stored.Token.Access, text)))
	login.grant = hex.EncodeToString(digest[:])
	return login
}

// antigravityLoginStore is where the CLI of one instance keeps its sign-in.
type antigravityLoginStore struct {
	shared, private string            // Its folders ~/.gemini and ~/.gemini/antigravity-cli.
	env             map[string]string // The environment the CLI runs with.
	get             func(user string) (string, error)
	set             func(user, text string) error
}

func newAntigravityLoginStore(config c.ProviderInstanceConfig, env map[string]string, home string) (*antigravityLoginStore, error) {
	if antigravityMoved(config) {
		return nil, errAntigravityLoginMoved
	}
	shared := filepath.Join(providerHome(config.Kind, env, home), ".gemini")
	return &antigravityLoginStore{shared: shared, private: filepath.Join(shared, "antigravity-cli"), env: env,
		get: func(user string) (text string, err error) {
			err = answerWithin(antigravityKeyringTimeout, func() (failure error) {
				text, failure = keyring.Get(antigravityKeyringService, user)
				return failure
			})
			if err != nil {
				return "", err
			}
			return text, nil
		},
		set: func(user, text string) error {
			return answerWithin(antigravityKeyringTimeout, func() error { return keyring.Set(antigravityKeyringService, user, text) })
		}}, nil
}

// answerWithin runs a call to the keyring, which can wait for the person for
// as long as they take.
func answerWithin(limit time.Duration, call func() error) error {
	done := make(chan error, 1)
	go func() { done <- call() }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		return errAntigravityKeyringSilent
	}
}

// antigravityContainer matches the control group of a container.
var antigravityContainer = regexp.MustCompile(`docker|containerd|kubepods`)

// usesFile tells whether the CLI leaves the system's keyring alone and keeps its
// sign-in in a file.
func (s *antigravityLoginStore) usesFile() bool {
	variable := func(name string) string { value, _ := providerSourceVariable(s.env, name); return value }
	if forced := strings.ToLower(variable("AGY_CLI_FORCE_FILE_TOKEN_STORAGE")); forced == "1" || forced == "true" {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	if slices.ContainsFunc([]string{"SSH_TTY", "SSH_CLIENT", "SSH_CONNECTION", "WSL_DISTRO_NAME", "WSL_INTEROP"}, func(name string) bool { return variable(name) != "" }) {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if groups, _ := os.ReadFile("/proc/1/cgroup"); antigravityContainer.Match(groups) {
		return true
	}
	marker, err := os.Stat(filepath.Join(s.private, "cache", "antigravity-keyring-unavailable"))
	return err == nil && time.Since(marker.ModTime()) < antigravityKeyringPause
}

// unified tells which of its two places the CLI reads, with its sign-in in a
// file or in the keyring.
func (s *antigravityLoginStore) unified(file bool) bool {
	switch value, _ := providerSourceVariable(s.env, "AGY_UNIFIED_LOGIN"); strings.ToLower(strings.TrimSpace(value)) {
	case "", "1", "true", "on":
	default:
		return false
	}
	_, err := os.Stat(s.flag(file))
	return err == nil
}

// flag is the file whose presence selects the place of a unified sign-in.
func (s *antigravityLoginStore) flag(file bool) string {
	if file {
		return filepath.Join(s.private, antigravityLoginFile+antigravityUnifiedSuffix+"-session")
	}
	return filepath.Join(s.shared, antigravityUnifiedFlag)
}

// place names one of the two places, from its name for an ordinary sign-in.
func antigravityPlace(name string, unified bool) string {
	if unified {
		return name + antigravityUnifiedSuffix
	}
	return name
}

// read returns the sign-in the CLI uses, nil if there is none, and whether it is
// in a file.
func (s *antigravityLoginStore) read() (login *antigravityLogin, file bool, err error) {
	if !s.usesFile() {
		text, err := s.get(antigravityPlace(antigravityKeyringUser, s.unified(false)))
		if err == nil {
			return parseAntigravityLogin(text), false, nil
		}
		// Without an entry, or on Linux without a keyring, the CLI looks for its file.
		absent := errors.Is(err, keyring.ErrNotFound)
		if !absent && (runtime.GOOS != "linux" || errors.Is(err, errAntigravityKeyringSilent)) {
			return nil, false, err
		}
		raw, err := os.ReadFile(s.path(s.unified(false) || s.unified(true)))
		if errors.Is(err, os.ErrNotExist) {
			return nil, !absent, nil
		}
		return parseAntigravityLogin(string(raw)), true, err
	}
	raw, err := os.ReadFile(s.path(s.unified(true)))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return parseAntigravityLogin(string(raw)), true, err
}

func (s *antigravityLoginStore) path(unified bool) string {
	return filepath.Join(s.private, antigravityPlace(antigravityLoginFile, unified))
}

// write replaces the sign-in expected, nil for none, with login where the CLI
// reads it, and checks that the CLI will find it there.
func (s *antigravityLoginStore) write(login, expected *antigravityLogin) error {
	current, file, err := s.read()
	if err != nil {
		return err
	}
	if (current == nil) != (expected == nil) || current != nil && current.text != expected.text {
		// The CLI renewed it, or the person signed in, since it was read.
		return errAntigravityLoginChanged
	}
	if file {
		err = writeFileAtomically(s.path(login.unified), []byte(login.text))
	} else {
		err = s.set(antigravityPlace(antigravityKeyringUser, login.unified), login.text)
	}
	if err != nil {
		return err
	}
	// The flag moves last, so that the CLI never reads a place still empty.
	flags := []string{s.flag(file)}
	if file && !s.usesFile() {
		flags = append(flags, s.flag(false))
	}
	for _, flag := range flags {
		if login.unified {
			err = writeFileAtomically(flag, nil)
		} else if err = os.Remove(flag); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return err
		}
	}
	if current, _, err = s.read(); err == nil && (current == nil || current.text != login.text) {
		err = errAntigravityLoginChanged
	}
	return err
}
