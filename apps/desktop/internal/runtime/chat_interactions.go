package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"slices"
	"strings"
)

// Responses are routed to the process that owns the live request. Persisted
// activities are history, never authority to answer a restarted Provider.
func (service *ChatService) respondInteraction(ctx context.Context, request c.Request) (*c.ChatThreadSnapshot, error) {
	var input struct {
		ThreadID      string              `json:"threadId"`
		RequestID     string              `json:"requestId"`
		Decision      string              `json:"decision"`
		Answers       map[string][]string `json:"answers"`
		AnswerDetails json.RawMessage     `json:"answerDetails"`
	}
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if input.ThreadID == "" || input.RequestID == "" {
		return nil, errors.New("interaction identities required")
	}
	service.mu.Lock()
	execution := service.live[input.ThreadID]
	service.mu.Unlock()
	if execution == nil {
		return nil, errors.New("interaction no longer belongs to a live Provider")
	}
	execution.mu.Lock()
	session, reply := execution.session, execution.providerReply
	stopped := !execution.stoppedAt.IsZero()
	execution.mu.Unlock()
	if question, ok := service.toolQuestions.Load(input.RequestID); ok {
		// Hearth asked by itself, whatever the Provider.
		reply = func(ctx context.Context, _, decision string, answers map[string][]string) error {
			return question.(chatProviderReply)(ctx, decision, answers)
		}
	}
	if session == nil && reply == nil || stopped {
		return nil, errors.New("interaction is no longer actionable")
	}
	// Read the activity independently of the loaded conversation page.
	service.storage.mu.Lock()
	var raw string
	err := service.storage.conn.QueryRowContext(ctx, `SELECT snapshot_json FROM chat_activities WHERE thread_id=? AND json_extract(snapshot_json,'$.requestId')=? ORDER BY created_at DESC LIMIT 1`, input.ThreadID, input.RequestID).Scan(&raw)
	service.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var activity c.ChatActivity
	if err = json.Unmarshal([]byte(raw), &activity); err != nil {
		return nil, err
	}
	var params struct {
		TurnID string `json:"turnId"`
	}
	payload, _ := json.Marshal(activity.Payload)
	if err = json.Unmarshal(payload, &params); err != nil {
		return nil, err
	}
	if activity.LogicalTurnID != execution.logicalTurn || activity.Status != "pending" {
		return nil, errors.New("interaction belongs to another turn")
	}
	if request.Method == "chat.approval.respond" {
		if activity.Kind != "approval" {
			return nil, errors.New("request is not an approval")
		}
		if strings.HasPrefix(input.Decision, "accept") {
			if _, err := service.isolateEdited(ctx, input.ThreadID, execution.requestedEdits(activity.Payload)...); err != nil {
				return nil, err
			}
		}
		if reply != nil {
			// The request's advertised choices also constrain direct RPC callers.
			var presentation struct{ Options []struct{ ID string } }
			raw := activity.Interaction
			if len(raw) == 0 {
				raw = projectChatInteraction(activity, chatProviderString(activity.Payload, "provider"))
			}
			if json.Unmarshal(raw, &presentation) != nil || input.Decision == "" || !slices.ContainsFunc(presentation.Options, func(option struct{ ID string }) bool { return option.ID == input.Decision }) {
				return nil, errors.New("Approval decision is not available for this request")
			}
			if err = reply(ctx, input.RequestID, input.Decision, nil); err != nil {
				return nil, err
			}
			activity.Payload["decision"] = input.Decision
		} else {
			receipt, sendErr := session.DecideApproval(ctx, input.RequestID, params.TurnID, input.Decision)
			if sendErr != nil {
				return nil, sendErr
			}
			if receipt.Status != "sent" {
				return nil, errors.New("approval delivery is uncertain; it will not be resent automatically")
			}
			activity.Payload["decision"] = receipt.Decision
		}
	} else if input.Decision != "" {
		capability := map[string]string{"decline": "canDecline", "cancel": "canCancel"}[input.Decision]
		if capability == "" || activity.Kind != "user-input" || reply == nil || activity.Payload[capability] != true {
			return nil, errors.New("Question cannot be declined")
		}
		if err = reply(ctx, input.RequestID, input.Decision, nil); err != nil {
			return nil, err
		}
		activity.Payload["decision"] = input.Decision
	} else {
		if activity.Kind != "user-input" {
			return nil, errors.New("request is not a question")
		}
		var presentation struct{ Questions []c.ChatQuestion }
		if json.Unmarshal(activity.Interaction, &presentation) != nil || len(presentation.Questions) == 0 {
			return nil, errors.New("Question presentation is unavailable")
		}
		safe, details, err := validateChatQuestionAnswers(presentation.Questions, input.Answers, input.AnswerDetails)
		if err != nil {
			return nil, err
		}
		if reply != nil {
			if err = reply(ctx, input.RequestID, "", input.Answers); err != nil {
				return nil, err
			}
		} else {
			response := codex.UserInputResponse{Answers: map[string]codex.UserInputAnswer{}}
			for id, answers := range input.Answers {
				response.Answers[id] = codex.UserInputAnswer{Answers: answers}
			}
			receipt, err := session.AnswerUserInput(ctx, input.RequestID, params.TurnID, response)
			if err != nil {
				return nil, err
			}
			if receipt.Status != "sent" {
				return nil, errors.New("answer delivery is uncertain; it will not be resent automatically")
			}
		}
		activity.Payload["answers"] = safe
		activity.AnswerDetails, _ = json.Marshal(details)

	}
	execution.projectionMu.Lock()
	defer execution.projectionMu.Unlock()
	activity.Status = "resolved"
	activity.UpdatedAt = chatNow()
	if err = service.storage.mutateChat(input.ThreadID, func(thread *c.ChatThread, write *chatWrite) error {
		write.Activities = append(write.Activities, activity)
		return nil
	}); err != nil {
		return nil, err
	}
	if projected := execution.activities["request:"+input.RequestID]; projected != nil {
		*projected = activity
	}
	return service.publish(input.ThreadID)
}

func validateChatQuestionAnswers(questions []c.ChatQuestion, answers map[string][]string, raw json.RawMessage) (map[string][]string, map[string]c.ChatQuestionAnswer, error) {
	invalid := func() (map[string][]string, map[string]c.ChatQuestionAnswer, error) {
		return nil, nil, errors.New("Answer every required question using the available choices")
	}
	safe := map[string][]string{}
	details := map[string]c.ChatQuestionAnswer{}
	given := map[string]c.ChatQuestionAnswer{}
	if len(raw) > 0 && json.Unmarshal(raw, &given) != nil {
		return invalid()
	}
	known := map[string]bool{}
	for _, q := range questions {
		known[q.ID] = true
		values := answers[q.ID]
		if q.Required && len(values) == 0 || !q.Multiple && len(values) > 1 {
			return invalid()
		}
		validOption := func(value string) bool {
			return slices.ContainsFunc(q.Options, func(option c.UserInputOption) bool { return option.Value == value })
		}
		for _, value := range values {
			if (!q.ExactText && strings.TrimSpace(value) == "") || !q.AllowCustom && !validOption(value) {
				return invalid()
			}
		}
		detail, provided := given[q.ID]
		if provided {
			display := detail.Selected
			if detail.Custom != "" || q.ExactText {
				if !q.AllowCustom || len(display) != 0 {
					return invalid()
				}
				value := detail.Custom
				if !q.ExactText {
					value = strings.TrimSpace(value)
				}
				display = []string{value}
			}
			if !slices.Equal(display, values) || slices.ContainsFunc(detail.Selected, func(value string) bool { return !validOption(value) }) {
				return invalid()
			}
		}
		if !q.Secret {
			safe[q.ID] = values
			if provided {
				details[q.ID] = detail
			}
		}
	}
	for id := range answers {
		if !known[id] {
			return invalid()
		}
	}
	for id := range given {
		if !known[id] {
			return invalid()
		}
	}
	return safe, details, nil
}
