package core

import c "github.com/JonZhang3/hearth/internal/contracts"

// CreateApplicationSession creates navigation only, without inventing resources.
func CreateApplicationSession() *c.ApplicationSession {
	return &c.ApplicationSession{SchemaVersion: 1, CurrentView: "worktree", StandaloneChatStatus: "placeholder", UpdatedAt: viewTime()}
}
