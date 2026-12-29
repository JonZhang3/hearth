package contracts

import "encoding/json"

// ProviderApplicationSettingsPatch retains field presence: null model values
// clear a choice, while absent fields preserve it. Parse again at mutation boundaries.
type ProviderApplicationSettingsPatch map[string]json.RawMessage

func ParseProviderApplicationSettingsPatch(data []byte) (ProviderApplicationSettingsPatch, error) {
	o := readSchemaObject(data)
	allowed := map[string]bool{"checkForUpdates": true, "autoRefreshUsage": true, "defaultChatModel": true, "chatTitleModel": true, "promptSuggestions": true, "promptSuggestionModel": true, "agentModels": true, "commitMessageModel": true, "commitMessagePrompt": true, "disabledSkillIds": true}
	for key := range o.fields {
		if !allowed[key] {
			o.fail(key, "unknown settings patch property")
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	normalized, err := ParseProviderApplicationSettings(data)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	patch := ProviderApplicationSettingsPatch{}
	for key := range o.fields {
		patch[key] = fields[key]
	}
	return patch, nil
}

// ApplyProviderApplicationSettingsPatch mirrors ProviderRegistry's merge and
// commit-prompt trimming; model availability must still be checked before saving.
func ApplyProviderApplicationSettingsPatch(current ProviderApplicationSettings, patch ProviderApplicationSettingsPatch) (*ProviderApplicationSettings, error) {
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	validated, err := ParseProviderApplicationSettingsPatch(raw)
	if err != nil {
		return nil, err
	}
	raw, err = json.Marshal(current)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for key, value := range validated {
		fields[key] = value
	}
	if prompt, exists := validated["commitMessagePrompt"]; exists {
		var value string
		if err = json.Unmarshal(prompt, &value); err != nil {
			return nil, err
		}
		fields["commitMessagePrompt"], err = json.Marshal(trimSchemaURL(value))
		if err != nil {
			return nil, err
		}
	}
	raw, err = json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return ParseProviderApplicationSettings(raw)
}
