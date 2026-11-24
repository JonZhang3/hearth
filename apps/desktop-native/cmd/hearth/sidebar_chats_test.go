package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop-native/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

func TestSidebarHistoryKeepsVisibleChatWhenNewerRowsArrive(t *testing.T) {
	const worktree = "worktree"
	summary := func(index int) c.WorktreeAgentSummary {
		key := fmt.Sprintf("%03d", index)
		return c.WorktreeAgentSummary{WorktreeID: worktree, Kind: "chat", ThreadID: key, Title: "Chat " + key, SortAt: key}
	}
	history := &sidebarChatHistory{loaded: true, limit: 80}
	for index := 1; index <= 80; index++ {
		history.items = append(history.items, summary(index))
	}
	d := &desktop{data: &app.ActivatedProjects{}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	s := &d.sidebarChats
	s.worktrees = map[string]*sidebarChatHistory{worktree: history}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		scroll := n.Scroll(ctx).Fill().TrackScroll(&s.scroll)
		s.viewport = scroll.Bounds()
		s.beginSidebarFrame()
		scroll.Children(func() { d.worktreeChatRows(ctx, worktree, true, sidebarSelection(d.presentedWorktreeSession())) })
		s.restoreSidebarAnchor(ctx)
	}, 310, 230, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	s.scroll.Y = 915
	view.Frame()
	view.Advance(50 * time.Millisecond)
	const title = "Chat 048"
	before, ok := view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y < 0 || before.Bounds.Y >= 230 {
		t.Fatalf("reading position was not reached: %+v, scroll=%v", before.Bounds, s.scroll.Y)
	}
	if _, ok := view.AccessByRole(n.RoleButton, "Chat 001"); ok {
		t.Fatal("offscreen history still exposes interactive rows")
	}
	for index := 81; index <= 84; index++ {
		history.items = append(history.items, summary(index))
	}
	history.limit += 4
	view.Frame()
	view.Advance(50 * time.Millisecond)
	after, ok := view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y != after.Bounds.Y {
		t.Fatalf("visible Chat jumped from %v to %v, scroll=%v", before.Bounds.Y, after.Bounds.Y, s.scroll.Y)
	}
	history.items = history.items[:80]
	history.limit -= 4
	view.Frame()
	view.Advance(50 * time.Millisecond)
	after, ok = view.AccessByRole(n.RoleButton, title)
	if !ok || before.Bounds.Y != after.Bounds.Y {
		t.Fatalf("visible Chat jumped after removal: %v to %v", before.Bounds.Y, after.Bounds.Y)
	}
}

// While archive is waiting for its Worktree, selecting an already-open Chat
// must take effect immediately. A repeat archive only queues one mutation.
func TestSidebarChatRemainsNavigableDuringArchive(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, title string) c.WorktreeAgentSummary {
		tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: title, Status: "ready",
			CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, WorktreeID: session.WorktreeID, ThreadID: id + "-thread"}
		session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
		return c.WorktreeAgentSummary{Kind: "chat", WorktreeID: session.WorktreeID, TabID: &tab.ID, ThreadID: tab.ThreadID, Title: title}
	}
	destination := add("destination", "Destination Chat")
	archive := add("archive", "Archive Chat")
	d := &desktop{
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
		theme:            u.NewTheme(false, nil),
		tr:               i18n.Translator{Locale: "en"},
	}
	d.runSidebarChatAction(archive, "archive", "", n.Rect{}, true)
	d.runSidebarChatAction(archive, "archive", "", n.Rect{}, true)
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.sidebarChatRow(ctx, destination, false, false, sidebarSelection(d.presentedWorktreeSession()).matches(destination))
	}, 300, 120)
	if err := tester.Click(destination.Title); err != nil {
		t.Fatal(err)
	}
	active := d.presentedWorktreeSession().ActiveTabID
	if active == nil || *active != *destination.TabID || len(d.worktreeWrites) != 2 {
		t.Fatal("archive blocked unrelated navigation or queued a duplicate")
	}
}

func TestSidebarSelectionTracksPendingActivationAndOptimisticClose(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id string) c.WorktreeAgentSummary {
		t.Helper()
		tab := &c.ChatTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, ThreadID: id + "-thread",
		}
		session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
		return c.WorktreeAgentSummary{Kind: "chat", WorktreeID: session.WorktreeID, TabID: &tab.ID, ThreadID: tab.ThreadID}
	}
	first, second := add("first"), add("second")
	d := &desktop{
		data:                 &app.ActivatedProjects{Session: session},
		worktreeTabSelection: map[string]*string{session.WorktreeID: first.TabID},
	}
	other := first
	other.WorktreeID = "other"
	stale := first
	stale.ThreadID = "old-version"
	selection := sidebarSelection(d.presentedWorktreeSession())
	if !selection.matches(first) || selection.matches(second) || selection.matches(other) || selection.matches(stale) {
		t.Fatal("sidebar selection lost pending activation or matched a different resource")
	}
	d.closingChats = map[worktreeTabTarget]bool{{session.WorktreeID, *first.TabID}: true}
	selection = sidebarSelection(d.presentedWorktreeSession())
	if !selection.matches(second) || selection.matches(first) {
		t.Fatal("sidebar selection did not follow the optimistic close")
	}
}

func TestSidebarChatSelectionSupersedesNavigationAndPinsPreview(t *testing.T) {
	for _, preview := range []bool{false, true} {
		session, err := core.CreateWorktreeSession("current")
		if err != nil {
			t.Fatal(err)
		}
		chat := &c.ChatTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: "chat", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, ThreadID: "thread",
		}
		if preview {
			session, err = core.InsertWorktreePreviewTab(session, chat, session.FocusedGroupID)
		} else {
			session, err = core.InsertWorktreeTab(session, chat, session.FocusedGroupID)
		}
		if err != nil {
			t.Fatal(err)
		}
		d := &desktop{data: &app.ActivatedProjects{Session: session}, worktreeInFlight: map[string]bool{session.WorktreeID: true}}
		previous := d.beginWorktreeNavigation()
		d.openSidebarChat(c.WorktreeAgentSummary{Kind: "chat", WorktreeID: session.WorktreeID, ThreadID: chat.ThreadID, TabID: &chat.ID})
		if previous() {
			t.Fatal("in-flight navigation could still replace the later sidebar selection")
		}
		if preview && (len(d.worktreeWrites) != 1 || d.worktreeTabSelection[session.WorktreeID] != nil) {
			t.Fatal("sidebar preview selection bypassed Runtime's pinned open")
		}
		if !preview && (len(d.worktreeWrites) != 2 || d.worktreeTabSelection[session.WorktreeID] == nil) {
			t.Fatal("existing pinned Chat did not select immediately and restore Worktree ownership")
		}
	}
}
