package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

func fileResult(p string, info os.FileInfo, raw []byte) c.FileReadResult {
	sum := sha256.Sum256(raw)
	mimeType := mime.TypeByExtension(path.Ext(p))
	kind := "text"
	if bytes.Contains(raw, []byte{0}) || !utf8.Valid(raw) {
		kind = "unsupported-binary"
		if strings.HasPrefix(mimeType, "image/") || mimeType == "application/pdf" {
			kind = "binary-preview"
		}
	}
	result := c.FileReadResult{Kind: kind, RelativePath: p, Size: info.Size(), Mtime: float64(info.ModTime().UnixNano()) / 1e6, ModifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano), ETag: hex.EncodeToString(sum[:]), MimeType: mimeType}
	if kind == "text" {
		result.Content = string(raw)
	}
	return result
}
func (f *FileService) Read(id, p string) (*c.FileReadResult, error) {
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
	return readFileContent(file, p)
}

func readFileContent(file *os.File, p string) (*c.FileReadResult, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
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
	result := fileResult(p, info, raw)
	return &result, nil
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
			// points at another file inside the authorized Workspace.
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
