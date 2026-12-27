package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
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

// Append pastes after the typed body so existing inline reference offsets stay
// valid. The document records where each lies, so the message shows it apart.
func composerSubmissionText(body string, raw json.RawMessage) (string, json.RawMessage) {
	pastes := readComposerPastes(raw)
	if len(pastes) == 0 {
		return body, raw
	}
	doc := core.ReadChatDocument(body, withComposerPastes(raw, nil))
	var text strings.Builder
	text.WriteString(body)
	units := core.UTF16Length(body)
	for _, p := range pastes {
		if p.Text == "" {
			continue
		}
		if units > 0 {
			text.WriteString("\n\n")
			units += 2
		}
		start := units
		text.WriteString(p.Text)
		units += core.UTF16Length(p.Text)
		doc.Pasted = append(doc.Pasted, core.ChatPastedRange{ID: p.ID, Start: start, End: units})
	}
	return text.String(), doc.Encode()
}

// sentChatText is a sent message's typed text, apart from its pasted blocks.
type sentChatText struct {
	content  string
	document json.RawMessage
	body     string
	typed    json.RawMessage // the document of body
	pastes   []composerPaste
}

// sentText splits a message once, however often its row is built.
func (view *chatView) sentText(message c.ChatMessage) sentChatText {
	if message.Role != "user" || !bytes.Contains(message.Document, []byte(`"pastedRanges"`)) {
		return sentChatText{body: message.Content, typed: message.Document}
	}
	if sent, ok := view.sentTexts[message.ID]; ok && sent.content == message.Content && bytes.Equal(sent.document, message.Document) {
		return sent
	}
	sent := splitSentText(message.Content, message.Document)
	if view.sentTexts == nil {
		view.sentTexts = map[string]sentChatText{}
	}
	view.sentTexts[message.ID] = sent
	return sent
}

func splitSentText(content string, document json.RawMessage) sentChatText {
	sent := sentChatText{content: content, document: document}
	var pastes []core.ChatPastedText
	sent.body, sent.typed, pastes = core.SplitChatPastes(content, document)
	for _, p := range pastes {
		sent.pastes = append(sent.pastes, composerPaste{ID: p.ID, Text: p.Text, preview: sentPastePreview(p.Text)})
	}
	return sent
}

// sentPastePreview runs the block's first lines together on one line.
func sentPastePreview(text string) string {
	const limit = 120
	count := 0
	for i := range text {
		if count == limit*2 {
			text = text[:i]
			break
		}
		count++
	}
	preview := []rune(strings.Join(strings.Fields(text), " "))
	return string(preview[:min(len(preview), limit)])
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
		if editable && pasteCardOpened(open) {
			d.openPastedText(view, paste.ID)
		}
		if editable {
			d.chatAttachmentRemove(ctx, view, card, "pastedTexts", paste.ID, label)
		}
	})
}

func pasteCardOpened(card n.Element) bool {
	return card.Clicked() || card.Focused() && (card.Shortcut(0, n.KeyEnter) || card.Shortcut(0, n.KeySpace))
}

// sentPasteKey names a sent message's pasted blocks in its document.
const sentPasteKey = "pastedRanges"

// sentPasteCard is a pasted block of a sent message, which opens to read. A
// message being edited can drop it.
func (d *desktop) sentPasteCard(ctx *n.Context, view *chatView, paste composerPaste, editable bool) {
	t := d.theme
	fill := t.Tokens.Color("sunken")
	card := n.Row(ctx).Height(40).MaxWidth(288).Shrink(0).PaddingX(12).Gap(8).AlignItems(n.Center).
		Radius(u.RadiusLG).Border(1, t.Tokens.Color("edge")).Background(fill).
		Role(n.RoleButton).Focusable().Label(d.tr.ChatComposerPastedText() + " " + paste.preview).Cursor(t.ActionCursor(false))
	if card.Hovered() {
		card.Background(t.Tokens.Color("state-hover").Over(fill))
	}
	card.Children(func() {
		n.Icon(ctx, icons.Get("File01Icon", false)).Size(16, 16).Shrink(0).TextColor(t.Tokens.Color("icon"))
		n.Text(ctx, paste.preview).MinWidth(0).SingleLine()
		if editable {
			card.Padding(0, 36, 0, 12)
			d.chatAttachmentRemove(ctx, view, card, sentPasteKey, paste.ID, d.tr.ChatComposerPastedText())
		}
	})
	if pasteCardOpened(card) {
		d.openPastedText(view, paste.ID)
	}
}

// openPastedText shows a pasted block in the right Sidebar: a draft's to edit,
// a sent message's to read.
func (d *desktop) openPastedText(view *chatView, paste string) {
	thread := view.snapshot.Thread
	d.changeChatView(thread.WorktreeID, func(s *c.ChatView) (*c.ChatView, error) {
		for _, tab := range s.Tabs {
			if p, ok := tab.(*c.PastedTextTab); ok && p.ThreadID == thread.ID && p.PasteID == paste {
				return core.OpenViewSidebarTab(s, p)
			}
		}
		tab := &c.PastedTextTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "pasted-text", Title: d.pastedTextTitle(), Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorktreeID: thread.WorktreeID, ThreadID: thread.ID, PasteID: paste}
		return core.InsertViewSidebarTab(s, tab)
	})
}

// sentPaste finds a pasted block among the Chat's loaded messages.
func (view *chatView) sentPaste(id string) (composerPaste, bool) {
	find := func(messages []c.ChatMessage) (composerPaste, bool) {
		for i := len(messages) - 1; i >= 0; i-- {
			for _, p := range view.sentText(messages[i]).pastes {
				if p.ID == id {
					return p, true
				}
			}
		}
		return composerPaste{}, false
	}
	if p, ok := find(view.snapshot.Messages); ok {
		return p, true
	}
	return find(view.history.messages)
}

// sentPasteRead is a pasted block of a message the Chat has not loaded.
type sentPasteRead struct {
	paste           composerPaste
	loading, failed bool
	done            bool
	epoch           uint64 // the connection it was read over
}

func (d *desktop) readSentPaste(tab *c.PastedTextTab, read *sentPasteRead) {
	read.loading, read.failed, read.epoch = true, false, d.worktreeConnectionEpoch(tab.WorktreeID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		message, err := d.client.ReadChatPaste(ctx, tab.WorktreeID, tab.ThreadID, tab.PasteID)
		mygo.RunOnMain(func() {
			read.loading, read.failed, read.done = false, err != nil, err == nil
			if message != nil {
				for _, p := range splitSentText(message.Content, message.Document).pastes {
					if p.ID == tab.PasteID {
						read.paste = p
					}
				}
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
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
	if view.snapshot.Thread.WorktreeID != tab.WorktreeID {
		n.Text(ctx, d.tr.ChatResponseUnavailable())
		return
	}
	root := n.Column(ctx.Key(tab.ID)).Fill()
	// A block is the draft's until it is sent, and again when the message
	// returns to the Composer unsent.
	var paste composerPaste
	var draft app.ChatDraftSnapshot
	var pastes []composerPaste
	at := -1
	if view.draft != nil {
		presentation := view.presentedDraft()
		draft, pastes = presentation.snapshot, presentation.strip.PastedTexts
		at = slices.IndexFunc(pastes, func(p composerPaste) bool { return p.ID == tab.PasteID })
	}
	sent := at < 0
	if sent {
		var loaded bool
		if paste, loaded = view.sentPaste(tab.PasteID); !loaded {
			read := n.Local(root, "sent-paste", func() sentPasteRead { return sentPasteRead{} })
			if !read.loading && !read.done && d.client != nil && (!read.failed || read.epoch != d.worktreeConnectionEpoch(tab.WorktreeID)) {
				d.readSentPaste(tab, read)
			}
			if read.paste.ID == "" {
				root.Children(func() {
					switch {
					case read.loading:
						d.theme.Spinner(ctx, d.tr.ChatLoading())
					case read.failed:
						if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
							d.readSentPaste(tab, read)
							ctx.Invalidate()
						}
					default:
						n.Text(ctx, d.tr.ChatResponseUnavailable())
					}
				})
				return
			}
			paste = read.paste
		}
	}
	if !sent {
		paste = pastes[at]
	}
	type bufferState struct {
		code    *editor.State
		text    string
		version uint64
	}
	state := n.Local(root, "paste-editor", func() bufferState { return bufferState{} })
	text := paste.Text
	if state.code == nil || state.text != text {
		buffer := editor.NewBuffer(text)
		state.code = &editor.State{Buffer: buffer}
		state.text, state.version = text, buffer.Version()
	}
	state.code.Font = n.Font{Family: d.theme.CodeFont, Size: d.theme.CodeFontSize}
	state.code.Theme = d.fileEditorTheme()
	if sent {
		state.code.Theme = d.readOnlyEditorTheme()
	}
	title := d.pastedTextTitle()
	state.code.Label = title
	state.code.ReadOnly = sent || view.sending || view.composerHeld
	state.code.SoftWrap = sent
	root.Children(func() {
		threadTitle := view.snapshot.Thread.Title
		if threadTitle == c.DefaultChatTitle {
			threadTitle = d.tr.TabsNewChat()
		}
		n.Text(ctx, threadTitle+"  ›  "+title).FillWidth().SingleLine().Padding(6, 12).TextColor(d.theme.Tokens.Color("muted-foreground"))
		input := editor.View(ctx.Key("source"), state.code).Fill().MinHeight(0)
		if input.Focused() && !state.code.ReadOnly {
			d.keymap.editorFocusSeen = true
		}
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
