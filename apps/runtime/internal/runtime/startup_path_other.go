//go:build !darwin && !linux

package runtime

import "context"

// ResolveStartupPath keeps the inherited PATH, which holds what the user set.
func ResolveStartupPath(context.Context, string) error { return nil }
