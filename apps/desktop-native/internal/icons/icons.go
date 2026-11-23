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
	// The Electron Source Control panel defines these glyphs locally.
	data["GitRebaseIcon"] = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
<circle cx="6" cy="19" r="2"/><path d="M6 17V8"/><circle cx="6" cy="6" r="2"/><path d="M8 6H16"/><circle cx="18" cy="6" r="2"/>
<path d="M18 19V10.5M18 10.5C17.2998 10.5 15.9915 12.4943 15.5 13M18 10.5C18.7002 10.5 20.0085 12.4943 20.5 13"/>
</svg>`
	data["GitFastForwardIcon"] = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
<circle cx="5" cy="17" r="2"/><path d="M7 17H10"/><circle cx="12" cy="17" r="2"/><path d="M14 17H17"/><circle cx="19" cy="17" r="2"/>
<path d="M5 12C5 7.5 8 5 12 5C16 5 19 7.5 19 12M19 12C18.2998 12 16.9915 10.0057 16.5 9.5M19 12C19.7002 12 21.0085 10.0057 21.5 9.5"/>
</svg>`
	data["CloudPublishIcon"] = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
<path d="M17.4776 9.01106C17.485 9.01102 17.4925 9.01101 17.5 9.01101C19.9853 9.01101 22 11.0294 22 13.5193C22 15.8398 20.25 17.7508 18 18M17.4776 9.01106C17.4924 8.84606 17.5 8.67896 17.5 8.51009C17.5 5.46695 15.0376 3 12 3C9.12324 3 6.76233 5.21267 6.52042 8.03192M17.4776 9.01106C17.3753 10.1476 16.9286 11.1846 16.2428 12.0165M6.52042 8.03192C3.98398 8.27373 2 10.4139 2 13.0183C2 15.4417 3.71776 17.4632 6 17.9273M6.52042 8.03192C6.67826 8.01687 6.83823 8.00917 7 8.00917C8.12582 8.00917 9.16474 8.38194 10.0005 9.01101"/>
<path d="M12 13V21M8 17H16"/>
</svg>`
	data["SshPortForwardIcon"] = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M7 9V7C7 5.89543 6.10457 5 5 5H4C2.89543 5 2 5.89543 2 7V17C2 18.1046 2.89543 19 4 19H5C6.10457 19 7 18.1046 7 17V15M17 9V7C17 5.89543 17.8954 5 19 5H20C21.1046 5 22 5.89543 22 7V17C22 18.1046 21.1046 19 20 19H19C17.8954 19 17 18.1046 17 17V15M6 12H18M14.5 8.5L18 12L14.5 15.5"/></svg>`
	// Hugeicons has no empty-state glyph; this empty inbox tray follows its 24px, 1.5-stroke style.
	data["EmptyInboxIcon"] = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
<path d="M2.5 13.5L5.2 6.3C5.5 5.5 6.2 5 7.1 5H16.9C17.8 5 18.5 5.5 18.8 6.3L21.5 13.5"/>
<path d="M2.5 13.5V17C2.5 18.1 3.4 19 4.5 19H19.5C20.6 19 21.5 18.1 21.5 17V13.5"/>
<path d="M2.5 13.5H7.5C8 13.5 8.4 13.8 8.6 14.2L9.1 15.3C9.3 15.7 9.7 16 10.2 16H13.8C14.3 16 14.7 15.7 14.9 15.3L15.4 14.2C15.6 13.8 16 13.5 16.5 13.5H21.5"/>
</svg>`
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
