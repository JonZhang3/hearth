package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

type chatProviderReply func(context.Context, string, map[string][]string) error

type chatProviderTurn struct {
	sharedAgent                *openCodeAgentBinding
	settled                    bool   // The turn completed cleanly, so its process may be kept.
	home                       string // The home directory the launch environment resolved against.
	piFiles                    piAgentFiles
	command                    string
	priorAssistant             string
	claudeFork                 *chatEditBoundary
	service                    *ChatService
	execution                  *chatExecution
	thread                     c.ChatThread
	config                     c.ProviderInstanceConfig
	selection                  *c.ModelSelection
	worktree, nativeID, resume string
	boundSessionID             string
	env                        map[string]string
	input                      []codex.TurnInput
	mu                         sync.Mutex
	replies                    map[string]chatProviderReply
	requestIDs                 map[string]string
}

func (p *chatProviderTurn) emit(method string, fields map[string]any, request string) error {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["threadId"], fields["turnId"] = p.nativeID, p.execution.logicalTurn
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var id json.RawMessage
	if request != "" {
		id = json.RawMessage(request)
	}
	return p.service.projectProviderTurn(p.execution, p.config.Kind, p.nativeID, p.boundSessionID, codex.Message{Method: method, Params: data, ID: id})
}

// Providers report some counters separately and may omit usage altogether.
func contextTokenCount(values ...any) float64 {
	sum := -1.0
	for _, value := range values {
		if n, ok := value.(float64); ok && n >= 0 {
			if sum < 0 {
				sum = 0
			}
			sum += n
		}
	}
	return sum
}

func (p *chatProviderTurn) reportUsage(used float64, window any) error {
	if used < 0 {
		return nil
	}
	return p.emit("thread/tokenUsage/updated", map[string]any{"tokenUsage": map[string]any{"last": map[string]any{"totalTokens": used}, "modelContextWindow": window}}, "")
}

func (p *chatProviderTurn) bind(cursor, sessionID string) error {
	if cursor == "" {
		return errors.New("Provider did not return a session identity")
	}
	now := chatNow()
	session := &chatNativeSession{NativeSessionID: sessionID, ThreadID: p.thread.ID, Provider: p.config.Kind, ProviderInstanceID: p.config.InstanceID, ProviderAccountID: p.thread.ProviderAccountID, CWD: p.worktree, RuntimeMode: p.thread.RuntimeMode, ModelSelection: p.selection, Status: "ready", CreatedAt: now, UpdatedAt: now}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{p.config.Kind, cursor}
	if err := p.service.storage.writeChatNativeSession(session); err != nil {
		return err
	}
	p.boundSessionID = sessionID
	if p.config.Kind == "claude" && p.priorAssistant != "" && p.resume == cursor {
		return p.recordEditBoundary(sessionID, "through-message", p.priorAssistant)
	}
	if p.resume == "" && sessionID != "" {
		return p.recordEditBoundary(sessionID, "empty", "")
	}
	return nil
}

// Bind edits to the actual Provider session and the accepted user message.
func (p *chatProviderTurn) recordEditBoundary(cursor, kind, nativeID string) error {
	return p.service.storage.mutateChat(p.thread.ID, func(thread *c.ChatThread, write *chatWrite) error {
		message, err := p.service.storage.chatMessageLocked(p.execution.input.MessageID)
		if err != nil || message == nil || message.ThreadID != thread.ID || message.Source == "agent-notification" || len(message.EditBoundary) > 0 {
			return err
		}
		if kind == "empty" {
			var earlier bool
			err := p.service.storage.conn.QueryRowContext(context.Background(), `SELECT EXISTS(SELECT 1 FROM chat_messages WHERE thread_id=? AND json_extract(snapshot_json,'$.role')='user' AND COALESCE(json_extract(snapshot_json,'$.source'),'user')<>'agent-notification' AND json_extract(snapshot_json,'$.ordinal')<?)`, thread.ID, message.Ordinal).Scan(&earlier)
			if err != nil || earlier {
				return err
			}
		}
		message.EditBoundary, _ = json.Marshal(chatEditBoundary{Provider: p.config.Kind, SourceThreadID: thread.ID, SessionID: cursor, Kind: kind, NativeID: nativeID})
		write.Messages = append(write.Messages, *message)
		return nil
	})
}

func (p *chatProviderTurn) started() error {
	p.execution.timing.started("provider")
	err := p.service.storage.mutateChat(p.thread.ID, func(thread *c.ChatThread, write *chatWrite) error {
		if thread.LatestTurn == nil || thread.LatestTurn.TurnID != p.execution.logicalTurn || thread.Status != "running" {
			return errors.New("Chat Turn is no longer current")
		}
		for i := range thread.ComposerSubmissions {
			if sub := &thread.ComposerSubmissions[i]; sub.CommandID == p.execution.input.CommandID {
				sub.Status, sub.Dispatched = "started", true
			}
		}
		message, err := p.service.storage.chatMessageLocked(p.execution.input.MessageID)
		if err != nil {
			return err
		}
		if message != nil && message.ThreadID == thread.ID {
			recordAcceptedChatModel(thread, write, message, p.thread.ModelID)
			message.Status, message.TurnID, message.UpdatedAt = "done", p.execution.logicalTurn, chatNow()
			write.Messages = append(write.Messages, *message)
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.execution.confirmVersionStart()
	if err := p.emit("turn/started", nil, ""); err != nil {
		return err
	}
	p.scheduleTitle(true)
	return nil
}

// keep hands a process whose turn settled to the pool for the Chat's next turn.
func (p *chatProviderTurn) keep(process providerProcess, fingerprint, sessionFile string) {
	p.service.providerProcesses.checkin(&pooledProcess{threadID: p.thread.ID, instanceID: p.config.InstanceID, accountID: p.execution.providerAccountID, fingerprint: fingerprint, sessionFile: sessionFile, process: process}, providerKeepTTL)
}

func (p *chatProviderTurn) complete(status string) error {
	err := p.emit("turn/completed", map[string]any{"turn": map[string]string{"id": p.execution.logicalTurn, "status": status}}, "")
	if status == "completed" && (err == nil || errors.Is(err, errChatTurnComplete)) {
		p.settled = !p.execution.stopped()
	}
	if completed, ok := p.service.navigationCompletions.Load(p.thread.ID); ok && completed == p.execution.logicalTurn && status == "completed" {
		p.scheduleTitle(false)
	}
	return err
}

func (p *chatProviderTurn) scheduleTitle(accepted bool) {
	if session, err := p.service.storage.readChatNativeSession(p.thread.ID); err == nil && session != nil {
		p.service.scheduleNativeChatTitle(*session, p.execution.logicalTurn, accepted)
	}
}

func (p *chatProviderTurn) request(kind, providerID string, payload map[string]any, reply chatProviderReply) error {
	request := uuid.NewString()
	p.mu.Lock()
	if p.requestIDs[providerID] != "" {
		p.mu.Unlock()
		return nil
	}
	p.requestIDs[providerID] = request
	p.replies[request] = reply
	p.mu.Unlock()
	payload["provider"] = p.config.Kind
	return p.emit(kind, payload, request)
}

func (p *chatProviderTurn) expire(providerID string) error {
	return p.resolveRequest(providerID, nil)
}

// A reply from another OpenCode client retires local authority and supplies ordered history.
func (p *chatProviderTurn) resolveRequest(providerID string, answers any) error {
	p.mu.Lock()
	id := p.requestIDs[providerID]
	active := p.replies[id] != nil
	delete(p.replies, id)
	p.mu.Unlock()
	// When we delivered the reply, respondInteraction owns the answered history.
	if !active {
		return nil
	}
	return p.emit("serverRequest/resolved", map[string]any{"requestId": id, "cancelled": answers == nil, "providerAnswers": answers}, "")
}

func (p *chatProviderTurn) reply(ctx context.Context, id, decision string, answers map[string][]string) error {
	p.mu.Lock()
	reply := p.replies[id]
	delete(p.replies, id)
	p.mu.Unlock()
	if reply == nil {
		return errors.New("Provider request is no longer active")
	}
	return reply(ctx, decision, answers)
}

func (service *ChatService) runOtherChatProvider(ctx context.Context, execution *chatExecution, thread c.ChatThread, config c.ProviderInstanceConfig, selection *c.ModelSelection, worktree string, env map[string]string, home string) error {
	native, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return err
	}
	resume := ""
	if native != nil {
		if native.ProviderInstanceID != config.InstanceID || native.CWD != worktree || native.Provider != config.Kind || !equalChatAccounts(native.ProviderAccountID, thread.ProviderAccountID) {
			return errors.New("Provider session ownership mismatch")
		}
		if native.ResumeCursor != nil {
			resume = native.ResumeCursor.ThreadID
		}
	}
	prompt, err := chatProviderPrompt(execution.input)
	command := chatDraftNativeCommand(execution.input)
	if err == nil && service.skills != nil {
		prompt, command, err = service.skills.resolveComposerInvocation(ctx, config, worktree, env, execution.input, prompt)
	}
	if err != nil {
		return err
	}
	if thread.IsSideChat() && command == "" && service.storage.sideChatFirstTurn(thread.ID) {
		// Mark where inherited history ends, as Codex does for its side chats.
		prompt = sideChatBoundary + "\n\n" + prompt
	}
	input, err := service.resolveNativeChatAttachments(execution.input, prompt)
	if err != nil {
		return err
	}
	execution.timing.mark("prompt")
	// A Provider process owns its MCP launch, since it can outlive this turn.
	// A configured OpenCode server is shared instead: this Chat's agent tools
	// register with it for the turn.
	var launch mcpLaunch
	if config.Kind == "opencode" && config.ServerURL != nil {
		if launch, err = service.prepareAgentLaunch(ctx, config, worktree, env, config.LaunchArgs, thread.ID); err != nil {
			return err
		}
		defer launch.cleanup()
		config.LaunchArgs = launch.arguments
	}
	p := &chatProviderTurn{home: home, sharedAgent: launch.openCodeAgent, command: command, service: service, execution: execution, thread: thread, config: config, selection: selection, worktree: worktree, nativeID: thread.ID, resume: resume, env: env, input: input, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
	if native != nil {
		p.priorAssistant = native.LastAssistantUUID
		p.claudeFork = native.ClaudeFork
	}
	execution.mu.Lock()
	execution.providerReply = p.reply
	execution.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	switch config.Kind {
	case "claude":
		return p.runClaude(ctx)
	case "pi":
		return p.runPi(ctx)
	case "opencode":
		return p.runOpenCode(ctx)
	}
	return errors.New("Unsupported Chat Provider")
}

func (p *chatProviderTurn) text() string {
	var parts []string
	for _, part := range p.input {
		if part.Type == "text" {
			parts = append(parts, part.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func chatProviderString(value map[string]any, keys ...string) string {
	for _, key := range keys {
		if text, ok := value[key].(string); ok && text != "" {
			return text
		}
	}
	return ""
}
func chatProviderObject(value map[string]any, key string) map[string]any {
	o, _ := value[key].(map[string]any)
	return o
}
