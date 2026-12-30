package contracts

import (
	"encoding/json"
)

// ProjectAddInput distinguishes detection from an explicit VCS decision.
type ProjectAddInput struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	// Except lists the Projects that are not opened for the folder, as they belong to
	// other Projects of the desktop that asks.
	Except []string `json:"except,omitempty"`
}

func ParseProjectAddInput(raw []byte) (*ProjectAddInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddInput{Path: o.text("path", 1, 4096), Mode: o.oneOf("mode", "detect", "initialize-git", "folder"), Except: parseProjectExcept(o)}
	return v, o.err
}

// parseProjectExcept reads the Projects that a request leaves out, or none.
func parseProjectExcept(o *schemaObject) []string {
	if _, ok := o.fields["except"]; !ok {
		return nil
	}
	return o.stringArray("except", -1, 1, 256)
}

type ProjectAddResult struct {
	Status     string                `json:"status"`
	Project    *ProjectWithWorktrees `json:"project,omitempty"`
	WorktreeID *string               `json:"worktreeId,omitempty"`
	Path       string                `json:"path,omitempty"`
}

func ParseProjectAddResult(raw []byte) (*ProjectAddResult, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddResult{Status: o.oneOf("status", "added", "confirmation-required")}
	switch v.Status {
	case "confirmation-required":
		v.Path = o.text("path", 1, -1)
	case "added":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		project, err := ParseProjectWithWorktrees(fields["project"])
		if err != nil {
			return nil, err
		}
		v.Project = project
		if _, ok := fields["worktreeId"]; ok {
			id := o.text("worktreeId", 1, -1)
			v.WorktreeID = &id
		}
	}
	return v, o.err
}
