package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// standaloneChatFixture opens a Chat service without any Project whose
// Provider fails to start, which is enough to accept a message.
func standaloneChatFixture(t *testing.T) (storage *SQLiteStorage, sessions *ChatViewStore, service *ChatService, home string) {
	t.Helper()
	storage, _ = sqliteFixture(t)
	home = canonicalProjectPath(t.TempDir())
	if err := storage.EnsureStandaloneChats(home); err != nil {
		t.Fatal(err)
	}
	sessions = sqliteChatViews(t, storage)
	service = sqliteChatService(t, storage, sessions)
	service.AttachChatFolders(filepath.Join(home, "Documents", "Hearth"))
	return storage, sessions, service, home
}

func standaloneDraft(t *testing.T, storage *SQLiteStorage, service *ChatService, text string) c.ChatSendInput {
	t.Helper()
	landing, err := service.createTab(context.Background(), c.ChatTabCreateInput{WorktreeID: c.HomeWorktreeID, Landing: true})
	if err != nil {
		t.Fatal(err)
	}
	id := landing.Snapshot.Thread.ID
	if err := storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		provider, model := "missing-provider", "missing-model"
		thread.ProviderInstanceID, thread.ModelID = &provider, &model
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	draft, err := storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: id, Draft: text, ExpectedDraftRevision: landing.Snapshot.Thread.DraftRevision})
	if err != nil {
		t.Fatal(err)
	}
	return c.ChatSendInput{CommandID: uuid.NewString(), ThreadID: id, MessageID: uuid.NewString(), Content: text, CreatedAt: chatNow(), ExpectedDraftRevision: &draft.DraftRevision,
		ComposerDraft: &struct {
			Text     string          `json:"text"`
			Document json.RawMessage `json:"document,omitempty"`
		}{Text: text}}
}

// The first message of a Chat without a Project gives it a folder of its own.
// The Terminal opened beside the draft comes along and keeps running in the
// home directory, and a second Chat with the same text never shares the
// first one's files. Deleting a Chat leaves the files it produced.
func TestStandaloneChatOwnsAFolderFromItsFirstMessage(t *testing.T) {
	t.Parallel()
	storage, sessions, service, home := standaloneChatFixture(t)
	first := standaloneDraft(t, storage, service, "Plan my week / 整理")
	page, err := sessions.GetActiveView(c.HomeWorktreeID)
	if err != nil {
		t.Fatal(err)
	}
	if page, err = core.InsertViewSidebarTab(page, testTerminalTab("shell")); err != nil {
		t.Fatal(err)
	}
	// A file opened from a link in that Terminal is read by a grant of its Tab.
	outside := filepath.Join(canonicalProjectPath(t.TempDir()), "notes.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if page, err = core.InsertViewTab(page, &c.FileTab{ViewTabBase: c.ViewTabBase{ID: "notes", Kind: "file", Title: "notes.txt", CreatedAt: chatNow(), Status: "ready"},
		WorktreeID: c.HomeWorktreeID, RelativePath: "notes.txt", ExternalPath: &outside, ViewMode: "source"}, ""); err != nil {
		t.Fatal(err)
	}
	if page, err = sessions.UpdateWorktree(page); err != nil {
		t.Fatal(err)
	}
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
	t.Cleanup(terminals.Close)
	terminals.AttachChats(service)
	if err := terminals.grantTerminalLinkFile(c.HomeWorktreeID, "notes", outside); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("an unsent Chat wrote to the home directory: %v %v", entries, err)
	}
	sent, err := service.StartTurn(first)
	if err != nil {
		t.Fatal(err)
	}
	worktree, err := storage.GetWorktree(sent.WorktreeID)
	if err != nil || worktree == nil || worktree.ID == c.HomeWorktreeID || worktree.ProjectID != c.StandaloneProjectID {
		t.Fatalf("the Chat has no folder of its own: %+v %v", worktree, err)
	}
	if info, err := os.Stat(worktree.Path); err != nil || !info.IsDir() || filepath.Base(worktree.Path) != "plan-my-week-整理" || filepath.Dir(filepath.Dir(worktree.Path)) != filepath.Join(home, "Documents", "Hearth") {
		t.Fatalf("unexpected folder %q: %v", worktree.Path, err)
	}
	opened, err := service.OpenTab(c.ChatTabOpenInput{WorktreeID: worktree.ID, ThreadID: first.ThreadID, TabID: "chat", TargetGroupID: "group", OpenMode: "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	if !core.HasViewTab(opened.ChatView, "shell") || !core.HasViewTab(opened.ChatView, "notes") || opened.ChatView.Browser.ProfileScopeID != page.Browser.ProfileScopeID {
		t.Fatal("what was opened beside the draft did not come with the Chat")
	}
	if _, err := terminals.handleTerminalLinkFile("terminal.link.read", c.TerminalRequest{WorktreeID: worktree.ID, FileTabID: "notes", ExpectedPath: outside}); err != nil {
		t.Fatalf("the file opened beside the draft can no longer be read: %v", err)
	}
	// A server that Terminal runs belongs to the Chat, not to the next draft.
	web := NewWebServerMonitor(nil, storage, NewWorktreeResources())
	web.AttachViews(sessions)
	if shown, err := web.presentedIn(webOwnedListener{worktree: c.HomeWorktreeID, origin: serviceOrigin{tab: "shell"}}); err != nil || shown != worktree.ID {
		t.Fatalf("the Terminal's server is offered in %q: %v", shown, err)
	}
	if err := sessions.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, store := range []*ChatViewStore{sessions, sqliteChatViews(t, storage)} {
		if tab, runs, err := store.TerminalTab("shell"); err != nil || tab == nil || runs != c.HomeWorktreeID {
			t.Fatalf("the Terminal is not found where it runs: %q %v", runs, err)
		}
	}

	second, err := service.StartTurn(standaloneDraft(t, storage, service, "Plan my week / 整理"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := storage.GetWorktree(second.WorktreeID)
	if err != nil || other.Path != worktree.Path+"-2" {
		t.Fatalf("two Chats share a folder: %+v %v", other, err)
	}

	service.Close()
	report := filepath.Join(worktree.Path, "report.md")
	if err := os.WriteFile(report, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ThreadID, second.Snapshot.Thread.ID} {
		sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.status','idle','$.activeTurnId',NULL) WHERE thread_id=?`, id)
		if _, err := service.Manage(t.Context(), c.ChatManageInput{Action: "remove", ThreadID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if content, err := os.ReadFile(report); err != nil || string(content) != "mine" {
		t.Fatalf("deleting a Chat deleted its files: %q %v", content, err)
	}
	if _, err := os.Stat(other.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an empty folder outlived its Chat: %v", err)
	}
}

// A folder deleted by hand still belongs to its Chat, so the next Chat with the
// same first message gets another one instead of being refused. A folder the
// person added as a Project stays when its Chat is deleted.
func TestStandaloneFolderKeepsItsOwner(t *testing.T) {
	t.Parallel()
	storage, _, service, home := standaloneChatFixture(t)
	send := func() (string, *c.Worktree) {
		t.Helper()
		sent, err := service.StartTurn(standaloneDraft(t, storage, service, "hello"))
		if err != nil {
			t.Fatal(err)
		}
		worktree, err := storage.GetWorktree(sent.WorktreeID)
		if err != nil {
			t.Fatal(err)
		}
		return sent.Snapshot.Thread.ID, worktree
	}
	_, first := send()
	if err := os.Remove(first.Path); err != nil {
		t.Fatal(err)
	}
	thread, second := send()
	if second.Path == first.Path {
		t.Fatal("a Chat took the folder of another Chat")
	}
	added, err := NewProjectAdder(storage, home, t.TempDir(), nil).Add(t.Context(), c.ProjectAddInput{Path: second.Path, Mode: "folder"})
	if err != nil || added.Project == nil {
		t.Fatalf("the folder could not become a Project: %v", err)
	}
	paths, err := NewWebServerMonitor(nil, storage, NewWorktreeResources()).localWorktreePaths()
	if err != nil {
		t.Fatal(err)
	}
	if owner := containingWorktree(second.Path, paths); owner != added.Project.Worktrees[0].ID || paths[second.ID] != "" {
		t.Fatalf("a service in the Project's folder has no single owner: %q", owner)
	}
	service.Close()
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.status','idle','$.activeTurnId',NULL) WHERE thread_id=?`, thread)
	if _, err := service.Manage(t.Context(), c.ChatManageInput{Action: "remove", ThreadID: thread}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(second.Path); err != nil {
		t.Fatalf("deleting the Chat removed the Project's directory: %v", err)
	}
}

// A first message that cannot be accepted leaves the draft as it was typed, in
// the home directory, with no folder behind it.
func TestStandaloneDraftSurvivesARefusedFirstMessage(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]func(*testing.T, *ChatService, string, *c.ChatSendInput) string{
		"folder cannot be created": func(t *testing.T, _ *ChatService, home string, _ *c.ChatSendInput) string {
			if err := os.WriteFile(filepath.Join(home, "Documents"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return "CHAT_FOLDER_UNAVAILABLE"
		},
		"draft changed elsewhere": func(_ *testing.T, _ *ChatService, _ string, input *c.ChatSendInput) string {
			stale := *input.ExpectedDraftRevision - 1
			input.ExpectedDraftRevision = &stale
			return "CHAT_DRAFT_REVISION_CONFLICT"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			storage, _, service, home := standaloneChatFixture(t)
			input := standaloneDraft(t, storage, service, "keep me")
			code := refuse(t, service, home, &input)
			var failure *c.RuntimeError
			if _, err := service.StartTurn(input); !errors.As(err, &failure) || failure.Code != code {
				t.Fatalf("unexpected result: %v", err)
			}
			kept, err := service.createTab(context.Background(), c.ChatTabCreateInput{WorktreeID: c.HomeWorktreeID, Landing: true})
			if err != nil || kept.Snapshot.Thread.ID != input.ThreadID || kept.Snapshot.Thread.Draft != "keep me" {
				t.Fatalf("the draft was lost: %v", err)
			}
			if left, _ := filepath.Glob(filepath.Join(home, "Documents", "Hearth", "*", "*")); len(left) != 0 {
				t.Fatalf("a folder was left behind: %v", left)
			}
		})
	}
}

// The hidden Project is not one people can see, pin, rename or remove, and a
// folder it uses can still be added as an ordinary Project. A Chat whose
// folder was deleted by hand turns unavailable, and back when it returns.
func TestStandaloneChatsAreNoProject(t *testing.T) {
	t.Parallel()
	storage, sessions, service, home := standaloneChatFixture(t)
	sent, err := service.StartTurn(standaloneDraft(t, storage, service, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	// Startup runs again on the same database, with a moved home directory.
	moved := canonicalProjectPath(t.TempDir())
	if err := storage.EnsureStandaloneChats(moved); err != nil {
		t.Fatal(err)
	}
	if worktree, err := storage.GetWorktree(c.HomeWorktreeID); err != nil || worktree.Path != moved {
		t.Fatalf("the start page kept an old home directory: %+v %v", worktree, err)
	}
	projects := NewProjectAdder(storage, home, t.TempDir(), nil)
	folder, err := storage.GetWorktree(sent.WorktreeID)
	if err != nil {
		t.Fatal(err)
	}
	added, err := projects.Add(t.Context(), c.ProjectAddInput{Path: folder.Path, Mode: "folder"})
	if err != nil || added.Project == nil || added.Project.Standalone() || added.Project.Worktrees[0].ID == folder.ID {
		t.Fatalf("the Chat's folder could not become a Project: %+v %v", added, err)
	}
	sidebar, err := storage.ReadSidebar()
	if err != nil || slices.Contains(sidebar.ProjectOrder, c.StandaloneProjectID) {
		t.Fatalf("the hidden Project is listed: %+v %v", sidebar, err)
	}
	if err := storage.PinSidebar(c.SidebarPinInput{Target: c.SidebarTarget{Kind: "project", ID: c.StandaloneProjectID}, Pinned: true}); err == nil {
		t.Fatal("the hidden Project was pinned")
	}
	if _, err := storage.UpdateProjectPresentation(c.ProjectUpdateInput{ProjectID: c.StandaloneProjectID, Name: "Renamed"}); err == nil {
		t.Fatal("the hidden Project was renamed")
	}
	removal := NewProjectRemoval(storage, sessions, NewWorktreeResources(), &KeyedOperationQueue{})
	params, _ := json.Marshal(map[string]string{"projectId": c.StandaloneProjectID})
	if _, err := removal.Handle(t.Context(), c.Request{Method: "project.remove", Params: params}); err == nil {
		t.Fatal("the hidden Project was removed with every Chat in it")
	}

	availability := func() string {
		t.Helper()
		refreshed, err := projects.RefreshLocal(t.Context(), c.StandaloneProjectID)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(refreshed.Worktrees, func(w c.Worktree) bool { return w.ID == folder.ID })
		return refreshed.Worktrees[i].Availability
	}
	away := folder.Path + "-away"
	if err := os.Rename(folder.Path, away); err != nil {
		t.Fatal(err)
	}
	if got := availability(); got != "unavailable" {
		t.Fatalf("a Chat without its folder can still run: %s", got)
	}
	if err := os.Rename(away, folder.Path); err != nil {
		t.Fatal(err)
	}
	if got := availability(); got != "available" {
		t.Fatalf("a restored folder stayed %s", got)
	}
}

// Nearly every process a person runs works under their home directory. The
// page for Chats without a Project lives there, and must not offer to stop
// them as its own.
func TestHomePageClaimsNoServiceByDirectory(t *testing.T) {
	storage, _, _, home := standaloneChatFixture(t)
	paths, err := NewWebServerMonitor(nil, storage, NewWorktreeResources()).localWorktreePaths()
	if err != nil {
		t.Fatal(err)
	}
	if owner := containingWorktree(filepath.Join(home, "elsewhere"), paths); owner != "" {
		t.Fatalf("a process under the home directory was offered in %q", owner)
	}
}
