package contracts

import "encoding/json"

type ProviderCapabilities struct {
	Provider string   `json:"provider"`
	Resume   bool     `json:"resume"`
	Features []string `json:"features"`
}
type ProviderSnapshot struct {
	InstanceID  string       `json:"instanceId"`
	Kind        string       `json:"kind"`
	DisplayName string       `json:"displayName"`
	Status      string       `json:"status"`
	Installed   bool         `json:"installed"`
	Auth        ProviderAuth `json:"auth"`
	Version     *string      `json:"version"`
	Message     *string      `json:"message,omitempty"`
	// NeededVersion is the version to update to: for a Chat to work when Status is
	// incompatible, otherwise for all features.
	NeededVersion                 *string              `json:"neededVersion,omitempty"`
	Models                        []ProviderModel      `json:"models"`
	ModelsStale                   *bool                `json:"modelsStale,omitempty"`
	Capabilities                  ProviderCapabilities `json:"capabilities"`
	SupportsPlan                  *bool                `json:"supportsPlan,omitempty"`
	SupportsAutoAcceptPermissions *bool                `json:"supportsAutoAcceptPermissions,omitempty"`
	RuntimeModes                  *[]string            `json:"runtimeModes,omitempty"`
	DefaultRuntimeMode            *string              `json:"defaultRuntimeMode,omitempty"`
	CheckedAt                     string               `json:"checkedAt"`
}

var providerFeatureValues = map[string][]string{
	"codex":       {"turn.steer", "session.compact", "thread.read", "thread.fork", "model.list", "skills.list", "mcp.status", "mcp.oauth", "account.usage", "account.rateLimits", "approval", "userInput"},
	"claude":      {"turn.steer", "session.compact", "session.fork", "files.rewind", "session.configure", "models.list", "commands.list", "agents.list", "skills.reload", "mcp.status", "usage.context", "permission", "userInput"},
	"opencode":    {"turn.steer", "session.compact", "session.messages", "session.fork", "session.diff", "commands.list", "commands.run", "agents.list", "mcp.status", "mcp.connect", "mcp.disconnect", "mcp.oauth", "permission", "question"},
	"pi":          {"turn.steer", "turn.followUp", "turn.clearQueue", "session.fork", "session.compact", "session.stats", "session.setModel", "session.setThinkingLevel", "resources.skills", "resources.extensions", "resources.agents", "resources.commands", "resources.reload", "commands.run", "extensionUi"},
	"antigravity": {"turn.steer", "session.fork", "permission", "userInput"},
	"grok":        {"turn.steer", "session.fork", "permission", "userInput"},
}
var providerRuntimeModeValues = []string{"provider-default", "codex-default", "codex-auto-review", "codex-full-access", "claude-default", "claude-accept-edits", "claude-auto", "claude-bypass", "antigravity-default", "antigravity-accept-edits", "antigravity-auto", "grok-default", "grok-auto", "grok-always-approve"}

// ParseProviderCapabilities validates each Provider's own feature vocabulary;
// similar capabilities across Providers are not interchangeable.
func ParseProviderCapabilities(data []byte) (*ProviderCapabilities, error) {
	o := readSchemaObject(data)
	value := &ProviderCapabilities{Provider: o.oneOf("provider", ProviderKinds...), Resume: o.boolean("resume")}
	if !value.Resume {
		o.fail("resume", "expected true")
	}
	value.Features = o.stringArray("features", -1, 0, -1, providerFeatureValues[value.Provider]...)
	return value, o.err
}
func ParseProviderAuth(data []byte) (*ProviderAuth, error) {
	o := readSchemaObject(data)
	value := &ProviderAuth{Status: o.oneOf("status", "authenticated", "unauthenticated", "not_required", "unknown")}
	for _, field := range []struct {
		key    string
		max    int
		target *string
	}{{"account", 320, &value.Account}, {"label", 120, &value.Label}, {"loginCommand", 200, &value.LoginCommand}} {
		if text := o.optionalText(field.key, 0, -1); text != nil {
			trimmed := trimSchemaURL(*text)
			encoded, _ := json.Marshal(trimmed)
			child := &schemaObject{fields: map[string]json.RawMessage{"value": encoded}}
			*field.target = child.text("value", 1, field.max)
			o.accept(field.key, child.err)
		}
	}
	return value, o.err
}
func ParseProviderSnapshot(data []byte) (*ProviderSnapshot, error) {
	o := readSchemaObject(data)
	value := &ProviderSnapshot{InstanceID: o.text("instanceId", 1, -1), Kind: o.oneOf("kind", ProviderKinds...), DisplayName: o.text("displayName", 1, -1), Status: o.oneOf("status", "checking", "ready", "unavailable", "unauthenticated", "incompatible", "error"), Installed: o.boolean("installed"), Version: o.nullableText("version", 0, -1), Message: o.optionalText("message", 0, -1), NeededVersion: o.optionalText("neededVersion", 1, -1), Models: []ProviderModel{}, DefaultRuntimeMode: o.optionalEnum("defaultRuntimeMode", providerRuntimeModeValues...), CheckedAt: o.dateTime("checkedAt")}
	auth, err := ParseProviderAuth(o.fields["auth"])
	o.accept("auth", err)
	value.Auth = *auth
	caps, err := ParseProviderCapabilities(o.fields["capabilities"])
	o.accept("capabilities", err)
	value.Capabilities = *caps
	for index, raw := range o.array("models", 0, -1) {
		model, err := ParseProviderModel(raw)
		o.acceptIndex("models", index, err)
		value.Models = append(value.Models, *model)
	}
	for key, target := range map[string]**bool{"modelsStale": &value.ModelsStale, "supportsPlan": &value.SupportsPlan, "supportsAutoAcceptPermissions": &value.SupportsAutoAcceptPermissions} {
		if _, exists := o.fields[key]; exists {
			v := o.boolean(key)
			*target = &v
		}
	}
	if _, exists := o.fields["runtimeModes"]; exists {
		modes := o.stringArray("runtimeModes", -1, 0, -1, providerRuntimeModeValues...)
		value.RuntimeModes = &modes
	}
	return value, o.err
}
