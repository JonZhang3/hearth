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
def named(name): return {'x.ai/tool':{'name':name}}
# A call names its tool when it begins, and later only what changed.
def begin(id, name, args): update('tool_call', toolCallId=id, title=name, rawInput=args, _meta=named(name))
def ask(id, call, name, args, *options):
    request(id, 'session/request_permission', toolCall={'toolCallId':call, 'title':'Run it', 'rawInput':args, '_meta':named(name)}, options=[{'optionId':option} for option in options])
if 'mcp' in sys.argv: print(json.dumps([{'name':'hearth_browser', 'command':'tool', 'enabled':True}])); sys.exit(0)
for line in sys.stdin:
    event = json.loads(line)
    method, params, id = event.get('method'), event.get('params') or {}, event.get('id')
    if method == 'session/cancel': finish('cancelled')
    elif method == 'session/prompt':
        text = params['prompt'][0]['text']
        with open(os.path.join(root, 'prompts'), 'a') as log: log.write(json.dumps({'session':session, 'text':text}) + '\n')
        current = id
        if text == 'edit':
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
	if len(opened.Servers) != 2 || opened.Servers[1].Name != "hearth_browser_2" || opened.Meta.Rules != browserRoutingInstruction {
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
	planned := func(name, input, path string) string {
		return tool(name, input, `,"content":[{"type":"diff","path":"`+path+`","newText":"# The plan"}]`)
	}
	for name, test := range map[string]struct {
		updates []string
		want    []string
	}{
		"numbers messages sent into a turn": {
			[]string{
				user("one", `"promptIndex":0`), say("Hello."), user("steer", `"promptIndex":1,"messageId":"`+grokSteerPrefix+`x"`), say("Yes."),
				user("two", `"promptIndex":2`), tool("CreatePlan", `{}`, `,"content":[{"type":"content","content":{"type":"text","text":"# The plan"}}]`), question, command, say("Done."),
			},
			[]string{"one empty", "Hello. [session/0-1]", "steer before-prompt 1", "Yes. [session/0-2]", "two before-prompt 2", "# The plan [plan:CreatePlan]", "Done. [session/2-1]"},
		},
		"does not number them": {
			[]string{
				user("one", `"promptIndex":0`), say("Hello."), user("steer", `"interjection":true`), say("Yes."),
				user("two", `"promptIndex":1`), planned("write", `{"file_path":"/home/.grok/sessions/project/0d0c5b0e-6a35-4c0f-9d0e-3f1f5a1f8f10/plan.md"}`, "plan.md"), tool("exit_plan_mode", `{}`, ""), question, command, say("Done."),
			},
			[]string{"one empty", "Hello. [session/0-1]", "steer", "Yes. [session/0-2]", "two before-prompt 1", "# The plan [plan:exit_plan_mode]", "Done. [session/1-1]"},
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
			if !slices.Equal(got, test.want) || !h.messages[5].ProposedPlan {
				t.Fatalf("the history reads %q", got)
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
	answer, err := generateGrokText(t.Context(), *config, &c.ModelSelection{Model: agent.model}, filepath.Join(f.root, "storage.db"), map[string]string{"GROK_HOME": home, "PATH": os.Getenv("PATH")}, "Name it", "this")
	if err != nil || answer != "grok:this" {
		t.Fatalf("answered %q: %v", answer, err)
	}
	if left, _ := os.ReadDir(filepath.Join(home, "sessions", "worktree")); len(left) != 0 {
		t.Fatalf("left the sessions %v", left)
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
		"no plan":      {`{"status":"modelEndpoint"}`, 0, 0},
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
}
