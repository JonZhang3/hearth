package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	"github.com/google/uuid"
)

// askTool shows the question about a plugin's tool in the Chat that wants to use
// it, and waits for the answer or the end of the call. shown is false if it is
// not known which running Chat that is.
func (service *ChatService) askTool(ctx context.Context, question mcpToolCall) (allowed, shown bool) {
	threadID, execution := service.toolExecution(question)
	if execution == nil {
		return false, false
	}
	return service.askInChat(ctx, threadID, execution, map[string]any{"message": question.title(), "command": question.details()})
}

// askInChat shows a yes-or-no question of Hearth's own in a running Chat and
// waits for the answer or the end of the call. shown is false if the Chat could
// not take the question.
func (service *ChatService) askInChat(ctx context.Context, threadID string, execution *chatExecution, question map[string]any) (allowed, shown bool) {
	emit := func(method, request string, params map[string]any) error {
		params["threadId"] = threadID
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		return service.projectProviderTurn(execution, "hearth", threadID, "", codex.Message{Method: method, ID: json.RawMessage(request), Params: raw})
	}
	id := uuid.NewString()
	answer := make(chan bool, 1)
	var settle sync.Once // Either by the user or by the end of the call.
	service.toolQuestions.Store(id, chatProviderReply(func(_ context.Context, decision string, _ map[string][]string) error {
		err := errors.New("the tool call no longer waits for an answer")
		settle.Do(func() { answer <- decision == "accept"; err = nil })
		return err
	}))
	defer service.toolQuestions.Delete(id)
	question["provider"], question["availableDecisions"] = "hearth", []string{"accept", "decline"}
	if err := emit("provider.approval", id, question); err != nil {
		return false, false
	}
	select {
	case allowed = <-answer:
		return allowed, true
	case <-ctx.Done():
	case <-execution.done:
	}
	settle.Do(func() {
		_ = emit("serverRequest/resolved", "", map[string]any{"requestId": id, "cancelled": true, "expired": true})
	})
	return false, true
}

// toolExecution finds the running Chat that made a call. OpenCode serves all its
// Chats from one process, so there only a sole running Chat, or one whose
// conversation the call names, is certain.
func (service *ChatService) toolExecution(question mcpToolCall) (string, *chatExecution) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if id := question.scope.threadID; id != "" {
		return id, service.live[id]
	}
	if !question.scope.sharedProvider {
		return "", nil
	}
	running := map[string]*chatExecution{}
	for id, execution := range service.live {
		if execution != nil && execution.providerInstanceID == question.provider {
			running[id] = execution
		}
	}
	for id, execution := range running {
		if len(running) == 1 {
			return id, execution
		}
		if question.session == "" {
			break
		}
		if native, err := service.storage.readChatNativeSession(id); err == nil && native != nil && native.ResumeCursor != nil && native.ResumeCursor.ThreadID == question.session {
			return id, execution
		}
	}
	return "", nil
}
