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
	// AddedAt is when the Skill was installed, or last written if no
	// installer recorded it.
	AddedAt    string `json:"addedAt,omitempty"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	// Update is nil for a Skill without an installer's record.
	Update *SkillUpdate `json:"update,omitempty"`
	// Removal is nil for a Skill that Hearth cannot delete.
	Removal *SkillRemoval `json:"removal,omitempty"`
}

// SkillUpdate compares an installed Skill with its repository.
type SkillUpdate struct {
	Status    string `json:"status"` // idle, current, available, error, unsupported
	Reason    string `json:"reason,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
	// Modified lists the local changes an update overwrites. Unverified
	// reports that it is not known whether there are any.
	Modified   []string `json:"modified,omitempty"`
	Unverified bool     `json:"unverified,omitempty"`
}

// SkillRemoval is what deleting a Skill does.
type SkillRemoval struct {
	Directories []string `json:"directories"`        // Moved to the Trash.
	Links       []string `json:"links,omitempty"`    // Deleted, as they lead there.
	Includes    []string `json:"includes,omitempty"` // Other Skills inside them.
	Keeps       []string `json:"keeps,omitempty"`    // Copies that stay installed.
}

type SkillDiscoveryFailure struct {
	InstanceID  string `json:"instanceId"`
	DisplayName string `json:"displayName"`
	Message     string `json:"message"`
}

type SkillInventory struct {
	Skills   []DiscoveredSkill       `json:"skills"`
	Failures []SkillDiscoveryFailure `json:"failures"`
	// UsageReady reports that the Agents' sessions on this computer were read,
	// so a Skill without LastUsedAt has no recorded use. UsageFailures names
	// the Providers with sessions that could not be read.
	UsageReady    bool     `json:"usageReady"`
	UsageFailures []string `json:"usageFailures,omitempty"`
}
