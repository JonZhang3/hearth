package runtime

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"
)

// A newer application's database must not be rewritten by an older native
// schema owner; unsupported versions preserve both metadata and recovery text.
func TestSQLiteRejectsFutureSchemaWithoutRewritingRecovery(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "future.sqlite")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteWorktrees(t, storage, "worktree")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "worktree", "future recovery")}); err != nil {
		t.Fatal(err)
	}
	future := sqliteCurrentVersion() + 1
	sqliteExec(t, storage, fmt.Sprintf("PRAGMA user_version = %d", future))
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	if opened, err := OpenSQLiteStorage(path); err == nil {
		_ = opened.Close()
		t.Fatal("future schema was accepted by an older owner")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var content string
	if err := db.QueryRow("SELECT json_extract(snapshot_json,'$.dirtyDraftContent') FROM worktree_file_tabs WHERE worktree_id='worktree'").Scan(&content); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if content != "future recovery" || version != future {
		t.Fatal("failed open changed future recovery or migration ownership")
	}
}

// An upgrade must never lose the previous build's data: a failed step leaves
// the database at its old version with nothing changed, and the copy taken
// before upgrading still holds the user's unsaved work.
func TestSQLiteFailedUpgradeKeepsPreviousVersionAndCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upgrade.sqlite")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteWorktrees(t, storage, "worktree")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "worktree", "unsaved work")}); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	from := sqliteCurrentVersion()
	previous := sqliteMigrations
	t.Cleanup(func() { sqliteMigrations = previous })
	sqliteMigrations = append(slices.Clone(previous), sqliteMigration{version: from + 1, apply: func(ctx context.Context, s *SQLiteStorage) error {
		if _, err := s.conn.ExecContext(ctx, "DELETE FROM worktree_file_tabs; CREATE TABLE half_done (id INTEGER)"); err != nil {
			return err
		}
		return errors.New("interrupted upgrade")
	}})
	if opened, err := OpenSQLiteStorage(path); err == nil {
		_ = opened.Close()
		t.Fatal("a failed upgrade opened the database")
	}
	for _, file := range []string{path, fmt.Sprintf("%s.v%d.backup", path, from)} {
		db, err := sql.Open("sqlite", file)
		if err != nil {
			t.Fatal(err)
		}
		var content string
		var version, partial int
		err = db.QueryRow("SELECT json_extract(snapshot_json,'$.dirtyDraftContent') FROM worktree_file_tabs WHERE worktree_id='worktree'").Scan(&content)
		if err == nil {
			err = db.QueryRow("SELECT user_version, (SELECT count(*) FROM sqlite_schema WHERE name='half_done') FROM pragma_user_version()").Scan(&version, &partial)
		}
		_ = db.Close()
		if err != nil || content != "unsaved work" || version != from || partial != 0 {
			t.Fatalf("%s after a failed upgrade: %q version %d partial %d: %v", file, content, version, partial, err)
		}
	}
}

// Upgrading moves Provider configuration to config.toml without losing a
// choice: instances and settings are written as their differences from the
// defaults, beside the user's other tables; each instance keeps its selected
// account; and a skill disabled before the upgrade stays disabled after its
// hashed ID is replaced by its path. A config.toml that already has Provider
// tables is the user's and is kept as it is.
func TestSQLiteUpgradeMovesProviderSettingsToConfigFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	skill := filepath.Join(root, "skills", "release", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("---\nname: release\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(skill)
	if err != nil {
		t.Fatal(err)
	}
	disabledSkill := skillID("path\x00" + resolved)
	v1 := func(dir string) string {
		path := filepath.Join(dir, "hearth.sqlite3")
		storage, err := connectSQLiteStorage(sqliteFileURL(path, "rwc"))
		if err == nil {
			err = storage.installSchema(sqliteSchemaV1)
		}
		if err != nil {
			t.Fatal(err)
		}
		at := "2026-01-01T00:00:00Z"
		for id, config := range map[string]string{
			"codex":      `{"instanceId":"codex","kind":"codex","displayName":"Codex","enabled":false,"binaryPath":"codex","launchArgs":[],"environmentVariables":{}}`,
			"codex-work": `{"instanceId":"codex-work","kind":"codex","displayName":"Work","enabled":true,"binaryPath":"codex","homePath":"~/.codex-work","launchArgs":[],"environmentVariables":{"TOKEN":"MY_TOKEN"}}`,
			"pi":         `{"instanceId":"pi","kind":"pi","displayName":"Pi","enabled":true,"binaryPath":"pi","homePath":"/never/read","launchArgs":[],"environmentVariables":{}}`,
		} {
			sqliteExec(t, storage, `INSERT INTO provider_instances VALUES (?, ?, ?, 1, ?, ?)`, id, id, id, config, at)
		}
		sqliteExec(t, storage, `INSERT INTO provider_application_settings VALUES (1, ?, ?)`, `{"checkForUpdates":false,"defaultChatModel":{"instanceId":"codex-work","model":"gpt","options":{"reasoningEffort":"low"}},"disabledSkillIds":["`+disabledSkill+`","gone"],"disabledPluginIds":["plugin"]}`, at)
		for _, account := range []struct{ id, instance string }{{"a1", "codex"}, {"a2", "codex-work"}, {"a3", "codex-work"}} {
			sqliteExec(t, storage, `INSERT INTO provider_accounts VALUES (?, ?, 'codex', '{}', '/auth', ?, ?)`, account.id, account.instance, at, at)
		}
		sqliteExec(t, storage, `INSERT INTO provider_account_selections VALUES ('codex-work', 'a3', ?), ('codex', 'a2', ?)`, at, at)
		sqliteExec(t, storage, `INSERT INTO mcp_associations VALUES ('codex-work', 'target', 'docs', 'group', NULL)`)
		if err := storage.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}

	dir := filepath.Join(root, "data")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.toml")
	mcp := "# MCP\n[mcp.servers.docs]\nurl = 'https://docs.example'\nproviders = { codex-work = true }\n"
	if err := os.WriteFile(configPath, []byte(mcp), 0600); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSQLiteStorage(v1(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	raw, err := os.ReadFile(configPath)
	if err != nil || !strings.HasPrefix(string(raw), mcp) {
		t.Fatal("upgrade changed the user's tables", string(raw), err)
	}
	if err := storage.ProviderSettings().Error(); err != nil {
		t.Fatal("upgraded config.toml does not read back", err, string(raw))
	}
	work, _ := storage.ProviderSettings().Instance("codex-work")
	codex, _ := storage.ProviderSettings().Instance("codex")
	pi, _ := storage.ProviderSettings().Instance("pi")
	if work.HomePath == nil || *work.HomePath != "~/.codex-work" || string(work.EnvironmentVariables) != `{"TOKEN":"MY_TOKEN"}` || codex.Enabled || pi.HomePath != nil {
		t.Fatal("instances changed in the upgrade", work, codex, pi)
	}
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil || settings.CheckForUpdates || settings.DefaultChatModel == nil || settings.DefaultChatModel.InstanceID != "codex-work" ||
		settings.DefaultChatModel.Options["reasoningEffort"] != "low" || settings.DisabledPluginIDs == nil || !slices.Equal(*settings.DisabledPluginIDs, []string{"plugin"}) ||
		!slices.Contains(settings.DisabledSkillIDs, disabledSkill) {
		t.Fatal("settings changed in the upgrade", settings, err)
	}
	for instance, want := range map[string]string{"codex-work": "a3", "codex": ""} {
		selected, err := storage.GetProviderAccountSelection(instance)
		if err != nil || (selected == nil) != (want == "") || selected != nil && *selected != want {
			t.Fatalf("%s selects %v after upgrading, want %q: %v", instance, selected, want, err)
		}
	}
	if got := sqliteCount(t, storage, `SELECT count(*) FROM mcp_associations WHERE provider_instance_id='codex-work'`); got != 1 {
		t.Fatal("upgrade dropped an MCP association")
	}
	if got := sqliteCount(t, storage, `SELECT count(*) FROM sqlite_schema WHERE name IN ('provider_instances','provider_application_settings','provider_snapshot_cache','provider_model_catalogs','provider_turns','provider_account_selections')`); got != 0 {
		t.Fatal("upgrade kept tables the Runtime no longer reads", got)
	}
	if err := storage.ProviderSettings().ResolveLegacySkills([]string{resolved}); err != nil {
		t.Fatal(err)
	}
	settings, _ = storage.GetProviderApplicationSettings()
	raw, _ = os.ReadFile(configPath)
	if !slices.Contains(settings.DisabledSkillIDs, disabledSkill) || slices.Contains(settings.DisabledSkillIDs, "gone") || strings.Contains(string(raw), "legacy_disabled_ids") {
		t.Fatal("disabled skill lost when its ID became a path", settings.DisabledSkillIDs, string(raw))
	}

	kept := filepath.Join(root, "kept")
	if err := os.MkdirAll(kept, 0700); err != nil {
		t.Fatal(err)
	}
	own := "[providers]\ncheck_for_updates = true\n"
	if err := os.WriteFile(filepath.Join(kept, "config.toml"), []byte(own), 0600); err != nil {
		t.Fatal(err)
	}
	other, err := OpenSQLiteStorage(v1(kept))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if raw, err := os.ReadFile(filepath.Join(kept, "config.toml")); err != nil || string(raw) != own {
		t.Fatal("upgrade replaced the user's Provider tables", string(raw), err)
	}

	// Instances that clash with each other, as two sharing a home, still
	// reach config.toml, where the user can fix them; held in the database,
	// nothing the user could edit would ever let them out.
	twins := filepath.Join(root, "twins")
	if err := os.MkdirAll(twins, 0700); err != nil {
		t.Fatal(err)
	}
	twinsPath := v1(twins)
	seed, err := connectSQLiteStorage(sqliteFileURL(twinsPath, "rw"))
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, seed, `INSERT INTO provider_instances VALUES ('twin', 'twin', 'twin', 1, ?, '2026-01-01T00:00:00Z')`,
		`{"instanceId":"twin","kind":"codex","displayName":"Twin","enabled":true,"binaryPath":"codex","homePath":"~/.codex-work","launchArgs":[],"environmentVariables":{}}`)
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	twinned, err := OpenSQLiteStorage(twinsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = twinned.Close() }()
	raw, _ = os.ReadFile(filepath.Join(twins, "config.toml"))
	problem := twinned.ProviderSettings().Error()
	if !strings.Contains(string(raw), "[providers.instances.twin]") || !strings.Contains(string(raw), "[providers.instances.codex-work]") ||
		problem == nil || strings.Contains(problem.Error(), "previous version") {
		t.Fatal("clashing instances were held back from the file the user can fix", string(raw), problem)
	}
	if got := sqliteCount(t, twinned, `SELECT count(*) FROM sqlite_schema WHERE name = 'provider_instances'`); got != 0 {
		t.Fatal("exported Provider tables were kept", got)
	}

	// A config.toml the upgrade cannot use neither stops the database from
	// opening nor loses the instances: they wait in the database until a
	// start can add them to the file, beside any the user wrote meanwhile.
	broken := filepath.Join(root, "broken")
	if err := os.MkdirAll(broken, 0700); err != nil {
		t.Fatal(err)
	}
	brokenConfig := filepath.Join(broken, "config.toml")
	if err := os.WriteFile(brokenConfig, []byte("[mcp.servers.docs\nurl = 'x'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	brokenPath := v1(broken)
	waiting, err := OpenSQLiteStorage(brokenPath)
	if err != nil {
		t.Fatal("an unreadable config.toml stopped the upgrade", err)
	}
	if got := sqliteCount(t, waiting, `SELECT count(*) FROM provider_instances`); got != 3 {
		t.Fatal("upgrade dropped instances it could not export", got)
	}
	if err := waiting.Close(); err != nil {
		t.Fatal(err)
	}
	// The user repairs the file and adds an instance of their own whose home
	// clashes with a waiting one: nothing is dropped, and settings say why.
	clash := mcp + "\n[providers.instances.mine]\nkind = 'codex'\nname = 'Mine'\ncommand = 'codex'\nhome = '~/.codex-work'\n"
	if err := os.WriteFile(brokenConfig, []byte(clash), 0600); err != nil {
		t.Fatal(err)
	}
	clashing, err := OpenSQLiteStorage(brokenPath)
	if err != nil {
		t.Fatal(err)
	}
	reported, _ := clashing.GetProviderApplicationSettings()
	if !strings.Contains(reported.ConfigError, "previous version") {
		t.Fatal("the clash was not reported as the waiting export", reported.ConfigError)
	}
	if got := sqliteCount(t, clashing, `SELECT count(*) FROM provider_instances`); got != 3 || reported.ConfigError == "" {
		t.Fatal("an export that cannot be written dropped instances or went unreported", got, reported.ConfigError)
	}
	// Once they fit, the waiting instances join the user's own, without a
	// restart, and settings stop reporting them.
	if err := os.WriteFile(brokenConfig, []byte(strings.Replace(clash, "~/.codex-work", "~/.codex-mine", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := clashing.ProviderSettings().Refresh(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clashing.Close() }()
	work, _ = clashing.ProviderSettings().Instance("codex-work")
	mine, _ := clashing.ProviderSettings().Instance("mine")
	if work.HomePath == nil || *work.HomePath != "~/.codex-work" || mine.HomePath == nil || *mine.HomePath != "~/.codex-mine" {
		t.Fatal("the waiting instances were not added beside the user's own", work, mine, clashing.ProviderSettings().Error())
	}
	if reported, _ := clashing.GetProviderApplicationSettings(); reported.ConfigError != "" {
		t.Fatal("settings still report an export that was made", reported.ConfigError)
	}
	if got := sqliteCount(t, clashing, `SELECT count(*) FROM sqlite_schema WHERE name IN ('provider_instances','provider_application_settings')`); got != 0 {
		t.Fatal("exported Provider tables were kept", got)
	}
}

// Upgrading lists every Chat in its Project as navigation listed it before:
// a Chat by the version it presents, with its side chats and edit versions
// inside it, an unsent Chat as a draft, and an agent Terminal session by its
// name and last use. A lost or reordered Chat would vanish from navigation.
// Each Worktree still presents the view it presented, which belongs to its
// Chat, so removing the Chat removes the view. The new-chat page, with what
// was typed there, becomes the draft. Every Thread still runs in its Chat's
// Worktree, and new messages still move the Chat up. A Thread keeps its
// revision, and no later write reuses a number given before, or the Desktop
// would keep a stale snapshot over the new one.
func TestSQLiteUpgradeListsEveryChatInItsProject(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "upgrade.sqlite")
	storage, err := connectSQLiteStorage(sqliteFileURL(path, "rwc"))
	if err == nil {
		err = storage.installSchema(sqliteSchemaV1)
	}
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteWorktrees(t, storage, "worktree", "hidden", "deleted")
	sqliteExec(t, storage, `UPDATE worktrees SET availability='removed' WHERE id IN ('hidden','deleted')`)
	sqliteExec(t, storage, `INSERT INTO removed_local_worktrees(project_id,path) VALUES ('project','/project/hidden')`)
	thread := func(id string, fields map[string]any) {
		snapshot := map[string]any{"id": id, "worktreeId": "worktree", "title": id, "messageCount": 1, "status": "idle", "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z"}
		for key, value := range fields {
			snapshot[key] = value
		}
		raw, _ := json.Marshal(snapshot)
		sqliteExec(t, storage, `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES (?,'worktree',?,'2026-01-01T00:00:00Z')`, id, string(raw))
	}
	message := func(thread, at string) {
		raw, _ := json.Marshal(map[string]any{"id": thread + at, "role": "user", "content": "hello"})
		sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES (?,?,?,?,?)`, thread+at, thread, string(raw), at, at)
	}
	thread("edited", map[string]any{"branch": map[string]any{"rootThreadId": "edited", "active": false}})
	message("edited", "2026-01-02T00:00:00Z")
	thread("edited-version", map[string]any{"parentThreadId": "edited", "branch": map[string]any{"rootThreadId": "edited", "active": true}})
	message("edited-version", "2026-01-04T00:00:00Z")
	thread("side", map[string]any{"parentThreadId": "edited-version", "createdBy": "side"})
	message("side", "2026-01-06T00:00:00Z")
	thread("plain", nil)
	message("plain", "2026-01-03T00:00:00Z")
	for id, activity := range map[string]string{
		"build": `{"id":"build","threadId":"plain","kind":"tool","status":"done","ordinal":1,"title":"make","detail":"built",
		  "payload":{"type":"commandExecution","command":"make","commandActions":[{"type":"unknown","command":"make"}]},
		  "tool":{"action":"run","actions":[{"type":"unknown","command":"make"}]}}`,
		"lookup": `{"id":"lookup","threadId":"plain","kind":"tool","status":"done","ordinal":2,"title":"search",
		  "payload":{"type":"mcpToolCall","result":{"content":[{"type":"text","text":"found it"}]}},
		  "tool":{"action":"tool","results":[{"kind":"text","text":"found it"}]}}`,
	} {
		sqliteExec(t, storage, `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES (?,'plain',?,'2026-01-03T00:00:00Z','2026-01-03T00:00:00Z')`, id, activity)
	}
	event := func(thread string, sequence int) {
		sqliteExec(t, storage, `INSERT INTO chat_events(sequence,event_id,thread_id,event_type,payload_json,created_at) VALUES (?,?,?,'thread.updated','{}','2026-01-03T00:00:00Z')`, sequence, fmt.Sprint(sequence), thread)
	}
	event("plain", 6)
	event("plain", 7)
	thread("gone", nil)
	event("gone", 40)
	sqliteExec(t, storage, `DELETE FROM chat_threads WHERE thread_id='gone'`)
	sqliteExec(t, storage, `DELETE FROM chat_events WHERE thread_id='gone'`)
	thread("unsent", map[string]any{"messageCount": 0, "draft": "half typed"})
	sqliteExec(t, storage, `INSERT INTO chat_landing(worktree_id,thread_id) VALUES ('worktree','unsent')`)
	view, _ := json.Marshal(map[string]any{"viewId": "terminal:session", "worktreeId": "worktree", "tabs": []map[string]any{
		{"id": "session", "kind": "terminal", "title": "Claude", "customTitle": "Deploy", "createdAt": "2026-01-01T00:00:00Z"}}})
	sqliteExec(t, storage, `INSERT INTO worktree_views(view_id,worktree_id,schema_version,snapshot_json,updated_at) VALUES ('terminal:session','worktree',1,?,'2026-01-01T00:00:00Z')`, string(view))
	sqliteExec(t, storage, `INSERT INTO worktree_active_views(worktree_id,view_id) VALUES ('worktree','terminal:session')`)
	sqliteExec(t, storage, `INSERT INTO terminal_agent_recovery(worktree_id,tab_id,pane_id,agent_kind,provider_session_id,cwd,config_json,status,captured_at,updated_at)
		VALUES ('worktree','session','pane','claude','native','/project/worktree','{}','live','2026-01-05T00:00:00Z','2026-01-05T00:00:00Z')`)
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err = OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	rows, err := storage.listChatHistory(t.Context(), c.ChatListRead{ProjectID: "project"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, row := range rows {
		at, _ := time.Parse(time.RFC3339Nano, row.sortAt)
		listed = append(listed, row.id+"="+row.thread.String+row.title.String+"@"+at.Format(time.RFC3339))
	}
	want := []string{"session=Deploy@2026-01-05T00:00:00Z", "edited=edited-version@2026-01-04T00:00:00Z", "plain=plain@2026-01-03T00:00:00Z"}
	if !slices.Equal(listed, want) {
		t.Fatalf("upgraded Project lists\n %v\nwant\n %v", listed, want)
	}
	for path, want := range map[string]bool{"/project/hidden": true, "/project/deleted": false} {
		if detached, err := storage.IsLocalWorktreeDetached("project", path); err != nil || detached != want {
			t.Fatalf("upgraded %s reads as hidden=%v, want %v: %v", path, detached, want, err)
		}
	}
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chats WHERE id='unsent' AND state='draft'`); got != 1 {
		t.Fatal("the unsent Chat was not kept as a draft")
	}
	if draft, err := storage.DraftChat(); err != nil || draft != "unsent" {
		t.Fatalf("the new-chat page is not the draft after upgrading: %q %v", draft, err)
	}
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chat_threads WHERE chat_id='edited'`); got != 3 {
		t.Fatalf("the edited Chat holds %d Threads, not its versions and side chat", got)
	}
	storage.mu.Lock()
	side, err := storage.chatThreadLocked("side")
	storage.mu.Unlock()
	if err != nil || side.WorktreeID != "worktree" {
		t.Fatalf("the side chat runs in %q after upgrading, not its Chat's Worktree: %v", side.WorktreeID, err)
	}
	transcript, err := storage.ReadChatSnapshot("plain", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]string{}
	for _, a := range transcript.Activities {
		if a.Tool != nil {
			shown[a.ID] = a.Detail
			for _, step := range a.Tool.Actions {
				shown[a.ID] += " $ " + step.Command
			}
			for _, result := range a.Tool.Results {
				shown[a.ID] += result.Text
			}
		}
	}
	if !maps.Equal(shown, map[string]string{"build": "built $ make", "lookup": "found it"}) {
		t.Fatalf("upgraded Codex tools show %v, not their output and steps", shown)
	}
	if transcript.SnapshotSequence != 7 {
		t.Fatalf("the upgraded Chat is at revision %d, not 7", transcript.SnapshotSequence)
	}
	if _, err := storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: "plain", Draft: "next"}); err != nil {
		t.Fatal(err)
	}
	if written, err := storage.ReadChatSnapshot("plain", 25, nil); err != nil || written.SnapshotSequence <= 40 {
		t.Fatalf("the first write after upgrading is not past every revision given before: %v", err)
	}
	message("plain", "2026-01-07T00:00:00Z")
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chats WHERE id='plain' AND julianday(sort_at)=julianday('2026-01-07T00:00:00Z')`); got != 1 {
		t.Fatal("a Chat no longer moves up with a new message after upgrading")
	}
	if active, err := storage.openedChatViewLocked(t.Context(), "worktree"); err != nil || active != "terminal:session" {
		t.Fatalf("the Worktree presents %q after upgrading, not its agent Terminal session: %v", active, err)
	}
	sqliteExec(t, storage, `DELETE FROM chats WHERE id='session'`)
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chat_views`); got != 0 {
		t.Fatal("the agent Terminal session's view outlived its Chat")
	}
}

// sqliteV1SideReferences is the side chat schema a version 1 database gained
// when it was opened.
func sqliteV1SideReferences() string {
	schema := `
CREATE TABLE chat_side_references (
 command_id TEXT PRIMARY KEY, thread_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE,
 parent_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE, session_id TEXT NOT NULL, assistant_id TEXT NOT NULL, history_ordinal INTEGER NOT NULL, retry_revision INTEGER);
CREATE INDEX chat_side_references_thread ON chat_side_references(thread_id);
CREATE TABLE chat_side_cuts (
 id INTEGER PRIMARY KEY AUTOINCREMENT, command_id TEXT UNIQUE NOT NULL REFERENCES chat_side_references ON UPDATE CASCADE ON DELETE CASCADE,
 parent_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE, failed_ids TEXT);
CREATE INDEX chat_side_cuts_parent ON chat_side_cuts(parent_id,id);
CREATE TABLE chat_side_versions (
 parent_id TEXT NOT NULL REFERENCES chat_threads ON DELETE CASCADE, source TEXT NOT NULL, item_id TEXT NOT NULL,
 first_cut INTEGER NOT NULL, last_cut INTEGER NOT NULL, snapshot_json TEXT,
 PRIMARY KEY(parent_id,source,item_id,last_cut)) WITHOUT ROWID;
CREATE TRIGGER chat_side_release_cut AFTER DELETE ON chat_side_cuts BEGIN
 DELETE FROM chat_side_versions WHERE parent_id=OLD.parent_id AND OLD.id BETWEEN first_cut AND last_cut
 AND NOT EXISTS (SELECT 1 FROM chat_side_cuts WHERE parent_id=OLD.parent_id AND id BETWEEN first_cut AND last_cut);
END;`
	for _, item := range []struct{ table, key string }{{"chat_messages", "message_id"}, {"chat_activities", "activity_id"}} {
		for _, change := range []struct{ event, timing, row, snapshot string }{
			{"INSERT", "AFTER", "NEW", "NULL"}, {"UPDATE", "BEFORE", "OLD", "OLD.snapshot_json"}, {"DELETE", "BEFORE", "OLD", "OLD.snapshot_json"},
		} {
			schema += strings.NewReplacer("@table", item.table, "@key", item.key, "@event", change.event, "@timing", change.timing, "@row", change.row, "@snapshot", change.snapshot).Replace(`
CREATE TRIGGER @table_side_@event @timing @event ON @table
WHEN EXISTS (SELECT 1 FROM chat_side_cuts WHERE parent_id=@row.thread_id)
BEGIN
 INSERT INTO chat_side_versions(parent_id,source,item_id,first_cut,last_cut,snapshot_json)
 SELECT @row.thread_id,'@table',@row.@key,min(id),max(id),@snapshot FROM chat_side_cuts
 WHERE parent_id=@row.thread_id AND id>coalesce((SELECT max(last_cut) FROM chat_side_versions
 WHERE parent_id=@row.thread_id AND source='@table' AND item_id=@row.@key),0)
 HAVING count(*)>0;
END;`)
		}
	}
	return schema
}

// A side question queued before upgrading must still answer from the parent
// history it was asked about, and a child's Turn that already reported to its
// parent must not report again.
func TestSQLiteUpgradeKeepsSideQuestionsAndAgentReports(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "upgrade.sqlite")
	storage, err := connectSQLiteStorage(sqliteFileURL(path, "rwc"))
	if err == nil {
		err = storage.installSchema(sqliteSchemaV1)
	}
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, sqliteV1SideReferences())
	seedSQLiteWorktrees(t, storage, "worktree")
	thread := func(id string, fields map[string]any) {
		snapshot := map[string]any{"id": id, "worktreeId": "worktree", "title": id, "messageCount": 1, "status": "idle", "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z"}
		for key, value := range fields {
			snapshot[key] = value
		}
		raw, _ := json.Marshal(snapshot)
		sqliteExec(t, storage, `INSERT INTO chat_threads(thread_id,worktree_id,snapshot_json,updated_at) VALUES (?,'worktree',?,'2026-01-01T00:00:00Z')`, id, string(raw))
	}
	message := func(content string) string {
		raw, _ := json.Marshal(map[string]any{"id": "reply", "threadId": "parent", "role": "assistant", "ordinal": 1, "content": content})
		return string(raw)
	}
	thread("parent", map[string]any{"activeTurnId": "owner", "status": "running"})
	thread("side", map[string]any{"parentThreadId": "parent", "createdBy": "side"})
	thread("child", map[string]any{"parentThreadId": "parent", "createdBy": "agent", "latestTurn": map[string]any{"turnId": "reported", "state": "done"}})
	sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES ('reply','parent',?,'2026-01-02T00:00:00Z','2026-01-02T00:00:00Z')`, message("asked about"))
	// A later question that already settled leaves its cut taken.
	for _, command := range []string{"queued", "settled"} {
		sqliteExec(t, storage, `INSERT INTO chat_side_references(command_id,thread_id,parent_id,session_id,assistant_id,history_ordinal) VALUES (?,'side','parent','','',0)`, command)
		sqliteExec(t, storage, `INSERT INTO chat_side_cuts(command_id,parent_id) VALUES (?,'parent')`, command)
	}
	sqliteExec(t, storage, `DELETE FROM chat_side_references WHERE command_id='settled'`)
	sqliteExec(t, storage, `UPDATE chat_messages SET snapshot_json=? WHERE message_id='reply'`, message("edited before upgrading"))
	sqliteExec(t, storage, `INSERT INTO chat_agent_commands(command_id,parent_thread_id,thread_id,prompt,status,created_at,updated_at,root_thread_id,root_turn_id,owner_turn_id,kind)
		VALUES ('task','parent','child','work','running','2026-01-02T00:00:00Z','2026-01-02T00:00:00Z','parent','owner','owner','task')`)
	sqliteExec(t, storage, `INSERT INTO chat_agent_notifications(notification_key,parent_thread_id,child_thread_id,created_at) VALUES ('child:child:reported','parent','child','2026-01-02T00:00:00Z')`)
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err = OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()

	quoted := func(command string) string {
		t.Helper()
		var body string
		if err := storage.conn.QueryRowContext(t.Context(), `SELECT body FROM (`+frozenReferenceItems+`) WHERE id='message:reply'`, command).Scan(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	storage.mu.Lock()
	side, err := storage.chatThreadLocked("side")
	if err == nil {
		err = storage.captureSideReferenceLocked(side, c.ChatSendInput{ThreadID: "side", CommandID: "asked-after"})
	}
	storage.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chat_side_references WHERE command_id='asked-after' AND cut>2`); got != 1 {
		t.Fatal("a question asked after upgrading reuses a cut given before")
	}
	sqliteExec(t, storage, `UPDATE chat_messages SET snapshot_json=? WHERE message_id='reply'`, message("edited after upgrading"))
	if got := quoted("queued"); got != "asked about" {
		t.Fatalf("the queued question quotes %q, not the history it was asked about", got)
	}
	if got := quoted("asked-after"); got != "edited before upgrading" {
		t.Fatalf("the question asked after upgrading quotes %q", got)
	}
	sqliteExec(t, storage, `DELETE FROM chat_side_references WHERE command_id IN ('queued','asked-after')`)
	if got := sqliteCount(t, storage, `SELECT count(*) FROM chat_side_versions`); got != 0 {
		t.Fatal("parent history outlived the questions that quoted it")
	}

	report := func(turn string) int {
		t.Helper()
		storage.mu.Lock()
		defer storage.mu.Unlock()
		child, err := storage.chatThreadLocked("child")
		if err == nil {
			child.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "done"}
			err = storage.enqueueAgentResultLocked(child)
		}
		if err != nil {
			t.Fatal(err)
		}
		return sqliteCount(t, storage, `SELECT count(*) FROM chat_agent_commands WHERE kind='notification' AND status='pending'`)
	}
	if report("reported") != 0 {
		t.Fatal("a child's Turn reported to its parent again after upgrading")
	}
	sqliteExec(t, storage, `UPDATE chat_agent_commands SET status='running' WHERE command_id='task'`)
	if report("next") != 1 {
		t.Fatal("a child's next Turn did not report to its parent")
	}
	sqliteExec(t, storage, `UPDATE chat_agent_commands SET status='running' WHERE command_id='task'`)
	if report("next") != 1 {
		t.Fatal("a child's next Turn did not report to its parent exactly once")
	}
}

func sqliteExec(t *testing.T, s *SQLiteStorage, query string, args ...any) {
	t.Helper()
	if _, err := s.conn.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}
func sqliteCount(t *testing.T, s *SQLiteStorage, query string, args ...any) int {
	t.Helper()
	var count int
	if err := s.conn.QueryRowContext(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// An interrupted first launch must never leave an empty database at the
// application path or prevent the next process from publishing a complete one.
func TestSQLiteInitializationCanRetryAfterProcessExit(t *testing.T) {
	t.Parallel()
	const fixture = "HEARTH_SQLITE_INIT_FIXTURE"
	if path := os.Getenv(fixture); path != "" {
		if err := sqlite.RegisterScalarFunction("hold_sqlite_init", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			fmt.Println("initializing")
			_, _ = io.Copy(io.Discard, os.Stdin)
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := createSQLiteDatabase(path, sqliteSchemaV1+"SELECT hold_sqlite_init();"); err != nil {
			t.Fatal(err)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "hearth.sqlite3")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteInitializationCanRetryAfterProcessExit$")
	child.Env = append(os.Environ(), fixture+"="+path)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	marker, err := bufio.NewReader(output).ReadString('\n')
	_, pathErr := os.Lstat(path)
	killErr := child.Process.Kill()
	_ = child.Wait()
	if marker != "initializing\n" || err != nil || killErr != nil || !errors.Is(pathErr, os.ErrNotExist) {
		t.Fatalf("first launch published an unfinished database: %q, %v, %v, %v", marker, err, killErr, pathErr)
	}
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	if got := sqliteCount(t, storage, "PRAGMA application_id"); got != sqliteApplicationID {
		t.Fatalf("new database has the wrong application identity: %#x", got)
	}
	if got := sqliteCount(t, storage, "PRAGMA user_version"); got != sqliteCurrentVersion() {
		t.Fatalf("new Native database has version %d", got)
	}
	if got := sqliteCount(t, storage, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='chat_turn_evidence'"); got != 1 {
		t.Fatal("fresh Native database did not publish its historical Diff schema")
	}
}

// A creator racing another opener must not overwrite its acknowledged data.
func TestSQLitePublishKeepsAnExistingDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hearth.sqlite3")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	seedSQLiteWorktrees(t, storage, "published")
	draft := sessionDraft(t, "published", "already committed")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{draft}); err != nil {
		t.Fatal(err)
	}
	// Resume an opener that observed a missing main before this writer published it.
	if _, err := os.Stat(path + "-wal"); err != nil {
		t.Fatal(err)
	}
	if err := initializeMissingSQLiteDatabase(path); err != nil {
		t.Fatalf("competing opener rejected the committed database with an active WAL: %v", err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	if err := createSQLiteDatabase(path, sqliteSchemaV1); !errors.Is(err, os.ErrExist) {
		t.Fatalf("a competing publisher did not reject the existing database: %v", err)
	}
	staged := filepath.Join(filepath.Dir(path), "competing.sqlite")
	if err := createSQLiteDatabase(staged, sqliteSchemaV1); err != nil {
		t.Fatal(err)
	}
	if err := publishSQLiteDatabaseWithLock(staged, path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("the locked publisher did not preserve the existing database: %v", err)
	}
	storage, err = OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	saved, err := storage.GetChatView("published")
	if err != nil || !reflect.DeepEqual(saved, draft) {
		t.Fatalf("the competing publisher lost acknowledged data: %v", err)
	}
}

func seedSQLiteWorktrees(t *testing.T, s *SQLiteStorage, ids ...string) {
	t.Helper()
	sqliteExec(t, s, `INSERT OR IGNORE INTO projects(id,name,root_path,vcs,created_at,updated_at) VALUES ('project','Project','/project','git','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, s, `INSERT OR IGNORE INTO project_host_bindings(id,project_id,host_key,root_path,snapshot_json) VALUES ('binding','project','local','/project',?)`, string(raw))
	for _, id := range ids {
		sqliteExec(t, s, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES (?,'project','binding',?,0,'available')`, id, "/project/"+id)
	}
}

// A permission choice applies only to this turn's session. Failed automatic
// replies must leave the request available for an explicit user decision.
func TestOpenCodeComposerPermissionOwnership(t *testing.T) {
	t.Parallel()
	if os.Getenv("HEARTH_RUN_NATIVE_RUNTIME_TESTS") != "1" {
		t.Skip("opt-in loopback Provider protocol check")
	}
	for _, tc := range []struct {
		name, decision, want string
		auto, fail, external bool
	}{
		{name: "allow once", decision: "accept", want: "once"},
		{name: "allow matching", decision: "acceptAlways", want: "always"},
		{name: "reject", decision: "decline", want: "reject"},
		{name: "automatic", auto: true},
		{name: "external reject", decision: "decline", want: "reject", external: true},
		{name: "external allow matching", decision: "acceptAlways", want: "always", external: true},
		{name: "failed automatic reply", decision: "accept", want: "once", auto: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "permission-ws")
			seedSQLiteThread(t, db, "permission-ws", "thread", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
			bus, _ := NewRuntimeEventBus("permission-test")
			service := &ChatService{storage: db, events: bus, resources: NewWorktreeResources()}
			submitted := make(chan struct{})
			replies := make(chan string, 4)
			failNext := tc.fail
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/command":
					_, _ = fmt.Fprint(w, `[{"name":"init"},{"source":"skill","name":"review","template":"owned template"}]`)
				case "/agent":
					_, _ = fmt.Fprint(w, "[]")
				case "/session/owned/command":
					var input struct {
						Command, Arguments string
						Parts              []map[string]string
					}
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Command != "init" || input.Arguments != "repo" || len(input.Parts) != 1 || input.Parts[0]["url"] != openCodeTextFile("chat-context.txt", "File: README.md")["url"] {
						t.Errorf("wrong native invocation: %+v %v", input, err)
					}
					close(submitted)
					<-r.Context().Done()
				case "/event":
					w.Header().Set("Content-Type", "text/event-stream")
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					select {
					case <-submitted:
					case <-r.Context().Done():
						return
					}
					for _, owner := range []string{"other", "owned"} {
						_, _ = fmt.Fprintf(w, "data: {\"type\":\"permission.asked\",\"properties\":{\"sessionID\":%q,\"id\":%q,\"permission\":\"read\",\"patterns\":[\"notes/today.txt\"],\"always\":[\"notes/*\"]}}\n\n", owner, owner)
					}
					if tc.external {
						_, _ = fmt.Fprintf(w, "data: {\"type\":\"permission.replied\",\"properties\":{\"sessionID\":\"owned\",\"requestID\":\"owned\",\"reply\":%q}}\n\n", tc.want)
					}
					_, _ = fmt.Fprint(w, "data: {\"type\":\"session.error\",\"properties\":{\"sessionID\":\"owned\"}}\n\n")
				case "/permission/owned/reply", "/permission/other/reply":
					var reply struct{ Reply string }
					if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
						t.Error(err)
					}
					replies <- r.URL.Path + " " + reply.Reply
					if failNext {
						failNext = false
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
					}
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p := chatProviderTurn{service: service, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "thread", MessageID: "user", Content: "/init repo", Document: json.RawMessage(`{"nativeCommand":"init"}`)}}, nativeID: "route", thread: c.ChatThread{ID: "thread", AutoAcceptPermissions: tc.auto}, config: c.ProviderInstanceConfig{Kind: "opencode", InstanceID: "provider", ServerURL: &server.URL}, selection: &c.ModelSelection{Model: "owner/model"}, resume: "owned", replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
			root := t.TempDir()
			env := map[string]string{"HOME": root}
			catalog := NewSkillCatalog(db, root, func() map[string]string { return env }, nil, nil, nil)
			_, command, err := catalog.resolveComposerInvocation(t.Context(), p.config, root, env, p.execution.input, p.execution.input.Content)
			if err != nil || command != "init" {
				t.Fatalf("native init selection: %s %v", command, err)
			}
			p.command = command
			p.input = []codex.TurnInput{{Type: "text", Text: "/init repo\n\nFile: README.md"}}
			body := "please /review this change"
			expanded, command, err := catalog.resolveComposerInvocation(t.Context(), p.config, root, env, c.ChatSendInput{Content: body}, body)
			if err != nil || command != "" || !strings.Contains(expanded, "owned template") || !strings.Contains(expanded, body) {
				t.Fatalf("inline Skill lost its instructions or arguments: %s %s %v", expanded, command, err)
			}
			mixed := c.ChatSendInput{Content: "/init /review repo"}
			if _, _, err := catalog.resolveComposerInvocation(t.Context(), p.config, root, env, mixed, mixed.Content); err == nil {
				t.Fatal("command silently discarded the selected native Skill")
			}
			err = p.runOpenCode(t.Context())
			if err == nil || !strings.Contains(err.Error(), "could not complete the response") {
				t.Fatalf("fixture did not reach permission handling: %v", err)
			}
			if tc.auto {
				select {
				case got := <-replies:
					if got != "/permission/owned/reply once" {
						t.Fatal("permission escaped the selected session", got)
					}
				default:
					t.Fatal("missing one-time reply")
				}
			}
			if len(replies) != 0 {
				t.Fatal("replied to an unowned permission")
			}
			if (p.requestIDs["owned"] != "") != (!tc.auto || tc.fail) || p.requestIDs["other"] != "" {
				t.Fatal("incorrect pending approval owner", p.requestIDs)
			}
			if tc.decision != "" {
				id := p.requestIDs["owned"]
				activity := p.execution.activities["request:"+id]
				if activity == nil || activity.Payload["path"] != "notes/today.txt" || activity.Payload["alwaysPatterns"] != "notes/*" {
					t.Fatalf("approval lost the current or future access scope: %+v", activity)
				}
				service.live = map[string]*chatExecution{"thread": p.execution}
				p.execution.providerReply = p.reply
				respond := func(decision string) error {
					params, _ := json.Marshal(map[string]string{"threadId": "thread", "requestId": id, "decision": decision})
					_, err := service.respondInteraction(t.Context(), c.Request{Method: "chat.approval.respond", Params: params})
					return err
				}
				if respond("acceptForSession") == nil || len(replies) != 0 {
					t.Fatal("a session-only choice must not grant broader matching permissions")
				}
				if tc.external {
					if activity.Payload["decision"] != tc.decision || activity.Status != "resolved" || activity.Payload["cancelled"] == true || respond(tc.decision) == nil || len(replies) != 0 {
						t.Fatalf("external decision lost or actionable twice: %+v", activity)
					}
					return
				}
				if err := respond(tc.decision); err != nil {
					t.Fatal(err)
				}
				if len(replies) != 1 {
					t.Fatalf("expected one approval reply, got %d", len(replies))
				}
				if got := <-replies; got != "/permission/owned/reply "+tc.want {
					t.Fatal("wrong approval scope", got)
				}
			}
		})
	}
}

// A durable Chat and its initial Tab are one ownership unit. Stale editors may
// not overwrite a newer draft, and a failed duplicate Tab create leaves neither
// an orphan Thread nor an additional navigation entry after reopening SQLite.
func TestChatCreationAndDraftOwnershipSurviveRestart(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "chat-worktree")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	bus, _ := NewRuntimeEventBus("chat-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	worktree, err := sessions.GetWorktree("chat-worktree")
	if err != nil {
		t.Fatal(err)
	}
	input := c.ChatTabCreateInput{WorktreeID: worktree.WorktreeID, TabID: "chat-tab", TargetGroupID: worktree.FocusedGroupID}
	created, err := service.CreateTab(input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateTab(input); err == nil {
		t.Fatal("duplicate Tab created another Thread")
	}
	document := json.RawMessage(`{"version":1,"contexts":[],"images":[],"interactions":{"request":{"answers":{"question":{"selected":["option"],"custom":"retained"}},"step":0}}}`)
	// A draft that cannot yet be sent still belongs to the user after restart.
	oversized := strings.Repeat("界", core.MaxChatMessageChars) + "🙂"
	saved, err := storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: created.Snapshot.Thread.ID, Draft: oversized, Document: document, ExpectedDraftRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: saved.ID, Draft: "stale window", ExpectedDraftRevision: 0}); err == nil {
		t.Fatal("stale editor overwrote a newer draft")
	}
	if err = sessions.Close(); err != nil {
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	threads, err := reopened.ListChatThreads("chat-worktree")
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 1 || threads[0].Draft != oversized || threads[0].DraftRevision != 1 || string(threads[0].DraftDocument) != string(document) {
		t.Fatal("Chat ownership or draft document lost on restart")
	}
	stored, err := reopened.GetChatView(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Tabs) != 1 || stored.Tabs[0].(*c.ChatTab).ThreadID != saved.ID {
		t.Fatal("Chat Tab and durable Thread separated")
	}
}

// An attachment copied for one Chat must never be read or forwarded by another Chat.
func TestChatAttachmentRemainsOwnedByImportingThread(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "attachment-worktree")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("attachment-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	worktree, err := sessions.GetWorktree("attachment-worktree")
	if err != nil {
		t.Fatal(err)
	}
	create := func(tabID string) string {
		result, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree.WorktreeID, TabID: tabID, TargetGroupID: worktree.FocusedGroupID})
		if err != nil {
			t.Fatal(err)
		}
		return result.Snapshot.Thread.ID
	}
	owner, other := create("attachment-owner"), create("other-chat")
	file, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: owner, Name: "note.txt", Data: []byte("test attachment")})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := json.Marshal(chatAttachments{Files: []c.ChatAttachment{*file}})
	if err != nil {
		t.Fatal(err)
	}
	input, err := service.resolveChatAttachments(c.ChatSendInput{ThreadID: owner, Document: doc}, "")
	if err != nil || len(input) != 1 || !strings.Contains(input[0].Text, "Uploaded file: note.txt") {
		t.Fatalf("owned copy was not resolved: %v, %v", input, err)
	}
	if _, err := service.resolveChatAttachments(c.ChatSendInput{ThreadID: other, Document: doc}, ""); err == nil {
		t.Fatal("forwarded an attachment from a different Chat")
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	item, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: owner, Name: "picture.png", Data: picture.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("shared captures retain the original images in history", func(t *testing.T) {
		thread := create("annotation-history")
		var contexts []c.ChatFileContext
		var images []c.ChatAttachment
		for i, capture := range []string{"first", "second", "first"} {
			img, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: thread, Name: "mark.png", Data: picture.Bytes()})
			if err != nil {
				t.Fatal(err)
			}
			images = append(images, *img)
			contexts = append(contexts, c.ChatFileContext{ID: fmt.Sprint(i + 1), BrowserAnnotation: &c.ChatBrowserAnnotation{SourceTabID: "tab", CaptureID: capture, ImageID: img.ID}})
		}
		raw, _ := json.Marshal(map[string]any{"contexts": contexts, "images": images})
		immutable := bytes.Clone(raw)
		result, media, panels := service.prepareAnnotationImages(c.ChatSendInput{ThreadID: thread, Document: raw})
		doc := core.ReadChatDocument("", result.Document)
		var sent chatAttachments
		if err := json.Unmarshal(result.Document, &sent); err != nil {
			t.Fatal(err)
		}
		if len(media) != 1 || panels["1"] != 1 || panels["3"] != 3 || panels["2"] != 0 || len(sent.Images) != 2 || len(doc.Contexts) != 3 || doc.Contexts[2].BrowserAnnotation.ImageID != images[0].ID || doc.Contexts[1].BrowserAnnotation.ImageID != images[1].ID || !bytes.Equal(raw, immutable) {
			t.Fatal("grouped annotation changed history or linked a different capture", doc)
		}
	})
	preview, err := service.readChatImage(owner, *item)
	if err != nil || !bytes.Equal(preview, picture.Bytes()) {
		t.Fatalf("owned image could not be previewed: %v", err)
	}
	if _, err := service.readChatImage(other, *item); err == nil {
		t.Fatal("previewed an image from a different Chat")
	}
	var orphan string
	for _, commit := range []bool{false, true} {
		batch := c.ChatAttachmentBatch{ThreadID: owner, BatchID: "138073b9-84cd-477c-a2fe-e3584321b09d", Commit: commit}
		pending, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: owner, BatchID: batch.BatchID, Name: "batch.png", Data: picture.Bytes()})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.readChatImage(owner, *pending); err == nil {
			t.Fatal("unaccepted selection exposed its image")
		}
		if err := service.finishAttachmentBatch(batch); err != nil {
			t.Fatal(err)
		}
		if commit {
			orphan = filepath.Join(service.chatAttachmentDirectory(owner), pending.ID)
		}
		_, err = service.readChatImage(owner, *pending)
		if (err == nil) != commit {
			t.Fatalf("cancelled or published image has incorrect ownership: commit=%v err=%v", commit, err)
		}
		if _, err = os.Stat(filepath.Join(service.chatAttachmentDirectory(owner), ".batch-"+batch.BatchID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("attachment staging survived completion", err)
		}
	}

	// Import a second batch whose image reached a durable message before restart.
	batch := c.ChatAttachmentBatch{ThreadID: other, BatchID: "924188f4-5348-4912-aa98-fdfa7ba8b619", Commit: true}
	durable, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: other, BatchID: batch.BatchID, Name: "sent.png", Data: picture.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	// Keep one more member in staging to simulate termination during publication.
	partial, err := service.importChatAttachment(c.ChatLocalAttachmentImport{ThreadID: other, BatchID: batch.BatchID, Name: "unused.png", Data: picture.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.finishAttachmentBatch(batch); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(service.chatAttachmentDirectory(other), ".batch-"+batch.BatchID)
	if err = os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(service.chatAttachmentDirectory(other), partial.ID), filepath.Join(stage, partial.ID)); err != nil {
		t.Fatal(err)
	}
	sentDoc, _ := json.Marshal(chatAttachments{Images: []c.ChatAttachment{*durable}})
	if err = storage.mutateChat(other, func(thread *c.ChatThread, w *chatWrite) error {
		w.Messages = append(w.Messages, c.ChatMessage{ID: "sent-attachment", ThreadID: other, Role: "user", Document: sentDoc, CreatedAt: chatNow(), UpdatedAt: chatNow()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(service.chatAttachmentDirectory(owner), ".pending-00000000-0000-4000-8000-000000000000")
	if err := os.Mkdir(staged, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "half.txt"), []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := storage.RecoverChatAttachments(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unclaimed batch member survived recovery: %v", err)
	}
	if _, err := service.readChatImage(other, *durable); err != nil {
		t.Fatalf("recovery removed a sent image: %v", err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged write survived restart cleanup: %v", err)
	}
	published := filepath.Join(service.chatAttachmentDirectory(owner), file.ID, file.Name)
	if _, err := os.Stat(published); err != nil {
		t.Fatalf("cleanup removed published data: %v", err)
	}
	doc, err = json.Marshal(chatAttachments{Files: []c.ChatAttachment{*file}, Images: []c.ChatAttachment{*item}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: owner, Draft: "keep my draft", Document: doc, ExpectedDraftRevision: 0}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(published); err != nil {
		t.Fatal(err)
	}
	send := c.ChatSendInput{ThreadID: owner, CommandID: "missing-attachment", MessageID: "missing-message", Content: "keep my draft", Document: doc, CreatedAt: chatNow()}
	var missing *c.RuntimeError
	if _, err := service.StartTurn(send); !errors.As(err, &missing) || missing.Code != "CHAT_ATTACHMENT_UNAVAILABLE" {
		t.Fatalf("missing attachment did not provide a recovery action: %v", err)
	}
	snapshot, err := storage.ReadChatSnapshot(owner, 25, nil)
	if err != nil || snapshot.Thread.Draft != send.Content || len(snapshot.Messages) != 0 {
		t.Fatalf("failed send consumed the draft: %v", err)
	}
	if err := os.WriteFile(published, []byte("test attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(service.chatAttachmentDirectory(owner), item.ID, item.Name)
	if err := os.WriteFile(imagePath, make([]byte, item.SizeBytes), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartTurn(send); !errors.As(err, &missing) || missing.Code != "CHAT_ATTACHMENT_UNAVAILABLE" {
		t.Fatalf("accepted same-size image with a damaged header: %v", err)
	}
	snapshot, err = storage.ReadChatSnapshot(owner, 25, nil)
	if err != nil || snapshot.Thread.Draft != send.Content || !bytes.Equal(snapshot.Thread.DraftDocument, doc) || len(snapshot.Messages) != 0 {
		t.Fatalf("rejected image submission changed the saved draft: %v", err)
	}
}

// A failed import must not leave a published copy that the caller cannot reference.
func TestChatAttachmentSyncFailureRemovesUnclaimedCopy(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	item := &c.ChatAttachment{ID: "00000000-0000-4000-8000-000000000001", Name: "note.txt"}
	failure := errors.New("directory sync failed")
	err = writeChatAttachment(root, root, item, []byte("attachment"), func(dir *os.Root, name string) error {
		if name == "." {
			if _, err := dir.Stat(filepath.Join(item.ID, item.Name)); err != nil {
				t.Fatal(err)
			}
			return failure
		}
		return nil
	})
	if !errors.Is(err, failure) {
		t.Fatal("import did not report the failed sync", err)
	}
	entries, err := os.ReadDir(root.Name())
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed import retained attachment copies: %v, %v", entries, err)
	}
}

// A failed Provider startup cannot lose the submitted draft or duplicate its
// durable message/receipt on replay. Recovery cannot overwrite a newer draft.
// An implicit default is bound exactly once at the first submission. Explicit
// system selection and legacy conversations keep their original account.
func TestFirstChatTurnFreezesDefaultAccount(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "account-binding")
	home := t.TempDir()
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", BinaryPath: "codex", LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage("{}")}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	account := "12345678-1234-4234-8234-123456789abc"
	now := chatNow()
	if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: home, Summary: c.ProviderManagedAccountSummary{
		AccountID: account, ProviderInstanceID: config.InstanceID, Provider: config.Kind, Email: "test@example.com",
		AuthStatus: "authenticated", CreatedAt: now, UpdatedAt: now, LastAuthenticatedAt: now,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveProviderAccountSelection(config.InstanceID, &account); err != nil {
		t.Fatal(err)
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("account-binding-runtime")
	defer bus.Close()
	// No registry means this regression exercises the durable admission
	// boundary without starting a real CLI with the caller’s configuration.
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	service.AttachAccounts(NewProviderAccountExecutions(storage, home, home, home, func() map[string]string { return nil }))
	worktree, err := sessions.GetWorktree("account-binding")
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name, initial, expected string
		hasMessages             bool
	}{
		{"default", "", account, false},
		{"system", "null", "", false},
		{"existing", "", "", true},
	} {
		created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree.WorktreeID, TabID: scenario.name, TargetGroupID: worktree.FocusedGroupID})
		if err != nil {
			t.Fatal(err)
		}
		id := created.Snapshot.Thread.ID
		if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
			model := "fixture"
			thread.ProviderInstanceID, thread.ModelID = &config.InstanceID, &model
			thread.ProviderAccountID = json.RawMessage(scenario.initial)
			if scenario.hasMessages {
				thread.ConfigurationLocked, thread.MessageCount = true, 1
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err = service.StartTurn(c.ChatSendInput{CommandID: scenario.name + "-command", ThreadID: id, MessageID: scenario.name + "-message", Content: "Fixture input", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		snapshot, err := storage.ReadChatSnapshot(id, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		var bound string
		_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &bound)
		if bound != scenario.expected {
			t.Fatalf("%s bound an unexpected account: %q", scenario.name, bound)
		}
	}
}

func TestChatStartupFailureRetainsIdempotentDraftRecovery(t *testing.T) {
	t.Parallel()
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued=%t", queued), func(t *testing.T) { verifyChatStartupFailureRecovery(t, queued) })
	}
}

func verifyChatStartupFailureRecovery(t *testing.T, queued bool) {
	t.Helper()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "startup")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("failure-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	worktree, err := sessions.GetWorktree("startup")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "startup", TabID: "failure-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		provider, model := "missing-provider", "missing-model"
		if queued {
			thread.Status = "running"
		}
		thread.ProviderInstanceID = &provider
		thread.ModelID = &model
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	text := "  original draft with whitespace\n"
	draft, err := storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: id, Draft: text, ExpectedDraftRevision: 0})
	if err != nil {
		t.Fatal(err)
	}
	input := c.ChatSendInput{CommandID: "failed-command", ThreadID: id, MessageID: "failed-user", Content: strings.TrimSpace(text), CreatedAt: chatNow(), ExpectedDraftRevision: &draft.DraftRevision}
	if queued {
		input.Mode = c.ChatSendQueue
	}
	input.ComposerDraft = &struct {
		Text     string          `json:"text"`
		Document json.RawMessage `json:"document,omitempty"`
	}{Text: text}
	ack, err := service.StartTurn(input)
	if err != nil {
		t.Fatal(err)
	}
	if queued {
		if ack.Disposition != "queued" || len(ack.Snapshot.Messages) != 0 {
			t.Fatal("queued draft entered history before dispatch")
		}
		err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
			thread.Status = "idle"
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.queueAction(id, "resume", "", nil); err != nil {
			t.Fatal(err)
		}
	} else if ack.Snapshot == nil || ack.Snapshot.Thread.Draft != "" || len(ack.Snapshot.Messages) != 1 || ack.Snapshot.Messages[0].ID != input.MessageID {
		t.Fatal("accepted send did not transfer the draft to its original timeline message")
	}
	deadline := time.Now().Add(2 * time.Second)
	var failed *c.ChatThreadSnapshot
	for {
		failed, err = storage.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		if failed.Thread.Status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup failure was never settled")
		}
		time.Sleep(time.Millisecond)
	}
	if failed.Thread.Status != "failed" || failed.Thread.LatestTurn.State != "failed" || failed.Messages[0].Status != "failed" || failed.Messages[0].TurnID != "" || failed.Messages[0].LogicalTurnID != failed.Thread.LatestTurn.TurnID {
		t.Fatal("failed startup misrepresented execution", failed)
	}
	if _, err = service.StartTurn(input); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, `SELECT count(*) FROM chat_messages WHERE thread_id=?`, id) != 1 || sqliteCount(t, storage, `SELECT count(*) FROM chat_command_receipts WHERE command_id=?`, input.CommandID) != 1 {
		t.Fatal("replayed submission duplicated user work")
	}
	restored, err := service.RestoreSubmission(id, input.CommandID, failed.Thread.DraftRevision, false)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Thread.Draft != text || !slices.Contains(restored.Thread.FailedComposerMessageIDs, input.MessageID) {
		t.Fatal("original editor text was not restored losslessly", restored.Thread)
	}
	// A separate pending recovery must retain its transcript when another draft
	// already owns the Composer; restoring old content must fail atomically.
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.ComposerSubmissions[0].Recovery = "pending"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RestoreSubmission(id, input.CommandID, restored.Thread.DraftRevision, false); err == nil {
		t.Fatal("recovery overwrote an occupied Composer")
	}
	retained, err := service.RestoreSubmission(id, input.CommandID, restored.Thread.DraftRevision, true)
	if err != nil {
		t.Fatal(err)
	}
	if retained.Thread.Draft != text || len(retained.Messages) != 1 {
		t.Fatal("retaining a failed submission damaged the newer draft or transcript")
	}
}

// The Runtime must not treat a Provider child completion as root completion,
// nor automatically dispatch durable queued work when recovering after a crash.
func TestChatProjectionAndRestartPreserveExecutionOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "projection")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	// This fixture binding contains only the actual fields needed to establish
	// local execution ownership for startup reconciliation.
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	bus, _ := NewRuntimeEventBus("projection-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	worktree, _ := sessions.GetWorktree("projection")
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "projection", TabID: "projection-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id, logical := created.Snapshot.Thread.ID, "root-turn"
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status = "running"
		thread.ActiveTurnID = &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: "queued", MessageID: "queued-message", Content: "requires explicit resume", CreatedAt: chatNow()}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	execution := &chatExecution{logicalTurn: logical, input: c.ChatSendInput{ThreadID: id}}
	if err = service.projectCodex(execution, "native-root", codex.Message{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"native-child","turn":{"id":"child-turn","status":"completed"}}`)}); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := storage.ReadChatSnapshot(id, 25, nil)
	if snapshot.Thread.Status != "running" {
		t.Fatal("child completion released root execution")
	}
	// A final snapshot must correct the displayed tool without losing its earlier
	// stdin or converting a refusal into a successful execution after reload.
	for _, event := range []struct{ method, params string }{
		{"warning", `{"threadId":"native-root","message":"A configuration option is deprecated"}`},
		{"item/commandExecution/terminalInteraction", `{"threadId":"native-root","turnId":"root-turn","itemId":"cmd","stdin":"q\n"}`},
		{"item/started", `{"threadId":"native-root","turnId":"root-turn","item":{"type":"commandExecution","id":"cmd","command":"test"}}`},
		{"item/completed", `{"threadId":"native-root","turnId":"root-turn","item":{"type":"commandExecution","id":"cmd","command":"test","status":"declined"}}`},
		{"item/started", `{"threadId":"native-root","turnId":"root-turn","item":{"type":"commandExecution","id":"cmd","command":"test"}}`},
	} {
		if err := service.projectCodex(execution, "native-root", codex.Message{Method: event.method, Params: json.RawMessage(event.params)}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err = storage.ReadChatSnapshot(id, 25, nil)
	if err != nil || len(snapshot.Activities) != 1 {
		t.Fatal("duplicate or missing tool", err)
	}
	a := snapshot.Activities[0]
	if a.Tool == nil || a.Status != "declined" || a.Payload["terminalInput"] != "q\n" {
		t.Fatal("lost terminal input or refusal", a)
	}
	// The adapter's event route must never become a persisted native identity.
	// A restored reply must remain attributable to the Provider that owns it.
	delta := codex.Message{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"local-route","turnId":"root-turn","itemId":"native-reply","delta":"hello"}`)}
	if err = service.projectProviderTurn(execution, "pi", "local-route", "pi-session", delta); err != nil {
		t.Fatal(err)
	}
	snapshot, err = storage.ReadChatSnapshot(id, 25, nil)
	if err != nil || len(snapshot.Messages) != 1 {
		t.Fatalf("Provider reply was not persisted: %v", err)
	}
	var refs map[string]string
	if err = json.Unmarshal(snapshot.Messages[0].NativeRefs, &refs); err != nil || refs["provider"] != "pi" || refs["sessionId"] != "pi-session" {
		t.Fatalf("Provider reply lost its native owner: %v %v", refs, err)
	}
	if err = storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		now := chatNow()
		// An existing transcript may have saved a diagnostic between real activities.
		write.Activities = append(write.Activities, c.ChatActivity{ID: "legacy-diagnostic", ThreadID: id, LogicalTurnID: logical, Kind: "warning", EventType: "warning", Status: "done", CreatedAt: now, UpdatedAt: now})
		write.Activities = append(write.Activities, c.ChatActivity{ID: "pending-crash-approval", ThreadID: id, LogicalTurnID: logical, RequestID: "42", Kind: "approval", Status: "pending", Payload: map[string]any{"turnId": "native-turn"}, CreatedAt: now, UpdatedAt: now})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = service.RecoverStartup(); err != nil {
		t.Fatal(err)
	}
	snapshot, err = storage.ReadChatSnapshot(id, 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Activities) != 2 || snapshot.Activities[1].Status != "resolved" {
		t.Fatal("crashed approval retained process authority", snapshot.Activities)
	}
	if _, err := service.Handle(context.Background(), c.Request{Method: "chat.approval.respond", Params: json.RawMessage(`{"threadId":"` + id + `","requestId":"42","decision":"accept"}`)}); err == nil {
		t.Fatal("persisted approval authorized a restarted process")
	}
	if snapshot.Thread.Status != "interrupted" || snapshot.Thread.ActiveTurnID != nil || snapshot.Thread.LatestTurn.State != "interrupted" || !snapshot.Thread.MessageQueue.Paused || snapshot.Thread.MessageQueue.Reason != "restarted" || len(snapshot.Thread.MessageQueue.Items) != 1 {
		t.Fatal("restart lost execution uncertainty or authorized queued work", snapshot.Thread)
	}
}

// Killing the writer on either side of COMMIT must retain only complete Chat
// mutations. The child uses the production Chat write transaction and driver.
func TestChatEvidenceSurvivesProcessExitAtCommitBoundary(t *testing.T) {
	t.Parallel()
	const fixture = "HEARTH_CHAT_STORAGE_CRASH_FIXTURE"
	if mode := os.Getenv(fixture); mode != "" {
		hold := func() {
			fmt.Println("at-boundary")
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
		if err := sqlite.RegisterScalarFunction("hold_chat_commit", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			hold()
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		store, err := OpenSQLiteStorage(os.Getenv(fixture + "_PATH"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = store.Close() }()
		if mode == "before" {
			sqliteExec(t, store, `CREATE TEMP TRIGGER hold_before_commit AFTER UPDATE OF revision ON chat_threads BEGIN SELECT hold_chat_commit(); END`)
		}
		if err := writeCrashEvidence(store); err != nil {
			t.Fatal(err)
		}
		if mode == "after" {
			hold()
		}
		return
	}
	for _, mode := range []string{"before", "after"} {
		t.Run(mode, func(t *testing.T) {
			store, path := sqliteFixture(t)
			seedSQLiteWorktrees(t, store, "crash-worktree")
			seedSQLiteThread(t, store, "crash-worktree", "crash-thread", nil)
			if _, err := store.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: "crash-thread", Draft: "already saved"}); err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChatEvidenceSurvivesProcessExitAtCommitBoundary$")
			child.Env = append(os.Environ(), fixture+"="+mode, fixture+"_PATH="+path)
			input, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = input.Close() }()
			output, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(output)
			marker, err := reader.ReadString('\n')
			killErr := child.Process.Kill()
			_ = child.Wait()
			if marker != "at-boundary\n" || err != nil || killErr != nil {
				t.Fatalf("writer did not reach %s commit: %q %v %v", mode, marker, err, killErr)
			}
			store, err = OpenSQLiteStorage(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			want := 0
			if mode == "after" {
				want = 1
			}
			for _, query := range []string{
				`SELECT count(*) FROM chat_messages WHERE message_id='crash-message'`,
				`SELECT count(*) FROM chat_activities WHERE activity_id='crash-activity'`,
				`SELECT count(*) FROM chat_turn_evidence WHERE thread_id='crash-thread'`,
				`SELECT count(*) FROM chat_turn_evidence_blobs`,
			} {
				if got := sqliteCount(t, store, query); got != want {
					t.Fatalf("split recovery after %s commit: got %d want %d for %s", mode, got, want, query)
				}
			}
			snapshot, err := store.ReadChatSnapshot("crash-thread", 25, nil)
			if err != nil || snapshot.Thread.Draft != "already saved" {
				t.Fatalf("interrupted transaction discarded the earlier draft: %v", err)
			}
		})
	}
}

func writeCrashEvidence(store *SQLiteStorage) error {
	evidence, err := prepareTurnEvidence([]c.SourceControlDiff{{Path: "file.txt", State: "text", Original: "first", Modified: "second"}})
	if err != nil {
		return err
	}
	return store.mutateChat("crash-thread", func(thread *c.ChatThread, write *chatWrite) error {
		now := chatNow()
		write.EvidenceTurnID, write.Evidence = "crash-turn", evidence
		write.Messages = []c.ChatMessage{{ID: "crash-message", ThreadID: thread.ID, Ordinal: 1, Role: "assistant", Source: "user", Stream: "assistant", Content: "durable reply", Status: "done", CreatedAt: now, UpdatedAt: now}}
		write.Activities = []c.ChatActivity{{ID: "crash-activity", ThreadID: thread.ID, LogicalTurnID: "crash-turn", Ordinal: 2, Kind: "tool", EventType: "codex.diff.updated", Status: "done", CreatedAt: now, UpdatedAt: now}}
		return nil
	})
}

// SQLite reporting a full disk must not confirm or partially save a Chat write.
func TestChatStorageFullLeavesPreviousDraftAndDiffIntact(t *testing.T) {
	t.Parallel()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "crash-worktree")
	seedSQLiteThread(t, store, "crash-worktree", "crash-thread", nil)
	if _, err := store.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: "crash-thread", Draft: "already saved"}); err != nil {
		t.Fatal(err)
	}
	pages := sqliteCount(t, store, "PRAGMA page_count")
	sqliteExec(t, store, fmt.Sprintf("PRAGMA max_page_count=%d", pages))
	err := store.mutateChat("crash-thread", func(thread *c.ChatThread, write *chatWrite) error {
		thread.Draft = strings.Repeat("uncommitted", 220_000)
		write.EvidenceTurnID = "full-turn"
		write.Evidence = []storedTurnEvidence{{path: "file.txt", hash: "fixture", summary: "{}", zip: make([]byte, 2<<20), size: 2 << 20}}
		return nil
	})
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code()&0xff != sqlitelib.SQLITE_FULL {
		t.Fatalf("failed to exercise SQLite full condition: %v", err)
	}
	assertWireError := func(writeErr error, code string) {
		t.Helper()
		var output bytes.Buffer
		request := strings.NewReader(`{"kind":"request","id":"save","method":"chat.draft.update"}` + "\n")
		err := ServeContext(t.Context(), request, &output, func(context.Context, c.Request) (any, error) { return nil, writeErr })
		var response c.Response
		if err != nil || json.Unmarshal(output.Bytes(), &response) != nil || response.OK || response.Error == nil || response.Error.Code != code {
			t.Fatalf("expected %s response, got %s (%v)", code, output.String(), err)
		}
	}
	assertWireError(err, "SQLITE_FULL")
	sqliteExec(t, store, "PRAGMA query_only = ON")
	_, err = store.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: "crash-thread", Draft: "unsaved", ExpectedDraftRevision: 1})
	assertWireError(err, "SQLITE_READONLY")
	snapshot, err := store.ReadChatSnapshot("crash-thread", 25, nil)
	if err != nil || snapshot.Thread.Draft != "already saved" || sqliteCount(t, store, "SELECT count(*) FROM chat_turn_evidence_blobs") != 0 {
		t.Fatalf("failed write changed saved data: %v", err)
	}
}

// Tool output must survive a reopen in full, while structured credentials and
// duplicate output must not reach the main database or its journal.
func TestChatToolStoragePreservesOutputWithoutPersistingCredentials(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "tool-storage")
	seedSQLiteThread(t, storage, "tool-storage", "thread", nil)
	bus, _ := NewRuntimeEventBus("tool-storage")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	logical := "turn"
	if err := storage.mutateChat("thread", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.ActiveTurnID = "running", &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	output := strings.Repeat("complete command output\n", 18_000)
	item := map[string]any{
		"id": "tool", "type": "commandExecution", "command": "fixture",
		"aggregatedOutput": output,
		"headers":          map[string]any{"Authorization": "synthetic-token-fixture", "Content-Type": "text/plain"},
		"credentials":      []any{map[string]any{"api_key": "synthetic-key-fixture"}},
	}
	payload, _ := json.Marshal(map[string]any{"threadId": "native", "turnId": "native-turn", "item": item})
	execution := &chatExecution{logicalTurn: logical, input: c.ChatSendInput{ThreadID: "thread"}}
	if err := service.projectCodex(execution, "native", codex.Message{Method: "item/completed", Params: payload}); err != nil {
		t.Fatal(err)
	}
	question := json.RawMessage(`{"threadId":"native","turnId":"native-turn","itemId":"question","questions":[{"id":"secret","header":"Password","question":"Enter the password","isSecret":true,"default":"synthetic-default-fixture","prefill":"synthetic-prefill-fixture"}]}`)
	if err := service.projectCodex(execution, "native", codex.Message{ID: json.RawMessage(`"question-id"`), Method: "item/tool/requestUserInput", Params: question}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(candidate)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"synthetic-token-fixture", "synthetic-key-fixture", "synthetic-default-fixture", "synthetic-prefill-fixture"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatalf("structured credential was written to %s", filepath.Base(candidate))
			}
		}
	}
	if err := sessions.Close(); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	snapshot, err := reopened.ReadChatSnapshot("thread", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, activity := range snapshot.Activities {
		if activity.EventType == "item.completed" {
			if activity.Detail != output || activity.Payload["aggregatedOutput"] != nil {
				t.Fatal("reopened command lost output or kept a duplicate")
			}
			return
		}
	}
	t.Fatal("reopened Chat lost the completed command")
}

// The Desktop's transcript may leave out a large finished tool output, but
// the user can always read all of it back, with every command step. The
// Runtime's own reads keep it, so nothing it writes back can lose it.
func TestChatToolOutputLeftOutOfThePageReadsBackWhole(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "tool-output")
	// The tool rows belong to an Agent, whose own page leaves them out too.
	seedSQLiteThread(t, storage, "tool-output", "parent", nil)
	seedSQLiteThread(t, storage, "tool-output", "thread", map[string]any{"parentThreadId": "parent", "createdBy": "agent"})
	bus, _ := NewRuntimeEventBus("tool-output")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	service.OmitToolOutput()
	defer service.Close()
	logical := "turn"
	if err := storage.mutateChat("thread", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.ActiveTurnID = "running", &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	command := strings.Repeat("build output line\n", 2_000)
	lookup := strings.Repeat("documentation result\n", 2_000)
	execution := &chatExecution{logicalTurn: logical, input: c.ChatSendInput{ThreadID: "thread"}}
	for _, item := range []map[string]any{
		{"id": "build", "type": "commandExecution", "command": "make", "status": "completed", "aggregatedOutput": command,
			"commandActions": []any{map[string]any{"type": "unknown", "command": "make"}}},
		{"id": "lookup", "type": "mcpToolCall", "server": "docs", "tool": "search", "status": "completed",
			"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": lookup}}}},
	} {
		payload, _ := json.Marshal(map[string]any{"threadId": "native", "turnId": "native-turn", "item": item})
		if err := service.projectCodex(execution, "native", codex.Message{Method: "item/completed", Params: payload}); err != nil {
			t.Fatal(err)
		}
	}
	output := func(a c.ChatActivity) string {
		text := a.Detail
		for _, result := range a.Tool.Results {
			text += result.Text
		}
		return text
	}
	read := func(input c.ChatHistoryRead) *c.ChatThreadSnapshot {
		t.Helper()
		raw, _ := json.Marshal(input)
		value, err := service.Handle(t.Context(), c.Request{Method: "chat.thread.get", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		return value.(*c.ChatThreadSnapshot)
	}
	want := map[string]string{"build": command, "lookup": lookup}
	page := read(c.ChatHistoryRead{WorktreeID: "tool-output", ThreadID: "thread"})
	internal, err := storage.ReadChatSnapshot("thread", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"parentThreadId": "parent", "agentId": "thread"})
	agent, err := service.Handle(t.Context(), c.Request{Method: "chat.agents.read", Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	if detail := agent.(*c.ChatAgentDetail); len(detail.Activities) != len(page.Activities) {
		t.Fatalf("the Agent page lost tool rows: %d of %d", len(detail.Activities), len(page.Activities))
	} else {
		for i, shown := range detail.Activities {
			if want[shown.ItemID] != "" && (!shown.OutputOmitted || output(shown) != "" || shown.ThreadID != "thread") {
				t.Fatalf("the Agent page carried the whole output of %s or cannot read it back", shown.ItemID)
			}
			page.Activities[i] = shown
		}
	}
	for _, shown := range page.Activities {
		item := shown.ItemID
		if want[item] == "" {
			continue
		}
		if !shown.OutputOmitted || output(shown) != "" {
			t.Fatalf("the page carried the whole output of %s", item)
		}
		whole := read(c.ChatHistoryRead{WorktreeID: "tool-output", ThreadID: "thread", ActivityID: shown.ID}).Activities[0]
		if whole.OutputOmitted || output(whole) != want[item] {
			t.Fatalf("expanding %s did not read its whole output back", item)
		}
		if item == "build" && (len(whole.Tool.Actions) != 1 || whole.Tool.Actions[0].Command != "make") {
			t.Fatalf("expanding the command lost its steps: %+v", whole.Tool.Actions)
		}
		kept := slices.IndexFunc(internal.Activities, func(a c.ChatActivity) bool { return a.ID == shown.ID })
		if kept < 0 || internal.Activities[kept].OutputOmitted || output(internal.Activities[kept]) != want[item] {
			t.Fatalf("the Runtime's own read of %s lost its output", item)
		}
		delete(want, item)
	}
	if len(want) != 0 {
		t.Fatalf("the page lost tool rows: %v", want)
	}
}

// A restart must release an abandoned plan implementation without implementing
// it again or overwriting the user's independent feedback draft.
func TestChatPlanReservationCannotOutliveRuntime(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "plan-worktree")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("plan-restart")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	worktree, _ := sessions.GetWorktree("plan-worktree")
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "plan-worktree", TabID: "plan-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	err = storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		now := chatNow()
		thread.Draft = "Keep this feedback"
		thread.InteractionMode = "default"
		thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: "decision", MessageID: "plan", TurnID: "previous-turn"})
		thread.PlanExecution, _ = json.Marshal(chatPlanExecution{TargetThreadID: id, TargetMessageID: "attempt"})
		write.Messages = append(write.Messages, c.ChatMessage{ID: "plan", ThreadID: id, TurnID: "previous-turn", LogicalTurnID: "previous-turn", Role: "assistant", Status: "done", Stream: "assistant", ProposedPlan: true, Content: "Use the approved plan.", CreatedAt: now, UpdatedAt: now})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.dismissChatPlan(id, "decision"); err == nil {
		t.Fatal("a reserved plan permitted a competing decision")
	}
	if err := service.RecoverStartup(); err != nil {
		t.Fatal(err)
	}
	got, err := storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.ActivePlan != nil || len(got.Thread.PlanExecution) != 0 || got.Thread.InteractionMode != "default" || got.Thread.Draft != "Keep this feedback" || len(got.Messages) != 1 || got.Messages[0].ID != "plan" {
		t.Fatalf("restart must keep the plan in history and restore the ordinary Composer with its draft: %+v", got.Thread)
	}
}

// Once an implementation is accepted, Composer must let the user continue from
// that attempt without approving the same plan again or losing their draft.
func TestChatPlanExecutionConsumesDecision(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name, providerStatus, wantStatus string
		newChat, stop                    bool
	}{
		{name: "user Stop", stop: true, wantStatus: "interrupted"},
		{name: "provider failure", providerStatus: "failed", wantStatus: "failed"},
		{name: "provider interruption in a new Chat", newChat: true, providerStatus: "interrupted", wantStatus: "interrupted"},
		{name: "provider startup failure in a new Chat", newChat: true, wantStatus: "failed"},
		{name: "success", providerStatus: "completed", wantStatus: "idle"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			storage, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, storage, "plan-worktree")
			sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions.Close() }()
			bus, _ := NewRuntimeEventBus("plan-execution")
			service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
			defer service.Close()
			owner := "source"
			seedSQLiteThread(t, storage, "plan-worktree", owner, map[string]any{"providerInstanceId": "codex", "interactionMode": "plan"})
			target := owner
			if scenario.newChat {
				target = "target"
				seedSQLiteThread(t, storage, "plan-worktree", target, map[string]any{"providerInstanceId": "codex", "interactionMode": "default"})
			}
			now := chatNow()
			plan := chatPlanSource{ThreadID: owner, MessageID: "plan", RequestID: "decision"}
			if err := storage.mutateChat(owner, func(thread *c.ChatThread, write *chatWrite) error {
				thread.Draft = "Keep this feedback"
				thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: plan.RequestID, MessageID: plan.MessageID, TurnID: "planning"})
				write.Messages = append(write.Messages, c.ChatMessage{ID: plan.MessageID, ThreadID: owner, LogicalTurnID: "planning", Role: "assistant", Status: "done", Stream: "assistant", ProposedPlan: true, Content: "Use the approved plan.", CreatedAt: now, UpdatedAt: now})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			turn := "implementation"
			document, _ := json.Marshal(map[string]chatPlanSource{"sourcePlan": plan})
			execution := &chatExecution{logicalTurn: turn, input: c.ChatSendInput{ThreadID: target, MessageID: "attempt", Document: document}}
			if err := storage.mutateChat(target, func(thread *c.ChatThread, _ *chatWrite) error {
				if _, err := storage.reserveChatPlanLocked(thread, &plan, execution.input.MessageID); err != nil {
					return err
				}
				thread.Status, thread.ActiveTurnID = "running", &turn
				thread.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "running", RequestedAt: now}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if scenario.stop {
				execution.stoppedAt, execution.stopDone = time.Now(), make(chan struct{})
				close(execution.stopDone)
			}
			if scenario.providerStatus == "" {
				service.finishExecution(execution, target, errors.New("provider connection closed"))
			} else {
				params, _ := json.Marshal(map[string]any{"threadId": "native", "turn": map[string]string{"id": "native-turn", "status": scenario.providerStatus}})
				if err := service.projectCodex(execution, "native", codex.Message{Method: "turn/completed", Params: params}); !errors.Is(err, errChatTurnComplete) {
					t.Fatal(err)
				}
			}
			got, err := storage.ReadChatSnapshot(owner, 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.ActivePlan != nil || len(got.Thread.PlanExecution) != 0 || got.Thread.InteractionMode != "default" || got.Thread.Draft != "Keep this feedback" || len(got.Messages) != 1 || got.Messages[0].ID != plan.MessageID {
				t.Fatalf("source must return to the ordinary Composer and keep its draft and plan history: %+v", got)
			}
			if recorded := len(got.Thread.ImplementedPlans) != 0; recorded != (scenario.wantStatus == "idle") {
				t.Fatalf("implementation history misrepresents the outcome: %s", got.Thread.ImplementedPlans)
			}
			got, err = storage.ReadChatSnapshot(target, 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.Thread.Status != scenario.wantStatus || got.Thread.InteractionMode != "default" {
				t.Fatalf("implementation Chat has wrong final status or mode: %+v", got.Thread)
			}
		})
	}
}

// Queue editing transfers a submission only into an empty revision-owned draft;
// a stale editor cannot consume the queued item or overwrite newer user input.
func TestChatQueueEditPreservesNewerDraft(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "queue-worktree")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("queue-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	worktree, _ := sessions.GetWorktree("queue-worktree")
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "queue-worktree", TabID: "queue-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	doc := json.RawMessage(`{"version":1,"contexts":[],"images":[],"body":{"text":"original"}}`)
	err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Draft = "newer draft"
		thread.DraftRevision = 3
		thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: "queue-command", MessageID: "queue-message", Content: "original", Document: doc, CreatedAt: chatNow()}}, Paused: true, Reason: "stopped"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	revision := int64(3)
	if _, err = service.queueAction(id, "edit", "queue-message", &revision); err == nil {
		t.Fatal("queue edit overwrote a newer draft")
	}
	snapshot, _ := storage.ReadChatSnapshot(id, 25, nil)
	if snapshot.Thread.Draft != "newer draft" || len(snapshot.Thread.MessageQueue.Items) != 1 {
		t.Fatal("failed edit consumed queue ownership")
	}
	if _, err = storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: id, Draft: "", ExpectedDraftRevision: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.queueAction(id, "edit", "queue-message", &revision); err == nil {
		t.Fatal("stale revision consumed queue")
	}
	revision = 4
	snapshot, err = service.queueAction(id, "edit", "queue-message", &revision)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Thread.Draft != "original" || string(snapshot.Thread.DraftDocument) != string(doc) || len(snapshot.Thread.MessageQueue.Items) != 0 || snapshot.Thread.DraftRevision != 5 {
		t.Fatal("queue transfer lost content or document", snapshot.Thread)
	}
}

// Clearing pending messages must preserve the active turn and the user's draft.
func TestChatQueueClearPreservesActiveTurnAndDraft(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	const worktreeID, threadID, turnID = "queue-worktree", "thread", "active-turn"
	seedSQLiteWorktrees(t, storage, worktreeID)
	seedSQLiteThread(t, storage, worktreeID, threadID, nil)
	now := chatNow()
	active := c.ChatComposerSubmission{CommandID: "active", MessageID: "active-message", ThreadID: threadID, Status: "accepted", Dispatched: true}
	items := []c.ChatQueuedMessage{
		{CommandID: "first", MessageID: "first-message", Content: "first", CreatedAt: now},
		{CommandID: "second", MessageID: "second-message", Content: "second", CreatedAt: now},
	}
	draftDocument := json.RawMessage(`{"version":1,"images":[{"id":"draft-image"}]}`)
	if err := storage.mutateChat(threadID, func(thread *c.ChatThread, write *chatWrite) error {
		thread.Status = "running"
		runningTurn := turnID
		thread.ActiveTurnID = &runningTurn
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: turnID, State: "running", RequestedAt: now}
		thread.Draft, thread.DraftDocument, thread.DraftRevision = "unfinished", draftDocument, 7
		thread.MessageQueue = &c.ChatMessageQueue{Items: items, Paused: true, Reason: "stopped"}
		thread.ComposerSubmissions = []c.ChatComposerSubmission{active}
		for _, item := range items {
			thread.ComposerSubmissions = append(thread.ComposerSubmissions, c.ChatComposerSubmission{
				CommandID: item.CommandID, MessageID: item.MessageID, ThreadID: threadID, Status: "queued", WasQueued: true,
			})
		}
		write.Messages = []c.ChatMessage{{
			ID: active.MessageID, ThreadID: threadID, LogicalTurnID: turnID, Ordinal: 1,
			Role: "user", Stream: "assistant", Status: "pending", Content: "running", CreatedAt: now, UpdatedAt: now,
		}}
		thread.MessageCount, thread.NextOrdinal = 1, 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("queue-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()

	for attempt := range 2 {
		result, err := service.Handle(context.Background(), c.Request{
			Method: "chat.queue.action", Params: json.RawMessage(`{"threadId":"thread","action":"clear"}`),
		})
		if err != nil {
			t.Fatalf("clear attempt %d: %v", attempt, err)
		}
		snapshot := result.(*c.ChatThreadSnapshot)
		thread := snapshot.Thread
		if q := thread.MessageQueue; q != nil && len(q.Items) > 0 {
			t.Fatal("cleared messages remained queued", q.Items)
		}
		if thread.ActiveTurnID == nil || *thread.ActiveTurnID != turnID || thread.Status != "running" ||
			len(snapshot.Messages) != 1 || snapshot.Messages[0].ID != active.MessageID ||
			thread.Draft != "unfinished" || thread.DraftRevision != 7 || string(thread.DraftDocument) != string(draftDocument) {
			t.Fatal("clearing the queue touched the active turn or draft", thread)
		}
		storage.mu.Lock()
		persisted, err := storage.chatThreadLocked(threadID)
		storage.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		submissions := persisted.ComposerSubmissions
		if len(submissions) != 3 || submissions[0].Status != active.Status || !submissions[0].Dispatched {
			t.Fatal("clearing changed the active submission", submissions)
		}
		for _, submission := range submissions[1:] {
			if submission.Status != "cancelled" || submission.Recovery != "retained" {
				t.Fatal("a cleared submission did not retain its recovery record", submission)
			}
		}
	}
}

// A new submission must stay behind a paused queue, even with no active turn.
func TestChatComposerSendRespectsPausedQueue(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "queue-worktree")
	first := c.ChatQueuedMessage{CommandID: "first", MessageID: "first-message", Content: "first", CreatedAt: chatNow()}
	seedSQLiteThread(t, storage, "queue-worktree", "thread", map[string]any{
		"providerInstanceId": "provider", "modelId": "model", "messageQueue": c.ChatMessageQueue{Items: []c.ChatQueuedMessage{first}},
	})
	bus, _ := NewRuntimeEventBus("queue-runtime")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	if _, err := service.queueAction("thread", "pause", "", nil); err != nil {
		t.Fatal(err)
	}
	service.dispatchQueuedLocked("thread", false)
	input := c.ChatSendInput{ThreadID: "thread", MessageID: "second-message", CommandID: "second",
		Content: "second\n\nfirst paste\n\nsecond paste", Document: json.RawMessage(`{"images":[]}`), CreatedAt: chatNow(), Mode: c.ChatSendQueue}
	input.ComposerDraft = &struct {
		Text     string          `json:"text"`
		Document json.RawMessage `json:"document,omitempty"`
	}{Text: "second", Document: json.RawMessage(`{"images":[],"pastedTexts":[{"id":"p1","text":"first paste"},{"id":"p2","text":"second paste"}]}`)}
	ack, err := service.StartTurn(input)
	if err != nil {
		t.Fatal(err)
	}
	if ack.Disposition != "queued" || ack.Snapshot == nil || len(ack.Snapshot.Messages) != 0 {
		t.Fatal("queued submission was presented as an executed message")
	}
	queue := ack.Snapshot.Thread.MessageQueue
	if queue == nil || !queue.Paused || len(queue.Items) != 2 || queue.Items[0].MessageID != first.MessageID || queue.Items[1].MessageID != input.MessageID {
		t.Fatal("sending changed the order or resumed the paused queue")
	}
	if queue.Items[0].PastedTextCount != 0 || queue.Items[1].PastedTextCount != 2 {
		t.Fatal("queue preview did not identify the pasted blocks in the original draft", queue.Items)
	}
	if queued := queue.Items[1]; queued.Content != input.Content || !bytes.Equal(queued.Document, input.Document) {
		t.Fatal("queue preview changed the Provider input", queued)
	}
}

// A successful Provider terminal event racing Stop cannot authorize the next queued command.
func TestChatStopRacingCompletionPreservesQueue(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	seedSQLiteThread(t, storage, "worktree", "thread", map[string]any{
		"status": "idle", "providerInstanceId": "provider", "modelId": "model",
		"messageQueue": c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: "queued", MessageID: "next", Content: "pending", CreatedAt: chatNow()}}},
	})
	bus, _ := NewRuntimeEventBus("queue-runtime")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	turn := &chatExecution{stoppedAt: time.Now(), worktreeID: "worktree"}
	service.live["thread"] = turn
	service.releaseExecution("thread", turn)
	snapshot, err := storage.ReadChatSnapshot("thread", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	queue := snapshot.Thread.MessageQueue
	if len(snapshot.Messages) != 0 || queue == nil || !queue.Paused || queue.Reason != "stopped" || len(queue.Items) != 1 || queue.Items[0].MessageID != "next" {
		t.Fatal("late completion dispatched or lost the queued message")
	}
	// A child that finishes after its parent stopped reports to no Turn.
	seedSQLiteThread(t, storage, "worktree", "parent", nil)
	seedSQLiteThread(t, storage, "worktree", "child", map[string]any{
		"createdBy": "agent", "parentThreadId": "parent", "latestTurn": c.ChatLatestTurn{TurnID: "child-turn", State: "running"},
	})
	service.live["parent"] = turn
	service.releaseExecution("parent", turn)
	if err := storage.mutateChat("child", func(t *c.ChatThread, w *chatWrite) error { t.LatestTurn.State = "done"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := service.notifyAgentParent("child", "child-turn"); err != nil {
		t.Fatal(err)
	}
	parent, err := storage.ReadChatSnapshot("parent", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := parent.Thread.MessageQueue
	if len(parent.Messages) != 0 || parent.Thread.Status == "running" || q == nil || !q.Paused || q.Reason != "stopped" || len(q.Items) != 0 {
		t.Fatal("late child result restarted the stopped parent", q)
	}
}

// An Agent's result continues the parent's Turn that sent the task: the
// parent stays running until it has read every result, which arrives as
// Runtime input rather than a queued user message, and the Turn keeps one
// start and one completion. A rolled-back or stale result reaches no Turn.
func TestChatAgentResultsContinueTheirTurn(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	sessions, err := NewChatViewStore(db, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("agent-turn")
	service := NewChatService(db, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	requested, started := "2026-01-01T00:00:00Z", "2026-01-01T00:00:01Z"
	seedSQLiteThread(t, db, "ws", "main", nil)
	seedSQLiteThread(t, db, "ws", "parent", map[string]any{
		"createdBy": c.ChatCreatedBySide, "parentThreadId": "main", "status": "running", "activeTurnId": "owner",
		"providerInstanceId": "provider", "modelId": "model",
		"latestTurn": c.ChatLatestTurn{TurnID: "owner", State: "running", RequestedAt: requested, StartedAt: &started},
	})
	sqliteExec(t, db, `INSERT INTO chat_messages VALUES('main-question','main','{"role":"user","ordinal":1,"content":"original task"}','now','now'),('notice','main','{"role":"user","source":"agent-notification","ordinal":2,"content":"done notice"}','now','now')`)
	for child, owner := range map[string]string{"child": "owner", "stale": "earlier"} {
		seedSQLiteThread(t, db, "ws", child, map[string]any{
			"createdBy": "agent", "parentThreadId": "parent", "status": "running", "title": child,
			"latestTurn": c.ChatLatestTurn{TurnID: "turn", State: "running"},
		})
		db.mu.Lock()
		err := db.transaction(func() error {
			if err := db.recordAgentTaskLocked("parent", child, "task-"+child, "investigate", owner); err != nil {
				return err
			}
			return db.startAgentTaskLocked(child, "task-"+child)
		})
		db.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.mutateChat("parent", func(thread *c.ChatThread, w *chatWrite) error {
		child := "child"
		recordAgentActivity(thread, w, c.ChatAgent{ID: child, Kind: "managed", ParentThreadID: "parent", ThreadID: &child, Status: "pending", UpdatedAt: chatNow()}, "task-child", "owner", false)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := func(id string) *c.ChatThreadSnapshot {
		t.Helper()
		v, err := db.ReadChatSnapshot(id, 25, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	summaries := func() []c.ChatActivity {
		t.Helper()
		if _, err := service.publish("parent"); err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(snapshot("parent").Activities, func(a c.ChatActivity) bool { return a.EventType != "chat.agent.summary" })
	}
	results := func(status string) int {
		t.Helper()
		var n int
		db.mu.Lock()
		defer db.mu.Unlock()
		if err := db.conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM chat_agent_commands WHERE kind='notification' AND status=?`, status).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	completeProvider := func(input c.ChatSendInput) {
		t.Helper()
		execution := &chatExecution{logicalTurn: "owner", input: input}
		params := json.RawMessage(`{"threadId":"native","turn":{"id":"native-turn","status":"completed"}}`)
		if err := service.projectCodex(execution, "native", codex.Message{Method: "turn/completed", Params: params}); !errors.Is(err, errChatTurnComplete) {
			t.Fatal(err)
		}
		service.finishExecution(execution, "parent", errChatTurnComplete)
	}
	completeChild := func(id string) error {
		return db.mutateChat(id, func(thread *c.ChatThread, w *chatWrite) error {
			thread.Status, thread.LatestTurn.State = "idle", "done"
			w.Messages = append(w.Messages, c.ChatMessage{ID: "answer-" + id, ThreadID: id, LogicalTurnID: "turn", Role: "assistant", Stream: "assistant", Content: "final answer from " + id, CreatedAt: chatNow(), UpdatedAt: chatNow()})
			return nil
		})
	}

	completeProvider(c.ChatSendInput{ThreadID: "parent", MessageID: "ask"})
	parent := snapshot("parent").Thread
	agent, waiting := parent.AgentTurnState()
	if parent.Status != "running" || parent.LatestTurn.State != "running" || parent.LatestTurn.CompletedAt != nil || !waiting || agent.Phase != c.ChatAgentTurnWaiting || agent.LogicalTurnID != "owner" {
		t.Fatalf("parent completed while its Agent still worked: %+v", parent)
	}
	if len(summaries()) != 0 {
		t.Fatal("Agents were summarized while the Turn still waited for them")
	}

	sqliteExec(t, db, `CREATE TEMP TRIGGER fail_child BEFORE UPDATE ON chat_threads WHEN NEW.thread_id='child' BEGIN SELECT RAISE(ABORT,'failed child write'); END`)
	if err := completeChild("child"); err == nil {
		t.Fatal("expected child write failure")
	}
	if results("pending") != 0 || snapshot("child").Thread.LatestTurn.State != "running" {
		t.Fatal("rolled-back child completion reached its parent")
	}
	sqliteExec(t, db, `DROP TRIGGER fail_child`)
	for _, child := range []string{"child", "stale"} {
		if err := completeChild(child); err != nil {
			t.Fatal(err)
		}
	}
	if results("pending") != 1 {
		t.Fatal("parent must receive exactly the result its own Turn asked for")
	}

	input, _, _, err := service.advanceAgentTurn("parent")
	if err != nil || input == nil || input.Source != "agent-notification" || !c.IsChatSystemMessage(input.Content) ||
		!strings.Contains(input.Content, "final answer from child") || strings.Contains(input.Content, "stale") {
		t.Fatalf("result was not handed to the waiting Turn: %+v %v", input, err)
	}
	if _, _, _, err := service.advanceAgentTurn("parent"); !errors.Is(err, errChatAgentTurnUnchanged) {
		t.Fatal("result delivered twice", err)
	}
	got := snapshot("parent")
	parent = got.Thread
	if parent.ActiveTurnID == nil || *parent.ActiveTurnID != "owner" || parent.LatestTurn.TurnID != "owner" || parent.LatestTurn.RequestedAt != requested || *parent.LatestTurn.StartedAt != started ||
		parent.MessageQueue != nil && len(parent.MessageQueue.Items) != 0 || len(got.Messages) != 1 || got.Messages[0].LogicalTurnID != "owner" || got.Messages[0].Source != "agent-notification" {
		t.Fatalf("result started another Turn or entered the user's queue: %+v %+v", parent, got.Messages)
	}

	sqliteExec(t, db, `UPDATE chat_messages SET snapshot_json=json_set(snapshot_json,'$.content','later result') WHERE message_id='notice'`)
	service.mu.Lock()
	service.live["parent"] = &chatExecution{input: *input}
	service.mu.Unlock()
	page, err := service.readThreadTool(t.Context(), "parent", json.RawMessage(`{"threadId":"main"}`))
	if err != nil || !strings.Contains(page, "original task") || !strings.Contains(page, "done notice") || strings.Contains(page, "later result") {
		t.Fatalf("continued side chat lost its main chat boundary: %s %v", page, err)
	}
	service.mu.Lock()
	delete(service.live, "parent")
	service.mu.Unlock()

	completeProvider(*input)
	parent = snapshot("parent").Thread
	if _, open := parent.AgentTurnState(); parent.Status != "idle" || open || parent.LatestTurn.TurnID != "owner" || parent.LatestTurn.State != "done" ||
		parent.LatestTurn.RequestedAt != requested || *parent.LatestTurn.StartedAt != started || parent.LatestTurn.CompletedAt == nil || results("done") != 1 {
		t.Fatalf("Turn did not end once with its original start: %+v", parent.LatestTurn)
	}
	summaries()
	if list := summaries(); len(list) != 1 || list[0].LogicalTurnID != "owner" || !strings.Contains(fmt.Sprint(list[0].Payload), "child") {
		t.Fatalf("settled Turn must list its Agents exactly once: %+v", list)
	}

	// Results queued by earlier versions belong to Turns that have ended.
	if err := db.mutateChat("parent", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: "child:legacy:turn", MessageID: "legacy", Source: "agent-notification", Content: "Legacy (done)", CreatedAt: chatNow()}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := service.RecoverStartup(); err != nil {
			t.Fatal(err)
		}
	}
	if q := snapshot("parent").Thread.MessageQueue; q != nil && len(q.Items) != 0 || results("pending")+results("running") != 0 {
		t.Fatal("restart replayed an Agent result", q)
	}
}

// A Turn kept open for its Agents, with no Provider Turn running, still takes
// the user's message, which waits in the queue, and Stop ends the Turn and
// the Agents it started.
func TestChatStopEndsWaitingAgentTurn(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{c.ChatAgentTurnWaiting, c.ChatAgentTurnContinuing} {
		t.Run(phase, func(t *testing.T) {
			db, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, db, "ws")
			sessions, err := NewChatViewStore(db, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions.Close() }()
			bus, _ := NewRuntimeEventBus("agent-stop")
			service := NewChatService(db, sessions, bus, nil, NewWorktreeResources())
			defer service.Close()
			open, _ := json.Marshal(c.ChatAgentTurn{LogicalTurnID: "owner", Phase: phase})
			seedSQLiteThread(t, db, "ws", "parent", map[string]any{
				"status": "running", "agentTurn": json.RawMessage(open), "messageCount": 1, "nextOrdinal": 2,
				"providerInstanceId": "provider", "modelId": "model",
				"latestTurn": c.ChatLatestTurn{TurnID: "owner", State: "running", RequestedAt: chatNow()},
			})
			seedSQLiteThread(t, db, "ws", "child", map[string]any{
				"createdBy": "agent", "parentThreadId": "parent", "status": "running",
				"latestTurn": c.ChatLatestTurn{TurnID: "turn", State: "running"},
			})
			db.mu.Lock()
			err = db.transaction(func() error {
				if err := db.recordAgentTaskLocked("parent", "child", "task", "investigate", "owner"); err != nil {
					return err
				}
				return db.startAgentTaskLocked("child", "task")
			})
			db.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if phase == c.ChatAgentTurnWaiting {
				if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "parent", CommandID: "follow-up", MessageID: "follow-up", CreatedAt: chatNow(), Content: "And the tests?", Mode: c.ChatSendDirect}); err != nil {
					t.Fatal("the user could not send while the Turn waited for its Agents:", err)
				}
			}
			if err := service.Interrupt(t.Context(), "parent"); err != nil {
				t.Fatal(err)
			}
			parent, err := db.ReadChatSnapshot("parent", 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, open := parent.Thread.AgentTurnState(); open || parent.Thread.Status != "interrupted" || parent.Thread.LatestTurn.State != "interrupted" || parent.Thread.LatestTurn.CompletedAt == nil {
				t.Fatalf("Stop left the parent running: %+v", parent.Thread)
			}
			if q := parent.Thread.MessageQueue; phase == c.ChatAgentTurnWaiting && (q == nil || len(q.Items) != 1 || q.Items[0].MessageID != "follow-up") {
				t.Fatal("the user's message was lost", q)
			}
			child, err := db.ReadChatSnapshot("child", 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if child.Thread.Status != "interrupted" {
				t.Fatal("Stop left the parent's Agent working")
			}
			var working int
			db.mu.Lock()
			err = db.conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM chat_agent_commands WHERE status IN ('pending','running')`).Scan(&working)
			db.mu.Unlock()
			if err != nil || working != 0 {
				t.Fatal("stopped Turn still owns Agent work", working, err)
			}
		})
	}
}

// A detached child's historical card grants access only to the parent's saved summary.
func TestChatHistoricalAgentStopsWatch(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "parent", nil)
	seedSQLiteThread(t, db, "ws", "other", nil)
	child := "detached"
	agent := c.ChatAgent{ID: child, ParentThreadID: "parent", ThreadID: &child, Kind: "managed", UpdatedAt: chatNow()}
	if err := db.mutateChat("parent", func(thread *c.ChatThread, w *chatWrite) error {
		recordAgentActivity(thread, w, agent, "run", "", false)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s := &ChatService{storage: db}
	q := chatAgentRequest{ParentThreadID: "parent", AgentID: child, SubscriptionID: "sub"}
	if err := s.watchAgent(q, agent, false); err != nil {
		t.Fatal(err)
	}
	request := func(method string) (any, error) {
		raw, _ := json.Marshal(q)
		return s.handleAgent(t.Context(), c.Request{Method: "chat.agents." + method, Params: raw})
	}
	if v, err := request("watch"); err != nil || v != false || len(s.watches) != 0 {
		t.Fatalf("historical card retained live access: %v %v", v, err)
	}
	v, err := request("read")
	if err != nil {
		t.Fatal(err)
	}
	d := v.(*c.ChatAgentDetail)
	if d.Agent.ThreadID != nil || len(d.Messages) != 0 || d.Agent.DetailMode != "provider-summary" {
		t.Fatal("historical card exposed live detail", d)
	}
	q.ParentThreadID = "other"
	if _, err := request("watch"); err == nil {
		t.Fatal("unrelated parent accessed a detached agent")
	}
}

func sqliteFixture(t *testing.T) (*SQLiteStorage, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recovery?#中文.sqlite")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := storage.Close(); err != nil {
			t.Error(err)
		}
	})
	return storage, path
}
func seedSQLiteThread(t *testing.T, s *SQLiteStorage, worktree, id string, fields map[string]any) {
	t.Helper()
	snapshot := map[string]any{"id": id, "worktreeId": worktree, "title": "Seeded Chat", "messageCount": 0, "status": "idle", "activeTurnId": nil, "createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z"}
	for key, value := range fields {
		snapshot[key] = value
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var thread c.ChatThread
	if err := json.Unmarshal(raw, &thread); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.insertChatThreadLocked(context.Background(), &thread, string(raw), "2026-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
}

// A successful store close must survive a real database reopen with the exact
// draft owner/content, including paths that require SQLite URI escaping.
func TestSQLiteSessionRecoverySurvivesReopen(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	store, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateWorktree(sessionDraft(t, "worktree", "durable 中文 draft")); err != nil {
		t.Fatal(err)
	}
	app := core.CreateApplicationSession()
	id := "worktree"
	app.CurrentWorktreeID = &id
	if _, err = store.UpdateApplication(app); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("SQLite did not preserve the requested file identity", err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	session, err := reopened.GetChatView("worktree")
	if err != nil {
		t.Fatal(err)
	}
	file := session.Tabs[0].(*c.FileTab)
	if file.ID != "file" || file.DirtyDraftContent == nil || *file.DirtyDraftContent != "durable 中文 draft" {
		t.Fatal("restart lost durable draft ownership")
	}
	navigation, err := reopened.GetApplicationSession()
	if err != nil || navigation.CurrentWorktreeID == nil || *navigation.CurrentWorktreeID != "worktree" {
		t.Fatal("navigation did not survive reopen", err)
	}
}

// Neither a later batch failure nor pruning failure may leave an earlier draft
// write committed; cleanup and recovery snapshots belong to one transaction.
func TestSQLiteSessionBatchAndPruningAreAtomic(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "first", "second")
	original := sessionDraft(t, "first", "original")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{original}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `CREATE TRIGGER fail_second BEFORE INSERT ON chat_views WHEN NEW.worktree_id = 'second' BEGIN SELECT RAISE(ABORT,'injected batch failure'); END;`)
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "first", "partial"), sessionDraft(t, "second", "partial")}); err == nil {
		t.Fatal("partial batch reported success")
	}
	restored, err := storage.GetChatView("first")
	if err != nil || *restored.Tabs[0].(*c.FileTab).DirtyDraftContent != "original" {
		t.Fatal("batch failure overwrote earlier draft")
	}
	if absent, err := storage.GetChatView("second"); err != nil || absent != nil {
		t.Fatal("failed batch left a partial second snapshot")
	}
	sqliteExec(t, storage, `DROP TRIGGER fail_second`)
	seedSQLiteThread(t, storage, "first", "empty", nil)
	sqliteExec(t, storage, `CREATE TRIGGER fail_pruning BEFORE DELETE ON chat_threads WHEN OLD.thread_id = 'empty' BEGIN SELECT RAISE(ABORT,'injected prune failure'); END;`)
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "first", "prune partial")}); err == nil {
		t.Fatal("failed pruning reported transaction success")
	}
	restored, err = storage.GetChatView("first")
	if err != nil || *restored.Tabs[0].(*c.FileTab).DirtyDraftContent != "original" || sqliteCount(t, storage, "SELECT count(*) FROM chat_threads WHERE thread_id = 'empty'") != 1 {
		t.Fatal("pruning failure did not roll back recovery snapshot and thread together")
	}
	sqliteExec(t, storage, `DROP TRIGGER fail_pruning`)
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "first", "complete")}); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, "SELECT count(*) FROM chat_threads WHERE thread_id = 'empty'") != 0 {
		t.Fatal("successful retry did not prune closed empty thread")
	}
}

// Opening another Worktree's new-chat page while the draft's page holds a
// file with unsaved changes must neither fail nor drop them: the draft comes
// alone with what was typed, and the page keeps the changed file.
func TestDraftLeavesItsChangedFilesWhenAnotherPageOpens(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree", "other")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	events, _ := NewRuntimeEventBus("landing-dirty")
	defer events.Close()
	service := NewChatService(storage, sessions, events, nil, NewWorktreeResources())
	defer service.Close()
	first, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "worktree", Landing: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := sessions.GetActiveView("worktree")
	if err != nil {
		t.Fatal(err)
	}
	unsaved := "unsaved"
	file := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: "file", Kind: "file", Title: "draft.ts", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: "worktree", RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &unsaved}
	if page, err = core.InsertViewTab(page, file, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(page); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.draft','keep me') WHERE thread_id=?`, first.Snapshot.Thread.ID)
	opened, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "other", Landing: true})
	if err != nil {
		t.Fatal("another Worktree's new-chat page failed to open:", err)
	}
	if thread := opened.Snapshot.Thread; thread.ID != first.Snapshot.Thread.ID || thread.WorktreeID != "other" || thread.Draft != "keep me" {
		t.Fatalf("the draft did not come with what was typed: %+v", thread)
	}
	left, err := sessions.GetWorktree("worktree")
	if err != nil || !slices.ContainsFunc(left.Tabs, func(tab c.ViewTab) bool {
		f, ok := tab.(*c.FileTab)
		return ok && f.ID == "file" && f.DirtyDraftContent != nil && *f.DirtyDraftContent == unsaved
	}) {
		t.Fatal("the page the draft left lost its changed file", err)
	}
}

// The new-chat page is the draft: one unsent Chat without a Tab, wherever
// its Composer points. Closed-Chat pruning must not delete it, so text typed
// there survives; it stays out of Sidebar navigation, no other Worktree
// starts a second one, and it is reused until its first message makes it an
// ordinary Chat.
//
// Choosing another Worktree takes the page along with its draft. Its Terminal
// keeps running in the Worktree it started in, which still finds it, so it is
// neither lost nor ended; its files close, and a file with unsaved changes
// refuses the move rather than dropping them.
func TestDraftChatIsReusedUntilItsFirstMessage(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree", "other")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	events, _ := NewRuntimeEventBus("landing")
	defer events.Close()
	service := NewChatService(storage, sessions, events, nil, NewWorktreeResources())
	defer service.Close()
	landing := func(worktree string) (string, error) {
		t.Helper()
		result, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree, Landing: true})
		if err != nil {
			return "", err
		}
		return result.Snapshot.Thread.ID, nil
	}
	first, err := landing("worktree")
	if err != nil {
		t.Fatal(err)
	}
	session, err := sessions.GetWorktree("worktree")
	if err != nil || slices.ContainsFunc(session.Tabs, func(tab c.ViewTab) bool { _, ok := tab.(*c.ChatTab); return ok }) {
		t.Fatalf("the new-chat page opened a Tab: %v", err)
	}
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "worktree", "prune")}); err != nil {
		t.Fatal(err)
	}
	if again, err := landing("worktree"); err != nil || again != first {
		t.Fatal("pruning or a second request replaced the unsent new-chat page", err)
	}
	var elsewhere *c.RuntimeError
	if _, err := landing("other"); !errors.As(err, &elsewhere) || elsewhere.Code != "CHAT_DRAFT_ELSEWHERE" {
		t.Fatalf("another Worktree started a second draft: %v", err)
	}
	if _, active, err := service.projectAgentSummary(first); err != nil || active {
		t.Fatalf("the unsent new-chat page joined Sidebar navigation: %v", err)
	}
	page, err := sessions.GetActiveView("worktree")
	if err != nil {
		t.Fatal(err)
	}
	unsaved := "unsaved"
	file := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: "file", Kind: "file", Title: "draft.ts", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: "worktree", RelativePath: "draft.ts", ViewMode: "source", DirtyDraftContent: &unsaved}
	for _, tab := range []c.ViewTab{testTerminalTab("shell"), file} {
		if page, err = core.InsertViewTab(page, tab, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = sessions.UpdateWorktree(page); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.draft','keep me') WHERE thread_id=?`, first)
	var dirty *c.RuntimeError
	if _, err := service.MoveEmptyTab(c.ChatEmptyTabMoveInput{ThreadID: first, TargetWorktreeID: "other"}); !errors.As(err, &dirty) || dirty.Code != "CHAT_DRAFT_FILES_DIRTY" {
		t.Fatalf("moving the draft dropped a file's unsaved changes: %v", err)
	}
	// Discarding the changes lets the draft move.
	if _, err := sessions.UpdateFileDraft(&c.FileDraftUpdateInput{WorktreeID: "worktree", TabID: "file", OwnerID: "editor", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	moved, err := service.MoveEmptyTab(c.ChatEmptyTabMoveInput{ThreadID: first, TargetWorktreeID: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Snapshot.Thread.WorktreeID != "other" || moved.Snapshot.Thread.Draft != "keep me" {
		t.Fatalf("the new-chat page lost its Worktree or draft: %+v", moved.Snapshot.Thread)
	}
	var terminal *c.TerminalTab
	for _, tab := range moved.TargetView.Tabs {
		switch tab := tab.(type) {
		case *c.TerminalTab:
			terminal = tab
		case *c.FileTab:
			t.Fatal("a file of the Worktree the draft left stayed open")
		}
	}
	if terminal == nil || terminal.RunsIn("other") != "worktree" {
		t.Fatal("the page's Terminal did not move with the draft, still running where it started")
	}
	// Runtime finds it by its Tab alone, after a restart too, still running
	// where it started.
	if err := sessions.Flush(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restarted.Close() }()
	for _, store := range []*ChatViewStore{sessions, restarted} {
		if tab, runs, err := store.TerminalTab("shell"); err != nil || tab == nil || runs != "worktree" {
			t.Fatalf("the moved Terminal is not found where it runs: %v, %q", err, runs)
		}
	}
	// Closing it where it runs takes it off the draft's page.
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
	defer terminals.Close()
	terminals.mu.Lock()
	err = terminals.retireLocalTerminal(terminalKey{worktree: "worktree", tab: "shell"})
	terminals.mu.Unlock()
	if err != nil {
		t.Fatal("the moved Terminal could not be closed:", err)
	}
	for _, worktree := range []string{"worktree", "other"} {
		view, err := sessions.GetWorktree(worktree)
		if err != nil || slices.ContainsFunc(view.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == "shell" }) {
			t.Fatalf("the closed Terminal is still shown in %s: %v", worktree, err)
		}
	}
	if again, err := landing("other"); err != nil || again != first {
		t.Fatal("the moved draft is not the target's new-chat page", err)
	}
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.messageCount',1) WHERE thread_id=?`, first)
	if next, err := landing("worktree"); err != nil || next == first {
		t.Fatalf("a Chat with a message was reused as the new-chat page: %v", err)
	}
}

// Choosing a Worktree on another host, where the page cannot follow, takes
// the draft alone: what was typed stays and its page keeps its Terminal. A
// draft that refers to its Worktree's files stays behind as an unsent Chat.
func TestDraftKeepsItsTextAcrossHosts(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "local")
	profile := "profile"
	remote := c.ProjectHostBinding{ID: "remote", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &profile}, RootPath: "/remote", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, err := json.Marshal(remote)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,root_path,snapshot_json) VALUES ('remote','project','ssh:profile','/remote',?)`, string(raw))
	sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('ssh','project','remote','/remote/ssh',0,'available')`)
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	events, _ := NewRuntimeEventBus("draft-hosts")
	defer events.Close()
	service := NewChatService(storage, sessions, events, nil, NewWorktreeResources())
	defer service.Close()
	landing := func(worktree string) *c.ChatThread {
		t.Helper()
		result, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree, Landing: true})
		if err != nil {
			t.Fatal(err)
		}
		return &result.Snapshot.Thread
	}
	first := landing("local")
	page, err := sessions.GetActiveView("local")
	if err != nil {
		t.Fatal(err)
	}
	if page, err = core.InsertViewTab(page, testTerminalTab("shell"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(page); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.draft','keep me') WHERE thread_id=?`, first.ID)
	moved := landing("ssh")
	if moved.ID != first.ID || moved.WorktreeID != "ssh" || moved.Draft != "keep me" {
		t.Fatalf("the draft lost what was typed on its way to another host: %+v", moved)
	}
	left, err := sessions.GetWorktree("local")
	if err != nil || !slices.ContainsFunc(left.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == "shell" }) {
		t.Fatalf("the page the draft left lost its Terminal: %v", err)
	}
	if back := landing("local"); back.ID != first.ID || back.WorktreeID != "local" || back.Draft != "keep me" {
		t.Fatalf("the draft did not come back with its text: %+v", back)
	}
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.draftDocument',json('{"contexts":[{"path":"a.go"}]}')) WHERE thread_id=?`, first.ID)
	if next := landing("ssh"); next.ID == first.ID {
		t.Fatal("a draft referring to its Worktree's files moved to another host")
	}
	if kept, err := storage.ReadChatSnapshot(first.ID, 1, nil); err != nil || kept.Thread.WorktreeID != "local" || kept.Thread.Draft != "keep me" {
		t.Fatalf("the draft that could not move lost its text or Worktree: %v", err)
	}
}

func TestLandingBrowserProfileFollowsTheChat(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	const worktree = "worktree"
	seedSQLiteWorktrees(t, storage, worktree)
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	events, _ := NewRuntimeEventBus("browser-profile")
	defer events.Close()
	service := NewChatService(storage, sessions, events, nil, NewWorktreeResources())
	defer service.Close()

	landing, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree, Landing: true})
	if err != nil {
		t.Fatal(err)
	}
	blank, err := sessions.GetActiveView(worktree)
	if err != nil {
		t.Fatal(err)
	}
	browser := &c.BrowserTab{
		ViewTabBase: c.ViewTabBase{ID: "before", Kind: "browser", Title: "Example", Status: "ready", CreatedAt: chatNow()},
		WorktreeID:  worktree, ProfileID: "default", URL: "https://example.test/", Zoom: 1,
		Viewport: c.BrowserViewport{Mode: "fill"}, ColorScheme: "system",
	}
	blank, err = core.InsertViewSidebarTab(blank, browser)
	if err != nil {
		t.Fatal(err)
	}
	blank, err = sessions.UpdateWorktree(blank)
	if err != nil {
		t.Fatal(err)
	}
	scope := blank.Browser.ProfileScopeID
	thread := landing.Snapshot.Thread.ID
	sqliteExec(t, storage, `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.messageCount',1) WHERE thread_id=?`, thread)
	promoted, err := service.OpenTab(c.ChatTabOpenInput{
		WorktreeID: worktree, ThreadID: thread, TabID: "chat", TargetGroupID: blank.FocusedGroupID, OpenMode: "pinned",
	})
	if err != nil {
		t.Fatal(err)
	}
	view := promoted.ChatView
	if scope == "" || view.ViewID == blank.ViewID || view.Browser.ProfileScopeID != scope || !slices.Contains(view.Sidebar.TabIDs, browser.ID) {
		t.Fatal("the Browser Tab or its cookie profile was lost when the new-chat view became a Chat")
	}
	service.AttachBrowserHost(func(_ context.Context, req c.BrowserAgentRequest) c.BrowserAgentResult {
		if req.ViewID != thread || req.ProfileScopeID != scope {
			t.Fatalf("a new Browser Tab opened by the Chat Agent would use a different profile: %+v", req)
		}
		return c.BrowserAgentResult{Text: "dispatched"}
	})
	result := service.localChatBrowser(t.Context(), c.BrowserAgentRequest{Owner: thread, WorktreeID: worktree, Tool: "browser_open"})
	if result.Text != "dispatched" {
		t.Fatalf("the promoted Chat could not open a browser tab: %+v", result)
	}
	if _, err := sessions.UpdateWorktree(blank); err == nil {
		t.Fatal("a late blank-view write could make the promoted Chat share its cookie profile")
	}
	fresh, err := sessions.ActivateView(worktree, worktree)
	if err != nil || fresh.Browser.ProfileScopeID == "" || fresh.Browser.ProfileScopeID == scope {
		t.Fatalf("the next blank view did not receive a separate cookie profile: %v", err)
	}
	if err := sessions.Flush(); err != nil {
		t.Fatal(err)
	}
	reopened, err := storage.GetChatView(thread)
	if err != nil || reopened == nil || reopened.Browser.ProfileScopeID != scope {
		t.Fatalf("reopening the Chat would use a different cookie profile: %v", err)
	}
}

// Pruning must preserve messages, child executions, archive/active ownership and
// open Chat/Simulator views even if a stale messageCount says the thread is empty.
func TestSQLitePruningPreservesEveryLiveOrDurableOwner(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree", "other")
	for _, id := range []string{"empty", "open", "simulator", "messages", "child-agent"} {
		seedSQLiteThread(t, storage, "worktree", id, nil)
	}
	seedSQLiteThread(t, storage, "worktree", "archived", map[string]any{"archivedAt": "2026-01-01T00:00:00Z"})
	seedSQLiteThread(t, storage, "worktree", "archiving", map[string]any{"archiveOperation": map[string]any{"nativeDone": true}})
	seedSQLiteThread(t, storage, "worktree", "active", map[string]any{"activeTurnId": "turn"})
	seedSQLiteThread(t, storage, "worktree", "paste-only", map[string]any{"draftDocument": map[string]any{"pastedTexts": []map[string]string{{"id": "block", "text": "unsent"}}}})
	seedSQLiteThread(t, storage, "worktree", "draft", map[string]any{"draft": "unsent text"})
	seedSQLiteThread(t, storage, "worktree", "counted", map[string]any{"messageCount": 1})
	seedSQLiteThread(t, storage, "other", "other-worktree", nil)
	sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES ('message','messages','{"role":"user","content":"keep"}','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	sqliteExec(t, storage, `INSERT INTO chat_provider_agents(parent_thread_id,agent_id,snapshot_json,created_at,updated_at) VALUES ('child-agent','agent','{}','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	sqliteExec(t, storage, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES ('empty','{"status":"ready"}','2026-01-01T00:00:00Z')`)
	session := sessionChat(t, "worktree", "open")
	simulatorThread := "simulator"
	simulator := &c.SimulatorTab{ViewTabBase: c.ViewTabBase{ID: "simulator-tab", Kind: "simulator", Title: "Simulator", Status: "ready", CreatedAt: "2026-01-01T00:00:00Z"}, WorktreeID: "worktree", ThreadID: &simulatorThread}
	session, err := core.InsertViewTab(session, simulator, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.SaveChatViewSnapshots([]*c.ChatView{session}); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, "SELECT count(*) FROM chat_threads WHERE thread_id = 'empty'") != 0 || sqliteCount(t, storage, "SELECT count(*) FROM provider_sessions WHERE thread_id = 'empty'") != 0 {
		t.Fatal("empty thread did not cascade cleanup")
	}
	for _, id := range []string{"open", "simulator", "messages", "child-agent", "archived", "archiving", "active", "draft", "paste-only", "counted", "other-worktree"} {
		if sqliteCount(t, storage, "SELECT count(*) FROM chat_threads WHERE thread_id = ?", id) != 1 {
			t.Fatalf("pruning deleted protected owner %s", id)
		}
	}
	sqliteExec(t, storage, "DELETE FROM worktrees WHERE id = 'worktree'")
	if sqliteCount(t, storage, "SELECT count(*) FROM chat_views WHERE worktree_id = 'worktree'") != 0 || sqliteCount(t, storage, "SELECT count(*) FROM chat_threads t JOIN chats chat ON chat.id = t.chat_id WHERE chat.worktree_id = 'worktree'") != 0 || sqliteCount(t, storage, "SELECT count(*) FROM chat_threads WHERE thread_id = 'other-worktree'") != 1 {
		t.Fatal("worktree removal violated cascade ownership")
	}
}

// Corrupt recovery must be reported for explicit reads, not replaced with an
// empty editable worktree; optional navigation follows the original fallback.
func TestSQLiteInvalidRecoveryRemainsVisibleAndUnmodified(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "bad", "good")
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, "bad", "recover"), sessionDraft(t, "good", "keep")}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE chat_views SET snapshot_json='invalid JSON' WHERE worktree_id='bad'`)
	if _, err := storage.GetChatView("bad"); err == nil {
		t.Fatal("corrupt recovery became an empty worktree")
	}
	list, err := storage.ListChatViewSnapshots()
	if err != nil || len(list) != 1 || list[0].WorktreeID != "good" {
		t.Fatal("bounded cleanup did not preserve valid snapshots", err)
	}
	sqliteExec(t, storage, `INSERT INTO application_session(singleton_id,schema_version,snapshot_json,updated_at) VALUES (1,1,'invalid JSON','2026-01-01T00:00:00Z')`)
	app, err := storage.GetApplicationSession()
	if err != nil || app != nil {
		t.Fatal("optional invalid navigation did not fall back", err)
	}
	if sqliteCount(t, storage, `SELECT count(*) FROM chat_views WHERE worktree_id='bad' AND snapshot_json='invalid JSON'`) != 1 {
		t.Fatal("read path changed recoverable invalid data")
	}
}

// Project navigation must preserve insertion order and host/worktree identity;
// a secondary worktree on branch main must not become the primary worktree.
func TestSQLiteProjectListPreservesHostAndWorktreeOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "primary", "secondary")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	sqliteExec(t, storage, `INSERT INTO projects(id,name,root_path,vcs,created_at,updated_at) VALUES ('aaa','Second','/second','none','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	sqliteExec(t, storage, `UPDATE worktrees SET is_main_worktree=1,branch='feature',path='/project/z' WHERE id='primary'`)
	sqliteExec(t, storage, `UPDATE worktrees SET branch='main',path='/project/a',display_name='  Named  ',availability='unavailable' WHERE id='secondary'`)
	sqliteExec(t, storage, `INSERT INTO ssh_targets(id,source,config_json,updated_at) VALUES ('server','manual','{}','2026-01-01T00:00:00Z')`)
	profile := "server"
	remoteID := "remote-project"
	remote := binding
	remote.ID = "remote-binding"
	remote.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &profile}
	remote.RemoteProjectID = &remoteID
	remote.State = "error"
	raw, err = json.Marshal(remote)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,ssh_target_id,root_path,snapshot_json) VALUES ('remote-binding','project','ssh:server','server','/project',?)`, string(raw))
	projects, err := storage.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 || projects[0].Project.ID != "project" || projects[1].Project.ID != "aaa" {
		t.Fatal("equal-timestamp projects reordered")
	}
	worktrees := projects[0].Worktrees
	if len(worktrees) != 2 || worktrees[0].ID != "primary" || !worktrees[0].IsMainWorktree || worktrees[1].IsMainWorktree || *worktrees[1].Branch != "main" {
		t.Fatal("branch replaced worktree identity")
	}
	if worktrees[1].DisplayName == nil || *worktrees[1].DisplayName == nil || **worktrees[1].DisplayName != "Named" || worktrees[1].Availability != "unavailable" {
		t.Fatal("worktree label or availability lost")
	}
	bindings := projects[0].HostBindings
	if bindings == nil || len(*bindings) != 2 || (*bindings)[1].Host.Kind != "ssh" || *(*bindings)[1].Host.ConnectionProfileID != "server" || *(*bindings)[1].RemoteProjectID != "remote-project" || (*bindings)[1].State != "error" {
		t.Fatal("remote execution ownership was stripped")
	}
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json='{}' WHERE id='remote-binding'`)
	if _, err := storage.ListProjects(); err == nil {
		t.Fatal("corrupt binding became a partial or local-only project")
	}
	if sqliteCount(t, storage, `SELECT count(*) FROM project_host_bindings WHERE id='remote-binding' AND snapshot_json='{}'`) != 1 {
		t.Fatal("failed read rewrote recovery data")
	}
}

// Failed profile edits and removal must never corrupt an existing remote
// worktree's connection identity or silently discard its authentication config.
func TestSQLiteSSHTargetUpdateAndRemovalPreserveWorktreeOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "main")
	manager := NewSSHTargetManager(storage)
	manager.now = func() time.Time { return time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC) }
	identity := "/keys/existing"
	no := false
	target, err := manager.Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "example.test", Port: 22, Username: "user", IdentityFile: &identity, IdentitiesOnly: &no})
	if err != nil {
		t.Fatal(err)
	}
	source := "ssh-config"
	if _, err = manager.Update(target.ID, c.SSHTargetUpdate{Source: &source}); err == nil {
		t.Fatal("incomplete imported configuration accepted")
	}
	current, err := manager.Require(target.ID)
	if err != nil || current.Source != "manual" || current.IdentityFile == nil || *current.IdentityFile != identity {
		t.Fatal("failed update damaged prior profile")
	}
	label := "Renamed"
	manager.now = func() time.Time { return time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC) }
	current, err = manager.Update(target.ID, c.SSHTargetUpdate{Label: &label})
	if err != nil {
		t.Fatal(err)
	}
	if current.ID != target.ID || current.CreatedAt != target.CreatedAt || current.UpdatedAt == target.UpdatedAt || current.Label != label || current.IdentitiesOnly == nil || *current.IdentitiesOnly {
		t.Fatal("partial update changed identity or omitted preferences")
	}
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,ssh_target_id,root_path,snapshot_json) VALUES ('remote','project',?,?, '/remote','{}')`, "ssh:"+target.ID, target.ID)
	removed, err := manager.Remove(target.ID)
	requireSSHCode(t, err, "SSH_TARGET_REMOVE_BLOCKED")
	if removed {
		t.Fatal("removed a bound target")
	}
	if current, err = manager.Require(target.ID); err != nil || current.ID != target.ID {
		t.Fatal("blocked removal lost target")
	}
	sqliteExec(t, storage, `DELETE FROM project_host_bindings WHERE id='remote'`)
	removed, err = manager.Remove(target.ID)
	if err != nil || !removed {
		t.Fatalf("unbound target removal failed: %v", err)
	}
	_, err = manager.Require(target.ID)
	requireSSHCode(t, err, "SSH_TARGET_NOT_FOUND")
}

func TestSQLiteSSHTargetMalformedSnapshotDoesNotRewriteStoredData(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	sqliteExec(t, storage, `INSERT INTO ssh_targets(id,source,config_json,updated_at) VALUES ('broken','manual','{"host":"keep"}','2026-01-01T00:00:00Z')`)
	if _, err := storage.ListSSHTargets(); err == nil {
		t.Fatal("invalid remote destination silently accepted")
	}
	if _, err := storage.GetSSHTarget("broken"); err == nil {
		t.Fatal("invalid profile returned")
	}
	var raw string
	if err := storage.conn.QueryRowContext(context.Background(), `SELECT config_json FROM ssh_targets WHERE id='broken'`).Scan(&raw); err != nil || raw != "{\"host\":\"keep\"}" {
		t.Fatal("read failure rewrote recoverable config")
	}
}

// Replay state belongs to a durable SSH profile. Restarted services can reset
// their sequence, while deleting a profile must remove its obsolete cursor.
func TestSQLiteRemoteCursorRecoveryOwnership(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	manager := NewSSHTargetManager(storage)
	target, err := manager.Add(c.SSHTargetFields{Label: "Remote", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	if cursor, err := storage.GetRemoteEventCursor(target.ID); err != nil || cursor != nil {
		t.Fatal(cursor, err)
	}
	if err := storage.SaveRemoteEventCursor(target.ID, "old-incarnation", 99); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveRemoteEventCursor(target.ID, "new-incarnation", 2); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	cursor, err := reopened.GetRemoteEventCursor(target.ID)
	if err != nil || cursor == nil || cursor.Incarnation != "new-incarnation" || cursor.Sequence != 2 {
		t.Fatal("replay cursor lost or incorrectly maximized", cursor, err)
	}
	if err := reopened.SaveRemoteEventCursor("unknown-host", "x", 1); err == nil {
		t.Fatal("orphan cursor accepted")
	}
	if _, err := reopened.DeleteSSHTarget(target.ID); err != nil {
		t.Fatal(err)
	}
	if cursor, err := reopened.GetRemoteEventCursor(target.ID); err != nil || cursor != nil {
		t.Fatal("deleted host retained replay ownership", cursor, err)
	}
}

// A user-hidden remote directory stays hidden across reopen and resync. Its
// path is scoped to a binding; another host's identical path remains visible.
func TestSQLiteRemoteDetachRecoveryOwnership(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage)
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,root_path,snapshot_json) VALUES ('other-binding','project','ssh:other','/remote','{}')`)
	remotePath := `C:\remote\中文\branch`
	for _, binding := range []string{"binding", "other-binding"} {
		sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES (?,'project',?,?,0,'available')`, binding+"-checkout", binding, remotePath)
	}
	for i := 0; i < 2; i++ {
		if err := storage.detachSidebarWorktree(t.Context(), "binding-checkout", "binding", remotePath); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	binding := "binding"
	if err := reopened.SyncWorktrees("project", []c.Worktree{{ID: "binding-checkout", ProjectID: "project", BindingID: &binding, Path: remotePath, Availability: "available"}}, &binding); err != nil {
		t.Fatal(err)
	}
	hidden, err := reopened.GetWorktree("binding-checkout")
	if err != nil || hidden.Availability != "removed" {
		t.Fatal("hidden directory resurrected", hidden, err)
	}
	if other, err := reopened.GetWorktree("other-binding-checkout"); err != nil || other.Availability != "available" {
		t.Fatal("hide leaked across binding", other, err)
	}
}

// Remote ownership remains authoritative while a host is unavailable. Neither
// metadata edits nor an orphaned/cross-Project binding may redirect work locally.
func TestSQLiteWorktreeExecutionOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage)
	sqliteExec(t, storage, `DELETE FROM project_host_bindings WHERE id='binding'`)
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	local := c.ProjectHostBinding{ID: "local-binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	if _, err := storage.SaveProjectHostBinding(local); err != nil {
		t.Fatal(err)
	}
	remote := local
	remote.ID = "remote-binding"
	remote.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}
	remote.RootPath = "/remote"
	if _, err := storage.SaveProjectHostBinding(remote); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('remote-worktree','project','remote-binding','/remote',1,'unavailable'),('local-worktree','project','local-binding','/project',1,'available')`)
	host, err := ResolveWorktreeHost(storage, "remote-worktree")
	if err != nil || host.Kind != "ssh" || *host.ConnectionProfileID != target.ID {
		t.Fatal("unavailable host redirected", host, err)
	}
	requireSSHCode(t, AssertLocalWorktree(storage, "remote-worktree"), "REMOTE_EXECUTION_REQUIRED")
	seedSQLiteThread(t, storage, "remote-worktree", "remote-chat", map[string]any{"draft": "keep remote draft"})
	_, err = (&ChatService{storage: storage}).StartTurn(c.ChatSendInput{ThreadID: "remote-chat", CommandID: "cmd", MessageID: "msg", Content: "keep remote draft", CreatedAt: chatNow()})
	requireSSHCode(t, err, "REMOTE_EXECUTION_REQUIRED")
	snapshot, err := storage.ReadChatSnapshot("remote-chat", 1, nil)
	if err != nil || snapshot.Thread.Draft != "keep remote draft" || len(snapshot.Messages) != 0 || len(snapshot.Thread.ComposerSubmissions) != 0 {
		t.Fatal("local Runtime consumed a draft owned by the disconnected host", err)
	}
	// Reachability does not grant the desktop's Provider registry ownership.
	sqliteExec(t, storage, `UPDATE worktrees SET availability='available' WHERE id='remote-worktree'`)
	registry, err := NewProviderRegistryState(storage, nil, "en")
	if err != nil {
		t.Fatal(err)
	}
	chat := &ChatService{storage: storage, registry: registry}
	instance, model := "codex", "local-model"
	_, err = chat.CreateTab(c.ChatTabCreateInput{WorktreeID: "remote-worktree", TabID: "tab", TargetGroupID: "group", ProviderInstanceID: &instance, ModelID: &model})
	requireSSHCode(t, err, "REMOTE_EXECUTION_REQUIRED")
	_, err = chat.UpdateConfiguration(c.ChatThreadConfigurationInput{ThreadID: "remote-chat", ProviderInstanceID: "codex", ModelID: "local-model"})
	requireSSHCode(t, err, "REMOTE_EXECUTION_REQUIRED")
	if err := AssertLocalWorktree(storage, "local-worktree"); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.DeleteProjectHostBinding(remote.ID); err == nil {
		t.Fatal("bound worktree lost its owner")
	}
	changed := remote
	changed.Host = local.Host
	_, err = storage.SaveProjectHostBinding(changed)
	requireSSHCode(t, err, "PROJECT_HOST_MISMATCH")
	changed = remote
	changed.RootPath = "/remote-renamed"
	if _, err := storage.SaveProjectHostBinding(changed); err != nil {
		t.Fatal(err)
	}
	binding, err := storage.ResolveWorktreeBinding("remote-worktree")
	if err != nil || binding.RootPath != "/remote-renamed" || binding.Host.Kind != "ssh" {
		t.Fatal(binding, err)
	}
	sqliteExec(t, storage, `INSERT INTO projects(id,name,root_path,vcs,created_at,updated_at) VALUES ('another','Another','/another','git','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	foreign := local
	foreign.ID = "foreign-binding"
	foreign.ProjectID = "another"
	foreign.RootPath = "/another"
	if _, err := storage.SaveProjectHostBinding(foreign); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE worktrees SET binding_id='foreign-binding' WHERE id='remote-worktree'`)
	_, err = storage.ResolveWorktreeBinding("remote-worktree")
	requireSSHCode(t, err, "WORKTREE_HOST_UNRESOLVED")
	requireSSHCode(t, AssertLocalWorktree(storage, "missing-worktree"), "WORKTREE_NOT_FOUND")
	if deleted, err := storage.DeleteProjectHostBinding(remote.ID); err != nil || !deleted {
		t.Fatal("unowned binding could not be removed", err)
	}
	if deleted, err := storage.DeleteProjectHostBinding(remote.ID); err != nil || deleted {
		t.Fatal("missing binding reported deleted", err)
	}

}

// Discovery may return a new ID for an existing checkout. Its durable identity,
// display name, sessions and other hosts' availability must survive reconciliation.
func TestSQLiteWorktreeSyncPreservesOwnersAndDrafts(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "original", "missing")
	local := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(local)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	remote := local
	remote.ID = "remote"
	remote.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}
	if _, err := storage.SaveProjectHostBinding(remote); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('remote-checkout','project','remote','/project/original',0,'available')`)
	sqliteExec(t, storage, `UPDATE worktrees SET display_name='My checkout' WHERE id='original'`)
	seedSQLiteThread(t, storage, "original", "retained-chat", map[string]any{"messageCount": 2})
	branch := "feature/new"
	input := c.Worktree{ID: "rediscovered-id", ProjectID: "project", Path: "/project/original", Branch: &branch, Availability: "available", IsMainWorktree: true}
	if err := storage.SyncWorktrees("project", []c.Worktree{input}, nil); err != nil {
		t.Fatal(err)
	}
	current, err := storage.GetWorktree("original")
	if err != nil || current == nil || current.Branch == nil || *current.Branch != branch || !current.IsMainWorktree || current.DisplayName == nil || *current.DisplayName == nil || **current.DisplayName != "My checkout" {
		t.Fatal("checkout metadata or identity lost", current, err)
	}
	if created, err := storage.GetWorktree(input.ID); err != nil || created != nil {
		t.Fatal("path reconciliation created second owner", created, err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE chat.worktree_id='original'`) != 1 {
		t.Fatal("history lost its owner")
	}
	missing, _ := storage.GetWorktree("missing")
	other, _ := storage.GetWorktree("remote-checkout")
	if missing.Availability != "unavailable" || other.Availability != "available" {
		t.Fatal("sync affected wrong binding")
	}
	found, err := storage.FindWorktreeByPath(input.Path, nil)
	if err != nil || found == nil || found.ID != "original" {
		t.Fatal(found, err)
	}
	found, err = storage.FindWorktreeByPath(input.Path, &remote.Host)
	if err != nil || found == nil || found.ID != "remote-checkout" {
		t.Fatal("same remote path selected local owner", found, err)
	}
	// A later primary-key collision must undo the earlier insert and the blanket
	// unavailable update, rather than leave a partially applied discovery result.
	good := input
	good.ID = "new-owner"
	good.Path = "/project/new"
	collision := input
	collision.ID = "remote-checkout"
	collision.Path = "/project/collision"
	if err := storage.SyncWorktrees("project", []c.Worktree{good, collision}, nil); err == nil {
		t.Fatal("cross-host primary key collision accepted")
	}
	if inserted, err := storage.GetWorktree(good.ID); err != nil || inserted != nil {
		t.Fatal("failed sync left partial insert")
	}
	current, _ = storage.GetWorktree("original")
	if current.Availability != "available" {
		t.Fatal("failed sync changed availability")
	}
	foreign := input
	foreign.BindingID = &remote.ID
	requireSSHCode(t, storage.SyncWorktrees("project", []c.Worktree{foreign}, nil), "WORKTREE_HOST_MISMATCH")
}

// A remote projection preserves desktop-owned labels/icons, filters user-hidden
// paths, and updates repository facts only from the first host of a remote-only
// Project. Metadata and Worktree writes must roll back together on failure.
func TestSQLiteRemoteProjectProjectionOwnership(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"first-remote", "secondary-remote", "with-local"} {
		t.Run(mode, func(t *testing.T) {
			storage, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, storage)
			sqliteExec(t, storage, `DELETE FROM project_host_bindings WHERE id='binding'`)
			base := c.ProjectHostBinding{ID: "local", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
			if mode == "with-local" {
				if _, err := storage.SaveProjectHostBinding(base); err != nil {
					t.Fatal(err)
				}
			}
			target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
			if err != nil {
				t.Fatal(err)
			}
			binding := base
			binding.ID = "remote"
			binding.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}
			if mode == "secondary-remote" {
				first, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "First", Source: "manual", Host: "first.invalid", Username: "tester", Port: 22})
				if err != nil {
					t.Fatal(err)
				}
				earlier := binding
				earlier.ID = "earlier"
				earlier.Host.ConnectionProfileID = &first.ID
				if _, err := storage.SaveProjectHostBinding(earlier); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := storage.SaveProjectHostBinding(binding); err != nil {
				t.Fatal(err)
			}
			sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('hidden-id','project',?,'/remote/hidden',0,'detached')`, binding.ID)
			original, err := storage.GetProject("project")
			if err != nil {
				t.Fatal(err)
			}
			remoteProject := *original
			remoteProject.ID = "remote-project"
			remoteProject.Name = "Host supplied name"
			remoteProject.RootPath = "/remote"
			remoteProject.UpdatedAt = "2026-02-01T00:00:00Z"
			remote := c.ProjectWithWorktrees{Project: remoteProject, Worktrees: []c.Worktree{{ID: "remote-main", ProjectID: "remote-project", Path: "/remote", Availability: "available", IsMainWorktree: true}, {ID: "hidden-id", ProjectID: "remote-project", Path: "/remote/hidden", Availability: "available"}}}
			mirrored, err := storage.MirrorRemoteProjectProjection(binding, remote)
			if err != nil {
				t.Fatal(err)
			}
			if mirrored.Project.Name != original.Name || !reflect.DeepEqual(mirrored.Project.IconPreference, original.IconPreference) {
				t.Fatal("remote projection replaced user-owned metadata")
			}
			expectedRoot := original.RootPath
			if mode == "first-remote" {
				expectedRoot = "/remote"
			}
			if mirrored.Project.RootPath != expectedRoot {
				t.Fatal("wrong binding changed Project repository facts")
			}
			if len(mirrored.Worktrees) != 2 || mirrored.Worktrees[0].ID != "remote-main" || mirrored.Worktrees[0].ProjectID != "project" || *mirrored.Worktrees[0].BindingID != binding.ID ||
				mirrored.Worktrees[1].ID != "hidden-id" || mirrored.Worktrees[1].Availability != "removed" {
				t.Fatal("hidden path restored or mirror ownership changed", mirrored.Worktrees)
			}
			current, err := storage.GetProjectHostBinding(binding.ID)
			if err != nil || current.RootPath != "/remote" {
				t.Fatal(current, err)
			}
			// The first row succeeds, then the same ID at a different path conflicts.
			broken := remote
			broken.Project.RootPath = "/must-rollback"
			broken.Worktrees = append([]c.Worktree{}, remote.Worktrees[:1]...)
			broken.Worktrees[0].ID = "partial-insert"
			broken.Worktrees[0].Path = "/partial"
			collision := remote.Worktrees[0]
			collision.Path = "/different-path"
			broken.Worktrees = append(broken.Worktrees, collision)
			if _, err := storage.MirrorRemoteProjectProjection(*current, broken); err == nil {
				t.Fatal("invalid projection succeeded")
			}
			after, err := storage.GetProjectHostBinding(binding.ID)
			if err != nil || after.RootPath != current.RootPath {
				t.Fatal("binding metadata was not rolled back", err)
			}
			project, err := storage.GetProject("project")
			if err != nil || project.RootPath != expectedRoot {
				t.Fatal("Project metadata was not rolled back", err)
			}
			if partial, err := storage.GetWorktree("partial-insert"); err != nil || partial != nil {
				t.Fatal("partial projection survived failure", err)
			}
			saved, err := storage.GetWorktree("remote-main")
			if err != nil || saved.Availability != "available" {
				t.Fatal("failed projection changed availability", err)
			}
		})
	}
}

// Provider choices and custom instructions survive reopening; invalid writes
// cannot erase them.
func TestSQLiteProviderSettingsPreserveChoices(t *testing.T) {
	t.Parallel()
	s, path := sqliteFixture(t)
	value, err := s.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	value.DefaultChatModel = &c.ModelSelection{InstanceID: "chosen-provider", Model: "chosen-model", Options: map[string]any{}}
	value.CommitMessagePrompt = "Keep my custom instructions"
	ids := []string{"disabled-plugin"}
	value.DisabledPluginIDs = &ids
	if _, err = s.SaveProviderApplicationSettings(*value); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	got, err := reopened.GetProviderApplicationSettings()
	if err != nil || !reflect.DeepEqual(got, value) {
		t.Fatal("settings changed after reopening", got, err)
	}
	invalid := *got
	invalid.DisabledSkillIDs = []string{""}
	if _, err = reopened.SaveProviderApplicationSettings(invalid); err == nil {
		t.Fatal("invalid preferences replaced saved choices")
	}
	got, err = reopened.GetProviderApplicationSettings()
	if err != nil || !reflect.DeepEqual(got, value) {
		t.Fatal("failed save changed preferences", got, err)
	}
	// A config.toml the user broke keeps the last valid settings and refuses
	// writes, so saving from the UI cannot overwrite what the user is editing.
	configPath := filepath.Join(filepath.Dir(path), "config.toml")
	broken := []byte("[providers]\ncheck_for_update = false\n")
	if err = os.WriteFile(configPath, broken, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.ProviderSettings().Refresh(); err == nil {
		t.Fatal("a misspelt setting was silently ignored")
	}
	kept, err := reopened.GetProviderApplicationSettings()
	if err != nil || !strings.Contains(kept.ConfigError, "providers.check_for_update") || !reflect.DeepEqual(kept.DefaultChatModel, value.DefaultChatModel) {
		t.Fatal("broken file lost the last valid settings or hid its error", kept, err)
	}
	change := *kept
	change.CommitMessagePrompt = "Overwrite"
	var runtimeErr *c.RuntimeError
	if _, err = reopened.SaveProviderApplicationSettings(change); !errors.As(err, &runtimeErr) || runtimeErr.Code != "PROVIDER_CONFIG_INVALID" {
		t.Fatal("saved over a broken config.toml", err)
	}
	if raw, err := os.ReadFile(configPath); err != nil || !bytes.Equal(raw, broken) {
		t.Fatal("broken config.toml was rewritten", string(raw), err)
	}
}

// Partial settings edits must not reset unrelated model/plugin choices. Explicit
// null clears only the requested model, and plugin toggles use their own owner.
func TestProviderSettingsPatchPreservesOmittedChoices(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFixture(t)
	current, err := s.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	current.DefaultChatModel = &c.ModelSelection{InstanceID: "chosen", Model: "chat"}
	current.ChatTitleModel = &c.ModelSelection{InstanceID: "chosen", Model: "title"}
	ids := []string{"disabled"}
	current.DisabledPluginIDs = &ids
	if _, err = s.SaveProviderApplicationSettings(*current); err != nil {
		t.Fatal(err)
	}
	patch, err := c.ParseProviderApplicationSettingsPatch([]byte(`{"defaultChatModel":null,"commitMessagePrompt":"  keep custom rules  ","checkForUpdates":false}`))
	if err != nil {
		t.Fatal(err)
	}
	next, err := c.ApplyProviderApplicationSettingsPatch(*current, patch)
	if err != nil {
		t.Fatal(err)
	}
	if next.DefaultChatModel != nil || !reflect.DeepEqual(next.ChatTitleModel, current.ChatTitleModel) || !reflect.DeepEqual(next.DisabledPluginIDs, current.DisabledPluginIDs) || next.CheckForUpdates || next.CommitMessagePrompt != "keep custom rules" {
		t.Fatal("patch reset unrelated preference", next)
	}
	if _, err = s.SaveProviderApplicationSettings(*next); err != nil {
		t.Fatal(err)
	}
	// Public patch values are revalidated after callers mutate them.
	patch["disabledPluginIds"] = json.RawMessage(`[]`)
	if _, err = c.ApplyProviderApplicationSettingsPatch(*next, patch); err == nil {
		t.Fatal("application patch bypassed plugin policy owner")
	}
	got, err := s.GetProviderApplicationSettings()
	if err != nil || !reflect.DeepEqual(got, next) {
		t.Fatal("invalid patch changed stored choices", got, err)
	}
}

// Unavailable model choices cannot overwrite preferences. Agent hook failure
// after persistence must not falsely report success or suspend Terminal tracking.
func TestProviderSettingsServicePreservesOriginalMutationBoundary(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	var order []string
	hookFailure := true
	effects := ProviderSettingsEffects{
		KnownSelection:       ProviderSelectionView{{InstanceID: "chosen", Enabled: true, Snapshot: &ProviderSelectionSnapshot{Models: []c.ProviderModel{{ID: "available", Availability: "available"}}}}}.KnownSelection,
		KnownCommitSelection: ProviderSelectionView{{InstanceID: "opencode", Enabled: true, Snapshot: &ProviderSelectionSnapshot{Models: []c.ProviderModel{{ID: "open/model", Availability: "available"}}}}}.KnownSelection,
		RefreshMaintenance:   func() error { return nil },
		EnsureAgentBridge:    func(context.Context) error { order = append(order, "bridge"); return nil },
		SetManagedHooksEnabled: func(_ context.Context, enabled bool) error {
			got, err := storage.GetProviderApplicationSettings()
			if err != nil {
				t.Fatal(err)
			}
			if got.AgentStatusHooksEnabled != enabled {
				t.Fatal("hooks ran before persistence")
			}
			order = append(order, "hooks")
			if hookFailure {
				return errors.New("hook update failed")
			}
			return nil
		},
		SuspendAgentStatusUpdates: func() { order = append(order, "suspend") },
	}
	service := NewProviderSettingsService(storage, effects, &KeyedOperationQueue{})
	patch, _ := c.ParseProviderApplicationSettingsPatch([]byte(`{"defaultChatModel":{"instanceId":"chosen","model":"missing"}}`))
	_, err := service.Update(context.Background(), patch)
	requireSSHCode(t, err, "MODEL_NOT_FOUND")
	got, err := storage.GetProviderApplicationSettings()
	if err != nil || got.DefaultChatModel != nil {
		t.Fatal("invalid model persisted", err)
	}
	patch, _ = c.ParseProviderApplicationSettingsPatch([]byte(`{"commitMessageModel":{"instanceId":"opencode","model":"open/model"}}`))
	if got, err = service.Update(context.Background(), patch); err != nil || got.CommitMessageModel == nil || got.CommitMessageModel.InstanceID != "opencode" || got.DefaultChatModel != nil {
		t.Fatal("saving a non-Codex commit model must not change the default Chat model", err)
	}
	order = nil
	patch, _ = c.ParseProviderApplicationSettingsPatch([]byte(`{"agentStatusHooksEnabled":false}`))
	if _, err = service.Update(context.Background(), patch); err == nil {
		t.Fatal("failed hooks reported success")
	}
	got, err = storage.GetProviderApplicationSettings()
	if err != nil || got.AgentStatusHooksEnabled || !reflect.DeepEqual(order, []string{"bridge", "hooks"}) {
		t.Fatal("post-save failure boundary changed", got, order, err)
	}
	hookFailure = false
	patch, _ = c.ParseProviderApplicationSettingsPatch([]byte(`{"agentStatusHooksEnabled":true}`))
	if _, err = service.Update(context.Background(), patch); err != nil {
		t.Fatal(err)
	}
	order = nil
	patch, _ = c.ParseProviderApplicationSettingsPatch([]byte(`{"agentStatusHooksEnabled":false}`))
	if _, err = service.Update(context.Background(), patch); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"bridge", "hooks", "suspend"}) {
		t.Fatal("terminal suspended before managed hooks", order)
	}
}

// A restart shows each Provider's last probe result while it is checked again.
// A cache never restores readiness, is never reused for a changed
// configuration, and an invalid or unreadable cache is simply no cache.
func TestProviderSnapshotCacheFilesPreserveOwnershipAndRejectInvalidWrites(t *testing.T) {
	t.Parallel()
	s, path := sqliteFixture(t)
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"one","kind":"codex","displayName":"One","status":"ready","installed":true,"auth":{"status":"unknown"},"version":null,"models":[{"id":"m","name":"Model"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	cache := c.ProviderSnapshotCache{InstanceID: "one", Kind: "codex", ConfigFingerprint: "fingerprint-one", Snapshot: *snapshot, CheckedAt: snapshot.CheckedAt}
	if _, err = s.SaveProviderSnapshotCache(cache); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	cached, err := reopened.GetProviderSnapshotCache("one")
	if err != nil || !reflect.DeepEqual(cached, &cache) {
		t.Fatal("snapshot lost on restart", cached, err)
	}
	if other, err := reopened.GetProviderSnapshotCache("two"); err != nil || other != nil {
		t.Fatal("cache crossed instance ownership", other, err)
	}
	checking := *snapshot
	checking.DisplayName = "Renamed Provider"
	checking.Status = "checking"
	hydrated, err := HydrateProviderSnapshot(reopened, checking, "fingerprint-one")
	if err != nil || hydrated == nil || hydrated.Status != "checking" || hydrated.DisplayName != checking.DisplayName || hydrated.ModelsStale == nil || !*hydrated.ModelsStale {
		t.Fatal("cache restored execution readiness or stale config label", hydrated, err)
	}
	if mismatch, err := HydrateProviderSnapshot(reopened, checking, "changed-config"); err != nil || mismatch != nil {
		t.Fatal("old configuration cache reused", mismatch, err)
	}
	invalidCache := cache
	invalidCache.Snapshot.Capabilities.Resume = false
	if _, err = reopened.SaveProviderSnapshotCache(invalidCache); err == nil {
		t.Fatal("invalid capabilities replaced usable cache")
	}
	if cached, err = reopened.GetProviderSnapshotCache("one"); err != nil || !reflect.DeepEqual(cached, &cache) {
		t.Fatal("failed write changed snapshot", err)
	}
	file := filepath.Join(filepath.Dir(path), "caches", "providers", "one.json")
	if err = os.WriteFile(file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if corrupted, err := reopened.GetProviderSnapshotCache("one"); err != nil || corrupted != nil {
		t.Fatal("corrupt cache not ignored", err)
	}
	if fallback, err := HydrateProviderSnapshot(reopened, checking, "fingerprint-one"); err != nil || fallback != nil {
		t.Fatal("corrupt cache restored models", fallback, err)
	}
}

// Probe completion persists its result before returning publishable state and
// never writes model choices: an unset default stays unset, which means the
// first available model, and a user's choice stays as written.
func TestProviderProbeTasksCommitSQLiteAndPreservePreferences(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	settings, err := storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.CommitMessageModel = &c.ModelSelection{InstanceID: "user-chosen", Model: "keep"}
	if _, err = storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(filepath.Dir(path), "config.toml")
	written, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	view := ProviderSelectionView{{InstanceID: "earlier", Enabled: true}, {InstanceID: "later", Enabled: true}}
	publications := make(chan *CommittedProviderProbe, 2)
	tasks := NewProviderProbeTasks(time.Second, func(id string) *c.ProviderSnapshot { return view.find(id).Snapshot }, func(adapter *ProviderProbeAdapter, generation uint64, snapshot c.ProviderSnapshot) (c.ProviderSnapshot, error) {
		committed, err := CommitProviderProbe(storage, view, ProviderProbeCommitIdentity{InstanceID: adapter.InstanceID, Kind: "codex", ConfigFingerprint: "fingerprint-" + adapter.InstanceID}, generation, snapshot)
		if err != nil {
			return snapshot, err
		}
		publications <- committed
		return committed.Snapshot, nil
	})
	adapters := map[string]*ProviderProbeAdapter{}
	for _, id := range []string{"earlier", "later"} {
		snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"` + id + `","kind":"codex","displayName":"` + id + `","status":"ready","installed":true,"auth":{"status":"authenticated"},"version":null,"models":[{"id":"model","name":"Model"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
		if err != nil {
			t.Fatal(err)
		}
		adapter := &ProviderProbeAdapter{InstanceID: id, Checking: func() c.ProviderSnapshot { checking := *snapshot; checking.Status = "checking"; return checking }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return *snapshot, nil }}
		adapters[id] = adapter
		generation := tasks.ReplaceAuthority(id, adapter)
		view.find(id).AdapterGeneration = &generation
	}
	for _, id := range []string{"later", "earlier"} {
		if _, err := tasks.Probe(context.Background(), adapters[id]); err != nil {
			t.Fatal(err)
		}
		committed := awaitProbeSignal(t, publications)
		if committed.ApplicationSettings.DefaultChatModel != nil || committed.ApplicationSettings.CommitMessageModel.InstanceID != "user-chosen" || !committed.TerminalLaunchable {
			t.Fatal("probe changed model choices", committed)
		}
		cache, err := storage.GetProviderSnapshotCache(id)
		if err != nil || cache == nil || cache.Snapshot.Status != "ready" || cache.ConfigFingerprint != "fingerprint-"+id {
			t.Fatal("publication preceded durable snapshot", id, err)
		}
	}
	if raw, err := os.ReadFile(configPath); err != nil || !bytes.Equal(raw, written) {
		t.Fatal("probe wrote the user's config.toml", string(raw), err)
	}
}

// A probe result that cannot be stored reports failure. The in-memory state
// it already changed stays changed rather than being rolled back.
func TestProviderProbeCommitPreservesSnapshotWriteFailureBoundary(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	// A file where the cache directory belongs makes every cache write fail.
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "caches"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"p","kind":"codex","displayName":"P","status":"ready","installed":true,"auth":{"status":"unknown"},"version":null,"models":[{"id":"m","name":"M"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	generation := uint64(1)
	view := ProviderSelectionView{{InstanceID: "p", Enabled: true, AdapterGeneration: &generation}}
	result, err := CommitProviderProbe(storage, view, ProviderProbeCommitIdentity{InstanceID: "p", Kind: "codex", ConfigFingerprint: "f"}, generation, *snapshot)
	if err == nil || result != nil {
		t.Fatal("failed snapshot write reported publishable success")
	}
	if view[0].Snapshot == nil || view[0].VerifiedGeneration == nil {
		t.Fatal("failure boundary unexpectedly rolled back prior work")
	}
}

// Provider configuration lives in config.toml beside the database. Hearth
// writes only what differs from the defaults, keeps the rest of the file as
// the user wrote it, and an edit that fails leaves the file as it was.
func TestProviderConfigFileKeepsUserConfigurationAndCacheIdentity(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	configPath := filepath.Join(filepath.Dir(path), "config.toml")
	userText := "# My MCP services\n[mcp.servers.docs]\nurl = \"https://docs.example\" # keep\nproviders = { codex = true }\n"
	if err := os.WriteFile(configPath, []byte(userText), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.ProviderSettings().Refresh(); err != nil {
		t.Fatal(err)
	}
	configs, err := storage.ListProviders()
	if err != nil || len(configs) != 4 {
		t.Fatal("default instances missing without Provider tables", configs, err)
	}
	config, err := c.ParseProviderInstanceConfig([]byte(`{"instanceId":"codex-work","kind":"codex","displayName":"Work","enabled":false,"binaryPath":"custom-provider","homePath":"~/.codex-work","terminalLaunchArgs":[],"environmentVariables":{"TOKEN":"MY_TOKEN"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.UpsertProvider(*config); err != nil {
		t.Fatal(err)
	}
	// Saving from Settings sends the whole instance back, Terminal arguments
	// included; only the field the user changed is written.
	saveFromSettings := func(id string, patch c.ProviderSettingsPatch) c.ProviderInstanceConfig {
		t.Helper()
		current, _ := storage.ProviderSettings().Instance(id)
		patch["instanceId"], _ = json.Marshal(id)
		next, err := ApplyProviderSettingsPatch(current, patch)
		if err != nil {
			t.Fatal(err)
		}
		if err = storage.UpsertProvider(*next); err != nil {
			t.Fatal(err)
		}
		return *next
	}
	claude := saveFromSettings("claude", c.ProviderSettingsPatch{"enabled": json.RawMessage("false")})
	// Turning a default instance off and on again leaves it at its defaults.
	saveFromSettings("pi", c.ProviderSettingsPatch{"enabled": json.RawMessage("false")})
	saveFromSettings("pi", c.ProviderSettingsPatch{"enabled": json.RawMessage("true")})
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasPrefix(text, userText) || !strings.Contains(text, `TOKEN = '$MY_TOKEN'`) || strings.Contains(text, "[providers.instances.codex]") || strings.Contains(text, "[providers.instances.pi]") {
		t.Fatal("Provider write changed the user's tables or wrote defaults", text)
	}
	if !strings.Contains(text, "[providers.instances.claude]\nenabled = false\n\n") && !strings.HasSuffix(text, "[providers.instances.claude]\nenabled = false\n") {
		t.Fatal("default instance change not written as its difference", text)
	}
	if err = storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	got, ok := reopened.ProviderSettings().Instance("codex-work")
	if !ok || !reflect.DeepEqual(got, *config) {
		t.Fatal("custom instance changed across restart", got, *config)
	}
	claude.Enabled = true
	if err = reopened.UpsertProvider(claude); err != nil {
		t.Fatal(err)
	}
	if raw, _ = os.ReadFile(configPath); strings.Contains(string(raw), "[providers.instances.claude]") {
		t.Fatal("restoring a default left its table", string(raw))
	}
	// Turning a shared setting off and on again leaves the file as it was;
	// a table the user commented keeps its header.
	toggleUpdates := func() {
		t.Helper()
		for _, on := range []bool{false, true} {
			settings, err := reopened.GetProviderApplicationSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.CheckForUpdates = on
			if _, err = reopened.SaveProviderApplicationSettings(*settings); err != nil {
				t.Fatal(err)
			}
		}
	}
	original, _ := os.ReadFile(configPath)
	toggleUpdates()
	if raw, _ = os.ReadFile(configPath); string(raw) != string(original) {
		t.Fatalf("restoring a default setting left\n%s\nwas\n%s", raw, original)
	}
	commented := string(original) + "\n[providers]\n# checked by hand\n"
	if err = os.WriteFile(configPath, []byte(commented), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.ProviderSettings().Refresh(); err != nil {
		t.Fatal(err)
	}
	toggleUpdates()
	if raw, _ = os.ReadFile(configPath); string(raw) != commented {
		t.Fatalf("restoring a default setting removed the user's comment\n%s", raw)
	}

	fingerprint, err := ProviderModelCatalogFingerprint(got)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := c.ParseProviderSnapshot([]byte(`{"instanceId":"codex-work","kind":"codex","displayName":"Work","status":"ready","installed":true,"auth":{"status":"unknown"},"version":null,"models":[{"id":"cached","name":"Cached"}],"capabilities":{"provider":"codex","resume":true,"features":[]},"checkedAt":"2026-11-07T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := *parsed
	if _, err = reopened.SaveProviderSnapshotCache(c.ProviderSnapshotCache{InstanceID: "codex-work", Kind: "codex", ConfigFingerprint: fingerprint, Snapshot: snapshot, CheckedAt: snapshot.CheckedAt}); err != nil {
		t.Fatal(err)
	}
	changed := got
	changed.BinaryPath = "new-provider"
	if err = reopened.UpsertProvider(changed); err != nil {
		t.Fatal(err)
	}
	nextFingerprint, err := ProviderModelCatalogFingerprint(changed)
	if err != nil {
		t.Fatal(err)
	}
	if restored, err := HydrateProviderSnapshot(reopened, c.ProviderSnapshot{InstanceID: "codex-work", Kind: "codex", Status: "checking"}, nextFingerprint); err != nil || restored != nil {
		t.Fatal("changed executable reused old model cache", restored, err)
	}

	before, _ := os.ReadFile(configPath)
	invalid := changed
	invalid.BinaryPath = ""
	if err = reopened.UpsertProvider(invalid); err == nil {
		t.Fatal("invalid config overwrote user settings")
	}
	// Two instances of one kind sharing a directory would import the same
	// sessions twice and overwrite each other's sign-in.
	shared := changed
	shared.InstanceID, shared.HomePath = "codex-2", nil
	var runtimeErr *c.RuntimeError
	if err = reopened.UpsertProvider(shared); !errors.As(err, &runtimeErr) || runtimeErr.Code != "PROVIDER_HOME_CONFLICT" {
		t.Fatal("instance shared the default Codex home", err)
	}
	if after, _ := os.ReadFile(configPath); !bytes.Equal(before, after) {
		t.Fatal("failed edit changed config.toml", string(after))
	}
	if _, err := reopened.deleteProvider("codex"); !errors.As(err, &runtimeErr) || runtimeErr.Code != "PROVIDER_DEFAULT_DELETE" {
		t.Fatal("default instance deleted", err)
	}
	removed, err := reopened.deleteProvider("codex-work")
	if err != nil || !removed.Removed {
		t.Fatal(removed, err)
	}
	if again, err := reopened.deleteProvider("codex-work"); err != nil || again.Removed {
		t.Fatal("missing config reported deleted", again, err)
	}
	if cache, err := reopened.GetProviderSnapshotCache("codex-work"); err != nil || cache != nil {
		t.Fatal("deleted instance left its cache", cache, err)
	}
	if raw, _ = os.ReadFile(configPath); !strings.HasPrefix(string(raw), userText) {
		t.Fatal("deletion changed the user's tables", string(raw))
	}
}

// Managed identity, auth-path ownership and selection must survive restart
// independently for same-kind Provider instances. Corrupt list rows must not
// hide healthy accounts, while explicitly opening a corrupt identity must fail.
func TestSQLiteProviderAccountRecoveryAndIsolation(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	for _, id := range []string{"account-provider-a", "account-provider-b"} {
		raw, _ := json.Marshal(map[string]any{"instanceId": id, "kind": "codex", "displayName": id, "enabled": true, "binaryPath": "codex", "homePath": "~/." + id})
		config, err := c.ParseProviderInstanceConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.UpsertProvider(*config); err != nil {
			t.Fatal(err)
		}
	}

	first := "12345678-1234-4234-8234-123456789abc"
	second := "22345678-1234-4234-8234-123456789abc"
	timestamp := "2026-11-07T00:00:00Z"
	account := StoredProviderAccount{Summary: c.ProviderManagedAccountSummary{AccountID: first, ProviderInstanceID: "account-provider-a", Provider: "codex", Email: "person@example.com", AuthStatus: "authenticated", CreatedAt: timestamp, UpdatedAt: timestamp, LastAuthenticatedAt: timestamp}, AuthPath: "/isolated/account-a"}
	if _, err := storage.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	account.Summary.AccountID = second
	account.Summary.ProviderInstanceID = "account-provider-b"
	account.AuthPath = "/isolated/account-b"
	if _, err := storage.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveProviderAccountSelection("account-provider-a", &first); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	selected, err := reopened.GetProviderAccountSelection("account-provider-a")
	if err != nil || selected == nil || *selected != first {
		t.Fatal("account selection lost on restart", err)
	}
	other, err := reopened.GetProviderAccountSelection("account-provider-b")
	if err != nil || other != nil {
		t.Fatal("selection crossed Provider instance", err)
	}
	values, err := reopened.ListProviderAccounts("account-provider-a")
	if err != nil || len(values) != 1 || values[0].Summary.AccountID != first || values[0].AuthPath != "/isolated/account-a" {
		t.Fatal("account identity/path ownership lost", values, err)
	}
	// Updates preserve original SQL creation time while replacing the snapshot.
	account.Summary.CreatedAt = "2026-11-08T00:00:00Z"
	if _, err := reopened.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	var created string
	if err := reopened.conn.QueryRowContext(context.Background(), `SELECT created_at FROM provider_accounts WHERE account_id=?`, second).Scan(&created); err != nil || created != timestamp {
		t.Fatal("account upsert replaced original creation time", err)
	}
	sqliteExec(t, reopened, `UPDATE provider_accounts SET snapshot_json='{}' WHERE account_id=?`, second)
	if _, err := reopened.GetProviderAccount(second); err == nil {
		t.Fatal("corrupt explicit identity accepted")
	}
	corrupt, err := reopened.ListProviderAccounts("account-provider-b")
	if err != nil || len(corrupt) != 0 {
		t.Fatal("list did not isolate corrupt row", err)
	}
	// One instance has at most one selected account at any time.
	third := "32345678-1234-4234-8234-123456789abc"
	account.Summary.AccountID, account.Summary.ProviderInstanceID, account.AuthPath = third, "account-provider-a", "/isolated/account-a2"
	if _, err := reopened.SaveProviderAccount(account); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SaveProviderAccountSelection("account-provider-a", &third); err != nil {
		t.Fatal(err)
	}
	var selectedCount int
	if err := reopened.conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM provider_accounts WHERE provider_instance_id=? AND selected=1`, "account-provider-a").Scan(&selectedCount); err != nil || selectedCount != 1 {
		t.Fatal("instance kept two selected accounts", selectedCount, err)
	}
	if err := reopened.SaveProviderAccountSelection("account-provider-a", &first); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, reopened, `INSERT INTO provider_codex_reset_attempts(provider_instance_id,provider_account_id,request_id,offer_revision,created_at) VALUES(?,?,?,?,?)`, "account-provider-a", first, "request", "offer", timestamp)
	removed, err := reopened.DeleteProviderAccount(first)
	if err != nil || !removed {
		t.Fatal("account deletion failed", err)
	}
	var attempts int
	if err := reopened.conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM provider_codex_reset_attempts WHERE provider_account_id=?`, first).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatal("deleted account retained reset receipt", err)
	}
	if value, err := reopened.GetProviderAccount(first); err != nil || value != nil {
		t.Fatal("deleted account remains readable", err)
	} // The selected account took its selection with it: new Chats use the
	// Provider's own sign-in, not a removed account.
	if selected, err := reopened.GetProviderAccountSelection("account-provider-a"); err != nil || selected != nil {
		t.Fatal("deleted account stayed selected", selected, err)
	}
}

// Confirmation must not register a directory, and reopening a project must not
// orphan its worktree sessions or replace user-assigned presentation metadata.
func TestProjectAddConfirmationAndDurableWorktreeOwnership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	directory := filepath.Join(root, "project")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "hearth.sqlite")
	storage, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	adder := NewProjectAdder(storage, root, filepath.Join(root, "managed"), nil)
	result, err := adder.Add(context.Background(), c.ProjectAddInput{Path: directory, Mode: "detect"})
	if err != nil || result.Status != "confirmation-required" {
		t.Fatalf("confirmation: %v %v", result, err)
	}
	projects, err := storage.ListProjects()
	if err != nil || len(projects) != 0 {
		t.Fatal("detect mutated project storage", err)
	}
	result, err = adder.Add(context.Background(), c.ProjectAddInput{Path: directory, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	projectID, worktreeID := result.Project.Project.ID, result.Project.Worktrees[0].ID
	// Editing presentation must preserve worktree ownership and recovery data.
	icon := c.ProjectIconPreference{Kind: "icon", Name: "code", Color: "blue"}
	updated, err := storage.UpdateProjectPresentation(c.ProjectUpdateInput{ProjectID: projectID, Name: "  My project  ", IconPreference: &icon})
	if err != nil || updated.Project.Name != "My project" || updated.Project.IconPreference != icon || updated.Worktrees[0].ID != worktreeID {
		t.Fatal("presentation update changed project ownership", err)
	}
	if _, err := storage.UpdateProjectPresentation(c.ProjectUpdateInput{ProjectID: projectID, Name: "   "}); err == nil {
		t.Fatal("blank name replaced the project's identity")
	}
	if _, err := storage.UpdateProjectPresentation(c.ProjectUpdateInput{ProjectID: projectID, Name: "My project"}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, "UPDATE worktrees SET display_name='My worktree' WHERE id=?", worktreeID)
	if err := storage.SaveChatViewSnapshots([]*c.ChatView{sessionDraft(t, worktreeID, "unsaved work")}); err != nil {
		t.Fatal(err)
	}
	result, err = adder.Add(context.Background(), c.ProjectAddInput{Path: directory, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Project.Project.ID != projectID || result.Project.Project.Name != "My project" || result.Project.Worktrees[0].ID != worktreeID {
		t.Fatal("duplicate add changed durable identity")
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err = OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	projects, err = storage.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatal("reopen lost project", err)
	}
	if projects[0].Project.IconPreference != icon {
		t.Fatal("name-only update or restart lost selected icon")
	}
	w := projects[0].Worktrees[0]
	if w.DisplayName == nil || *w.DisplayName == nil || **w.DisplayName != "My worktree" {
		t.Fatal("duplicate add overwrote worktree presentation")
	}
	var draft string
	if err := storage.conn.QueryRowContext(context.Background(), "SELECT json_extract(snapshot_json,'$.dirtyDraftContent') FROM worktree_file_tabs WHERE worktree_id=?", worktreeID).Scan(&draft); err != nil || draft != "unsaved work" {
		t.Fatal("duplicate add lost recovery", err)
	}
	adder = NewProjectAdder(storage, root, filepath.Join(root, "managed"), nil)
	if _, err := adder.Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "folder"}); err == nil {
		t.Fatal("managed-root ancestor accepted")
	}
}

// Initializing Git must create a real repository and retain the same durable
// worktree when subsequently opened from a child directory.
func TestProjectInitializeAndGitSubdirectoryRetainIdentity(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	directory := filepath.Join(root, "repository")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSQLiteStorage(filepath.Join(root, "hearth.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	adder := NewProjectAdder(storage, root, filepath.Join(root, "managed"), nil)
	initialized, err := adder.Add(context.Background(), c.ProjectAddInput{Path: directory, Mode: "initialize-git"})
	if err != nil {
		t.Fatal(err)
	}
	if initialized.Status != "added" || initialized.Project.Project.VCS != "git" || len(initialized.Project.Worktrees) != 1 {
		t.Fatal("Git initialization did not produce an actual worktree")
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		t.Fatal("Git repository was only represented in metadata", err)
	}
	child := filepath.Join(directory, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	reopened, err := adder.Add(context.Background(), c.ProjectAddInput{Path: child, Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Project.Project.ID != initialized.Project.Project.ID || reopened.Project.Worktrees[0].ID != initialized.Project.Worktrees[0].ID {
		t.Fatal("opening a Git subdirectory orphaned the original worktree")
	}
}

// Discovery retries must not duplicate saved commands, and an invalid selection
// must not partially persist a command that could later run in the wrong cwd.
func TestSQLiteScriptSelectionIsAtomicAndIdempotent(t *testing.T) {
	t.Parallel()
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	input := c.ScriptCreateManyInput{ProjectID: "project", Items: []c.ScriptCreateInput{
		{Name: "Build", Command: "  printf 'kept literal'  ", WorkingDirectory: `packages\app`},
		{Name: "Same command", Command: "  printf 'kept literal'", WorkingDirectory: "packages/app"},
	}}
	result, err := storage.CreateScripts(input)
	if err != nil || len(result.Created) != 1 || result.Skipped != 1 {
		t.Fatalf("selection: %#v %v", result, err)
	}
	saved := result.Created[0]
	retry, err := storage.CreateScripts(input)
	if err != nil || len(retry.Created) != 0 || retry.Skipped != 2 {
		t.Fatalf("retry duplicated command: %#v %v", retry, err)
	}
	invalid := c.ScriptCreateManyInput{ProjectID: "project", Items: []c.ScriptCreateInput{
		{Name: "First", Command: "echo first"}, {Name: "Outside", Command: "echo outside", WorkingDirectory: "../elsewhere"},
	}}
	if _, err := storage.CreateScripts(invalid); err == nil {
		t.Fatal("outside cwd accepted")
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	list, err := reopened.ListScripts("project")
	if err != nil || len(list) != 1 || list[0] != saved || list[0].Command != "  printf 'kept literal'" || list[0].WorkingDirectory != "packages/app" {
		t.Fatalf("saved ownership or content changed: %#v %v", list, err)
	}
	if _, err := reopened.CreateScript(c.ScriptCreateInput{ProjectID: "missing", Name: "Other", Command: "echo other"}); err == nil {
		t.Fatal("command saved under a missing Project")
	}
}

// Removing Hearth metadata must never delete the user's checkout or another Project.
func TestSQLiteProjectRemovalPreservesCheckout(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	marker := filepath.Join(root, "unsaved-user-file.txt")
	if err := os.WriteFile(marker, []byte("keep user content"), 0600); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSQLiteStorage(filepath.Join(t.TempDir(), "remove.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = storage.Close() }()
	seedSQLiteWorktrees(t, storage, "remove-worktree", "keep-worktree")
	var projectID string
	if err := storage.conn.QueryRowContext(context.Background(), "SELECT project_id FROM worktrees WHERE id='remove-worktree'").Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	// The seed shares a Project; add an unrelated owner explicitly before removing it.
	sqliteExec(t, storage, "INSERT INTO projects(id,name,root_path,vcs,work_root_name,created_at,updated_at) VALUES('unrelated','Unrelated',?,'none','unrelated','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')", root+"/other")
	sqliteExec(t, storage, "UPDATE projects SET root_path=? WHERE id=?", root, projectID)
	removed, err := storage.DeleteProject(projectID)
	if err != nil || !removed {
		t.Fatalf("remove failed: %v %v", removed, err)
	}
	content, err := os.ReadFile(marker)
	if err != nil || string(content) != "keep user content" {
		t.Fatal("metadata removal changed checkout content")
	}
	if sqliteCount(t, storage, "SELECT count(*) FROM projects WHERE id='unrelated'") != 1 {
		t.Fatal("removed another Project")
	}
	projects, err := storage.ListProjects()
	if err != nil || slices.ContainsFunc(projects, func(p c.ProjectWithWorktrees) bool { return p.Project.ID == projectID }) {
		t.Fatalf("removed Project is still listed: %v", err)
	}
}

// Removing a Project hides it without deleting its Chats; adding the same
// directory again must bring back the same Project, Worktree and Chat.
func TestProjectRemovalKeepsChatsUntilReadded(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	adder := NewProjectAdder(storage, root, t.TempDir(), nil)
	added, err := adder.Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	project, worktree := added.Project.Project.ID, added.Project.Worktrees[0].ID
	seedSQLiteThread(t, storage, worktree, "kept-chat", nil)
	snapshots, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshots.Close() }()
	removal := NewProjectRemoval(storage, snapshots, &removalScenarioOwners{}, &KeyedOperationQueue{})
	params, _ := json.Marshal(map[string]string{"projectId": project})
	if _, err := removal.Handle(context.Background(), c.Request{Method: "project.remove", Params: params}); err != nil {
		t.Fatal(err)
	}
	if existing, err := storage.GetProject(project); err != nil || existing != nil {
		t.Fatalf("removed Project is still active: %v %v", existing, err)
	}
	if sqliteCount(t, storage, "SELECT count(*) FROM chat_threads t JOIN chats chat ON chat.id=t.chat_id WHERE t.thread_id='kept-chat' AND chat.worktree_id=?", worktree) != 1 {
		t.Fatal("removing the Project deleted its Chat")
	}
	again, err := adder.Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Project.Project.ID != project || len(again.Project.Worktrees) != 1 || again.Project.Worktrees[0].ID != worktree {
		t.Fatalf("re-adding the directory created a new identity: %#v", again.Project)
	}
	state, err := storage.ReadSidebar()
	if err != nil || !slices.Contains(state.ProjectOrder, project) {
		t.Fatalf("restored Project is missing from the Sidebar: %v %v", state, err)
	}
}

// A Chat outlives its checkout: when the Worktree is removed, or its local
// folder is gone, the Chat stays listed and opens read-only; once the folder
// is back the Chat runs again.
func TestChatsOutliveTheirCheckout(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "removed", "missing")
	seedSQLiteThread(t, storage, "removed", "removed-chat", map[string]any{"messageCount": 1})
	seedSQLiteThread(t, storage, "missing", "missing-chat", map[string]any{"messageCount": 1})
	sqliteExec(t, storage, `UPDATE worktrees SET availability='removed' WHERE id='removed'`)
	sqliteExec(t, storage, `UPDATE worktrees SET availability='unavailable' WHERE id='missing'`)
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("outlive-checkout")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	rows, err := storage.listChatHistory(t.Context(), c.ChatListRead{ProjectID: "project"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"removed-chat", "missing-chat"} {
		if !slices.ContainsFunc(rows, func(row chatHistoryRow) bool { return row.id == id }) {
			t.Fatalf("%s left the Project's Chat list with its checkout", id)
		}
	}
	open := func(worktree, thread string) c.ChatExecution {
		t.Helper()
		view, err := sessions.GetWorktree(worktree)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := service.OpenTab(c.ChatTabOpenInput{WorktreeID: worktree, ThreadID: thread, TabID: "tab-" + thread, TargetGroupID: view.FocusedGroupID, OpenMode: "pinned"})
		if err != nil {
			t.Fatalf("%s did not open: %v", thread, err)
		}
		raw, _ := json.Marshal(map[string]string{"worktreeId": worktree, "threadId": thread})
		read, err := service.Handle(t.Context(), c.Request{Method: "chat.thread.get", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		if read.(*c.ChatThreadSnapshot).Execution != opened.Snapshot.Execution {
			t.Fatalf("%s reads as %q but opened as %q", thread, read.(*c.ChatThreadSnapshot).Execution, opened.Snapshot.Execution)
		}
		return opened.Snapshot.Execution
	}
	if got := open("removed", "removed-chat"); got != c.ChatExecutionWorktreeRemoved {
		t.Fatalf("a removed Worktree's Chat opened as %q, not read-only", got)
	}
	if got := open("missing", "missing-chat"); got != c.ChatExecutionWorktreeMissing {
		t.Fatalf("a Chat whose folder is gone opened as %q, not read-only", got)
	}
	sqliteExec(t, storage, `UPDATE worktrees SET availability='available' WHERE id='missing'`)
	if got := open("missing", "missing-chat"); got != "" {
		t.Fatalf("the Chat stayed read-only as %q after its folder came back", got)
	}
}

type removalScenarioOwners struct {
	blockers          []string
	failure           error
	closed, forgotten []string
}

func (o *removalScenarioOwners) Blockers(context.Context, []string) ([]string, error) {
	return o.blockers, o.failure
}
func (o *removalScenarioOwners) RemoteBlockers(context.Context, c.ProjectHostBinding) ([]string, error) {
	return nil, errors.New("unexpected remote operation")
}
func (o *removalScenarioOwners) Unbind(context.Context, c.ProjectHostBinding) error {
	return errors.New("unexpected remote operation")
}
func (o *removalScenarioOwners) CloseWorktreeFiles(_ context.Context, ids []string) error {
	o.closed = append([]string{}, ids...)
	return nil
}
func (o *removalScenarioOwners) ForgetNavigation(ids []string) {
	o.forgotten = append([]string{}, ids...)
}

// A previous successful inspection never authorizes deletion past newer live
// blockers or recoverable drafts; completed removal must retire queued snapshots.
func TestProjectRemovalRechecksOwnershipAndRetiresSnapshots(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	added, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	project := added.Project.Project.ID
	worktree := added.Project.Worktrees[0].ID
	snapshots, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = snapshots.Close() }()
	owners := &removalScenarioOwners{}
	removal := NewProjectRemoval(storage, snapshots, owners, &KeyedOperationQueue{})
	params, _ := json.Marshal(map[string]string{"projectId": project})
	request := c.Request{Method: "project.remove.inspect", Params: params}
	result, err := removal.Handle(context.Background(), request)
	if err != nil || len(result.(*c.ProjectRemoveInspection).Blockers) != 0 {
		t.Fatalf("inspection failed: %v %v", result, err)
	}
	request.Method = "project.remove"
	owners.blockers = []string{"running-agent"}
	if _, err := removal.Handle(context.Background(), request); err == nil {
		t.Fatal("inspection bypassed a newly running Agent")
	}
	owners.blockers = nil
	if _, err := snapshots.UpdateWorktree(sessionDraft(t, worktree, "recover this draft")); err != nil {
		t.Fatal(err)
	}
	if _, err := removal.Handle(context.Background(), request); err == nil {
		t.Fatal("new dirty draft was discarded")
	}
	if existing, err := storage.GetProject(project); err != nil || existing == nil {
		t.Fatal("blocked removal deleted metadata")
	}
	clean, err := core.CreateBlankChatView(worktree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snapshots.UpdateWorktree(clean); err != nil {
		t.Fatal(err)
	}
	if _, err := removal.Handle(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(owners.closed, worktree) || !slices.Contains(owners.forgotten, worktree) {
		t.Fatal("removed Worktree retained live resource/navigation ownership")
	}
	if err := snapshots.Flush(); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, "SELECT count(*) FROM chat_views WHERE worktree_id=?", worktree) != 0 {
		t.Fatal("queued snapshot resurrected deleted Worktree")
	}
}

// Runtime's real ledger must retain execution and file ownership until the
// confirmed exit/close path; a failed close must remain retryable.
func TestWorktreeResourcesRetainsLiveOwnership(t *testing.T) {
	t.Parallel()
	resources := NewWorktreeResources()
	release := resources.RegisterExecution("worktree", "pty", "terminal")
	resources.SetAgentActivity("worktree", "thread", "waiting-input")
	blockers, err := resources.Blockers(context.Background(), []string{"worktree"})
	if err != nil || !slices.Contains(blockers, "running-terminal") || !slices.Contains(blockers, "running-agent") {
		t.Fatalf("live owners omitted: %v %v", blockers, err)
	}
	release()
	release()
	resources.SetAgentActivity("worktree", "thread", "idle")
	blockers, err = resources.Blockers(context.Background(), []string{"worktree"})
	if err != nil || len(blockers) != 0 {
		t.Fatalf("confirmed termination remained blocked: %v %v", blockers, err)
	}
	fail := true
	closed := false
	resources.RegisterFile("worktree", "preview", func(context.Context) error {
		if fail {
			return errors.New("close failed")
		}
		closed = true
		return nil
	})
	if err := resources.CloseWorktreeFiles(context.Background(), []string{"worktree"}); err == nil {
		t.Fatal("failed close reported success")
	}
	fail = false
	if err := resources.CloseWorktreeFiles(context.Background(), []string{"worktree"}); err != nil || !closed {
		t.Fatal("failed file owner was lost before retry")
	}
	resources.ForgetNavigation([]string{"worktree"})
	if _, err := resources.RemoteBlockers(context.Background(), c.ProjectHostBinding{}); err == nil {
		t.Fatal("unattached SSH owner treated as safe to remove")
	}
}

// A failed SSH bind must not leave a binding or partial Worktree projection;
// remote IDs must never steal a locally owned Worktree.
func TestSQLiteRemoteBindingCommitsOwnershipAtomically(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	added, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Isolated host", Source: "manual", Host: "test.invalid", Username: "test", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	remoteProject := added.Project.Project
	remoteProject.ID = "remote-project"
	remoteProject.RootPath = "/remote"
	remoteProject.VCS = "git"
	now := "2026-11-08T00:00:00Z"
	binding := c.ProjectHostBinding{ID: "new-binding", ProjectID: added.Project.Project.ID, Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &target.ID}, RootPath: "/remote", VCS: "git", State: "ready", PathFlavor: "posix", RemoteProjectID: &remoteProject.ID, CreatedAt: now, UpdatedAt: now}
	remote := c.ProjectWithWorktrees{Project: remoteProject, Worktrees: []c.Worktree{{ID: "remote-main", ProjectID: remoteProject.ID, Path: "/remote", IsMainWorktree: true, Availability: "available"}, {ID: "broken", ProjectID: remoteProject.ID, Path: "/remote/other", Availability: "invalid"}}}
	if _, err := storage.BindRemoteProjectProjection(binding, remote); err == nil {
		t.Fatal("invalid projection bound")
	}
	if stored, err := storage.GetProjectHostBinding(binding.ID); err != nil || stored != nil {
		t.Fatal("failed projection retained binding", stored, err)
	}
	if worktree, err := storage.GetWorktree("remote-main"); err != nil || worktree != nil {
		t.Fatal("failed projection retained Worktree", worktree, err)
	}
	remote.Worktrees = remote.Worktrees[:1]
	remote.Worktrees[0].ID = added.Project.Worktrees[0].ID
	if _, err := storage.BindRemoteProjectProjection(binding, remote); err == nil {
		t.Fatal("remote binding stole local Worktree identity")
	}
	local, err := storage.GetWorktree(added.Project.Worktrees[0].ID)
	if err != nil || local == nil || local.Path != "" && local.Path != added.Project.Worktrees[0].Path {
		t.Fatal("local Worktree changed")
	}
	remote.Worktrees[0].ID = "remote-main"
	result, err := storage.BindRemoteProjectProjection(binding, remote)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Worktrees) != 2 {
		t.Fatal("binding replaced the local Worktree")
	}
	mirrored, err := storage.GetWorktree("remote-main")
	if err != nil || mirrored == nil || mirrored.ProjectID != binding.ProjectID || mirrored.BindingID == nil || *mirrored.BindingID != binding.ID {
		t.Fatal("remote Worktree lost desktop owner", mirrored, err)
	}

	if err := storage.DetachProjectHostProjection(*added.Project.Worktrees[0].BindingID); err == nil {
		t.Fatal("unbind admitted local binding")
	}
	if err := storage.DetachProjectHostProjection(binding.ID); err != nil {
		t.Fatal(err)
	}
	if worktree, err := storage.GetWorktree("remote-main"); err != nil || worktree != nil {
		t.Fatal("unbound remote Worktree retained", worktree, err)
	}
	local, err = storage.GetWorktree(added.Project.Worktrees[0].ID)
	if err != nil || local == nil {
		t.Fatal("unbind deleted the local Worktree", err)
	}
	if project, err := storage.GetProject(binding.ProjectID); err != nil || project == nil {
		t.Fatal("unbind deleted the logical Project", err)
	}
}

// Remote clone must use the selected parent without overwriting user files;
// later synchronization must preserve Project/Worktree identity and user labels.
func TestProjectCloneAndSyncPreserveCheckoutOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	if _, err := projectGit(context.Background(), 1024*1024, true, "init", "--bare", origin); err != nil {
		t.Skip("Git unavailable:", err)
	}
	parent := t.TempDir()
	adder := NewProjectAdder(storage, t.TempDir(), t.TempDir(), nil)
	progress := []string{}
	remote := (&url.URL{Scheme: "file", Path: origin}).String()
	input := c.ProjectCloneInput{OperationID: "3e51a1df-574a-4c5d-8b50-9890391e6221", RemoteURL: remote, ParentPath: parent}
	cloned, err := adder.Clone(context.Background(), input, func(phase string, _ int) { progress = append(progress, phase) })
	if err != nil {
		t.Fatal(err)
	}
	if len(progress) < 2 || progress[0] != "preparing" || progress[len(progress)-1] != "finalizing" {
		t.Fatal("clone completed without its progress lifecycle", progress)
	}
	if len(cloned.Worktrees) != 1 || cloned.Project.RootPath != canonicalProjectPath(filepath.Join(parent, "origin")) {
		t.Fatal("clone used the wrong checkout owner", cloned)
	}
	label := "user project label"
	if _, err := storage.UpdateProjectPresentation(c.ProjectUpdateInput{ProjectID: cloned.Project.ID, Name: label}); err != nil {
		t.Fatal(err)
	}
	synced, err := adder.Sync(context.Background(), cloned.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if synced.Project.ID != cloned.Project.ID || synced.Project.Name != label || synced.Worktrees[0].ID != cloned.Worktrees[0].ID {
		t.Fatal("sync replaced user identity or presentation")
	}
	marker := filepath.Join(parent, "origin", "must-keep.txt")
	if err := os.WriteFile(marker, []byte("user data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := adder.Clone(context.Background(), input, nil); err == nil {
		t.Fatal("clone admitted a non-empty destination")
	}
	if content, err := os.ReadFile(marker); err != nil || string(content) != "user data" {
		t.Fatal("failed clone removed user data")
	}
	original := cloned.Project.RootPath
	relocated := filepath.Join(parent, "temporarily-unmounted")
	if err := os.Rename(original, relocated); err != nil {
		t.Fatal(err)
	}
	missing, err := adder.RefreshLocal(t.Context(), cloned.Project.ID)
	if err != nil || len(missing.Worktrees) != 1 || missing.Worktrees[0].ID != cloned.Worktrees[0].ID || missing.Worktrees[0].Availability != "unavailable" {
		t.Fatal("missing checkout erased its persistent Worktree", missing, err)
	}
	if err := os.Rename(relocated, original); err != nil {
		t.Fatal(err)
	}
	restored, err := adder.RefreshLocal(t.Context(), cloned.Project.ID)
	if err != nil || len(restored.Worktrees) != 1 || restored.Worktrees[0].ID != cloned.Worktrees[0].ID || restored.Worktrees[0].Availability != "available" {
		t.Fatal("returning checkout did not restore its Worktree", restored, err)
	}

}

func TestRemoteWorktreeCreatesTheSelectedTrackingBranch(t *testing.T) {
	t.Parallel()
	ctx, root, git, _ := sourceTestRepo(t)
	git("branch", "feature/x")
	git("remote", "add", "team/upstream", root.Name())
	git("config", "--replace-all", "remote.team/upstream.fetch", "+refs/heads/*:refs/remotes/team/upstream/archive/*")
	git("fetch", "team/upstream")
	git("branch", "-D", "feature/x")
	storage, _ := sqliteFixture(t)
	adder := NewProjectAdder(storage, t.TempDir(), canonicalProjectPath(t.TempDir()), nil)
	added, err := adder.Add(ctx, c.ProjectAddInput{Path: root.Name(), Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	input := c.WorktreeReferenceInput{ProjectID: added.Project.Project.ID, RemoteRef: "refs/remotes/team/upstream/archive/feature/x"}
	options, err := adder.WorktreeCreateOptions(ctx, input, false)
	if err != nil || options.SuggestedBranch != "feature/x" {
		t.Fatalf("remote checkout suggested %q: %v", options.SuggestedBranch, err)
	}
	created, err := adder.CreateWorktree(ctx, c.WorktreeCreateInput{ProjectID: input.ProjectID, Name: "Checkout", BaseRef: input.RemoteRef, BranchName: options.SuggestedBranch})
	if err != nil {
		t.Fatal(err)
	}
	if branch := created.Worktree.Branch; branch == nil || *branch != "feature/x" {
		t.Fatal("created Worktree on the wrong local branch")
	}
	if upstream := strings.TrimSpace(git("-C", created.Worktree.Path, "rev-parse", "--symbolic-full-name", "@{upstream}")); upstream != input.RemoteRef {
		t.Fatalf("created Worktree tracking %q, want %q", upstream, input.RemoteRef)
	}
}

// SSH unbinding must inspect the actual host checkout and retain dirty drafts
// and active execution blockers even when filesystem-only blockers are ignored.
// A Worktree Hearth creates holds Chats, Terminals and drafts that only
// Hearth can retire, so Git elsewhere must not delete it, while Hearth's own
// removal still can.
func TestHearthWorktreeLockGuardsItsCheckout(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	git := func(args ...string) (string, error) {
		return projectGit(context.Background(), 1024*1024, true, args...)
	}
	must := func(args ...string) {
		t.Helper()
		if _, err := git(args...); err != nil {
			t.Fatal(err)
		}
	}
	must("init", "-b", "main", root)
	if err := os.WriteFile(filepath.Join(root, "marker"), []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	must("-C", root, "add", ".")
	must("-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")
	adder := NewProjectAdder(storage, t.TempDir(), canonicalProjectPath(t.TempDir()), nil)
	added, err := adder.Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := adder.CreateWorktree(t.Context(), c.WorktreeCreateInput{ProjectID: added.Project.Project.ID, Name: "Cedar", BaseRef: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	path := created.Worktree.Path
	if _, err := git("-C", root, "worktree", "remove", "--", path); err == nil {
		t.Fatal("Git deleted a checkout Hearth still owns")
	}
	if _, err := os.Stat(filepath.Join(path, "marker")); err != nil {
		t.Fatal("refused removal lost the checkout", err)
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	resources := NewWorktreeResources()
	inspection, err := adder.InspectWorktreeRemoval(t.Context(), created.Worktree.ID, sessions, resources)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(inspection.Blockers, "locked") {
		t.Fatal("Hearth's own lock blocked its removal", inspection.Blockers)
	}
	if _, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{WorktreeID: created.Worktree.ID, DeleteWorktree: true}, sessions, resources); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Hearth did not delete its own checkout", err)
	}
}

// Hiding a Worktree from the Sidebar keeps its checkout on disk. A Git
// refresh must not show it again, and adding the checkout again must bring
// back the same Worktree, so its Chat runs again instead of opening read-only.
func TestHiddenWorktreeKeepsItsChatsUntilReadded(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	must := func(args ...string) {
		t.Helper()
		if _, err := projectGit(context.Background(), 1024*1024, true, args...); err != nil {
			t.Fatal(err)
		}
	}
	must("init", "-b", "main", root)
	if err := os.WriteFile(filepath.Join(root, "marker"), []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	must("-C", root, "add", ".")
	must("-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")
	adder := NewProjectAdder(storage, t.TempDir(), canonicalProjectPath(t.TempDir()), nil)
	added, err := adder.Add(t.Context(), c.ProjectAddInput{Path: root, Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	project := added.Project.Project.ID
	created, err := adder.CreateWorktree(t.Context(), c.WorktreeCreateInput{ProjectID: project, Name: "Cedar", BaseRef: "refs/heads/main"})
	if err != nil {
		t.Fatal(err)
	}
	worktree, checkout := created.Worktree.ID, created.Worktree.Path
	seedSQLiteThread(t, storage, worktree, "hidden-chat", map[string]any{"messageCount": 1})
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	resources := NewWorktreeResources()
	if _, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{WorktreeID: worktree}, sessions, resources); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(checkout, "marker")); err != nil {
		t.Fatal("hiding the Worktree deleted its checkout", err)
	}
	synced, err := adder.Sync(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range synced.Worktrees {
		if w.Path == checkout && (w.ID != worktree || w.Availability != "removed") {
			t.Fatalf("a Git refresh showed the hidden checkout again: %#v", w)
		}
	}
	again, err := adder.Add(t.Context(), c.ProjectAddInput{Path: checkout, Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	restored := slices.IndexFunc(again.Project.Worktrees, func(w c.Worktree) bool { return w.Path == checkout && w.Availability == "available" })
	if again.Project.Project.ID != project || restored < 0 || again.Project.Worktrees[restored].ID != worktree {
		t.Fatalf("adding the checkout again did not bring back its Worktree: %#v", again.Project.Worktrees)
	}
	bus, _ := NewRuntimeEventBus("hidden-worktree")
	defer bus.Close()
	service := NewChatService(storage, sessions, bus, nil, resources)
	defer service.Close()
	view, err := sessions.GetWorktree(worktree)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := service.OpenTab(c.ChatTabOpenInput{WorktreeID: worktree, ThreadID: "hidden-chat", TabID: "hidden-tab", TargetGroupID: view.FocusedGroupID, OpenMode: "pinned"})
	if err != nil || opened.Snapshot.Execution != "" {
		t.Fatalf("the Chat stayed read-only after its Worktree came back: %v %v", opened, err)
	}
}

func TestWorktreeRemovalInspectionPreservesHostSafety(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := projectGit(context.Background(), 1024*1024, true, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main", root)
	if err := os.WriteFile(filepath.Join(root, "marker"), []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	git("-C", root, "add", ".")
	git("-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")
	adder := NewProjectAdder(storage, t.TempDir(), t.TempDir(), nil)
	added, err := adder.Add(context.Background(), c.ProjectAddInput{Path: root, Mode: "detect"})
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	git("-C", root, "worktree", "add", "-b", "feature", linked)
	synced, err := adder.Sync(context.Background(), added.Project.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, w := range synced.Worktrees {
		if !w.IsMainWorktree {
			id = w.ID
		}
	}
	if id == "" {
		t.Fatal("linked Worktree missing")
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	resources := NewWorktreeResources()
	inspect := func() *c.WorktreeRemoveInspection {
		t.Helper()
		value, err := adder.InspectWorktreeRemoval(context.Background(), id, sessions, resources)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if value := inspect(); value.MergeStatus != "merged" || len(value.Blockers) != 0 {
		t.Fatal("clean merged checkout misrepresented", value)
	}
	// Another tool may lock a checkout it is preparing. Removal must say so
	// before confirmation and refuse to delete it, rather than fail in Git.
	git("-C", root, "worktree", "lock", "--reason", "another tool", linked)
	if value := inspect(); !slices.Contains(value.Blockers, "locked") {
		t.Fatal("locked checkout not reported", value)
	}
	if _, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{WorktreeID: id, DeleteWorktree: true}, sessions, resources); err == nil {
		t.Fatal("removal deleted a locked checkout")
	}
	if _, err := os.Stat(filepath.Join(linked, "marker")); err != nil {
		t.Fatal("rejected removal did not preserve the locked checkout", err)
	}
	git("-C", root, "worktree", "unlock", linked)
	// An external branch switch after confirmation must not let a stale
	// Worktree snapshot remove either checkout or branch.
	expected := inspect().Branch
	git("-C", linked, "switch", "-c", "new-feature")
	if value := inspect(); value.Branch == nil || *value.Branch != "new-feature" {
		t.Fatal("inspection used the stored branch after a real switch", value)
	}
	if _, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{
		WorktreeID: id, DeleteWorktree: true, DeleteBranch: true, ExpectedBranch: expected,
	}, sessions, resources); err == nil {
		t.Fatal("removal accepted an obsolete branch confirmation")
	}
	if _, err := os.Stat(filepath.Join(linked, "marker")); err != nil {
		t.Fatal("rejected removal did not preserve the checkout", err)
	}
	if err := os.WriteFile(filepath.Join(linked, "untracked"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if value := inspect(); !slices.Contains(value.Blockers, "dirty-files") {
		t.Fatal("untracked files omitted", value)
	}
	git("-C", linked, "add", ".")
	git("-C", linked, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "unmerged")
	release := resources.RegisterExecution(id, "terminal", "terminal")
	defer release()
	if _, err := sessions.UpdateWorktree(sessionDraft(t, id, "unsaved")); err != nil {
		t.Fatal(err)
	}
	value := inspect()
	if value.MergeStatus != "unmerged" || !slices.Contains(value.Blockers, "running-terminal") || !slices.Contains(value.Blockers, "dirty-draft") {
		t.Fatal("unbind inspection lost host safety", value)
	}
	if data, err := os.ReadFile(filepath.Join(linked, "untracked")); err != nil || string(data) != "keep" {
		t.Fatal("inspection modified checkout", err)
	}
	release()
	clean, err := core.CreateBlankChatView(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.UpdateWorktree(clean); err != nil {
		t.Fatal(err)
	}
	current := inspect().Branch
	resourceClosed := false
	resources.RegisterFile(id, "watch", func(context.Context) error {
		resourceClosed = true
		return nil
	})
	git("-C", root, "worktree", "lock", linked)
	if _, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{
		WorktreeID: id, DeleteWorktree: true, DeleteBranch: true, ExpectedBranch: current,
	}, sessions, resources); err == nil || resourceClosed {
		t.Fatalf("rejected worktree removal released a live file resource: %v", err)
	}
	git("-C", root, "worktree", "unlock", linked)
	// Chats outlive their Worktree: removing the checkout keeps the transcript.
	seedSQLiteThread(t, storage, id, "removed-worktree-chat", nil)
	removed, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{
		WorktreeID: id, DeleteWorktree: true, DeleteBranch: true, ExpectedBranch: current,
	}, sessions, resources)
	if err != nil || removed.DeletedBranch == nil || *removed.DeletedBranch != "new-feature" {
		t.Fatal("the confirmed worktree and branch were not removed", removed, err)
	}
	if snapshot, err := storage.ReadChatSnapshot("removed-worktree-chat", 25, nil); err != nil || snapshot.Thread.WorktreeID != id {
		t.Fatal("removing a Worktree deleted its Chat", err)
	}
	if tombstone, err := storage.GetWorktree(id); err != nil || tombstone == nil || tombstone.Availability != "removed" {
		t.Fatal("removed Worktree lost the identity its Chats reference", tombstone, err)
	}
	// A new checkout at the removed path must not revive the old identity,
	// or the read-only Chats would become runnable on an unrelated branch.
	git("-C", root, "worktree", "add", "-b", "reused", linked)
	reused, err := adder.Sync(t.Context(), added.Project.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	live := ""
	for _, w := range reused.Worktrees {
		if w.Path == canonicalProjectPath(linked) && w.Availability != "removed" {
			live = w.ID
		}
	}
	if live == "" || live == id {
		t.Fatal("a new checkout revived the removed Worktree identity", live)
	}
	if tombstone, err := storage.GetWorktree(id); err != nil || tombstone.Availability != "removed" {
		t.Fatal("sync revived the removed Worktree", tombstone, err)
	}
	git("-C", root, "worktree", "remove", linked)
	if !resourceClosed {
		t.Fatal("successful removal retained a file resource")
	}
	if _, err := os.Stat(linked); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("removed worktree still exists", err)
	}
	git("-C", root, "show-ref", "--verify", "refs/heads/feature")
	shared := filepath.Join(t.TempDir(), "shared")
	other := filepath.Join(t.TempDir(), "other")
	git("-C", root, "worktree", "add", shared, "feature")
	git("-C", root, "worktree", "add", "--force", other, "feature")
	resynced, err := adder.Sync(t.Context(), added.Project.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sharedID string
	for _, w := range resynced.Worktrees {
		if w.Path == canonicalProjectPath(shared) {
			sharedID = w.ID
		}
	}
	if sharedID == "" {
		t.Fatal("shared branch fixture was not registered")
	}
	branch := "feature"
	preserved, err := adder.RemoveWorktree(t.Context(), c.WorktreeRemoveInput{
		WorktreeID: sharedID, DeleteWorktree: true, DeleteBranch: true, ExpectedBranch: &branch,
	}, sessions, resources)
	if err != nil || preserved.PreservedBranch == nil || preserved.PreservedBranch.BranchName != branch {
		t.Fatal("removal failed to report the branch still used by another worktree", preserved, err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("removal affected the other worktree", err)
	}
}

// Composer changes affect only the next Turn. They cannot replace an active
// Turn's execution choices, change its Provider/account owner or erase a draft.
func TestChatConfigurationPreservesTurnAndDraftOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "configuration-worktree")
	config := c.ProviderInstanceConfig{InstanceID: "codex", Kind: "codex", DisplayName: "Codex", Enabled: true, BinaryPath: "codex", LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{config}, "en")
	if err != nil {
		t.Fatal(err)
	}
	ready := codexProbeBase(config)
	ready.Status = "ready"
	ready.Installed = true
	ready.Auth.Status = "authenticated"
	ready.Models = []c.ProviderModel{
		{ID: "first", Name: "First", IsDefault: true, Availability: "available", ReasoningEfforts: []string{"low", "high"}, DefaultReasoningEffort: "low", ServiceTiers: []string{}},
		{ID: "next", Name: "Next", Availability: "available", ReasoningEfforts: []string{"low", "high"}, DefaultReasoningEffort: "low", ServiceTiers: []string{}},
		{ID: "plain", Name: "Plain", Availability: "available", ReasoningEfforts: []string{}, ServiceTiers: []string{}},
	}
	adapter := &ProviderProbeAdapter{InstanceID: config.InstanceID, Checking: func() c.ProviderSnapshot { return codexProbeBase(config) }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return ready, nil }}
	if err = registry.ReplaceAdapter(config, adapter, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ProbeTasks().Probe(context.Background(), adapter); err != nil {
		t.Fatal(err)
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("configuration-runtime")
	defer bus.Close()
	service := NewChatService(storage, sessions, bus, registry, NewWorktreeResources())
	defer service.Close()
	worktree, err := sessions.GetWorktree("configuration-worktree")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree.WorktreeID, TabID: "configuration-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	if _, err = storage.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: id, Draft: "next unsent text", ExpectedDraftRevision: 0}); err != nil {
		t.Fatal(err)
	}
	err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status = "running"
		thread.MessageCount = 1
		thread.ConfigurationLocked = true
		thread.ModelOptions = map[string]any{"reasoningEffort": "low"}
		turn := "active-turn"
		thread.ActiveTurnID = &turn
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mode, interaction := "codex-default", "plan"
	snapshot, err := service.UpdateConfiguration(c.ChatThreadConfigurationInput{ThreadID: id, ProviderInstanceID: "codex", ModelID: "next", ModelOptions: map[string]any{"reasoningEffort": "high"}, RuntimeMode: &mode, InteractionMode: &interaction})
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		ModelID string         `json:"modelId"`
		Options map[string]any `json:"modelOptions"`
	}
	if err = json.Unmarshal(snapshot.Thread.TurnConfiguration, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.ModelID != "first" || frozen.Options["reasoningEffort"] != "low" || *snapshot.Thread.ModelID != "next" || snapshot.Thread.ModelOptions["reasoningEffort"] != "high" || snapshot.Thread.Draft != "next unsent text" || snapshot.Thread.Status != "running" || snapshot.Thread.ActiveTurnID == nil || *snapshot.Thread.ActiveTurnID != "active-turn" {
		t.Fatal("next-Turn choice changed active execution or draft ownership", snapshot.Thread, frozen)
	}
	// Saving effort alone or rejecting a configuration must not claim a model switch.
	if _, err = service.UpdateConfiguration(c.ChatThreadConfigurationInput{ThreadID: id, ProviderInstanceID: "codex", ModelID: "next", ModelOptions: map[string]any{"reasoningEffort": "low"}}); err != nil {
		t.Fatal(err)
	}
	denied := c.ChatThreadConfigurationInput{ThreadID: id, ProviderInstanceID: "codex", ModelID: "plain", ProviderAccountID: json.RawMessage(`"different-account"`)}
	if _, err = service.UpdateConfiguration(denied); err == nil {
		t.Fatal("conversed Thread changed its account owner")
	}
	snapshot, err = service.UpdateConfiguration(c.ChatThreadConfigurationInput{ThreadID: id, ProviderInstanceID: "codex", ModelID: "plain", ModelOptions: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Activities) != 0 {
		t.Fatal("changing the next model added a notice to the running Turn")
	}
	if len(snapshot.Thread.ModelOptions) != 0 || snapshot.Thread.Draft != "next unsent text" {
		t.Fatal("optionless model retained earlier model choices or lost the draft")
	}
	catalog, err := service.ConfigurationCatalog()
	if err != nil || len(catalog) != 1 || catalog[0].Snapshot == nil {
		t.Fatal("admitted Composer catalog unavailable", catalog, err)
	}
	raw, _ := json.Marshal(catalog)
	if _, err = c.ParseChatConfigurationCatalog(raw); err != nil {
		t.Fatal(err)
	}
	catalog[0].Snapshot.InstanceID = "another-owner"
	raw, _ = json.Marshal(catalog)
	if _, err = c.ParseChatConfigurationCatalog(raw); err == nil {
		t.Fatal("catalog granted another instance's model ownership")
	}
	// Discovery can populate the picker even when native Chat cannot execute
	// through this adapter. Browsing its models must not grant execution.
	metadata := *adapter
	metadata.MetadataOnly = true
	if err = registry.ReplaceAdapter(config, &metadata, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ProbeTasks().Probe(context.Background(), &metadata); err != nil {
		t.Fatal(err)
	}
	catalog, err = service.ConfigurationCatalog()
	if err != nil || len(catalog) != 1 || catalog[0].Snapshot == nil || len(catalog[0].Snapshot.Models) != len(ready.Models) {
		t.Fatal("model discovery disappeared from the Composer", catalog, err)
	}
	view, err := registry.Capture()
	if err != nil {
		t.Fatal(err)
	}
	if view.OperationalSelection(c.ModelSelection{InstanceID: "codex", Model: "first"}) {
		t.Fatal("metadata-only probe granted Chat execution")
	}
	if err := storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.ActiveTurnID = "idle", nil
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: "active-turn", State: "done"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	input := c.ChatSendInput{ThreadID: id, CommandID: "send-next", MessageID: "next-message", Content: "Continue", CreatedAt: chatNow()}
	if err := json.Unmarshal([]byte(`{"text":"Continue"}`), &input.ComposerDraft); err != nil {
		t.Fatal(err)
	}
	result, err := service.StartTurn(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Snapshot.Activities) != 0 {
		t.Fatal("preparing a send claimed the provider accepted a model switch")
	}
	service.mu.Lock()
	execution := service.live[id]
	service.mu.Unlock()
	if execution != nil {
		select {
		case <-execution.done:
		case <-time.After(5 * time.Second):
			t.Fatal("metadata-only provider never rejected the submission")
		}
	}
	restored, err := service.RestoreSubmission(id, input.CommandID, result.Snapshot.Thread.DraftRevision, false)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Thread.Draft != "Continue" || restored.Thread.LastAcceptedModelID == nil || *restored.Thread.LastAcceptedModelID != "first" ||
		slices.ContainsFunc(restored.Activities, func(a c.ChatActivity) bool { return a.EventType == c.ChatModelChanged }) {
		t.Fatal("restoring a rejected send changed the model history for a retry")
	}
}

// Notification and history navigation must reuse the durable conversation and
// reject stale/cross-Worktree targets without fabricating a replacement Thread.
func TestChatOpenKeepsThreadAndWorktreeOwnership(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "owner", "other")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("open-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	worktree, err := sessions.GetWorktree("owner")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "owner", TabID: "original", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	input := c.ChatTabOpenInput{WorktreeID: "owner", ThreadID: id, TabID: "unused", TargetGroupID: worktree.FocusedGroupID, OpenMode: "preview"}
	existing, err := service.OpenTab(input)
	if err != nil || len(existing.ChatView.Tabs) != 1 || existing.ChatView.Tabs[0].TabIdentity().ID != "original" {
		t.Fatal("existing conversation was duplicated", err)
	}
	closed, err := core.RemoveViewTab(existing.ChatView, "original")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(closed); err != nil {
		t.Fatal(err)
	}
	input.TargetGroupID = closed.FocusedGroupID
	input.WorktreeID = "other"
	if _, err = service.OpenTab(input); err == nil {
		t.Fatal("cross-Worktree conversation was rebound")
	}
	input.WorktreeID = "owner"
	opened, err := service.OpenTab(input)
	if err != nil || opened.Snapshot.Thread.ID != id || len(opened.ChatView.Tabs) != 1 {
		t.Fatal("closed conversation was not reopened", err)
	}
	if count := sqliteCount(t, storage, "SELECT COUNT(*) FROM chat_threads"); count != 1 {
		t.Fatal("opening created a replacement conversation")
	}
	raw, err := json.Marshal(opened.Snapshot.Thread)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	fields["archivedAt"] = "2026-11-10T00:00:00Z"
	raw, _ = json.Marshal(fields)
	sqliteExec(t, storage, "UPDATE chat_threads SET snapshot_json=? WHERE thread_id=?", string(raw), id)
	if _, err = service.OpenTab(input); err == nil {
		t.Fatal("archived conversation was revived by an old notification")
	}
}

func TestEmptyChatMoveKeepsItsViewAndThreadOwner(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "source", "target")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}
	raw, _ := json.Marshal(binding)
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	remote, err := NewSSHTargetManager(storage).Add(c.SSHTargetFields{Label: "Host", Source: "manual", Host: "test.invalid", Username: "tester", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	binding.ID, binding.RootPath = "ssh-binding", "/remote"
	binding.Host = c.ExecutionHost{Kind: "ssh", ConnectionProfileID: &remote.ID}
	if _, err := storage.SaveProjectHostBinding(binding); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO worktrees(id,project_id,binding_id,path,is_main_worktree,availability) VALUES ('ssh','project','ssh-binding','/remote',1,'available')`)
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("move-preview")
	chats := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	create := func(worktree, tab string) *c.ChatTabCreateResult {
		t.Helper()
		current, err := sessions.GetWorktree(worktree)
		if err != nil {
			t.Fatal(err)
		}
		result, err := chats.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree, TabID: tab, TargetGroupID: current.FocusedGroupID, OpenMode: "preview"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	source, target := create("source", "source-preview"), create("target", "target-preview")
	thread := source.Snapshot.Thread.ID
	move := c.ChatEmptyTabMoveInput{
		ThreadID: thread, TabID: "source-preview", TargetWorktreeID: "target", TargetGroupID: target.ChatView.FocusedGroupID,
	}
	draft := c.ChatDraftUpdateInput{
		ThreadID: thread, Draft: "保留草稿 😀", ExpectedDraftRevision: source.Snapshot.Thread.DraftRevision,
		Document: json.RawMessage(`{"version":1,"images":[],"contexts":[{"id":"context","kind":"file","label":"README.md","text":"README.md"}]}`),
	}
	saved, err := storage.UpdateChatDraft(draft)
	if err != nil {
		t.Fatal(err)
	}
	var blocked *c.RuntimeError
	if result, err := chats.MoveEmptyTab(move); result != nil || !errors.As(err, &blocked) || blocked.Code != "CHAT_MOVE_CONTEXT_BOUND" {
		t.Fatalf("Worktree context could move with the source: result=%+v error=%v", result, err)
	}
	draft.Document = json.RawMessage(`{"pastedTexts":[{"id":"paste","text":"move this draft"}]}`)
	paste := &c.PastedTextTab{ViewTabBase: c.ViewTabBase{ID: "paste-editor", Kind: "pasted-text", Title: "Paste", Status: "ready", CreatedAt: chatNow()}, WorktreeID: "source", ThreadID: thread, PasteID: "paste"}
	withEditor, err := core.InsertViewTab(source.ChatView, paste, source.ChatView.FocusedGroupID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(withEditor); err != nil {
		t.Fatal(err)
	}
	draft.ExpectedDraftRevision = saved.DraftRevision
	if _, err := storage.UpdateChatDraft(draft); err != nil {
		t.Fatal(err)
	}
	sshSession, err := sessions.GetWorktree("ssh")
	if err != nil {
		t.Fatal(err)
	}
	unsupported := move
	unsupported.TargetWorktreeID, unsupported.TargetGroupID = sshSession.WorktreeID, sshSession.FocusedGroupID
	if result, err := chats.MoveEmptyTab(unsupported); result != nil || !errors.As(err, &blocked) || blocked.Code != "WORKTREE_NOT_AVAILABLE" {
		t.Fatalf("move could strand the draft on the unsupported SSH host: result=%+v error=%v", result, err)
	}
	// A dirty file another view of the target shows must survive the move.
	file := &c.FileTab{
		ViewTabBase: c.ViewTabBase{ID: "target-file", Kind: "file", Title: "notes.txt", Status: "ready", CreatedAt: chatNow()},
		WorktreeID:  "target", RelativePath: "notes.txt", ViewMode: "source",
	}
	withFile, err := core.InsertViewTab(target.ChatView, file, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.UpdateWorktree(withFile); err != nil {
		t.Fatal(err)
	}
	unsaved := "unsaved notes"
	if _, err := sessions.UpdateFileDraft(&c.FileDraftUpdateInput{
		WorktreeID: "target", TabID: file.ID, OwnerID: "editor", Revision: 1,
		DirtyDraftContent: &unsaved, DiskBaseline: &c.FileDiskBaseline{Kind: "missing"},
	}); err != nil {
		t.Fatal(err)
	}
	result, err := chats.MoveEmptyTab(move)
	if err != nil {
		t.Fatal(err)
	}
	moved := result.TargetView
	if moved.WorktreeID != "target" || len(moved.Tabs) != 1 || moved.Tabs[0].TabIdentity().ID != "source-preview" ||
		slices.ContainsFunc(result.SourceView.Tabs, func(tab c.ViewTab) bool { return tab.TabIdentity().ID == "paste-editor" }) ||
		result.Snapshot.Thread.ID != thread || result.Snapshot.Thread.WorktreeID != "target" || result.Snapshot.Thread.Draft != draft.Draft || !bytes.Equal(result.Snapshot.Thread.DraftDocument, draft.Document) {
		t.Fatal("move lost the Chat's view or stable Thread ownership", result)
	}
	all, err := sessions.GetWorktree("target")
	if err != nil {
		t.Fatal(err)
	}
	for _, tab := range all.Tabs {
		if saved, ok := tab.(*c.FileTab); ok && saved.ID == file.ID && saved.DirtyDraftContent != nil && *saved.DirtyDraftContent == unsaved {
			return
		}
	}
	t.Fatal("move lost another view's unsaved file")
}

// Transcript pagination cannot hide actionable Provider requests: responding to
// the wrong page or losing a live approval would break execution ownership.
func TestChatPendingInteractionsRemainAvailableOutsideTranscriptPage(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "pending-page")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("pending-runtime")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	worktree, err := sessions.GetWorktree("pending-page")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: worktree.WorktreeID, TabID: "pending-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	activity := c.ChatActivity{ID: "live-question", ThreadID: id, Kind: "user-input", Status: "pending", Ordinal: 10, Payload: map[string]any{"questions": []any{map[string]any{"id": "question", "question": "Choose the deployment target", "isSecret": true}}}, CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, _ := json.Marshal(activity)
	sqliteExec(t, storage, `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?)`, activity.ID, id, string(raw), activity.CreatedAt, activity.UpdatedAt)
	before := int64(1)
	page, err := storage.ReadChatSnapshot(id, 1, &before)
	if err != nil || len(page.Activities) != 0 || len(page.PendingInteractions) != 1 {
		t.Fatal("transcript pagination hid the live request", err)
	}
	var presentation struct {
		Questions []struct {
			ID, Title string
			Secret    bool
		}
	}
	if err = json.Unmarshal(page.PendingInteractions[0].Interaction, &presentation); err != nil || len(presentation.Questions) != 1 || presentation.Questions[0].ID != "question" || presentation.Questions[0].Title != "Choose the deployment target" || !presentation.Questions[0].Secret {
		t.Fatal("request presentation lost its identity or secret boundary", err)
	}
	activity.Status = "resolved"
	raw, _ = json.Marshal(activity)
	sqliteExec(t, storage, `UPDATE chat_activities SET snapshot_json=? WHERE activity_id=?`, string(raw), activity.ID)
	page, err = storage.ReadChatSnapshot(id, 1, &before)
	if err != nil || len(page.PendingInteractions) != 0 {
		t.Fatal("answered request remained actionable", err)
	}
	// Activities from one turn can share both the ordinal and timestamp.
	// The continuation must retain all of them without rereading the last row.
	for _, activityID := range []string{"first", "second", "third"} {
		item := activity
		item.ID = activityID
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		sqliteExec(t, storage, `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?)`, item.ID, id, string(raw), item.CreatedAt, item.UpdatedAt)
	}
	var seen []string
	var cursor *chatActivityCursor
	for range 2 {
		page := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: id}, Page: &c.ChatPage{}}
		if err := storage.readChatPageRows(page, 0, 11, cursor, 2, false); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Activities {
			seen = append(seen, item.ID)
		}
		if page.Page.BeforeActivityCursor == nil {
			break
		}
		cursor, err = parseChatActivityCursor(*page.Page.BeforeActivityCursor)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []string{"second", "third", "first", "live-question"}) {
		t.Fatalf("activity continuation skipped or repeated history: %v", seen)
	}
}

// A persisted running flag must never masquerade as a resident execution for
// power/notification owners. Pending attention supersedes work; a restart must
// not replay historical completion as a newly finished Agent.
func TestChatNavigationUsesResidentOwnershipAndPendingAttention(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "navigation")
	workHome := "~/.codex-work"
	config := c.ProviderInstanceConfig{InstanceID: "custom-codex", Kind: "codex", DisplayName: "Work Codex", Enabled: true, BinaryPath: "codex", HomePath: &workHome, LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	registry, err := NewProviderRegistryState(storage, []c.ProviderInstanceConfig{config}, "en")
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("navigation-runtime")
	service := NewChatService(storage, sessions, bus, registry, NewWorktreeResources())
	worktree, _ := sessions.GetWorktree("navigation")
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "navigation", TabID: "navigation-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	// A sent Chat; an unsent one stays out of navigation until its first message.
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.ProviderInstanceID = &config.InstanceID
		thread.MessageCount = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	navigation, err := NewChatNavigation(service)
	if err != nil {
		t.Fatal(err)
	}
	defer navigation.Close()
	readSnapshot := func() c.ChatNavigationSnapshot {
		t.Helper()
		snapshot, err := navigation.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	items := readSnapshot().Items
	if len(items) != 1 || items[0].ProviderKind == nil || *items[0].ProviderKind != config.Kind {
		t.Fatalf("startup navigation lost the Chat's configured Provider before probing: %+v", items)
	}
	logical := "owned-turn"
	if err = storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		thread.Status = "running"
		thread.ActiveTurnID = &logical
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: logical, State: "running", RequestedAt: chatNow()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.publish(id); err != nil {
		t.Fatal(err)
	}
	item := readSnapshot().Items[0]
	if *item.ExecutionLive {
		t.Fatal("persisted running flag falsely asserted resident ownership")
	}
	service.navigationLive.Store(id, true)
	if _, err = service.publish(id); err != nil {
		t.Fatal(err)
	}
	item = readSnapshot().Items[0]
	if !*item.ExecutionLive || item.Activity != "connecting" {
		t.Fatal("resident startup was not projected")
	}
	now := chatNow()
	if err = storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		thread.LatestTurn.StartedAt = &now
		write.Activities = append(write.Activities, c.ChatActivity{ID: "approval", ThreadID: id, TurnID: logical, Ordinal: thread.NextOrdinal, Kind: "approval", Status: "pending", Title: "approve", Payload: map[string]any{}, CreatedAt: now, UpdatedAt: now})
		thread.NextOrdinal++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.publish(id); err != nil {
		t.Fatal(err)
	}
	if item = readSnapshot().Items[0]; item.Activity != "waiting-permission" {
		t.Fatal("approval wait was misrepresented as work")
	}
	// A released provider cannot continue claiming device power ownership even
	// while the old transcript still carries a running turn and pending request.
	service.navigationLive.Delete(id)
	if _, err = service.publish(id); err != nil {
		t.Fatal(err)
	}
	if *readSnapshot().Items[0].ExecutionLive {
		t.Fatal("released execution retained navigation ownership")
	}
	snapshot := readSnapshot()
	snapshot.Items[0].Title = "caller mutation"
	if readSnapshot().Items[0].Title == "caller mutation" {
		t.Fatal("consumer mutated the host's authoritative navigation cache")
	}
}

// Creating a Project must not touch user files before Git identity is available,
// overwrite a nonempty target, or register a repository without its initial commit.
func TestProjectCreationProtectsFilesAndCommitsBeforeRegistration(t *testing.T) {
	storage, _ := sqliteFixture(t)
	adder := NewProjectAdder(storage, t.TempDir(), t.TempDir(), nil)
	parent := filepath.Join(t.TempDir(), "projects")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "missing-config"))
	t.Setenv("GIT_AUTHOR_NAME", "")
	t.Setenv("GIT_AUTHOR_EMAIL", "")
	t.Setenv("GIT_COMMITTER_NAME", "")
	t.Setenv("GIT_COMMITTER_EMAIL", "")
	input := c.ProjectCreateInput{Name: "new-project", ParentPath: parent}
	if _, err := adder.Create(context.Background(), input); err == nil || !strings.Contains(err.Error(), "PROJECT_CREATE_GIT_IDENTITY_REQUIRED") {
		t.Fatal("missing identity did not fail before mutation", err)
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatal("identity preflight created the parent", err)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.test")
	if _, err := adder.Create(context.Background(), input); err == nil {
		t.Fatal("missing committer accepted")
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatal("committer preflight created the parent", err)
	}
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.test")
	created, err := adder.Create(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Worktrees) != 1 || !created.Worktrees[0].IsMainWorktree {
		t.Fatal("missing main Worktree", created)
	}
	output, err := projectGit(context.Background(), 1024*1024, true, "-C", created.Project.RootPath, "rev-list", "--count", "HEAD")
	if err != nil || strings.TrimSpace(output) != "1" {
		t.Fatal("registered before initial commit", output, err)
	}
	marker := filepath.Join(created.Project.RootPath, "keep.txt")
	if err = os.WriteFile(marker, []byte("user-owned"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = adder.Create(context.Background(), input); err == nil {
		t.Fatal("nonempty target accepted")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "user-owned" {
		t.Fatal("failed creation changed user files", err)
	}
	projects, err := storage.ListProjects()
	if err != nil || len(projects) != 1 || projects[0].Project.ID != created.Project.ID {
		t.Fatal("failed create registered another Project", err)
	}
}

// Cancelling a Project clone must stop its HTTP transport, not merely return
// while an orphan Git child retains the connection or later registers a Project.
func TestProjectCloneCancellationReleasesTransportAndRegistration(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Unix process group ownership")
	}
	storage, _ := sqliteFixture(t)
	adder := NewProjectAdder(storage, t.TempDir(), t.TempDir(), nil)
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "missing"))
	entered, closed := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(closed)
	}))
	defer server.Close()
	defer server.CloseClientConnections()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := adder.Clone(ctx, c.ProjectCloneInput{OperationID: "3e51a1df-574a-4c5d-8b50-9890391e6221", RemoteURL: server.URL + "/slow.git", ParentPath: t.TempDir()}, nil)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Git transport did not connect")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled clone reported completion")
		}
	case <-time.After(6 * time.Second):
		t.Fatal("clone did not stop")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Git HTTP transport outlived clone")
	}
	projects, err := storage.ListProjects()
	if err != nil || len(projects) != 0 {
		t.Fatal("cancelled clone registered Project", err)
	}
}

// File Explorer may never escape its Worktree, overwrite duplicate entries, or
// lose nested link identity while copying a directory.
func TestExplorerFileOperationsPreserveWorktreeOwnershipAndExistingData(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	ctx := context.Background()
	added, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(ctx, c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	id := added.Project.Worktrees[0].ID
	files := NewFileService(storage, NewWorktreeResources())
	if _, err = files.Create(id, "", "folder", "directory"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "folder", "original.txt"), []byte("preserve"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = files.Create(id, "folder", "original.txt", "file"); !os.IsExist(err) {
		t.Fatal("duplicate creation did not refuse overwrite", err)
	}
	if _, err = files.Create(id, "folder", "occupied.txt", "file"); err != nil {
		t.Fatal(err)
	}
	if _, err = files.Rename(ctx, id, "folder/original.txt", "occupied.txt"); err == nil {
		t.Fatal("rename overwrote another file")
	}
	raw, _ := os.ReadFile(filepath.Join(root, "folder", "original.txt"))
	if string(raw) != "preserve" {
		t.Fatal("failed rename damaged original")
	}
	// Launchers and executable files may be revealed but never launched by a Chat system-open action.
	for _, scenario := range []struct {
		name string
		mode os.FileMode
		kind string
	}{
		{"notes.txt", 0644, "file"}, {"install.command", 0644, "reveal"}, {"screensaver.SCR", 0644, "reveal"},
	} {
		if err := os.WriteFile(filepath.Join(root, scenario.name), nil, scenario.mode); err != nil {
			t.Fatal(err)
		}
		target, err := files.Target(id, scenario.name, "system")
		if err != nil || target.Kind != scenario.kind {
			t.Fatalf("system open %s: %+v, %v", scenario.name, target, err)
		}
	}
	if runtime.GOOS != "windows" {
		fifo := filepath.Join(root, "events")
		if err := exec.Command("mkfifo", fifo).Run(); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("events", filepath.Join(root, "linked-events")); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"events", "linked-events"} {
			if _, err := files.Target(id, p, "system"); err == nil {
				t.Fatalf("system open accepted FIFO %s", p)
			}
		}
		if err := os.WriteFile(filepath.Join(root, "script"), nil, 0755); err != nil {
			t.Fatal(err)
		}
		target, err := files.Target(id, "script", "system")
		if err != nil || target.Kind != "reveal" {
			t.Fatalf("system open executable: %+v, %v", target, err)
		}
	}
	if err := os.Symlink("folder", filepath.Join(root, "linked-folder")); err == nil {
		target, err := files.Target(id, "linked-folder", "open")
		if err != nil || target.Kind != "directory" || target.RelativePath != "folder" {
			t.Fatalf("directory link navigates to wrong row: %+v, %v", target, err)
		}
	}
	outside := t.TempDir()
	if err = os.WriteFile(filepath.Join(outside, "secret"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root, "escape")); err == nil {
		if _, err = files.List(ctx, id, "escape"); err == nil {
			t.Fatal("symlink directory escaped root")
		}
		result, searchErr := files.Search(ctx, id, "secret", 40)
		if searchErr != nil || len(result.Matches) != 0 {
			t.Fatalf("quick open discovered a path outside its Worktree: %+v, %v", result, searchErr)
		}
		if _, err = files.Read(id, "escape/secret"); err == nil {
			t.Fatal("symlink read escaped root")
		}
		if _, err = files.Create(id, "escape", "injected", "file"); err == nil {
			t.Fatal("symlink write escaped root")
		}
		if _, err = files.Target(id, "escape", "system"); err == nil {
			t.Fatal("system open escaped worktree")
		}
		if _, err = files.Target(id, "escape", "open"); err == nil {
			t.Fatal("native target escaped root")
		}
		if _, err = files.Target(id, "escape", "reveal"); err != nil {
			t.Fatal("revealing the lexical symlink should remain available", err)
		}
	}
	if _, err = files.List(ctx, id, "../"); err == nil {
		t.Fatal("parent traversal accepted")
	}
	if err = os.Symlink("original.txt", filepath.Join(root, "folder", "link")); err == nil {
		result, err := files.Copy(ctx, id, "folder", "")
		if err != nil {
			t.Fatal(err)
		}
		target, err := os.Readlink(filepath.Join(root, result.RelativePath, "link"))
		if err != nil || target != "original.txt" {
			t.Fatal("copy did not preserve nested link", target, err)
		}
	}
	read, err := files.Read(id, "folder/original.txt")
	if err != nil {
		t.Fatal(err)
	}
	baseline := &c.FileDiskBaseline{Kind: "existing", Mtime: &read.Mtime, Size: &read.Size, ETag: read.ETag}
	if err = os.WriteFile(filepath.Join(root, "folder", "original.txt"), []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := files.WriteConditional(ctx, id, "folder/original.txt", "unsaved", baseline)
	if err != nil || result.(map[string]any)["status"] != "conflict" {
		t.Fatal("stale draft overwrote external edit", result, err)
	}
	raw, _ = os.ReadFile(filepath.Join(root, "folder", "original.txt"))
	if string(raw) != "external" {
		t.Fatal("external content lost")
	}
	missing := &c.FileDiskBaseline{Kind: "missing"}
	result, err = files.WriteConditional(ctx, id, "recovered.txt", "recovered draft", missing)
	if err != nil || result.(map[string]any)["status"] != "saved" {
		t.Fatal("missing draft could not be recovered", result, err)
	}
	result, err = files.WriteConditional(ctx, id, "recovered.txt", "overwrite", missing)
	if err != nil || result.(map[string]any)["status"] != "conflict" {
		t.Fatal("recovery overwrote a newly created file", result, err)
	}
	if err = os.Symlink("recovered.txt", filepath.Join(root, "recovery-link")); err == nil {
		read, err := files.Read(id, "recovery-link")
		if err != nil {
			t.Fatal(err)
		}
		result, err = files.WriteConditional(ctx, id, "recovery-link", "replaced link", &c.FileDiskBaseline{Kind: "existing", Mtime: &read.Mtime, Size: &read.Size, ETag: read.ETag})
		if err != nil || result.(map[string]any)["status"] != "conflict" {
			t.Fatal("symbolic link was replaced by conditional save", result, err)
		}
		if _, err = os.Readlink(filepath.Join(root, "recovery-link")); err != nil {
			t.Fatal("link identity was lost", err)
		}
	}

	preview, err := files.OpenPreview(id, "recovered.txt", "window-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.ReadPreview(ctx, "window-b", preview.ResourceID, preview.Version, 0, 4); err == nil {
		t.Fatal("preview leaked to another owner")
	}
	chunk, err := files.ReadPreview(ctx, "window-a", preview.ResourceID, preview.Version, 0, 4)
	if err != nil || string(chunk) != "reco" {
		t.Fatal("authorized preview failed", string(chunk), err)
	}
	if err = os.Rename(filepath.Join(root, "recovered.txt"), filepath.Join(root, "recovered-original.txt")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "recovered.txt"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = files.ReadPreview(ctx, "window-a", preview.ResourceID, preview.Version, 0, 4); err == nil {
		t.Fatal("download stitched ranges from a replaced file")
	}
	files.Close()

}

func TestSidebarChatArchiveKeepsDraftAndRemovalDoesNotLeaveTabs(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "owner", "other")
	binding := c.ProjectHostBinding{ID: "binding", ProjectID: "project", Host: c.ExecutionHost{Kind: "local"}, RootPath: "/project", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `UPDATE project_host_bindings SET snapshot_json=? WHERE id='binding'`, string(raw))
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("sidebar-chat")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	navigation, err := NewChatNavigation(service)
	if err != nil {
		t.Fatal(err)
	}
	defer navigation.Close()
	worktree, err := sessions.GetWorktree("owner")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "owner", TabID: "archive-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Snapshot.Thread.ID
	if err := storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.MessageCount = 1
		thread.Draft = "draft to recover after restoring"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	page, err := navigation.History(ctx, c.ChatListRead{WorktreeID: "owner"})
	if err != nil || len(page.Items) != 1 || page.Items[0].ThreadID != id {
		t.Fatalf("owner cannot find the Chat: %+v, %v", page.Items, err)
	}
	archived, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "archive"})
	if err != nil || archived.Thread.ArchivedAt == nil || archived.ChatView == nil || len(archived.ChatView.Tabs) != 0 || archived.ChatView.ViewID != "owner" {
		t.Fatalf("archive must close the Chat's view and keep the conversation: %+v, %v", archived, err)
	}
	if view, err := storage.GetChatView(id); err != nil || view != nil {
		t.Fatal("the archived Chat's view outlived it", view, err)
	}
	if !slices.Equal(archived.ClosedThreadIDs, []string{id}) {
		t.Fatalf("archive must identify which Desktop transcript can be released: %v", archived.ClosedThreadIDs)
	}
	archiveList, err := service.Archived(ctx)
	if err != nil || len(archiveList.Items) != 1 || archiveList.Items[0].Thread.ID != id {
		t.Fatalf("archive must be recoverable: %+v, %v", archiveList.Items, err)
	}
	page, err = navigation.History(ctx, c.ChatListRead{WorktreeID: "owner"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("archived Chat remains in recent history: %+v, %v", page.Items, err)
	}
	restored, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "restore"})
	if err != nil || restored.Thread.ArchivedAt != nil || restored.Thread.Draft != "draft to recover after restoring" {
		t.Fatalf("restore lost the unsent draft: %+v, %v", restored, err)
	}
	if restored.ChatView != nil {
		t.Fatal("restoring an archive must not open or select its Worktree")
	}
	stamp := chatNow()
	seedSQLiteThread(t, storage, "owner", "archived-delete", map[string]any{"archivedAt": stamp})
	seedSQLiteThread(t, storage, "other", "archive-pending", map[string]any{
		"archivedAt": stamp, "archiveOperation": map[string]bool{"archived": true},
	})
	seedSQLiteThread(t, storage, "other", "archive-version-root", map[string]any{
		"archivedAt": stamp, "branch": map[string]any{"active": false, "rootThreadId": "archive-version-root"},
	})
	seedSQLiteThread(t, storage, "other", "archive-active-version", map[string]any{
		"archivedAt": stamp, "branch": map[string]any{"active": true, "rootThreadId": "archive-version-root"},
	})
	versions, err := service.Archived(ctx)
	if err != nil || slices.ContainsFunc(versions.Items, func(row c.ArchivedChat) bool { return row.Thread.ID == "archive-version-root" }) {
		t.Fatalf("inactive versions must not appear as separate archive entries: %+v, %v", versions, err)
	}
	if _, err := service.Manage(ctx, c.ChatManageInput{Action: "restore", ThreadID: "archive-active-version"}); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id IN ('archive-active-version','archive-version-root') AND json_extract(snapshot_json,'$.archivedAt') IS NULL`) != 2 {
		t.Fatal("restore left a previous version archived")
	}
	deleted := service.DeleteArchived(ctx, c.ArchivedChatDeleteInput{ThreadIDs: []string{id, "archived-delete", "archived-delete", "archive-pending"}})
	if !slices.Equal(deleted.Deleted, []string{"archived-delete"}) || len(deleted.Failures) != 2 ||
		deleted.Failures[0].ThreadID != id || deleted.Failures[1].ThreadID != "archive-pending" {
		t.Fatalf("bulk deletion must independently protect restored and unsettled Chats: %+v", deleted)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id IN (?,?)`, id, "archive-pending") != 2 ||
		sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id=?`, "archived-delete") != 0 {
		t.Fatal("archive deletion affected a protected Chat or left the deleted Chat behind")
	}
	if _, err = service.OpenTab(c.ChatTabOpenInput{WorktreeID: "owner", ThreadID: id, TabID: "reopened", TargetGroupID: worktree.FocusedGroupID, OpenMode: "pinned"}); err != nil {
		t.Fatal(err)
	}
	// A sidebar action must leave a running conversation and its active tab intact.
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status = "running"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"archive", "remove"} {
		if _, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: action}); err == nil {
			t.Fatalf("%s succeeded while the conversation was running", action)
		}
	}
	running, err := storage.ReadChatSnapshot(id, 1, nil)
	if err != nil || running.Thread.Status != "running" || running.Thread.ArchivedAt != nil {
		t.Fatalf("sidebar action changed the running conversation: %+v, %v", running, err)
	}
	if err = storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status = "idle"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `CREATE TRIGGER block_chat_removal BEFORE DELETE ON chat_threads BEGIN SELECT RAISE(ABORT,'injected failure'); END`)
	if _, err = service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "remove"}); err == nil {
		t.Fatal("failed deletion reported success")
	}
	failed, err := sessions.GetWorktree("owner")
	if err != nil || len(failed.Tabs) != 1 || failed.Tabs[0].TabIdentity().ID != "reopened" {
		t.Fatalf("failed deletion detached the tab: %+v, %v", failed, err)
	}
	sqliteExec(t, storage, `DROP TRIGGER block_chat_removal`)
	removed, err := service.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "remove"})
	if err != nil || removed.ChatView == nil || len(removed.ChatView.Tabs) != 0 {
		t.Fatalf("deletion left a dangling tab: %+v, %v", removed, err)
	}
	snapshot, err := navigation.Snapshot()
	if err != nil || len(snapshot.Items) != 0 {
		t.Fatalf("deleted Chat remained in active navigation: %+v, %v", snapshot.Items, err)
	}
	if _, err = storage.ReadChatSnapshot(id, 1, nil); err == nil {
		t.Fatal("removed Chat is still durable")
	}
}

// A side chat belongs to its parent: it keeps a cursor of its own, never
// becomes a top-level Chat, survives empty-Chat pruning, can be closed and
// reopened, and goes away with its parent instead of being orphaned.
func TestSideChatsStayWithTheirParent(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "owner")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("side-chat")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	worktree, err := sessions.GetWorktree("owner")
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "owner", TabID: "parent-tab", TargetGroupID: worktree.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	parentID := created.Snapshot.Thread.ID
	provider := "pi-instance"
	if err := storage.mutateChat(parentID, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.MessageCount, thread.ProviderInstanceID = 1, &provider
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	native := chatNativeSession{ThreadID: parentID, NativeSessionID: "ses_parent", ProviderInstanceID: provider, Provider: "pi", Status: "ready", CWD: "/project"}
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"pi", "ses_parent"}
	raw, _ := json.Marshal(native)
	sqliteExec(t, storage, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, parentID, string(raw), chatNow())
	parent, err := storage.ReadChatSnapshot(parentID, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"side-1", "side-2"} {
		if _, err := service.commitSideChat(parent.Thread, native, id, "ses_"+id, "ses_"+id, c.ChatSideModeFull); err != nil {
			t.Fatal(err)
		}
		side, err := storage.readChatNativeSession(id)
		if err != nil || side == nil || side.ResumeCursor.ThreadID != "ses_"+id {
			t.Fatalf("side chat %d does not continue on its own fork: %+v, %v", i+1, side, err)
		}
	}
	if owner, err := storage.readChatNativeSession(parentID); err != nil || owner.ResumeCursor.ThreadID != "ses_parent" {
		t.Fatalf("opening a side chat moved the parent's cursor: %+v, %v", owner, err)
	}
	listed, err := storage.ReadChatSnapshot(parentID, 1, nil)
	if err != nil || len(listed.SideChats) != 2 || listed.SideChats[0].ThreadID != "side-1" || listed.SideChats[0].SideIndex != 1 || listed.SideChats[1].SideIndex != 2 {
		t.Fatalf("the parent does not list its side chats in order: %+v, %v", listed.SideChats, err)
	}
	if err := storage.pruneClosedEmptyChatThreads("owner"); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id IN ('side-1','side-2')`) != 2 {
		t.Fatal("an unsent side chat was pruned as an abandoned Chat")
	}
	if err := storage.mutateChat("side-1", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.MessageCount = "running", 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, active, err := service.projectAgentSummary("side-1"); err != nil || active {
		t.Fatalf("a working side chat appeared as a top-level Chat: active=%v, %v", active, err)
	}
	ctx := context.Background()
	if _, err := service.Manage(ctx, c.ChatManageInput{ThreadID: parentID, Action: "remove"}); err == nil {
		t.Fatal("the parent was removed while its side chat was running")
	}
	if err := storage.mutateChat("side-1", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status = "idle"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Archiving from another view must keep the parent's shared Tab and
	// prevent a later return from reopening the archived conversation.
	parentView, err := sessions.GetWorktree("owner")
	if err != nil {
		t.Fatal(err)
	}
	tab := &c.SideChatTab{ViewTabBase: c.ViewTabBase{ID: "side-tab", Kind: "side-chat", Title: "Side chats", Status: "ready", CreatedAt: chatNow()}, WorktreeID: "owner", ParentThreadID: parentID, ThreadID: "side-1"}
	parentView, err = core.InsertViewSidebarTab(parentView, tab)
	if err != nil {
		t.Fatal(err)
	}
	file := &c.FileTab{ViewTabBase: c.ViewTabBase{ID: core.FileTabID("owner", "notes.md"), Kind: "file", Title: "notes.md", Status: "ready", CreatedAt: chatNow()}, WorktreeID: "owner", RelativePath: "notes.md", ViewMode: "preview"}
	parentView, err = core.InsertViewTab(parentView, file, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(parentView); err != nil {
		t.Fatal(err)
	}
	other, err := sessions.ActivateView("owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	source := *file
	source.ViewMode = "source"
	other, err = core.InsertViewTab(other, &source, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sessions.UpdateWorktree(other); err != nil {
		t.Fatal(err)
	}
	archived, err := service.Manage(ctx, c.ChatManageInput{ThreadID: "side-1", Action: "archive"})
	if err != nil || !slices.Equal(archived.ClosedThreadIDs, []string{"side-1"}) {
		t.Fatalf("archiving a side Chat must release only its own Desktop transcript: %+v, %v", archived, err)
	}
	parentView, err = sessions.ActivateView("owner", parentView.ViewID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(parentView.SharedTabIDs, file.ID) || !slices.ContainsFunc(parentView.Tabs, func(tab c.ViewTab) bool {
		f, ok := tab.(*c.FileTab)
		return ok && f.ID == file.ID && f.ViewMode == "source"
	}) {
		t.Fatal("archiving the side chat overwrote the shared Markdown view mode")
	}
	if !slices.ContainsFunc(parentView.Tabs, func(item c.ViewTab) bool {
		side, ok := item.(*c.SideChatTab)
		return ok && side.ID == tab.ID && side.ThreadID == ""
	}) {
		t.Fatal("returning to the parent must present its side chat list")
	}
	closed, err := storage.ReadChatSnapshot(parentID, 1, nil)
	if err != nil || len(closed.SideChats) != 2 || closed.SideChats[0].ArchivedAt == nil {
		t.Fatalf("a closed side chat is not reopenable from its parent: %+v, %v", closed.SideChats, err)
	}
	if _, err := service.Manage(ctx, c.ChatManageInput{ThreadID: "side-1", Action: "restore"}); err != nil {
		t.Fatal(err)
	}
	archived, err = service.Manage(ctx, c.ChatManageInput{ThreadID: parentID, Action: "archive"})
	if err != nil || len(archived.ClosedThreadIDs) != 3 || !slices.Contains(archived.ClosedThreadIDs, parentID) ||
		!slices.Contains(archived.ClosedThreadIDs, "side-1") || !slices.Contains(archived.ClosedThreadIDs, "side-2") {
		t.Fatalf("archiving a parent must release its side Chat transcripts: %+v, %v", archived, err)
	}
	if _, err := service.Manage(ctx, c.ChatManageInput{ThreadID: parentID, Action: "remove"}); err != nil {
		t.Fatal(err)
	}
	if left := sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id IN ('side-1','side-2')`); left != 0 {
		t.Fatalf("removing the parent left %d side chats behind", left)
	}
}

// A new Claude side chat must never acquire the parent's session, even when
// the parent already has a valid resume cursor.
func TestClaudeSideChatNeverResumesItsParentSession(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "owner")
	provider := "claude-instance"
	seedSQLiteThread(t, storage, "owner", "parent", map[string]any{"messageCount": 2, "providerInstanceId": provider, "createdBy": "user"})
	parent, err := storage.ReadChatSnapshot("parent", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	native := chatNativeSession{ThreadID: "parent", NativeSessionID: "parent-session", ProviderInstanceID: provider, Provider: "claude", Status: "ready"}
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{"claude", "parent-session"}
	service := &ChatService{storage: storage}
	if _, err := service.commitSideChat(parent.Thread, native, "side", "", "", c.ChatSideModeReadOnly); err != nil {
		t.Fatal(err)
	}
	side, err := storage.readChatNativeSession("side")
	if err != nil || side != nil {
		t.Fatalf("unopened side chat acquired a provider session: %v %v", side, err)
	}
}

// A detached side chat is a Chat of its own: it leaves its parent's list and
// outlives the parent. A read-only side chat stays attached to its reference.
// An Agent Thread outlives its removed parent as a Chat of its own, still
// flagged while it waits for an approval, or the Agent would wait unseen.
func TestDetachedSideChatOutlivesItsParent(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "owner")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("side-detach")
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	seedSQLiteThread(t, storage, "owner", "parent", map[string]any{"messageCount": 2, "createdBy": "user"})
	seedSQLiteThread(t, storage, "owner", "full", map[string]any{"messageCount": 2, "createdBy": c.ChatCreatedBySide, "parentThreadId": "parent", "sideMode": c.ChatSideModeFull, "sideIndex": 1})
	seedSQLiteThread(t, storage, "owner", "question", map[string]any{"messageCount": 2, "createdBy": c.ChatCreatedBySide, "parentThreadId": "parent", "sideMode": c.ChatSideModeReadOnly, "sideIndex": 2})
	seedSQLiteThread(t, storage, "owner", "agent", map[string]any{"messageCount": 1, "createdBy": "agent", "parentThreadId": "parent"})
	sqliteExec(t, storage, `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES ('approval','agent',?,'2026-01-02T00:00:00Z','2026-01-02T00:00:00Z')`,
		`{"id":"approval","kind":"approval","status":"pending"}`)
	if _, err := service.DetachSideChat("question"); err == nil {
		t.Fatal("a read-only side chat detached")
	}
	detached, err := service.DetachSideChat("full")
	if err != nil || detached.Thread.IsSideChat() || detached.Thread.ParentThreadID != nil {
		t.Fatalf("the side chat did not become a top-level Chat: %+v, %v", detached, err)
	}
	parent, err := storage.ReadChatSnapshot("parent", 1, nil)
	if err != nil || len(parent.SideChats) != 1 || parent.SideChats[0].ThreadID != "question" {
		t.Fatalf("the parent still lists the detached Chat: %+v, %v", parent.SideChats, err)
	}
	if _, err := service.Manage(context.Background(), c.ChatManageInput{ThreadID: "parent", Action: "remove"}); err != nil {
		t.Fatal(err)
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='full'`) != 1 || sqliteCount(t, storage, `SELECT COUNT(*) FROM chat_threads WHERE thread_id='question'`) != 0 {
		t.Fatal("removing the former parent took the detached Chat or kept its side chat")
	}
	if sqliteCount(t, storage, `SELECT COUNT(*) FROM chats WHERE id='agent' AND active_thread_id='agent' AND attention=1`) != 1 {
		t.Fatal("the Agent waiting for an approval lost its flag when its parent was removed")
	}
}

// A delayed editor save or cancellation must not erase another writer's newer edit or the ordinary Composer draft.
func TestChatEditDraftStaleWriterPreservesBothDrafts(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	latest := json.RawMessage(`{"messageId":"message","content":"newer edit"}`)
	seedSQLiteThread(t, storage, "worktree", "thread", map[string]any{"editDraft": latest, "draft": "ordinary"})
	service := &ChatService{storage: storage}
	for _, replacement := range []json.RawMessage{nil, json.RawMessage(`{"messageId":"message","content":"old edit"}`)} {
		params, err := json.Marshal(map[string]any{"threadId": "thread", "expectedDraft": nil, "draft": replacement})
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Handle(t.Context(), c.Request{Method: "chat.editDraft.update", Params: params})
		var conflict *c.RuntimeError
		if !errors.As(err, &conflict) || conflict.Code != "CHAT_DRAFT_REVISION_CONFLICT" {
			t.Fatalf("stale edit: %v", err)
		}
	}
	snapshot, err := storage.ReadChatSnapshot("thread", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snapshot.Thread.EditDraft, latest) || snapshot.Thread.Draft != "ordinary" {
		t.Fatal("another writer's draft was changed", snapshot.Thread)
	}
}

// Replaying an edit after losing the response must respect the Provider's
// durable acknowledgement and must not send again or clear an unrelated draft.
func TestChatEditReplayUsesProviderAcknowledgement(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "versions")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sessions.Close(); err != nil {
			t.Error(err)
		}
	}()
	bus, err := NewRuntimeEventBus("version-replay")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	ws, err := sessions.GetWorktree("versions")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "versions", TabID: "source-tab", TargetGroupID: ws.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	source := owner.Snapshot.Thread.ID
	edit := c.ChatMessageEditDraft{MessageID: "origin", Content: "revision", Document: json.RawMessage(`{"images":[],"version":1}`)}
	err = storage.mutateChat(source, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Draft = "protected"
		thread.EditDraft, _ = json.Marshal(edit)
		thread.Branch, _ = json.Marshal(chatVersionBranch{Root: source, Active: true, Path: map[string]string{"origin": source}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, dispatched := range []bool{false, true} {
		id := uuid.New()
		seedSQLiteThread(t, storage, "versions", id.String(), map[string]any{"parentThreadId": source, "branchRequestKey": "origin", "branch": chatVersionBranch{Root: source, Path: map[string]string{"origin": id.String()}}, "branchSubmission": chatVersionSubmission{SourceThreadID: source, MessageID: "origin", Content: edit.Content, Document: edit.Document}})
		message := c.ChatMessage{ID: uuid.NewSHA1(id, []byte("edited-user-message")).String(), ThreadID: id.String(), Role: "user", Status: "failed", Content: edit.Content}
		if dispatched {
			message.Status, message.TurnID = "done", "confirmed"
		}
		raw, _ := json.Marshal(message)
		sqliteExec(t, storage, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,'now','now')`, message.ID, id.String(), raw)
		request := chatEditVersionInput{ThreadID: source, MessageID: "origin", OperationID: id.String(), TabID: "source-tab"}
		request.Edit = &struct {
			Content  string
			Document json.RawMessage
		}{edit.Content, json.RawMessage(`{ "version":1, "images":[] }`)}
		result, err := service.branchEditedMessage(t.Context(), request)
		if dispatched {
			if err != nil || result.Snapshot.Thread.ID != id.String() {
				t.Fatalf("confirmed edit did not reopen: %v", err)
			}
		} else {
			requireSSHCode(t, err, "CHAT_EDIT_START_FAILED")
		}
		original, err := storage.ReadChatSnapshot(source, 1, nil)
		if err != nil || original.Thread.Draft != "protected" || (len(original.Thread.EditDraft) > 0) == dispatched {
			t.Fatalf("wrong drafts after replay: %+v %v", original, err)
		}
	}
}

// Switching a user-message version rebinds the same tab and must never replace
// either version's unsent Composer draft or allow selecting an unrelated Chat.
func TestChatVersionSwitchPreservesIndependentDrafts(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "versions")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("version-runtime")
	defer bus.Close()
	service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	session, err := sessions.GetWorktree("versions")
	if err != nil {
		t.Fatal(err)
	}
	original, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "versions", TabID: "versions-tab", TargetGroupID: session.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	id := original.Snapshot.Thread.ID
	seedSQLiteThread(t, storage, "versions", "child", map[string]any{"draft": "child draft"})
	seedSQLiteThread(t, storage, "versions", "unrelated", nil)
	for _, member := range []string{id, "child"} {
		if err = storage.mutateChat(member, func(thread *c.ChatThread, _ *chatWrite) error {
			thread.Branch, _ = json.Marshal(chatVersionBranch{Root: id, Path: map[string]string{"user-message": member}, Active: member == id, SelectedAt: chatNow()})
			if member == id {
				thread.Draft = "original draft"
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A pending interactive fork in another family must not block navigation.
	release, err := service.lockChatVersion(t.Context(), "unrelated")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err = service.bindChatVersion(ctx, "versions", "versions-tab", id, "unrelated", "user-message"); err == nil {
		t.Fatal("unrelated conversation was accepted as a version")
	}
	for _, choice := range [][3]string{{id, "child", "child draft"}, {"child", id, "original draft"}} {
		params, _ := json.Marshal(map[string]string{"threadId": choice[0], "variantThreadId": choice[1], "messageKey": "user-message"})
		value, err := service.Handle(ctx, c.Request{Method: "chat.version.select", Params: params})
		result, _ := value.(*c.ChatTabCreateResult)
		if err != nil {
			t.Fatal(err)
		}
		tab, ok := result.ChatView.Tabs[0].(*c.ChatTab)
		if !ok || tab.ID != "versions-tab" || tab.ThreadID != choice[1] || result.Snapshot.Thread.Draft != choice[2] || len(result.Snapshot.Versions) == 0 {
			t.Fatalf("incorrect durable version result: %#v", result.Snapshot.Thread)
		}
	}
}

// Stopping a response must preserve partial content and queued work without
// claiming that the submission failed or letting a queue run on its own.
func TestUserStopPersistsInterruptedTurn(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"starting", "streaming", "provider failure"} {
		t.Run(scenario, func(t *testing.T) {
			storage, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, storage, "stop")
			sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions.Close() }()
			bus, _ := NewRuntimeEventBus("stop-runtime")
			service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
			defer service.Close()
			worktree, _ := sessions.GetWorktree("stop")
			created, err := service.CreateTab(c.ChatTabCreateInput{WorktreeID: "stop", TabID: "stop-tab", TargetGroupID: worktree.FocusedGroupID})
			if err != nil {
				t.Fatal(err)
			}
			id := created.Snapshot.Thread.ID
			turn := "logical-turn"
			now := time.Now()
			at := now.UTC().Format(time.RFC3339Nano)
			requested := now.Add(-2 * time.Second).UTC().Format(time.RFC3339Nano)
			assistant := c.ChatMessage{ID: "partial", ThreadID: id, Role: "assistant", Stream: "assistant", TurnID: turn, Status: "streaming", Content: "Partial response", Ordinal: 1, CreatedAt: requested, UpdatedAt: requested}
			if err := storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
				thread.Status, thread.ActiveTurnID = "running", &turn
				thread.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "running", RequestedAt: requested}
				thread.NextOrdinal = 2
				thread.Draft = "newer draft"
				thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: "queue", Content: "queued"}}}
				thread.ComposerSubmissions = []c.ChatComposerSubmission{{CommandID: "send", MessageID: "user", Dispatched: scenario == "streaming"}}
				write.Messages = append(write.Messages, c.ChatMessage{ID: "user", ThreadID: id, LogicalTurnID: turn, Role: "user", Status: "pending", Content: "request", CreatedAt: requested, UpdatedAt: requested})
				if scenario == "streaming" {
					write.Messages = append(write.Messages, assistant)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ex := &chatExecution{logicalTurn: turn, input: c.ChatSendInput{ThreadID: id, CommandID: "send", MessageID: "user", ComposerDraft: &struct {
				Text     string          `json:"text"`
				Document json.RawMessage `json:"document,omitempty"`
			}{Text: "request"}}}
			if scenario != "provider failure" {
				ex.stoppedAt, ex.stopDone = now, make(chan struct{})
				close(ex.stopDone)
			}
			if scenario == "streaming" {
				ex.messages = map[string]*c.ChatMessage{"partial": &assistant}
				ex.activities = map[string]*c.ChatActivity{}
				err = service.projectCodex(ex, "native", codex.Message{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"native","turn":{"id":"native-turn","status":"interrupted","error":{"message":"interrupted"}}}`)})
				if !errors.Is(err, errChatTurnComplete) {
					t.Fatal(err)
				}
			}
			service.finishExecution(ex, id, context.Canceled)
			got, err := storage.ReadChatSnapshot(id, 25, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Activities) != 1 || !got.Thread.MessageQueue.Paused || len(got.Thread.MessageQueue.Items) != 1 || got.Thread.Draft != "newer draft" {
				t.Fatalf("settling the turn lost draft, queue, or activity: %+v", got)
			}
			if scenario == "provider failure" {
				if got.Thread.Status != "failed" || got.Activities[0].EventType != "turn.failed" {
					t.Fatal("failure was misrepresented as user Stop")
				}
				return
			}
			stop := got.Activities[0]
			if got.Thread.Status != "interrupted" || got.Thread.ActiveTurnID != nil || stop.EventType != "chat.turn.stopped" || stop.CreatedAt != at || stop.Payload["durationMs"] != float64(2000) || got.Thread.MessageQueue.Reason != "stopped" {
				t.Fatalf("user Stop was not settled: %+v %+v", got.Thread.LatestTurn, stop)
			}
			if scenario == "starting" && (len(got.Messages) != 1 || got.Messages[0].Status != "done" || got.Messages[0].Content != "request" || len(got.Thread.ComposerSubmissions) != 0 || slices.Contains(got.Thread.FailedComposerMessageIDs, "user")) {
				t.Fatal("stopping before dispatch must keep the user message in the timeline without requesting draft recovery")
			}
			if scenario == "streaming" && !slices.ContainsFunc(got.Messages, func(m c.ChatMessage) bool {
				return m.ID == "partial" && m.Content == assistant.Content && m.Status == "done" && m.Interrupted
			}) {
				t.Fatal("partial response was lost or reported as a failed message")
			}
		})
	}
}

// Submitting an annotated page must retain the intended screenshot reference
// and feedback without sending credentials or URL query parameters.
func TestChatBrowserAnnotationPromptKeepsFeedbackAndRedactsPageURL(t *testing.T) {
	t.Parallel()
	const imageID = "screenshot"
	doc := struct {
		Contexts []c.ChatFileContext
		Images   []c.ChatAttachment
	}{
		Contexts: []c.ChatFileContext{{
			Kind: "browser",
			Text: "Feedback: Move this button\nURL: https://name:password@example.test/settings?secret=abc#section\nElement 1: button Save",
			BrowserAnnotation: &c.ChatBrowserAnnotation{
				TargetLabel: "Save", ImageID: imageID,
				PageURL: "https://name:password@example.test/settings?secret=abc#section",
			},
		}, {
			Kind: "browser", Label: "#heading",
			Text: "Browser element:\nURL: https://name:password@example.test/page?secret=abc#section\nSelector: #heading\nText: Page title",
		}},
		Images: []c.ChatAttachment{{ID: imageID}},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := chatProviderPrompt(c.ChatSendInput{Document: raw})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"https://example.test/settings", "Move this button", "Element 1: button Save", "Screenshot: attached image 1", "URL: https://example.test/page\nSelector: #heading\nText: Page title"} {
		if !strings.Contains(prompt, value) {
			t.Errorf("missing annotation content %q", value)
		}
	}
	for _, value := range []string{"password", "secret=abc", "#section"} {
		if strings.Contains(prompt, value) {
			t.Errorf("annotation leaked %q", value)
		}
	}
}

func TestBrowserAnnotationPromptPreservesTargetIdentityAndImageBinding(t *testing.T) {
	page := "https://user:password@example.test/preferences?token=secret#private"
	textTarget := c.BrowserAnnotationTarget{
		Kind: "text", Tag: "input", Type: "search", Role: "combobox", Name: "Tìm kiếm",
		Selector: "#search", Expanded: "false", Quote: "Search",
		FrameURL: "https://example.test/embed?private=1#fragment",
		Path:     []string{"iframe (frame)", "search-box (shadow)"},
	}
	makeRef := func(id, tab, comment, image string) c.ChatFileContext {
		selection, _ := json.Marshal([]c.BrowserAnnotationTarget{textTarget})
		return c.ChatFileContext{ID: id, Kind: "browser", BrowserAnnotation: &c.ChatBrowserAnnotation{
			Version: 2, PageURL: page, PageTitle: "Preferences", SourceTabID: tab, ImageID: image,
			Comment: comment, TargetLabel: "combobox Tìm kiếm", Selection: selection,
		}}
	}
	first := makeRef("first", "tab", "What is this?", "")
	first.BrowserAnnotation.Viewport = &struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}{Width: 400, Height: 200}
	second := makeRef("second", "tab", "Move it here", "grouped")
	second.BrowserAnnotation.DrawingLabels = []string{"放这里"}
	second.BrowserAnnotation.Changes = []c.BrowserAnnotationChange{{Target: 1, Property: "gap", Before: "8px", After: "20px"}}
	second.BrowserAnnotation.Sources = []c.BrowserAnnotationSource{
		{Target: 1, Kind: "css", Path: "src/panel.css", Line: 18},
		{Target: 1, Kind: "component", Path: "src/Search.tsx", Line: 22},
		{Target: 1, Kind: "component", Path: "../other.tsx", Line: 1},
	}
	third := makeRef("third", "other-tab", "Different tab", "")
	raw, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{first, third, second}, "images": []c.ChatAttachment{{ID: "ordinary"}, {ID: "grouped"}}})
	prompt, err := chatProviderPrompt(c.ChatSendInput{Document: raw}, map[string]int{"second": 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		"### 1.\nUser comment: \"What is this?\"", "### 3.\nUser comment: \"Move it here\"", "### 2.\nUser comment: \"Different tab\"",
		`tag="input" type="search" role="combobox" name="Tìm kiếm"`, `frame="https://example.test/embed"`,
		"iframe (frame) > search-box (shadow)", `(css): "src/panel.css" line 18`, `(component): "src/Search.tsx" line 22`,
		`"gap" "8px" → "20px"`, `Drawing text: "放这里"`, "Screenshot: attached image 2, panel 3",
	} {
		if !strings.Contains(prompt, value) {
			t.Errorf("missing %q in %s", value, prompt)
		}
	}
	for _, value := range []string{"password", "token=secret", "#private", "private=1", "#fragment", "../other.tsx", "Viewport: 400x200"} {
		if strings.Contains(prompt, value) {
			t.Errorf("unexpected %q in %s", value, prompt)
		}
	}
	if count := strings.Count(prompt, "URL: https://example.test/preferences"); count != 2 {
		t.Fatalf("expected one page header for each tab, got %d", count)
	}
}

// Sending a single page annotation twice after a lost acknowledgement must
// enqueue exactly one message and leave unrelated draft context intact.
func TestQueuedBrowserAnnotationRetainsComposer(t *testing.T) {
	t.Parallel()
	store, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "work")
	seedSQLiteThread(t, store, "work", "notes", map[string]any{"providerInstanceId": "provider", "modelId": "model", "status": "running"})
	sessions, err := NewChatViewStore(store, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	bus, _ := NewRuntimeEventBus("notes")
	service := NewChatService(store, sessions, bus, nil, NewWorktreeResources())
	defer service.Close()
	draft := json.RawMessage(`{"version":1,"contexts":[{"id":"other","kind":"file","pathKind":"file","label":"main.go","text":"File: main.go"}]}`)
	saved, err := store.UpdateChatDraft(c.ChatDraftUpdateInput{ThreadID: "notes", Draft: "unfinished", Document: draft})
	if err != nil {
		t.Fatal(err)
	}
	input := c.ChatSendInput{ThreadID: "notes", MessageID: "mark", CommandID: "send-mark", CreatedAt: chatNow(), Mode: c.ChatSendQueue,
		Document: json.RawMessage(`{"contexts":[{"id":"page","kind":"browser","label":"Save","browserAnnotation":{"version":1,"comment":"Rename","targetLabel":"Save","baseText":"Target 1: #save"}}]}`)}
	for range 2 {
		r, err := service.StartTurn(input)
		if err != nil || r.Disposition != "queued" {
			t.Fatalf("single submission failed: %v %v", r, err)
		}
	}
	snap, err := store.ReadChatSnapshot("notes", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	thread := snap.Thread
	if thread.Draft != saved.Draft || thread.DraftRevision != saved.DraftRevision || !bytes.Equal(thread.DraftDocument, saved.DraftDocument) {
		t.Fatal("sending the annotation consumed other draft content")
	}
	if thread.MessageQueue == nil || len(thread.MessageQueue.Items) != 1 || !bytes.Equal(thread.MessageQueue.Items[0].Document, input.Document) {
		t.Fatal("retry changed the queued annotation")
	}
}

// A Pi session file must be removed on rollback and retained for retry once
// SQLite owns it, even if navigating to the new version subsequently fails.
func TestPiEditSessionOwnershipAtCommit(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "worktree")
	seedSQLiteThread(t, db, "worktree", "source", nil)
	sessions, err := NewChatViewStore(db, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sessions.Close() }()
	service := &ChatService{storage: db, sessions: sessions}
	source := c.ChatThread{ID: "source", WorktreeID: "worktree", CreatedBy: "agent"}
	message := c.ChatMessage{ID: "edit", ThreadID: "source", Role: "user", Status: "done", Ordinal: 1}
	raw, _ := json.Marshal(message)
	sqliteExec(t, db, `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES('edit','source',?,'now','now')`, string(raw))
	input := chatEditVersionInput{ThreadID: "source", MessageID: "edit", OperationID: "bd8621b3-131a-4057-84c1-35edd42d3390", TabID: "missing"}
	input.Edit = &struct {
		Content  string
		Document json.RawMessage
	}{Content: "edited"}
	file := filepath.Join(t.TempDir(), "child.jsonl")
	commit := func() error {
		t.Helper()
		if err := os.WriteFile(file, []byte("confirmed child"), 0600); err != nil {
			t.Fatal(err)
		}
		native := chatNativeSession{Provider: "pi", NativeSessionID: "child"}
		native.ResumeCursor = &struct {
			Provider string `json:"provider"`
			ThreadID string `json:"threadId"`
		}{Provider: "pi", ThreadID: "source.jsonl"}
		_, err := service.commitEditedVersion(t.Context(), source, message, &native, file, input)
		return err
	}
	sqliteExec(t, db, `CREATE TEMP TRIGGER reject_child BEFORE INSERT ON provider_sessions BEGIN SELECT RAISE(ABORT,'reject child'); END`)
	if err := commit(); err == nil || !strings.Contains(err.Error(), "reject child") {
		t.Fatalf("expected rollback: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rolled-back fork remains: %v", err)
	}
	sqliteExec(t, db, `DROP TRIGGER reject_child`)
	if err := commit(); err == nil || !strings.Contains(err.Error(), "Tab is unavailable") {
		t.Fatalf("expected post-commit navigation failure: %v", err)
	}
	fork, err := db.ReadChatSnapshot(input.OperationID, 1, nil)
	if err != nil || fork.Thread.CreatedBy != "user" || fork.Thread.ParentThreadID == nil || *fork.Thread.ParentThreadID != source.ID {
		t.Fatalf("user fork lost ownership or provenance: %v %v", fork, err)
	}
	native, err := db.readChatNativeSession(input.OperationID)
	if err != nil || native == nil || native.ResumeCursor.ThreadID != file {
		t.Fatalf("missing retry session: %+v %v", native, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("committed Pi fork lost: %v", err)
	}
}

// A reply in another client closes local authority and never copies private answers to history.
func TestExternalQuestionReplyRetiresLocalAnswer(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "thread", map[string]any{"status": "running", "activeTurnId": "turn", "latestTurn": map[string]string{"turnId": "turn", "state": "running"}})
	bus, _ := NewRuntimeEventBus("question")
	p := chatProviderTurn{service: &ChatService{storage: db, events: bus}, thread: c.ChatThread{ID: "thread"}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "thread"}}, config: c.ProviderInstanceConfig{Kind: "opencode"}, nativeID: "owned", requestIDs: map[string]string{}, replies: map[string]chatProviderReply{}}
	rows := []any{map[string]any{"questionId": "public", "question": "Which options?", "multiple": true}, map[string]any{"id": "private", "question": "Private input", "isSecret": true, "prefill": "private-default"}}
	if err := p.request("provider.question", "original", map[string]any{"questions": rows}, func(context.Context, string, map[string][]string) error {
		t.Fatal("expired answer reached provider")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.resolveRequest("original", [][]string{{"A", "B"}, {"private-value"}}); err != nil {
		t.Fatal(err)
	}
	if err := p.reply(t.Context(), p.requestIDs["original"], "", nil); err == nil {
		t.Fatal("accepted expired question")
	}
	snap, err := db.ReadChatSnapshot("thread", 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingInteractions) != 0 || len(snap.Activities) != 1 || snap.Activities[0].Status != "resolved" {
		t.Fatalf("request still pending: %+v", snap.PendingInteractions)
	}
	data, _ := json.Marshal(snap.Activities[0])
	answers, _ := json.Marshal(snap.Activities[0].Payload["answers"])
	if string(answers) != `{"public":["A","B"]}` || bytes.Contains(data, []byte("private-value")) || bytes.Contains(data, []byte("private-default")) {
		t.Fatal("public selections lost or private field retained")
	}
}

// Reused Provider child IDs cannot disclose or modify another Chat's transcript.
func TestProviderAgentIdentityIsScopedToAnnouncingParent(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "ws")
	sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sessions.Close(); err != nil {
			t.Error(err)
		}
	}()
	bus, _ := NewRuntimeEventBus("agent-test")
	s := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
	request := func(method string, q chatAgentRequest) (any, error) {
		raw, _ := json.Marshal(q)
		return s.handleAgent(t.Context(), c.Request{Method: "chat.agents." + method, Params: raw})
	}
	for _, root := range []string{"root-A", "root-B"} {
		seedSQLiteThread(t, storage, "ws", root, map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
		e := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: root}}
		if err := s.projectAgent(e, "codex", providerAgentUpdate{id: "unrelated", messageID: "m", body: "private"}); err != nil {
			t.Fatal(err)
		}
		if err := s.projectAgent(e, "codex", providerAgentUpdate{id: "same-native-id", announce: true, title: root, messageID: "m", body: root}); err != nil {
			t.Fatal(err)
		}
	}
	for _, root := range []string{"root-A", "root-B"} {
		q := chatAgentRequest{ParentThreadID: root, AgentID: "same-native-id", ThreadID: "same-native-id", Action: "detach"}
		data, err := request("read", q)
		if err != nil {
			t.Fatal(err)
		}
		d := data.(*c.ChatAgentDetail)
		if len(d.Messages) != 1 || d.Messages[0].Content != root {
			t.Fatalf("crossed transcript boundary: %+v", d)
		}
		if _, err = request("action", q); err == nil {
			t.Fatal("read-only provider child accepted a managed action")
		}
		q.AgentID = "unrelated"
		if _, err = request("read", q); err == nil {
			t.Fatal("unannounced child exposed")
		}
	}
}

// A reported Pi output may contain records for another child or be replaced
// with a link. Neither may put unrelated text into the visible transcript.
func TestPiAgentTranscriptRequiresMatchingOwner(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "ws")
	seedSQLiteThread(t, storage, "ws", "root", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("pi-child")
	p := chatProviderTurn{service: &ChatService{storage: storage, events: bus}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root"}}}
	dir := t.TempDir()
	file := filepath.Join(dir, "job.output")
	line := func(owner, text string) string {
		raw, _ := json.Marshal(map[string]any{"isSidechain": true, "type": "assistant", "agentId": owner, "message": map[string]any{"role": "assistant", "content": []map[string]string{{"type": "text", "text": text}}}})
		return string(raw) + "\n"
	}
	if err := os.WriteFile(file, []byte(line("other", "private")+line("native", "visible")), 0600); err != nil {
		t.Fatal(err)
	}
	aliases := map[string]string{}
	detailJSON, _ := json.Marshal(map[string]string{"agentId": "native", "file": file})
	if err := p.piAgent(map[string]any{"type": "extension_ui_request", "method": "notify", "message": "HEARTH_CHILD_SESSION " + string(detailJSON)}, aliases); err != nil {
		t.Fatal(err)
	}
	err := p.piAgent(map[string]any{"type": "tool_execution_end", "toolCallId": "call", "toolName": "Agent", "result": map[string]any{"details": map[string]any{"agentId": "native", "status": "completed"}}}, aliases)
	if err != nil {
		t.Fatal(err)
	}
	p.pollPiAgentFiles()
	p.pollPiAgentFiles()
	snap, err := storage.ReadChatSnapshot("root", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Messages) != 0 || len(snap.Agents) != 1 {
		t.Fatal("child text merged into its parent")
	}
	detail, err := p.service.agentDetail(t.Context(), snap.Agents[0], snap.Agents, chatAgentRequest{})
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Content != "visible" {
		t.Fatalf("unexpected child transcript: %v %v", detail, err)
	}
	// The next parent turn may start while the previous child's output is still arriving.
	if err := storage.mutateChat("root", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.LatestTurn.TurnID = "next-turn"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(line("native", "after parent completion"))
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	p.pollPiAgentFiles()
	detail, err = p.service.agentDetail(t.Context(), snap.Agents[0], snap.Agents, chatAgentRequest{})
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].Content != "after parent completion" || detail.Messages[1].TurnID != "turn" {
		t.Fatal("lost original owner of late child output", detail, err)
	}
	cursor := p.piFiles.files["call"]
	p.pollPiAgentFilesAt(time.Now().Add(piTranscriptTailGrace + time.Second))
	if len(p.piFiles.files) != 0 {
		t.Fatal("finished child retained a transcript reader after its last write")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "other"), file); err != nil {
		t.Skip("symlinks unavailable")
	}
	if p.readPiAgentFile(cursor) {
		t.Fatal("continued following a replaced file")
	}
}

// A registered child can have its own worktree. Its journal must still
// belong to the announced parent, even when two parents use the same cwd.
func TestPiChildWorktreeJournalRequiresParent(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "ws")
	seedSQLiteThread(t, storage, "ws", "root", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	_, root, git, _ := sourceTestRepo(t)
	bus, _ := NewRuntimeEventBus("pi-worktree")
	p := chatProviderTurn{service: &ChatService{storage: storage, events: bus}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root"}}, worktree: root.Name()}
	dir := t.TempDir()
	p.piFiles.parentID = "parent"
	p.piFiles.parentSession = filepath.Join(dir, "parent.jsonl")
	tasks := filepath.Join(dir, "parent", "tasks")
	if err := os.MkdirAll(tasks, 0700); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(t.TempDir(), "worktree")
	git("worktree", "add", "--detach", cwd)
	aliases := map[string]string{}
	for _, parent := range []string{"foreign", "parent"} {
		child := "journal-" + parent
		path := filepath.Join(tasks, "timestamp_"+child+".jsonl")
		header, _ := json.Marshal(map[string]string{"type": "session", "id": child, "parentSession": parent, "cwd": cwd})
		data := string(header) + "\n" + `{"type":"message","id":"m","message":{"role":"assistant","content":"child output"}}` + "\n"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: parent, announce: true}); err != nil {
			t.Fatal(err)
		}
		native := "agent-" + parent
		aliases[native] = parent
		p.piFiles.bind(parent, native, path)
		p.pollPiAgentFiles()
		receipt, _ := json.Marshal(map[string]string{"agentId": native, "file": path})
		if err := p.piAgent(map[string]any{"type": "extension_ui_request", "method": "notify", "message": "HEARTH_CHILD_SESSION " + string(receipt)}, aliases); err != nil {
			t.Fatal(err)
		}
	}
	p.pollPiAgentFiles()
	snap, err := storage.ReadChatSnapshot("root", 1, nil)
	if err != nil || len(snap.Agents) != 2 {
		t.Fatal(snap, err)
	}
	for _, a := range snap.Agents {
		d, err := p.service.agentDetail(t.Context(), a, snap.Agents, chatAgentRequest{})
		if err != nil || a.ID == "foreign" && len(d.Messages) != 0 || a.ID == "parent" && (len(d.Messages) != 1 || d.Messages[0].Content != "child output") {
			t.Fatal("wrong child journal", d, err)
		}
	}
}

// A running group must preserve each step's independent outcome. A different
// run's status file cannot complete it, even after the parent starts a new turn.
func TestPiAsyncGroupSettlesOnlyFromOwnedRun(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "ws")
	seedSQLiteThread(t, storage, "ws", "root", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("pi-group")
	p := chatProviderTurn{service: &ChatService{storage: storage, events: bus}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root"}}}
	dir := t.TempDir()
	err := p.piRunResult("call", "parallel", map[string]any{"runId": "run", "asyncDir": dir}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.mutateChat("root", func(thread *c.ChatThread, _ *chatWrite) error { thread.LatestTurn.TurnID = "next"; return nil }); err != nil {
		t.Fatal(err)
	}
	check := func(run, state string, want int, wantState string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"runId": run, "state": state, "steps": []any{
			map[string]any{"agent": "first", "status": "complete", "index": 3},
			map[string]any{"agent": "second", "exitCode": 1, "index": 4},
			map[string]any{"agent": "third", "status": "queued", "success": false, "index": 5},
		}})
		if err := os.WriteFile(filepath.Join(dir, "status.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		p.pollPiAgentFiles()
		snap, err := storage.ReadChatSnapshot("root", 1, nil)
		if err != nil || len(snap.Agents) != want {
			t.Fatal("unexpected children", snap, err)
		}
		for _, a := range snap.Agents {
			expected := wantState
			switch a.ID {
			case "call:3":
				expected = "completed"
			case "call:4":
				expected = "failed"
			case "call:5":
				expected = "pending"
			}
			if a.Status != expected || a.OriginTurnID == nil || *a.OriginTurnID != "turn" {
				t.Fatal("wrong state or turn", a)
			}
			if a.ID != "call" && ((a.ID != "call:3" && a.ID != "call:4" && a.ID != "call:5") || a.ParentAgentID == nil || *a.ParentAgentID != "call") {
				t.Fatal("step lost its parent", a)
			}
		}
	}
	check("foreign", "complete", 1, "running")
	check("run", "running", 4, "running")
	check("run", "failed", 4, "failed")
}

// Mixed completion receipts and detached status files belong to individual
// runs; a shared headline cannot settle siblings or keep finished runs alive.
func TestPiBackgroundRunOutcomes(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "ws")
	seedSQLiteThread(t, storage, "ws", "root", map[string]any{"status": "running", "latestTurn": map[string]any{"turnId": "turn", "state": "running", "requestedAt": chatNow()}})
	bus, _ := NewRuntimeEventBus("background")
	p := chatProviderTurn{service: &ChatService{storage: storage, events: bus}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root"}}}
	aliases := map[string]string{}
	want := map[string]string{"good": "completed", "bad": "failed", "partial": "failed", "paused": "interrupted", "rejected": "failed"}
	for call := range want {
		dir := t.TempDir()
		run := "run-" + call
		if err := p.piRunResult(call, "single", map[string]any{"runId": run, "asyncDir": dir}, aliases); err != nil {
			t.Fatal(err)
		}
		if call == "good" || call == "bad" {
			continue
		}
		data, _ := json.Marshal(map[string]any{"runId": run, "state": call})
		if err := os.WriteFile(filepath.Join(dir, "status.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	err := p.piAgent(map[string]any{"type": "message_end", "message": map[string]any{
		"customType": "subagent-notify", "content": "Background tasks completed (2)",
		"details": map[string]any{"runs": []any{map[string]any{"runId": "run-good", "status": "completed"}, map[string]any{"runId": "run-bad", "status": "failed"}}},
	}}, aliases)
	if err != nil {
		t.Fatal(err)
	}
	p.pollPiAgentFilesAt(time.Now().Add(piTranscriptTailGrace + time.Second))
	snap, err := storage.ReadChatSnapshot("root", 1, nil)
	if err != nil || len(snap.Agents) != len(want) || len(p.piFiles.runs) != 0 {
		t.Fatal("background runs did not settle", snap, err)
	}
	for _, a := range snap.Agents {
		if a.Status != want[a.ID] {
			t.Fatalf("%s: got %s, want %s", a.ID, a.Status, want[a.ID])
		}
	}
}

func TestReopenRestoresUserOwnershipOnlyForForks(t *testing.T) {
	t.Parallel()
	store, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, store, "worktree")
	seedSQLiteThread(t, store, "worktree", "agent", map[string]any{"createdBy": "agent", "parentThreadId": "parent"})
	seedSQLiteThread(t, store, "worktree", "fork", map[string]any{"createdBy": "agent", "parentThreadId": "agent", "branchRequestKey": "source-message"})
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	children, err := reopened.chatAgentsLocked("parent")
	if err != nil || len(children) != 1 || children[0].ID != "agent" {
		t.Fatalf("managed descendants after reopen: %+v %v", children, err)
	}
	fork, err := reopened.ReadChatSnapshot("fork", 1, nil)
	if err != nil || fork.Thread.CreatedBy != "user" || fork.Thread.ParentThreadID == nil || *fork.Thread.ParentThreadID != "agent" {
		t.Fatal("lost fork ownership or provenance", fork, err)
	}
}

func TestOpenCodeChildDetailAccumulatesAndCorrectsStream(t *testing.T) {
	t.Parallel()
	db, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, db, "ws")
	seedSQLiteThread(t, db, "ws", "root", map[string]any{"status": "running", "latestTurn": c.ChatLatestTurn{TurnID: "turn", State: "running"}})
	bus, _ := NewRuntimeEventBus("child-stream")
	p := chatProviderTurn{service: &ChatService{storage: db, events: bus}, execution: &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "root"}}}
	roles := map[[2]string]string{}
	event := func(kind string, props, info, part map[string]any) {
		t.Helper()
		if err := p.openCodeAgent("root", "child", kind, props, info, part, roles); err != nil {
			t.Fatal(err)
		}
	}
	event("session.created", nil, map[string]any{"parentID": "root", "id": "child"}, nil)
	event("message.updated", nil, map[string]any{"id": "msg", "role": "assistant"}, nil)
	part := map[string]any{"id": "part", "messageID": "msg", "type": "reasoning", "text": ""}
	event("message.part.updated", nil, nil, part)
	for _, value := range []string{"one", " two"} {
		event("message.part.delta", map[string]any{"partID": "part", "field": "text", "delta": value}, nil, nil)
	}
	check := func(want string) {
		t.Helper()
		raw, _ := json.Marshal(chatAgentRequest{ParentThreadID: "root", AgentID: "child"})
		d, err := p.service.handleAgent(t.Context(), c.Request{Method: "chat.agents.read", Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		ms := d.(*c.ChatAgentDetail).Messages
		if len(ms) != 1 || ms[0].Stream != "reasoning" || ms[0].Content != want {
			t.Fatalf("unexpected child transcript: %+v", ms)
		}
	}
	check("one two")
	part["text"] = "corrected"
	event("message.part.updated", nil, nil, part)
	check("corrected")
}

func TestCodexNetworkRuleChoicesRetainActionHostAndDecisionIndex(t *testing.T) {
	t.Parallel()
	rule := func(action, host string) any {
		return map[string]any{"applyNetworkPolicyAmendment": map[string]any{"network_policy_amendment": map[string]any{"action": action, "host": host}}}
	}
	raw := projectChatInteraction(c.ChatActivity{Kind: "approval", Payload: map[string]any{"availableDecisions": []any{rule("allow", "alpha.example"), rule("unknown", "beta.example"), rule("deny", "alpha.example")}}}, "codex")
	var got struct {
		Options []struct{ ID, Label, Host string }
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Options) != 2 || got.Options[0].ID != "option:0" || got.Options[0].Label != "allowNetwork" || got.Options[0].Host != "alpha.example" || got.Options[1].ID != "option:2" || got.Options[1].Label != "denyNetwork" || got.Options[1].Host != "alpha.example" {
		t.Fatalf("scope or decision changed: %s", raw)
	}
}

// A user confirms a specific saved cell. Replacing its source before launch must
// never execute the replacement under the earlier confirmation.
func TestNotebookChangedAfterConfirmationCannotRun(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	ctx := context.Background()
	project, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(ctx, c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	input := c.FileRequest{WorktreeID: project.Project.Worktrees[0].ID, RelativePath: "analysis.ipynb", CellID: "selected"}
	filename := filepath.Join(root, input.RelativePath)
	write := func(source string) {
		t.Helper()
		doc, err := json.Marshal(map[string]any{"cells": []map[string]string{{"cell_type": "code", "id": input.CellID, "source": source}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, doc, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("print(42)")
	read, err := files.Read(input.WorktreeID, input.RelativePath)
	if err != nil {
		t.Fatal(err)
	}
	input.ETag = read.ETag
	write("open('unconfirmed', 'w').close()")
	if _, err := files.runNotebookCell(ctx, input); err == nil {
		t.Fatal("ran an unconfirmed revision")
	}
	if _, err := os.Stat(filepath.Join(root, "unconfirmed")); !os.IsNotExist(err) {
		t.Fatal("unconfirmed source changed worktree", err)
	}
}

// Reopening an SVG draft needs the disk text for comparison and must still protect external edits.
func TestRestoredSVGProtectsExternalEdits(t *testing.T) {
	t.Parallel()
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	ctx := context.Background()
	project, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(ctx, c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	id, name := project.Project.Worktrees[0].ID, "draft.svg"
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("<svg/>")
	preview, err := files.Read(id, name)
	if err != nil || preview.Kind != "binary-preview" {
		t.Fatal(preview, err)
	}
	disk, err := files.read(id, name, true)
	if err != nil || disk.Content != "<svg/>" || disk.Kind != "text" || disk.ETag != preview.ETag {
		t.Fatal(disk, err)
	}
	baseline := &c.FileDiskBaseline{Kind: "existing", ETag: disk.ETag, Size: &disk.Size, Mtime: &disk.Mtime}
	write("<svg>external</svg>")
	response, err := files.WriteConditional(ctx, id, name, "", baseline)
	if err != nil || response.(map[string]any)["status"] != "conflict" {
		t.Fatal(response, err)
	}
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || string(data) != "<svg>external</svg>" {
		t.Fatal(string(data), err)
	}
}

// Output that exactly fills the capture limit is complete until another byte arrives.
func TestNotebookOutputReportsLostBytes(t *testing.T) {
	t.Parallel()
	var out notebookOutput
	full := strings.Repeat("x", 1<<20)
	_, _ = io.WriteString(&out, full)
	if out.String() != full {
		t.Fatal("complete output reported as truncated")
	}
	_, _ = io.WriteString(&out, "tail")
	_, _ = io.WriteString(&out, "more")
	if out.String() != full+"\n[output truncated]\n" {
		t.Fatal("discarded output must be marked once")
	}
}

// Cancelling a cell must also stop a child that would otherwise write after cancellation.
func TestNotebookCancellationStopsChildWrites(t *testing.T) {
	t.Parallel()
	// Notebook execution falls back to python3, then python, on PATH.
	_, err := exec.LookPath("python3")
	if err != nil {
		_, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("Python is required for notebook execution")
	}
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	project, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(ctx, c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	child := "import pathlib, time; pathlib.Path('ready').touch(); time.sleep(1.5); pathlib.Path('late').touch()"
	code := fmt.Sprintf("import subprocess, sys, time\nsubprocess.Popen([sys.executable, '-c', %q])\ntime.sleep(20)", child)
	book, err := json.Marshal(map[string]any{"cells": []map[string]string{{"id": "cell", "cell_type": "code", "source": code}}})
	if err != nil {
		t.Fatal(err)
	}
	input := c.FileRequest{WorktreeID: project.Project.Worktrees[0].ID, RelativePath: "cancel.ipynb", CellID: "cell"}
	if err = os.WriteFile(filepath.Join(root, input.RelativePath), book, 0600); err != nil {
		t.Fatal(err)
	}
	disk, err := files.Read(input.WorktreeID, input.RelativePath)
	if err != nil {
		t.Fatal(err)
	}
	input.ETag = disk.ETag
	done := make(chan error, 1)
	go func() { _, err := files.runNotebookCell(ctx, input); done <- err }()
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("cell ended before child was ready: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled cell returned %v", err)
	}
	time.Sleep(1600 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(root, "late")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("child continued after cancellation: %v", err)
	}
}

// A timed-out cell must replace its previous output with the data captured from this run.
func TestNotebookTimeoutRetainsBothStreamsAndTruncation(t *testing.T) {
	t.Parallel()
	// Notebook execution falls back to python3, then python, on PATH.
	_, err := exec.LookPath("python3")
	if err != nil {
		_, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("Python is required for notebook execution")
	}
	storage, _ := sqliteFixture(t)
	root := t.TempDir()
	project, err := NewProjectAdder(storage, root, t.TempDir(), nil).Add(t.Context(), c.ProjectAddInput{Path: root, Mode: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	source := "import sys, time\nsys.stdout.write('x' * (2**20 + 1))\nprint('before timeout', file=sys.stderr)\ntime.sleep(30)"
	raw, err := json.Marshal(map[string]any{"cells": []map[string]string{{"cell_type": "code", "id": "cell", "source": source}}})
	if err != nil {
		t.Fatal(err)
	}
	input := c.FileRequest{WorktreeID: project.Project.Worktrees[0].ID, RelativePath: "timed.ipynb", CellID: "cell"}
	if err = os.WriteFile(filepath.Join(root, input.RelativePath), raw, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := files.Read(input.WorktreeID, input.RelativePath)
	if err != nil {
		t.Fatal(err)
	}
	input.ETag = file.ETag
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result, err := files.runNotebookCell(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if !result.TimedOut || result.ExitCode == 0 || !strings.HasSuffix(result.Stdout, "[output truncated]\n") || strings.TrimSpace(result.Stderr) != "before timeout" {
		t.Fatalf("timeout lost the captured output: timedOut=%t exit=%d stdout bytes=%d stderr=%q", result.TimedOut, result.ExitCode, len(result.Stdout), result.Stderr)
	}
}

func TestChatStreamingDeltasMatchCommittedSnapshot(t *testing.T) {
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "work")
	seedSQLiteThread(t, storage, "work", "stream", map[string]any{
		"latestTurn": c.ChatLatestTurn{TurnID: "turn", State: "running"}, "status": "running", "nextOrdinal": 2,
	})
	if err := storage.mutateChat("stream", func(_ *c.ChatThread, write *chatWrite) error {
		write.Messages = append(write.Messages, c.ChatMessage{ID: "earlier", ThreadID: "stream", TurnID: "earlier-turn",
			Role: "user", Source: "user", Status: "done", Content: "earlier prompt", Ordinal: 1, CreatedAt: chatNow()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bus, err := NewRuntimeEventBus("stream-test")
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	service := &ChatService{storage: storage, events: bus}
	execution := &chatExecution{logicalTurn: "turn", input: c.ChatSendInput{ThreadID: "stream"}}
	var updates []*c.ChatUpdatedEvent
	defer bus.On(func(event c.RuntimeEventEnvelope) {
		if event.Event.ChatUpdated != nil {
			updates = append(updates, event.Event.ChatUpdated)
		}
	})()
	project := func(method, params string) {
		t.Helper()
		if err := service.projectProviderTurn(execution, "opencode", "stream", "session", codex.Message{
			Method: method, Params: json.RawMessage(params),
		}); err != nil {
			t.Fatal(err)
		}
	}
	project("item/agentMessage/delta", `{"threadId":"stream","itemId":"reply","delta":"first"}`)
	project("item/started", `{"threadId":"stream","item":{"id":"tool","type":"commandExecution","command":"build"}}`)
	base, err := storage.ReadChatSnapshot("stream", 25, nil)
	if err != nil || len(updates) != 2 || updates[0].BaseSequence != nil || updates[1].BaseSequence != nil {
		t.Fatalf("initial snapshot did not establish both visible rows: %+v, %v", base, err)
	}
	project("item/agentMessage/delta", `{"threadId":"stream","itemId":"reply","delta":" second"}`)
	project("item/commandExecution/outputDelta", `{"threadId":"stream","itemId":"tool","delta":"build passed"}`)
	project("thread/tokenUsage/updated", `{"threadId":"stream","tokenUsage":{"last":{"totalTokens":123}}}`)
	if len(updates) != 5 || len(updates[2].Messages) != 1 || len(updates[2].Activities) != 0 ||
		len(updates[3].Messages) != 0 || len(updates[3].Activities) != 1 || len(updates[4].Messages)+len(updates[4].Activities) != 0 {
		t.Fatalf("ordinary streaming did not isolate the changed rows: %+v", updates)
	}
	if _, ok := c.ApplyChatDelta(base, updates[3]); ok {
		t.Fatal("a missing delta was silently skipped")
	}
	projection := base
	for _, event := range updates[2:] {
		var ok bool
		projection, ok = c.ApplyChatDelta(projection, event)
		if !ok {
			t.Fatalf("delta %d did not follow committed revision", event.Sequence)
		}
		if _, ok := c.ApplyChatDelta(projection, event); ok {
			t.Fatal("replayed delta was accepted twice")
		}
	}
	authoritative, err := storage.ReadChatSnapshot("stream", 25, nil)
	if err != nil || !reflect.DeepEqual(projection, authoritative) {
		t.Fatalf("delta projection does not match the recovery snapshot: %v", err)
	}
	if len(projection.Messages) != 2 || projection.Messages[0].Content != "earlier prompt" ||
		base.Messages[1].Content != "first" || base.Activities[0].Detail != "" {
		t.Fatal("streaming modified the snapshot held by a prior reader")
	}
	project("item/completed", `{"threadId":"stream","item":{"id":"reply","type":"agentMessage","text":"first second"}}`)
	if last := updates[len(updates)-1]; last.BaseSequence != nil || len(last.Messages) != 2 || last.Messages[1].Status != "done" {
		t.Fatal("completion did not publish a recoverable replacement")
	}
	count := len(updates)
	sqliteExec(t, storage, `CREATE TRIGGER reject_live_write BEFORE UPDATE ON chat_threads BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	err = service.projectProviderTurn(execution, "opencode", "stream", "session", codex.Message{
		Method: "thread/tokenUsage/updated", Params: json.RawMessage(`{"threadId":"stream","tokenUsage":{"last":{"totalTokens":456}}}`),
	})
	if err == nil || len(updates) != count {
		t.Fatal("a rolled-back streaming write reached the event bus")
	}
}

// A queued side question keeps the main chat's visible reply and tool output
// through retries and a restart. A different chat cannot use its read handle.
func TestQueuedSideQuestionRetainsVisibleParentHistory(t *testing.T) {
	storage, path := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "work")
	const parent, side = "main", "side"
	seedSQLiteThread(t, storage, "work", parent, map[string]any{"latestTurn": c.ChatLatestTurn{TurnID: "parent-turn", State: "running"}, "status": "running", "nextOrdinal": 1})
	seedSQLiteThread(t, storage, "work", side, map[string]any{"parentThreadId": parent, "createdBy": c.ChatCreatedBySide, "providerInstanceId": "codex", "modelId": "model", "status": "running"})
	bus, _ := NewRuntimeEventBus("side")
	defer bus.Close()
	service := &ChatService{storage: storage, events: bus, live: map[string]*chatExecution{}}
	parentTurn := &chatExecution{logicalTurn: "parent-turn", input: c.ChatSendInput{ThreadID: parent}}
	project := func(method string, params map[string]any) {
		t.Helper()
		params["threadId"] = parent
		params["turnId"] = parentTurn.logicalTurn
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		if err = service.projectProviderTurn(parentTurn, "opencode", parent, parent, codex.Message{Method: method, Params: raw}); err != nil {
			t.Fatal(err)
		}
	}
	project("item/agentMessage/delta", map[string]any{"itemId": "reply", "delta": "reply first"})
	project("item/started", map[string]any{"item": map[string]string{"type": "commandExecution", "id": "tool", "command": "build"}})
	project("item/commandExecution/outputDelta", map[string]any{"itemId": "tool", "delta": strings.Repeat("界", 5000) + "output first"})

	q := c.ChatSendInput{ThreadID: side, CommandID: "first", MessageID: "question", Source: "user", Content: "What happened?", Mode: c.ChatSendQueue, CreatedAt: chatNow()}
	if err := json.Unmarshal([]byte(`{"composerDraft":{"text":"What happened?"}}`), &q); err != nil {
		t.Fatal(err)
	}
	if _, err := service.StartTurn(q); err != nil {
		t.Fatal(err)
	}
	project("item/completed", map[string]any{"item": map[string]string{"id": "reply", "type": "agentMessage", "text": "reply later"}})
	project("item/completed", map[string]any{"item": map[string]string{"id": "tool", "type": "commandExecution", "command": "build", "aggregatedOutput": strings.Repeat("界", 5000) + "output later"}})
	if _, err := service.StartTurn(q); err != nil {
		t.Fatal(err)
	}
	next := q
	next.CommandID = "next"
	next.MessageID = "next-question"
	if _, err := service.StartTurn(next); err != nil {
		t.Fatal(err)
	}
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLiteStorage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	service.storage = reopened
	snap, err := reopened.ReadChatSnapshot(side, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Thread.MessageQueue.Items) != 2 || len(snap.Messages) != 0 {
		t.Fatal("replay duplicated the question or parent reference entered the side timeline")
	}
	var lastArgs []byte
	for _, sample := range []struct{ command, suffix, status, absent string }{{"first", " first", "running", " later"}, {"next", " later", "done", " first"}} {
		service.live[side] = &chatExecution{logicalTurn: sample.command, input: c.ChatSendInput{CommandID: sample.command}}
		shared, err := service.callAgentTool(t.Context(), side, threadReaderTool(), json.RawMessage(`{"threadId":"main","includeOutputs":true,"maxOutputCharsPerItem":10000}`))
		if err != nil || !strings.Contains(shared, "output"+sample.suffix) || strings.Contains(shared, sample.absent) {
			t.Fatalf("shared thread reader crossed the queued question boundary: %v", err)
		}
		if _, err = service.callAgentTool(t.Context(), side, threadReaderTool(), json.RawMessage(`{"threadId":"side"}`)); err == nil {
			t.Fatal("side chat read outside its frozen parent reference")
		}
		if lastArgs != nil {
			if _, err := service.readThreadTool(t.Context(), side, lastArgs); err == nil {
				t.Fatal("new turn accepted a previous turn's read handle")
			}
		}
		page, err := service.readThreadTool(t.Context(), side, json.RawMessage(`{"threadId":"main","includeOutputs":true,"maxOutputCharsPerItem":4900}`))
		var result struct{ Turns []threadReadTurn }
		if err != nil || json.Unmarshal([]byte(page), &result) != nil || len(result.Turns) != 1 || len(result.Turns[0].Items) != 2 {
			t.Fatalf("missing frozen items: %s, %v", page, err)
		}
		cursor := result.Turns[0].Items[1].NextContentCursor
		if cursor == "" {
			t.Fatal("truncated output has no continuation")
		}
		lastArgs, _ = json.Marshal(map[string]any{"threadId": parent, "contentCursor": cursor, "includeOutputs": true})
		content, err := service.readThreadTool(t.Context(), side, lastArgs)
		if err != nil || !strings.Contains(content, "output"+sample.suffix) || !strings.Contains(content, sample.status) {
			t.Fatalf("wrong tool output: %s, %v", content, err)
		}
		service.live["neighbor"] = service.live[side]
		if _, err := service.readThreadTool(t.Context(), "neighbor", lastArgs); err == nil {
			t.Fatal("another chat read the main chat's tool output")
		}
	}
	// A failed launch restores the composer. Sending that untouched draft
	// again gets a new command ID but still owns its original question.
	err = reopened.mutateChat(side, func(th *c.ChatThread, _ *chatWrite) error {
		th.Status = "idle"
		th.MessageQueue.Items = th.MessageQueue.Items[1:]
		th.ComposerSubmissions[0].Status = "failed"
		th.ComposerSubmissions[0].Recovery = "pending"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := reopened.ReadChatSnapshot(side, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := service.RestoreSubmission(side, q.CommandID, before.Thread.DraftRevision, false)
	if err != nil {
		t.Fatal(err)
	}
	retry := q
	retry.CommandID = "retry"
	retry.MessageID = "retry-message"
	retry.ExpectedDraftRevision = &restored.Thread.DraftRevision
	if _, err = service.StartTurn(retry); err != nil {
		t.Fatal(err)
	}
	service.live[side] = &chatExecution{input: retry}
	excerpt, err := service.readThreadTool(t.Context(), side, json.RawMessage(`{"threadId":"main"}`))
	if err != nil || !strings.Contains(excerpt, "reply first") || strings.Contains(excerpt, "reply later") {
		t.Fatalf("restored submission lost cutoff: %v", err)
	}
}

// Pending questions must retain the same attachment-only turn and failure even
// if the parent subsequently replaces or removes those timeline items.
func TestSideQuestionsRetainRemovedAttachmentTurn(t *testing.T) {
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "work")
	seedSQLiteThread(t, storage, "work", "main", nil)
	seedSQLiteThread(t, storage, "work", "side", map[string]any{"parentThreadId": "main", "createdBy": c.ChatCreatedBySide, "providerInstanceId": "codex", "modelId": "model", "status": "running"})
	bus, _ := NewRuntimeEventBus("side")
	defer bus.Close()
	service := &ChatService{storage: storage, events: bus, live: map[string]*chatExecution{}}
	sqliteExec(t, storage, `INSERT INTO chat_messages VALUES('prompt','main','{"role":"user","ordinal":1,"content":"older turn"}','now','now')`)
	sqliteExec(t, storage, `INSERT INTO chat_messages VALUES('upload','main','{"role":"user","ordinal":2,"document":{"images":[{"name":"screen.png"}],"files":[{"name":"report.pdf"}]}}','now','now')`)
	sqliteExec(t, storage, `INSERT INTO chat_activities VALUES('failure','main','{"kind":"error","ordinal":3,"title":"Provider disconnected","status":"failed"}','now','now')`)
	for _, command := range []string{"first", "second"} {
		if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "side", CommandID: command, MessageID: command + "-question", Source: "user", Content: "What failed?", Mode: c.ChatSendQueue, CreatedAt: chatNow()}); err != nil {
			t.Fatal(err)
		}
	}
	sqliteExec(t, storage, `DELETE FROM chat_messages WHERE message_id='upload'`)
	sqliteExec(t, storage, `UPDATE chat_activities SET snapshot_json=json_set(snapshot_json,'$.title','Later failure') WHERE activity_id='failure'`)
	sqliteExec(t, storage, `INSERT INTO chat_messages VALUES('new','main','{"role":"user","ordinal":4,"content":"Later question"}','now','now')`)
	for _, command := range []string{"first", "second"} {
		service.live["side"] = &chatExecution{input: c.ChatSendInput{CommandID: command}}
		page, err := service.readThreadTool(t.Context(), "side", json.RawMessage(`{"threadId":"main"}`))
		if err != nil || strings.Contains(page, "older turn") {
			t.Fatalf("wrong turn: %v %s", err, page)
		}
		{
			output := page
			for _, want := range []string{"screen.png", "report.pdf", "Provider disconnected"} {
				if !strings.Contains(output, want) {
					t.Fatalf("missing %q in %s", want, output)
				}
			}
			if strings.Contains(output, "Later") {
				t.Fatalf("crossed cutoff: %s", output)
			}
		}
		sqliteExec(t, storage, `DELETE FROM chat_side_references WHERE command_id=?`, command)
	}
	var retained int
	if err := storage.conn.QueryRowContext(t.Context(), `SELECT count(*) FROM chat_side_versions`).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("settled questions retained old parent content: %d, %v", retained, err)
	}
}

// Cross-chat references expose published history, never another worktree or an unsent draft.
func TestReadThreadReferenceScopeAndHistory(t *testing.T) {
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "shared", "other")
	seedSQLiteThread(t, storage, "shared", "caller", nil)
	seedSQLiteThread(t, storage, "shared", "target", map[string]any{"draft": "unsent secret"})
	seedSQLiteThread(t, storage, "other", "outside", nil)
	service := &ChatService{storage: storage}
	err := storage.mutateChat("target", func(th *c.ChatThread, w *chatWrite) error {
		for i, text := range []string{"first question", "first answer", "second question", "second answer"} {
			role := "user"
			if i%2 == 1 {
				role = "assistant"
			}
			w.Messages = append(w.Messages, c.ChatMessage{ID: uuid.NewString(), ThreadID: th.ID, Ordinal: i + 1, Role: role, Stream: "assistant", Status: "done", Content: text, CreatedAt: chatNow(), UpdatedAt: chatNow()})
		}
		w.Activities = []c.ChatActivity{{ID: uuid.NewString(), ThreadID: th.ID, Ordinal: 5, Kind: "user-input", Status: "resolved",
			Interaction: json.RawMessage(`{"questions":[{"id":"env","title":"Which environment?"}]}`),
			Payload:     map[string]any{"answers": map[string][]string{"env": {"staging"}}},
			CreatedAt:   chatNow(), UpdatedAt: chatNow()}}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func(args map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		out, err := service.callAgentTool(t.Context(), "caller", threadReaderTool(), raw)
		if err != nil || strings.Contains(out, "unsent secret") {
			t.Fatalf("invalid reference: %s %v", out, err)
		}
		return out
	}
	out := read(map[string]any{"threadId": "target", "itemLimit": 1})
	var result struct {
		Turns []threadReadTurn
		Page  struct{ NextCursor string }
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Turns) != 1 || len(result.Turns[0].Items) != 1 || (!strings.Contains(result.Turns[0].Items[0].Text, "Which environment?") || !strings.Contains(result.Turns[0].Items[0].Text, "staging")) || result.Turns[0].NextItemCursor == "" || result.Page.NextCursor == "" {
		t.Fatalf("missing turn boundary: %s", out)
	}
	if out := read(map[string]any{"threadId": "target", "itemCursor": result.Turns[0].NextItemCursor}); !strings.Contains(out, "second question") || strings.Contains(out, "first answer") {
		t.Fatalf("wrong turn items: %s", out)
	}
	if out := read(map[string]any{"threadId": "target", "cursor": result.Page.NextCursor}); !strings.Contains(out, "first answer") || strings.Contains(out, "second answer") {
		t.Fatalf("wrong older turn: %s", out)
	}
	if _, err := service.callAgentTool(t.Context(), "caller", threadReaderTool(), json.RawMessage(`{"threadId":"outside"}`)); err == nil {
		t.Fatal("cross-worktree reference exposed")
	}
}

// A queue head can prepare concurrently, but may not commit ahead of an accepted direct send.
func TestChatDirectSubmissionOwnsDispatchBeforeQueueCommit(t *testing.T) {
	t.Parallel()
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("queue_committed=%t", committed), func(t *testing.T) {
			storage, _ := sqliteFixture(t)
			seedSQLiteWorktrees(t, storage, "worktree")
			item := c.ChatQueuedMessage{CommandID: "queued-command", MessageID: "queued-message", Content: "queued", CreatedAt: chatNow()}
			seedSQLiteThread(t, storage, "worktree", "thread", map[string]any{
				"status": "idle", "providerInstanceId": "provider", "modelId": "model",
				"messageQueue": c.ChatMessageQueue{Items: []c.ChatQueuedMessage{item}},
			})
			bus, _ := NewRuntimeEventBus("dispatch")
			sessions, err := NewChatViewStore(storage, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sessions.Close() }()
			service := NewChatService(storage, sessions, bus, nil, NewWorktreeResources())
			execution := &chatExecution{logicalTurn: "queue-turn", queueItem: &item, input: c.ChatSendInput{ThreadID: "thread", Source: "user"}}
			service.live["thread"] = execution
			if committed {
				if err := service.commitChatDispatch(execution); err != nil {
					t.Fatal(err)
				}
			}
			input := c.ChatSendInput{ThreadID: "thread", CommandID: "direct-command", MessageID: "direct-message", Content: "direct", Mode: c.ChatSendDirect, CreatedAt: chatNow()}
			if result, err := service.StartTurn(input); err != nil || result.Disposition != "direct" {
				t.Fatalf("direct send was not admitted: %+v, %v", result, err)
			}
			if _, err := service.StartTurn(input); err != nil {
				t.Fatal(err)
			}
			err = service.commitChatDispatch(execution)
			snapshot, readErr := storage.ReadChatSnapshot("thread", 10, nil)
			if readErr != nil {
				t.Fatal(readErr)
			}
			direct := slices.IndexFunc(snapshot.Messages, func(message c.ChatMessage) bool { return message.ID == input.MessageID })
			if direct < 0 || snapshot.Messages[direct].SentDuringTurn != committed {
				t.Fatal("pending receipt must indicate whether an existing turn was running when the message was sent")
			}
			if committed {
				if err != nil || len(snapshot.Messages) != 2 || snapshot.Messages[0].ID != item.MessageID ||
					snapshot.Messages[1].LogicalTurnID != execution.logicalTurn || len(snapshot.Thread.MessageQueue.Items) != 0 {
					t.Fatalf("direct send reordered already submitted work: %+v, %v", snapshot, err)
				}
			} else if !errors.Is(err, errChatDispatchYield) || len(snapshot.Messages) != 1 ||
				snapshot.Messages[0].ID != input.MessageID || snapshot.Messages[0].Status != "pending" ||
				len(snapshot.Thread.MessageQueue.Items) != 1 || snapshot.Thread.MessageQueue.Items[0].MessageID != item.MessageID {
				t.Fatalf("uncommitted queue head passed or lost the direct send: %+v, %v", snapshot, err)
			}
			if len(service.direct["thread"]) != 1 {
				t.Fatal("replaying the command admitted the direct input twice")
			}
		})
	}
}
