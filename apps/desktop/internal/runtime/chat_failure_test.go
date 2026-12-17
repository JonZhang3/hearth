package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// The cause decides what the user does next: wait for a time, sign in, or just
// try again. A wrong one sends them to do something that cannot help.
func TestChatFailureCauseFollowsTheProvider(t *testing.T) {
	t.Parallel()
	now := time.Unix(1797440000, 0)
	object := func(text string) (value map[string]any) {
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	claude := func(result, reply, limit string) error {
		return claudeTurnFailure(errors.New("failed"), object(result), object(reply), object(limit))
	}
	codexInfo := func(info string, resets time.Time) error {
		return codexTurnFailure("failed", object(`{"info":` + info + `}`)["info"], func() time.Time { return resets }, now)
	}
	// Codex names the end in local time, which its own limits do not always say.
	codexSays := func(when string) error {
		return codexTurnFailure("You’ve hit your usage limit. "+when+".", "usageLimitExceeded", func() time.Time { return time.Time{} }, now.In(time.FixedZone("", 8*60*60)))
	}
	text := func(message string) error { return readChatFailure(errors.New(message), message, now) }
	rejected := `{"status":"rejected","resetsAt":1797443600}`
	for name, test := range map[string]struct {
		failure error
		reason  any
		resets  any
	}{
		"Claude limit":                  {claude(`{"api_error_status":429}`, `{"error":"rate_limit","api_error_params":{"rate_limit_info":`+rejected+`}}`, `null`), c.ChatFailureUsageLimit, "2026-12-16T17:53:20Z"},
		"Claude limit, older CLI":       {claude(`{}`, `{"error":"rate_limit"}`, rejected), c.ChatFailureUsageLimit, "2026-12-16T17:53:20Z"},
		"Claude API busy":               {claude(`{"api_error_status":429}`, `{"error":"rate_limit"}`, `{"status":"allowed_warning"}`), c.ChatFailureProviderBusy, nil},
		"Claude signed out":             {claude(`{"api_error_status":401}`, `{"error":"authentication_failed"}`, `null`), c.ChatFailureSignIn, nil},
		"Claude refused":                {claude(`{"api_error_status":403}`, `{"error":"authentication_failed"}`, `null`), nil, nil},
		"Claude error after a limit":    {claude(`{"api_error_status":400}`, `{"error":"unknown"}`, rejected), nil, nil},
		"Codex limit":                   {codexInfo(`"usageLimitExceeded"`, now), c.ChatFailureUsageLimit, "2026-12-16T16:53:20Z"},
		"Codex limit of unknown length": {codexInfo(`"usageLimitExceeded"`, time.Time{}), c.ChatFailureUsageLimit, nil},
		"Codex limit until later today": {codexSays("Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 5:52 AM"), c.ChatFailureUsageLimit, "2026-12-16T21:52:00Z"},
		"Codex limit until another day": {codexSays("Try again at Dec 23rd, 2026 5:52 PM"), c.ChatFailureUsageLimit, "2026-12-23T09:52:00Z"},
		"Codex signed out":              {codexInfo(`{"responseTooManyFailedAttempts":{"httpStatusCode":401}}`, now), c.ChatFailureSignIn, nil},
		"Codex busy":                    {codexInfo(`{"responseStreamDisconnected":{"httpStatusCode":503}}`, now), c.ChatFailureProviderBusy, nil},
		"Codex other":                   {codexInfo(`"badRequest"`, now), nil, nil},
		"Pi ChatGPT limit":              {text("You have hit your ChatGPT usage limit (plus plan). Try again in ~60 min."), c.ChatFailureUsageLimit, "2026-12-16T17:53:20Z"},
		"Pi without a key":              {text("No API key found for anthropic."), c.ChatFailureSignIn, nil},
		"Pi busy":                       {text(`529: {"type":"overloaded_error"}`), c.ChatFailureProviderBusy, nil},
		"numbers are not a status":      {text("Read 429 lines and 401 files before the tool failed"), nil, nil},
		"OpenCode provider sign-in":     {openCodeResponseError(object(`{"name":"ProviderAuthError","data":{"message":"x"}}`)), c.ChatFailureSignIn, nil},
		"OpenCode provider out of work": {openCodeResponseError(object(`{"name":"APIError","data":{"message":"x","statusCode":503}}`)), c.ChatFailureProviderBusy, nil},
		"session deleted elsewhere":     {sshPromptError("PROVIDER_SESSION_MISSING", "gone"), c.ChatFailureSessionMissing, nil},
	} {
		if payload := chatFailurePayload(test.failure); payload["reason"] != test.reason || payload["resetsAt"] != test.resets {
			t.Errorf("%s: %v", name, payload)
		}
	}
}

// A CLI that cannot start says why only on stderr. Without it the user sees a
// lost connection and cannot find what to repair. Credentials stay out of it.
func TestProviderThatCannotStartSaysWhy(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"claude", "pi", "codex", "opencode"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			service, storage, _ := fixtureChatService(t, kind, uuid.NewString(), `import sys
sys.stderr.write('\x1b[31munknown setting "colour" for Bearer abcdefghijklmnop\x1b[0m\n'); sys.exit(1)
`)
			t.Cleanup(service.shutdownCodexHosts)
			t.Cleanup(func() { service.openCodeHosts.stop("") })
			id := uuid.NewString()
			if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "command", MessageID: id, Content: "hello", CreatedAt: chatNow()}); err != nil {
				t.Fatal(err)
			}
			snapshot := awaitChat(t, storage, "a failed turn", func(snapshot *c.ChatThreadSnapshot) bool { return snapshot.Thread.Status == "failed" })
			index := slices.IndexFunc(snapshot.Activities, func(a c.ChatActivity) bool { return a.EventType == "turn.failed" })
			if index < 0 {
				t.Fatalf("no failure in %+v", snapshot.Activities)
			}
			failure := snapshot.Activities[index]
			if failure.Payload["reason"] != c.ChatFailureProviderStart || !strings.HasSuffix(failure.Title, `unknown setting "colour" for Bearer …`) {
				t.Fatalf("%v %q", failure.Payload, failure.Title)
			}
		})
	}
}

// Codex never says that a retry worked. Showing one on after the reply goes on
// would report trouble that is over, and one of a sub-agent is not the Chat's.
func TestCodexRetryNoticeEndsOnceTheReplyGoesOn(t *testing.T) {
	t.Parallel()
	notice := codexRetryNotice{thread: "root", turn: "turn"}
	follow := func(method, params string) string {
		event := notice.follow(codex.Message{Method: method, Params: json.RawMessage(params)})
		if event == nil {
			return ""
		}
		var body struct {
			Item struct {
				Type                 string
				Attempt, MaxAttempts int
				Message              string
			}
		}
		if err := json.Unmarshal(event.Params, &body); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(body.Item)
		return string(raw)
	}
	failed := `"willRetry":true,"error":{"message":"Reconnecting... 2/5","additionalDetails":"HTTP 503"}}`
	for _, step := range []struct{ method, params, want string }{
		{"item/started", `{"threadId":"root","turnId":"turn"}`, ""},
		{"error", `{"threadId":"child","turnId":"turn",` + failed, ""},
		{"error", `{"threadId":"root","turnId":"turn",` + failed, `{"Type":"retry","Attempt":2,"MaxAttempts":5,"Message":"HTTP 503"}`},
		{"item/started", `{"threadId":"child","turnId":"other"}`, ""},
		{"item/agentMessage/delta", `{"threadId":"root","turnId":"turn"}`, `{"Type":"","Attempt":0,"MaxAttempts":0,"Message":""}`},
		{"item/completed", `{"threadId":"root","turnId":"turn"}`, ""},
	} {
		if got := follow(step.method, step.params); got != step.want {
			t.Errorf("%s %s: %s", step.method, step.params, got)
		}
	}
}

// Pi before 0.80 names its version on stderr and never reports that it settled.
// Waiting for that report would leave the Chat running forever.
func TestOlderPiReplyEnds(t *testing.T) {
	t.Parallel()
	service, storage, _ := fixtureChatService(t, "pi", uuid.NewString(), `import json, os, sys
if '--version' in sys.argv:
    print('requires node >=22.19.0\n0.78.0', file=sys.stderr); sys.exit(0)
def out(**event): print(json.dumps(event), flush=True)
journal = os.path.join(os.path.dirname(os.path.realpath(__file__)), 'session.jsonl')
open(journal, 'w').write('{}\n')
for line in sys.stdin:
    event = json.loads(line)
    kind = event['type']
    out(type='response', id=event.get('id'), command=kind, success=True, data={'sessionFile':journal,'sessionId':'session','isStreaming':False} if kind == 'get_state' else {})
    if kind != 'prompt': continue
    out(type='agent_start')
    for role, text in (('user', event['message']), ('assistant', 'reply')):
        message = {'role':role,'timestamp':1,'content':[{'type':'text','text':text}]}
        out(type='message_start', message={**message, 'content':[]})
        out(type='message_end', message=message)
    out(type='agent_end', messages=[], willRetry=False)
`)
	id := uuid.NewString()
	if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "command", MessageID: id, Content: "hello", CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	settledReplies(t, service, storage, "reply")
}

// The limit's end is kept under the quota's lock, whose holders also read
// storage. Asking for it while storage is locked can stop the whole Runtime.
func TestCodexLimitIsReadOutsideStorage(t *testing.T) {
	t.Parallel()
	storage, sessions, service := sqliteChatFixture(t, "limit")
	id, turn := sqliteCreateChat(t, service, sessions, "limit", "limit-tab").Snapshot.Thread.ID, "turn"
	if err := storage.mutateChat(id, func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.ActiveTurnID = "running", &turn
		thread.LatestTurn = &c.ChatLatestTurn{TurnID: turn, State: "running", RequestedAt: chatNow()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	execution := &chatExecution{logicalTurn: turn, input: c.ChatSendInput{ThreadID: id}, codexLimitReset: func() time.Time {
		if !storage.mu.TryLock() {
			t.Error("storage is locked while the limit is read")
			return time.Time{}
		}
		storage.mu.Unlock()
		return time.Unix(1797443600, 0)
	}}
	if err := service.projectCodex(execution, "native", codex.Message{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"native","turn":{"id":"turn","status":"failed","error":{"message":"limit","codexErrorInfo":"usageLimitExceeded"}}}`)}); !errors.Is(err, errChatTurnComplete) {
		t.Fatal(err)
	}
	snapshot, err := storage.ReadChatSnapshot(id, 25, nil)
	if err != nil {
		t.Fatal(err)
	}
	if last := snapshot.Activities[len(snapshot.Activities)-1]; last.EventType != "turn.failed" || last.Payload["resetsAt"] != "2026-12-16T17:53:20Z" {
		t.Fatalf("the failure lost its cause: %+v", last)
	}
}

// A limit can stop a sub-agent while the main reply goes on. The user must learn
// why work is missing while they can still act on it, and however the Turn ends,
// but not twice: not for each sub-agent, nor when the limit ends the reply.
func TestClaudeLimitIsToldOnce(t *testing.T) {
	t.Parallel()
	for ends, want := range map[string]string{"reply": "rate-limit", "limit": c.ChatFailureUsageLimit, "working": "rate-limit", "stop": "rate-limit", "disconnect": "rate-limit"} {
		t.Run("ends with "+ends, func(t *testing.T) {
			t.Parallel()
			session := uuid.NewString()
			service, storage, _ := fixtureChatService(t, "claude", session, `import json, sys
def out(**event): print(json.dumps({'session_id': '`+session+`', **event}), flush=True)
def start(id): out(type='stream_event', event={'type':'message_start','message':{'id':id}})
def limited(id): out(type='rate_limit_event', uuid=id, rate_limit_info={'status':'rejected','resetsAt':1797443600})
def reply(text): out(type='assistant', uuid=text, message={'id':text,'content':[{'type':'text','text':text}]})
ends = '`+ends+`'
for line in sys.stdin:
    event = json.loads(line)
    if event['type'] == 'control_request':
        out(type='control_response', response={'request_id':event['request_id'],'subtype':'success','response':{}})
        if event['request']['subtype'] == 'interrupt':
            out(type='result', subtype='error_during_execution', is_error=True)
        continue
    out(type='system', subtype='init')
    start('first')
    limited('one')
    reply('ready')
    if ends == 'working':
        start('second')
        limited('two')
        start('third')
        reply('more')
    elif ends == 'reply':
        out(type='result', subtype='success')
    elif ends == 'disconnect':
        sys.exit(0)
    elif ends == 'limit':
        out(type='assistant', uuid='reply', error='rate_limit', message={'id':'reply','content':[]})
        out(type='result', subtype='success', is_error=True, api_error_status=429, result='limit')
`)
			t.Cleanup(func() { _ = service.Interrupt(context.Background(), "chat") })
			sendFixtureMessage(t, service, "first")
			if ends == "stop" {
				awaitChat(t, storage, "a reply", func(snapshot *c.ChatThreadSnapshot) bool { return slices.Contains(assistantReplies(snapshot), "ready") })
				if err := service.Interrupt(t.Context(), "chat"); err != nil {
					t.Fatal(err)
				}
			}
			snapshot := awaitChat(t, storage, "its end", func(snapshot *c.ChatThreadSnapshot) bool {
				if ends == "working" {
					return slices.Contains(assistantReplies(snapshot), "more")
				}
				return snapshot.Thread.Status != "running"
			})
			var told []any
			for _, activity := range snapshot.Activities {
				if activity.Payload["resetsAt"] != nil {
					told = append(told, activity.Payload["reason"])
				}
			}
			if len(told) != 1 || told[0] != want {
				t.Fatalf("the limit is told as %v, want one %s", told, want)
			}
		})
	}
}
