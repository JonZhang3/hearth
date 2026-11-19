package contracts

type SkillProvider struct {
	InstanceID  string `json:"instanceId"`
	Kind        string `json:"kind"`
	DisplayName string `json:"displayName"`
	Enabled     bool   `json:"enabled"`
}

type SkillExecution struct {
	Kind       string   `json:"kind"`
	Invocation string   `json:"invocation"`
	Aliases    []string `json:"aliases,omitempty"`
}

type SkillSource struct {
	Repository  string `json:"repository"`
	URL         string `json:"url,omitempty"`
	InstalledAt string `json:"installedAt,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

type SkillPluginOwner struct {
	PluginID    string `json:"pluginId"`
	ComponentID string `json:"componentId"`
}

type DiscoveredSkill struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Description         string            `json:"description"`
	Scope               string            `json:"scope"`
	SourceName          string            `json:"sourceName,omitempty"`
	BuiltinProviderKind string            `json:"builtinProviderKind,omitempty"`
	Source              *SkillSource      `json:"source,omitempty"`
	PluginOwner         *SkillPluginOwner `json:"pluginOwner,omitempty"`
	Execution           SkillExecution    `json:"execution"`
	Enabled             bool              `json:"enabled"`
	Manageable          bool              `json:"manageable"`
	Revealable          bool              `json:"revealable"`
	Providers           []SkillProvider   `json:"providers"`
}

type SkillDiscoveryFailure struct {
	InstanceID  string `json:"instanceId"`
	DisplayName string `json:"displayName"`
	Message     string `json:"message"`
}

type SkillInventory struct {
	Skills   []DiscoveredSkill       `json:"skills"`
	Failures []SkillDiscoveryFailure `json:"failures"`
}
