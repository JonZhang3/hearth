package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
)

const (
	chatGeneratedImageSide       = 360
	chatGeneratedPlaceholderSide = 240
	// Covers a single image, and most images in a gallery, at 2×.
	chatGeneratedImagePixels = 768
)

type chatGeneratedImageState struct {
	// witnessed is set while the image is generated on screen. Only then does
	// the finished image animate in; a reopened Chat shows it at once.
	witnessed         bool
	requested, failed bool
	image             *n.Bitmap
	// onDisk is whether the Provider's own file is still there to reveal.
	checkedDisk, onDisk bool
	menu                u.ContextMenuState
}

// chatGeneratedImageSource returns the attachment an image generation ended in
// and how to read it, or no reader when it has no image.
func (d *desktop) chatGeneratedImageSource(view *chatView, a c.ChatActivity) (item c.ChatAttachment, load func() ([]byte, error), cache any) {
	if a.Tool == nil {
		return item, nil, nil
	}
	worktree, saved := view.worktreeID, toolText(chatToolPayload(a)["savedPath"])
	for _, block := range a.Tool.Results {
		switch {
		case block.Kind == "image" && block.Image != nil:
			item = *block.Image
			key := chatAttachmentCacheKey(worktree, a.ThreadID, item)
			if id, ok := key.(chatAttachmentImageKey); ok {
				id.large = true
				key = id
			}
			return item, func() ([]byte, error) { return d.readChatAttachmentImage(worktree, a.ThreadID, item) }, key
		case block.Kind == "image" && block.URI != "":
			item.Name = "image.png"
			if saved != "" {
				item.Name = filepath.Base(saved)
			}
			return item, func() ([]byte, error) {
				data := block.URI
				if strings.HasPrefix(data, "data:") {
					_, data, _ = strings.Cut(data, ",")
				}
				return base64.StdEncoding.DecodeString(data)
			}, nil
		case block.Kind == "image-file" && block.URI != "":
			item.Name = filepath.Base(block.URI)
			target, ok := resolveChatPath(block.URI, d.chatWorktreePath(worktree), false)
			return item, func() ([]byte, error) {
				if !ok || !target.inside {
					return nil, errors.New("generated image is outside the Worktree")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				return d.readMarkdownWorktreeImage(ctx, worktree, target.relative)
			}, nil
		}
	}
	return item, nil, nil
}

// chatGeneratedImage shows a generated image as part of the reply: a
// placeholder while the Provider works, then the image itself. A nil state
// lives with the element.
func (d *desktop) chatGeneratedImage(ctx *n.Context, view *chatView, a c.ChatActivity, status string, state *chatGeneratedImageState) {
	t, tr := d.theme, d.tr
	root := n.Column(ctx.Key(a.ID)).FillWidth().MinWidth(0).AlignItems(n.Start)
	if state == nil {
		state = n.Local(root, "generated-image", func() chatGeneratedImageState { return chatGeneratedImageState{} })
	}
	payload := chatToolPayload(a)
	saved := toolText(payload["savedPath"])
	item, load, cache := d.chatGeneratedImageSource(view, a)
	running := load == nil && (status == "running" || status == "pending")
	if running {
		state.witnessed = true
	}
	if load != nil {
		d.loadChatGeneratedImage(state, load, cache)
	}
	picture := state.image
	if !running {
		d.findChatGeneratedImageFile(view, state, saved)
	}

	waiting := running || load != nil && picture == nil && !state.failed
	room := float32(chatGeneratedImageSide)
	if available := root.LayoutBounds().W; available > 0 {
		room = min(room, available)
	}
	holdWidth := min(chatGeneratedPlaceholderSide, room)
	holdHeight := holdWidth
	if picture != nil {
		view.rememberImageAspect(a.ID, picture)
	} else if aspect := view.imageAspects[a.ID]; aspect > 0 && !state.witnessed {
		// An image shown before comes back at its own size.
		holdWidth = min(room, chatGeneratedImageSide*aspect)
		holdHeight = holdWidth / aspect
	}
	// Without an image the placeholder only folds away.
	width, height := holdWidth, float32(0)
	if picture != nil {
		width, height = chatGeneratedImageSize(picture, room)
	}
	settled := float32(1)
	if waiting {
		settled = 0
	}
	if state.witnessed {
		motion := n.Animation{Duration: 400 * time.Millisecond, Ease: t.Tokens.Easing("easing-standard")}
		if picture == nil {
			motion.Duration = t.Tokens.Duration("motion-slow")
		}
		settled = root.AnimateTo("settle", settled, motion)
	}

	root.Children(func() {
		if state.witnessed && settled < 1 {
			n.Column(ctx.Key("status")).Height((t.UIFontSize*1.5 + 8) * (1 - settled)).Opacity(1 - settled).Clip().Children(func() {
				t.ThinkingShimmer(ctx, tr.ToolGeneratingImage()).Role(n.RoleStatus)
			})
		}
		if settled < 1 || picture != nil {
			frame := n.Box(ctx.Key("frame")).Size(holdWidth+(width-holdWidth)*settled, holdHeight+(height-holdHeight)*settled).Shrink(0).Radius(u.RadiusLG).Clip()
			frame.Children(func() {
				if settled < 1 {
					if state.witnessed {
						// The dots leave in the first half of the image's entrance.
						t.ImageGenerationPlaceholder(ctx.Key("placeholder")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Opacity(max(0, 1-2*settled)).
							AnimatePoseFrom(n.Pose{Fade: 1}, n.Pose{}, t.Tokens.Animation("motion-slow", "easing-standard"))
					} else {
						n.Box(ctx.Key("placeholder")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Radius(u.RadiusLG).Background(t.Tokens.Color("well")).AccessHidden(true)
					}
				}
				if picture != nil {
					d.chatGeneratedImageButton(ctx.Key("image"), &view.attachmentPreview, state, item, load, saved, toolText(payload["revisedPrompt"], tr.ToolGeneratedImage()), settled, func() {
						d.openImageLightbox(&view.attachmentPreview, u.ImageLightboxItem{Key: state, Title: item.Name, Thumbnail: picture, Load: load, Save: func() { go d.saveChatAttachmentImage(item, load) }}, false)
					})
				}
			})
		}
		if waiting || picture != nil {
			return
		}
		if load != nil || status == "done" {
			n.Text(ctx, tr.ChatResponseImageUnavailable()).FontSize(t.UIFontSize).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
			if saved != "" {
				d.chatPathChip(ctx, view.worktreeID, saved, "")
			}
			return
		}
		label, color := chatGeneratedImageOutcome(tr, status, payload, ctx.Now())
		n.Text(ctx, label).FillWidth().Wrap().FontSize(t.UIFontSize).TextColor(t.Tokens.Color(color)).Role(n.RoleStatus)
	})
}

func (view *chatView) rememberImageAspect(id string, picture *n.Bitmap) {
	if w, h := n.ImageSize(picture); w > 0 && h > 0 {
		if view.imageAspects == nil {
			view.imageAspects = map[string]float32{}
		}
		view.imageAspects[id] = w / h
	}
}

// findChatGeneratedImageFile looks once for the Provider's own file.
func (d *desktop) findChatGeneratedImageFile(view *chatView, state *chatGeneratedImageState, saved string) {
	if state.checkedDisk || !filepath.IsAbs(saved) || !d.chatWorktreeIsLocal(view.worktreeID) {
		return
	}
	state.checkedDisk = true
	go func() {
		info, err := os.Stat(saved)
		mygo.RunOnMain(func() { state.onDisk = err == nil && info.Mode().IsRegular() })
	}()
}

// chatGeneratedImageSize fits a decoded image into the width a reply gives it,
// no larger than itself.
func chatGeneratedImageSize(picture *n.Bitmap, width float32) (float32, float32) {
	w, h := n.ImageSize(picture)
	scale := min(1, width/max(1, w), chatGeneratedImageSide/max(1, h))
	return w * scale, h * scale
}

// chatGeneratedImageOutcome tells why an image generation ended without one.
func chatGeneratedImageOutcome(tr i18n.Translator, status string, payload map[string]any, now time.Time) (label, color string) {
	if status == "interrupted" || status == "unknown" {
		return tr.ToolImageGenerationStopped(), "faint-foreground"
	}
	failure, _ := payload["failure"].(map[string]any)
	if failure["type"] == "usageLimitExceeded" {
		label = tr.ToolImageGenerationLimit()
		if seconds, ok := failure["resetsAt"].(float64); ok {
			if resets := time.Unix(int64(seconds), 0); resets.After(now) {
				label += " · " + providerUsageResetAt(tr, &resets, now)
			}
		}
		return label, "destructive"
	}
	label = tr.ToolImageGenerationFailed()
	if reason := toolText(failure["message"], failure["reason"]); reason != "" {
		label += " · " + reason
	}
	return label, "destructive"
}

func (d *desktop) loadChatGeneratedImage(state *chatGeneratedImageState, load func() ([]byte, error), cache any) {
	if state.requested {
		return
	}
	if cache != nil {
		if bitmap := d.chat.images.get(cache); bitmap != nil {
			state.requested, state.image = true, bitmap
			return
		}
	}
	if d.client == nil {
		return
	}
	state.requested = true
	go func() {
		var bitmap *n.Bitmap
		if data, err := load(); err == nil {
			bitmap = decodeChatImage(data, chatGeneratedImagePixels)
		}
		mygo.RunOnMain(func() {
			state.image, state.failed = bitmap, bitmap == nil
			if bitmap != nil && cache != nil {
				d.chat.images.put(cache, bitmap)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

func (d *desktop) chatGeneratedImageButton(ctx *n.Context, preview *u.ImageLightboxState, state *chatGeneratedImageState, item c.ChatAttachment, load func() ([]byte, error), saved, label string, shown float32, open func()) {
	t, tr := d.theme, d.tr
	button := t.ButtonBase(ctx, false).Role(n.RoleButton).Label(label).Absolute().Top(0).Right(0).Bottom(0).Left(0).Radius(u.RadiusLG).Clip()
	button.Children(func() {
		picture := n.Image(ctx, state.image).Fill().Fit(n.Contain).AccessHidden(true)
		if shown < 1 {
			picture.Opacity(shown).Blur(12 * (1 - shown))
		}
		n.Box(ctx).Absolute().Top(0).Right(0).Bottom(0).Left(0).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).PassThrough().AccessHidden(true)
	})
	if preview.Source(ctx, state, button, state.image, n.Contain, u.RadiusLG) {
		button.Opacity(0)
	}
	if button.Clicked() {
		open()
	}
	switch t.SecondaryContextMenuDynamic(ctx, &state.menu, button, func(bool) []u.ContextMenuAction {
		actions := []u.ContextMenuAction{
			{ID: "copy", Label: tr.ToolCopyImage(), Icon: "Copy01Icon"},
			{ID: "download", Label: tr.ChatImagePreviewDownload(), Icon: "Download01Icon"},
		}
		if state.onDisk {
			actions = append(actions, u.ContextMenuAction{ID: "reveal", Label: tr.FileExplorerRevealFinder(), Icon: "FolderViewIcon"})
		}
		return actions
	}) {
	case "copy":
		go d.copyChatImage(load)
	case "download":
		go d.saveChatAttachmentImage(item, load)
	case "reveal":
		mygo.Shell.ShowItemInFolder(saved)
	}
}

// copyChatImage puts the full image on the clipboard as PNG, which every
// application that pastes images reads.
func (d *desktop) copyChatImage(load func() ([]byte, error)) {
	data, err := load()
	if err == nil && http.DetectContentType(data) != "image/png" {
		var decoded image.Image
		if decoded, _, err = image.Decode(bytes.NewReader(data)); err == nil {
			var out bytes.Buffer
			err = png.Encode(&out, decoded)
			data = out.Bytes()
		}
	}
	mygo.RunOnMain(func() {
		if err == nil {
			err = mygo.Clipboard.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
		}
		if err != nil {
			d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.attachment"), u.ToastOptions{})
		}
	})
}
