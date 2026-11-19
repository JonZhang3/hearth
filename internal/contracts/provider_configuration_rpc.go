package contracts

import "fmt"

type ProviderConfigurationUpdateParams struct {
	Patch ProviderSettingsPatch `json:"patch"`
}
type ProviderConfigurationDeleteParams struct {
	InstanceID string `json:"instanceId"`
}

// ProviderConfigurationDeleteResult includes selections reconciled after removal.
type ProviderConfigurationDeleteResult struct {
	Removed  bool                         `json:"removed"`
	Settings *ProviderApplicationSettings `json:"settings"`
}

func ParseProviderConfigurationRequest(method string, data []byte) (any, error) {
	object := readSchemaObject(data)
	switch method {
	case "provider.update":
		patch, err := ParseProviderSettingsPatch(object.fields["patch"])
		object.accept("patch", err)
		return ProviderConfigurationUpdateParams{Patch: patch}, object.err
	case "provider.delete":
		value := ProviderConfigurationDeleteParams{InstanceID: object.text("instanceId", 1, -1)}
		return value, object.err
	default:
		return nil, fmt.Errorf("unsupported Provider configuration method: %s", method)
	}
}

func ParseProviderConfigurationDeleteResult(data []byte) (*ProviderConfigurationDeleteResult, error) {
	object := readSchemaObject(data)
	result := &ProviderConfigurationDeleteResult{Removed: object.boolean("removed")}
	settings, err := ParseProviderApplicationSettings(object.fields["settings"])
	object.accept("settings", err)
	result.Settings = settings
	return result, object.err
}
