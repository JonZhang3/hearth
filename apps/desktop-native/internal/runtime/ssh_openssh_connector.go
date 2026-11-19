package runtime

import (
	"context"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"io"
	"strings"
	"time"
)

// OpenSSHConnector authenticates through the packaged askpass bridge. A transport
// is published only after an exec channel proves the chosen host accepted it.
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
		channel, err := transport.Exec("echo HEARTH_SSH_READY")
		if err != nil {
			transport.Close()
			return nil, err
		}
		stop := context.AfterFunc(ctx, func() { transport.Close() })
		defer stop()
		output, readErr := io.ReadAll(io.LimitReader(channel, 64*1024+1))
		if readErr != nil || len(output) > 64*1024 {
			_ = channel.Close()
		}
		waitErr := channel.Wait()
		_ = channel.Close()
		if ctx.Err() != nil {
			transport.Close()
			return nil, ctx.Err()
		}
		if readErr != nil {
			transport.Close()
			return nil, readErr
		}
		if waitErr != nil {
			transport.Close()
			return nil, waitErr
		}
		if len(output) > 64*1024 || strings.TrimSpace(string(output)) != "HEARTH_SSH_READY" {
			transport.Close()
			return nil, fmt.Errorf("SSH host did not complete the connection probe")
		}
		return transport, nil
	}
}
