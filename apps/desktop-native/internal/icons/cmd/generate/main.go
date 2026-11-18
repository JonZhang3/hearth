// Command generate copies Hugeicons used by the authoritative UI and native
// replacements for browser-owned controls.
package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"github.com/egoist/mygo/ui"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	root, err := os.Getwd()
	check(err)
	for {
		if _, err := os.Stat(filepath.Join(root, "packages/ui/src")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			panic("Hearth root not found")
		}
		root = parent
	}
	// These Native controls have no corresponding TypeScript icon import.
	names := map[string]bool{"ColorPickerIcon": true, "ArrowUpDownIcon": true, "ArrowUp03Icon": true, "ArrowDown03Icon": true}
	imports := regexp.MustCompile(`(?s)import\s*\{([^}]+)\}\s*from\s*['"]@hugeicons/core-free-icons['"]`)
	identifier := regexp.MustCompile(`^\w+`)
	for _, directory := range []string{"packages/ui/src", "apps/desktop/src/renderer"} {
		check(filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || (!strings.HasSuffix(path, ".tsx") && !strings.HasSuffix(path, ".ts")) {
				return nil
			}
			source, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, match := range imports.FindAllStringSubmatch(string(source), -1) {
				for _, item := range strings.Split(match[1], ",") {
					if name := identifier.FindString(strings.TrimSpace(item)); strings.HasSuffix(name, "Icon") {
						names[name] = true
					}
				}
			}
			return nil
		}))
	}
	output := map[string]string{}
	for name := range names {
		data, err := os.ReadFile(filepath.Join(root, "packages/ui/node_modules/@hugeicons/core-free-icons/dist/esm", name+".js"))
		check(err)
		source := string(data)
		start, end := strings.Index(source, "["), strings.LastIndex(source, "];")
		if start < 0 || end < start {
			panic("unexpected Hugeicons module: " + name)
		}
		// Package modules contain declarative tuples, not executable path logic.
		literal := regexp.MustCompile(`([,{]\s*)(\w+)\s*:`).ReplaceAllString(source[start:end+1], `${1}"${2}":`)
		var elements [][]json.RawMessage
		check(json.Unmarshal([]byte(literal), &elements))
		var svg strings.Builder
		svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24" fill="none">`)
		for _, element := range elements {
			if len(element) != 2 {
				panic(name)
			}
			var tag string
			var attrs map[string]any
			check(json.Unmarshal(element[0], &tag))
			check(json.Unmarshal(element[1], &attrs))
			svg.WriteString("<" + tag)
			keys := make([]string, 0, len(attrs))
			for key := range attrs {
				if key != "key" {
					keys = append(keys, key)
				}
			}
			slices.Sort(keys)
			for _, key := range keys {
				attribute := regexp.MustCompile(`[A-Z]`).ReplaceAllStringFunc(key, func(s string) string { return "-" + strings.ToLower(s) })
				svg.WriteString(" " + attribute + `="`)
				check(xml.EscapeText(&svg, []byte(fmt.Sprint(attrs[key]))))
				svg.WriteString(`"`)
			}
			svg.WriteString("/>")
		}
		svg.WriteString("</svg>")
		if _, err := ui.ParseSVG([]byte(svg.String())); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}
		output[name] = svg.String()
	}
	data, err := json.MarshalIndent(output, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join(root, "apps/desktop-native/internal/icons/hugeicons.json"), append(data, '\n'), 0644))
	fmt.Printf("Generated %d original Hugeicons\n", len(output))
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
