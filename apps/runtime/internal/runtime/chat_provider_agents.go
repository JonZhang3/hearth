package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// Adapters announce a child before routing its transcript. An unrelated
// Provider session must never become visible merely by emitting messages.
type providerAgentUpdate struct {
	toolID, toolTitle, toolStatus                         string
	toolPayload                                           map[string]any
	id, parent, title, description, status, progress, run string
	messageID, role, body, stream                         string
	delta, announce, transcript                           bool
}

func (s *ChatService) projectAgent(e *chatExecution, provider string, u providerAgentUpdate) error {
	if u.id == "" {
		return nil
	}
	root := e.input.ThreadID
	if e.providerAgents == nil {
		e.providerAgents = map[string]bool{}
	}
	if !u.announce && !e.providerAgents[u.id] {
		return nil
	}
	var status string
	err := s.storage.mutateChat(root, func(t *c.ChatThread, write *chatWrite) error {
		if !u.transcript && (t.LatestTurn == nil || t.LatestTurn.TurnID != e.logicalTurn) {
			return errors.New("Child event belongs to an inactive turn")
		}
		ctx := context.Background()
		now := chatNow()
		var raw []byte
		err := s.storage.conn.QueryRowContext(ctx, "SELECT snapshot_json FROM chat_provider_agents WHERE parent_thread_id=? AND agent_id=?", root, u.id).Scan(&raw)
		var a c.ChatAgent
		newAgent := errors.Is(err, sql.ErrNoRows)
		if err == nil {
			if err = json.Unmarshal(raw, &a); err != nil {
				return err
			}
		} else if newAgent {
			a = c.ChatAgent{ID: u.id, Kind: "provider", ParentThreadID: root, WorktreeID: t.WorktreeID, OriginTurnID: &e.logicalTurn, Title: "Agent", Status: "running", DetailMode: "provider-timeline", ProviderKind: &provider, ProviderInstanceID: t.ProviderInstanceID, ModelID: t.ModelID, CreatedAt: now}
		} else {
			return err
		}
		if u.transcript {
			// A group's first step can arrive after its parent turn ends. Only its
			// persisted parent can authorize creating that step on an old turn.
			if newAgent {
				if !u.announce || u.parent == "" {
					return errors.New("Pi transcript has no announced child")
				}
				var parentTurn string
				err = s.storage.conn.QueryRowContext(ctx, `SELECT json_extract(snapshot_json,'$.originTurnId')
					FROM chat_provider_agents WHERE parent_thread_id=? AND agent_id=?
					AND json_extract(snapshot_json,'$.providerKind')='pi'`, root, u.parent).Scan(&parentTurn)
				if err != nil || parentTurn != e.logicalTurn {
					return errors.New("Pi step no longer belongs to its parent run")
				}
			}
			if t.ArchivedAt != nil || a.Kind != "provider" || a.ProviderKind == nil || *a.ProviderKind != provider ||
				a.OriginTurnID == nil || *a.OriginTurnID != e.logicalTurn {
				return errors.New("Pi transcript no longer belongs to this child run")
			}
		}
		previous := a
		if u.parent != "" {
			a.ParentAgentID = &u.parent
		}
		if u.title != "" {
			a.Title = u.title
		}
		if u.description != "" {
			a.Description = u.description
		}
		if u.progress != "" {
			a.Progress = u.progress
		}
		if u.run != "" && a.AgentRunID != u.run {
			a.OriginTurnID = &e.logicalTurn
			a.AgentRunID = u.run
			a.Status = "running"
		}
		if u.status != "" && (provider != "pi" || !piTerminalStatus(a.Status)) {
			a.Status = u.status
		}
		a.UpdatedAt = now
		if newAgent || a.Title != previous.Title || a.Description != previous.Description || a.Progress != previous.Progress ||
			a.Status != previous.Status || a.AgentRunID != previous.AgentRunID || u.parent != "" {
			run := a.AgentRunID
			if run == "" {
				run = a.ID
			}
			// Older databases use random activity IDs. Match the persisted run so
			// replay keeps its original timeline position as well as its identity.
			var card c.ChatActivity
			var stored []byte
			err = s.storage.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')='chat.agent.execution' AND json_extract(snapshot_json,'$.payload.agent.id')=? AND json_extract(snapshot_json,'$.payload.runId')=? LIMIT 1`, root, a.ID, run).Scan(&stored)
			if err == nil {
				if u.run != "" && previous.AgentRunID != "" && previous.AgentRunID != u.run {
					return nil
				}
				if err = json.Unmarshal(stored, &card); err != nil {
					return err
				}
			} else if errors.Is(err, sql.ErrNoRows) {
				turn := e.logicalTurn
				if a.OriginTurnID != nil {
					turn = *a.OriginTurnID
				}
				card = c.ChatActivity{ID: uuid.NewString(), ThreadID: root, TurnID: turn, LogicalTurnID: turn, Ordinal: t.NextOrdinal, Kind: "status", EventType: "chat.agent.execution", CreatedAt: now, Payload: map[string]any{"runId": run, "continued": !newAgent}}
				t.NextOrdinal++
			} else {
				return err
			}
			showAgentRun(&card, a, now)
			write.Activities = append(write.Activities, card)
		}
		status = a.Status
		raw, err = json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = s.storage.conn.ExecContext(ctx, `INSERT INTO chat_provider_agents(parent_thread_id,agent_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(parent_thread_id,agent_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, root, u.id, string(raw), a.CreatedAt, now)
		if err == nil && u.toolID != "" {
			return s.storeAgentTool(t, e.logicalTurn, u, now)
		}
		if err != nil || u.messageID == "" {
			return err
		}
		m := c.ChatMessage{ID: u.messageID, ThreadID: root, ItemID: u.messageID, TurnID: e.logicalTurn, Role: u.role, Stream: u.stream, Status: "done", CreatedAt: now, UpdatedAt: now, Source: "user"}
		if m.Role == "" {
			m.Role = "assistant"
		}
		if m.Stream == "" {
			m.Stream = "assistant"
		}
		err = s.storage.conn.QueryRowContext(ctx, "SELECT snapshot_json FROM chat_provider_agent_messages WHERE parent_thread_id=? AND agent_id=? AND message_id=?", root, u.id, u.messageID).Scan(&raw)
		if err == nil {
			if err = json.Unmarshal(raw, &m); err != nil {
				return err
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			// OpenCode deltas inherit the role and stream of their previously announced part.
			if provider == "opencode" && u.delta {
				return nil
			}
			m.Ordinal = t.NextOrdinal
			t.NextOrdinal++
		} else {
			return err
		}
		if u.delta {
			m.Content += u.body
			m.Status = "streaming"
		} else {
			if provider == "opencode" || u.body != "" || m.Status != "streaming" {
				m.Content = u.body
			}
			m.Status = "done"
		}
		m.UpdatedAt = now
		raw, err = json.Marshal(m)
		if err != nil {
			return err
		}
		_, err = s.storage.conn.ExecContext(ctx, `INSERT INTO chat_provider_agent_messages(parent_thread_id,agent_id,message_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?,?) ON CONFLICT(parent_thread_id,agent_id,message_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, root, u.id, u.messageID, string(raw), m.CreatedAt, now)
		return err
	})
	if err != nil {
		return err
	}
	e.providerAgents[u.id] = true
	if provider == "pi" && status != "" {
		if !piTerminalStatus(status) {
			delete(e.piTerminalAt, u.id)
		} else if e.piTerminalAt[u.id].IsZero() {
			if e.piTerminalAt == nil {
				e.piTerminalAt = make(map[string]time.Time)
			}
			e.piTerminalAt[u.id] = time.Now()
		}
	}
	_, err = s.publish(root)
	return err
}

// showAgentRun brings the row of a sub-agent's run in the Chat up to date.
func showAgentRun(card *c.ChatActivity, a c.ChatAgent, now string) {
	card.Title, card.UpdatedAt, card.Payload["agent"] = a.Title, now, a
	switch a.Status {
	case "pending", "running", "waiting":
		card.Status = "running"
	case "failed":
		card.Status = "failed"
	default:
		card.Status = "done"
	}
}

// settleAgentRun records the end of a Provider's sub-agent that no turn reads, and
// tells whether there was one. run is what the Provider names its run by, or the
// sub-agent's ID if it has no name. One that has ended already stays as it is.
func (s *SQLiteStorage) settleAgentRun(threadID, run, status, summary string) (bool, error) {
	err := s.mutateChat(threadID, func(_ *c.ChatThread, write *chatWrite) error {
		ctx, now := context.Background(), chatNow()
		var raw []byte
		err := s.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_provider_agents WHERE parent_thread_id=?
			AND COALESCE(NULLIF(json_extract(snapshot_json,'$.agentRunId'),''),agent_id)=? AND json_extract(snapshot_json,'$.status') IN ('pending','running','waiting')`, threadID, run).Scan(&raw)
		if err != nil {
			return err
		}
		var a c.ChatAgent
		if err = json.Unmarshal(raw, &a); err != nil {
			return err
		}
		a.Status, a.Progress, a.UpdatedAt = status, cmp.Or(summary, a.Progress), now
		if raw, err = json.Marshal(a); err != nil {
			return err
		}
		if _, err = s.conn.ExecContext(ctx, `UPDATE chat_provider_agents SET snapshot_json=?,updated_at=? WHERE parent_thread_id=? AND agent_id=?`, string(raw), now, threadID, a.ID); err != nil {
			return err
		}
		err = s.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')='chat.agent.execution'
			AND json_extract(snapshot_json,'$.payload.agent.id')=? AND json_extract(snapshot_json,'$.payload.runId')=?`, threadID, a.ID, run).Scan(&raw)
		if err != nil {
			return err
		}
		var card c.ChatActivity
		if err = json.Unmarshal(raw, &card); err != nil {
			return err
		}
		showAgentRun(&card, a, now)
		write.Activities = append(write.Activities, card)
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *ChatService) storeAgentTool(t *c.ChatThread, turn string, u providerAgentUpdate, now string) error {
	ctx := context.Background()
	var raw []byte
	err := s.storage.conn.QueryRowContext(ctx, "SELECT snapshot_json FROM chat_provider_agent_activities WHERE parent_thread_id=? AND agent_id=? AND activity_id=?", t.ID, u.id, u.toolID).Scan(&raw)
	a := c.ChatActivity{ThreadID: t.ID, TurnID: turn, LogicalTurnID: turn, ID: u.toolID, ToolCallID: u.toolID, Kind: "tool", EventType: "agent.tool", CreatedAt: now}
	if err == nil {
		if err = json.Unmarshal(raw, &a); err != nil {
			return err
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		a.Ordinal = t.NextOrdinal
		t.NextOrdinal++
	} else {
		return err
	}
	if u.toolTitle != "" {
		a.Title = u.toolTitle
	}
	if a.Title == "" {
		a.Title = "Tool"
	}
	a.UpdatedAt = now
	a.Status = u.toolStatus
	if a.Payload == nil {
		a.Payload = map[string]any{}
	}
	for k, v := range u.toolPayload {
		a.Payload[k] = v
	}
	raw, err = marshalChatActivity(a)
	if err != nil {
		return err
	}
	_, err = s.storage.conn.ExecContext(ctx, `INSERT INTO chat_provider_agent_activities(parent_thread_id,agent_id,activity_id,snapshot_json,created_at,updated_at) VALUES(?,?,?,?,?,?) ON CONFLICT(parent_thread_id,agent_id,activity_id) DO UPDATE SET snapshot_json=excluded.snapshot_json,updated_at=excluded.updated_at`, t.ID, u.id, u.toolID, string(raw), a.CreatedAt, now)
	return err
}

func agentStatus(status string) string {
	switch strings.ToLower(status) {
	case "completed", "done", "success":
		return "completed"
	case "failed", "error", "notfound":
		return "failed"
	case "shutdown", "stopped", "canceled", "interrupted":
		return "canceled"
	case "pending", "queued":
		return "pending"
	case "waiting":
		return "waiting"
	case "running", "busy", "in_progress", "background":
		return "running"
	}
	return ""
}

// codexAgentTitle names a child by its nickname or type, else by the last
// segment of its agent path, such as calculator_design in /root/calculator_design.
func codexAgentTitle(item map[string]any) string {
	if title := chatProviderString(item, "agentNickname", "agentType", "name"); title != "" {
		return title
	}
	if p := strings.TrimRight(chatProviderString(item, "agentPath"), "/"); p != "" {
		return p[strings.LastIndex(p, "/")+1:]
	}
	return ""
}

// codexAgentIDs lists the sub-agents Codex announced in a Chat.
func (s *SQLiteStorage) codexAgentIDs(thread string) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(context.Background(), `SELECT agent_id FROM chat_provider_agents WHERE parent_thread_id=? AND json_extract(snapshot_json,'$.providerKind')='codex'`, thread)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

func (s *ChatService) codexAgents(e *chatExecution, root, source, method, itemID, delta, turnStatus string, item map[string]any) error {
	if source != root && !e.providerAgents[source] {
		return nil
	}
	kind := chatProviderString(item, "type")
	if (method == "item/started" || method == "item/completed") && (kind == "collabAgentToolCall" || kind == "subAgentActivity") {
		ids, _ := item["receiverThreadIds"].([]any)
		if id := chatProviderString(item, "agentThreadId"); id != "" {
			ids = append(ids, id)
		}
		for _, v := range ids {
			id, _ := v.(string)
			if id == "" || id == root || id == source {
				continue
			}
			state := chatProviderObject(chatProviderObject(item, "agentsStates"), id)
			u := providerAgentUpdate{id: id, announce: true, title: codexAgentTitle(item), description: chatProviderString(item, "prompt", "description"), status: agentStatus(chatProviderString(state, "status")), progress: chatProviderString(state, "message")}
			if source != root {
				u.parent = source
			}
			if u.status == "" {
				u.status = agentStatus(chatProviderString(item, "kind"))
			}
			if item["tool"] == "spawnAgent" || item["tool"] == "sendInput" || item["tool"] == "resumeAgent" {
				u.run = itemID
			}
			if err := s.projectAgent(e, "codex", u); err != nil {
				return err
			}
		}
		return nil
	}
	if source == root {
		return nil
	}
	u := providerAgentUpdate{id: source}
	switch method {
	case "turn/completed":
		u.status = agentStatus(turnStatus)
	case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		u.messageID, u.body, u.delta = itemID, delta, true
		if strings.Contains(method, "reasoning") {
			u.stream = "reasoning"
		}
	case "item/started", "item/completed":
		if kind != "agentMessage" && kind != "reasoning" {
			if kind == "userMessage" || kind == "" || itemID == "" {
				return nil
			}
			u.toolID = itemID
			u.toolTitle = chatProviderString(item, "name", "tool", "type")
			u.toolStatus = "running"
			if method == "item/completed" {
				u.toolStatus = "done"
				if item["status"] == "failed" {
					u.toolStatus = "failed"
				}
			}
			u.toolPayload = item
			break
		}
		if method == "item/started" {
			return nil
		}
		u.messageID, u.body = itemID, chatProviderString(item, "text")
		if kind == "reasoning" {
			u.stream = "reasoning"
		}
	default:
		return nil
	}
	return s.projectAgent(e, "codex", u)
}

// forks tells whether a task Claude describes so runs a slash command of this
// turn's.
func (p *chatProviderTurn) claudeAgent(event map[string]any, aliases map[string]string, forks func(description string) bool) error {
	typ := chatProviderString(event, "type")
	sub := chatProviderString(event, "subtype")
	id := chatProviderString(event, "tool_use_id")
	task := chatProviderString(event, "task_id")
	if typ == "system" && strings.HasPrefix(sub, "task_") {
		agent := event["task_type"] == "local_agent" || event["task_type"] == "local_workflow" || chatProviderString(event, "subagent_type") != ""
		if sub == "task_started" && task != "" && agent {
			title := chatProviderString(event, "subagent_type", "description")
			switch {
			case id != "" && event["skip_transcript"] != true:
				// The Agent tool names its run by its call.
			case id == "" && forks != nil && forks(chatProviderString(event, "description")):
				// A forked slash command has no call; Claude describes it by the
				// command it runs.
				id, title = task, chatProviderString(event, "description")
			default:
				// Claude's own housekeeping, or another run's work.
				return nil
			}
			aliases[task] = id
			return p.service.projectAgent(p.execution, "claude", providerAgentUpdate{id: id, announce: true, title: title, description: chatProviderString(event, "description"), parent: chatProviderString(event, "parent_tool_use_id"), run: task})
		}
		if canonical := aliases[task]; canonical != "" {
			return p.service.projectAgent(p.execution, "claude", providerAgentUpdate{id: canonical, status: agentStatus(chatProviderString(event, "status")), progress: chatProviderString(event, "summary", "description")})
		}
	}
	// A sub-agent's messages name the call that started it. A forked command's
	// name no call Hearth knows, only its task.
	parent := chatProviderString(event, "parent_tool_use_id")
	if !p.execution.providerAgents[parent] {
		parent = aliases[chatProviderString(event, "agent_id")]
	}
	if parent == "" || !p.execution.providerAgents[parent] || typ != "assistant" && typ != "user" {
		return nil
	}
	msg := chatProviderObject(event, "message")
	parts, _ := msg["content"].([]any)
	for i, v := range parts {
		part, _ := v.(map[string]any)
		if tool := agentToolBlock(parent, part); tool.toolID != "" {
			if err := p.service.projectAgent(p.execution, "claude", tool); err != nil {
				return err
			}
			continue
		}
		stream, body := claudeTextBlock(part)
		if body == "" {
			continue
		}
		// Claude may deliver individual blocks of one message in separate envelopes.
		id := chatProviderString(event, "uuid")
		if id == "" {
			id = chatProviderString(msg, "id")
		}
		if id == "" {
			continue
		}
		if err := p.service.projectAgent(p.execution, "claude", providerAgentUpdate{id: parent, messageID: fmt.Sprintf("%s:%d", id, i), role: typ, body: body, stream: stream}); err != nil {
			return err
		}
	}
	return nil
}

func (p *chatProviderTurn) openCodeAgent(root, source, kind string, props, mapInfo, part map[string]any, roles map[[2]string]string) error {
	if kind == "session.created" || kind == "session.updated" {
		parent := chatProviderString(mapInfo, "parentID")
		id := chatProviderString(mapInfo, "id")
		if parent == root || p.execution.providerAgents[parent] {
			if parent == root {
				parent = ""
			}
			return p.service.projectAgent(p.execution, "opencode", providerAgentUpdate{id: id, parent: parent, announce: true, title: chatProviderString(mapInfo, "title")})
		}
	}
	if source == root || !p.execution.providerAgents[source] {
		return nil
	}
	u := providerAgentUpdate{id: source}
	switch kind {
	case "session.idle":
		u.status = "completed"
	case "session.error":
		u.status = "failed"
	case "session.status":
		status := chatProviderString(chatProviderObject(props, "status"), "type")
		if status == "idle" {
			u.status = "completed"
		} else {
			u.status = agentStatus(status)
		}
	case "message.updated":
		roles[[2]string{source, chatProviderString(mapInfo, "id")}] = chatProviderString(mapInfo, "role")
		return nil
	case "message.part.delta":
		u.messageID, u.body = chatProviderString(props, "partID"), chatProviderString(props, "delta")
		if props["field"] != "text" || u.messageID == "" || u.body == "" {
			return nil
		}
		u.delta = true
	case "message.part.updated":
		if part["type"] == "tool" {
			u.toolID = chatProviderString(part, "callID", "id")
			u.toolTitle = chatProviderString(part, "tool")
			state := chatProviderObject(part, "state")
			u.toolStatus = chatProviderString(state, "status")
			switch u.toolStatus {
			case "completed":
				u.toolStatus = "done"
			case "error":
				u.toolStatus = "failed"
			}
			u.toolPayload = state
			break
		}
		if part["type"] != "reasoning" && part["type"] != "text" {
			return nil
		}
		u.messageID = chatProviderString(part, "id")
		u.body = chatProviderString(part, "text")
		u.role = roles[[2]string{source, chatProviderString(part, "messageID")}]
		if u.role == "" {
			return nil
		}
		if part["type"] == "reasoning" {
			u.stream = "reasoning"
		}
	default:
		return nil
	}
	return p.service.projectAgent(p.execution, "opencode", u)
}

func (p *chatProviderTurn) piAgent(event map[string]any, aliases map[string]string) error {
	p.piFiles.Lock()
	defer p.piFiles.Unlock()
	if event["type"] == "agent_end" || event["type"] == "agent_settled" {
		p.pollPiAgentFiles()
		return nil
	}
	typ := chatProviderString(event, "type")
	id := chatProviderString(event, "toolCallId")
	tool := chatProviderString(event, "toolName")
	if typ == "extension_ui_request" && event["method"] == "notify" {
		raw, ok := strings.CutPrefix(chatProviderString(event, "message"), "HEARTH_CHILD_SESSION ")
		var detail struct{ AgentID, File, Status string }
		if ok && json.Unmarshal([]byte(raw), &detail) == nil && detail.AgentID != "" && filepath.IsAbs(detail.File) {
			owner := aliases[detail.AgentID]
			if owner != "" || len(p.piFiles.pendingPaths) < 256 {
				if p.piFiles.pendingPaths == nil {
					p.piFiles.pendingPaths = make(map[string]string)
				}
				p.piFiles.pendingPaths[detail.AgentID] = detail.File
			}
			if owner != "" {
				p.piFiles.bind(owner, detail.AgentID, detail.File)
				if state := piAgentStatus(detail.Status); state != "" {
					return p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, status: state})
				}
			}
		}
		return nil
	}
	if typ == "message_end" {
		m := chatProviderObject(event, "message")
		if m["customType"] == "subagent-notify" {
			return p.piRunNotification(m, aliases)
		}
		if m["customType"] != "subagent-notification" && m["customType"] != "subagent-update" {
			return nil
		}
		details := chatProviderObject(m, "details")
		others, _ := details["others"].([]any)
		for _, v := range append([]any{details}, others...) {
			row, _ := v.(map[string]any)
			owner := aliases[chatProviderString(row, "id")]
			if owner != "" {
				p.piFiles.bind(owner, chatProviderString(row, "id"), chatProviderString(row, "outputFile"))
				if err := p.service.projectAgent(p.execution, "pi", providerAgentUpdate{id: owner, status: piAgentStatus(chatProviderString(row, "status")), progress: chatProviderString(row, "resultPreview", "message")}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if id == "" || tool != "Agent" && tool != "subagent" && tool != "bg_wait" && tool != "get_subagent_result" {
		return nil
	}
	u := providerAgentUpdate{id: id}
	switch typ {
	case "tool_execution_start":
		args := chatProviderObject(event, "args")
		if tool != "Agent" && tool != "subagent" {
			return nil
		}
		u.title = chatProviderString(args, "agent", "subagent_type", "subagentType")
		if u.title == "" {
			return nil
		}
		u.announce = true
		u.description = chatProviderString(args, "description", "task", "prompt")
	case "tool_execution_end", "tool_execution_update":
		result := chatProviderObject(event, "result")
		if result == nil {
			result = chatProviderObject(event, "partialResult")
		}
		details := chatProviderObject(result, "details")
		mode := chatProviderString(details, "mode")
		_, hasRows := details["results"].([]any)
		if hasRows || mode == "single" || mode == "parallel" || mode == "chain" || mode == "management" {
			if err := p.piRunResult(id, mode, details, aliases); err != nil {
				return err
			}
		}
		if native := chatProviderString(details, "agentId"); native != "" {
			if tool == "bg_wait" || tool == "get_subagent_result" {
				id = aliases[native]
				if id == "" {
					return nil
				}
				u.id = id
			}
			aliases[native] = id
			path := chatProviderString(details, "sessionFile", "transcriptPath", "outputFile")
			p.piFiles.bind(id, native, path)
			u.announce = true
		}
		u.progress = chatProviderString(details, "preview")
		u.title = chatProviderString(details, "subagentType", "displayName")
		u.status = piAgentStatus(chatProviderString(details, "status"))
		if event["isError"] == true {
			u.status = "failed"
		}
	default:
		return nil
	}
	return p.service.projectAgent(p.execution, "pi", u)
}

func agentToolBlock(owner string, part map[string]any) providerAgentUpdate {
	u := providerAgentUpdate{id: owner}
	switch part["type"] {
	case "tool_use", "toolCall":
		u.toolID = chatProviderString(part, "id")
		u.toolTitle = chatProviderString(part, "name")
		u.toolPayload = part
		u.toolStatus = "running"
	case "tool_result":
		u.toolID = chatProviderString(part, "tool_use_id")
		u.toolPayload = part
		u.toolStatus = "done"
		if part["is_error"] == true {
			u.toolStatus = "failed"
		}
	}
	return u
}
