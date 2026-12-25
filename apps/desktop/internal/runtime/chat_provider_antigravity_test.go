package runtime

import (
	"encoding/json"
	"strings"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// antigravityActor is an Antigravity CLI that does what each message names.
var antigravityActor = switchStandIn{kind: "antigravity", name: "antigravity", model: "fixture-model", script: `
current, step, session = None, 0, 'fixture-session'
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
