package main

import (
	"bytes"
	"encoding/json"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/google/uuid"
)

// A paste belongs to the Chat draft. Editor tabs keep only its identity so they
// cannot modify a sent message or a later paste after the original is removed.
type composerPaste struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	preview string
}

func newComposerPaste(text string) composerPaste {
	return composerPaste{ID: uuid.NewString(), Text: text}
}

func readComposerPastes(raw json.RawMessage) []composerPaste {
	if !bytes.Contains(raw, []byte(`"pastedTexts"`)) {
		return nil
	}
	var doc struct{ PastedTexts []composerPaste }
	_ = json.Unmarshal(raw, &doc)
	return doc.PastedTexts
}

func withComposerPastes(raw json.RawMessage, pastes []composerPaste) json.RawMessage {
	doc := composerAttachmentDocument(raw)
	if len(pastes) == 0 {
		delete(doc, "pastedTexts")
	} else {
		doc["pastedTexts"], _ = json.Marshal(pastes)
	}
	result, _ := json.Marshal(doc)
	return result
}

// Append pastes after the typed body so existing inline reference offsets stay valid.
func composerSubmissionText(body string, raw json.RawMessage) (string, json.RawMessage) {
	pastes := readComposerPastes(raw)
	if len(pastes) == 0 {
		return body, raw
	}
	parts := make([]string, 0, len(pastes)+1)
	if body != "" {
		parts = append(parts, body)
	}
	for _, p := range pastes {
		if p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	return strings.Join(parts, "\n\n"), withComposerPastes(raw, nil)
}

func (d *desktop) showMessageTooLong() {
	if d.toasts != nil {
		d.toasts.Show(u.ToastWarning, d.tr.ChatComposerMessageTooLong(), u.ToastOptions{ID: "chat-message-too-long"})
	}
}

func (d *desktop) addComposerPaste(view *chatView, ed *composerEditor, text string) {
	a, b := ed.doc.Selection()
	if a != b {
		ed.doc.InsertText("")
		d.captureRichComposerDraft(view)
	}
	draft := view.draft.Snapshot()
	raw := withComposerPastes(draft.Document, append(readComposerPastes(draft.Document), newComposerPaste(text)))
	d.saveComposerDocument(view, view.input, raw)
	if body, _ := composerSubmissionText(view.input, raw); core.ChatMessageTooLong(body) {
		d.showMessageTooLong()
	}
	view.focusComposer = true
	d.window.Invalidate()
}

func pastePreview(text string) string {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	var preview strings.Builder
	for i, r := range text {
		if r == '\n' || r == '\r' || preview.Len() >= 72 {
			if i > 0 {
				preview.WriteRune('…')
			}
			break
		}
		preview.WriteRune(r)
	}
	return preview.String()
}

func (d *desktop) composerPasteCard(ctx *n.Context, view *chatView, paste composerPaste, editable bool) {
	t := d.theme
	label := d.tr.ChatComposerPastedText()
	preview := paste.preview
	card := n.Box(ctx).Shrink(0).Width(240).MaxWidth(260).Height(58).Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(t.Tokens.Color("well"))
	card.Children(func() {
		open := n.Row(ctx).Fill().Role(n.RoleButton).Focusable().Label(label+" "+preview).Padding(6, 30, 6, 8).Gap(10).AlignItems(n.Center).Cursor(t.ActionCursor(!editable))
		open.Children(func() {
			n.Box(ctx).Size(36, 36).Radius(u.RadiusMD).Center().Background(t.Tokens.Color("sunken")).Children(func() { n.Icon(ctx, icons.Get("File01Icon", false)).Size(20, 20) })
			n.Column(ctx).Grow(1).MinWidth(0).Gap(3).Children(func() {
				n.Text(ctx, preview).SingleLine()
				n.Text(ctx, label).SingleLine().TextColor(t.Tokens.Color("muted-foreground"))
			})
		})
		if editable && (open.Clicked() || open.Focused() && (open.Shortcut(0, n.KeyEnter) || open.Shortcut(0, n.KeySpace))) {
			thread := view.snapshot.Thread
			d.changeWorktreeSession(thread.WorktreeID, func(s *c.WorktreeSession) (*c.WorktreeSession, error) {
				for _, tab := range s.Tabs {
					if p, ok := tab.(*c.PastedTextTab); ok && p.ThreadID == thread.ID && p.PasteID == paste.ID {
						if !slices.Contains(s.Sidebar.TabIDs, p.ID) {
							return core.MoveWorktreeTab(s, p.ID, core.WorktreeTabMoveTarget{Kind: "sidebar"})
						}
						return core.ActivateWorktreeTab(s, p.ID)
					}
				}
				tab := &c.PastedTextTab{WorktreeTabBase: c.WorktreeTabBase{ID: uuid.NewString(), Kind: "pasted-text", Title: label + ".txt", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorktreeID: thread.WorktreeID, ThreadID: thread.ID, PasteID: paste.ID}
				return core.InsertWorktreeSidebarTab(s, tab)
			})
		}
		if editable {
			d.chatAttachmentRemove(ctx, view, card, "pastedTexts", paste.ID, label)
		}
	})
}

func (d *desktop) pastedTextTitle() string {
	return d.tr.ChatComposerPastedText() + ".txt"
}

func (d *desktop) pastedTextEditor(ctx *n.Context, tab *c.PastedTextTab) {
	view := d.chat.views[tab.ThreadID]
	if view == nil {
		view = &chatView{worktreeID: tab.WorktreeID}
		d.chat.views[tab.ThreadID] = view
		d.loadChat(tab.ThreadID, view)
	}
	if view.snapshot == nil {
		if view.loadFailed && !view.loading {
			if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
				d.loadChat(tab.ThreadID, view)
			}
		} else {
			d.theme.Spinner(ctx, d.tr.ChatLoading())
		}
		return
	}
	if view.draft == nil || view.snapshot.Thread.WorktreeID != tab.WorktreeID {
		n.Text(ctx, d.tr.ChatResponseUnavailable())
		return
	}
	presentation := view.presentedDraft()
	draft, pastes := presentation.snapshot, presentation.strip.PastedTexts
	at := slices.IndexFunc(pastes, func(p composerPaste) bool { return p.ID == tab.PasteID })
	if at < 0 {
		n.Text(ctx, d.tr.ChatResponseUnavailable())
		return
	}
	root := n.Column(ctx.Key(tab.ID)).Fill()
	type bufferState struct {
		code    *editor.State
		text    string
		version uint64
	}
	state := n.Local(root, "paste-editor", func() bufferState { return bufferState{} })
	text := pastes[at].Text
	if state.code == nil || state.text != text {
		buffer := editor.NewBuffer(text)
		state.code = &editor.State{Buffer: buffer}
		state.text, state.version = text, buffer.Version()
	}
	state.code.Font = n.Font{Family: d.theme.CodeFont, Size: d.theme.CodeFontSize}
	state.code.Theme = d.fileEditorTheme()
	title := d.pastedTextTitle()
	state.code.Label = title
	state.code.ReadOnly = view.sending || view.movingWorktree
	root.Children(func() {
		threadTitle := view.snapshot.Thread.Title
		if threadTitle == c.DefaultChatTitle {
			threadTitle = d.tr.TabsNewChat()
		}
		n.Text(ctx, threadTitle+"  ›  "+title).FillWidth().SingleLine().Padding(6, 12).TextColor(d.theme.Tokens.Color("muted-foreground"))
		input := editor.View(ctx.Key("source"), state.code).Fill().MinHeight(0)
		if state.code.Buffer.Version() != state.version && !state.code.ReadOnly {
			state.version = state.code.Buffer.Version()
			state.text = state.code.Buffer.String()
			pastes = slices.Clone(pastes)
			pastes[at].Text = state.text
			d.saveComposerDocument(view, draft.Text, withComposerPastes(draft.Document, pastes))
		}
		if d.elementShortcut(input, shortcuts.FileSave) {
			d.flushChat(view)
		}
	})
}
