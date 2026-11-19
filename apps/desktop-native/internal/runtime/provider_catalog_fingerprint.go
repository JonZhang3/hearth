package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"strings"
)

// ProviderModelCatalogFingerprint hashes binding names and config only. It never
// reads environment values, credentials or filesystem contents. Field/object
// order and escaping match the original JSON.stringify input for cache reuse.
func ProviderModelCatalogFingerprint(config c.ProviderInstanceConfig) (string, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	configValue, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteByte('{')
	field := func(key string) {
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, key)
		out.WriteByte(':')
	}
	text := func(key, value string) { field(key); appendPluginJSONString(&out, value) }
	text("kind", configValue.Kind)
	text("binaryPath", configValue.BinaryPath)
	if configValue.HomePath != nil {
		text("homePath", *configValue.HomePath)
	}
	if configValue.ShadowHomePath != nil {
		text("shadowHomePath", *configValue.ShadowHomePath)
	}
	field("launchArgs")
	out.WriteByte('[')
	for i, arg := range configValue.LaunchArgs {
		if i > 0 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, arg)
	}
	out.WriteByte(']')
	if configValue.ServerURL != nil {
		text("serverUrl", *configValue.ServerURL)
	}
	if configValue.AgentDir != nil {
		text("agentDir", *configValue.AgentDir)
	}
	field("environmentVariables")
	bindings, err := providerOrderedBindings(configValue.EnvironmentVariables)
	if err != nil {
		return "", err
	}
	out.WriteByte('{')
	for i, binding := range bindings {
		if i > 0 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, binding.TargetName)
		out.WriteByte(':')
		appendPluginJSONString(&out, binding.SourceName)
	}
	out.WriteString("}}")
	digest := sha256.Sum256([]byte(out.String()))
	return hex.EncodeToString(digest[:]), nil
}
