package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
)

var (
	chatSendGlyph = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 14 14"><path d="M7 11.5V2.5M7 2.5L3 6.5M7 2.5L11 6.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	chatStopGlyph = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 12 12"><rect x="2" y="2" width="8" height="8" rx="1.5" fill="currentColor"/></svg>`))
)

func (d *desktop) chatComposer(ctx *n.Context, view *chatView, interactive, focus bool) {
	t, tr := d.theme, d.tr
	composer := n.Column(ctx).Key("composer").FillWidth().MinWidth(0).Radius(u.Radius3XL)
	// Keep the editor footprint while its submitted draft may still return.
	if view.beforeSend != nil {
		composer.MinHeight(composer.LayoutBounds().H)
	}
	border := t.Tokens.Color("edge")
	if composer.FocusWithin() {
		border = t.Tokens.Color("edge-strong")
	}
	composer.Border(1, t.Tokens.Color("raised").Alpha(0))

	// The controls follow the Composer lane, which can resize independently of the window.
	width := composer.LayoutBounds().W
	measured := n.Local(composer, "width", func() float32 { return width })
	if *measured != width || width == 0 {
		*measured = width
		ctx.AnimationFrame()
	}
	composer.Children(func() {
		surface := n.Box(ctx).Key("composer-face").Absolute().Top(-1).Right(-1).Bottom(-1).Left(-1).
			ZIndex(-1).PassThrough().AccessHidden(true).Radius(u.Radius3XL).Border(1, border).
			Background(t.Tokens.Color("raised"))
		t.Tokens.Elevate(surface, "raised")
		readOnly := !interactive || view.sending || view.queueBusy || view.movingWorkspace
		presentation := view.presentedDraft()
		if view.sending {
			presentation = composerDraftPresentation{}
		}
		draft := presentation.snapshot
		if !readOnly && presentation.foldText {
			pastes := []composerPaste{newComposerPaste(draft.Text)}
			draft.Document = withComposerPastes(draft.Document, pastes)
			draft.Text = ""
			d.saveComposerDocument(view, "", draft.Document)
			d.showMessageTooLong()
			presentation = view.presentedDraft()
			draft = presentation.snapshot
		}
		editor := &view.composerRich.editor
		editor.load(draft.Text, presentation.editorDocument)
		doc := editor.doc
		d.renderChatAttachments(ctx.Key("draft-attachments"), view, view.snapshot.Thread.ID, presentation.strip, true, !readOnly)
		if menu := &view.composerMenu; menu.importing && menu.importTotal > 0 {
			n.Row(ctx.Key("attachment-progress")).FillWidth().Padding(8, 12, 0, 12).Gap(8).AlignItems(n.Center).Children(func() {
				n.Text(ctx, tr.ChatComposerUploadAttachment()).TextColor(t.Tokens.Color("muted-foreground"))
				n.Text(ctx, fmt.Sprintf("%d / %d", menu.importCompleted, menu.importTotal)).FontFeatures("tnum").Role(n.RoleStatus)
				n.Box(ctx).Grow(1)
				if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Size: "sm", Variant: u.ButtonGhost, Disabled: readOnly || menu.importCancel == nil}).Clicked() && menu.importCancel != nil {
					menu.importCancel()
				}
			})
		}
		options := d.composerEditorOptions(editor, tr.ChatPlaceholder(), tr.ChatPlaceholder(), readOnly)
		options.OnEdit = func() {
			if !readOnly && editor.doc == doc {
				d.captureRichComposerDraft(view)
			}
		}
		options.OnClipboard = func(command string) bool {
			return d.richComposerClipboard(view, editor, command, !readOnly)
		}
		options.OnKey = func(key n.Key, mods n.Modifiers) bool {
			if !interactive || editor.doc != doc {
				return true
			}
			menu := &view.composerMenu
			if !readOnly && menu.opened && menu.trigger != 0 {
				anchor, caret := doc.Selection()
				d.updateComposerTrigger(view, anchor, caret)
			}
			items := d.composerActions(view)
			menu.syncSelection(items)
			if menu.opened {
				loading, failed := menu.searchStatus()
				switch {
				case key == n.KeyEscape && mods == 0:
					menu.dismissed = doc.Text().String()
					menu.close()
					d.window.Invalidate()
					return true
				case mods == 0 && (key == n.KeyUp || key == n.KeyDown):
					if len(items) > 0 {
						step := 1
						if key == n.KeyUp {
							step = -1
						}
						menu.cursor = (menu.cursor + step + len(items)) % len(items)
						menu.selected, menu.reveal = items[menu.cursor].id, true
					}
					d.window.Invalidate()
					return true
				case mods == 0 && (key == n.KeyEnter || key == n.KeyTab):
					if key == n.KeyTab && failed {
						menu.focusRetry = true
						d.window.Invalidate()
						return true
					}
					if !readOnly && menu.cursor < len(items) {
						items[menu.cursor].selectItem()
						return true
					}
					if key == n.KeyTab || loading || failed {
						return true
					}
				default:
					if menu.trigger == 0 {
						menu.close()
						d.window.Invalidate()
					}
				}
			}
			if key == n.KeyUp && mods == 0 && !readOnly && doc.Text().Len() == 0 {
				if body := latestChatComposerText(view.history.transcript(view.snapshot).Messages); body != "" {
					doc.Insert(composerEditorText(body, nil))
					return true
				}
			}
			if d.matchesShortcut(shortcuts.ChatMode, mods, key) {
				return d.toggleChatPlan(view)
			}
			if d.matchesShortcut(shortcuts.ChatStop, mods, key) && !view.sending && (view.snapshot.Thread.Status == "running" || composerCompacting(view)) {
				d.stopChatFromComposer(view)
				return true
			}
			if key != n.KeyEnter {
				return false
			}
			if readOnly {
				return true
			}
			text := doc.Text()
			_, caret := doc.Selection()
			block := text.ParagraphStyleAt(caret)
			if mods == n.Shift && !block.CodeBlock {
				composerEditorLineBreak(doc)
				return true
			}
			if block.CodeBlock || block.List != rt.NoList || block.Quote {
				return false
			}
			if mods&n.Shift == 0 {
				d.captureRichComposerDraft(view)
				d.sendChat(view)
				return true
			}
			return true
		}
		n.Column(ctx.Key("composer-input-region")).FillWidth().Padding(12, 12, 0, 12).Children(func() {
			input := rt.EditorBase(ctx.Key("composer-input"), doc, options).
				FillWidth().Height(max(3*t.UIFontSize, min(editor.height, 256))).FocusRing(false)
			if input.FocusLeft() && draft.Dirty {
				d.flushChat(view)
			}
			if interactive && (focus || view.focusComposer) {
				view.focusComposer = false
				input.Focus()
			}
			if interactive && !readOnly && input.Focused() {
				d.loadComposerSkills(view)
				anchor, caret := editor.doc.Selection()
				d.updateComposerTrigger(view, anchor, caret)
			}
			view.composerRich.input = input
		})
		input := view.composerRich.input
		if !readOnly {
			if composer.FileDragOver() {
				surface.Border(1, t.Tokens.Color("primary"))
			}
			if paths := composer.DroppedFiles(); len(paths) > 0 {
				d.importComposerAttachments(view, paths, nil, false)
			}
		}
		n.Row(ctx).FillWidth().MinWidth(0).Padding(8).Gap(4).AlignItems(n.Center).Children(func() {
			if interactive {
				d.chatComposerActionTrigger(ctx, view, input, readOnly)
			}
			d.chatBrowserReferencePicker(ctx.Key("browser-references"), view, readOnly)
			d.chatModelPicker(ctx, view)
			d.chatAccountPicker(ctx.Key("composer-account"), view, !readOnly)
			d.chatPlanBadge(ctx, view)
			d.chatAutoAcceptPermissions(ctx, view)
			d.chatModePicker(ctx, view, width > 0 && width < 620)
			n.Box(ctx).Grow(1)
			d.chatContextMeter(ctx.Key("context-usage"), view, interactive)
			hasText := !view.sending && (strings.TrimSpace(draft.Text) != "" || presentation.strip.hasContext || presentation.strip.hasAttachments)
			stop := !view.sending && (composerCompacting(view) || view.snapshot.Thread.Status == "running" && !hasText)
			label := tr.ChatSend()
			if stop {
				label = tr.ChatStop()
			}
			action := t.MotionButton(ctx, u.MotionButtonOptions{
				Label: label, Size: "icon", Disabled: !stop && (!hasText || readOnly || composerSubmitBlocked(view)),
				Children: func() { chatComposerActionGlyph(ctx, stop) },
			}).Radius(u.RadiusFull).Shrink(0)
			if interactive && action.Clicked() {
				if stop {
					d.stopChatFromComposer(view)
				} else {
					d.sendChat(view)
				}
				input.Focus()
			}
		})
		d.chatComposerActionDrawer(ctx, view, composer, input, interactive && !readOnly)
		d.chatComposerMCPDialog(ctx, view)
	})
}

func composerSubmitBlocked(view *chatView) bool {
	thread := view.snapshot.Thread
	// A background re-check of a known-available session keeps the composer
	// usable; the Runtime still rejects a send into an occupied session.
	return view.sessionAccessPending && view.sessionAccess == "" || view.sessionAccess == "occupied" || view.sessionAccess == "account_missing" || view.composerMenu.importing || view.sending || view.queueBusy || view.movingWorkspace || (view.configuration.busy && (view.configuration.saved == nil || view.configuration.inFlight != view.configuration.desired)) ||
		view.messageEdit.draft.MessageID != "" || thread.BranchOperationID != "" ||
		thread.ComposerBlock != "" || thread.ArchivedAt != nil ||
		thread.ProviderInstanceID == nil || thread.ModelID == nil || composerCompacting(view)
}

func (d *desktop) captureChatComposerDraft(view *chatView) {
	draft := view.draft.Snapshot()
	if view.input != draft.Text {
		d.saveComposerDocument(view, view.input, core.RebaseChatDocument(draft.Text, view.input, draft.Document))
	}
}

func (d *desktop) captureRichComposerDraft(view *chatView) {
	editor := &view.composerRich.editor
	presentation := view.presentedDraft()
	draft := presentation.snapshot
	if editor.source != draft.Text {
		return
	}
	body, raw := composerEditorSnapshot(editor.doc.Text(), draft.Text, presentation.editorDocument)
	editor.saved(body, raw)
	if len(presentation.strip.PastedTexts) > 0 {
		if bytes.Equal(raw, presentation.editorDocument) {
			raw = draft.Document
		} else {
			raw = withComposerPastes(raw, presentation.strip.PastedTexts)
		}
	}
	d.saveComposerDocument(view, body, raw)
}

func (d *desktop) scheduleChatComposerSave(view *chatView) {
	if view.saveTimer != nil {
		view.saveTimer.Stop()
	}
	view.saveTimer = time.AfterFunc(180*time.Millisecond, func() { mygo.RunOnMain(func() { d.flushChat(view) }) })
	d.prewarmChat(view)
}

// prewarmChat asks the Runtime to start this Chat's Provider while the user is
// typing, so the send skips the launch. The Runtime decides whether there is
// room. Asking again well within the Runtime's one-minute warm-up keeps a
// long draft covered without a request per keystroke.
func (d *desktop) prewarmChat(view *chatView) {
	s := view.snapshot
	if d.client == nil || s == nil || s.Execution != "" || s.Thread.Status == "running" || strings.TrimSpace(view.input) == "" ||
		time.Since(view.prewarmedAt) < 20*time.Second {
		return
	}
	view.prewarmedAt = time.Now()
	id := s.Thread.ID
	go func() {
		_ = d.client.Request(context.Background(), c.ChatProviderPrewarmMethod, map[string]string{"threadId": id}, nil)
	}()
}

func (d *desktop) stopChatFromComposer(view *chatView) {
	if view.stopping {
		return
	}
	view.stopping = true
	threadID := view.snapshot.Thread.ID
	go func() {
		err := d.client.InterruptChat(context.Background(), threadID)
		mygo.RunOnMain(func() {
			view.stopping = false
			if err != nil {
				d.showChatError(err)
			}
			d.window.Invalidate()
		})
	}()
}

// Both glyphs occupy one fixed slot, so changing actions never moves the toolbar.
func chatComposerActionGlyph(ctx *n.Context, stop bool) {
	slot := n.Box(ctx).Size(16, 16).AccessHidden(true)
	last := n.Local(slot, "stop", func() bool { return stop })
	changed := *last != stop
	*last = stop
	reduce := ctx.Preferences().ReduceMotion
	spring := n.Animation{Spring: n.SpringOptions{Stiffness: 460, Damping: 30, Mass: .55}}
	slot.Children(func() {
		for _, item := range []struct {
			id   string
			show bool
			svg  *n.SVG
		}{{"send", !stop, chatSendGlyph}, {"stop", stop, chatStopGlyph}} {
			layer := n.Icon(ctx.Key(item.id), item.svg).Size(16, 16).Absolute().Top(0).Left(0)
			if reduce {
				if !item.show {
					layer.Opacity(0)
				}
				continue
			}
			if item.show {
				if changed {
					layer.Jump("y", 3)
				}
				layer.Opacity(layer.AnimateTo("opacity", 1, spring)).Translate(0, layer.AnimateTo("y", 0, spring))
				scale := layer.AnimateTo("scale", 1, spring)
				layer.Scale(scale, scale)
			} else {
				layer.Opacity(layer.AnimateTo("opacity", 0, spring)).Translate(0, layer.AnimateTo("y", -3, spring))
				scale := layer.AnimateTo("scale", .8, spring)
				layer.Scale(scale, scale)
			}
		}
	})
}
