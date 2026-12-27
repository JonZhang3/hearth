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

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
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

// fileMarkdownPicture is an image of the preview. It loads once shown.
type fileMarkdownPicture struct {
	image n.ImageSource
	menu  u.ContextMenuState
}

// fileMarkdownImages builds a paragraph of images alone, with their menus, and
// reports false for any other block.
func (d *desktop) fileMarkdownImages(ctx *n.Context, tab *c.FileTab, m *fileMarkdownState, theme *md.Theme, doc *parser.Document, block int) bool {
	if doc.Block(block).Kind != parser.Paragraph {
		return false
	}
	inlines, images := doc.Inlines(block), 0
	for k := 0; k < len(inlines); k = inlines[k].Next {
		switch in := inlines[k]; {
		case in.Kind == parser.Image:
			images++
		case in.Kind == parser.SoftBreak, in.Kind == parser.LineBreak, in.Kind == parser.Text && strings.TrimSpace(in.Text) == "":
		default:
			return false
		}
	}
	if images == 0 {
		return false
	}
	em := theme.FontSize
	n.Row(ctx).Wrap().Gap(em * .5).AlignSelf(n.Stretch).Children(func() {
		for k := 0; k < len(inlines); k = inlines[k].Next {
			in := inlines[k]
			if in.Kind != parser.Image {
				continue
			}
			alt := parser.PlainText(inlines[k+1 : in.Next])
			picture := d.loadFileMarkdownPicture(tab, m, in.Dest)
			w, h := n.ImageSize(picture.image)
			if w <= 0 || h <= 0 {
				label := alt
				if label == "" {
					label = d.tr.ChatResponseImageUnavailable()
				}
				n.Row(ctx).Padding(em*.5, em*.75).Radius(em * .3).Background(theme.CodeBackground).Role(n.RoleImage).Label(alt).Children(func() {
					n.Text(ctx, label).TextColor(theme.Muted).FontSize(em * .875)
				})
				continue
			}
			image := n.Image(ctx, picture.image).Radius(em * .3).MaxWidthPercent(100).AspectRatio(w / h).Label(alt)
			if in.Title != "" {
				image.Tooltip(in.Title)
			}
			d.pictureMenu(ctx, &picture.menu, image, func() pictureSource { return d.fileMarkdownPictureSource(tab, in.Dest) })
		}
	})
	return true
}

func (d *desktop) loadFileMarkdownPicture(tab *c.FileTab, m *fileMarkdownState, dest string) *fileMarkdownPicture {
	picture := m.pictures[dest]
	if picture == nil {
		picture = &fileMarkdownPicture{}
		m.pictures[dest] = picture
		go func() {
			data, err := d.fileMarkdownImage(tab, dest)
			if err != nil {
				return
			}
			image, err := n.DecodeImage(data)
			if err != nil {
				return
			}
			mygo.RunOnMain(func() {
				picture.image = image
				d.window.Invalidate()
			})
		}()
	}
	return picture
}

func (d *desktop) fileMarkdownPictureSource(tab *c.FileTab, dest string) pictureSource {
	source := pictureSource{name: chatMarkdownImageName(dest), chat: d.captureChat, load: func() ([]byte, error) { return d.fileMarkdownImage(tab, dest) }}
	if strings.HasPrefix(dest, "data:") {
		source.name = "image"
	} else if relative, err := markdownRelative(tab.RelativePath, dest); err == nil && tab.ExternalPath == nil {
		source.locate = d.worktreePicture(tab.WorktreeID, relative)
	}
	return source
}

func (d *desktop) fileMarkdownImage(tab *c.FileTab, dest string) ([]byte, error) {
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
		return readMarkdownImage(resp.Body)
	case "data":
		meta, encoded, ok := strings.Cut(strings.TrimPrefix(dest, "data:"), ",")
		if !ok || !strings.HasPrefix(meta, "image/") || !strings.HasSuffix(meta, ";base64") ||
			len(encoded) > base64.StdEncoding.EncodedLen(markdownImageLimit) {
			return nil, errors.New("invalid image data URL")
		}
		return readMarkdownImage(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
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
	return d.readMarkdownWorktreeImage(ctx, tab.WorktreeID, target)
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

func readMarkdownImage(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, markdownImageLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > markdownImageLimit {
		return nil, errors.New("image exceeds preview size limit")
	}
	return data, nil
}
