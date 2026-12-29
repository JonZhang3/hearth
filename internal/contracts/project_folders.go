package contracts

import (
	"encoding/json"
	"errors"
	"slices"
)

// maxProjectFolders bounds how many folders one request names.
const maxProjectFolders = 100

// ProjectFoldersInput names folders to look at, or to add to one Project: the
// one with ProjectID, or a new one. If a Project has exactly the folders of a new one, it
// opens instead.
type ProjectFoldersInput struct {
	ProjectID string `json:"projectId,omitempty"`
	// Name is what a new Project is called. Without it, its folders decide.
	Name  string   `json:"name,omitempty"`
	Paths []string `json:"paths"`
	// Create names those of Paths that do not exist yet. Each becomes a new repository.
	Create []string `json:"create,omitempty"`
	// Initialize names those of Paths that become repositories where they are.
	Initialize []string `json:"initialize,omitempty"`
	// Partial tells that a new Project gets folders on SSH hosts after these, so one that
	// has exactly these is another.
	Partial bool `json:"partial,omitempty"`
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
	for _, path := range slices.Concat(v.Create, v.Initialize) {
		if !slices.Contains(v.Paths, path) {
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
	// Repositories are those directly in a folder that is none itself. There are
	// several or none.
	Repositories []string `json:"repositories,omitempty"`
}

// ProjectFoldersInspection is what a new Project of some folders would be.
type ProjectFoldersInspection struct {
	Name    string          `json:"name"`
	Folders []ProjectFolder `json:"folders"`
	// Relink is the Project whose missing folder the only one of Folders seems to be.
	Relink *ProjectRelinkCandidate `json:"relink,omitempty"`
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

// ProjectFolderCloneInput clones a repository that no Project has yet, on this computer or
// on an SSH host.
type ProjectFolderCloneInput struct {
	// ConnectionProfileID names the SSH host. The host itself gets the request without it.
	ConnectionProfileID string `json:"connectionProfileId,omitempty"`
	OperationID         string `json:"operationId"`
	RemoteURL           string `json:"remoteUrl"`
	ParentPath          string `json:"parentPath"`
}

func ParseProjectFolderCloneInput(raw []byte) (*ProjectFolderCloneInput, error) {
	clone, err := ParseProjectCloneInput(raw)
	if err != nil {
		return nil, err
	}
	host, err := parseProjectFolderHost(raw)
	return &ProjectFolderCloneInput{ConnectionProfileID: host, OperationID: clone.OperationID, RemoteURL: clone.RemoteURL, ParentPath: clone.ParentPath}, err
}

// ProjectFolderDiscardInput ends a clone and deletes what it made.
type ProjectFolderDiscardInput struct {
	ConnectionProfileID string `json:"connectionProfileId,omitempty"`
	OperationID         string `json:"operationId"`
}

func ParseProjectFolderDiscardInput(raw []byte) (*ProjectFolderDiscardInput, error) {
	host, err := parseProjectFolderHost(raw)
	o := readSchemaObject(raw)
	v := &ProjectFolderDiscardInput{ConnectionProfileID: host, OperationID: o.uuid("operationId")}
	return v, errors.Join(err, o.err)
}

// parseProjectFolderHost reads the SSH host of a request, or none.
func parseProjectFolderHost(raw []byte) (string, error) {
	o := readSchemaObject(raw)
	if host := o.optionalUUID("connectionProfileId"); host != nil {
		return *host, o.err
	}
	return "", o.err
}

func ParseProjectFolder(raw []byte) (*ProjectFolder, error) {
	o := readSchemaObject(raw)
	v := &ProjectFolder{Path: o.text("path", 1, 4096), VCS: o.oneOf("vcs", "git", "none")}
	return v, o.err
}
