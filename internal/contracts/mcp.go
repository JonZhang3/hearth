package contracts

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
	ProviderID       string      `json:"providerInstanceId"`
	Target           string      `json:"target"`
	CanToggle        bool        `json:"canToggle"`
	NativeError      string      `json:"nativeError,omitempty"`
	AssociationError bool        `json:"associationError,omitempty"`
	Servers          []McpServer `json:"servers"`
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
	Revision    string `json:"revision,omitempty"`
	Error       string `json:"error,omitempty"`
	Status      string `json:"status"`
}

type McpEditSnapshot struct {
	ManagedID       string          `json:"managedId,omitempty"`
	AuthState       string          `json:"authState,omitempty"`
	OAuthClient     *McpOAuthClient `json:"oauthClient,omitempty"`
	EditID          string          `json:"editId"`
	Name            string          `json:"name"`
	GroupID         string          `json:"groupId,omitempty"`
	Config          *McpConfig      `json:"config,omitempty"`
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
}

type McpAuthorizationResult struct {
	ManagedID string `json:"managedId"`
	Name      string `json:"name,omitempty"`
	State     string `json:"state"`
}
