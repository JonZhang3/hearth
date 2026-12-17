package main

import (
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

const (
	// A row is as tall as its images allow side by side, within these bounds.
	// At its least height it scrolls.
	chatGalleryHeight      = 220
	chatGalleryShortHeight = 140
	chatGalleryWidth       = 768
	chatGalleryGap         = 8
	chatGalleryFade        = 16
	// A narrower image keeps room to be seen and clicked.
	chatGalleryMinimumAspect = .45
)

type chatGalleryPicture struct {
	activity c.ChatActivity
	status   string
	pending  bool
	state    *chatGeneratedImageState
	aspect   float32
}

// chatGeneratedImages shows the images one Turn generated: a single one as it
// is, several in a row at one height.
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
	scroll := n.Local(root, "scroll", func() n.ScrollState { return n.ScrollState{} })
	// Images more than a view beyond the visible ones stay unread. Those before
	// them already fill the row at its least height, so its height is settled.
	aspects, left := float32(0), float32(0)
	for i := range pictures {
		item := &pictures[i]
		id := item.activity.ID
		if left < scroll.X+2*available {
			if _, load, cache := d.chatGeneratedImageSource(view, item.activity); load != nil {
				d.loadChatGeneratedImage(item.state, load, cache)
			}
		}
		if item.state.image != nil {
			if w, h := n.ImageSize(item.state.image); w > 0 && h > 0 {
				if view.imageAspects == nil {
					view.imageAspects = map[string]float32{}
				}
				view.imageAspects[id] = w / h
			}
		}
		item.aspect = 1
		if aspect := view.imageAspects[id]; aspect > 0 {
			item.aspect = max(chatGalleryMinimumAspect, aspect)
		}
		aspects += item.aspect
		left += min(chatGalleryShortHeight*item.aspect, available) + chatGalleryGap
	}
	height := (available - chatGalleryGap*float32(len(pictures)-1)) / aspects
	height = float32(int(min(max(height, chatGalleryShortHeight), chatGalleryHeight)))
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
	tileWidth := func(item chatGalleryPicture) float32 { return min(float32(int(height*item.aspect)), available) }
	content := chatGalleryGap * float32(len(pictures)-1)
	for _, item := range pictures {
		content += tileWidth(item)
	}
	row := n.ScrollHorizontal(ctx.Key("gallery")).FillWidth().MaxWidth(chatGalleryWidth).MinWidth(0).Gap(chatGalleryGap).TrackScroll(scroll)
	// Each edge fades only while images continue past it.
	before := max(0, min(chatGalleryFade, scroll.X))
	after := max(0, min(chatGalleryFade, content-available-scroll.X))
	if before > 0 || after > 0 {
		solid := n.RGB(0, 0, 0)
		from, to := solid, solid
		if before > 0 {
			from = n.Transparent
		}
		if after > 0 {
			to = n.Transparent
		}
		row.MaskLinearGradient(n.LinearGradient{Angle: 90, Stops: []n.GradientStop{
			{Color: from, At: 0}, {Color: solid, At: before / available}, {Color: solid, At: 1 - after/available}, {Color: to, At: 1},
		}})
	}
	row.Children(func() {
		for _, item := range pictures {
			width := tileWidth(item)
			d.chatGalleryTile(ctx.Key(item.activity.ID), view, item, width, height, func() { open(item.activity.ID) })
		}
	})
}

// chatGalleryTile shows one image of a gallery.
func (d *desktop) chatGalleryTile(ctx *n.Context, view *chatView, item chatGalleryPicture, width, height float32, open func()) {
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
	tile := n.Box(ctx).Shrink(0).Radius(u.RadiusLG).Clip().Background(t.Tokens.Color("well"))
	shown := float32(0)
	if state.image != nil {
		shown = 1
	}
	if state.witnessed {
		motion := n.Animation{Duration: t.Tokens.Duration("motion-slow"), Ease: t.Tokens.Easing("easing-standard")}
		width = tile.AnimateTo("width", width, motion)
		height = tile.AnimateTo("height", height, motion)
		shown = tile.AnimateTo("shown", shown, motion)
	}
	tile.Size(width, height)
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
			d.chatGeneratedImageButton(ctx.Key("image"), &view.attachmentPreview, state, attachment, load, saved, label, shown, open)
		}
	})
}
