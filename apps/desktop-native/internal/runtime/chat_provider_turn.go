package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
	"github.com/google/uuid"
)

type chatProviderReply func(context.Context, string, map[string][]string) error

type chatProviderTurn struct {
	service                     *ChatService
	execution                   *chatExecution
	thread                      c.ChatThread
	config                      c.ProviderInstanceConfig
	selection                   *c.ModelSelection
	workspace, nativeID, resume string
	env                         map[string]string
	input                       []codex.TurnInput
	mu                          sync.Mutex
	replies                     map[string]chatProviderReply
	requestIDs                  map[string]string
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
	return p.service.projectCodex(p.execution, p.nativeID, codex.Message{Method: method, Params: data, ID: id})
}

func (p *chatProviderTurn) bind(cursor string) error {
	if cursor == "" {
		return errors.New("Provider did not return a session identity")
	}
	now := chatNow()
	session := &chatNativeSession{ThreadID: p.thread.ID, Provider: p.config.Kind, ProviderInstanceID: p.config.InstanceID, ProviderAccountID: p.thread.ProviderAccountID, CWD: p.workspace, RuntimeMode: p.thread.RuntimeMode, ModelSelection: p.selection, Status: "ready", CreatedAt: now, UpdatedAt: now}
	session.ResumeCursor = &struct {
		Provider string `json:"provider"`
		ThreadID string `json:"threadId"`
	}{p.config.Kind, cursor}
	return p.service.storage.writeChatNativeSession(session)
}

func (p *chatProviderTurn) started() error {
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
			message.Status, message.TurnID, message.UpdatedAt = "done", p.execution.logicalTurn, chatNow()
			write.Messages = append(write.Messages, *message)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return p.emit("turn/started", nil, "")
}

func (p *chatProviderTurn) complete(status string) error {
	return p.emit("turn/completed", map[string]any{"turn": map[string]string{"id": p.execution.logicalTurn, "status": status}}, "")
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
	p.mu.Lock()
	id := p.requestIDs[providerID]
	active := p.replies[id] != nil
	delete(p.replies, id)
	p.mu.Unlock()
	// When we delivered the reply, respondInteraction owns the answered history.
	if !active {
		return nil
	}
	return p.emit("serverRequest/resolved", map[string]any{"requestId": id, "cancelled": true}, "")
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

func (service *ChatService) runOtherChatProvider(ctx context.Context, execution *chatExecution, thread c.ChatThread, config c.ProviderInstanceConfig, selection *c.ModelSelection, workspace string, env map[string]string) error {
	native, err := service.storage.readChatNativeSession(thread.ID)
	if err != nil {
		return err
	}
	resume := ""
	if native != nil {
		if native.ProviderInstanceID != config.InstanceID || native.CWD != workspace || native.Provider != config.Kind || !equalChatAccounts(native.ProviderAccountID, thread.ProviderAccountID) {
			return errors.New("Provider session ownership mismatch")
		}
		if native.ResumeCursor != nil {
			resume = native.ResumeCursor.ThreadID
		}
	}
	prompt, err := chatProviderPrompt(execution.input)
	if err == nil && service.skills != nil && chatDraftNativeCommand(execution.input) == "" {
		var selectedSkills []string
		for _, span := range core.ReadChatDocument(execution.input.Content, execution.input.Document).Inline {
			if span.Invocation != "" {
				selectedSkills = append(selectedSkills, span.Invocation)
			}
		}
		prompt, err = service.skills.expandComposerSkills(ctx, config, workspace, prompt, execution.input.Content, selectedSkills...)
	}
	if err != nil {
		return err
	}
	input, err := service.resolveNativeChatAttachments(execution.input, prompt)
	if err != nil {
		return err
	}
	launch, err := service.mcp.prepareLaunch(ctx, config, workspace, env, config.LaunchArgs)
	if err != nil {
		return err
	}
	defer launch.cleanup()
	config.LaunchArgs = launch.arguments

	p := &chatProviderTurn{service: service, execution: execution, thread: thread, config: config, selection: selection, workspace: workspace, nativeID: thread.ID, resume: resume, env: env, input: input, replies: map[string]chatProviderReply{}, requestIDs: map[string]string{}}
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

func (p *chatProviderTurn) options() providers.ProbeCommandOptions {
	return providers.ProbeCommandOptions{Cwd: p.workspace, Env: probeEnvironmentEntries(p.env), Kind: p.config.Kind}
}

func chatProviderString(value map[string]any, key string) string {
	s, _ := value[key].(string)
	return s
}
func chatProviderObject(value map[string]any, key string) map[string]any {
	o, _ := value[key].(map[string]any)
	return o
}
