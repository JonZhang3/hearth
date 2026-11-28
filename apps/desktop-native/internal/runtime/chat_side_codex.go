package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// sideTemporaryKeepTTL keeps a temporary Codex side chat's app-server alive
// between turns. Its fork lives only there, so the process is the side chat.
const sideTemporaryKeepTTL = time.Hour

// errSideChatExpired reports a temporary side chat whose app-server is gone.
var errSideChatExpired = sshPromptError("CHAT_SIDE_EXPIRED", "This temporary side chat is no longer available. Start a new side chat to continue.")

// isTemporarySideChat reports a Codex side chat that lives in one process.
func isTemporarySideChat(t c.ChatThread) bool {
	return t.IsSideChat() && (t.SideMode == c.ChatSideModeTemporary || t.SideMode == c.ChatSideModeExpired)
}

// createCodexSideChat forks an ephemeral side conversation in an app-server of
// the side chat's own and keeps that process for its turns.
//
// A persistent (attached) fork must run in the app-server holding the parent,
// which a running parent Turn owns exclusively; another process is refused as
// a second writer. The ephemeral fork reads the parent from any process,
// including a Turn still running, which is the temporary side chat Codex
// itself falls back to.
func (service *ChatService) createCodexSideChat(ctx context.Context, parent c.ChatThread, native chatNativeSession, usageConfig, config c.ProviderInstanceConfig, env map[string]string, home, cwd, id string) (*c.ChatThreadSnapshot, error) {
	if native.ModelSelection == nil {
		return nil, sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The Chat's model is not ready.")
	}
	var account *string
	_ = json.Unmarshal(parent.ProviderAccountID, &account)
	side := parent
	side.ID, side.Title = id, c.DefaultChatTitle
	process, err := service.startCodexProcess(ctx, side, config, cwd, env, usageConfig, account)
	if err != nil {
		return nil, err
	}
	kept := false
	defer func() {
		if !kept {
			go process.close()
		}
	}()
	forkCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stop := context.AfterFunc(forkCtx, process.client.Close)
	defer stop()
	forked, err := process.client.ForkSide(forkCtx, codex.SideForkOptions{ThreadID: native.ResumeCursor.ThreadID, CWD: cwd, RuntimeMode: parent.RuntimeMode, Selection: native.ModelSelection, Policy: sideChatPolicy, Boundary: sideChatBoundary})
	if err != nil {
		return nil, err
	}
	if process.session, err = codex.NewSession(process.client, forked.Thread.ID); err != nil {
		return nil, err
	}
	child, err := service.commitSideChat(parent, native, id, forked.Thread.ID, forked.Thread.ID, c.ChatSideModeTemporary)
	if err != nil {
		return nil, err
	}
	kept = true
	service.keepTemporarySide(*child, config, service.codexLaunchFingerprint(config, cwd, env, home), process)
	return service.publish(child.ID)
}

// keepTemporarySide hands a temporary side chat's process to the pool for
// its next turn. Without a rollout to watch, nothing but the process holds it.
func (service *ChatService) keepTemporarySide(thread c.ChatThread, config c.ProviderInstanceConfig, fingerprint string, process *codexProcess) {
	var account string
	var bound *string
	if json.Unmarshal(thread.ProviderAccountID, &bound) == nil && bound != nil {
		account = *bound
	}
	service.providerProcesses.checkin(&pooledProcess{threadID: thread.ID, instanceID: config.InstanceID, accountID: account, fingerprint: fingerprint, process: process}, sideTemporaryKeepTTL)
}

// takeTemporarySide returns the process that holds a temporary side chat, or
// marks the side chat expired when the process is gone.
func (service *ChatService) takeTemporarySide(ctx context.Context, thread c.ChatThread, fingerprint, cursor string) (*codexProcess, error) {
	if thread.SideMode == c.ChatSideModeTemporary {
		process, _ := service.providerProcesses.checkout(ctx, thread.ID, fingerprint).(*codexProcess)
		if process != nil && process.session != nil && process.session.ThreadID() == cursor {
			return process, nil
		}
		if process != nil {
			go process.close()
		}
	}
	err := service.storage.mutateChat(thread.ID, func(current *c.ChatThread, _ *chatWrite) error {
		current.SideMode = c.ChatSideModeExpired
		return nil
	})
	return nil, errors.Join(errSideChatExpired, err)
}

// expireTemporarySideChats marks every temporary side chat expired when the
// Runtime starts: the app-server processes that held them are gone.
func (s *SQLiteStorage) expireTemporarySideChats() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.ExecContext(context.Background(), `UPDATE chat_threads SET snapshot_json=json_set(snapshot_json,'$.sideMode',?)
		WHERE json_extract(snapshot_json,'$.createdBy')=? AND json_extract(snapshot_json,'$.sideMode')=?`, c.ChatSideModeExpired, c.ChatCreatedBySide, c.ChatSideModeTemporary)
	return err
}
