package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

// Grouped annotations claim their own images without altering the stored document.
type annotationAttachmentGroup struct {
	items, otherContexts []c.ChatFileContext
	images               map[string]c.ChatAttachment
	otherImages          []c.ChatAttachment
}

func groupAnnotationAttachments(strip composerAttachmentStrip) *annotationAttachmentGroup {
	if !slices.ContainsFunc(strip.Contexts, func(item c.ChatFileContext) bool { return item.BrowserAnnotation != nil }) {
		return nil
	}
	g := &annotationAttachmentGroup{images: make(map[string]c.ChatAttachment)}
	for _, item := range strip.Contexts {
		if a := item.BrowserAnnotation; a != nil {
			g.items = append(g.items, item)
			if a.ImageID != "" {
				g.images[a.ImageID] = c.ChatAttachment{}
			}
		} else {
			g.otherContexts = append(g.otherContexts, item)
		}
	}
	for _, im := range strip.Images {
		if _, ok := g.images[im.ID]; ok {
			g.images[im.ID] = im
		} else {
			g.otherImages = append(g.otherImages, im)
		}
	}
	return g
}

func (d *desktop) annotationChip(ctx *n.Context, view *chatView, thread string, g *annotationAttachmentGroup, editable bool, showDetails func(c.ChatFileContext)) {
	t, tr := d.theme, d.tr
	messageEdit := view.messageEdit.rendering
	chip := n.Row(ctx)
	type editor struct {
		dialog      u.DialogState
		open        bool
		id, comment string
	}
	state := n.Local(chip, "annotation-comment", func() editor { return editor{} })
	o := annotationChipOptions{details: showDetails, side: u.SheetTop, image: func(rc *n.Context, a *c.ChatBrowserAnnotation) {
		im := g.images[a.ImageID]
		if im.ID == "" {
			return
		}
		if showDetails != nil {
			d.chatAttachmentImage(rc.Key(im.ID), view, thread, im, false, nil)
		} else {
			d.chatPreviewImage(rc.Key(im.ID), view, im, false, func() ([]byte, error) { return d.readChatAttachmentImage(view.worktreeID, thread, im) }, nil, true, chatAttachmentCacheKey(view.worktreeID, thread, im))
		}
	}}
	if editable {
		o.clear = func() { d.clearDraftAnnotations(view, messageEdit) }
		o.remove = func(id string) { d.removeChatAttachment(view, "contexts", id) }
		o.includeDetails = func(include bool) { d.includeDraftAnnotationDetails(view, messageEdit, include) }
		o.edit = func(item c.ChatFileContext) {
			if messageEdit {
				state.id, state.comment, state.open = item.ID, item.BrowserAnnotation.Comment, true
			} else {
				d.editDraftAnnotation(view, item)
			}
		}
	}
	d.annotationListChip(ctx, chip, g.items, o)
	if messageEdit {
		c := ctx.Key("edit-comment")
		t.DialogContent(c, &state.dialog, &state.open, u.DialogOptions{
			Title: tr.ChatComposerEditAnnotation(), CloseLabel: tr.ChatComposerCancelAnnotationEdit(),
		}, func(n.Element) {
			t.Textarea(c.Key(state.id), &state.comment, u.FieldOptions{Label: tr.ChatComposerEditAnnotation()}).FillWidth().Lines(3, 9).MaxLength(16384).AutoFocus()
			if t.Button(c, u.ButtonOptions{Label: tr.ChatComposerSaveAnnotationEdit(), Size: "sm", Variant: u.ButtonOutline, Disabled: !editable}).Clicked() {
				d.updateMessageEditAnnotation(view, state.id, state.comment)
				state.open = false
			}
		})
	}
}

const annotationChipHeight = 30

// annotationChipOptions is how the owner of a list of annotations shows and
// changes them. A nil action is not offered.
type annotationChipOptions struct {
	side    u.SheetSide
	image   func(*n.Context, *c.ChatBrowserAnnotation)
	details func(c.ChatFileContext)
	edit    func(c.ChatFileContext)
	remove  func(id string)
	clear   func()
	// includeDetails changes whether the agent also gets the page details.
	includeDetails func(bool)
}

// annotationsIncludeDetails reports the choice made for a list as a whole,
// which an annotation added to it follows.
func annotationsIncludeDetails(items []c.ChatFileContext) bool {
	return slices.ContainsFunc(items, func(item c.ChatFileContext) bool {
		return item.BrowserAnnotation != nil && item.BrowserAnnotation.IncludeDetails
	})
}

// sameAnnotation ignores the list's own choice, which can change while one
// of its annotations is edited.
func sameAnnotation(a, b *c.ChatBrowserAnnotation) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.IncludeDetails, y.IncludeDetails = false, false
	return reflect.DeepEqual(x, y)
}

func (d *desktop) includeDraftAnnotationDetails(view *chatView, messageEdit, include bool) {
	raw := view.messageEdit.draft.Document
	if !messageEdit {
		raw = view.draft.ViewSnapshot().Document
	}
	fields := composerAttachmentDocument(raw)
	var contexts []map[string]json.RawMessage
	if json.Unmarshal(fields["contexts"], &contexts) != nil {
		return
	}
	for _, item := range contexts {
		var annotation map[string]json.RawMessage
		if json.Unmarshal(item["browserAnnotation"], &annotation) != nil || annotation == nil {
			continue
		}
		delete(annotation, "includeDetails")
		if include {
			annotation["includeDetails"] = json.RawMessage("true")
		}
		item["browserAnnotation"], _ = json.Marshal(annotation)
	}
	fields["contexts"], _ = json.Marshal(contexts)
	next, _ := json.Marshal(fields)
	if messageEdit {
		view.messageEdit.draft.Document = next
		d.saveMessageEdit(view, false)
		return
	}
	d.saveComposerDocument(view, view.input, next)
}

// annotationListChip makes chip count annotations and open a card that lists them.
func (d *desktop) annotationListChip(ctx *n.Context, chip n.Element, items []c.ChatFileContext, o annotationChipOptions) {
	t, tr := d.theme, d.tr
	label := tr.ChatComposerWebAnnotations(len(items))
	chip.Height(annotationChipHeight).PaddingX(4).Gap(2).AlignItems(n.Center).Radius(u.RadiusLG).
		Background(t.Tokens.Color("raised")).Border(1, t.Tokens.Color("edge"))
	if chip.Hovered() {
		chip.Background(t.Tokens.Color("state-hover"))
	}
	type picker struct {
		card u.HoverCardState
		list n.ListState
		open bool
	}
	state := n.Local(chip, "annotations", func() picker { return picker{} })
	action := func(rc *n.Context, label, icon string) bool {
		return t.Button(rc, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", MutedForeground: true,
			Children: func() { n.Icon(rc, icons.Get(icon, false)).Size(14, 14) },
		}).Clicked()
	}
	cleared := false
	chip.Children(func() {
		// Keep the trigger and clear action as siblings so a click has one owner.
		triggerCtx := ctx.Key("trigger")
		trigger := t.ButtonBase(triggerCtx, false).Label(label).Height(24).AlignItems(n.Center).
			Gap(5).PaddingX(4).Radius(u.RadiusLG).Expanded(state.open).Children(func() {
			n.Icon(triggerCtx, icons.Get("CursorMagicSelection04Icon", false)).Size(14, 14)
			n.Text(triggerCtx, label).SingleLine().FontSize(t.CaptionFontSize()).FontFeatures("tnum")
		})
		if o.clear != nil {
			clearCtx := ctx.Key("clear")
			clear := t.ButtonBase(clearCtx, false).Label(tr.ChatComposerRemoveAllAnnotations()).
				Size(24, 24).Center().Radius(u.RadiusLG).TextColor(t.Tokens.Color("muted-foreground"))
			if clear.Hovered() || clear.FocusVisible() {
				clear.TextColor(t.Tokens.Color("foreground"))
			}
			clear.Children(func() { n.Icon(clearCtx, icons.Get("Cancel01Icon", false)).Size(14, 14) })
			if clear.Clicked() {
				cleared = true
				o.clear()
				return
			}
		}
		if trigger.Clicked() {
			state.open = true
		}
	})
	if cleared {
		return
	}
	width, _ := ctx.Size()
	t.HoverCard(ctx, &state.card, chip, &state.open, u.HoverCardOptions{
		Label: label, Width: min(368, width-16), Side: o.side, AlignStart: true, OpenDelay: 150 * time.Millisecond, CloseDelay: 200 * time.Millisecond,
		KeepOpen: chip.FocusWithin(),
	}, func(panel n.Element) {
		panel.Padding(6)
		const height = 56
		n.List(ctx, &state.list, len(items)).FillWidth().Height(float32(min(len(items), 5) * height)).ItemKey(func(i int) any { return items[i].ID }).Rows(func(row n.ListRow) {
			item, rc := items[row.Index], row.Context
			a := item.BrowserAnnotation
			n.Row(rc).Height(height).FillWidth().AlignItems(n.Center).PaddingX(6).Gap(4).Children(func() {
				o.image(rc, a)
				content := func() {
					n.Column(rc).MinWidth(0).Grow(1).Gap(6).Children(func() {
						d.annotationTarget(rc, a)
						if a.Comment != "" {
							n.Text(rc, a.Comment).SingleLine()
						}
					})
				}
				if o.details != nil {
					details := tr.ChatFileLinkViewPreview()
					if a.Comment != "" {
						details = a.Comment
					} else if a.TargetLabel != "" {
						details = a.TargetLabel
					}
					trigger := t.ButtonBase(rc.Key("details"), false).Label(details).MinWidth(0).Grow(1).
						AlignItems(n.Center).Radius(u.RadiusLG).Children(content)
					if trigger.Clicked() {
						state.open = false
						o.details(item)
					}
				} else {
					content()
				}
				if o.edit != nil && action(rc.Key("edit"), tr.ChatComposerEditAnnotation(), "Edit02Icon") {
					state.open = false
					o.edit(item)
				}
				if o.remove != nil && action(rc.Key("remove"), tr.ChatComposerRemoveAnnotation(), "Delete02Icon") {
					o.remove(item.ID)
				}
			})
		})
		if o.includeDetails != nil && slices.ContainsFunc(items, func(item c.ChatFileContext) bool {
			return bytes.Contains(item.BrowserAnnotation.Selection, []byte(`"details":`))
		}) {
			fc := ctx.Key("page-details")
			n.Row(fc).FillWidth().Height(34).PaddingX(6).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(fc, tr.AnnotationPageDetails()).Grow(1).MinWidth(0).SingleLine().FontSize(t.CaptionFontSize())
				include := annotationsIncludeDetails(items)
				if t.Switch(fc, &include, u.SwitchOptions{Label: tr.AnnotationPageDetails(), Small: true}).Changed() {
					o.includeDetails(include)
				}
			})
		}
	})
}

func (d *desktop) annotationTarget(ctx *n.Context, a *c.ChatBrowserAnnotation) {
	t := d.theme
	var targets []c.BrowserAnnotationTarget
	err := json.Unmarshal(a.Selection, &targets)
	if err != nil || len(targets) == 0 || targets[0].Kind == "region" {
		label := a.TargetLabel
		if err == nil && len(targets) == 0 && a.ImageID != "" {
			label = d.tr.AnnotationDrawingLabel()
		}
		n.Text(ctx, label).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		return
	}
	target := targets[0]
	kind := target.Tag
	if kind == "" {
		kind = target.Role
	}
	if kind == "" {
		n.Text(ctx, a.TargetLabel).SingleLine().FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		return
	}
	n.Row(ctx).MinWidth(0).Gap(6).AlignItems(n.Center).Children(func() {
		code := t.InlineCodeSpan(kind)
		code.Size = t.CaptionFontSize()
		code.Color = t.Tokens.Color("foreground")
		n.RichText(ctx, code).MaxWidthPercent(45).MinWidth(0).MaxLines(1)
		if target.Name != "" {
			n.Text(ctx, target.Name).Grow(1).MinWidth(0).SingleLine().
				FontSize(t.CaptionFontSize()).TextColor(t.Tokens.Color("muted-foreground"))
		}
	})
}

// Remove the annotations and their images in one draft revision.
func (d *desktop) clearDraftAnnotations(view *chatView, messageEdit bool) {
	var raw json.RawMessage
	if messageEdit {
		raw = view.messageEdit.draft.Document
	} else {
		raw = view.draft.ViewSnapshot().Document
	}
	doc := core.ReadChatDocument("", raw)
	images := make(map[string]bool)
	var removed []c.ChatFileContext
	for _, item := range doc.Contexts {
		if a := item.BrowserAnnotation; a != nil {
			removed = append(removed, item)
			if a.ImageID != "" {
				images[a.ImageID] = true
			}
		}
	}
	if len(removed) == 0 {
		return
	}
	fields := composerAttachmentDocument(raw)
	var contexts []json.RawMessage
	if json.Unmarshal(fields["contexts"], &contexts) != nil {
		return
	}
	contexts = slices.DeleteFunc(contexts, func(entry json.RawMessage) bool {
		var item c.ChatFileContext
		return json.Unmarshal(entry, &item) == nil && item.BrowserAnnotation != nil
	})
	fields["contexts"], _ = json.Marshal(contexts)
	if len(images) > 0 {
		var attachments []json.RawMessage
		if json.Unmarshal(fields["images"], &attachments) == nil {
			attachments = slices.DeleteFunc(attachments, func(entry json.RawMessage) bool {
				var im c.ChatAttachment
				return json.Unmarshal(entry, &im) == nil && images[im.ID]
			})
			fields["images"], _ = json.Marshal(attachments)
		}
	}
	next, _ := json.Marshal(fields)
	if messageEdit {
		view.messageEdit.draft.Document = next
		d.saveMessageEdit(view, false)
		return
	}
	d.saveComposerDocument(view, view.input, next)
	d.flushChat(view)
}
