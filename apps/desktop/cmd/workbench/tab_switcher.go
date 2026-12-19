package main

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/icons"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	mygo "github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// tabSwitcherState traverses tabs by recent use. Only activation changes visit order.
type tabSwitcherState struct {
	recent []string
	// lastWorktree and lastTab are the last recorded visit.
	lastWorktree, lastTab string
	open                  bool
	entries               []switcherEntry
	selected              int
	// release are the modifiers whose release commits the selection.
	release    n.Modifiers
	focus      n.FocusBookmark
	metadata   map[string]*c.ChatView
	refreshing bool
	// pending is the cross-worktree target awaiting navigation, so the
	// intermediate default tab is not recorded; it expires at pendingUntil
	// in case the navigation is refused.
	pending      string
	pendingUntil time.Time
}

type switcherEntry struct {
	worktreeID, projectName, worktreeName string
	tab                                   c.ViewTab
}

func switcherKey(worktree, tab string) string { return worktree + "\x00" + tab }

func (e switcherEntry) key() string { return switcherKey(e.worktreeID, e.tab.TabIdentity().ID) }

func (s *tabSwitcherState) recordVisit(key string) {
	s.recent = slices.DeleteFunc(s.recent, func(k string) bool { return k == key })
	s.recent = append([]string{key}, s.recent...)
}

// orderSwitcherEntries keeps unvisited tabs in source order behind actual visits.
func orderSwitcherEntries(entries []switcherEntry, recent []string) []switcherEntry {
	byKey := make(map[string]switcherEntry, len(entries))
	for _, e := range entries {
		byKey[e.key()] = e
	}
	ordered := make([]switcherEntry, 0, len(entries))
	for _, key := range recent {
		if e, ok := byKey[key]; ok {
			ordered = append(ordered, e)
			delete(byKey, key)
		}
	}
	for _, e := range entries {
		if _, ok := byKey[e.key()]; ok {
			ordered = append(ordered, e)
		}
	}
	return ordered
}

// cycleIndex steps index by direction, wrapping within count.
func cycleIndex(index, direction, count int) int {
	if count == 0 {
		return 0
	}
	return ((index+direction)%count + count) % count
}

// observeTabVisit records the active tab as a visit while no traversal or
// switch navigation is in flight.
func (d *desktop) observeTabVisit() {
	s := &d.keymap.switcher
	session := d.presentedChatView()
	if session == nil || session.ActiveTabID == nil || s.open {
		return
	}
	worktree, tab := session.WorktreeID, *session.ActiveTabID
	if s.pending != "" && time.Now().After(s.pendingUntil) {
		s.pending = ""
	}
	if s.pending == "" && worktree == s.lastWorktree && tab == s.lastTab {
		return
	}
	key := switcherKey(worktree, tab)
	if s.pending != "" && s.pending != key {
		return
	}
	s.pending, s.lastWorktree, s.lastTab = "", worktree, tab
	s.recordVisit(key)
}

// switcherCandidates collects metadata only; other worktrees are never selected for it.
func (d *desktop) switcherCandidates() []switcherEntry {
	if d.data == nil {
		return nil
	}
	current := d.presentedChatView()
	var out []switcherEntry
	for _, project := range d.data.Projects {
		for _, worktree := range project.Worktrees {
			if worktree.Availability != "available" || d.worktreeBusy(worktree.ID) {
				continue
			}
			session := d.keymap.switcher.metadata[worktree.ID]
			if current != nil && current.WorktreeID == worktree.ID {
				session = current
			}
			if session == nil {
				continue
			}
			for _, tab := range viewSwitchableTabs(session) {
				out = append(out, switcherEntry{worktree.ID, d.projectName(project), worktreeName(worktree), tab})
			}
		}
	}
	return out
}

// viewSwitchableTabs lists main-group tabs and then the right sidebar's.
func viewSwitchableTabs(session *c.ChatView) []c.ViewTab {
	tabs := viewMainTabs(session)
	for _, id := range session.Sidebar.TabIDs {
		for _, tab := range session.Tabs {
			if tab.TabIdentity().ID == id {
				tabs = append(tabs, tab)
			}
		}
	}
	return tabs
}

// refreshSwitcherMetadata reads the sessions of other available worktrees;
// one unreachable host never blocks local or already-loaded tabs.
func (d *desktop) refreshSwitcherMetadata() {
	s := &d.keymap.switcher
	if s.refreshing || d.data == nil || d.client == nil {
		return
	}
	var ids []string
	for _, project := range d.data.Projects {
		for _, worktree := range project.Worktrees {
			if worktree.Availability == "available" && (d.data.Session == nil || d.data.Session.WorktreeID != worktree.ID) {
				ids = append(ids, worktree.ID)
			}
		}
	}
	s.refreshing = true
	client := d.client
	go func() {
		// A bounded, timed fan-out keeps one slow SSH host from holding back
		// every other Worktree's tabs.
		found := map[string]*c.ChatView{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		limit := make(chan struct{}, 4)
		for _, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				limit <- struct{}{}
				defer func() { <-limit }()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if session, err := client.GetChatView(ctx, id); err == nil {
					mu.Lock()
					found[id] = session
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		mygo.RunOnMain(func() {
			s.refreshing = false
			s.metadata = found
			if s.open {
				d.pruneTabSwitch()
			}
			if d.window != nil {
				d.window.Invalidate()
			}
		})
	}()
}

// beginTabSwitch starts one frozen traversal, or moves the selection of the open one.
func (d *desktop) beginTabSwitch(ctx *n.Context, direction int) {
	s := &d.keymap.switcher
	if s.open {
		s.selected = cycleIndex(s.selected, direction, len(s.entries))
		return
	}
	session := d.presentedChatView()
	if session != nil && session.ActiveTabID != nil {
		s.recordVisit(switcherKey(session.WorktreeID, *session.ActiveTabID))
	}
	candidates := d.switcherCandidates()
	live := make(map[string]bool, len(candidates))
	for _, e := range candidates {
		live[e.key()] = true
	}
	s.recent = slices.DeleteFunc(s.recent, func(k string) bool { return !live[k] })
	entries := orderSwitcherEntries(candidates, s.recent)
	d.refreshSwitcherMetadata()
	if len(entries) < 2 {
		return
	}
	current := 0
	if session != nil && session.ActiveTabID != nil {
		current = max(0, slices.IndexFunc(entries, func(e switcherEntry) bool {
			return e.key() == switcherKey(session.WorktreeID, *session.ActiveTabID)
		}))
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
		d.commitTabSwitch(s.selected)
		return
	}
	s.focus = ctx.SaveFocus()
	s.open = true
}

// tabSwitcherReleased commits the open switcher when the modifier that opened
// it is let go. The workbench observes it too: a quick tap can release the
// modifier before the overlay takes the keyboard.
func (d *desktop) tabSwitcherReleased(ev n.InputEvent) bool {
	s := &d.keymap.switcher
	if !s.open || ev.Kind != n.InputKeyUp || ev.Mods&s.release != 0 {
		return false
	}
	d.commitTabSwitch(s.selected)
	if d.window != nil {
		d.window.Invalidate()
	}
	return true
}

func (d *desktop) pruneTabSwitch() {
	s := &d.keymap.switcher
	live := map[string]switcherEntry{}
	for _, e := range d.switcherCandidates() {
		live[e.key()] = e
	}
	selectedKey := ""
	if s.selected < len(s.entries) {
		selectedKey = s.entries[s.selected].key()
	}
	var next []switcherEntry
	for _, e := range s.entries {
		if current, ok := live[e.key()]; ok {
			next = append(next, current)
		}
	}
	if len(next) == 0 {
		d.cancelTabSwitch(nil)
		return
	}
	s.entries = next
	if i := slices.IndexFunc(next, func(e switcherEntry) bool { return e.key() == selectedKey }); i >= 0 {
		s.selected = i
	} else {
		s.selected = min(s.selected, len(next)-1)
	}
}

func (d *desktop) cancelTabSwitch(ctx *n.Context) {
	s := &d.keymap.switcher
	s.open, s.entries = false, nil
	if ctx != nil {
		s.focus.Restore(ctx)
	}
}

// commitTabSwitch activates the target if it still exists, navigating to its
// worktree first when needed. The visit is recorded once it becomes active.
func (d *desktop) commitTabSwitch(index int) {
	s := &d.keymap.switcher
	entries := s.entries
	s.open, s.entries = false, nil
	if index < 0 || index >= len(entries) {
		return
	}
	target := entries[index]
	if !slices.ContainsFunc(d.switcherCandidates(), func(e switcherEntry) bool { return e.key() == target.key() }) {
		return
	}
	s.pending = ""
	if session := d.presentedChatView(); session == nil || session.WorktreeID != target.worktreeID {
		s.pending, s.pendingUntil = target.key(), time.Now().Add(10*time.Second)
		if chat, ok := target.tab.(*c.ChatTab); ok && d.mirrorBeforeChatNavigation(chat.ThreadID, func() {
			d.selectViewTab(target.worktreeID, chat.ID)
		}) {
			return
		}
	}
	d.selectViewTab(target.worktreeID, target.tab.TabIdentity().ID)
}

// tabSwitcherOverlay renders the listbox. It holds focus
// so it sees the release of the modifier that opened it.
func (d *desktop) tabSwitcherOverlay(ctx *n.Context) {
	s := &d.keymap.switcher
	if !s.open {
		return
	}
	t, tr := d.theme, d.tr
	n.Overlay(ctx, func() {
		backdrop := n.Box(ctx.Key("tab-switcher")).Absolute().Fill().AlignItems(n.Center)
		if backdrop.Clicked() {
			d.cancelTabSwitch(ctx)
			return
		}
		_, height := ctx.Size()
		backdrop.Padding(height*.12, 16, 16, 16).Children(func() {
			panel := n.Column(ctx).Width(520).MaxWidthPercent(100).Padding(4).Radius(u.RadiusXL).Border(1, t.Tokens.Color("edge-strong")).Background(t.Tokens.Color("popover")).Clip().
				TextColor(t.Tokens.Color("popover-foreground")).FontSize(t.UIFontSize).FontWeight(400).
				Role(n.RoleListBox).Label(tr.TabSwitcherTitle()).TabStop(false).Focus()
			t.Tokens.Elevate(panel, "floating")
			panel.HandleInput(func(ev n.InputEvent) bool {
				switch {
				case d.tabSwitcherReleased(ev):
				case ev.Kind != n.InputKeyDown:
					return false
				case ev.Key == n.KeyEscape:
					d.cancelTabSwitch(ctx)
				case ev.Key == n.KeyEnter:
					d.commitTabSwitch(s.selected)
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
							d.tabSwitcherRow(ctx, i, entry)
						}
					})
				})
			})
		})
	})
}

func (d *desktop) tabSwitcherRow(ctx *n.Context, index int, entry switcherEntry) {
	s, t, tr := &d.keymap.switcher, d.theme, d.tr
	selected := s.selected == index
	row := n.Row(ctx.Key(entry.key())).FillWidth().Padding(8, 10).Gap(10).AlignItems(n.Center).Radius(u.RadiusLG).Role(n.RoleOption).AccessSelected(selected)
	if selected {
		row.Background(t.Tokens.Color("state-hover")).ScrollIntoView(n.ScrollIntoViewOptions{Block: n.ScrollNearest})
	} else if row.Hovered() {
		row.Background(t.Tokens.Color("state-hover").Alpha(.5))
	}
	if row.Clicked() {
		d.commitTabSwitch(index)
	}
	title, icon, extra := d.tabPresentation(entry.tab)
	iconColor := t.Tokens.Color("muted-foreground")
	if selected {
		iconColor = t.Tokens.Color("foreground")
	}
	row.Label(title).Children(func() {
		n.Icon(ctx, icons.Get(icon, false)).Size(16, 16).Shrink(0).TextColor(iconColor).AccessHidden(true)
		n.Column(ctx).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Row(ctx).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
				n.Text(ctx, title).MinWidth(0).MaxLines(1).FixedLineHeight(t.UIFontSize + 6).TextColor(t.Tokens.Color("foreground"))
				if file, ok := entry.tab.(*c.FileTab); ok && d.fileHasDraft(file) {
					n.Box(ctx).Size(6, 6).Shrink(0).Radius(6 / 2.0).Background(t.Tokens.Color("muted-foreground")).Role(n.RoleImage).Label(tr.TabSwitcherUnsaved())
				}
			})
			detail := entry.projectName + " · " + entry.worktreeName
			if extra != "" {
				detail += " · " + extra
			}
			n.Text(ctx, detail).FillWidth().MaxLines(1).FontSize(t.CaptionFontSize()).FixedLineHeight(t.UIFontSize + 2).TextColor(t.Tokens.Color("faint-foreground"))
		})
	})
}
