package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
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
	return view.messageEdit.busy || view.composerHeld || view.sending || view.queueBusy || view.configuration.busy || thread.Status == "running" ||
		thread.ActiveTurnID != nil || thread.BranchOperationID != "" || thread.ComposerBlock != "" ||
		thread.MessageQueue != nil && len(thread.MessageQueue.Items) > 0 || len(view.snapshot.PendingInteractions) > 0
}

// chatUserMessageActions reports whether one of the actions has the focus from
// the keyboard, which shows them without hover.
func (d *desktop) chatUserMessageActions(ctx *n.Context, view *chatView, msg c.ChatMessage) (focused bool) {
	thread, tr := view.snapshot.Thread, d.tr
	if msg.Source == "agent-notification" || thread.ArchivedAt != nil || thread.IsSideChat() || view.messageEdit.draft.MessageID != "" ||
		msg.Status == "failed" && msg.TurnID == "" || slices.Contains(thread.FailedComposerMessageIDs, msg.ID) {
		return false
	}
	blocked := ""
	if d.chatMessageEditBusy(view) {
		blocked = tr.ChatBranchingStopFirst()
	} else if len(msg.EditBoundary) == 0 {
		blocked = tr.ChatBranchingUnavailable()
	}
	action := func(label, icon string) bool {
		button := d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: blocked != "",
			Children: func() { n.Icon(ctx, icons.Get(icon, false)).Size(14, 14) }})
		d.theme.Tooltip(ctx, button, cmp.Or(blocked, label))
		focused = focused || button.FocusVisible()
		return button.Clicked()
	}
	if action(tr.ChatBranchingRewind(), "Undo02Icon") {
		d.messageRewind.view, d.messageRewind.message, d.messageRewind.open = view, msg, true
	}
	if action(tr.ChatBranchingEdit(), "PencilEdit01Icon") {
		sent := view.sentText(msg)
		body, _, _ := core.ChatUserContent(sent.body)
		body, raw := joinSentText(body, sent.typed, sent.pastes)
		view.messageEdit = messageEditState{draft: c.ChatMessageEditDraft{MessageID: msg.ID, Content: body, Document: raw}, focus: true}
		d.saveMessageEdit(view, false)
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

// forkChatReply opens a new Chat that continues from one of the replies.
func (d *desktop) forkChatReply(view *chatView, params any) {
	worktree := view.snapshot.Thread.WorktreeID
	if view.messageEdit.busy || d.worktreeBusy(worktree) {
		return
	}
	view.messageEdit.busy = true
	var result c.ChatTabCreateResult
	d.enqueueWorktreeOperation(worktree, func(ctx context.Context) (*c.ChatView, error) {
		err := d.client.Request(ctx, "chat.branch.create", params, &result)
		return result.ChatView, err
	}, func(err error) {
		view.messageEdit.busy = false
		if err != nil {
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
	if state.busy || d.chatMessageEditBusy(view) || !hasMessageEditContent(state.draft) {
		return
	}
	raw, _ := json.Marshal(state.draft)
	if state.operation == "" || state.signature != string(raw) {
		state.operation, state.signature = uuid.NewString(), string(raw)
	}
	state.busy = true
	d.rewindChat(view, c.ChatRewindInput{MessageID: state.draft.MessageID, OperationID: state.operation,
		Edit: &c.ChatRewindDraft{Content: state.draft.Content, Document: state.draft.Document}}, func(err error) {
		state.busy = false
		var failed *c.RuntimeError
		if err == nil || errors.As(err, &failed) && failed.Code == c.ChatRewindSendFailed {
			// The edited message left the Chat, even if its replacement did not start.
			*state = messageEditState{}
		}
	})
}

type messageRewindState struct {
	view    *chatView
	message c.ChatMessage
	open    bool
	dialog  u.DialogState
}

func (d *desktop) messageRewindDialog(ctx *n.Context) {
	state, t, tr := &d.messageRewind, d.theme, d.tr
	title, description := tr.ChatBranchingRewindTitle(), tr.ChatBranchingRewindDescription()
	t.DialogContent(ctx, &state.dialog, &state.open, u.DialogOptions{Title: title, Description: description, CloseLabel: tr.CommonClose()}, func(n.Element) {
		t.DialogHeader(ctx).Children(func() {
			t.DialogTitle(ctx, title)
			t.DialogDescription(ctx, description)
		})
		t.DialogFooter(ctx).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.CommonCancel(), Variant: u.ButtonOutline}).Clicked() {
				state.open = false
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingRewindConfirm(), Variant: u.ButtonDestructive}).Clicked() {
				state.open = false
				d.rewindToMessage(state.view, state.message)
			}
		})
	})
}

// rewindToMessage takes a sent message back into the Composer, before what is
// already written there.
func (d *desktop) rewindToMessage(view *chatView, msg c.ChatMessage) {
	if d.chatMessageEditBusy(view) || view.draft == nil {
		d.toasts.Show(u.ToastWarning, d.tr.ChatBranchingStopFirst(), u.ToastOptions{})
		return
	}
	d.captureChatComposerDraft(view)
	view.composerHeld = true
	done := func(err error) {
		view.composerHeld = false
		if err == nil {
			d.focusRecoveredChat(view)
		}
	}
	d.runCloseWork(func() {
		err := view.draft.Flush(context.Background())
		mygo.RunOnMain(func() {
			if err != nil {
				done(err)
				d.chatDraftSaveFailed(view, err)
				d.window.Invalidate()
				return
			}
			draft := view.draft.Snapshot()
			content, document := core.FoldChatPastes(msg.Content, msg.Document)
			content, _, _ = core.ChatUserContent(content)
			content, document = core.PrependChatDraft(content, document, draft.Text, draft.Document)
			d.rewindChat(view, c.ChatRewindInput{MessageID: msg.ID, OperationID: uuid.NewString(), ExpectedDraftRevision: draft.Revision,
				Draft: &c.ChatRewindDraft{Content: content, Document: document}}, done)
		})
	})
	d.window.Invalidate()
}

// rewindChat takes the Chat back to before a message, then calls done on the
// main thread, before the Chat shows the result.
func (d *desktop) rewindChat(view *chatView, input c.ChatRewindInput, done func(error)) {
	input.ThreadID = view.snapshot.Thread.ID
	go func() {
		var result c.ChatThreadSnapshot
		err := d.client.Request(context.Background(), c.ChatRewindMethod, input, &result)
		mygo.RunOnMain(func() {
			done(err)
			if err != nil {
				d.showChatError(err)
			} else {
				d.acceptChat(view, &result)
			}
			d.window.Invalidate()
		})
	}()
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
