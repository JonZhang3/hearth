package contracts

type WorktreeCreateInput struct {
	OperationID         string `json:"operationId,omitempty"`
	ProjectID           string `json:"projectId"`
	BindingID           string `json:"bindingId,omitempty"`
	Name                string `json:"name,omitempty"`
	BaseRef             string `json:"baseRef,omitempty"`
	BranchName          string `json:"branchName,omitempty"`
	ReuseExistingBranch bool   `json:"reuseExistingBranch"`
	// Also are other repositories of the Project that get a checkout from the
	// start. The rest get theirs when it is needed.
	Also []WorktreeRepository `json:"also,omitempty"`
	// RequiredPaths are files and directories the base must hold. Without one
	// of them nothing is created.
	RequiredPaths []string `json:"requiredPaths,omitempty"`
}

// WorktreeRepository is one more repository that a Worktree gets. Its branch starts at
// BaseRef, or at the repository's default if that is empty.
type WorktreeRepository struct {
	BindingID string `json:"bindingId"`
	BaseRef   string `json:"baseRef,omitempty"`
}

// WorktreeRepositoryInput gives a Worktree that exists one more repository.
type WorktreeRepositoryInput struct {
	WorktreeID string `json:"worktreeId"`
	WorktreeRepository
}
type WorktreeCreateOptions struct {
	SuggestedBranch string  `json:"suggestedBranch,omitempty"`
	SuggestedName   string  `json:"suggestedName"`
	DefaultBaseRef  *string `json:"defaultBaseRef"`
	FetchWarning    *string `json:"fetchWarning"`
}
type WorktreeReferenceInput struct {
	RemoteRef string  `json:"remoteRef,omitempty"`
	ProjectID string  `json:"projectId"`
	BindingID string  `json:"bindingId,omitempty"`
	Query     string  `json:"query"`
	Cursor    *string `json:"cursor"`
	Limit     int     `json:"limit"`
}
type WorktreeCreateReference struct {
	Name       string `json:"name"`
	FullName   string `json:"fullName"`
	Kind       string `json:"kind"`
	CheckedOut bool   `json:"checkedOut"`
}
type WorktreeReferenceResult struct {
	References []WorktreeCreateReference `json:"references"`
	NextCursor *string                   `json:"nextCursor"`
}
type WorktreeCreateResult struct {
	Project  ProjectWithWorktrees `json:"project"`
	Worktree Worktree             `json:"worktree"`
	Warning  *string              `json:"warning"`
}
