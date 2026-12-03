package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Approval describes an exact outstanding app-server request, not permission to
// run arbitrary work. IDs retain their JSON spelling so numeric/string IDs differ.
type Approval struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	ThreadID string   `json:"threadId"`
	TurnID   string   `json:"turnId"`
	ItemID   string   `json:"itemId"`
	Command  string   `json:"command,omitempty"`
	CWD      string   `json:"cwd,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Choices  []string `json:"choices"`
	// Details retains network/filesystem scope and policy proposals for review.
	// A client must not omit requested scope when presenting an approval.
	Details json.RawMessage `json:"details"`
}
type ApprovalDecision struct {
	ID       string `json:"id"`
	TurnID   string `json:"turnId"`
	Decision string `json:"decision"`
	Status   string `json:"status"`
}
type pendingApproval struct {
	resolved bool
	request  Approval
	response *ApprovalDecision
}

func (s *Session) observeApproval(message Message) error {
	if message.Method == "mcpServer/elicitation/request" {
		return s.observeElicitation(message)
	}
	kind := ""
	switch message.Method {
	case "item/commandExecution/requestApproval":
		kind = "command"
	case "item/permissions/requestApproval":
		kind = "permissions"
	case "item/fileChange/requestApproval":
		kind = "file-change"
	default:
		return nil
	}
	if !validID(message.ID) {
		return errors.New("approval request identity missing")
	}
	var params struct {
		ThreadID  string            `json:"threadId"`
		TurnID    string            `json:"turnId"`
		ItemID    string            `json:"itemId"`
		Command   string            `json:"command"`
		CWD       string            `json:"cwd"`
		Reason    string            `json:"reason"`
		Available []json.RawMessage `json:"availableDecisions"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	if !s.answers(params.ThreadID) {
		return nil
	}
	if params.TurnID == "" || params.ItemID == "" {
		return errors.New("approval request has incomplete ownership")
	}
	choices := []string{"accept", "acceptForSession", "decline", "cancel"}
	if kind == "permissions" {
		choices = []string{"accept", "acceptForSession", "decline"}
	} else if params.Available != nil {
		choices = nil
		for index, raw := range params.Available {
			var decision string
			if json.Unmarshal(raw, &decision) == nil && slices.Contains([]string{"accept", "acceptForSession", "acceptAlways", "decline", "cancel"}, decision) && !slices.Contains(choices, decision) {
				choices = append(choices, decision)
			} else if json.Valid(raw) {
				choices = append(choices, "option:"+strconv.Itoa(index))
			}
		}
	}
	request := Approval{ID: string(message.ID), Kind: kind, ThreadID: params.ThreadID, TurnID: params.TurnID, ItemID: params.ItemID, Command: params.Command, CWD: params.CWD, Reason: params.Reason, Choices: choices, Details: slices.Clone(message.Params)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.approvals == nil {
		s.approvals = make(map[string]*pendingApproval)
	}
	if _, exists := s.approvals[request.ID]; exists {
		return errors.New("approval request identity reused")
	}
	s.approvals[request.ID] = &pendingApproval{request: request}
	return nil
}

// PendingApprovals exposes only the active, acknowledged root turn. Requests can
// arrive before turn/start replies, but cannot be authorized before correlation.
func (s *Session) PendingApprovals() []Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []Approval{}
	if s.failure != nil || s.active == nil || s.active.terminal || s.active.stop != nil || s.active.id == "" {
		return result
	}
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

// DecideApproval sends at most one decision for this process-owned request.
// Same-decision retries observe its receipt; a failed write remains uncertain and
// is never resent automatically. Scoped choices retain the exact Provider proposal.
func (s *Session) DecideApproval(ctx context.Context, id, turnID, decision string) (ApprovalDecision, error) {
	s.mu.Lock()
	pending := s.approvals[id]
	if pending != nil && pending.request.Kind == elicitationKind && pending.request.TurnID == "" && s.active != nil {
		pending.request.TurnID = s.active.id
	}
	if pending != nil && pending.request.Kind == elicitationKind && turnID == "" {
		turnID = pending.request.TurnID
	}
	if pending == nil || pending.request.TurnID != turnID {
		s.mu.Unlock()
		return ApprovalDecision{}, errors.New("approval request belongs to another turn or session")
	}
	if pending.response != nil {
		result := *pending.response
		s.mu.Unlock()
		if result.Decision != decision {
			return result, errors.New("approval decision already fixed")
		}
		return result, nil
	}
	if pending.resolved || s.failure != nil || s.active == nil || s.active.terminal || s.active.stop != nil || !s.actionableLocked(pending.request.ThreadID, turnID) || !slices.Contains(pending.request.Choices, decision) {
		s.mu.Unlock()
		return ApprovalDecision{}, errors.New("approval request is no longer actionable or decision is unavailable")
	}
	result := ApprovalDecision{ID: id, TurnID: turnID, Decision: decision, Status: "sending"}
	pending.response = &result
	s.mu.Unlock()
	var wire any = map[string]any{"decision": decision}
	if pending.request.Kind == "permissions" {
		var details struct{ Permissions map[string]json.RawMessage }
		if err := json.Unmarshal(pending.request.Details, &details); err != nil {
			return result, err
		}
		granted := map[string]json.RawMessage{}
		scope := "turn"
		if decision != "decline" {
			for _, key := range []string{"network", "fileSystem"} {
				if raw := details.Permissions[key]; len(raw) > 0 && string(raw) != "null" {
					granted[key] = raw
				}
			}
			if decision == "acceptForSession" {
				scope = "session"
			}
		}
		wire = map[string]any{"permissions": granted, "scope": scope}
	} else if pending.request.Kind == elicitationKind {
		// MCP answers with an action; an approval form has no fields to fill.
		var content any
		if decision == "accept" {
			content = map[string]any{}
		}
		wire = map[string]any{"action": decision, "content": content, "_meta": nil}
	} else if strings.HasPrefix(decision, "option:") {
		index, err := strconv.Atoi(strings.TrimPrefix(decision, "option:"))
		var details struct {
			Available []json.RawMessage `json:"availableDecisions"`
		}
		if err != nil || json.Unmarshal(pending.request.Details, &details) != nil || index < 0 || index >= len(details.Available) {
			return result, errors.New("approval option is unavailable")
		}
		wire = map[string]any{"decision": details.Available[index]}
	}
	err := s.client.Respond(ctx, json.RawMessage(id), wire, nil)
	s.mu.Lock()
	if err == nil {
		pending.response.Status = "sent"
	} else {
		pending.response.Status = "unknown"
	}
	result = *pending.response
	s.mu.Unlock()
	return result, err
}

const elicitationKind = "mcp-elicitation"

// observeElicitation records an MCP server's request for consent, such as
// approving a tool call. Only a request without form fields can be accepted:
// Hearth has no form to collect values, so it may only decline the others.
func (s *Session) observeElicitation(message Message) error {
	if !validID(message.ID) {
		return errors.New("elicitation request identity missing")
	}
	var params struct {
		ThreadID string  `json:"threadId"`
		TurnID   *string `json:"turnId"`
		Message  string  `json:"message"`
	}
	if err := json.Unmarshal(message.Params, &params); err != nil {
		return err
	}
	if !s.answers(params.ThreadID) {
		return nil
	}
	// MCP elicitations may not name their Turn; they belong to the running one.
	turn := ""
	if params.TurnID != nil {
		turn = *params.TurnID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	request := Approval{ID: string(message.ID), Kind: elicitationKind, ThreadID: params.ThreadID, TurnID: turn, Reason: params.Message, Choices: ElicitationChoices(message.Params), Details: slices.Clone(message.Params)}
	if s.approvals == nil {
		s.approvals = make(map[string]*pendingApproval)
	}
	if _, exists := s.approvals[request.ID]; exists {
		return errors.New("approval request identity reused")
	}
	s.approvals[request.ID] = &pendingApproval{request: request}
	return nil
}

// ElicitationChoices are the answers Hearth can give an MCP elicitation.
func ElicitationChoices(params json.RawMessage) []string {
	var request struct {
		Mode   string `json:"mode"`
		Schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(params, &request) == nil && request.Mode == "form" && len(request.Schema.Properties) == 0 {
		return []string{"accept", "decline", "cancel"}
	}
	return []string{"decline", "cancel"}
}
