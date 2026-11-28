package main

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

// sideChatProviders lists the Provider kinds whose side chats Runtime forks.
var sideChatProviders = map[string]bool{"claude": true, "codex": true, "opencode": true, "pi": true}

// canOpenSideChat reports whether the Chat can start a side chat: a started,
// local, top-level Chat whose Provider supports side chats.
func (d *desktop) canOpenSideChat(view *chatView) bool {
	if view == nil || view.snapshot == nil {
		return false
	}
	thread := view.snapshot.Thread
	if thread.IsSideChat() || thread.CreatedBy == "agent" || thread.MessageCount == 0 || thread.ArchivedAt != nil ||
		view.snapshot.Execution != "" || thread.ProviderInstanceID == nil {
		return false
	}
	if host, ok := d.chatViewHost(view); !ok || host.Kind != "local" {
		return false
	}
	for _, entry := range d.chatCatalogEntries(view) {
		if entry.InstanceID == *thread.ProviderInstanceID {
			return sideChatProviders[entry.Kind]
		}
	}
	return false
}

// sideChatCommand recognizes the Providers' own side chat commands typed in a
// parent's Composer: `/btw question` (Claude Code, OpenCode, Pi) and
// `/side question` (Codex).
func sideChatCommand(body string) (string, bool) {
	text := strings.TrimSpace(body)
	for _, command := range []string{"/btw", "/side"} {
		if rest, ok := strings.CutPrefix(text, command); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\n') {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// clearComposer empties the parent's Composer after its text opened a side chat.
func (d *desktop) clearComposer(view *chatView) {
	doc := view.composerRich.editor.doc
	if doc == nil {
		return
	}
	doc.Edit(func(e *rt.Edit) {
		e.Replace(0, e.Text().Len(), rt.NewText(""))
		e.FormatParagraphs(0, 0, func(style *rt.ParagraphStyle) { *style = rt.ParagraphStyle{} })
		e.Select(0, 0)
	})
	view.composerMenu.close()
	d.captureRichComposerDraft(view)
}

// openNewSideChat forks a side chat from the parent and presents it in the
// right Sidebar. A question, when given, is the side chat's first message.
func (d *desktop) openNewSideChat(parent *chatView, question string) {
	d.openNewSideChatWith(parent, question, "")
}

// openNewSideChatWith forks a side chat whose first message is question, or
// whose Composer starts with draft for the user to finish.
func (d *desktop) openNewSideChatWith(parent *chatView, question, draft string) {
	if !d.canOpenSideChat(parent) {
		return
	}
	thread := parent.snapshot.Thread
	if d.chat.sideOpening[thread.ID] {
		return
	}
	if d.chat.sideOpening == nil {
		d.chat.sideOpening = map[string]bool{}
	}
	d.chat.sideOpening[thread.ID] = true
	if d.window != nil {
		d.window.Invalidate()
	}
	operation := uuid.NewString()
	go func() {
		ctx := context.Background()
		snapshot, err := d.client.CreateSideChat(ctx, c.ChatSideCreateInput{ThreadID: thread.ID, OperationID: operation})
		if err == nil && draft != "" {
			_, err = d.client.SaveChatDraft(ctx, c.ChatDraftUpdateInput{ThreadID: snapshot.Thread.ID, Draft: draft, ExpectedDraftRevision: snapshot.Thread.DraftRevision})
		}
		if err == nil && question != "" {
			_, err = d.client.StartChatTurn(ctx, c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: snapshot.Thread.ID, MessageID: uuid.NewString(),
				Content: question, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), AllowQueue: true})
		}
		mygo.RunOnMain(func() {
			delete(d.chat.sideOpening, thread.ID)
			if snapshot != nil && snapshot.Thread.ID != "" {
				d.openSideChatTab(thread.WorktreeID, thread.ID, snapshot.Thread.ID, snapshot.Thread.Title)
			}
			if err != nil {
				d.showChatError(err)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// openSideChatTab presents an existing side chat in the right Sidebar of the
// Worktree's current view, reusing its Tab when that view already has one.
func (d *desktop) openSideChatTab(worktree, parent, side, title string) {
	if view := d.chat.views[side]; view != nil {
		view.focusComposer = true
	}
	d.changeWorktreeSession(worktree, func(s *c.WorktreeSession) (*c.WorktreeSession, error) {
		for _, item := range s.Tabs {
			if t, ok := item.(*c.SideChatTab); ok && t.ThreadID == side {
				if !containsTool(s.Sidebar.TabIDs, t.ID) {
					return core.MoveWorktreeTab(s, t.ID, core.WorktreeTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateWorktreeTab(s, t.ID)
			}
		}
		tab := &c.SideChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: uuid.NewString(), Kind: "side-chat", Title: title, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID: worktree, ParentThreadID: parent, ThreadID: side}
		return core.InsertWorktreeSidebarTab(s, tab)
	})
}

// reopenSideChat restores a closed side chat and presents it.
func (d *desktop) reopenSideChat(worktree, parent string, side c.ChatSideChat) {
	go func() {
		_, err := d.client.ManageChat(context.Background(), c.ChatManageInput{Action: "restore", ThreadID: side.ThreadID})
		mygo.RunOnMain(func() {
			if err != nil {
				d.showChatError(err)
				return
			}
			d.openSideChatTab(worktree, parent, side.ThreadID, side.Title)
		})
	}()
}

// toggleSideChat answers the side chat shortcut. From a parent it presents the
// side chat its view shows last, or starts one; from a side chat it returns to
// the parent.
func (d *desktop) toggleSideChat(view *chatView) {
	if view == nil || view.snapshot == nil {
		return
	}
	thread := view.snapshot.Thread
	if thread.IsSideChat() {
		d.openExistingChat(*thread.ParentThreadID, thread.WorktreeID, "pinned")
		return
	}
	if session := d.presentedWorktreeSession(); session != nil {
		for i := len(session.Tabs) - 1; i >= 0; i-- {
			if t, ok := session.Tabs[i].(*c.SideChatTab); ok && t.ParentThreadID == thread.ID {
				d.openSideChatTab(t.WorktreeID, t.ParentThreadID, t.ThreadID, t.Title)
				return
			}
		}
	}
	d.openNewSideChat(view, "")
}

// sideChatName is what a side chat is called: its first message, a name the
// user gave it, or its number among its parent's side chats.
func (d *desktop) sideChatName(title string, index int) string {
	if strings.TrimSpace(title) != "" && title != c.DefaultChatTitle {
		return title
	}
	if index <= 1 {
		return d.tr.ChatSideTitle()
	}
	return d.tr.ChatSideNumberedTitle(strconv.Itoa(index))
}

// sideChatTabName names a side chat Tab from the freshest record available.
func (d *desktop) sideChatTabName(tab *c.SideChatTab) string {
	if view := d.chat.views[tab.ThreadID]; view != nil && view.snapshot != nil {
		return d.sideChatName(view.snapshot.Thread.Title, view.snapshot.Thread.SideIndex)
	}
	if parent := d.chat.views[tab.ParentThreadID]; parent != nil && parent.snapshot != nil {
		for _, side := range parent.snapshot.SideChats {
			if side.ThreadID == tab.ThreadID {
				return d.sideChatName(side.Title, side.SideIndex)
			}
		}
	}
	return d.sideChatName(tab.Title, 0)
}

// sideChatContent presents a side chat in the right Sidebar: where it came
// from, its own transcript, and its Composer.
func (d *desktop) sideChatContent(ctx *n.Context, tab *c.SideChatTab) {
	view := d.chat.views[tab.ThreadID]
	if view == nil {
		view = &chatView{worktreeID: tab.WorktreeID, focusComposer: true}
		d.chat.views[tab.ThreadID] = view
		d.loadChat(tab.ThreadID, view)
	}
	t, tr := d.theme, d.tr
	if view.snapshot == nil {
		n.Column(ctx).Fill().Center().Gap(8).Children(func() {
			if !view.loadFailed || view.loading {
				t.Spinner(ctx, tr.ChatLoading())
				return
			}
			if t.Button(ctx, u.ButtonOptions{Label: tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
				d.loadChat(tab.ThreadID, view)
			}
		})
		return
	}
	parent := d.chat.views[tab.ParentThreadID]
	frame := n.Column(ctx).Key(tab.ThreadID).Fill().MinWidth(0).MinHeight(0).Background(t.Tokens.Color("background"))
	if d.elementShortcut(frame, shortcuts.ChatFocus) && !ctx.ShortcutRepeated() {
		view.focusComposer = true
	}
	if d.elementShortcut(frame, shortcuts.ChatSide) && !ctx.ShortcutRepeated() {
		d.toggleSideChat(view)
	}
	session := d.presentedWorktreeSession()
	focused := session != nil && session.ActiveTabID != nil && *session.ActiveTabID == tab.ID
	if focused {
		if d.chat.side.seen == nil {
			d.chat.side.seen = map[string]int{}
		}
		d.chat.side.seen[tab.ThreadID] = view.snapshot.Thread.MessageCount
	}
	view.context = chatComposerContext{reason: tr.ChatContextLocked()}
	frame.Children(func() {
		body := n.Box(ctx).Key("side-body").FillWidth().Grow(1).MinHeight(0)
		composerHeight := n.Local(body, "composer-height", func() float32 { return 0 })
		const gutter = 12
		body.Children(func() {
			if view.emptyTimeline() {
				n.Column(ctx).Absolute().Top(0).Left(0).Right(0).Bottom(*composerHeight).Center().Padding(24).Children(func() {
					n.Text(ctx, tr.ChatSideEmpty()).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
				})
			} else {
				d.chatTimeline(ctx, view, 0, *composerHeight, gutter)
			}
			lane := n.Column(ctx).Key("composer-lane").Absolute().Left(0).Right(0).Bottom(0).
				Padding(chatComposerFade, gutter, 2, gutter).AlignItems(n.Center).PassThrough()
			lane.Draw(func(_ *n.Painter, bounds n.Rect) {
				if *composerHeight != bounds.H {
					*composerHeight = bounds.H
					d.window.Invalidate()
				}
			})
			lane.Children(func() {
				n.Column(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).PassThrough().Children(func() {
					if view.sessionAccess == "occupied" || view.snapshot.Thread.ComposerBlock == "active-writer" {
						d.chatWriterNotice(ctx.Key("writer-notice"), view)
						return
					}
					notice := func(key, text string) {
						n.Text(ctx.Key(key), text).Wrap().PaddingX(4).PaddingY(6).TextColor(t.Tokens.Color("muted-foreground")).Role(n.RoleStatus)
					}
					switch view.snapshot.Thread.SideMode {
					case c.ChatSideModeQuestion:
						notice("question-only", tr.ChatSideQuestionOnly())
					case c.ChatSideModeTemporary:
						notice("temporary", tr.ChatSideTemporary())
					case c.ChatSideModeExpired:
						// Like Codex, an expired temporary side chat stays readable and
						// the question continues in a new one.
						notice("expired", tr.ChatSideExpired())
						if t.Button(ctx.Key("start-new"), u.ButtonOptions{Label: tr.ChatSideStartNew(), Variant: u.ButtonSecondary, Disabled: !d.canOpenSideChat(parent)}).Clicked() {
							d.openNewSideChat(parent, "")
						}
						return
					}
					d.chatComposerSurface(ctx.Key("chat-composer"), view, focused || view.focusComposer)
				})
			})
		})
		d.chatAttachmentLightbox(ctx, view)
	})
}

// sideChatDetails lists the parent's side chats in its details card, open
// ones first and closed ones under Recently closed.
func (d *desktop) sideChatDetails(ctx *n.Context, worktree string, view *chatView) {
	if view == nil || view.snapshot == nil || len(view.snapshot.SideChats) == 0 {
		return
	}
	t, tr := d.theme, d.tr
	muted := t.Tokens.Color("muted-foreground")
	parent := view.snapshot.Thread.ID
	section := func(key, label string, closed bool) {
		shown := false
		for _, side := range view.snapshot.SideChats {
			if (side.ArchivedAt != nil) != closed {
				continue
			}
			if !shown {
				n.Text(ctx.Key(key), label).PaddingX(14).TextColor(muted)
				shown = true
			}
			name := d.sideChatName(side.Title, side.SideIndex)
			row := t.Button(ctx.Key(side.ThreadID), u.ButtonOptions{Label: name, Variant: u.ButtonGhost, Children: func() {
				n.Icon(ctx, icons.Get("BubbleChatQuestionIcon", false)).Size(16, 16)
				n.Text(ctx, name).SingleLine().Grow(1).MinWidth(0)
				if side.Status == "running" {
					t.Spinner(ctx, tr.ChatSideParentRunning()).Size(14, 14)
				} else if !closed && d.sideChatUnread(side.ThreadID, side.MessageCount, side.Status) {
					n.Box(ctx).Size(6, 6).Radius(u.RadiusFull).Background(t.Tokens.Color("primary")).Role(n.RoleStatus).Label(tr.ChatSideUnread())
				}
			}}).FillWidth().Height(chatDetailsRowHeight).Radius(u.RadiusLG).Justify(n.Start).FontWeight(400)
			if row.Clicked() {
				if closed {
					d.reopenSideChat(worktree, parent, side)
				} else {
					d.openSideChatTab(worktree, parent, side.ThreadID, side.Title)
				}
			}
		}
	}
	section("side-open", tr.ChatSideListTitle(), false)
	section("side-closed", tr.ChatSideRecentlyClosed(), true)
}

// sideChatUI holds what the side chat views remember between builds.
type sideChatUI struct {
	// seen is the message count of each side chat the user last looked at.
	seen map[string]int
}

// sideChatQuote quotes a message as the start of a side chat question.
func sideChatQuote(content string) string {
	const limit = 4000
	text := strings.TrimSpace(content)
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit]) + "…"
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight("> "+line, " ")
	}
	return strings.Join(lines, "\n") + "\n\n"
}

// sideChatUnread reports a side chat that answered since the user last
// looked at it. A side chat first seen now counts as read.
func (d *desktop) sideChatUnread(id string, count int, status string) bool {
	if d.chat.side.seen == nil {
		d.chat.side.seen = map[string]int{}
	}
	seen, ok := d.chat.side.seen[id]
	if !ok {
		d.chat.side.seen[id] = count
		return false
	}
	return count > seen && status != "running"
}

// sideChatTabUnread reports an unread side chat whose Tab is not active.
func (d *desktop) sideChatTabUnread(tab *c.SideChatTab) bool {
	if session := d.presentedWorktreeSession(); session != nil && session.ActiveTabID != nil && *session.ActiveTabID == tab.ID {
		return false
	}
	if view := d.chat.views[tab.ThreadID]; view != nil && view.snapshot != nil {
		return d.sideChatUnread(tab.ThreadID, view.snapshot.Thread.MessageCount, view.snapshot.Thread.Status)
	}
	return false
}
