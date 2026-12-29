package contracts

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
)

type ProjectCloneInput struct {
	OperationID string `json:"operationId"`
	RemoteURL   string `json:"remoteUrl"`
	ParentPath  string `json:"parentPath"`
}

// ProjectCreateInput creates a named repository under an explicit parent.
type ProjectCreateInput struct {
	Name       string `json:"name"`
	ParentPath string `json:"parentPath"`
}

// ValidProjectName matches the portable directory policy shared by clone and create.
func ValidProjectName(name string) bool {
	if name == "" || trimSchemaURL(name) != name || len(utf16.Encode([]rune(name))) > 255 || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || reservedProjectName.MatchString(name) {
		return false
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return false
		}
	}
	return true
}

// ValidProjectParent accepts an explicit absolute path or the supported home shorthand.
func ValidProjectParent(path string) bool {
	return len(utf16.Encode([]rune(path))) <= 4096 && !strings.ContainsRune(path, 0) && (path == "~" || strings.HasPrefix(path, "~/") || absoluteProjectParent.MatchString(path))
}

func ParseProjectCreateInput(raw []byte) (*ProjectCreateInput, error) {
	o := readSchemaObject(raw)
	value := &ProjectCreateInput{Name: o.text("name", 1, 255), ParentPath: o.text("parentPath", 1, 4096)}
	if !ValidProjectName(value.Name) {
		o.fail("name", "Project name must be a safe directory name.")
	}
	if !ValidProjectParent(value.ParentPath) {
		o.fail("parentPath", "Project parent path must be absolute or start with ~/.")
	}
	return value, o.err
}

type ProjectHostSource struct {
	Kind  string             `json:"kind"`
	Path  string             `json:"path,omitempty"`
	Input *ProjectCloneInput `json:"input,omitempty"`
	// Create is the repository that kind "create" makes.
	Create *ProjectCreateInput `json:"create,omitempty"`
	// Folder takes Path as it is, without version control.
	Folder bool `json:"folder,omitempty"`
}
type ProjectHostBindInput struct {
	ProjectID           string            `json:"projectId"`
	ConnectionProfileID string            `json:"connectionProfileId"`
	OperationID         string            `json:"operationId"`
	Source              ProjectHostSource `json:"source"`
}

var cloneScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
var cloneHelper = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*::`)
var cloneSCP = regexp.MustCompile(`^(?:[^@\s/:]+@)?(?:\[[^\]]+\]|[^\s/:]+):([^\s]+)$`)
var reservedProjectName = regexp.MustCompile(`(?i)^(?:con|prn|aux|nul|clock\$|conin\$|conout\$|com[1-9]|lpt[1-9])(?:\..*)?$`)
var absoluteProjectParent = regexp.MustCompile(`^(?:/|[A-Za-z]:[\\/]|\\\\)`)

// ProjectCloneDirectory rejects helper/option/password injection before a Git
// operation is admitted and derives the same portable directory segment as TS.
func ProjectCloneDirectory(remote string) (string, error) {
	invalid := func() (string, error) { return "", fmt.Errorf("unsupported Git remote URL") }
	if remote == "" || len(utf16.Encode([]rune(remote))) > 4096 || trimSchemaURL(remote) != remote || strings.HasPrefix(remote, "-") || cloneHelper.MatchString(remote) {
		return invalid()
	}
	nameURL := remote
	if index := strings.IndexAny(nameURL, "?#"); index >= 0 {
		nameURL = nameURL[:index]
	}
	nameURL = strings.TrimRight(nameURL, `/\`)
	var segment string
	if cloneScheme.MatchString(remote) {
		parsed, err := url.Parse(remote)
		if err != nil {
			return invalid()
		}
		switch strings.ToLower(parsed.Scheme) {
		case "http", "https", "ssh", "git", "file":
		default:
			return invalid()
		}
		if (strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "https")) && parsed.Host == "" {
			return invalid()
		}
		if parsed.User != nil {
			if password, exists := parsed.User.Password(); exists && password != "" {
				return invalid()
			}
		}
		named, err := url.Parse(nameURL)
		if err != nil {
			return invalid()
		}
		parts := strings.Split(strings.Trim(named.EscapedPath(), "/"), "/")
		segment = parts[len(parts)-1]
	} else {
		parts := cloneSCP.FindStringSubmatch(nameURL)
		if len(parts) != 2 {
			return invalid()
		}
		segments := strings.Split(strings.Trim(parts[1], "/"), "/")
		segment = segments[len(segments)-1]
	}
	decoded, err := url.PathUnescape(segment)
	if err != nil {
		return invalid()
	}
	if strings.HasSuffix(strings.ToLower(decoded), ".git") {
		decoded = decoded[:len(decoded)-4]
	}
	name := trimSchemaURL(decoded)
	if !ValidProjectName(name) {
		return invalid()
	}
	return name, nil
}
func ParseProjectCloneInput(raw []byte) (*ProjectCloneInput, error) {
	o := readSchemaObject(raw)
	value := &ProjectCloneInput{OperationID: o.uuid("operationId"), RemoteURL: o.text("remoteUrl", 1, -1), ParentPath: o.text("parentPath", 1, 4096)}
	_, err := ProjectCloneDirectory(value.RemoteURL)
	o.accept("remoteUrl", err)
	if !ValidProjectParent(value.ParentPath) {
		o.fail("parentPath", "Project parent path must be absolute or start with ~/.")
	}
	return value, o.err
}
func ParseProjectHostBindInput(raw []byte) (*ProjectHostBindInput, error) {
	o := readSchemaObject(raw)
	result := &ProjectHostBindInput{ProjectID: o.text("projectId", 1, -1), ConnectionProfileID: o.uuid("connectionProfileId"), OperationID: o.uuid("operationId")}
	source := readSchemaObject(o.fields["source"])
	result.Source.Kind = source.oneOf("kind", "existing", "clone", "create")
	switch result.Source.Kind {
	case "existing":
		result.Source.Path = source.text("path", 1, 4096)
		if _, ok := source.fields["folder"]; ok {
			result.Source.Folder = source.boolean("folder")
		}
	case "create":
		value, err := ParseProjectCreateInput(source.fields["create"])
		source.accept("create", err)
		result.Source.Create = value
	case "clone":
		value, err := ParseProjectCloneInput(source.fields["input"])
		source.accept("input", err)
		result.Source.Input = value
	}
	o.accept("source", source.err)
	return result, o.err
}
func ParseProjectIdentityInput(raw []byte) (string, error) {
	o := readSchemaObject(raw)
	id := o.text("projectId", 1, -1)
	return id, o.err
}
func ParseProjectRemoveInspection(raw []byte) (*ProjectRemoveInspection, error) {
	o := readSchemaObject(raw)
	result := &ProjectRemoveInspection{ProjectID: o.text("projectId", 1, -1), Blockers: []string{}}
	var values []json.RawMessage
	if err := json.Unmarshal(o.fields["blockers"], &values); err != nil {
		return nil, err
	}
	for _, value := range values {
		var blocker string
		if err := json.Unmarshal(value, &blocker); err != nil {
			return nil, err
		}
		switch blocker {
		case "main-worktree", "dirty-files", "dirty-draft", "running-terminal", "running-agent":
		default:
			return nil, fmt.Errorf("invalid removal blocker")
		}
		result.Blockers = append(result.Blockers, blocker)
	}
	return result, o.err
}

func ParseWorktreeRemoveInspection(raw []byte) (*WorktreeRemoveInspection, error) {
	o := readSchemaObject(raw)
	result := &WorktreeRemoveInspection{WorktreeID: o.text("worktreeId", 1, -1), Path: o.text("path", 1, -1), Branch: o.nullableText("branch", 1, -1), DefaultBaseRef: o.nullableText("defaultBaseRef", 1, 1100), MergeStatus: o.oneOf("mergeStatus", "merged", "unmerged", "unknown")}
	// Both inspection contracts share the same closed blocker vocabulary.
	surrogate, _ := json.Marshal(map[string]any{"projectId": result.WorktreeID, "blockers": o.fields["blockers"]})
	blockers, err := ParseProjectRemoveInspection(surrogate)
	o.accept("blockers", err)
	if err == nil {
		result.Blockers = blockers.Blockers
	}
	return result, o.err
}

func ParseProjectBindingIDInput(raw []byte) (string, error) {
	o := readSchemaObject(raw)
	id := o.text("bindingId", 1, 256)
	return id, o.err
}

// RemoteProjectAddInput imports or creates a Project on its owning SSH host.
type RemoteProjectAddInput struct {
	ConnectionProfileID string                 `json:"connectionProfileId"`
	OperationID         string                 `json:"operationId"`
	Source              RemoteProjectAddSource `json:"source"`
}

type RemoteProjectAddSource struct {
	Kind  string          `json:"kind"`
	Input json.RawMessage `json:"input"`
}

func ParseRemoteProjectAddInput(raw []byte) (*RemoteProjectAddInput, error) {
	o := readSchemaObject(raw)
	result := &RemoteProjectAddInput{ConnectionProfileID: o.uuid("connectionProfileId"), OperationID: o.uuid("operationId")}
	source := readSchemaObject(o.fields["source"])
	result.Source = RemoteProjectAddSource{Kind: source.oneOf("kind", "existing", "clone", "create"), Input: source.fields["input"]}
	var err error
	switch result.Source.Kind {
	case "existing":
		_, err = ParseProjectAddInput(result.Source.Input)
	case "clone":
		var clone *ProjectCloneInput
		clone, err = ParseProjectCloneInput(result.Source.Input)
		if err == nil && clone.OperationID != result.OperationID {
			source.fail("input", "Clone operation ID does not match.")
		}
	case "create":
		_, err = ParseProjectCreateInput(result.Source.Input)
	}
	source.accept("input", err)
	o.accept("source", source.err)
	return result, o.err
}

// ProjectDirectoryInput names a folder to resolve or list.
type ProjectDirectoryInput struct {
	Path string `json:"path"`
	// Except lists the Projects not to name as the one that has the folder; see
	// ProjectAddInput.
	Except []string `json:"except,omitempty"`
}

func ParseProjectDirectoryInput(raw []byte) (*ProjectDirectoryInput, error) {
	o := readSchemaObject(raw)
	v := &ProjectDirectoryInput{Path: o.text("path", 1, 4096), Except: parseProjectExcept(o)}
	return v, o.err
}

// RemoteProjectDirectory identifies a canonical path and any Project already
// owning that checkout on the Relay.
type RemoteProjectDirectory struct {
	Path      string  `json:"path"`
	ProjectID *string `json:"projectId,omitempty"`
	VCS       string  `json:"vcs"`
}

func ParseRemoteProjectDirectory(raw []byte) (*RemoteProjectDirectory, error) {
	o := readSchemaObject(raw)
	result := &RemoteProjectDirectory{Path: o.text("path", 1, 4096), ProjectID: o.optionalText("projectId", 1, 256), VCS: o.oneOf("vcs", "git", "none")}
	return result, o.err
}

// ProjectDirectoryListing uses the Relay host's path flavor, including for the parent.
type ProjectDirectoryListing struct {
	Path       string                  `json:"path"`
	ParentPath *string                 `json:"parentPath"`
	PathFlavor string                  `json:"pathFlavor"`
	Entries    []ProjectDirectoryEntry `json:"entries"`
}
type ProjectDirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func ParseProjectDirectoryListing(data []byte) (*ProjectDirectoryListing, error) {
	o := readSchemaObject(data)
	listing := ProjectDirectoryListing{Path: o.text("path", 1, 4096), PathFlavor: o.oneOf("pathFlavor", "win32", "posix"), Entries: []ProjectDirectoryEntry{}}
	if string(o.fields["parentPath"]) != "null" {
		v := o.text("parentPath", 1, 4096)
		listing.ParentPath = &v
	}
	for i, raw := range o.array("entries", 0, 10000) {
		child := readSchemaObject(raw)
		entry := ProjectDirectoryEntry{child.text("name", 1, 4096), child.text("path", 1, 4096)}
		o.acceptIndex("entries", i, child.err)
		listing.Entries = append(listing.Entries, entry)
	}
	return &listing, o.err
}
