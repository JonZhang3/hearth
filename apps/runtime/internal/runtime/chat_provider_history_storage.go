package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

// historyBinding ties a Chat to the native session it was imported from.
// Sessions belong to the instance, whichever account reads them, so the
// imports' provider_account_id is always empty.
type historyBinding struct {
	instance, id, threadID, worktree string
	activated                        bool
}

// historyOwners maps native sessions to the Chats that hold them, across
// the instances that read the same sessions as config. It includes native
// cursors saved by ordinary Chat execution, including older Threads that never
// passed through Provider history import.
func (s *SQLiteStorage) historyOwners(config c.ProviderInstanceConfig) (map[string]string, error) {
	ids := historySharers(config, s.providers.Instances())
	marks := sqlPlaceholders(len(ids))
	args := []any{}
	for _, id := range ids {
		args = append(args, id)
	}
	args = append(args, args...)
	args = append(args, config.Kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `
		SELECT native_session_id,thread_id FROM (
			SELECT native_session_id,thread_id,0 AS priority FROM provider_history_imports
			WHERE provider_instance_id IN (`+marks+`)
			UNION ALL
			SELECT json_extract(snapshot_json,'$.resumeCursor.threadId'),thread_id,1 FROM (`+allChatSessions+`)
			WHERE json_extract(snapshot_json,'$.providerInstanceId') IN (`+marks+`)
			  AND json_extract(snapshot_json,'$.resumeCursor.provider')=?
			  AND COALESCE(json_extract(snapshot_json,'$.resumeCursor.threadId'),'')<>''
		)
		ORDER BY priority,thread_id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var native, thread string
		if err = rows.Scan(&native, &thread); err != nil {
			return nil, err
		}
		key := historyOwnerKey(config.Kind, native)
		if _, exists := out[key]; !exists {
			out[key] = thread
		}
	}
	return out, rows.Err()
}

// historySharers are the instances that read the sessions config reads:
// Codex instances over one shared home see the same sessions.
func historySharers(config c.ProviderInstanceConfig, all []c.ProviderInstanceConfig) []string {
	ids := []string{config.InstanceID}
	if config.Kind != "codex" {
		return ids
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ids
	}
	env := environmentMap()
	shared := codexSharedHome(config, env, home, home)
	for _, other := range all {
		if other.Kind == "codex" && other.InstanceID != config.InstanceID && sameAccountPath(codexSharedHome(other, env, home, home), shared) {
			ids = append(ids, other.InstanceID)
		}
	}
	return ids
}

// Pi resumes by transcript path, while imports are indexed by session ID.
func historyOwnerKey(kind, value string) string {
	if kind == "pi" && filepath.IsAbs(value) {
		if canonical, err := filepath.EvalSymlinks(value); err == nil {
			return canonical
		}
		return filepath.Clean(value)
	}
	return value
}

func historyOwner(owners map[string]string, kind string, session historySession) string {
	if thread := owners[session.id]; thread != "" {
		return thread
	}
	return owners[historyOwnerKey(kind, session.cursor)]
}

func (s *SQLiteStorage) historyBindingForThread(threadID string) (*historyBinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.historyBindingForThreadLocked(threadID)
}

func (s *SQLiteStorage) historyBindingForThreadLocked(threadID string) (*historyBinding, error) {
	binding := &historyBinding{threadID: threadID}
	var activated *string
	err := s.conn.QueryRowContext(context.Background(), `SELECT h.provider_instance_id,h.native_session_id,h.activated_at,chat.worktree_id FROM provider_history_imports h JOIN chat_threads t ON t.thread_id=h.thread_id JOIN chats chat ON chat.id=t.chat_id WHERE h.thread_id=?`, threadID).Scan(&binding.instance, &binding.id, &activated, &binding.worktree)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	binding.activated = activated != nil
	return binding, err
}

func (s *ChatService) importProviderHistory(ctx context.Context, input c.ProviderHistoryRequest) (result *c.ChatTabCreateResult, resultErr error) {
	if input.TabID == "" || input.TargetGroupID == "" {
		return nil, errors.New("Provider history requires a destination Tab Group.")
	}
	read, cancel := context.WithTimeout(ctx, historyReadTimeout)
	history, config, key, err := s.readProviderHistory(read, input)
	cancel()
	if err != nil {
		return nil, historyTimeoutError(err)
	}
	worktree, err := s.historyWorktree(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	if worktree.Path != history.worktreePath {
		return nil, errors.New("Worktree changed while reading Provider history.")
	}
	s.sessions.mu.Lock()
	defer func() {
		s.sessions.mu.Unlock()
		s.sessions.drainNotifications()
		// Event observers can read the accepted Worktree. Dispatch only
		// after releasing the tab/session owner lock.
		if resultErr == nil && result != nil {
			result.Snapshot, resultErr = s.publish(result.Snapshot.Thread.ID)
		}
	}()
	current, err := s.sessions.aggregateLocked(input.WorktreeID)
	if err != nil {
		return nil, err
	}
	owners, err := s.storage.historyOwners(*config)
	if err != nil {
		return nil, err
	}
	if threadID := historyOwner(owners, config.Kind, history.session); threadID != "" {
		sides, err := s.storage.sideChatThreadIDs()
		if err != nil {
			return nil, err
		}
		if sides[threadID] {
			// A side chat's forked session is not a conversation of its own.
			return nil, errors.New("Provider session is no longer available in this Worktree.")
		}
		snapshot, err := s.storage.ReadChatSnapshot(threadID, 25, nil)
		if err != nil {
			return nil, err
		}
		if snapshot.Thread.WorktreeID != input.WorktreeID || snapshot.Thread.ArchivedAt != nil {
			return nil, errors.New("This Provider history already belongs to another Worktree or an archived Chat.")
		}
		if err = s.storage.refreshDormantHistory(threadID, history); err != nil {
			return nil, err
		}
		snapshot, err = s.storage.ReadChatSnapshot(threadID, 25, nil)
		if err != nil {
			return nil, err
		}
		return s.openChatSnapshotLocked(c.ChatTabOpenInput{ThreadID: threadID, WorktreeID: worktree.ID, TabID: input.TabID, TargetGroupID: input.TargetGroupID, OpenMode: "pinned"}, snapshot)
	}
	if core.HasViewTab(current, input.TabID) {
		return nil, errors.New("Tab identity already exists.")
	}
	model, mode, err := s.historyModel(*config, history.session.ModelID)
	if err != nil {
		return nil, err
	}
	account, _ := json.Marshal(key.Account)
	now := chatNow()
	thread := c.ChatThread{ID: uuid.NewString(), WorktreeID: worktree.ID, CreatedBy: "user", Title: history.session.Title,
		NativeTitle: true, ProviderInstanceID: &config.InstanceID, ProviderAccountID: account, ModelID: &model.Model, ModelOptions: model.Options,
		RuntimeMode: mode, InteractionMode: "default", ConfigurationLocked: true, Status: "idle", CreatedAt: history.session.CreatedAt, UpdatedAt: now,
		MessageCount: len(history.messages), NextOrdinal: history.nextOrdinal}
	if history.lastUsedModelID != "" {
		thread.LastAcceptedModelID = &history.lastUsedModelID
	}
	tab := &c.ChatTab{ViewTabBase: c.ViewTabBase{ID: input.TabID, Kind: "chat", Status: "ready", Title: thread.Title, CreatedAt: now}, WorktreeID: worktree.ID, ThreadID: thread.ID}
	// The imported conversation opens in its own view, like any Chat.
	next, err := s.sessions.newViewLocked(worktree.ID, thread.ID)
	if err != nil {
		return nil, err
	}
	if next, err = insertChatTabFirst(next, tab); err != nil {
		return nil, err
	}
	native := chatNativeSession{NativeSessionID: key.ID, LastAssistantUUID: history.lastAssistant, ThreadID: thread.ID, Provider: config.Kind, ProviderInstanceID: config.InstanceID, ProviderAccountID: account, CWD: worktree.Path,
		RuntimeMode: mode, Status: "ready", ModelSelection: &model, CreatedAt: thread.CreatedAt, UpdatedAt: now}
	native.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{config.Kind, history.session.cursor}
	err = s.storage.createChatWithSession(thread, next, func() error {
		raw, err := json.Marshal(native)
		if err != nil {
			return err
		}
		if _, err = s.storage.conn.ExecContext(ctx, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES(?,?,?)`, thread.ID, string(raw), now); err != nil {
			return err
		}
		binding := historyBinding{instance: config.InstanceID, id: key.ID, threadID: thread.ID}
		if _, err = s.storage.conn.ExecContext(ctx, `INSERT INTO provider_history_imports(provider_instance_id,provider_account_id,native_session_id,thread_id,synchronized_at,native_updated_at) VALUES(?,'',?,?,?,?)`,
			binding.instance, binding.id, binding.threadID, now, history.session.UpdatedAt); err != nil {
			return err
		}
		return s.storage.writeHistoryProjectionsLocked(ctx, binding, history)
	})
	if err != nil {
		// Imported images are written beside the transaction under the new
		// Chat's ID. A rolled-back import leaves no Chat to own them.
		if data, openErr := os.OpenRoot(filepath.Dir(s.storage.path)); openErr == nil {
			_ = data.RemoveAll(chatAttachmentPath(thread.ID))
			_ = data.Close()
		}
		return nil, err
	}
	s.sessions.commitPersistedLocked(next)
	if next, err = s.sessions.activateLocked(next); err != nil {
		return nil, err
	}
	snapshot, err := s.storage.ReadChatSnapshot(thread.ID, 25, nil)
	return &c.ChatTabCreateResult{ChatView: next, Snapshot: snapshot}, err
}

func (s *ChatService) historyModel(config c.ProviderInstanceConfig, nativeModel string) (c.ModelSelection, string, error) {
	view, err := s.registry.Capture()
	if err != nil {
		return c.ModelSelection{}, "", err
	}
	mode := "provider-default"
	entry := view.find(config.InstanceID)
	if entry != nil && entry.Snapshot != nil {
		if entry.Snapshot.DefaultRuntimeMode != nil {
			mode = *entry.Snapshot.DefaultRuntimeMode
		}
		models := entry.Snapshot.Models
		for _, choose := range []func(c.ProviderModel) bool{
			func(m c.ProviderModel) bool { return m.ID == nativeModel },
			func(m c.ProviderModel) bool { return m.IsDefault },
			func(c.ProviderModel) bool { return true },
		} {
			for _, model := range models {
				if model.Availability != "unavailable" && choose(model) {
					return core.NormalizeModelSelection(c.ModelSelection{InstanceID: config.InstanceID, Model: model.ID}, model), mode, nil
				}
			}
		}
	}
	if nativeModel != "" {
		return c.ModelSelection{InstanceID: config.InstanceID, Model: nativeModel, Options: map[string]any{}}, mode, nil
	}
	return c.ModelSelection{}, "", errors.New("Select an available model for this Provider before importing its history.")
}

func (s *SQLiteStorage) writeHistoryProjectionsLocked(ctx context.Context, binding historyBinding, history historyTranscript) error {
	nameSpace, err := uuid.Parse(binding.threadID)
	if err != nil {
		return err
	}
	write := func(kind, item, turn, created, updated string, value any) error {
		nativeKey := kind + "\x00" + turn + "\x00" + item
		id := uuid.NewSHA1(nameSpace, []byte(nativeKey)).String()
		var raw []byte
		var err error
		switch value := value.(type) {
		case *c.ChatMessage:
			value.ThreadID, value.ID = binding.threadID, id
			value.NativeRefs, _ = json.Marshal(map[string]string{"provider": history.session.ProviderKind, "sessionId": binding.id, "turnId": turn, "itemId": item})
			raw, err = json.Marshal(value)
		case *c.ChatActivity:
			value.ThreadID, value.ID = binding.threadID, id
			raw, err = s.marshalToolActivity(*value)
		}
		if err != nil {
			return err
		}
		statement := `INSERT INTO chat_messages(message_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(message_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at WHERE chat_messages.thread_id=excluded.thread_id`
		if kind == "activity" {
			statement = `INSERT INTO chat_activities(activity_id,thread_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at WHERE chat_activities.thread_id=excluded.thread_id`
		}
		if _, err = s.conn.ExecContext(ctx, statement, id, binding.threadID, string(raw), created, updated); err != nil {
			return err
		}
		_, err = s.conn.ExecContext(ctx, `INSERT OR IGNORE INTO provider_history_items(provider_instance_id,provider_account_id,native_session_id,native_item_key,projection_kind,projection_id) VALUES(?,'',?,?,?,?)`,
			binding.instance, binding.id, nativeKey, kind, id)
		return err
	}
	firstUser := true
	for index, m := range history.messages {
		if images := history.images[index]; len(images) > 0 && len(m.Document) == 0 {
			m.Document, err = s.historyImageDocument(binding.threadID, images)
			if err != nil {
				return err
			}
		}
		if m.Role == "user" && history.session.cursor != "" && history.session.cursor == binding.id && history.session.ProviderKind == "codex" {
			boundary := chatEditBoundary{Provider: "codex", SourceThreadID: binding.threadID, SessionID: binding.id, Kind: "before-turn", NativeID: m.TurnID}
			if firstUser {
				boundary.Kind, boundary.NativeID = "empty", ""
			}
			m.EditBoundary, _ = json.Marshal(boundary)
			firstUser = false
		}
		if len(m.EditBoundary) > 0 {
			var boundary chatEditBoundary
			if json.Unmarshal(m.EditBoundary, &boundary) == nil && boundary.SessionID == binding.id && boundary.Provider == history.session.ProviderKind {
				boundary.SourceThreadID = binding.threadID
				m.EditBoundary, _ = json.Marshal(boundary)
			} else {
				m.EditBoundary = nil
			}
		}
		if err := write("message", m.ItemID, m.TurnID, m.CreatedAt, m.UpdatedAt, &m); err != nil {
			return err
		}
	}
	changes := maps.Clone(history.turnDiffs)
	if changes == nil {
		changes = map[string][]c.SourceControlDiff{}
	}
	for turn, edited := range history.editedFiles {
		for path, file := range edited {
			changes[turn] = append(changes[turn], file.diff(turnPlace{path: path})...)
		}
	}
	// Only the latest turn whose changes are shown keeps their content.
	latest := ""
	for i := range history.activities {
		a := &history.activities[i]
		if !a.IsTurnDiff() {
			continue
		}
		if len(changes[a.TurnID]) == 0 || slices.ContainsFunc(changes[a.TurnID], func(file c.SourceControlDiff) bool { return !turnFileExact(file) }) {
			a.Payload["fileCount"] = 0
			continue
		}
		latest = a.TurnID
	}
	for turn, files := range changes {
		if turn != latest {
			files = withoutDiffContent(files)
		}
		evidence, err := prepareTurnEvidence(files)
		if err != nil {
			return err
		}
		if err = s.replaceTurnEvidenceLocked(binding.threadID, turn, evidence); err != nil {
			return err
		}
	}
	for _, a := range history.activities {
		a = history.restoreCodexImage(a)
		if err := write("activity", a.ItemID, a.TurnID, a.CreatedAt, a.UpdatedAt, &a); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStorage) refreshDormantHistory(id string, history historyTranscript) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		binding, err := s.historyBindingForThreadLocked(id)
		if err != nil || binding == nil || binding.activated {
			return err
		}
		thread, err := s.chatThreadLocked(id)
		if err != nil {
			return err
		}
		if thread.ArchivedAt != nil || thread.ActiveTurnID != nil {
			return errors.New("Chat history cannot refresh while the Chat is unavailable.")
		}
		ctx := context.Background()
		// The source file may have moved since the first import. Keep the
		// owned copy whenever this native message is projected again.
		namespace, err := uuid.Parse(binding.threadID)
		if err != nil {
			return err
		}
		for index := range history.messages {
			m := &history.messages[index]
			if len(history.images[index]) == 0 && len(m.CodexImageNames) == 0 {
				continue
			}
			id := uuid.NewSHA1(namespace, []byte("message\x00"+m.TurnID+"\x00"+m.ItemID)).String()
			var prior *string
			err := s.conn.QueryRowContext(ctx, `SELECT json_extract(snapshot_json,'$.document') FROM chat_messages WHERE thread_id=? AND message_id=?`, binding.threadID, id).Scan(&prior)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if prior != nil {
				m.Document = json.RawMessage(*prior)
			}
		}
		if history.session.ProviderKind == "codex" {
			for i := range history.activities {
				activity := &history.activities[i]
				path := chatProviderString(activity.Payload, "savedPath")
				if path == "" || activity.Tool == nil || activity.Tool.Action != "generate-image" {
					continue
				}
				fallback := slices.IndexFunc(activity.Tool.Results, func(b c.ChatToolResult) bool { return b.Kind == "image-file" && b.URI == path })
				if fallback < 0 {
					continue
				}
				activityID := uuid.NewSHA1(namespace, []byte("activity\x00"+activity.TurnID+"\x00"+activity.ItemID)).String()
				var raw []byte
				err := s.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND activity_id=?`, binding.threadID, activityID).Scan(&raw)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				var prior c.ChatActivity
				if err = json.Unmarshal(raw, &prior); err != nil {
					return err
				}
				if prior.Tool == nil || prior.Tool.Action != "generate-image" || chatProviderString(prior.Payload, "savedPath") != path {
					continue
				}
				for _, b := range prior.Tool.Results {
					if b.Kind == "image" && b.Image != nil {
						activity.Tool.Results[fallback] = b
						break
					}
				}
			}
		}

		for kind, query := range map[string]string{
			"message":  `DELETE FROM chat_messages WHERE thread_id=? AND message_id IN (SELECT projection_id FROM provider_history_items WHERE provider_instance_id=? AND provider_account_id='' AND native_session_id=? AND projection_kind=?)`,
			"activity": `DELETE FROM chat_activities WHERE thread_id=? AND activity_id IN (SELECT projection_id FROM provider_history_items WHERE provider_instance_id=? AND provider_account_id='' AND native_session_id=? AND projection_kind=?)`,
		} {
			if _, err = s.conn.ExecContext(ctx, query, id, binding.instance, binding.id, kind); err != nil {
				return err
			}
		}
		if _, err = s.conn.ExecContext(ctx, `DELETE FROM provider_history_items WHERE provider_instance_id=? AND provider_account_id='' AND native_session_id=?`,
			binding.instance, binding.id); err != nil {
			return err
		}
		if err = s.writeHistoryProjectionsLocked(ctx, *binding, history); err != nil {
			return err
		}
		if history.session.id == binding.id {
			if _, err = s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=json_set(snapshot_json,'$.nativeSessionId',?,'$.lastAssistantUuid',?) WHERE thread_id=?`, binding.id, history.lastAssistant, id); err != nil {
				return err
			}
		}
		if !thread.ManualTitle {
			thread.Title = history.session.Title
		}
		// A cursor-only refresh can omit model metadata seen during import.
		if history.lastUsedModelID != "" {
			thread.LastAcceptedModelID = &history.lastUsedModelID
		} else if history.session.ProviderKind == "claude" && thread.LastAcceptedModelID != nil && *thread.LastAcceptedModelID == "<synthetic>" {
			thread.LastAcceptedModelID = nil
		}
		thread.MessageCount, thread.NextOrdinal = len(history.messages), history.nextOrdinal
		thread.UpdatedAt = chatNow()
		if _, err = s.writeChatThreadLocked(thread); err != nil {
			return err
		}
		_, err = s.conn.ExecContext(ctx, `UPDATE provider_history_imports SET synchronized_at=?,native_updated_at=?,last_sync_error=NULL WHERE thread_id=?`, thread.UpdatedAt, history.session.UpdatedAt, id)
		return err
	})
}

func (s *ChatService) synchronizeHistoryBeforeSend(id string) error {
	binding, err := s.storage.historyBindingForThread(id)
	if err != nil || binding == nil || binding.activated {
		return err
	}
	snapshot, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return err
	}
	if snapshot.Thread.ProviderInstanceID != nil && *snapshot.Thread.ProviderInstanceID != binding.instance {
		// The Chat goes on with another Provider, from the messages it shows.
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyReadTimeout)
	defer cancel()
	access, err := s.inspectChatSessionAccess(ctx, id)
	if err != nil {
		return err
	}
	switch access.Status {
	case "occupied":
		return sshPromptError("PROVIDER_SESSION_OCCUPIED", "The Provider session has another writer.")
	case "account_missing":
		return sshPromptError("PROVIDER_ACCOUNT_REMOVED", "The selected Provider account is unavailable.")
	}
	native, err := s.storage.readChatNativeSession(id)
	if err != nil {
		return err
	}
	if native == nil || snapshot.Thread.ProviderInstanceID == nil {
		return errors.New("Provider history binding is unavailable.")
	}
	if native.Provider == "pi" && access.Status != "available" {
		return piSessionOwnershipError()
	}
	history, _, _, err := s.readProviderHistorySelection(ctx, c.ProviderHistoryRequest{WorktreeID: snapshot.Thread.WorktreeID,
		ProviderInstanceID: binding.instance, SessionKey: historyKey{binding.id, native.account()}.encode()}, native)
	if err != nil {
		return fmt.Errorf("Could not synchronize Provider history: %w", historyTimeoutError(err))
	}
	if history.session.Title == "" {
		history.session.Title = snapshot.Thread.Title
	}
	return s.storage.refreshDormantHistory(id, history)
}
