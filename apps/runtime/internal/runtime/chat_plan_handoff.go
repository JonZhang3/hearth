package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// The user can give a finished plan to another agent. The Chat's own agent has no part
// in that: Hearth writes the child's task from the plan, and opens a Turn of the Chat
// that waits for the child like for any other. A child that completes the plan continues
// the Turn, in which the Chat's agent checks the work. One that does not ends it, and
// the decision comes back to the user.

const (
	// planTask introduces the plan to the agent that carries it out.
	planTask = "Implement the following plan. When you are done, report which of its steps are complete, how you checked them, and what is left open."
	// planTaskTaken goes with a plan that another agent left unfinished.
	planTaskTaken = "Another agent began with it and did not finish. Look at what is there already before you go on."
	// planTaskContinued is what a child that did not finish a plan is told to go on.
	planTaskContinued = "Go on with the plan where you stopped. Look at the current state of the files first. When you are done, report on the whole plan."
	// agentPlanNote goes with the result of a child that carried out a plan.
	agentPlanNote = "The user gave the plan of this conversation to this agent. Compare its work with the plan: look at the files, do not rely on the report alone. Do not change anything and do not hand out more work unless the user asked for it. Tell the user what was done, and name each step that is missing or differs."
)

func planUnavailable() error {
	return sshPromptError("CHAT_PLAN_UNAVAILABLE", "This plan is no longer available for execution.")
}

// handOffPlan gives the plan that waits for the user's decision to an agent.
func (s *ChatService) handOffPlan(ctx context.Context, input c.ChatPlanHandOffInput) (*c.ChatThreadSnapshot, error) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	snapshot, err := s.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	parent := snapshot.Thread
	var request c.ChatPlanRequest
	if json.Unmarshal(parent.PendingPlanRequest, &request) != nil || request.ID == "" || request.ID != input.RequestID || snapshot.ActivePlan == nil {
		return nil, planUnavailable()
	}
	// Whoever carries the plan out no longer plans.
	parent.InteractionMode = "default"
	if input.Continue {
		err = s.continuePlan(parent, request, input)
	} else {
		err = s.startPlan(ctx, parent, request, chatPlanMarkdown(*snapshot.ActivePlan), input)
	}
	if err != nil {
		return nil, err
	}
	return s.publish(input.ThreadID)
}

// startPlan makes a child that carries out a plan. The user chose the agent, so its
// permissions need no further question.
func (s *ChatService) startPlan(ctx context.Context, parent c.ChatThread, request c.ChatPlanRequest, plan string, input c.ChatPlanHandOffInput) error {
	var document struct{ Contexts []c.ChatFileContext }
	if len(input.Document) > 0 {
		if err := json.Unmarshal(input.Document, &document); err != nil {
			return err
		}
	}
	index := slices.IndexFunc(document.Contexts, c.ChatFileContext.ValidAgentReference)
	if index < 0 || plan == "" || s.registry == nil || parent.ProviderInstanceID == nil || parent.ModelID == nil {
		return planUnavailable()
	}
	reference := document.Contexts[index]
	view, err := s.registry.Capture()
	if err != nil {
		return err
	}
	settings, err := s.storage.GetProviderApplicationSettings()
	if err != nil {
		return err
	}
	var selection c.ModelSelection
	var profile *c.AgentProfile
	if reference.Profile != "" {
		selection, profile, err = view.profileSelection(settings, agentChoice{profile: reference.Profile})
	} else {
		own := c.ModelSelection{InstanceID: *parent.ProviderInstanceID, Model: *parent.ModelID, Options: parent.ModelOptions}
		selection, err = view.agentSelection(own, settings, reference.ProviderInstanceID, reference.ModelID, reference.ReasoningEffort)
	}
	if err != nil {
		return err
	}
	task := planTask
	if request.Unfinished != nil {
		task += " " + planTaskTaken
	}
	_, err = s.createAgent(ctx, parent, chatAgentRequest{
		Title: planTitle(plan, parent.Title), Prompt: task + "\n\n" + plan, Profile: profile, Confirmed: true,
		ProviderInstanceID: &selection.InstanceID, ModelID: &selection.Model, ModelOptions: selection.Options,
		opens: func(thread *c.ChatThread, write *chatWrite, child string) error {
			name := reference.Label
			if profile != nil {
				name = profile.Name
			} else if entry := view.find(selection.InstanceID); entry != nil {
				name = entry.agentName()
			}
			return openPlanTurn(thread, write, input, c.ChatPlanHandOff{Request: request, AgentID: child, Agent: name})
		},
	}, "")
	return err
}

// continuePlan lets the child that did not finish a plan go on with it.
func (s *ChatService) continuePlan(parent c.ChatThread, request c.ChatPlanRequest, input c.ChatPlanHandOffInput) error {
	unfinished := request.Unfinished
	if unfinished == nil {
		return planUnavailable()
	}
	child, err := s.storage.ReadChatSnapshot(unfinished.AgentID, 1, nil)
	if err != nil {
		return err
	}
	if t := child.Thread; t.ArchivedAt != nil || t.CreatedBy != "agent" || t.ParentThreadID == nil || *t.ParentThreadID != parent.ID {
		return planUnavailable()
	}
	// A child that was stopped keeps its queue paused.
	if err := s.storage.mutateChat(unfinished.AgentID, func(t *c.ChatThread, _ *chatWrite) error {
		if queue := t.MessageQueue; queue != nil && len(queue.Items) == 0 {
			t.MessageQueue = nil
		}
		return nil
	}); err != nil {
		return err
	}
	if err := s.storage.mutateChat(parent.ID, func(thread *c.ChatThread, write *chatWrite) error {
		return openPlanTurn(thread, write, input, c.ChatPlanHandOff{Request: request, AgentID: unfinished.AgentID, Agent: unfinished.Agent})
	}); err != nil {
		return err
	}
	opened, err := s.storage.ReadChatSnapshot(parent.ID, 1, nil)
	if err == nil {
		_, err = s.promptAgent(&opened.Thread, unfinished.AgentID, planTaskContinued, "")
	}
	if err == nil {
		return nil
	}
	// The Turn waits for nobody. It ends, and the decision comes back with the reason.
	if failure := s.storage.mutateChat(parent.ID, func(thread *c.ChatThread, _ *chatWrite) error {
		if held := thread.PlanHandOff; held != nil && held.AgentID == unfinished.AgentID {
			held.Outcome, held.Started, held.Reason = "failed", unfinished.Started, err.Error()
		}
		return nil
	}); failure != nil {
		return errors.Join(err, failure)
	}
	s.mu.Lock()
	s.continueAgentTurnLocked(parent.ID)
	s.mu.Unlock()
	return err
}

// openPlanTurn uses up the user's decision about a plan and opens the Turn that waits for
// the agent. Its message is for the user alone: the Chat's Provider never gets it.
func openPlanTurn(thread *c.ChatThread, write *chatWrite, input c.ChatPlanHandOffInput, held c.ChatPlanHandOff) error {
	var request c.ChatPlanRequest
	if thread.ArchivedAt != nil || thread.Status == "running" || len(thread.PlanExecution) != 0 ||
		json.Unmarshal(thread.PendingPlanRequest, &request) != nil || request.ID != input.RequestID {
		return planUnavailable()
	}
	// The user only pressed a button: the mark keeps the text from counting as their words.
	document, err := withDocumentField(input.Document, "planHandOff", true)
	if err != nil {
		return err
	}
	now, turn := chatNow(), uuid.NewString()
	thread.PendingPlanRequest, thread.InteractionMode = nil, "default"
	beginChatTurnConfiguration(thread)
	thread.Status, thread.ActiveTurnID = "running", nil
	thread.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "running", RequestedAt: now, StartedAt: &now}
	setChatAgentTurn(thread, turn, c.ChatAgentTurnWaiting)
	held.TurnID = turn
	thread.PlanHandOff = &held
	write.Messages = append(write.Messages, c.ChatMessage{ID: input.MessageID, ThreadID: thread.ID, Ordinal: thread.NextOrdinal, LogicalTurnID: turn, Role: "user", Source: "user", Stream: "assistant",
		Content: input.Content, Document: document, InteractionMode: thread.InteractionMode, Status: "done", CreatedAt: now, UpdatedAt: now})
	thread.NextOrdinal++
	thread.MessageCount++
	return nil
}

// holdPlanResultLocked notes what a task came to in the Turn that sent it, if that waits
// for the child to carry out a plan. It reports whether the child does that, and whether
// it completed its Turn: only then does the Chat's agent read the result.
func (s *SQLiteStorage) holdPlanResultLocked(task chatAgentTask, child *c.ChatThread, status string, run *c.ChatAgentRun) (plan, done bool, err error) {
	owning, err := s.chatThreadLocked(task.parent)
	if err != nil {
		return false, false, err
	}
	held := owning.PlanHandOff
	if held == nil || held.TurnID != task.owner || held.AgentID != child.ID {
		return false, false, nil
	}
	held.Outcome, held.Started = status, child.LatestTurn.StartedAt != nil
	if failure := run.Failure; failure != nil {
		reason := failure.Payload["reason"]
		held.Reason, held.UsageLimit = failure.Title, reason == c.ChatFailureUsageLimit || reason == c.ChatFailureOpenCodeFreeUsageLimit
	}
	_, err = s.writeChatThreadLocked(owning)
	return true, status == "done", err
}

// settlePlanHandOff ends a plan's hand-over with the Turn that waited for it. If the agent
// did not complete the plan, or the user stopped it, the decision comes back.
func settlePlanHandOff(thread *c.ChatThread) {
	held := thread.PlanHandOff
	thread.PlanHandOff = nil
	if held == nil || thread.LatestTurn == nil || held.TurnID != thread.LatestTurn.TurnID {
		return
	}
	stopped := held.Outcome == "" && thread.LatestTurn.State == "interrupted"
	if held.Outcome != "failed" && held.Outcome != "canceled" && !stopped {
		return
	}
	request := held.Request
	request.ID = uuid.NewString()
	request.Unfinished = &c.ChatUnfinishedPlan{AgentID: held.AgentID, Agent: held.Agent, Started: held.Started || stopped, Reason: held.Reason, UsageLimit: held.UsageLimit}
	thread.PendingPlanRequest, _ = json.Marshal(request)
	if queue := thread.MessageQueue; queue != nil && len(queue.Items) != 0 {
		queue.Paused, queue.Reason = true, "plan"
	}
}

// withUnfinishedPlan adds to the user's first message after an agent did not finish a
// plan, whether it answers that or the user skipped the decision, what became of the
// plan: the Chat's agent has not seen it.
func withUnfinishedPlan(document json.RawMessage, thread *c.ChatThread) (json.RawMessage, error) {
	unfinished := thread.SkippedPlan
	var request c.ChatPlanRequest
	if json.Unmarshal(thread.PendingPlanRequest, &request) == nil && request.Unfinished != nil {
		unfinished = request.Unfinished
	}
	if unfinished == nil {
		return document, nil
	}
	return withDocumentField(document, "unfinishedPlan", unfinished)
}

// withDocumentField adds a field to a message's document, which may be empty.
func withDocumentField(document json.RawMessage, name string, value any) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if len(document) > 0 {
		if err := json.Unmarshal(document, &fields); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	fields[name] = raw
	return json.Marshal(fields)
}

// unfinishedPlanPrompt tells the Chat's agent who worked on its plan before.
func unfinishedPlanPrompt(plan *c.ChatUnfinishedPlan) string {
	if plan == nil {
		return ""
	}
	ended := "was stopped before it finished"
	if plan.Reason != "" {
		ended = fmt.Sprintf("failed before it finished (%s)", strings.Join(strings.Fields(plan.Reason), " "))
	}
	return "<unfinished_plan>\nAdded by Hearth: the user had given the plan of this conversation to another agent, " + plan.Agent + ", which " + ended +
		". Its changes so far are in the worktree. Look at the current state of the files before you go on; read_thread with threadId " + shortAgentID(plan.AgentID) + " shows what it did.\n</unfinished_plan>"
}

// planTitle is the first heading of a plan, or the title given if it has none.
func planTitle(plan, title string) string {
	for line := range strings.Lines(plan) {
		if text := strings.TrimLeft(strings.TrimSpace(line), "#"); text != strings.TrimSpace(line) && strings.HasPrefix(text, " ") {
			title = strings.TrimSpace(text)
			break
		}
	}
	if runes := []rune(title); len(runes) > 160 {
		title = string(runes[:160])
	}
	return title
}
