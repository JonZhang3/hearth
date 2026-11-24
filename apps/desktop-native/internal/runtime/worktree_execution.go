package runtime

import c "github.com/JonZhang3/hearth/internal/contracts"

// WorktreeExecutionStorage resolves durable ownership atomically; availability
// and connection status must not change the host selected for a Worktree.
type WorktreeExecutionStorage interface {
	ResolveWorktreeBinding(string) (*c.ProjectHostBinding, error)
}

func ResolveWorktreeHost(storage WorktreeExecutionStorage, worktreeID string) (c.ExecutionHost, error) {
	binding, err := storage.ResolveWorktreeBinding(worktreeID)
	if err != nil {
		return c.ExecutionHost{}, err
	}
	return binding.Host, nil
}

// AssertLocalWorktree guards operations on this process's filesystem/processes.
func AssertLocalWorktree(storage WorktreeExecutionStorage, worktreeID string) error {
	host, err := ResolveWorktreeHost(storage, worktreeID)
	if err != nil {
		return err
	}
	if host.Kind != "local" {
		return &c.RuntimeError{Code: "REMOTE_EXECUTION_REQUIRED", Message: "This operation must run on the Worktree SSH host.", Retryable: true}
	}
	return nil
}
