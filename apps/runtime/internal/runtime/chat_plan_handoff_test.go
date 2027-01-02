package runtime

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// An agent that the user gives a plan to has the whole plan and the user's words. The
// Chat's agent hears of it only once the plan is carried out. Until then the decision
// comes back to the user, however the work ended, and whoever goes on knows of it.
func TestPlanGoesToAnotherAgent(t *testing.T) {
	t.Parallel()
	standIn := func(kind string) switchStandIn {
		return switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == kind })]
	}
	from, to := standIn("claude"), standIn("codex")
	f := newSwitchFixture(t, from, to)
	alpha, _ := f.ask(from, "alpha")
	const plan = "# Search the palette\n\n1. Build the index"
	// plans makes the Chat's last reply a plan that waits for the user's decision.
	plans := func() string {
		t.Helper()
		id := uuid.NewString()
		if err := f.storage.mutateChat("chat", func(thread *c.ChatThread, w *chatWrite) error {
			reply := c.ChatMessage{ID: uuid.NewString(), ThreadID: "chat", Ordinal: thread.NextOrdinal, LogicalTurnID: thread.LatestTurn.TurnID, Role: "assistant", Source: "assistant", Stream: "assistant",
				Content: plan, ProposedPlan: true, InteractionMode: "plan", Status: "done", CreatedAt: chatNow(), UpdatedAt: chatNow()}
			thread.NextOrdinal++
			thread.MessageCount++
			thread.InteractionMode = "plan"
			thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: id, MessageID: reply.ID, TurnID: reply.LogicalTurnID})
			w.Messages = append(w.Messages, reply)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	document, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{c.NewAgentReference("ref", to.id(), to.model, "", "Codex")}})
	give := func(request string, goOn bool) (string, error) {
		id := uuid.NewString()
		_, err := f.service.handOffPlan(t.Context(), c.ChatPlanHandOffInput{ThreadID: "chat", RequestID: request, MessageID: id, Content: "@Codex Implement this plan", Document: document, Continue: goOn})
		return id, err
	}
	// returned waits until the decision is the user's again.
	returned := func() c.ChatPlanRequest {
		t.Helper()
		var request c.ChatPlanRequest
		awaitChat(t, f.storage, "the return of the decision", func(s *c.ChatThreadSnapshot) bool {
			return s.Thread.Status != "running" && s.ActivePlan != nil && json.Unmarshal(s.Thread.PendingPlanRequest, &request) == nil
		})
		if request.Unfinished == nil || request.Unfinished.AgentID == "" || request.Unfinished.Agent == "" {
			t.Fatalf("the decision doesn't tell who had the plan: %+v", request)
		}
		waitUntil(t, "the end of the child", func() bool { return !f.service.working(request.Unfinished.AgentID) })
		return request
	}
	seen := len(f.prompts(from))

	release := f.mark(to, "hold")
	first := plans()
	if _, err := give(first, false); err != nil {
		t.Fatal(err)
	}
	if _, err := give(first, false); err == nil {
		t.Fatal("one decision gave the plan away twice")
	}
	waitUntil(t, "the child has the plan", func() bool { return len(f.prompts(to)) == 1 })
	if text := f.prompts(to)[0].Text; !strings.Contains(text, plan) || !strings.Contains(text, "<message>\nalpha\n</message>") {
		t.Fatalf("the child lacks the plan or the user's words:\n%s", text)
	}
	waiting, err := f.storage.ReadChatSnapshot("chat", 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	child := waiting.Agents[0]
	if agent, open := waiting.Thread.AgentTurnState(); !open || agent.Phase != c.ChatAgentTurnWaiting || waiting.Thread.InteractionMode != "default" || child.Title != "Search the palette" {
		t.Fatalf("the Chat should wait for the child: %+v", waiting.Thread)
	}
	if snapshot, err := f.storage.ReadChatSnapshot(child.ID, 1, nil); err != nil || snapshot.Thread.InteractionMode != "default" {
		t.Fatalf("the child should carry the plan out, not plan: %v", err)
	}

	// The user stops the child, and lets it go on.
	stop := func(id string) {
		t.Helper()
		defer f.mark(to, "stop")()
		if err := f.service.stopAgentWork(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
	stop(child.ID)
	stopped := returned()
	if !stopped.Unfinished.Started || stopped.Unfinished.AgentID != child.ID || len(f.prompts(from)) != seen {
		t.Fatalf("a stopped child is the user's matter: %+v", stopped.Unfinished)
	}
	if _, err := give(stopped.ID, true); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the child goes on", func() bool { return len(f.prompts(to)) == 2 })
	if text := f.prompts(to)[1].Text; strings.Contains(text, "Implement this plan") {
		t.Fatalf("a message that Hearth wrote counts as the user's words:\n%s", text)
	}
	release()
	done := awaitChat(t, f.storage, "the check of the work", func(s *c.ChatThreadSnapshot) bool { return s.Thread.Status != "running" && !f.service.working("chat") })
	if prompts := f.prompts(from); len(prompts) != seen+1 || !strings.Contains(prompts[seen].Text, agentPlanNote) || len(done.Thread.PendingPlanRequest) != 0 || done.Thread.PlanHandOff != nil {
		t.Fatalf("the Chat's agent should check the finished work once: %d %+v", len(prompts)-seen, done.Thread)
	}

	// The agent fails, and the Chat's own goes on.
	accept := f.mark(to, "refuse")
	if _, err := give(plans(), false); err != nil {
		t.Fatal(err)
	}
	failed := returned()
	accept()
	if failed.Unfinished.Reason == "" || failed.Unfinished.AgentID == child.ID {
		t.Fatalf("the user should learn why the agent failed: %+v", failed.Unfinished)
	}
	own, _ := json.Marshal(map[string]any{"sourcePlan": chatPlanSource{ThreadID: "chat", MessageID: failed.MessageID, RequestID: failed.ID}})
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: "Proceed", Document: own, CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	awaitChat(t, f.storage, "the work of the Chat's own agent", func(s *c.ChatThreadSnapshot) bool { return s.Thread.Status != "running" && !f.service.working("chat") })
	if prompts := f.prompts(from); len(prompts) != seen+2 || !strings.Contains(prompts[seen+1].Text, shortAgentID(failed.Unfinished.AgentID)) {
		t.Fatalf("the Chat's agent should know who began: %+v", prompts[seen:])
	}

	// The agent fails, and the user skips the decision. The Chat's agent hears of it
	// with the next message, sent or queued, and only with that.
	seen = len(f.prompts(from))
	for _, queued := range []bool{false, true} {
		accept := f.mark(to, "refuse")
		if _, err := give(plans(), false); err != nil {
			t.Fatal(err)
		}
		skipped := returned()
		accept()
		send := func(text string) {
			t.Helper()
			if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: text, Mode: c.ChatSendQueue, CreatedAt: chatNow()}); err != nil {
				t.Fatal(err)
			}
		}
		if queued {
			if err := f.storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
				thread.MessageQueue = &c.ChatMessageQueue{Items: []c.ChatQueuedMessage{{CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: "next", CreatedAt: chatNow()}}, Paused: true, Reason: "plan"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.service.dismissChatPlan("chat", skipped.ID); err != nil {
			t.Fatal(err)
		}
		if queued {
			if _, err := f.service.queueAction("chat", "resume", "", nil); err != nil {
				t.Fatal(err)
			}
		} else {
			send("next")
		}
		idle := func(s *c.ChatThreadSnapshot) bool {
			return s.Thread.Status != "running" && !f.service.working("chat")
		}
		waitUntil(t, "the next message", func() bool { return len(f.prompts(from)) == seen+1 })
		awaitChat(t, f.storage, "the reply", idle)
		send("later")
		waitUntil(t, "the message after it", func() bool { return len(f.prompts(from)) == seen+2 })
		awaitChat(t, f.storage, "the second reply", idle)
		prompts := f.prompts(from)[seen:]
		if !strings.Contains(prompts[0].Text, shortAgentID(skipped.Unfinished.AgentID)) || strings.Contains(prompts[1].Text, "<unfinished_plan>") {
			t.Fatalf("queued %v: the Chat's agent should hear once of the plan that was skipped: %+v", queued, prompts)
		}
		seen += 2
	}

	// The user stops the Chat while the agent works. Going back to before the plan
	// takes the decision along.
	defer f.mark(to, "hold")()
	if _, err := give(plans(), false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the third child has the plan", func() bool { return len(f.prompts(to)) >= 3 })
	stop("chat")
	if halted := returned(); !halted.Unfinished.Started {
		t.Fatalf("the agent had begun: %+v", halted.Unfinished)
	}
	if _, err := f.service.RewindChat(t.Context(), c.ChatRewindInput{ThreadID: "chat", MessageID: alpha, OperationID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	if left, err := f.storage.ReadChatSnapshot("chat", 100, nil); err != nil || len(left.Thread.PendingPlanRequest) != 0 {
		t.Fatalf("the decision outlived its message: %v", err)
	}
}

// A restart ends the agent and the Turn that waits for it, whichever is found first.
func TestPlanDecisionSurvivesARestart(t *testing.T) {
	t.Parallel()
	for _, child := range []string{"a-child", "z-child"} {
		db, _, service := sqliteChatFixture(t, "ws")
		started := chatNow()
		turn := func(id string) c.ChatLatestTurn {
			return c.ChatLatestTurn{TurnID: id, State: "running", StartedAt: &started}
		}
		seedSQLiteThread(t, db, "ws", "main", map[string]any{
			"status": "running", "latestTurn": turn("now"), "agentTurn": c.ChatAgentTurn{LogicalTurnID: "now", Phase: c.ChatAgentTurnWaiting},
			"planHandOff": c.ChatPlanHandOff{TurnID: "now", Request: c.ChatPlanRequest{ID: "used", MessageID: "plan"}, AgentID: child, Agent: "Codex"},
		})
		seedSQLiteThread(t, db, "ws", child, map[string]any{"createdBy": "agent", "parentThreadId": "main", "status": "running", "activeTurnId": "work", "latestTurn": turn("work")})
		db.mu.Lock()
		err := db.recordAgentTaskLocked("main", child, "task", "the plan", "now")
		if err == nil {
			err = db.startAgentTaskLocked(child, "task")
		}
		db.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if err := service.RecoverStartup(); err != nil {
			t.Fatal(err)
		}
		var request c.ChatPlanRequest
		main, err := db.ReadChatSnapshot("main", 1, nil)
		if err != nil || json.Unmarshal(main.Thread.PendingPlanRequest, &request) != nil || request.MessageID != "plan" || request.ID == "used" || request.Unfinished == nil || !request.Unfinished.Started {
			t.Fatalf("the decision is lost: %+v %v", request, err)
		}
	}
}

// Closing Hearth is no failure of an agent at work: the next start finds its Turn
// interrupted, without an error of ours.
func TestClosingInterruptsATurn(t *testing.T) {
	t.Parallel()
	for _, standIn := range switchStandIns {
		if standIn.kind != "codex" && standIn.kind != "claude" && standIn.kind != "pi" {
			continue
		}
		t.Run(standIn.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, standIn)
			defer f.mark(standIn, "hold")()
			if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: "sent", Content: "alpha", CreatedAt: chatNow()}); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, "the agent is at work", func() bool { return len(f.prompts(standIn)) == 1 })
			f.service.Close()
			if err := f.service.RecoverStartup(); err != nil {
				t.Fatal(err)
			}
			snapshot, err := f.storage.ReadChatSnapshot("chat", 100, nil)
			if err != nil {
				t.Fatal(err)
			}
			if turn := snapshot.Thread.LatestTurn; snapshot.Thread.Status != "interrupted" || turn == nil || turn.State != "interrupted" {
				t.Fatalf("the Turn should be interrupted: %+v", snapshot.Thread)
			}
			for _, activity := range snapshot.Activities {
				if activity.Kind == "error" {
					t.Fatalf("closing shows as an error: %q", activity.Title)
				}
			}
		})
	}
}
