//go:build !windows

// Package realpath resolves paths to the files they name.
package realpath

import "path/filepath"

// Resolve returns the path of an existing file or directory with every link
// in it followed.
func Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }
