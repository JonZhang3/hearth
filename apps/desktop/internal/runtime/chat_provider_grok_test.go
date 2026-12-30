package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// grokActor is a Grok Build CLI that does what each message names.
var grokActor = switchStandIn{kind: "grok", name: "grok", model: "fixture-model", script: `
import threading
current, queued = None, None
session = str(uuid.uuid5(uuid.NAMESPACE_URL, root)) # Only one Chat may write a session, also across tests.
saved = os.path.join(root, 'sessions', 'worktree', session, 'summary.json')
os.makedirs(os.path.dirname(saved), exist_ok=True); open(saved, 'w').close()
def respond(id, **fields): out(jsonrpc='2.0', id=id, **fields)
def request(id, method, **params): out(jsonrpc='2.0', id=id, method=method, params={'sessionId':session, **params})
def notify(method, **params): out(jsonrpc='2.0', method=method, params={'sessionId':session, **params})
def update(kind, **fields): notify('session/update', update={'sessionUpdate':kind, **fields})
def say(text): update('agent_message_chunk', content={'type':'text', 'text':text})
def finish(reason='end_turn'):
    global current
    respond(current, result={'stopReason':reason, '_meta':{'totalTokens':1200}})
    current = None
# The session numbers each turn, also one that answers no message.
def running(turn):
    with open(os.path.join(os.path.dirname(saved), 'chat_history.jsonl'), 'a+') as log:
        log.seek(0); log.write(json.dumps({'type':'user', 'prompt_index':len(log.readlines())}) + '\n')
    notify('_x.ai/queue/changed', entries=[], runningPromptId=turn)
# What Grok reports of a turn that it began by itself.
def ownTurn(text):
    running('task-completed-job'); say(text)
    notify('_x.ai/session/update', update={'sessionUpdate':'turn_completed', 'stop_reason':'end_turn'})
def child(kind, **fields): out(jsonrpc='2.0', method='session/update', params={'sessionId':'child', 'update':{'sessionUpdate':kind, **fields}})
def job(): # The command in the background ends once the test lets it.
    while not os.path.exists(os.path.join(root, 'finish')): time.sleep(.005)
    notify('_x.ai/task_completed', update={'sessionUpdate':'task_completed', 'task_snapshot':{'task_id':'job', 'output':'built\n', 'exit_code':0}})
    ownTurn('the build passed')
def named(name): return {'x.ai/tool':{'name':name}}
# A call names its tool when it begins, and later only what changed.
def begin(id, name, args): update('tool_call', toolCallId=id, title=name, rawInput=args, _meta=named(name))
def ask(id, call, name, args, *options):
    request(id, 'session/request_permission', toolCall={'toolCallId':call, 'title':'Run it', 'rawInput':args, '_meta':named(name)}, options=[{'optionId':option} for option in options])
if 'update' in sys.argv: print(json.dumps({'currentVersion':'99.0.0', 'latestVersion':'99.1.0', 'updateAvailable':True})); sys.exit(0)
if 'mcp' in sys.argv: print(json.dumps([{'name':'hearth_browser', 'command':'tool', 'enabled':True}])); sys.exit(0)
for line in sys.stdin:
    event = json.loads(line)
    method, params, id = event.get('method'), event.get('params') or {}, event.get('id')
    if method == 'session/cancel': finish('cancelled')
    elif method == 'session/prompt':
        text = params['prompt'][0]['text']
        with open(os.path.join(root, 'prompts'), 'a') as log: log.write(json.dumps({'session':session, 'text':text}) + '\n')
        current = id
        running(str(uuid.uuid4()))
        if text == 'build':
            begin('build', 'run_terminal_command', {'command':'make'})
            notify('_x.ai/task_backgrounded', update={'sessionUpdate':'task_backgrounded', 'tool_call_id':'build', 'task_id':'job'})
            update('tool_call_update', toolCallId='build', status='completed', rawOutput={'type':'BackgroundTaskStarted', 'task_id':'job'})
            say('building'); finish(); threading.Thread(target=job, daemon=True).start()
        elif text == 'delegate': # The subagent asks after the turn that began it.
            update('agent_thought_chunk', content={'type':'text', 'text':'thinking'})
            begin('spawn', 'spawn_subagent', {'prompt':'look'})
            notify('_x.ai/session_notification', update={'sessionUpdate':'subagent_spawned', 'child_session_id':'child', 'attempt_id':'1', 'subagent_type':'explore', 'description':'Look around'})
            update('tool_call_update', toolCallId='spawn', status='completed', rawOutput={'type':'Text', 'text':'started'})
            child('user_message_chunk', content={'type':'text', 'text':'look'})
            say('delegated'); finish()
            child('agent_message_chunk', content={'type':'text', 'text':'looking'})
            child('tool_call', toolCallId='look', title='run_terminal_command', rawInput={'command':'ls'}, _meta=named('run_terminal_command'))
            request('ask', 'session/request_permission', toolCall={'toolCallId':'look', 'title':'Run it', '_meta':{'x.ai/requestingSessionId':'child'}}, options=[{'optionId':'allow-once'}, {'optionId':'reject-once'}])
        elif text == 'retry':
            notify('_x.ai/session_notification', update={'sessionUpdate':'retry_state', 'type':'retrying', 'attempt':2, 'max_retries':5, 'reason':'overloaded'})
        elif text == 'link':
            request('ask', '_x.ai/mcp/elicit', mode='url', serverName='docs', message='Sign in', url='https://example.com/in')
        elif text == 'edit':
            begin('edit', 'search_replace', {'file_path':'a.txt'})
            ask('ask', 'edit', 'search_replace', {'file_path':'a.txt'}, 'allow-edits-session', 'allow-once', 'reject-once')
        elif text == 'command':
            begin('command', 'run_terminal_command', {'command':'make'})
            ask('ask', 'command', 'run_terminal_command', {'variant':'Bash', 'command':'make'}, 'always-allow', 'allow-once', 'reject-once', 'reject-always')
        elif text.startswith('call '): # An MCP tool, as "call name args".
            _, name, args = text.split(' ', 2)
            ask('ask', 'mcp', 'use_tool', {'tool_name':name, 'tool_input':json.loads(args)}, 'always-allow', 'allow-once', 'reject-once')
        elif text == 'question':
            begin('question', 'ask_user_question', {})
            request('ask', '_x.ai/ask_user_question', toolCallId='question', questions=[
                {'question':'Color?', 'options':[{'label':'Red', 'description':'Warm'}, {'label':'Blue'}]},
                {'question':'Sizes?', 'multiSelect':True, 'options':[{'label':'S'}, {'label':'M'}]}])
        elif text == 'plan':
            begin('plan', 'exit_plan_mode', {})
            request('ask', '_x.ai/exit_plan_mode', toolCallId='plan', planContent='---\nname: x\n---\n# The plan')
        else: say('working')
    elif method == '_x.ai/interject':
        if params['text'] == 'join': respond(id, result={}); notify('_x.ai/session/steer_settled', state='delivered'); say('joined'); finish()
        else: # The turn has just ended, so the message gets one that answers nobody.
            finish(); respond(id, result={}); say('later')
            notify('_x.ai/session_notification', update={'sessionUpdate':'turn_completed', 'stop_reason':'end_turn'})
    elif method is None: # An answer to a request.
        chosen = event['result'].get('outcome')
        chosen = chosen.get('optionId') if isinstance(chosen, dict) else None
        if text == 'edit':
            update('tool_call_update', toolCallId='edit', status='completed', content=[{'type':'diff', 'path':os.path.join(os.getcwd(), 'a.txt'), 'oldText':'two', 'newText':'2',
                '_meta':{'details':[{'old_string':'two', 'old_line':5, 'new_string':'2', 'new_line':5, 'context_before':'one\n', 'context_after':'three\n', 'line_prefix':''}]}}])
        if text == 'delegate':
            child('tool_call_update', toolCallId='look', status='completed', rawOutput={'type':'Bash', 'output':list(b'a.txt\n'), 'exit_code':0})
            notify('_x.ai/session_notification', update={'sessionUpdate':'subagent_finished', 'child_session_id':'child', 'status':'completed'})
            ownTurn('found a.txt'); continue
        if text == 'command' and chosen == 'allow-once':
            update('tool_call_update', toolCallId='command', status='completed', rawOutput={'type':'Bash', 'output':list(b'broken\n'), 'exit_code':2})
        elif text == 'command':
            update('tool_call_update', toolCallId='command', status='failed', content=[{'type':'content', 'content':{'type':'text', 'text':'Rejected'}}], _meta={'toolNotRun':'rejected'})
        say(json.dumps(event['result'], sort_keys=True)); finish()
    elif id is not None:
        if method == 'session/new': json.dump(params, open(os.path.join(root, 'opened'), 'w'))
        values = {'model':'fixture-model', 'reasoning_effort':'effort-grok'}
        respond(id, result={'sessionId':session, 'configOptions':[{'id':name, 'currentValue':value, 'options':[{'value':value}]} for name, value in values.items()]})
`, home: func(config *c.ProviderInstanceConfig, dir string) {
	config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "GROK_HOME", Value: dir}}
}}

// What Grok reports and asks reaches the Chat, and the answers reach Grok in the form
// it expects.
func TestGrokTurns(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	// ask sends a message, answers what Grok asks and returns the last tool call.
	ask := func(content, method string, answer map[string]any, reply string) (c.ChatActivity, c.ChatActivity) {
		t.Helper()
		f.send(content)
		asked := f.respond(method, answer)
		f.replies = append(f.replies, reply)
		snapshot := settledReplies(t, f.service, f.storage, f.replies...)
		for _, activity := range slices.Backward(snapshot.Activities) {
			if activity.Kind == "tool" && activity.Title != "Diff" {
				return asked, activity
			}
		}
		return asked, c.ChatActivity{}
	}
	_, edit := ask("edit", "chat.approval.respond", map[string]any{"decision": "acceptForSession"}, `{"outcome": {"optionId": "allow-edits-session", "outcome": "selected"}}`)
	if edit.Title != "search_replace" || edit.Status != "done" || len(edit.Tool.Changes) != 1 || edit.Tool.Changes[0].Diff != "@@ -4,3 +4,3 @@\n one\n-two\n+2\n three\n" {
		t.Fatalf("the edit shows as %s %s: %+v", edit.Title, edit.Status, edit.Tool)
	}

	// Grok would remember a lasting choice for later sessions too, so none is offered.
	asked, command := ask("command", "chat.approval.respond", map[string]any{"decision": "accept"}, `{"outcome": {"optionId": "allow-once", "outcome": "selected"}}`)
	if command.Status != "failed" || command.Detail != "broken\n" || command.Payload["target"] != "make" || strings.Contains(string(asked.Interaction), "acceptForSession") {
		t.Fatalf("the command shows as %s %q %+v after %s", command.Status, command.Detail, command.Payload, asked.Interaction)
	}
	_, declined := ask("command", "chat.approval.respond", map[string]any{"decision": "decline"}, `{"outcome": {"optionId": "reject-once", "outcome": "selected"}}`)
	if declined.Status != "failed" || declined.Payload["action"] != "run" || declined.Payload["target"] != "make" {
		t.Fatalf("the declined command shows as %s: %+v", declined.Status, declined.Payload)
	}

	// An answer that is not a choice goes along as a note.
	ask("question", "chat.userInput.respond", map[string]any{"answers": map[string][]string{"0": {"Green"}, "1": {"S", "M"}}},
		`{"annotations": {"Color?": {"notes": "Green"}}, "answers": {"Color?": ["Other"], "Sizes?": ["S", "M"]}, "outcome": "accepted"}`)

	// A question can stay without an answer.
	ask("question", "chat.userInput.respond", map[string]any{"answers": map[string][]string{"1": {"S"}}}, `{"annotations": {}, "answers": {"Sizes?": ["S"]}, "outcome": "accepted"}`)
	if link, _ := ask("link", "chat.approval.respond", map[string]any{"decision": "accept"}, `{"outcome": "accept"}`); !strings.Contains(string(link.Interaction), "https://example.com/in") {
		t.Fatalf("the page to open shows as %s", link.Interaction)
	}

	f.send("plan")
	f.replies = append(f.replies, "# The plan", `{"feedback": "`+grokPlanShown+`", "outcome": "cancelled"}`)
	planned := settledReplies(t, f.service, f.storage, f.replies...)
	if plan := planned.Messages[len(planned.Messages)-2]; !plan.ProposedPlan {
		t.Fatalf("the plan is an ordinary reply: %+v", plan)
	}

	// A message sent into the turn belongs to it, also one that comes too late for
	// Grok to join it.
	work := func() {
		t.Helper()
		f.send("work")
		f.replies = append(f.replies, "working")
		awaitChat(t, f.storage, "the first words", func(snapshot *c.ChatThreadSnapshot) bool {
			return len(assistantReplies(snapshot)) == len(f.replies)
		})
	}
	for message, reply := range map[string]string{"join": "joined", "late": "later"} {
		work()
		if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: message, Mode: c.ChatSendDirect, CreatedAt: chatNow()}); err != nil {
			t.Fatal(err)
		}
		// The answer to it is a reply of its own.
		f.replies = append(f.replies, reply)
		done := settledReplies(t, f.service, f.storage, f.replies...)
		if last := done.Messages[len(done.Messages)-1]; slices.IndexFunc(done.Messages, func(m c.ChatMessage) bool { return m.Content == "work" && m.TurnID == last.TurnID }) < 0 {
			t.Fatalf("the message %q began another turn", message)
		}
	}

	// A stopped turn leaves the process ready for the next message.
	work()
	if err := f.service.Interrupt(t.Context(), "chat"); err != nil {
		t.Fatal(err)
	}
	settledReplies(t, f.service, f.storage, f.replies...)
	if keptProcess(f.service) == nil {
		t.Fatal("stopping the turn ended Grok")
	}
}

// What Grok goes on with after its answer belongs to the Chat: a command in the
// background, whose end begins another reply, and a subagent, which can ask too.
func TestGrokWorkOutlivesItsTurn(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	// tool is the last tool call that the Chat shows, and card the last subagent.
	tool := func(snapshot *c.ChatThreadSnapshot) (tool, card c.ChatActivity) {
		for _, activity := range snapshot.Activities {
			switch {
			case activity.Kind == "tool":
				tool = activity
			case activity.EventType == "chat.agent.execution":
				card = activity
			}
		}
		return tool, card
	}
	f.send("build")
	f.replies = append(f.replies, "building")
	if command, _ := tool(settledReplies(t, f.service, f.storage, f.replies...)); command.Payload["backgroundStatus"] != "running" {
		t.Fatalf("the command in the background shows as %s: %+v", command.Status, command.Payload)
	}
	kept := keptProcess(f.service)
	f.service.providerProcesses.expire(kept)
	if !kept.process.alive() {
		t.Fatal("keeping time ran out on a process with work in the background")
	}
	finish := f.mark(grokActor, "finish")
	f.replies = append(f.replies, "the build passed")
	built := settledReplies(t, f.service, f.storage, f.replies...)
	if command, _ := tool(built); command.Status != "done" || command.Detail != "built\n" || command.Payload["exitCode"] != 0.0 {
		t.Fatalf("the finished command shows as %s %q: %+v", command.Status, command.Detail, command.Payload)
	}
	finish()

	// The turn goes on while the subagent works, so its question has a place.
	f.send("delegate")
	f.replies = append(f.replies, "thinking", "delegated", "found a.txt")
	awaitChat(t, f.storage, "the end of the reasoning", func(snapshot *c.ChatThreadSnapshot) bool {
		return len(snapshot.PendingInteractions) == 1 && slices.ContainsFunc(snapshot.Messages, func(m c.ChatMessage) bool { return m.Content == "thinking" && m.Status == "done" })
	})
	asked := f.respond("chat.approval.respond", map[string]any{"decision": "accept"})
	if !strings.Contains(string(asked.Interaction), "ls") {
		t.Fatalf("the question of the subagent shows as %s", asked.Interaction)
	}
	if row, card := tool(settledReplies(t, f.service, f.storage, f.replies...)); row.Title == "spawn_subagent" || card.Title != "explore" || card.Status != "done" {
		t.Fatalf("the subagent shows as %s %s, after the tool %s", card.Title, card.Status, row.Title)
	}
	// The turn that Grok began by itself has the number between those of the messages.
	last := f.send("edit")
	f.respond("chat.approval.respond", map[string]any{"decision": "decline"})
	f.replies = append(f.replies, `{"outcome": {"optionId": "reject-once", "outcome": "selected"}}`)
	for _, message := range settledReplies(t, f.service, f.storage, f.replies...).Messages {
		var at chatEditBoundary
		if _ = json.Unmarshal(message.EditBoundary, &at); message.ID == last && at.NativeID != "4" {
			t.Fatalf("the message can be edited before number %q, want 4", at.NativeID)
		}
	}
	raw, _ := json.Marshal(chatAgentRequest{ParentThreadID: "chat", AgentID: "child", ThreadID: "child"})
	read, err := f.service.handleAgent(t.Context(), c.Request{Method: "chat.agents.read", Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	detail := read.(*c.ChatAgentDetail)
	if len(detail.Messages) != 2 || detail.Messages[0].Content != "look" || detail.Messages[1].Content != "looking" || detail.Messages[1].Status != "done" || len(detail.Activities) != 1 || detail.Activities[0].Status != "done" {
		t.Fatalf("the transcript of the subagent reads %+v, %+v", detail.Messages, detail.Activities)
	}

	// Stopping a turn ends the work it began. Grok would reply again after it.
	f.send("build")
	f.replies = append(f.replies, "building")
	settledReplies(t, f.service, f.storage, f.replies...)
	kept = keptProcess(f.service)
	f.send("work")
	f.replies = append(f.replies, "working")
	awaitChat(t, f.storage, "the first words", func(snapshot *c.ChatThreadSnapshot) bool {
		return len(assistantReplies(snapshot)) == len(f.replies)
	})
	if err := f.service.Interrupt(t.Context(), "chat"); err != nil {
		t.Fatal(err)
	}
	stopped := settledReplies(t, f.service, f.storage, f.replies...)
	if command, _ := tool(stopped); command.Status != "interrupted" || kept.process.alive() {
		t.Fatalf("the command shows as %s after the user stopped Grok", command.Status)
	}
}

// A message can win the process before a reply that Grok began by itself gets a turn.
// Both keep the names that the history of the session gives their texts.
func TestGrokNamesTheReplyBeforeAMessage(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	f.service.providerProcesses.woke = nil
	f.send("build")
	settledReplies(t, f.service, f.storage, "building")
	kept := keptProcess(f.service)
	f.mark(grokActor, "finish")
	<-kept.idled
	f.send("question")
	f.respond("chat.userInput.respond", map[string]any{"answers": map[string][]string{"1": {"S"}}})
	snapshot := settledReplies(t, f.service, f.storage, "building", "the build passed", `{"annotations": {}, "answers": {"Sizes?": ["S"]}, "outcome": "accepted"}`)
	var names []string
	for _, message := range snapshot.Messages {
		if _, name, found := strings.Cut(message.ItemID, "/"); found {
			names = append(names, name)
		}
	}
	if !slices.Equal(names, []string{"0-1", "1-1", "2-1"}) {
		t.Fatalf("the texts have the names %q", names)
	}
}

// Grok asks the model again after a failure. The Chat shows that until it goes on.
func TestGrokShowsRetries(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	retry := func(snapshot *c.ChatThreadSnapshot) bool {
		return slices.ContainsFunc(snapshot.Activities, func(a c.ChatActivity) bool { return a.Kind == "retry" && a.Status == "running" })
	}
	f.send("retry")
	awaitChat(t, f.storage, "the retry", retry)
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: "join", Mode: c.ChatSendDirect, CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	if retry(settledReplies(t, f.service, f.storage, "joined")) {
		t.Fatal("the retry still shows after the answer")
	}
}

// A Chat gets Hearth's own tools under names that no server of the user's has. Those
// that only read run without a question, and a lasting choice for another MCP tool,
// which Grok would keep for later sessions, holds for the Chat's process.
func TestGrokMcpTools(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	f.service.AttachBrowserHost(func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult { return c.BrowserAgentResult{} })
	call := func(name, args, decision string) {
		t.Helper()
		f.send("call " + name + " " + args)
		option := "allow-once"
		if decision != "" {
			f.respond("chat.approval.respond", map[string]any{"decision": decision})
			if decision == "decline" {
				option = "reject-once"
			}
		}
		f.replies = append(f.replies, `{"outcome": {"optionId": "`+option+`", "outcome": "selected"}}`)
		settledReplies(t, f.service, f.storage, f.replies...)
	}
	call("hearth_agents__read_thread", "{}", "")
	call("hearth_agents__create_agent", "{}", "")
	call("hearth_browser_2__browser_tabs", "{}", "")
	call("hearth_browser_2__browser_act", `{"action":"click"}`, "decline")
	// The user's own server is no part of Hearth, whatever its tools are called.
	call("hearth_browser__browser_tabs", "{}", "decline")
	call("docs__lookup", "{}", "acceptForSession")
	call("docs__lookup", "{}", "")
	call("docs__change", "{}", "accept")

	raw, err := os.ReadFile(filepath.Join(f.root, grokActor.name, "opened"))
	if err != nil {
		t.Fatal(err)
	}
	var opened struct {
		Servers []struct{ Name string } `json:"mcpServers"`
		Meta    struct{ Rules string }  `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &opened); err != nil {
		t.Fatal(err)
	}
	if len(opened.Servers) != 2 || opened.Servers[1].Name != "hearth_browser_2" || !strings.Contains(opened.Meta.Rules, browserRoutingInstruction) {
		t.Fatalf("the session opened with %s", raw)
	}
}

// There are two kinds of Grok, which replay a session differently. In both, a message
// is editable only where a copy of the session can end right before it.
func TestGrokHistoryBoundaries(t *testing.T) {
	t.Parallel()
	user := func(text, meta string) string {
		return `{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"` + text + `"},"_meta":{` + meta + `}}`
	}
	say := func(text string) string {
		return `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"` + text + `"}}`
	}
	tool := func(name, input, rest string) string {
		return `{"sessionUpdate":"tool_call","toolCallId":"` + name + `","status":"completed","rawInput":` + input + `,"_meta":{"x.ai/tool":{"name":"` + name + `"}}` + rest + `}`
	}
	question := tool("ask_user_question", `{"questions":[{"question":"Which?","multiSelect":true,"options":[{"label":"Red"},{"label":"Blue"}]}]}`, `,"rawOutput":{"UserAnswered":{"answers":[{"question":"Which?","picked":["Red"]}]}}`)
	command := tool("run_terminal_command", `{"command":"make"}`, `,"rawOutput":{"type":"Bash","output":[98,97,100],"exit_code":2}`)
	// A turn that Grok began after a command in the background ended has a hidden
	// message. Only one kind of Grok numbers it, and tells how the command ended.
	background := tool("run_terminal_command", `{"command":"make"}`, `,"rawOutput":{"type":"BackgroundTaskStarted","task_id":"job"}`)
	ended := `{"sessionUpdate":"task_completed","task_snapshot":{"task_id":"job","output":"built","exit_code":0}}`
	planned := func(name, input, path string) string {
		return tool(name, input, `,"content":[{"type":"diff","path":"`+path+`","newText":"# The plan"}]`)
	}
	for name, test := range map[string]struct {
		updates []string
		want    []string
		command string // The state of the only tool call, a command in the background.
	}{
		"numbers messages sent into a turn": {
			[]string{
				user("one", `"promptIndex":0`), say("Hello."), user("steer", `"promptIndex":1,"messageId":"`+grokSteerPrefix+`x"`), say("Yes."),
				user("two", `"promptIndex":2`), tool("CreatePlan", `{}`, `,"content":[{"type":"content","content":{"type":"text","text":"# The plan"}}]`), question, command, say("Done."),
			},
			[]string{"one empty", "Hello. [session/0-1]", "steer before-prompt 1", "Yes. [session/0-2]", "two before-prompt 2", "# The plan [plan:CreatePlan]", "Done. [session/2-1]"},
			"",
		},
		"does not number them": {
			[]string{
				user("one", `"promptIndex":0`), say("Hello."), user("steer", `"interjection":true`), say("Yes."),
				user("two", `"promptIndex":1`), planned("write", `{"file_path":"/home/.grok/sessions/project/0d0c5b0e-6a35-4c0f-9d0e-3f1f5a1f8f10/plan.md"}`, "plan.md"), tool("exit_plan_mode", `{}`, ""), question, command, say("Done."),
			},
			[]string{"one empty", "Hello. [session/0-1]", "steer", "Yes. [session/0-2]", "two before-prompt 1", "# The plan [plan:exit_plan_mode]", "Done. [session/1-1]"},
			"",
		},
		"numbers its own turns": {
			[]string{user("one", `"promptIndex":0`), background, say("Hello."), ended, user("built", `"promptIndex":1,"hideFromScrollback":true`), say("Built."), user("two", `"promptIndex":2`), say("Yes.")},
			[]string{"one empty", "Hello. [session/0-1]", "Built. [session/1-1]", "two before-prompt 2", "Yes. [session/2-1]"},
			"done",
		},
		"does not number its own turns": {
			[]string{user("one", `"promptIndex":0`), background, say("Hello."), user("built", `"hideFromScrollback":true`), say("Built."), user("two", `"promptIndex":1`), say("Yes.")},
			[]string{"one empty", "Hello. [session/0-1]", "Built. [session/0-2]", "two before-prompt 1", "Yes. [session/1-1]"},
			"unknown",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var updates []map[string]any
			if err := json.Unmarshal([]byte("["+strings.Join(test.updates, ",")+"]"), &updates); err != nil {
				t.Fatal(err)
			}
			h := historyTranscript{session: historySession{id: "session"}}
			h.session.ProviderKind = "grok"
			h.decodeGrokHistory(updates)
			var got []string
			for _, message := range h.messages {
				text := message.Content
				if message.Role == "assistant" {
					text += " [" + message.ItemID + "]" // The name it has in a Chat.
				}
				var boundary chatEditBoundary
				_ = json.Unmarshal(message.EditBoundary, &boundary)
				got = append(got, strings.TrimRight(text+" "+boundary.Kind+" "+boundary.NativeID, " "))
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("the history reads %q", got)
			}
			if test.command != "" {
				if len(h.activities) != 1 || h.activities[0].Status != test.command {
					t.Fatalf("the command reads %+v, want %s", h.activities, test.command)
				}
				return
			}
			if !h.messages[5].ProposedPlan {
				t.Fatalf("the plan reads as a reply: %q", got)
			}
			if len(h.activities) != 2 || h.activities[0].Status != "resolved" || !strings.Contains(string(h.activities[0].Interaction), `"multiple":true`) || h.activities[1].Status != "failed" || h.activities[1].Detail != "bad" {
				t.Fatalf("the tools read %+v", h.activities)
			}
		})
	}
}

// Grok in a terminal keeps a file of its session open. A Chat must not write that
// session, while one that nobody opened yet, such as a new copy, is free.
func TestGrokSessionAccessFindsAnotherProgram(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("lsof"); err != nil {
			t.Skip("the check needs lsof on Linux")
		}
	}
	for name, files := range map[string]struct{ saved, held string }{
		"a folder per session": {"sessions/project/<id>/summary.json", "sessions/project/<id>/events.jsonl"},
		"shared sessions":      {"agent-host/sessions/<id>/meta.json", "agent-host/session-leases/<id>.lock"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home, session := t.TempDir(), uuid.NewString()
			write := func(pattern string) string {
				t.Helper()
				file := filepath.Join(home, filepath.FromSlash(strings.ReplaceAll(pattern, "<id>", session)))
				if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte("{}"), 0o600)); err != nil {
					t.Fatal(err)
				}
				return file
			}
			access := func(want string) {
				t.Helper()
				if status := grokSessionAccess(t.Context(), home, session); status != want {
					t.Fatalf("the session reported %s, want %s", status, want)
				}
			}
			access("missing")
			write(files.saved)
			access("available")
			held := write(files.held)
			access("available")
			client := startIdleHolder(t, "grok", held)
			access("occupied")
			process := newHolderProcess(client)
			t.Cleanup(process.close)
			access("available") // It is Hearth's own.
		})
	}
}

// Grok saves a session for each title and commit message. None may appear in the
// user's own list or stay on disk, also after a request that failed.
func TestGrokTextLeavesNoSession(t *testing.T) {
	t.Parallel()
	agent := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == "grok" })]
	f := newSwitchFixture(t, agent)
	home := filepath.Join(f.root, agent.name)
	config, err := f.service.registry.Config(agent.id())
	if err != nil {
		t.Fatal(err)
	}
	for _, options := range []map[string]any{nil, {"reasoningEffort": "minimal"}, {"reasoningEffort": "max"}} {
		answer, err := generateGrokText(t.Context(), *config, &c.ModelSelection{Model: agent.model, Options: options}, filepath.Join(f.root, "storage.db"), map[string]string{"GROK_HOME": home, "PATH": os.Getenv("PATH")}, "Name it", "this")
		if err != nil || answer != "grok:this" {
			t.Fatalf("with %v, answered %q: %v", options, answer, err)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(home, "sessions", "worktree")); len(left) != 0 {
		t.Fatalf("left the sessions %v", left)
	}
}

// Only the CLI knows the latest version of its kind and release channel.
func TestGrokNamesItsLatestVersion(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, grokActor)
	config, err := f.service.registry.Config(grokActor.id())
	if err != nil {
		t.Fatal(err)
	}
	if latest, err := (providerVersionReader{}).latest(*config, nil); err != nil || latest == nil || *latest != "99.1.0" {
		t.Fatalf("the latest version reads %v: %v", latest, err)
	}
}

// Each kind of Grok reports the limits of a plan in a form of its own. The limit with
// the least left shows.
func TestGrokQuotaWindows(t *testing.T) {
	t.Parallel()
	reset := time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		answer          string
		session, weekly float64
	}{
		"command line": {`{"status":"ok","windows":[{"period":"5 hours","usedPercent":20,"resetsAtMs":1767657600000},{"period":"weekly","usedPercent":40,"resetsAtMs":1767657600000},{"period":"weekly","usedPercent":60,"resetsAtMs":1767657600000}]}`, 20, 60},
		"agent":        {`{"config":{"creditUsagePercent":35.5,"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","end":"2026-01-06T00:00:00Z"}}}`, 0, 35.5},
		// A limit in money is per month.
		"money":   {`{"config":{"monthlyLimit":{"val":2000},"used":{"val":500},"billingPeriodEnd":"2026-01-06T00:00:00Z"}}`, 0, 25},
		"free":    {`{"config":{"subscriptionTier":"free","currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2025-12-30T00:00:00Z","end":"2026-01-06T00:00:00Z"}}}`, 0, 0},
		"no plan": {`{"status":"modelEndpoint"}`, 0, 0},
	} {
		session, weekly := grokQuotaWindows([]byte(test.answer))
		for _, slot := range []struct {
			window *c.ProviderUsageWindow
			used   float64
		}{{session, test.session}, {weekly, test.weekly}} {
			if (slot.window != nil) != (slot.used != 0) || slot.window != nil && (slot.window.UsedPercent != slot.used || slot.window.ResetsAt == nil || !slot.window.ResetsAt.Equal(reset)) {
				t.Fatalf("%s: a window reads %+v, want %v%%", name, slot.window, slot.used)
			}
		}
	}
	// A plan that nobody used yet has a period without a percentage.
	if _, weekly := grokQuotaWindows([]byte(`{"config":{"subscriptionTier":"supergrok","currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2025-12-30T00:00:00Z","end":"2026-01-06T00:00:00Z"}}}`)); weekly == nil || weekly.UsedPercent != 0 {
		t.Fatalf("an unused plan reads %+v", weekly)
	}
}
