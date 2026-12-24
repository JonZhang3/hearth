package contracts

import (
	"encoding/json"
	"regexp"
)

// ChatSkillsListMethod lists the Skills and commands a Composer offers for a
// Worktree and Provider.
const ChatSkillsListMethod = "chat.skills.list"

// ChatResource is a normalized Composer resource. ParseChatResource enforces the
// discriminated skill/command/agent contract before transport data is consumed.
type ChatResource struct {
	Kind         string       `json:"kind"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	ArgumentHint *string      `json:"argumentHint,omitempty"`
	QuickAction  *string      `json:"quickAction,omitempty"`
	PluginOwner  *PluginOwner `json:"pluginOwner,omitempty"`
	DisplayName  *string      `json:"displayName,omitempty"`
	Icon         *string      `json:"icon,omitempty"`
	Scope        *string      `json:"scope,omitempty"`
	Execution    string       `json:"execution,omitempty"`
	Invocation   string       `json:"invocation,omitempty"`
	Aliases      *[]string    `json:"aliases,omitempty"`
	Source       *string      `json:"source,omitempty"`
}
type PluginOwner struct {
	PluginID    string `json:"pluginId"`
	ComponentID string `json:"componentId"`
}

var pluginResourceIcon = regexp.MustCompile(`^data:image/png;base64,[A-Za-z0-9+/]+={0,2}$`)

func ParseChatResource(data []byte) (*ChatResource, error) {
	o := readSchemaObject(data)
	r := &ChatResource{Kind: o.oneOf("kind", "skill", "command", "agent"), Name: o.text("name", 1, -1), Description: o.text("description", 0, -1), ArgumentHint: o.optionalText("argumentHint", 0, -1)}
	if r.Kind == "skill" {
		r.QuickAction = o.optionalEnum("quickAction", "simplify")
		r.DisplayName = o.optionalText("displayName", 0, -1)
		r.Icon = o.optionalText("icon", 0, -1)
		if r.Icon != nil && !pluginResourceIcon.MatchString(*r.Icon) {
			o.fail("icon", "expected PNG data URL")
		}
		r.Scope = o.optionalEnum("scope", "project", "personal", "plugin", "builtin", "managed")
		r.Execution = o.oneOf("execution", "file", "native")
		r.Invocation = trimSchemaURL(o.text("invocation", 0, -1))
		if r.Invocation == "" {
			o.fail("invocation", "expected nonempty invocation")
		}
		if _, exists := o.fields["pluginOwner"]; exists {
			child := o.child("pluginOwner")
			r.PluginOwner = &PluginOwner{PluginID: child.text("pluginId", 0, -1), ComponentID: child.text("componentId", 0, -1)}
			o.accept("pluginOwner", child.err)
		}
	}
	if r.Kind == "command" {
		r.Source = o.optionalEnum("source", "command", "mcp")
	}
	if r.Kind == "skill" || r.Kind == "command" {
		if raw, exists := o.fields["aliases"]; exists {
			var values []json.RawMessage
			if json.Unmarshal(raw, &values) != nil || values == nil {
				o.fail("aliases", "expected string array")
			} else {
				aliases := make([]string, 0, len(values))
				for _, value := range values {
					child := readSchemaObject([]byte(`{"value":` + string(value) + `}`))
					alias := trimSchemaURL(child.text("value", 0, -1))
					o.accept("aliases", child.err)
					if alias == "" {
						o.fail("aliases", "expected nonempty alias")
					}
					aliases = append(aliases, alias)
				}
				r.Aliases = &aliases
			}
		}
	}
	return r, o.err
}
