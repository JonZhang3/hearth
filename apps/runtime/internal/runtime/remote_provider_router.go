package runtime

import (
	"context"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"time"
)

// RemoteProviderRouter implements the explicit-host Provider branches
// of RemoteWorktrees.route. The shared connection owner supplies a ready Relay;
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
	case "provider.update":
		if _, err := c.ParseProviderConfigurationRequest(request.Method, request.Params); err != nil {
			return nil, false, err
		}
	case "provider.refresh":
		if _, err := c.ParseProviderRefreshRequest(request.Method, request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.add":
		if _, err := c.ParseProviderAccountAddInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.rename":
		if _, err := c.ParseProviderAccountRenameInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.arrange":
		if _, err := c.ParseProviderAccountRotationInput(request.Params); err != nil {
			return nil, false, err
		}
	case "provider.accounts.cancelAdd", "provider.accounts.loginProgress":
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
		return nil, false, sshPromptError("REMOTE_EXECUTION_REQUIRED", "This Provider operation must run on its SSH host.")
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
	// Relay requests must shed the desktop host selector to avoid recursive routing
	// on the remote host. Preserve the operation ID and desktop plugin policy.
	timeout := 120 * time.Second
	if request.Method == "provider.accounts.add" || request.Method == "provider.accounts.reauthenticate" {
		timeout = 620 * time.Second
	}
	result, err := client.Request(ctx, request.Method, request.Params, RemoteRPCOptions{ID: &request.ID, Timeout: &timeout, PluginPolicy: request.PluginPolicy})
	return result, true, err
}
