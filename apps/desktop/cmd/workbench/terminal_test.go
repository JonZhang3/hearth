package main

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/plugins/terminal"
	n "github.com/egoist/mygo/ui"
)

func TestTerminalLinkUsesVisibleSelectionBeforePersistence(t *testing.T) {
	worktree, terminalID, otherID := "worktree", "terminal", "other"
	d := &desktop{data: &app.ActivatedProjects{}}
	stream := &terminalStream{ctx: t.Context(), input: c.TerminalRequest{WorktreeID: worktree, TabID: terminalID}}
	view := &desktopTerminal{stream: stream}
	d.terminals = map[string]*desktopTerminal{terminalID: view}
	_, other := insertTestTerminal(t, worktree, otherID)
	session, terminal := insertTestTerminal(t, worktree, terminalID)
	session, err := core.InsertWorktreeTab(session, other, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	session, err = core.ActivateWorktreeTab(session, otherID)
	if err != nil {
		t.Fatal(err)
	}
	d.data.Session = session
	d.worktreeTabSelection = map[string]*string{worktree: &terminal.ID}
	if !d.terminalLinkVisible(view, stream) {
		t.Fatal("newly visible Terminal cannot open a link while selection persists")
	}
	d.data.Session, err = core.ActivateWorktreeTab(session, terminalID)
	if err != nil {
		t.Fatal(err)
	}
	d.worktreeTabSelection[worktree] = &otherID
	if d.terminalLinkVisible(view, stream) {
		t.Fatal("a hidden Terminal could complete an old link action")
	}
}

func TestRightSidebarToggleHidesOptimisticallyShownTerminal(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	_, tab := insertTestTerminal(t, session.WorktreeID, "terminal")
	session, err = core.InsertWorktreeSidebarTab(session, tab)
	if err != nil {
		t.Fatal(err)
	}
	session.Sidebar.Visible = false
	d := &desktop{
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
		theme:            u.NewTheme(false, nil),
		tr:               i18n.Translator{Locale: "en"},
	}
	d.activateChatTab(tab.ID)
	if d.data.Session.Sidebar.Visible || !d.presentedWorktreeSession().Sidebar.Visible {
		t.Fatal("fixture did not present the pending Terminal selection")
	}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.explorerToggle(ctx, 78, d.presentedWorktreeSession())
	}, 650, 200)
	toggle := d.tr.WorktreeHideTools()
	if _, ok := tester.Find(toggle); !ok {
		t.Fatal("the sidebar toggle must stay in the toolbar when other actions overflow")
	}
	if err := tester.Click(d.tr.CommonMoreActions()); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find(d.tr.TabsNewTerminal()); !ok {
		t.Fatal("the narrow toolbar did not expose the overflow actions")
	}
	toggles := 0
	for _, label := range tester.Texts() {
		if label == toggle {
			toggles++
		}
	}
	if toggles != 1 {
		t.Fatalf("the sidebar toggle should only appear in the toolbar, got %d", toggles)
	}
	tester.Key(0, n.KeyEscape)
	tester.Advance(250 * time.Millisecond)
	if err := tester.Click(toggle); err != nil {
		t.Fatal(err)
	}
	if len(d.worktreeWrites) != 2 {
		t.Fatal("hiding the sidebar did not queue behind selection")
	}
	shown, err := core.ActivateWorktreeTab(session, tab.ID)
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := d.worktreeWrites[1].transform(shown)
	if err != nil || hidden.Sidebar.Visible {
		t.Fatalf("the pending selection prevented hiding the sidebar: %v", err)
	}
}

func insertTestTerminal(t *testing.T, worktree, id string) (*c.WorktreeSession, *c.TerminalTab) {
	t.Helper()
	session, err := core.CreateWorktreeSession(worktree)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tab := &c.TerminalTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "terminal", Title: id, CreatedAt: now},
		ActivePaneID:    "pane-" + id,
		Layout:          c.TerminalLayoutNode{Kind: "leaf", PaneID: "pane-" + id},
		Panes:           []c.TerminalPaneConfig{{ID: "pane-" + id, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	return session, tab
}

func TestTerminalRetirementSurvivesRefreshFailure(t *testing.T) {
	session, tab := insertTestTerminal(t, "worktree", "terminal")
	d := &desktop{
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
		terminals:        map[string]*desktopTerminal{tab.ID: {cancel: func() {}}},
	}
	d.applyTerminalRetirements(session.WorktreeID, []string{tab.ID})
	if d.terminals[tab.ID] != nil || worktreeHasTab(d.data.Session, tab.ID) || len(d.worktreeWrites) != 1 {
		t.Fatal("retired Terminal remained visible while its refresh was queued")
	}
	attempts := 0
	saved, err := refreshRetiredTerminalWorktree(t.Context(), session.WorktreeID, func(context.Context, string) (*c.WorktreeSession, error) {
		attempts++
		return nil, errors.New("session read failed")
	})
	write := d.worktreeWrites[0]
	d.worktreeWrites = nil
	d.finishWorktreeWrite(write, nil, saved, err)
	if err == nil || attempts != 2 || worktreeHasTab(d.data.Session, tab.ID) {
		t.Fatal("refresh failure did not retry or restored the retired Terminal")
	}
	d.publishWorktreeSession(nil, session)
	if worktreeHasTab(d.data.Session, tab.ID) {
		t.Fatal("a stale Worktree snapshot revived an acknowledged retirement")
	}
}

func TestTerminalLinkShortcutsAreScopedToPrimaryLinkClicks(t *testing.T) {
	for _, tc := range []struct {
		scope  shortcuts.Scope
		button int
		mods   n.Modifiers
		want   shortcuts.CommandID
	}{
		{shortcuts.TerminalLink, 0, n.Cmd, shortcuts.OpenTerminalLinkInApp},
		{shortcuts.TerminalLink, 0, n.Shift | n.Cmd, shortcuts.OpenTerminalLinkInSystem},
		{"editor", 0, n.Cmd, ""},
		{"", 0, n.Shift | n.Cmd, ""},
		{shortcuts.TerminalLink, 1, n.Cmd, ""},
		{shortcuts.TerminalLink, 0, n.Cmd | n.Alt, ""},
		{shortcuts.TerminalLink, 0, 0, ""},
	} {
		if got := shortcuts.MatchPointer(tc.scope, tc.button, tc.mods); got != tc.want {
			t.Fatalf("scope %q, button %d, modifiers %v resolved %q, want %q", tc.scope, tc.button, tc.mods, got, tc.want)
		}
	}
}

func TestExternalMarkdownCannotUseTheWorktreeGrant(t *testing.T) {
	path := "/external/README.md"
	tab := &c.FileTab{WorktreeID: "worktree", RelativePath: "README.md", ExternalPath: &path}
	d := &desktop{}
	// Neither operation can reach Worktree state or its Runtime client.
	d.fileMarkdownLink(tab, &fileMarkdownState{}, "./notes.md")
	if image, err := d.fileMarkdownImage(tab, "./logo.png"); err == nil || image != nil {
		t.Fatal("external Markdown used Worktree authority to load a relative image")
	}
}

func TestTerminalLinkMenuOffersActionsForItsTarget(t *testing.T) {
	d := &desktop{}
	for _, tc := range []struct {
		target c.TerminalLink
		want   []string
	}{
		{c.TerminalLink{Kind: "file"}, []string{"openLink", "openSystem"}},
		{c.TerminalLink{Kind: "directory", WorktreeID: "worktree"}, []string{"openLink", "openSystem"}},
		{c.TerminalLink{Kind: "directory"}, []string{"addDirectory", "openSystem"}},
		{c.TerminalLink{Kind: "url"}, []string{"openBrowser", "openSystem"}},
		{c.TerminalLink{Kind: "reveal"}, []string{"openLink"}},
	} {
		var ids []string
		for _, action := range d.terminalLinkActions(tc.target) {
			ids = append(ids, action.ID)
		}
		if !slices.Equal(ids, tc.want) {
			t.Fatalf("%s link menu offered %v, want %v", tc.target.Kind, ids, tc.want)
		}
	}
}

func TestProviderTerminalSidebarAndCloseUseCurrentSessionTitle(t *testing.T) {
	session, err := core.CreateWorktreeSession("other")
	if err != nil {
		t.Fatal(err)
	}
	instance := "pi-instance"
	tab := &c.TerminalTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "tab", Kind: "terminal", Title: "Pi"},
		ActivePaneID:    "pane",
		Panes:           []c.TerminalPaneConfig{{ID: "pane", ProviderInstanceID: &instance}},
	}
	_, cancel := context.WithCancel(t.Context())
	view := &desktopTerminal{worktreeID: "owner", tab: tab, agentKind: "pi", agentTitle: "Resumed conversation", cancel: cancel}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, terminals: map[string]*desktopTerminal{tab.ID: view}}
	if rows := d.sidebarTerminalRows(session.WorktreeID); len(rows) != 0 {
		t.Fatal("terminal appeared under an unrelated Worktree")
	}
	verify := func(want string) {
		t.Helper()
		rows := d.sidebarTerminalRows("owner")
		if len(rows) != 1 || rows[0].Title != want || rows[0].TabID == nil || *rows[0].TabID != tab.ID {
			t.Fatalf("owning Worktree lost the terminal or its title: %v", rows)
		}
		if got := d.terminalCloseProcessName("owner", tab.ID, "node"); got != want {
			t.Fatalf("close confirmation named %q instead of %q", got, want)
		}
	}
	verify("Resumed conversation")
	custom := "User title"
	tab.CustomTitle = &custom
	verify("User title")
	view.agentKind, view.agentTitle = "", ""
	verify("User title")
	view.returnedToShell = true
	if rows := d.sidebarTerminalRows("owner"); len(rows) != 0 {
		t.Fatal("the initial Provider stayed in navigation after returning to the login shell")
	}
	if d.terminals[tab.ID] != view || d.terminalDisplayTitle(tab) != custom {
		t.Fatal("removing the Provider from navigation also removed or renamed the shell tab")
	}
	view.returnedToShell = false
	verify("User title")
	d.releaseTerminalView(tab.ID)
	if rows := d.sidebarTerminalRows("owner"); len(rows) != 0 {
		t.Fatal("a closed terminal remained in navigation")
	}
}

func TestTerminalLanguageChangePreservesCustomAndCommandTitles(t *testing.T) {
	oldLanguage := i18n.Translator{Locale: "zh-CN"}
	newLanguage := i18n.Translator{Locale: "en"}
	savedTitle := oldLanguage.TerminalName()
	d := &desktop{tr: newLanguage}
	tab := &c.TerminalTab{WorktreeTabBase: c.WorktreeTabBase{Title: savedTitle}}
	if got := d.terminalDisplayTitle(tab); got != newLanguage.TerminalName() {
		t.Fatalf("restored terminal title = %q after switching languages", got)
	}
	tab.CustomTitle = &savedTitle
	if got := d.terminalDisplayTitle(tab); got != savedTitle {
		t.Fatalf("user-selected title changed to %q", got)
	}
	tab.CustomTitle = nil
	tab.Panes = []c.TerminalPaneConfig{{ID: c.ScriptRunPaneID}}
	if got := d.terminalDisplayTitle(tab); got != savedTitle {
		t.Fatalf("command output title changed to %q", got)
	}
}

func TestTerminalTabTitleFollowsProgramWithoutOverridingUserTitle(t *testing.T) {
	if os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("set MYGO_GHOSTTY_VT to the bundled library")
	}
	source, mirror := net.Pipe()
	defer func() { _ = mirror.Close() }()
	titles := make(chan string, 2)
	term, err := terminal.New(terminal.Options{Conn: source, OnTitle: func(title string) { titles <- title }})
	if err != nil {
		_ = source.Close()
		t.Fatal(err)
	}
	defer func() { _ = term.Close() }()
	tab := &c.TerminalTab{WorktreeTabBase: c.WorktreeTabBase{ID: "claude", Kind: "terminal", Title: "Claude Code"}}
	view := &desktopTerminal{}
	d := &desktop{terminals: map[string]*desktopTerminal{tab.ID: view}}
	sendTitle := func(sequence, want string) {
		t.Helper()
		if err := mirror.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := mirror.Write([]byte(sequence)); err != nil {
			t.Fatal(err)
		}
		select {
		case title := <-titles:
			view.updateTitle(title)
		case <-time.After(time.Second):
			t.Fatal("terminal did not forward the program's title")
		}
		if got := d.terminalDisplayTitle(tab); got != want {
			t.Fatalf("terminal title = %q, want %q", got, want)
		}
	}
	sendTitle("\x1b]2;⠋ Reviewing changes\x07", "Reviewing changes")
	sendTitle("\x1b]2;Ready to review\x07", "Ready to review")
	view.agentKind = "claude"
	sendTitle("\x1b]2;✳ Hearth Design\x07", "Hearth Design")
	sendTitle("\x1b]2;Review ✳ details\x07", "Review ✳ details")
	view.agentTitle = "Generated conversation title"
	sendTitle("\x1b]2;Another terminal title\x07", view.agentTitle)
	view.agentKind = "opencode"
	sendTitle("\x1b]2;OC | Generated conversation…\x07", view.agentTitle)
	sendTitle("\x1b]2;OC | Different resumed conversation\x07", "Different resumed conversation")
	view.agentKind, view.agentTitle = "pi", ""
	sendTitle("\x1b]2;π - hearth\x07", "Pi - hearth")
	view.agentTitle = "What is π?"
	sendTitle("\x1b]2;π - What is π? - hearth\x07", view.agentTitle)
	customTitle := "My terminal"
	tab.CustomTitle = &customTitle
	sendTitle("\x1b]2;Running tests\x07", customTitle)
}

// Launching a Provider from the main menu must select its terminal without
// replacing the resource the user has open in the sidebar.
func TestTerminalCreationPreservesSidebarSelectionForProviders(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data: &app.ActivatedProjects{
			Session:  session,
			Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: session.WorktreeID, Availability: "available"}}}},
		},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
	}
	d.createTerminal()
	if d.failure != "" || len(d.worktreeWrites) != 1 {
		t.Fatalf("could not create ordinary terminal: %s", d.failure)
	}
	shellSession, err := d.worktreeWrites[0].transform(session)
	if err != nil {
		t.Fatal(err)
	}
	if !shellSession.Sidebar.Visible || len(shellSession.Sidebar.TabIDs) != 1 || mainWorktreeActiveTab(shellSession) != nil {
		t.Fatal("ordinary terminal must open in the sidebar")
	}
	shellID := shellSession.Sidebar.TabIDs[0]
	d.data.Session = shellSession
	d.createProviderTerminal("codex-instance", "Codex")
	if d.failure != "" || len(d.worktreeWrites) != 2 {
		t.Fatalf("could not create Provider terminal: %s", d.failure)
	}
	next, err := d.worktreeWrites[1].transform(shellSession)
	if err != nil {
		t.Fatal(err)
	}
	providerTab, ok := next.Tabs[1].(*c.TerminalTab)
	if !ok || providerTab.Panes[0].ProviderInstanceID == nil || *providerTab.Panes[0].ProviderInstanceID != "codex-instance" {
		t.Fatal("Provider terminal lost its execution owner")
	}
	if selected := mainWorktreeActiveTab(next); selected == nil || *selected != providerTab.ID || !slices.Contains(next.TabGroups[0].TabIDs, providerTab.ID) {
		t.Fatal("Provider terminal must be created and selected in the main group")
	}
	if !next.Sidebar.Visible || !slices.Equal(next.Sidebar.TabIDs, []string{shellID}) || next.Sidebar.ActiveTabID == nil || *next.Sidebar.ActiveTabID != shellID {
		t.Fatal("creating a Provider terminal disrupted the open sidebar resource")
	}
	root := next.FocusedGroupID
	next, err = core.InsertWorktreeTab(next, &c.ChatTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "chat-tab", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: providerTab.CreatedAt},
		WorktreeID:      next.WorktreeID,
		ThreadID:        "chat-thread",
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	next, err = core.MoveWorktreeTab(next, "chat-tab", core.WorktreeTabMoveTarget{
		Kind: "split", GroupID: root, Direction: "right", GroupIDHint: "other-group",
	})
	if err != nil || next.FocusedGroupID != "other-group" {
		t.Fatalf("failed to set up the focused split group: %v", err)
	}
	d.data.Session = next
	d.createProviderTerminalInGroup("codex-instance", "Codex", root)
	if len(d.worktreeWrites) != 3 {
		t.Fatalf("could not create Provider terminal in specified group: %s", d.failure)
	}
	created, err := d.worktreeWrites[2].transform(next)
	if err != nil {
		t.Fatal(err)
	}
	if created.FocusedGroupID != root || !slices.Equal(created.Sidebar.TabIDs, []string{shellID}) ||
		!slices.ContainsFunc(created.TabGroups, func(group c.WorktreeTabGroup) bool {
			return group.ID == "other-group" && slices.Equal(group.TabIDs, []string{"chat-tab"})
		}) {
		t.Fatal("creating in the specified group disrupted the other group or sidebar")
	}
}

func TestQueuedTerminalExternalOpenReusesCommittedPath(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	path := "/tmp/external.txt"
	makeFile := func(id string) *c.FileTab {
		return &c.FileTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "file", Title: "external.txt", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, RelativePath: "external.txt", ExternalPath: &path, ViewMode: "preview",
		}
	}
	first, session, err := openExternalFileTab(session, makeFile("first"))
	if err != nil {
		t.Fatal(err)
	}
	second, next, err := openExternalFileTab(session, makeFile("second"))
	if err != nil || second.ID != first.ID || len(next.Tabs) != 1 {
		t.Fatal("queued duplicate allocated a second external-file tab")
	}
}

func TestSidebarTerminalSelectionSupersedesNavigation(t *testing.T) {
	session, err := core.CreateWorktreeSession("current")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	terminal := &c.TerminalTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "terminal", Kind: "terminal", Title: "Shell", CreatedAt: now},
		ActivePaneID:    "pane",
		Layout:          c.TerminalLayoutNode{Kind: "leaf", PaneID: "pane"},
		Panes:           []c.TerminalPaneConfig{{ID: "pane", Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	session, err = core.InsertWorktreeSidebarTab(session, terminal)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, worktreeInFlight: map[string]bool{session.WorktreeID: true}}
	previous := d.beginWorktreeNavigation()
	d.selectWorktreeTab(session.WorktreeID, terminal.ID)
	if previous() || len(d.worktreeWrites) != 2 || d.worktreeTabSelection[session.WorktreeID] == nil {
		t.Fatal("sidebar Terminal selection did not supersede the older Worktree request")
	}
}

func TestTerminalBulkIncludesTargetStillInCloseInspection(t *testing.T) {
	target := c.TerminalTarget{WorktreeID: "worktree", TabID: "terminal", Title: "Shell"}
	key := worktreeTabTarget{target.WorktreeID, target.TabID}
	d := &desktop{
		worktreeInFlight: map[string]bool{target.WorktreeID: true},
		closingTerminals: map[worktreeTabTarget]bool{key: true},
		terminalClose:    terminalCloseState{queue: []terminalCloseRequest{{worktreeID: target.WorktreeID, tabID: target.TabID}}},
	}
	d.terminateTerminalInventory([]c.TerminalTarget{target})
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != target.WorktreeID ||
		!d.closingTerminals[key] || !d.terminatingTerminals[key] || len(d.terminalClose.queue) != 0 {
		t.Fatal("confirmed bulk termination lost the terminal already undergoing a close check")
	}
}

func TestTerminalBulkReportsUnavailableTargets(t *testing.T) {
	tr := i18n.Translator{Locale: "en"}
	toasts := u.NewToastStore(nil)
	t.Cleanup(toasts.Close)
	d := &desktop{runtimeRecovering: true, toasts: toasts, tr: tr}
	d.terminateTerminalInventory([]c.TerminalTarget{{WorktreeID: "worktree", TabID: "terminal", Title: "Shell"}})
	result := toasts.Snapshot()
	if len(result) != 1 || result[0].Title != tr.ResourcesActionsPartial(0, "Shell") {
		t.Fatal("unavailable terminal was omitted from the termination result")
	}
}
