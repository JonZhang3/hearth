package assets

// AppIcon returns the PNG application icon for the resolved appearance.
func AppIcon(dark bool) []byte {
	if dark {
		return appIconDark
	}
	return appIconLight
}
