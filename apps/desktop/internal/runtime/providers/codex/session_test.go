package codex

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func sessionFixture(t *testing.T, thread string) (*Client, *Session) {
	t.Helper()
	client := fixture(t)
	session := newSession(client, thread)
	t.Cleanup(session.Close)
	return client, session
}
func sessionEvent(t *testing.T, s *Session, method string) Message {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event, ok := <-s.Events():
			if !ok {
				t.Fatalf("session closed: %v", s.Err())
			}
			if event.Method == method {
				return event
			}
		case <-timer.C:
			t.Fatalf("missing %s", method)
		}
	}
}
func turnOptions() TurnOptions {
	return TurnOptions{RuntimeMode: "codex-default", Input: []TurnInput{{Type: "text", Text: "owned work"}}}
}

// A completion arriving before the start acknowledgement must not allow another
// turn until that acknowledgement establishes which operation completed.
func TestSessionCorrelatesEarlyCompletion(t *testing.T) {
	client, session := sessionFixture(t, "early-complete")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan error, 1)
	go func() { _, err := session.Start(ctx, turnOptions()); started <- err }()
	sessionEvent(t, session, "turn/completed")
	if _, err := session.Start(ctx, turnOptions()); err == nil {
		t.Fatal("unacknowledged completion allowed overlapping action")
	}
	if err := client.Notify(ctx, "fixture/release-turn", nil); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	// A new submission now reaches the Provider instead of remaining stuck busy.
	go func() { _, err := session.Start(ctx, turnOptions()); started <- err }()
	sessionEvent(t, session, "turn/completed")
	if err := client.Notify(ctx, "fixture/release-turn", nil); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
}

// A child's or stale turn's completion must never clear the root Chat's active
// execution. An interrupt acknowledgement alone also does not prove completion.
func TestSessionCompletionAndStopOwnership(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := session.Start(ctx, turnOptions())
	if err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "fixture/request")
	for _, owner := range [][2]string{{"child", result.Turn.ID}, {"root", "old-turn"}} {
		if err := client.Request(ctx, "fixture/complete", map[string]any{"threadId": owner[0], "turn": map[string]string{"id": owner[1], "status": "completed"}}, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, "turn/completed")
		if _, err := session.Start(ctx, turnOptions()); err == nil {
			t.Fatal("foreign completion released current action")
		}
	}
	if err := session.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	event := sessionEvent(t, session, "fixture/request")
	var stopped map[string]string
	if err := json.Unmarshal(event.Params, &stopped); err != nil {
		t.Fatal(err)
	}
	if stopped["threadId"] != "root" || stopped["turnId"] != result.Turn.ID {
		t.Fatal("stopped foreign execution")
	}
	if _, err := session.Start(ctx, turnOptions()); err == nil {
		t.Fatal("interrupt ack falsely marked turn completed")
	}
	if err := client.Request(ctx, "fixture/complete", map[string]any{"threadId": "root", "turn": map[string]string{"id": result.Turn.ID, "status": "interrupted"}}, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "turn/completed")
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
}

// Stop must cancel an unknown submission, wait for its process retirement, and
// refuse to reuse that session for a later Chat action.
func TestSessionStopsBeforeAcknowledgement(t *testing.T) {
	_, session := sessionFixture(t, "unacknowledged")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := session.Start(ctx, turnOptions()); result <- err }()
	sessionEvent(t, session, "fixture/request")
	if err := session.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Fatal("stopped submission reported success")
	}
	if _, err := session.Start(ctx, turnOptions()); err == nil {
		t.Fatal("retired session reused")
	}
}

// This transport delays publication of an actual successful response until the
// stop context arrives, reproducing the boundary between RPC and session state.
type acknowledgedTransport struct {
	*Client
	acknowledged chan struct{}
}

func (c *acknowledgedTransport) StartTurn(ctx context.Context, options TurnOptions) (TurnResult, error) {
	result, err := c.Client.StartTurn(ctx, options)
	close(c.acknowledged)
	if err == nil {
		<-ctx.Done()
	}
	return result, err
}

// If acknowledgement wins the cancellation race, Stop must interrupt its exact
// turn instead of assuming context cancellation already terminated execution.
func TestSessionStopAfterRPCBeforeStatePublication(t *testing.T) {
	client := fixture(t)
	transport := &acknowledgedTransport{Client: client, acknowledged: make(chan struct{})}
	session := newSession(transport, "root")
	t.Cleanup(session.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan error, 1)
	go func() { _, err := session.Start(ctx, turnOptions()); started <- err }()
	select {
	case <-transport.acknowledged:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	sessionEvent(t, session, "fixture/request")
	if err := session.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	event := sessionEvent(t, session, "fixture/request")
	var params map[string]string
	if err := json.Unmarshal(event.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params["threadId"] != "root" || params["turnId"] != "owned-turn" {
		t.Fatal("acknowledged action escaped stop")
	}
}

// Approval authority belongs to one acknowledged root turn and one typed request
// identity. Stale/child requests, unavailable choices and conflicting retries
// cannot authorize execution; once Stop is requested, approvals stay retired.
func TestSessionApprovalDecisionOwnership(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	inject := func(id, thread, turn string, choices any) {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": turn, "itemId": "tool", "command": "printf test", "availableDecisions": choices, "additionalPermissions": map[string]any{"network": true}})
		if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(id), Method: "item/commandExecution/requestApproval", Params: params}, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, "item/commandExecution/requestApproval")
	}
	inject(`"child"`, "child", "owned-turn", nil)
	inject(`"old"`, "root", "old-turn", nil)
	if len(session.PendingApprovals()) != 0 {
		t.Fatal("foreign turn exposed actionable approval")
	}
	inject(`42`, "root", "owned-turn", []string{"decline", "cancel"})
	pending := session.PendingApprovals()
	if len(pending) != 1 || pending[0].Command != "printf test" || len(pending[0].Details) == 0 {
		t.Fatal("review scope missing")
	}
	pending[0].Choices[0] = "accept"
	pending[0].Details[0] = 'x'
	if _, err := session.DecideApproval(ctx, `42`, "owned-turn", "accept"); err == nil {
		t.Fatal("caller mutated allowed choices")
	}
	if _, err := session.DecideApproval(ctx, `"42"`, "owned-turn", "decline"); err == nil {
		t.Fatal("string/numeric identity conflated")
	}
	if _, err := session.DecideApproval(ctx, `42`, "old-turn", "decline"); err == nil {
		t.Fatal("stale turn authorized current request")
	}
	decision, err := session.DecideApproval(ctx, `42`, "owned-turn", "decline")
	if err != nil || decision.Status != "sent" {
		t.Fatal("owned decision failed", err)
	}
	received := sessionEvent(t, session, "approval/received")
	if string(received.Params) != `{"decision":"decline"}` {
		t.Fatal("wrong decision delivered")
	}
	retry, err := session.DecideApproval(ctx, `42`, "owned-turn", "decline")
	if err != nil || retry != decision {
		t.Fatal("lost reply could not observe receipt")
	}
	if _, err := session.DecideApproval(ctx, `42`, "owned-turn", "cancel"); err == nil {
		t.Fatal("retry changed decision")
	}
	inject(`"later"`, "root", "owned-turn", nil)
	if err := session.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(session.PendingApprovals()) != 0 {
		t.Fatal("stopped turn still offered approvals")
	}
	if _, err := session.DecideApproval(ctx, `"later"`, "owned-turn", "accept"); err == nil {
		t.Fatal("approval authorized after Stop acknowledgement")
	}
}

// A write whose delivery cannot be established must never be replayed as a fresh
// grant, even when the transport itself could retry the same server request.
func TestSessionApprovalUncertainDeliveryCannotResend(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	request := Message{ID: json.RawMessage(`"uncertain"`), Method: "item/fileChange/requestApproval", Params: json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"patch","grantRoot":"/review-this-scope"}`)}
	if err := client.Request(ctx, "fixture/approval", request, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/fileChange/requestApproval")
	canceled, stop := context.WithCancel(ctx)
	stop()
	first, err := session.DecideApproval(canceled, `"uncertain"`, "owned-turn", "accept")
	if err == nil || first.Status != "unknown" {
		t.Fatal("failed write represented confirmed approval")
	}
	replay, err := session.DecideApproval(ctx, `"uncertain"`, "owned-turn", "accept")
	if err != nil || replay != first || len(session.PendingApprovals()) != 0 {
		t.Fatal("uncertain grant became an actionable retry")
	}
	if _, err := session.DecideApproval(ctx, `"uncertain"`, "owned-turn", "decline"); err == nil {
		t.Fatal("uncertain delivery allowed a contradictory decision")
	}
}

// A request arriving before turn/start acknowledgement cannot be authorized by
// guessing its turn identity, even when the Provider has already created it.
func TestInteractiveRequestsWaitForTurnAcknowledgement(t *testing.T) {
	client := fixture(t)
	transport := &acknowledgedTransport{Client: client, acknowledged: make(chan struct{})}
	session := newSession(transport, "root")
	t.Cleanup(session.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	startCtx, release := context.WithCancel(ctx)
	defer release()
	started := make(chan error, 1)
	go func() { _, err := session.Start(startCtx, turnOptions()); started <- err }()
	select {
	case <-transport.acknowledged:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	request := Message{ID: json.RawMessage(`"early"`), Method: "item/commandExecution/requestApproval", Params: json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"command","command":"printf test"}`)}
	if err := client.Request(ctx, "fixture/approval", request, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/commandExecution/requestApproval")
	if len(session.PendingApprovals()) != 0 {
		t.Fatal("unacknowledged turn exposed approval")
	}
	if _, err := session.DecideApproval(ctx, `"early"`, "owned-turn", "accept"); err == nil {
		t.Fatal("guessed turn authorized execution")
	}
	question := Message{ID: json.RawMessage(`"early-question"`), Method: "item/tool/requestUserInput", Params: json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"question","isBlocking":true,"questions":[{"id":"q","header":"H","question":"Choose"}]}`)}
	if err := client.Request(ctx, "fixture/approval", question, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/tool/requestUserInput")
	if len(session.PendingUserInputs()) != 0 {
		t.Fatal("unacknowledged turn exposed question")
	}
	if _, err := session.AnswerUserInput(ctx, `"early-question"`, "owned-turn", UserInputResponse{}); err == nil {
		t.Fatal("guessed turn received answer")
	}
	release()
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if len(session.PendingUserInputs()) != 1 {
		t.Fatal("acknowledged turn lost questions")
	}
	if len(session.PendingApprovals()) != 1 {
		t.Fatal("acknowledged turn lost its pending request")
	}
}

// A question answer must reach only its acknowledged root turn, retain the exact
// user text, and never be changed or sent twice after a lost acknowledgement.
func TestSessionUserInputOwnershipAndImmutableAnswers(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	inject := func(id, thread, turn string) {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": turn, "itemId": "questions", "isBlocking": false, "questions": []any{map[string]any{"id": "choice", "header": "Pick", "question": "Which option?", "isOther": true, "options": []any{map[string]string{"label": "A", "description": "first"}}}, map[string]any{"id": "secret", "header": "Secret", "question": "Enter secret", "isSecret": true}}})
		if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(id), Method: "item/tool/requestUserInput", Params: params}, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, "item/tool/requestUserInput")
	}
	inject(`"child-question"`, "child", "owned-turn")
	inject(`"stale-question"`, "root", "other-turn")
	inject(`42`, "root", "owned-turn")
	pending := session.PendingUserInputs()
	if len(pending) != 1 || pending[0].ID != "42" || pending[0].IsBlocking || !pending[0].Questions[1].IsSecret {
		t.Fatal("question ownership or rendering hints lost")
	}
	pending[0].Questions[0].Options[0].Label = "mutated"
	pending[0].Details[0] = '!'
	if session.PendingUserInputs()[0].Questions[0].Options[0].Label != "A" {
		t.Fatal("consumer mutated request")
	}
	response := UserInputResponse{Answers: map[string]UserInputAnswer{"choice": {Answers: []string{" custom answer 😀 "}}, "secret": {Answers: []string{"synthetic-test-secret"}}}}
	if _, err := session.AnswerUserInput(ctx, `"42"`, "owned-turn", response); err == nil {
		t.Fatal("numeric identity confused with string")
	}
	if _, err := session.AnswerUserInput(ctx, `42`, "other-turn", response); err == nil {
		t.Fatal("foreign turn answered question")
	}
	if _, err := session.AnswerUserInput(ctx, `42`, "owned-turn", UserInputResponse{Answers: map[string]UserInputAnswer{"foreign": {Answers: []string{"bad"}}}}); err == nil {
		t.Fatal("foreign question answer accepted")
	}
	receipt, err := session.AnswerUserInput(ctx, `42`, "owned-turn", response)
	if err != nil || receipt.Status != "sent" {
		t.Fatal("answer failed", err)
	}
	event := sessionEvent(t, session, "approval/received")
	var delivered UserInputResponse
	if json.Unmarshal(event.Params, &delivered) != nil || delivered.Answers["choice"].Answers[0] != " custom answer 😀 " || delivered.Answers["secret"].Answers[0] != "synthetic-test-secret" {
		t.Fatal("delivered answers changed")
	}
	receipt.Response.Answers["choice"].Answers[0] = "mutated receipt"
	replay, err := session.AnswerUserInput(ctx, `42`, "owned-turn", response)
	if err != nil || replay.Response.Answers["choice"].Answers[0] != " custom answer 😀 " {
		t.Fatal("receipt was mutable", err)
	}
	response.Answers["choice"].Answers[0] = "different answer"
	if _, err := session.AnswerUserInput(ctx, `42`, "owned-turn", response); err == nil {
		t.Fatal("changed answer resent")
	}
	inject(`"stopped"`, "root", "owned-turn")
	if err := session.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if len(session.PendingUserInputs()) != 0 {
		t.Fatal("stopped questions remained actionable")
	}
	if _, err := session.AnswerUserInput(ctx, `"stopped"`, "owned-turn", UserInputResponse{}); err == nil {
		t.Fatal("stopped question accepted an empty answer")
	}
}

// Provider-side resolution and uncertain delivery both retire a question. Neither
// permits new answers, and resolving a foreign thread cannot retire root requests.
func TestSessionResolvedRequestsAndUncertainAnswers(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	inject := func(message Message) {
		t.Helper()
		if err := client.Request(ctx, "fixture/approval", message, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, message.Method)
	}
	params := json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"questions","isBlocking":true,"questions":[{"id":"q","header":"H","question":"Choose"}]}`)
	inject(Message{ID: json.RawMessage(`"question"`), Method: "item/tool/requestUserInput", Params: params})
	inject(Message{Method: "serverRequest/resolved", Params: json.RawMessage(`{"threadId":"child","requestId":"question"}`)})
	if len(session.PendingUserInputs()) != 1 {
		t.Fatal("child resolved root question")
	}
	inject(Message{Method: "serverRequest/resolved", Params: json.RawMessage(`{"threadId":"root","requestId":"question"}`)})
	if len(session.PendingUserInputs()) != 0 {
		t.Fatal("resolved question remained pending")
	}
	if _, err := session.AnswerUserInput(ctx, `"question"`, "owned-turn", UserInputResponse{}); err == nil {
		t.Fatal("provider-resolved question accepted answer")
	}
	inject(Message{ID: json.RawMessage(`"uncertain-input"`), Method: "item/tool/requestUserInput", Params: params})
	canceled, stop := context.WithCancel(ctx)
	stop()
	first, err := session.AnswerUserInput(canceled, `"uncertain-input"`, "owned-turn", UserInputResponse{Answers: map[string]UserInputAnswer{"q": {Answers: []string{"A"}}}})
	if err == nil || first.Status != "unknown" {
		t.Fatal("unconfirmed delivery reported success")
	}
	replay, err := session.AnswerUserInput(ctx, `"uncertain-input"`, "owned-turn", first.Response)
	if err != nil || replay.Status != "unknown" || len(session.PendingUserInputs()) != 0 {
		t.Fatal("uncertain answer retried as fresh input")
	}
	inject(Message{ID: json.RawMessage(`"approval-resolved"`), Method: "item/fileChange/requestApproval", Params: json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"patch"}`)})
	inject(Message{Method: "serverRequest/resolved", Params: json.RawMessage(`{"threadId":"root","requestId":"approval-resolved"}`)})
	if len(session.PendingApprovals()) != 0 {
		t.Fatal("resolved approval remained actionable")
	}
	if _, err := session.DecideApproval(ctx, `"approval-resolved"`, "owned-turn", "accept"); err == nil {
		t.Fatal("resolved approval granted authority")
	}
}

// A scoped approval must deliver exactly the policy proposal the Provider offered;
// replacing it with a blanket accept would authorize a different action.
func TestSessionScopedApprovalRetainsExactProposal(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	proposal := json.RawMessage(`{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["git","fetch","origin"]}}`)
	params, _ := json.Marshal(map[string]any{"threadId": "root", "turnId": "owned-turn", "itemId": "tool", "availableDecisions": []any{proposal, "decline"}})
	if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(`"scoped"`), Method: "item/commandExecution/requestApproval", Params: params}, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/commandExecution/requestApproval")
	if _, err := session.DecideApproval(ctx, `"scoped"`, "owned-turn", "acceptForSession"); err == nil {
		t.Fatal("unoffered session grant accepted")
	}
	if _, err := session.DecideApproval(ctx, `"scoped"`, "owned-turn", "option:1"); err == nil {
		t.Fatal("option index escaped advertised object choice")
	}
	if _, err := session.DecideApproval(ctx, `"scoped"`, "owned-turn", "option:0"); err != nil {
		t.Fatal(err)
	}
	received := sessionEvent(t, session, "approval/received")
	var actual struct {
		Decision json.RawMessage `json:"decision"`
	}
	if err := json.Unmarshal(received.Params, &actual); err != nil || string(actual.Decision) != string(proposal) {
		t.Fatalf("policy proposal changed: %s %v", received.Params, err)
	}
	if _, err := session.DecideApproval(ctx, `"scoped"`, "owned-turn", "decline"); err == nil {
		t.Fatal("decision changed after delivery")
	}
}

// An MCP server asking for consent must receive an MCP action, and Hearth must
// never accept a form it did not fill in on the user's behalf.
func TestSessionMcpConsentAnswersOnlyWhatWasAsked(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	ask := func(id, schema string) {
		params := json.RawMessage(`{"threadId":"root","turnId":null,"serverName":"docs","mode":"form","message":"Allow?","requestedSchema":` + schema + `}`)
		if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(id), Method: "mcpServer/elicitation/request", Params: params}, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, "mcpServer/elicitation/request")
	}
	ask(`"form"`, `{"type":"object","properties":{"token":{"type":"string"}}}`)
	if _, err := session.DecideApproval(ctx, `"form"`, "", "accept"); err == nil {
		t.Fatal("accepted a form with fields no one filled in")
	}
	ask(`"consent"`, `{"type":"object","properties":{}}`)
	if _, err := session.DecideApproval(ctx, `"consent"`, "", "accept"); err != nil {
		t.Fatal(err)
	}
	received := sessionEvent(t, session, "approval/received")
	var actual struct {
		Action   string          `json:"action"`
		Content  json.RawMessage `json:"content"`
		Decision json.RawMessage `json:"decision"`
	}
	if err := json.Unmarshal(received.Params, &actual); err != nil || actual.Action != "accept" || string(actual.Content) != "{}" || actual.Decision != nil {
		t.Fatalf("MCP consent sent as %s %v", received.Params, err)
	}
}

// A Codex sub-agent asks for approval in its own thread and turn. A Chat on
// a shared app-server must be able to answer it while its Turn runs, or the
// sub-agent waits until the Turn ends. A malformed one is the sub-agent's
// problem and must not end the Chat's Turn.
func TestSessionAnswersItsSubAgentsApprovals(t *testing.T) {
	client := fixture(t)
	session := startSession(client, "root", true)
	t.Cleanup(session.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	// A sub-agent's malformed request must not end the Chat's Turn.
	broken, _ := json.Marshal(map[string]any{"threadId": "child", "itemId": "command"})
	if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(`"broken"`), Method: "item/commandExecution/requestApproval", Params: broken}, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/commandExecution/requestApproval")
	params, _ := json.Marshal(map[string]any{"threadId": "child", "turnId": "child-turn", "itemId": "command"})
	if err := client.Request(ctx, "fixture/approval", Message{ID: json.RawMessage(`"child"`), Method: "item/commandExecution/requestApproval", Params: params}, nil); err != nil {
		t.Fatal(err)
	}
	sessionEvent(t, session, "item/commandExecution/requestApproval")
	if _, err := session.DecideApproval(ctx, `"child"`, "child-turn", "accept"); err != nil {
		t.Fatalf("the sub-agent's approval could not be answered: %v", err)
	}
	received := sessionEvent(t, session, "approval/received")
	var actual struct{ Decision string }
	if err := json.Unmarshal(received.Params, &actual); err != nil || actual.Decision != "accept" {
		t.Fatalf("the sub-agent received %s %v", received.Params, err)
	}
}

// The approval response grants only the requested profile for the selected lifetime.
func TestPermissionRequestCannotBroadenOrReplayGrant(t *testing.T) {
	client, session := sessionFixture(t, "root")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := session.Start(ctx, turnOptions()); err != nil {
		t.Fatal(err)
	}
	for _, decision := range []string{"accept", "acceptForSession", "decline"} {
		id := json.RawMessage(`"` + decision + `"`)
		params := json.RawMessage(`{"threadId":"root","turnId":"owned-turn","itemId":"permission","permissions":{"network":null,"fileSystem":{"read":["/allowed"],"write":null}}}`)
		if err := client.Request(ctx, "fixture/approval", Message{ID: id, Method: "item/permissions/requestApproval", Params: params}, nil); err != nil {
			t.Fatal(err)
		}
		sessionEvent(t, session, "item/permissions/requestApproval")
		if _, err := session.DecideApproval(ctx, string(id), "other-turn", decision); err == nil {
			t.Fatal("foreign turn granted permission")
		}
		if _, err := session.DecideApproval(ctx, string(id), "owned-turn", decision); err != nil {
			t.Fatal(err)
		}
		var got struct {
			Scope       string
			Permissions map[string]json.RawMessage
		}
		err := json.Unmarshal(sessionEvent(t, session, "approval/received").Params, &got)
		scope := "turn"
		if decision == "acceptForSession" {
			scope = "session"
		}
		if err != nil || got.Scope != scope || got.Permissions == nil {
			t.Fatalf("wrong grant lifetime: %+v %v", got, err)
		}
		if decision == "decline" {
			if len(got.Permissions) != 0 {
				t.Fatal("decline granted permissions")
			}
		} else if len(got.Permissions) != 1 || string(got.Permissions["fileSystem"]) != `{"read":["/allowed"],"write":null}` {
			t.Fatalf("scope changed: %s", got.Permissions)
		}
	}
}
