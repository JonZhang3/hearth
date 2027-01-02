package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// A parent's logical Turn owns the Agent work it starts. The Turn stays open
// until that work settles, and each result continues it as Runtime input.

var errChatAgentTurnUnchanged = errors.New("Chat Agent Turn unchanged")

// chatOwnerTurn is the parent's logical Turn that owns Agent work started now.
func chatOwnerTurn(t *c.ChatThread) string {
	if agent, ok := t.AgentTurnState(); ok {
		return agent.LogicalTurnID
	}
	if t.ActiveTurnID != nil {
		return *t.ActiveTurnID
	}
	if t.LatestTurn != nil && t.LatestTurn.State == "running" {
		return t.LatestTurn.TurnID
	}
	return ""
}

func setChatAgentTurn(t *c.ChatThread, turn, phase string) {
	t.AgentTurn, _ = json.Marshal(c.ChatAgentTurn{LogicalTurnID: turn, Phase: phase})
}

// recordAgentTaskLocked assigns a task sent to a child to the parent's Turn.
func (s *SQLiteStorage) recordAgentTaskLocked(parent, child, command, prompt, owner string) error {
	if owner == "" {
		return nil
	}
	stamp := chatNow()
	_, err := s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO chat_agent_commands(command_id,parent_thread_id,thread_id,prompt,status,created_at,updated_at,root_thread_id,root_turn_id,owner_turn_id,kind)
		VALUES(?,?,?,?,'pending',?,?,?,?,?,'task')`, command, parent, child, prompt, stamp, stamp, parent, owner, owner)
	return err
}

// startAgentTaskLocked marks the task the child's new Turn carries out.
func (s *SQLiteStorage) startAgentTaskLocked(child, command string) error {
	_, err := s.conn.ExecContext(context.Background(), `UPDATE chat_agent_commands SET status='running',updated_at=? WHERE command_id=? AND thread_id=? AND kind='task' AND status='pending'`, chatNow(), command, child)
	return err
}

// settleAgentCommandsLocked ends a Turn's open Agent work in the given state.
func (s *SQLiteStorage) settleAgentCommandsLocked(parent, turn, kind, from, to string) error {
	query := `UPDATE chat_agent_commands SET status=?,updated_at=? WHERE parent_thread_id=? AND owner_turn_id=? AND status IN ('pending','running')`
	args := []any{to, chatNow(), parent, turn}
	if kind != "" {
		query += ` AND kind=?`
		args = append(args, kind)
	}
	if from != "" {
		query += ` AND status=?`
		args = append(args, from)
	}
	_, err := s.conn.ExecContext(context.Background(), query, args...)
	return err
}

type chatAgentCommand struct {
	id, thread, kind, status, prompt string
}

func (s *SQLiteStorage) openAgentCommandsLocked(parent, turn string) ([]chatAgentCommand, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT command_id,thread_id,kind,status,prompt FROM chat_agent_commands
		WHERE parent_thread_id=? AND owner_turn_id=? AND status IN ('pending','running') ORDER BY created_at,command_id`, parent, turn)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var commands []chatAgentCommand
	for rows.Next() {
		var command chatAgentCommand
		if err := rows.Scan(&command.id, &command.thread, &command.kind, &command.status, &command.prompt); err != nil {
			return nil, err
		}
		commands = append(commands, command)
	}
	return commands, rows.Err()
}

// ownedAgentLocked returns the child still working on a task the Turn owns.
// A child that left the parent, or whose task can no longer run, owes nothing.
func (s *SQLiteStorage) ownedAgentLocked(parent string, command chatAgentCommand) (*c.ChatThread, error) {
	child, err := s.chatThreadLocked(command.thread)
	if err != nil {
		var missing *c.RuntimeError
		if errors.As(err, &missing) && missing.Code == "CHAT_THREAD_NOT_FOUND" {
			return nil, nil
		}
		return nil, err
	}
	if child.ArchivedAt != nil || child.ParentThreadID == nil || *child.ParentThreadID != parent {
		return nil, nil
	}
	if child.Status == "running" || s.resending[child.ID] != "" {
		return child, nil
	}
	if command.status == "pending" && child.MessageQueue != nil && !child.MessageQueue.Paused {
		for _, item := range child.MessageQueue.Items {
			if item.CommandID == command.id {
				return child, nil
			}
		}
	}
	return nil, nil
}

// agentWorkBlockingLocked reports whether the Turn still waits on an Agent or
// on a result it has not read yet.
func (s *SQLiteStorage) agentWorkBlockingLocked(parent, turn string) (bool, error) {
	commands, err := s.openAgentCommandsLocked(parent, turn)
	if err != nil {
		return false, err
	}
	for _, command := range commands {
		if command.kind == "notification" {
			return true, nil
		}
		child, err := s.ownedAgentLocked(parent, command)
		if err != nil || child != nil {
			return child != nil, err
		}
	}
	return false, nil
}

// ownedAgentsLocked returns the children still working on the Turn's tasks.
func (s *SQLiteStorage) ownedAgentsLocked(parent, turn string) ([]string, error) {
	commands, err := s.openAgentCommandsLocked(parent, turn)
	if err != nil {
		return nil, err
	}
	var children []string
	for _, command := range commands {
		if command.kind != "task" {
			continue
		}
		child, err := s.ownedAgentLocked(parent, command)
		if err != nil {
			return nil, err
		}
		if child != nil && !slices.Contains(children, child.ID) {
			children = append(children, child.ID)
		}
	}
	return children, nil
}

// ownedAgents returns the children still working for the Chat's current Turn.
func (s *ChatService) ownedAgents(id string) ([]string, error) {
	s.storage.mu.Lock()
	defer s.storage.mu.Unlock()
	thread, err := s.storage.chatThreadLocked(id)
	if err != nil {
		return nil, err
	}
	turn := chatOwnerTurn(thread)
	if turn == "" {
		return nil, nil
	}
	return s.storage.ownedAgentsLocked(id, turn)
}

// enqueueAgentResultLocked settles the tasks a child's Turn carried out, those it was
// sent while at work included, and, when the parent's Turn that sent them is still open,
// stores the result for it in the caller's transaction.
func (s *SQLiteStorage) enqueueAgentResultLocked(child *c.ChatThread) error {
	if child.CreatedBy != "agent" || child.ArchivedAt != nil || child.ParentThreadID == nil || *child.ParentThreadID == child.ID || child.LatestTurn == nil || s.resending[child.ID] != "" {
		return nil
	}
	status, outcome := "", ""
	switch child.LatestTurn.State {
	case "done":
		status, outcome = "done", "finished"
	case "failed":
		status, outcome = "failed", "failed"
		if child.LatestTurn.StartedAt == nil {
			outcome = "failed to start"
		}
	case "interrupted":
		status, outcome = "canceled", "was interrupted"
	default:
		return nil
	}
	tasks, err := s.agentTasksLocked(child.ID, "running", "")
	if err != nil || len(tasks) == 0 {
		return err
	}
	turn := child.LatestTurn.TurnID
	result, run, err := s.agentResultLocked(child, turn, outcome)
	if err != nil {
		return err
	}
	child.AgentRun = run
	for _, task := range tasks {
		if err := s.settleAgentTaskLocked(task.id, status); err != nil {
			return err
		}
		if err := s.settleAgentRecordLocked(task.parent, task.id, child); err != nil {
			return err
		}
		// The child's Turn names the notification, so it reaches the parent once.
		if task.parent == *child.ParentThreadID {
			plan, done, err := s.holdPlanResultLocked(task, child, status, run)
			if err != nil {
				return err
			}
			if plan && !done {
				continue // The user decides how to go on, not the parent's agent.
			}
			if plan {
				result.PlanNote = agentPlanNote
			}
			if _, err := s.notifyAgentOwnerLocked(task, "child:"+child.ID+":"+turn, result); err != nil {
				return err
			}
		}
	}
	return nil
}

// chatAgentTask is a task of a child with the Chat and the Turn that sent it.
type chatAgentTask struct{ id, parent, owner string }

// agentTasksLocked lists the tasks of a child in the given state, oldest first, or only
// the one with an ID.
func (s *SQLiteStorage) agentTasksLocked(child, status, id string) ([]chatAgentTask, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT command_id,parent_thread_id,COALESCE(owner_turn_id,'') FROM chat_agent_commands
		WHERE thread_id=?1 AND kind='task' AND status=?2 AND (?3='' OR command_id=?3) ORDER BY updated_at,command_id`, child, status, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tasks []chatAgentTask
	for rows.Next() {
		var task chatAgentTask
		if err := rows.Scan(&task.id, &task.parent, &task.owner); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *SQLiteStorage) settleAgentTaskLocked(id, status string) error {
	_, err := s.conn.ExecContext(context.Background(), `UPDATE chat_agent_commands SET status=?,updated_at=? WHERE command_id=?`, status, chatNow(), id)
	return err
}

// notifyAgentOwnerLocked stores a result for the Turn that sent a task, and reports
// whether that is still open to read it. A result stored under the same ID stays.
func (s *SQLiteStorage) notifyAgentOwnerLocked(task chatAgentTask, id string, result agentResult) (bool, error) {
	if task.owner == "" {
		return false, nil
	}
	owning, err := s.chatThreadLocked(task.parent)
	if err != nil || owning.ArchivedAt != nil || chatOwnerTurn(owning) != task.owner {
		return false, err
	}
	stamp := chatNow()
	text, err := c.FormatChatSystemMessage(result)
	if err != nil {
		return false, err
	}
	_, err = s.conn.ExecContext(context.Background(), `INSERT OR IGNORE INTO chat_agent_commands(command_id,parent_thread_id,thread_id,prompt,status,created_at,updated_at,root_thread_id,root_turn_id,owner_turn_id,kind)
		VALUES(?,?,?,?,'pending',?,?,?,?,?,'notification')`, id, task.parent, task.parent, text, stamp, stamp, task.parent, task.owner, task.owner)
	return err == nil, err
}

// refuseAgentTaskLocked settles a task that did not reach a child at work, which goes on
// without it. It returns the parent if that is to hear of it: not when the child was
// stopped, as the parent learns that anyway.
func (s *SQLiteStorage) refuseAgentTaskLocked(child *c.ChatThread, command string, failure error) (string, error) {
	tasks, err := s.agentTasksLocked(child.ID, "pending", command)
	if err != nil || len(tasks) == 0 {
		return "", err
	}
	task, status := tasks[0], "failed"
	stopped := errors.Is(failure, errChatDirectStopped)
	if stopped {
		status = "canceled"
	}
	if err := s.settleAgentTaskLocked(task.id, status); err != nil {
		return "", err
	}
	// The record tells of this task alone, not of the one the child is at.
	refused := *child
	refused.Status, refused.LatestTurn, refused.AgentRun = status, nil, nil
	if err := s.settleAgentRecordLocked(task.parent, task.id, &refused); err != nil || stopped {
		return "", err
	}
	told, err := s.notifyAgentOwnerLocked(task, "refused:"+task.id, agentResult{Kind: "agent-notification", AgentID: child.ID, Agent: child.Title,
		Outcome: "may not have received your last instructions", Reason: failure.Error()})
	if err != nil || !told {
		return "", err
	}
	return task.parent, nil
}

// settleAgentRecordLocked keeps what a task came to in the parent's record of it,
// so the record still shows that once the child goes on with another task.
func (s *SQLiteStorage) settleAgentRecordLocked(parent, command string, child *c.ChatThread) error {
	settled := *child
	settled.MessageQueue = nil // tasks still queued have records of their own
	agent := managedAgent(parent, settled)
	agent.AgentRunID = command
	raw, err := json.Marshal(agent)
	if err != nil {
		return err
	}
	stamp := chatNow()
	_, err = s.conn.ExecContext(context.Background(), `UPDATE chat_activities SET snapshot_json=json_set(snapshot_json,'$.payload.agent',json(?),'$.updatedAt',?),updated_at=?
		WHERE thread_id=? AND json_extract(snapshot_json,'$.kind')='status' AND json_extract(snapshot_json,'$.eventType')='chat.agent.execution' AND json_extract(snapshot_json,'$.payload.runId')=?`, string(raw), stamp, stamp, parent, command)
	return err
}

// agentResult is what a parent reads of a task its child finished.
type agentResult struct {
	Kind    string `json:"kind"`
	AgentID string `json:"agentId,omitempty"` // Empty for the Provider's own sub-agents.
	Agent   string `json:"agent"`
	Outcome string `json:"outcome"`
	// Reason says why the child failed.
	Reason string `json:"reason,omitempty"`
	Report string `json:"report,omitempty"`
	// Rest tells how to read what did not fit in Report.
	Rest string `json:"rest,omitempty"`
	// Images are the files the child generated, which its words may not name.
	Images []string `json:"images,omitempty"`
	// ImagesNote goes with images, which the parent's row shows only in small.
	ImagesNote string `json:"imagesNote,omitempty"`
	// Workspace is there for a child that worked in a Worktree of its own.
	Workspace *agentResultWorkspace `json:"workspace,omitempty"`
	// PlanNote is there for a child to which the user gave the parent's plan.
	PlanNote string `json:"planNote,omitempty"`
	// ReplyNote goes with the last of the results a parent gets at once.
	ReplyNote string `json:"replyNote,omitempty"`
}

type agentResultWorkspace struct {
	c.ChatAgentWorkspace
	Note string `json:"note,omitempty"`
}

// agentWorkspaceNote goes with a result whose work is not in the parent's
// Worktree yet, as only the parent brings it there.
const agentWorkspaceNote = "This work is not in your worktree. Review it, commit any uncommitted files in the agent's worktree, then merge its branch into yours unless the user wants it kept apart. Archive the agent afterwards."

// agentImagesNote leaves showing an image to the parent, so it appears once.
const agentImagesNote = "The user has only seen a thumbnail of these. Show each image the user asked for once in your reply, as a Markdown image."

// agentReplyNote keeps the outcome where the user sees it: a finished Turn shows its
// last reply and folds away the earlier ones, even one that told the whole result.
const agentReplyNote = "The user sees neither this message nor what you wrote earlier in this turn, only your last reply. If work remains, go on with it. Otherwise tell the outcome in full in your reply, also what you already said before, and do not refer to an earlier reply or report."

// agentReportLimit bounds in bytes the reports a parent gets at once. The parent
// can read a child's conversation for more.
const agentReportLimit = 16_000

// agentExcerptLimit bounds in bytes what a row shows of a child's report.
const agentExcerptLimit = 600

// agentResultLocked reads what a child's Turn came to: its plan or last words,
// the images it made, and why it failed. The parent reads the result, and its
// row for the child shows the run.
func (s *SQLiteStorage) agentResultLocked(child *c.ChatThread, turn, outcome string) (agentResult, *c.ChatAgentRun, error) {
	result := agentResult{Kind: "agent-notification", AgentID: child.ID, Agent: child.Title, Outcome: outcome}
	run := &c.ChatAgentRun{TurnID: turn}
	if settled := child.AgentRun; settled != nil && settled.TurnID == turn && settled.Workspace != nil {
		run.Workspace = settled.Workspace
		result.Workspace = &agentResultWorkspace{ChatAgentWorkspace: *settled.Workspace}
		if commits, uncommitted := settled.Workspace.Work(); commits > 0 || uncommitted > 0 {
			result.Workspace.Note = agentWorkspaceNote
			if len(settled.Workspace.Others) > 0 {
				result.Workspace.Note += " Do the same for each of otherRepositories, in your own worktree of that repository."
			}
		}
	}
	ctx := context.Background()
	err := s.conn.QueryRowContext(ctx, `SELECT trim(json_extract(snapshot_json,'$.content')) FROM chat_messages WHERE thread_id=?
		AND json_extract(snapshot_json,'$.logicalTurnId')=? AND json_extract(snapshot_json,'$.role')='assistant'
		AND json_extract(snapshot_json,'$.stream')='assistant' AND trim(json_extract(snapshot_json,'$.content'))!=''
		ORDER BY COALESCE(json_extract(snapshot_json,'$.proposedPlan'),0) DESC, json_extract(snapshot_json,'$.ordinal') DESC LIMIT 1`, child.ID, turn).Scan(&result.Report)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, nil, err
	}
	run.Report = firstBytes(result.Report, agentExcerptLimit)
	result.trim(agentReportLimit)
	if outcome == "failed" || outcome == "failed to start" {
		var raw string
		err = s.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=?
			AND json_extract(snapshot_json,'$.logicalTurnId')=? AND json_extract(snapshot_json,'$.eventType')='turn.failed'
			ORDER BY json_extract(snapshot_json,'$.ordinal') DESC LIMIT 1`, child.ID, turn).Scan(&raw)
		if err == nil {
			run.Failure = &c.ChatActivity{}
			err = json.Unmarshal([]byte(raw), run.Failure)
			run.Failure.Title = firstBytes(run.Failure.Title, agentExcerptLimit)
			result.Reason = run.Failure.Title
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, nil, err
		}
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=?
		AND json_extract(snapshot_json,'$.logicalTurnId')=? AND json_extract(snapshot_json,'$.tool.action')='generate-image'
		AND json_extract(snapshot_json,'$.status')='done' ORDER BY json_extract(snapshot_json,'$.ordinal') LIMIT 20`, child.ID, turn)
	if err != nil {
		return result, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		var image c.ChatActivity
		if err := rows.Scan(&raw); err != nil {
			return result, nil, err
		}
		if err := json.Unmarshal([]byte(raw), &image); err != nil {
			return result, nil, err
		}
		if path := chatProviderString(image.Payload, "savedPath"); path != "" && !slices.Contains(result.Images, path) {
			result.Images = append(result.Images, path)
		}
		// The picture itself stays with the child's Chat.
		image.Payload = map[string]any{"savedPath": image.Payload["savedPath"], "revisedPrompt": image.Payload["revisedPrompt"]}
		run.Images = append(run.Images, image)
	}
	if len(result.Images) > 0 {
		result.ImagesNote = agentImagesNote
	}
	return result, run, rows.Err()
}

// firstBytes keeps at most the first limit bytes of a text, whole characters only.
func firstBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// trim keeps the first bytes of a report, whole characters only.
func (r *agentResult) trim(limit int) {
	if len(r.Report) <= limit {
		return
	}
	r.Report = firstBytes(r.Report, limit)
	if r.AgentID == "" {
		r.Rest = "The report goes on. Ask this agent for the rest if you need it."
		return
	}
	r.Rest = "The report goes on. Read all of it with read_thread, passing agentId as threadId."
}

// joinAgentResults puts the results that wait for a parent in one message. They
// share the limit: short reports leave their part to longer ones.
func joinAgentResults(texts []string) (string, error) {
	results := make([]agentResult, 0, len(texts))
	for _, text := range texts {
		var result agentResult
		if err := c.ReadChatSystemMessage(text, &result); err != nil {
			return "", err
		}
		// Stored results have the whole ID, which finds them.
		result.AgentID = shortAgentID(result.AgentID)
		results = append(results, result)
	}
	results[len(results)-1].ReplyNote = agentReplyNote
	order := make([]*agentResult, len(results))
	for i := range results {
		order[i] = &results[i]
	}
	slices.SortStableFunc(order, func(a, b *agentResult) int { return len(a.Report) - len(b.Report) })
	left := agentReportLimit
	for i, result := range order {
		result.trim(left / (len(order) - i))
		left -= len(result.Report)
	}
	joined := make([]string, len(results))
	for i, result := range results {
		text, err := c.FormatChatSystemMessage(result)
		if err != nil {
			return "", err
		}
		joined[i] = text
	}
	return strings.Join(joined, "\n\n"), nil
}

// takeAgentResultsLocked hands a parent the results of a child that wait for it,
// when it reads the child before its Turn gets them, and is empty without any. They
// count as delivered, so the parent reads each result once and with all its notes.
func (s *SQLiteStorage) takeAgentResultsLocked(parent, child string) (string, error) {
	rows, err := s.conn.QueryContext(context.Background(), `SELECT prompt FROM chat_agent_commands
		WHERE parent_thread_id=? AND kind='notification' AND status='pending' AND json_extract(`+c.ChatSystemMessagePayload("prompt")+`,'$.agentId')=?
		ORDER BY created_at,command_id`, parent, child)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var results []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return "", err
		}
		results = append(results, text)
	}
	if err := rows.Err(); err != nil || len(results) == 0 {
		return "", err
	}
	joined, err := joinAgentResults(results)
	if err != nil {
		return "", err
	}
	_, err = s.conn.ExecContext(context.Background(), `UPDATE chat_agent_commands SET status='done',updated_at=?
		WHERE parent_thread_id=? AND kind='notification' AND status='pending' AND json_extract(`+c.ChatSystemMessagePayload("prompt")+`,'$.agentId')=?`, chatNow(), parent, child)
	return joined, err
}

// settleAgentTurnLocked runs when a Provider Turn of the Chat ends. It keeps
// the logical Turn open while Agent work it owns remains.
func (s *SQLiteStorage) settleAgentTurnLocked(thread *c.ChatThread, turn string, done bool) (bool, error) {
	read := "done"
	if !done {
		read = "canceled"
	}
	if err := s.settleAgentCommandsLocked(thread.ID, turn, "notification", "running", read); err != nil {
		return false, err
	}
	waiting := false
	if done {
		var err error
		if waiting, err = s.agentWorkBlockingLocked(thread.ID, turn); err != nil {
			return false, err
		}
	}
	if !waiting {
		thread.AgentTurn = nil
		settlePlanHandOff(thread)
		if !done {
			// The Turn ended; its Agents keep working but report to no one.
			return false, s.settleAgentCommandsLocked(thread.ID, turn, "", "", "canceled")
		}
		return false, nil
	}
	now := thread.LatestTurn
	now.State, now.CompletedAt = "running", nil
	thread.Status, thread.ActiveTurnID = "running", nil
	setChatAgentTurn(thread, turn, c.ChatAgentTurnWaiting)
	return true, nil
}

// continueAgentTurnLocked hands unread Agent results to a Chat that waits for
// them, or completes its Turn once no Agent work remains.
func (s *ChatService) continueAgentTurnLocked(id string) {
	if s.closed || s.live[id] != nil {
		return
	}
	input, finished, child, err := s.advanceAgentTurn(id)
	if errors.Is(err, errChatAgentTurnUnchanged) {
		return
	}
	if err != nil {
		log.Printf("Chat Agent Turn: %v", err)
		return
	}
	snapshot, err := s.publish(id)
	if err != nil {
		log.Printf("Chat Agent Turn: %v", err)
		return
	}
	if input != nil {
		ctx, cancel := context.WithCancel(context.Background())
		execution := &chatExecution{managedChild: snapshot.Thread.CreatedBy == "agent", cancel: cancel, done: make(chan struct{}), logicalTurn: *snapshot.Thread.ActiveTurnID, input: *input, worktreeID: snapshot.Thread.WorktreeID, providerInstanceID: *snapshot.Thread.ProviderInstanceID, timing: newChatTurnTiming(id)}
		_ = json.Unmarshal(snapshot.Thread.ProviderAccountID, &execution.providerAccountID)
		s.launchChatExecutionLocked(ctx, execution, snapshot.Thread)
		return
	}
	s.navigationCompletions.Store(id, finished)
	if s.navigationRefresh != nil {
		_ = s.navigationRefresh(id)
	}
	if child {
		if err := s.notifyAgentParent(id, finished); err != nil {
			log.Printf("Chat agent completion: %v", err)
		}
	}
	s.dispatchQueuedLocked(id, false)
}

// advanceAgentTurn records the input that continues a waiting Turn with its
// unread Agent results, or completes the Turn when nothing remains.
func (s *ChatService) advanceAgentTurn(id string) (input *c.ChatSendInput, finished string, child bool, err error) {
	err = s.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		agent, ok := thread.AgentTurnState()
		if !ok || agent.Phase != c.ChatAgentTurnWaiting || thread.ArchivedAt != nil || thread.LatestTurn == nil || thread.LatestTurn.TurnID != agent.LogicalTurnID {
			return errChatAgentTurnUnchanged
		}
		turn := agent.LogicalTurnID
		commands, err := s.storage.openAgentCommandsLocked(id, turn)
		if err != nil {
			return err
		}
		var results []string
		for _, command := range commands {
			if command.kind == "notification" && command.status == "pending" {
				results = append(results, command.prompt)
			}
		}
		if len(results) > 0 && thread.ProviderInstanceID == nil {
			// No Provider can read them; the Turn ends without them.
			if err := s.storage.settleAgentCommandsLocked(id, turn, "notification", "pending", "canceled"); err != nil {
				return err
			}
			results = nil
		}
		if len(results) > 0 {
			if err := s.storage.settleAgentCommandsLocked(id, turn, "notification", "pending", "running"); err != nil {
				return err
			}
			stamp := chatNow()
			content, err := joinAgentResults(results)
			if err != nil {
				return err
			}
			input = &c.ChatSendInput{ThreadID: id, CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: content, CreatedAt: stamp, Source: "agent-notification"}
			if thread.IsSideChat() {
				if err := s.storage.captureSideReferenceLocked(thread, *input); err != nil {
					return err
				}
			}
			thread.Status, thread.ActiveTurnID = "running", &turn
			setChatAgentTurn(thread, turn, c.ChatAgentTurnContinuing)
			write.Messages = append(write.Messages, c.ChatMessage{ID: input.MessageID, ThreadID: id, Ordinal: thread.NextOrdinal, LogicalTurnID: turn, Role: "user", Source: input.Source, Stream: "assistant", Content: content, InteractionMode: thread.InteractionMode, Status: "pending", CreatedAt: stamp, UpdatedAt: stamp})
			thread.NextOrdinal++
			thread.MessageCount++
			return nil
		}
		if blocking, err := s.storage.agentWorkBlockingLocked(id, turn); err != nil || blocking {
			if err == nil {
				err = errChatAgentTurnUnchanged
			}
			return err
		}
		now := chatNow()
		thread.Status, thread.ActiveTurnID, thread.AgentTurn = "idle", nil, nil
		thread.LatestTurn.State, thread.LatestTurn.CompletedAt = "done", &now
		settlePlanHandOff(thread)
		finished, child = turn, thread.CreatedBy == "agent"
		return nil
	})
	return input, finished, child, err
}

// stopAgentTurn ends a Turn kept open for its Agents while no Provider Turn
// runs: there is no Provider process to stop. It returns the children still
// working for the Turn.
func (s *ChatService) stopAgentTurn(id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live[id] != nil {
		return nil, nil
	}
	var children []string
	err := s.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		agent, ok := thread.AgentTurnState()
		if !ok || thread.LatestTurn == nil {
			return errChatAgentTurnUnchanged
		}
		var err error
		if children, err = s.storage.ownedAgentsLocked(id, agent.LogicalTurnID); err != nil {
			return err
		}
		if err = s.storage.settleAgentCommandsLocked(id, agent.LogicalTurnID, "", "", "canceled"); err != nil {
			return err
		}
		now := chatNow()
		thread.Status, thread.ActiveTurnID, thread.AgentTurn = "interrupted", nil, nil
		thread.LatestTurn.State, thread.LatestTurn.CompletedAt = "interrupted", &now
		settlePlanHandOff(thread)
		if thread.MessageQueue != nil {
			thread.MessageQueue.Paused, thread.MessageQueue.Reason = true, "stopped"
		}
		recordChatUserStop(thread, write, time.Now())
		return nil
	})
	if errors.Is(err, errChatAgentTurnUnchanged) {
		return nil, nil
	}
	if err == nil {
		_, err = s.publish(id)
	}
	return children, err
}

// settleAgentSummaryLocked lists the Agents a settled Turn started or
// continued, once all of them have finished, after the Turn's last row. The
// list is written once per Turn.
// It reports settled once the Turn needs no further check.
func (s *SQLiteStorage) settleAgentSummaryLocked(thread *c.ChatThread, write *chatWrite) (written, settled bool, err error) {
	turn := thread.LatestTurn
	if turn == nil || turn.State == "running" || thread.Status == "running" || turn.CompletedAt == nil {
		return false, false, nil
	}
	ctx := context.Background()
	id := "agent-summary:" + thread.ID + ":" + turn.TurnID
	var exists bool
	if err := s.conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM chat_activities WHERE activity_id=?)`, id).Scan(&exists); err != nil || exists {
		return false, exists, err
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.eventType')='chat.agent.execution'
		AND json_extract(snapshot_json,'$.logicalTurnId')=? ORDER BY json_extract(snapshot_json,'$.ordinal'),activity_id`, thread.ID, turn.TurnID)
	if err != nil {
		return false, false, err
	}
	type execution struct {
		Agent     c.ChatAgent `json:"agent"`
		Continued bool        `json:"continued"`
		Round     int         `json:"round,omitempty"`
	}
	var order []string
	latest := map[string]execution{}
	for rows.Next() {
		var raw string
		var activity struct {
			Payload execution `json:"payload"`
		}
		if err = rows.Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &activity) != nil || activity.Payload.Agent.ID == "" {
			continue
		}
		if _, seen := latest[activity.Payload.Agent.ID]; !seen {
			order = append(order, activity.Payload.Agent.ID)
		}
		latest[activity.Payload.Agent.ID] = activity.Payload
	}
	_ = rows.Close()
	if err != nil || len(order) == 0 {
		return false, err == nil, err
	}
	agents, err := s.chatAgentsLocked(thread.ID)
	if err != nil {
		return false, false, err
	}
	executions := make([]execution, 0, len(order))
	for _, agent := range order {
		e := latest[agent]
		// An archived or detached Agent keeps the state its record saved; it
		// owes this Turn nothing more.
		if i := slices.IndexFunc(agents, func(a c.ChatAgent) bool { return a.ID == agent }); i >= 0 {
			e.Agent = agents[i]
			switch e.Agent.Status {
			case "pending", "running", "waiting":
				return false, false, nil
			}
		}
		executions = append(executions, e)
	}
	at := *turn.CompletedAt
	write.Activities = append(write.Activities, c.ChatActivity{ID: id, ThreadID: thread.ID, TurnID: turn.TurnID, LogicalTurnID: turn.TurnID, Ordinal: thread.NextOrdinal,
		Kind: "status", EventType: "chat.agent.summary", Status: "done", Title: "Agents", Payload: map[string]any{"executions": executions}, CreatedAt: at, UpdatedAt: at})
	thread.NextOrdinal++
	return true, true, nil
}

// settleAgentSummary records a settled Turn's Agent list before the Chat is
// presented.
func (service *ChatService) settleAgentSummary(id string) {
	settledTurn := ""
	err := service.storage.mutateChat(id, func(thread *c.ChatThread, write *chatWrite) error {
		if done, ok := service.agentSummaries.Load(id); ok && thread.LatestTurn != nil && done == thread.LatestTurn.TurnID {
			return errChatAgentTurnUnchanged
		}
		written, settled, err := service.storage.settleAgentSummaryLocked(thread, write)
		if err == nil && settled {
			settledTurn = thread.LatestTurn.TurnID
		}
		if err == nil && !written {
			err = errChatAgentTurnUnchanged
		}
		return err
	})
	if settledTurn != "" && (err == nil || errors.Is(err, errChatAgentTurnUnchanged)) {
		service.agentSummaries.Store(id, settledTurn)
	}
	// publish reports a Chat it cannot read.
	var missing *c.RuntimeError
	if err != nil && !errors.Is(err, errChatAgentTurnUnchanged) && !errors.As(err, &missing) {
		log.Printf("Chat Agent summary: %v", err)
	}
}
