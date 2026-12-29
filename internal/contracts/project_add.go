package contracts

import (
	"encoding/json"
	"errors"
)

// ProjectAddInput distinguishes detection from an explicit VCS decision.
type ProjectAddInput struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	// OfferRelink asks not to add a repository that a Project whose folder is
	// gone may have moved to, but to report that Project instead.
	OfferRelink bool `json:"offerRelink,omitempty"`
}

func ParseProjectAddInput(raw []byte) (*ProjectAddInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddInput{Path: o.text("path", 1, 4096), Mode: o.oneOf("mode", "detect", "initialize-git", "folder")}
	if _, ok := o.fields["offerRelink"]; ok {
		v.OfferRelink = o.boolean("offerRelink")
	}
	return v, o.err
}

type ProjectAddResult struct {
	Status     string                `json:"status"`
	Project    *ProjectWithWorktrees `json:"project,omitempty"`
	WorktreeID *string               `json:"worktreeId,omitempty"`
	Path       string                `json:"path,omitempty"`
	// Repositories are those in the folder at Path, which is none itself. There are
	// several or none.
	Repositories []string `json:"repositories,omitempty"`
	// Relink is the Project whose folder probably moved to Path.
	Relink *ProjectRelinkCandidate `json:"relink,omitempty"`
}

func ParseProjectAddResult(raw []byte) (*ProjectAddResult, error) {
	o := readSchemaObject(raw)
	v := &ProjectAddResult{Status: o.oneOf("status", "added", "confirmation-required", "relink-offered")}
	switch v.Status {
	case "relink-offered":
		return v, errors.Join(o.err, json.Unmarshal(raw, v), v.Relink.check())
	case "confirmation-required":
		v.Path = o.text("path", 1, -1)
		if raw, ok := o.fields["repositories"]; ok {
			o.accept("repositories", json.Unmarshal(raw, &v.Repositories))
		}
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
