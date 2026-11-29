package codex

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/JonZhang3/hearth/internal/contracts"
	"reflect"
	"slices"
	"sort"
)

// UserInputRequest preserves the Provider's question order and rendering hints.
// Secret answers must not be exposed in ordinary logs or persisted as plain text.
type UserInputRequest struct {
	ID         string              `json:"id"`
	ThreadID   string              `json:"threadId"`
	TurnID     string              `json:"turnId"`
	ItemID     string              `json:"itemId"`
	IsBlocking bool                `json:"isBlocking"`
	Questions  []UserInputQuestion `json:"questions"`
	Details    json.RawMessage     `json:"details"`
}
type UserInputQuestion = contracts.UserInputQuestion
type UserInputOption = contracts.UserInputOption
type UserInputAnswer = contracts.UserInputAnswer
type UserInputResponse = contracts.UserInputResponse
type UserInputReceipt struct {
	ID       string            `json:"id"`
	TurnID   string            `json:"turnId"`
	Response UserInputResponse `json:"response"`
	Status   string            `json:"status"`
}
type pendingUserInput struct {
	request  UserInputRequest
	response *UserInputReceipt
	resolved bool
}

func cloneUserInputResponse(value UserInputResponse) UserInputResponse {
	result := UserInputResponse{Answers: make(map[string]UserInputAnswer, len(value.Answers))}
	for id, answer := range value.Answers {
		result.Answers[id] = UserInputAnswer{Answers: slices.Clone(answer.Answers)}
	}
	return result
}
func cloneUserInputReceipt(value UserInputReceipt) UserInputReceipt {
	value.Response = cloneUserInputResponse(value.Response)
	return value
}
func (s *Session) observeUserInput(message Message) error {
	if message.Method != "item/tool/requestUserInput" {
		return nil
	}
	if !validID(message.ID) {
		return errors.New("user input request identity missing")
	}
	var params struct {
		ThreadID   string              `json:"threadId"`
		TurnID     string              `json:"turnId"`
		ItemID     string              `json:"itemId"`
		IsBlocking *bool               `json:"isBlocking"`
		Questions  []UserInputQuestion `json:"questions"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	if !s.answers(params.ThreadID) {
		return nil
	}
	if params.TurnID == "" || params.ItemID == "" || params.IsBlocking == nil || len(params.Questions) == 0 {
		return errors.New("user input request has incomplete ownership or questions")
	}
	seen := map[string]bool{}
	for _, question := range params.Questions {
		if question.ID == "" || question.Question == "" || seen[question.ID] {
			return errors.New("user input question identity is invalid")
		}
		seen[question.ID] = true
	}
	request := UserInputRequest{ID: string(message.ID), ThreadID: params.ThreadID, TurnID: params.TurnID, ItemID: params.ItemID, IsBlocking: *params.IsBlocking, Questions: params.Questions, Details: slices.Clone(message.Params)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.userInputs == nil {
		s.userInputs = make(map[string]*pendingUserInput)
	}
	if _, exists := s.userInputs[request.ID]; exists {
		return errors.New("user input request identity reused")
	}
	s.userInputs[request.ID] = &pendingUserInput{request: request}
	return nil
}

// PendingUserInputs exposes questions only after their root turn is acknowledged.
// Nonblocking requests are retired by the Provider's resolved notification too.
func (s *Session) PendingUserInputs() []UserInputRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []UserInputRequest{}
	if s.failure != nil || s.active == nil || s.active.terminal || s.active.stop != nil || s.active.id == "" {
		return result
	}
	for _, pending := range s.userInputs {
		if pending.resolved || pending.response != nil || !s.actionableLocked(pending.request.ThreadID, pending.request.TurnID) {
			continue
		}
		request := pending.request
		request.Questions = slices.Clone(request.Questions)
		for i := range request.Questions {
			request.Questions[i].Options = slices.Clone(request.Questions[i].Options)
		}
		request.Details = slices.Clone(request.Details)
		result = append(result, request)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

// AnswerUserInput delivers one immutable response to the original request. Empty
// maps/arrays represent explicit skipped answers; callers must never infer them
// from a timeout. Unknown question IDs and contradictory retries are rejected.
func (s *Session) AnswerUserInput(ctx context.Context, id, turnID string, response UserInputResponse) (UserInputReceipt, error) {
	s.mu.Lock()
	pending := s.userInputs[id]
	if pending == nil || pending.request.TurnID != turnID {
		s.mu.Unlock()
		return UserInputReceipt{}, errors.New("user input belongs to another turn or session")
	}
	response = cloneUserInputResponse(response)
	// Canonicalize empty answer arrays without changing text or user ordering.
	for key, answer := range response.Answers {
		if answer.Answers == nil {
			answer.Answers = []string{}
			response.Answers[key] = answer
		}
	}
	if pending.response != nil {
		result := cloneUserInputReceipt(*pending.response)
		s.mu.Unlock()
		if !reflect.DeepEqual(result.Response, response) {
			return result, errors.New("user input answer already fixed")
		}
		return result, nil
	}
	if pending.resolved || s.failure != nil || s.active == nil || s.active.terminal || s.active.stop != nil || !s.actionableLocked(pending.request.ThreadID, turnID) {
		s.mu.Unlock()
		return UserInputReceipt{}, errors.New("user input is no longer actionable")
	}
	for question := range response.Answers {
		if !slices.ContainsFunc(pending.request.Questions, func(q UserInputQuestion) bool { return q.ID == question }) {
			s.mu.Unlock()
			return UserInputReceipt{}, errors.New("answer refers to an unknown question")
		}
	}
	pending.response = &UserInputReceipt{ID: id, TurnID: turnID, Response: response, Status: "sending"}
	s.mu.Unlock()
	err := s.client.Respond(ctx, json.RawMessage(id), response, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		pending.response.Status = "sent"
	} else {
		pending.response.Status = "unknown"
	}
	return cloneUserInputReceipt(*pending.response), err
}

// Provider-side resolution retires authority without inventing a local answer.
func (s *Session) observeRequestResolved(message Message) error {
	if message.Method != "serverRequest/resolved" {
		return nil
	}
	var params struct {
		ThreadID  string          `json:"threadId"`
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	if !s.answers(params.ThreadID) {
		return nil
	}
	if !validID(params.RequestID) {
		return errors.New("resolved server request identity missing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if pending := s.userInputs[string(params.RequestID)]; pending != nil {
		pending.resolved = true
	}
	if pending := s.approvals[string(params.RequestID)]; pending != nil {
		pending.resolved = true
	}
	return nil
}
