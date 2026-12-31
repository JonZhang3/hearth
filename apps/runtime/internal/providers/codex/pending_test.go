package codex

import (
	"slices"
	"sort"
)

// PendingApprovals lists the approvals a user can still answer.
func (s *Session) PendingApprovals() []Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []Approval{}
	for _, pending := range s.approvals {
		if pending.resolved || pending.response != nil || !s.actionableLocked(pending.request.ThreadID, pending.request.TurnID) {
			continue
		}
		request := pending.request
		request.Choices = slices.Clone(request.Choices)
		request.Details = slices.Clone(request.Details)
		result = append(result, request)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

// PendingUserInputs lists the questions a user can still answer.
func (s *Session) PendingUserInputs() []UserInputRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []UserInputRequest{}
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
