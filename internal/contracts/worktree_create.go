package contracts

type WorktreeCreateInput struct {
	OperationID         string `json:"operationId,omitempty"`
	ProjectID           string `json:"projectId"`
	BindingID           string `json:"bindingId,omitempty"`
	Name                string `json:"name,omitempty"`
	BaseRef             string `json:"baseRef,omitempty"`
	BranchName          string `json:"branchName,omitempty"`
	ReuseExistingBranch bool   `json:"reuseExistingBranch"`
}
type WorktreeCreateOptions struct {
	SuggestedName  string  `json:"suggestedName"`
	DefaultBaseRef *string `json:"defaultBaseRef"`
	FetchWarning   *string `json:"fetchWarning"`
}
type WorktreeReferenceInput struct {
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
