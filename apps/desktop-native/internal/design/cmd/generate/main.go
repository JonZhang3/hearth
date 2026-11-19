// Command generate snapshots the authoritative CSS tokens without a Node runtime.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func main() {
	root, err := os.Getwd()
	check(err)
	for {
		if _, err := os.Stat(filepath.Join(root, "packages/ui/src/styles/globals.css")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			panic("cannot locate Hearth source root")
		}
		root = parent
	}
	source, err := os.ReadFile(filepath.Join(root, "packages/ui/src/styles/globals.css"))
	check(err)
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(source), "")
	read := func(selector string) map[string]string {
		start := strings.Index(css, selector+" {")
		if start < 0 {
			panic("missing selector: " + selector)
		}
		body := css[start+len(selector)+2:]
		body = body[:strings.IndexByte(body, '}')]
		result := map[string]string{}
		for _, match := range regexp.MustCompile(`(?s)--([\w-]+)\s*:\s*([^;]+);`).FindAllStringSubmatch(body, -1) {
			result[match[1]] = strings.Join(strings.Fields(match[2]), " ")
		}
		return result
	}
	base, dark, aliases := read(":root"), read(".dark"), read("@theme inline")
	// Only imported Tailwind tokens referenced by Hearth are copied.
	tailwind, err := os.ReadFile(filepath.Join(root, "packages/ui/node_modules/tailwindcss/theme.css"))
	check(err)
	for _, name := range []string{"color-emerald-400", "color-emerald-600", "color-emerald-300", "color-sky-300", "color-sky-600", "color-amber-300", "color-amber-600", "color-violet-300", "color-violet-600", "color-orange-300", "color-orange-600", "drop-shadow-md"} {
		match := regexp.MustCompile(`--` + name + `:\s*([^;]+);`).FindStringSubmatch(string(tailwind))
		if len(match) != 2 {
			panic("missing Tailwind token: " + name)
		}
		base[name] = match[1]
	}
	data := struct {
		SourceSHA256        string `json:"sourceSHA256"`
		Base, Dark, Aliases map[string]string
	}{fmt.Sprintf("%x", sha256.Sum256(source)), base, dark, aliases}
	out, err := json.MarshalIndent(data, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join(root, "apps/desktop-native/internal/design/tokens.json"), append(out, '\n'), 0644))
	generatePalettes(root)
}

func generatePalettes(root string) {
	source, err := os.ReadFile(filepath.Join(root, "packages/ui/src/lib/color-themes.ts"))
	check(err)
	text := string(source)
	start := strings.Index(text, "export const COLOR_THEMES:")
	if start < 0 {
		panic("COLOR_THEMES declaration missing")
	}
	text = text[start:]
	// This source is a declarative array. Refuse expression changes rather than
	// evaluating TypeScript or silently generating an incomplete native catalog.
	start = strings.Index(text, "= [")
	if start < 0 {
		panic("COLOR_THEMES literal missing")
	}
	text = text[start+2:]
	end := strings.Index(text, "];")
	if end < 0 {
		panic("COLOR_THEMES terminator missing")
	}
	text = text[:end+1]
	text = regexp.MustCompile(`'[^'\\]*'`).ReplaceAllStringFunc(text, func(value string) string { return strconv.Quote(value[1 : len(value)-1]) })
	text = regexp.MustCompile(`([,{]\s*)(\w+)\s*:`).ReplaceAllString(text, `${1}"${2}":`)
	text = regexp.MustCompile(`,\s*([}\]])`).ReplaceAllString(text, `${1}`)
	var themes []json.RawMessage
	check(json.Unmarshal([]byte(text), &themes))
	data := struct {
		SourceSHA256 string            `json:"sourceSHA256"`
		Themes       []json.RawMessage `json:"themes"`
	}{fmt.Sprintf("%x", sha256.Sum256(source)), themes}
	out, err := json.MarshalIndent(data, "", "  ")
	check(err)
	check(os.WriteFile(filepath.Join(root, "apps/desktop-native/internal/design/palettes.json"), append(out, '\n'), 0644))
	fmt.Printf("Generated %d paired theme families\n", len(themes))
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
