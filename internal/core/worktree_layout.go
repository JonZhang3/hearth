package core

import c "github.com/JonZhang3/hearth/internal/contracts"

// ValidateWorktreeLayout checks placement only. External snapshots must pass
// contracts.ParseWorktreeSession before entering core state operations.
func ValidateWorktreeLayout(s *c.WorktreeSession) error {
	return c.ValidateWorktreeLayout(s)
}
