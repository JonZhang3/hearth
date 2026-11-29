package i18n

import (
	"embed"
	native "github.com/egoist/mygo/i18n"
	"io/fs"
)

// Browser-owned picker strings have no product catalog keys. Their native
// replacements use a separate catalog instead of changing the reference app.
//
//go:embed platform/*.json
var platformFiles embed.FS
var platformCatalog = func() *native.Catalog {
	root, err := fs.Sub(platformFiles, "platform")
	if err != nil {
		panic(err)
	}
	result, err := native.NewCatalog(root, "en")
	if err != nil {
		panic(err)
	}
	return result
}()

// ColorPickerLabel localizes the browser-owned picker controls in the native UI.
func (t Translator) ColorPickerLabel(key string) string {
	return platformCatalog.Format(t.Locale, "nativeColorPicker."+key, nil)
}
