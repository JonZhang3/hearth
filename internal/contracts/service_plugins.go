package contracts

// States of a service plugin. ServicePluginAvailable is one that is not added.
const (
	ServicePluginAvailable      = "available"
	ServicePluginDownloading    = "downloading"
	ServicePluginSigningIn      = "signing_in"
	ServicePluginConnected      = "connected"
	ServicePluginSignInRequired = "sign_in_required"
	ServicePluginDisconnected   = "disconnected"
	// ServicePluginLimited is only for an account: agents can use it, but a call
	// needed a permission that the user did not grant when signing in.
	ServicePluginLimited = "limited"
	// ServicePluginNoRepositories is only for an account: it is signed in, but
	// the user has not chosen a repository yet, so agents only reach public ones.
	ServicePluginNoRepositories = "no_repositories"
)

// Why the list of plugins could not be read from the server.
const (
	PluginServerUnreachable = "unreachable"
	PluginServerUntrusted   = "untrusted" // A plugin was not signed by Hearth.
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
	// The user signed in to an account that is there already instead of another
	// one, or to another account than the one to connect again.
	ServicePluginSameAccount  = "sameAccount"
	ServicePluginOtherAccount = "otherAccount"
	// The user signed out, but the service did not confirm that it withdrew the
	// authorization.
	ServicePluginRevokeFailed = "revoke"
)

// Where a connection the user already has for the same service comes from.
const (
	ServiceDuplicateAgent     = "agent"     // An MCP server in the agent's own settings.
	ServiceDuplicateHearth    = "hearth"    // An MCP server the user manages in Hearth.
	ServiceDuplicateConnector = "connector" // A connector of the user's Claude account, or an app of their ChatGPT account.
	ServiceDuplicatePlugin    = "plugin"    // A plugin installed in the agent.
)

// What an agent may do with a tool of a plugin. The user chooses it for a group
// of tools or for one of them.
const (
	ServiceToolAllow  = "allow"  // Used without asking.
	ServiceToolFollow = "follow" // The permission mode of the Chat decides.
	ServiceToolAsk    = "ask"    // Hearth asks each time, also with full access.
	ServiceToolOff    = "off"    // No agent can use it.
)

// Groups of a plugin's tools.
const (
	ServiceToolsRead  = "read"  // Tools the service marks as changing nothing.
	ServiceToolsWrite = "write" // All others.
)

// ServicePluginList are the plugins that Hearth offers.
type ServicePluginList struct {
	Plugins []ServicePlugin `json:"plugins"`
	// Failure is why they could not be read again. They are then those that were
	// read before, or the ones that are part of the app.
	Failure string `json:"failure,omitempty"`
	Server  string `json:"server,omitempty"` // The address they come from.
}

// ServicePluginMark is how the interface shows a plugin next to other things.
type ServicePluginMark struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon"`            // As SVG.
	Color string `json:"color,omitempty"` // As #rrggbb, or empty for one in the color of the text.
}

// ServicePlugin is an online service that every local agent can use once the
// user connects it: the official Skills for it, and its tools.
type ServicePlugin struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Developer string `json:"developer"`
	// Tagline, About and Examples are in the user's language.
	Tagline  string   `json:"tagline"`
	About    string   `json:"about"`
	Examples []string `json:"examples,omitempty"`
	// License and, before the plugin is added, Skills are empty until
	// "plugins.open" read them.
	License string `json:"license,omitempty"`
	// Repository is the address of the Git repository with the Skills. It is empty for a service without any.
	Repository string `json:"repository,omitempty"`
	// Endpoint is the address of the service's MCP server.
	Endpoint string `json:"endpoint"`
	State    string `json:"state"`
	// Failure is why the last attempt to connect did not finish.
	Failure string `json:"failure,omitempty"`
	// Accounts are those the user added, oldest first. Agents can use every one
	// that is connected.
	Accounts []ServicePluginAccount `json:"accounts,omitempty"`
	// AddingAccount tells that the user is signing in to one more account.
	AddingAccount bool `json:"addingAccount,omitempty"`
	// Code is what the user has to type to finish signing in.
	Code *ServicePluginCode `json:"code,omitempty"`
	// ResourcesURL is where the user chooses what agents can reach, such as
	// repositories. It is empty if the service has no such choice.
	ResourcesURL string `json:"resourcesUrl,omitempty"`
	// ReadOnlyOption tells that the service itself can refuse every change.
	ReadOnlyOption bool `json:"readOnlyOption,omitempty"`
	// Revokes tells that signing out also withdraws the authorization at the
	// service. Otherwise the user does that in the service's settings.
	Revokes  bool                  `json:"revokes,omitempty"`
	Version  *ServicePluginVersion `json:"version,omitempty"`
	Previous *ServicePluginVersion `json:"previous,omitempty"`
	Update   *ServicePluginUpdate  `json:"update,omitempty"`
	// Damaged tells that the Skills on disk are not the ones downloaded, so no
	// agent gets them until they are downloaded again.
	Damaged bool                 `json:"damaged,omitempty"`
	Skills  []ServicePluginSkill `json:"skills"`
	// SkillsFolder is where the downloaded Skills are, each in a folder with its
	// name. An update moves them to another one.
	SkillsFolder string `json:"skillsFolder,omitempty"`
	// Tools are those the service offered when it was last asked.
	Tools []ServicePluginTool `json:"tools,omitempty"`
	// Own are the ways the agents reach the service without the plugin.
	Own []ServiceDuplicate `json:"own,omitempty"`
}

// Added reports whether the user has the plugin, signed in or not.
func (p ServicePlugin) Added() bool {
	return p.State == ServicePluginConnected || p.State == ServicePluginSignInRequired || p.State == ServicePluginDisconnected
}

// ServicePluginCode is a short code, and the service's page that asks for it.
type ServicePluginCode struct {
	Code string `json:"code"`
	URL  string `json:"url"`
}

// ServicePluginAccount is an account of the service. Its state is one of
// ServicePluginConnected, ServicePluginLimited, ServicePluginNoRepositories,
// ServicePluginSignInRequired if
// the sign-in expired or was withdrawn, ServicePluginDisconnected and
// ServicePluginSigningIn.
type ServicePluginAccount struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"` // Empty if the service did not tell.
	State  string `json:"state"`
	Access string `json:"access"`
	// Resources is what the account can reach. It is nil until that was read, for
	// a service without such a choice, and in a ChatPlugin.
	Resources *ServiceResources `json:"resources,omitempty"`
}

// ServiceResources is what an account can reach at the service, by owner.
type ServiceResources struct {
	// Failed tells that nothing could be read yet.
	Failed bool                   `json:"failed,omitempty"`
	Groups []ServiceResourceGroup `json:"groups,omitempty"`
}

// ServiceResourceGroup is what a user or an organization of the service lets the
// account reach.
type ServiceResourceGroup struct {
	Owner string `json:"owner"`
	// All tells that new ones are included as well.
	All bool `json:"all,omitempty"`
	// Suspended tells that the owner paused the access.
	Suspended bool `json:"suspended,omitempty"`
	// Total can be more than the number of Items, of which only so many are read.
	Total int               `json:"total"`
	Items []ServiceResource `json:"items,omitempty"`
}

// ServiceResource is, for example, one repository.
type ServiceResource struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	Private     bool   `json:"private,omitempty"`
}

// ChatPluginsRequest names the Chat whose used plugins to list, or the agent
// whose usable ones.
type ChatPluginsRequest struct {
	ThreadID           string `json:"threadId,omitempty"`
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
}

// ChatPlugin is an account of a plugin that a Chat used or can use.
type ChatPlugin struct {
	ID      string               `json:"id"` // Of the plugin.
	Name    string               `json:"name"`
	Account ServicePluginAccount `json:"account"`
	// Number tells the accounts of the plugin apart, counted from 1. It is 0 if
	// this is the only one.
	Number int `json:"number,omitempty"`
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

// ServicePluginPermission is a script or a hook's command a Skill brings, or a
// tool it may use without asking.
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

// ServicePluginTool is a tool of the service, with what the user allows.
type ServicePluginTool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group"`
	Permission  string `json:"permission"`
}

// ServicePluginApproval is a call of a tool that waits for the user, from an
// agent whose Chat cannot show the question, such as one in a Terminal.
type ServicePluginApproval struct {
	ID           string `json:"id"`
	PluginID     string `json:"pluginId"`
	PluginName   string `json:"pluginName"`
	Tool         string `json:"tool"`
	Arguments    string `json:"arguments,omitempty"`
	ProviderName string `json:"providerName"`
}

// ServicePluginAnswer is the user's answer to a ServicePluginApproval.
type ServicePluginAnswer struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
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
	// Language is that of the user, for the texts of the plugins.
	Language string `json:"language,omitempty"`
	// Account is the ID of the account to change. Connecting without one adds
	// an account.
	Account string `json:"accountId,omitempty"`
	// Own lists the servers of the agents that are to go on with theirs.
	Own []ServiceDuplicate `json:"own,omitempty"`
	// Confirmed is the commit whose new permissions the user accepted.
	Confirmed string `json:"confirmed,omitempty"`
	Skill     string `json:"skill,omitempty"`
	Enabled   bool   `json:"enabled,omitempty"`
	Access    string `json:"access,omitempty"`
	// Permission is for Tool, or for every tool of Group if that is empty.
	Tool       string `json:"tool,omitempty"`
	Group      string `json:"group,omitempty"`
	Permission string `json:"permission,omitempty"`
}
