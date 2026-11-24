package assets

import _ "embed"

// The 512px renderings of the Electron app's light and dark icons, shared so
// the Native Dock and window icons match the packaged app artwork.
var (
	//go:embed app-icon/Hearth.png
	appIconLight []byte
	//go:embed app-icon/Hearth-dark.png
	appIconDark []byte
)

// AppIcon returns the PNG application icon for the resolved appearance.
func AppIcon(dark bool) []byte {
	if dark {
		return appIconDark
	}
	return appIconLight
}
