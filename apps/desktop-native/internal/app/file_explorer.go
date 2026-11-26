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
	Path, Change, EntryKind string
	Directory               bool
}
type ExplorerWatchAction struct {
	FullRefresh       bool
	Purge             ExplorerSubtrees
	Refresh, Subtrees []string
}

func ReconcileExplorerChanges(directories map[string][]c.DirectoryEntry, changes []ExplorerWatchChange, overflow bool, requested func(string) bool) ExplorerWatchAction {
	result := ExplorerWatchAction{}
	if overflow {
		return ExplorerWatchAction{FullRefresh: true}
	}
	// Index only the changed paths. Even when thousands of siblings change,
	// their shared parent listing is scanned once on the UI thread.
	knownKinds := make(map[string]string, len(changes))
	parents := map[string]int{}
	for _, change := range changes {
		if change.Path == ".gitignore" || strings.HasSuffix(change.Path, "/.gitignore") {
			return ExplorerWatchAction{FullRefresh: true}
		}
		if _, seen := knownKinds[change.Path]; !seen {
			knownKinds[change.Path] = ""
			parents[ExplorerParent(change.Path)]++
		}
	}
	for p, remaining := range parents {
		for _, entry := range directories[p] {
			if _, changed := knownKinds[entry.RelativePath]; changed {
				knownKinds[entry.RelativePath] = entry.Kind
				remaining--
				if remaining == 0 {
					break
				}
			}
		}
	}
	refresh, purge := map[string]bool{}, ExplorerSubtrees{}
	subtrees := map[string]bool{}
	for _, change := range changes {
		parent := ExplorerParent(change.Path)
		_, loaded := directories[parent]
		known := knownKinds[change.Path]
		switch change.Change {
		case "created":
			if loaded {
				refresh[parent] = true
			}
		case "deleted":
			// A native deletion may arrive after its parent listing has
			// dropped the entry and its type can no longer be recovered.
			purge[change.Path] = true
			if loaded {
				refresh[parent] = true
			}
		default:
			if known != "" && ((known == "directory") != change.Directory || change.EntryKind != "" && known != change.EntryKind) {
				// A coalesced native event may replace a directory with a file
				// or vice versa without a separate deletion notification.
				refresh[parent] = true
				if known == "directory" {
					purge[change.Path] = true
				}
				continue
			}
			if change.Directory || known == "directory" {
				if _, ok := directories[change.Path]; ok || requested(change.Path) {
					if change.EntryKind == "directory" {
						// A single native hint can cover replacement of every descendant.
						subtrees[change.Path] = true
					} else {
						refresh[change.Path] = true
					}
				} else if known == "" && loaded {
					refresh[parent] = true
				}
			} else if known == "" && loaded {
				refresh[parent] = true
			}
		}
	}
	for p := range subtrees {
		result.Subtrees = append(result.Subtrees, p)
	}
	result.Purge = purge
	for p := range refresh {
		// Deleting a directory and its children in one batch can request
		// a listing of a parent that this same batch removes.
		if !purge.Contains(p) {
			result.Refresh = append(result.Refresh, p)
		}
	}
	return result
}
