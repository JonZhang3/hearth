package main

import (
	"context"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/shortcuts"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/egoist/mygo/plugins/terminal"
	n "github.com/egoist/mygo/ui"
)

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

func TestExternalMarkdownCannotUseTheWorkspaceGrant(t *testing.T) {
	path := "/external/README.md"
	tab := &c.FileTab{WorkspaceID: "workspace", RelativePath: "README.md", ExternalPath: &path}
	d := &desktop{}
	// Neither operation can reach Workspace state or its Runtime client.
	d.fileMarkdownLink(tab, &fileMarkdownState{}, "./notes.md")
	if image, err := d.fileMarkdownImage(tab, "./logo.png"); err == nil || image != nil {
		t.Fatal("external Markdown used Workspace authority to load a relative image")
	}
}

func TestTerminalLinkMenuOffersActionsForItsTarget(t *testing.T) {
	d := &desktop{}
	for _, tc := range []struct {
		target c.NativeTerminalLink
		want   []string
	}{
		{c.NativeTerminalLink{Kind: "file"}, []string{"openLink", "openSystem"}},
		{c.NativeTerminalLink{Kind: "directory", WorkspaceID: "workspace"}, []string{"openLink", "openSystem"}},
		{c.NativeTerminalLink{Kind: "directory"}, []string{"addDirectory", "openSystem"}},
		{c.NativeTerminalLink{Kind: "url"}, []string{"openBrowser", "openSystem"}},
		{c.NativeTerminalLink{Kind: "reveal"}, []string{"openLink"}},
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
	session, err := core.CreateWorkspaceSession("other")
	if err != nil {
		t.Fatal(err)
	}
	instance := "pi-instance"
	tab := &c.TerminalTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: "tab", Kind: "terminal", Title: "Pi"},
		ActivePaneID:     "pane",
		Panes:            []c.TerminalPaneConfig{{ID: "pane", ProviderInstanceID: &instance}},
	}
	_, cancel := context.WithCancel(t.Context())
	view := &desktopTerminal{workspaceID: "owner", tab: tab, agentKind: "pi", agentTitle: "Resumed conversation", cancel: cancel}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, terminals: map[string]*desktopTerminal{tab.ID: view}}
	if rows := d.sidebarTerminalRows(session.WorkspaceID); len(rows) != 0 {
		t.Fatal("terminal appeared under an unrelated Workspace")
	}
	verify := func(want string) {
		t.Helper()
		rows := d.sidebarTerminalRows("owner")
		if len(rows) != 1 || rows[0].Title != want || rows[0].TabID == nil || *rows[0].TabID != tab.ID {
			t.Fatalf("owning Workspace lost the terminal or its title: %v", rows)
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
	tab := &c.TerminalTab{WorkspaceTabBase: c.WorkspaceTabBase{ID: "claude", Kind: "terminal", Title: "Claude Code"}}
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
	session, err := core.CreateWorkspaceSession("workspace")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data: &app.ActivatedProjects{
			Session:  session,
			Projects: []c.ProjectWithWorkspaces{{Workspaces: []c.Workspace{{ID: session.WorkspaceID, Availability: "available"}}}},
		},
		workspaceWriting: true,
	}
	d.createTerminal()
	if d.failure != "" || len(d.workspaceWrites) != 1 {
		t.Fatalf("could not create ordinary terminal: %s", d.failure)
	}
	shellSession := d.workspaceWrites[0].snapshot
	if !shellSession.Sidebar.Visible || len(shellSession.Sidebar.TabIDs) != 1 || mainWorkspaceActiveTab(shellSession) != nil {
		t.Fatal("ordinary terminal must open in the sidebar")
	}
	shellID := shellSession.Sidebar.TabIDs[0]
	d.data.Session = shellSession
	d.createProviderTerminal("codex-instance", "Codex")
	if d.failure != "" || len(d.workspaceWrites) != 2 {
		t.Fatalf("could not create Provider terminal: %s", d.failure)
	}
	next := d.workspaceWrites[1].snapshot
	providerTab, ok := next.Tabs[1].(*c.TerminalTab)
	if !ok || providerTab.Panes[0].ProviderInstanceID == nil || *providerTab.Panes[0].ProviderInstanceID != "codex-instance" {
		t.Fatal("Provider terminal lost its execution owner")
	}
	if selected := mainWorkspaceActiveTab(next); selected == nil || *selected != providerTab.ID || !slices.Contains(next.TabGroups[0].TabIDs, providerTab.ID) {
		t.Fatal("Provider terminal must be created and selected in the main group")
	}
	if !next.Sidebar.Visible || !slices.Equal(next.Sidebar.TabIDs, []string{shellID}) || next.Sidebar.ActiveTabID == nil || *next.Sidebar.ActiveTabID != shellID {
		t.Fatal("creating a Provider terminal disrupted the open sidebar resource")
	}
	root := next.FocusedGroupID
	next, err = core.InsertWorkspaceTab(next, &c.ChatTab{
		WorkspaceTabBase: c.WorkspaceTabBase{ID: "chat-tab", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: providerTab.CreatedAt},
		WorkspaceID:      next.WorkspaceID,
		ThreadID:         "chat-thread",
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	next, err = core.MoveWorkspaceTab(next, "chat-tab", core.WorkspaceTabMoveTarget{
		Kind: "split", GroupID: root, Direction: "right", GroupIDHint: "other-group",
	})
	if err != nil || next.FocusedGroupID != "other-group" {
		t.Fatalf("failed to set up the focused split group: %v", err)
	}
	d.data.Session = next
	d.createProviderTerminalInGroup("codex-instance", "Codex", root)
	if len(d.workspaceWrites) != 3 {
		t.Fatalf("could not create Provider terminal in specified group: %s", d.failure)
	}
	created := d.workspaceWrites[2].snapshot
	if created.FocusedGroupID != root || !slices.Equal(created.Sidebar.TabIDs, []string{shellID}) ||
		!slices.ContainsFunc(created.TabGroups, func(group c.WorkspaceTabGroup) bool {
			return group.ID == "other-group" && slices.Equal(group.TabIDs, []string{"chat-tab"})
		}) {
		t.Fatal("creating in the specified group disrupted the other group or sidebar")
	}
}
