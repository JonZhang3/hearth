package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

type annotationSourceHint struct {
	Kind, File, Tag, Selector, Property, Component string
	Target, Line, Column                           int
}

var annotationSourceExtension = regexp.MustCompile(`(?i)\.(jsx?|tsx?|mjs|html?|vue|svelte|astro|css|scss|sass|less|map)$`)
var annotationMapComment = regexp.MustCompile(`[#@]\s*sourceMappingURL=([^\s*]+)`)

func annotationRelativePath(root, file string) string {
	file = strings.TrimPrefix(strings.ReplaceAll(file, "\\", "/"), "file://")
	root = strings.TrimSuffix(strings.ReplaceAll(root, "\\", "/"), "/")
	if root != "" {
		file = strings.TrimPrefix(file, root+"/")
	}
	file = strings.TrimPrefix(strings.TrimPrefix(file, "/"), "./")
	if !fs.ValidPath(file) || !annotationSourceExtension.MatchString(file) || strings.ContainsAny(file, ":?#\x00") {
		return ""
	}
	return file
}

// Source hints are page data. Only the exact file and a corroborating location
// in the owning checkout may become a model-visible source reference.
func (d *desktop) annotationSources(ctx context.Context, worktree, root string, hints []annotationSourceHint) []c.BrowserAnnotationSource {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cache := map[string]string{}
	read := func(file string) string {
		if text, ok := cache[file]; ok {
			return text
		}
		if file == "" || len(cache) >= 24 {
			return ""
		}
		cache[file] = ""
		r, err := d.client.ReadFile(ctx, worktree, file)
		if err == nil && r.Kind == "text" && r.Size <= 2<<20 {
			cache[file] = r.Content
		}
		return cache[file]
	}
	var refs []c.BrowserAnnotationSource
	for _, h := range hints {
		file := annotationRelativePath(root, h.File)
		raw := read(file)
		if raw == "" {
			continue
		}
		line, column := h.Line, h.Column
		switch h.Kind {
		case "component":
			lines := strings.Split(raw, "\n")
			if line < 1 || line > len(lines) || len(h.Component) > 160 || h.Component == "" {
				continue
			}
			decl := regexp.MustCompile(`\b(?:function|class|const|let)\s+` + regexp.QuoteMeta(h.Component) + `\b`)
			if !decl.MatchString(lines[line-1]) {
				continue
			}
		case "element":
			lines := strings.Split(raw, "\n")
			if line < 1 || line > len(lines) || h.Tag == "" || !strings.Contains(lines[line-1], "<"+h.Tag) {
				continue
			}
		case "css":
			if len(h.Selector) > 512 || h.Selector == "" || h.Property == "" {
				continue
			}
			match := regexp.MustCompile(regexp.QuoteMeta(h.Selector)+`\s*\{[^{}]*?\b`+regexp.QuoteMeta(h.Property)+`\s*:`).FindAllStringIndex(raw, 2)
			if len(match) != 1 {
				continue
			}
			offset := match[0][1] - 1 - len(h.Property)
			line = strings.Count(raw[:offset], "\n") + 1
			column = core.UTF16Length(raw[strings.LastIndex(raw[:offset], "\n")+1 : offset])
		default:
			continue
		}
		ref := c.BrowserAnnotationSource{Kind: h.Kind, Target: h.Target, Path: file, Line: line}
		if matches := annotationMapComment.FindAllStringSubmatch(raw, -1); len(matches) > 0 {
			location := matches[len(matches)-1][1]
			var data []byte
			base := path.Dir(file)
			if encoded, ok := strings.CutPrefix(location, "data:application/json;base64,"); ok {
				if len(encoded) <= 2<<20 {
					data, _ = base64.StdEncoding.DecodeString(encoded)
				}
			} else if !strings.Contains(location, ":") {
				name := annotationRelativePath(root, path.Join(base, location))
				if path.Ext(name) == ".map" {
					data = []byte(read(name))
					base = path.Dir(name)
				}
			}
			src, original, embedded := annotationMappedLine(data, line, max(0, column))
			if embedded != "" && original <= 1+strings.Count(embedded, "\n") {
				srcFile := annotationRelativePath(root, path.Join(base, src))
				if srcFile != "" && read(srcFile) == embedded {
					ref.Path, ref.Line = srcFile, original
				}
			}
		}
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

// Resolve the last mapped segment on this generated line at or before the
// requested UTF-16 column. Unmapped segments clear an earlier location.
func annotationMappedLine(data []byte, line, column int) (string, int, string) {
	var m struct {
		Version                 int
		SourceRoot, Mappings    string
		Sources, SourcesContent []string
		Sections                []struct {
			Offset struct{ Line, Column int }
			Map    json.RawMessage
		}
	}
	if len(data) == 0 || line < 1 || json.Unmarshal(data, &m) != nil || m.Version != 3 {
		return "", 0, ""
	}
	for i := len(m.Sections) - 1; i >= 0; i-- {
		part := m.Sections[i]
		if part.Offset.Line < 0 || part.Offset.Column < 0 {
			return "", 0, ""
		}
		if part.Offset.Line > line-1 || part.Offset.Line == line-1 && part.Offset.Column > column {
			continue
		}
		if part.Offset.Line == line-1 {
			column -= part.Offset.Column
		}
		return annotationMappedLine(part.Map, line-part.Offset.Line, column)
	}
	var source, originalLine, originalColumn, currentLine int
	selected, selectedLine := -1, 0
	for row := range strings.SplitSeq(m.Mappings, ";") {
		currentLine++
		genColumn := 0
		for segment := range strings.SplitSeq(row, ",") {
			if segment == "" {
				continue
			}
			values, count := annotationSegment(segment)
			if count == 0 || values[0] < 0 {
				return "", 0, ""
			}
			genColumn += values[0]
			if currentLine == line && genColumn > column {
				break
			}
			if count == 1 {
				if currentLine == line {
					selected = -1
				}
				continue
			}
			source += values[1]
			originalLine += values[2]
			originalColumn += values[3]
			if source < 0 || source >= len(m.Sources) || originalLine < 0 || originalColumn < 0 {
				return "", 0, ""
			}
			if currentLine == line {
				selected, selectedLine = source, originalLine+1
			}
		}
		if currentLine == line {
			break
		}
	}
	if selected < 0 || selected >= len(m.SourcesContent) || strings.Contains(m.SourceRoot, "://") {
		return "", 0, ""
	}
	return path.Join(m.SourceRoot, m.Sources[selected]), selectedLine, m.SourcesContent[selected]
}

func annotationSegment(segment string) (values [5]int, count int) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	value, shift := 0, 0
	for i := 0; i < len(segment); i++ {
		digit := strings.IndexByte(alphabet, segment[i])
		if digit < 0 || shift > 25 || count >= len(values) {
			return values, 0
		}
		value |= (digit & 31) << shift
		if digit&32 != 0 {
			shift += 5
			continue
		}
		values[count] = value >> 1
		if value&1 != 0 {
			values[count] = -values[count]
		}
		count++
		value, shift = 0, 0
	}
	if shift != 0 || (count != 1 && count != 4 && count != 5) {
		return values, 0
	}
	return values, count
}
