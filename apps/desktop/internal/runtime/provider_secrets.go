package runtime

import (
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// providerSecrets seals and opens sensitive Provider environment values with
// the desktop's secret vault. A Runtime without the vault, such as the SSH
// Relay, can neither save nor use sensitive values.
var providerSecrets struct {
	mu     sync.Mutex
	vault  func(operation, text string) (string, error)
	opened map[string]string // sealed text to its value
}

// SetProviderSecretVault installs the desktop's vault once the Runtime starts.
func SetProviderSecretVault(vault func(operation, text string) (string, error)) {
	providerSecrets.mu.Lock()
	defer providerSecrets.mu.Unlock()
	providerSecrets.vault, providerSecrets.opened = vault, map[string]string{}
}

func providerSecretUnavailable() error {
	return &c.RuntimeError{Code: "PROVIDER_SECRET_UNAVAILABLE", Message: "System secure storage is unavailable for sensitive Provider environment variables."}
}

// providerVault seals or opens a value with the desktop's vault and keeps
// nothing in memory.
func providerVault(operation, text string) (string, error) {
	providerSecrets.mu.Lock()
	vault := providerSecrets.vault
	providerSecrets.mu.Unlock()
	if vault == nil {
		return "", providerSecretUnavailable()
	}
	result, err := vault(operation, text)
	if err == nil && result == "" {
		err = providerSecretUnavailable()
	}
	return result, err
}

func sealProviderSecret(value string) (string, error) {
	sealed, err := providerVault("encrypt", value)
	if err != nil {
		return "", providerSecretUnavailable()
	}
	providerSecrets.mu.Lock()
	providerSecrets.opened[sealed] = value
	providerSecrets.mu.Unlock()
	return sealed, nil
}

// openProviderSecret returns a sealed value. Values stay open in memory for
// the Runtime's lifetime, so a launch does not ask the vault again.
func openProviderSecret(sealed string) (string, error) {
	providerSecrets.mu.Lock()
	vault := providerSecrets.vault
	value, ok := providerSecrets.opened[sealed]
	providerSecrets.mu.Unlock()
	if ok {
		return value, nil
	}
	if vault == nil {
		return "", providerSecretUnavailable()
	}
	value, err := vault("decrypt", sealed)
	if err != nil {
		return "", providerSecretUnavailable()
	}
	providerSecrets.mu.Lock()
	providerSecrets.opened[sealed] = value
	providerSecrets.mu.Unlock()
	return value, nil
}

// appendProviderEnvironmentFingerprint writes the configured variables in
// order. A sensitive value appears only sealed; sealing it again after an
// edit changes the fingerprint.
func appendProviderEnvironmentFingerprint(out *strings.Builder, variables []c.ProviderEnvironmentVariable) {
	out.WriteByte('[')
	for i, variable := range variables {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('[')
		appendPluginJSONString(out, variable.Name)
		out.WriteByte(',')
		appendPluginJSONString(out, variable.Value)
		out.WriteByte(',')
		appendPluginJSONString(out, variable.Secret)
		if variable.Source != "" {
			out.WriteByte(',')
			appendPluginJSONString(out, variable.Source)
		}
		out.WriteByte(']')
	}
	out.WriteByte(']')
}
