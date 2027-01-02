package contracts

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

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
	// AgentModels tells the agent of a Chat which model to give which work.
	AgentModels         []AgentModel    `json:"agentModels"`
	CommitMessageModel  *ModelSelection `json:"commitMessageModel"`
	CommitMessagePrompt string          `json:"commitMessagePrompt"`
	DisabledPluginIDs   *[]string       `json:"disabledPluginIds,omitempty"`
	DisabledSkillIDs    []string        `json:"disabledSkillIds"`
	// ConfigError says why config.toml cannot be used, where the settings shown
	// are the last ones it held validly, or which folders of roles cannot be read.
	// It is never saved.
	ConfigError string `json:"configError,omitempty"`
}

// AgentModel is a model the agent of a Chat may give work to by itself, and the
// user's own words for the work it suits.
//
// One with a name is a role: the user, or an agent on the user's behalf, asks
// for it by that name. Code calls it a profile, since a role is also what the
// author of a Chat message is.
type AgentModel struct {
	// ID names the folder a role is kept in and stays the same when the role gets
	// another name. An entry that never had a name has none.
	ID     string         `json:"id,omitempty"`
	Model  ModelSelection `json:"model"`
	UseFor string         `json:"useFor"`
	Name   string         `json:"name,omitempty"`
	// Avatar is the ID of the role's picture, one that comes with Hearth or one
	// that the user uploaded; see UploadedAgentAvatar.
	Avatar string `json:"avatar,omitempty"`
	// Instructions tell the role how to work. Only the role itself reads them.
	Instructions string `json:"instructions,omitempty"`
}

// The limits keep the list short enough to go to an agent with a message.
const (
	AgentModelLimit             = 20
	AgentModelUseForLimit       = 500
	AgentModelNameLimit         = 40
	AgentModelInstructionsLimit = 8000
)

// AgentProfile is a role as a Chat keeps it. A later change to the role, or its
// removal, leaves the name and the instructions unchanged. The picture is the one
// it had when the Chat began: show the one of its AgentAvatarOwner instead.
type AgentProfile struct {
	// ID is that of the role, empty in Chats from before roles had one.
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Avatar       string `json:"avatar,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// FindAgentProfile finds the role of a name, ignoring case, or returns nil.
func (s *ProviderApplicationSettings) FindAgentProfile(name string) *AgentModel {
	name = strings.TrimSpace(name)
	for i := range s.AgentModels {
		if name != "" && strings.EqualFold(s.AgentModels[i].Name, name) {
			return &s.AgentModels[i]
		}
	}
	return nil
}

const (
	// AgentAvatarSaveMethod stores an uploaded picture, a PNG, and returns its ID.
	AgentAvatarSaveMethod = "agentAvatar.save"
	// AgentAvatarReadMethod returns the PNG of an uploaded picture.
	AgentAvatarReadMethod = "agentAvatar.read"
	// AgentAvatarListMethod returns an AgentAvatarOwner for every role there was.
	AgentAvatarListMethod = "agentAvatar.list"
	// HearthmatesChanged is the event after any role changed, came or went.
	HearthmatesChanged = "hearthmates.changed"
	// AgentAvatarSize is the width and height of a role's picture.
	AgentAvatarSize = 256
)

// AgentAvatar is a picture that crosses to the Runtime or back.
type AgentAvatar struct {
	ID   string `json:"id,omitempty"`
	Data []byte `json:"data,omitempty"`
}

// AgentAvatarOwner tells which picture a role has now or, once it is gone, had
// last. Chats show that one.
type AgentAvatarOwner struct {
	ID string `json:"id"`
	// Name is what the role was called when it got its ID. It finds the role of a
	// Chat from before that, which knows only the name.
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// CurrentAgentAvatar is the picture to show for a role in a Chat: that of its
// owner, or the one the Chat kept if the role is unknown.
func CurrentAgentAvatar(owners []AgentAvatarOwner, id, name, kept string) string {
	for _, owner := range owners {
		if id != "" && owner.ID == id || id == "" && name != "" && strings.EqualFold(owner.Name, name) {
			return owner.Avatar
		}
	}
	return kept
}

var (
	agentAvatarID       = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)
	uploadedAgentAvatar = regexp.MustCompile(`^upload-[0-9a-f]{64}$`)
)

// UploadedAgentAvatar reports whether the ID names a picture the user uploaded.
// Its hash is that of the file, so a picture never changes under its ID.
func UploadedAgentAvatar(id string) bool { return uploadedAgentAvatar.MatchString(id) }

// ValidAgentModelID reports whether the ID can name a role's folder. A folder that
// the user copied has a name of its own, so any plain name will do.
func ValidAgentModelID(id string) bool {
	return id != "" && len(id) <= 200 && id[0] != '.' && !strings.ContainsAny(id, "/\\:\x00")
}

// ParseAgentModel checks one entry of AgentModels.
func ParseAgentModel(data []byte) (AgentModel, error) {
	o := readSchemaObject(data)
	for _, key := range []string{"id", "name", "avatar", "instructions"} {
		o.defaultValue(key, `""`)
	}
	value := AgentModel{
		ID:           o.text("id", 0, 200),
		UseFor:       o.text("useFor", 0, AgentModelUseForLimit),
		Name:         strings.TrimSpace(o.text("name", 0, AgentModelNameLimit)),
		Avatar:       o.text("avatar", 0, 80),
		Instructions: o.text("instructions", 0, AgentModelInstructionsLimit),
	}
	if value.Avatar != "" && !agentAvatarID.MatchString(value.Avatar) {
		o.fail("avatar", "expected the ID of a picture")
	}
	if value.ID != "" && !ValidAgentModelID(value.ID) {
		o.fail("id", "expected the name of a folder")
	}
	model, err := ParseModelSelection(o.fields["model"])
	o.accept("model", err)
	if err == nil {
		value.Model = *model
	}
	return value, o.err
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
	o.defaultValue("agentModels", "[]")
	value := &ProviderApplicationSettings{CheckForUpdates: o.boolean("checkForUpdates"), AutoRefreshUsage: o.boolean("autoRefreshUsage"), PromptSuggestions: o.boolean("promptSuggestions"), CommitMessagePrompt: o.text("commitMessagePrompt", 0, 4000), DisabledSkillIDs: o.stringArray("disabledSkillIds", 1000, 1, -1)}
	for key, target := range map[string]**ModelSelection{"defaultChatModel": &value.DefaultChatModel, "chatTitleModel": &value.ChatTitleModel, "promptSuggestionModel": &value.PromptSuggestionModel, "commitMessageModel": &value.CommitMessageModel} {
		o.defaultValue(key, "null")
		if !o.isNull(key) {
			model, err := ParseModelSelection(o.fields[key])
			o.accept(key, err)
			*target = model
		}
	}
	value.AgentModels = []AgentModel{}
	if o.isNull("agentModels") {
		o.fields["agentModels"] = json.RawMessage("[]")
	}
	for i, raw := range o.array("agentModels", 0, AgentModelLimit) {
		model, err := ParseAgentModel(raw)
		o.acceptIndex("agentModels", i, err)
		if value.FindAgentProfile(model.Name) != nil {
			o.fail("agentModels", "two entries have the name "+model.Name)
		}
		if model.ID != "" && slices.ContainsFunc(value.AgentModels, func(other AgentModel) bool { return other.ID == model.ID }) {
			o.fail("agentModels", "two entries have the ID "+model.ID)
		}
		value.AgentModels = append(value.AgentModels, model)
	}
	if _, exists := o.fields["configError"]; exists {
		// The desktop reads the settings with this too, and shows the error.
		value.ConfigError = o.text("configError", 0, -1)
	}
	if _, exists := o.fields["disabledPluginIds"]; exists {
		ids := o.stringArray("disabledPluginIds", -1, 0, -1)
		value.DisabledPluginIDs = &ids
	}
	return value, o.err
}
