package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// objectPreviewLimit bounds a repository version, which is held in memory.
const objectPreviewLimit = 50 * 1024 * 1024

type filePreview struct {
	mu                                            sync.Mutex
	owner, worktree, relative, version, canonical string
	file                                          *os.File
	info                                          os.FileInfo
	// content is a repository version, which never changes, held in place of a file.
	content []byte
	closed  bool
}

// OpenPreview retains an owner-scoped descriptor, read a range at a time, so the
// reader sets its own size limit. A UI path is never converted into a local
// shell read permission, including for downloads.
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
	if err != nil || !info.Mode().IsRegular() {
		_ = handle.Close()
		return nil, errors.New("Preview file is unavailable")
	}
	mimeType := fileMimeType(relative)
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
	preview := &filePreview{canonical: target.AbsolutePath, owner: owner, worktree: id, relative: relative, version: uuid.NewString(), file: handle, info: info}
	if err = f.validPreview(preview); err != nil {
		_ = handle.Close()
		return nil, err
	}
	result, err := f.retainPreview(preview, mimeType)
	if err != nil {
		_ = handle.Close()
	}
	return result, err
}

func (f *FileService) retainPreview(preview *filePreview, mimeType string) (*c.FilePreviewResource, error) {
	f.previewMu.Lock()
	defer f.previewMu.Unlock()
	if f.previewsClosed || len(f.previews) >= 128 {
		return nil, errors.New("Preview resource limit reached")
	}
	resource, owner := uuid.NewString(), preview.owner
	f.previews[resource] = preview
	if f.resources != nil {
		f.resources.RegisterFile(preview.worktree, resource, func(context.Context) error { f.ClosePreview(owner, resource); return nil })
	}
	return &c.FilePreviewResource{ResourceID: resource, Version: preview.version, Size: preview.size(), MimeType: mimeType}, nil
}

// openObjectPreview previews one exact version from the Worktree's repository.
func (f *FileService) openObjectPreview(ctx context.Context, id, relative, owner, object string) (*c.FilePreviewResource, error) {
	mimeType := fileMimeType(relative)
	if owner == "" || relative == "" || !safeFileRelative(relative) || mimeType == "" {
		return nil, errors.New("Invalid preview target")
	}
	root, err := f.root(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	content, err := sourceObjectContent(ctx, root.Name(), object, objectPreviewLimit)
	if err != nil {
		return nil, err
	}
	return f.retainPreview(&filePreview{owner: owner, worktree: id, relative: relative, version: uuid.NewString(), content: content}, mimeType)
}

func (p *filePreview) size() int64 {
	if p.file == nil {
		return int64(len(p.content))
	}
	return p.info.Size()
}

func (p *filePreview) readAt(data []byte, offset int64) (int, error) {
	if p.file == nil {
		return bytes.NewReader(p.content).ReadAt(data, offset)
	}
	return p.file.ReadAt(data, offset)
}

func samePreviewVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && fileChangeTime(a) == fileChangeTime(b)
}
func (f *FileService) validPreview(p *filePreview) error {
	if p.closed {
		return errors.New("Preview resource is unavailable")
	}
	root, err := f.root(p.worktree)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if p.file == nil {
		return nil
	}
	opened, err := p.file.Stat()
	if err != nil {
		return err
	}
	target, err := f.Target(p.worktree, p.relative, "open")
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

// previewReadLimit is how many ranges one owner reads at a time.
const previewReadLimit = 4

// previewReadSlots makes further reads of an owner wait rather than fail: a
// player that seeks cancels reads, which can still run here as it asks for
// the new position.
type previewReadSlots struct {
	slots chan struct{}
	users int // reads that run or wait
}

func (f *FileService) ReadPreview(ctx context.Context, owner, resource, version string, offset int64, length int) ([]byte, error) {
	f.previewMu.Lock()
	p := f.previews[resource]
	if p == nil || p.owner != owner || p.version != version {
		f.previewMu.Unlock()
		return nil, errors.New("Preview resource is unavailable")
	}
	if offset < 0 || length <= 0 || length > 1024*1024 || offset > p.size()-int64(length) {
		f.previewMu.Unlock()
		return nil, errors.New("Invalid preview range")
	}
	reads := f.previewReads[owner]
	if reads == nil {
		reads = &previewReadSlots{slots: make(chan struct{}, previewReadLimit)}
		f.previewReads[owner] = reads
	}
	reads.users++
	f.previewMu.Unlock()
	defer func() {
		f.previewMu.Lock()
		reads.users--
		if reads.users == 0 {
			delete(f.previewReads, owner)
		}
		f.previewMu.Unlock()
	}()
	select {
	case reads.slots <- struct{}{}:
		defer func() { <-reads.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	err := f.validPreview(p)
	data := make([]byte, length)
	if err == nil {
		var count int
		count, err = p.readAt(data, offset)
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
	return data, nil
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
		f.resources.ReleaseFile(p.worktree, resource)
	}
	p.mu.Lock()
	p.closed = true
	if p.file != nil {
		_ = p.file.Close()
	}
	p.content = nil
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
