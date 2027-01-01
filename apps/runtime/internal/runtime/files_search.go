package runtime

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode/utf16"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// Search enumerates paths inside the owning Worktree.
func (f *FileService) Search(ctx context.Context, id, query string, limit int) (c.FileSearchResult, error) {
	result := c.FileSearchResult{Matches: []string{}}
	root, err := f.root(id)
	if err != nil {
		return result, err
	}
	defer func() { _ = root.Close() }()
	paths, incomplete, err := walkFiles(ctx, root)
	if err != nil {
		return result, err
	}
	result.Incomplete = incomplete
	result.Matches = core.RankQuickSearch(paths, query, limit, func(p string) (string, string) {
		return path.Base(p), p
	})
	return result, nil
}

// walkFiles lists the files in a folder. It never follows symlink entries, and stops at
// a bound, which incomplete tells.
func walkFiles(ctx context.Context, root *os.Root) (paths []string, incomplete bool, err error) {
	visited, retained := 0, 0
	err = fs.WalkDir(root.FS(), ".", func(relative string, entry fs.DirEntry, failure error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if failure != nil {
			return failure
		}
		if relative == "." {
			return nil
		}
		visited++
		if visited > 100_000 {
			incomplete = true
			return fs.SkipAll
		}
		if fileWatchExcluded(entry.Name()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && !strings.ContainsRune(relative, '\\') && safeFileRelative(relative) {
			retained += len(utf16.Encode([]rune(relative)))*2 + 40
			if retained > 8*1024*1024 {
				incomplete = true
				return fs.SkipAll
			}
			paths = append(paths, relative)
		}
		return nil
	})
	return paths, incomplete, err
}
