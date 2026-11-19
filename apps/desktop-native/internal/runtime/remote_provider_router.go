package runtime

import (
	"context"
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
	"time"
)

// RemoteProviderRouter implements the explicit-host Provider branches
// of RemoteWorkspaces.route. The shared connection owner supplies a ready Relay;
// this router never creates a separate SSH connection or falls back to local.
type RemoteProviderRouter struct {
	relay func(context.Context, string) (*RemoteRPCClient, error)
}

func NewRemoteProviderRouter(relay func(context.Context, string) (*RemoteRPCClient, error)) *RemoteProviderRouter {
	if relay == nil {
		panic("Provider routing requires the shared Relay owner")
	}
	return &RemoteProviderRouter{relay: relay}
}

// Route returns handled=false only for requests owned by the local Runtime.
// Callers must propagate errors before considering local dispatch.
func (r *RemoteProviderRouter) Route(ctx context.Context, request c.Request) (any, bool, error) {
	switch request.Method {
	case "provider.accounts.add", "provider.accounts.cancelAdd", "provider.accounts.loginProgress":
		if _, err := c.ParseProviderAccountMutationInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.loginInput":
		if _, err := c.ParseProviderAccountLoginInput(request.Params); err != nil {
			return nil, false, err
		}

	case "provider.accounts.remove", "provider.accounts.reauthenticate":
		if _, err := c.ParseProviderAccountTargetInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.list", "provider.accounts.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.select":
		if _, err := c.ParseProviderAccountSelectionInput(request.Params); err != nil {
			return nil, false, err
		}
	default:
		return nil, false, errors.New("unsupported remote Provider operation")
	}

	if len(request.Host) == 0 {
		return nil, false, nil
	}
	host, err := c.ParseExecutionHost(request.Host)
	if err != nil {
		return nil, false, err
	}
	if host.Kind != "ssh" {
		return nil, false, nil
	}
	client, err := r.relay(ctx, *host.ConnectionProfileID)
	if err != nil {
		return nil, true, err
	}
	if !client.BuildCompatible() {
		code := "REMOTE_RELAY_UPGRADE_REQUIRED"
		if hello := client.Hello(); hello != nil && slices.Contains(hello.Capabilities, "relay-lifecycle") {
			code = "REMOTE_RELAY_UPGRADE_PENDING"
		}
		return nil, true, sshPromptError(code, "Complete the existing remote sessions before using features that require a newer service.")
	}
	// Relay requests must shed the desktop host selector to avoid recursive routing
	// on the remote host. Preserve the operation ID and desktop plugin policy.
	timeout := 120 * time.Second
	if request.Method == "provider.accounts.add" || request.Method == "provider.accounts.reauthenticate" {
		timeout = 620 * time.Second
	}
	result, err := client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{ID: &request.ID, Timeout: &timeout, PluginPolicy: request.PluginPolicy})
	return result, true, err
}
