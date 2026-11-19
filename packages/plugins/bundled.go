// Package plugins provides the assets bundled with Hearth Native.
package plugins

import (
	"embed"
	"io/fs"
)

// The bundle is empty while Code Simplifier is excluded from distribution.
var bundled embed.FS

// Bundled returns the selected plugin source files embedded in the binary.
func Bundled() fs.FS {
	return bundled
}
