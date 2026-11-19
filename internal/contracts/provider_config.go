package contracts

import (
	"encoding/json"
	"math"
	"strings"
)

// ProviderInstanceConfig retains environment binding names, never resolved
// secret values. Raw object order is preserved for the original cache digest.
type ProviderInstanceConfig struct {
	InstanceID           string          `json:"instanceId"`
	Kind                 string          `json:"kind"`
	DisplayName          string          `json:"displayName"`
	Enabled              bool            `json:"enabled"`
	BinaryPath           string          `json:"binaryPath"`
	HomePath             *string         `json:"homePath,omitempty"`
	ShadowHomePath       *string         `json:"shadowHomePath,omitempty"`
	LaunchArgs           []string        `json:"launchArgs"`
	TerminalLaunchArgs   *[]string       `json:"terminalLaunchArgs,omitempty"`
	ServerURL            *string         `json:"serverUrl,omitempty"`
	AgentDir             *string         `json:"agentDir,omitempty"`
	EnvironmentVariables json.RawMessage `json:"environmentVariables"`
}

func ParseProviderInstanceConfig(data []byte) (*ProviderInstanceConfig, error) {
	o := readSchemaObject(data)
	o.defaultValue("launchArgs", "[]")
	o.defaultValue("environmentVariables", "{}")
	value := &ProviderInstanceConfig{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", "codex", "claude", "opencode", "pi"), DisplayName: o.text("displayName", 1, -1), Enabled: o.boolean("enabled"), BinaryPath: o.text("binaryPath", 1, -1), HomePath: o.optionalText("homePath", 1, -1), ShadowHomePath: o.optionalText("shadowHomePath", 1, -1), LaunchArgs: o.stringArray("launchArgs", 32, 1, 1024), AgentDir: o.optionalText("agentDir", 1, -1)}
	if _, exists := o.fields["terminalLaunchArgs"]; exists {
		args := o.stringArray("terminalLaunchArgs", 64, 1, 1024)
		for _, arg := range args {
			if strings.ContainsRune(arg, 0) {
				o.fail("terminalLaunchArgs", "NUL argument is forbidden")
			}
		}
		value.TerminalLaunchArgs = &args
	}
	if _, exists := o.fields["serverUrl"]; exists {
		url := o.url("serverUrl", math.MaxInt)
		value.ServerURL = &url
	}
	env := o.child("environmentVariables")
	for key := range env.fields {
		if key == "__proto__" {
			continue
		}
		if key == "" {
			env.fail(key, "expected nonempty environment name")
		}
		env.text(key, 1, -1)
	}
	o.accept("environmentVariables", env.err)
	value.EnvironmentVariables = append(json.RawMessage{}, o.fields["environmentVariables"]...)
	// Zod record parsing skips __proto__ before value validation. Preserve every
	// other key's insertion order so the original cache fingerprint remains stable.
	if _, exists := env.fields["__proto__"]; exists && env.err == nil {
		decoder := json.NewDecoder(strings.NewReader(string(value.EnvironmentVariables)))
		_, _ = decoder.Token()
		var sanitized strings.Builder
		sanitized.WriteByte('{')
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				o.fail("environmentVariables", err.Error())
				break
			}
			var raw json.RawMessage
			if err := decoder.Decode(&raw); err != nil {
				o.fail("environmentVariables", err.Error())
				break
			}
			key := token.(string)
			if key == "__proto__" {
				continue
			}
			if sanitized.Len() > 1 {
				sanitized.WriteByte(',')
			}
			encoded, _ := json.Marshal(key)
			sanitized.Write(encoded)
			sanitized.WriteByte(':')
			sanitized.Write(raw)
		}
		sanitized.WriteByte('}')
		value.EnvironmentVariables = json.RawMessage(sanitized.String())
	}
	return value, o.err
}
