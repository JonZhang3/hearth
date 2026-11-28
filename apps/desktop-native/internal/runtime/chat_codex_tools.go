package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers/codex"
)

// codexAgentToolNamespace keeps Hearth's agent tools apart from Codex's own
// agent tools, some of which have the same names.
const codexAgentToolNamespace = "hearth_agents"

// codexAgentTools offers Hearth's agent tools to a Codex thread. Codex calls
// them through item/tool/call on the thread that used them, so the shared
// app-server needs no per-Chat listener to tell Chats apart.
func codexAgentTools() []codex.DynamicToolNamespace {
	namespace := codex.DynamicToolNamespace{Name: codexAgentToolNamespace, Description: "Hearth agents: independent child conversations this conversation manages."}
	for _, t := range agentTools() {
		namespace.Tools = append(namespace.Tools, codex.DynamicTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema})
	}
	return []codex.DynamicToolNamespace{namespace}
}

// answerCodexToolCall runs one agent tool call for the Chat whose thread, or
// one of whose Codex sub-agents, made it. The Chat is the one this Turn's
// subscription belongs to, never one named in the call.
func (service *ChatService) answerCodexToolCall(ctx context.Context, session *codex.Session, parent string, message codex.Message) {
	var params struct {
		Namespace *string         `json:"namespace"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	text, ok := "", false
	if err := json.Unmarshal(message.Params, &params); err != nil {
		text = "Invalid tool call"
	} else if params.Namespace == nil || *params.Namespace != codexAgentToolNamespace {
		text = "Unknown tool: " + params.Tool
	} else {
		text = "Unknown tool: " + params.Tool
		for _, t := range agentTools() {
			if t.Name != params.Tool {
				continue
			}
			var err error
			text, err = service.callAgentTool(ctx, parent, t, params.Arguments)
			ok = err == nil
			if err != nil && !errors.Is(err, errAgentToolFailed) {
				text = err.Error()
			}
			break
		}
	}
	reply, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = session.AnswerToolCall(reply, message.ID, text, ok)
}
