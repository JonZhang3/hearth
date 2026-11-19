package contracts

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
)

type ProviderEnvironmentBinding struct {
	TargetName string `json:"targetName"`
	SourceName string `json:"sourceName"`
}

// ProviderSettingsPatch keeps nullable paths distinct from omitted paths.
type ProviderSettingsPatch map[string]json.RawMessage

var providerEnvironmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ParseProviderSettingsPatch(data []byte) (ProviderSettingsPatch, error) {
	o := readSchemaObject(data)
	result := ProviderSettingsPatch{}
	put := func(key string, value any) { raw, err := json.Marshal(value); o.accept(key, err); result[key] = raw }
	put("instanceId", o.text("instanceId", 1, -1))
	if _, exists := o.fields["enabled"]; exists {
		put("enabled", o.boolean("enabled"))
	}
	for _, key := range []string{"displayName", "binaryPath", "homePath", "shadowHomePath", "agentDir"} {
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
	if _, exists := o.fields["environmentBindings"]; exists {
		bindings := []ProviderEnvironmentBinding{}
		for index, raw := range o.array("environmentBindings", 0, 100) {
			child := readSchemaObject(raw)
			binding := ProviderEnvironmentBinding{TargetName: trimSchemaURL(child.text("targetName", 0, -1)), SourceName: trimSchemaURL(child.text("sourceName", 0, -1))}
			if !providerEnvironmentName.MatchString(binding.TargetName) || !providerEnvironmentName.MatchString(binding.SourceName) {
				child.fail("environmentBindings", "invalid environment variable name")
			}
			o.acceptIndex("environmentBindings", index, child.err)
			bindings = append(bindings, binding)
		}
		put("environmentBindings", bindings)
	}
	return result, o.err
}

// ProviderSettingsConfig is the explicit UI projection; hidden runtime binding
// records and resolved environment values cannot be serialized through this DTO.
type ProviderSettingsConfig struct {
	InstanceID          string                       `json:"instanceId"`
	Kind                string                       `json:"kind"`
	DisplayName         string                       `json:"displayName"`
	Enabled             bool                         `json:"enabled"`
	BinaryPath          string                       `json:"binaryPath"`
	HomePath            *string                      `json:"homePath,omitempty"`
	ShadowHomePath      *string                      `json:"shadowHomePath,omitempty"`
	LaunchArgs          []string                     `json:"launchArgs"`
	TerminalLaunchArgs  *[]string                    `json:"terminalLaunchArgs,omitempty"`
	ServerURL           *string                      `json:"serverUrl,omitempty"`
	AgentDir            *string                      `json:"agentDir,omitempty"`
	EnvironmentBindings []ProviderEnvironmentBinding `json:"environmentBindings"`
}

func ParseProviderSettingsConfig(data []byte) (*ProviderSettingsConfig, error) {
	o := readSchemaObject(data)
	allowed := map[string]bool{"instanceId": true, "kind": true, "displayName": true, "enabled": true, "binaryPath": true, "homePath": true, "shadowHomePath": true, "launchArgs": true, "terminalLaunchArgs": true, "serverUrl": true, "agentDir": true, "environmentBindings": true}
	for key := range o.fields {
		if !allowed[key] {
			o.fail(key, "unexpected UI config field")
		}
	}
	if _, exists := o.fields["environmentBindings"]; !exists {
		o.fail("environmentBindings", "required binding array")
	}
	if o.err != nil {
		return nil, o.err
	}
	// Reuse the exact binding validation without applying editable-field trimming
	// or length restrictions to the complete persisted config projection.
	patchInput, _ := json.Marshal(map[string]json.RawMessage{"instanceId": o.fields["instanceId"], "environmentBindings": o.fields["environmentBindings"]})
	bindings, err := ParseProviderSettingsPatch(patchInput)
	if err != nil {
		return nil, err
	}
	o.fields["environmentVariables"] = json.RawMessage(`{}`)
	raw, err := json.Marshal(o.fields)
	if err != nil {
		return nil, err
	}
	config, err := ParseProviderInstanceConfig(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(config)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	delete(fields, "environmentVariables")
	fields["environmentBindings"] = bindings["environmentBindings"]
	raw, err = json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var result ProviderSettingsConfig
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
