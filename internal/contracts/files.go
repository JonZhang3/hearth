package contracts

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// FilePreviewOpenMethod acquires an owner-scoped preview resource.
const FilePreviewOpenMethod = "files.preview.open"

// FilePreviewReadMethod reads a bounded chunk from an existing preview resource.
const FilePreviewReadMethod = "files.preview.read"

// DirectoryEntry is the transport-neutral, lazy direct-child representation.
type DirectoryEntry struct {
	Name         string `json:"name"`
	RelativePath string `json:"relativePath"`
	Kind         string `json:"kind"`
	Ignored      bool   `json:"ignored"`
}

// FileRunNotebookCell runs a confirmed cell from a saved worktree file.
const FileRunNotebookCell = "files.runNotebookCell"

// NotebookRunTimeout bounds queueing and execution of a confirmed cell.
const NotebookRunTimeout = time.Minute

// RuntimeCancelable identifies operations whose ownership ends with the requesting client.
func RuntimeCancelable(method string) bool {
	switch method {
	case FileRunNotebookCell, MarkdownImageOpenMethod, FilePreviewOpenMethod, FilePreviewReadMethod, FileTransferDownloadMethod, FileTransferUploadMethod, "terminal.attach", "terminal.close":
		return true
	}
	return false
}

type NotebookRunResult struct {
	TimedOut bool   `json:"timedOut,omitempty"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exitCode"`
}

// FileRequest keeps file operations scoped to an existing Worktree identity.
type FileRequest struct {
	RecoverText bool   `json:"recoverText,omitempty"`
	CellID      string `json:"cellId,omitempty"`
	ETag        string `json:"etag,omitempty"`
	OwnerID     string `json:"ownerId"`
	ResourceID  string `json:"resourceId"`
	Version     string `json:"version"`
	Offset      int64  `json:"offset"`
	Length      int    `json:"length"`
	Download    bool   `json:"download"`
	// Object previews a version kept in the repository instead of the Worktree's file.
	Object   string            `json:"object,omitempty"`
	Content  string            `json:"content"`
	Baseline *FileDiskBaseline `json:"baseline"`

	WorktreeID                       string `json:"worktreeId"`
	RelativePath                     string `json:"relativePath"`
	ParentRelativePath               string `json:"parentRelativePath"`
	Name                             string `json:"name"`
	Kind                             string `json:"kind"`
	SourceRelativePath               string `json:"sourceRelativePath"`
	DestinationDirectoryRelativePath string `json:"destinationDirectoryRelativePath"`
	Purpose                          string `json:"purpose"`
	Query                            string `json:"query,omitempty"`
	Limit                            int    `json:"limit,omitempty"`
}
type FileSearchResult struct {
	Matches    []string `json:"matches"`
	Incomplete bool     `json:"incomplete"`
}
type FileMutationResult struct {
	RelativePath         string `json:"relativePath"`
	PreviousRelativePath string `json:"previousRelativePath,omitempty"`
	Kind                 string `json:"kind"`
}

// NativeFileTarget identifies a validated Worktree path. For open and system
// requests both paths resolve symlinks; a system kind of "reveal" permits only
// selecting the item in the file manager.
type NativeFileTarget struct {
	RelativePath string `json:"relativePath,omitempty"`
	AbsolutePath string `json:"absolutePath"`
	Kind         string `json:"kind"`
}
type ExplorerGitDecoration struct {
	PreviousPath string `json:"previousPath,omitempty"`
	Path         string `json:"path"`
	Status       string `json:"status"`
	Area         string `json:"area"`
}

// GitDecorationResult preserves the bounded source transport result.
type GitDecorationResult struct {
	Entries     []ExplorerGitDecoration `json:"entries"`
	DidHitLimit bool                    `json:"didHitLimit"`
}

// FileReadResult carries the bounded text or binary classification.
type FileReadResult struct {
	Kind         string  `json:"kind"`
	RelativePath string  `json:"relativePath"`
	Content      string  `json:"content"`
	MimeType     string  `json:"mimeType,omitempty"`
	Size         int64   `json:"size"`
	Mtime        float64 `json:"mtime"`
	ModifiedAt   string  `json:"modifiedAt"`
	ETag         string  `json:"etag"`
}

// repositoryObject is a Git object ID, or the SHA-256 of Git LFS content.
var repositoryObject = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64}|lfs:[0-9a-f]{64})$`)

// ParseFileRequest applies the original path/name admission before host dispatch.
func ParseFileRequest(method string, raw []byte) (*FileRequest, error) {
	o := readSchemaObject(raw)
	p := &FileRequest{}
	if method != "files.preview.read" && method != "files.preview.close" {
		p.WorktreeID = o.text("worktreeId", 1, -1)
	}
	if strings.HasPrefix(method, "files.preview.") {
		p.OwnerID = o.text("ownerId", 1, -1)
	}
	rel := func(key string) string {
		s := o.text(key, 0, 4096)
		normalized := strings.ReplaceAll(s, "\\", "/")
		if !ValidFileRelativePath(s) {
			o.fail(key, "File path must stay relative to its Worktree.")
		}
		for _, segment := range strings.Split(normalized, "/") {
			if segment == ".." {
				o.fail(key, "File path must stay relative to its Worktree.")
			}
		}
		return s
	}
	switch method {
	case FileRunNotebookCell:
		p.RelativePath = rel("relativePath")
		p.CellID = o.text("cellId", 1, 128)
		p.ETag = o.text("etag", 64, 64)
	case "files.preview.open":
		p.RelativePath = rel("relativePath")
		if _, ok := o.fields["download"]; ok {
			p.Download = o.boolean("download")
		}
		if _, ok := o.fields["object"]; ok {
			p.Object = o.text("object", 0, 68)
			if p.Object != "" && !repositoryObject.MatchString(p.Object) {
				o.fail("object", "Invalid repository object.")
			}
		}
	case "files.preview.read":
		p.ResourceID = o.uuid("resourceId")
		p.Version = o.text("version", 1, -1)
		p.Offset = int64(o.number("offset", 0, 9007199254740991, true))
		p.Length = int(o.number("length", 1, 1024*1024, true))
	case "files.preview.close":
		p.ResourceID = o.uuid("resourceId")
	case "files.searchChatPaths":
		p.Query = o.text("query", 0, 512)
	case "files.search":
		p.Query = strings.TrimSpace(o.text("query", 0, -1))
		if p.Query == "" || len(utf16.Encode([]rune(p.Query))) > 256 {
			o.fail("query", "Search query must contain 1–256 characters.")
		}
		p.Limit = 40
		if _, ok := o.fields["limit"]; ok {
			p.Limit = int(o.number("limit", 1, 50, true))
		}
	case "files.listDirectory", "files.read", "files.resolveNativeTarget":
		p.RelativePath = rel("relativePath")
		if method == "files.read" {
			if _, ok := o.fields["recoverText"]; ok {
				p.RecoverText = o.boolean("recoverText")
			}
		}
		if method == "files.resolveNativeTarget" {
			p.Purpose = o.oneOf("purpose", "open", "clipboard", "trash", "reveal", "system")
		}
	case "files.createEntry":
		p.ParentRelativePath = rel("parentRelativePath")
		p.Kind = o.oneOf("kind", "file", "directory")
		p.Name = o.text("name", 1, 255)
	case "files.deleteEntry":
		p.RelativePath = rel("relativePath")
	case "files.renameEntry":
		p.RelativePath = rel("relativePath")
		p.Name = o.text("name", 1, 255)
	case "files.copyEntry":
		p.SourceRelativePath = rel("sourceRelativePath")
		p.DestinationDirectoryRelativePath = rel("destinationDirectoryRelativePath")
	case "files.writeTextConditional":
		p.RelativePath = rel("relativePath")
		p.Content = o.text("content", 0, -1)
		var err error
		p.Baseline, err = ParseFileDiskBaseline(o.fields["baseline"])
		o.accept("baseline", err)
	case "git.decorations", "files.watch", "files.unwatch", "git.watch", "git.unwatch":
	default:
		o.fail("method", "Unsupported file operation")
	}
	if p.Name != "" && (p.Name == "." || p.Name == ".." || strings.ContainsAny(p.Name, "/\\\x00")) {
		o.fail("name", "File name must be one direct path segment.")
	}
	return p, o.err
}

// FilePreviewResource grants only bounded reads for one owner and file version.
type FilePreviewResource struct {
	ResourceID string `json:"resourceId"`
	Version    string `json:"version"`
	MimeType   string `json:"mimeType"`
	Size       int64  `json:"size"`
}

// ExternalChatFileRequest binds a desktop-confirmed local preview to a Worktree and file tab.
type ExternalChatFileRequest struct {
	WorktreeID string `json:"worktreeId"`
	Path       string `json:"path"`
	Ticket     string `json:"ticket,omitempty"`
	FileTabID  string `json:"fileTabId,omitempty"`
}

// ExternalChatFileCandidate says what a path outside the Worktree leads to. Only a file
// that is about to be opened gets a ticket.
type ExternalChatFileCandidate struct {
	Path string `json:"path"`
	// Kind is "file", "directory", or "reveal" for a folder that the system would launch.
	Kind   string `json:"kind"`
	Ticket string `json:"ticket,omitempty"`
}
