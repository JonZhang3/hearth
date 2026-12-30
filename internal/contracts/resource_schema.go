package contracts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// schemaObject preserves missing versus explicit null values. JSON unmarshalling
// directly into Go structs would silently accept null for required scalar fields.
type schemaObject struct {
	fields map[string]json.RawMessage
	err    error
}

func readSchemaObject(data []byte) *schemaObject {
	o := &schemaObject{}
	if err := json.Unmarshal(data, &o.fields); err != nil {
		o.err = err
	} else if o.fields == nil {
		o.err = fmt.Errorf("expected object")
	}
	return o
}
func (o *schemaObject) fail(key, reason string) {
	if o.err == nil {
		o.err = fmt.Errorf("%s: %s", key, reason)
	}
}
func (o *schemaObject) text(key string, min, max int) string {
	var value string
	raw, exists := o.fields[key]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
		o.fail(key, "expected string")
		return ""
	}
	// Zod string limits count UTF-16 code units, not bytes or Unicode scalars.
	n := 0
	for _, r := range value {
		n++
		if r > 0xffff {
			n++
		}
	}
	if n < min || (max >= 0 && n > max) {
		o.fail(key, "string length outside contract")
	}
	return value
}
func (o *schemaObject) optionalText(key string, min, max int) *string {
	if _, exists := o.fields[key]; !exists {
		return nil
	}
	v := o.text(key, min, max)
	return &v
}
func (o *schemaObject) oneOf(key string, values ...string) string {
	v := o.text(key, 0, -1)
	if !slices.Contains(values, v) {
		o.fail(key, "unexpected value")
	}
	return v
}
func (o *schemaObject) number(key string, min, max float64, integer bool) float64 {
	var value float64
	raw, exists := o.fields[key]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		o.fail(key, "expected finite number")
		return 0
	}
	if value < min || value > max || (integer && math.Trunc(value) != value) {
		o.fail(key, "number outside contract")
	}
	return value
}
func (o *schemaObject) child(key string) *schemaObject { return readSchemaObject(o.fields[key]) }
func (o *schemaObject) accept(key string, err error) {
	if err != nil {
		o.fail(key, err.Error())
	}
}

var schemaDateTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):[0-5]\d(?::[0-5]\d(?:\.\d+)?)?Z$`)

func (o *schemaObject) dateTime(key string) string {
	v := o.text(key, 1, -1)
	if !schemaDateTime.MatchString(v) {
		o.fail(key, "expected UTC datetime")
	} else if _, err := time.Parse("2006-01-02", v[:10]); err != nil {
		o.fail(key, "invalid calendar date")
	}
	return v
}
func (o *schemaObject) tabBase(kind string, ready bool) ViewTabBase {
	b := ViewTabBase{ID: o.text("id", 1, -1), Kind: o.oneOf("kind", kind), Title: o.text("title", 1, -1), CreatedAt: o.dateTime("createdAt")}
	if ready {
		b.Status = o.oneOf("status", "ready")
	}
	return b
}

// ParseFileDiskBaseline retains the exact conditional-write identity. Unknown
// fields outside the selected variant are stripped.
func ParseFileDiskBaseline(data []byte) (*FileDiskBaseline, error) {
	o := readSchemaObject(data)
	b := &FileDiskBaseline{Kind: o.oneOf("kind", "existing", "missing")}
	if b.Kind == "existing" {
		mtime := o.number("mtime", 0, math.MaxFloat64, false)
		size := int64(o.number("size", 0, 9007199254740991, true))
		b.Mtime, b.Size, b.ETag = &mtime, &size, o.text("etag", 1, -1)
	}
	if o.err != nil {
		return nil, o.err
	}
	return b, nil
}
func (o *schemaObject) diskBaseline() *FileDiskBaseline {
	raw, exists := o.fields["diskBaseline"]
	if !exists {
		return nil
	}
	b, err := ParseFileDiskBaseline(raw)
	o.accept("diskBaseline", err)
	return b
}

// checkout reads the Worktree that a Tab or file names beside that of its view.
func (o *schemaObject) checkout() string {
	if id := o.optionalText("checkout", 1, -1); id != nil {
		return *id
	}
	return ""
}

var absoluteFilesystemPath = regexp.MustCompile(`^(?:/|[A-Za-z]:[\\/]|\\\\)`)

// ParseFileTab ports FileTabSchema. External identities are read-only and must
// never be resolved through relativePath; this parser does not authorize IO.
func ParseFileTab(data []byte) (*FileTab, error) {
	o := readSchemaObject(data)
	t := &FileTab{ViewTabBase: o.tabBase("file", true), WorktreeID: o.text("worktreeId", 1, -1), RelativePath: o.text("relativePath", 1, 4096), ExternalPath: o.optionalText("externalPath", 1, 32768), ViewMode: o.oneOf("viewMode", "source", "preview", "split"), DirtyDraftContent: o.optionalText("dirtyDraftContent", 0, -1), DiskBaseline: o.diskBaseline()}
	t.Checkout = o.checkout()
	if t.ExternalPath != nil && (strings.ContainsRune(*t.ExternalPath, 0) || !absoluteFilesystemPath.MatchString(*t.ExternalPath)) {
		o.fail("externalPath", "expected absolute filesystem identity without NUL")
	}
	if o.err != nil {
		return nil, o.err
	}
	return t, nil
}

// ParseGitDiffTab reads a read-only Diff tab and ignores obsolete draft fields.
func ParseGitDiffTab(data []byte) (*GitDiffTab, error) {
	o := readSchemaObject(data)
	t := &GitDiffTab{ViewTabBase: o.tabBase("git-diff", true), WorktreeID: o.text("worktreeId", 1, -1), FocusRequest: o.optionalText("focusRequest", 0, -1)}
	if _, exists := o.fields["collection"]; exists {
		v := o.oneOf("collection", "uncommitted", "unstaged", "staged", "committed", "commit", "turn")
		t.Collection = &v
	}
	if raw, exists := o.fields["expandAll"]; exists {
		var v bool
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &v) != nil {
			o.fail("expandAll", "expected boolean")
		}
		t.ExpandAll = &v
	}
	t.Checkout = o.checkout()
	s := o.child("source")
	t.Source = GitDiffSource{Kind: s.oneOf("kind", "status", "committed", "commit", "chat-activity"), Path: s.text("path", 1, 4096), PreviousPath: s.optionalText("previousPath", 1, 4096)}
	switch t.Source.Kind {
	case "status":
		t.Source.Area = s.oneOf("area", "conflict", "staged", "unstaged", "untracked")
	case "committed":
		t.Source.Target = s.text("target", 1, 1024)
		// Tabs saved by earlier versions showed one committed file alone.
		t.Collection = new("committed")
	case "commit":
		t.Source.Commit = s.text("commit", 1, 1024)
	case "chat-activity":
		t.Source.ThreadID, t.Source.ActivityID, t.Source.TurnID = s.text("threadId", 1, -1), s.text("activityId", 1, -1), s.optionalText("turnId", 1, -1)
		t.Source.Checkout = s.checkout()
	}
	o.accept("source", s.err)
	if o.err != nil {
		return nil, o.err
	}
	return t, nil
}

// ParseTerminalTab applies the persisted Terminal schema, including its default
// custom title. Pane/layout ownership is a separate core normalization invariant.
func ParseTerminalTab(data []byte) (*TerminalTab, error) {
	o := readSchemaObject(data)
	t := &TerminalTab{ViewTabBase: o.tabBase("terminal", false), ActivePaneID: o.text("activePaneId", 1, -1)}
	if raw, exists := o.fields["customTitle"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		t.CustomTitle = o.optionalText("customTitle", 1, -1)
	}
	t.WorktreeID = o.optionalText("worktreeId", 1, -1)
	layout, err := parseTerminalLayout(o.fields["layout"])
	t.Layout = layout
	o.accept("layout", err)
	var panes []json.RawMessage
	if err := json.Unmarshal(o.fields["panes"], &panes); err != nil || len(panes) == 0 {
		o.fail("panes", "expected nonempty pane array")
	}
	t.Panes = make([]TerminalPaneConfig, 0, len(panes))
	for i, raw := range panes {
		p := readSchemaObject(raw)
		pane := TerminalPaneConfig{ID: p.text("id", 1, -1), ProviderInstanceID: p.optionalText("providerInstanceId", 1, -1), ShellProfileID: p.optionalText("shellProfileId", 1, -1), CreatedAt: p.dateTime("createdAt")}
		target := p.child("target")
		pane.Target.Kind = target.oneOf("kind", "local", "wsl", "ssh")
		switch pane.Target.Kind {
		case "wsl":
			pane.Target.Distro = target.text("distro", 1, -1)
		case "ssh":
			pane.Target.ConnectionProfileID = target.text("connectionProfileId", 1, -1)
		}
		p.accept("target", target.err)
		cwd := p.child("cwd")
		pane.Cwd.Kind = cwd.oneOf("kind", "worktree", "fixed")
		if pane.Cwd.Kind == "fixed" {
			pane.Cwd.Path = cwd.text("path", 1, -1)
		}
		p.accept("cwd", cwd.err)
		o.accept(fmt.Sprintf("panes[%d]", i), p.err)
		t.Panes = append(t.Panes, pane)
	}
	if o.err != nil {
		return nil, o.err
	}
	return t, nil
}

func parseTerminalLayout(raw []byte) (TerminalLayoutNode, error) {
	o := readSchemaObject(raw)
	n := TerminalLayoutNode{Kind: o.oneOf("kind", "leaf", "split")}
	if n.Kind == "leaf" {
		n.PaneID = o.text("paneId", 1, -1)
	}
	if n.Kind == "split" {
		n.Direction, n.Ratio = o.oneOf("direction", "horizontal", "vertical"), o.number("ratio", .1, .9, false)
		first, err := parseTerminalLayout(o.fields["first"])
		o.accept("first", err)
		second, err := parseTerminalLayout(o.fields["second"])
		o.accept("second", err)
		n.First, n.Second = &first, &second
	}
	return n, o.err
}
