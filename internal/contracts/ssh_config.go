package contracts

// SSHResolvedConfig is the transport-neutral output of OpenSSH's effective
// configuration resolver. Managed identity overlays never enter this DTO.
type SSHResolvedConfig struct {
	Hostname              string   `json:"hostname"`
	User                  *string  `json:"user,omitempty"`
	Port                  int      `json:"port"`
	IdentityFiles         []string `json:"identityFiles"`
	IdentityAgent         *string  `json:"identityAgent,omitempty"`
	IdentitiesOnly        bool     `json:"identitiesOnly"`
	ForwardAgent          string   `json:"forwardAgent"` // "no", "yes", or the agent to forward.
	GSSAPIAuthentication  *bool    `json:"gssapiAuthentication,omitempty"`
	ProxyCommand          *string  `json:"proxyCommand,omitempty"`
	ProxyJump             *string  `json:"proxyJump,omitempty"`
	ControlMaster         string   `json:"controlMaster"`
	ControlPath           *string  `json:"controlPath,omitempty"`
	ControlPersist        string   `json:"controlPersist"`
	UserKnownHostsFiles   []string `json:"userKnownHostsFiles"`
	GlobalKnownHostsFiles []string `json:"globalKnownHostsFiles"`
	StrictHostKeyChecking string   `json:"strictHostKeyChecking"`
	HostKeyAlias          *string  `json:"hostKeyAlias,omitempty"`
	ConnectTimeout        *int     `json:"connectTimeout,omitempty"` // Seconds.
}

func (o *schemaObject) safeSSHTextArray(key string) []string {
	result := []string{}
	for index, raw := range o.array(key, 0, -1) {
		child := readSchemaObject([]byte(`{"value":` + string(raw) + `}`))
		result = append(result, child.safeSSHText("value"))
		o.acceptIndex(key, index, child.err)
	}
	return result
}
func ParseSSHResolvedConfig(data []byte) (*SSHResolvedConfig, error) {
	o := readSchemaObject(data)
	value := &SSHResolvedConfig{Hostname: o.safeSSHText("hostname"), User: o.optionalSafeSSHText("user"), Port: int(o.number("port", 1, 65535, true)), IdentityFiles: o.safeSSHTextArray("identityFiles"), IdentityAgent: o.optionalSafeSSHText("identityAgent"), IdentitiesOnly: o.boolean("identitiesOnly"), ForwardAgent: o.safeSSHText("forwardAgent"), GSSAPIAuthentication: o.optionalSSHBool("gssapiAuthentication"), ProxyCommand: o.optionalSafeSSHText("proxyCommand"), ProxyJump: o.optionalSafeSSHText("proxyJump"), ControlMaster: o.text("controlMaster", 0, -1), ControlPath: o.optionalSafeSSHText("controlPath"), ControlPersist: o.text("controlPersist", 0, -1), UserKnownHostsFiles: o.safeSSHTextArray("userKnownHostsFiles"), GlobalKnownHostsFiles: o.safeSSHTextArray("globalKnownHostsFiles"), StrictHostKeyChecking: o.text("strictHostKeyChecking", 0, -1), HostKeyAlias: o.optionalSafeSSHText("hostKeyAlias")}
	if _, ok := o.fields["connectTimeout"]; ok {
		seconds := int(o.number("connectTimeout", 0, 1<<31-1, true))
		value.ConnectTimeout = &seconds
	}
	return value, o.err
}

type SSHConfigHostSummary struct {
	Alias           string  `json:"alias"`
	Hostname        string  `json:"hostname"`
	Port            int     `json:"port"`
	Username        string  `json:"username"`
	IdentityFile    *string `json:"identityFile,omitempty"`
	ProxyCommand    *string `json:"proxyCommand,omitempty"`
	ProxyJump       *string `json:"proxyJump,omitempty"`
	AlreadyImported bool    `json:"alreadyImported"`
}
type SSHConfigHostListResult struct {
	Hosts          []SSHConfigHostSummary `json:"hosts"`
	MatchCount     int                    `json:"matchCount"`
	TotalHostCount int                    `json:"totalHostCount"`
	HasMore        bool                   `json:"hasMore"`
}

func ParseSSHConfigHostListResult(data []byte) (*SSHConfigHostListResult, error) {
	o := readSchemaObject(data)
	result := &SSHConfigHostListResult{Hosts: []SSHConfigHostSummary{}, MatchCount: int(o.number("matchCount", 0, 9007199254740991, true)), TotalHostCount: int(o.number("totalHostCount", 0, 9007199254740991, true)), HasMore: o.boolean("hasMore")}
	for index, raw := range o.array("hosts", 0, 100) {
		host := readSchemaObject(raw)
		result.Hosts = append(result.Hosts, SSHConfigHostSummary{Alias: host.safeSSHText("alias"), Hostname: host.safeSSHText("hostname"), Port: int(host.number("port", 1, 65535, true)), Username: host.safeSSHText("username"), IdentityFile: host.optionalSafeSSHText("identityFile"), ProxyCommand: host.optionalSafeSSHText("proxyCommand"), ProxyJump: host.optionalSafeSSHText("proxyJump"), AlreadyImported: host.boolean("alreadyImported")})
		o.acceptIndex("hosts", index, host.err)
	}
	return result, o.err
}
