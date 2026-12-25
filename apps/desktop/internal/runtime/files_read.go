package runtime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"mime"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// videoTypes are the files the desktop offers to play. The system's own table
// differs by machine, and names TypeScript's .ts as a video.
var videoTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
}

// mediaTypes are the other formats that a Diff shows rather than reads as text.
// The system's table may not know them, or names other text files as media.
var mediaTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".svg": "image/svg+xml", ".pdf": "application/pdf",
	".apng": "image/apng", ".bmp": "image/bmp", ".ico": "image/x-icon", ".tif": "image/tiff", ".tiff": "image/tiff",
	".heic": "image/heic", ".heif": "image/heif", ".jfif": "image/jpeg",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".flac": "audio/flac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".m4a": "audio/mp4", ".aac": "audio/aac", ".opus": "audio/ogg", ".aif": "audio/aiff", ".aiff": "audio/aiff",
}

// mediaMimeType is the type of a file that the desktop can show, or "".
func mediaMimeType(p string) string {
	extension := strings.ToLower(path.Ext(p))
	return cmp.Or(videoTypes[extension], mediaTypes[extension])
}

func fileMimeType(p string) string {
	return cmp.Or(mediaMimeType(p), mime.TypeByExtension(strings.ToLower(path.Ext(p))))
}

func fileMtime(info os.FileInfo) float64 { return float64(info.ModTime().UnixNano()) / 1e6 }

func fileResult(p string, info os.FileInfo, raw []byte, recoverText bool) c.FileReadResult {
	sum := sha256.Sum256(raw)
	mimeType := fileMimeType(p)
	kind := "text"
	binary := bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw)
	if (strings.HasPrefix(mimeType, "image/") || mimeType == "application/pdf") && (!recoverText || binary) {
		kind = "binary-preview"
	} else if binary && videoTypes[strings.ToLower(path.Ext(p))] != "" {
		kind = "binary-preview"
	} else if binary {
		kind = "unsupported-binary"
	}
	result := c.FileReadResult{Kind: kind, RelativePath: p, Size: info.Size(), Mtime: fileMtime(info), ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), ETag: hex.EncodeToString(sum[:]), MimeType: mimeType}
	if kind == "text" {
		result.Content = string(raw)
	}
	return result
}
func (f *FileService) Read(id, p string) (*c.FileReadResult, error) {
	return f.read(id, p, false)
}

// A restored text draft needs the actual disk text for conflict comparison even if the extension now has a viewer.
func (f *FileService) read(id, p string, recoverText bool) (*c.FileReadResult, error) {
	if p == "" || !safeFileRelative(p) {
		return nil, errors.New("Invalid file path")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.OpenFile(p, fileReadFlags(), 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return readFileContent(file, p, recoverText)
}

func readFileContent(file *os.File, p string, recoverText bool) (*c.FileReadResult, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() && videoTypes[strings.ToLower(path.Ext(p))] != "" {
		// The player reads a video itself, so only its kind is needed here.
		head := make([]byte, min(info.Size(), 8<<10))
		if _, err := file.ReadAt(head, 0); err != nil {
			return nil, err
		}
		if bytes.IndexByte(head, 0) >= 0 {
			result := fileResult(p, info, fmt.Appendf(head, "\x00%d %d", info.Size(), info.ModTime().UnixNano()), recoverText)
			return &result, nil
		}
	}
	if !info.Mode().IsRegular() || info.Size() > 50*1024*1024 {
		return nil, errors.New("File is too large or is not a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 50*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 50*1024*1024 {
		return nil, errors.New("File is too large")
	}
	result := fileResult(p, info, raw, recoverText)
	return &result, nil
}

// savedContent reports whether the file already holds the text to save. An
// earlier save whose reply was lost with the connection leaves it so, and there
// is nothing to overwrite or to ask about.
func savedContent(current *c.FileReadResult, content string) bool {
	sum := sha256.Sum256([]byte(content))
	return current.Size == int64(len(content)) && current.ETag == hex.EncodeToString(sum[:])
}

// WriteConditional never replaces external edits after a draft's baseline changed.
func (f *FileService) WriteConditional(ctx context.Context, id, p, content string, baseline *c.FileDiskBaseline) (any, error) {
	return f.queue.Run(id+":"+p, func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if p == "" || !safeFileRelative(p) || baseline == nil {
			return nil, errors.New("Invalid conditional write")
		}
		if len(content) > 50*1024*1024 {
			return nil, errors.New("File is too large")
		}
		root, err := f.root(id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		info, err := root.Lstat(p)
		missing := errors.Is(err, os.ErrNotExist)
		if err != nil && !missing {
			return nil, err
		}
		conflictMissing := func() (any, error) {
			return map[string]any{"status": "conflict", "baseline": c.FileDiskBaseline{Kind: "missing"}}, nil
		}
		if !missing && !info.Mode().IsRegular() {
			return conflictMissing()
		}
		if baseline.Kind == "missing" {
			if !missing {
				current, err := f.Read(id, p)
				if err != nil {
					return nil, err
				}
				if savedContent(current, content) {
					return map[string]any{"status": "saved", "result": current}, nil
				}
				return map[string]any{"status": "conflict", "baseline": c.FileDiskBaseline{Kind: "existing", ETag: current.ETag, Mtime: &current.Mtime, Size: &current.Size}}, nil
			}
		} else {
			if missing {
				return conflictMissing()
			}
			current, err := f.Read(id, p)
			if err != nil {
				return nil, err
			}
			if baseline.ETag != current.ETag && savedContent(current, content) {
				return map[string]any{"status": "saved", "result": current}, nil
			}
			if baseline.ETag != current.ETag {
				return map[string]any{"status": "conflict", "baseline": c.FileDiskBaseline{Kind: "existing", ETag: current.ETag, Mtime: &current.Mtime, Size: &current.Size}}, nil
			}
		}
		temporary := path.Join(path.Dir(p), ".hearth-write-"+uuid.NewString()+".tmp")
		out, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Remove(temporary) }()
		_, err = io.WriteString(out, content)
		if err == nil {
			err = out.Sync()
		}
		closed := out.Close()
		if err == nil {
			err = closed
		}
		if err != nil {
			return nil, err
		}
		if info != nil {
			if err = root.Chmod(temporary, info.Mode().Perm()); err != nil {
				return nil, err
			}
		}
		if baseline.Kind == "missing" {
			err = renameFileExclusive(root, temporary, p)
			if errors.Is(err, os.ErrExist) {
				return map[string]any{"status": "conflict", "baseline": c.FileDiskBaseline{Kind: "missing"}}, nil
			}
		} else {
			// A symbolic-link replacement is never a write target, even when it
			// points at another file inside the authorized Worktree.
			latest, statErr := root.Lstat(p)
			if errors.Is(statErr, os.ErrNotExist) || statErr == nil && !latest.Mode().IsRegular() {
				return conflictMissing()
			}
			if statErr != nil {
				return nil, statErr
			}
			err = root.Rename(temporary, p)
		}
		if err != nil {
			return nil, err
		}
		saved, err := f.Read(id, p)
		return map[string]any{"status": "saved", "result": saved}, err
	})
}
