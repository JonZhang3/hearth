package main

import (
	"bytes"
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

const markdownImageLimit = 12 << 20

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
			return nil, errors.New("invalid workspace image")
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
	owner := uuid.NewString()
	var resource c.FilePreviewResource
	err = d.client.Request(ctx, "files.preview.open", c.FileRequest{
		WorkspaceID: tab.WorkspaceID, RelativePath: target, OwnerID: owner,
	}, &resource)
	if err != nil {
		return nil, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = d.client.Request(closeCtx, "files.preview.close", c.FileRequest{OwnerID: owner, ResourceID: resource.ResourceID}, nil)
	}()
	if resource.Size <= 0 || resource.Size > markdownImageLimit || !strings.HasPrefix(resource.MimeType, "image/") {
		return nil, errors.New("invalid image resource")
	}
	var data bytes.Buffer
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
		data.Write(chunk)
		offset += int64(length)
	}
	return decodeMarkdownImage(&data)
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
