package contracts

import (
	"math"
	"strings"
)

// ProviderKinds are the agents Hearth can run. A new one also joins the
// Provider conformance tests of the Runtime, which fail until it has a stand-in.
var ProviderKinds = []string{"codex", "claude", "opencode", "pi", "antigravity", "grok"}

// ProviderEnvironmentVariable is one variable a Provider starts with. A
// sensitive value is kept sealed by the desktop's secret vault: Secret holds the
// sealed text and Value stays empty. Only the Runtime opens it, at launch.
// Source names the Runtime variable the value is read from at each launch,
// written as "$NAME" in config.toml.
type ProviderEnvironmentVariable struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Secret string `json:"secret,omitempty"`
	Source string `json:"source,omitempty"`
}

// ProviderEnvironmentVariableLimit bounds the variables of one instance.
const ProviderEnvironmentVariableLimit = 100

// ProviderInstanceConfig holds sensitive environment values only sealed.
type ProviderInstanceConfig struct {
	InstanceID           string                        `json:"instanceId"`
	Kind                 string                        `json:"kind"`
	DisplayName          string                        `json:"displayName"`
	Enabled              bool                          `json:"enabled"`
	BinaryPath           string                        `json:"binaryPath"`
	HomePath             *string                       `json:"homePath,omitempty"`
	LaunchArgs           []string                      `json:"launchArgs"`
	TerminalLaunchArgs   *[]string                     `json:"terminalLaunchArgs,omitempty"`
	ServerURL            *string                       `json:"serverUrl,omitempty"`
	AgentDir             *string                       `json:"agentDir,omitempty"`
	EnvironmentVariables []ProviderEnvironmentVariable `json:"environmentVariables,omitempty"`
	// AccountSwitching is how the instance moves between its accounts:
	// manual, the default, or automatic when an account reaches its limit.
	AccountSwitching string `json:"accountSwitching,omitempty"`
	// Hearthmate is the ID of the role a launch is for, which gets the Skills of
	// that role. Only the Runtime sets it, in its copy for one Chat.
	Hearthmate string `json:"-"`
}

// Account switching modes of an instance.
const (
	ProviderAccountSwitchingManual    = "manual"
	ProviderAccountSwitchingAutomatic = "automatic"
)

// AutomaticAccountSwitching reports an instance that moves to its next
// account by itself when one reaches its limit.
func (config ProviderInstanceConfig) AutomaticAccountSwitching() bool {
	return config.AccountSwitching == ProviderAccountSwitchingAutomatic
}

func ParseProviderInstanceConfig(data []byte) (*ProviderInstanceConfig, error) {
	o := readSchemaObject(data)
	o.defaultValue("launchArgs", "[]")
	o.defaultValue("environmentVariables", "[]")
	value := &ProviderInstanceConfig{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", ProviderKinds...), DisplayName: o.text("displayName", 1, -1), Enabled: o.boolean("enabled"), BinaryPath: o.text("binaryPath", 1, -1), HomePath: o.optionalText("homePath", 1, -1), LaunchArgs: o.stringArray("launchArgs", 32, 1, 1024), AgentDir: o.optionalText("agentDir", 1, -1)}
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
	if _, exists := o.fields["accountSwitching"]; exists {
		value.AccountSwitching = o.oneOf("accountSwitching", ProviderAccountSwitchingManual, ProviderAccountSwitchingAutomatic)
		if value.AccountSwitching == ProviderAccountSwitchingManual {
			value.AccountSwitching = ""
		}
	}
	value.EnvironmentVariables = []ProviderEnvironmentVariable{}
	seen := map[string]bool{}
	for index, raw := range o.array("environmentVariables", 0, ProviderEnvironmentVariableLimit) {
		child := readSchemaObject(raw)
		variable := ProviderEnvironmentVariable{Name: child.text("name", 1, 128)}
		if _, exists := child.fields["value"]; exists {
			variable.Value = child.text("value", 0, -1)
		}
		if _, exists := child.fields["secret"]; exists {
			variable.Secret = child.text("secret", 1, -1)
		}
		if _, exists := child.fields["source"]; exists {
			variable.Source = child.text("source", 1, 128)
		}
		switch {
		case variable.Source != "" && (!ValidEnvironmentName(variable.Source) || variable.Value != "" || variable.Secret != ""):
			child.fail("source", "a variable read from the Runtime keeps no value")
		case !ValidEnvironmentName(variable.Name):
			child.fail("name", "invalid environment variable name")
		case seen[variable.Name]:
			child.fail("name", "duplicate environment variable name")
		case variable.Secret != "" && variable.Value != "":
			child.fail("value", "a sealed variable keeps no plain value")
		case strings.ContainsRune(variable.Value, 0):
			child.fail("value", "NUL is forbidden")
		}
		seen[variable.Name] = true
		o.acceptIndex("environmentVariables", index, child.err)
		value.EnvironmentVariables = append(value.EnvironmentVariables, variable)
	}
	return value, o.err
}
