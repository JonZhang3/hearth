package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

const (
	chatMarkdownImagePixels = 16 << 20
	chatMarkdownImageSide   = 2048
	chatMarkdownSVGBytes    = 256 << 10
)

// loadChatMarkdownImage runs on a media worker.
func (d *desktop) loadChatMarkdownImage(ctx context.Context, worktreeID, dest string, local bool, maxSide int) (n.ImageSource, error) {
	data, err := d.readChatMarkdownImage(ctx, worktreeID, dest, local)
	if err != nil {
		return nil, err
	}
	source, err := decodeChatMarkdownImage(data, maxSide)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return source, err
}

// readChatMarkdownImage reads an image chatMarkdownImageTarget resolved.
// Worktree paths use the same descriptor ownership and host routing as file
// previews.
func (d *desktop) readChatMarkdownImage(ctx context.Context, worktreeID, dest string, local bool) ([]byte, error) {
	if local {
		return readLocalMarkdownImage(dest)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if len(dest) > 4096 {
		return nil, errors.New("Markdown image destination is too long")
	}
	target, err := url.Parse(dest)
	if err != nil || target.User != nil {
		return nil, errors.New("Invalid Markdown image destination")
	}
	var data []byte
	switch target.Scheme {
	case "http", "https":
		if target.Hostname() == "" {
			return nil, errors.New("Markdown image has no website host")
		}
		data, err = d.readPublicMarkdownImage(ctx, dest)
	case "":
		var relative string
		relative, err = chatMarkdownWorktreeImagePath(worktreeID, target)
		if err == nil {
			data, err = d.readMarkdownWorktreeImage(ctx, worktreeID, relative)
		}
	default:
		return nil, errors.New("Unsupported Markdown image scheme")
	}
	if err != nil {
		return nil, err
	}
	return data, ctx.Err()
}

// chatMarkdownImageTarget turns an absolute image path into one relative to the
// Worktree, or reports a file elsewhere on this computer. A remote Worktree's
// Chat never reads this computer's files.
func chatMarkdownImageTarget(href string, state *chatMarkdownState) (source string, local bool) {
	if !filepath.IsAbs(href) && !strings.HasPrefix(href, "/") && !strings.HasPrefix(strings.ToLower(href), "file:") {
		return href, false
	}
	target, ok := resolveChatPath(href, state.worktreePath, true)
	switch {
	case ok && target.inside:
		return (&url.URL{Path: target.relative}).String(), false
	case ok && state.localImages && !networkOrDevicePath(target.full):
		return target.full, true
	}
	return href, false
}

// networkOrDevicePath reports a Windows path to a share or a device. A reply's
// images load without a click, and just looking such a path up can sign in to
// a host the reply chose.
func networkOrDevicePath(path string) bool {
	path = strings.ReplaceAll(path, "/", `\`)
	return strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, `\??\`)
}

func readLocalMarkdownImage(path string) ([]byte, error) {
	if networkOrDevicePath(path) {
		return nil, errors.New("Markdown image is on a network share or device")
	}
	// Check first: opening a pipe would block the worker.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > c.MarkdownImageByteLimit {
		return nil, errors.New("Markdown image is not a readable image file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, c.MarkdownImageByteLimit+1))
}

func (d *desktop) readPublicMarkdownImage(ctx context.Context, dest string) ([]byte, error) {
	var resource c.MarkdownImageResource
	// The Runtime cancels HTTP setup when ctx ends. Retain the open reply
	// until it settles so any concurrently acquired body still gets closed.
	if err := d.client.RequestWrite(ctx, c.MarkdownImageOpenMethod, c.MarkdownImageRequest{URL: dest}, &resource); err != nil {
		return nil, err
	}
	target := c.MarkdownImageRequest{ResourceID: resource.ResourceID}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = d.client.Request(closeCtx, c.MarkdownImageCloseMethod, target, nil)
	}()
	if resource.Size < -1 || resource.Size > c.MarkdownImageByteLimit {
		return nil, errors.New("Invalid Markdown image size")
	}
	data := make([]byte, 0, max(0, int(resource.Size)))
	for {
		var chunk c.MarkdownImageChunk
		if err := d.client.Request(ctx, c.MarkdownImageReadMethod, target, &chunk); err != nil {
			return nil, err
		}
		if len(chunk.Data) > c.MarkdownImageChunkLimit || len(data)+len(chunk.Data) > c.MarkdownImageByteLimit {
			return nil, errors.New("Markdown image exceeds the byte limit")
		}
		data = append(data, chunk.Data...)
		if chunk.EOF {
			if resource.Size >= 0 && int64(len(data)) != resource.Size {
				return nil, io.ErrUnexpectedEOF
			}
			return data, nil
		}
		if len(chunk.Data) == 0 {
			return nil, io.ErrUnexpectedEOF
		}
	}
}

func chatMarkdownWorktreeImagePath(worktree string, target *url.URL) (string, error) {
	if worktree == "" || target.Host != "" || strings.HasPrefix(target.Path, "/") {
		return "", errors.New("Markdown image must use a Worktree-relative path")
	}
	return markdownRelative("", target.String())
}

func decodeChatMarkdownImage(data []byte, maxSide int) (n.ImageSource, error) {
	if len(data) == 0 || len(data) > c.MarkdownImageByteLimit {
		return nil, errors.New("Markdown image is empty or too large")
	}
	if maxSide <= 0 {
		maxSide = chatMarkdownImageSide
	}
	maxSide = min(maxSide, chatMarkdownImageSide)
	if config, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		if config.Width <= 0 || config.Height <= 0 || config.Width > chatMarkdownImagePixels/config.Height {
			return nil, errors.New("Markdown image exceeds the decoded pixel limit")
		}
		return n.DecodeBitmapScaled(data, maxSide)
	}
	if len(data) > chatMarkdownSVGBytes {
		return nil, errors.New("Unsupported or oversized Markdown vector image")
	}
	svg, err := n.ParseSVG(data)
	if err != nil {
		return nil, errors.New("Unsupported Markdown image format")
	}
	width, height := svg.Size()
	if width <= 0 || height <= 0 || math.IsNaN(float64(width+height)) || math.IsInf(float64(width+height), 0) {
		return nil, errors.New("Invalid Markdown image dimensions")
	}
	// Rasterize untrusted SVGs once on the worker, at the required display size.
	scale := min(1, float32(maxSide)/max(width, height))
	return n.NewBitmap(svg.Image(max(1, int(math.Ceil(float64(width*scale)))), max(1, int(math.Ceil(float64(height*scale)))), nil)), nil
}
