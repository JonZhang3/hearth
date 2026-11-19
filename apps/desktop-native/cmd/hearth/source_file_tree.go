package main

import (
	"path"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type sourceFileRow struct {
	label, parent, path string
	depth               int
	file                *c.SourceControlChange
	children            []*c.SourceControlChange
	compactPaths        []string
	expanded            bool
}

type sourceFileDirectory struct {
	path        string
	directories map[string]*sourceFileDirectory
	files       []*c.SourceControlChange
	descendants []*c.SourceControlChange
}

// Both Changes and Commits use the same compact-directory projection.
func projectSourceFiles(files []*c.SourceControlChange, tree bool, collapsed func(string) bool) []sourceFileRow {
	var rows []sourceFileRow
	ordered := slices.Clone(files)
	slices.SortStableFunc(ordered, func(a, b *c.SourceControlChange) int {
		return compareSourceFileNames(a.Path, b.Path)
	})
	fileRow := func(file *c.SourceControlChange, depth int) sourceFileRow {
		parent, name := path.Split(file.Path)
		if tree {
			parent = ""
		}
		return sourceFileRow{label: name, parent: strings.TrimSuffix(parent, "/"), path: file.Path, depth: depth, file: file}
	}
	if !tree {
		for _, file := range ordered {
			rows = append(rows, fileRow(file, 1))
		}
		return rows
	}
	root := &sourceFileDirectory{}
	for _, file := range ordered {
		parts := strings.Split(file.Path, "/")
		dir := root
		for _, part := range parts[:len(parts)-1] {
			if dir.directories == nil {
				dir.directories = make(map[string]*sourceFileDirectory)
			}
			if dir.directories[part] == nil {
				dir.directories[part] = &sourceFileDirectory{path: path.Join(dir.path, part)}
			}
			dir = dir.directories[part]
			dir.descendants = append(dir.descendants, file)
		}
		dir.files = append(dir.files, file)
	}
	var walk func(*sourceFileDirectory, int)
	walk = func(dir *sourceFileDirectory, depth int) {
		names := make([]string, 0, len(dir.directories))
		for name := range dir.directories {
			names = append(names, name)
		}
		slices.SortFunc(names, compareSourceFileNames)
		for _, name := range names {
			child := dir.directories[name]
			paths := []string{child.path}
			for len(child.files) == 0 && len(child.directories) == 1 {
				for nextName, next := range child.directories {
					name += "/" + nextName
					child = next
				}
				paths = append(paths, child.path)
			}
			expanded := !slices.ContainsFunc(paths, collapsed)
			rows = append(rows, sourceFileRow{label: name, path: child.path, depth: depth, children: child.descendants, compactPaths: paths, expanded: expanded})
			if expanded {
				walk(child, depth+1)
			}
		}
		for _, file := range dir.files {
			rows = append(rows, fileRow(file, depth))
		}
	}
	walk(root, 1)
	return rows
}

func compareSourceFileNames(a, b string) int {
	if folded := strings.Compare(strings.ToLower(a), strings.ToLower(b)); folded != 0 {
		return folded
	}
	return strings.Compare(a, b)
}
