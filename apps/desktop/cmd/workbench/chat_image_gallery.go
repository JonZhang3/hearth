package main

import (
	"fmt"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

const (
	chatGalleryHeight = 220
	// Narrower than chatGalleryNarrow, shorter rows keep images side by side.
	chatGalleryNarrow      = 480
	chatGalleryShortHeight = 140
	chatGalleryWidth       = 768
	chatGalleryMinimum     = 96
	chatGalleryGap         = 8
	chatGalleryRows        = 2
)

type chatGalleryPicture struct {
	activity c.ChatActivity
	status   string
	pending  bool
	state    *chatGeneratedImageState
	width    float32
	height   float32
}

// chatGeneratedImages shows the images one Turn generated: a single one as it
// is, several side by side at one height.
func (d *desktop) chatGeneratedImages(ctx *n.Context, view *chatView, rows []chatTurnRow) {
	root := n.Column(ctx).FillWidth().MinWidth(0).Gap(chatGalleryGap)
	states := *n.Local(root, "images", func() map[string]*chatGeneratedImageState { return map[string]*chatGeneratedImageState{} })
	var pictures, failures []chatGalleryPicture
	for _, row := range rows {
		a := *row.entry.activity
		source := row.entry.outputSource
		if source == "" {
			source = a.ID
		}
		a, _ = wholeChatTool(view, a, source)
		picture := chatGalleryPicture{activity: a, status: a.Status, state: states[a.ID]}
		if picture.state == nil {
			picture.state = &chatGeneratedImageState{}
			states[a.ID] = picture.state
		}
		if !row.toolLive && picture.status == "running" {
			picture.status = "unknown"
		}
		_, load, _ := d.chatGeneratedImageSource(view, a)
		picture.pending = load == nil && (picture.status == "running" || picture.status == "pending")
		if picture.pending || load != nil && !picture.state.failed {
			pictures = append(pictures, picture)
		} else {
			failures = append(failures, picture)
		}
	}
	root.Children(func() {
		if len(pictures) > 1 {
			d.chatImageGallery(ctx, view, root, pictures)
		} else {
			failures = append(pictures, failures...)
		}
		for _, item := range failures {
			d.chatGeneratedImage(ctx, view, item.activity, item.status, item.state)
		}
	})
}

func (d *desktop) chatImageGallery(ctx *n.Context, view *chatView, root n.Element, pictures []chatGalleryPicture) {
	available := float32(chatGalleryWidth)
	if width := root.LayoutBounds().W; width > 0 {
		available = min(available, width)
	}
	height := float32(chatGalleryHeight)
	if available < chatGalleryNarrow {
		height = chatGalleryShortHeight
	}
	// Images past the last row stay unread until the preview reaches them.
	visible, rows, used := 0, 1, float32(0)
	for i := range pictures {
		item := &pictures[i]
		if _, load, cache := d.chatGeneratedImageSource(view, item.activity); load != nil {
			d.loadChatGeneratedImage(item.state, load, cache)
		}
		id := item.activity.ID
		if item.state.image != nil {
			if w, h := n.ImageSize(item.state.image); w > 0 && h > 0 {
				if view.imageAspects == nil {
					view.imageAspects = map[string]float32{}
				}
				view.imageAspects[id] = w / h
			}
		}
		item.width, item.height = height, height
		if aspect := view.imageAspects[id]; aspect > 0 {
			item.width = max(chatGalleryMinimum, float32(int(height*aspect)))
		}
		item.width = min(item.width, available)
		if used > 0 && used+chatGalleryGap+item.width > available {
			if rows == chatGalleryRows {
				break
			}
			rows, used = rows+1, 0
		}
		if used > 0 {
			used += chatGalleryGap
		}
		used += item.width
		visible++
	}
	open := func(shown string) {
		var items []u.ImageLightboxItem
		index := 0
		for _, item := range pictures {
			attachment, load, _ := d.chatGeneratedImageSource(view, item.activity)
			if load == nil {
				continue
			}
			if item.activity.ID == shown {
				index = len(items)
			}
			preview := u.ImageLightboxItem{Key: item.state, Title: attachment.Name, Load: load, Save: func() { go d.saveChatAttachmentImage(attachment, load) }}
			if item.state.image != nil {
				preview.Thumbnail = item.state.image
			}
			items = append(items, preview)
		}
		view.attachmentPreview.OpenGallery(items, index, func() {
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}
	n.Row(ctx.Key("gallery")).FillWidth().MaxWidth(chatGalleryWidth).MinWidth(0).Wrap().Gap(chatGalleryGap).Children(func() {
		for i, item := range pictures[:visible] {
			hidden := 0
			if i == visible-1 {
				hidden = len(pictures) - visible
			}
			d.chatGalleryTile(ctx.Key(item.activity.ID), view, item, hidden, func() { open(item.activity.ID) })
		}
	})
}

// chatGalleryTile shows one image of a gallery. hidden counts the images after
// it that the gallery has no room for.
func (d *desktop) chatGalleryTile(ctx *n.Context, view *chatView, item chatGalleryPicture, hidden int, open func()) {
	t, tr := d.theme, d.tr
	state := item.state
	if item.pending {
		state.witnessed = true
	}
	payload := chatToolPayload(item.activity)
	saved := toolText(payload["savedPath"])
	if !item.pending {
		d.findChatGeneratedImageFile(view, state, saved)
	}
	tile := n.Box(ctx).Height(item.height).Shrink(0).Radius(u.RadiusLG).Clip().Background(t.Tokens.Color("well"))
	width, shown := item.width, float32(0)
	if state.image != nil {
		shown = 1
	}
	if state.witnessed {
		motion := n.Animation{Duration: t.Tokens.Duration("motion-slow"), Ease: t.Tokens.Easing("easing-standard")}
		width = tile.AnimateTo("width", width, motion)
		shown = tile.AnimateTo("shown", shown, motion)
	}
	tile.Width(width)
	if item.pending {
		tile.Role(n.RoleStatus).Label(tr.ToolGeneratingImage())
	}
	tile.Children(func() {
		if state.witnessed && shown < 1 {
			t.ImageGenerationPlaceholder(ctx.Key("placeholder")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Opacity(1 - shown)
		}
		if state.image != nil {
			attachment, load, _ := d.chatGeneratedImageSource(view, item.activity)
			label := toolText(payload["revisedPrompt"], tr.ToolGeneratedImage())
			if hidden > 0 {
				label = fmt.Sprintf("%s +%d", label, hidden)
			}
			d.chatGeneratedImageButton(ctx.Key("image"), &view.attachmentPreview, state, attachment, load, saved, label, shown, open)
		}
		if hidden > 0 {
			n.Box(ctx.Key("hidden")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Center().PassThrough().AccessHidden(true).
				Background(t.Tokens.Color("media-badge")).Children(func() {
				n.Text(ctx, fmt.Sprintf("+%d", hidden)).FontSize(t.UIFontSize * 1.5).FontFeatures("tnum").TextColor(t.Tokens.Color("media-badge-foreground"))
			})
		}
	})
}
