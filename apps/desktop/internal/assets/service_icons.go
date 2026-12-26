package assets

import (
	"sync"

	n "github.com/egoist/mygo/ui"
)

// serviceIcon is a service's mark in its brand color.
type serviceIcon struct {
	color n.Color
	mark  func() *n.SVG
}

// serviceIcons are keyed by the plugin's ID.
var serviceIcons = map[string]serviceIcon{
	"supabase": {color: n.RGB(0x2e, 0xb6, 0x7d), mark: sync.OnceValue(func() *n.SVG {
		return n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><path d="M11.9 1.036c-.015-.986-1.26-1.41-1.874-.637L.764 12.05C-.33 13.427.65 15.455 2.409 15.455h9.579l.113 7.51c.014.985 1.259 1.408 1.873.636l9.262-11.653c1.093-1.375.113-3.403-1.645-3.403h-9.642z"/></svg>`))
	})},
}

// ServiceIcon returns a service's mark and brand color, or nil for a service
// without one.
func ServiceIcon(id string) (*n.SVG, n.Color) {
	icon, ok := serviceIcons[id]
	if !ok {
		return nil, n.Color{}
	}
	return icon.mark(), icon.color
}
