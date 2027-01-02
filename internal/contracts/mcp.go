package contracts

// McpSupportsWorkingDirectory reports support for a local stdio launch directory.
func McpSupportsWorkingDirectory(kind string, serverURL *string) bool {
	return kind == "codex" || kind == "pi" || kind == "antigravity" || kind == "grok" || kind == "opencode" && serverURL == nil
}

// McpSupportsVariableNames reports whether an Agent's own MCP settings can name an
// environment variable to read a value from.
func McpSupportsVariableNames(kind string) bool { return kind != "antigravity" }

// McpLoadsOwnServers reports an Agent that always loads the MCP servers of its own
// settings, as no launch can turn one off.
func McpLoadsOwnServers(kind string) bool { return kind == "antigravity" || kind == "grok" }

type McpConfig struct {
	Type     string            `json:"type"`
	Command  string            `json:"command,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	EnvVars  *[]string         `json:"envVars,omitempty"`
	Cwd      string            `json:"cwd,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Bearer   string            `json:"bearerTokenEnvVar,omitempty"`
	EnvHeads map[string]string `json:"envHeaders,omitempty"`
}

type McpInventory struct {
	ProviderID                   string                `json:"providerInstanceId"`
	Target                       string                `json:"target"`
	CanToggle                    bool                  `json:"canToggle"`
	ConfigError                  string                `json:"configError,omitempty"`
	NativeError                  string                `json:"nativeError,omitempty"`
	AssociationError             bool                  `json:"associationError,omitempty"`
	Servers                      []McpServer           `json:"servers"`
	AccountConnectors            []McpAccountConnector `json:"accountConnectors,omitempty"`
	AccountConnectorsUnavailable bool                  `json:"accountConnectorsUnavailable,omitempty"`
}

// McpAccountConnector is a read-only entry from the Provider's active account.
type McpAccountConnector struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// McpServer is the credential-free inventory projection.
type McpServer struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint"`
	Enabled   bool   `json:"enabled"`
	GroupID   string `json:"groupId,omitempty"`
	Pending   bool   `json:"syncPending,omitempty"`
	ManagedID string `json:"managedId,omitempty"`
	AuthState string `json:"authState,omitempty"`
}

type McpEditMember struct {
	ProviderID  string `json:"providerInstanceId"`
	Name        string `json:"name"`
	Target      string `json:"target"`
	DisplayName string `json:"displayName"`
	Kind        string `json:"kind"`
	SupportsCwd bool   `json:"supportsCwd,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Error       string `json:"error,omitempty"`
	Status      string `json:"status"`
}

type McpEditSnapshot struct {
	ManagedID       string          `json:"managedId,omitempty"`
	AuthState       string          `json:"authState,omitempty"`
	EditID          string          `json:"editId"`
	Name            string          `json:"name"`
	GroupID         string          `json:"groupId,omitempty"`
	Config          *McpConfig      `json:"config,omitempty"`
	MixedCwd        bool            `json:"mixedCwd,omitempty"`
	ReadOnlyDetails string          `json:"readOnlyDetails,omitempty"`
	Members         []McpEditMember `json:"members"`
	OperationID     string          `json:"operationId,omitempty"`
}

type McpEditResult struct {
	OperationID string          `json:"operationId"`
	Complete    bool            `json:"complete"`
	Pending     bool            `json:"pending,omitempty"`
	Members     []McpEditMember `json:"members"`
	Inventories []McpInventory  `json:"inventories"`
}

type McpOAuthClient struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"`
	Scope        string `json:"scope,omitempty"`
	CallbackHost string `json:"callbackHost,omitempty"`
	CallbackPort int    `json:"callbackPort,omitempty"`
}

type McpAuthorizationResult struct {
	ManagedID          string `json:"managedId"`
	Name               string `json:"name,omitempty"`
	State              string `json:"state"`
	ThreadID           string `json:"threadId,omitempty"`
	ProviderInstanceID string `json:"providerInstanceId,omitempty"`
	// PluginID is set for the server of a service plugin, whose page signs in
	// to it again.
	PluginID string `json:"pluginId,omitempty"`
	// HearthmateID is set for a server of a role, which only its Chats use and its
	// page shows. State can then also be one of the HearthmateMcp states, or
	// HearthmateMcpReady once the server can be used.
	HearthmateID string `json:"hearthmateId,omitempty"`
}
