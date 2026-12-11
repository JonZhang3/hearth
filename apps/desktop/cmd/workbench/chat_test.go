package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	rt "github.com/egoist/mygo/ui/richtext"
)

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

// A Turn that ends with a proposed plan is finished: its work before the plan
// folds under the elapsed time, the plan stays in view as its result, and the
// agent stops showing as thinking once it settles.
func TestChatPlanEndsItsTurn(t *testing.T) {
	start, end := "2026-11-26T09:00:00Z", "2026-11-26T09:01:30Z"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "idle", LatestTurn: &c.ChatLatestTurn{TurnID: "one", State: "completed", RequestedAt: start, StartedAt: &start, CompletedAt: &end}},
		Messages: []c.ChatMessage{
			{ID: "user", LogicalTurnID: "one", Role: "user", Ordinal: 1},
			{ID: "commentary", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Phase: "commentary", Status: "done", Content: "Looking", Ordinal: 2},
			{ID: "plan", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", ProposedPlan: true, Status: "done", Content: "# Plan", Ordinal: 4},
		},
		Activities: []c.ChatActivity{{ID: "read", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 3}},
	}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	fold := slices.IndexFunc(rows, func(row chatTurnRow) bool { return row.kind == "worked" })
	if fold < 0 || !rows[fold].timed || rows[fold].duration != 90*time.Second {
		t.Fatal("a Turn ending with a plan did not show its elapsed time")
	}
	work := func(row chatTurnRow) bool {
		entry := row.entry
		if row.kind == "tools" {
			entry = row.members[0].entry
		}
		return entry != nil && (entry.message != nil && entry.message.ID == "commentary" || entry.activity != nil && entry.activity.ID == "read")
	}
	if len(rows[fold].members) != 2 || !slices.ContainsFunc(rows[fold].members, work) || slices.ContainsFunc(rows, work) {
		t.Fatal("work before the plan stayed outside its Turn's fold")
	}
	if !slices.ContainsFunc(rows[fold+1:], func(row chatTurnRow) bool {
		return row.entry != nil && row.entry.message != nil && row.entry.message.ID == "plan"
	}) {
		t.Fatal("the plan was folded away instead of shown as the Turn's result")
	}
	snapshot.Thread.Status, snapshot.Thread.LatestTurn.State, snapshot.Thread.LatestTurn.CompletedAt = "running", "running", nil
	if slices.ContainsFunc(projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false), func(row chatTurnRow) bool { return row.kind == "thinking" }) {
		t.Fatal("the settled plan was followed by a thinking row before the thread left running")
	}
}

// A message the user sends while a Turn runs belongs to that Turn. Once the
// Turn settles, folding its work never hides that message or the reply it
// answers, and work the Provider reports after the result still reads as
// done before it.
func TestChatMessageSentDuringTurnStaysInView(t *testing.T) {
	start, end := "2026-11-26T09:00:00Z", "2026-11-26T09:03:34Z"
	snapshot := &c.ChatThreadSnapshot{
		Thread: c.ChatThread{Status: "idle", LatestTurn: &c.ChatLatestTurn{TurnID: "one", State: "completed", RequestedAt: start, StartedAt: &start, CompletedAt: &end}},
		Messages: []c.ChatMessage{
			{ID: "prompt", LogicalTurnID: "one", Role: "user", Ordinal: 1},
			{ID: "plan", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Phase: "commentary", Status: "done", Content: "Removing the field", Ordinal: 2},
			{ID: "steer", LogicalTurnID: "one", Role: "user", Status: "done", Content: "Restart the server", Ordinal: 4},
			{ID: "progress", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Phase: "commentary", Status: "done", Content: "Will restart it", Ordinal: 5},
			{ID: "answer", LogicalTurnID: "one", Role: "assistant", Stream: "assistant", Status: "done", Content: "Done", Ordinal: 8},
		},
		Activities: []c.ChatActivity{
			{ID: "read", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 3},
			{ID: "edit", LogicalTurnID: "one", Kind: "tool", Status: "done", Ordinal: 6},
			{ID: "browse", LogicalTurnID: "one", Kind: "tool", Status: "done", BrowserTool: "browser_observe", Ordinal: 7},
			{ID: "server", LogicalTurnID: "one", Kind: "tool", Status: "failed", Ordinal: 9},
		},
	}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	var visible []string
	for _, row := range rows {
		if row.kind == "" && row.entry.message != nil {
			visible = append(visible, row.entry.message.ID)
		}
	}
	if !slices.Equal(visible, []string{"prompt", "plan", "steer", "answer"}) {
		t.Fatalf("collapsed Turn showed %v", visible)
	}
	if last := rows[len(rows)-1]; last.entry == nil || last.entry.message == nil || last.entry.message.ID != "answer" {
		t.Fatal("work reported after the result was shown below it")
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
	d.openWorktreeTool(session.WorktreeID, "file-explorer")
	commit()
	d.closeActiveTab()
	commit()
	if sidebar := d.data.Session.Sidebar; containsTool(sidebar.OpenTools, "file-explorer") {
		t.Fatal("Close Tab left the selected Files tool open")
	}
	if !worktreeHasTab(d.data.Session, terminal.ID) {
		t.Fatal("Close Tab ended the Terminal hidden behind Files")
	}
	d.openWorktreeTool(session.WorktreeID, "source-control")
	d.openWorktreeTool(session.WorktreeID, "file-explorer")
	commit()
	d.closeActiveTab()
	commit()
	d.closeActiveTab()
	commit()
	if sidebar := d.data.Session.Sidebar; containsTool(sidebar.OpenTools, "file-explorer") || containsTool(sidebar.OpenTools, "source-control") {
		t.Fatal("repeated Close Tab stopped at the tool shown in place of the closed one")
	}
	d.openWorktreeTool(session.WorktreeID, "file-explorer")
	commit()
	file := &c.FileTab{WorktreeTabBase: c.WorktreeTabBase{ID: "file", Kind: "file", Title: "main.go", Status: "ready", CreatedAt: now}, WorktreeID: "worktree", RelativePath: "main.go", ViewMode: "preview"}
	if d.data.Session, err = core.InsertWorktreeTab(d.data.Session, file, d.data.Session.FocusedGroupID); err != nil {
		t.Fatal(err)
	}
	if tool := activeSidebarTool(d.data.Session, d.rightSidebar.focusedTool); tool != "" {
		t.Fatalf("Close Tab targets %s instead of the file opened after it", tool)
	}
	if !hasClosableTarget(d.data.Session, d.rightSidebar.focusedTool) {
		t.Fatal("Close Tab would hide the window over a file it can close")
	}
	if blank, _ := core.CreateWorktreeSession("worktree"); hasClosableTarget(blank, focusedSidebarTool{}) {
		t.Fatal("Close Tab found something to close on an empty new-chat page instead of hiding the window")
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

// A child Agent's detail must present its work as the parent's timeline does:
// Codex reports commands under their item type and reasoning without text,
// and neither may replace what the Agent did or push its answer out of view.
func TestAgentDetailPresentsChildWorkLikeItsParent(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "zh-CN"}}
	agent := c.ChatAgent{ID: "child", Kind: "provider", ParentThreadID: "parent", WorktreeID: "w", Title: "calculator_design", Status: "completed", DetailMode: "provider-timeline"}
	command := func(id string, ordinal int, path string) c.ChatActivity {
		return c.ChatActivity{ID: id, ThreadID: "parent", TurnID: "turn", LogicalTurnID: "turn", ToolCallID: id, Ordinal: ordinal, Kind: "tool", EventType: "agent.tool", Status: "done", Title: "commandExecution",
			Payload: map[string]any{"type": "commandExecution", "status": "completed", "exitCode": 0, "cwd": "/repo", "command": "/bin/zsh -lc \"sed -n 1,80p " + path + "\"",
				"commandActions": []any{map[string]any{"type": "read", "command": "sed -n 1,80p " + path, "name": filepath.Base(path), "path": "/repo/" + path}}}}
	}
	thinking := c.ChatMessage{ID: "thinking", ThreadID: "parent", TurnID: "turn", Ordinal: 2, Role: "assistant", Stream: "reasoning", Status: "done"}
	answer := c.ChatMessage{ID: "answer", ThreadID: "parent", TurnID: "turn", Ordinal: 4, Role: "assistant", Stream: "assistant", Status: "done", Content: "Use the peak price first."}
	detail := &c.ChatAgentDetail{Agent: agent, Messages: []c.ChatMessage{thinking, answer}, Activities: []c.ChatActivity{command("read-doc", 1, "docs/credit.md"), command("read-route", 3, "src/route.ts")}}
	rows := []agentRow{
		{id: "aread-doc", ordinal: 1, activity: &detail.Activities[0]}, {id: "mthinking", ordinal: 2, message: &detail.Messages[0]},
		{id: "aread-route", ordinal: 3, activity: &detail.Activities[1]}, {id: "manswer", ordinal: 4, message: &detail.Messages[1]},
	}
	tab := &c.SubagentTab{WorktreeTabBase: c.WorktreeTabBase{ID: "agents", Kind: "subagent", Title: agent.Title}, WorktreeID: "w", ParentThreadID: "parent", AgentID: agent.ID}
	pane := &agentPane{tab: *tab, cancel: func() {}}
	pane.applyPage(detail, rows, false)
	d.chat.agentPanes = map[string]*agentPane{agentPaneKey(tab): pane}
	tester := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.agentContent(ctx, tab)
	}, 700, 600)
	pane.view.expanded = map[string]bool{"turn:turn": true}
	tester.Frame()
	if tester.HasText("commandExecution") {
		t.Fatal("the Agent's commands showed their provider item type instead of what they did")
	}
	if !tester.HasText(d.tr.ChatResponseToolSummaryRead(2)) {
		t.Fatalf("the Agent's commands lost their timeline summary: %q", tester.Texts())
	}
	if !slices.ContainsFunc(tester.Texts(), func(s string) bool { return strings.Contains(s, answer.Content) }) {
		t.Fatal("the Agent's answer is missing from its detail")
	}
}
