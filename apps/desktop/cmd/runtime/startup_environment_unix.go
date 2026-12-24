//go:build darwin || linux

package main

import (
	"context"

	r "github.com/JonZhang3/hearth/apps/desktop/internal/runtime"
)

// currentPath reads PATH from a new login shell. It is empty if that fails.
func currentPath(ctx context.Context, home string) string {
	path, _ := r.LoginShellPath(ctx, home)
	return path
}
