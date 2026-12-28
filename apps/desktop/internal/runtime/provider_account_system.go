package runtime

import (
	"encoding/base64"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// ReadSystemAccount discovers the original default identity from local files
// and status-only Keychain checks, without starting a Provider CLI. Discovery
// failures become unknown; no credential payload crosses the returned boundary.
func (o *ProviderAccountExecutions) ReadSystemAccount(config c.ProviderInstanceConfig, keychain *ClaudeAccountKeychain) (c.ProviderSystemAccountSummary, error) {
	unknown := c.ProviderSystemAccountSummary{AuthStatus: "unknown"}
	env, err := BuildProviderEnvironment(config, o.environment(), nil, o.home, o.cwd)
	if err != nil {
		return unknown, nil
	}
	fallback := env["HOME"]
	if fallback == "" {
		fallback = env["USERPROFILE"]
	}
	if fallback == "" {
		fallback = o.home
	}
	if config.Kind == "pi" {
		backends := readPiBackends(filepath.Join(providerPiAgentDir(config, o.home, o.cwd), "auth.json"))
		if len(backends) == 0 {
			return unknown, nil
		}
		return c.ProviderSystemAccountSummary{AuthStatus: "authenticated", Backends: backends}, nil
	}
	if c.ProviderSharesLogin(config.Kind) {
		return o.logins.System(config.InstanceID), nil
	}
	if config.Kind == "grok" {
		identity := readGrokAccountIdentity(grokDirectory(env, o.home, o.cwd))
		if identity == nil {
			return unknown, nil
		}
		return c.ProviderSystemAccountSummary{AuthStatus: "authenticated", Email: validSystemAccountEmail(identity.Email), Label: identity.OrganizationName}, nil
	}
	if config.Kind == "codex" {
		home := env["CODEX_HOME"]
		if home == "" || !filepath.IsAbs(home) {
			home = filepath.Join(fallback, ".codex")
		}
		if _, err := os.Stat(filepath.Join(home, "auth.json")); err != nil {
			return unknown, nil
		}
		identity := readCodexAccountIdentity(home)
		result := c.ProviderSystemAccountSummary{AuthStatus: "authenticated"}
		if identity != nil {
			result.Email = validSystemAccountEmail(identity.Email)
			result.Label = identity.WorkspaceName
			if result.Label == nil {
				result.Label = identity.OrganizationName
			}
		}
		return result, nil
	}
	shared := env["CLAUDE_CONFIG_DIR"]
	relocated := shared != "" && filepath.IsAbs(shared)
	stateRoot := shared
	service := legacyClaudeKeychainService
	if relocated {
		service = claudeAccountKeychainService(shared)
	} else {
		shared = filepath.Join(providerHome("claude", env, o.home), ".claude")
		var ok bool
		stateRoot, ok = env[providerHomeVariable("claude")]
		if !ok {
			stateRoot = o.home
		}
	}
	state := readClaudeStateObject(filepath.Join(stateRoot, ".claude.json"))
	oauth := accountObject(state["oauthAccount"])
	_, fileErr := os.Stat(filepath.Join(shared, ".credentials.json"))
	if fileErr != nil && !keychain.ExistsService(service) {
		return unknown, nil
	}
	return c.ProviderSystemAccountSummary{AuthStatus: "authenticated", Email: validSystemAccountEmail(firstAccountString(accountString(oauth, "emailAddress"), accountString(oauth, "email"))), Label: accountString(oauth, "organizationName")}, nil
}

type codexAccountIdentity struct {
	Email                                                        *string
	OrganizationID, OrganizationName, WorkspaceID, WorkspaceName *string
}

func accountObject(value any) map[string]any { object, _ := value.(map[string]any); return object }
func accountString(value map[string]any, key string) *string {
	text, ok := value[key].(string)
	if !ok {
		return nil
	}
	text = trimAccountText(text)
	if text == "" {
		return nil
	}
	return &text
}
func firstAccountString(values ...*string) *string {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}
func decodeAccountClaims(value *string) map[string]any {
	if value == nil {
		return nil
	}
	parts := strings.Split(*value, ".")
	if len(parts) < 2 || parts[1] == "" {
		return nil
	}
	payload := strings.SplitN(parts[1], "=", 2)[0]
	// Buffer.from(base64url) accepts either alphabet and ignores nonalphabet bytes.
	var encoded strings.Builder
	for _, r := range payload {
		switch {
		case r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			encoded.WriteRune(r)
		case r == '-' || r == '+':
			encoded.WriteByte('+')
		case r == '_' || r == '/':
			encoded.WriteByte('/')
		}
	}
	raw, err := base64.RawStdEncoding.DecodeString(encoded.String())
	if err != nil {
		return nil
	}
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	return result
}
func readCodexAccountIdentity(home string) *codexAccountIdentity {
	auth := readClaudeStateObject(filepath.Join(home, "auth.json"))
	tokens := accountObject(auth["tokens"])
	claims := decodeAccountClaims(accountString(tokens, "id_token"))
	access := decodeAccountClaims(accountString(tokens, "access_token"))
	scoped := accountObject(claims["https://api.openai.com/auth"])
	accessScoped := accountObject(access["https://api.openai.com/auth"])
	email := firstAccountString(accountString(auth, "email"), accountString(claims, "email"), accountString(access, "email"))
	if email == nil {
		return nil
	}
	return &codexAccountIdentity{Email: email,
		OrganizationID:   firstAccountString(accountString(claims, "organization_id"), accountString(scoped, "organization_id"), accountString(accessScoped, "organization_id")),
		OrganizationName: firstAccountString(accountString(claims, "organization_name"), accountString(scoped, "organization_name"), accountString(accessScoped, "organization_name")),
		WorkspaceID:      firstAccountString(accountString(auth, "account_id"), accountString(claims, "chatgpt_account_id"), accountString(scoped, "chatgpt_account_id"), accountString(access, "chatgpt_account_id"), accountString(accessScoped, "chatgpt_account_id")),
		WorkspaceName:    firstAccountString(accountString(claims, "workspace_name"), accountString(scoped, "workspace_name"), accountString(accessScoped, "workspace_name"))}
}
func validSystemAccountEmail(value *string) *string {
	if value == nil || len(utf16.Encode([]rune(*value))) > 320 {
		return nil
	}
	for _, r := range *value {
		if trimAccountText(string(r)) == "" {
			return nil
		}
	}
	parts := strings.Split(*value, "@")
	if len(parts) != 2 || parts[0] == "" {
		return nil
	}
	dot := strings.LastIndex(parts[1], ".")
	if dot <= 0 || dot == len(parts[1])-1 {
		return nil
	}
	return value
}
