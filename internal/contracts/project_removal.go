package contracts

// ProjectRemoveInspection exposes blockers without implying that removal started.
type ProjectRemoveInspection struct {
	ProjectID string   `json:"projectId"`
	Blockers  []string `json:"blockers"`
}

type WorkspaceRemoveInspection struct {
	WorkspaceID    string   `json:"workspaceId"`
	Path           string   `json:"path"`
	Branch         *string  `json:"branch"`
	DefaultBaseRef *string  `json:"defaultBaseRef"`
	MergeStatus    string   `json:"mergeStatus"`
	Blockers       []string `json:"blockers"`
}

type WorkspaceRemoveInput struct {
	WorkspaceID    string  `json:"workspaceId"`
	DeleteBranch   bool    `json:"deleteBranch"`
	DeleteWorktree bool    `json:"deleteWorktree"`
	ExpectedBranch *string `json:"expectedBranch,omitempty"`
}
type WorkspacePreservedBranch struct {
	BranchName string  `json:"branchName"`
	Head       *string `json:"head"`
}
type WorkspaceRemoveResult struct {
	Projects        []ProjectWithWorkspaces   `json:"projects"`
	DeletedBranch   *string                   `json:"deletedBranch"`
	PreservedBranch *WorkspacePreservedBranch `json:"preservedBranch"`
}
