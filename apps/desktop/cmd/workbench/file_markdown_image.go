package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const markdownImageLimit = c.MarkdownImageByteLimit

var markdownImageHTTP = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("invalid image redirect")
		}
		return nil
	},
}

func (d *desktop) fileMarkdownImage(tab *c.FileTab, dest string) (n.ImageSource, error) {
	parsed, err := url.Parse(dest)
	if err != nil {
		return nil, err
	}
	switch parsed.Scheme {
	case "http", "https":
		resp, err := markdownImageHTTP.Get(dest)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("image request failed")
		}
		return decodeMarkdownImage(resp.Body)
	case "data":
		meta, encoded, ok := strings.Cut(strings.TrimPrefix(dest, "data:"), ",")
		if !ok || !strings.HasPrefix(meta, "image/") || !strings.HasSuffix(meta, ";base64") ||
			len(encoded) > base64.StdEncoding.EncodedLen(markdownImageLimit) {
			return nil, errors.New("invalid image data URL")
		}
		return decodeMarkdownImage(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
	case "":
		if tab.ExternalPath != nil || parsed.Host != "" {
			return nil, errors.New("invalid worktree image")
		}
	default:
		return nil, errors.New("unsupported image scheme")
	}
	target, err := markdownRelative(tab.RelativePath, dest)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, err := d.readMarkdownWorktreeImage(ctx, tab.WorktreeID, target)
	if err != nil {
		return nil, err
	}
	return n.DecodeImage(data)
}

func (d *desktop) readMarkdownWorktreeImage(ctx context.Context, worktree, target string) ([]byte, error) {
	return d.readWorktreePreview(ctx, worktree, target, "image/", markdownImageLimit)
}

func (d *desktop) readWorktreePreview(ctx context.Context, worktree, target, mimePrefix string, limit int64) ([]byte, error) {
	return d.readPreview(ctx, c.FileRequest{WorktreeID: worktree, RelativePath: target}, mimePrefix, limit)
}

// readPreview reads the Worktree's file, or the repository version that
// request.Object names.
func (d *desktop) readPreview(ctx context.Context, request c.FileRequest, mimePrefix string, limit int64) ([]byte, error) {
	owner := uuid.NewString()
	request.OwnerID = owner
	var resource c.FilePreviewResource
	err := d.client.Request(ctx, c.FilePreviewOpenMethod, request, &resource)
	if err != nil {
		return nil, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = d.client.Request(closeCtx, "files.preview.close", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID}, nil)
	}()
	if resource.Size <= 0 || resource.Size > limit || !strings.HasPrefix(resource.MimeType, mimePrefix) {
		return nil, errors.New("invalid preview resource")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data := make([]byte, int(resource.Size))
	for offset := int64(0); offset < resource.Size; {
		length := int(min(int64(1<<20), resource.Size-offset))
		var chunk []byte
		err = d.client.Request(ctx, "files.preview.read", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID,
			Version: resource.Version, Offset: offset, Length: length}, &chunk)
		if err != nil {
			return nil, err
		}
		if len(chunk) != length {
			return nil, io.ErrUnexpectedEOF
		}
		copy(data[int(offset):], chunk)
		offset += int64(length)
	}
	return data, nil
}

func decodeMarkdownImage(reader io.Reader) (n.ImageSource, error) {
	data, err := io.ReadAll(io.LimitReader(reader, markdownImageLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > markdownImageLimit {
		return nil, errors.New("image exceeds preview size limit")
	}
	return n.DecodeImage(data)
}
