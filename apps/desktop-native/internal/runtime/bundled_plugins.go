package runtime

import (
	_ "embed"
	"encoding/json"
)

//go:generate bun ../../scripts/generate-plugins.ts

//go:embed resources/plugins.generated.json
var bundledPluginArchive []byte

// NewDefaultBundledPluginCatalog loads the same selected plugin resources as the
// original Runtime. No source checkout or JavaScript runtime is needed at run time.
func NewDefaultBundledPluginCatalog() (*BundledPluginCatalog, error) {
	var files []BundledPluginFile
	if err := json.Unmarshal(bundledPluginArchive, &files); err != nil {
		return nil, err
	}
	return NewBundledPluginCatalog(files)
}
