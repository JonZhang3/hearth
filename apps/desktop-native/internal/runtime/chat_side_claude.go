package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// sideQuestionHistoryLimit matches the earlier exchanges Claude Code's own
// `/btw` replays with each side question.
const sideQuestionHistoryLimit = 20

// sideForkLaunchTimeout bounds how long a Claude side chat waits for its own
// forked session before it falls back to answering questions only.
const sideForkLaunchTimeout = 45 * time.Second

// errSideForkUnavailable reports that a Claude side chat's forked session
// could not start, so the side chat answers questions only.
var errSideForkUnavailable = errors.New("side chat session could not start")

// startClaudeSideFork launches the forked session a Claude side chat runs on.
func (p *chatProviderTurn) startClaudeSideFork(ctx context.Context, mode string) (*claudeProcess, error) {
	launch, cancel := context.WithTimeout(ctx, sideForkLaunchTimeout)
	defer cancel()
	process, err := p.service.startClaudeProcess(launch, p.thread, p.config, p.worktree, p.env, p.selection.Model, mode, claudeResumeArgs(p.claudeFork, p.resume))
	if err != nil && ctx.Err() == nil {
		return nil, errors.Join(errSideForkUnavailable, err)
	}
	return process, err
}

// fallBackToSideQuestions turns a side chat whose session could not start
// into one that answers questions only, then answers this Turn's question.
func (p *chatProviderTurn) fallBackToSideQuestions(ctx context.Context, cause error) error {
	err := p.service.storage.mutateChat(p.thread.ID, func(thread *c.ChatThread, _ *chatWrite) error {
		if !thread.IsSideChat() {
			return cause
		}
		thread.SideMode = c.ChatSideModeQuestion
		return nil
	})
	if err != nil {
		return err
	}
	// The fork never ran, so the side chat has no session of its own.
	p.service.storage.mu.Lock()
	_, err = p.service.storage.conn.ExecContext(context.Background(), `DELETE FROM provider_sessions WHERE thread_id=?`, p.thread.ID)
	p.service.storage.mu.Unlock()
	if err != nil {
		return err
	}
	p.thread.SideMode = c.ChatSideModeQuestion
	return p.answerSideQuestion(ctx)
}

// answerSideQuestion answers the Turn's question with Claude Code's
// side_question request: the parent's context, no tools, nothing written to
// the parent. Earlier exchanges of this side chat travel as history.
func (p *chatProviderTurn) answerSideQuestion(ctx context.Context) error {
	if p.thread.ParentThreadID == nil {
		return errors.New("Side chat has no parent")
	}
	parent, err := p.service.storage.readChatNativeSession(*p.thread.ParentThreadID)
	if err != nil {
		return err
	}
	if parent == nil || parent.ResumeCursor == nil || parent.Provider != "claude" || parent.ResumeCursor.ThreadID == "" {
		return sshPromptError("CHAT_SIDE_NOT_STARTED", "The main Chat has no Claude Code session to ask about.")
	}
	history, err := p.service.storage.sideQuestionHistory(p.thread.ID, p.execution.input.MessageID)
	if err != nil {
		return err
	}
	mode, err := claudePermissionMode(p.thread)
	if err != nil {
		return err
	}
	// A throwaway fork reads the parent without writing to it, even while the
	// parent's own process is running a Turn. Asking only, it creates no file.
	args := []string{"--resume", parent.ResumeCursor.ThreadID, "--fork-session", "--session-id", uuid.NewString()}
	process, err := p.service.startClaudeProcess(ctx, p.thread, p.config, p.worktree, p.env, p.selection.Model, mode, args)
	if err != nil {
		return err
	}
	defer process.close()
	abort := context.AfterFunc(ctx, func() { go process.close() })
	defer abort()
	if err = p.started(); err != nil {
		return err
	}
	response, err := process.control(ctx, map[string]any{"subtype": "side_question", "question": strings.TrimSpace(p.execution.input.Content), "history": history})
	if err != nil {
		if strings.Contains(err.Error(), "not supported") || strings.Contains(err.Error(), "unsupported") {
			return sshPromptError("CHAT_SIDE_UNSUPPORTED", "This Claude Code can't answer side questions yet. Update Claude Code, then try again.")
		}
		return err
	}
	answer := strings.TrimSpace(chatProviderString(response, "response"))
	if answer == "" {
		return errors.New("Claude Code returned no answer to the side question")
	}
	if err = p.emit("item/completed", map[string]any{"item": map[string]string{"id": uuid.NewString(), "type": "agentMessage", "text": answer}}, ""); err != nil {
		return err
	}
	return p.complete("completed")
}

// sideQuestionHistory pairs the side chat's earlier questions with their
// answers, newest last, leaving out the question being asked.
func (s *SQLiteStorage) sideQuestionHistory(thread, current string) ([]map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT snapshot_json FROM chat_messages WHERE thread_id=?
		ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER), created_at`, thread)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	history := []map[string]string{}
	question := ""
	for rows.Next() {
		var raw string
		var m c.ChatMessage
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal([]byte(raw), &m)
		}
		if err != nil {
			return nil, err
		}
		switch {
		case m.ID == current:
		case m.Role == "user":
			question = strings.TrimSpace(m.Content)
		case m.Role == "assistant" && m.Stream == "assistant" && question != "" && strings.TrimSpace(m.Content) != "":
			history = append(history, map[string]string{"question": question, "response": strings.TrimSpace(m.Content)})
			question = ""
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(history) > sideQuestionHistoryLimit {
		history = history[len(history)-sideQuestionHistoryLimit:]
	}
	return history, nil
}
