// Package icons preserves the Hugeicons geometry used by the original UI.
package icons

import (
	_ "embed"
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"strings"
	"sync"
)

//go:generate go run ./cmd/generate
//go:embed hugeicons.json
var source []byte
var geometry = func() map[string]string {
	var data map[string]string
	if err := json.Unmarshal(source, &data); err != nil {
		panic(err)
	}
	return data
}()
var cache sync.Map

// Get returns an original icon at its default 1.5 stroke, or the explicitly
// emphasized 2 stroke. SVGs are parsed once and remain vector-drawn by MyGo.
func Get(name string, emphasized bool) *ui.SVG {
	key := struct {
		name       string
		emphasized bool
	}{name, emphasized}
	if icon, ok := cache.Load(key); ok {
		return icon.(*ui.SVG)
	}
	markup, ok := geometry[name]
	if !ok {
		panic("unmapped Hugeicon: " + name)
	}
	if emphasized {
		markup = strings.ReplaceAll(markup, `stroke-width="1.5"`, `stroke-width="2"`)
	}
	icon, _ := cache.LoadOrStore(key, ui.MustParseSVG([]byte(markup)))
	return icon.(*ui.SVG)
}

// Markup returns trusted product geometry for controls in embedded surfaces.
func Markup(name string) string { return geometry[name] }

// Filled preserves the original icon paths when a source control uses fill-current.
func Filled(name string) *ui.SVG {
	key := "filled:" + name
	if icon, ok := cache.Load(key); ok {
		return icon.(*ui.SVG)
	}
	markup, ok := geometry[name]
	if !ok {
		panic("unmapped Hugeicon: " + name)
	}
	markup = strings.ReplaceAll(markup, `fill="none"`, `fill="currentColor"`)
	icon, _ := cache.LoadOrStore(key, ui.MustParseSVG([]byte(markup)))
	return icon.(*ui.SVG)
}
