// Package fileicons embeds the same SVG sources, palette and filename policy as
// the Electron File Explorer. Generation is build tooling; runtime is Go only.
package fileicons

import (
	"embed"
	"encoding/json"
	n "github.com/egoist/mygo/ui"
	"strings"
	"sync"
)

//go:embed svg/* catalog.json
var assets embed.FS
var catalog struct {
	Sources    map[string]string
	Colors     map[string][2]string
	Names      map[string]string
	Prefixes   [][2]string
	Extensions map[string]string
}
var once sync.Once
var parsed map[string]*n.SVG

func load() {
	once.Do(func() {
		b, _ := assets.ReadFile("catalog.json")
		if err := json.Unmarshal(b, &catalog); err != nil {
			panic(err)
		}
		parsed = map[string]*n.SVG{}
		for token, name := range catalog.Sources {
			b, err := assets.ReadFile("svg/" + name + ".svg")
			if err != nil {
				panic(err)
			}
			parsed[token] = n.MustParseSVG(b)
		}
	})
}

// Resolve preserves exact names, name prefixes, then the longest extension.
func Resolve(path string) string {
	load()
	parts := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	name := strings.ToLower(parts[len(parts)-1])
	if token := catalog.Names[name]; token != "" {
		return token
	}
	for _, p := range catalog.Prefixes {
		if name == p[0] || strings.HasPrefix(name, p[0]+".") {
			return p[1]
		}
	}
	ext := strings.Split(name, ".")
	for i := 1; i < len(ext); i++ {
		if token := catalog.Extensions[strings.Join(ext[i:], ".")]; token != "" {
			return token
		}
	}
	return "default"
}

// Draw reuses parsed geometry; theme changes update tint without reparsing SVGs.
func Draw(c *n.Context, path string, dark bool) n.Element {
	icon, tint := Artwork(path, dark)
	return n.Icon(c, icon).Size(16, 16).Shrink(0).TextColor(tint)
}

// Artwork supplies the same SVG and tint to inline text painters.
func Artwork(path string, dark bool) (*n.SVG, n.Color) {
	token := Resolve(path)
	index := 0
	if dark {
		index = 1
	}
	return parsed[token], n.Hex(catalog.Colors[token][index])
}
