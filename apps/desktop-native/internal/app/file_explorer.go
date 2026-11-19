package app

import (
	c "github.com/JonZhang3/hearth/internal/contracts"
	"path"
	"strings"
)

// ExplorerRow is a visible projection. It owns no IO or widget lifetime.
type ExplorerRow struct {
	Key    string
	Entry  c.DirectoryEntry
	Depth  int
	Create bool
	Parent string
}
type ExplorerVisibility struct {
	ShowDotfiles     bool `json:"showDotfiles"`
	ShowIgnoredFiles bool `json:"showIgnoredFiles"`
}

// ProjectExplorerRows rebuilds only when the cached tree changes, never on scroll.
func ProjectExplorerRows(directories map[string][]c.DirectoryEntry, expanded map[string]bool, visibility ExplorerVisibility, createParent *string, createKind string) []ExplorerRow {
	rows := []ExplorerRow{}
	var walk func(string, int)
	walk = func(parent string, depth int) {
		if createParent != nil && *createParent == parent {
			rows = append(rows, ExplorerRow{Key: "create:" + parent + ":" + createKind, Create: true, Depth: depth, Parent: parent})
		}
		for _, e := range directories[parent] {
			if !visibility.ShowDotfiles && strings.HasPrefix(e.Name, ".") || !visibility.ShowIgnoredFiles && e.Ignored {
				continue
			}
			rows = append(rows, ExplorerRow{Key: e.RelativePath, Entry: e, Depth: depth, Parent: parent})
			if e.Kind == "directory" && expanded[e.RelativePath] {
				walk(e.RelativePath, depth+1)
			}
		}
	}
	walk("", 0)
	return rows
}
func CollapseExplorerSubtree(expanded map[string]bool, root string) {
	for p := range expanded {
		if root == "" || p == root || strings.HasPrefix(p, root+"/") {
			delete(expanded, p)
		}
	}
}

// RenameExplorerPath transforms an identity and descendants, never a lexical prefix sibling.
func RenameExplorerPath(p, old, next string) string {
	if p == old {
		return next
	}
	if strings.HasPrefix(p, old+"/") {
		return next + strings.TrimPrefix(p, old)
	}
	return p
}
func ExplorerParent(p string) string {
	parent := path.Dir(p)
	if parent == "." {
		return ""
	}
	return parent
}

// ExplorerWatchChange is the source create/change/delete contract, independent
// of the operating system's watcher or the component that currently displays it.
type ExplorerWatchChange struct {
	Path, Change string
	Directory    bool
}
type ExplorerWatchAction struct {
	FullRefresh    bool
	Purge, Refresh []string
}

func ReconcileExplorerChanges(directories map[string][]c.DirectoryEntry, changes []ExplorerWatchChange, overflow bool) ExplorerWatchAction {
	result := ExplorerWatchAction{}
	if overflow {
		return ExplorerWatchAction{FullRefresh: true}
	}
	refresh, purge := map[string]bool{}, map[string]bool{}
	for _, change := range changes {
		if overflow || change.Path == ".gitignore" || strings.HasSuffix(change.Path, "/.gitignore") {
			return ExplorerWatchAction{FullRefresh: true}
		}
		parent := ExplorerParent(change.Path)
		entries, loaded := directories[parent]
		var known *c.DirectoryEntry
		for _, e := range entries {
			if e.RelativePath == change.Path {
				copy := e
				known = &copy
				break
			}
		}
		switch change.Change {
		case "created":
			if loaded {
				refresh[parent] = true
			}
		case "deleted":
			if change.Directory || known != nil && known.Kind == "directory" {
				purge[change.Path] = true
			}
			if loaded {
				refresh[parent] = true
			}
		default:
			if change.Directory || known != nil && known.Kind == "directory" {
				if _, ok := directories[change.Path]; ok {
					refresh[change.Path] = true
				} else if known == nil && loaded {
					refresh[parent] = true
				}
			} else if known == nil && loaded {
				refresh[parent] = true
			}
		}
	}
	for p := range purge {
		result.Purge = append(result.Purge, p)
	}
	for p := range refresh {
		result.Refresh = append(result.Refresh, p)
	}
	return result
}
