package main

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

// chatSwitchTimeout bounds how long a refused navigation can hold back visits.
const chatSwitchTimeout = 10 * time.Second

// chatSwitcherState moves between open Chats by recent use, as Command-Tab
// moves between applications.
type chatSwitcherState struct {
	// recent holds the navigation keys of visited Chats, the latest first. A
	// closed Chat keeps its place, since only open ones are offered.
	recent []string
	// tabs remembers the active tab of each visited Chat, since opening a Chat
	// activates its conversation.
	tabs map[string]string
	// focusFile is the file Tab whose editor takes the keyboard once it is
	// presented again, as a Terminal does by itself.
	focusFile string
	open      bool
	// entries is the order fixed when the list opened.
	entries  []c.ChatSummary
	selected int
	// release are the modifiers whose release commits the selection.
	release n.Modifiers
	// held are the modifiers the keyboard holds, where the platform reports
	// them while a web page has the focus (platform.WatchSwitcherKeys).
	held  n.Modifiers
	focus n.FocusBookmark
	// page is the web page that had the focus. The host took it back to see
	// the modifier's release, so focus cannot name it.
	page *browserPage
	// restoreFocus asks the next frame to return the focus when the Chat stays.
	restoreFocus bool
	// pending is the Chat being opened and pendingFrom the one it was chosen
	// from, which stays presented until the navigation lands. It expires at
	// pendingUntil in case the navigation is refused.
	pending, pendingFrom string
	pendingUntil         time.Time
}

// recordVisit moves a Chat to the front of the recent ones.
func (s *chatSwitcherState) recordVisit(key string) {
	if len(s.recent) > 0 && s.recent[0] == key {
		return
	}
	s.recent = slices.DeleteFunc(s.recent, func(k string) bool { return k == key })
	s.recent = append([]string{key}, s.recent...)
}

// key is the navigation key of the selected Chat, or "" on the new-chat page.
func (s sidebarAgentSelection) key() string {
	switch s.kind {
	case "chat":
		return "chat:" + s.thread
	case "terminal":
		return c.TerminalChatKey(s.tab)
	}
	return ""
}

// orderRecentChats puts visited Chats first, the latest visit leading, and the
// others behind them by their latest activity.
func orderRecentChats(chats []c.ChatSummary, recent []string) []c.ChatSummary {
	rank := func(chat c.ChatSummary) int {
		if i := slices.Index(recent, chat.Key()); i >= 0 {
			return i
		}
		return len(recent)
	}
	ordered := slices.Clone(chats)
	slices.SortStableFunc(ordered, func(a, b c.ChatSummary) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.SortAt, a.SortAt), cmp.Compare(b.Key(), a.Key()))
	})
	return ordered
}

// cycleIndex steps index by direction, wrapping within count.
func cycleIndex(index, direction, count int) int {
	if count == 0 {
		return 0
	}
	return ((index+direction)%count + count) % count
}

// currentChatKey names the presented Chat, or the one being opened, so quick
// presses count from the Chat chosen last.
func (d *desktop) currentChatKey() string {
	s := &d.keymap.switcher
	key := sidebarSelection(d.presentedChatView()).key()
	if s.pending != "" {
		if key == s.pendingFrom && key != s.pending && time.Now().Before(s.pendingUntil) {
			return s.pending
		}
		s.pending = ""
	}
	return key
}

// observeChatVisit records the current Chat however it was opened, and returns
// a Chat the switcher opened to the tab it was left on. The order stays fixed
// while the list is open.
func (d *desktop) observeChatVisit() {
	s := &d.keymap.switcher
	if s.open {
		return
	}
	pending := s.pending
	key := d.currentChatKey()
	if key == "" {
		return
	}
	s.recordVisit(key)
	if s.pending != "" {
		return
	}
	if tab := s.tabs[key]; key == pending && tab != "" && viewHasTab(d.presentedChatView(), tab) {
		d.activateChatTab(tab)
		s.focusFile = tab
	}
	// A Tab of the right Sidebar can be active while the main area keeps its own.
	if active := mainViewActiveTab(d.presentedChatView()); active != nil {
		if s.tabs == nil {
			s.tabs = map[string]string{}
		}
		s.tabs[key] = *active
	}
}

// openChats lists every Chat known to be open in a view, whichever Project or
// Worktree it belongs to and whether or not the Sidebar shows its row. The
// loaded history supplies agent Terminals not presented since the app started.
func (d *desktop) openChats() []c.ChatSummary {
	if d.data == nil {
		return nil
	}
	var chats []c.ChatSummary
	for _, project := range d.data.Projects {
		history := &sidebarChatHistory{}
		if loaded := d.sidebarChats.projects[project.Project.ID]; loaded != nil {
			history.items, history.limit = loaded.items, len(loaded.items)
		}
		for _, chat := range d.sidebarProjectRows(project, history, true) {
			available := slices.ContainsFunc(project.Worktrees, func(w c.Worktree) bool {
				return w.ID == chat.WorktreeID && w.Availability == "available"
			})
			if available && chat.TabID != nil && !d.sidebarAgentActionPending(chat) {
				chats = append(chats, chat)
			}
		}
	}
	return chats
}

// beginChatSwitch opens the list on the Chat used before the current one, or
// moves the selection of the open list.
func (d *desktop) beginChatSwitch(ctx *n.Context, direction int) {
	s := &d.keymap.switcher
	if s.open {
		s.selected = cycleIndex(s.selected, direction, len(s.entries))
		return
	}
	s.focus = ctx.SaveFocus()
	d.observeChatVisit()
	entries := orderRecentChats(d.openChats(), s.recent)
	key := d.currentChatKey()
	current := slices.IndexFunc(entries, func(chat c.ChatSummary) bool { return chat.Key() == key })
	if len(entries) == 0 || len(entries) == 1 && current == 0 {
		s.restoreFocus = true
		return
	}
	if current < 0 && direction < 0 {
		// The new-chat page is not listed; going back from it starts at the end.
		current = 0
	}
	binding := d.shortcutBinding(shortcuts.TabRecentNext)
	if direction < 0 {
		binding = d.shortcutBinding(shortcuts.TabRecentPrevious)
	}
	release := n.Modifiers(0)
	for _, chord := range shortcuts.Keys(binding) {
		release = chord.Mods &^ n.Shift
	}
	s.entries, s.selected, s.release = entries, cycleIndex(current, direction, len(entries)), release
	if release == 0 {
		// Without a held modifier there is no release to wait for.
		d.commitChatSwitch(s.selected)
		return
	}
	s.open = true
}

// chatSwitcherReleased commits the open switcher when the modifier that opened
// it is let go. The workbench observes it too: a quick tap can release the
// modifier before the overlay takes the keyboard.
func (d *desktop) chatSwitcherReleased(ev n.InputEvent) bool {
	s := &d.keymap.switcher
	if !s.open || ev.Kind != n.InputKeyUp || ev.Mods&s.release != 0 {
		return false
	}
	d.commitChatSwitch(s.selected)
	if d.window != nil {
		d.window.Invalidate()
	}
	return true
}

// settleChatSwitch commits a list that opened after its modifier was let go,
// since no release is left to wait for.
func (d *desktop) settleChatSwitch(held n.Modifiers) {
	if s := &d.keymap.switcher; s.open && held&s.release == 0 {
		d.commitChatSwitch(s.selected)
	}
}

// chatSwitcherEscaped closes the open list on an Escape seen outside a frame,
// and reports whether it did. The list closes at once, so releasing the modifier
// before the next frame does not commit; that frame restores the focus.
func (d *desktop) chatSwitcherEscaped() bool {
	s := &d.keymap.switcher
	if !s.open {
		return false
	}
	s.open, s.restoreFocus = false, true
	if d.window != nil {
		d.window.Invalidate()
	}
	return true
}

// chatSwitcherModifiers notes the modifiers the keyboard holds. A command routed
// from a web page runs frames later, when they may already be let go.
func (d *desktop) chatSwitcherModifiers(held n.Modifiers) { d.keymap.switcher.held = held }

// cancelChatSwitch closes the list and leaves the current Chat as it is.
func (d *desktop) cancelChatSwitch(ctx *n.Context) {
	s := &d.keymap.switcher
	page := s.page
	s.open, s.entries, s.restoreFocus, s.page = false, nil, false, nil
	if page != nil {
		page.focusPage = page.page != nil && !page.failed
		ctx.Invalidate()
		return
	}
	s.focus.Restore(ctx)
}

// commitChatSwitch opens the chosen Chat if it is still open somewhere.
func (d *desktop) commitChatSwitch(index int) {
	s := &d.keymap.switcher
	entries := s.entries
	s.open, s.entries = false, nil
	if index < 0 || index >= len(entries) {
		return
	}
	key := entries[index].Key()
	chats := d.openChats()
	target := slices.IndexFunc(chats, func(chat c.ChatSummary) bool { return chat.Key() == key })
	if target < 0 || key == d.currentChatKey() {
		s.restoreFocus = true
		return
	}
	s.page = nil
	s.pending, s.pendingFrom = key, sidebarSelection(d.presentedChatView()).key()
	s.pendingUntil = time.Now().Add(chatSwitchTimeout)
	d.openSidebarChat(chats[target])
}

// chatSwitcherOverlay renders the listbox. It holds focus
// so it sees the release of the modifier that opened it.
func (d *desktop) chatSwitcherOverlay(ctx *n.Context) {
	s := &d.keymap.switcher
	if s.restoreFocus {
		// The bookmarked element exists only once the frame has built it.
		d.cancelChatSwitch(ctx)
	}
	if !s.open {
		return
	}
	if !ctx.WindowActive() {
		// Another window has the keyboard, so the release would never arrive.
		d.cancelChatSwitch(ctx)
		return
	}
	// The order is fixed, but titles and activity stay current.
	for _, chat := range d.openChats() {
		if i := slices.IndexFunc(s.entries, func(entry c.ChatSummary) bool { return entry.Key() == chat.Key() }); i >= 0 {
			s.entries[i] = chat
		}
	}
	t, tr := d.theme, d.tr
	n.Overlay(ctx, func() {
		backdrop := n.Box(ctx.Key("chat-switcher")).Absolute().Fill().AlignItems(n.Center)
		// macOS turns a click with Control held into a secondary one.
		if backdrop.Clicked() || backdrop.RightClicked() {
			d.cancelChatSwitch(ctx)
			return
		}
		_, height := ctx.Size()
		backdrop.Padding(height*.12, 16, 16, 16).Children(func() {
			panel := n.Column(ctx).Width(520).MaxWidthPercent(100).Padding(4).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("popover")).Clip().
				TextColor(t.Tokens.Color("popover-foreground")).FontSize(t.UIFontSize).FontWeight(400).
				Role(n.RoleListBox).Label(tr.TabSwitcherTitle()).TabStop(false).FocusRing(false).Focus()
			t.Tokens.Elevate(panel, "floating")
			panel.HandleInput(func(ev n.InputEvent) bool {
				switch {
				case d.chatSwitcherReleased(ev):
				case ev.Kind != n.InputKeyDown:
					return false
				case ev.Key == n.KeyEscape:
					d.cancelChatSwitch(ctx)
				case ev.Key == n.KeyEnter:
					d.commitChatSwitch(s.selected)
				case ev.Key == n.KeyDown:
					s.selected = cycleIndex(s.selected, 1, len(s.entries))
				case ev.Key == n.KeyUp:
					s.selected = cycleIndex(s.selected, -1, len(s.entries))
				default:
					return false
				}
				return true
			})
			panel.Children(func() {
				n.Row(ctx).FillWidth().Padding(6, 8).Justify(n.SpaceBetween).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("muted-foreground")).Children(func() {
					n.Text(ctx, tr.TabSwitcherTitle()).FontWeight(500)
					n.Text(ctx, strconv.Itoa(s.selected+1)+" / "+strconv.Itoa(len(s.entries))).FontFeatures("tnum").TextColor(t.Tokens.Color("faint-foreground"))
				})
				n.Scroll(ctx).FillWidth().MaxHeight(height * .6).Children(func() {
					n.Column(ctx).FillWidth().Children(func() {
						for i, entry := range s.entries {
							d.chatSwitcherRow(ctx, i, entry)
						}
					})
				})
			})
		})
	})
}

// chatSwitcherRow shows a Chat with its Project and Worktree, and the icon and
// activity its Sidebar row has. A pointer that
// moves over it selects it; one that merely rests there when the list opens
// does not.
func (d *desktop) chatSwitcherRow(ctx *n.Context, index int, chat c.ChatSummary) {
	s, t := &d.keymap.switcher, d.theme
	selected := s.selected == index
	row := n.Row(ctx.Key(chat.Key())).FillWidth().Padding(8, 10).Gap(10).AlignItems(n.Center).Radius(u.RadiusLG).Role(n.RoleOption).AccessSelected(selected)
	row.HandleInput(func(ev n.InputEvent) bool {
		if ev.Kind != n.InputPointerMove || s.selected == index {
			return false
		}
		s.selected = index
		return true
	})
	if selected {
		row.Background(t.Tokens.Color("state-hover")).ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollNearest})
	}
	if row.Clicked() || row.RightClicked() {
		d.commitChatSwitch(index)
	}
	detail := ""
	if project := d.projectForWorktree(chat.WorktreeID); project != nil {
		detail = d.projectName(*project)
		for _, w := range project.Worktrees {
			if w.ID == chat.WorktreeID && !project.Standalone() {
				detail += " · " + projectWorktreeName(*project, w)
			}
		}
	}
	row.Label(chat.Title).Children(func() {
		d.sidebarChatMark(ctx, chat, true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(ctx, chat.Title).FillWidth().MaxLines(1).FixedLineHeight(t.UIFontSize + 6).TextColor(t.Tokens.Color("foreground"))
			n.Text(ctx, detail).FillWidth().MaxLines(1).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("faint-foreground"))
		})
		d.sidebarAgentActivity(ctx, d.sidebarVisibleActivity(chat), false)
	})
}
