//go:build linux || windows

package platform

import (
	"os"
	"path/filepath"
	"strings"
)

func collectExternalFiles(root, extension string, depth int) []string {
	if depth > 4 {
		return nil
	}
	entries, _ := os.ReadDir(root)
	result := []string{}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			result = append(result, collectExternalFiles(path, extension, depth+1)...)
		} else if entry.Type().IsRegular() && strings.HasSuffix(strings.ToLower(entry.Name()), extension) {
			result = append(result, path)
		}
		if len(result) >= 5000 {
			return result[:5000]
		}
	}
	return result
}
