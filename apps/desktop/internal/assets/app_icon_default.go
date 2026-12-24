//go:build !windows

package assets

import _ "embed"

// The shared 512px light and dark icon renderings ensure
// the Native Dock and window icons match the packaged app artwork.
var (
	//go:embed app-icon/Hearth.png
	appIconLight []byte
	//go:embed app-icon/Hearth-dark.png
	appIconDark []byte
)
