package runtime

import (
	"bufio"
	"context"

	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// FileService owns Worktree access. os.Root prevents traversal through paths or
// symlink replacements from escaping the authorized root during filesystem IO.
type FileService struct {
	watchMu        sync.Mutex
	watchContext   context.Context
	cancelWatches  context.CancelFunc
	watches        map[string]*fileWatchState
	fileEvents     *RuntimeEventBus
	previewMu      sync.Mutex
	previews       map[string]*filePreview
	previewReads   map[string]*previewReadSlots
	previewsClosed bool
	resources      *WorktreeResources
	storage        *SQLiteStorage
	queue          *KeyedOperationQueue
}

func NewFileService(storage *SQLiteStorage, resources *WorktreeResources) *FileService {
	ctx, cancel := context.WithCancel(context.Background())
	return &FileService{watchContext: ctx, cancelWatches: cancel, watches: map[string]*fileWatchState{}, resources: resources, storage: storage, queue: &KeyedOperationQueue{}, previews: map[string]*filePreview{}, previewReads: map[string]*previewReadSlots{}}
}

var fileDrivePrefix = regexp.MustCompile(`^[A-Za-z]:`)

func safeFileRelative(p string) bool {
	if len(utf16.Encode([]rune(p))) > 4096 || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || fileDrivePrefix.MatchString(p) {
		return false
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}
func normalizedFilePath(p string) string {
	p = path.Clean(strings.ReplaceAll(p, `\`, "/"))
	if p == "." {
		return ""
	}
	return p
}

func fileNameValid(s string) bool {
	return s != "" && s != "." && s != ".." && len(utf16.Encode([]rune(s))) <= 255 && !strings.ContainsAny(s, "/\\\x00")
}
func fileExcluded(s string) bool {
	return slices.Contains([]string{".git", ".cache", "__pycache__", ".DS_Store", "Thumbs.db", "desktop.ini"}, s) || strings.HasPrefix(s, "._") || strings.HasPrefix(s, ".hearth-write-")
}
func (f *FileService) root(id string) (*os.Root, error) {
	w, err := f.storage.GetWorktree(id)
	if err != nil {
		return nil, err
	}
	if w == nil {
		return nil, errors.New("Worktree no longer exists")
	}
	if w.Availability != "available" {
		return nil, errors.New("Worktree is unavailable")
	}
	b, err := f.storage.ResolveWorktreeBinding(id)
	if err != nil {
		return nil, err
	}
	if b.Host.Kind != "local" {
		return nil, errors.New("Remote file request must be routed to its owning host")
	}
	canonical, err := filepath.EvalSymlinks(w.Path)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(canonical)
}
func fileKind(info os.FileInfo) string {
	if info.Mode()&os.ModeSymlink != 0 {
		return "symlink"
	}
	if info.IsDir() {
		return "directory"
	}
	if info.Mode().IsRegular() {
		return "file"
	}
	return ""
}

// explorerEntryKind groups special nodes with files for display. Operations
// that require a regular file use fileKind to check the actual type.
func explorerEntryKind(mode os.FileMode) string {
	switch {
	case mode&os.ModeSymlink != 0:
		return "symlink"
	case mode.IsDir():
		return "directory"
	default:
		return "file"
	}
}
func rootName(p string) string {
	if p == "" {
		return "."
	}
	return filepath.FromSlash(p)
}
func (f *FileService) List(ctx context.Context, id, p string) ([]c.DirectoryEntry, error) {
	if !safeFileRelative(p) {
		return nil, errors.New("Invalid file path")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.OpenFile(rootName(p), fileReadFlags(), 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(100001)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > 100000 {
		return nil, errors.New("This folder is too large to list safely.")
	}
	result := []c.DirectoryEntry{}
	scopes, parentIgnored, cleanup, err := fileIgnoreContext(ctx, root, p)
	defer cleanup()
	if err != nil {
		return nil, err
	}
	retained := 0
	for _, e := range entries {
		if fileExcluded(e.Name()) {
			continue
		}
		retained += len(utf16.Encode([]rune(e.Name())))*6 + 96
		if retained > 12*1024*1024 {
			return nil, errors.New("This folder is too large to list safely.")
		}
		kind := explorerEntryKind(e.Type())
		rel := path.Join(p, e.Name())
		entryIgnored := parentIgnored
		if !entryIgnored {
			entryIgnored, err = fileIgnored(scopes, rel, kind == "directory")
			if err != nil {
				return nil, err
			}
		}
		result = append(result, c.DirectoryEntry{Name: e.Name(), RelativePath: rel, Kind: kind, Ignored: entryIgnored})
	}
	order := collate.New(language.Und, collate.IgnoreCase, collate.IgnoreDiacritics)
	// libuv's readdir provides lexical input order for collator-equivalent names.
	slices.SortFunc(result, func(a, b c.DirectoryEntry) int { return strings.Compare(a.Name, b.Name) })
	slices.SortStableFunc(result, func(a, b c.DirectoryEntry) int {
		if (a.Kind == "directory") != (b.Kind == "directory") {
			if a.Kind == "directory" {
				return -1
			}
			return 1
		}
		return compareFileNames(order, a.Name, b.Name)
	})
	return result, nil
}
func (f *FileService) Target(id, p, purpose string) (*c.NativeFileTarget, error) {
	if !safeFileRelative(p) {
		return nil, errors.New("Invalid file path")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(rootName(p))
	if err != nil {
		return nil, err
	}
	kind := fileKind(info)
	if kind == "" {
		return nil, errors.New("Only files and folders are supported")
	}
	if kind == "symlink" && purpose == "clipboard" {
		return nil, errors.New("Symbolic links cannot be copied")
	}
	// Native targets leave Root's descriptor API. Resolve and check containment
	// again; these targets never grant permission to arbitrary UI-provided paths.
	parent, err := filepath.EvalSymlinks(filepath.Join(root.Name(), filepath.FromSlash(path.Dir(p))))
	if err != nil {
		return nil, err
	}
	absolute := filepath.Join(parent, path.Base(p))
	if p == "" {
		absolute = root.Name()
	}
	if purpose == "open" || purpose == "system" || kind != "symlink" {
		absolute, err = filepath.EvalSymlinks(absolute)
		if err != nil {
			return nil, err
		}
		info, err = os.Stat(absolute)
		if err != nil {
			return nil, err
		}
		kind = fileKind(info)
		if kind == "" {
			return nil, errors.New("Only files and folders are supported")
		}
	}
	rel, err := filepath.Rel(root.Name(), absolute)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("File target escapes its Worktree")
	}
	if purpose == "system" && (systemTargetNeedsReveal(p, info) || systemTargetNeedsReveal(absolute, info)) {
		kind = "reveal"
	}
	if rel == "." {
		rel = ""
	}
	return &c.NativeFileTarget{AbsolutePath: absolute, RelativePath: filepath.ToSlash(rel), Kind: kind}, nil
}
func (f *FileService) Create(id, parent, name, kind string) (*c.FileMutationResult, error) {
	if !safeFileRelative(parent) || !fileNameValid(name) || kind != "file" && kind != "directory" {
		return nil, errors.New("Invalid file creation")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	rel := path.Join(parent, name)
	if kind == "directory" {
		err = root.Mkdir(rel, 0755)
	} else {
		var file *os.File
		file, err = root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err == nil {
			err = file.Close()
		}
	}
	if err != nil {
		return nil, err
	}
	return &c.FileMutationResult{RelativePath: rel, Kind: kind}, nil
}
func (f *FileService) Rename(ctx context.Context, id, p, name string) (*c.FileMutationResult, error) {
	if p == "" || !safeFileRelative(p) || !fileNameValid(name) {
		return nil, errors.New("Invalid rename")
	}
	var result *c.FileMutationResult
	_, err := f.queue.Run(id+":"+path.Dir(p), func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, err := f.root(id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		info, err := root.Lstat(p)
		if err != nil {
			return nil, err
		}
		kind := fileKind(info)
		if kind == "symlink" {
			return nil, errors.New("Symbolic links cannot be renamed")
		}
		next := path.Join(path.Dir(p), name)
		if next != p {
			if err = renameFileExclusive(root, p, next); err != nil {
				return nil, err
			}
		}
		result = &c.FileMutationResult{RelativePath: next, PreviousRelativePath: p, Kind: kind}
		return nil, nil
	})
	return result, err
}

// Delete removes an entry for good. A computer reached over SSH has no Trash
// the desktop can offer; on this computer entries go to the system Trash. A
// symbolic link is removed itself, never what it points at.
func (f *FileService) Delete(ctx context.Context, id, p string) (*c.FileMutationResult, error) {
	if path.Clean("/"+p) == "/" || !safeFileRelative(p) {
		return nil, errors.New("Invalid file path")
	}
	var result *c.FileMutationResult
	_, err := f.queue.Run(id+":"+path.Dir(p), func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, err := f.root(id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		info, err := root.Lstat(p)
		if err != nil {
			return nil, err
		}
		kind := fileKind(info)
		if kind == "" {
			return nil, errors.New("Only files and folders are supported")
		}
		if err := root.RemoveAll(p); err != nil {
			return nil, err
		}
		result = &c.FileMutationResult{RelativePath: p, Kind: kind}
		return nil, nil
	})
	return result, err
}
func (f *FileService) Copy(ctx context.Context, id, source, destination string) (*c.FileMutationResult, error) {
	if source == "" || !safeFileRelative(source) || !safeFileRelative(destination) {
		return nil, errors.New("Invalid copy path")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(source)
	if err != nil {
		return nil, err
	}
	kind := fileKind(info)
	if kind == "symlink" {
		return nil, errors.New("Symbolic links cannot be copied")
	}
	sourceTarget, err := f.Target(id, source, "clipboard")
	if err != nil {
		return nil, err
	}
	destinationTarget, err := f.Target(id, destination, "open")
	if err != nil {
		return nil, err
	}
	if destinationTarget.Kind != "directory" {
		return nil, errors.New("Paste destination must be a directory")
	}
	relative, err := filepath.Rel(sourceTarget.AbsolutePath, destinationTarget.AbsolutePath)
	if kind == "directory" && err == nil && (relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)) {
		return nil, errors.New("Cannot copy a folder into itself")
	}

	if kind == "directory" && (destination == source || strings.HasPrefix(destination, source+"/")) {
		return nil, errors.New("Cannot copy a folder into itself")
	}
	for number := 0; number < 10000; number++ {
		name := path.Base(source)
		if number > 0 {
			ext := path.Ext(name)
			suffix := " copy"
			if number > 1 {
				suffix = fmt.Sprintf(" copy %d", number)
			}
			name = strings.TrimSuffix(name, ext) + suffix + ext
		}
		target := path.Join(destination, name)
		err = f.copyTree(ctx, root, source, target)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &c.FileMutationResult{RelativePath: target, Kind: kind}, nil
	}
	return nil, errors.New("Too many copy conflicts")
}
func (f *FileService) copyTree(ctx context.Context, root *os.Root, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := root.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		value, err := root.Readlink(source)
		if err != nil {
			return err
		}
		return root.Symlink(value, target)
	}
	if info.IsDir() {
		if err = root.Mkdir(target, info.Mode().Perm()); err != nil {
			return err
		}
		complete := false
		defer func() {
			if !complete {
				_ = root.RemoveAll(target)
			}
		}()
		dir, err := root.OpenFile(source, fileReadFlags(), 0)
		if err != nil {
			return err
		}
		entries, err := dir.ReadDir(-1)
		_ = dir.Close()
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err = f.copyTree(ctx, root, path.Join(source, e.Name()), path.Join(target, e.Name())); err != nil {
				return err
			}
		}
		complete = true
		return nil
	}
	if !info.Mode().IsRegular() {
		return errors.New("Unsupported file type")
	}
	in, err := root.OpenFile(source, fileReadFlags(), 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closed := out.Close()
	if err == nil {
		err = closed
	}
	if err != nil {
		_ = root.Remove(target)
	}
	return err
}
func (f *FileService) Decorations(ctx context.Context, id string) (*c.GitDecorationResult, error) {
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	result := &c.GitDecorationResult{Entries: []c.ExplorerGitDecoration{}}
	cmd := exec.CommandContext(ctx, "git", "-C", root.Name(), "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Only 1001 entries are needed to distinguish a complete result from a
	// truncated one. Never retain arbitrary status output from a large repo.
	reader := bufio.NewReaderSize(stdout, 64*1024)
	codes := map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'R': "renamed", 'C': "copied", 'T': "type-changed", 'U': "unmerged", '?': "added"}
	var readErr error
	for len(result.Entries) <= 1000 {
		raw, err := reader.ReadSlice(0)
		if err != nil {
			if err != io.EOF {
				readErr = err
			}
			break
		}
		line := string(raw[:len(raw)-1])
		if len(line) < 4 {
			continue
		}
		previous := ""
		if strings.ContainsAny(line[:2], "RC") {
			raw, err := reader.ReadSlice(0)
			if err != nil {
				readErr = err
				break
			}
			previous = string(raw[:len(raw)-1])
		}
		if strings.ContainsRune(line[:2], 'U') || line[:2] == "AA" || line[:2] == "DD" {
			result.Entries = append(result.Entries, c.ExplorerGitDecoration{Path: line[3:], Status: "unmerged", Area: "conflict"})
		} else {
			for area, code := range []byte{line[0], line[1]} {
				if code == ' ' {
					continue
				}
				a := "staged"
				if area == 1 {
					a = "unstaged"
				}
				if code == '?' {
					a = "untracked"
				}
				status := codes[code]
				if status == "" {
					status = "unknown"
				}
				result.Entries = append(result.Entries, c.ExplorerGitDecoration{Path: line[3:], PreviousPath: previous, Status: status, Area: a})
				if code == '?' || len(result.Entries) > 1000 {
					break
				}
			}
		}
		if len(result.Entries) > 1000 {
			result.DidHitLimit = true
			result.Entries = result.Entries[:1000]
			break
		}
	}
	if result.DidHitLimit || readErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if waitErr != nil && !result.DidHitLimit {
		// A plain local folder is a valid Worktree without Git decoration.
		probe := exec.CommandContext(ctx, "git", "-C", root.Name(), "rev-parse", "--is-inside-work-tree")
		if probe.Run() != nil {
			return result, nil
		}
		return nil, waitErr
	}
	return result, nil
}

// Handle validates paths independently of UI and routes only file-owned methods.
func (f *FileService) Handle(ctx context.Context, r c.Request) (result any, failure error) {
	defer func() {
		if errors.Is(failure, os.ErrPermission) {
			failure = &c.RuntimeError{Code: "EACCES", Message: "File access denied."}
		}
		if errors.Is(failure, os.ErrExist) {
			failure = &c.RuntimeError{Code: "FILE_ENTRY_EXISTS", Message: "An entry with this name already exists."}
		}
	}()
	parsed, err := c.ParseFileRequest(r.Method, r.Params)
	if err != nil {
		return nil, err
	}
	p := *parsed
	p.RelativePath = normalizedFilePath(p.RelativePath)
	p.ParentRelativePath = normalizedFilePath(p.ParentRelativePath)
	p.SourceRelativePath = normalizedFilePath(p.SourceRelativePath)
	p.DestinationDirectoryRelativePath = normalizedFilePath(p.DestinationDirectoryRelativePath)
	if p.WorktreeID == "" && !strings.HasPrefix(r.Method, "files.preview.") {
		return nil, errors.New("Worktree is required")
	}
	switch r.Method {
	case c.FileRunNotebookCell:
		return f.runNotebookCell(ctx, p)
	case "files.watch":
		return nil, f.Watch(ctx, p.WorktreeID, false)
	case "git.watch":
		return nil, f.Watch(ctx, p.WorktreeID, true)
	case "files.unwatch":
		f.Unwatch(p.WorktreeID, false)
		return nil, nil
	case "git.unwatch":
		f.Unwatch(p.WorktreeID, true)
		return nil, nil
	case c.FilePreviewOpenMethod:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if p.Object != "" {
			return f.openObjectPreview(ctx, p.WorktreeID, p.RelativePath, p.OwnerID, p.Object)
		}
		return f.OpenPreview(p.WorktreeID, p.RelativePath, p.OwnerID, p.Download)
	case "files.preview.read":
		return f.ReadPreview(ctx, p.OwnerID, p.ResourceID, p.Version, p.Offset, p.Length)
	case "files.preview.close":
		f.ClosePreview(p.OwnerID, p.ResourceID)
		return nil, nil
	case "files.preview.closeOwner":
		f.ClosePreviewOwner(p.OwnerID)
		return nil, nil
	case "files.read":
		result, err := f.read(p.WorktreeID, p.RelativePath, p.RecoverText)
		if errors.Is(err, os.ErrNotExist) {
			return nil, &c.RuntimeError{Code: "FILE_NOT_FOUND", Message: err.Error()}
		}
		return result, err
	case "files.writeTextConditional":
		return f.WriteConditional(ctx, p.WorktreeID, p.RelativePath, p.Content, p.Baseline)
	case "files.searchChatPaths":
		root, err := f.root(p.WorktreeID)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		return searchChatPaths(ctx, root.Name(), p.Query)
	case "files.search":
		return f.Search(ctx, p.WorktreeID, p.Query, p.Limit)
	case "files.listDirectory":
		return f.List(ctx, p.WorktreeID, p.RelativePath)
	case "files.createEntry":
		return f.Create(p.WorktreeID, p.ParentRelativePath, p.Name, p.Kind)
	case "files.renameEntry":
		return f.Rename(ctx, p.WorktreeID, p.RelativePath, p.Name)
	case "files.deleteEntry":
		return f.Delete(ctx, p.WorktreeID, p.RelativePath)
	case "files.copyEntry":
		return f.Copy(ctx, p.WorktreeID, p.SourceRelativePath, p.DestinationDirectoryRelativePath)
	case "files.resolveNativeTarget":
		return f.Target(p.WorktreeID, p.RelativePath, p.Purpose)
	case "git.decorations":
		return f.Decorations(ctx, p.WorktreeID)
	}
	return nil, errors.New("Unsupported file operation")
}

// compareFileNames preserves numeric runs without converting to machine-sized
// integers. x/text's Numeric collation places an all-zero run after positive
// numbers, unlike the source Intl numeric ordering, so digit runs are explicit.
func compareFileNames(order *collate.Collator, a, b string) int {
	for {
		ai, bi := strings.IndexFunc(a, unicode.IsDigit), strings.IndexFunc(b, unicode.IsDigit)
		if ai < 0 || bi < 0 || order.CompareString(a[:ai], b[:bi]) != 0 {
			return order.CompareString(a, b)
		}
		an, ar := fileNumberRun(a[ai:])
		bn, br := fileNumberRun(b[bi:])
		an, bn = strings.TrimLeft(an, "0"), strings.TrimLeft(bn, "0")
		if len(an) < len(bn) {
			return -1
		}
		if len(an) > len(bn) {
			return 1
		}
		if result := strings.Compare(an, bn); result != 0 {
			return result
		}
		a, b = ar, br
	}
}
func fileNumberRun(s string) (string, string) {
	digits := []byte{}
	offset := 0
	for offset < len(s) {
		r, size := utf8.DecodeRuneInString(s[offset:])
		if !unicode.IsDigit(r) {
			break
		}
		digit := 0
		if r <= 0xffff {
			for _, v := range unicode.Digit.R16 {
				if uint16(r) >= v.Lo && uint16(r) <= v.Hi && (uint16(r)-v.Lo)%v.Stride == 0 {
					digit = int((uint16(r)-v.Lo)/v.Stride) % 10
					break
				}
			}
		} else {
			for _, v := range unicode.Digit.R32 {
				if uint32(r) >= v.Lo && uint32(r) <= v.Hi && (uint32(r)-v.Lo)%v.Stride == 0 {
					digit = int((uint32(r)-v.Lo)/v.Stride) % 10
					break
				}
			}
		}
		digits = append(digits, byte('0'+digit))
		offset += size
	}
	return string(digits), s[offset:]
}
