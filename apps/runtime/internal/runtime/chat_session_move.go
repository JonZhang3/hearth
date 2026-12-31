package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// movedSessionLimit bounds bringing a session to its Chat's new folder. Pi may
// have to load its extensions and OpenCode its server first.
const movedSessionLimit = time.Minute

// bringMovedSession lets a Chat go on with its session after the Worktree's
// folder moved, for the Providers that keep a session at its folder: OpenCode
// moves it, Pi copies it to one for the new folder. A session the Provider
// refuses to bring along is given up, and the Chat's next message hands the
// conversation to a new one. An error means that nothing was decided, so the
// next attempt tries again. Everything that uses a Chat's session calls this
// before it reads the session; mostly there is nothing to do.
func (service *ChatService) bringMovedSession(ctx context.Context, threadID string) error {
	native, err := service.storage.readChatNativeSession(threadID)
	if err != nil || native == nil || !native.Moved {
		return err
	}
	_, err = service.sessionMoves.Run(threadID, func() (any, error) {
		return nil, service.bringMovedSessionOnce(ctx, threadID)
	})
	return err
}

func (service *ChatService) bringMovedSessionOnce(ctx context.Context, threadID string) error {
	// Another caller may have brought it while this one waited.
	native, err := service.storage.readChatNativeSession(threadID)
	if err != nil || native == nil || !native.Moved {
		return err
	}
	snapshot, err := service.storage.ReadChatSnapshot(threadID, 1, nil)
	if err != nil {
		return err
	}
	thread := snapshot.Thread
	if service.registry == nil || thread.ProviderInstanceID == nil || *thread.ProviderInstanceID != native.ProviderInstanceID || native.ResumeCursor == nil {
		return nil // The Chat goes on with another Provider.
	}
	config, err := service.registry.Config(native.ProviderInstanceID)
	if err != nil {
		return err
	}
	if config == nil || !config.Enabled || config.Kind != native.Provider {
		return sshPromptError("PROVIDER_NOT_READY", "The Chat's Provider is unavailable.")
	}
	ctx, cancel := context.WithTimeout(ctx, movedSessionLimit)
	defer cancel()
	// The session is where the account it last ran on keeps it.
	thread.ProviderAccountID = native.ProviderAccountID
	owned, env, home, err := service.chatLaunchEnvironment(thread, *config, native.CWD)
	if err != nil {
		return err
	}
	lease, err := acquireChatWriter(*native, owned)
	if err != nil {
		return err
	}
	if lease != nil {
		defer func() { _ = lease.Close() }()
	}
	cursor, id := native.ResumeCursor.ThreadID, native.NativeSessionID
	refused := false
	switch owned.Kind {
	case "opencode":
		conn, closeServer, connectErr := service.openCodeWorktree(ctx, owned, native.CWD, env)
		if connectErr != nil {
			return connectErr
		}
		defer closeServer()
		err = conn.move(ctx, cursor, native.CWD)
		var status openCodeHTTPError
		refused = errors.As(err, &status) || errors.Is(err, errOpenCodeNotMoved)
	case "pi":
		cursor, id, err = service.copyMovedPiSession(ctx, owned, env, home, *native)
		refused = err != nil
		if _, missing := os.Stat(owned.BinaryPath); filepath.IsAbs(owned.BinaryPath) && missing != nil {
			refused = false // Pi can't start at all, which says nothing of the session.
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if refused {
		log.Printf("Chat %s begins a new %s session after its folder moved: %v", threadID, owned.Kind, err)
		return service.storage.dropChatSession(threadID)
	}
	if err != nil {
		return err
	}
	return service.storage.settleMovedSession(*native, cursor, id)
}

// copyMovedPiSession copies a Pi session for the folder its Chat now runs in and
// puts the copy where Pi keeps the sessions of that folder.
func (service *ChatService) copyMovedPiSession(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, home string, native chatNativeSession) (string, string, error) {
	copied, id, err := forkPiChat(ctx, config, native.CWD, env, native.ResumeCursor.ThreadID, native.NativeSessionID, "", piForkMoved, nil)
	if err != nil {
		return "", "", err
	}
	root := piSessionRoot(config, env, home, native.CWD)
	cursor := filepath.Join(root, filepath.Base(copied))
	if err = os.MkdirAll(root, 0o700); err == nil && cursor != copied {
		err = os.Rename(copied, cursor)
	}
	if err != nil {
		_ = os.Remove(copied)
		return "", "", err
	}
	return cursor, id, nil
}

// settleMovedSession records that a session is at the Chat's folder now, under
// the identity it has there. The places in the conversation that the person can
// go back to follow it.
func (s *SQLiteStorage) settleMovedSession(native chatNativeSession, cursor, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, before, beforeID := context.Background(), native.ResumeCursor.ThreadID, native.NativeSessionID
	resume := *native.ResumeCursor
	resume.ThreadID = cursor
	native.ResumeCursor, native.NativeSessionID, native.Moved, native.UpdatedAt = &resume, id, false, chatNow()
	raw, err := json.Marshal(native)
	if err != nil {
		return err
	}
	return s.transaction(func() error {
		if _, err := s.conn.ExecContext(ctx, `UPDATE provider_sessions SET snapshot_json=?,updated_at=? WHERE thread_id=?`, string(raw), native.UpdatedAt, native.ThreadID); err != nil {
			return err
		}
		// The Chat may have left this session and come back to it.
		if _, err := s.conn.ExecContext(ctx, `UPDATE chat_past_sessions SET snapshot_json=json_remove(json_set(snapshot_json,'$.resumeCursor.threadId',?3,'$.nativeSessionId',?4),'$.moved')
			WHERE thread_id=?1 AND json_extract(snapshot_json,'$.resumeCursor.threadId')=?2`, native.ThreadID, before, cursor, id); err != nil || beforeID == id {
			return err
		}
		_, err := s.conn.ExecContext(ctx, `UPDATE chat_messages SET snapshot_json=json_set(snapshot_json,'$.editBoundary.sessionId',?3)
			WHERE thread_id=?1 AND json_extract(snapshot_json,'$.editBoundary.sessionId')=?2`, native.ThreadID, beforeID, id)
		return err
	})
}

var errOpenCodeNotMoved = errors.New("OpenCode kept the session at its earlier folder")

// move brings a session to another folder. Its files are there already.
func (conn openCodeConnection) move(ctx context.Context, id, directory string) error {
	if !validOpenCodeID(id) {
		return errors.New("Invalid OpenCode session identity")
	}
	var err error
	if conn.v2 {
		_, err = conn.request(ctx, http.MethodPost, "/api/session/"+id+"/move", map[string]string{"directory": directory}, nil)
	} else {
		_, err = conn.request(ctx, http.MethodPost, "/experimental/control-plane/move-session", map[string]any{
			"sessionID": id, "destination": map[string]string{"directory": directory}, "moveChanges": false}, nil)
	}
	if err != nil {
		return err
	}
	// A server without this request can answer it with its web page.
	session, err := conn.session(ctx, id)
	if err == nil && !sameHistoryPath(session.Location.Directory, directory) {
		err = errOpenCodeNotMoved
	}
	return err
}
