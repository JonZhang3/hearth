package assets

import _ "embed"

// Windows draws icons at the full size of their canvas, so its renderings leave
// out the margin of the macOS icon grid, as assets/Hearth.ico does.
var (
	//go:embed app-icon/windows/Hearth.png
	appIconLight []byte
	//go:embed app-icon/windows/Hearth-dark.png
	appIconDark []byte
)
