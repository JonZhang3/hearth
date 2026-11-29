// Command generate validates and packs the Native SVG catalog.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
)

func main() {
	paths, err := filepath.Glob("svg/*.svg")
	check(err)
	if len(paths) == 0 {
		panic("empty SVG catalog")
	}
	icons := make(map[string]string, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		check(err)
		svg := strings.TrimSpace(string(data))
		if _, err := ui.ParseSVG([]byte(svg)); err != nil {
			panic(fmt.Errorf("%s: %w", path, err))
		}
		icons[strings.TrimSuffix(filepath.Base(path), ".svg")] = svg
	}
	data, err := json.MarshalIndent(icons, "", "  ")
	check(err)
	check(os.WriteFile("hugeicons.json", append(data, '\n'), 0644))
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
