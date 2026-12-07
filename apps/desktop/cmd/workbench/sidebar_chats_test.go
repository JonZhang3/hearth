package main

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
)

func TestCollapsedProjectShowsCurrentChatAndChatsWithVisibleActivity(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	completion := "finished-turn"
	idleTab, emptyTab := "idle-tab", "empty-tab"
	rows := []c.WorktreeAgentSummary{
		{WorktreeID: "worktree", Kind: "chat", TabID: &idleTab, ThreadID: "idle", Title: "Idle chat", Activity: "idle"},
		{WorktreeID: "worktree", Kind: "chat", TabID: &emptyTab, ThreadID: "empty", Title: "Chat without activity"},
		{Kind: "chat", ThreadID: "working", Title: "Working chat", Activity: "working"},
		{Kind: "chat", ThreadID: "done", Title: "Finished chat", Activity: "done", CompletionID: &completion},
	}
	selection := sidebarAgentSelection{}
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.compactSidebarChats(ctx, rows, selection, nil)
	}, 400, 200)
	for _, title := range []string{"Idle chat", "Chat without activity"} {
		if _, visible := view.Find(title); visible {
			t.Fatalf("collapsed project shows %q", title)
		}
	}
	if _, visible := view.Find("Working chat"); !visible {
		t.Fatal("collapsed project hides a working Chat")
	}
	finished, visible := view.Find("Finished chat")
	if !visible {
		t.Fatal("collapsed project hides an unread completion")
	}
	view.Move(finished.X+finished.W/2, finished.Y+finished.H/2)
	selection = sidebarAgentSelection{worktree: "worktree", tab: idleTab, kind: "chat", thread: "idle"}
	view.Frame()
	if _, visible := view.Find("Idle chat"); !visible {
		t.Fatal("collapsed project hides the current idle Chat")
	}
	d.sidebarChats.receipts = map[string]string{rows[3].Key(): completion}
	view.Frame()
	if _, visible := view.Find("Finished chat"); visible {
		t.Fatal("the acknowledged completion stayed visible while the pointer was over the group")
	}
	selection = sidebarAgentSelection{worktree: "worktree", tab: emptyTab, kind: "chat", thread: "empty"}
	view.Frame()
	if _, visible := view.Find("Chat without activity"); !visible {
		t.Fatal("collapsed project hides the current Chat without activity")
	}
	if _, visible := view.Find("Idle chat"); visible {
		t.Fatal("collapsed project shows the previously selected idle Chat")
	}
}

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
	project := c.ProjectWithWorktrees{Project: c.Project{ID: "project"}, Worktrees: []c.Worktree{{ID: worktree, IsMainWorktree: true, Availability: "available"}}}
	d := &desktop{data: &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{project}}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	s := &d.sidebarChats
	s.projects = map[string]*sidebarChatHistory{project.Project.ID: history}
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		scroll := n.Scroll(ctx).Fill().TrackScroll(&s.scroll)
		s.viewport = scroll.Bounds()
		s.beginSidebarFrame()
		scroll.Children(func() { d.projectChatRows(ctx, project, true, sidebarSelection(d.presentedWorktreeSession()), nil) })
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
		d.sidebarChatRow(ctx, destination, false, false, sidebarSelection(d.presentedWorktreeSession()).matches(destination), nil)
	}, 300, 120)
	if err := tester.Click(destination.Title); err != nil {
		t.Fatal(err)
	}
	active := d.presentedWorktreeSession().ActiveTabID
	if active == nil || *active != *destination.TabID || len(d.worktreeWrites) != 2 {
		t.Fatal("archive blocked unrelated navigation or queued a duplicate")
	}
}

func TestCommittedArchiveReleasesClosedChatViewsAndKeepsUnsavedEdits(t *testing.T) {
	d := &desktop{}
	d.chat.views = map[string]*chatView{
		"archived":  {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "archived"}}},
		"version":   {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "version"}}},
		"side-chat": {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "side-chat"}}},
		"unsaved":   {messageEdit: messageEditState{writeDone: make(chan struct{})}},
		"unrelated": {},
	}
	d.releaseDepartedChatViews([]string{"archived", "version", "side-chat", "unsaved"}, true)
	for _, id := range []string{"archived", "version", "side-chat"} {
		if d.chat.views[id] != nil {
			t.Fatalf("archived Chat %s retained its loaded transcript", id)
		}
	}
	if d.chat.views["unsaved"] == nil || d.chat.views["unrelated"] == nil {
		t.Fatal("archive discarded an unsaved edit or an unrelated view")
	}
}

// The Sidebar marks the Chat or Terminal session a view belongs to, so it
// never points at another conversation while a file beside it is active.
func TestSidebarSelectionFollowsTheViewOwner(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	view, err := core.CreateWorktreeView("worktree", "thread", 0)
	if err != nil {
		t.Fatal(err)
	}
	chat := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "chat", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: now}, WorktreeID: "worktree", ThreadID: "thread"}
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file", Kind: "file", Title: "a.go", Status: "ready", CreatedAt: now}, WorktreeID: "worktree", RelativePath: "a.go", ViewMode: "source"}
	for _, tab := range []c.WorktreeTab{chat, file} {
		if view, err = core.InsertWorktreeTab(view, tab, ""); err != nil {
			t.Fatal(err)
		}
	}
	owner := c.WorktreeAgentSummary{Kind: "chat", WorktreeID: "worktree", TabID: &chat.ID, ThreadID: "thread"}
	other := owner
	other.ThreadID = "other-thread"
	if selection := sidebarSelection(view); !selection.matches(owner) || selection.matches(other) {
		t.Fatal("a file beside the Chat moved the Sidebar selection")
	}
	blank, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if blank, err = core.InsertWorktreeTab(blank, file, ""); err != nil {
		t.Fatal(err)
	}
	if selection := sidebarSelection(blank); selection.matches(owner) || selection.kind != "" {
		t.Fatal("the new-chat page selected an existing conversation")
	}
	terminal := &c.TerminalTab{WorktreeTabBase: c.WorktreeTabBase{ID: "shell", Kind: "terminal", Title: "Terminal", Status: "ready", CreatedAt: now}}
	session := c.WorktreeAgentSummary{Kind: "terminal", WorktreeID: "worktree", TabID: &terminal.ID}
	terminalView, err := core.CreateWorktreeView("worktree", c.TerminalViewID(terminal.ID), 0)
	if err != nil {
		t.Fatal(err)
	}
	terminalView.Tabs, terminalView.TabGroups[0].TabIDs = []c.WorktreeTab{terminal}, []string{terminal.ID}
	terminalView.TabGroups[0].ActiveTabID, terminalView.ActiveTabID = &terminal.ID, &terminal.ID
	if selection := sidebarSelection(terminalView); !selection.matches(session) {
		t.Fatal("a Terminal session's view did not select it")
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

func TestNewChatSupersedesPendingSidebarChatInSameWorktree(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data:             &app.ActivatedProjects{Application: &c.ApplicationSession{CurrentWorktreeID: &session.WorktreeID}, Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
		sidebarState:     &c.SidebarState{},
		theme:            u.NewTheme(false, nil),
		tr:               i18n.Translator{Locale: "en"},
	}
	d.openSidebarChat(c.WorktreeAgentSummary{Kind: "chat", WorktreeID: session.WorktreeID, ThreadID: "other"})
	if len(d.worktreeWrites) != 1 {
		t.Fatal("sidebar selection did not queue the Chat view")
	}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.sidebar(ctx)
	}, 300, 320)
	if err := tester.Click(d.tr.TabsNewChat()); err != nil {
		t.Fatal(err)
	}
	if len(d.worktreeWrites) != 2 {
		t.Fatal("New Chat was disabled or did not queue the blank view behind the pending open")
	}
	open, landing := d.worktreeWrites[0], d.worktreeWrites[1]
	if saved, err := open.run(t.Context()); saved != nil || err != nil {
		t.Fatalf("the superseded Chat open must leave the blank view alone: %v", err)
	}
	open.settled(nil)
	// The blank-view activation has returned from Runtime.
	landing.settled(nil)
	if _, shown := d.chat.landingShown[session.WorktreeID]; !shown {
		t.Fatal("New Chat did not present the blank view")
	}
}

// A Project lists the Chats of all its Worktrees as one history. Paging it
// must show every Chat exactly once and newest first, even when Worktrees
// interleave in time; a skipped Chat would vanish from navigation.
func TestProjectHistoryPagesEveryWorktreeChatOnce(t *testing.T) {
	stored := map[string][]c.WorktreeAgentSummary{}
	var want []string
	for index := range 29 {
		worktree := "main"
		if index%3 == 0 {
			worktree = "linked"
		}
		id := fmt.Sprintf("thread-%02d", index)
		stamp := time.Date(2026, 1, 1, 0, 0, index/2, 0, time.UTC).Format(time.RFC3339Nano)
		stored[worktree] = append(stored[worktree], c.WorktreeAgentSummary{Kind: "chat", WorktreeID: worktree, ThreadID: id, SortAt: stamp})
		want = append(want, id)
	}
	// Runtime returns one keyset page per Worktree, ordered by (sortAt, threadId).
	read := func(worktree string, cursor *c.AgentHistoryCursor) c.AgentHistoryResult {
		items := slices.Clone(stored[worktree])
		slices.SortFunc(items, compareSidebarHistory)
		if cursor != nil {
			items = slices.DeleteFunc(items, func(item c.WorktreeAgentSummary) bool {
				return compareSidebarHistory(item, c.WorktreeAgentSummary{SortAt: cursor.SortAt, ThreadID: cursor.ThreadID}) <= 0
			})
		}
		result := c.AgentHistoryResult{WorktreeID: worktree}
		if len(items) > sidebarHistoryPage {
			last := items[sidebarHistoryPage-1]
			result.NextCursor = &c.AgentHistoryCursor{SortAt: last.SortAt, ThreadID: last.ThreadID}
			items = items[:sidebarHistoryPage]
		}
		result.Items = items
		return result
	}
	streams := []*sidebarHistoryStream{{source: sidebarHistorySource{worktree: "main"}}, {source: sidebarHistorySource{worktree: "linked"}}}
	refill := func(empty []*sidebarHistoryStream) error {
		for _, stream := range empty {
			result := read(stream.source.worktree, stream.cursor)
			stream.buffer, stream.cursor, stream.done = result.Items, result.NextCursor, result.NextCursor == nil
		}
		return nil
	}
	var got []c.WorktreeAgentSummary
	for page := 0; slices.ContainsFunc(streams, (*sidebarHistoryStream).more); page++ {
		if page > 10 {
			t.Fatal("history paging did not finish")
		}
		items, err := mergeSidebarHistory(streams, sidebarHistoryPage, refill)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, items...)
	}
	if !slices.IsSortedFunc(got, compareSidebarHistory) {
		t.Fatal("Project history is not newest first")
	}
	ids := make([]string, 0, len(got))
	for _, item := range got {
		ids = append(ids, item.ThreadID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, want) {
		t.Fatalf("Project history lost or repeated Chats:\n got %v\nwant %v", ids, want)
	}
}
