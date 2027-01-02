package contracts

// The methods for the MCP servers that belong to one role. Each takes a
// HearthmateMcpRequest and answers with a HearthmateMcp. Only the computer that has
// the role may use them.
const (
	HearthmateMcpListMethod = "hearthmate.mcp.list"
	// HearthmateMcpSaveMethod adds a server, or changes the one called Previous.
	HearthmateMcpSaveMethod   = "hearthmate.mcp.save"
	HearthmateMcpRemoveMethod = "hearthmate.mcp.remove"
	// HearthmateMcpAllowMethod lets a server run that was not added in Hearth.
	HearthmateMcpAllowMethod = "hearthmate.mcp.allow"
)

// HearthmateMcpSecret stands in mcp.json for a value that the system's secure
// storage has. A request that saves it back keeps the value.
const HearthmateMcpSecret = "${hearth:secret}"

// What keeps a server of a role from being used.
const (
	HearthmateMcpReady = "ready"
	// HearthmateMcpApproval: the user has not seen yet what it runs or reads.
	HearthmateMcpApproval = "approval"
	// HearthmateMcpSecretMissing: the value Detail is not on this computer.
	HearthmateMcpSecretMissing = "secretMissing"
	// HearthmateMcpVariableMissing: the environment variable Detail is not set.
	HearthmateMcpVariableMissing = "variableMissing"
	// HearthmateMcpCommandMissing: the program Detail is not on this computer.
	HearthmateMcpCommandMissing = "commandMissing"
	// HearthmateMcpInvalid: the entry in the file can't be understood.
	HearthmateMcpInvalid = "invalid"
	// HearthmateMcpOff: the file turns it off.
	HearthmateMcpOff = "off"
	// HearthmateMcpFailed: the agent could not get it.
	HearthmateMcpFailed = "failed"
)

// HearthmateMcpRequest is what the methods take. ID is that of the role.
type HearthmateMcpRequest struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Previous is the name of the server to change. It is empty for a new one.
	Previous string `json:"previous,omitempty"`
	// Revision is that of the server the user saw.
	Revision string     `json:"revision,omitempty"`
	Config   *McpConfig `json:"config,omitempty"`
}

// HearthmateMcp lists the MCP servers of a role.
type HearthmateMcp struct {
	File    string                `json:"file"`
	Servers []HearthmateMcpServer `json:"servers"`
	// Unreadable tells that the file has a mistake, so none of its servers is used.
	Unreadable bool `json:"unreadable,omitempty"`
}

// HearthmateMcpServer is one MCP server of a role. Config holds no secret, and is
// missing if the entry is not valid.
type HearthmateMcpServer struct {
	Name     string     `json:"name"`
	Revision string     `json:"revision"`
	Config   *McpConfig `json:"config,omitempty"`
	State    string     `json:"state"`
	Detail   string     `json:"detail,omitempty"`
	// ManagedID and AuthState are for the sign-in to an HTTP server.
	ManagedID string `json:"managedId"`
	AuthState string `json:"authState,omitempty"`
}
