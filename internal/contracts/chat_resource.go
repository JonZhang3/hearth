package contracts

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
