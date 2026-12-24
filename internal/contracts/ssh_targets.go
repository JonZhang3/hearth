package contracts

import "encoding/json"

// SSHTargetFields contains durable, non-secret connection configuration.
type SSHTargetFields struct {
	Label                string  `json:"label"`
	Source               string  `json:"source"`
	ConfigHost           *string `json:"configHost,omitempty"`
	Host                 string  `json:"host"`
	Port                 int     `json:"port"`
	Username             string  `json:"username"`
	IdentityFile         *string `json:"identityFile,omitempty"`
	IdentityAgent        *string `json:"identityAgent,omitempty"`
	IdentitiesOnly       *bool   `json:"identitiesOnly,omitempty"`
	GSSAPIAuthentication *bool   `json:"gssapiAuthentication,omitempty"`
	ProxyCommand         *string `json:"proxyCommand,omitempty"`
	ProxyJump            *string `json:"proxyJump,omitempty"`
	// ForwardAgent lets programs on the host use this computer's SSH agent. An
	// imported host without a choice follows its OpenSSH configuration.
	ForwardAgent *bool `json:"forwardAgent,omitempty"`
}
type SSHTarget struct {
	SSHTargetFields
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// SSHTargetUpdate preserves omitted fields; explicit null is invalid.
type SSHTargetUpdate struct {
	Label                *string `json:"label,omitempty"`
	Source               *string `json:"source,omitempty"`
	ConfigHost           *string `json:"configHost,omitempty"`
	Host                 *string `json:"host,omitempty"`
	Port                 *int    `json:"port,omitempty"`
	Username             *string `json:"username,omitempty"`
	IdentityFile         *string `json:"identityFile,omitempty"`
	IdentityAgent        *string `json:"identityAgent,omitempty"`
	IdentitiesOnly       *bool   `json:"identitiesOnly,omitempty"`
	GSSAPIAuthentication *bool   `json:"gssapiAuthentication,omitempty"`
	ProxyCommand         *string `json:"proxyCommand,omitempty"`
	ProxyJump            *string `json:"proxyJump,omitempty"`
	ForwardAgent         *bool   `json:"forwardAgent,omitempty"`
}

func (o *schemaObject) optionalSafeSSHText(key string) *string {
	if _, ok := o.fields[key]; !ok {
		return nil
	}
	value := o.safeSSHText(key)
	return &value
}
func (o *schemaObject) optionalSSHBool(key string) *bool {
	if _, ok := o.fields[key]; !ok {
		return nil
	}
	value := o.boolean(key)
	return &value
}
func parseSSHTargetFields(o *schemaObject) SSHTargetFields {
	value := SSHTargetFields{
		Label:                o.safeSSHText("label"),
		Source:               o.oneOf("source", "ssh-config", "manual"),
		ConfigHost:           o.optionalSafeSSHText("configHost"),
		Host:                 o.safeSSHText("host"),
		Port:                 int(o.number("port", 1, 65535, true)),
		Username:             o.safeSSHText("username"),
		IdentityFile:         o.optionalSafeSSHText("identityFile"),
		IdentityAgent:        o.optionalSafeSSHText("identityAgent"),
		IdentitiesOnly:       o.optionalSSHBool("identitiesOnly"),
		GSSAPIAuthentication: o.optionalSSHBool("gssapiAuthentication"),
		ProxyCommand:         o.optionalSafeSSHText("proxyCommand"),
		ProxyJump:            o.optionalSafeSSHText("proxyJump"),
		ForwardAgent:         o.optionalSSHBool("forwardAgent"),
	}
	if value.Source == "ssh-config" && value.ConfigHost == nil {
		o.fail("configHost", "OpenSSH config-backed targets require configHost.")
	}
	return value
}
func ParseSSHTarget(data []byte) (*SSHTarget, error) {
	o := readSchemaObject(data)
	value := &SSHTarget{SSHTargetFields: parseSSHTargetFields(o), ID: o.text("id", 1, -1), CreatedAt: o.dateTime("createdAt"), UpdatedAt: o.dateTime("updatedAt")}
	return value, o.err
}
func ParseSSHTargetCreate(data []byte) (SSHTargetFields, error) {
	o := readSchemaObject(data)
	value := parseSSHTargetFields(o)
	return value, o.err
}
func ParseSSHTargetUpdate(data []byte) (SSHTargetUpdate, error) {
	o := readSchemaObject(data)
	value := SSHTargetUpdate{}
	if _, ok := o.fields["label"]; ok {
		v := o.safeSSHText("label")
		value.Label = &v
	}
	if _, ok := o.fields["source"]; ok {
		v := o.oneOf("source", "ssh-config", "manual")
		value.Source = &v
	}
	if _, ok := o.fields["configHost"]; ok {
		v := o.safeSSHText("configHost")
		value.ConfigHost = &v
	}
	if _, ok := o.fields["host"]; ok {
		v := o.safeSSHText("host")
		value.Host = &v
	}
	if _, ok := o.fields["port"]; ok {
		v := int(o.number("port", 1, 65535, true))
		value.Port = &v
	}
	if _, ok := o.fields["username"]; ok {
		v := o.safeSSHText("username")
		value.Username = &v
	}
	if _, ok := o.fields["identityFile"]; ok {
		// In an edit, an empty field removes the previous identity override.
		v := o.text("identityFile", 0, 4096)
		if v != "" {
			v = o.safeSSHText("identityFile")
		}
		value.IdentityFile = &v
	}
	if _, ok := o.fields["identityAgent"]; ok {
		v := o.safeSSHText("identityAgent")
		value.IdentityAgent = &v
	}
	if _, ok := o.fields["identitiesOnly"]; ok {
		v := o.boolean("identitiesOnly")
		value.IdentitiesOnly = &v
	}
	if _, ok := o.fields["gssapiAuthentication"]; ok {
		v := o.boolean("gssapiAuthentication")
		value.GSSAPIAuthentication = &v
	}
	if _, ok := o.fields["proxyCommand"]; ok {
		v := o.safeSSHText("proxyCommand")
		value.ProxyCommand = &v
	}
	if _, ok := o.fields["proxyJump"]; ok {
		// As with the identity, an empty field removes the jump host.
		v := o.text("proxyJump", 0, 4096)
		if v != "" {
			v = o.safeSSHText("proxyJump")
		}
		value.ProxyJump = &v
	}
	value.ForwardAgent = o.optionalSSHBool("forwardAgent")
	return value, o.err
}

// Apply validates the entire merged target; a partial source change cannot leave
// an imported profile without its required config alias.
func (p SSHTargetUpdate) Apply(current SSHTarget, updatedAt string) (*SSHTarget, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	p, err = ParseSSHTargetUpdate(raw)
	if err != nil {
		return nil, err
	}
	if p.Label != nil {
		current.Label = *p.Label
	}
	if p.Source != nil {
		current.Source = *p.Source
	}
	if p.ConfigHost != nil {
		current.ConfigHost = p.ConfigHost
	}
	if p.Host != nil {
		current.Host = *p.Host
	}
	if p.Port != nil {
		current.Port = *p.Port
	}
	if p.Username != nil {
		current.Username = *p.Username
	}
	if p.IdentityFile != nil {
		current.IdentityFile = p.IdentityFile
		if *p.IdentityFile == "" {
			current.IdentityFile = nil
		}
	}
	if p.IdentityAgent != nil {
		current.IdentityAgent = p.IdentityAgent
	}
	if p.IdentitiesOnly != nil {
		current.IdentitiesOnly = p.IdentitiesOnly
	}
	if p.GSSAPIAuthentication != nil {
		current.GSSAPIAuthentication = p.GSSAPIAuthentication
	}
	if p.ProxyCommand != nil {
		current.ProxyCommand = p.ProxyCommand
	}
	if p.ForwardAgent != nil {
		current.ForwardAgent = p.ForwardAgent
	}
	if p.ProxyJump != nil {
		current.ProxyJump = p.ProxyJump
		if *p.ProxyJump == "" {
			current.ProxyJump = nil
		}
	}
	current.UpdatedAt = updatedAt
	raw, err = json.Marshal(current)
	if err != nil {
		return nil, err
	}
	return ParseSSHTarget(raw)
}
