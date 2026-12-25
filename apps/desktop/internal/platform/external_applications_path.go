//go:build darwin || windows

package platform

import "path/filepath"

// externalRealPath resolves an application that is reached through a link.
func externalRealPath(path string) string {
	absolute, err := filepath.Abs(path)
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
			return resolved
		}
	}
	return path
}
