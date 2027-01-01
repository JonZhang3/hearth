package assets

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// TrayIcon is the still flame of the logo as a template image.
//
//go:embed tray.png
var TrayIcon []byte

// TrayIconColor is the same flame in the colors of the logo.
//
//go:embed tray-color.png
var TrayIconColor []byte

// ProviderMenuIcon is the Provider's mark for a system menu, or nil for an
// unknown Provider.
func ProviderMenuIcon(kind string) *mygo.MenuIcon {
	var icon *mygo.MenuIcon
	if kind == "antigravity" {
		icon, _ = mygo.NewMenuIcon(antigravityIconSource, false)
		return icon
	}
	if kind == "opencode" {
		kind += "-light"
	}
	var sources map[string]string
	if json.Unmarshal(providerIconSource, &sources) != nil || sources[kind] == "" {
		return nil
	}
	mark, err := n.ParseSVG([]byte(sources[kind]))
	if err != nil {
		return nil
	}
	// A mark without colors of its own follows the menu's text.
	icon, _ = mygo.NewMenuIconSVG(mark, strings.Contains(sources[kind], "currentColor"))
	return icon
}
