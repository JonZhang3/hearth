package i18n

import (
	"io/fs"
	"testing"

	native "github.com/egoist/mygo/i18n"
)

// Every system names its Trash in its own words.
func TestTrashIsNamedAsTheSystemDoes(t *testing.T) {
	root, err := fs.Sub(files, "catalogs")
	if err != nil {
		t.Fatal(err)
	}
	for goos, want := range map[string]map[string]string{
		"darwin":  {"en": "Move to Trash", "zh-CN": "移到废纸篓", "zh-TW": "移到垃圾桶", "ja": "ゴミ箱に移動"},
		"linux":   {"en": "Move to Trash", "zh-CN": "移到回收站", "zh-TW": "移到垃圾桶", "ja": "ゴミ箱に移動"},
		"windows": {"en": "Move to Recycle Bin", "zh-CN": "移到回收站", "zh-HK": "移到資源回收筒", "ja": "ゴミ箱に移動"},
	} {
		translated, err := native.NewCatalog(systemCatalog{root, goos}, "en")
		if err != nil {
			t.Fatal(err)
		}
		for locale, text := range want {
			if got := translated.Format(locale, "fileExplorer.moveToTrash", nil); got != text {
				t.Errorf("%s in %s: %q, want %q", goos, locale, got, text)
			}
		}
	}
}
