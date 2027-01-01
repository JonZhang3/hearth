package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"syscall"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type accountCredentialObservation struct {
	known bool
	value *string
}

func readAccountCredentialFile(path string) accountCredentialObservation {
	raw, err := os.ReadFile(path)
	if err != nil {
		return accountCredentialObservation{known: os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)}
	}
	text := providers.DecodeUTF8Text(raw)
	return accountCredentialObservation{known: true, value: &text}
}
func accountCredentialChanged(initial, current accountCredentialObservation) bool {
	return initial.known && current.known && current.value != nil && !core.SameValue(initial.value, current.value)
}
func readClaudeCredentialObservation(path string, keychain *ClaudeAccountKeychain) accountCredentialObservation {
	file := readAccountCredentialFile(filepath.Join(path, ".credentials.json"))
	if !file.known {
		return file
	}
	scoped := keychain.ReadManaged(path)
	if file.value == nil && scoped == nil {
		return accountCredentialObservation{known: true}
	}
	raw, _ := json.Marshal([]*string{file.value, scoped})
	digest := sha256.Sum256(raw)
	value := hex.EncodeToString(digest[:])
	return accountCredentialObservation{known: true, value: &value}
}

type accountLoginCommand struct {
	owner *ProviderAccountRuntime
	run   func(string, []string, providers.AccountCommandOptions) (string, error)
	// runTerminal runs a sign-in that asks its questions only in a terminal.
	runTerminal func(ctx context.Context, args []string, cwd string, env []string, timeout time.Duration, output func(string), input func(func(string))) error
}

// accountLoginRequest is what a sign-in asks of the Provider: for Pi, the
// model provider to sign in to and whether to save an API key instead.
type accountLoginRequest struct {
	Backend string
	APIKey  bool
	// Remote signs in without a browser on this computer.
	Remote bool
}

func (l *accountLoginCommand) login(ctx context.Context, config c.ProviderInstanceConfig, path string, request accountLoginRequest) (providerAccountIdentity, error) {
	if ctx.Err() != nil {
		return providerAccountIdentity{}, &providers.AccountLoginError{Status: "cancelled", Message: "Provider sign-in was cancelled."}
	}
	source := l.owner.executions.environment()
	overrides := l.owner.executions.accountEnvironment(config, path)
	env, err := BuildProviderEnvironment(config, source, overrides, l.owner.executions.home, l.owner.executions.cwd)
	if err != nil {
		return providerAccountIdentity{}, err
	}
	entries := make([]string, 0, len(env))
	for name, value := range env {
		entries = append(entries, name+"="+value)
	}
	sort.Strings(entries)
	if config.Kind == "pi" {
		return l.loginPi(ctx, config, path, entries, request)
	}
	options := providers.AccountCommandOptions{Context: ctx, Cwd: l.owner.executions.cwd, Env: entries, Timeout: 10 * time.Minute, Interactive: true, ExitGrace: 5 * time.Second}
	options.OnOutput, options.OnInput = l.owner.logins.interaction(config.InstanceID, true)
	if config.Kind == "codex" {
		initial := readAccountCredentialFile(filepath.Join(path, "auth.json"))
		options.ProbeInterval = 500 * time.Millisecond
		options.CompletionProbe = func() (bool, error) {
			return accountCredentialChanged(initial, readAccountCredentialFile(filepath.Join(path, "auth.json"))), nil
		}
		args := []string{"login"}
		if request.Remote {
			args = append(args, "--device-auth")
		}
		if _, err := l.run(config.BinaryPath, args, options); err != nil {
			return providerAccountIdentity{}, err
		}
		identity := readCodexAccountIdentity(path)
		if identity == nil || identity.Email == nil {
			return providerAccountIdentity{}, errors.New("Codex login completed, but the account email was unavailable.")
		}
		return providerAccountIdentity{Email: *identity.Email, OrganizationID: identity.OrganizationID, OrganizationName: identity.OrganizationName, WorkspaceID: identity.WorkspaceID, WorkspaceName: identity.WorkspaceName}, nil
	}
	if config.Kind == "grok" {
		args := []string{"login"}
		if request.Remote {
			args = append(args, "--device-auth")
		}
		if _, err := l.run(config.BinaryPath, args, options); err != nil {
			return providerAccountIdentity{}, err
		}
		identity := readGrokAccountIdentity(path)
		if identity == nil || identity.Email == nil {
			return providerAccountIdentity{}, errors.New("Grok Build login completed, but the account email was unavailable.")
		}
		return providerAccountIdentity{Email: *identity.Email, OrganizationID: identity.OrganizationID, OrganizationName: identity.OrganizationName}, nil
	}
	initial := readClaudeCredentialObservation(path, l.owner.removal.keychain)
	options.ProbeInterval = time.Second
	options.CompletionProbe = func() (bool, error) {
		return accountCredentialChanged(initial, readClaudeCredentialObservation(path, l.owner.removal.keychain)), nil
	}
	if _, err := l.run(config.BinaryPath, []string{"auth", "login", "--claudeai"}, options); err != nil {
		return providerAccountIdentity{}, err
	}
	status, err := l.run(config.BinaryPath, []string{"auth", "status", "--json"}, providers.AccountCommandOptions{Cwd: options.Cwd, Env: entries, Timeout: 20 * time.Second})
	if err != nil {
		return providerAccountIdentity{}, err
	}
	return readClaudeLoginIdentity(status, path)
}

// loginPi signs a Pi account in to one model provider. Pi asks its questions
// only in a terminal, so the sign-in runs in one the person answers through
// the sign-in dialog.
func (l *accountLoginCommand) loginPi(ctx context.Context, config c.ProviderInstanceConfig, path string, env []string, request accountLoginRequest) (providerAccountIdentity, error) {
	if !c.ValidProviderAccountBackend(request.Backend) {
		return providerAccountIdentity{}, errors.New("Choose the model provider to sign in to.")
	}
	args := []string{config.BinaryPath, "auth", "login", request.Backend}
	if request.APIKey {
		args = append(args, "--api-key")
	} else if request.Remote {
		args = append(args, "--no-browser")
	}
	output, input := l.owner.logins.interaction(config.InstanceID, request.APIKey)
	if l.runTerminal == nil {
		return providerAccountIdentity{}, errors.New("Pi sign-in needs a terminal.")
	}
	if err := l.runTerminal(ctx, args, l.owner.executions.cwd, env, 10*time.Minute, output, input); err != nil {
		return providerAccountIdentity{}, err
	}
	backends := readPiBackends(filepath.Join(path, "auth.json"))
	if !slices.Contains(backends, request.Backend) {
		return providerAccountIdentity{}, errors.New("Pi sign-in ended without saving credentials.")
	}
	return providerAccountIdentity{Backends: backends}, nil
}

func readClaudeLoginIdentity(statusOutput, path string) (providerAccountIdentity, error) {
	var status map[string]any
	if json.Unmarshal([]byte(statusOutput), &status) != nil {
		status = nil
	}
	config := readClaudeStateObject(filepath.Join(path, ".claude.json"))
	if config == nil {
		config = readClaudeStateObject(filepath.Join(path, ".config.json"))
	}
	oauth := accountObject(config["oauthAccount"])
	credentials := readClaudeStateObject(filepath.Join(path, ".credentials.json"))
	email := firstAccountString(accountString(accountObject(status["account"]), "email"), accountString(status, "email"), accountString(oauth, "emailAddress"), accountString(oauth, "email"), accountString(accountObject(credentials["claudeAiOauth"]), "email"))
	if email == nil {
		return providerAccountIdentity{}, errors.New("Claude login completed, but the account email was unavailable.")
	}
	return providerAccountIdentity{Email: *email,
		OrganizationID:   firstAccountString(accountString(status, "organizationUuid"), accountString(status, "organizationId"), accountString(oauth, "organizationUuid"), accountString(oauth, "organizationId")),
		OrganizationName: firstAccountString(accountString(status, "organizationName"), accountString(oauth, "organizationName"))}, nil
}
