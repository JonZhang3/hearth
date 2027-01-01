package contracts

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// SSHKeyUnprotected is a refused sign-in that did not use a private key, because
// others can access it. Its details name the "file" and, if known, an "account" of them.
const SSHKeyUnprotected = "SSH_KEY_UNPROTECTED"

type SSHError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// JumpHost names the jump host a changed key belongs to, when it is not the
	// host itself.
	JumpHost string `json:"jumpHost,omitempty"`
	// KnownHosts is the file of the person's own that holds a changed key. Hearth
	// can replace the key only while this is empty.
	KnownHosts string `json:"knownHosts,omitempty"`
	// KeyFile and KeyAccount are the details of SSHKeyUnprotected.
	KeyFile    string `json:"keyFile,omitempty"`
	KeyAccount string `json:"keyAccount,omitempty"`
}
type SSHConnectionState struct {
	ConnectionProfileID string `json:"connectionProfileId"`
	Generation          string `json:"generation"`
	Status              string `json:"status"`
	// Recovering tells, while connecting, that the connection was lost and is
	// being tried again, until the host answers or someone disconnects it.
	Recovering bool      `json:"recovering,omitempty"`
	Transport  *string   `json:"transport,omitempty"`
	Error      *SSHError `json:"error,omitempty"`
}

// SSHFailurePasses reports a failure to connect a host that time or the network
// can repair, so that trying again is worthwhile.
func SSHFailurePasses(code string) bool {
	switch code {
	case "SSH_CONNECTION_FAILED", "SSH_CONNECTION_LOST", "SSH_CONNECTION_STALE", "SSH_HOST_UNRESOLVED", "SSH_CONNECTION_REFUSED",
		"SSH_HOST_UNREACHABLE", "REMOTE_COMPUTER_OFFLINE", "REMOTE_CONTROL_RELAY_UNREACHABLE":
		return true
	}
	return false
}

type SSHPrompt struct {
	ID                  string  `json:"id"`
	ConnectionProfileID string  `json:"connectionProfileId"`
	Generation          string  `json:"generation"`
	Kind                string  `json:"kind"`
	Message             string  `json:"message"`
	Fingerprint         *string `json:"fingerprint,omitempty"`
	Algorithm           *string `json:"algorithm,omitempty"`
	// Rejected marks a question asked again because its last answer was wrong.
	Rejected bool `json:"rejected,omitempty"`
	// Changed marks a host key that would replace one trusted before.
	Changed bool `json:"changed,omitempty"`
}

// SSHPasswordlessAction scopes a key operation to its profile. Revocation also
// identifies the original authorization, including after a profile is retargeted.
type SSHPasswordlessAction struct {
	ID              string `json:"id"`
	AuthorizationID string `json:"authorizationId,omitempty"`
}
type SSHPasswordlessAuthorization struct {
	ID                  string    `json:"id"`
	ConnectionProfileID string    `json:"connectionProfileId"`
	Host                string    `json:"host"`
	Port                int       `json:"port"`
	Username            string    `json:"username"`
	Fingerprint         *string   `json:"fingerprint,omitempty"`
	Enabled             bool      `json:"enabled"`
	Status              string    `json:"status"`
	Phase               *string   `json:"phase,omitempty"`
	OperationID         *string   `json:"operationId,omitempty"`
	RemoteMayContainKey bool      `json:"remoteMayContainKey"`
	Error               *SSHError `json:"error,omitempty"`
}

// SSHConnectionEvent includes every original event variant; MarshalJSON emits
// only the selected variant so nullable errors differ from omitted metadata.
type SSHConnectionEvent struct {
	Type                            string
	State                           *SSHConnectionState
	WorktreeID, ConnectionProfileID string
	Checking                        *bool
	Error                           *SSHError
	Prompt                          *SSHPrompt
	ID                              string
	OperationID                     *string
	Authorizations                  []SSHPasswordlessAuthorization
}

func (e SSHConnectionEvent) MarshalJSON() ([]byte, error) {
	value := map[string]any{"type": e.Type}
	switch e.Type {
	case "ssh.connection":
		value["state"] = e.State
	case "ssh.worktree.status":
		value["worktreeId"] = e.WorktreeID
		value["connectionProfileId"] = e.ConnectionProfileID
		value["error"] = e.Error
		if e.Checking != nil {
			value["checking"] = *e.Checking
		}
	case "ssh.prompt":
		value["prompt"] = e.Prompt
	case "ssh.prompt.closed":
		value["id"] = e.ID
	case "ssh.passwordless":
		value["authorizations"] = e.Authorizations
		if e.OperationID != nil {
			value["operationId"] = *e.OperationID
		}
	default:
		return nil, fmt.Errorf("invalid SSH event type %q", e.Type)
	}
	return json.Marshal(value)
}

var schemaUUID = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

func (o *schemaObject) uuid(key string) string {
	value := o.text(key, 0, -1)
	if !schemaUUID.MatchString(value) {
		o.fail(key, "expected UUID")
	}
	return value
}
func (o *schemaObject) optionalUUID(key string) *string {
	if _, exists := o.fields[key]; !exists {
		return nil
	}
	value := o.uuid(key)
	return &value
}
func (o *schemaObject) optionalEnum(key string, allowed ...string) *string {
	if _, exists := o.fields[key]; !exists {
		return nil
	}
	value := o.oneOf(key, allowed...)
	return &value
}
func (o *schemaObject) sshError(key string) *SSHError {
	if _, exists := o.fields[key]; !exists {
		return nil
	}
	child := o.child(key)
	value := &SSHError{Code: child.text("code", 0, -1), Message: child.text("message", 0, -1)}
	if _, ok := child.fields["jumpHost"]; ok {
		value.JumpHost = child.text("jumpHost", 0, 1024)
	}
	if _, ok := child.fields["knownHosts"]; ok {
		value.KnownHosts = child.text("knownHosts", 0, 4096)
	}
	if _, ok := child.fields["keyFile"]; ok {
		value.KeyFile = child.text("keyFile", 0, -1)
	}
	if _, ok := child.fields["keyAccount"]; ok {
		value.KeyAccount = child.text("keyAccount", 0, -1)
	}
	o.accept(key, child.err)
	return value
}
func (o *schemaObject) safeSSHText(key string) string {
	value := o.text(key, 1, 4096)
	if strings.ContainsAny(value, "\x00\r\n") {
		o.fail(key, "SSH values cannot contain control line breaks.")
	}
	return value
}
func parseSSHState(data []byte) (*SSHConnectionState, error) {
	o := readSchemaObject(data)
	state := &SSHConnectionState{ConnectionProfileID: o.text("connectionProfileId", 1, -1), Generation: o.uuid("generation"), Status: o.oneOf("status", "connecting", "connected", "disconnected", "error"), Transport: o.optionalEnum("transport", "ssh2", "openssh", "paired"), Error: o.sshError("error")}
	if _, ok := o.fields["recovering"]; ok {
		state.Recovering = o.boolean("recovering")
	}
	return state, o.err
}
func parseSSHPrompt(data []byte) (*SSHPrompt, error) {
	o := readSchemaObject(data)
	prompt := &SSHPrompt{ID: o.uuid("id"), ConnectionProfileID: o.text("connectionProfileId", 1, -1), Generation: o.uuid("generation"), Kind: o.oneOf("kind", "host-key", "password", "passphrase", "challenge"), Message: o.text("message", 0, 8192), Fingerprint: o.optionalText("fingerprint", 0, 256), Algorithm: o.optionalText("algorithm", 0, 256)}
	if _, ok := o.fields["rejected"]; ok {
		prompt.Rejected = o.boolean("rejected")
	}
	if _, ok := o.fields["changed"]; ok {
		prompt.Changed = o.boolean("changed")
	}
	return prompt, o.err
}
func parseSSHAuthorization(data []byte) (SSHPasswordlessAuthorization, error) {
	o := readSchemaObject(data)
	value := SSHPasswordlessAuthorization{ID: o.uuid("id"), ConnectionProfileID: o.text("connectionProfileId", 1, -1), Host: o.safeSSHText("host"), Port: int(o.number("port", 1, 65535, true)), Username: o.safeSSHText("username"), Fingerprint: o.optionalText("fingerprint", 0, 256), Enabled: o.boolean("enabled"), Status: o.oneOf("status", "configuring", "configured", "failed", "disabled", "revoking", "revoke-failed"), Phase: o.optionalEnum("phase", "tools", "key", "authentication", "deployment", "verification", "revocation"), OperationID: o.optionalUUID("operationId"), RemoteMayContainKey: o.boolean("remoteMayContainKey"), Error: o.sshError("error")}
	return value, o.err
}
func ParseSSHConnectionEvent(data []byte) (SSHConnectionEvent, error) {
	o := readSchemaObject(data)
	event := SSHConnectionEvent{Type: o.oneOf("type", "ssh.connection", "ssh.worktree.status", "ssh.prompt", "ssh.prompt.closed", "ssh.passwordless")}
	switch event.Type {
	case "ssh.connection":
		state, err := parseSSHState(o.fields["state"])
		o.accept("state", err)
		event.State = state
	case "ssh.worktree.status":
		event.WorktreeID = o.text("worktreeId", 1, -1)
		event.ConnectionProfileID = o.text("connectionProfileId", 1, -1)
		if _, exists := o.fields["checking"]; exists {
			checking := o.boolean("checking")
			event.Checking = &checking
		}
		if !o.isNull("error") {
			if _, exists := o.fields["error"]; !exists {
				o.fail("error", "required nullable error")
			}
			event.Error = o.sshError("error")
		}
	case "ssh.prompt":
		prompt, err := parseSSHPrompt(o.fields["prompt"])
		o.accept("prompt", err)
		event.Prompt = prompt
	case "ssh.prompt.closed":
		event.ID = o.uuid("id")
	case "ssh.passwordless":
		event.OperationID = o.optionalUUID("operationId")
		event.Authorizations = []SSHPasswordlessAuthorization{}
		for i, raw := range o.array("authorizations", 0, -1) {
			value, err := parseSSHAuthorization(raw)
			o.acceptIndex("authorizations", i, err)
			event.Authorizations = append(event.Authorizations, value)
		}
	}
	return event, o.err
}

// SSHPromptAnswer is scoped to a prompt and its connection generation. Value is
// omitted for host-key decisions and cancellations; it must never be persisted.
type SSHPromptAnswer struct {
	ID         string  `json:"id"`
	Generation string  `json:"generation"`
	Accepted   bool    `json:"accepted"`
	Value      *string `json:"value,omitempty"`
}

func ParseSSHPromptAnswer(data []byte) (SSHPromptAnswer, error) {
	o := readSchemaObject(data)
	value := SSHPromptAnswer{ID: o.uuid("id"), Generation: o.uuid("generation"), Accepted: o.boolean("accepted"), Value: o.optionalText("value", 0, 8192)}
	return value, o.err
}
func ParseSSHPrompts(data []byte) ([]SSHPrompt, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("SSH prompts must be an array")
	}
	result := make([]SSHPrompt, 0, len(raw))
	for _, entry := range raw {
		prompt, err := parseSSHPrompt(entry)
		if err != nil {
			return nil, err
		}
		result = append(result, *prompt)
	}
	return result, nil
}
