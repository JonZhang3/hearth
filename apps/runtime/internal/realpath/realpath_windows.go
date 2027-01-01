// Package realpath resolves paths to the files they name.
package realpath

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Resolve returns the path of an existing file or directory with every link
// in it followed. filepath.EvalSymlinks does not follow directory junctions,
// and fails on a path that goes through one, so Windows is asked instead.
func Resolve(path string) (string, error) {
	resolved, err := finalPath(path)
	if err != nil {
		// Some files have no such path: Store app aliases cannot be opened, and
		// a volume can lack a drive letter.
		return filepath.EvalSymlinks(path)
	}
	return resolved, nil
}

func finalPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	// No access is requested, so a file that is running or in use still opens.
	// Directories need FILE_FLAG_BACKUP_SEMANTICS.
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	buffer := make([]uint16, windows.MAX_PATH)
	for {
		// Flags 0 ask for the normalized name with its drive letter.
		length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
		// A buffer that is too small gets the needed length instead.
		if int(length) >= len(buffer) {
			buffer = make([]uint16, length+1)
			continue
		}
		resolved := windows.UTF16ToString(buffer[:length])
		if share, ok := strings.CutPrefix(resolved, `\\?\UNC\`); ok {
			return `\\` + share, nil
		}
		return strings.TrimPrefix(resolved, `\\?\`), nil
	}
}
