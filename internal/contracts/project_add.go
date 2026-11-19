package contracts

import "encoding/json"

// ProjectAddInput distinguishes detection from an explicit VCS decision.
type ProjectAddInput struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

func ParseProjectAddInput(raw []byte) (*ProjectAddInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddInput{Path: o.text("path", 1, 4096), Mode: o.oneOf("mode", "detect", "initialize-git", "folder")}
	return v, o.err
}

type ProjectAddResult struct {
	Status      string                 `json:"status"`
	Project     *ProjectWithWorkspaces `json:"project,omitempty"`
	WorkspaceID *string                `json:"workspaceId,omitempty"`
	Path        string                 `json:"path,omitempty"`
}

func ParseProjectAddResult(raw []byte) (*ProjectAddResult, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddResult{Status: o.oneOf("status", "added", "confirmation-required")}
	if v.Status == "confirmation-required" {
		v.Path = o.text("path", 1, -1)
	} else if v.Status == "added" {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		project, err := ParseProjectWithWorkspaces(fields["project"])
		if err != nil {
			return nil, err
		}
		v.Project = project
		if _, ok := fields["workspaceId"]; ok {
			id := o.text("workspaceId", 1, -1)
			v.WorkspaceID = &id
		}
	}
	return v, o.err
}
