//go:build !darwin

package platform

import n "github.com/egoist/mygo/ui"

// WatchSwitcherKeys does nothing here: only macOS keeps these keys from the
// focused element.
func WatchSwitcherKeys(func() bool, func(n.Modifiers)) {}
