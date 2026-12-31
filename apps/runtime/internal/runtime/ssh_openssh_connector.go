package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OpenSSHConnector authenticates through the packaged askpass bridge. The
// transport is published only after it has signed in for all its channels;
// SSHConnectionManager then proves an exec channel. relays provides what carries
// the channels where OpenSSH cannot share a sign-in.
// No credentials are retained outside OpenSSHTransport's existing secret owner.
func OpenSSHConnector(helper string, relays *RelayInstaller) SSHTransportConnector {
	if helper == "" {
		panic("OpenSSH requires the packaged native askpass helper")
	}
	return func(ctx context.Context, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath string, ask func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		transport, err := NewOpenSSHTransport(target, config, trustPath, helper, ask, nil)
		if err != nil {
			return nil, err
		}
		if err := transport.Start(ctx, relays); err != nil {
			transport.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		return transport, nil
	}
}
