package main

import (
	"bytes"
	"context"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"strings"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
)

var (
	chatSendGlyph = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24"><path d="M14 4.75H16.25A5 5 0 0 1 16.25 14.75H2.75M7 10.5L2.75 14.75L7 19" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	chatStopGlyph = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 12 12"><rect x="2" y="2" width="8" height="8" rx="1.5" fill="currentColor"/></svg>`))
)

func (d *desktop) chatComposer(ctx *n.Context, view *chatView, interactive, focus bool) {
	t, tr := d.theme, d.tr
	composer := n.Column(ctx.Key("composer:" + view.snapshot.Thread.ID)).FillWidth().MinWidth(0).Radius(u.Radius2XL)
	composer.OnUnmount(func() { view.history.recall.pending = false })
	border := t.Tokens.Color("edge")
	if composer.FocusWithin() {
		border = t.Tokens.Color("edge-strong")
	}
	composer.Border(1, t.Tokens.Color("raised").Alpha(0))

	// The controls follow the Composer lane, which can resize independently of the window.
	view.composerBox = composer.LayoutBounds()
	width := view.composerBox.W
	measured := n.Local(composer, "width", func() float32 { return width })
	if *measured != width || width == 0 {
		*measured = width
		ctx.AnimationFrame()
	}
	composer.Children(func() {
		surface := n.Box(ctx).Key("composer-face").Absolute().Top(-1).Right(-1).Bottom(-1).Left(-1).
			ZIndex(-1).PassThrough().AccessHidden(true).Radius(u.Radius2XL).Border(1, border).
			Background(t.Tokens.Color("raised"))
		t.Tokens.Elevate(surface, "raised")
		readOnly := !interactive || view.sending || view.queueBusy || view.composerHeld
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
		if r := &view.history.recall; r.doc != nil && !r.matches(view) {
			*r = composerRecall{}
		}
		d.renderChatAttachments(ctx.Key("draft-attachments"), view, view.snapshot.Thread.ID, presentation.strip, true, !readOnly)
		if run := view.composerMenu.imports; run != nil && run.name != "" {
			n.Row(ctx.Key("draft-import")).FillWidth().Padding(12, 12, 0, 12).Children(func() { d.attachmentImportCard(ctx, run) })
		}
		suggestion, placeholder := "", tr.ChatPlaceholder()
		if interactive && !readOnly && doc.Text().Len() == 0 && !presentation.hasSendableContent() {
			if suggestion = d.composerSuggestion(view); suggestion != "" {
				placeholder = view.suggestion.fitComposer(ctx, t, view.composerText.W)
			}
		}
		options := d.composerEditorOptions(editor, tr.ChatPlaceholder(), placeholder, readOnly)
		options.OnEdit = func() {
			if !readOnly && editor.doc == doc {
				view.composerTyped = true
				d.dismissSuggestion(view)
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
				pathPending := menu.trigger == '@' && loading
				switch {
				case key == n.KeyEscape && mods == 0:
					menu.dismissed = doc.Text().String()
					menu.close()
					d.window.Invalidate()
					return true
				case mods == 0 && (key == n.KeyUp || key == n.KeyDown):
					if len(items) > 0 && !pathPending {
						step := 1
						if key == n.KeyUp {
							step = -1
						}
						menu.cursor = (menu.cursor + step + len(items)) % len(items)
						menu.selected, menu.reveal = items[menu.cursor].id, true
						menu.keyboardScrollUntil = time.Now().Add(time.Second)
					}
					d.window.Invalidate()
					return true
				case mods == 0 && (key == n.KeyEnter || key == n.KeyTab):
					if key == n.KeyTab && failed {
						menu.focusRetry = true
						d.window.Invalidate()
						return true
					}
					if !readOnly && menu.cursor < len(items) && !pathPending {
						item := items[menu.cursor]
						if key == n.KeyTab && item.open != nil {
							item.open()
						} else {
							item.selectItem()
						}
						return true
					}
					if key == n.KeyTab || loading || failed {
						return true
					}
				case mods == 0 && key == n.KeyRight && !readOnly && len(menu.steps) > 0 && !pathPending && menu.cursor < len(items) && items[menu.cursor].open != nil:
					items[menu.cursor].open()
					return true
				case mods == 0 && (key == n.KeyLeft || key == n.KeyBackspace) && !readOnly && len(menu.steps) > 0 && menu.query == "":
					d.closeComposerStep(view)
					return true
				case mods == 0 && key == n.KeyLeft && menu.switchCategory(-1), mods == 0 && key == n.KeyRight && menu.switchCategory(1):
					d.window.Invalidate()
					return true
				default:
					if menu.trigger == 0 {
						menu.close()
						d.window.Invalidate()
					}
				}
			}
			if mods == 0 && !readOnly && (key == n.KeyUp || key == n.KeyDown) && d.browseComposerHistory(view, key == n.KeyUp) {
				return true
			}
			if suggestion != "" && mods == 0 && (key == n.KeyTab || key == n.KeyRight) && doc.Text().Len() == 0 {
				doc.InsertText(suggestion)
				return true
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
			switch mods {
			case 0:
				d.captureRichComposerDraft(view)
				d.sendChat(view)
			case n.Cmd:
				d.captureRichComposerDraft(view)
				d.submitChat(view, c.ChatSendQueue)
			}
			return true
		}
		// Attach on the left, send on the right, as in messaging apps. A single
		// line centers between the buttons; longer input grows upward and the
		// buttons stay on its last line.
		line := t.UIFontSize * composerLineHeight
		const pad, button = float32(6), float32(32)
		inset := (button - line) / 2
		// The input follows its content up to 256 points, then scrolls. Growth
		// applies at once so fast typing never draws past the border; only
		// shrinking animates, and making room for a suggestion nobody typed.
		want := max(line, min(editor.height, 256))
		if suggestion != "" {
			want = max(want, line*float32(view.suggestion.lines))
		}
		previous := n.Local(composer, "input-target", func() float32 { return want })
		if want > *previous && suggestion == "" {
			composer.Jump("input-height", want)
		}
		*previous = want
		height := composer.AnimateTo("input-height", want, t.Tokens.Animation("motion-base", "easing-standard"))
		var input n.Element
		n.Row(ctx.Key("composer-row")).FillWidth().MinWidth(0).Padding(pad).Gap(pad).AlignItems(n.End).Children(func() {
			n.Box(ctx.Key("composer-plus")).Size(button, button).Shrink(0).AlignItems(n.Center).Justify(n.Center).Children(func() {
				if interactive {
					d.chatComposerActionTrigger(ctx, view, readOnly)
				}
			})
			n.Column(ctx.Key("composer-input-region")).Grow(1).MinWidth(0).PaddingY(inset).Children(func() {
				// The editor paints scrolled lines past its own bounds and would
				// widen to an unbroken CJK run; the box bounds and clips it.
				clip := n.Box(ctx.Key("composer-input-clip")).FillWidth().MinWidth(0).Height(height).Clip()
				view.composerText = clip.LayoutBounds()
				view.composerLine = line
				if strip := presentation.strip; !strip.hasAttachments && !strip.hasContext && view.composerText.H > 0 && view.composerBox.H > 0 {
					// What the Composer shows besides its text and attachments.
					view.composerChrome = view.composerBox.H - view.composerText.H
				}
				clip.Children(func() {
					input = rt.EditorBase(ctx.Key("composer-input"), doc, options).
						FillWidth().MinWidth(0).Height(height).FocusRing(false)
					if suggestion != "" {
						d.composerSuggestionKey(ctx, view, line)
					}
					d.composerStepPlaceholder(ctx, view, line)
				})
				if input.FocusLeft() && draft.Dirty {
					d.flushChat(view)
				}
				if interactive && (focus || view.focusComposer) {
					view.focusComposer = false
					input.Focus()
				}
				// Deliver a pending Up only to the editor that requested it.
				if r := &view.history.recall; r.pending {
					switch {
					case readOnly || !input.Focused() || view.composerMenu.opened || view.history.failed:
						r.pending = false
					case !view.history.loading:
						d.browseComposerHistory(view, true)
						ctx.Invalidate()
					}
				}
				if interactive && !readOnly && input.Focused() {
					d.loadComposerSkills(view)
					anchor, caret := editor.doc.Selection()
					d.updateComposerTrigger(view, anchor, caret)
				}
				view.composerRich.input = input
			})
			hasText := !view.sending && presentation.hasSendableContent()
			stop := !view.sending && (composerCompacting(view) || view.snapshot.Thread.Status == "running" && !hasText)
			label := tr.ChatSend()
			if stop {
				label = tr.ChatStop()
			}
			action := t.MotionButton(ctx, u.MotionButtonOptions{
				Label: label, Size: "icon", Disabled: !stop && (!hasText || readOnly || composerSubmitBlocked(view)),
				Children: func() { chatComposerActionGlyph(ctx, stop) },
			}).Size(button, button).Radius(button / 2).Shrink(0)
			if interactive && action.Clicked() {
				if stop {
					d.stopChatFromComposer(view)
				} else {
					d.sendChat(view)
				}
				view.focusComposer = true
			}
		})
		if !readOnly {
			if composer.FileDragOver() {
				surface.Border(1, t.Tokens.Color("primary"))
			}
			if paths := composer.DroppedFiles(); len(paths) > 0 {
				d.importComposerAttachments(view, paths, nil, false)
			}
		}
		d.chatComposerActionDrawer(ctx, view, composer, input, interactive && !readOnly)
		d.chatComposerMCPDialog(ctx, view)
	})
	// Where the Chat runs sits under the Composer's left edge; its
	// configuration under the right edge.
	n.Row(ctx.Key("composer-footer")).FillWidth().MinWidth(0).Padding(2, 4, 0, 4).Gap(4).AlignItems(n.Center).Children(func() {
		d.chatComposerContextPickers(ctx, view, width)
		n.Box(ctx).Grow(1).MinWidth(8)
		if view.snapshot.Thread.SideMode != c.ChatSideModeReadOnly {
			if d.chatConfigurationLoading(view) {
				d.chatConfigurationSkeletons(ctx)
			} else {
				d.chatPlanBadge(ctx, view)
				d.chatModelPicker(ctx, view, composerNarrow(width))
				d.chatAutoAcceptPermissions(ctx, view)
				d.chatModePicker(ctx, view, composerNarrow(width))
			}
		}
		d.chatContextMeter(ctx.Key("context-usage"), view, interactive)
	})
}

func composerSubmitBlocked(view *chatView) bool {
	thread := view.snapshot.Thread
	// A background re-check of a known-available session keeps the composer
	// usable; the Runtime still rejects a send into an occupied session.
	return view.hostLost || view.sessionAccessPending && view.sessionAccess == "" || view.sessionAccess == "occupied" || view.sessionAccess == "account_missing" || view.composerMenu.importing || view.sending || view.queueBusy || view.composerHeld || view.checkout.saving || (view.configuration.busy && (view.configuration.saved == nil || view.configuration.inFlight != view.configuration.desired)) ||
		view.messageEdit.draft.MessageID != "" ||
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
				d.showChatError(d.tr.ErrorTitlesStopReply(), err)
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
