package contracts

import (
	"encoding/json"
	"errors"
)

// maxProjectFolders bounds how many folders one request names.
const maxProjectFolders = 100

// ProjectFoldersInput names folders to look at, or to add to one Project: the
// one with ProjectID, or a new one.
type ProjectFoldersInput struct {
	ProjectID string `json:"projectId,omitempty"`
	// Name is what a new Project is called. Without it, its folders decide.
	Name  string   `json:"name,omitempty"`
	Paths []string `json:"paths"`
	// Merge lists the Projects that the person agreed to merge into this one,
	// as they have one of the folders.
	Merge []string `json:"merge,omitempty"`
}

func ParseProjectFoldersInput(raw []byte) (*ProjectFoldersInput, error) {
	var v ProjectFoldersInput
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if len(v.Paths) == 0 || len(v.Paths) > maxProjectFolders || len([]rune(v.Name)) > 256 {
		return nil, errors.New("invalid Project folders")
	}
	for _, path := range v.Paths {
		if path == "" || len(path) > 4096 {
			return nil, errors.New("invalid Project folder")
		}
	}
	return &v, nil
}

// ProjectFolder is a folder as a Project would have it: of a repository, its
// main checkout.
type ProjectFolder struct {
	Path string `json:"path"`
	VCS  string `json:"vcs"`
}

// ProjectFoldersInspection is what a new Project of some folders would be.
type ProjectFoldersInspection struct {
	Name    string          `json:"name"`
	Folders []ProjectFolder `json:"folders"`
}

// ProjectReference names a Project.
type ProjectReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ProjectFoldersResult is "saved", or "merge-required" when folders belong to
// other Projects and nothing changed.
type ProjectFoldersResult struct {
	Status  string                `json:"status"`
	Project *ProjectWithWorktrees `json:"project,omitempty"`
	Merge   []ProjectReference    `json:"merge,omitempty"`
}

func ParseProjectFoldersResult(raw []byte) (*ProjectFoldersResult, error) {
	var fields struct{ Project json.RawMessage }
	var v ProjectFoldersResult
	if err := errors.Join(json.Unmarshal(raw, &v), json.Unmarshal(raw, &fields)); err != nil {
		return nil, err
	}
	switch {
	case v.Status == "merge-required" && len(v.Merge) > 0:
		return &v, nil
	case v.Status == "saved" && v.Project != nil:
		var err error
		v.Project, err = ParseProjectWithWorktrees(fields.Project)
		return &v, err
	}
	return nil, errors.New("invalid Project folders result")
}

// ProjectFolderInput names one folder of a Project.
type ProjectFolderInput struct {
	ProjectID string `json:"projectId"`
	BindingID string `json:"bindingId"`
}

func ParseProjectFolderInput(raw []byte) (*ProjectFolderInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectFolderInput{ProjectID: o.text("projectId", 1, -1), BindingID: o.text("bindingId", 1, 256)}
	return v, o.err
}
