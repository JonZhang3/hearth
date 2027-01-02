package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/google/uuid"
)

func managedAgent(parent string, t c.ChatThread) c.ChatAgent {
	status := t.Status
	if status == "idle" && t.LatestTurn != nil && t.LatestTurn.State == "done" {
		status = "completed"
	}
	if queue := t.MessageQueue; t.Status != "running" && queue != nil && !queue.Paused && len(queue.Items) > 0 {
		status = "pending"
	}
	a := c.ChatAgent{ID: t.ID, Kind: "managed", Profile: visibleProfile(t.Profile), WorktreeID: t.WorktreeID, ParentThreadID: parent, ThreadID: &t.ID, Title: t.Title, Status: status, ProviderInstanceID: t.ProviderInstanceID, ModelID: t.ModelID, DetailMode: "chat-thread", CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
	if t.ParentThreadID != nil && *t.ParentThreadID != parent {
		a.ParentAgentID = t.ParentThreadID
	}
	if latest := t.LatestTurn; latest != nil {
		run := c.ChatAgentRun{TurnID: latest.TurnID}
		if t.AgentRun != nil && t.AgentRun.TurnID == latest.TurnID {
			run = *t.AgentRun
		}
		run.StartedAt, run.CompletedAt = latest.StartedAt, latest.CompletedAt
		a.Run = &run
	}
	return a
}

// visibleProfile is a child's role without its instructions, which only the child
// reads.
func visibleProfile(profile *c.AgentProfile) *c.AgentProfile {
	if profile == nil {
		return nil
	}
	return &c.AgentProfile{ID: profile.ID, Name: profile.Name, Avatar: profile.Avatar}
}

// agentDoingLocked returns the latest tool call of a child at work, or nil. It
// keeps only what names the call.
func (s *SQLiteStorage) agentDoingLocked(id, turn string) (*c.ChatActivity, error) {
	var raw string
	// The + keeps SQLite from collecting and sorting every tool call by kind: the
	// newest rows come first in the index by ordinal.
	err := s.conn.QueryRowContext(context.Background(), `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND +json_extract(snapshot_json,'$.kind')='tool'
		AND json_extract(snapshot_json,'$.logicalTurnId')=? ORDER BY CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) DESC LIMIT 1`, id, turn).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var call c.ChatActivity
	if err == nil {
		err = json.Unmarshal([]byte(raw), &call)
	}
	if err != nil {
		return nil, err
	}
	doing := &c.ChatActivity{ID: call.ID, ThreadID: call.ThreadID, TurnID: call.TurnID, Kind: call.Kind, EventType: call.EventType, BrowserTool: call.BrowserTool,
		Status: "running", Title: shortChatToolCommand(call.Title), Payload: shortToolValues(call.Payload), CreatedAt: call.CreatedAt, UpdatedAt: call.UpdatedAt}
	if tool := call.Tool; tool != nil {
		doing.Tool = &c.ChatToolPresentation{Action: tool.Action, Actions: tool.Actions}
		for i := range doing.Tool.Actions {
			doing.Tool.Actions[i].Command = shortChatToolCommand(doing.Tool.Actions[i].Command)
		}
		for _, change := range tool.Changes {
			doing.Tool.Changes = append(doing.Tool.Changes, c.ChatToolChange{Path: change.Path})
		}
	}
	return doing, nil
}

// shortToolValues keeps the short texts of a tool call, such as its path or
// query, and leaves out its larger input and output.
func shortToolValues(values map[string]any) map[string]any {
	short := map[string]any{}
	for key, value := range values {
		switch value := value.(type) {
		case string:
			if len(value) <= 500 {
				short[key] = value
			}
		case map[string]any:
			short[key] = shortToolValues(value)
		}
	}
	return short
}

// Resolve descendants through persisted parent edges. UNION also stops on
// malformed cyclic legacy data. A forked user Chat is not a managed child.
func (s *SQLiteStorage) chatAgentsLocked(parent string) ([]c.ChatAgent, error) {
	rows, err := s.conn.QueryContext(context.Background(), `WITH RECURSIVE children(id) AS (
	SELECT thread_id FROM chat_threads WHERE json_extract(snapshot_json,'$.parentThreadId')=? AND json_extract(snapshot_json,'$.createdBy')='agent' AND json_extract(snapshot_json,'$.archivedAt') IS NULL
	UNION SELECT t.thread_id FROM chat_threads t JOIN children c ON json_extract(t.snapshot_json,'$.parentThreadId')=c.id WHERE json_extract(t.snapshot_json,'$.createdBy')='agent' AND json_extract(t.snapshot_json,'$.archivedAt') IS NULL)
	SELECT 'managed',t.snapshot_json,t.created_at FROM (SELECT thread_id,`+chatSQL(chatThreadJSON, "chat_threads")+` AS snapshot_json,json_extract(snapshot_json,'$.createdAt') AS created_at FROM chat_threads) t JOIN children c ON c.id=t.thread_id WHERE t.thread_id!=?
	UNION ALL SELECT 'provider',snapshot_json,created_at FROM chat_provider_agents WHERE parent_thread_id=? ORDER BY 3,2`, parent, parent, parent)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []c.ChatAgent{}
	for rows.Next() {
		var kind, raw, stamp string
		if err := rows.Scan(&kind, &raw, &stamp); err != nil {
			return nil, err
		}
		var a c.ChatAgent
		if kind == "managed" {
			var t c.ChatThread
			if err := json.Unmarshal([]byte(raw), &t); err != nil {
				return nil, err
			}
			a = managedAgent(parent, t)
		} else {
			if err := json.Unmarshal([]byte(raw), &a); err != nil {
				return nil, err
			}
			if a.ParentThreadID != parent || a.Kind != "provider" {
				return nil, errors.New("Invalid Provider agent ownership")
			}
			a.ThreadID = nil
		}
		out = append(out, a)
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Kind != "managed" {
			continue
		}
		// The task the child is at, or was at last, tells the parent's record that
		// the child's current state belongs to.
		err := s.conn.QueryRowContext(context.Background(), `SELECT command_id FROM chat_agent_commands WHERE thread_id=? AND kind='task'
			ORDER BY status='pending',updated_at DESC,rowid DESC LIMIT 1`, out[i].ID).Scan(&out[i].AgentRunID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if out[i].Status != "running" {
			continue
		}
		requests, err := s.pendingInteractionsLocked(out[i].ID)
		if err != nil {
			return nil, err
		}
		if len(requests) > 0 {
			out[i].Status, out[i].Request, out[i].Requests = "waiting", &requests[0], len(requests)
			continue
		}
		if out[i].Run == nil {
			continue
		}
		if out[i].Run.Doing, err = s.agentDoingLocked(out[i].ID, out[i].Run.TurnID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// agentLimit is how many children of one Chat may work at a time, those of its
// children included, so that agents cannot multiply without end.
const agentLimit = 8

// checkAgentLimitLocked refuses more work once a Chat's children are as many as
// may work at a time. id is the child to get the work, empty for a new one.
func (s *SQLiteStorage) checkAgentLimitLocked(parent, id string) error {
	// Count from the Chat the user started, whose children may have their own.
	started, err := s.startedChatLocked(parent)
	if err != nil {
		return err
	}
	agents, err := s.chatAgentsLocked(started.ID)
	if err != nil {
		return err
	}
	working := 0
	for _, a := range agents {
		if a.Kind == "managed" && slices.Contains([]string{"pending", "running", "waiting"}, a.Status) {
			if a.ID == id {
				return nil
			}
			working++
		}
	}
	if working >= agentLimit {
		return fmt.Errorf("%d agents already work for this chat, which is the most at a time. Wait for one to report, or do the task yourself", working)
	}
	return nil
}

type chatAgentRequest struct {
	SubscriptionID                                           string
	Direction, Cursor                                        string
	Limit                                                    int
	ParentThreadID, ThreadID, AgentID, Title, Prompt, Action string
	ProviderInstanceID, ModelID                              *string
	ModelOptions                                             map[string]any
	// Profile is the role the child works as, whose model is the one above.
	Profile *c.AgentProfile
	// WorktreeID is the child's own Worktree, made for it just before. Empty
	// lets it share its parent's.
	WorktreeID string
	// Confirmed tells that the user agreed to an agent whose permissions don't
	// match the parent's.
	Confirmed bool
	// opens is run with the creation of the child, for the Turn that waits for it.
	opens func(parent *c.ChatThread, write *chatWrite, child string) error
}

func (s *ChatService) handleAgent(ctx context.Context, req c.Request) (any, error) {
	var q chatAgentRequest
	if err := json.Unmarshal(req.Params, &q); err != nil {
		return nil, err
	}
	if q.ParentThreadID == "" {
		return nil, errors.New("Parent Chat required")
	}
	if req.Method == "chat.agents.unwatch" {
		return nil, s.watchAgent(q, c.ChatAgent{}, true)
	}
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	parent, err := s.storage.ReadChatSnapshot(q.ParentThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	if parent.Thread.ArchivedAt != nil || len(parent.Thread.ArchiveOperation) > 0 && string(parent.Thread.ArchiveOperation) != "null" {
		return nil, errors.New("Restore the parent Chat before opening its agents")
	}
	switch req.Method {
	case "chat.agents.list":
		return slices.DeleteFunc(slices.Clone(parent.Agents), func(a c.ChatAgent) bool { return a.Kind != "managed" }), nil
	case "chat.agents.create":
		return s.createAgent(ctx, parent.Thread, q, req.ID)
	}
	id := q.ThreadID
	if req.Method == "chat.agents.read" || req.Method == "chat.agents.watch" {
		id = q.AgentID
	}
	index := slices.IndexFunc(parent.Agents, func(a c.ChatAgent) bool { return a.ID == id })
	if index < 0 && (req.Method == "chat.agents.read" || req.Method == "chat.agents.watch") {
		// A detached agent has a new owner. Its historical card can expose only
		// information already persisted in this parent's conversation.
		var raw []byte
		s.storage.mu.Lock()
		err := s.storage.conn.QueryRowContext(ctx, `SELECT json_extract(snapshot_json,'$.payload.agent') FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')='chat.agent.execution' AND json_extract(snapshot_json,'$.payload.agent.id')=? ORDER BY updated_at DESC LIMIT 1`, q.ParentThreadID, id).Scan(&raw)
		s.storage.mu.Unlock()
		if err == nil {
			var a c.ChatAgent
			if err = json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if a.ParentThreadID == q.ParentThreadID && a.ID == id {
				if req.Method == "chat.agents.watch" {
					return false, s.watchAgent(q, c.ChatAgent{}, true)
				}
				a.ThreadID = nil
				a.DetailMode = "provider-summary"
				a.Kind = "provider"
				return &c.ChatAgentDetail{Agent: a, Messages: []c.ChatMessage{}, Activities: []c.ChatActivity{}, SnapshotSequence: parent.SnapshotSequence}, nil
			}
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if index < 0 || slices.ContainsFunc(parent.Agents[index+1:], func(a c.ChatAgent) bool { return a.ID == id }) {
		return nil, errors.New("Agent does not belong to the selected Chat")
	}
	a := parent.Agents[index]
	if req.Method == "chat.agents.watch" {
		return true, s.watchAgent(q, a, false)
	}
	if req.Method == "chat.agents.read" {
		return s.agentDetail(ctx, a, parent.Agents, q)
	}
	if a.Kind != "managed" || a.ThreadID == nil {
		return nil, errors.New("Provider agents are read-only")
	}
	switch req.Method {
	case "chat.agents.prompt":
		_, err := s.promptAgent(&parent.Thread, id, q.Prompt, req.ID)
		return map[string]string{"commandId": req.ID, "status": "queued"}, err
	case "chat.agents.action":
		switch q.Action {
		case "detach":
			err = s.storage.detachAgent(ctx, id)
		case "archive":
			err = s.stopAgentWork(ctx, id)
			if err == nil {
				_, err = s.Manage(ctx, c.ChatManageInput{ThreadID: id, Action: "archive"})
			}
			if err == nil {
				// The Worktree can stay: the user can still remove it.
				if failure := s.releaseAgentWorktree(ctx, id, a.WorktreeID); failure != nil {
					log.Printf("Agent worktree: %v", failure)
				}
			}
		case "cancel":
			err = s.cancelAgent(ctx, id)
		default:
			return nil, errors.New("Unknown agent action")
		}
		if err != nil {
			return nil, err
		}
		child, err := s.publish(id)
		if err != nil {
			return nil, err
		}
		_, err = s.publish(q.ParentThreadID)
		// The parent's Turn may have waited only for this child.
		s.mu.Lock()
		s.continueAgentTurnLocked(q.ParentThreadID)
		s.mu.Unlock()
		return managedAgent(q.ParentThreadID, child.Thread), err
	}
	return nil, errors.New("Unknown agent request")
}

// detachAgent makes a child a Chat of the user's, listed with the others. Its own
// children go with it.
func (s *SQLiteStorage) detachAgent(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transaction(func() error {
		thread, err := s.chatThreadLocked(id)
		if err != nil {
			return err
		}
		thread.ParentThreadID, thread.CreatedBy, thread.UpdatedAt = nil, "user", chatNow()
		if _, err := s.writeChatThreadLocked(thread); err != nil {
			return err
		}
		return s.rehomeChatThreadsLocked(ctx, id)
	})
}

// promptAgent sends the child another task, or what changes about the one it works on:
// that reaches a child at work at once. The parent's current Turn owns it, so the
// child's result continues that Turn.
func (s *ChatService) promptAgent(parent *c.ChatThread, id, prompt, command string) (*c.ChatTurnStartResult, error) {
	if command == "" {
		command = uuid.NewString()
	}
	input := c.ChatSendInput{ThreadID: id, Content: prompt, CommandID: command, MessageID: uuid.NewString(), CreatedAt: chatNow(), Mode: c.ChatSendQueue}
	var raw []byte
	owner := chatOwnerTurn(parent)
	s.storage.mu.Lock()
	err := s.storage.conn.QueryRowContext(context.Background(), "SELECT original_json FROM chat_composer_submissions WHERE command_id=? AND thread_id=?", command, id).Scan(&raw)
	replay := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = s.storage.transaction(func() error {
			if err := s.storage.checkAgentLimitLocked(parent.ID, id); err != nil {
				return err
			}
			return s.storage.recordAgentTaskLocked(parent.ID, id, command, strings.TrimSpace(prompt), owner)
		})
	}
	s.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if replay {
		if err = json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		if input.Content != strings.TrimSpace(prompt) {
			return nil, errors.New("Conflicting agent command")
		}
		return s.StartTurn(input)
	}
	var result *c.ChatTurnStartResult
	if input.Mode, err = s.agentSendMode(*parent, id); err == nil {
		err = s.followParentPlan(*parent, id)
	}
	if err == nil {
		var child *c.ChatThreadSnapshot
		if child, err = s.storage.ReadChatSnapshot(id, 1, nil); err == nil {
			input.Document, err = s.agentDocument(parent.ID, id, child.Thread.ProviderInstanceID, child.Thread.ModelID)
		}
	}
	if err == nil {
		result, err = s.StartTurn(input)
	}
	if err != nil {
		s.storage.mu.Lock()
		_, _ = s.storage.conn.ExecContext(context.Background(), `UPDATE chat_agent_commands SET status='canceled',updated_at=? WHERE command_id=? AND status='pending'`, chatNow(), command)
		s.storage.mu.Unlock()
		return nil, err
	}
	if owner == "" {
		return result, nil
	}
	child, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return result, err
	}
	err = s.storage.mutateChat(parent.ID, func(t *c.ChatThread, write *chatWrite) error {
		var tasks int
		if err := s.storage.conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM chat_agent_commands WHERE thread_id=? AND kind='task'`, id).Scan(&tasks); err != nil {
			return err
		}
		a := managedAgent(parent.ID, child.Thread)
		recordAgentActivity(t, write, a, command, owner, max(2, tasks))
		return nil
	})
	if err == nil {
		_, err = s.publish(parent.ID)
	}
	return result, err
}

// agentSendMode tells whether a message can go into the Turn a child is in. It waits
// for the next one if that Turn only plans and the parent no longer does, or the other
// way round, and behind messages that wait already, such as a first task not begun.
func (s *ChatService) agentSendMode(parent c.ChatThread, id string) (c.ChatSendMode, error) {
	snapshot, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return "", err
	}
	if snapshot.Thread.Status != "running" || snapshot.Thread.MessageQueue != nil && len(snapshot.Thread.MessageQueue.Items) > 0 {
		return c.ChatSendQueue, nil
	}
	if parent, err = runningChatConfiguration(parent); err != nil {
		return "", err
	}
	child, err := runningChatConfiguration(snapshot.Thread)
	if err != nil || cmp.Or(child.InteractionMode, "default") != cmp.Or(parent.InteractionMode, "default") {
		return c.ChatSendQueue, err
	}
	return c.ChatSendDirect, nil
}

// followParentPlan puts a child in the plan mode of the parent's Turn or takes
// it out, so that it neither changes files while its parent plans nor only plans
// when it should carry the plan out.
func (s *ChatService) followParentPlan(parent c.ChatThread, id string) error {
	parent, err := runningChatConfiguration(parent)
	if err != nil {
		return err
	}
	child, err := s.storage.ReadChatSnapshot(id, 1, nil)
	mode := cmp.Or(parent.InteractionMode, "default")
	if err != nil || child.Thread.InteractionMode == mode {
		return err
	}
	if instance := child.Thread.ProviderInstanceID; mode == "plan" && s.registry != nil && instance != nil {
		if snapshot := s.registry.Snapshot(*instance); snapshot == nil || snapshot.SupportsPlan == nil || !*snapshot.SupportsPlan {
			return errors.New("This chat is planning, and the agent has no plan mode. Give it the task once the plan is done")
		}
	}
	return s.storage.mutateChat(id, func(t *c.ChatThread, _ *chatWrite) error {
		t.InteractionMode = mode
		return nil
	})
}

func (s *ChatService) createAgent(ctx context.Context, parent c.ChatThread, q chatAgentRequest, command string) (c.ChatAgent, error) {
	var empty c.ChatAgent
	title, prompt := strings.TrimSpace(q.Title), strings.TrimSpace(q.Prompt)
	if title == "" || utf8.RuneCountInString(title) > 160 || prompt == "" || core.ChatMessageTooLong(prompt) {
		return empty, errors.New("An agent requires a title and a task")
	}
	worktree := cmp.Or(q.WorktreeID, parent.WorktreeID)
	b, err := s.storage.ResolveWorktreeBinding(worktree)
	if err != nil {
		return empty, err
	}
	if b == nil || b.Host.Kind != "local" {
		return empty, errors.New("Agent requires a local Worktree")
	}
	if worktree != parent.WorktreeID {
		if shared, err := s.storage.ResolveWorktreeBinding(parent.WorktreeID); err != nil || shared == nil || shared.ProjectID != b.ProjectID {
			return empty, cmp.Or(err, errors.New("The agent's Worktree belongs to another Project"))
		}
	}
	if parent, err = runningChatConfiguration(parent); err != nil {
		return empty, err
	}
	provider, model, options, account := parent.ProviderInstanceID, parent.ModelID, parent.ModelOptions, parent.ProviderAccountID
	if (q.ProviderInstanceID == nil) != (q.ModelID == nil) {
		return empty, errors.New("Select a Provider and model together")
	}
	if q.ProviderInstanceID != nil {
		provider, model, options = q.ProviderInstanceID, q.ModelID, q.ModelOptions
		if parent.ProviderInstanceID == nil || *provider != *parent.ProviderInstanceID {
			account = nil
		}
	}
	if provider == nil || model == nil {
		return empty, errors.New("Select a Provider and model for the agent")
	}
	session, err := s.storage.readChatNativeSession(parent.ID)
	if err != nil {
		return empty, err
	}
	if session != nil && session.ProviderInstanceID == *provider {
		account = session.ProviderAccountID
	}
	permission := agentPermission{mode: parent.RuntimeMode, auto: parent.AutoAcceptPermissions}
	if s.registry != nil {
		view, err := s.registry.Capture()
		if err != nil {
			return empty, err
		}
		if !view.KnownSelection(c.ModelSelection{InstanceID: *provider, Model: *model, Options: options}, true) {
			return empty, sshPromptError("PROVIDER_MODEL_UNAVAILABLE", "The selected model is unavailable.")
		}
		target := view.find(*provider)
		if parent.InteractionMode == "plan" && (target.Snapshot.SupportsPlan == nil || !*target.Snapshot.SupportsPlan) {
			return empty, fmt.Errorf("This chat is planning, and %s has no plan mode. Choose another agent or do the task yourself", target.agentName())
		}
		var from *c.ProviderSnapshot
		if parent.ProviderInstanceID != nil {
			if entry := view.find(*parent.ProviderInstanceID); entry != nil {
				from = entry.Snapshot
			}
		}
		permission = childPermission(parent, from, target.Snapshot)
		if !permission.fits && !q.Confirmed {
			return empty, fmt.Errorf("The user has to agree before %s works for this chat", target.agentName())
		}
	}
	if options == nil {
		options = map[string]any{}
	}
	stamp := chatNow()
	if command == "" {
		command = uuid.NewString()
	}
	childID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("hearth/agent/"+parent.ID+"/"+command)).String()
	document, err := s.agentDocument(parent.ID, childID, provider, model)
	if err != nil {
		return empty, err
	}
	thread := c.ChatThread{ID: childID, WorktreeID: worktree, ParentThreadID: &parent.ID, CreatedBy: "agent", ManualTitle: true, Title: title, Profile: q.Profile, ProviderInstanceID: provider, ModelID: model, ModelOptions: options, ProviderAccountID: account, RuntimeMode: permission.mode, InteractionMode: cmp.Or(parent.InteractionMode, "default"), AutoAcceptPermissions: permission.auto, Status: "idle", CreatedAt: stamp, UpdatedAt: stamp, NextOrdinal: 1, MessageQueue: &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: command, MessageID: uuid.NewString(), Content: prompt, Document: document, CreatedAt: stamp}}}}
	raw, err := json.Marshal(thread)
	if err != nil {
		return empty, err
	}
	err = s.storage.mutateChat(parent.ID, func(current *c.ChatThread, write *chatWrite) error {
		if current.ArchivedAt != nil {
			return errors.New("Parent Chat unavailable")
		}
		var existing string
		err := s.storage.conn.QueryRowContext(ctx, "SELECT snapshot_json FROM chat_threads WHERE thread_id=?", childID).Scan(&existing)
		if err == nil {
			var prior c.ChatThread
			if err = json.Unmarshal([]byte(existing), &prior); err != nil {
				return err
			}
			if prior.CreatedBy != "agent" || prior.ParentThreadID == nil || *prior.ParentThreadID != parent.ID || prior.ArchivedAt != nil {
				return errors.New("Agent command already consumed")
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := s.storage.checkAgentLimitLocked(parent.ID, ""); err != nil {
			return err
		}
		if q.opens != nil {
			if err := q.opens(current, write, childID); err != nil {
				return err
			}
		}
		err = s.storage.insertChatThreadLocked(ctx, &thread, string(raw), stamp)
		if err != nil {
			return err
		}
		owner := chatOwnerTurn(current)
		if err := s.storage.recordAgentTaskLocked(parent.ID, childID, command, prompt, owner); err != nil {
			return err
		}
		a := managedAgent(parent.ID, thread)
		if owner != "" {
			a.OriginTurnID = &owner
		}
		recordAgentActivity(current, write, a, command, owner, 1)
		return nil
	})
	if err != nil {
		s.discardAgentAttachments(childID)
		return empty, err
	}
	s.mu.Lock()
	s.dispatchQueuedLocked(thread.ID, false)
	s.mu.Unlock()
	snap, err := s.publish(parent.ID)
	if err != nil {
		return empty, err
	}
	for _, a := range snap.Agents {
		if a.ID == thread.ID {
			return a, nil
		}
	}
	return empty, errors.New("Child Chat unavailable")
}

func (s *ChatService) agentDetail(ctx context.Context, a c.ChatAgent, agents []c.ChatAgent, q chatAgentRequest) (*c.ChatAgentDetail, error) {
	d := &c.ChatAgentDetail{Agent: a, Messages: []c.ChatMessage{}, Activities: []c.ChatActivity{}, Children: []c.ChatAgent{}}
	for i := range agents {
		child := agents[i]
		if child.ParentAgentID != nil && *child.ParentAgentID == a.ID {
			d.Children = append(d.Children, child)
		}
		if a.ParentAgentID != nil && child.ID == *a.ParentAgentID {
			d.ParentAgent = &child
		}
	}
	if a.Kind == "managed" {
		s.storage.mu.Lock()
		children, err := s.storage.chatAgentsLocked(a.ID)
		s.storage.mu.Unlock()
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.Kind == "provider" && child.ParentAgentID == nil {
				d.Children = append(d.Children, child)
			}
		}
	}
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 500 {
		return nil, errors.New("Invalid agent page size")
	}
	scope := "thread_id=?"
	args := []any{a.ID}
	prefix := "chat_"
	source := a.ID
	if a.Kind == "provider" {
		prefix = "chat_provider_agent_"
		scope = "parent_thread_id=? AND agent_id=?"
		args = []any{a.ParentThreadID, a.ID}
		source = a.ParentThreadID
	}
	statement := fmt.Sprintf(`SELECT CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER) ord,'m'||message_id ident,snapshot_json FROM %smessages WHERE %s UNION ALL SELECT CAST(json_extract(snapshot_json,'$.ordinal') AS INTEGER),'a'||activity_id,snapshot_json FROM %sactivities WHERE %s`, prefix, scope, prefix, scope)
	args = append(slices.Clone(args), args...)
	order := "DESC"
	where := ""
	var cursor struct {
		Ordinal int
		ID      string
	}
	switch q.Direction {
	case "", "tail":
	case "before", "after":
		raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		if err != nil || len(raw) > 2048 || json.Unmarshal(raw, &cursor) != nil || cursor.ID == "" {
			return nil, errors.New("Invalid agent page cursor")
		}
		op := "<"
		if q.Direction == "after" {
			op = ">"
			order = "ASC"
		}
		where = "WHERE (ord,ident)" + op + "(?,?)"
		args = append(args, cursor.Ordinal, cursor.ID)
	default:
		return nil, errors.New("Invalid agent page direction")
	}
	args = append(args, limit+1)
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	if err := s.storage.conn.QueryRowContext(ctx, chatRevisionOf, source).Scan(&d.SnapshotSequence); err != nil {
		return nil, err
	}
	rows, err := s.storage.conn.QueryContext(ctx, "SELECT ord,ident,snapshot_json FROM ("+statement+") "+where+" ORDER BY ord "+order+",ident "+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type row struct {
		ordinal int
		id      string
		raw     []byte
	}
	var page []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ordinal, &r.id, &r.raw); err != nil {
			return nil, err
		}
		page = append(page, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	more := len(page) > limit
	if more {
		page = page[:limit]
	}
	if order == "DESC" {
		slices.Reverse(page)
		d.Page.HasOlder = more
		d.Page.HasNewer = q.Direction == "before"
	} else {
		d.Page.HasOlder = true
		d.Page.HasNewer = more
	}
	for i, r := range page {
		if i == 0 || i == len(page)-1 {
			cursor.Ordinal, cursor.ID = r.ordinal, r.id
			raw, _ := json.Marshal(cursor)
			token := base64.RawURLEncoding.EncodeToString(raw)
			if i == 0 {
				d.Page.StartCursor = &token
			}
			if i == len(page)-1 {
				d.Page.EndCursor = &token
			}
		}
		if r.id[0] == 'm' {
			var m c.ChatMessage
			if err = json.Unmarshal(r.raw, &m); err != nil {
				return nil, err
			}
			d.Messages = append(d.Messages, m)
		} else {
			var a c.ChatActivity
			if err = json.Unmarshal(r.raw, &a); err != nil {
				return nil, err
			}
			// A managed Agent's row is read back whole from its own Chat.
			if s.omitToolOutput && prefix == "chat_" && len(r.raw) > chatToolOutputInline {
				omitChatToolOutput(&a)
			}
			d.Activities = append(d.Activities, a)
		}
	}
	return d, nil
}

// Keep a durable link at the turn that started or continued the child, even
// when the child is renamed or detached.
// round counts the child's tasks from 1.
func recordAgentActivity(t *c.ChatThread, write *chatWrite, a c.ChatAgent, run, turn string, round int) {
	write.Activities = append(write.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: t.ID, TurnID: turn, LogicalTurnID: turn, Ordinal: t.NextOrdinal, Kind: "status", EventType: "chat.agent.execution", Status: "done", Title: a.Title, Payload: map[string]any{"runId": run, "agent": a, "continued": round > 1, "round": round}, CreatedAt: a.UpdatedAt, UpdatedAt: a.UpdatedAt})
	t.NextOrdinal++
}

func (s *ChatService) notifyAgentParent(id, turn string) error {
	child, err := s.storage.ReadChatSnapshot(id, 1, nil)
	if err != nil {
		return err
	}
	t := child.Thread
	if t.CreatedBy != "agent" || t.ParentThreadID == nil || t.ArchivedAt != nil || t.LatestTurn == nil || t.LatestTurn.TurnID != turn || t.LatestTurn.State == "running" {
		return nil
	}
	parent := *t.ParentThreadID
	if _, err = s.publish(parent); err != nil {
		return err
	}
	s.continueAgentTurnLocked(parent)
	return nil
}

// stopAgentWork stops the child's Turn and drops the tasks waiting in its queue.
func (s *ChatService) stopAgentWork(ctx context.Context, id string) error {
	err := s.storage.mutateChat(id, func(t *c.ChatThread, _ *chatWrite) error {
		if queue := t.MessageQueue; queue != nil {
			for _, item := range queue.Items {
				for i := range t.ComposerSubmissions {
					if t.ComposerSubmissions[i].CommandID == item.CommandID {
						t.ComposerSubmissions[i].Status = "cancelled"
						t.ComposerSubmissions[i].Recovery = "retained"
					}
				}
			}
			t.MessageQueue = nil
		}
		return nil
	})
	if err == nil {
		err = s.Interrupt(ctx, id)
	}
	return err
}

func (s *ChatService) cancelAgent(ctx context.Context, id string) error {
	if err := s.stopAgentWork(ctx, id); err != nil {
		return err
	}
	if err := s.storage.mutateChat(id, func(t *c.ChatThread, _ *chatWrite) error { t.Status = "interrupted"; return nil }); err != nil {
		return err
	}
	_, err := s.publish(id)
	return err
}
