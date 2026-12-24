package contracts

import (
	"encoding/json"
	"errors"
	"path/filepath"
)

// A transfer ends with the request that started it.
const (
	FileTransferDownloadMethod = "fileTransfer.download"
	FileTransferUploadMethod   = "fileTransfer.upload"
)

// Why a transfer cannot keep a name on the computer that receives it. The
// detail "name" is its path in the transfer.
const (
	FileNameUnsupported = "FILE_NAME_UNSUPPORTED"
	FileNameTaken       = "FILE_NAME_TAKEN"
)

// FileTransferRequest moves whole files and folders between this computer and
// a Worktree on an SSH host.
type FileTransferRequest struct {
	ID         string `json:"id"`
	WorktreeID string `json:"worktreeId,omitempty"`
	// RelativePath is the folder to download, or the one that takes an upload.
	RelativePath string `json:"relativePath,omitempty"`
	// Destination is the new local folder of a download.
	Destination string `json:"destination,omitempty"`
	// Paths are the local files and folders to upload.
	Paths []string `json:"paths,omitempty"`
}

// FileTransferProgress counts the bytes of file contents moved so far. Total is
// zero until it is known.
type FileTransferProgress struct {
	Copied int64 `json:"copied"`
	Total  int64 `json:"total"`
}

func ParseFileTransferRequest(method string, raw []byte) (FileTransferRequest, error) {
	var v FileTransferRequest
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, err
	}
	valid := v.ID != ""
	switch method {
	case FileTransferDownloadMethod:
		valid = valid && v.WorktreeID != "" && v.RelativePath != "" && filepath.IsAbs(v.Destination)
	case FileTransferUploadMethod:
		valid = valid && v.WorktreeID != "" && len(v.Paths) > 0
		for _, path := range v.Paths {
			valid = valid && filepath.IsAbs(path)
		}
	}
	if !valid {
		return v, errors.New("invalid file transfer request")
	}
	return v, nil
}
