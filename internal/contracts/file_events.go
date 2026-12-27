package contracts

import (
	"strings"
)

type FileChange struct {
	RelativePath string `json:"relativePath"`
	Change       string `json:"change"`
	EntryKind    string `json:"entryKind,omitempty"`
	IsDirectory  *bool  `json:"isDirectory,omitempty"`
}
type FileChangedEvent struct {
	EventID    string       `json:"eventId"`
	Type       string       `json:"type"`
	CreatedAt  string       `json:"createdAt"`
	WorktreeID string       `json:"worktreeId"`
	Origin     *string      `json:"origin,omitempty"`
	Overflow   bool         `json:"overflow"`
	Changes    []FileChange `json:"changes"`
}
type GitChangedEvent struct {
	EventID    string `json:"eventId"`
	Type       string `json:"type"`
	CreatedAt  string `json:"createdAt"`
	WorktreeID string `json:"worktreeId"`
	Origin     string `json:"origin"`
}

func ParseFileChangedEvent(raw []byte) (*FileChangedEvent, error) {
	o := readSchemaObject(raw)
	e := &FileChangedEvent{Type: o.oneOf("type", "files.changed"), EventID: o.text("eventId", 1, -1), CreatedAt: o.dateTime("createdAt"), WorktreeID: o.text("worktreeId", 1, -1), Origin: o.optionalEnum("origin", "watch", "lifecycle"), Overflow: o.boolean("overflow"), Changes: []FileChange{}}
	for i, raw := range o.array("changes", 0, 5000) {
		child := readSchemaObject(raw)
		p := child.text("relativePath", 0, 4096)
		if !ValidFileRelativePath(p) {
			child.fail("relativePath", "File path must stay relative to its Worktree")
		}
		change := FileChange{RelativePath: p, Change: child.oneOf("change", "created", "changed", "deleted")}
		if _, ok := child.fields["entryKind"]; ok {
			change.EntryKind = child.oneOf("entryKind", "file", "directory", "symlink")
		}
		if _, ok := child.fields["isDirectory"]; ok {
			v := child.boolean("isDirectory")
			change.IsDirectory = &v
		}
		o.acceptIndex("changes", i, child.err)
		e.Changes = append(e.Changes, change)
	}
	return e, o.err
}
func ParseGitChangedEvent(raw []byte) (*GitChangedEvent, error) {
	o := readSchemaObject(raw)
	e := &GitChangedEvent{Type: o.oneOf("type", "git.changed"), EventID: o.text("eventId", 1, -1), CreatedAt: o.dateTime("createdAt"), WorktreeID: o.text("worktreeId", 1, -1), Origin: o.oneOf("origin", "watch", "mutation", "repository", "lifecycle")}
	return e, o.err
}

// ValidFileRelativePath admits transport paths only; the runtime must still
// resolve them against the durable Worktree owner before filesystem access.
// Drive letters are left to that runtime: only it knows whether its system has
// them, and elsewhere "Q:A.md" is an ordinary file name.
func ValidFileRelativePath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || strings.ContainsRune(p, 0) {
		return false
	}
	for _, s := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if s == ".." {
			return false
		}
	}
	return true
}
