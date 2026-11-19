package core

import c "github.com/JonZhang3/hearth/internal/contracts"

// ValidateWorkspaceLayout checks placement only. External snapshots must pass
// contracts.ParseWorkspaceSession before entering core state operations.
func ValidateWorkspaceLayout(s *c.WorkspaceSession) error {
	return c.ValidateWorkspaceLayout(s)
}
