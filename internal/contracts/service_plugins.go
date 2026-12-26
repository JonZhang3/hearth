package contracts

// States of a service plugin. ServicePluginAvailable is one that is not added.
const (
	ServicePluginAvailable      = "available"
	ServicePluginDownloading    = "downloading"
	ServicePluginSigningIn      = "signing_in"
	ServicePluginConnected      = "connected"
	ServicePluginSignInRequired = "sign_in_required"
	ServicePluginDisconnected   = "disconnected"
)

// What the agents may do with a connected service.
const (
	ServiceAccessRead  = "read"
	ServiceAccessWrite = "write"
)

// Why connecting failed, besides the reasons a Skill download gives.
const (
	ServicePluginSignInFailed  = "signIn"
	ServicePluginStorageFailed = "storage"
)

// Where a connection the user already has for the same service comes from.
const (
	ServiceDuplicateAgent     = "agent"     // An MCP server in the agent's own settings.
	ServiceDuplicateHearth    = "hearth"    // An MCP server the user manages in Hearth.
	ServiceDuplicateConnector = "connector" // A connector of the user's Claude account, or an app of their ChatGPT account.
	ServiceDuplicatePlugin    = "plugin"    // A plugin installed in the agent.
)

// ServicePlugin is an online service that every local agent can use once the
// user connects it: the official Skills for it, and its tools.
type ServicePlugin struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Category   string `json:"category"`
	Developer  string `json:"developer"`
	License    string `json:"license"`
	Repository string `json:"repository"`
	State      string `json:"state"`
	// Failure is why the last attempt to connect did not finish.
	Failure string `json:"failure,omitempty"`
	Account string `json:"account,omitempty"`
	Access  string `json:"access,omitempty"`
	// ReadOnlyOption tells that the service itself can refuse every change.
	ReadOnlyOption bool                  `json:"readOnlyOption,omitempty"`
	Version        *ServicePluginVersion `json:"version,omitempty"`
	Previous       *ServicePluginVersion `json:"previous,omitempty"`
	Update         *ServicePluginUpdate  `json:"update,omitempty"`
	// Damaged tells that the Skills on disk are not the ones downloaded, so no
	// agent gets them until they are downloaded again.
	Damaged bool                 `json:"damaged,omitempty"`
	Skills  []ServicePluginSkill `json:"skills"`
	// Own are the ways the agents reach the service without the plugin.
	Own []ServiceDuplicate `json:"own,omitempty"`
}

// Added reports whether the user has the plugin, signed in or not.
func (p ServicePlugin) Added() bool {
	return p.State == ServicePluginConnected || p.State == ServicePluginSignInRequired || p.State == ServicePluginDisconnected
}

type ServicePluginVersion struct {
	Commit string `json:"commit"`
	Date   string `json:"date"`
}

type ServicePluginUpdate struct {
	ServicePluginVersion
	// Permissions are what the new version may do and the present one may not.
	// The user confirms them before the version is used.
	Permissions []ServicePluginPermission `json:"permissions,omitempty"`
}

// ServicePluginPermission is a script a Skill brings, or a tool it may use
// without asking.
type ServicePluginPermission struct {
	Skill  string `json:"skill"`
	Script string `json:"script,omitempty"`
	Tools  string `json:"tools,omitempty"`
}

type ServicePluginSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	// Shadowed names the agents that use the user's own Skill of this name.
	Shadowed []string `json:"shadowed,omitempty"`
}

// ServiceDuplicate is a way an agent already reaches a plugin's service.
type ServiceDuplicate struct {
	Kind               string `json:"kind"`
	ProviderInstanceID string `json:"providerInstanceId"`
	ProviderName       string `json:"providerName"`
	ProviderKind       string `json:"providerKind"`
	Name               string `json:"name"`
	// Kept tells that the agent uses this one, and gets only the Skills of the
	// plugin.
	Kept bool `json:"kept,omitempty"`
	// Fixed marks one the agent always loads, so that it is always kept.
	Fixed bool `json:"fixed,omitempty"`
}

// ServicePluginRequest is the input of every "plugins." method.
type ServicePluginRequest struct {
	ID string `json:"pluginId"`
	// Own lists the servers of the agents that are to go on with theirs.
	Own []ServiceDuplicate `json:"own,omitempty"`
	// Confirmed is the commit whose new permissions the user accepted.
	Confirmed string `json:"confirmed,omitempty"`
	Skill     string `json:"skill,omitempty"`
	Enabled   bool   `json:"enabled,omitempty"`
	Access    string `json:"access,omitempty"`
}
