package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"maps"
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
	sentPastes                 []composerPaste // of a message, in its text
	Contexts                   []c.ChatFileContext
	annotationGroup            *annotationAttachmentGroup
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
	doc.hasContext = slices.ContainsFunc(doc.Contexts, func(item c.ChatFileContext) bool {
		return item.Kind == "file" || item.Kind == "browser" || item.Kind == c.ChatContextChat || item.Kind == c.ChatContextPlugin
	})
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

func (p composerDraftPresentation) hasSendableContent() bool {
	return strings.TrimSpace(p.snapshot.Text) != "" || p.strip.hasContext || p.strip.hasAttachments
}

func (view *chatView) presentedDraft() composerDraftPresentation {
	snapshot := view.draft.ViewSnapshot()
	p := &view.presentation
	changed := p.owner != view.draft || p.snapshot.DocumentGeneration != snapshot.DocumentGeneration
	if changed {
		p.owner = view.draft
		p.strip = parseAttachmentStrip(snapshot.Text, snapshot.Document)
		p.strip.annotationGroup = groupAnnotationAttachments(p.strip)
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
	} else if p.strip.hasContext && p.snapshot.Text != snapshot.Text && (strings.Contains(snapshot.Text, "@") || strings.Contains(p.snapshot.Text, "@")) {
		// Inline ranges (including legacy inferred ranges) depend on the text.
		contexts := parseAttachmentStrip(snapshot.Text, p.editorDocument).Contexts
		if !slices.EqualFunc(p.strip.Contexts, contexts, func(a, b c.ChatFileContext) bool { return a.ID == b.ID }) {
			p.strip.Contexts = contexts
			p.strip.annotationGroup = groupAnnotationAttachments(p.strip)
		}
	}
	if changed || p.snapshot.Text != snapshot.Text {
		p.foldText = core.ChatMessageTooLong(snapshot.Text) && len(p.strip.PastedTexts) == 0 && len(core.ReadChatDocument(snapshot.Text, p.editorDocument).Inline) == 0
	}
	p.snapshot = snapshot
	return view.presentation
}

// Imported Codex rows created before image references were recorded still carry
// their attachment envelope. Only projected messages have a native session identity.
func (d *desktop) chatUserAttachments(ctx *n.Context, view *chatView, message c.ChatMessage, fallback []string) {
	doc := parseAttachmentStrip(message.Content, message.Document)
	doc.sentPastes = view.sentText(message).pastes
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
	group := groupAnnotationAttachments(doc)
	if group != nil {
		doc.Contexts, doc.Images = group.otherContexts, group.otherImages
		// An image represented by a marked preview needs no second attachment card.
		for _, image := range group.images {
			if image.Name != "" && !slices.ContainsFunc(doc.Images, func(other c.ChatAttachment) bool { return other.Name == image.Name }) {
				fallback = slices.DeleteFunc(slices.Clone(fallback), func(name string) bool { return name == image.Name })
				doc.historyNames = slices.DeleteFunc(slices.Clone(doc.historyNames), func(name string) bool { return name == image.Name })
			}
		}
	}
	d.renderChatAttachments(ctx.Key("ordinary-attachments"), view, message.ThreadID, doc, false, false, fallback...)
	if group != nil {
		d.sentAnnotations(ctx.Key("annotations"), view, message, group)
	}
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
	group := doc.annotationGroup
	if group != nil {
		doc.Images, doc.Contexts = group.otherImages, group.otherContexts
	}
	if draft && view != nil {
		// Keep only the cards the draft still has, and their pictures.
		maps.DeleteFunc(view.draftImages, func(id string, _ chatDraftImage) bool {
			return !slices.ContainsFunc(doc.Images, func(item c.ChatAttachment) bool { return item.ID == id })
		})
	}
	known := map[string]bool{}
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
	otherCards := len(doc.Files) + len(doc.Contexts) + len(names) + len(doc.PastedTexts) + len(doc.sentPastes) + len(doc.historyNames) + len(doc.historyFiles)
	if group != nil {
		otherCards++
	}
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
		for _, paste := range doc.sentPastes {
			d.sentPasteCard(ctx.Key(paste.ID), view, paste, editable)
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
			}, nil, false, input)
		}
		for _, item := range doc.Images {
			if d.chatAttachmentImage(ctx.Key(item.ID), view, thread, item, draft, func(card n.Element) {
				if editable {
					d.chatAttachmentRemove(ctx, view, card, "images", item.ID, item.Name)
				}
			}) {
				visible = true
			}
		}
		for _, item := range doc.Files {
			d.chatAttachmentFile(ctx.Key(item.ID), view, thread, item, draft, editable)
		}
		if group != nil {
			d.annotationChip(ctx.Key(thread), view, thread, group, editable, nil)
		}
		for _, item := range doc.Contexts {
			d.chatAttachmentContext(ctx.Key(item.ID), view, item, draft, editable)
		}
		strip.Hidden(draft && !visible)
	})
}

// attachmentSourceCheck is how long a card trusts what it knows of its file.
const attachmentSourceCheck = 2 * time.Second

// attachmentSource is what a card knows of the file its attachment refers to.
type attachmentSource struct {
	known, missing bool
	version        string // of the contents; empty for a copy the Chat keeps
}

// chatAttachmentSource looks at the attachment's file, which the person can
// move, delete or edit. A mounted card looks again as the window rebuilds.
func (d *desktop) chatAttachmentSource(card n.Element, worktree, thread string, item c.ChatAttachment) attachmentSource {
	if item.ID == "" || d.client == nil || !d.chatWorktreeIsLocal(worktree) {
		return attachmentSource{known: true}
	}
	type check struct {
		at      time.Time
		running bool
	}
	state := n.Local(card, "source", func() check { return check{} })
	key := chatAttachmentImageKey{worktree: worktree, thread: thread, id: item.ID}
	if !state.running && time.Since(state.at) > attachmentSourceCheck {
		state.running = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var file c.ChatAttachmentState
			err := d.client.Request(ctx, c.ChatAttachmentStateMethod, c.ChatImageReadInput{ThreadID: thread, WorktreeID: worktree, Image: item}, &file)
			mygo.RunOnMain(func() {
				state.running, state.at = false, time.Now()
				next := d.chat.images.sources[key]
				next.known = true
				if err == nil {
					next.missing, next.version = !file.Available, file.Version
				}
				if d.chat.images.setSource(key, next) {
					d.window.Invalidate()
				}
			})
		}()
	}
	return d.chat.images.sources[key]
}

func (d *desktop) chatAttachmentFile(ctx *n.Context, view *chatView, thread string, item c.ChatAttachment, draft, editable bool) {
	t := d.theme
	card := n.Row(ctx).Height(48).MaxWidth(288).Shrink(0).PaddingX(12).Gap(8).AlignItems(n.Center).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("sunken"))
	iconSize := float32(16)
	if draft {
		w, _ := ctx.Size()
		card.Height(64).Width(min(256, max(100, w-64))).Padding(0, 40, 0, 12).Background(t.Tokens.Color("well"))
		iconSize = 20
	}
	if d.chatAttachmentSource(card, view.worktreeID, thread, item).missing {
		if !draft {
			card.Width(160)
		}
		card.Label(item.Name)
		t.Tooltip(ctx, card, item.Name)
		card.Children(func() {
			if editable {
				d.chatAttachmentRemove(ctx, view, card, "files", item.ID, item.Name)
			}
		})
		return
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
		card.Height(28).Radius(u.RadiusSM).Gap(4).Padding(0, 4, 0, 10)
	}
	card.Children(func() {
		if !draft {
			switch {
			case item.Kind == "file" && item.PathKind == "directory":
				n.Icon(ctx, icons.Get("Folder01Icon", false)).Size(16, 16).Shrink(0)
			case item.Kind == "file":
				fileicons.Draw(ctx, item.Label, t.Tokens.Dark)
			case item.Kind == c.ChatContextChat:
				n.Icon(ctx, icons.Get(chatReferenceIcon, false)).Size(16, 16).Shrink(0)
			case item.Kind == c.ChatContextPlugin:
				mark, brand := d.pluginGlyph(item.PluginID, t.Tokens.Color("foreground"))
				n.Icon(ctx, mark).Size(16, 16).Shrink(0).TextColor(brand)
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
	switch key {
	case "contexts":
		variant = u.ButtonGhost
	case "images":
		iconSize = 10
	}
	button := t.Button(ctx, u.ButtonOptions{Label: d.tr.ChatComposerRemove() + " " + name, Variant: variant, Size: "icon-xs", Children: func() {
		n.Icon(ctx, icons.Get("Cancel01Icon", false)).Size(iconSize, iconSize)
	}}).Radius(24 / 2.0).Shrink(0)
	switch key {
	case "images":
		// Reserve room in the scrolling strip for the button outside narrow thumbnails.
		card.Margin(0, 6, 0, 4)
		visible := !ctx.Preferences().Hover() || card.Hovered() || button.Hovered() || button.FocusVisible()
		button.Size(18, 18).Absolute().Top(-4).Right(-9).ZIndex(1).
			HitTest(func(float32, float32, n.Rect) bool { return visible })
		if !visible {
			button.Opacity(0)
		}
	case "contexts":
	default:
		target := float32(0)
		if !ctx.Preferences().Hover() || card.Hovered() || button.FocusVisible() {
			target = 1
		}
		button.Absolute().Top(4).Right(4).HitTest(func(float32, float32, n.Rect) bool { return target > 0 }).
			Opacity(button.AnimateTo("remove", target, n.Animation{Duration: 150 * time.Millisecond}))
	}
	if button.Clicked() {
		d.removeChatAttachment(view, key, id)
	}
}

func (d *desktop) removeChatAttachment(view *chatView, key, id string) {
	editing := view.messageEdit.draft.MessageID != "" && view.messageEdit.rendering
	var rawDocument json.RawMessage
	if editing && key == sentPasteKey {
		d.removeEditedPaste(view, id)
		return
	}
	if editing {
		rawDocument = view.messageEdit.draft.Document
	} else {
		rawDocument = view.draft.Snapshot().Document
	}
	raw := withoutComposerAttachment(rawDocument, key, id)
	if raw == nil {
		return
	}
	if editing {
		view.messageEdit.draft.Document = raw
		d.saveMessageEdit(view, false)
		return
	}
	view.draft.Set(view.input, raw)
	view.focusComposer = true
	d.flushChat(view)
}

func withoutComposerAttachment(rawDocument json.RawMessage, key, id string) json.RawMessage {
	doc := composerAttachmentDocument(rawDocument)
	var entries []json.RawMessage
	if json.Unmarshal(doc[key], &entries) != nil {
		return nil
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
		return nil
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
	return raw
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
	return d.chatImagePreviewCard(ctx, view, item, draft, func() ([]byte, error) { return d.readChatAttachmentImage(worktree, thread, item) }, decoration, chatImageCardOptions{
		cache:  chatAttachmentCacheKey(worktree, thread, item),
		source: func(card n.Element) attachmentSource { return d.chatAttachmentSource(card, worktree, thread, item) },
	})
}

// chatPreviewImage reports whether the card participates in the attachment strip.
func (d *desktop) chatPreviewImage(ctx *n.Context, view *chatView, item c.ChatAttachment, draft bool, load func() ([]byte, error), decoration func(n.Element), passive bool, cache any) bool {
	return d.chatImagePreviewCard(ctx, view, item, draft, load, decoration, chatImageCardOptions{passive: passive, cache: cache})
}

type chatImageCardOptions struct {
	passive       bool
	toolThumbnail bool
	hideTooltip   bool
	activate      bool
	// cache identifies immutable image bytes, so a card the timeline
	// mounts again reuses the decoded bitmap instead of reading and
	// decoding the image again. Nil leaves the card uncached.
	cache any
	// source reports on the image's file: the card is blank without one and
	// reads a new version. Nil is for an image that does not depend on a file.
	source func(card n.Element) attachmentSource
}

// chatAttachmentImageKey identifies a stored attachment's bytes.
type chatAttachmentImageKey struct {
	worktree, thread, id string
	// large is the decode a generated image shows at, beyond an attachment card's.
	large bool
	// version tells the contents of the person's own file apart.
	version string
}

const (
	// Cards show at most 112×64 DIPs; the thumbnail covers them at 2×.
	chatImageThumbnailSide = 256
	chatImageCacheBytes    = 32 << 20
	chatImageCacheEntries  = 256
)

type chatImageCacheEntry struct {
	bitmap *n.Bitmap
	bytes  int
	used   uint64
}

// chatImageCache keeps recently decoded transcript images on the main
// thread, bounded by their decoded size.
type chatImageCache struct {
	entries map[any]*chatImageCacheEntry
	bytes   int
	clock   uint64
	// sources outlives the cards, so one mounted again finds its picture.
	sources map[chatAttachmentImageKey]attachmentSource
}

// setSource reports whether the attachment's file changed.
func (cache *chatImageCache) setSource(key chatAttachmentImageKey, source attachmentSource) bool {
	if cache.sources[key] == source {
		return false
	}
	if cache.sources == nil {
		cache.sources = map[chatAttachmentImageKey]attachmentSource{}
	}
	cache.sources[key] = source
	return true
}

func (cache *chatImageCache) get(key any) *n.Bitmap {
	entry := cache.entries[key]
	if entry == nil {
		return nil
	}
	cache.clock++
	entry.used = cache.clock
	return entry.bitmap
}

// dropThread releases the thumbnails of a Chat whose view closed.
func (cache *chatImageCache) dropThread(thread string) {
	maps.DeleteFunc(cache.sources, func(key chatAttachmentImageKey, _ attachmentSource) bool { return key.thread == thread })
	for key, entry := range cache.entries {
		var owner string
		switch key := key.(type) {
		case chatAttachmentImageKey:
			owner = key.thread
		case c.CodexHistoryImageRead:
			owner = key.ThreadID
		}
		if owner == thread {
			delete(cache.entries, key)
			cache.bytes -= entry.bytes
		}
	}
}

func (cache *chatImageCache) put(key any, bitmap *n.Bitmap) {
	w, h := bitmap.Size()
	size := w * h * 4
	if size > chatImageCacheBytes/4 {
		return
	}
	if cache.entries == nil {
		cache.entries = make(map[any]*chatImageCacheEntry)
	}
	if previous := cache.entries[key]; previous != nil {
		cache.bytes -= previous.bytes
	}
	cache.clock++
	cache.entries[key] = &chatImageCacheEntry{bitmap: bitmap, bytes: size, used: cache.clock}
	cache.bytes += size
	for cache.bytes > chatImageCacheBytes || len(cache.entries) > chatImageCacheEntries {
		var oldestKey any
		var oldest *chatImageCacheEntry
		for key, entry := range cache.entries {
			if oldest == nil || entry.used < oldest.used {
				oldestKey, oldest = key, entry
			}
		}
		delete(cache.entries, oldestKey)
		cache.bytes -= oldest.bytes
	}
}

func (d *desktop) chatImagePreviewCard(ctx *n.Context, view *chatView, item c.ChatAttachment, draft bool, load func() ([]byte, error), decoration func(n.Element), opts chatImageCardOptions) bool {
	t := d.theme
	card := n.Box(ctx).Size(48, 48).Shrink(0)
	type preview struct {
		image     n.ImageSource
		requested bool
		failed    bool
		missing   bool
		version   string
	}
	state := n.Local(card, "image", func() preview { return preview{} })
	if opts.toolThumbnail {
		card.Size(64, 26)
	}
	source := attachmentSource{known: true}
	if opts.source != nil {
		source = opts.source(card)
	}
	missing := source.missing
	if key, ok := opts.cache.(chatAttachmentImageKey); ok {
		key.version = source.version
		opts.cache = key
	}
	if state.version != source.version {
		// The old picture shows until the new one is read.
		state.version, state.requested, state.failed = source.version, false, false
	}
	if missing {
		// The file is read again if it comes back.
		*state = preview{missing: true, version: source.version}
	} else if state.missing {
		*state = preview{version: source.version}
	}
	if source.known && !missing && !state.requested && opts.cache != nil {
		if bitmap := d.chat.images.get(opts.cache); bitmap != nil {
			state.requested, state.image = true, bitmap
		}
	}
	if source.known && !missing && !state.requested && d.client != nil && (!opts.toolThumbnail || card.InView() && !ctx.WindowHidden()) {
		state.requested = true
		go func() {
			var bitmap *n.Bitmap
			defer func() {
				mygo.RunOnMain(func() {
					if state.version != source.version {
						return
					}
					state.image = nil
					if bitmap != nil {
						state.image = bitmap
						if opts.cache != nil {
							d.chat.images.put(opts.cache, bitmap)
						}
					}
					state.failed = bitmap == nil
					if d.window != nil {
						d.window.Invalidate()
					}
				})
			}()
			data, err := load()
			if err != nil {
				return
			}
			bitmap = decodeChatImage(data, chatImageThumbnailSide)
		}()
	}
	if draft && (state.requested || !source.known) && state.image == nil && !state.failed {
		card.Hidden(true)
		return false
	}
	if draft {
		width := float32(112)
		if w, h := n.ImageSize(state.image); w > 0 && h > 0 {
			width = min(width, max(48, w*min(1, 64/h)))
		}
		card.Size(width, 64)
		if view != nil && state.image != nil {
			// A sent picture flies from its card (launchSendFlight).
			if view.draftImages == nil {
				view.draftImages = map[string]chatDraftImage{}
			}
			view.draftImages[item.ID] = chatDraftImage{rect: card.LayoutBounds(), image: state.image}
		}
	}
	card.Children(func() {
		if opts.passive {
			card.Size(38, 32).Radius(u.RadiusLG).Clip().Background(t.Tokens.Color("well"))
			if state.image != nil {
				n.Image(ctx, state.image).Fill().Fit(n.Cover).AccessHidden(true)
			}
			return
		}
		if opts.toolThumbnail && state.image == nil {
			if state.failed {
				label := d.tr.ChatResponseImageUnavailable()
				text := n.Text(ctx, label).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
				t.TooltipIfTruncated(ctx, text, text, label)
			}
			return
		}
		frame := t.ButtonBase(ctx, state.image == nil).Label(item.Name).DimDisabled(false).
			Fill().Center().Radius(u.RadiusLG).Clip().Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("well"))
		fit := n.Cover
		if draft || opts.toolThumbnail {
			fit = n.ScaleDown
		}
		frame.Children(func() {
			if state.image != nil {
				n.Image(ctx, state.image).Fill().Fit(fit).AccessHidden(true)
			} else if !missing {
				n.Text(ctx, item.Name).MaxWidthPercent(100).SingleLine().PaddingX(4).FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
			}
		})
		if !draft && !opts.toolThumbnail && !opts.hideTooltip && (state.image != nil || missing) {
			t.Tooltip(ctx, frame, item.Name)
		}
		if state.image != nil && view != nil {
			if view.attachmentPreview.Source(ctx, state, frame, state.image, fit, u.RadiusLG) {
				frame.Opacity(0)
			}
		}
		if (frame.Clicked() || opts.activate) && state.image != nil {
			d.openImageLightbox(&view.attachmentPreview, u.ImageLightboxItem{Key: state, Title: item.Name, Thumbnail: state.image, Load: load, Save: func() { go d.saveChatAttachmentImage(item, load) }}, false)
		}
		if decoration != nil {
			decoration(card)
		}
	})
	return true
}

// decodeChatImage decodes an image no longer than side pixels, or returns nil
// for one that is unreadable or too large to decode.
func decodeChatImage(data []byte, side int) *n.Bitmap {
	size, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(size.Width)*int64(size.Height) > 24_000_000 {
		return nil
	}
	bitmap, _ := n.DecodeBitmapScaled(data, side)
	return bitmap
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
		mygo.RunOnMain(func() { d.toastError(d.tr.ErrorTitlesSaveImage(), err, "userErrors.attachment") })
	}
}

func chatAttachmentCacheKey(worktree, thread string, item c.ChatAttachment) any {
	if item.ID == "" {
		return nil
	}
	return chatAttachmentImageKey{worktree: worktree, thread: thread, id: item.ID}
}
