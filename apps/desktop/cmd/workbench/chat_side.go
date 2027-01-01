package main

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/google/uuid"
)

// sideChatProviders lists the Provider kinds whose side chats Runtime forks.
var sideChatProviders = map[string]bool{"claude": true, "codex": true, "opencode": true, "pi": true, "antigravity": true, "grok": true}

// canOpenSideChat reports whether the Chat can start a side chat: a started,
// top-level Chat whose Provider supports side chats, on whichever computer
// runs it.
func (d *desktop) canOpenSideChat(view *chatView) bool {
	if view == nil || view.snapshot == nil {
		return false
	}
	thread := view.snapshot.Thread
	if thread.IsSideChat() || thread.CreatedBy == "agent" || thread.MessageCount == 0 || thread.ArchivedAt != nil ||
		view.snapshot.Execution != "" && view.snapshot.Execution != c.ChatExecutionHostRun || thread.ProviderInstanceID == nil {
		return false
	}
	if _, ok := d.chatViewHost(view); !ok {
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
				Content: question, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Mode: c.ChatSendQueue})
		}
		mygo.RunOnMain(func() {
			delete(d.chat.sideOpening, thread.ID)
			if snapshot != nil && snapshot.Thread.ID != "" {
				d.openSideChatTab(thread.WorktreeID, thread.ID, snapshot.Thread.ID)
			}
			if err != nil {
				d.showChatError(d.tr.ErrorTitlesSideChat(), err)
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// openSideChatTab routes both the list and its detail through the parent's Tab.
func (d *desktop) openSideChatTab(worktree, parent, side string) {
	if view := d.chat.views[side]; view != nil {
		view.focusComposer = true
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	listTitle := d.tr.ChatSideListTitle()
	d.changeChatView(worktree, func(s *c.ChatView) (*c.ChatView, error) {
		// A queued navigation must not install a Tab into another Chat's view.
		if !slices.ContainsFunc(s.Tabs, func(item c.ViewTab) bool { t, ok := item.(*c.ChatTab); return ok && t.ThreadID == parent }) {
			return nil, nil
		}
		if side != "" {
			if s.SideChatOpenedAt == nil {
				s.SideChatOpenedAt = map[string]string{}
			}
			s.SideChatOpenedAt[side] = now
		}
		for _, item := range s.Tabs {
			if t, ok := item.(*c.SideChatTab); ok && t.ParentThreadID == parent {
				t.ThreadID, t.Title = side, listTitle
				if !containsTool(s.Sidebar.TabIDs, t.ID) {
					return core.MoveViewTab(s, t.ID, core.ViewTabMoveTarget{Kind: "sidebar"})
				}
				return core.ActivateViewTab(s, t.ID)
			}
		}
		tab := &c.SideChatTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "side-chat", Title: listTitle, Status: "ready", CreatedAt: now}, WorktreeID: worktree, ParentThreadID: parent, ThreadID: side}
		return core.InsertViewSidebarTab(s, tab)
	})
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
	if session := d.presentedChatView(); session != nil {
		for i := len(session.Tabs) - 1; i >= 0; i-- {
			if t, ok := session.Tabs[i].(*c.SideChatTab); ok && t.ParentThreadID == thread.ID {
				d.openSideChatTab(t.WorktreeID, t.ParentThreadID, t.ThreadID)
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

// sideChatDetailTitle names the selected child from the freshest record available.
func (d *desktop) sideChatDetailTitle(tab *c.SideChatTab) string {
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
	return d.sideChatName("", 0)
}

// sideChatContent presents a side chat in the right Sidebar: where it came
// from, its own transcript, and its Composer.
func (d *desktop) sideChatContent(ctx *n.Context, tab *c.SideChatTab) {
	parent := d.chat.views[tab.ParentThreadID]
	if parent == nil {
		parent = &chatView{worktreeID: tab.WorktreeID}
		d.chat.views[tab.ParentThreadID] = parent
		d.loadChat(tab.ParentThreadID, parent)
	}
	n.Column(ctx.Key(tab.ID)).Fill().MinHeight(0).Children(func() {
		if tab.ThreadID == "" {
			if parent.snapshot == nil {
				if parent.loadFailed {
					if d.theme.Button(ctx, u.ButtonOptions{Label: d.tr.ChatRetryEarlier(), Variant: u.ButtonGhost}).Clicked() {
						d.loadChat(tab.ParentThreadID, parent)
					}
				} else {
					d.theme.Spinner(ctx, d.tr.ChatLoading())
				}
				return
			}
			sides := d.sortedSideChats(parent)
			if len(sides) == 0 {
				n.Column(ctx).Fill().Center().Padding(12).Gap(12).Children(func() {
					n.Text(ctx, d.tr.ChatSideEmptyList()).TextAlign(n.Center).TextColor(d.theme.Tokens.Color("muted-foreground"))
					d.newSideChatButton(ctx, parent)
				})
				return
			}
			const listWidth, listGutter = 640, 12
			n.Column(ctx).FillWidth().AlignItems(n.Center).Shrink(0).Children(func() {
				n.Row(ctx).FillWidth().MaxWidth(listWidth).Padding(8, listGutter, 10, listGutter).Justify(n.End).Children(func() {
					d.newSideChatButton(ctx, parent)
				})
			})
			n.List(ctx.Key(tab.ParentThreadID), &parent.sideChatList, len(sides)).Fill().PaddingY(6).ItemKey(func(i int) any { return sides[i].ThreadID }).Rows(func(row n.ListRow) {
				n.Column(row.Context).FillWidth().AlignItems(n.Center).Children(func() {
					n.Column(row.Context).FillWidth().MaxWidth(listWidth).PaddingX(listGutter).Children(func() {
						d.sideChatRow(row.Context, tab.WorktreeID, tab.ParentThreadID, sides[row.Index], "list")
					})
				})
			})
			return
		}
		d.sideChatHeader(ctx.Key("side-header:"+tab.ThreadID), tab)
		d.theme.Separator(ctx, false, true)
		d.sideChatConversation(ctx.Key("side-conversation:"+tab.ThreadID), tab)
	})
}

func (d *desktop) newSideChatButton(ctx *n.Context, parent *chatView) {
	label := d.tr.ChatSideListTitle()
	if d.theme.Button(ctx, u.ButtonOptions{Label: label, Variant: u.ButtonOutline, Disabled: !d.canOpenSideChat(parent) || d.chat.sideOpening[parent.snapshot.Thread.ID], InlineStart: true, Children: func() {
		n.Icon(ctx, icons.Get("Add01Icon", false)).Size(16, 16).AccessHidden(true)
		n.Text(ctx, label)
	}}).Clicked() {
		d.openNewSideChat(parent, "")
	}
}

// The header acts on the selected child; closing dismisses the shared Tab.
func (d *desktop) sideChatHeader(ctx *n.Context, tab *c.SideChatTab) {
	t, tr := d.theme, d.tr
	name := d.sideChatDetailTitle(tab)
	header := n.Row(ctx).FillWidth().AlignItems(n.Center).Padding(4).Gap(4)
	menu := n.Local(header, "actions", func() u.ContextMenuState { return u.ContextMenuState{AlignEnd: true} })
	header.Children(func() {
		back := t.Button(ctx.Key("back"), u.ButtonOptions{Label: tr.ChatSideBackToList(), Variant: u.ButtonGhost, Size: "icon-sm", Children: func() { n.Icon(ctx, icons.Get("ArrowLeft01Icon", false)).Size(16, 16).AccessHidden(true) }})
		if back.Clicked() {
			d.openSideChatTab(tab.WorktreeID, tab.ParentThreadID, "")
		}
		n.Text(ctx, name).Grow(1).MinWidth(0).SingleLine()
		more := t.Button(ctx.Key("more"), u.ButtonOptions{Label: tr.CommonMoreActions(), Variant: u.ButtonGhost, Size: "icon-sm", Popup: n.PopupMenu, Expanded: menu.Open, Children: func() { n.Icon(ctx, icons.Get("MoreHorizontalIcon", false)).Size(16, 16).AccessHidden(true) }})
		item := c.ChatSummary{Kind: "chat", ThreadID: tab.ThreadID, WorktreeID: tab.WorktreeID, Title: name}
		action := t.ContextMenuDynamic(ctx, menu, more, func(bool) []u.ContextMenuAction {
			view := d.chat.views[tab.ThreadID]
			busy := d.sidebarAgentActionPending(item)
			locked := busy || view == nil || view.snapshot == nil || view.snapshot.Thread.Status == "running" || view.snapshot.Thread.ActiveTurnID != nil
			return []u.ContextMenuAction{
				{ID: "rename", Label: tr.NavigationRenameAgent(), Icon: "PencilEdit01Icon", Disabled: busy},
				{ID: "archive", Label: tr.NavigationArchiveChat(), Icon: "Archive02Icon", Disabled: locked},
				{ID: "remove", Label: tr.ChatSideDeletePermanently(), Icon: "Delete02Icon", Destructive: true, Disabled: locked},
				{},
				{ID: "close", Label: tr.CommonClose(), Icon: "CancelSquareIcon"},
			}
		})
		if action == "close" {
			d.removeViewTab(tab.WorktreeID, tab.ID)
		} else if action != "" {
			d.applyChatMenuAction(ctx, item, action, nil)
		}
	})
}

func (d *desktop) sideChatConversation(ctx *n.Context, tab *c.SideChatTab) {
	view := d.chat.views[tab.ThreadID]
	if view == nil {
		view = &chatView{worktreeID: tab.WorktreeID, focusComposer: true}
		d.chat.views[tab.ThreadID] = view
		d.loadChat(tab.ThreadID, view)
	}
	t, tr := d.theme, d.tr
	d.readChatAgain(tab.ThreadID, view)
	view.hostLost = d.sshOutOfReach(view.worktreeID)
	if view.snapshot == nil {
		if d.remoteHostOffline(ctx, view.worktreeID, view.loadFailed) {
			return
		}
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
	d.keepRemoteChatCatalog(view)
	frame := n.Column(ctx).Fill().MinWidth(0).MinHeight(0).Background(t.Tokens.Color("background"))
	view.top = frame.LayoutBounds().Y
	if d.elementShortcut(frame, shortcuts.ChatFocus) && !ctx.ShortcutRepeated() {
		view.focusComposer = true
	}
	if d.elementShortcut(frame, shortcuts.ChatSide) && !ctx.ShortcutRepeated() {
		d.toggleSideChat(view)
	}
	session := d.presentedChatView()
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
		const gutter = 12
		view.composerGutter = gutter
		body.Children(func() {
			if view.emptyTimeline() {
				n.Column(ctx).Absolute().Top(0).Left(0).Right(0).Bottom(view.composerHeight).Center().Padding(24).Children(func() {
					n.Text(ctx, tr.ChatSideEmpty()).Wrap().TextAlign(n.Center).TextColor(t.Tokens.Color("muted-foreground"))
				})
			} else {
				d.chatTimeline(ctx, view, 0, view.composerHeight, gutter)
			}
			lane := n.Column(ctx).Key("composer-lane").Absolute().Left(0).Right(0).Bottom(0).
				Padding(chatComposerFade, gutter, 2, gutter).AlignItems(n.Center).PassThrough()
			lane.Draw(func(_ *n.Painter, bounds n.Rect) {
				if bounds.H > 0 && view.composerHeight != bounds.H {
					view.composerHeight = bounds.H
					d.window.Invalidate()
				}
			})
			lane.Children(func() {
				n.Column(ctx).FillWidth().MaxWidth(chatColumnMaxWidth).PassThrough().Children(func() {
					if view.sessionAccess == "occupied" || view.snapshot.Thread.ComposerBlock == "active-writer" {
						d.chatWriterNotice(ctx.Key("writer-notice"), view)
						return
					}
					d.chatMcpAuthNotices(ctx.Key("mcp-auth"), view.snapshot.Thread)
					d.chatComposerSurface(ctx.Key("chat-composer"), view, focused || view.focusComposer)
				})
			})
			d.chatSendCopy(ctx, view, body)
		})
		d.imageLightbox(ctx, &view.attachmentPreview)
	})
}

// A parent snapshot or a new committed session invalidates the list order.
type sideChatOrder struct {
	session *c.ChatView
	rows    []c.ChatSideChat
	ready   bool
}

// sortedSideChats orders visible children by their latest message or visit.
func (d *desktop) sortedSideChats(view *chatView) []c.ChatSideChat {
	if view == nil || view.snapshot == nil {
		return nil
	}
	var opened map[string]string
	var session *c.ChatView
	if d.data != nil {
		session = d.data.Session
	}
	if view.sideChatOrder.ready && view.sideChatOrder.session == session {
		return view.sideChatOrder.rows
	}
	if session != nil {
		opened = session.SideChatOpenedAt
	}
	var sides []c.ChatSideChat
	recent := map[string]time.Time{}
	for _, side := range view.snapshot.SideChats {
		if side.ArchivedAt != nil {
			continue
		}
		stamp := side.LastMessageAt
		if stamp == "" {
			stamp = side.CreatedAt
		}
		activity, _ := time.Parse(time.RFC3339Nano, stamp)
		visit, _ := time.Parse(time.RFC3339Nano, opened[side.ThreadID])
		if visit.After(activity) {
			activity = visit
		}
		recent[side.ThreadID] = activity
		sides = append(sides, side)
	}
	slices.SortFunc(sides, func(a, b c.ChatSideChat) int {
		if order := recent[b.ThreadID].Compare(recent[a.ThreadID]); order != 0 {
			return order
		}
		return cmp.Compare(a.SideIndex, b.SideIndex)
	})
	view.sideChatOrder = sideChatOrder{session: session, rows: sides, ready: true}
	return sides
}

func (d *desktop) sideChatDetails(ctx *n.Context, worktree string, view *chatView) {
	sides := d.sortedSideChats(view)
	if len(sides) == 0 {
		return
	}
	t, tr := d.theme, d.tr
	d.chatDetailsSeparator(ctx)
	muted := t.Tokens.Color("muted-foreground")
	label := tr.ChatSideListTitle()
	parent := view.snapshot.Thread.ID
	group := n.Column(ctx.Key(parent)).FillWidth()
	open := !view.sideChatsCollapsed
	progress := float32(0)
	if open {
		progress = 1
	}
	if ctx.Preferences().ReduceMotion {
		group.Jump("disclosure", progress)
	} else {
		progress = group.AnimateTo("disclosure", progress, t.Tokens.Animation("motion-base", "easing-standard"))
	}
	group.Children(func() {
		header := t.Button(ctx.Key("side-header"), u.ButtonOptions{Label: label, Variant: u.ButtonGhost, Children: func() {
			n.Text(ctx, label).SingleLine().Grow(1).MinWidth(0)
			n.Icon(ctx, icons.Get("ArrowDown01Icon", true)).Size(14, 14).Shrink(0).AccessHidden(true).TextColor(t.Tokens.Color("icon")).Rotate(-90 * (1 - progress))
		}}).FillWidth().Height(chatDetailsRowHeight).Radius(u.RadiusLG).FontWeight(400).TextColor(muted).Expanded(!view.sideChatsCollapsed)
		if header.Clicked() {
			view.sideChatsCollapsed = !view.sideChatsCollapsed
			ctx.Invalidate()
		}
		if progress <= 0 {
			return
		}
		const previewLimit = 6
		const rowGap = 2
		rows := min(len(sides), previewLimit+1)
		height := float32(rows*(chatDetailsRowHeight+rowGap)) * progress
		n.Column(ctx.Key("preview")).FillWidth().Height(height).Clip().IgnoreInput(!open).AccessHidden(!open).Children(func() {
			n.Column(ctx).FillWidth().Shrink(0).Padding(rowGap, 0, 0, 0).Gap(rowGap).Children(func() {
				for _, side := range sides[:min(len(sides), previewLimit)] {
					d.sideChatRow(ctx, worktree, parent, side, "preview")
				}
				if len(sides) > previewLimit && t.Button(ctx.Key("more-side-chats"), u.ButtonOptions{Label: tr.ChatSideViewMore(), Variant: u.ButtonGhost}).FillWidth().Height(chatDetailsRowHeight).Justify(n.Start).Clicked() {
					d.openSideChatTab(worktree, parent, "")
				}
			})
		})
	})
}

func (d *desktop) sideChatRow(ctx *n.Context, worktree, parent string, side c.ChatSideChat, surface string) {
	t, tr := d.theme, d.tr
	name := d.sideChatName(side.Title, side.SideIndex)
	full := surface == "list"
	canArchive := side.Status != "running"
	item := c.ChatSummary{Kind: "chat", ThreadID: side.ThreadID, WorktreeID: worktree, Title: name, CanArchive: &canArchive}
	// The 14-point inset keeps the icon in the column of the card's other rows.
	row := n.Row(ctx.Key(side.ThreadID)).FillWidth().Height(chatDetailsRowHeight).Gap(6).AlignItems(n.Center)
	row.Padding(0, 14)
	if d.chatPressableRow(row, name) {
		d.openSideChatTab(worktree, parent, side.ThreadID)
	}
	archive := false
	row.Children(func() {
		n.Icon(ctx, icons.Get("BubbleChatQuestionIcon", false)).Size(16, 16).Shrink(0).AccessHidden(true)
		n.Text(ctx, name).SingleLine().Grow(1).MinWidth(0)
		if full {
			d.sideChatListMeta(ctx, side)
		} else if side.Status == "running" {
			t.Spinner(ctx, tr.ChatSideParentRunning()).Size(14, 14)
		} else if d.sideChatUnread(side.ThreadID, side.MessageCount, side.Status) {
			n.Box(ctx).Size(6, 6).Radius(6 / 2.0).Background(t.Tokens.Color("primary")).Role(n.RoleStatus).Label(tr.ChatSideUnread())
		}
		if full && canArchive {
			button := t.Button(ctx.Key("archive"), u.ButtonOptions{Label: tr.NavigationArchiveChat(), Variant: u.ButtonGhost, Size: "icon-sm", Disabled: d.sidebarAgentActionPending(item), Children: func() {
				n.Icon(ctx, icons.Get("Archive02Icon", false)).Size(14, 14).AccessHidden(true)
			}})
			// A click leaves the focus on the row, so only focus from the keyboard
			// shows the button without hover. Hidden, it takes no room but stays
			// in the Tab order.
			if !ctx.Preferences().Hover() || row.Hovered() || row.FocusVisible() || button.FocusVisible() {
				row.Padding(0, 4, 0, 14)
			} else {
				button.Absolute().Right(4).Opacity(0).HitTest(func(float32, float32, n.Rect) bool { return false })
			}
			t.Tooltip(ctx, button, tr.NavigationArchiveChat())
			archive = button.Clicked()
		}
	})
	d.chatRowMenu(ctx, row, item, nil, archive, "side-"+surface+":"+side.ThreadID, false)
}

func (d *desktop) sideChatListMeta(ctx *n.Context, side c.ChatSideChat) {
	t := d.theme
	activity := side.Status
	if activity == "running" {
		activity = "working"
	} else if activity == "idle" && d.sideChatUnread(side.ThreadID, side.MessageCount, side.Status) {
		activity = "done"
	}
	d.sidebarAgentActivity(ctx, activity, false)
	stamp := side.LastMessageAt
	if stamp == "" {
		stamp = side.CreatedAt
	}
	if at, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
		n.Text(ctx, d.sidebarChatRelativeTime(at, ctx.Now())).SingleLine().Shrink(0).FontSize(t.CaptionFontSize()).FontFeatures("tnum").TextColor(t.Tokens.Color("faint-foreground"))
	}
}

// sideChatUI holds what the side chat views remember between builds.
type sideChatUI struct {
	// seen is the message count of each side chat the user last looked at.
	seen map[string]int
}

// sideChatUnread compares incoming messages with the last observed read count.
func (d *desktop) sideChatUnread(id string, count int, status string) bool {
	seen, ok := d.chat.side.seen[id]
	return ok && count > seen && status != "running"
}

// sideChatTabUnread reports an unread side chat whose Tab is not active.
func (d *desktop) sideChatTabUnread(tab *c.SideChatTab) bool {
	if session := d.presentedChatView(); session != nil && session.ActiveTabID != nil && *session.ActiveTabID == tab.ID {
		return false
	}
	if view := d.chat.views[tab.ThreadID]; view != nil && view.snapshot != nil {
		return d.sideChatUnread(tab.ThreadID, view.snapshot.Thread.MessageCount, view.snapshot.Thread.Status)
	}
	return false
}
