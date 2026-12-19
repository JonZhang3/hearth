package contracts

// Chats without a Project belong to one hidden Project on this computer. Its
// main Worktree is the person's home directory, where the new-chat page and
// its Terminals start; each Chat gets a Worktree of its own, a plain folder,
// with its first message. Both identities are fixed, so every process
// recognizes them without reading storage.
const (
	StandaloneProjectID = "7d0f5c1e-3b7a-4f0e-9a52-6c1d8e2b4a01"
	HomeWorktreeID      = "7d0f5c1e-3b7a-4f0e-9a52-6c1d8e2b4a02"
)

// Standalone reports whether this is the hidden Project that holds the Chats
// without a Project. People never see, rename, or remove it as a Project.
func (p ProjectWithWorktrees) Standalone() bool { return p.Project.ID == StandaloneProjectID }
