package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

type nativeMessageEdit struct {
	MessageID string          `json:"messageId"`
	Content   string          `json:"content"`
	Document  json.RawMessage `json:"document,omitempty"`
}

type messageEditState struct {
	draft                          nativeMessageEdit
	focus, busy, saving, rendering bool
	pendingCancel, pendingRun      bool
	operation, signature           string
	editor                         composerEditor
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

func (d *desktop) chatUserMessageActions(ctx *n.Context, view *chatView, msg c.ChatMessage) {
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
		if t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs", Disabled: busy || len(msg.EditBoundary) == 0,
			Children: func() { n.Icon(ctx, icons.Get("PencilEdit01Icon", false)).Size(14, 14) }}), label).Clicked() {
			body, _, wrapped := core.ChatUserContent(msg.Content)
			raw := msg.Document
			if wrapped {
				raw = nil
			}
			view.messageEdit = messageEditState{draft: nativeMessageEdit{msg.ID, body, raw}, focus: true}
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
				n.Text(ctx, fmt.Sprintf("%d / %d", at+1, len(v.Choices))).FontFeatures("tnum").FontSize(t.UIFontSize - 2)
			}
			label, glyph := tr.ChatBranchingPrevious(), "ArrowLeft01Icon"
			if delta == 1 {
				label, glyph = tr.ChatBranchingNext(), "ArrowRight01Icon"
			}
			index := at + delta
			if t.Tooltip(ctx, t.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Size: "icon-xs",
				Disabled: busy || view.messageEdit.draft.MessageID != "" || index < 0 || index >= len(v.Choices),
				Children: func() { n.Icon(ctx, icons.Get(glyph, false)).Size(14, 14) }}), label).Clicked() {
				d.changeChatVersion(view, "chat.version.select", map[string]string{"threadId": msg.ThreadID, "variantThreadId": v.Choices[index], "messageKey": key})
			}
		}
	}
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
	state.saving = true
	draft := state.draft
	var value *nativeMessageEdit
	if !cancel {
		value = &draft
	}
	thread := view.snapshot.Thread.ID
	go func() {
		var result c.ChatThreadSnapshot
		err := d.client.Request(context.Background(), "chat.editDraft.update", map[string]any{"threadId": thread, "draft": value}, &result)
		mygo.RunOnMain(func() {
			state.saving = false
			if err != nil {
				view.failure = err
				if state.draft.MessageID == draft.MessageID && state.focus {
					state.draft = nativeMessageEdit{}
				}
			} else {
				d.acceptChat(view, &result)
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
	}()
}

func (d *desktop) changeChatVersion(view *chatView, method string, params any) {
	workspace := view.snapshot.Thread.WorkspaceID
	if view.messageEdit.busy || d.workspaceUnavailable(workspace) {
		return
	}
	view.messageEdit.busy = true
	var result c.ChatTabCreateResult
	d.enqueueWorkspaceOperation(workspace, func(ctx context.Context) (*c.WorkspaceSession, error) {
		err := d.client.Request(ctx, method, params, &result)
		return result.WorkspaceSession, err
	}, func(err error) {
		view.messageEdit.busy = false
		if err != nil {
			view.failure = err
		} else if result.WorkspaceSession != nil {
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

func hasMessageEditContent(draft nativeMessageEdit) bool {
	return strings.TrimSpace(draft.Content) != "" || hasComposerAttachments(draft.Document) ||
		len(core.ReadChatDocument(draft.Content, draft.Document).Contexts) > 0
}

func (d *desktop) chatUserMessageEditor(ctx *n.Context, view *chatView) {
	state, t, tr := &view.messageEdit, d.theme, d.tr
	n.Column(ctx.Key("message-editor")).FillWidth().MinHeight(112).Padding(12).Gap(12).Radius(22).Background(t.Tokens.Color("state-active")).Children(func() {
		state.rendering = true
		d.chatAttachments(ctx.Key("edit-attachments"), view, view.snapshot.Thread.ID, state.draft.Content, state.draft.Document, false, !state.busy)
		state.rendering = false
		state.editor.load(state.draft.Content, state.draft.Document)
		doc := state.editor.doc
		options := d.composerEditorOptions(&state.editor, tr.ChatBranchingEdit(), "", state.busy)
		options.OnEdit = func() {
			if !state.busy && state.editor.doc == doc {
				body, raw := composerEditorSnapshot(doc.Text(), state.draft.Content, state.draft.Document)
				state.editor.saved(body, raw)
				if body != state.draft.Content || string(raw) != string(state.draft.Document) {
					state.draft.Content, state.draft.Document = body, raw
					d.saveMessageEdit(view, false)
				}
			}
		}
		options.OnClipboard = func(command string) bool {
			return composerEditorClipboard(&state.editor, view.snapshot.Thread.WorkspaceID, command, !state.busy, nil)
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
		input := rt.EditorBase(ctx.Key("message-edit"), doc, options).FillWidth().Height(max(48, state.editor.height)).FocusRing(false)
		if state.focus {
			state.focus = false
			input.Focus()
		}
		n.Row(ctx).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingAttach(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: state.busy,
				Children: func() { n.Icon(ctx, icons.Get("Attachment01Icon", false)).Size(16, 16) }}).Clicked() {
				d.attachToMessageEdit(view)
			}
			n.Box(ctx).Grow(1)
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingCancel(), Variant: u.ButtonOutline, Size: "sm", Disabled: state.busy}).Radius(12).Background(n.Transparent).NoShadow().Clicked() {
				d.saveMessageEdit(view, true)
			}
			run := t.Button(ctx, u.ButtonOptions{Label: tr.ChatBranchingRun(), Size: "sm", Disabled: state.busy || !hasMessageEditContent(state.draft)}).Radius(12).TextColor(t.Tokens.Color("background"))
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

func (d *desktop) attachToMessageEdit(view *chatView) {
	state := &view.messageEdit
	state.busy = true
	thread, message := view.snapshot.Thread.ID, state.draft.MessageID
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.window, Title: d.tr.ChatBranchingAttach(), Multiple: true})
		var imported []c.ChatAttachment
		for _, path := range paths {
			if err != nil {
				break
			}
			data, readErr := readComposerAttachment(path)
			if readErr != nil {
				err = readErr
				break
			}
			var item c.ChatAttachment
			err = d.client.Request(context.Background(), "chat.attachments.importNative", c.ChatNativeAttachmentImport{ThreadID: thread, Name: filepath.Base(path), Data: data}, &item)
			if err == nil {
				imported = append(imported, item)
			}
		}
		mygo.RunOnMain(func() {
			if state.draft.MessageID != message {
				return
			}
			state.busy = false
			if err != nil {
				view.failure = err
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
