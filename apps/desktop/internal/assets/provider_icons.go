package assets

import (
	_ "embed"
	"encoding/json"
	"sync"

	n "github.com/egoist/mygo/ui"
)

//go:embed provider-icons.json
var providerIconSource []byte
var providerMarks sync.Map

// antigravityIconSource is https://svgl.app/library/antigravity.svg drawn at 128
// pixels: its colors come from blur filters, which n.SVG does not draw.
//
//go:embed provider-antigravity.png
var antigravityIconSource []byte

var antigravityMark = sync.OnceValue(func() *n.Bitmap {
	mark, err := n.DecodeBitmap(antigravityIconSource)
	if err != nil {
		panic(err)
	}
	return mark
})

// ProviderLogo preserves the original fills and lets currentColor inherit the theme.
func ProviderLogo(ctx *n.Context, kind string, dark bool) n.Element {
	return n.Image(ctx, ProviderMark(kind, dark)).AccessHidden(true)
}

// ProviderMark is the picture that ProviderLogo shows.
func ProviderMark(kind string, dark bool) n.ImageSource {
	if kind == "antigravity" {
		return antigravityMark()
	}
	return providerMark(kind, dark)
}

func providerMark(kind string, dark bool) *n.SVG {
	if kind == "opencode" {
		if dark {
			kind += "-dark"
		} else {
			kind += "-light"
		}
	}
	if cached, ok := providerMarks.Load(kind); ok {
		return cached.(*n.SVG)
	}
	var sources map[string]string
	if err := json.Unmarshal(providerIconSource, &sources); err != nil {
		panic(err)
	}
	source, ok := sources[kind]
	if !ok {
		panic("unknown Provider mark: " + kind)
	}
	mark, _ := providerMarks.LoadOrStore(kind, n.MustParseSVG([]byte(source)))
	return mark.(*n.SVG)
}
