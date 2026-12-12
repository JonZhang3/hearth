package core

import c "github.com/JonZhang3/hearth/internal/contracts"

// ValidateViewLayout checks placement only. External snapshots must pass
// contracts.ParseChatView before entering core state operations.
func ValidateViewLayout(s *c.ChatView) error {
	return c.ValidateViewLayout(s)
}
