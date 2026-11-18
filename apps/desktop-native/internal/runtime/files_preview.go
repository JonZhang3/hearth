package runtime

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type filePreview struct {
	mu                                             sync.Mutex
	owner, workspace, relative, version, canonical string
	file                                           *os.File
	info                                           os.FileInfo
	closed                                         bool
}

// OpenPreview retains a bounded, owner-scoped descriptor; a UI path is never
// converted into a local shell read permission, including for downloads.
func (f *FileService) OpenPreview(id, relative, owner string, download bool) (*c.FilePreviewResource, error) {
	if owner == "" || relative == "" || !safeFileRelative(relative) {
		return nil, errors.New("Invalid preview target")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	handle, err := root.OpenFile(relative, fileReadFlags(), 0)
	if err != nil {
		return nil, err
	}
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 50*1024*1024 {
		_ = handle.Close()
		return nil, errors.New("Preview file is unavailable or too large")
	}
	mimeType := mime.TypeByExtension(path.Ext(relative))
	if download {
		mimeType = "application/octet-stream"
	}
	if mimeType == "" {
		_ = handle.Close()
		return nil, errors.New("This file does not support a binary preview")
	}
	target, err := f.Target(id, relative, "open")
	if err != nil {
		_ = handle.Close()
		return nil, err
	}
	preview := &filePreview{canonical: target.AbsolutePath, owner: owner, workspace: id, relative: relative, version: uuid.NewString(), file: handle, info: info}
	if err = f.validPreview(preview); err != nil {
		_ = handle.Close()
		return nil, err
	}
	f.previewMu.Lock()
	defer f.previewMu.Unlock()
	if f.previewsClosed || len(f.previews) >= 128 {
		_ = handle.Close()
		return nil, errors.New("Preview resource limit reached")
	}
	resource := uuid.NewString()
	f.previews[resource] = preview
	if f.resources != nil {
		f.resources.RegisterFile(id, resource, func(context.Context) error { f.ClosePreview(owner, resource); return nil })
	}
	return &c.FilePreviewResource{ResourceID: resource, Version: preview.version, Size: info.Size(), MimeType: mimeType}, nil
}
func samePreviewVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && fileChangeTime(a) == fileChangeTime(b)
}
func (f *FileService) validPreview(p *filePreview) error {
	if p.closed {
		return errors.New("Preview resource is unavailable")
	}
	opened, err := p.file.Stat()
	if err != nil {
		return err
	}
	root, err := f.root(p.workspace)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	target, err := f.Target(p.workspace, p.relative, "open")
	if err != nil {
		return err
	}
	if target.AbsolutePath != p.canonical {
		return errors.New("Preview file changed")
	}
	current, err := root.Stat(p.relative)
	if err != nil {
		return err
	}
	if !samePreviewVersion(p.info, opened) || !samePreviewVersion(opened, current) {
		return errors.New("Preview file changed")
	}
	return nil
}
func (f *FileService) ReadPreview(ctx context.Context, owner, resource, version string, offset int64, length int) ([]byte, error) {
	f.previewMu.Lock()
	p := f.previews[resource]
	if p == nil || p.owner != owner || p.version != version {
		f.previewMu.Unlock()
		return nil, errors.New("Preview resource is unavailable")
	}
	if offset < 0 || length <= 0 || length > 1024*1024 || offset > p.info.Size()-int64(length) {
		f.previewMu.Unlock()
		return nil, errors.New("Invalid preview range")
	}
	if f.previewReads[owner] >= 4 {
		f.previewMu.Unlock()
		return nil, errors.New("Too many concurrent preview reads")
	}
	f.previewReads[owner]++
	f.previewMu.Unlock()
	defer func() {
		f.previewMu.Lock()
		f.previewReads[owner]--
		if f.previewReads[owner] == 0 {
			delete(f.previewReads, owner)
		}
		f.previewMu.Unlock()
	}()
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	err := f.validPreview(p)
	bytes := make([]byte, length)
	if err == nil {
		var count int
		count, err = p.file.ReadAt(bytes, offset)
		if err == io.EOF || count != length {
			err = errors.New("Incomplete preview range")
		}
	}
	if err == nil {
		err = f.validPreview(p)
	}
	p.mu.Unlock()
	if err != nil {
		f.ClosePreview(owner, resource)
		return nil, err
	}
	return bytes, nil
}
func (f *FileService) ClosePreview(owner, resource string) {
	f.previewMu.Lock()
	p := f.previews[resource]
	if p == nil || p.owner != owner {
		f.previewMu.Unlock()
		return
	}
	delete(f.previews, resource)
	f.previewMu.Unlock()
	if f.resources != nil {
		f.resources.ReleaseFile(p.workspace, resource)
	}
	p.mu.Lock()
	p.closed = true
	_ = p.file.Close()
	p.mu.Unlock()
}
func (f *FileService) ClosePreviewOwner(owner string) {
	f.previewMu.Lock()
	ids := []string{}
	for id, p := range f.previews {
		if p.owner == owner {
			ids = append(ids, id)
		}
	}
	f.previewMu.Unlock()
	for _, id := range ids {
		f.ClosePreview(owner, id)
	}
}
func (f *FileService) Close() {
	f.closeWatches()
	f.previewMu.Lock()
	f.previewsClosed = true
	owners := map[string]bool{}
	for _, p := range f.previews {
		owners[p.owner] = true
	}
	f.previewMu.Unlock()
	for owner := range owners {
		f.ClosePreviewOwner(owner)
	}
}
