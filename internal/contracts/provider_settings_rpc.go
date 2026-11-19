package contracts

import "fmt"

type ProviderApplicationSettingsUpdateInput struct {
	Patch ProviderApplicationSettingsPatch `json:"patch"`
}

func ParseProviderApplicationSettingsRequest(method string, data []byte) (any, error) {
	o := readSchemaObject(data)
	switch method {
	case "provider.applicationSettings.get":
		return struct{}{}, o.err
	case "provider.applicationSettings.update":
		patch, err := ParseProviderApplicationSettingsPatch(o.fields["patch"])
		o.accept("patch", err)
		return ProviderApplicationSettingsUpdateInput{Patch: patch}, o.err
	default:
		return nil, fmt.Errorf("unsupported Provider application settings method: %s", method)
	}
}
