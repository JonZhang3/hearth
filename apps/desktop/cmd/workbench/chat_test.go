package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/design"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	rt "github.com/egoist/mygo/ui/richtext"
	"github.com/yuin/goldmark/v2/ast"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestComposerCachedBranchCannotOpenWorktreeCreation(t *testing.T) {
	const branch = "deleted-branch"
	mainBranch := "master"
	worktree := c.Worktree{ID: "main", Path: "/repo", Branch: &mainBranch, IsMainWorktree: true, Availability: "available"}
	project := c.ProjectWithWorktrees{
		Project: c.Project{ID: "project", VCS: "git"}, Worktrees: []c.Worktree{worktree},
	}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	key := composerRepositoryFor(project, worktree)
	rows := []c.SourceControlBranch{{Kind: "local", Name: branch, FullName: "refs/heads/" + branch}}
	d.chat.composerBranches = map[composerRepository]*composerBranchList{key: {rows: rows, loading: true}}
	view := &chatView{}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatWorktreePicker(ctx, view, project, worktree, true, 200)
	}, 640, 420)
	if err := tester.Click(d.tr.ChatChooseWorktree() + " · main / master"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(350 * time.Millisecond)
	tester.Type(branch)

	attempt := func() {
		t.Helper()
		row, ok := tester.Find(branch)
		if !ok {
			t.Fatal("cached option was not available for display")
		}
		tester.ClickAt(row.X+row.W/2, row.Y+row.H/2)
		tester.Key(0, n.KeyEnter)
		if d.worktreeCreate != nil {
			t.Fatal("a cached branch opened an invalid worktree creation dialog")
		}
	}
	attempt()
	d.chat.composerBranches[key] = &composerBranchList{rows: rows, err: errors.New("offline")}
	tester.Frame()
	attempt()
	d.chat.composerBranches[key] = &composerBranchList{}
	tester.Frame()
	if _, ok := tester.Find(branch); ok {
		t.Fatal("the deleted branch remained selectable after a successful refresh")
	}
}

func TestEmptyChatMovePublishesBothSessionsBeforeApplyingNavigation(t *testing.T) {
	for _, superseded := range []bool{false, true} {
		t.Run(fmt.Sprint(superseded), func(t *testing.T) {
			tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "moved"}, ThreadID: "conversation", WorktreeID: "source"}
			source := &c.WorktreeSession{WorktreeID: "source", Tabs: []c.WorktreeTab{tab}}
			target := &c.WorktreeSession{WorktreeID: "target"}
			d := &desktop{data: &app.ActivatedProjects{Session: source}}
			d.sshAuth.controller = app.NewSSHAuthenticationController(t.Context(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
			d.beginWorktreeNavigation()
			d.recordWorktreePublication("target", target)
			move := d.beginWorktreeNavigation()
			if superseded {
				d.beginWorktreeNavigation()
			}
			moved := *tab
			moved.WorktreeID = "target"
			result := &c.ChatEmptyTabMoveResult{
				SourceWorktreeSession: &c.WorktreeSession{WorktreeID: "source"},
				TargetWorktreeSession: &c.WorktreeSession{WorktreeID: "target", Tabs: []c.WorktreeTab{&moved}},
			}
			d.finishChatMoveNavigation(move, target, result, &app.ActivatedProjects{Session: target})
			if worktreeHasTab(d.worktreePublications["source"].session, tab.ID) ||
				!worktreeHasTab(d.worktreePublications["target"].session, tab.ID) {
				t.Fatal("the committed move did not update both Worktrees")
			}
			if superseded {
				if d.data.Session.WorktreeID != "source" || !d.sidebarNavigating || worktreeHasTab(d.data.Session, tab.ID) {
					t.Fatal("the old move changed the newer navigation or left a duplicate")
				}
			} else if d.sidebarNavigating || d.data.Session.WorktreeID != "target" || !worktreeHasTab(d.data.Session, tab.ID) {
				t.Fatal("the moved Chat disappeared from the selected destination")
			}
		})
	}
}

func TestMainTabOrderSurvivesSessionReloadAndNewTab(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id string, sidebar bool) {
		t.Helper()
		file := &c.FileTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "file", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, RelativePath: id + ".txt", ViewMode: "preview",
		}
		if sidebar {
			session, err = core.InsertWorktreeSidebarTab(session, file)
		} else {
			session, err = core.InsertWorktreeTab(session, file, session.FocusedGroupID)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	add("a", false)
	add("b", false)
	add("sidebar", true)
	session, err = core.ReorderWorktreeGroupTabs(session, session.FocusedGroupID, []string{"b", "a"}, "b")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	session, err = c.ParseWorktreeSession(raw)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, tab := range worktreeMainTabs(session) {
			got = append(got, tab.TabIdentity().ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("main tabs = %v, want %v", got, want)
		}
	}
	check("b", "a")
	add("c", false)
	check("b", "a", "c")

	// A restored Chat view can still have its owning Chat after a file.
	session.ViewID = "chat-thread"
	session, err = core.InsertWorktreeTab(session, &c.ChatTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "chat", Kind: "chat", Title: "Conversation", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      session.WorktreeID, ThreadID: session.ViewID,
	}, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	check("chat", "b", "a", "c")
	if next, err := reorderMainWorktreeTabs(session, []string{"a", "b", "c", "chat"}, "chat"); err != nil || next != session {
		t.Fatal("a stale reorder moved the owning Chat", err)
	}
	session, err = reorderMainWorktreeTabs(session, []string{"c", "a", "b", "chat"}, "c")
	if err != nil {
		t.Fatal(err)
	}
	check("chat", "c", "a", "b")
	if got := session.TabGroups[0].TabIDs; !slices.Equal(got, []string{"chat", "c", "a", "b"}) {
		t.Fatal("saved order did not keep the owning Chat first", got)
	}
}

// A departure requested during a restore must not archive the restored Chat
// again or navigate to an earlier destination after the user picked another.
func TestChatNavigationPreservesRestoredSession(t *testing.T) {
	session, err := core.CreateWorktreeSession("source")
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "tab", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, ThreadID: "old", WorktreeID: "source"}
	session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session, Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "source"}}}}}, worktreeInFlight: map[string]bool{"destination": true}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{}, sessionAccess: "archived", sessionAccessPending: true}
	d.chat.views = map[string]*chatView{"old": view}
	d.createChat()
	d.openSidebarChat(c.WorktreeAgentSummary{Kind: "chat", ThreadID: "other", WorktreeID: "destination"})
	if view.afterSessionAccess == nil || len(d.worktreeWrites) != 0 {
		t.Fatal("navigation did not wait for the pending restore")
	}
	view.sessionAccess, view.sessionAccessPending = "available", false
	view.resumeSessionNavigation()
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != "destination" || d.sidebarChatActions.changing["chat:old"] {
		t.Fatal("the restored Chat was archived or the latest destination was lost")
	}
	// While the terminal check or archive is outstanding, later clicks must
	// replace the destination without starting a second archive.
	view.sessionAccess = "archived"
	d.worktreeWrites = nil
	view.afterArchive = func() { t.Error("opened the first destination") }
	d.createChat()
	d.newWorktreeNavigationIntent()
	d.openSidebarChat(c.WorktreeAgentSummary{Kind: "chat", ThreadID: "last", WorktreeID: "destination"})
	if len(d.worktreeWrites) != 0 {
		t.Fatal("navigation ran before the archive completed")
	}
	view.finishArchiveNavigation(nil)
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != "destination" || view.afterArchive != nil {
		t.Fatal("archive completion lost the last navigation")
	}

}

func TestNotificationClickQueuesBehindChatRename(t *testing.T) {
	d := &desktop{worktreeInFlight: map[string]bool{"owner": true}}
	d.sidebarChatActions.changing = map[string]bool{"chat:thread": true}
	d.openNotificationChat(chatNotificationTarget{worktreeID: "owner", threadID: "thread"})
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != "owner" || !d.sidebarNavigating {
		t.Fatal("notification click was lost while renaming the Chat")
	}
}

// A delayed refresh cannot erase a committed final reply or report the completed
// Turn as running; editing the next draft must not change its ownership either.
func TestChatCompletionSurvivesInflightRefresh(t *testing.T) {
	d := &desktop{}
	thread := c.ChatThread{ID: "thread", Status: "running", DraftRevision: 1}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 10}, draft: app.NewChatDraftOwner(nil, thread), loading: true}
	view.draft.Set("next unsent draft", nil)
	completed := thread
	completed.Status = "idle"
	final := c.ChatMessage{ID: "final", ThreadID: thread.ID, Role: "assistant", Content: "completed reply"}
	if !d.acceptChatUpdate(view, &c.ChatUpdatedEvent{Thread: completed, Sequence: 12, Messages: []c.ChatMessage{final}}) {
		t.Fatal("committed completion was discarded during refresh")
	}
	if d.acceptChatUpdate(view, &c.ChatUpdatedEvent{Thread: thread, Sequence: 12}) {
		t.Fatal("a replay replaced the committed reply")
	}
	other := thread
	other.ID = "other"
	d.acceptChat(view, &c.ChatThreadSnapshot{Thread: other, SnapshotSequence: 30})
	if view.snapshot.Thread.ID != thread.ID {
		t.Fatal("another chat's snapshot took ownership during recovery")
	}
	if !view.loading {
		t.Fatal("event stole the in-flight refresh ownership")
	}
	d.acceptChat(view, &c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 11})
	if view.snapshot.Thread.Status != "idle" || len(view.snapshot.Messages) != 1 || view.snapshot.Messages[0].ID != final.ID {
		t.Fatal("late refresh replaced committed completion")
	}
	if view.input != "next unsent draft" || !view.draft.Snapshot().Dirty {
		t.Fatal("completion overwrote the next unsent draft")
	}
}

func TestChatStreamGapKeepsLastCompleteSnapshotUntilRecovery(t *testing.T) {
	thread := c.ChatThread{ID: "thread", WorktreeID: "work", Status: "running", DraftRevision: 1}
	reply := c.ChatMessage{ID: "reply", ThreadID: thread.ID, Role: "assistant", Content: "first"}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 10, Messages: []c.ChatMessage{reply}},
		draft: app.NewChatDraftOwner(nil, thread), loading: true}
	view.draft.Set("unsent draft", nil)
	d := &desktop{}
	d.chat.views = map[string]*chatView{thread.ID: view}

	base := int64(11)
	reply.Content = "first second third"
	update := &c.ChatUpdatedEvent{BaseSequence: &base, ThreadID: thread.ID, WorktreeID: thread.WorktreeID, Thread: thread,
		Sequence: 12, Messages: []c.ChatMessage{reply}}
	d.applyChatWindowEvent(c.RuntimeEvent{ChatUpdated: update})
	if view.wantedSequence != 12 || view.snapshot.SnapshotSequence != 10 || view.snapshot.Messages[0].Content != "first" {
		t.Fatal("a delta with a missing predecessor replaced the known transcript")
	}
	d.resyncChat(thread.ID, view)
	if !view.resyncAfterLoad {
		t.Fatal("transport recovery was lost behind an in-flight snapshot")
	}
	d.acceptChat(view, &c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 12, Messages: []c.ChatMessage{reply}})
	base = 12
	update.Sequence = 13
	update.Messages = []c.ChatMessage{reply}
	update.Messages[0].Content += " fourth"
	d.applyChatWindowEvent(c.RuntimeEvent{ChatUpdated: update})
	if view.snapshot.SnapshotSequence != 13 || view.snapshot.Messages[0].Content != "first second third fourth" || view.input != "unsent draft" {
		t.Fatal("recovery did not resume streaming or lost the unsent draft")
	}
}

func TestSSHChatResyncOnlyReloadsViewsOnTheAffectedHost(t *testing.T) {
	first, second, bindingA, bindingB := "host-a", "host-b", "a", "b"
	d := &desktop{data: &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{
		HostBindings: &[]c.ProjectHostBinding{
			{ID: bindingA, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &first}},
			{ID: bindingB, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &second}},
		},
		Worktrees: []c.Worktree{{ID: "work-a", BindingID: &bindingA}, {ID: "work-b", BindingID: &bindingB}, {ID: "local"}},
	}}}}
	forA := &chatView{worktreeID: "work-a", loading: true}
	forB := &chatView{worktreeID: "work-b", loading: true}
	local := &chatView{worktreeID: "local", loading: true}
	d.chat.views = map[string]*chatView{"chat-a": forA, "chat-b": forB, "local-chat": local}
	d.applyChatWindowEvent(c.RuntimeEvent{Type: "chat.resync", ChatResyncHost: first})
	if !forA.resyncAfterLoad || forB.resyncAfterLoad || local.resyncAfterLoad {
		t.Fatal("an SSH replay gap did not isolate snapshot recovery to its own host")
	}
}

func TestBackgroundChatReceivesStreamingUpdatesWithoutRefreshingTheSelectedTab(t *testing.T) {
	activeTab := "file"
	chat := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "chat-tab"}, ThreadID: "chat", WorktreeID: "worktree"}
	d := &desktop{data: &app.ActivatedProjects{Session: &c.WorktreeSession{
		WorktreeID: "worktree", ActiveTabID: &activeTab, Tabs: []c.WorktreeTab{chat},
		TabGroups: []c.WorktreeTabGroup{{TabIDs: []string{chat.ID, activeTab}}},
	}}}
	thread := c.ChatThread{ID: chat.ThreadID, WorktreeID: chat.WorktreeID, Title: "Chat", Status: "running"}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, SnapshotSequence: 1}}
	d.chat.views = map[string]*chatView{thread.ID: view}
	update := func(sequence int64, content string) bool {
		return d.applyChatWindowEvent(c.RuntimeEvent{ChatUpdated: &c.ChatUpdatedEvent{
			Thread: thread, ThreadID: thread.ID, Sequence: sequence,
			Messages: []c.ChatMessage{{ID: "reply", Role: "assistant", Content: content}},
		}})
	}
	if update(2, "first") || view.snapshot.SnapshotSequence != 2 || view.snapshot.Messages[0].Content != "first" {
		t.Fatal("background streaming refreshed the unrelated tab or lost the latest reply")
	}
	activeTab = chat.ID
	if update(3, "first") || view.snapshot.SnapshotSequence != 3 {
		t.Fatal("a sequence-only update refreshed the visible Chat or lost its committed sequence")
	}
	if !update(4, "first and second") {
		t.Fatal("the selected Chat did not request a frame for changed reply text")
	}
}

func TestChatTimelineReusesUnaffectedTurnsAndPreservesProjection(t *testing.T) {
	active := "live"
	view := &chatView{snapshot: &c.ChatThreadSnapshot{
		Thread: c.ChatThread{ID: "chat", Status: "running", ActiveTurnID: &active,
			LatestTurn: &c.ChatLatestTurn{TurnID: active, State: "running", RequestedAt: "2026-12-01T00:00:00Z"}},
		Messages: []c.ChatMessage{
			{ID: "old-q", TurnID: "old", Role: "user", Ordinal: 1, Content: "Old prompt"},
			{ID: "old-a", TurnID: "old", Role: "assistant", Ordinal: 3, Status: "done", Content: "Old answer"},
			{ID: "new-q", TurnID: active, Role: "user", Ordinal: 4, Content: "New prompt"},
			{ID: "new-a", TurnID: active, Role: "assistant", Ordinal: 6, Status: "streaming", Content: "New answer"},
		},
		Activities: []c.ChatActivity{
			{ID: "old-tool", TurnID: "old", Kind: "tool", Status: "done", Ordinal: 2},
			{ID: "model", Kind: "status", EventType: c.ChatModelChanged, Status: "done", Ordinal: 4},
			{ID: "new-tool", TurnID: active, Kind: "tool", Status: "running", Ordinal: 5},
		},
	}}
	assertCanonical := func() *chatTimelineProjection {
		t.Helper()
		got := view.timelineProjection()
		entries := chatTimelineEntries(view.snapshot)
		if rows := projectChatTurnRows(view.snapshot, entries, false); !reflect.DeepEqual(got.rows, rows) {
			t.Fatal("projecting a Turn independently changed the displayed rows")
		}
		if footers := chatResponseFooters(view.snapshot, entries); !reflect.DeepEqual(got.footers, footers) {
			t.Fatal("projecting a Turn independently changed response footer ownership")
		}
		if markers := view.minimap.minimapMarkers(got, view.snapshot); !slices.Equal(markers, chatMinimapAnchors(got.rows, 0)) {
			t.Fatal("incremental projection changed the question navigation anchors")
		}
		return got
	}
	initial := assertCanonical()
	oldTurn, liveTurn := initial.turns["old"], initial.turns[active]
	if oldTurn == nil || liveTurn == nil || len(oldTurn.rows) == 0 || len(liveTurn.rows) == 0 {
		t.Fatal("the fixture did not exercise independent Turn projection")
	}
	grown := *view.snapshot
	grown.Messages = slices.Clone(grown.Messages)
	grown.Messages[3].Content += " grows"
	view.snapshot = &grown
	next := assertCanonical()
	reusedOld, updatedLive := next.turns["old"], next.turns[active]
	if reusedOld != oldTurn || updatedLive == nil || updatedLive == liveTurn {
		t.Fatal("streaming failed to reuse the historical Turn or reproject the active Turn")
	}
	changedHistory := grown
	changedHistory.Activities = slices.Clone(grown.Activities)
	changedHistory.Activities[0].Detail = "The historical tool result changed."
	view.snapshot = &changedHistory
	next = assertCanonical()
	newOld, reusedLive := next.turns["old"], next.turns[active]
	if newOld == nil || newOld == reusedOld || reusedLive != updatedLive {
		t.Fatal("a historical tool update affected the wrong Turn")
	}
	interleaved := changedHistory
	interleaved.Activities = slices.Clone(interleaved.Activities)
	interleaved.Activities = append(interleaved.Activities, c.ChatActivity{
		ID: "late-old-tool", TurnID: "old", Kind: "tool", Status: "done", Ordinal: 7,
	})
	view.snapshot = &interleaved
	assertCanonical()
}

func TestChatTimelineUsesLatestReplyAfterMetadataRefresh(t *testing.T) {
	thread := c.ChatThread{ID: "chat", Status: "running"}
	d := &desktop{}
	view := &chatView{}
	set := func(sequence int64, content string) {
		d.acceptChat(view, &c.ChatThreadSnapshot{
			Thread: thread, SnapshotSequence: sequence,
			Messages: []c.ChatMessage{{ID: "reply", Role: "assistant", Content: content}},
		})
	}
	reply := func() string {
		t.Helper()
		for _, row := range view.timelineProjection().rows {
			if row.entry != nil && row.entry.message != nil && row.entry.message.ID == "reply" {
				return row.entry.message.Content
			}
		}
		t.Fatal("the reply is missing from the timeline")
		return ""
	}
	set(1, "first")
	if got := reply(); got != "first" {
		t.Fatalf("unexpected initial reply %q", got)
	}
	thread.Title = "Updated title"
	set(2, "first")
	if view.snapshot.Thread.Title != thread.Title || reply() != "first" {
		t.Fatal("a title update lost the title or the displayed reply")
	}
	set(3, "first and second")
	if got := reply(); got != "first and second" {
		t.Fatalf("streaming left a stale timeline reply %q", got)
	}
}

// A live turn advancing the recent-history window must not remove a message
// the user is reading, and overlapping pages must use the current message.
func TestChatQuestionNavigationUsesStableIDsAcrossTranscriptWindows(t *testing.T) {
	thread := c.ChatThread{ID: "chat"}
	prompt := func(id string, ordinal int) c.ChatMessage {
		return c.ChatMessage{ID: id, ThreadID: thread.ID, Role: "user", Source: "user", Ordinal: ordinal}
	}
	old, middle, latest := prompt("old", 1), prompt("middle", 10), prompt("latest", 20)
	live := &c.ChatThreadSnapshot{Thread: thread, Messages: []c.ChatMessage{latest}}
	view := &chatView{snapshot: live}
	view.minimap.questions.index = &c.ChatQuestionIndex{Items: []c.ChatQuestionIndexItem{
		{MessageID: old.ID, Ordinal: old.Ordinal},
		{MessageID: middle.ID, Ordinal: middle.Ordinal},
	}}
	markers := view.minimap.minimapMarkers(view.timelineProjection(), live)
	if len(markers) != 3 || markers[0].id != old.ID || markers[0].row != -1 ||
		markers[2].id != latest.ID || markers[2].row < 0 || view.minimap.markerSlots[latest.ID] != 2 {
		t.Fatalf("the index lost an unloaded prompt or the newly arrived prompt: %+v", markers)
	}

	view.minimap.window = &chatHistoryWindow{snapshot: &c.ChatThreadSnapshot{Thread: thread, Messages: []c.ChatMessage{old, middle}}}
	if !view.positionChatQuestion(old.ID) || view.positionChatQuestion(latest.ID) {
		t.Fatal("a jump resolved against the wrong transcript window")
	}
	markers = view.minimap.minimapMarkers(view.timelineProjection(), live)
	if len(markers) != 3 || markers[0].id != old.ID || markers[0].row < 0 || markers[2].row != -1 || view.minimap.markerSlots[old.ID] != 0 {
		t.Fatalf("the same prompt did not resolve after its transcript arrived: %+v", markers)
	}
	if view.snapshot != live || len(view.history.transcript(view.snapshot).Messages) != 1 {
		t.Fatal("browsing an old prompt replaced the live transcript or Composer history")
	}
	view.leaveChatHistory()
	if !view.positionChatQuestion(latest.ID) {
		t.Fatal("the reader could not return to the live transcript")
	}
}

func TestChatHistoryOnlyProjectsStatusForTurnsInTheWindow(t *testing.T) {
	now := "2026-12-01T00:00:00Z"
	currentTurn := "current"
	thread := c.ChatThread{ID: "chat", Status: "running", ActiveTurnID: &currentTurn,
		LatestTurn: &c.ChatLatestTurn{TurnID: currentTurn, State: "running", RequestedAt: now}}
	old := c.ChatMessage{ID: "old", Role: "user", TurnID: "old-turn", Ordinal: 1}
	prompt := c.ChatMessage{ID: "prompt", Role: "user", TurnID: currentTurn, Ordinal: 2}
	live := &c.ChatThreadSnapshot{Thread: thread, Messages: []c.ChatMessage{prompt}, SnapshotSequence: 1}
	window := &chatHistoryWindow{snapshot: &c.ChatThreadSnapshot{Thread: thread, Messages: []c.ChatMessage{old}}, nextMessage: prompt.ID}
	view := &chatView{snapshot: live}
	view.minimap.window = window
	shows := func(kind string) bool {
		return slices.ContainsFunc(view.timelineProjection().rows, func(row chatTurnRow) bool { return row.kind == kind })
	}
	if shows("working") || shows("thinking") {
		t.Fatal("the old page reports a running turn outside its transcript")
	}
	window.history.messages = []c.ChatMessage{prompt}
	window.history.page = &c.ChatPage{}
	window.nextMessage = ""
	if !shows("working") || !shows("thinking") {
		t.Fatal("a running turn is missing its state after entering the current page")
	}
	settled := *live
	settled.SnapshotSequence++
	settled.Thread.Status, settled.Thread.ActiveTurnID = "idle", nil
	settled.Thread.LatestTurn = &c.ChatLatestTurn{TurnID: currentTurn, State: "completed", RequestedAt: now, CompletedAt: &now}
	answer := c.ChatMessage{ID: "answer", Role: "assistant", TurnID: currentTurn, Ordinal: 3, Status: "done", Content: "The completed answer"}
	settled.Messages = append(slices.Clone(settled.Messages), answer)
	view.snapshot = &settled
	if shows("working") || shows("thinking") ||
		!slices.ContainsFunc(view.timelineProjection().rows, func(row chatTurnRow) bool { return row.id == "message:answer" }) {
		t.Fatal("the historical page did not replace the live state with the completed answer")
	}
	next := settled
	next.SnapshotSequence++
	next.Thread.Status, next.Thread.ActiveTurnID = "running", new("next")
	next.Thread.LatestTurn = &c.ChatLatestTurn{TurnID: "next", State: "running", RequestedAt: now}
	next.Messages = append(slices.Clone(settled.Messages), c.ChatMessage{ID: "next-prompt", Role: "user", TurnID: "next", Ordinal: 4})
	view.snapshot = &next
	if shows("working") || shows("thinking") ||
		slices.ContainsFunc(view.timelineProjection().rows, func(row chatTurnRow) bool { return row.id == "message:next-prompt" }) {
		t.Fatal("a new turn spilled into the historical page")
	}
}

// A folder disclosure must act on the chosen directory even when a click
// removes the remaining rows from the file projection during the same build.
func TestTurnChangesFolderClickKeepsItsTarget(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	view := &chatView{}
	state := &chatTurnChangesState{folders: map[string]bool{}}
	for i := 0; i < 20; i++ {
		state.files = append(state.files, &c.SourceControlChange{Path: fmt.Sprintf("src/file%d.go", i)})
	}
	state.project()
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.renderChatTurnChanges(ctx, state, view, func(string, bool) { t.Fatal("folder click opened a diff") })
	}, 480, 400)
	if err := tester.Click("src"); err != nil {
		t.Fatal(err)
	}
	if !state.folders["src"] || len(state.rows) != 1 {
		t.Fatal("the selected directory did not collapse")
	}
}

func TestPressingChatTimelineCancelsPendingHistoryJump(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snapshot := &c.ChatThreadSnapshot{
		Thread:   c.ChatThread{ID: "chat"},
		Messages: []c.ChatMessage{{ID: "visible", Role: "user", Content: "Reading this message"}},
	}
	view := &chatView{snapshot: snapshot, minimap: chatMinimapState{loadingID: "old-prompt", jumpRequest: 7, cancelJump: cancel}}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	tester := n.NewTester(func(ui *n.Context) {
		d.theme.Apply(ui)
		d.chatTimeline(ui, view, 0, 0, 20)
	}, 620, 320)
	message, ok := tester.Find("Reading this message")
	if !ok {
		t.Fatal("the current message is unavailable")
	}
	tester.Press(message.X+message.W/2, message.Y+message.H/2)
	if ctx.Err() != context.Canceled || view.minimap.loadingID != "" || view.minimap.jumpRequest == 7 {
		t.Fatal("a pending history response can still move the timeline after the user presses it")
	}
}

func TestChatTimelineCopiesAcrossTurnsAfterScrolling(t *testing.T) {
	messages := make([]c.ChatMessage, 24)
	for i := range messages {
		id := fmt.Sprintf("message-%02d", i)
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		messages[i] = c.ChatMessage{
			ID: id, TurnID: fmt.Sprint(i / 2), Role: role, Ordinal: i + 1,
			Status: "done", Content: fmt.Sprintf("Transcript message %02d", i),
		}
	}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{
		Thread: c.ChatThread{ID: "chat"}, Messages: messages, Execution: c.ChatExecutionHostHistory,
	}}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 0, 20)
	}, 620, 360)
	view.timeline.ScrollTo(0, n.Start)
	tester.Frame()
	from, ok := tester.Find(messages[1].Content)
	to, found := tester.Find(messages[2].Content)
	if !ok || !found {
		t.Fatal("the adjacent messages from different turns are unavailable")
	}
	tester.Press(from.X+40, from.Y+from.H/2)
	tester.Move(to.X+to.W/2, to.Y+to.H/2)
	tester.Release(to.X+to.W/2, to.Y+to.H/2)
	tester.Command("copy")
	selected := tester.Clipboard()
	if !strings.Contains(selected, "01\n\nTranscript") {
		t.Fatalf("cross-turn drag copied %q", selected)
	}
	tester.Scroll(300, 180, 0, 2000)
	if first, _ := view.timeline.Visible(); first < 8 {
		t.Fatalf("scroll did not move both endpoints out of the viewport: first row %d", first)
	}
	tester.SetClipboard("")
	tester.Key(n.Cmd, n.KeyC)
	if got := tester.Clipboard(); got != selected {
		t.Fatalf("scrolling invalidated the selection: copied %q, want %q", got, selected)
	}
	tester.Key(n.Cmd, n.KeyA)
	tester.Command("copy")
	want := make([]string, len(messages))
	for i, message := range messages {
		want[i] = message.Content
	}
	if got := tester.Clipboard(); got != strings.Join(want, "\n\n") {
		t.Fatalf("select all after scrolling copied %q", got)
	}
}

func TestChatHistoryPreservesReadingAcrossRollingSnapshots(t *testing.T) {
	cursor := "10"
	history := chatHistoryState{}
	previous := &c.ChatThreadSnapshot{
		Page: &c.ChatPage{HasMore: true, BeforeCursor: &cursor},
		Messages: []c.ChatMessage{
			{ID: "reading", Ordinal: 10, Content: "earlier answer"},
			{ID: "live", Ordinal: 11, Content: "partial"},
		},
		Activities: []c.ChatActivity{{ID: "earlier-tool", Ordinal: 10}},
	}
	next := &c.ChatThreadSnapshot{
		Messages: []c.ChatMessage{
			{ID: "live", Ordinal: 11, Content: "completed"},
			{ID: "new", Ordinal: 12, Content: "new turn"},
		},
	}
	history.retainRolledRows(previous, next)
	history.messages = append(history.messages, previous.Messages[1])
	transcript := history.transcript(next)
	before, _ := history.nextPage(next)
	if len(transcript.Messages) != 3 || len(transcript.Activities) != 1 || before == nil || *before != cursor {
		t.Fatalf("rolling refresh lost or duplicated loaded history: %+v", transcript)
	}
	for _, message := range transcript.Messages {
		if message.ID == "live" && message.Content != "completed" {
			t.Fatal("an older page overwrote the committed message")
		}
	}
	// A version switch while a previous page is in flight must retire its
	// generation along with the cached transcript and continuation.
	generation := history.generation
	history.loading = true
	version := *next
	version.Thread.Branch = []byte(`{"rootThreadId":"original","active":true}`)
	history.retainRolledRows(next, &version)
	if history.generation == generation || history.loading || history.transcript(&version) != &version || history.page != nil {
		t.Fatal("a page from the previous version could leak into the selected version")
	}
}

// A sent message shows as soon as the Runtime persists it, before the Provider
// starts the turn. If the Provider never starts it, the message goes back to the
// Composer and the timeline keeps neither the message nor an error row; only a
// failure that is still deciding stays hidden, so it never flashes in.
func TestSentMessageShowsBeforeTurnStartsAndLeavesNoTraceWhenRestored(t *testing.T) {
	before := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "idle"}}
	visible := func(view *chatView, id string) (message, failure bool) {
		for _, row := range view.timelineProjection().rows {
			for _, member := range append([]chatTurnRow{row}, row.members...) {
				if entry := member.entry; entry != nil && entry.message != nil && entry.message.ID == id {
					message = true
				} else if entry != nil && entry.activity != nil && entry.activity.EventType == "turn.failed" {
					failure = true
				}
			}
		}
		return
	}
	sent := c.ChatMessage{ID: "sent", LogicalTurnID: "turn", Role: "user", Source: "user", Status: "pending", Content: "question", Ordinal: 1}
	persisted := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "running"}, Messages: []c.ChatMessage{sent}}
	view := &chatView{snapshot: persisted, beforeSend: before, pendingSendID: sent.ID}
	view.settleSendTimeline(persisted)
	if shown, _ := visible(view, sent.ID); !shown || view.scroll.reveal != sent.ID {
		t.Fatal("a persisted message waited for the Provider before appearing")
	}

	failedMessage := sent
	failedMessage.Status = "failed"
	failure := c.ChatActivity{ID: "failure", LogicalTurnID: "turn", Kind: "error", EventType: "turn.failed", Status: "failed", Ordinal: 2}
	submission := c.ChatComposerSubmission{MessageID: sent.ID, Status: "failed", Recovery: "pending"}
	deciding := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "failed", ComposerSubmissions: []c.ChatComposerSubmission{submission}}, Messages: []c.ChatMessage{failedMessage}, Activities: []c.ChatActivity{failure}}
	fresh := &chatView{snapshot: deciding, beforeSend: before, pendingSendID: sent.ID}
	fresh.settleSendTimeline(deciding)
	if shown, failed := visible(fresh, sent.ID); shown || failed {
		t.Fatal("a send that failed before appearing flashed into the timeline while it returns to the Composer")
	}

	submission.Recovery = "restored"
	restored := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "failed", ComposerSubmissions: []c.ChatComposerSubmission{submission}, FailedComposerMessageIDs: []string{sent.ID}}, Messages: []c.ChatMessage{failedMessage}, Activities: []c.ChatActivity{failure}}
	view.snapshot = restored
	view.settleSendTimeline(restored)
	if shown, failed := visible(view, sent.ID); shown || failed {
		t.Fatal("a message returned to the Composer left a row or an error in the timeline")
	}
}

// A provider-confirmed send appears exactly once, and changing versions must drop
// earlier-page replies and their copy actions together.
func TestTimelineKeepsPendingMessageAndHistoryOwnership(t *testing.T) {
	answer := c.ChatMessage{ID: "answer", TurnID: "first", Role: "assistant", Status: "done", Content: "first answer"}
	current := &c.ChatThreadSnapshot{Messages: []c.ChatMessage{answer}}
	view := &chatView{snapshot: current}
	messageCount := func(id string) int {
		count := 0
		for _, row := range view.timelineProjection().rows {
			if row.entry != nil && row.entry.message != nil && row.entry.message.ID == id {
				count++
			}
		}
		return count
	}
	if messageCount("answer") != 1 {
		t.Fatal("missing initial reply")
	}
	pending := c.ChatMessage{ID: "pending", TurnID: "second", Role: "user", Status: "pending", Content: "question", Ordinal: 2}
	view.beforeSend, view.pendingSendID = current, pending.ID
	if messageCount(pending.ID) != 0 {
		t.Fatal("unconfirmed submission displaced history")
	}
	committed := *current
	committed.Messages = []c.ChatMessage{answer, pending}
	view.snapshot = &committed
	view.settleSendTimeline(&committed)
	if messageCount(pending.ID) != 1 {
		t.Fatal("commit duplicated the optimistic send")
	}
	earlier := c.ChatMessage{ID: "earlier", TurnID: "previous", Role: "assistant", Status: "done", Content: "older answer", Ordinal: -1}
	view.history.messages = []c.ChatMessage{earlier}
	view.history.page = &c.ChatPage{}
	if messageCount(earlier.ID) != 1 || view.timelineProjection().footers[earlier.ID].message == nil {
		t.Fatal("loaded page lost its reply or copy action")
	}
	other := &c.ChatThreadSnapshot{Thread: c.ChatThread{Branch: []byte(`{"active":true}`)}}
	view.history.retainRolledRows(view.snapshot, other)
	view.snapshot = other
	if len(view.timelineProjection().footers) != 0 || messageCount(earlier.ID) != 0 || messageCount(pending.ID) != 0 {
		t.Fatal("another version retained the previous transcript or copy target")
	}
}

func TestSentAnnotationReadsOwnSnapshotAfterLeavingTimeline(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	view := &chatView{}
	doc := json.RawMessage(`{"contexts":[
		{"id":"a","kind":"browser","browserAnnotation":{"comment":"First comment","targetLabel":"button Save","baseText":"Saved selector #save"}},
		{"id":"b","kind":"browser","browserAnnotation":{"version":2,"comment":"Second comment","targetLabel":"input Search","selection":[{"kind":"element","tag":"input","selector":"#search"}]}}
	]}`)
	msg := c.ChatMessage{ID: "m1", ThreadID: "thread", Role: "user", Document: doc}
	show := true
	w := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		if show {
			n.Column(ctx).FillWidth().Children(func() { d.chatUserAttachments(ctx, view, msg, nil) })
		}
	}, 320, 420)
	label := d.tr.ChatComposerWebAnnotations(2)
	if _, visible := w.Find("Second comment"); visible {
		t.Fatal("collapsed group revealed a comment")
	}
	if err := w.Click(label); err != nil {
		t.Fatal(err)
	}
	if err := w.Click("Second comment"); err != nil {
		t.Fatal(err)
	}
	show = false
	w.Frame()
	show = true
	w.Frame()
	if _, visible := w.Find("#search"); !visible {
		t.Fatal("returning to the message lost its open snapshot")
	}
	msg.ID = "m2"
	w.Frame()
	if _, visible := w.Find("Second comment"); visible {
		t.Fatal("another message inherited the open group")
	}
}

// Clearing web annotations must preserve the rest of a mixed composer draft.
func TestComposerClearWebAnnotationsPreservesOtherAttachments(t *testing.T) {
	thread := c.ChatThread{ID: "thread", Draft: "keep my text", DraftDocument: json.RawMessage(`{"contexts":[{"id":"a","browserAnnotation":{"comment":"first","imageId":"marked"}},{"id":"b","browserAnnotation":{"comment":"second","imageId":"marked"}},{"id":"file-context","kind":"file"}],"images":[{"id":"marked"},{"id":"ordinary"}],"custom":"keep"}`)}
	view := &chatView{draft: app.NewChatDraftOwner(nil, thread), input: thread.Draft, saving: true}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "zh-CN"}}
	w := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		n.Column(ctx).Fill().Justify(n.End).Children(func() {
			d.renderChatAttachments(ctx, view, thread.ID, view.presentedDraft().strip, true, true)
		})
	}, 640, 400)
	trigger, ok := w.Find(d.tr.ChatComposerWebAnnotations(2))
	if !ok {
		t.Fatal("annotation group unavailable")
	}
	w.Move(trigger.X+trigger.W/2, trigger.Y+trigger.H/2)
	w.Advance(400 * time.Millisecond)
	if _, ok := w.Find("second"); !ok {
		t.Fatal("hover did not expose draft annotations")
	}
	if err := w.Click(d.tr.ChatComposerRemoveAllAnnotations()); err != nil {
		t.Fatal(err)
	}
	if view.saveTimer != nil {
		view.saveTimer.Stop()
	}
	saved := view.draft.Snapshot()
	doc := core.ReadChatDocument(saved.Text, saved.Document)
	var images []c.ChatAttachment
	_ = json.Unmarshal(doc.Fields["images"], &images)
	if saved.Text != thread.Draft || len(doc.Contexts) != 1 || doc.Contexts[0].ID != "file-context" || len(images) != 1 || images[0].ID != "ordinary" || string(doc.Fields["custom"]) != `"keep"` {
		t.Fatalf("unexpected draft after clearing annotations: %s", saved.Document)
	}
}

// Editing a sent message must isolate annotation changes from the original message and active composer.
func TestMessageEditWebAnnotationActionsStayInEditDraft(t *testing.T) {
	thread := c.ChatThread{ID: "thread", Draft: "composer text", DraftDocument: json.RawMessage(`{"contexts":[{"id":"a","browserAnnotation":{"comment":"composer comment"}}]}`)}
	message := c.ChatMessage{ID: "sent", Content: "sent text", Document: json.RawMessage(`{"contexts":[{"id":"a","kind":"browser","browserAnnotation":{"targetLabel":"button","comment":"original comment","imageId":"marked"}},{"id":"b","kind":"browser","browserAnnotation":{"comment":"second comment","imageId":"marked"}}],"images":[{"id":"marked"},{"id":"ordinary"}]}`)}
	view := &chatView{draft: app.NewChatDraftOwner(nil, thread), snapshot: &c.ChatThreadSnapshot{Thread: thread}}
	view.messageEdit = messageEditState{saving: true, draft: c.ChatMessageEditDraft{MessageID: message.ID, Content: message.Content, Document: message.Document}}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	w := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		n.Column(ctx).Fill().Justify(n.End).Children(func() { d.chatUserMessageEditor(ctx, view) })
	}, 640, 480)

	if err := w.Click(d.tr.ChatComposerWebAnnotations(2)); err != nil {
		t.Fatal(err)
	}
	w.Advance(300 * time.Millisecond)
	if err := w.Click(d.tr.ChatComposerEditAnnotation()); err != nil {
		t.Fatal(err)
	}
	w.Advance(300 * time.Millisecond)
	w.Type(" updated")
	if err := w.Click(d.tr.ChatComposerSaveAnnotationEdit()); err != nil {
		t.Fatal(err)
	}
	edited := core.ReadChatDocument("", view.messageEdit.draft.Document)
	if comment := edited.Contexts[0].BrowserAnnotation.Comment; comment != "original comment updated" {
		t.Fatalf("unexpected edited comment: %q", comment)
	}

	w.Advance(400 * time.Millisecond)
	if err := w.Click(d.tr.ChatComposerWebAnnotations(2)); err != nil {
		t.Fatal(err)
	}
	w.Advance(300 * time.Millisecond)
	if err := w.Click(d.tr.ChatComposerRemoveAnnotation()); err != nil {
		t.Fatal(err)
	}
	edited = core.ReadChatDocument("", view.messageEdit.draft.Document)
	if len(edited.Contexts) != 1 || edited.Contexts[0].ID != "b" || !strings.Contains(string(edited.Fields["images"]), "marked") {
		t.Fatalf("removing one annotation must retain the shared image: %s", view.messageEdit.draft.Document)
	}
	if err := w.Click(d.tr.ChatComposerRemoveAllAnnotations()); err != nil {
		t.Fatal(err)
	}
	edited = core.ReadChatDocument("", view.messageEdit.draft.Document)
	var images []c.ChatAttachment
	_ = json.Unmarshal(edited.Fields["images"], &images)
	if len(edited.Contexts) != 0 || len(images) != 1 || images[0].ID != "ordinary" || view.messageEdit.draft.Content != message.Content {
		t.Fatalf("clearing annotations changed unrelated edit content: %s", view.messageEdit.draft.Document)
	}
	if string(view.draft.ViewSnapshot().Document) != string(thread.DraftDocument) ||
		core.ReadChatDocument("", message.Document).Contexts[0].BrowserAnnotation.Comment != "original comment" {
		t.Fatal("annotation actions changed the active composer or original message")
	}
}

// Sending while the selected attachments are staging would split one user message in two.
func TestComposerImportRetainsWholeDraft(t *testing.T) {
	provider, model := "fixture", "model"
	thread := c.ChatThread{ID: "thread", WorktreeID: "ws", ProviderInstanceID: &provider, ModelID: &model, Draft: "send these together"}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}, draft: app.NewChatDraftOwner(nil, thread), input: thread.Draft}
	view.composerMenu.importing = true
	d := &desktop{}
	d.sendChat(view)
	if view.sending || d.closeOperations != 0 || view.draft.Snapshot().Text != thread.Draft {
		t.Fatal("sent the text before its attachment was ready")
	}
	if !mergeComposerAttachments(view, []c.ChatAttachment{{ID: "image", Name: "image.png", MimeType: "image/png"}}) {
		t.Fatal("staged attachment could not join its draft")
	}
	view.composerMenu.importing = false
	if composerSubmitBlocked(view) || !hasComposerAttachments(view.draft.Snapshot().Document) {
		t.Fatal("completed import lost the attachment or left the draft blocked")
	}
}

// Recalling a prompt must never substitute another Chat's text or overwrite a
// draft edited while the Runtime was fetching earlier turns.
func TestChatComposerRecallKeepsUserMessageOwnership(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	makeView := func(id string) *chatView {
		thread := c.ChatThread{ID: id, FailedComposerMessageIDs: []string{"restored"}}
		v := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}, draft: app.NewChatDraftOwner(nil, thread), focusComposer: true, saving: true}
		t.Cleanup(func() {
			if v.saveTimer != nil {
				v.saveTimer.Stop()
			}
		})
		return v
	}
	current := makeView("current")
	active := current
	cursor := "earlier"
	current.snapshot.Page = &c.ChatPage{HasMore: true, BeforeCursor: &cursor}
	current.snapshot.Messages = []c.ChatMessage{
		{ID: "duplicate", Role: "user", Source: "user", Ordinal: 2, Content: "hello"},
		{ID: "notification", Role: "user", Source: "agent-notification", Ordinal: 7, Content: "notification"},
		{ID: "assistant", Role: "assistant", Source: "user", Ordinal: 8, Content: "answer"},
		{ID: "restored", Role: "user", Source: "user", Ordinal: 6, Content: "discarded"},
		{ID: "attachment", Role: "user", Source: "user", Ordinal: 5, Content: "", Document: json.RawMessage(`{"files":[{"name":"readme"}]}`)},
		{ID: "latest", Role: "user", Source: "user", Ordinal: 4, Content: "hello\n"},
	}
	w := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatComposer(ctx.Key(active.snapshot.Thread.ID), active, true, false)
	}, 800, 320)
	key := func(k n.Key, want string) {
		t.Helper()
		w.Key(0, k)
		if got := active.draft.ViewSnapshot().Text; got != want {
			t.Fatalf("key %v recalled %q, want %q", k, got, want)
		}
	}
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	if current.history.recall.id != "duplicate" {
		t.Fatal("identical prompts lost their identities")
	}
	current.history.loading = true
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	if !current.history.recall.pending {
		t.Fatal("earlier prompt not requested")
	}
	current.history.loading = false
	current.history.page = &c.ChatPage{}
	current.history.messages = []c.ChatMessage{{ID: "old", Role: "user", Source: "user", Ordinal: 1, Content: "older\nmessage"}}
	w.Frame()
	if current.draft.ViewSnapshot().Text != "older\nmessage" {
		t.Fatal("the original Up key did not complete when its page arrived")
	}
	key(n.KeyUp, "older\nmessage")
	key(n.KeyDown, "hello")
	key(n.KeyDown, "hello")
	key(n.KeyDown, "")

	// Moving forward cancels a pending backward step.
	current.history.page = current.snapshot.Page
	current.history.messages = nil
	current.history.loading = true
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	key(n.KeyDown, "hello")
	if current.history.recall.pending {
		t.Fatal("reversing kept a pending backward step")
	}
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	current.composerRich.editor.doc.InsertText("\nsecond line")
	d.captureRichComposerDraft(current)
	current.history.loading = false
	current.history.page = &c.ChatPage{}
	w.Frame()
	key(n.KeyDown, "hello\nsecond line")
	key(n.KeyUp, "hello\nsecond line")

	// Switching Chats while paging must not complete a recall on return.
	current.composerRich.editor.doc.SetText(rt.NewText(""))
	d.captureRichComposerDraft(current)
	current.history.page = current.snapshot.Page
	current.history.loading = true
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	key(n.KeyUp, "hello")
	active = makeView("other")
	w.Frame()
	key(n.KeyUp, "")
	current.history.messages = []c.ChatMessage{{ID: "old", Role: "user", Source: "user", Ordinal: 1, Content: "wrong delayed text"}}
	current.history.loading = false
	current.history.page = &c.ChatPage{}
	active = current
	w.Frame()
	if current.draft.ViewSnapshot().Text != "hello" {
		t.Fatalf("late page overwrote an inactive draft: %q", current.draft.ViewSnapshot().Text)
	}
	// Returning to the blank draft must not persist Markdown from the recalled paragraph.
	for _, prompt := range []string{"# heading", "- list item", "```go\nexample\n```"} {
		active = makeView(prompt)
		active.snapshot.Messages = []c.ChatMessage{{ID: "formatted", Role: "user", Source: "user", Content: prompt}}
		w.Frame()
		key(n.KeyUp, prompt)
		key(n.KeyDown, "")
		active.composerRich.editor.doc.InsertText("plain")
		d.captureRichComposerDraft(active)
		if got := active.draft.ViewSnapshot().Text; got != "plain" {
			t.Fatalf("typing after recalling %q saved %q", prompt, got)
		}
	}

}

// A request outside the loaded transcript still owns interaction. Resolving it
// must make the old controls inert before the next request can receive input.
func TestChatComposerDoesNotGiveOutgoingRequestInputOwnership(t *testing.T) {
	thread := c.ChatThread{ID: "test-thread", Status: "running", Draft: "保留草稿"}
	approval := c.ChatActivity{ID: "approval", RequestID: "one", Kind: "approval", Status: "pending",
		Interaction: json.RawMessage(`{"options":[{"id":"decline","label":"decline"}]}`)}
	question := c.ChatActivity{ID: "question", RequestID: "two", Kind: "user-input", Status: "pending",
		Interaction: json.RawMessage(`{"questions":[{"id":"input","title":"填写答案","allowCustom":true,"prefill":"nihao"}]}`)}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "zh-CN"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, PendingInteractions: []c.ChatActivity{approval}},
		draft: app.NewChatDraftOwner(nil, thread), input: thread.Draft, saving: true}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatComposerSurface(ctx, view, true)
	}, 800, 500)
	if !tester.Focused(d.tr.ChatResponseDecline()) {
		t.Fatal("pending approval outside the transcript did not take focus")
	}
	// A standalone Pi action can ask for input after the turn has finished.
	view.snapshot.Thread.Status = "idle"
	view.snapshot.PendingInteractions = []c.ChatActivity{question}
	tester.Frame()
	tester.Key(0, n.KeyEnter)
	if view.interactionBusy {
		t.Fatal("Enter dispatched a response to a withdrawn approval")
	}
	tester.Advance(160 * time.Millisecond)
	tester.Advance(250 * time.Millisecond)
	if active, _ := tester.TextInputActive(); !active || !tester.HasText("填写答案") {
		t.Fatalf("new request did not take text input after the previous request exited: %v", tester.Texts())
	}
	tester.Command("selectAll")
	tester.Compose("nihao", 5)
	tester.Key(0, n.KeyEnter)
	if view.interactionBusy {
		t.Fatal("confirming IME marked text submitted a question response")
	}
	tester.Type("你好")
	if answer := view.questions[question.ID].Answers["input"]; answer.Custom != "你好" {
		t.Fatalf("IME commit did not replace the selected answer: %q", answer.Custom)
	}
	view.snapshot.PendingInteractions = []c.ChatActivity{}
	tester.Frame()
	tester.Advance(160 * time.Millisecond)
	tester.Advance(250 * time.Millisecond)
	if active, _ := tester.TextInputActive(); !active || view.input != thread.Draft {
		t.Fatal("closing the request did not restore the draft and its focus")
	}
	tester.Compose("nihao", 5)
	tester.Key(0, n.KeyEnter)
	if view.sending || view.input != thread.Draft {
		t.Fatal("confirming IME marked text submitted or changed the draft")
	}
}

// Copy at a settled response tail must copy that response, even when a trailing
// tool owns the footer and another Turn is already running.
func TestResponseFooterKeepsCompletedTurnMessageOwnership(t *testing.T) {
	active := "next"
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "running", ActiveTurnID: &active}, Messages: []c.ChatMessage{
		{ID: "question", Role: "user", Ordinal: 1},
		{ID: "reason", Role: "assistant", Stream: "reasoning", Content: "private reasoning", TurnID: "prior", Ordinal: 2, Status: "done"},
		{ID: "answer", Role: "assistant", Content: "copy this answer", TurnID: "prior", Ordinal: 3, Status: "done", UpdatedAt: "finished"},
		{ID: "question-next", Role: "user", Ordinal: 5},
		{ID: "next-answer", Role: "assistant", Content: "not settled", TurnID: "next", Ordinal: 6, Status: "done"},
	}, Activities: []c.ChatActivity{{ID: "tool-tail", TurnID: "prior", Ordinal: 4}, {ID: "stopped", TurnID: "prior", Ordinal: 7, EventType: "chat.turn.stopped"}, {ID: "diff", TurnID: "prior", Ordinal: 8, EventType: "codex.diff.updated"}}}
	footers := chatResponseFooters(snapshot, chatTimelineEntries(snapshot))
	footer, ok := footers["tool-tail"]
	if !ok || footer.message.ID != "answer" || footer.message.Content != "copy this answer" || footer.completedAt != "finished" || len(footers) != 1 {
		t.Fatalf("response metadata changed ownership: %+v", footers)
	}
}

// Browser markers must not replace the answer copied from the response footer
// or suppress text that the user entered.
func TestBrowserCompletionKeepsResponseOwnership(t *testing.T) {
	const marker = `::browser-complete{title="Verified \"native\" interactions"}`
	snapshot := &c.ChatThreadSnapshot{Messages: []c.ChatMessage{
		{ID: "question", Role: "user", Content: marker, TurnID: "turn", Ordinal: 1},
		{ID: "browser", Role: "assistant", Phase: "commentary", Content: marker, TurnID: "turn", Ordinal: 3, Status: "done"},
		{ID: "answer", Role: "assistant", Content: "This is the answer", TurnID: "turn", Ordinal: 4, Status: "done"},
		{ID: "legacy", Role: "assistant", Content: marker, TurnID: "turn", Ordinal: 5, Status: "done"},
		{ID: "streaming", Role: "assistant", Phase: "commentary", Content: `::browser-com`, TurnID: "turn", Ordinal: 6, Status: "streaming"},
	}, Activities: []c.ChatActivity{{ID: "call", Kind: "tool", TurnID: "turn", Ordinal: 2, Status: "done"}}}
	entries := chatTimelineEntries(snapshot)
	if len(entries) != 3 || entries[0].message == nil || entries[0].message.Content != marker ||
		entries[1].activity == nil || entries[1].activity.ID != "call" || entries[2].message == nil || entries[2].message.ID != "answer" {
		t.Fatalf("browser markers changed the conversation: %+v", entries)
	}
	footers := chatResponseFooters(snapshot, entries)
	if footer := footers["answer"]; footer.message == nil || footer.message.ID != "answer" {
		t.Fatalf("the answer lost its response footer: %+v", footers)
	}
}

// Repeated calls retain their own outcomes and cannot absorb another
// integration's call or a pending request that requires user action.
func TestChatRepeatedToolsKeepInvocationOwnership(t *testing.T) {
	call := func(id, status string, ordinal int, payload map[string]any) c.ChatActivity {
		return c.ChatActivity{ID: id, ItemID: id, ToolCallID: id, Kind: "tool", TurnID: "turn", Status: status, Ordinal: ordinal, Payload: payload}
	}
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "running"}}, Activities: []c.ChatActivity{
		call("failed", "failed", 1, map[string]any{"type": "mcpToolCall", "server": "browser", "tool": "read_page"}),
		call("retry", "done", 2, map[string]any{"type": "tool", "toolName": "mcp__browser__read_page"}),
		call("waiting", "running", 3, map[string]any{"type": "tool", "toolName": "mcp__browser__read_page"}),
		call("other", "done", 4, map[string]any{"type": "dynamicToolCall", "namespace": "mcp__workspace", "tool": "read_page"}),
		call("managed", "done", 5, map[string]any{"type": "tool", "command": "hearth_agents_abcdef0123456789abcdef0123456789_read_page"}),
		call("builtin", "done", 6, map[string]any{"type": "tool", "command": "read"}),
	}, PendingInteractions: []c.ChatActivity{{Kind: "approval", ItemID: "waiting", TurnID: "turn", Status: "pending"}}}
	var groups []chatTurnRow
	for _, row := range projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false) {
		if row.kind == "tools" {
			groups = append(groups, row)
		}
	}
	if len(groups) != 4 || groups[0].integration.name != "browser" || groups[1].integration.name != "workspace" ||
		groups[2].integration.name != "hearth_agents_abcdef0123456789abcdef0123456789" || groups[3].integration.name != "" {
		t.Fatalf("calls crossed integration boundaries: %+v", groups)
	}
	calls := groups[0].members
	if len(calls) != 3 ||
		calls[0].entry.activity.Status != "failed" || calls[1].entry.activity.Status != "done" || calls[2].waiting != "approval" {
		t.Fatalf("grouping calls lost a tool result or an approval: %+v", calls)
	}

	snapshot.PendingInteractions = nil
	snapshot.Activities[2].Status = "done"
	snapshot.Thread.Status, snapshot.Thread.LatestTurn.State = "idle", "done"
	snapshot.Messages = []c.ChatMessage{{ID: "answer", Role: "assistant", TurnID: "turn", Ordinal: 7, Phase: "final_answer", Status: "done", Content: "Finished."}}
	for _, status := range []string{"failed", "unknown", "interrupted", "timedOut", "declined", "running"} {
		snapshot.Activities[0].Status = status
		rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
		if len(rows) != 2 || rows[0].kind != "worked" || len(rows[0].members) != len(groups) ||
			rows[0].members[0].members[0].entry.activity.Status != status || rows[0].members[0].members[0].toolLive {
			t.Fatalf("a %s call must stay accessible under the completed turn: %+v", status, rows)
		}
	}
}

// Computer-use calls must stay in order with the actions around them and keep
// their own descriptions so readers can tell which step each result belongs to.
func TestChatComputerUseKeepsTitleInOrdinaryToolGroup(t *testing.T) {
	d := &desktop{tr: i18n.Translator{Locale: "zh-CN"}}
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "running"}}}
	for i, payload := range []map[string]any{
		{"type": "commandExecution", "command": "pwd"},
		{"type": "mcpToolCall", "server": "cua_repl", "tool": "js", "arguments": map[string]any{"title": "  检查\n导入菜单  ", "code": "opaque script"}},
		{"type": "tool", "toolName": "mcp__cua_repl__js", "input": `{"code":"opaque script"}`},
		{"type": "mcpToolCall", "server": "cua_repl", "tool": "js_reset"},
		{"type": "commandExecution", "command": "git status"},
	} {
		id := fmt.Sprint(i)
		snapshot.Activities = append(snapshot.Activities, c.ChatActivity{ID: id, ItemID: id, ToolCallID: id, Kind: "tool", TurnID: "turn", Status: "done", Ordinal: i + 1, Payload: payload})
	}
	snapshot.Activities[1].Status = "running"
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	index := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.kind == "tools" })
	if index < 0 || len(rows[index].members) != len(snapshot.Activities) || rows[index].integration != (chatToolIntegration{}) {
		t.Fatalf("computer-use calls split the ordinary tool group: %+v", rows)
	}
	group := rows[index]
	if label, _, _, live := d.chatToolGroupHeader(group); !live || label != "检查 导入菜单" {
		t.Fatalf("the active computer-use step lost its description: %q", label)
	}
	for i, want := range []string{"检查 导入菜单", d.tr.ChatResponseComputerUse(), d.tr.ChatResponseResetComputerUse()} {
		call := *group.members[i+1].entry.activity
		if label := chatToolIdentityFor(call).label(d.tr); label != want {
			t.Fatalf("call %s has label %q, want %q", call.ID, label, want)
		}
	}
}

// A replayed tool result must retain an exact provider summary. With no
// matching summary the group still describes the actions that actually ran.
func TestChatMixedToolSummarySurvivesReplay(t *testing.T) {
	d := desktop{tr: i18n.Translator{Locale: "zh-CN"}}
	read := c.ChatActivity{ID: "read-start", ItemID: "read", TurnID: "turn", Kind: "tool", Status: "running", Ordinal: 1,
		Payload: map[string]any{"type": "commandExecution", "commandActions": []any{map[string]any{"type": "read", "path": "/skills/example/SKILL.md"}}}}
	result := read
	result.ID, result.Ordinal, result.Status = "read-completed", 3, "done"
	run := c.ChatActivity{ID: "run", ItemID: "run", TurnID: "turn", Kind: "tool", Status: "done", Ordinal: 2,
		Payload: map[string]any{"type": "commandExecution", "command": "go test ./..."}}
	label := func() string {
		t.Helper()
		snapshot := &c.ChatThreadSnapshot{Activities: []c.ChatActivity{read, run, result}}
		rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
		if len(rows) != 1 || len(rows[0].members) != 2 {
			t.Fatalf("expected two distinct invocations in a single group: %+v", rows)
		}
		title, _, _, _ := d.chatToolGroupHeader(rows[0])
		return title
	}
	fallback := label()
	if !strings.Contains(fallback, d.tr.ChatResponseToolSummaryRead(1)) ||
		!strings.Contains(fallback, d.tr.ChatResponseToolSummaryRun(1)) {
		t.Fatalf("summary without provider text lost an action: %q", fallback)
	}
	read.GroupSummary = &c.ChatToolGroupSummary{Title: "Checked the skill and ran tests", CallIDs: []string{"run", "read"}}
	run.GroupSummary = &c.ChatToolGroupSummary{Title: "Ran tests", CallIDs: []string{"run"}}
	if got := label(); got != read.GroupSummary.Title {
		t.Fatalf("exact provider summary was lost during replay: %q", got)
	}
	read.GroupSummary.CallIDs = []string{"read", "different"}
	if got := label(); got != fallback {
		t.Fatalf("unrelated provider summary displaced the fallback: %q", got)
	}
}

// Only the built-in Browser may own its group, even when a user MCP exposes
// the same tool names. Each invocation retains ownership of its action.
func TestChatBrowserToolsKeepTheirIntegrationAndActions(t *testing.T) {
	makeCall := func(id, server, name, action string, ordinal int, builtIn bool) c.ChatActivity {
		call := c.ChatActivity{ID: id, ItemID: id, Kind: "tool", TurnID: "turn", Status: "done", Ordinal: ordinal, Payload: map[string]any{
			"type": "mcpToolCall", "server": server, "tool": name, "arguments": map[string]any{"action": action},
		}}
		if builtIn {
			call.BrowserTool = name
		}
		return call
	}
	alias := c.HearthBrowserMCPServer + "_3"
	snapshot := &c.ChatThreadSnapshot{Activities: []c.ChatActivity{
		makeCall("reader", "hearth_agents_fixture", "read_thread", "", 1, false),
		makeCall("user", c.HearthBrowserMCPServer, "browser_act", "click", 2, false),
		makeCall("built-in", alias, "browser_act", "click", 3, true),
		makeCall("retry", alias, "browser_act", "click", 4, true),
		makeCall("fill", alias, "browser_act", "fill", 5, true),
		makeCall("resize", alias, "browser_inspect", "set_viewport", 6, true),
		makeCall("reset", alias, "browser_inspect", "reset_viewport", 7, true),
	}}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	if len(rows) != 3 || rows[0].integration.name != "hearth_agents_fixture" ||
		rows[1].integration != (chatToolIntegration{name: c.HearthBrowserMCPServer}) || !rows[2].integration.browser {
		t.Fatalf("browser, user MCP and reader calls must have separate groups: %+v", rows)
	}
	calls := rows[2].members
	if len(calls) != 5 {
		t.Fatalf("browser group lost individual invocations: %+v", calls)
	}
	d := desktop{tr: i18n.Translator{Locale: "zh-CN"}}
	if label := chatToolIdentityFor(*calls[2].entry.activity).label(d.tr); label != d.tr.ChatBrowserToolStep("fill") {
		t.Fatalf("browser input action was misrepresented: %q", label)
	}
	if chatToolIdentityFor(*calls[3].entry.activity).label(d.tr) == chatToolIdentityFor(*calls[4].entry.activity).label(d.tr) {
		t.Fatal("setting and restoring the viewport must be distinguishable")
	}
	if label, _, _, _ := d.chatToolGroupHeader(rows[1]); label == d.tr.ChatBrowserToolUsed() {
		t.Fatal("a user MCP was labelled as the built-in Browser")
	}
	if label, _, _, live := d.chatToolGroupHeader(rows[2]); label != d.tr.ChatBrowserToolUsed() || live {
		t.Fatalf("completed browser group was misrepresented: %q", label)
	}
	snapshot.Thread.Status = "running"
	snapshot.Thread.LatestTurn = &c.ChatLatestTurn{TurnID: "turn", State: "running"}
	snapshot.Activities[2].Status = "pending"
	rows = projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	browserRow := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.integration.browser })
	if browserRow < 0 {
		t.Fatal("pending browser group is missing")
	}
	if label, _, _, live := d.chatToolGroupHeader(rows[browserRow]); label != d.tr.ChatBrowserToolUsing() || !live {
		t.Fatalf("pending browser group was misrepresented: %q", label)
	}
}

// Users must be able to copy a complete structured result beyond the formatting limit.
func TestChatCopiesLargeStructuredToolResult(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	result := "[\n" + strings.Repeat("  123456789,\n", 12000) + "  0\n]"
	call := c.ChatActivity{ID: "call", Tool: &c.ChatToolPresentation{Results: []c.ChatToolResult{{Kind: "json", Text: result}}}}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatToolResultBlocks(ctx, &chatView{}, call)
	}, 480, 300)
	tester.Frame()
	if err := tester.Click(d.tr.ChatResponseCopy()); err != nil {
		t.Fatal(err)
	}
	if tester.Clipboard() != result {
		t.Fatal("the copy action lost part of the original result")
	}
}

func TestChatToolJSONPreservesUnstructuredResult(t *testing.T) {
	log := " {broken json}\nrequest finished"
	prose := formatToolJSON(toolJSONRequest{value: log, mode: toolJSONText})
	if !prose.plain || prose.text != log {
		t.Fatal("result text that contains malformed JSON must stay selectable as written")
	}
	code := formatToolJSON(toolJSONRequest{value: log, mode: toolJSONExplicit})
	if code.plain || code.copyText != log {
		t.Fatal("malformed structured output must stay copyable as written")
	}
	raw := "[" + strings.Repeat("1,", 30000) + "0]"
	structured := formatToolJSON(toolJSONRequest{value: raw, mode: toolJSONExplicit})
	if !strings.HasSuffix(structured.text, "…") || structured.copyText != raw {
		t.Fatal("a truncated preview must keep the complete result available to copy")
	}
	const commandOutput = "  [1,2]\n"
	terminal := formatToolJSON(toolJSONRequest{value: commandOutput, mode: toolJSONVerbatim})
	if terminal.text != commandOutput || terminal.copyText != commandOutput || terminal.filename == "" {
		t.Fatal("JSON detection must preserve the exact command output")
	}
}

// A failed call remains diagnosable even when the provider supplies no result body.
func TestChatToolFailureRemainsInDetails(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{}, expanded: map[string]bool{}}
	call := c.ChatActivity{ID: "call", Kind: "tool", Status: "failed", Payload: map[string]any{
		"type": "tool", "toolName": "read_page", "input": map[string]any{},
	}}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatToolRows(ctx, view, call, false, false, false)
	}, 480, 240)
	tester.Frame()
	if _, ok := tester.AccessByRole(n.RoleStatus, d.tr.ChatResponseFailed()); ok {
		t.Fatal("a collapsed tool exposed its failure outside the call details")
	}
	if err := tester.Click(d.tr.ChatResponseToggleToolDetails("Read page")); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	if _, ok := tester.AccessByRole(n.RoleStatus, d.tr.ChatResponseFailed()); !ok {
		t.Fatal("expanding a failed invocation lost its outcome")
	}
}

// Selecting a Settings search result must reveal its actual control without
// executing a preference action. Typography updates must retain that editor's undo.
func TestSettingsSearchRevealsControlWithoutChangingPreferenceOrUndoOwner(t *testing.T) {
	d := &desktop{theme: u.NewTheme(true, nil), tr: i18n.Translator{Locale: "zh-CN"}, preferences: app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), func(err error) { t.Fatal(err) })}
	d.preferences.Update(func(p *app.Preferences) {
		p.Typography.CodeSize = 15
		p.Typography.UISize = 13
	})
	d.settings.section = "general"
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.SetTypography(d.preferences.Current.Typography)
		d.theme.Apply(ctx)
		d.settingsPage(ctx)
	}, 1100, 900)
	clickInput := func(role n.Role, label string) {
		t.Helper()
		info, ok := view.AccessByRole(role, label)
		if !ok {
			t.Fatalf("missing editable control %q", label)
		}
		view.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	}
	clickInput(n.RoleComboBox, d.tr.SettingsSearchPlaceholder())
	view.Type(d.tr.SettingsCodeFontSizeTitle())
	view.Key(0, n.KeyEnter)
	if d.settings.section != "appearance" || d.preferences.Current.Typography.CodeSize != 15 {
		t.Fatal("search dispatched a preference change or failed to navigate")
	}
	clickInput(n.RoleStepper, d.tr.SettingsCodeFontSizeTitle())
	view.Key(n.Cmd, n.KeyA)
	view.Type("20")
	if d.preferences.Current.Typography.CodeSize != 20 || d.preferences.Current.Typography.UISize != 13 {
		t.Fatal("editing code size changed the wrong preference")
	}
	view.Key(n.Cmd, n.KeyZ)
	if d.preferences.Current.Typography.CodeSize != 15 {
		t.Fatal("live typography update replaced the editor undo owner")
	}
}

// Committing a color must persist only the active family/mode. Invalid drafts
// and canceled edits must not overwrite a valid preference on a later blur.
func TestSettingsColorSubmissionKeepsModeOwnership(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), func(err error) { t.Fatal(err) })}
	label := d.tr.SettingsColorsAccent()
	view := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.settingColor(ctx, "accent", label) }, 600, 300)
	edit := func(value string) {
		t.Helper()
		info, ok := view.AccessByRole(n.RoleTextField, label+" HEX")
		if !ok {
			t.Fatal("missing color editor")
		}
		view.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
		view.Key(n.Cmd, n.KeyA)
		view.Type(value)
	}
	edit("#123456")
	view.Key(0, n.KeyEnter)
	family := d.preferences.Current.Appearance.Series
	if got := d.preferences.Current.Appearance.Overrides[family][design.Light]["accent"]; got != "#123456" {
		t.Fatalf("Enter failed to commit color: %q", got)
	}
	if d.preferences.Current.Appearance.Overrides[family][design.Dark]["accent"] != "" {
		t.Fatal("light color replaced dark preference")
	}
	edit("invalid")
	view.Key(0, n.KeyEnter)
	if d.preferences.Current.Appearance.Overrides[family][design.Light]["accent"] != "#123456" {
		t.Fatal("invalid draft replaced the saved color")
	}
	edit("#abcdef")
	view.Key(0, n.KeyEscape)
	view.Key(0, n.KeyTab)
	if d.preferences.Current.Appearance.Overrides[family][design.Light]["accent"] != "#123456" {
		t.Fatal("canceled color committed on blur")
	}
}

// A color chooser's channel edits publish only opaque colors, Escape restores
// the color the chooser opened with, and a display format change never rounds
// the saved preference.
func TestSettingsPickerKeepsColorOwnership(t *testing.T) {
	preferencePath := filepath.Join(t.TempDir(), "preferences.json")
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: app.OpenPreferences(preferencePath, nil)}
	label := d.tr.SettingsColorsAccent()
	view := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.settingColor(ctx, "accent", label) }, 600, 400)
	click := func(role n.Role, label string) {
		t.Helper()
		info, ok := view.AccessByRole(role, label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		view.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	}
	click(n.RoleColorWell, label)
	click(n.RoleTextField, d.tr.ColorPickerLabel("red"))
	view.Key(n.Cmd, n.KeyA)
	view.Type("21")
	family := d.preferences.Current.Appearance.Series
	if d.preferences.Current.Appearance.Overrides[family][design.Light]["accent"] != "#153500" {
		t.Fatal("RGB editor did not publish the selected opaque color")
	}
	view.Key(0, n.KeyEscape)
	if design.ResolveAppearance(d.preferences.Current.Appearance, design.Light).Colors.Accent != "#ca3500" {
		t.Fatal("Escape failed to restore the color from chooser entry")
	}
	click(n.RoleStepper, d.tr.ColorPickerLabel("format"))
	click(n.RoleStepper, d.tr.ColorPickerLabel("format"))
	if design.ResolveAppearance(d.preferences.Current.Appearance, design.Light).Colors.Accent != "#ca3500" {
		t.Fatal("changing display format rounded a saved color")
	}
	view.Key(0, n.KeyEscape)
	if restored := app.OpenPreferences(preferencePath, nil); design.ResolveAppearance(restored.Current.Appearance, design.Light).Colors.Accent != "#ca3500" {
		t.Fatal("canceled chooser changed the persisted color")
	}
}

// A pointer drag is an uncommitted preference draft. Window redraws and policy
// changes must not write its intermediate volume or overwrite disabled choices.
func TestNotificationVolumeCommitsOnlyAfterRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := app.OpenPreferences(path, func(err error) { t.Fatal(err) })
	prefs.Update(func(p *app.Preferences) { p.Notifications.Sound = "bell"; p.Notifications.SoundVolume = 80 })
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: prefs}
	d.settings.section = "notifications"
	d.settings.notificationInitialized = true
	view := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.settingsPage(ctx) }, 1100, 780)
	slider, ok := view.AccessByRole(n.RoleSlider, d.tr.SettingsNotificationsSoundVolume())
	if !ok {
		t.Fatal("notification volume is unavailable")
	}
	x, y := slider.Bounds.X+slider.Bounds.W*.4, slider.Bounds.Y+slider.Bounds.H/2
	view.Press(x, y)
	view.Move(slider.Bounds.X+slider.Bounds.W*.6, y)
	if restored := app.OpenPreferences(path, nil); restored.Current.Notifications.SoundVolume != 80 {
		t.Fatal("pointer draft was persisted before commit")
	}
	view.Release(slider.Bounds.X+slider.Bounds.W*.6, y)
	if restored := app.OpenPreferences(path, nil); restored.Current.Notifications.SoundVolume == 80 || restored.Current.Notifications.SoundVolume != d.settings.notificationVolume {
		t.Fatal("released pointer draft was not persisted")
	}
	before := prefs.Current.Notifications
	prefs.Update(func(p *app.Preferences) { p.Notifications.Timing = "never" })
	view.Frame()
	slider, ok = view.AccessByRole(n.RoleSlider, d.tr.SettingsNotificationsSoundVolume())
	if !ok {
		t.Fatal("disabled sound selection was discarded")
	}
	view.ClickAt(slider.Bounds.X+slider.Bounds.W*.2, y)
	after := prefs.Current.Notifications
	if after.SoundVolume != before.SoundVolume || after.Sound != before.Sound || after.PermissionEnabled != before.PermissionEnabled || after.QuestionEnabled != before.QuestionEnabled {
		t.Fatal("disabled notification controls changed a preserved preference")
	}
}

// A failed preview must be reported without reverting the sound the user chose
// or corrupting its independent volume/category preferences.
func TestNotificationPreviewFailureKeepsSelectionAndReportsRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	prefs := app.OpenPreferences(path, func(err error) { t.Fatal(err) })
	toasts := u.NewToastStore(func() {})
	defer toasts.Close()
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: prefs, toasts: toasts, notificationAudio: func([]byte, int) error { return fmt.Errorf("audio output unavailable") }}
	d.settings.section = "notifications"
	d.settings.notificationInitialized = true
	before := prefs.Current.Notifications
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.theme.TransientOverlayProvider(ctx, func() { d.settingsPage(ctx) })
	}, 1100, 780)
	trigger, ok := view.AccessByRole(n.RolePopUpButton, d.tr.SettingsNotificationsSound())
	if !ok {
		t.Fatal("notification sound selector unavailable")
	}
	view.ClickAt(trigger.Bounds.X+trigger.Bounds.W/2, trigger.Bounds.Y+trigger.Bounds.H/2)
	view.Advance(time.Second)
	if err := view.Click("Bell notification"); err != nil {
		t.Fatal(err)
	}
	after := prefs.Current.Notifications
	if after.Sound != "bell" || after.SoundVolume != before.SoundVolume || after.PermissionEnabled != before.PermissionEnabled || after.QuestionEnabled != before.QuestionEnabled {
		t.Fatal("playback failure discarded or changed an independent preference")
	}
	records := toasts.Snapshot()
	if len(records) != 1 || records[0].Type != u.ToastError {
		t.Fatal("failed notification preview was silently reported as success")
	}
	if app.OpenPreferences(path, nil).Current.Notifications.Sound != "bell" {
		t.Fatal("sound choice did not survive preview failure")
	}
}

// Auto Save's stepper changes the persisted interval, rather than a transient
// display value. An unrelated General preference must survive numeric edits.
func TestAutoSaveDelayStepperKeepsPersistedPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	preferences := app.OpenPreferences(path, func(err error) { t.Fatal(err) })
	preferred := "zed"
	preferences.Update(func(p *app.Preferences) {
		p.AutoSaveMode = "after-delay"
		p.AutoSaveDelay = 1550
		p.DefaultExternalApplicationID = &preferred
	})
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: preferences}
	d.settings.section = "general"
	view := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.settingsPage(ctx) }, 1100, 780)
	input, ok := view.AccessByRole(n.RoleStepper, d.tr.SettingsAutoSaveDelayTitle())
	if !ok {
		t.Fatal("configured Auto Save interval has no numeric input")
	}
	view.ClickAt(input.Bounds.X+input.Bounds.W/3, input.Bounds.Y+input.Bounds.H/2)
	view.Key(0, n.KeyUp)
	restored := app.OpenPreferences(path, nil)
	if restored.Current.AutoSaveDelay != 1600 || restored.Current.AutoSaveMode != "after-delay" || restored.Current.DefaultExternalApplicationID == nil || *restored.Current.DefaultExternalApplicationID != "zed" {
		t.Fatal("numeric step changed the wrong interval or erased another preference")
	}
	view.Key(0, n.KeyDown)
	if app.OpenPreferences(path, nil).Current.AutoSaveDelay != 1500 {
		t.Fatal("descending step did not persist the lower valid interval")
	}
	preferences.Update(func(p *app.Preferences) { p.AutoSaveDelay = 100 })
	view.Frame()
	view.Key(0, n.KeyDown)
	if app.OpenPreferences(path, nil).Current.AutoSaveDelay != 100 {
		t.Fatal("stepper persisted a delay below the supported minimum")
	}
}

// A completed process may fold its own tools but cannot hide another turn's
// tools, its final answer, or an interaction that still needs the user.
func TestChatTurnGroupingPreservesInteractionAndAnswer(t *testing.T) {
	now := "2026-11-13T04:00:00Z"
	completed := "2026-11-13T04:00:08Z"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "idle", LatestTurn: &c.ChatLatestTurn{TurnID: "one", State: "done", RequestedAt: now, CompletedAt: &completed}},
		Messages: []c.ChatMessage{
			{ID: "user", LogicalTurnID: "one", Role: "user", Ordinal: 1},
			{ID: "reason", LogicalTurnID: "one", Role: "assistant", Stream: "reasoning", Content: "Reasoning", Ordinal: 2},
			{ID: "commentary", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Phase: "commentary", Ordinal: 4},
			{ID: "answer", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Status: "done", Ordinal: 7},
		},
		Activities: []c.ChatActivity{
			{ID: "read", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 3},
			{ID: "search", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 5},
			{ID: "pending", LogicalTurnID: "one", Kind: "user-input", Status: "pending", Ordinal: 6},
			{ID: "other", LogicalTurnID: "two", Kind: "tool", Status: "done", Ordinal: 8},
		},
	}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	if len(rows) != 7 || rows[1].kind != "worked" || !rows[1].timed || rows[1].duration != 8*time.Second ||
		rows[2].id != "tools:message:reason" || len(rows[2].members) != 2 || rows[3].id != "tools:activity:search" ||
		rows[4].id != "activity:pending" || rows[5].id != "message:answer" || rows[6].id != "tools:activity:other" {
		t.Fatalf("completion hid the context of an unresolved interaction or misplaced its reply: %+v", rows)
	}
	snapshot.Activities[2].Status = "resolved"
	rows = projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	members := rows[1].members
	if len(members) != 4 || len(members[0].members) != 2 || members[1].id != "message:commentary" || len(members[2].members) != 1 || members[3].id != "activity:pending" {
		t.Fatalf("resolved work lost its group boundaries: %+v", members)
	}
}

// Only the stop notice reports elapsed time for a user-interrupted turn.
func TestChatStoppedTurnOnlyReportsTimeInStopNotice(t *testing.T) {
	completed := "2026-11-13T04:00:02Z"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "interrupted", LatestTurn: &c.ChatLatestTurn{
			TurnID: "turn", State: "interrupted", RequestedAt: "2026-11-13T04:00:00Z", CompletedAt: &completed,
		}},
		Messages: []c.ChatMessage{{ID: "prompt", TurnID: "turn", Role: "user", Ordinal: 1}},
		Activities: []c.ChatActivity{
			{ID: "call", TurnID: "turn", Kind: "tool", Status: "done", Ordinal: 2},
			{ID: "stop", TurnID: "turn", EventType: "chat.turn.stopped", Ordinal: 4, Payload: map[string]any{"durationMs": float64(1900)}},
		},
	}
	for _, hasReply := range []bool{false, true} {
		if hasReply {
			snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: "reply", TurnID: "turn", Role: "assistant", Status: "done", Ordinal: 3})
		}
		rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
		if slices.ContainsFunc(rows, func(row chatTurnRow) bool { return row.timed }) {
			t.Fatalf("stopped turn with reply=%t shows an additional elapsed time", hasReply)
		}
		if rows[len(rows)-1].id != "activity:stop" {
			t.Fatalf("stopped turn with reply=%t lost its stop notice", hasReply)
		}
		if hasReply && !slices.ContainsFunc(rows, func(row chatTurnRow) bool { return row.foldTurn == "turn" && len(row.members) != 0 }) {
			t.Fatal("stopped turn lost access to its folded tool work")
		}
	}
}

// A blocked submission and a stop hook belong to different messages. Neither
// may inflate tool counts or replace the assistant answer in a restored turn.
func TestChatHookOwnership(t *testing.T) {
	s := &c.ChatThreadSnapshot{Messages: []c.ChatMessage{
		{ID: "question", TurnID: "turn", Role: "user", Ordinal: 1},
		{ID: "answer", TurnID: "turn", Role: "assistant", Content: "answer", Status: "done", Ordinal: 5},
	}, Activities: []c.ChatActivity{
		{ID: "blocked", TurnID: "turn", Kind: "hook-run", Ordinal: 2, Hook: &c.ChatHookRun{Event: "userPromptSubmit", Status: "blocked", Entries: []c.ChatHookEntry{{Kind: "feedback", Text: "reason"}}}},
		{ID: "quiet", TurnID: "turn", Kind: "hook-run", Ordinal: 2, Status: "done", Hook: &c.ChatHookRun{Event: "sessionStart", Status: "completed", StatusMessage: "Reporting session status"}},
		{ID: "working", TurnID: "turn", Kind: "hook-run", Ordinal: 3, Status: "running", Hook: &c.ChatHookRun{Status: "running"}},
		{ID: "stop", TurnID: "turn", Kind: "hook-run", Ordinal: 6, Hook: &c.ChatHookRun{Event: "stop", Status: "completed", Entries: []c.ChatHookEntry{{Kind: "feedback", Text: "note"}}}},
	}}
	rows := projectChatTurnRows(s, chatTimelineEntries(s), false)
	var prompt, answer bool
	for _, row := range rows {
		switch row.id {
		case "message:question":
			prompt = len(row.hookNotes) == 1 && row.hookNotes[0] == (chatHookNote{true, "reason"})
		case "message:answer":
			answer = len(row.hookNotes) == 1 && row.hookNotes[0] == (chatHookNote{false, "note"})
		default:
			if row.kind != "worked" || len(row.members) != 0 {
				t.Fatalf("hook appeared as tool or work: %s", row.id)
			}
		}
	}
	if !prompt || !answer {
		t.Fatal("lost or misplaced hook feedback or statistics")
	}
}

// While the thread is still "running", the agent shows as thinking after a
// tool or commentary, but not once the Turn's final response has settled:
// that would misrepresent a finished Turn as still working. Agents it still
// waits for keep showing, and a new Turn shows as thinking while the latest
// Turn the thread reports is still the one before it.
func TestChatThinkingEndsWithFinalResponse(t *testing.T) {
	start := "2026-11-26T09:00:00Z"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "one", State: "running", RequestedAt: start, StartedAt: &start}},
		Messages: []c.ChatMessage{
			{ID: "user", LogicalTurnID: "one", Role: "user", Ordinal: 1},
			{ID: "commentary", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Phase: "commentary", Status: "done", Content: "Looking", Ordinal: 2},
		},
		Activities: []c.ChatActivity{{ID: "read", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 3}},
	}
	shows := func(kind string) bool {
		return slices.ContainsFunc(projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false), func(row chatTurnRow) bool { return row.kind == kind })
	}
	thinking := func() bool { return shows("thinking") }
	if !thinking() {
		t.Fatal("a running Turn between tools stopped showing that the agent is thinking")
	}
	snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: "answer", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Status: "done", Content: "Done", Ordinal: 4})
	if thinking() {
		t.Fatal("the settled final response was followed by a thinking row before the thread left running")
	}
	snapshot.Thread.AgentTurn = []byte(`{"phase":"waiting-agents"}`)
	if !shows("waiting") {
		t.Fatal("agents the Turn still waits for stopped showing once its final response settled")
	}
	snapshot.Thread.AgentTurn = nil
	next := "two"
	snapshot.Thread.ActiveTurnID = &next
	snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: "follow-up", LogicalTurnID: "two", Role: "user", Ordinal: 5})
	if !thinking() {
		t.Fatal("a new Turn showed nothing while the thread still reported the answered Turn before it as latest")
	}
}

// A streaming reply must never get shorter as text arrives: each time it did,
// everything below it moved up and the next text pushed it back down, so the
// Chat shook while the agent responded. Unfinished fences, headings, list
// markers and links are where the rendered markdown used to give a line back.
// Nor may it show syntax that then vanishes, as a link's brackets that show
// as text until its target arrives.
func TestStreamingReplyNeverShrinks(t *testing.T) {
	reply := "I read these files:\n\n- [package.json](/Users/someone/projects/hearth/apps/desktop/package.json)\n\n" +
		"## Overview\n\nThe flow is:\n\n```text\nUser asks\n  ↓\nAgent answers\n```\n\n### Steps\n\n1. Open a Chat\n2. Send\n\n" +
		"Setext heading\n---\n\nDone.\n"
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", Status: "running"}}}
	message := c.ChatMessage{ID: "reply", Role: "assistant", Stream: "assistant", Status: "streaming"}
	var height float32
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		column := n.Column(ctx).Width(360)
		column.Children(func() { d.chatMarkdown(ctx, view, message) })
		height = column.LayoutBounds().H
	}, 400, 4000)
	previous := float32(0)
	runes := []rune(reply)
	for end := 1; end <= len(runes); end++ {
		message.Content = string(runes[:end])
		// Parse as the Runtime's background parser would, without its main-thread hop.
		state := view.chatMarkdownState(message.ID, time.Now())
		shown := chatStreamingMarkdown(message.Content)
		content, err := parseChatMarkdownContent(&d.chat.parser, shown, state.content, true)
		if err != nil {
			t.Fatal(err)
		}
		state.parsed, state.content, state.busy = shown, content, false
		tester.Frame()
		tester.Frame()
		if height < previous-.5 {
			t.Fatalf("reply shrank from %.0f to %.0f after %q", previous, height, message.Content[max(0, len(message.Content)-30):])
		}
		previous = height
		if slices.ContainsFunc(tester.Texts(), func(text string) bool { return strings.Contains(text, "[package.json") }) {
			t.Fatalf("a link's syntax showed as text after %q", message.Content[max(0, len(message.Content)-30):])
		}
	}
}

// Recovering a rejected send must not attach its error or elapsed time to the
// preceding answer. If newer input prevents recovery, the rejection stays visible.
func TestRejectedChatSubmissionPreservesPreviousTurn(t *testing.T) {
	end := "2026-11-21T09:29:54Z"
	s := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "failed", LatestTurn: &c.ChatLatestTurn{TurnID: "attempt", State: "failed", CompletedAt: &end}},
		Messages: []c.ChatMessage{
			{ID: "prompt", Role: "user", TurnID: "previous", Ordinal: 1},
			{ID: "reply", Role: "assistant", TurnID: "previous", Status: "done", Ordinal: 2},
			{ID: "retry", Role: "user", LogicalTurnID: "attempt", Status: "failed", Ordinal: 3},
		},
		Activities: []c.ChatActivity{{ID: "rejection", LogicalTurnID: "attempt", EventType: "turn.failed", Kind: "error", Ordinal: 4}},
	}
	for _, recovery := range []string{"pending", "retained", "restored"} {
		s.Thread.ComposerSubmissions = []c.ChatComposerSubmission{{MessageID: "retry", Status: "failed", Recovery: recovery}}
		want := []string{"message:prompt", "turn:previous", "message:reply"}
		switch recovery {
		case "pending":
			want = append(want, "message:retry")
		case "restored":
			s.Thread.FailedComposerMessageIDs = []string{"retry"}
		case "retained":
			want = append(want, "message:retry", "activity:rejection")
		}
		var got []string
		for _, row := range projectChatTurnRows(s, chatTimelineEntries(s), false) {
			got = append(got, row.id)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("recovery=%s: got %v, want %v", recovery, got, want)
		}
	}
}

// Older task rows carry only TurnID. They must follow their own active turn
// and remain in its history when a different turn starts.
func TestChatTaskProgressRetainsTurnOwnership(t *testing.T) {
	active := "current"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "running", ActiveTurnID: &active, LatestTurn: &c.ChatLatestTurn{TurnID: "previous", State: "done"}},
		Activities: []c.ChatActivity{
			{ID: "previous-tasks", TurnID: "previous", Kind: "plan", Status: "done", Ordinal: 1, Steps: []byte(`[{"id":"1","title":"Previous work","status":"completed"}]`)},
			{ID: "current-tasks", TurnID: "current", Kind: "plan", Status: "done", Ordinal: 2, Steps: []byte(`[{"id":"1","title":"Current work","status":"in-progress"}]`)},
		},
	}
	if turn := activeChatTaskTurn(snapshot.Thread); turn != active {
		t.Fatalf("task dock followed %q instead of active turn %q", turn, active)
	}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	hasRow := func(id string) bool {
		for _, row := range rows {
			if row.id == id {
				return true
			}
		}
		return false
	}
	if !hasRow("activity:previous-tasks") || hasRow("activity:current-tasks") {
		t.Fatalf("timeline mixed previous and docked tasks: %+v", rows)
	}
	snapshot.Thread.ActiveTurnID = nil
	snapshot.Thread.Status = "idle"
	rows = projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	if !hasRow("activity:previous-tasks") || !hasRow("activity:current-tasks") {
		t.Fatalf("settled task progress did not return to its own timeline: %+v", rows)
	}
	for _, row := range rows {
		if row.entry != nil && row.entry.activity != nil && row.entry.activity.Kind == "plan" && row.changesTurn != row.entry.turnID() {
			t.Fatalf("settled task opens another turn's changes: %+v", row)
		}
	}
}

// Moving a recovered rich draft through editing must retain the user's literal
// content and the exact ranges that identify files in the submitted prompt.
func TestComposerRichDraftRoundTrip(t *testing.T) {
	first := c.ChatFileContext{ID: "first", Kind: "file", Label: "父/test_name.md", PathKind: "file"}
	second := c.ChatFileContext{ID: "second", Kind: "file", Label: "other/test_name.md", PathKind: "file"}
	prefix := "😀 `code` @"
	body := prefix + first.Label + "\n\nNext @" + second.Label + " "
	start := core.UTF16Length(prefix) - 1
	offset := core.UTF16Length(body) - core.UTF16Length(second.Label) - 2
	draft := core.ChatDocument{
		Fields:   map[string]json.RawMessage{"sourcePlan": json.RawMessage(`{"threadId":"source","messageId":"plan"}`)},
		Contexts: []c.ChatFileContext{first, second},
		Inline: []core.ChatInline{
			{ContextID: first.ID, Start: start, End: start + 1 + core.UTF16Length(first.Label)},
			{ContextID: second.ID, Start: offset, End: offset + 1 + core.UTF16Length(second.Label)},
		},
	}
	// The editable paste must occur once, after the typed references, in the actual submission.
	pasted := composerPaste{ID: "block", Text: "中文\nEdited content"}
	raw := withComposerPastes(draft.Encode(), []composerPaste{pasted})
	text := composerEditorText(body, raw)
	next, encoded := composerEditorSnapshot(text, body, raw)
	if next != body {
		t.Fatalf("rich draft changed content: %q, want %q", next, body)
	}
	submitted, document := composerSubmissionText(next, encoded)
	if submitted != next+"\n\n"+pasted.Text || len(readComposerPastes(document)) != 0 || len(readComposerPastes(encoded)) != 1 {
		t.Fatal("submission lost or duplicated a pasted block, or changed the recoverable draft")
	}
	saved := core.ReadChatDocument(submitted, document)
	if len(saved.Inline) != 2 || saved.Inline[0] != draft.Inline[0] || saved.Inline[1] != draft.Inline[1] || len(saved.Fields["sourcePlan"]) == 0 {
		t.Fatalf("submission lost reference identity or plan ownership: %#v", saved)
	}
	doc := rt.NewDocument(text)
	for i, run := range text.Runs(0, text.Len()) {
		if run.Attributes.Attachment != nil && run.Attributes.Attachment.Name == "@"+first.Label {
			doc.Edit(func(edit *rt.Edit) { edit.ReplaceString(i, i+1, "", rt.Attributes{}) })
			break
		}
	}
	deleted, removed := composerEditorSnapshot(doc.Text(), next, encoded)
	if got := core.ReadChatDocument(deleted, removed); got.Context(first.ID) != nil || got.Context(second.ID) == nil {
		t.Fatal("deleting one reference changed the wrong context")
	}
	doc.Undo()
	restored, restoredRaw := composerEditorSnapshot(doc.Text(), deleted, removed)
	if got := core.ReadChatDocument(restored, restoredRaw); restored != body || len(got.Inline) != 2 || got.Context(first.ID) == nil {
		t.Fatal("undo did not restore the original reference and prompt")
	}
}

// A late configuration acknowledgement must not become the default for new
// Chats, and an unavailable remembered model must not prevent creation.
func TestNewChatRestoresLatestAvailableSelection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	d := &desktop{preferences: app.OpenPreferences(path, nil)}
	codex, claude, oldModel := "codex", "claude", "old"
	d.rememberChatSelection(c.ChatThread{}, c.ChatThread{
		ProviderInstanceID: &claude, ModelID: &oldModel, RuntimeMode: "claude-default",
	}, 2)
	d.rememberChatSelection(c.ChatThread{}, c.ChatThread{
		ProviderInstanceID: &codex, ModelID: &oldModel,
	}, 1)

	d.preferences = app.OpenPreferences(path, nil)
	d.chat.catalog = []c.ChatConfigurationProvider{{
		InstanceID: claude, Enabled: true,
		Snapshot: &c.ProviderSnapshot{Status: "ready", Models: []c.ProviderModel{
			{ID: oldModel, Availability: "unavailable"},
			{ID: "replacement", IsDefault: true},
		}},
	}}
	var input c.ChatTabCreateInput
	applyNewChatSelection(&input, d.chat.catalog, d.preferences.Current.LastChatProvider, d.preferences.Current.ChatSelections[claude])
	if input.ProviderInstanceID == nil || *input.ProviderInstanceID != claude ||
		input.ModelID == nil || *input.ModelID != "replacement" || input.RuntimeMode != "claude-default" {
		t.Fatalf("new Chat lost the last explicit Provider selection: %+v", input)
	}
	d.chat.catalog[0].Enabled = false
	input = c.ChatTabCreateInput{}
	applyNewChatSelection(&input, d.chat.catalog, d.preferences.Current.LastChatProvider, d.preferences.Current.ChatSelections[claude])
	if input.ProviderInstanceID != nil || input.ModelID != nil {
		t.Fatal("disabled Provider must leave selection to Runtime")
	}
}

// An existing Plan can return to ordinary Chat while its host catalog loads.
func TestChatCanLeavePlanBeforeCatalogArrives(t *testing.T) {
	d := &desktop{}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{WorktreeID: "ssh", InteractionMode: "plan"}}, configuration: chatConfigurationState{busy: true}}
	if !d.setChatPlanMode(view, "default") || *view.configuration.desired.InteractionMode != "default" {
		t.Fatal("restored Plan cannot return to ordinary Chat")
	}
	if d.setChatPlanMode(view, "plan") {
		t.Fatal("enabled Plan without provider capabilities")
	}
}

// Selecting an identically named SSH provider must not grant local permissions.
func TestChatModelSelectionKeepsPermissionsOnTheirHost(t *testing.T) {
	binding := "remote"
	d := desktop{preferences: app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), nil)}
	d.data = &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{
		Worktrees:    []c.Worktree{{ID: "local"}, {ID: "ssh", BindingID: &binding}},
		HostBindings: &[]c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh"}}},
	}}}
	d.preferences.Current.ChatSelections = map[string]app.ChatSelectionPreference{"codex": {RuntimeMode: "codex-full-access", AutoAcceptPermissions: true}}
	for _, host := range []string{"local", "ssh"} {
		view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{WorktreeID: host}}, configuration: chatConfigurationState{busy: true}}
		d.chooseChatModel(view, c.ChatConfigurationProvider{InstanceID: "codex"}, c.ProviderModel{ID: "model"})
		input := view.configuration.desired
		mode := "provider-default"
		if host == "local" {
			mode = "codex-full-access"
		}
		if *input.RuntimeMode != mode || *input.AutoAcceptPermissions != (host == "local") {
			t.Fatalf("%s selection received mode %s and automatic approval %t", host, *input.RuntimeMode, *input.AutoAcceptPermissions)
		}
	}
}

func TestNewChatWaitsForConfigurationBeforeReadingDefaults(t *testing.T) {
	d := &desktop{preferences: app.OpenPreferences(filepath.Join(t.TempDir(), "preferences.json"), nil)}
	d.data = &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "worktree"}}}}}
	provider, model := "codex", "model"
	before := c.ChatThread{ID: "original", WorktreeID: "worktree", ProviderInstanceID: &provider, ModelID: &model, RuntimeMode: "codex-full-access"}
	d.rememberChatSelection(c.ChatThread{}, before, 1)
	after := before
	after.RuntimeMode = "codex-default"
	selection := &c.ChatThreadConfigurationInput{RuntimeMode: &after.RuntimeMode}
	unavailable := &c.ChatThreadConfigurationInput{ModelID: "unavailable"}
	view, other := &chatView{}, &chatView{}
	view.configuration.desired, other.configuration.desired = selection, unavailable
	d.chat.pendingConfigurations = 2

	createdWith := ""
	d.chat.afterConfiguration(func() { createdWith = d.preferences.Current.ChatSelections[provider].RuntimeMode })
	if createdWith != "" {
		t.Fatal("new Chat used the old permission mode before Runtime acknowledged the change")
	}
	d.finishChatConfiguration(other, unavailable, c.ChatThread{}, 3, nil, fmt.Errorf("model unavailable"))
	if createdWith != "" {
		t.Fatal("an unrelated failed update released creation before the permission update finished")
	}
	d.finishChatConfiguration(view, selection, before, 2, &c.ChatThreadSnapshot{Thread: after}, nil)
	if createdWith != after.RuntimeMode {
		t.Fatalf("new Chat used permission mode %q, want %q", createdWith, after.RuntimeMode)
	}
}

func TestNewChatShortcutWaitsForWorktreeRenameDialog(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, worktreeInFlight: map[string]bool{session.WorktreeID: true}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	d.worktreeRename.open = true
	view := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.theme.TransientOverlayProvider(ctx, func() { d.worktreeRenameDialog(ctx) })
	}, 360, 180, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	d.runResourceShortcut(shortcuts.NewChat)
	if _, shown := d.chat.landingShown[session.WorktreeID]; shown {
		t.Fatal("resource shortcut opened the new-chat page behind the Worktree rename dialog")
	}
	view.Key(0, n.KeyEscape)
	d.runResourceShortcut(shortcuts.NewChat)
	if _, shown := d.chat.landingShown[session.WorktreeID]; !shown {
		t.Fatal("resource shortcut did not resume after the Worktree rename dialog closed")
	}
}

// A delayed close must mutate the latest snapshot of its origin Worktree,
// even if the user now has a different Worktree selected.
func TestDelayedCloseKeepsWorktreeOwnership(t *testing.T) {
	origin, err := core.CreateWorktreeSession("origin")
	if err != nil {
		t.Fatal(err)
	}
	other, err := core.CreateWorktreeSession("other")
	if err != nil {
		t.Fatal(err)
	}
	insertChat := func(session *c.WorktreeSession, id string) *c.WorktreeSession {
		t.Helper()
		next, err := core.InsertWorktreeTab(session, &c.ChatTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID,
			ThreadID:        id + "-thread",
		}, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	origin = insertChat(origin, "closing")
	other = insertChat(other, "other-chat")
	d := &desktop{data: &app.ActivatedProjects{Session: other}, worktreeInFlight: map[string]bool{"origin": true}}
	d.removeWorktreeTab(origin.WorktreeID, "closing")
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != origin.WorktreeID {
		t.Fatal("close was sent to the wrong Worktree")
	}
	origin = insertChat(origin, "late-chat")
	after, err := d.worktreeWrites[0].transform(origin)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Tabs) != 1 || after.Tabs[0].TabIdentity().ID != "late-chat" {
		t.Fatal("close lost a tab created while the write was queued")
	}
	if len(other.Tabs) != 1 || other.Tabs[0].TabIdentity().ID != "other-chat" {
		t.Fatal("close mutated the currently selected Worktree")
	}
}

// A long-running operation in one Worktree must not starve another, and a
// later write must not overtake an earlier write to the same Worktree.
func TestWorktreeWriteDoesNotBlockUnrelatedWorktree(t *testing.T) {
	first := func(error) {}
	d := &desktop{
		worktreeInFlight: map[string]bool{"first": true},
		worktreeWrites: []worktreeWrite{
			{worktreeID: "first", settled: first},
			{worktreeID: "other"},
			{worktreeID: "first"},
		},
	}
	if write, ok := d.takeWorktreeWrite(); !ok || write.worktreeID != "other" {
		t.Fatal("the unrelated Worktree could not proceed during a slow write")
	}
	if _, ok := d.takeWorktreeWrite(); ok {
		t.Fatal("a write overtook the in-flight operation for the same Worktree")
	}
	delete(d.worktreeInFlight, "first")
	if write, ok := d.takeWorktreeWrite(); !ok || write.worktreeID != "first" || write.settled == nil {
		t.Fatal("the later write overtook the first queued operation")
	}
}

func TestChatCloseFailureRestoresTabWithoutRevertingNewSelection(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"closing", "destination"} {
		tab := &c.ChatTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, ThreadID: id + "-thread",
		}
		session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
	}
	session, err = core.ActivateWorktreeTab(session, "closing")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
		chat: chatWorktreeState{views: map[string]*chatView{
			"closing-thread": {snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "idle"}}},
		}},
	}
	closing := session.Tabs[0].(*c.ChatTab)
	d.inspectChatClose(closing)
	d.inspectChatClose(closing)
	if len(d.worktreeWrites) != 1 || worktreeHasTab(d.presentedWorktreeSession(), closing.ID) || !worktreeHasTab(d.data.Session, closing.ID) {
		t.Fatal("close must hide only the intended tab without committing a duplicate")
	}
	d.activateChatTab("destination")
	closeWrite := d.worktreeWrites[0]
	closeWrite.settled(errors.New("failed to persist close"))
	visible := d.presentedWorktreeSession()
	if !worktreeHasTab(visible, closing.ID) || visible.ActiveTabID == nil || *visible.ActiveTabID != "destination" {
		t.Fatal("failed close lost the old tab or overrode the newer selection")
	}
}

func TestQueuedFileCloseRechecksEditorDraft(t *testing.T) {
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file"}, WorktreeID: "worktree", RelativePath: "draft.txt"}
	buffer := editor.NewBuffer("before")
	view := &fileView{tab: file, code: &editor.State{Buffer: buffer}, codeVersion: buffer.Version(), draftOwner: "owner"}
	d := &desktop{worktreeInFlight: map[string]bool{file.WorktreeID: true}}
	d.explorer.files = map[string]*fileView{file.ID: view}
	d.closeFileTab(file)
	d.closeFileTab(file)
	if !view.code.ReadOnly || len(d.worktreeWrites) != 1 {
		t.Fatal("queued close left its editor writable or queued a duplicate")
	}
	// Simulate input applied by the editor before it observes the read-only frame.
	buffer.Set("edited while close was queued")
	dirty := d.fileDraftAtClose(file)
	t.Cleanup(func() { d.stopFileDraftTimer(file.WorktreeID) })
	if dirty == nil || *dirty.DirtyDraftContent != buffer.String() {
		t.Fatal("the pending close lost an edit not yet published to Runtime")
	}
	view.savedDraftRevision = view.draftRevision
	d.worktreeWrites[0].settled(errors.New("close failed"))
	if d.fileCloseQueued(file) {
		t.Fatal("failed close retained its input lock")
	}
}

func TestConfirmedDiscardKeepsEditorLockedAndDraftRecoverable(t *testing.T) {
	content := "unsaved"
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file"}, WorktreeID: "worktree", RelativePath: "file.txt", DirtyDraftContent: &content}
	view := &fileView{tab: file, code: &editor.State{Buffer: editor.NewBuffer(content)}}
	d := &desktop{worktreeInFlight: map[string]bool{file.WorktreeID: true}}
	d.explorer.files = map[string]*fileView{file.ID: view}
	d.confirmDirtyFileClose(file)
	d.confirmFileClose(false)
	if !d.fileCloseQueued(file) || !view.code.ReadOnly || d.fileClose.open || len(d.worktreeWrites) != 1 {
		t.Fatal("confirming discard did not lock only the queued editor")
	}
	d.worktreeWrites[0].settled(errors.New("close failed"))
	if d.fileCloseQueued(file) || view.code.ReadOnly || d.explorer.files[file.ID] != view || view.code.Buffer.String() != content || file.DirtyDraftContent == nil {
		t.Fatal("failed close discarded the draft or retained the close lock")
	}
}

func TestSaveAndCloseExcludesOverlappingExplorerMutations(t *testing.T) {
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file"}, WorktreeID: "worktree", RelativePath: "folder/file.txt"}
	d := &desktop{worktreeInFlight: map[string]bool{file.WorktreeID: true}}
	d.confirmDirtyFileClose(file)
	_, rename := d.lockExplorerMutation(file.WorktreeID, "folder")
	if rename == nil {
		t.Fatal("could not start the parent rename")
	}
	d.confirmFileClose(true)
	if len(d.worktreeWrites) != 0 || !d.fileClose.open || d.fileCloseQueued(file) {
		t.Fatal("save and close started while the parent rename owned the path")
	}
	rename()
	d.confirmFileClose(true)
	if len(d.worktreeWrites) != 1 || !d.fileCloseQueued(file) {
		t.Fatal("save and close did not reserve the path while queued")
	}
	for _, path := range []string{file.RelativePath, "folder"} {
		if _, unlock := d.lockExplorerMutation(file.WorktreeID, path); unlock != nil {
			unlock()
			t.Fatalf("rename or trash could mutate %s during save and close", path)
		}
	}
	_, unrelated := d.lockExplorerMutation(file.WorktreeID, "unrelated.txt")
	if unrelated == nil {
		t.Fatal("closing one file blocked an unrelated path")
	}
	unrelated()
	d.worktreeWrites[0].settled(errors.New("save failed"))
	_, rename = d.lockExplorerMutation(file.WorktreeID, "folder")
	if rename == nil || d.fileCloseQueued(file) {
		t.Fatal("failed save did not release its locks")
	}
	rename()
}

func TestNotificationChatQueuesItsResolvedWorktree(t *testing.T) {
	d := &desktop{worktreeInFlight: map[string]bool{"owner": true}}
	current := d.beginWorktreeNavigation()
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "owner"}}
	if !d.queueResolvedNotificationChat(snapshot, "thread", "preview", current) {
		t.Fatal("valid notification could not open its Chat")
	}
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != "owner" {
		t.Fatal("notification queued its open in the wrong Worktree")
	}
	if chatWorktreeMatches(snapshot, "thread", "another") {
		t.Fatal("scoped navigation accepted a Chat owned by another Worktree")
	}
	now := time.Now().Format(time.RFC3339Nano)
	snapshot.Thread.ArchivedAt = &now
	if d.queueResolvedNotificationChat(snapshot, "thread", "preview", current) {
		t.Fatal("notification reopened an archived Chat")
	}
}

func TestChatOpenActivatesResolvedBranchVersion(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"active-version", "unrelated"} {
		tab := &c.ChatTab{
			WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
			WorktreeID:      session.WorktreeID, ThreadID: id + "-thread",
		}
		session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
	}
	next, err := activateOpenedChat(&c.ChatTabCreateResult{WorktreeSession: session, Snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "active-version-thread"}}})
	if err != nil || next.ActiveTabID == nil || *next.ActiveTabID != "active-version" {
		t.Fatal("opening an inactive branch version left the previously selected tab in view")
	}
}

func TestBackgroundChatCloseConfirmationKeepsOriginalTarget(t *testing.T) {
	current, err := core.CreateWorktreeSession("current")
	if err != nil {
		t.Fatal(err)
	}
	chat := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: "background-chat", Title: "Background Chat"}, WorktreeID: "origin", ThreadID: "original-thread"}
	d := &desktop{
		data:             &app.ActivatedProjects{Session: current},
		worktreeInFlight: map[string]bool{"origin": true},
		theme:            u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"},
		chat: chatWorktreeState{closeQueue: []*chatCloseState{{open: true, tab: chat}}},
	}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatDialogs(ctx)
	}, 650, 420)
	tester.Advance(250 * time.Millisecond)
	if err := tester.Click(d.tr.ChatStopAndClose()); err != nil {
		t.Fatal(err)
	}
	if len(d.worktreeWrites) != 1 || d.worktreeWrites[0].worktreeID != chat.WorktreeID || d.chat.close.tab.ThreadID != chat.ThreadID || d.data.Session != current {
		t.Fatal("background close lost its original target or switched the visible Worktree")
	}
}

func TestQueuedChatCloseChecksVersionBoundAfterEditAndResend(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.ChatTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "chat", Kind: "chat", Title: "Chat", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      session.WorktreeID, ThreadID: "version-started-by-edit",
	}
	session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	read := func(_ context.Context, worktree, thread string) (*c.ChatThreadSnapshot, error) {
		if worktree != tab.WorktreeID || thread != tab.ThreadID {
			t.Fatalf("close inspected a stale binding: %s / %s", worktree, thread)
		}
		return &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: thread, Status: "running"}}, nil
	}
	flush := func(context.Context, string) error {
		t.Fatal("running Chat should wait for the user to confirm stop")
		return nil
	}
	next, prompt, err := inspectWorktreeChatClose(t.Context(), session, tab.ID, read, flush)
	if err != nil || next != nil || prompt == nil || prompt.unavailable || prompt.tab.ThreadID != tab.ThreadID {
		t.Fatalf("closing the rebound tab must prompt to stop its running version: %v", err)
	}
	next, prompt, err = inspectWorktreeChatClose(t.Context(), session, tab.ID, func(context.Context, string, string) (*c.ChatThreadSnapshot, error) {
		return &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "idle"}}, nil
	}, func(_ context.Context, thread string) error {
		if thread != tab.ThreadID {
			t.Fatalf("close flushed a draft for another Thread: %s", thread)
		}
		return nil
	})
	if err != nil || next == nil || worktreeHasTab(next, tab.ID) || prompt != nil {
		t.Fatalf("idle Chat could not close after flushing its current draft: %v", err)
	}
}

type delayedWorktreeChatOpen struct {
	session  *c.WorktreeSession
	snapshot *c.ChatThreadSnapshot
	onOpen   func()
}

func (r delayedWorktreeChatOpen) ReadWorktreeChat(context.Context, string, string) (*c.ChatThreadSnapshot, error) {
	return r.snapshot, nil
}

func (r delayedWorktreeChatOpen) GetWorktreeSession(context.Context, string) (*c.WorktreeSession, error) {
	return r.session, nil
}

func (r delayedWorktreeChatOpen) UpdateWorktreeSession(context.Context, *c.WorktreeSession) (*c.WorktreeSession, error) {
	return nil, errors.New("a superseded open tried to activate its tab")
}

func (r delayedWorktreeChatOpen) OpenChatTab(_ context.Context, input c.ChatTabOpenInput) (*c.ChatTabCreateResult, error) {
	tab := &c.ChatTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: input.TabID, Kind: "chat", Title: "History", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      input.WorktreeID, ThreadID: input.ThreadID,
	}
	next, err := core.InsertWorktreeTab(r.session, tab, input.TargetGroupID)
	r.onOpen()
	return &c.ChatTabCreateResult{WorktreeSession: next, Snapshot: r.snapshot}, err
}

func TestSupersededChatOpenStillPublishesCommittedTab(t *testing.T) {
	session, err := core.CreateWorktreeSession("origin")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session}}
	d.sshAuth.controller = app.NewSSHAuthenticationController(t.Context(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
	opening := d.beginWorktreeNavigation()
	var destination func() bool
	runtime := delayedWorktreeChatOpen{
		session:  session,
		snapshot: &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "history", WorktreeID: session.WorktreeID}},
		onOpen: func() {
			destination = d.beginWorktreeNavigation()
			// The newer destination failed and fell back to the original
			// Worktree before the open RPC delivered its committed session.
			d.sidebarNavigating = false
			d.applyNavigation(&app.ActivatedProjects{Session: session})
		},
	}
	saved, _, err := openWorktreeChatTab(t.Context(), runtime, "history", session.WorktreeID, "preview", opening)
	d.finishWorktreeWrite(worktreeWrite{worktreeID: session.WorktreeID}, nil, saved, err)
	if err != nil || len(d.data.Session.Tabs) != 1 || d.data.Session.Tabs[0].(*c.ChatTab).ThreadID != "history" || opening() || !destination() {
		t.Fatal("the new tab disappeared from the fallback Worktree after the open committed")
	}
}

func TestRuntimeRecoveryKeepsNewerProjectActivation(t *testing.T) {
	old := &c.WorktreeSession{WorktreeID: "old"}
	next := &c.WorktreeSession{WorktreeID: "new"}
	d := &desktop{runtimeRecovering: true, data: &app.ActivatedProjects{Session: old}}
	d.sshAuth.controller = app.NewSSHAuthenticationController(t.Context(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
	if d.projectAddBlocked() {
		t.Fatal("project activation was blocked by a background refresh")
	}
	recovering := d.navigationID.Load()
	project := d.beginProjectNavigation()
	d.applyRecoveredWorktree("old", recovering, 0, old, &app.ActivatedProjects{})
	d.finishProjectNavigation(project, &app.ActivatedProjects{Session: next}, nil)
	d.applyRecoveredWorktree("old", recovering, 0, old, &app.ActivatedProjects{})
	if d.data.Session != next || !project() {
		t.Fatal("recovery replaced a newer project selection")
	}
}

func TestNavigationFallbackKeepsPublishedTabsAndRejectsRemovedWorktree(t *testing.T) {
	d := &desktop{data: &app.ActivatedProjects{Session: &c.WorktreeSession{WorktreeID: "origin"}}}
	d.sshAuth.controller = app.NewSSHAuthenticationController(t.Context(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
	d.beginWorktreeNavigation()
	fallback := &app.ActivatedProjects{Session: d.data.Session}
	committed := &c.WorktreeSession{WorktreeID: "origin"}
	d.publishWorktreeSession(nil, committed)
	d.applyNavigation(fallback)
	if d.data.Session != committed {
		t.Fatal("navigation fallback undid a tab write completed after the read")
	}
	d.beginWorktreeNavigation()
	d.recordWorktreePublication("origin", nil)
	surviving := &c.WorktreeSession{WorktreeID: "surviving"}
	d.navigationFallback = &app.ActivatedProjects{Session: surviving}
	d.applyNavigation(&app.ActivatedProjects{Session: committed})
	if d.data.Session != surviving {
		t.Fatal("a stale navigation snapshot restored the removed Worktree")
	}
}

func TestWorktreeChoiceSupersedesPreviousNavigationBeforeAutosaveEnds(t *testing.T) {
	d := &desktop{
		data:        &app.ActivatedProjects{Session: &c.WorktreeSession{WorktreeID: "origin"}},
		preferences: &app.PreferenceStore{Current: app.Preferences{AutoSaveMode: "on-focus-change"}},
	}
	d.explorer.autoSave.busy = true
	previous := d.beginWorktreeNavigation()
	d.selectWorktree("destination")
	if previous() || d.explorer.autoSave.nextWorktree != "destination" {
		t.Fatal("the older destination could still commit during the newer selection's autosave")
	}
}

func TestChatNotificationRequiresWorktreeTarget(t *testing.T) {
	worktree := "22222222-2222-4222-8222-222222222222"
	thread := "11111111-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		id, worktree string
		valid        bool
	}{
		{"chat:" + thread + ":1:done", "", false},
		{"chat:v2:" + worktree + ":" + thread + ":1:done", worktree, true},
		{"chat:v2:invalid:" + thread + ":1:done", "", false},
		{"chat:v2:" + worktree + ":" + thread + ":1:unknown", "", false},
	} {
		target, ok := parseChatNotificationTarget(tc.id)
		if ok != tc.valid || ok && (target.worktreeID != tc.worktree || target.threadID != thread) {
			t.Errorf("notification %s resolved to %#v, valid=%t", tc.id, target, ok)
		}
	}
}

func TestNotificationMoveUsesOnlyCurrentOpenableOwner(t *testing.T) {
	archived := "2026-11-19"
	for _, tc := range []struct {
		name     string
		snapshot *c.ChatThreadSnapshot
		valid    bool
	}{
		{"moved", &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "destination"}}, true},
		{"archived", &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "destination", ArchivedAt: &archived}}, false},
		{"deleted", nil, false},
		{"unchanged", &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "thread", WorktreeID: "origin"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(_ context.Context, id string) (*c.ChatThreadSnapshot, error) {
				if id != "thread" {
					t.Fatal("ownership lookup did not use the notification Thread")
				}
				return tc.snapshot, nil
			}
			if got := readMovedNotificationChat(t.Context(), read, "thread", "origin"); (got != nil) != tc.valid {
				t.Fatalf("unexpected notification destination: %#v", got)
			}
		})
	}
}

func TestAcceptedArchiveDeletionConsumesItsConfirmation(t *testing.T) {
	a := c.ArchivedChat{Thread: c.ChatThread{ID: "first"}}
	b := c.ArchivedChat{Thread: c.ChatThread{ID: "second"}}
	s := archivedSettings{}
	s.requestDelete("first", []c.ArchivedChat{a})
	if rows := s.beginDelete(); len(rows) != 1 || rows[0].Thread.ID != a.Thread.ID || s.deleteOpen || !s.pending[a.Thread.ID] {
		t.Fatal("accepted deletion did not close its confirmation and reserve the target")
	}
	delete(s.pending, a.Thread.ID)
	if s.beginDelete() != nil {
		t.Fatal("completion allowed the accepted confirmation to submit again")
	}
	s.requestDelete("second", []c.ArchivedChat{b})
	if rows := s.beginDelete(); len(rows) != 1 || rows[0].Thread.ID != b.Thread.ID {
		t.Fatal("a new confirmation lost its distinct deletion target")
	}
}

func TestRepeatedSidebarClicksKeepTheActionShownToTheUser(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
	}
	commit := func() {
		t.Helper()
		for _, write := range d.worktreeWrites {
			d.data.Session, err = write.transform(d.data.Session)
			if err != nil {
				t.Fatal(err)
			}
		}
		d.worktreeWrites = nil
	}
	d.toggleWorktreeTool("file-explorer")
	d.toggleWorktreeTool("file-explorer")
	commit()
	if sidebar := d.data.Session.Sidebar; !sidebar.Visible || !containsTool(sidebar.OpenTools, "file-explorer") {
		t.Fatal("repeated Open Files clicks closed the tool")
	}
	d.setWorktreeSidebarVisibility(session.WorktreeID, !d.data.Session.Sidebar.Visible)
	d.setWorktreeSidebarVisibility(session.WorktreeID, !d.data.Session.Sidebar.Visible)
	commit()
	if sidebar := d.data.Session.Sidebar; sidebar.Visible || !containsTool(sidebar.OpenTools, "file-explorer") {
		t.Fatal("repeated Hide Sidebar clicks restored visibility or closed its tools")
	}
	d.setWorktreeSidebarVisibility(session.WorktreeID, !d.data.Session.Sidebar.Visible)
	d.setWorktreeSidebarVisibility(session.WorktreeID, !d.data.Session.Sidebar.Visible)
	commit()
	if !d.data.Session.Sidebar.Visible {
		t.Fatal("repeated Show Sidebar clicks hid it")
	}
	d.toggleWorktreeTool("file-explorer")
	d.toggleWorktreeTool("file-explorer")
	commit()
	if sidebar := d.data.Session.Sidebar; sidebar.Visible || containsTool(sidebar.OpenTools, "file-explorer") {
		t.Fatal("repeated Close Files clicks reopened the tool")
	}
}

// Close Tab acts on what the right Sidebar shows: a tool selected over a
// Terminal closes, and the hidden Terminal keeps its process. A file opened
// afterwards takes Close Tab back to the Tabs. Only with nothing left to close
// does it hide the window.
func TestCloseTabClosesTheSidebarToolTheUserSelected(t *testing.T) {
	now := "2026-11-26T00:00:00Z"
	terminal := &c.TerminalTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "shell", Kind: "terminal", Title: "Terminal", Status: "ready", CreatedAt: now},
		ActivePaneID:    "pane",
		Layout:          c.TerminalLayoutNode{Kind: "leaf", PaneID: "pane"},
		Panes:           []c.TerminalPaneConfig{{ID: "pane", Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}, CreatedAt: now}},
	}
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	if session, err = core.InsertWorktreeSidebarTab(session, terminal); err != nil {
		t.Fatal(err)
	}
	if session, err = core.ActivateWorktreeTab(session, terminal.ID); err != nil {
		t.Fatal(err)
	}
	d := &desktop{
		theme:            u.NewTheme(false, nil),
		data:             &app.ActivatedProjects{Session: session},
		worktreeInFlight: map[string]bool{session.WorktreeID: true},
	}
	commit := func() {
		t.Helper()
		for _, write := range d.worktreeWrites {
			if d.data.Session, err = write.transform(d.data.Session); err != nil {
				t.Fatal(err)
			}
		}
		d.worktreeWrites = nil
	}
	d.toggleWorktreeTool("file-explorer")
	commit()
	d.closeActiveTab()
	commit()
	if sidebar := d.data.Session.Sidebar; containsTool(sidebar.OpenTools, "file-explorer") {
		t.Fatal("Close Tab left the selected Files tool open")
	}
	if !worktreeHasTab(d.data.Session, terminal.ID) {
		t.Fatal("Close Tab ended the Terminal hidden behind Files")
	}
	d.toggleWorktreeTool("source-control")
	d.toggleWorktreeTool("file-explorer")
	commit()
	d.closeActiveTab()
	commit()
	d.closeActiveTab()
	commit()
	if sidebar := d.data.Session.Sidebar; containsTool(sidebar.OpenTools, "file-explorer") || containsTool(sidebar.OpenTools, "source-control") {
		t.Fatal("repeated Close Tab stopped at the tool shown in place of the closed one")
	}
	d.toggleWorktreeTool("file-explorer")
	commit()
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file", Kind: "file", Title: "main.go", Status: "ready", CreatedAt: now}, WorktreeID: "worktree", RelativePath: "main.go", ViewMode: "preview"}
	if d.data.Session, err = core.InsertWorktreeTab(d.data.Session, file, d.data.Session.FocusedGroupID); err != nil {
		t.Fatal(err)
	}
	if tool := activeSidebarTool(d.data.Session, d.focusedSidebarTool); tool != "" {
		t.Fatalf("Close Tab targets %s instead of the file opened after it", tool)
	}
	if !hasClosableTarget(d.data.Session, d.focusedSidebarTool) {
		t.Fatal("Close Tab would hide the window over a file it can close")
	}
	if blank, _ := core.CreateWorktreeSession("worktree"); hasClosableTarget(blank, focusedSidebarTool{}) {
		t.Fatal("Close Tab found something to close on an empty new-chat page instead of hiding the window")
	}
}

func TestProjectSubmissionSupersedesInFlightWorktreeNavigation(t *testing.T) {
	session, err := core.CreateWorktreeSession("created")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{}}
	d.sshAuth.controller = app.NewSSHAuthenticationController(t.Context(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
	earlier := d.beginWorktreeNavigation()
	project := d.beginProjectNavigation()
	if earlier() || !project() {
		t.Fatal("earlier Worktree read could still commit over the project")
	}
	d.finishProjectNavigation(project, &app.ActivatedProjects{Session: session}, nil)
	d.finishProjectNavigation(earlier, &app.ActivatedProjects{Session: &c.WorktreeSession{WorktreeID: "older"}}, nil)
	if d.sidebarNavigating || d.data.Session.WorktreeID != "created" {
		t.Fatal("creation did not preserve its newer selection")
	}
}

func TestUnavailableNotificationAppliesRemovalFallback(t *testing.T) {
	d := &desktop{
		data:               &app.ActivatedProjects{Session: &c.WorktreeSession{WorktreeID: "removed"}},
		navigationFallback: &app.ActivatedProjects{Session: &c.WorktreeSession{WorktreeID: "surviving"}},
	}
	d.sshAuth.controller = app.NewSSHAuthenticationController(context.Background(), d.client, func(f func()) { f() }, func() {}, d.tr.UserError)
	current := d.beginWorktreeNavigation()
	d.finishUnresolvedNotificationNavigation(current, nil)
	if d.data.Session.WorktreeID != "surviving" || d.sidebarNavigating || d.navigationFallback != nil {
		t.Fatal("unavailable notification left the removed Worktree visible")
	}
}

func TestExplorerOffersDownloadForSSHFiles(t *testing.T) {
	binding := "remote"
	d := desktop{data: &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{
		Worktrees:    []c.Worktree{{ID: "local"}, {ID: "ssh", BindingID: &binding}},
		HostBindings: &[]c.ProjectHostBinding{{ID: binding, Host: c.ExecutionHost{Kind: "ssh"}}},
	}}}}
	d.external.initialized = true

	for _, tc := range []struct {
		worktree string
		kind     string
		want     bool
	}{
		{"ssh", "file", true},
		{"local", "file", false},
		{"ssh", "directory", false},
		{"ssh", "symlink", false},
	} {
		entry := c.DirectoryEntry{Kind: tc.kind, RelativePath: "example"}
		actions := d.explorerActions(&explorerView{worktree: tc.worktree}, &entry)
		if offered := slices.ContainsFunc(actions, func(action u.ContextMenuAction) bool { return action.ID == "download" }); offered != tc.want {
			t.Errorf("download offered for %s %s = %t, want %t", tc.worktree, tc.kind, offered, tc.want)
		}
	}
}

func TestExplorerReopensFileAfterQueuedClose(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	file := &c.FileTab{
		WorktreeTabBase: c.WorktreeTabBase{ID: "existing", Kind: "file", Title: "file.txt", Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		WorktreeID:      session.WorktreeID, RelativePath: "file.txt", ViewMode: "preview",
	}
	session, err = core.InsertWorktreeTab(session, file, "")
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, worktreeInFlight: map[string]bool{session.WorktreeID: true}}
	d.closeFileTab(file)
	d.openExplorerFile(&explorerView{worktree: session.WorktreeID}, file.RelativePath)
	if len(d.worktreeWrites) != 2 || d.worktreeTabSelection[session.WorktreeID] != nil {
		t.Fatal("file open reused an ID already queued for removal")
	}
	closed, err := core.RemoveWorktreeTabFromSession(session, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := d.worktreeWrites[1].transform(closed)
	if err != nil || len(reopened.Tabs) != 1 {
		t.Fatalf("file did not reopen after close committed: %v", err)
	}
	got := reopened.Tabs[0].(*c.FileTab)
	if got.ID == file.ID || got.RelativePath != file.RelativePath || *reopened.ActiveTabID != got.ID {
		t.Fatal("reopen did not select a fresh tab for the same path")
	}
}

func TestChatMarkdownProjectsPersistedUTF16ReferencesOnlyInText(t *testing.T) {
	const input = "中文😀\n再见 @README.md `@README.md` [@README.md][doc] [second][]\n\n[doc]: /original\n[second]: /second"
	const token = "@README.md"
	var ranges []core.ChatInline
	for cursor := 0; cursor < len(input); {
		rel := strings.Index(input[cursor:], token)
		if rel < 0 {
			break
		}
		start := cursor + rel
		ranges = append(ranges, core.ChatInline{ContextID: "file", Start: core.UTF16Length(input[:start]), End: core.UTF16Length(input[:start+len(token)])})
		cursor = start + len(token)
	}
	document := core.ChatDocument{Contexts: []c.ChatFileContext{{ID: "file", Kind: "file", Label: "README.md", PathKind: "file"}}, Inline: ranges}
	var parser md.Parser
	doc, err := parser.ParseDocument(input)
	if err != nil {
		t.Fatal(err)
	}
	refs := markdownReferences(input, document.Encode())
	part := chatMarkdownPart{doc: doc}
	var linked, code, explicit, collapsed int
	for node := range doc.Root.FirstChild().Children() {
		switch node := node.(type) {
		case *ast.Text:
			markdownTextParts(part, node, refs, func(value string, ref *chatMarkdownReference) {
				if ref != nil {
					if ref.context == nil || ref.context.Label != "README.md" || value != token {
						t.Fatal("incorrect attachment")
					}
					linked++
				}
			})
		case *ast.CodeSpan:
			if doc.CodeSpan(node) != token {
				t.Fatal("inline code text changed")
			}
			code++
		case *ast.Link:
			switch markdownPlain(part, node) {
			case token:
				if node.Destination.Value(doc.Bytes) != "/original" {
					t.Fatal("explicit link target changed")
				}
				explicit++
			case "second":
				if node.Destination.Value(doc.Bytes) != "/second" {
					t.Fatal("collapsed reference no longer opens its target")
				}
				collapsed++
			}
		}
	}
	if linked != 1 || code != 1 || explicit != 1 || collapsed != 1 {
		t.Fatalf("chat references no longer preserve their ownership: %d %d %d %d", linked, code, explicit, collapsed)
	}
}

// Choosing Initialize must dispatch Claude's native command when its catalog advertises it as a Skill.
func TestClaudeComposerInitializeUsesProviderCommand(t *testing.T) {
	instance, model := "claude-selected", "model"
	thread := c.ChatThread{ID: "chat", WorktreeID: "worktree", ProviderInstanceID: &instance, ModelID: &model}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}, draft: app.NewChatDraftOwner(nil, thread)}
	d := &desktop{}
	d.data = &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "worktree"}}}}}
	d.chat.catalog = []c.ChatConfigurationProvider{{InstanceID: instance, Kind: "claude", Enabled: true, Snapshot: &c.ProviderSnapshot{Models: []c.ProviderModel{{ID: model}}}}}
	view.composerMenu.opened = true
	view.composerMenu.skills = []c.ChatResource{{Kind: "skill", Execution: "native", Name: "init", Invocation: "init"}}
	view.composerRich.editor.load("", nil)
	for _, action := range d.composerActions(view) {
		if action.id == "init" {
			action.selectItem()
			break
		}
	}
	if view.saveTimer != nil {
		view.saveTimer.Stop()
	}
	draft := view.draft.Snapshot()
	var metadata struct{ NativeCommand string }
	if strings.TrimSpace(draft.Text) != "/init" || json.Unmarshal(draft.Document, &metadata) != nil || metadata.NativeCommand != "init" {
		t.Fatalf("Initialize lost Claude's command: %q %s", draft.Text, draft.Document)
	}
}

// Accepting the first slash suggestion should invoke the name the user typed,
// even when an earlier catalog entry mentions it in the description.
func TestComposerSlashAcceptsBestNameMatch(t *testing.T) {
	const query = "/review"
	thread := c.ChatThread{ID: "chat", WorktreeID: "worktree"}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}, draft: app.NewChatDraftOwner(nil, thread)}
	view.draft.Set(query, nil)
	view.composerRich.editor.load(query, nil)
	menu := &view.composerMenu
	menu.opened, menu.trigger, menu.query, menu.end = true, '/', "review", len(query)
	menu.skills = []c.ChatResource{
		{Kind: "command", Name: "summarize", Description: "Summarize the code review"},
		{Kind: "skill", Name: "preview", Invocation: "preview"},
		{Kind: "skill", Name: "review-agent", Invocation: "review-agent"},
	}
	d := &desktop{}
	items := d.composerActions(view)
	if len(items) == 0 {
		t.Fatal("slash search hid a matching skill")
	}
	menu.syncSelection(items)
	items[menu.cursor].selectItem()
	if view.saveTimer != nil {
		view.saveTimer.Stop()
	}
	text := view.draft.Snapshot().Text
	if strings.TrimSpace(text) != "/review-agent" {
		t.Fatalf("accepting /review inserted %q", text)
	}
}

// Only the live reply may expose a private answer, including when a provider requests an editor.
func TestPrivateQuestionKeepsTypedAnswerOutOfClipboardAndDraft(t *testing.T) {
	thread := c.ChatThread{ID: "thread", Status: "running"}
	question := c.ChatActivity{ID: "question", RequestID: "request", Kind: "user-input", Status: "pending", Interaction: json.RawMessage(`{"questions":[{"id":"private","title":"Private answer","allowCustom":true,"secret":true,"multiline":true}]}`)}
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, PendingInteractions: []c.ChatActivity{question}}, draft: app.NewChatDraftOwner(nil, thread), saving: true}
	tester := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.chatInteraction(ctx, view, &question, 1, true, true) }, 640, 300)
	value := "private fixture"
	tester.Type(value)
	field, ok := tester.AccessByRole(n.RoleTextField, d.tr.ChatResponseCustomAnswer())
	if !ok || !field.Password || field.Value != "" {
		t.Fatal("private answer exposed by the editor")
	}
	tester.Command("selectAll")
	tester.Command("copy")
	if tester.Clipboard() == value || strings.Contains(string(view.draft.Snapshot().Document), value) {
		t.Fatal("private answer escaped its live request")
	}
	if view.questions[question.ID].Answers["private"].Custom != value {
		t.Fatal("masking discarded the live reply")
	}
}

// A partial plan remains readable, but exporting it would present incomplete work as final.
func TestChatPlanExportsOnlyCompletedDocuments(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	v := &chatView{}
	message := c.ChatMessage{ID: "p", Role: "assistant", ProposedPlan: true, Content: "# Proposal"}
	tester := n.NewTester(func(ctx *n.Context) { d.theme.Apply(ctx); d.chatPlanMessage(ctx, v, message, nil) }, 600, 250)
	for _, tc := range []struct {
		status                  string
		interrupted, exportable bool
	}{{"streaming", false, false}, {"failed", false, false}, {"done", true, false}, {"done", false, true}} {
		message.Status, message.Interrupted = tc.status, tc.interrupted
		tester.Frame()
		for _, label := range []string{d.tr.ChatResponseDownload(), d.tr.ChatResponseCopy()} {
			b, ok := tester.AccessByRole(n.RoleButton, label)
			if !ok || b.Disabled == tc.exportable {
				t.Fatalf("plan export availability incorrect for %s interrupted=%v", tc.status, tc.interrupted)
			}
		}
	}
}

// Reading a long Plan must leave the reader at the same place in the
// conversation when it closes, including when they were following the reply.
func TestChatPlanCollapseRestoresTimelinePosition(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		following bool
		travel    float32
	}{
		{name: "reader near the heading", travel: 280},
		{name: "reader deep in the plan", travel: 700},
		{name: "following latest reply", following: true, travel: 700},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "chat", Status: "idle"}, Execution: c.ChatExecutionHostHistory}
			for i := 1; i <= 12; i++ {
				snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: fmt.Sprint(i), Ordinal: i, Role: "user", Status: "done", Content: fmt.Sprintf("Earlier message %d", i)})
			}
			plan := c.ChatMessage{ID: "plan", Ordinal: 13, Role: "assistant", Status: "done", ProposedPlan: true, Content: "# Implementation plan" + strings.Repeat("\n\nReview each requested change and verify the result.", 55)}
			snapshot.Messages = append(snapshot.Messages, plan)
			view := &chatView{snapshot: snapshot}
			w := n.NewTester(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				d.chatTimeline(ctx, view, 0, 0, 0)
			}, 680, 600)
			w.Advance(800 * time.Millisecond)
			if !scenario.following {
				w.Scroll(330, 300, 0, -65)
				w.Advance(400 * time.Millisecond)
			}
			start := view.scroll.geometry.offset
			if err := w.Click(d.tr.ChatResponseExpandPlan()); err != nil {
				t.Fatal(err)
			}
			w.Advance(500 * time.Millisecond)
			w.Scroll(330, 320, 0, scenario.travel)
			w.Advance(500 * time.Millisecond)
			if view.scroll.geometry.offset < start+200 {
				t.Fatal("did not scroll into the expanded Plan")
			}
			if err := w.Click(d.tr.ChatResponseCollapsePlan()); err != nil {
				t.Fatal(err)
			}
			w.Advance(600 * time.Millisecond)
			if scenario.following {
				if view.scroll.held || !view.timeline.AtEnd() || view.reading.EndSpace() > 1 {
					t.Fatalf("closing the Plan lost the live edge or left blank scroll space: held=%t, atEnd=%t, space=%.1f", view.scroll.held, view.timeline.AtEnd(), view.reading.EndSpace())
				}
			} else if at := view.scroll.geometry.offset; at < start-2 || at > start+2 {
				t.Fatalf("closing the Plan moved the reader from %.1f to %.1f", start, at)
			}
		})
	}
}

// Reopening a failed plan must not report the historical failure as a new one.
func TestChatPlanFailureToastBelongsToTheFailedTurn(t *testing.T) {
	d := &desktop{tr: i18n.Translator{Locale: "en"}, toasts: u.NewToastStore(nil)}
	defer d.toasts.Close()
	thread := c.ChatThread{ID: "target", Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "implementation"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread}}
	thread.Status = "failed"
	snapshot := &c.ChatThreadSnapshot{Thread: thread, Messages: []c.ChatMessage{
		{Role: "user", LogicalTurnID: "implementation", Document: json.RawMessage(`{"sourcePlan":{"messageId":"proposal"}}`)},
	}}
	d.acceptChat(view, snapshot)
	d.acceptChat(view, snapshot)
	d.acceptChat(&chatView{}, snapshot)
	records := d.toasts.Snapshot()
	if len(records) != 1 || records[0].Title != d.tr.PlanUiImplementationFailed() {
		t.Fatal("expected one live plan failure notification")
	}
}

// Dismissing the scope menu must not answer the provider. Keyboard approval
// grants one request only; broader permissions require an explicit selection.
func TestApprovalKeyboardPreservesDecisionScope(t *testing.T) {
	d := desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "zh-CN"}}
	activity := c.ChatActivity{ID: "one", RequestID: "request", Interaction: json.RawMessage(`{"options":[{"id":"acceptForSession","label":"acceptForSession"},{"id":"option:2","label":"allowRule","scope":"printf"},{"id":"decline","label":"decline"},{"id":"accept","label":"accept"}]}`)}
	var decisions []string
	focus := true
	w := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		panel := n.Column(ctx).FillWidth()
		panel.Children(func() {
			d.chatApprovalCard(ctx, panel, activity, 1, false, false, focus, func(id string) { decisions = append(decisions, id) })
		})
		focus = false
	}, 640, 400)
	w.Key(0, n.KeyEnter)
	w.Key(0, n.KeyEscape)
	if !slices.Equal(decisions, []string{"accept", "decline"}) {
		t.Fatal("wrong keyboard decision", decisions)
	}
	if err := w.Click(d.tr.CommonMoreActions()); err != nil {
		t.Fatal(err)
	}
	w.Key(0, n.KeyEscape)
	if len(decisions) != 2 {
		t.Fatal("closing scope menu answered approval", decisions)
	}
	if err := w.Click(d.tr.CommonMoreActions()); err != nil {
		t.Fatal(err)
	}
	if err := w.Click(d.tr.ChatResponseAllowRule()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(decisions, []string{"accept", "decline", "option:2"}) {
		t.Fatal("wrong provider rule", decisions)
	}
}

func TestAgentDetailBurstKeepsMissingHistoryReachable(t *testing.T) {
	page := func(from, to int, older bool) (*c.ChatAgentDetail, []agentRow) {
		start, end := fmt.Sprint(from), fmt.Sprint(to)
		d := &c.ChatAgentDetail{Page: c.ChatAgentPage{StartCursor: &start, EndCursor: &end, HasOlder: older}}
		var rows []agentRow
		for i := from; i <= to; i++ {
			rows = append(rows, agentRow{id: fmt.Sprint(i), ordinal: i})
		}
		return d, rows
	}
	var pane agentPane
	initial, rows := page(1, 100, false)
	pane.applyPage(initial, rows, false)
	tail, rows := page(151, 250, true)
	pane.applyPage(tail, rows, false)
	if !pane.detail.Page.HasOlder || *pane.detail.Page.StartCursor != "151" {
		t.Fatal("refresh hid the missing page")
	}
	middle, rows := page(51, 150, true)
	pane.applyPage(middle, rows, true)
	first, rows := page(1, 50, false)
	pane.applyPage(first, rows, true)
	if len(pane.rows) != 250 || *pane.detail.Page.EndCursor != "250" {
		t.Fatal("loading earlier pages lost the tail")
	}
	for i, row := range pane.rows {
		if row.ordinal != i+1 {
			t.Fatal("noncontiguous history", i, row)
		}
	}
}

// Imported image-only assistant messages must expose the attachment in the transcript.
func TestAssistantImageOnlyReplyExposesAttachment(t *testing.T) {
	d := desktop{theme: u.NewTheme(false, nil)}
	view := chatView{}
	message := c.ChatMessage{ID: "reply", ThreadID: "chat", Role: "assistant", Stream: "assistant", Status: "done", Document: json.RawMessage(`{"images":[{"id":"plot","name":"plot.png","mimeType":"image/png"}]}`)}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatMessage(ctx, &view, message, nil, func() {})
	}, 640, 300)
	tester.Frame()
	if _, ok := tester.AccessByRole(n.RoleButton, "plot.png"); !ok {
		t.Fatal("image-only assistant reply has no attachment preview control")
	}
}

func TestChatMarkdownCannotNavigateToAnElidedPath(t *testing.T) {
	root := t.TempDir()
	for _, value := range []string{
		"/Users/jon/...", "/Users/jon/…", "./src/.../main.go:12", "file:///tmp/%E2%80%A6/main.go#L3",
		"./src/main…", "./src/main…/", "./src/main.../",
		"src…/../README.md", root + "/src…/../README.md", "./src.../README.md",
	} {
		if target, ok := resolveChatPath(value, root, true); ok {
			t.Errorf("%q unexpectedly resolves to %q", value, target.full)
		}
	}
	for _, value := range []string{"./src/main.go:12", "./src/.config", "./src/a...b.go", "./src/main/", root + "/src/../README.md"} {
		if _, ok := resolveChatPath(value, root, true); !ok {
			t.Errorf("complete path %q was rejected", value)
		}
	}
}

func TestSearchPathChipOpensSearchedFileWhenWorktreeHasSameName(t *testing.T) {
	root := t.TempDir()
	external := filepath.Join(t.TempDir(), "memory notes", "MEMORY.md")
	query := "Tourvia|tour|旅"
	for _, scenario := range []struct{ command, want string }{
		{"rg -r MEMORY.md '" + query + "' '" + external + "'", external},
		{"rg -nrMEMORY.md -E utf-8 '" + query + "' '" + external + "'", external},
		{"grep -rET '" + query + "' '" + external + "'", external},
		{"rg -m20 '" + query + "' '" + external + "'", external},
		{"rg -nm20 -e'" + query + "' -C2 -g'*.md' '" + external + "'", external},
		{"rg -n -m 20 '" + query + "' '" + external + "'", external},
		{"rg -n '" + query + "' -i '" + external + "'", external},
		{"rg -e '" + query + "' --glob MEMORY.md -- '" + external + "'", external},
		{"rg -n '" + query + "' MEMORY.md", filepath.Join(root, "tools", "MEMORY.md")},
		{"rg -n '" + query + "' " + filepath.Join("docs", "MEMORY.md"), filepath.Join(root, "tools", "docs", "MEMORY.md")},
	} {
		action := chatCommandAction{Type: "search", Query: query, Path: "MEMORY.md", Command: scenario.command}
		target, ok := resolveChatPath(chatSearchPath(action, filepath.Join(root, "tools")), root, false)
		if !ok || target.full != scenario.want {
			t.Fatalf("%s resolved to %q, want %q", scenario.command, target.full, scenario.want)
		}
	}
}

func TestDirectoryListingTargetsCommandWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "apps", "web")
	for _, operand := range []string{"", ".", "src", filepath.Join(root, "docs")} {
		want := operand
		if !filepath.IsAbs(want) {
			want = filepath.Join(cwd, want)
		}
		target, ok := resolveChatPath(chatListingPath(operand, cwd), root, false)
		if !ok || target.full != want {
			t.Errorf("listing %q in %q opens %q, want %q", operand, cwd, target.full, want)
		}
	}
}

func TestSearchDirectoryOpensFindRootInsteadOfNameFilter(t *testing.T) {
	cwd := t.TempDir()
	action := chatCommandAction{Type: "search", Command: "find apps packages -name AGENTS.md -o -name package.json", Query: "AGENTS.md", Path: "apps"}
	if got := chatSearchPath(action, cwd); got != filepath.Join(cwd, "apps") {
		t.Fatalf("search root: %q", got)
	}
	action.Path = "AGENTS.md"
	if got := chatSearchPath(action, cwd); got != "" {
		t.Fatalf("name filter offered as a path: %q", got)
	}
}

func TestAmbiguousSearchDoesNotOfferAnUnrelatedFile(t *testing.T) {
	for _, command := range []string{
		"", "rg needle alias/../MEMORY.md", "rg needle /docs/alias/../MEMORY.md",
		"rg needle -g MEMORY.md /tmp/other", "rg needle /first/MEMORY.md /second/MEMORY.md",
		`rg needle "$HOME/MEMORY.md"`, "rg needle -i /other/MEMORY.md | head",
	} {
		if path := chatSearchPath(chatCommandAction{Path: "MEMORY.md", Query: "needle", Command: command}, t.TempDir()); path != "" {
			t.Errorf("%q offered %q", command, path)
		}
	}
}

func TestChatPathClickBelongsToPresentedTabDuringSelectionWrite(t *testing.T) {
	session, err := core.CreateWorktreeSession("worktree")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		tab := &c.ChatTab{WorktreeTabBase: c.WorktreeTabBase{ID: id, Kind: "chat", Title: id, Status: "ready", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}, ThreadID: id, WorktreeID: session.WorktreeID}
		session, err = core.InsertWorktreeTab(session, tab, session.FocusedGroupID)
		if err != nil {
			t.Fatal(err)
		}
	}
	first, second := "first", "second"
	session, err = core.ActivateWorktreeTab(session, first)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktop{data: &app.ActivatedProjects{Session: session}, worktreeTabSelection: map[string]*string{session.WorktreeID: &second}}
	visible := d.beginChatPathOpen(session.WorktreeID, true)
	if visible == nil || !visible() {
		t.Fatal("newly visible Chat lost its click before selection was saved")
	}
	d.data.Session, err = core.ActivateWorktreeTab(session, second)
	if err != nil {
		t.Fatal(err)
	}
	delete(d.worktreeTabSelection, session.WorktreeID)
	if !visible() {
		t.Fatal("persisting the selection discarded the pending click")
	}
	latest := d.beginChatPathOpen(session.WorktreeID, true)
	if visible() || latest == nil || !latest() {
		t.Fatal("an earlier directory lookup can overwrite the latest selection")
	}
	visible = latest
	d.worktreeTabSelection[session.WorktreeID] = &first
	if visible() {
		t.Fatal("a pending click could navigate a different Chat")
	}
}

func TestSearchResultRemainsAvailableAfterCachedDirectoryMiss(t *testing.T) {
	root := t.TempDir()
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, data: &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "work", Path: root}}}}}}
	d.chat.linkDirectories = map[[2]string]*chatDirectoryInfo{{"work", ""}: {kinds: map[string]string{}, expires: time.Now().Add(time.Minute)}}
	name := "created.md"
	target := filepath.Join(root, name)
	if err := os.WriteFile(target, []byte("search result"), 0600); err != nil {
		t.Fatal(err)
	}
	view := n.NewTester(func(ctx *n.Context) { d.chatPathChip(ctx, "work", name, "search") }, 480, 160)
	view.Frame()
	view.Frame()
	link, ok := view.AccessByRole(n.RoleLink, d.tr.ChatResponseOpenFilePath(target))
	if !ok || link.Disabled {
		t.Fatal("cached listing prevented opening a newly created search result")
	}
}

// Concurrent work retains its call identity even when replay delivers a late
// start. A surviving call or a pending request owns the visible progress.
func TestConcurrentToolsOwnTurnProgress(t *testing.T) {
	d := desktop{tr: i18n.Translator{Locale: "en"}}
	for _, first := range []int{0, 1} {
		s := c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "running"}}}
		for i, id := range []string{"A", "B"} {
			s.Activities = append(s.Activities, c.ChatActivity{ID: id, ItemID: id, ToolCallID: id, TurnID: "turn", Kind: "tool", Status: "running", Title: id, Ordinal: i + 1})
		}
		check := func(want string, live, thinking, exception bool) {
			t.Helper()
			rows := projectChatTurnRows(&s, chatTimelineEntries(&s), false)
			if slices.ContainsFunc(rows, func(row chatTurnRow) bool { return row.kind == "thinking" }) != thinking {
				t.Fatalf("unexpected thinking state for %s", want)
			}
			for _, row := range rows {
				if row.kind == "tools" {
					label, _, outcome, moving := d.chatToolGroupHeader(row)
					if len(row.members) != 2 || row.members[0].entry.activity.ToolCallID != "A" || !strings.Contains(label, want) || moving != live || (outcome != "") != exception {
						t.Fatalf("incorrect group for %s: %s (%s), live=%v, members=%d", want, label, outcome, moving, len(row.members))
					}
					return
				}
			}
			t.Fatal("missing tool group")
		}
		check("B", true, false, false)
		stage := &c.ChatToolPhase{ID: "stage", Summary: "Checking files", Past: "Checked files"}
		s.Activities[0].Phase, s.Activities[1].Phase = stage, stage
		check(stage.Summary, true, false, false)
		s.Execution = c.ChatExecutionHostHistory
		check("", false, false, false)
		s.Execution = ""
		s.Activities[0].Phase, s.Activities[1].Phase = nil, nil
		s.Activities[first].Status = "failed"
		stale := s.Activities[first]
		stale.ID += ":late"
		stale.Ordinal = 3
		stale.Status = "running"
		s.Activities = append(s.Activities, stale)
		remaining := &s.Activities[1-first]
		check(remaining.ID, true, false, false)
		s.PendingInteractions = []c.ChatActivity{{Kind: "approval", ItemID: remaining.ID, TurnID: "turn", Status: "pending"}}
		check(d.tr.NavigationAgentActivityWaitingPermission(), false, false, false)
		s.PendingInteractions = nil
		remaining.Status = "done"
		// Only a summary covering these exact invocations may replace their header.
		s.Activities[0].GroupSummary = &c.ChatToolGroupSummary{Title: "Inspected inputs", CallIDs: []string{"B", "A"}}
		check("Inspected inputs", false, true, false)
		s.Activities[0].GroupSummary.CallIDs = []string{"A", "elsewhere"}
		for _, row := range projectChatTurnRows(&s, chatTimelineEntries(&s), false) {
			if row.kind == "tools" {
				label, _, _, _ := d.chatToolGroupHeader(row)
				if label == "Inspected inputs" {
					t.Fatal("summary attributed to the wrong calls")
				}
			}
		}
		check("", false, true, false)
		s.Messages = []c.ChatMessage{{ID: "reply", TurnID: "turn", Ordinal: 4, Role: "assistant", Stream: "assistant", Status: "streaming", Content: "Answer"}}
		check("", false, false, false)
		s.Activities[0].Phase, s.Activities[1].Phase = stage, stage
		check(stage.Past, false, false, false)
	}
}

// A completion after another user message still updates the tool in its original segment.
func TestChatDirectMessageSeparatesLiveAndSettledToolWork(t *testing.T) {
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "running", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "running"}},
		Messages: []c.ChatMessage{
			{ID: "first", TurnID: "turn", Role: "user", Status: "done", Ordinal: 1},
			{ID: "direct", LogicalTurnID: "turn", Role: "user", Direct: true, Status: "pending", Ordinal: 3},
		},
		Activities: []c.ChatActivity{
			{ID: "tool-a", ToolCallID: "a", TurnID: "turn", Kind: "tool", Status: "running", Ordinal: 2},
			{ID: "tool-b", ToolCallID: "b", TurnID: "turn", Kind: "tool", Status: "running", Ordinal: 4},
		},
	}
	check := func(settled bool) {
		t.Helper()
		var order []string
		var walk func(chatTurnRow)
		walk = func(row chatTurnRow) {
			if row.kind == "tools" {
				if len(row.members) != 1 {
					t.Fatalf("group spans the message: %+v", row.members)
				}
				call := row.members[0].entry.activity
				if settled && call.Status != "done" {
					t.Fatalf("late completion was lost: %+v", call)
				}
				order = append(order, call.ToolCallID)
				return
			}
			if row.entry != nil && row.entry.message != nil && row.entry.message.ID == "direct" {
				order = append(order, "direct")
			}
			for _, member := range row.members {
				walk(member)
			}
		}
		for _, row := range projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false) {
			walk(row)
		}
		if !slices.Equal(order, []string{"a", "direct", "b"}) {
			t.Fatalf("tool calls moved across the user message: %v", order)
		}
	}
	check(false)
	snapshot.Thread.Status, snapshot.Thread.LatestTurn.State = "idle", "done"
	snapshot.Messages[1].Status = "done"
	snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: "final", TurnID: "turn", Role: "assistant", Status: "done", Content: "Answer", Ordinal: 6})
	snapshot.Activities[1].Status = "done"
	done := snapshot.Activities[0]
	done.ID, done.Status, done.Ordinal = "tool-a-completed", "done", 5
	snapshot.Activities = append(snapshot.Activities, done)
	check(true)
	// The same bubble can become the first message of the next native turn
	// without merging the previous turn’s late tool calls across it.
	snapshot.Messages[1].LogicalTurnID = "next-turn"
	check(true)
}

// User navigation is required to advertise unseen replies. Reserved layout
// space cannot make already visible content look unread.
func TestChatTimelineReturnButtonRequiresUnseenContent(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	active := "current"
	view := &chatView{snapshot: &c.ChatThreadSnapshot{
		Thread:    c.ChatThread{ID: "chat", Status: "running", ActiveTurnID: &active},
		Execution: c.ChatExecutionHostHistory,
	}}
	for i := 1; i <= 24; i++ {
		view.snapshot.Messages = append(view.snapshot.Messages, c.ChatMessage{
			ID: fmt.Sprint(i), Role: "user", Content: fmt.Sprintf("Earlier prompt %d", i), Ordinal: i,
		})
	}
	prompt := c.ChatMessage{ID: "current-prompt", TurnID: active, Role: "user", Content: "Latest question", Ordinal: 25}
	reply := c.ChatMessage{ID: "current-reply", TurnID: active, Role: "assistant", Content: "Short reply", Status: "streaming", Ordinal: 26}
	progress := c.ChatMessage{ID: "progress", TurnID: active, Role: "assistant", Phase: "commentary", Status: "done",
		Content: "Temporary detail" + strings.Repeat("\n\nOne more paragraph", 5), Ordinal: 27}
	view.snapshot.Messages = append(view.snapshot.Messages, prompt, reply, progress)
	tester := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 70, 20)
	}, 1000, 600, n.TesterOptions{Preferences: n.Preferences{ScrollbarMode: n.ScrollbarAlways}})
	tester.Frame()
	button := func() bool {
		_, visible := tester.AccessByRole(n.RoleButton, d.tr.ChatScrollToBottom())
		return visible
	}
	next := *view.snapshot
	next.Messages = slices.Clone(next.Messages[:len(next.Messages)-1])
	view.snapshot = &next
	tester.Frame()
	if reserve := view.reading.EndSpace(); reserve < 280 || button() {
		t.Fatalf("content reflow advertised the reserved space below the reply: reserve %.1f, button %t", reserve, button())
	}
	initial, ok := tester.Find(prompt.Content)
	if !ok {
		t.Fatal("the current prompt is unavailable")
	}
	grown := next
	grown.Messages = slices.Clone(next.Messages)
	grown.Messages[len(grown.Messages)-1].Content += "\n\nA short addition"
	view.snapshot = &grown
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if current, ok := tester.Find(prompt.Content); !ok || current.Y < initial.Y-1 || current.Y > initial.Y+1 {
		t.Fatalf("a short streaming reply moved the reading position before filling the available space: %.1f → %.1f, found=%t, gap=%.1f", initial.Y, current.Y, ok, view.scroll.geometry.contentGap())
	}
	tester.Scroll(330, 220, 0, -140)
	tester.Advance(100 * time.Millisecond)
	if button() || view.scroll.geometry.contentGap() > 0 {
		t.Fatal("upward scrolling advertised a reply that was still completely visible")
	}
	tester.Scroll(330, 220, 0, -300)
	tester.Advance(100 * time.Millisecond)
	if !button() {
		t.Fatal("unseen reply below an upward-scrolled viewport has no return action")
	}
	if err := tester.Click(d.tr.ChatScrollToBottom()); err != nil {
		t.Fatal(err)
	}
	if button() || view.scroll.geometry.contentGap() > 1 {
		t.Fatal("return action did not restore the latest transcript position")
	}
	tester.Press(994, 590)
	tester.Move(994, 400)
	tester.Release(994, 400)
	tester.Advance(100 * time.Millisecond)
	if !button() {
		t.Fatal("dragging the native scrollbar up did not advertise unseen content")
	}
	if err := tester.Click(d.tr.ChatScrollToBottom()); err != nil {
		t.Fatal(err)
	}
	tester.Wheel(330, 220, 0, -180)
	for range 16 {
		tester.Advance(16 * time.Millisecond)
	}
	if !button() {
		t.Fatal("wheel navigation did not advertise unseen content")
	}
	if err := tester.Click(d.tr.ChatScrollToBottom()); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, n.KeyPageUp)
	tester.Advance(100 * time.Millisecond)
	if !button() {
		t.Fatal("keyboard navigation did not advertise unseen content")
	}
	if err := tester.Click(d.tr.ChatScrollToBottom()); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click(d.tr.ChatTimelineQuestion("1")); err != nil {
		t.Fatal(err)
	}
	for range 25 {
		tester.Advance(16 * time.Millisecond)
	}
	if !button() {
		t.Fatal("minimap jump did not advertise unseen content")
	}
}

// A newly admitted prompt stays at its natural position until the viewport
// must actually scroll to show it. A reader already in older history keeps it.
func TestChatTimelineRevealsSubmittedPromptOnlyAsNeeded(t *testing.T) {
	for _, scenario := range []struct {
		name, input, terminal  string
		history, height        int
		browse, queued, direct bool
	}{
		{name: "short", input: "new prompt", height: 510},
		{name: "clipped", input: "new prompt", history: 24, height: 510, queued: true},
		{name: "taller than viewport", input: strings.Repeat("long prompt text ", 35), history: 24, height: 105, direct: true},
		{name: "oversized then failed", input: strings.Repeat("long prompt text ", 35), history: 24, height: 105, direct: true, terminal: "turn.failed"},
		{name: "oversized then stopped", input: strings.Repeat("long prompt text ", 35), history: 24, height: 105, direct: true, terminal: "chat.turn.stopped"},
		{name: "reading earlier", input: "new prompt", history: 24, height: 510, browse: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			thread := c.ChatThread{ID: "chat", Status: "idle"}
			if scenario.direct {
				thread.Status = "running"
			}
			snapshot := &c.ChatThreadSnapshot{Thread: thread, Execution: c.ChatExecutionHostHistory}
			for i := 1; i <= scenario.history; i++ {
				snapshot.Messages = append(snapshot.Messages, c.ChatMessage{ID: fmt.Sprint(i), Role: "user", Content: fmt.Sprintf("Earlier prompt %d", i), Ordinal: i})
			}
			view := &chatView{snapshot: snapshot}
			tester := n.NewTester(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				d.chatTimeline(ctx, view, 0, 30, 20)
			}, 660, scenario.height)
			tester.Frame()
			if scenario.browse {
				tester.Scroll(310, 180, 0, -210)
				tester.Advance(100 * time.Millisecond)
			}
			previousOffset := view.scroll.geometry.offset
			next := *snapshot
			const id = "sent"
			next.Messages = append(slices.Clone(snapshot.Messages), c.ChatMessage{ID: id, Role: "user", LogicalTurnID: "sent-turn", Source: "user", Direct: scenario.direct, Status: "pending", Content: scenario.input, Ordinal: scenario.history + 1})
			if scenario.queued {
				view.snapshot.Thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{MessageID: id}}}
				d.acceptChat(view, &next)
			} else {
				view.pendingSendID = id
				if !scenario.direct {
					view.beforeSend = snapshot
				}
				d.acceptChat(view, &next)
			}
			tester.Frame()
			tester.Advance(100 * time.Millisecond)
			g := view.scroll.geometry
			if scenario.browse || scenario.history == 0 {
				if g.offset < previousOffset-1 || g.offset > previousOffset+1 {
					t.Fatalf("send moved an already suitable viewport from %.2f to %.2f", previousOffset, g.offset)
				}
				return
			}
			row := chatTimelineMessageRow(view.timelineProjection(), id)
			want := max(g.rowTop(row+1)-g.height, 0)
			if g.rowTop(row+1)-g.rowTop(row) > g.height {
				want = g.rowTop(row)
			}
			if row < 0 || !g.ready || g.offset < want-1 || g.offset > want+1 {
				t.Fatalf("prompt not revealed with minimum movement: row=%d offset=%.1f want=%.1f", row, g.offset, want)
			}
			if scenario.terminal != "" {
				final := next
				final.Thread.Status = "failed"
				activity := c.ChatActivity{ID: "terminal", LogicalTurnID: "sent-turn", EventType: scenario.terminal, Kind: "error", Status: "failed", Ordinal: scenario.history + 2}
				label := d.tr.ChatFailureReply()
				if scenario.terminal == "chat.turn.stopped" {
					final.Thread.Status = "interrupted"
					activity.Kind, activity.Status = "status", "done"
					activity.Payload = map[string]any{"durationMs": float64(1500)}
					label = d.tr.ChatStoppedAfter(chatTurnDuration(1500*time.Millisecond, false))
				}
				final.Activities = []c.ChatActivity{activity}
				d.acceptChat(view, &final)
				tester.Frame()
				status, ok := tester.AccessByRole(n.RoleStatus, label)
				if !ok || status.Bounds.Y < 0 || status.Bounds.Y+status.Bounds.H > float32(scenario.height-30) {
					t.Fatalf("terminal status %q stayed outside the transcript viewport: %+v", label, status.Bounds)
				}
				return
			}
			if g.rowTop(row+1)-g.rowTop(row) > g.height {
				reply := next
				reply.Messages = append(slices.Clone(next.Messages), c.ChatMessage{
					ID: "reply", Role: "assistant", Status: "streaming", Content: "The reply has arrived.", Ordinal: scenario.history + 2,
				})
				d.acceptChat(view, &reply)
				tester.Frame()
				for range 60 {
					tester.Advance(16 * time.Millisecond)
				}
				if !tester.HasText("The reply has arrived.") || view.scroll.geometry.offset <= want || view.scroll.geometry.contentGap() > 1 {
					t.Fatal("the first reply did not take over scrolling after the oversized prompt")
				}
			}
		})
	}
}

// Holding a text selection must not move its anchor or permanently stop following.
func TestChatTimelineResumesFollowingAfterSelectionUnlessReaderScrolled(t *testing.T) {
	for _, upward := range []bool{false, true} {
		t.Run(fmt.Sprintf("scrolledUp=%t", upward), func(t *testing.T) {
			d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
			turn := "active"
			snapshot := &c.ChatThreadSnapshot{
				Thread:    c.ChatThread{ID: "chat", Status: "running", ActiveTurnID: &turn},
				Execution: c.ChatExecutionHostHistory,
			}
			for i := 1; i <= 20; i++ {
				snapshot.Messages = append(snapshot.Messages, c.ChatMessage{
					ID: fmt.Sprint(i), Role: "user", Content: fmt.Sprintf("Earlier prompt %d", i), Ordinal: i,
				})
			}
			const firstLine = "Select part of this reply."
			snapshot.Messages = append(snapshot.Messages, c.ChatMessage{
				ID: "reply", Role: "assistant", LogicalTurnID: turn, Status: "streaming", Ordinal: 21, Content: firstLine,
			})
			view := &chatView{snapshot: snapshot}
			tester := n.NewTester(func(ctx *n.Context) {
				d.theme.Apply(ctx)
				d.chatTimeline(ctx, view, 0, 30, 20)
			}, 660, 510)
			box, ok := tester.Find(firstLine)
			if !ok {
				t.Fatal("the streaming reply was not visible")
			}
			x, y := box.X+2, box.Y+box.H/2
			tester.Press(x, y)
			tester.Move(x+45, y)
			if upward {
				tester.Scroll(x+45, y, 0, -140)
			}
			beforeRow, beforeInset, ready := view.timeline.ScrollAnchor()
			if !ready {
				t.Fatal("the transcript has no reading anchor")
			}
			assertAnchor := func() {
				t.Helper()
				row, inset, _ := view.timeline.ScrollAnchor()
				if row != beforeRow || inset < beforeInset-1 || inset > beforeInset+1 {
					t.Fatalf("the reading anchor moved from row %d + %.1f DIP to row %d + %.1f DIP", beforeRow, beforeInset, row, inset)
				}
			}
			grown := *snapshot
			grown.Messages = slices.Clone(snapshot.Messages)
			grown.Messages[20].Content += strings.Repeat("\n\nMore streaming reply text.", 7)
			d.acceptChat(view, &grown)
			tester.Frame()
			for range 20 {
				tester.Advance(16 * time.Millisecond)
			}
			assertAnchor()
			if view.scroll.geometry.contentGap() <= 100 {
				t.Fatal("the streaming reply did not grow past the viewport")
			}
			tester.Release(x+45, y)
			for range 140 {
				tester.Advance(16 * time.Millisecond)
			}
			if upward {
				assertAnchor()
			} else if view.scroll.geometry.contentGap() > 1 {
				t.Fatalf("releasing the selection left %.1f DIP of the reply clipped", view.scroll.geometry.contentGap())
			}
		})
	}
}

func TestChatTimelineKeepsReadingAnchorWhileStreamingAndScrolling(t *testing.T) {
	const threadID, worktreeID, active = "thread", "worktree", "active"
	snapshot := &c.ChatThreadSnapshot{SnapshotSequence: 1, Thread: c.ChatThread{
		ID: threadID, WorktreeID: worktreeID, Status: "running",
		LatestTurn: &c.ChatLatestTurn{TurnID: active, State: "running", RequestedAt: "2026-12-01T00:00:00Z"},
	}}
	for i := range 20 {
		id := fmt.Sprintf("turn-%d", i)
		snapshot.Messages = append(snapshot.Messages,
			c.ChatMessage{ID: id + "-prompt", TurnID: id, Role: "user", Content: "Earlier question " + id, Ordinal: 3*i + 1},
			c.ChatMessage{ID: id + "-answer", TurnID: id, Role: "assistant", Status: "done", Content: "Earlier answer " + id, Ordinal: 3*i + 2})
		snapshot.Activities = append(snapshot.Activities, c.ChatActivity{ID: id + "-diff", TurnID: id,
			Ordinal: 3*i + 3, EventType: c.ChatTurnDiffUpdated, Payload: map[string]any{"fileCount": 0}})
	}
	reply := c.ChatMessage{ID: "reply", ThreadID: threadID, TurnID: active, Role: "assistant", Status: "streaming", Content: "First paragraph", Ordinal: 62}
	snapshot.Messages = append(snapshot.Messages,
		c.ChatMessage{ID: "prompt", TurnID: active, Role: "user", Content: "The latest question", Ordinal: 61}, reply)

	fixture := func() (*desktop, *chatView, *n.Tester) {
		d := &desktop{data: &app.ActivatedProjects{}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
		view := &chatView{snapshot: snapshot}
		tester := n.NewTesterWith(func(ctx *n.Context) {
			d.theme.Apply(ctx)
			d.chatTimeline(ctx, view, 0, 36, 20)
		}, 680, 500, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
		return d, view, tester
	}
	d, live, liveUI := fixture()
	_, idle, idleUI := fixture()
	anchor := func(view *chatView) (string, float64) {
		t.Helper()
		row, offset, ready := view.timeline.ScrollAnchor()
		if !ready || row < 0 || row >= len(view.projection.rows) {
			t.Fatalf("reading position was not measured: row %d", row)
		}
		return view.projection.rows[row].id, offset
	}
	scroll := func(tester *n.Tester, distance float32) {
		tester.Scroll(300, 220, 0, distance)
		tester.Advance(16 * time.Millisecond)
	}
	initial, _ := anchor(live)
	scroll(liveUI, -250)
	scroll(idleUI, -250)
	reader, _ := anchor(live)
	if initial == reader {
		t.Fatal("the test did not scroll away from the live Turn")
	}

	for i := range 4 {
		base := live.snapshot.SnapshotSequence
		reply.Content += strings.Repeat(fmt.Sprintf("\n\nStreaming chunk %d adds another line.", i), 3)
		if !d.acceptChatUpdate(live, &c.ChatUpdatedEvent{
			Thread: snapshot.Thread, ThreadID: threadID, WorktreeID: worktreeID, BaseSequence: &base,
			Sequence: base + 1, Messages: []c.ChatMessage{reply},
		}) {
			t.Fatal("the simulated Runtime stream lost a committed delta")
		}
		scroll(liveUI, -95)
		scroll(idleUI, -95)
		liveID, liveOffset := anchor(live)
		idleID, idleOffset := anchor(idle)
		if liveID != idleID || liveOffset < idleOffset-1 || liveOffset > idleOffset+1 {
			t.Fatalf("streaming changed the scroll result from %s + %.1f DIP to %s + %.1f DIP", idleID, idleOffset, liveID, liveOffset)
		}
	}
	if len(live.projection.turns) < 2 || live.snapshot.Messages[len(live.snapshot.Messages)-1].Content != reply.Content {
		t.Fatal("the test did not exercise the incremental timeline with the newest reply")
	}
}

// The last detached page must still offer a path back to the live transcript.
func TestChatTimelineReturnsFromLastHistoryPage(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	thread := c.ChatThread{ID: "chat"}
	old := c.ChatMessage{ID: "old", Role: "user", Content: "Earlier prompt", Ordinal: 1}
	latest := c.ChatMessage{ID: "latest", Role: "user", Content: "Latest prompt", Ordinal: 2}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{Thread: thread, Execution: c.ChatExecutionHostHistory, Messages: []c.ChatMessage{latest}}}
	view.minimap.window = &chatHistoryWindow{snapshot: &c.ChatThreadSnapshot{
		Thread: thread, Execution: c.ChatExecutionHostHistory, Messages: []c.ChatMessage{old},
	}}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 30, 20)
	}, 660, 510)
	if err := tester.Click(d.tr.ChatScrollToBottom()); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText(latest.Content) || view.minimap.window != nil {
		t.Fatal("returning from the last historical page did not show the live transcript")
	}
}

// Once a failed message remains in the transcript, its receipt survives the
// transient toast and stays discoverable without adding visible footer text.
func TestChatTimelineShowsFailureAsAnAccessibleIcon(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "zh-CN"}}
	view := &chatView{snapshot: &c.ChatThreadSnapshot{
		Thread: c.ChatThread{ID: "chat"}, Execution: c.ChatExecutionHostHistory,
		Messages: []c.ChatMessage{{ID: "send", Role: "user", Content: "你好", Direct: true, Status: "failed", Ordinal: 1}},
	}}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 30, 20)
	}, 660, 510)
	label := d.tr.ChatFailureUnsent()
	if _, ok := tester.AccessByRole(n.RoleImage, label); !ok {
		t.Fatal("the undelivered message lost its accessible status icon")
	}
	for _, role := range []n.Role{n.RoleText, n.RoleStatus} {
		if _, ok := tester.AccessByRole(role, label); ok {
			t.Fatal("the undelivered message exposed a separate text status")
		}
	}
}

func TestChatTimelineKeepsVirtualMarkdownReadingPosition(t *testing.T) {
	d := &desktop{data: &app.ActivatedProjects{}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	var history strings.Builder
	for i := range 160 {
		fmt.Fprintf(&history, "Voyage log %03d, an observation worth keeping.\n\n", i+1)
	}
	earlier := c.ChatMessage{ID: "earlier", TurnID: "old", Role: "assistant", Status: "done", Content: history.String(), Ordinal: 1}
	active := "active"
	reply := c.ChatMessage{ID: "reply", ThreadID: "chat", TurnID: active, Role: "assistant", Status: "streaming", Content: "Streaming reply.", Ordinal: 3}
	snapshot := &c.ChatThreadSnapshot{SnapshotSequence: 1, Thread: c.ChatThread{
		ID: "chat", Status: "running", ActiveTurnID: &active, LatestTurn: &c.ChatLatestTurn{TurnID: active, State: "running"},
	}, Messages: []c.ChatMessage{earlier, {ID: "prompt", TurnID: active, Role: "user", Content: "Continue the voyage.", Ordinal: 2}, reply},
		Activities: []c.ChatActivity{{ID: "empty-diff", TurnID: "old", EventType: c.ChatTurnDiffUpdated, Payload: map[string]any{"fileCount": 0}, Ordinal: 1}}}
	view := &chatView{snapshot: snapshot}
	state := view.chatMarkdownState(earlier.ID, time.Time{})
	parsed, err := parseChatMarkdownContent(&d.chat.parser, earlier.Content, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state.parsed, state.content = earlier.Content, parsed
	tester := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 36, 20)
	}, 680, 500, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	tester.Frame()
	if len(view.markdownLayout.plans[earlier.ID].blocks) != 160 {
		t.Fatal("a long reply did not expose its individual blocks to the timeline")
	}
	tester.Scroll(320, 225, 0, -540)
	tester.Advance(20 * time.Millisecond)
	rangeAnchor := func() (string, float64) {
		t.Helper()
		row, inset, ready := view.timeline.ScrollAnchor()
		if !ready || row >= len(view.markdownLayout.rows) || view.markdownLayout.rows[row].markdown == nil {
			t.Fatalf("reader is not inside a virtualized response: row %d", row)
		}
		return view.markdownLayout.rows[row].id, inset
	}
	before, beforeInset := rangeAnchor()
	for i := range 5 {
		base := view.snapshot.SnapshotSequence
		reply.Content += fmt.Sprintf("\n\nAn additional streaming paragraph %d.", i)
		if !d.acceptChatUpdate(view, &c.ChatUpdatedEvent{Thread: snapshot.Thread, ThreadID: "chat", BaseSequence: &base, Sequence: base + 1, Messages: []c.ChatMessage{reply}}) {
			t.Fatal("failed to apply the streaming update")
		}
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
		if got, inset := rangeAnchor(); got != before || inset < beforeInset-1 || inset > beforeInset+1 {
			t.Fatalf("the paragraph anchor moved from %s + %.1f DIP to %s + %.1f DIP", before, beforeInset, got, inset)
		}
	}
	tester.Scroll(320, 225, 0, -140)
	tester.Advance(20 * time.Millisecond)
	if got, _ := rangeAnchor(); got == before || !tester.HasText("Voyage log") {
		t.Fatalf("scrolling did not reveal earlier paragraphs: %s", got)
	}
}

func TestChatTimelinePreservesParagraphWhenLiveReplyBecomesVirtual(t *testing.T) {
	d := &desktop{data: &app.ActivatedProjects{}, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	reply := c.ChatMessage{ID: "reply", ThreadID: "chat", TurnID: "turn", Role: "assistant", Status: "streaming", Ordinal: 2}
	paragraph := func(i int) string { return fmt.Sprintf("Voyage entry %03d to read while the reply grows.", i) }
	for i := 1; i < chatMarkdownVirtualThreshold; i++ {
		reply.Content += paragraph(i) + "\n\n"
	}
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "chat", Status: "running",
		LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "running"}},
		Messages: []c.ChatMessage{{ID: "prompt", Role: "user", TurnID: "turn", Content: "Tell me about the voyage.", Ordinal: 1}, reply}}
	view := &chatView{snapshot: snapshot}
	state := view.chatMarkdownState(reply.ID, time.Time{})
	display := func(text string) {
		t.Helper()
		content, err := parseChatMarkdownContent(&d.chat.parser, text, state.content, true)
		if err != nil {
			t.Fatal(err)
		}
		state.parsed, state.content = text, content
	}
	display(reply.Content)
	tester := n.NewTesterWith(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatTimeline(ctx, view, 0, 36, 20)
	}, 680, 430, n.TesterOptions{Preferences: n.Preferences{ReduceMotion: true}})
	tester.Scroll(300, 220, 0, -130)
	tester.Advance(20 * time.Millisecond)
	var label string
	var top float32
	for i := 1; i < chatMarkdownVirtualThreshold; i++ {
		name := paragraph(i)
		if rect, ok := tester.Find(name); ok && rect.Y >= 48 && rect.Y < 200 {
			label, top = name, rect.Y
			break
		}
	}
	if label == "" || !view.scroll.held {
		t.Fatal("the test did not position the reader inside the streaming reply")
	}
	for i := chatMarkdownVirtualThreshold; i < chatMarkdownVirtualThreshold+8; i++ {
		reply.Content += paragraph(i) + "\n\n"
	}
	grown := *snapshot
	grown.Messages = []c.ChatMessage{snapshot.Messages[0], reply}
	d.acceptChat(view, &grown)
	display(reply.Content)
	tester.Advance(20 * time.Millisecond)
	tester.Frame()
	if len(view.markdownLayout.rows) < chatMarkdownVirtualThreshold {
		t.Fatal("the streaming reply did not switch to block rows")
	}
	if rect, ok := tester.Find(label); !ok || rect.Y < top-1 || rect.Y > top+1 {
		t.Fatalf("%s moved from %.1f DIP to %.1f DIP (visible %t)", label, top, rect.Y, ok)
	}
	view.returnToLatest()
	tester.Frame()
	last := paragraph(chatMarkdownVirtualThreshold + 7)
	if rect, ok := tester.Find(last); !ok || rect.Y+rect.H > 430-36+1 {
		t.Fatalf("returning to the end did not show the last virtualized paragraph: %v, %t", rect, ok)
	}
}
