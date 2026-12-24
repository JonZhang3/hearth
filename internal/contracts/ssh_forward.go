package contracts

import "regexp"

// SSHForwardInput identifies the destination as seen from the selected SSH host.
type SSHForwardInput struct {
	ConnectionProfileID string `json:"connectionProfileId"`
	RemoteHost          string `json:"remoteHost"`
	RemotePort          int    `json:"remotePort"`
	// RequestedPort is the local port to listen on. Zero lets Hearth choose.
	RequestedPort int `json:"requestedPort,omitempty"`
	// Saved forwards come back when Hearth starts again.
	Saved bool `json:"saved,omitempty"`
}

// SSHGatewayUser names the desktop to an SSH host's browser gateway.
const SSHGatewayUser = "hearth"

// SSHGateway is a local SOCKS endpoint that leads to one SSH host's loopback.
type SSHGateway struct {
	Port   int    `json:"port"`
	Secret string `json:"secret"`
}

type SSHPortForward struct {
	SSHForwardInput
	ID        string `json:"id"`
	LocalPort int    `json:"localPort"`
	// Unavailable is set while another program holds the local port of a
	// saved forward.
	Unavailable bool `json:"unavailable,omitempty"`
}

// SSHHostPort is a TCP port something on an SSH host listens on.
type SSHHostPort struct {
	Port int `json:"port"`
	// Host reaches the port from the host itself.
	Host string `json:"host"`
	// Name is the program, when the signed-in user may know it.
	Name string `json:"name,omitempty"`
}

// SSHHostPortsMethod asks a Relay for its host's listening ports.
const SSHHostPortsMethod = "sshRelay.ports"

var forwardHostname = regexp.MustCompile("^[A-Za-z0-9_.:-]+$")

func ParseSSHForwardInput(raw []byte) (SSHForwardInput, error) {
	o := readSchemaObject(raw)
	v := SSHForwardInput{ConnectionProfileID: o.text("connectionProfileId", 1, -1), RemoteHost: o.text("remoteHost", 1, 253), RemotePort: int(o.number("remotePort", 1, 65535, true))}
	if _, ok := o.fields["requestedPort"]; ok {
		v.RequestedPort = int(o.number("requestedPort", 0, 65535, true))
	}
	if _, ok := o.fields["saved"]; ok {
		v.Saved = o.boolean("saved")
	}
	if !forwardHostname.MatchString(v.RemoteHost) {
		o.fail("remoteHost", "invalid SSH forwarding destination")
	}
	return v, o.err
}
