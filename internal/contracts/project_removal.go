package contracts

// ProjectRemoveInspection exposes blockers without implying that removal started.
type ProjectRemoveInspection struct {
	ProjectID string   `json:"projectId"`
	Blockers  []string `json:"blockers"`
}

type WorktreeRemoveInspection struct {
	WorktreeID     string   `json:"worktreeId"`
	Path           string   `json:"path"`
	Branch         *string  `json:"branch"`
	DefaultBaseRef *string  `json:"defaultBaseRef"`
	MergeStatus    string   `json:"mergeStatus"`
	Blockers       []string `json:"blockers"`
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
