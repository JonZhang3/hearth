package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A host that was used over SSH before keeps its Projects, Chats, attachments
// and accounts, also if Hearth has data of its own there, and also if the move
// is repeated. An older desktop must not start over with empty data.
func TestLegacyRelayDataMovesOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	legacy := LegacyRelayRoot(root)
	open := func(path string) *SQLiteStorage {
		t.Helper()
		storage, err := OpenSQLiteStorage(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = storage.Close() })
		return storage
	}
	// fill adds a Project with one Chat and the selected account of an agent.
	fill := func(storage *SQLiteStorage, folder, chat string) string {
		t.Helper()
		added, err := NewProjectAdder(storage, folder, t.TempDir(), nil).Add(t.Context(), c.ProjectAddInput{Path: folder, Mode: "folder"})
		if err != nil {
			t.Fatal(err)
		}
		worktree := added.Project.Worktrees[0].ID
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if err := storage.CreateDraftChat(c.ChatThread{ID: chat, WorktreeID: worktree, Title: "Kept", Status: "idle", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,json_object('id',?,'threadId',?,'ordinal',0,'role','user','content','Hello','createdAt',?),?,?)`,
			chat+"-message", chat, chat+"-message", chat, now, now, now)
		sqliteExec(t, storage, `INSERT INTO provider_accounts(account_id,provider_instance_id,provider_kind,snapshot_json,auth_path,created_at,updated_at,selected) VALUES(?,'claude','claude','{}',?,?,?,1)`,
			chat+"-account", filepath.Join(legacy, chat), now, now)
		if snapshot, err := storage.ReadChatSnapshot(chat, 25, nil); err != nil || len(snapshot.Messages) != 1 {
			t.Fatal("fixture", err)
		}
		return added.Project.Project.ID
	}
	database := filepath.Join(legacy, legacyRelayDatabase)
	host := open(database)
	moved := fill(host, t.TempDir(), "host-chat")
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	attachment := filepath.Join(chatAttachmentPath("host-chat"), "note.txt")
	if err := errors.Join(os.MkdirAll(filepath.Join(legacy, filepath.Dir(attachment)), 0700), os.WriteFile(filepath.Join(legacy, attachment), []byte("note"), 0600)); err != nil {
		t.Fatal(err)
	}

	storage := open(filepath.Join(root, "hearth.sqlite3"))
	own := fill(storage, t.TempDir(), "own-chat")
	triggers := func() int {
		t.Helper()
		found, err := storage.triggerStatements(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	before := triggers()

	// A service that still works owns its data.
	unlock, err := lockRemoteService(filepath.Join(legacy, "service.lock"))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(legacy, "endpoint.json")
	if err := os.WriteFile(endpoint, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := storage.AdoptLegacyRelay(t.Context()); !errors.Is(err, ErrLegacyRelayRunning) {
		t.Fatal("took the data of a running service", err)
	}
	unlock()

	copied, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // The second time as after a crash before the end.
		if err := os.WriteFile(database, copied, 0600); err != nil {
			t.Fatal(err)
		}
		if err := storage.AdoptLegacyRelay(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := storage.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	for _, project := range projects {
		found[project.Project.ID]++
	}
	if found[moved] != 1 || found[own] != 1 {
		t.Fatal("Projects were lost or doubled", found)
	}
	for _, chat := range []string{"host-chat", "own-chat"} {
		snapshot, err := storage.ReadChatSnapshot(chat, 25, nil)
		if err != nil || len(snapshot.Messages) != 1 {
			t.Fatal("a Chat lost its messages", chat, err)
		}
	}
	if note, err := os.ReadFile(filepath.Join(root, attachment)); err != nil || string(note) != "note" {
		t.Fatal("an attachment was lost", err)
	}
	var accounts int
	var selected string
	if err := storage.conn.QueryRowContext(t.Context(), `SELECT count(*), max(CASE selected WHEN 1 THEN account_id END) FROM provider_accounts`).Scan(&accounts, &selected); err != nil || accounts != 2 || selected != "own-chat-account" {
		t.Fatal("accounts were lost or another one was selected", accounts, selected, err)
	}
	if triggers() != before {
		t.Fatal("the database lost triggers")
	}
	if _, err := OpenSQLiteStorage(database); !errors.Is(err, ErrStorageVersion) {
		t.Fatal("an older version starts over with empty data", err)
	}
}
