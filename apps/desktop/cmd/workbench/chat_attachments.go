package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/fileicons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

type chatAttachmentPreview struct {
	open                    bool
	dialog                  u.DialogState
	load                    func() ([]byte, error)
	item                    c.ChatAttachment
	image                   n.ImageSource
	zoom, x, y              float32
	dragX, dragY            float32
	dragging, backdropPress bool
}

var chatAttachmentExtension = regexp.MustCompile(`(?i)^[a-z0-9]{1,12}$`)
var chatAttachmentMIMELabels = map[string]string{
	"application/json": "JSON", "application/pdf": "PDF", "application/xml": "XML", "application/zip": "ZIP",
	"text/csv": "CSV", "text/html": "HTML", "text/markdown": "MD", "text/plain": "TXT",
}

func chatAttachmentType(item c.ChatAttachment) string {
	if ext := path.Ext(item.Name); len(ext) > 1 && len(ext) < len(item.Name) && chatAttachmentExtension.MatchString(ext[1:]) {
		return strings.ToUpper(ext[1:])
	}
	if label := chatAttachmentMIMELabels[strings.ToLower(item.MimeType)]; label != "" {
		return label
	}
	return "FILE"
}

type composerAttachmentStrip struct {
	Images, Files              []c.ChatAttachment
	PastedTexts                []composerPaste
	Contexts                   []c.ChatFileContext
	historyFiles               []c.HistoryFileRequest
	historyNames               []string
	historyMessage             string
	hasContext, hasAttachments bool
}

func parseAttachmentStrip(content string, raw json.RawMessage) composerAttachmentStrip {
	var doc composerAttachmentStrip
	if len(raw) == 0 {
		return doc
	}
	_ = json.Unmarshal(raw, &doc)
	doc.hasContext = slices.ContainsFunc(doc.Contexts, func(item c.ChatFileContext) bool { return item.Kind == "file" || item.Kind == "browser" })
	doc.hasAttachments = len(doc.Images)+len(doc.Files) > 0
	for i, paste := range doc.PastedTexts {
		doc.PastedTexts[i].preview = pastePreview(paste.Text)
		doc.hasAttachments = doc.hasAttachments || strings.TrimSpace(paste.Text) != ""
	}
	if len(doc.Contexts) > 0 {
		inline := chatInlineContextIDs(content, raw)
		doc.Contexts = slices.DeleteFunc(doc.Contexts, func(item c.ChatFileContext) bool { return inline[item.ID] })
	}
	return doc
}

// Keep decoded paste bodies and card previews across unrelated window rebuilds.
type composerDraftPresentation struct {
	owner                   *app.ChatDraftOwner
	snapshot                app.ChatDraftSnapshot
	strip                   composerAttachmentStrip
	worktreeBound, foldText bool
	editorDocument          json.RawMessage
}

func (view *chatView) presentedDraft() composerDraftPresentation {
	snapshot := view.draft.ViewSnapshot()
	p := &view.presentation
	changed := p.owner != view.draft || p.snapshot.DocumentGeneration != snapshot.DocumentGeneration
	if changed {
		p.owner = view.draft
		p.strip = parseAttachmentStrip(snapshot.Text, snapshot.Document)
		p.editorDocument = snapshot.Document
		if len(p.strip.PastedTexts) != 0 {
			p.editorDocument = withComposerPastes(snapshot.Document, nil)
			if len(p.strip.Contexts) == 0 && !p.strip.hasContext {
				// Compare against the same representation the rich editor exports,
				// including on the first keystroke after a long paste.
				p.editorDocument = core.ReadChatDocument(snapshot.Text, p.editorDocument).Encode()
			}
		}
		p.worktreeBound = core.ChatDraftWorktreeBound(p.editorDocument)
	} else if p.strip.hasContext && p.snapshot.Text != snapshot.Text {
		// Inline ranges (including legacy inferred ranges) depend on the text.
		p.strip.Contexts = parseAttachmentStrip(snapshot.Text, p.editorDocument).Contexts
	}
	if changed || p.snapshot.Text != snapshot.Text {
		p.foldText = core.ChatMessageTooLong(snapshot.Text) && len(p.strip.PastedTexts) == 0 && len(core.ReadChatDocument(snapshot.Text, p.editorDocument).Inline) == 0
	}
	p.snapshot = snapshot
	return view.presentation
}

func (d *desktop) chatAttachments(ctx *n.Context, view *chatView, thread, content string, raw json.RawMessage, draft, editable bool, fallback ...string) {
	d.renderChatAttachments(ctx, view, thread, parseAttachmentStrip(content, raw), draft, editable, fallback...)
}

// Imported Codex rows created before image references were recorded still carry
// their attachment envelope. Only projected messages have a native session identity.
func (d *desktop) chatUserAttachments(ctx *n.Context, view *chatView, message c.ChatMessage, fallback []string) {
	doc := parseAttachmentStrip(message.Content, message.Document)
	doc.historyNames = message.CodexImageNames
	if len(fallback) > 0 && len(message.NativeRefs) > 0 {
		var refs struct{ Provider, SessionID string }
		if json.Unmarshal(message.NativeRefs, &refs) == nil && refs.Provider == "codex" && refs.SessionID != "" {
			_, files, _ := core.ParseChatUserAttachments(message.Content)
			occurrences := map[string]int{}
			for _, file := range files {
				if !file.Image && view.snapshot != nil && view.snapshot.ImportedHistory && !view.snapshot.Execution.TranscriptOnly() {
					doc.historyFiles = append(doc.historyFiles, c.HistoryFileRequest{WorktreeID: view.worktreeID, ThreadID: message.ThreadID, MessageID: message.ID, Occurrence: occurrences[file.Name], HistoryFileRef: c.HistoryFileRef{Name: file.Name, Path: file.Path}})
					occurrences[file.Name]++
				}
				if len(message.CodexImageNames) == 0 && file.Image && len(doc.historyNames) < c.ChatDraftImageLimit {
					doc.historyNames = append(doc.historyNames, path.Base(strings.ReplaceAll(file.Name, `\`, "/")))
				}
			}
		}
	}
	doc.historyMessage = message.ID
	d.renderChatAttachments(ctx, view, message.ThreadID, doc, false, false, fallback...)
}

// Imported assistant replies may consist entirely of owned image attachments.
func (d *desktop) chatAssistantImages(ctx *n.Context, view *chatView, message c.ChatMessage) bool {
	if message.Role != "assistant" || len(message.Document) == 0 {
		return false
	}
	doc := parseAttachmentStrip("", message.Document)
	if len(doc.Images) == 0 {
		return false
	}
	d.renderChatAttachments(ctx.Key("message-attachments"), view, message.ThreadID, composerAttachmentStrip{Images: doc.Images}, false, false)
	return true
}

func (d *desktop) renderChatAttachments(ctx *n.Context, view *chatView, thread string, doc composerAttachmentStrip, draft, editable bool, fallback ...string) {
	known := map[string]bool{}
	annotationImages := map[string]bool{}
	for _, item := range doc.Contexts {
		if a := item.BrowserAnnotation; a != nil && a.ImageID != "" {
			annotationImages[a.ImageID] = true
		}
	}
	for _, f := range doc.historyFiles {
		known[f.Name] = true
	}
	for _, name := range doc.historyNames {
		known[name] = true
	}
	for _, item := range doc.Images {
		known[item.Name] = true
	}
	for _, item := range doc.Files {
		known[item.Name] = true
	}
	var names []string
	for _, name := range fallback {
		if !known[name] {
			known[name] = true
			names = append(names, name)
		}
	}
	otherCards := len(doc.Files) + len(doc.Contexts) + len(names) + len(doc.PastedTexts) + len(doc.historyNames) + len(doc.historyFiles)
	if otherCards+len(doc.Images) == 0 {
		return
	}
	strip := n.ScrollHorizontal(ctx).Gap(8).MinWidth(0)
	if draft {
		strip.FillWidth().Padding(12, 12, 0, 12).AlignItems(n.Start)
	} else {
		strip.MaxWidthPercent(82).Padding(0, 0, 2, 0).AlignItems(n.End)
	}
	strip.Children(func() {
		visible := otherCards > 0
		for _, paste := range doc.PastedTexts {
			d.composerPasteCard(ctx.Key(paste.ID), view, paste, draft && editable)
		}
		for _, f := range doc.historyFiles {
			d.historyFileCard(ctx.Key(f), f)
		}
		for _, name := range names {
			t := d.theme
			n.Row(ctx.Key(name)).Height(48).MaxWidth(256).Radius(u.RadiusLG).Padding(0, 10).Gap(8).AlignItems(n.Center).
				Background(t.Tokens.Color("well")).Border(1, t.Tokens.Color("edge")).Children(func() {
				fileicons.Draw(ctx, name, t.Tokens.Dark).Size(16, 16).Shrink(0)
				n.Text(ctx, name).SingleLine()
			})
		}
		for index, name := range doc.historyNames {
			if slices.ContainsFunc(doc.Images, func(im c.ChatAttachment) bool { return im.Name == name }) {
				continue
			}
			input := c.CodexHistoryImageRead{WorktreeID: view.worktreeID, ThreadID: thread, MessageID: doc.historyMessage, Index: index}
			d.chatPreviewImage(ctx.Key(input), view, c.ChatAttachment{Name: name}, false, func() ([]byte, error) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				var data []byte
				err := d.client.Request(ctx, "chat.history.readCodexImage", input, &data)
				return data, err
			}, nil)
		}
		for _, item := range doc.Images {
			if annotationImages[item.ID] {
				continue
			}
			if d.chatAttachmentImage(ctx.Key(item.ID), view, thread, item, draft, func(card n.Element) {
				if editable {
					d.chatAttachmentRemove(ctx, view, card, "images", item.ID, item.Name)
				}
			}) {
				visible = true
			}
		}
		for _, item := range doc.Files {
			d.chatAttachmentFile(ctx.Key(item.ID), view, item, draft, editable)
		}
		for _, item := range doc.Contexts {
			if item.BrowserAnnotation != nil {
				d.chatAnnotationAttachment(ctx.Key(item.ID), view, thread, item, doc.Images, draft, editable)
			} else {
				d.chatAttachmentContext(ctx.Key(item.ID), view, item, draft, editable)
			}
		}
		strip.Hidden(draft && !visible)
	})
}

func (d *desktop) chatAnnotationAttachment(ctx *n.Context, view *chatView, thread string, item c.ChatFileContext, images []c.ChatAttachment, draft, editable bool) {
	t, tr := d.theme, d.tr
	a := item.BrowserAnnotation
	card := n.Row(ctx).Gap(8).Padding(8).AlignItems(n.Center).MaxWidth(364).Radius(u.RadiusLG).
		Background(t.Tokens.Color("well")).Border(1, t.Tokens.Color("edge"))
	type editorState struct {
		open    bool
		comment string
		dialog  u.DialogState
	}
	state := n.Local(card, "annotation-edit", func() editorState { return editorState{} })
	card.Children(func() {
		for _, image := range images {
			if image.ID == a.ImageID {
				d.chatAttachmentImage(ctx.Key(image.ID), view, thread, image, draft, func(n.Element) {})
				break
			}
		}
		n.Column(ctx).Gap(2).MinWidth(0).Children(func() {
			n.Text(ctx, a.TargetLabel).Font(t.UIMonospaceFont).SingleLine()
			if a.Comment != "" {
				comment := n.Text(ctx, a.Comment).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
				if !draft {
					t.TooltipIfTruncated(ctx, comment, comment, a.Comment)
				}
			}
		})
		if editable {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerEditAnnotation(), Variant: u.ButtonGhost, Size: "icon-xs",
				Children: func() { n.Icon(ctx, icons.Get("Edit02Icon", false)).Size(14, 14) }}).Clicked() {
				state.open, state.comment = true, a.Comment
			}
			d.chatAttachmentRemove(ctx, view, card, "contexts", item.ID, item.Label)
		}
	})
	editing := view.messageEdit.rendering
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{
		Title: tr.ChatComposerEditAnnotation(), CloseLabel: tr.ChatComposerCancelAnnotationEdit(),
	}, func(n.Element) {
		t.Textarea(ctx.Key("comment"), &state.comment, u.FieldOptions{Label: tr.ChatComposerEditAnnotation()}).
			FillWidth().Lines(3, 9).MaxLength(16384).AutoFocus()
		if t.Button(ctx, u.ButtonOptions{Label: tr.ChatComposerSaveAnnotationEdit(), Size: "sm"}).Clicked() {
			d.updateChatAnnotation(view, editing, item.ID, state.comment)
			state.open = false
		}
	})
}

func (d *desktop) updateChatAnnotation(view *chatView, editing bool, id, comment string) {
	raw := view.draft.Snapshot().Document
	if editing {
		raw = view.messageEdit.draft.Document
	}
	fields := composerAttachmentDocument(raw)
	var contexts []map[string]json.RawMessage
	if json.Unmarshal(fields["contexts"], &contexts) != nil {
		return
	}
	for _, item := range contexts {
		var key string
		_ = json.Unmarshal(item["id"], &key)
		var annotation map[string]json.RawMessage
		if key != id || json.Unmarshal(item["browserAnnotation"], &annotation) != nil || annotation == nil {
			continue
		}
		comment = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 32 && r != '\n' || r == 127 {
				return -1
			}
			return r
		}, comment))
		var base string
		_ = json.Unmarshal(annotation["baseText"], &base)
		annotation["comment"], _ = json.Marshal(comment)
		item["browserAnnotation"], _ = json.Marshal(annotation)
		item["text"], _ = json.Marshal(strings.TrimSuffix("Feedback: "+comment+"\n"+base, "\n"))
		fields["contexts"], _ = json.Marshal(contexts)
		raw, _ = json.Marshal(fields)
		if editing {
			view.messageEdit.draft.Document = raw
			d.saveMessageEdit(view, false)
		} else {
			d.saveComposerDocument(view, view.input, raw)
		}
		return
	}
}

func (d *desktop) chatAttachmentFile(ctx *n.Context, view *chatView, item c.ChatAttachment, draft, editable bool) {
	t := d.theme
	card := n.Row(ctx).Height(48).MaxWidth(288).Shrink(0).PaddingX(12).Gap(8).AlignItems(n.Center).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("sunken"))
	iconSize := float32(16)
	if draft {
		w, _ := ctx.Size()
		card.Height(64).Width(min(256, max(100, w-64))).Padding(0, 40, 0, 12).Background(t.Tokens.Color("well"))
		iconSize = 20
	}
	card.Children(func() {
		fileicons.Draw(ctx, item.Name, t.Tokens.Dark).Size(iconSize, iconSize)
		label := n.Column(ctx).Gap(4).MinWidth(0).FontSize(t.CaptionFontSize())
		if draft {
			label.Grow(1)
		}
		label.Children(func() {
			name := n.Text(ctx, item.Name).SingleLine()
			if !draft {
				t.TooltipIfTruncated(ctx, card, name, item.Name)
			}
			n.Text(ctx, chatAttachmentType(item)).SingleLine().FixedLineHeight(t.UIFontSize - 2).TextColor(t.Tokens.Color("muted-foreground"))
		})
		if editable {
			d.chatAttachmentRemove(ctx, view, card, "files", item.ID, item.Name)
		}
	})
}

func (d *desktop) chatAttachmentContext(ctx *n.Context, view *chatView, item c.ChatFileContext, draft, editable bool) {
	t := d.theme
	card := n.Row(ctx).Height(48).MaxWidth(288).Shrink(0).PaddingX(12).Gap(8).AlignItems(n.Center).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("sunken"))
	if draft {
		card.Height(28).Radius(u.RadiusFull).Gap(4).Padding(0, 4, 0, 10)
	}
	card.Children(func() {
		if !draft {
			switch {
			case item.Kind == "file" && item.PathKind == "directory":
				n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(16, 16).Shrink(0)
			case item.Kind == "file":
				fileicons.Draw(ctx, item.Label, t.Tokens.Dark)
			default:
				n.Icon(ctx, icons.Get("Attachment01Icon", false)).Size(16, 16).Shrink(0)
			}
		}
		label := n.Text(ctx, item.Label).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize())
		if !draft {
			t.TooltipIfTruncated(ctx, card, label, item.Label)
		}
		if editable {
			d.chatAttachmentRemove(ctx, view, card, "contexts", item.ID, item.Label)
		}
	})
}

func (d *desktop) chatAttachmentRemove(ctx *n.Context, view *chatView, card n.Element, key, id, name string) {
	t := d.theme
	variant := u.ButtonSecondary
	iconSize := float32(12)
	if key == "contexts" {
		variant = u.ButtonGhost
	} else if key == "images" {
		iconSize = 10
	}
	button := t.Button(ctx, u.ButtonOptions{Label: d.tr.ChatComposerRemove() + " " + name, Variant: variant, Size: "icon-xs", Children: func() {
		n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(iconSize, iconSize)
	}}).Radius(u.RadiusFull).Shrink(0)
	switch key {
	case "images":
		// Reserve room in the scrolling strip for the button outside narrow thumbnails.
		card.Margin(0, 6, 0, 4)
		visible := card.Hovered() || button.Hovered() || button.FocusVisible()
		button.Size(18, 18).Absolute().Top(-4).Right(-9).ZIndex(1).
			HitTest(func(float32, float32, n.Rect) bool { return visible })
		if !visible {
			button.Opacity(0)
		}
	case "contexts":
	default:
		target := float32(0)
		if card.Hovered() || card.FocusWithin() {
			target = 1
		}
		button.Absolute().Top(4).Right(4).HitTest(func(float32, float32, n.Rect) bool { return target > 0 }).
			Opacity(button.AnimateTo("remove", target, n.Animation{Duration: 150 * time.Millisecond}))
	}
	if !button.Clicked() {
		return
	}
	editing := view.messageEdit.draft.MessageID != "" && view.messageEdit.rendering
	var rawDocument json.RawMessage
	if editing {
		rawDocument = view.messageEdit.draft.Document
	} else {
		rawDocument = view.draft.Snapshot().Document
	}
	doc := composerAttachmentDocument(rawDocument)
	var entries []json.RawMessage
	if json.Unmarshal(doc[key], &entries) != nil {
		return
	}
	kept := make([]json.RawMessage, 0, len(entries))
	annotationImage := ""
	for _, entry := range entries {
		var identity struct {
			ID                string
			BrowserAnnotation *c.ChatBrowserAnnotation
		}
		if json.Unmarshal(entry, &identity) != nil || identity.ID != id {
			kept = append(kept, entry)
		} else if key == "contexts" && identity.BrowserAnnotation != nil {
			annotationImage = identity.BrowserAnnotation.ImageID
		}
	}
	if len(kept) == len(entries) {
		return
	}
	doc[key], _ = json.Marshal(kept)
	if annotationImage != "" {
		var contexts []c.ChatFileContext
		_ = json.Unmarshal(doc["contexts"], &contexts)
		used := false
		for _, context := range contexts {
			used = used || context.BrowserAnnotation != nil && context.BrowserAnnotation.ImageID == annotationImage
		}
		if !used {
			var images []c.ChatAttachment
			if json.Unmarshal(doc["images"], &images) == nil {
				images = slices.DeleteFunc(images, func(image c.ChatAttachment) bool { return image.ID == annotationImage })
				doc["images"], _ = json.Marshal(images)
			}
		}
	}
	raw, _ := json.Marshal(doc)
	if editing {
		view.messageEdit.draft.Document = raw
		d.saveMessageEdit(view, false)
		return
	}
	view.draft.Set(view.input, raw)
	view.focusComposer = true
	d.flushChat(view)
}

func (d *desktop) readChatAttachmentImage(worktree, thread string, item c.ChatAttachment) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var data []byte
	err := d.client.Request(ctx, "chat.attachments.readImage", c.ChatImageReadInput{ThreadID: thread, WorktreeID: worktree, Image: item}, &data)
	return data, err
}

func (d *desktop) chatAttachmentImage(ctx *n.Context, view *chatView, thread string, item c.ChatAttachment, draft bool, decoration func(n.Element)) bool {
	worktree := view.worktreeID
	return d.chatPreviewImage(ctx, view, item, draft, func() ([]byte, error) { return d.readChatAttachmentImage(worktree, thread, item) }, decoration)
}

// chatPreviewImage reports whether the card participates in the attachment strip.
func (d *desktop) chatPreviewImage(ctx *n.Context, view *chatView, item c.ChatAttachment, draft bool, load func() ([]byte, error), decoration func(n.Element)) bool {
	t := d.theme
	card := n.Box(ctx).Size(48, 48).Shrink(0)
	type preview struct {
		image     n.ImageSource
		requested bool
		failed    bool
	}
	state := n.Local(card, "image", func() preview { return preview{} })
	if !state.requested && d.client != nil {
		state.requested = true
		go func() {
			var bitmap *n.Bitmap
			defer func() {
				mygo.RunOnMain(func() {
					if bitmap != nil {
						state.image = bitmap
					}
					state.failed = bitmap == nil
					d.window.Invalidate()
				})
			}()
			data, err := load()
			if err != nil {
				return
			}
			size, _, err := image.DecodeConfig(bytes.NewReader(data))
			if err != nil || int64(size.Width)*int64(size.Height) > 24_000_000 {
				return
			}
			bitmap, _ = n.DecodeBitmap(data)
		}()
	}
	if draft && state.requested && state.image == nil && !state.failed {
		card.Hidden(true)
		return false
	}
	if draft {
		width := float32(112)
		if w, h := n.ImageSize(state.image); w > 0 && h > 0 {
			width = min(width, max(48, w*min(1, 64/h)))
		}
		card.Size(width, 64)
	}
	card.Children(func() {
		frame := t.ButtonBase(ctx, state.image == nil).Label(item.Name).DimDisabled(false).
			Fill().Center().Radius(u.RadiusLG).Clip().Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("well"))
		frame.Children(func() {
			if state.image != nil {
				fit := n.Cover
				if draft {
					fit = n.ScaleDown
				}
				n.Image(ctx, state.image).Fill().Fit(fit).AccessHidden(true)
			} else {
				n.Text(ctx, item.Name).MaxWidthPercent(100).SingleLine().PaddingX(4).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if !draft && state.image != nil {
			t.Tooltip(ctx, frame, item.Name)
		}
		if frame.Clicked() && state.image != nil {
			preview := &view.attachmentPreview
			preview.open, preview.load, preview.item, preview.image = true, load, item, state.image
			preview.zoom, preview.x, preview.y = 1, 0, 0
			preview.dragging, preview.backdropPress = false, false
		}
		if decoration != nil {
			decoration(card)
		}
	})
	return true
}

func (d *desktop) chatAttachmentLightbox(ctx *n.Context, view *chatView) {
	p, t, tr := &view.attachmentPreview, d.theme, d.tr
	if !p.open {
		p.image = nil
		return
	}
	windowW, windowH := ctx.Size()
	w, h := n.ImageSize(p.image)
	stageW, stageH := max(1, windowW-96), max(1, windowH-160)
	scale := min(1, min(stageW/max(1, w), stageH/max(1, h)))
	w, h = w*scale, h*scale
	clamp := func() {
		x, y := max(0, (w*p.zoom-stageW)/2), max(0, (h*p.zoom-stageH)/2)
		p.x, p.y = max(-x, min(x, p.x)), max(-y, min(y, p.y))
	}
	adjust := func(by, anchorX, anchorY float32) {
		zoom := max(.25, min(8, p.zoom*by))
		ratio := zoom / p.zoom
		p.x = anchorX - (anchorX-p.x)*ratio
		p.y = anchorY - (anchorY-p.y)*ratio
		p.zoom = zoom
		clamp()
	}
	clamp()
	t.DialogSurface(ctx, &p.dialog, &p.open, u.DialogOptions{Title: p.item.Name}, nil, func(panel n.Element) {
		panel.Fill().Clip().Background(n.RGBA(10, 10, 10, .9))
		stage := n.Box(ctx.Key("image-stage")).Fill().Center()
		stage.HandleInput(func(event n.InputEvent) bool {
			x, y := event.X-windowW/2, event.Y-windowH/2
			onImage := x >= p.x-w*p.zoom/2 && x <= p.x+w*p.zoom/2 && y >= p.y-h*p.zoom/2 && y <= p.y+h*p.zoom/2
			switch event.Kind {
			case n.InputPointerDown:
				if event.Button != 0 {
					return false
				}
				p.backdropPress = !onImage
				if onImage && p.zoom > 1 {
					p.dragX, p.dragY, p.dragging = event.X, event.Y, true
				}
				return true
			case n.InputPointerMove:
				if p.dragging {
					dx, dy := event.X-p.dragX, event.Y-p.dragY
					p.x, p.y = p.x+dx, p.y+dy
					p.dragX, p.dragY = event.X, event.Y
					clamp()
					return true
				}
			case n.InputPointerUp:
				if event.Button == 0 {
					if p.backdropPress && !onImage && !event.Canceled {
						p.open = false
					}
					p.dragging, p.backdropPress = false, false
					return true
				}
			case n.InputZoom:
				adjust(event.Scale, x, y)
				return true
			case n.InputScroll:
				if event.Mods&n.Ctrl != 0 {
					adjust(float32(math.Exp(-float64(event.DY)*.01)), x, y)
				} else {
					p.x, p.y = p.x-event.DX, p.y-event.DY
					clamp()
				}
				return true
			}
			return false
		})
		stage.Children(func() {
			n.Image(ctx, p.image).Size(w, h).Shrink(0).Radius(u.RadiusLG).Translate(p.x, p.y).Scale(p.zoom, p.zoom).AccessHidden(true)
		})
		iconButton := func(label, icon string, disabled bool) n.Element {
			return t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon", Disabled: disabled, Children: func() {
				n.Icon(ctx, icons.Get(icon, false)).Size(16, 16)
			}}).Radius(u.RadiusFull).TextColor(n.Hex("#171717"))
		}
		n.Row(ctx).Absolute().Top(16).Right(16).Gap(8).Children(func() {
			if iconButton(tr.ChatImagePreviewDownload(), "Download01Icon", false).Background(n.Hex("#fafafa")).Clicked() {
				go d.saveChatAttachmentImage(p.item, p.load)
			}
			if iconButton(tr.ChatComposerClose(), "Cancel01Icon", false).Background(n.Hex("#fafafa")).Clicked() {
				p.open = false
			}
		})
		n.Row(ctx).Absolute().Bottom(24).LeftPercent(50).TranslatePercent(-50, 0).Padding(4).Gap(4).Radius(u.RadiusFull).Background(n.Hex("#fafafa")).Children(func() {
			if iconButton(tr.BrowserZoomOut(), "ZoomOutAreaIcon", p.zoom <= .25).Clicked() {
				adjust(.8, 0, 0)
			}
			percentage := fmt.Sprintf("%.0f%%", math.Round(float64(p.zoom)*100))
			if t.Button(ctx, u.ButtonOptions{Label: tr.BrowserResetZoom() + " " + percentage, Variant: u.ButtonGhost, Children: func() {
				n.Text(ctx, percentage).FontFeatures("tnum")
			}}).MinWidth(64).Radius(u.RadiusFull).TextColor(n.Hex("#171717")).Clicked() {
				p.zoom, p.x, p.y = 1, 0, 0
			}
			if iconButton(tr.BrowserZoomIn(), "ZoomInAreaIcon", p.zoom >= 8).Clicked() {
				adjust(1.25, 0, 0)
			}
		})
	})
}

func (d *desktop) saveChatAttachmentImage(item c.ChatAttachment, load func() ([]byte, error)) {
	data, err := load()
	if err == nil {
		var destination string
		destination, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: d.window, DefaultPath: item.Name})
		if err == nil && destination != "" {
			err = os.WriteFile(destination, data, 0600)
		}
	}
	if err != nil {
		mygo.RunOnMain(func() { d.toasts.Show(u.ToastError, d.tr.UserError(err, "userErrors.attachment"), u.ToastOptions{}) })
	}
}
