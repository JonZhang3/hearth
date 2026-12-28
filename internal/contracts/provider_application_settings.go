package contracts

import "encoding/json"

// ProviderApplicationSettings retains the original singleton document, including
// absent plugin preferences and explicit null model selections.
type ProviderApplicationSettings struct {
	CheckForUpdates bool `json:"checkForUpdates"`
	// AutoRefreshUsage lets Hearth read account usage without being asked after
	// the one read it always makes when it starts.
	AutoRefreshUsage bool            `json:"autoRefreshUsage"`
	DefaultChatModel *ModelSelection `json:"defaultChatModel"`
	ChatTitleModel   *ModelSelection `json:"chatTitleModel"`
	// PromptSuggestions shows what the user may send next in an empty Composer.
	PromptSuggestions bool `json:"promptSuggestions"`
	// PromptSuggestionModel writes them for Providers that offer none of their
	// own. Without it the Chat's own model does.
	PromptSuggestionModel *ModelSelection `json:"promptSuggestionModel"`
	CommitMessageModel    *ModelSelection `json:"commitMessageModel"`
	CommitMessagePrompt   string          `json:"commitMessagePrompt"`
	DisabledPluginIDs     *[]string       `json:"disabledPluginIds,omitempty"`
	DisabledSkillIDs      []string        `json:"disabledSkillIds"`
	// ConfigError says why config.toml cannot be used; the settings shown are
	// the last ones it held validly. It is never saved.
	ConfigError string `json:"configError,omitempty"`
}

// MarshalJSON preserves a present empty options object across persistence/RPC.
func (m ModelSelection) MarshalJSON() ([]byte, error) {
	var options *map[string]any
	if m.Options != nil {
		options = &m.Options
	}
	return json.Marshal(struct {
		InstanceID string          `json:"instanceId"`
		Model      string          `json:"model"`
		Options    *map[string]any `json:"options,omitempty"`
	}{m.InstanceID, m.Model, options})
}

func ParseModelSelection(data []byte) (*ModelSelection, error) {
	o := readSchemaObject(data)
	value := &ModelSelection{InstanceID: o.text("instanceId", 1, -1), Model: o.text("model", 1, -1)}
	if raw, exists := o.fields["options"]; exists {
		var options map[string]any
		if json.Unmarshal(raw, &options) != nil || options == nil {
			o.fail("options", "expected scalar record")
		} else {
			delete(options, "__proto__")
			for _, option := range options {
				switch option.(type) {
				case string, float64, bool:
				default:
					o.fail("options", "expected string, number or boolean")
				}
			}
			value.Options = options
		}
	}
	return value, o.err
}
func ParseProviderApplicationSettings(data []byte) (*ProviderApplicationSettings, error) {
	o := readSchemaObject(data)
	o.defaultValue("checkForUpdates", "true")
	o.defaultValue("autoRefreshUsage", "true")
	o.defaultValue("promptSuggestions", "true")
	o.defaultValue("commitMessagePrompt", `""`)
	o.defaultValue("disabledSkillIds", "[]")
	value := &ProviderApplicationSettings{CheckForUpdates: o.boolean("checkForUpdates"), AutoRefreshUsage: o.boolean("autoRefreshUsage"), PromptSuggestions: o.boolean("promptSuggestions"), CommitMessagePrompt: o.text("commitMessagePrompt", 0, 4000), DisabledSkillIDs: o.stringArray("disabledSkillIds", 1000, 1, -1)}
	for key, target := range map[string]**ModelSelection{"defaultChatModel": &value.DefaultChatModel, "chatTitleModel": &value.ChatTitleModel, "promptSuggestionModel": &value.PromptSuggestionModel, "commitMessageModel": &value.CommitMessageModel} {
		o.defaultValue(key, "null")
		if !o.isNull(key) {
			model, err := ParseModelSelection(o.fields[key])
			o.accept(key, err)
			*target = model
		}
	}
	if _, exists := o.fields["disabledPluginIds"]; exists {
		ids := o.stringArray("disabledPluginIds", -1, 0, -1)
		value.DisabledPluginIDs = &ids
	}
	return value, o.err
}
