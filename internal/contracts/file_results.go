package contracts

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
)

// IsFileRelayMethod is the source relay's filesystem subset implemented here.
// Native shell targets intentionally remain unavailable on an SSH Worktree.
func IsFileRelayMethod(method string) bool {
	switch method {
	case "files.listDirectory", "files.search", "files.searchChatPaths", "files.read", "files.writeTextConditional", "files.createEntry", "files.renameEntry", "files.copyEntry", "files.deleteEntry", "files.watch", "files.unwatch", "git.decorations", "git.watch", "git.unwatch", "files.preview.open", "files.preview.read", "files.preview.close", "files.preview.closeOwner":
		return true
	}
	return false
}
func fileResultPath(o *schemaObject, key string) string {
	p := o.text(key, 0, 4096)
	if !ValidFileRelativePath(p) {
		o.fail(key, "File path must stay relative to its Worktree")
	}
	return p
}
func fileResultBase(o *schemaObject) FileReadResult {
	return FileReadResult{RelativePath: fileResultPath(o, "relativePath"), Size: int64(o.number("size", 0, 9007199254740991, true)), Mtime: o.number("mtime", 0, math.MaxFloat64, false), ModifiedAt: o.dateTime("modifiedAt"), ETag: o.text("etag", 1, -1)}
}
func ParseFileResult(method string, raw []byte) (any, error) {
	switch method {
	case "files.searchChatPaths":
		var entries []ChatPathMatch
		if err := json.Unmarshal(raw, &entries); err != nil || entries == nil || len(entries) > 30 {
			return nil, fmt.Errorf("Invalid Chat path matches")
		}
		for _, entry := range entries {
			if entry.Path == "" || !ValidFileRelativePath(entry.Path) || entry.Kind != "file" && entry.Kind != "directory" {
				return nil, fmt.Errorf("Invalid Chat path match")
			}
		}
		return entries, nil
	case "files.search":
		o := readSchemaObject(raw)
		result := FileSearchResult{Matches: []string{}, Incomplete: o.boolean("incomplete")}
		for _, value := range o.array("matches", 0, 50) {
			var relative string
			if json.Unmarshal(value, &relative) != nil || relative == "" || !ValidFileRelativePath(relative) {
				o.fail("matches", "Search results must stay relative to the Worktree.")
			}
			result.Matches = append(result.Matches, relative)
		}
		return result, o.err
	case "files.listDirectory":
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, fmt.Errorf("Invalid directory result")
		}
		result := make([]DirectoryEntry, 0, len(values))
		for _, value := range values {
			o := readSchemaObject(value)
			entry := DirectoryEntry{Name: o.text("name", 1, -1), RelativePath: fileResultPath(o, "relativePath"), Kind: o.oneOf("kind", "file", "directory", "symlink"), Ignored: o.boolean("ignored")}
			if o.err != nil {
				return nil, o.err
			}
			result = append(result, entry)
		}
		return result, nil
	case "files.read":
		o := readSchemaObject(raw)
		r := fileResultBase(o)
		r.Kind = o.oneOf("kind", "text", "binary-preview", "unsupported-binary")
		switch r.Kind {
		case "text":
			r.Content = o.text("content", 0, -1)
		case "binary-preview":
			r.MimeType = o.text("mimeType", 1, -1)
		}
		return &r, o.err
	case "files.createEntry", "files.renameEntry", "files.copyEntry", "files.deleteEntry":
		o := readSchemaObject(raw)
		r := &FileMutationResult{RelativePath: fileResultPath(o, "relativePath"), Kind: o.oneOf("kind", "file", "directory", "symlink")}
		if method == "files.renameEntry" {
			r.PreviousRelativePath = fileResultPath(o, "previousRelativePath")
		}
		return r, o.err
	case "files.writeTextConditional":
		o := readSchemaObject(raw)
		status := o.oneOf("status", "saved", "conflict")
		if status == "saved" {
			child := o.child("result")
			result := fileResultBase(child)
			o.accept("result", child.err)
			return map[string]any{"status": status, "result": &result}, o.err
		}
		baseline, err := ParseFileDiskBaseline(o.fields["baseline"])
		o.accept("baseline", err)
		return map[string]any{"status": status, "baseline": baseline}, o.err
	case "git.decorations":
		o := readSchemaObject(raw)
		r := &GitDecorationResult{Entries: []ExplorerGitDecoration{}, DidHitLimit: o.boolean("didHitLimit")}
		for i, raw := range o.array("entries", 0, 1000) {
			child := readSchemaObject(raw)
			entry := ExplorerGitDecoration{Path: fileResultPath(child, "path"), Status: child.oneOf("status", "added", "modified", "deleted", "renamed", "copied", "type-changed", "unmerged", "unknown"), Area: child.oneOf("area", "conflict", "committed", "staged", "unstaged", "untracked")}
			if _, ok := child.fields["previousPath"]; ok {
				entry.PreviousPath = fileResultPath(child, "previousPath")
			}
			o.acceptIndex("entries", i, child.err)
			r.Entries = append(r.Entries, entry)
		}
		return r, o.err
	case "files.preview.open":
		o := readSchemaObject(raw)
		r := &FilePreviewResource{ResourceID: o.uuid("resourceId"), Version: o.text("version", 1, -1), MimeType: o.text("mimeType", 1, -1), Size: int64(o.number("size", 0, 9007199254740991, true))}
		return r, o.err
	case "files.preview.read":
		var object map[string]json.RawMessage
		if err := json.Unmarshal(raw, &object); err != nil || len(object) != 2 {
			return nil, fmt.Errorf("Invalid preview binary result")
		}
		o := readSchemaObject(raw)
		o.oneOf("kind", "relay.bytes")
		encoded := o.text("base64", 0, 1398104)
		if o.err != nil {
			return nil, o.err
		}
		result, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(result) > 1024*1024 || base64.StdEncoding.EncodeToString(result) != encoded {
			return nil, fmt.Errorf("Invalid preview binary encoding")
		}
		return result, nil
	case "files.watch", "files.unwatch", "git.watch", "git.unwatch", "files.preview.close", "files.preview.closeOwner":
		if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, fmt.Errorf("Invalid file lifecycle result")
		}
		return nil, nil
	}
	return nil, fmt.Errorf("Unsupported file result method %s", method)
}
