package contracts

// ProjectRemoveInspection exposes blockers without implying that removal started.
type ProjectRemoveInspection struct {
	ProjectID string   `json:"projectId"`
	Blockers  []string `json:"blockers"`
	// Running lists what removal stops once the person agrees.
	Running []ProjectRunning `json:"running,omitempty"`
}

// ProjectRunning is a command, Terminal or service running in a Project.
type ProjectRunning struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	WorktreeID string `json:"worktreeId"`
	Title      string `json:"title"`
	Port       int    `json:"port,omitempty"`
	// Web marks a service that serves a page.
	Web bool `json:"web,omitempty"`
}

type WorktreeRemoveInspection struct {
	WorktreeID     string   `json:"worktreeId"`
	Path           string   `json:"path"`
	Branch         *string  `json:"branch"`
	DefaultBaseRef *string  `json:"defaultBaseRef"`
	MergeStatus    string   `json:"mergeStatus"`
	Blockers       []string `json:"blockers"`
	// DirtyCheckouts are the checkouts in the Worktree that have uncommitted changes.
	DirtyCheckouts []string `json:"dirtyCheckouts,omitempty"`
}

type WorktreeRemoveInput struct {
	WorktreeID     string  `json:"worktreeId"`
	DeleteBranch   bool    `json:"deleteBranch"`
	DeleteWorktree bool    `json:"deleteWorktree"`
	ExpectedBranch *string `json:"expectedBranch,omitempty"`
}
type WorktreePreservedBranch struct {
	BranchName string  `json:"branchName"`
	Head       *string `json:"head"`
}
type WorktreeRemoveResult struct {
	Projects        []ProjectWithWorktrees   `json:"projects"`
	DeletedBranch   *string                  `json:"deletedBranch"`
	PreservedBranch *WorktreePreservedBranch `json:"preservedBranch"`
}
