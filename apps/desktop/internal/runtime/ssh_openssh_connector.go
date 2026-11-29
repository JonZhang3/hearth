package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// OpenSSHConnector authenticates through the packaged askpass bridge. Where
// multiplexing is available the transport is published only after its private
// ControlMaster has logged in; SSHConnectionManager then proves an exec channel.
// No credentials are retained outside OpenSSHTransport's existing secret owner.
func OpenSSHConnector(helper string) SSHTransportConnector {
	if helper == "" {
		panic("OpenSSH requires the packaged native askpass helper")
	}
	return func(ctx context.Context, target SSHExecutionTarget, config c.SSHResolvedConfig, trustPath string, ask func(context.Context, SSHQuestion) (string, error)) (SSHTransport, error) {
		ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		transport, err := NewOpenSSHTransport(target, config, trustPath, helper, ask, nil)
		if err != nil {
			return nil, err
		}
		if err := transport.Start(ctx); err != nil {
			transport.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		return transport, nil
	}
}
