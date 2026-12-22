package contracts

import (
	"encoding/json"
	"math"
	"strings"
)

// ProviderEnvironmentVariableView is a variable as Settings shows it. The
// value of a sensitive variable never leaves the Runtime.
type ProviderEnvironmentVariableView struct {
	Name      string `json:"name"`
	Value     string `json:"value,omitempty"`
	Sensitive bool   `json:"sensitive"`
}

// ProviderEnvironmentVariableEdit is a variable as Settings saves it. A nil
// Value keeps the value the variable of that name already has.
type ProviderEnvironmentVariableEdit struct {
	Name      string  `json:"name"`
	Value     *string `json:"value,omitempty"`
	Sensitive bool    `json:"sensitive"`
}

// ProviderSettingsPatch keeps nullable paths distinct from omitted paths.
type ProviderSettingsPatch map[string]json.RawMessage

// ValidEnvironmentName reports a name a process environment can hold. Windows
// has names such as ProgramFiles(x86).
func ValidEnvironmentName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "=\x00")
}

func ParseProviderSettingsPatch(data []byte) (ProviderSettingsPatch, error) {
	o := readSchemaObject(data)
	result := ProviderSettingsPatch{}
	put := func(key string, value any) { raw, err := json.Marshal(value); o.accept(key, err); result[key] = raw }
	put("instanceId", o.text("instanceId", 1, -1))
	if _, exists := o.fields["enabled"]; exists {
		put("enabled", o.boolean("enabled"))
	}
	for _, key := range []string{"displayName", "binaryPath", "homePath", "agentDir"} {
		if _, exists := o.fields[key]; !exists {
			continue
		}
		if key != "displayName" && key != "binaryPath" && o.isNull(key) {
			put(key, nil)
			continue
		}
		text := trimSchemaURL(o.text(key, 0, -1))
		limit := -1
		if key == "displayName" {
			limit = 80
		}
		raw, _ := json.Marshal(text)
		child := &schemaObject{fields: map[string]json.RawMessage{"value": raw}}
		child.text("value", 1, limit)
		o.accept(key, child.err)
		put(key, text)
	}
	if _, exists := o.fields["accountSwitching"]; exists {
		put("accountSwitching", o.oneOf("accountSwitching", ProviderAccountSwitchingManual, ProviderAccountSwitchingAutomatic))
	}
	if _, exists := o.fields["serverUrl"]; exists {
		if o.isNull("serverUrl") {
			put("serverUrl", nil)
		} else {
			put("serverUrl", o.url("serverUrl", math.MaxInt))
		}
	}
	for _, key := range []string{"launchArgs", "terminalLaunchArgs"} {
		if _, exists := o.fields[key]; !exists {
			continue
		}
		max := 32
		if key == "terminalLaunchArgs" {
			max = 64
		}
		args := []string{}
		for index, raw := range o.array(key, 0, max) {
			child := &schemaObject{fields: map[string]json.RawMessage{"value": raw}}
			arg := child.text("value", 0, -1)
			if key == "launchArgs" {
				arg = trimSchemaURL(arg)
			}
			encoded, _ := json.Marshal(arg)
			child.fields["value"] = encoded
			child.text("value", 1, 1024)
			if key == "terminalLaunchArgs" && strings.ContainsRune(arg, 0) {
				child.fail("value", "NUL argument is forbidden")
			}
			o.acceptIndex(key, index, child.err)
			args = append(args, arg)
		}
		put(key, args)
	}
	if _, exists := o.fields["environmentVariables"]; exists {
		variables := []ProviderEnvironmentVariableEdit{}
		seen := map[string]bool{}
		for index, raw := range o.array("environmentVariables", 0, ProviderEnvironmentVariableLimit) {
			child := readSchemaObject(raw)
			variable := ProviderEnvironmentVariableEdit{Name: strings.TrimSpace(child.text("name", 0, 128)), Sensitive: child.boolean("sensitive")}
			if _, exists := child.fields["value"]; exists && !child.isNull("value") {
				value := child.text("value", 0, -1)
				if strings.ContainsRune(value, 0) {
					child.fail("value", "NUL is forbidden")
				}
				variable.Value = &value
			}
			if !ValidEnvironmentName(variable.Name) {
				child.fail("name", "invalid environment variable name")
			} else if seen[variable.Name] {
				child.fail("name", "duplicate environment variable name")
			}
			seen[variable.Name] = true
			o.acceptIndex("environmentVariables", index, child.err)
			variables = append(variables, variable)
		}
		put("environmentVariables", variables)
	}
	return result, o.err
}

// ProviderSettingsConfig is the UI projection of one instance. It carries no
// sealed or opened sensitive value.
type ProviderSettingsConfig struct {
	InstanceID           string                            `json:"instanceId"`
	Kind                 string                            `json:"kind"`
	DisplayName          string                            `json:"displayName"`
	Enabled              bool                              `json:"enabled"`
	BinaryPath           string                            `json:"binaryPath"`
	HomePath             *string                           `json:"homePath,omitempty"`
	LaunchArgs           []string                          `json:"launchArgs"`
	TerminalLaunchArgs   *[]string                         `json:"terminalLaunchArgs,omitempty"`
	ServerURL            *string                           `json:"serverUrl,omitempty"`
	AgentDir             *string                           `json:"agentDir,omitempty"`
	EnvironmentVariables []ProviderEnvironmentVariableView `json:"environmentVariables"`
	AccountSwitching     string                            `json:"accountSwitching,omitempty"`
}

func ParseProviderSettingsConfig(data []byte) (*ProviderSettingsConfig, error) {
	o := readSchemaObject(data)
	allowed := map[string]bool{"instanceId": true, "kind": true, "displayName": true, "enabled": true, "binaryPath": true, "homePath": true, "accountSwitching": true, "launchArgs": true, "terminalLaunchArgs": true, "serverUrl": true, "agentDir": true, "environmentVariables": true}
	for key := range o.fields {
		if !allowed[key] {
			o.fail(key, "unexpected UI config field")
		}
	}
	variables := []ProviderEnvironmentVariableView{}
	seen := map[string]bool{}
	for index, raw := range o.array("environmentVariables", 0, ProviderEnvironmentVariableLimit) {
		child := readSchemaObject(raw)
		allowedVariable := map[string]bool{"name": true, "value": true, "sensitive": true}
		for key := range child.fields {
			if !allowedVariable[key] {
				child.fail(key, "unexpected UI variable field")
			}
		}
		variable := ProviderEnvironmentVariableView{Name: child.text("name", 1, 128), Sensitive: child.boolean("sensitive")}
		if _, exists := child.fields["value"]; exists {
			variable.Value = child.text("value", 0, -1)
		}
		if !ValidEnvironmentName(variable.Name) || seen[variable.Name] {
			child.fail("name", "invalid environment variable name")
		}
		if variable.Sensitive && variable.Value != "" {
			child.fail("value", "a sensitive value is never shown")
		}
		seen[variable.Name] = true
		o.acceptIndex("environmentVariables", index, child.err)
		variables = append(variables, variable)
	}
	if o.err != nil {
		return nil, o.err
	}
	o.fields["environmentVariables"] = []byte("[]")
	raw, err := json.Marshal(o.fields)
	if err != nil {
		return nil, err
	}
	config, err := ParseProviderInstanceConfig(raw)
	if err != nil {
		return nil, err
	}
	return &ProviderSettingsConfig{InstanceID: config.InstanceID, Kind: config.Kind, DisplayName: config.DisplayName, Enabled: config.Enabled, BinaryPath: config.BinaryPath, HomePath: config.HomePath, AccountSwitching: config.AccountSwitching, LaunchArgs: config.LaunchArgs, TerminalLaunchArgs: config.TerminalLaunchArgs, ServerURL: config.ServerURL, AgentDir: config.AgentDir, EnvironmentVariables: variables}, nil
}
