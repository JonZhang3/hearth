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

// antigravityActor is an Antigravity CLI that does what each message names.
var antigravityActor = switchStandIn{kind: "antigravity", name: "antigravity", model: "fixture-model", script: `
current, step = None, 0
session = str(uuid.uuid5(uuid.NAMESPACE_URL, root)) # Only one Chat may write a session, also across tests.
def respond(id, **fields): out(jsonrpc='2.0', id=id, **fields)
def request(id, method, **params): out(jsonrpc='2.0', id=id, method=method, params={'sessionId':session, **params})
def update(kind, **fields): out(jsonrpc='2.0', method='session/update', params={'sessionId':session, 'update':{'sessionUpdate':kind, **fields}})
def say(text):
    global step
    step += 2
    # Later steps of a turn open with a blank line.
    update('agent_message_chunk', messageId='step-%d' % step, content={'type':'text', 'text':'\n\n' + text})
def finish(reason='end_turn'):
    global current
    respond(current, result={'stopReason':reason})
    current = None
def tool(status, name, args, **fields): update('tool_call_update', toolCallId='call-' + name, name=name, args=args, status=status, **fields)
changed = {'type':'diff', 'path':os.path.join(os.getcwd(), 'a.txt'), 'oldText':'one\ntwo\n', 'newText':'one\nthree\n'}
for line in sys.stdin:
    event = json.loads(line)
    method, params, id = event.get('method'), event.get('params') or {}, event.get('id')
    if method == 'session/cancel': finish('cancelled')
    elif method == 'session/prompt':
        text = params['prompt'][0]['text']
        with open(os.path.join(root, 'prompts'), 'a') as log: log.write(json.dumps({'session':session, 'text':text}) + '\n')
        if current is not None: # The message joins the turn that runs.
            respond(current, result={'stopReason':'end_turn'})
            current = id
            say('joined: ' + text); finish(); continue
        current = id
        if text == 'edit':
            tool('pending', 'write_file', {'Path':changed['path']})
            request('ask-1', 'session/request_permission', toolCall={'toolCallId':'call-write_file', 'name':'write_file', 'title':'File a.txt', 'args':{'Path':changed['path']}, 'locations':[{'path':changed['path']}]}, options=[{'optionId':'yes', 'kind':'allow_once'}, {'optionId':'no', 'kind':'reject_once'}])
        elif text.startswith('call '): # An MCP tool, as "call name args".
            _, name, args = text.split(' ', 2)
            asked = {'toolCallId':'call-mcp', 'name':name, 'title':'MCP Tool', 'args':json.loads(args)}
            request('ask-3', 'session/request_permission', toolCall=asked, options=[{'optionId':'yes', 'kind':'allow_once'}, {'optionId':'no', 'kind':'reject_once'}])
        elif text == 'question':
            tool('pending', 'ask_question', {})
            request('ask-2', 'elicitation/create', mode='form', toolCallId='call-ask_question', message='Choose', requestedSchema={'type':'object', 'properties':{
                'z':{'type':'string', 'title':'Color?', 'oneOf':[{'const':'1', 'title':'Red'}, {'const':'2', 'title':'Blue'}]}, 'z_other':{'type':'string'},
                'a':{'type':'array', 'title':'Sizes?', 'items':{'anyOf':[{'const':'1', 'title':'S'}, {'const':'2', 'title':'M'}]}}, 'a_other':{'type':'string'},
                'n':{'type':'integer', 'title':'Count?'}}})
        elif text == 'plan':
            path = os.path.join(root, '.gemini', 'antigravity-cli', 'brain', session, 'implementation_plan.md')
            tool('completed', 'write_file', {'Path':path, 'ArtifactMetadata':{'RequestFeedback':True}}, locations=[{'path':path}], content=[{'type':'diff', 'path':path, 'newText':'# The plan'}])
            finish()
        elif text == 'command':
            tool('completed', 'run_command', {'CommandLine':'make'}, rawOutput={'output':'Command exited with code 2.\n\nCommand output:\nbroken', 'exit_code':2})
            say('done'); finish()
        else: say('working')
    elif method is None: # An answer to a request.
        if id == 'ask-1' and event['result']['outcome'].get('optionId') == 'yes': tool('completed', 'write_file', {'Path':changed['path']}, content=[changed])
        say(json.dumps(event['result'], sort_keys=True)); finish()
    elif id is not None:
        if method == 'session/new': json.dump(params, open(os.path.join(root, 'opened'), 'w'))
        values = {'model':'fixture-model', 'thought_level':'effort-antigravity', 'mode':'default'}
        options = [{'id':name, 'currentValue':value, 'options':[{'value':value}]} for name, value in values.items()]
        respond(id, result={'sessionId':session, 'configOptions':options})
`, home: func(config *c.ProviderInstanceConfig, dir string) {
	config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "HOME", Value: dir}, {Name: "USERPROFILE", Value: dir}}
}}

// respond answers the request that the Chat's Provider waits for.
func (f *switchFixture) respond(method string, answer map[string]any) c.ChatActivity {
	f.t.Helper()
	snapshot := awaitChat(f.t, f.storage, "a request", func(snapshot *c.ChatThreadSnapshot) bool { return len(snapshot.PendingInteractions) == 1 })
	request := snapshot.PendingInteractions[0]
	answer["threadId"], answer["requestId"] = "chat", request.RequestID
	params, _ := json.Marshal(answer)
	if _, err := f.service.respondInteraction(f.t.Context(), c.Request{Method: method, Params: params}); err != nil {
		f.t.Fatal(err)
	}
	return request
}

// What Antigravity reports and asks reaches the Chat, and the answers reach
// Antigravity in the form it expects.
func TestAntigravityTurns(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, antigravityActor)
	activity := func(snapshot *c.ChatThreadSnapshot, title string) c.ChatActivity {
		t.Helper()
		for _, activity := range snapshot.Activities {
			if activity.Kind == "tool" && activity.Title == title {
				return activity
			}
		}
		t.Fatalf("no %s in the Chat: %+v", title, snapshot.Activities)
		return c.ChatActivity{}
	}

	f.send("edit")
	f.respond("chat.approval.respond", map[string]any{"decision": "accept"})
	f.replies = append(f.replies, `{"outcome": {"optionId": "yes", "outcome": "selected"}}`)
	edit := activity(settledReplies(t, f.service, f.storage, f.replies...), "write_file")
	if edit.Status != "done" || len(edit.Tool.Changes) != 1 || edit.Tool.Changes[0].Diff != "@@ -1,2 +1,2 @@\n one\n-two\n+three\n" {
		t.Fatalf("the edit shows as %s: %+v", edit.Status, edit.Tool)
	}

	// The questions keep the form's order, without the CLI's remark on them,
	// and an answer that is not a choice goes to the field for it.
	f.send("question")
	asked := f.respond("chat.userInput.respond", map[string]any{"answers": map[string][]string{"z": {"Green"}, "a": {"1", "2"}, "n": {"3"}}})
	var form struct{ Questions []c.ChatQuestion }
	if err := json.Unmarshal(asked.Interaction, &form); err != nil || len(form.Questions) != 3 || form.Questions[0].Title != "Color?" || form.Questions[0].Description != "" || form.Questions[1].Title != "Sizes?" || !form.Questions[1].Multiple {
		t.Fatalf("the form shows as %s: %v", asked.Interaction, err)
	}
	f.replies = append(f.replies, `{"action": "accept", "content": {"a": ["1", "2"], "n": 3, "z_other": "Green"}}`)
	settledReplies(t, f.service, f.storage, f.replies...)

	f.send("command")
	f.replies = append(f.replies, "done")
	command := activity(settledReplies(t, f.service, f.storage, f.replies...), "run_command")
	if command.Status != "failed" || command.Detail != "broken" || command.Payload["target"] != "make" {
		t.Fatalf("the command shows as %s %q: %+v", command.Status, command.Detail, command.Payload)
	}

	f.send("plan")
	f.replies = append(f.replies, "# The plan")
	planned := settledReplies(t, f.service, f.storage, f.replies...)
	if last := planned.Messages[len(planned.Messages)-1]; !last.ProposedPlan {
		t.Fatalf("the plan is an ordinary reply: %+v", last)
	}

	// A message sent into the turn joins it, and both are answered as one.
	f.send("work")
	f.replies = append(f.replies, "working")
	awaitChat(t, f.storage, "the first words", func(snapshot *c.ChatThreadSnapshot) bool {
		return len(assistantReplies(snapshot)) == len(f.replies)
	})
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: "also", Mode: c.ChatSendDirect, CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	f.replies = append(f.replies, "joined: also")
	joined := settledReplies(t, f.service, f.storage, f.replies...)
	if joined.Messages[len(joined.Messages)-1].TurnID != joined.Messages[len(joined.Messages)-4].TurnID {
		t.Fatal("the message sent into the turn began another")
	}

	// A stopped turn leaves the process ready for the next message.
	f.send("work")
	f.replies = append(f.replies, "working")
	awaitChat(t, f.storage, "the first words", func(snapshot *c.ChatThreadSnapshot) bool {
		return len(assistantReplies(snapshot)) == len(f.replies)
	})
	if err := f.service.Interrupt(t.Context(), "chat"); err != nil {
		t.Fatal(err)
	}
	settledReplies(t, f.service, f.storage, f.replies...)
	if keptProcess(f.service) == nil {
		t.Fatal("stopping the turn ended Antigravity")
	}

	// A message it would cut is refused, and never sent.
	before := len(f.prompts(antigravityActor))
	f.send(strings.Repeat("x", antigravityPromptLimit+1))
	if failed := settledReplies(t, f.service, f.storage, f.replies...); failed.Thread.Status != "failed" || len(f.prompts(antigravityActor)) != before {
		t.Fatalf("a message that is too long left the Chat %s", failed.Thread.Status)
	}
}

// A Chat gets Hearth's own tools under names that no server of the user's has.
// Those that only read run without a question, and a lasting choice for another
// MCP tool, which Antigravity does not offer, holds for the Chat's process.
func TestAntigravityMcpTools(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, antigravityActor)
	f.service.AttachBrowserHost(func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult { return c.BrowserAgentResult{} })
	project := filepath.Join(f.root, "worktree", ".agents", antigravityServersFile)
	if err := errors.Join(os.Mkdir(filepath.Dir(project), 0o700), os.WriteFile(project, []byte(`{"mcpServers":{"hearth_browser":{"command":"tool"}}}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	call := func(name, args string, decision string) {
		t.Helper()
		f.send("call " + name + " " + args)
		option := "yes"
		if decision != "" {
			f.respond("chat.approval.respond", map[string]any{"decision": decision})
			if decision == "decline" {
				option = "no"
			}
		}
		f.replies = append(f.replies, `{"outcome": {"optionId": "`+option+`", "outcome": "selected"}}`)
		settledReplies(t, f.service, f.storage, f.replies...)
	}
	call("mcp_hearth_agents_read_thread", "{}", "")
	call("mcp_hearth_agents_create_agent", "{}", "")
	call("mcp_hearth_browser_2_browser_tabs", "{}", "")
	call("mcp_hearth_browser_2_browser_act", `{"action":"click"}`, "decline")
	// The user's own server is no part of Hearth, whatever its tools are called.
	call("mcp_hearth_browser_browser_tabs", "{}", "decline")
	call("call_mcp_tool", `{"ServerName":"docs","ToolName":"lookup","Arguments":{}}`, "acceptForSession")
	call("call_mcp_tool", `{"ServerName":"docs","ToolName":"lookup","Arguments":{}}`, "")
	call("call_mcp_tool", `{"ServerName":"docs","ToolName":"change","Arguments":{}}`, "accept")

	raw, err := os.ReadFile(filepath.Join(f.root, antigravityActor.name, "opened"))
	if err != nil {
		t.Fatal(err)
	}
	var opened struct {
		Servers []struct{ Name string } `json:"mcpServers"`
		Meta    struct {
			Antigravity struct {
				Eager        []string                `json:"eagerMcpServers"`
				SystemPrompt struct{ Append string } `json:"systemPrompt"`
			}
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &opened); err != nil {
		t.Fatal(err)
	}
	if len(opened.Servers) != 2 || opened.Servers[1].Name != "hearth_browser_2" || !slices.Equal(opened.Meta.Antigravity.Eager, []string{"hearth_agents", "hearth_browser_2"}) || !strings.Contains(opened.Meta.Antigravity.SystemPrompt.Append, browserRoutingInstruction) {
		t.Fatalf("the session opened with %s", raw)
	}
}

// A handoff longer than one message arrives whole, in messages Antigravity
// does not cut, with the user's own at the end.
func TestAntigravityPromptsCarryALongHandoff(t *testing.T) {
	t.Parallel()
	paragraphs := strings.Repeat(strings.Repeat("词", 3000)+"\n\n", 60) + "end"
	for name, test := range map[string]struct {
		handoff, message string
		want             int
	}{
		"short":           {"earlier", "go on", 1},
		"paragraphs":      {paragraphs, "go on", 3},
		"one long line":   {strings.Repeat("词", 100_000), "go on", 2},
		"a large message": {strings.Repeat("a", antigravityPromptLimit), strings.Repeat("b", antigravityPromptLimit), 3},
	} {
		prompts, err := antigravityPrompts(test.handoff+"\n\n"+test.message, test.handoff)
		if err != nil || len(prompts) != test.want || !strings.HasSuffix(prompts[len(prompts)-1], test.message) {
			t.Fatalf("%s: %d messages: %v", name, len(prompts), err)
		}
		letters := 0
		for _, prompt := range prompts {
			if len(prompt) > antigravityPromptLimit || strings.ToValidUTF8(prompt, "") != prompt {
				t.Fatalf("%s: Antigravity would cut a message of %d bytes", name, len(prompt))
			}
			letters += strings.Count(prompt, "词")
		}
		if letters != strings.Count(test.handoff, "词") {
			t.Fatalf("%s: the handoff arrived with %d of its letters", name, letters)
		}
	}
}

// A fork, a side chat and an imported session each go on in a session of their own
// with exactly the conversation they show, and none changes the one it came from.
func TestACPAgentsCopyAndImportSessions(t *testing.T) {
	t.Parallel()
	// The files of a session: its messages, and one that changes with each of them.
	for kind, files := range map[string]struct{ transcript, log string }{
		"antigravity": {".gemini/antigravity-cli/conversations/<id>.db", ".gemini/antigravity-cli/conversations/<id>.db-wal"},
		"grok":        {"sessions/worktree/<id>/chat_history.jsonl", "sessions/worktree/<id>/chat_history.jsonl"},
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			testCopiesAndImports(t, kind, files.transcript, files.log)
		})
	}
}

func testCopiesAndImports(t *testing.T, kind, transcript, log string) {
	agent := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == kind })]
	f := newSwitchFixture(t, agent)
	file := func(pattern, session string) string {
		return filepath.Join(f.root, agent.name, filepath.FromSlash(strings.ReplaceAll(pattern, "<id>", session)))
	}
	// texts are the messages and replies in a session.
	texts := func(session string) (all []string) {
		t.Helper()
		raw, err := os.ReadFile(file(transcript, session))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(raw)) {
			if line == "\n" {
				continue // Added by write below.
			}
			var step [2]string
			if err := json.Unmarshal([]byte(line), &step); err != nil {
				t.Fatal(err)
			}
			all = append(all, step[1])
		}
		return all
	}
	// ask sends a message to another Chat than the fixture's.
	ask := func(thread, content string) switchPrompt {
		t.Helper()
		before := len(f.prompts(agent))
		if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: thread, CommandID: uuid.NewString(), MessageID: uuid.NewString(), Content: content, CreatedAt: chatNow()}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "the answer to "+content, func() bool {
			snapshot, err := f.storage.ReadChatSnapshot(thread, 25, nil)
			if err != nil || snapshot.Thread.Status == "failed" {
				t.Fatalf("%s failed: %v", content, err)
			}
			return len(f.prompts(agent)) == before+1 && !f.service.working(thread) && snapshot.Thread.Status != "running"
		})
		return f.prompts(agent)[before]
	}
	if err := f.storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.PlacedElsewhere = true // The test has no Tabs.
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	_, alpha := f.ask(agent, "alpha")
	_, bravo := f.ask(agent, "bravo")
	whole := []string{"alpha", kind + ":alpha", "bravo", kind + ":bravo"}
	snapshot := settledReplies(t, f.service, f.storage, f.replies...)
	fork, err := f.service.forkReply(t.Context(), chatForkInput{ThreadID: "chat", MessageID: snapshot.Messages[1].ID, OperationID: uuid.NewString(), TabID: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	charlie := ask(fork.Snapshot.Thread.ID, "charlie")
	if got := texts(charlie.Session); charlie.Session == alpha.Session || !slices.Equal(got, []string{"alpha", kind + ":alpha", "charlie", kind + ":charlie"}) {
		t.Fatalf("the fork continued %q", got)
	}
	if got := texts(bravo.Session); !slices.Equal(got, whole) {
		t.Fatalf("the fork changed its source to %q", got)
	}

	// A side chat opens while the main Chat works.
	release := f.mark(agent, "hold")
	f.send("delta")
	waitUntil(t, "the main Chat works", func() bool { return len(texts(alpha.Session)) == len(whole)+2 })
	side, err := f.service.CreateSideChat(t.Context(), c.ChatSideCreateInput{ThreadID: "chat", OperationID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	release()
	f.replies = append(f.replies, kind+":delta")
	settledReplies(t, f.service, f.storage, f.replies...)
	question := ask(side.Thread.ID, "echo")
	if got := texts(question.Session); question.Session == alpha.Session || len(got) != len(whole)+4 || !strings.HasPrefix(question.Text, "echo") || !strings.Contains(question.Text, sideReadInstruction("chat")) {
		t.Fatalf("the side chat sent %q in %q", question.Text, got)
	}
	if got := texts(alpha.Session); len(got) != len(whole)+2 {
		t.Fatalf("the side chat changed its parent to %q", got)
	}

	// An idle process has not read what another program added to its session.
	write := func() {
		t.Helper()
		added, err := os.OpenFile(file(log, alpha.Session), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = added.WriteString("\n")
		if err := errors.Join(err, added.Close()); err != nil {
			t.Fatal(err)
		}
	}
	write()
	keptProcess(f.service).process.close()
	f.ask(agent, "foxtrot")
	kept := keptProcess(f.service).process.PID()
	f.ask(agent, "golf")
	if keptProcess(f.service).process.PID() != kept {
		t.Fatal("an unchanged session began another process")
	}
	write()
	f.ask(agent, "hotel")
	if keptProcess(f.service).process.PID() == kept {
		t.Fatal("a process went on without what another program wrote")
	}

	// Only the session no Chat has is new, and it can be continued and rewound.
	id := uuid.NewString()
	var earlier strings.Builder
	for _, step := range [][2]string{{"user", "one"}, {"reply", "first"}, {"user", "two"}, {"reply", "second"}} {
		raw, _ := json.Marshal(step)
		earlier.Write(append(raw, '\n'))
	}
	saved := file(transcript, id)
	if err := errors.Join(os.MkdirAll(filepath.Dir(saved), 0o700), os.WriteFile(filepath.Join(filepath.Dir(saved), "summary.json"), nil, 0o600), os.WriteFile(saved, []byte(earlier.String()), 0o600)); err != nil {
		t.Fatal(err)
	}
	listed, err := f.service.listProviderHistory(t.Context(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, session := range listed.Sessions {
		key, err := parseHistoryKey(session.SessionKey)
		if err != nil {
			t.Fatal(err)
		}
		if key.ID == question.Session {
			t.Fatal("the side chat's session is offered for import")
		}
		if session.ImportedThreadID == "" {
			keys = append(keys, key.ID)
		}
	}
	if !slices.Equal(keys, []string{id}) {
		t.Fatalf("sessions to import: %q, failures %+v", keys, listed.Failures)
	}
	view, err := f.service.sessions.GetWorktree("ws")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := f.service.importProviderHistory(t.Context(), c.ProviderHistoryRequest{WorktreeID: "ws", ProviderInstanceID: agent.id(), SessionKey: historyKey{ID: id}.encode(), TabID: "imported", TargetGroupID: view.FocusedGroupID})
	if err != nil {
		t.Fatal(err)
	}
	thread := imported.Snapshot.Thread.ID
	if india := ask(thread, "india"); india.Session != id || india.Text != "india" {
		t.Fatalf("the imported Chat sent %+v", india)
	}
	messages := imported.Snapshot.Messages
	if len(messages) != 4 || messages[2].Content != "two" {
		t.Fatalf("the imported Chat shows %+v", messages)
	}
	if _, err := f.service.RewindChat(t.Context(), c.ChatRewindInput{ThreadID: thread, MessageID: messages[2].ID, OperationID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	juliet := ask(thread, "juliet")
	if got := texts(juliet.Session); !slices.Equal(got, []string{"one", "first", "juliet", kind + ":juliet"}) {
		t.Fatalf("the rewound Chat continued %q", got)
	}
}

// Replayed history has no message boundaries but the replies. A message is
// editable only where a copy of the session can end right before it.
func TestAntigravityHistoryBoundaries(t *testing.T) {
	t.Parallel()
	plan := filepath.Join("home", "brain", "first-session", "implementation_plan.md")
	raw, _ := json.Marshal(plan)
	var updates []map[string]any
	if err := json.Unmarshal([]byte(`[
 {"sessionUpdate":"session_info_update","title":"Generated"},
 {"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"one"}},
 {"sessionUpdate":"agent_thought_chunk","messageId":"step-1","content":{"type":"text","text":"hm"}},
 {"sessionUpdate":"agent_message_chunk","messageId":"step-1","content":{"type":"text","text":"Writing."}},
 {"sessionUpdate":"tool_call","toolCallId":"plan","name":"write_file","status":"completed","args":{"Path":`+string(raw)+`,"Content":"# The plan"}},
 {"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"two"}},
 {"sessionUpdate":"tool_call","toolCallId":"run","name":"run_command","status":"completed","args":{"CommandLine":"make"},"rawOutput":{"output":"broken","exit_code":2}},
 {"sessionUpdate":"tool_call","toolCallId":"ask","name":"ask_question","status":"completed","args":{"questions":[{"question":"Which?","options":["Red","Blue"],"is_multi_select":true}]}},
 {"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"stopped before a reply"}},
 {"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"four"}},
 {"sessionUpdate":"agent_message_chunk","messageId":"step-9","content":{"type":"text","text":"Done."}},
 {"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"five"}}
]`), &updates); err != nil {
		t.Fatal(err)
	}
	h := historyTranscript{session: historySession{id: "session"}}
	h.session.ProviderKind = "antigravity"
	h.decodeAntigravityHistory(updates, "home")
	var got []string
	for _, message := range h.messages {
		var boundary chatEditBoundary
		_ = json.Unmarshal(message.EditBoundary, &boundary)
		got = append(got, strings.TrimRight(message.Content+" "+boundary.Kind+" "+boundary.NativeID, " "))
	}
	want := []string{"one empty", "hm", "Writing.", "# The plan", "two through-message step-1", "stopped before a reply", "four", "Done.", "five through-message step-9"}
	if !slices.Equal(got, want) || !h.messages[3].ProposedPlan || h.session.Title != "Generated" {
		t.Fatalf("the history reads %q", got)
	}
	if len(h.activities) != 2 || h.activities[0].Status != "failed" || h.activities[0].Detail != "broken" || !strings.Contains(string(h.activities[1].Interaction), `"multiple":true`) {
		t.Fatalf("the tools read %+v", h.activities)
	}
}

// Antigravity in a terminal keeps the database of its session open. A Chat must
// not write that session, while Hearth's own Antigravity process never blocks it.
func TestAntigravitySessionAccessFindsAnotherProgram(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("lsof"); err != nil {
			t.Skip("the check needs lsof on Linux")
		}
	}
	home, session := t.TempDir(), uuid.NewString()
	config := c.ProviderInstanceConfig{Kind: "antigravity"}
	access := func() string {
		return antigravitySessionAccess(t.Context(), config, map[string]string{}, home, session)
	}
	folder := antigravityConversations(config, map[string]string{}, home)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if status := access(); status != "missing" {
		t.Fatalf("a deleted session reported %s, want missing", status)
	}
	database := filepath.Join(folder, session+".db")
	if err := os.WriteFile(database, []byte("stand-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := access(); status != "available" {
		t.Fatalf("a session nobody has open reported %s, want available", status)
	}
	client := startIdleHolder(t, "agy", database)
	if status := access(); status != "occupied" {
		t.Fatalf("a session open in another program reported %s, want occupied", status)
	}
	process := newHolderProcess(client)
	t.Cleanup(process.close)
	if status := access(); status != "available" {
		t.Fatalf("a session open in Hearth's own process reported %s, want available", status)
	}
}

// Antigravity saves a session for each title and commit message. None may appear
// in the user's own list or stay on disk, also after a request that failed.
func TestAntigravityTextLeavesNoSession(t *testing.T) {
	t.Parallel()
	agent := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == "antigravity" })]
	f := newSwitchFixture(t, agent)
	home := filepath.Join(f.root, agent.name)
	directory := filepath.Join(home, ".gemini", "antigravity-cli")
	other := filepath.Join(directory, "brain", uuid.NewString())
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	configs, err := f.storage.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	request := func() (string, error) {
		return generateAntigravityText(t.Context(), configs[slices.IndexFunc(configs, func(config c.ProviderInstanceConfig) bool { return config.InstanceID == agent.id() })], &c.ModelSelection{Model: agent.model}, filepath.Join(f.root, "storage.db"), map[string]string{"HOME": home, "USERPROFILE": home, "PATH": os.Getenv("PATH")}, home, "Name\nthis")
	}
	if answer, err := request(); err != nil || answer != "antigravity:this" {
		t.Fatalf("answered %q: %v", answer, err)
	}
	defer f.mark(agent, "refuse")()
	if answer, err := request(); err == nil {
		t.Fatalf("a failed request answered %q", answer)
	}
	if len(f.prompts(agent)) != 2 {
		t.Fatal("the stand-in was not asked twice")
	}
	sessions, _ := os.ReadDir(filepath.Join(directory, "conversations"))
	records, _ := os.ReadDir(filepath.Join(directory, "brain"))
	if len(sessions) != 0 || len(records) != 1 || records[0].Name() != filepath.Base(other) {
		t.Fatalf("left sessions %v and records %v", sessions, records)
	}
}

// Each group of models has limits of its own. The one with the least left shows,
// and a limit that is off or not metered does not.
func TestAntigravityQuotaWindows(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	session, weekly := antigravityQuotaWindows([]byte(`{"status":"SUCCESS","response":"Gemini Models\t75%\n","command":{"name":"usage","data":{"groups":[
 {"name":"Gemini Models","buckets":[
  {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.75,"reset_time":"2026-01-01T05:00:00Z"},
  {"name":"Five hours","remaining_fraction":0.5,"reset_time":"2026-01-01T03:00:00Z"}]},
 {"name":"Other models","buckets":[
  {"name":"Limit","remaining_fraction":0.25,"reset_time":"2026-01-06T00:00:00Z"},
  {"name":"Off","disabled":true,"remaining_fraction":0,"reset_time":"2026-01-01T03:00:00Z"},
  {"name":"Not metered"}]}]}}}`), now)
	if session == nil || session.UsedPercent != 50 || session.WindowMinutes != 300 || session.ResetsAt == nil || !session.ResetsAt.Equal(now.Add(3*time.Hour)) {
		t.Fatalf("the session window is %+v", session)
	}
	if weekly == nil || weekly.UsedPercent != 75 || weekly.WindowMinutes != 7*24*60 {
		t.Fatalf("the weekly window is %+v", weekly)
	}
}
