package contracts

import (
	"encoding/json"
	"errors"
)

// ProjectRelinkInput names the folder a Project's missing folder moved to.
type ProjectRelinkInput struct {
	ProjectID string `json:"projectId"`
	// BindingID names the folder that moved. Without it, it is the first one.
	BindingID string `json:"bindingId,omitempty"`
	Path      string `json:"path"`
	// Confirmed is set once the person agreed to a repository that holds none
	// of the commits the Project was last seen at.
	Confirmed bool `json:"confirmed,omitempty"`
}

func ParseProjectRelinkInput(raw []byte) (*ProjectRelinkInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectRelinkInput{ProjectID: o.text("projectId", 1, -1), Path: o.text("path", 1, 4096)}
	if _, ok := o.fields["bindingId"]; ok {
		v.BindingID = o.text("bindingId", 1, 256)
	}
	if _, ok := o.fields["confirmed"]; ok {
		v.Confirmed = o.boolean("confirmed")
	}
	return v, o.err
}

// ProjectRelinkCandidate is a Project one of whose folders is gone, with the
// folder it most likely moved to.
type ProjectRelinkCandidate struct {
	ProjectID string `json:"projectId"`
	BindingID string `json:"bindingId,omitempty"`
	Name      string `json:"name"`
	OldPath   string `json:"oldPath"`
	Path      string `json:"path"`
}

func (v *ProjectRelinkCandidate) check() error {
	if v == nil || v.ProjectID == "" || v.Path == "" {
		return errors.New("invalid Project relink candidate")
	}
	return nil
}

// ProjectRelinkResult is "relinked", or "confirmation-required" when the folder
// may hold another repository and nothing changed.
type ProjectRelinkResult struct {
	Status  string                `json:"status"`
	Project *ProjectWithWorktrees `json:"project,omitempty"`
	// Others are the Projects whose folders are gone too and are found at the
	// same change of path, as when a folder that held several of them moved.
	Others []ProjectRelinkCandidate `json:"others,omitempty"`
}

func ParseProjectRelinkResult(raw []byte) (*ProjectRelinkResult, error) {
	var fields struct{ Project json.RawMessage }
	var v ProjectRelinkResult
	if err := errors.Join(json.Unmarshal(raw, &v), json.Unmarshal(raw, &fields)); err != nil {
		return nil, err
	}
	if v.Status != "confirmation-required" && (v.Status != "relinked" || v.Project == nil) {
		return nil, errors.New("invalid Project relink result")
	}
	if v.Project != nil {
		var err error
		if v.Project, err = ParseProjectWithWorktrees(fields.Project); err != nil {
			return nil, err
		}
	}
	for i := range v.Others {
		if err := v.Others[i].check(); err != nil {
			return nil, err
		}
	}
	return &v, nil
}
