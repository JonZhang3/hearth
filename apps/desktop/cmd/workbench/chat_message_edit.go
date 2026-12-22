package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

// messageEditLines is how far the editor of a sent message grows.
const messageEditLines = 10

type messageEditState struct {
	draft                          c.ChatMessageEditDraft
	base                           json.RawMessage
	writeDone                      chan struct{}
	saveError                      error
	failedCancel                   bool
	focus, busy, saving, rendering bool
	pendingCancel, pendingRun      bool
	operation, signature           string
	editor                         composerEditor
	sent                           sentChatText // draft, apart from its pasted blocks
	imports                        *attachmentImport
}

// typed is the draft's own text. Its pasted blocks stay out of the rich editor,
// which would rewrite their Markdown.
func (s *messageEditState) typed() sentChatText {
	if s.sent.content != s.draft.Content || !bytes.Equal(s.sent.document, s.draft.Document) {
		s.sent = splitSentText(s.draft.Content, s.draft.Document)
	}
	return s.sent
}

func joinSentText(body string, typed json.RawMessage, pastes []composerPaste) (string, json.RawMessage) {
	if len(pastes) == 0 {
		return body, typed
	}
	return composerSubmissionText(body, withComposerPastes(typed, pastes))
}

func (d *desktop) removeEditedPaste(view *chatView, id string) {
	state := &view.messageEdit
	sent := state.typed()
	pastes := slices.DeleteFunc(slices.Clone(sent.pastes), func(p composerPaste) bool { return p.ID == id })
	state.draft.Content, state.draft.Document = joinSentText(sent.body, sent.typed, pastes)
	d.saveMessageEdit(view, false)
}

func chatMessageEditing(view *chatView, message string) bool {
	return message != "" && view.messageEdit.draft.MessageID == message
}

func (d *desktop) chatMessageEditBusy(view *chatView) bool {
	thread := view.snapshot.Thread
	return view.messageEdit.busy || view.sending || view.queueBusy || view.configuration.busy || thread.Status == "running" ||
		thread.ActiveTurnID != nil || thread.BranchOperationID != "" || thread.ComposerBlock != "" ||
		thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 || len(view.snapshot.PendingInteractions) > 0
}

// chatUserMessageActions reports whether one of the actions has the focus from
// the keyboard, which shows them without hover.
func (d *desktop) chatUserMessageActions(ctx *n.Context, view *chatView, msg c.ChatMessage) (focused bool) {
	t, tr := d.theme, d.tr
	busy := d.chatMessageEditBusy(view)
	latest := slices.IndexFunc(view.snapshot.Messages, func(m c.ChatMessage) bool { return m.ID == msg.ID })
	eligible := latest >= 0 && !slices.ContainsFunc(view.snapshot.Messages[latest+1:], func(m c.ChatMessage) bool {
		return m.Role == "user" && m.Source != "agent-notification" && (m.Status != "failed" || m.TurnID != "") &&
			!slices.Contains(view.snapshot.Thread.FailedComposerMessageIDs, m.ID)
	})
	if eligible && msg.Source != "agent-notification" && view.snapshot.Thread.ArchivedAt == nil && view.messageEdit.draft.MessageID == "" &&
		(msg.Status != "failed" || msg.TurnID != "") && !slices.Contains(view.snapshot.Thread.FailedComposerMessageIDs, msg.ID) {
		label := tr.ChatBranchingEdit()
		if busy {
			label = tr.ChatBranchingStopFirst()
		}
		edit := t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy || len(msg.EditBoundary) == 0,
			Children: func() { n.Icon(ctx, icons.Get("PencilEdit01Icon", false)).Size(14, 14) }}), label)
		focused = edit.FocusVisible()
		if edit.Clicked() {
			sent := view.sentText(msg)
			body, _, _ := core.ChatUserContent(sent.body)
			body, raw := joinSentText(body, sent.typed, sent.pastes)
			view.messageEdit = messageEditState{draft: c.ChatMessageEditDraft{MessageID: msg.ID, Content: body, Document: raw}, focus: true}
			d.saveMessageEdit(view, false)
		}
	}
	var versions []struct {
		MessageKey, CurrentThreadID string
		Choices                     []string
	}
	_ = json.Unmarshal(view.snapshot.Versions, &versions)
	key := msg.VersionKey
	if key == "" {
		key = msg.ID
	}
	for _, v := range versions {
		if v.MessageKey != key {
			continue
		}
		at := slices.Index(v.Choices, v.CurrentThreadID)
		if at < 0 {
			continue
		}
		for _, delta := range []int{-1, 1} {
			if delta == 1 {
				n.Text(ctx, fmt.Sprintf("%d / %d", at+1, len(v.Choices))).FontFeatures("tnum").FontSize(t.CaptionFontSize())
			}
			label, glyph := tr.ChatBranchingPrevious(), "ArrowLeft01Icon"
			if delta == 1 {
				label, glyph = tr.ChatBranchingNext(), "ArrowRight01Icon"
			}
			index := at + delta
			step := t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs",
				Disabled: busy || view.messageEdit.draft.MessageID != "" || index < 0 || index >= len(v.Choices),
				Children: func() { n.Icon(ctx, icons.Get(glyph, false)).Size(14, 14) }}), label)
			focused = focused || step.FocusVisible()
			if step.Clicked() {
				d.changeChatVersion(view, "chat.version.select", map[string]string{"threadId": msg.ThreadID, "variantThreadId": v.Choices[index], "messageKey": key})
			}
		}
	}
	return focused
}

func chatDraftConflict(err error) bool {
	var conflict *c.RuntimeError
	return errors.As(err, &conflict) && conflict.Code == "CHAT_DRAFT_REVISION_CONFLICT"
}

func (d *desktop) saveMessageEdit(view *chatView, cancel bool) {
	state := &view.messageEdit
	if state.busy {
		return
	}
	if state.saving {
		if cancel {
			state.pendingCancel = true
		}
		return
	}
	if cancel && chatDraftConflict(state.saveError) {
		// Discard only this editor's stale copy. The newer durable draft belongs to its writer.
		*state = messageEditState{}
		d.loadChat(view.snapshot.Thread.ID, view)
		return
	}
	state.saving = true
	state.saveError = nil
	done := make(chan struct{})
	state.writeDone = done
	expected := state.base
	draft := state.draft
	var value *c.ChatMessageEditDraft
	if !cancel {
		value = &draft
	}
	thread := view.snapshot.Thread.ID
	d.runCloseWork(func() {
		var result c.ChatThreadSnapshot
		err := d.client.Request(context.Background(), "chat.editDraft.update", c.ChatEditDraftUpdateInput{ThreadID: thread, Draft: value, ExpectedDraft: expected}, &result)
		mygo.RunOnMain(func() {
			defer close(done)
			state.writeDone, state.saveError = nil, err
			if err != nil {
				state.saving, state.failedCancel = false, cancel
				d.showChatError(err)
				if d.quitRequest != nil {
					d.cancelApplicationClose(err)
				}
			} else {
				state.base, _ = json.Marshal(value)
				d.acceptChat(view, &result)
				state.saving = false
				if cancel {
					*state = messageEditState{}
				}
				if !cancel && !state.pendingCancel && (state.draft.Content != draft.Content || string(state.draft.Document) != string(draft.Document)) {
					d.saveMessageEdit(view, false)
				}
			}
			if state.pendingCancel {
				state.pendingCancel = false
				d.saveMessageEdit(view, true)
			} else if state.pendingRun && !state.saving {
				state.pendingRun = false
				if err == nil {
					d.runMessageEdit(view)
				}
			}
			d.window.Invalidate()
		})
	})
}

func (d *desktop) changeChatVersion(view *chatView, method string, params any) {
	worktree := view.snapshot.Thread.WorktreeID
	if view.messageEdit.busy || d.worktreeBusy(worktree) {
		return
	}
	view.messageEdit.busy = true
	var result c.ChatTabCreateResult
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		err := d.client.Request(ctx, method, params, &result)
		return result.ChatView, err
	}, func(err error) {
		view.messageEdit.busy = false
		if err != nil {
			var rejected *c.RuntimeError
			if errors.As(err, &rejected) && rejected.Code == "CHAT_EDIT_START_FAILED" {
				view.messageEdit.operation = ""
			}
			d.showChatError(err)
		} else if result.ChatView != nil {
			view.messageEdit = messageEditState{}
			if result.Snapshot != nil {
				if target := d.chat.views[result.Snapshot.Thread.ID]; target != nil {
					d.acceptChat(target, result.Snapshot)
				}
			}
		}
	})
}

func (d *desktop) runMessageEdit(view *chatView) {
	state := &view.messageEdit
	if state.saveError != nil {
		if !chatDraftConflict(state.saveError) && !state.failedCancel {
			state.pendingRun = true
			d.saveMessageEdit(view, false)
		}
		return
	}
	if state.saving {
		state.pendingRun = true
		return
	}
	if state.busy || d.chatMessageEditBusy(view) || !hasMessageEditContent(state.draft) || d.data.Session == nil {
		return
	}
	var tab string
	for _, item := range d.data.Session.Tabs {
		if chat, ok := item.(*c.ChatTab); ok && chat.ThreadID == view.snapshot.Thread.ID {
			tab = chat.ID
			break
		}
	}
	if tab == "" {
		return
	}
	raw, _ := json.Marshal(state.draft)
	if state.operation == "" || state.signature != string(raw) {
		state.operation, state.signature = uuid.NewString(), string(raw)
	}
	d.changeChatVersion(view, "chat.branch.create", map[string]any{"threadId": view.snapshot.Thread.ID, "messageId": state.draft.MessageID,
		"operationId": state.operation, "tabId": tab, "edit": state.draft})
}

func hasMessageEditContent(draft c.ChatMessageEditDraft) bool {
	return strings.TrimSpace(draft.Content) != "" || hasComposerAttachments(draft.Document) ||
		len(core.ReadChatDocument(draft.Content, draft.Document).Contexts) > 0
}

func (d *desktop) chatUserMessageEditor(ctx *n.Context, view *chatView) {
	state, t, tr := &view.messageEdit, d.theme, d.tr
	n.Column(ctx.Key("message-editor")).FillWidth().MinHeight(112).Padding(12).Gap(12).Radius(u.Radius3XL).Background(t.Tokens.Color("state-active")).Children(func() {
		attachments := parseAttachmentStrip(state.draft.Content, state.draft.Document)
		attachments.annotationGroup = groupAnnotationAttachments(attachments)
		attachments.sentPastes = state.typed().pastes
		state.rendering = true
		d.renderChatAttachments(ctx.Key("edit-attachments").Key(state.draft.MessageID), view, view.snapshot.Thread.ID, attachments, false, !state.busy)
		state.rendering = false
		d.attachmentImportCard(ctx.Key("edit-import"), state.imports)
		sent := state.typed()
		state.editor.load(sent.body, sent.typed)
		doc := state.editor.doc
		options := d.composerEditorOptions(&state.editor, tr.ChatBranchingEdit(), "", state.busy)
		options.OnEdit = func() {
			if !state.busy && state.editor.doc == doc {
				sent := state.typed()
				body, raw := composerEditorSnapshot(doc.Text(), sent.body, sent.typed)
				state.editor.saved(body, raw)
				if body != sent.body || string(raw) != string(sent.typed) {
					state.draft.Content, state.draft.Document = joinSentText(body, raw, sent.pastes)
					d.saveMessageEdit(view, false)
				}
			}
		}
		options.OnClipboard = func(command string) bool {
			return composerEditorClipboard(&state.editor, view.snapshot.Thread.WorktreeID, command, !state.busy, nil, nil)
		}
		options.OnKey = func(key n.Key, mods n.Modifiers) bool {
			if state.busy || state.editor.doc != doc {
				return true
			}
			if key == n.KeyEscape && mods == 0 {
				d.saveMessageEdit(view, true)
				return true
			}
			if key != n.KeyEnter {
				return false
			}
			_, caret := doc.Selection()
			block := doc.Text().ParagraphStyleAt(caret)
			if mods == n.Shift && !block.CodeBlock {
				composerEditorLineBreak(doc)
				return true
			}
			if block.CodeBlock || block.List != rt.NoList || block.Quote || mods != 0 {
				return false
			}
			d.runMessageEdit(view)
			return true
		}
		// The input follows its content up to ten lines, then scrolls. The box
		// clips the scrolled lines the editor paints past its bounds.
		height := max(48, min(state.editor.height, t.UIFontSize*1.5*messageEditLines))
		n.Box(ctx.Key("message-edit-clip")).FillWidth().MinWidth(0).Height(height).Clip().Children(func() {
			input := rt.EditorBase(ctx.Key("message-edit"), doc, options).FillWidth().MinWidth(0).Height(height).FocusRing(false)
			if state.focus {
				state.focus = false
				input.Focus()
			}
		})
		n.Row(ctx).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingAttach(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: state.busy,
				Children: func() { n.Icon(ctx, icons.Get("Attachment01Icon", false)).Size(16, 16) }}).Clicked() {
				d.attachToMessageEdit(view)
			}
			n.Box(ctx).Grow(1)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingCancel(), Variant: u.ButtonOutline, Size: "sm", Disabled: state.busy}).Radius(u.RadiusXL).Background(n.Transparent).NoShadow().Clicked() {
				d.saveMessageEdit(view, true)
			}
			run := t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingRun(), Size: "sm", Disabled: state.busy || !hasMessageEditContent(state.draft)}).Radius(u.RadiusXL).TextColor(t.Tokens.Color("background"))
			fill := t.Tokens.Color("foreground")
			if run.Hovered() {
				fill = fill.Alpha(.9)
			}
			if run.Background(fill).Clicked() {
				d.runMessageEdit(view)
			}
		})
	})
}

func (d *desktop) updateMessageEditAnnotation(view *chatView, id, comment string) {
	fields := composerAttachmentDocument(view.messageEdit.draft.Document)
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
		view.messageEdit.draft.Document, _ = json.Marshal(fields)
		d.saveMessageEdit(view, false)
		return
	}
}

func (d *desktop) attachToMessageEdit(view *chatView) {
	state := &view.messageEdit
	run := newAttachmentImport()
	state.busy, state.imports = true, run
	thread, message, document := view.snapshot.Thread.ID, state.draft.MessageID, state.draft.Document
	batch := c.ChatAttachmentBatch{ThreadID: thread, BatchID: uuid.NewString()}
	owned := func() bool { return d.chat.views[thread] == view && state.draft.MessageID == message }
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ChatBranchingAttach(), Multiple: true})
		var imported []c.ChatAttachment
		if err == nil && len(paths) > 0 {
			imported, err = d.importAttachments(run, batch, document, paths, nil)
			if err == nil {
				batch.Commit, err = browserOnMain(run.ctx, func() (bool, error) { return owned(), nil })
			}
			if finishErr := d.client.Request(context.Background(), "chat.attachments.finishBatch", batch, nil); finishErr != nil || !batch.Commit {
				imported, err = nil, errors.Join(err, finishErr)
			}
		}
		mygo.RunOnMain(func() {
			run.cancel()
			if !owned() {
				return
			}
			state.busy, state.imports = false, nil
			if err != nil && !errors.Is(err, context.Canceled) {
				d.showChatError(err)
			}
			fields := composerAttachmentDocument(state.draft.Document)
			for _, item := range imported {
				field := "files"
				if c.ChatImageAttachment(item.MimeType) {
					field = "images"
				}
				var list []c.ChatAttachment
				_ = json.Unmarshal(fields[field], &list)
				if field == "images" && len(list) >= c.ChatDraftImageLimit {
					continue
				}
				fields[field], _ = json.Marshal(append(list, item))
			}
			if len(imported) > 0 {
				state.draft.Document, _ = json.Marshal(fields)
				d.saveMessageEdit(view, false)
			}
			state.focus = true
			d.window.Invalidate()
		})
	}()
}
