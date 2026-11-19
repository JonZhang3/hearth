package contracts

type WorkspaceCreateInput struct {
	OperationID         string `json:"operationId,omitempty"`
	ProjectID           string `json:"projectId"`
	BindingID           string `json:"bindingId,omitempty"`
	Name                string `json:"name,omitempty"`
	BaseRef             string `json:"baseRef,omitempty"`
	BranchName          string `json:"branchName,omitempty"`
	ReuseExistingBranch bool   `json:"reuseExistingBranch"`
}
type WorkspaceCreateOptions struct {
	SuggestedName  string  `json:"suggestedName"`
	DefaultBaseRef *string `json:"defaultBaseRef"`
	FetchWarning   *string `json:"fetchWarning"`
}
type WorkspaceReferenceInput struct {
	ProjectID string  `json:"projectId"`
	BindingID string  `json:"bindingId,omitempty"`
	Query     string  `json:"query"`
	Cursor    *string `json:"cursor"`
	Limit     int     `json:"limit"`
}
type WorkspaceCreateReference struct {
	Name       string `json:"name"`
	FullName   string `json:"fullName"`
	Kind       string `json:"kind"`
	CheckedOut bool   `json:"checkedOut"`
}
type WorkspaceReferenceResult struct {
	References []WorkspaceCreateReference `json:"references"`
	NextCursor *string                    `json:"nextCursor"`
}
type WorkspaceCreateResult struct {
	Project   ProjectWithWorkspaces `json:"project"`
	Workspace Workspace             `json:"workspace"`
	Warning   *string               `json:"warning"`
}
