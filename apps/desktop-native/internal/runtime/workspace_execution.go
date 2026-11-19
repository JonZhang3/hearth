package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

// WorkspaceExecutionStorage resolves durable ownership atomically; availability
// and connection status must not change the host selected for a Workspace.
type WorkspaceExecutionStorage interface {
	ResolveWorkspaceBinding(string) (*c.ProjectHostBinding, error)
}

func ResolveWorkspaceHost(storage WorkspaceExecutionStorage, workspaceID string) (c.ExecutionHost, error) {
	binding, err := storage.ResolveWorkspaceBinding(workspaceID)
	if err != nil {
		return c.ExecutionHost{}, err
	}
	return binding.Host, nil
}

// AssertLocalWorkspace guards operations on this process's filesystem/processes.
func AssertLocalWorkspace(storage WorkspaceExecutionStorage, workspaceID string) error {
	host, err := ResolveWorkspaceHost(storage, workspaceID)
	if err != nil {
		return err
	}
	if host.Kind != "local" {
		return &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "This operation must run on the Workspace SSH host.", Retryable: true}
	}
	return nil
}
