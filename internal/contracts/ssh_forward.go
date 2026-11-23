package contracts

import "regexp"

// SSHForwardInput identifies the destination as seen from the selected SSH host.
type SSHForwardInput struct {
	ConnectionProfileID string `json:"connectionProfileId"`
	RemoteHost          string `json:"remoteHost"`
	RemotePort          int    `json:"remotePort"`
}

type SSHPortForward struct {
	SSHForwardInput
	ID        string `json:"id"`
	LocalPort int    `json:"localPort"`
}

var forwardHostname = regexp.MustCompile("^[A-Za-z0-9_.:-]+$")

func ParseSSHForwardInput(raw []byte) (SSHForwardInput, error) {
	o := readSchemaObject(raw)
	v := SSHForwardInput{ConnectionProfileID: o.text("connectionProfileId", 1, -1), RemoteHost: o.text("remoteHost", 1, 253), RemotePort: int(o.number("remotePort", 1, 65535, true))}
	if !forwardHostname.MatchString(v.RemoteHost) {
		o.fail("remoteHost", "invalid SSH forwarding destination")
	}
	return v, o.err
}
