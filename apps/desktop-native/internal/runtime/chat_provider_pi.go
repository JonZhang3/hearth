package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/uuid"
)

func (p *chatProviderTurn) runPi(parent context.Context) error {
	if p.thread.InteractionMode == "plan" {
		return errors.New("Pi does not support Plan mode")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	p.env["PI_SKIP_VERSION_CHECK"] = "1"
	args := append(append([]string{}, p.config.LaunchArgs...), "--mode", "rpc")
	if p.resume != "" {
		args = append(args, "--session", p.resume)
	}
	cmd, in, out, err := startCatalogCommand(ctx, p.config.BinaryPath, args, p.options())
	if err != nil {
		return err
	}
	defer p.service.resources.observeProcess(p.thread.WorkspaceID, "chat", p.thread.Title, func() int { return cmd.Process.Pid })()
	defer func() { cancel(); _ = in.Close(); _ = cmd.Wait() }()
	var writeMu sync.Mutex
	send := func(message map[string]any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return json.NewEncoder(in).Encode(message)
	}
	stateID, modelID, promptID, commandID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	command := chatDraftNativeCommand(p.execution.input)
	if err = send(map[string]any{"type": "get_state", "id": stateID}); err != nil {
		return err
	}
	modelProvider, model, ok := strings.Cut(p.selection.Model, "/")
	if !ok {
		return errors.New("Pi model identity has no Provider")
	}
	block := 0
	status := "completed"
	promptSent, promptAccepted, settled := false, false, false
	startPrompt := func() error {
		images := []map[string]string{}
		for _, part := range p.input {
			if part.Type != "image" {
				continue
			}
			meta, data, valid := strings.Cut(part.URL, ",")
			if !valid || !strings.HasPrefix(meta, "data:") || !strings.HasSuffix(meta, ";base64") {
				return errors.New("Invalid Pi image")
			}
			images = append(images, map[string]string{"type": "image", "data": data, "mimeType": strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64")})
		}
		if err := send(map[string]any{"type": "prompt", "id": promptID, "message": p.text(), "images": images}); err != nil {
			return err
		}
		promptSent = true
		return p.started()
	}
	for out.Scan() {
		var event map[string]any
		if err = json.Unmarshal(out.Bytes(), &event); err != nil {
			return err
		}
		switch chatProviderString(event, "type") {
		case "response":
			id := chatProviderString(event, "id")
			if id != stateID && id != modelID && id != promptID && id != commandID {
				continue
			}
			if event["success"] != true {
				return fmt.Errorf("Pi %s failed: %s", chatProviderString(event, "command"), chatProviderString(event, "error"))
			}
			if id == stateID {
				data := chatProviderObject(event, "data")
				cursor := chatProviderString(data, "sessionFile")
				if cursor == "" {
					cursor = p.resume
				}
				if err = p.bind(cursor, chatProviderString(data, "sessionId")); err == nil {
					err = send(map[string]any{"type": "set_model", "id": modelID, "provider": modelProvider, "modelId": model})
				}
			} else if id == modelID {
				if command != "" {
					err = send(map[string]any{"type": "get_commands", "id": commandID})
				} else {
					err = startPrompt()
				}
			} else if id == commandID {
				commands, _ := chatProviderObject(event, "data")["commands"].([]any)
				known := false
				for _, raw := range commands {
					item, _ := raw.(map[string]any)
					if chatProviderString(item, "name") == command {
						known = true
						break
					}
				}
				if !known {
					return errors.New("The Pi command is unavailable in this Workspace")
				}
				err = startPrompt()
			} else {
				promptAccepted = true
				if settled {
					return p.complete(status)
				}
			}
		case "message_start":
			if chatProviderString(chatProviderObject(event, "message"), "role") == "assistant" {
				block++
			}
		case "message_update":
			if !promptSent {
				continue
			}
			part := chatProviderObject(event, "assistantMessageEvent")
			method := "item/agentMessage/delta"
			switch chatProviderString(part, "type") {
			case "thinking_delta":
				method = "item/reasoning/textDelta"
			case "text_delta":
			default:
				continue
			}
			if delta := chatProviderString(part, "delta"); delta != "" {
				err = p.emit(method, map[string]any{"itemId": fmt.Sprintf("%d:%v", block, part["contentIndex"]), "delta": delta}, "")
			}
		case "message_end":
			msg := chatProviderObject(event, "message")
			switch chatProviderString(msg, "stopReason") {
			case "error":
				status = "failed"
			case "aborted":
				status = "interrupted"
			}
		case "extension_ui_request":
			operation, id := chatProviderString(event, "method"), chatProviderString(event, "id")
			if !promptSent || id == "" {
				continue
			}
			switch operation {
			case "select", "confirm", "input", "editor":
			default:
				continue
			}
			event["operation"] = operation
			if prefill := chatProviderString(event, "prefill"); prefill == "" {
				event["prefill"] = chatProviderString(event, "placeholder")
			}
			err = p.request("provider.question", id, event, func(_ context.Context, _ string, answers map[string][]string) error {
				reply := map[string]any{"type": "extension_ui_response", "id": id}
				for _, values := range answers {
					if len(values) == 0 {
						continue
					}
					if operation == "confirm" {
						reply["confirmed"] = values[0] == "true"
					} else {
						reply["value"] = values[0]
					}
				}
				if len(reply) == 2 {
					reply["cancelled"] = true
				}
				return send(reply)
			})
		case "agent_end", "agent_settled":
			if promptSent {
				settled = true
				if promptAccepted {
					return p.complete(status)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	if err = out.Err(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return errors.New("Pi disconnected before the turn settled")
}
