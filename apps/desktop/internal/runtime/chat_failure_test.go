package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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

// The accounts of accountLimitFixture: work starts on the first, which is at
// its limit.
const limitedAccount, nextAccount = "12345678-1234-4234-8234-1234567890a1", "12345678-1234-4234-8234-1234567890b2"

// accountLimitFixture is a Chat of a Provider with two accounts and automatic
// switching. The first account's Turn fails at its limit once the file queued
// exists.
func accountLimitFixture(t *testing.T, kind string) (*ChatService, *SQLiteStorage, *ProviderAccountRuntime, c.ProviderInstanceConfig, string) {
	t.Helper()
	limited, next := limitedAccount, nextAccount
	resets := time.Now().Add(2 * time.Hour).Unix()
	fixture := map[string]struct{ variable, credential, script string }{
		"codex": {"CODEX_HOME", "auth.json", `
def out(**event): print(json.dumps(event), flush=True)
turns = 0
for line in sys.stdin:
    event = json.loads(line)
    if 'id' not in event or 'method' not in event: continue
    method, result = event['method'], {}
    if method in ('thread/start', 'thread/resume'): result = {'thread':{'id':SESSION},'model':'fixture/model'}
    if method == 'turn/start':
        day = os.path.join(home, 'sessions', '2026', '01', '01')
        os.makedirs(day, exist_ok=True)
        open(os.path.join(day, 'rollout-2026-01-01T00-00-00-' + SESSION + '.jsonl'), 'a').write('{}\n')
    if method == 'thread/unsubscribe': open(os.path.join(root, 'released'), 'a').write(event['params']['threadId'] + ' ' + str(limited) + '\n')
    if method == 'turn/start':
        turns += 1
        result = {'turn':{'id':'turn-%d' % turns,'status':'inProgress'}}
    out(id=event['id'], result=result)
    if method != 'turn/start': continue
    turn = 'turn-%d' % turns
    if limited:
        wait()
        out(method='turn/completed', params={'threadId':SESSION,'turn':{'id':turn,'status':'failed','error':{'message':'limit','codexErrorInfo':'usageLimitExceeded'}}})
        continue
    out(method='item/completed', params={'threadId':SESSION,'turnId':turn,'item':{'id':'reply-%d' % turns,'type':'agentMessage','text':'done'}})
    out(method='turn/completed', params={'threadId':SESSION,'turn':{'id':turn,'status':'completed'}})
`},
		"claude": {"CLAUDE_CONFIG_DIR", ".credentials.json", `
def out(**event): print(json.dumps({'session_id': SESSION, **event}), flush=True)
for line in sys.stdin:
    event = json.loads(line)
    if event['type'] == 'control_request':
        out(type='control_response', response={'request_id':event['request_id'],'subtype':'success','response':{}})
        continue
    out(type='system', subtype='init')
    out(type='stream_event', event={'type':'message_start','message':{'id':'m'}})
    if limited:
        wait()
        out(type='rate_limit_event', uuid='limit', rate_limit_info={'status':'rejected','resetsAt':RESETS})
        out(type='assistant', uuid='limited', error='rate_limit', message={'id':'limited','content':[]})
        out(type='result', subtype='success', is_error=True, api_error_status=429, result='limit')
        continue
    out(type='assistant', uuid='done', message={'id':'done','content':[{'type':'text','text':'done'}]})
    out(type='result', subtype='success')
`},
		"pi": {"PI_CODING_AGENT_DIR", "auth.json", `
if '--version' in sys.argv:
    print('1.10.0'); sys.exit(0)
journal = os.path.join(root, 'session.jsonl')
open(journal, 'a').write('{}\n')
def out(**event): print(json.dumps(event), flush=True)
for line in sys.stdin:
    event = json.loads(line)
    kind = event['type']
    data = {'sessionFile':journal,'sessionId':SESSION,'isStreaming':False} if kind == 'get_state' else {}
    out(type='response', id=event.get('id'), command=kind, success=True, data=data)
    if kind != 'prompt': continue
    out(type='message_start', message={'role':'assistant','timestamp':1})
    if limited:
        wait()
        out(type='message_end', message={'role':'assistant','timestamp':1,'content':[],'stopReason':'error','errorMessage':'You have hit your ChatGPT usage limit (plus plan). Try again in ~60 min.'})
    else:
        out(type='message_end', message={'role':'assistant','timestamp':1,'content':[{'type':'text','text':'done'}]})
    out(type='agent_settled')
`},
	}[kind]
	session := uuid.NewString()
	script := `import json, os, sys, time
root = os.path.dirname(os.path.realpath(__file__))
def wait():
    while not os.path.exists(os.path.join(root, 'queued')): time.sleep(0.01)
SESSION, RESETS = ` + strconv.Quote(session) + `, ` + strconv.FormatInt(resets, 10) + `
home = os.environ.get(` + strconv.Quote(fixture.variable) + `, '')
if '--version' not in sys.argv: open(os.path.join(root, 'launches'), 'a').write(home + '\n')
limited = home.endswith(` + strconv.Quote(filepath.Join(limited, "auth")) + `)
` + fixture.script
	service, storage, root := fixtureChatService(t, kind, session, script)
	if kind == "codex" {
		t.Cleanup(service.shutdownCodexHosts)
	}
	config, ok := storage.ProviderSettings().Instance(kind)
	if !ok {
		t.Fatal("the instance is missing")
	}
	config.AccountSwitching = c.ProviderAccountSwitchingAutomatic
	if err := storage.UpsertProvider(config); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	accounts := filepath.Join(root, "accounts")
	owner, err := NewProviderAccountRuntime(storage, accounts, home, root, func() map[string]string { return map[string]string{"HOME": home} }, ProviderAccountRuntimeEffects{
		CloseTerminals: func(string, string) error { return nil }, DisposeAdapter: func(string, string) error { return nil }, RefreshProvider: func(string) error { return nil }, RefreshAccountUsage: func(string, *string) error { return nil }, RefreshInstanceUsage: func(string) error { return nil }, RefreshAllAccountUsage: func(string) error { return nil }, Warn: func(string, error) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{limited, next} {
		path := filepath.Join(accounts, kind, kind, id, "auth")
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, managedProviderAccountMarker), []byte(kind+"\n"+id+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, fixture.credential), []byte(`{"fixture":{"type":"oauth"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		at := fmt.Sprintf("2026-11-07T00:00:0%d.000Z", i)
		summary := c.ProviderManagedAccountSummary{AccountID: id, ProviderInstanceID: kind, Provider: kind, Email: fmt.Sprintf("user%d@example.com", i), AuthStatus: "authenticated", CreatedAt: at, UpdatedAt: at, LastAuthenticatedAt: at}
		if kind == "pi" {
			summary.Email, summary.Backends = "", []string{"fixture"}
		}
		if _, err := storage.SaveProviderAccount(StoredProviderAccount{AuthPath: path, Summary: summary}); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.SaveProviderAccountSelection(kind, &[]string{limited}[0]); err != nil {
		t.Fatal(err)
	}
	service.AttachAccounts(owner.Executions())
	service.AttachAccountLimits(owner.LimitReached)
	return service, storage, owner, config, root
}

// With automatic switching, a Turn that reaches its account's limit moves the
// Chat, and new work, to the next account of the instance and is sent again
// there, as that account, continuing the same conversation; the limited
// account waits out its limit. This holds for every Provider with accounts.
func TestChatMovesToTheNextAccountAtItsLimit(t *testing.T) {
	t.Parallel()
	limited, next := limitedAccount, nextAccount
	for _, kind := range []string{"codex", "claude", "pi"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			service, storage, owner, config, root := accountLimitFixture(t, kind)
			sendFixtureMessage(t, service, "first")
			// A direct message waits for the prompt sent again, and what the
			// person queued meanwhile follows both.
			// The changed options keep it from joining the Turn that runs.
			if err := storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
				thread.ModelOptions = map[string]any{"changed": true}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "command-direct", MessageID: "direct", Content: "direct", Mode: c.ChatSendDirect, CreatedAt: chatNow()}); err != nil {
				t.Fatal(err)
			}
			if _, err := service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "command-second", MessageID: "second", Content: "queued", Mode: c.ChatSendQueue, CreatedAt: chatNow()}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "queued"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			done := awaitChat(t, storage, "the replies on the next account", func(snapshot *c.ChatThreadSnapshot) bool {
				queue := snapshot.Thread.MessageQueue
				service.mu.Lock()
				live := service.live["chat"] != nil
				service.mu.Unlock()
				return !live && len(assistantReplies(snapshot)) >= 2 && snapshot.Thread.Status != "running" && (queue == nil || len(queue.Items) == 0) &&
					!slices.ContainsFunc(snapshot.Messages, func(m c.ChatMessage) bool { return m.Status == "pending" })
			})
			var sent []string
			for _, message := range done.Messages {
				if message.Role == "user" {
					sent = append(sent, message.Content)
				}
			}
			if !slices.Equal(sent, []string{"hello", "direct", "hello", "queued"}) {
				t.Fatalf("messages were sent as %q", sent)
			}
			if kind == "codex" {
				if raw, _ := os.ReadFile(filepath.Join(root, "released")); !strings.HasSuffix(string(raw), " True\n") || strings.Count(string(raw), "\n") != 1 {
					t.Fatalf("the previous account's app-server still writes the conversation: %q", raw)
				}
			}
			if string(done.Thread.ProviderAccountID) != strconv.Quote(next) {
				t.Fatalf("the Chat stayed on account %s", done.Thread.ProviderAccountID)
			}
			note := slices.IndexFunc(done.Activities, func(a c.ChatActivity) bool { return a.EventType == c.ChatAccountChanged })
			if note < 0 {
				t.Fatal("the Chat does not say it moved to another account")
			}
			if raw, _ := json.Marshal(done.Activities[note].Payload); strings.Contains(string(raw), "@example.com") {
				t.Fatal("the conversation shows an account's email", string(raw))
			}
			if active, _ := owner.executions.ActiveAccountID(kind); active == nil || *active != next {
				t.Fatal("new work stays on the limited account", active)
			}
			raw, _ := os.ReadFile(filepath.Join(root, "launches"))
			launches := strings.Fields(string(raw))
			if len(launches) < 2 || !strings.HasSuffix(launches[0], filepath.Join(limited, "auth")) || !strings.HasSuffix(launches[len(launches)-1], filepath.Join(next, "auth")) {
				t.Fatalf("the Provider did not run as the limited account and then the next one: %q", launches)
			}
			state, err := owner.snapshots.Snapshot(config)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(state.Rotation, func(entry c.ProviderAccountRotationEntry) bool {
				return entry.AccountID != nil && *entry.AccountID == limited && entry.CooldownUntil != nil
			}) {
				t.Fatal("the limited account is not waiting out its limit", state.Rotation)
			}

			// A switch by hand is noted once a message runs on that account,
			// and tells itself from the one a limit made.
			interaction := "default"
			if _, err := service.updateConfiguration(context.Background(), c.ChatThreadConfigurationInput{ThreadID: "chat", ProviderInstanceID: kind, ModelID: *done.Thread.ModelID, InteractionMode: &interaction, ProviderAccountID: json.RawMessage("null")}); err != nil {
				t.Fatal(err)
			}
			replies := len(assistantReplies(done))
			sendFixtureMessage(t, service, "by-hand")
			done = awaitChat(t, storage, "the reply on the system account", func(snapshot *c.ChatThreadSnapshot) bool {
				return len(assistantReplies(snapshot)) > replies && snapshot.Thread.Status != "running"
			})
			var automatic, manual []c.ChatActivity
			for _, activity := range done.Activities {
				if activity.EventType == c.ChatAccountChanged && activity.ConfigurationNotice() {
					manual = append(manual, activity)
				} else if activity.EventType == c.ChatAccountChanged {
					automatic = append(automatic, activity)
				}
			}
			if len(automatic) != 1 || len(manual) != 1 || manual[0].Payload["previousAccountId"] != next || manual[0].Payload["currentAccountId"] != nil {
				t.Fatalf("the Chat notes its accounts as %+v and %+v", automatic, manual)
			}
		})
	}
}

// projectOf is the Project of the Worktree fixture Chats run in.
func projectOf(t *testing.T, storage *SQLiteStorage) string {
	t.Helper()
	worktree, err := storage.GetWorktree("ws")
	if err != nil || worktree == nil {
		t.Fatal("the fixture has no Worktree", err)
	}
	return worktree.ProjectID
}

// A Chat of a Project with an account of its own stops at that account's limit,
// even with automatic switching: nothing of the Project may run through
// another account unless the person says so. New work elsewhere still leaves
// the limited account, which was the default too.
func TestProjectAccountStaysAtItsLimit(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"codex", "claude", "pi"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			service, storage, owner, _, root := accountLimitFixture(t, kind)
			limited := limitedAccount
			state, err := owner.setProject(c.ProviderAccountProjectInput{ProviderInstanceID: kind, ProjectID: projectOf(t, storage), AccountID: &limited})
			if err != nil {
				t.Fatal(err)
			}
			if account, set := state.ProjectAccount(projectOf(t, storage)); !set || account == nil || *account != limited {
				t.Fatalf("the accounts do not list the Project's: %+v", state.Projects)
			}
			sendFixtureMessage(t, service, "first")
			if err := os.WriteFile(filepath.Join(root, "queued"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			done := awaitChat(t, storage, "the end of the Turn", func(snapshot *c.ChatThreadSnapshot) bool {
				return snapshot.Thread.Status != "running" && snapshot.Thread.LastAcceptedAccountID != nil
			})
			if done.Thread.Status != "failed" || string(done.Thread.ProviderAccountID) != strconv.Quote(limited) {
				t.Fatalf("the Chat ended as %s on account %s", done.Thread.Status, done.Thread.ProviderAccountID)
			}
			if slices.ContainsFunc(done.Activities, func(a c.ChatActivity) bool { return a.EventType == c.ChatAccountChanged }) {
				t.Fatal("the Chat moved to another account")
			}
			if active, _ := owner.executions.ActiveAccountID(kind); active == nil || *active != nextAccount {
				t.Fatal("other new work stays on the limited account", active)
			}
			raw, _ := os.ReadFile(filepath.Join(root, "launches"))
			for _, home := range strings.Fields(string(raw)) {
				if !strings.HasSuffix(home, filepath.Join(limited, "auth")) {
					t.Fatalf("the Provider ran as another account: %q", home)
				}
			}
		})
	}
}

// An account chosen while a Turn runs is the next Turn's: the running one ends
// on the account it started with, and the conversation then continues on the
// chosen one.
func TestAccountChosenDuringATurnStartsWithTheNext(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"codex", "claude", "pi"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			service, storage, _, _, root := accountLimitFixture(t, kind)
			sendFixtureMessage(t, service, "first")
			running := awaitChat(t, storage, "a Turn with a session", func(snapshot *c.ChatThreadSnapshot) bool {
				native, _ := storage.readChatNativeSession("chat")
				return native != nil && snapshot.Thread.LastAcceptedAccountID != nil
			})
			interaction := "default"
			chosen, err := service.updateConfiguration(context.Background(), c.ChatThreadConfigurationInput{ThreadID: "chat", ProviderInstanceID: kind, ModelID: *running.Thread.ModelID, InteractionMode: &interaction, ProviderAccountID: json.RawMessage("null")})
			if err != nil || chosen.Thread.Status != "running" {
				t.Fatal("an account could not be chosen during a Turn", err)
			}
			if native, err := storage.readChatNativeSession("chat"); err != nil || rotationKey(native.account()) != limitedAccount {
				t.Fatal("the running Turn lost its account", native, err)
			}
			if err := os.WriteFile(filepath.Join(root, "queued"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			awaitChat(t, storage, "the end of the first Turn", func(snapshot *c.ChatThreadSnapshot) bool {
				service.mu.Lock()
				defer service.mu.Unlock()
				return snapshot.Thread.Status != "running" && service.live["chat"] == nil
			})
			sendFixtureMessage(t, service, "second")
			done := awaitChat(t, storage, "the reply on the chosen account", func(snapshot *c.ChatThreadSnapshot) bool {
				return len(assistantReplies(snapshot)) > 0 && snapshot.Thread.Status != "running"
			})
			if string(done.Thread.ProviderAccountID) != "null" || *done.Thread.LastAcceptedAccountID != "" {
				t.Fatalf("the Chat went on as %s", done.Thread.ProviderAccountID)
			}
			raw, _ := os.ReadFile(filepath.Join(root, "launches"))
			launches := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			for i, home := range launches {
				if strings.HasSuffix(home, filepath.Join(limitedAccount, "auth")) != (i == 0) || strings.HasSuffix(home, filepath.Join(nextAccount, "auth")) {
					t.Fatalf("the Provider ran in %q", launches)
				}
			}
		})
	}
}

// Work that goes on to another account is still the same work: the plan it
// implements stays reserved for it, the parent that handed it out hears of one
// result, and its browser calls keep reaching the desktop that started it.
func TestWorkMovedToTheNextAccountKeepsItsOwners(t *testing.T) {
	t.Parallel()
	service, storage, _, _, root := accountLimitFixture(t, "claude")
	now := chatNow()
	seedSQLiteThread(t, storage, "ws", "parent", map[string]any{"status": "running", "activeTurnId": "owner", "latestTurn": c.ChatLatestTurn{TurnID: "owner", State: "running", RequestedAt: now}})
	sqliteExec(t, storage, `INSERT INTO chat_agent_commands(command_id,parent_thread_id,thread_id,prompt,status,created_at,updated_at,root_thread_id,root_turn_id,owner_turn_id,kind)
		VALUES('command','parent','chat','work','pending',?,?,'parent','owner','owner','task')`, now, now)
	plan := chatPlanSource{ThreadID: "chat", MessageID: "plan", RequestID: "decision"}
	if err := storage.mutateChat("chat", func(thread *c.ChatThread, write *chatWrite) error {
		parent := "parent"
		thread.CreatedBy, thread.ParentThreadID = "agent", &parent
		thread.PendingPlanRequest, _ = json.Marshal(c.ChatPlanRequest{ID: plan.RequestID, MessageID: plan.MessageID, TurnID: "planning"})
		write.Messages = append(write.Messages, c.ChatMessage{ID: plan.MessageID, ThreadID: "chat", LogicalTurnID: "planning", Role: "assistant", Status: "done", Stream: "assistant", ProposedPlan: true, Content: "Use the approved plan.", CreatedAt: now, UpdatedAt: now})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	finishes := make(chan string, 4)
	route := func(_ context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
		if request.Tool == "finish" {
			snapshot, _ := storage.ReadChatSnapshot("chat", 1, nil)
			finishes <- snapshot.Thread.Status
		}
		return c.BrowserAgentResult{}
	}
	document, _ := json.Marshal(map[string]chatPlanSource{"sourcePlan": plan})
	if _, err := service.startTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "command", MessageID: "first", Document: document, CreatedAt: now}, route, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "queued"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := awaitChat(t, storage, "the plan's result", func(snapshot *c.ChatThreadSnapshot) bool {
		return slices.Contains(assistantReplies(snapshot), "done") && snapshot.Thread.Status != "running"
	})
	if string(done.Thread.ProviderAccountID) != strconv.Quote(nextAccount) || len(done.Thread.ImplementedPlans) == 0 || len(done.Thread.PlanExecution) != 0 {
		t.Fatalf("the plan was not carried out on the next account: %+v", done.Thread)
	}
	select {
	case status := <-finishes:
		if status != "idle" || len(finishes) != 0 {
			t.Fatalf("the desktop's browser was let go while the Chat was %s", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the desktop's browser was never let go")
	}
	reports := func() []string {
		t.Helper()
		rows, err := storage.conn.QueryContext(t.Context(), `SELECT prompt FROM chat_agent_commands WHERE kind='notification'`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var result []string
		for rows.Next() {
			var prompt string
			if err := rows.Scan(&prompt); err != nil {
				t.Fatal(err)
			}
			result = append(result, prompt)
		}
		return result
	}
	if got := reports(); len(got) != 1 || !strings.Contains(got[0], "finished") {
		t.Fatalf("the parent heard %q", got)
	}

	// A prompt that cannot be sent again ends the work: its parent hears so.
	sqliteExec(t, storage, `UPDATE chat_agent_commands SET status='running' WHERE command_id='command'`)
	if err := storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.LatestTurn = "running", &c.ChatLatestTurn{TurnID: "again", State: "running", RequestedAt: now}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	storage.mu.Lock()
	storage.resending = map[string]string{"chat": "resent"}
	storage.mu.Unlock()
	if err := storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.Status, thread.LatestTurn.State = "failed", "failed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := reports(); len(got) != 1 {
		t.Fatalf("the parent heard of a failure before the prompt was sent again: %q", got)
	}
	service.reportResendFailure(&chatExecution{logicalTurn: "again", managedChild: true}, c.ChatSendInput{ThreadID: "chat", MessageID: "resent"}, errors.New("not sent"))
	if got := reports(); len(got) != 2 || !strings.Contains(got[1], "failed") {
		t.Fatalf("the parent waits for work that ended: %q", got)
	}
}

// A limit of one model leaves its account free for other work: it neither
// waits nor hands its work to another account.
func TestModelLimitIsNotTheAccounts(t *testing.T) {
	t.Parallel()
	service := &ChatService{}
	service.AttachAccountLimits(func(string, *string, *string, string) (ProviderAccountLimit, error) {
		t.Error("the whole account was taken for limited")
		return ProviderAccountLimit{}, nil
	})
	failure := chatFailure{error: errors.New("You have reached your Opus limit"), reason: c.ChatFailureUsageLimit}
	if next := service.accountLimitReached(&chatExecution{providerInstanceID: "claude"}, failure); next != nil {
		t.Fatalf("the work moves on: %+v", next)
	}
}

// A commit message is written as the instance's default account, which the
// changes are sent through.
func TestCommitMessageRunsOnTheAccountOfNewWork(t *testing.T) {
	t.Parallel()
	service, storage, owner, _, root := accountLimitFixture(t, "claude")
	if err := os.WriteFile(filepath.Join(root, "queued"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	worktree, err := storage.GetWorktree("ws")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", worktree.Path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(worktree.Path, "change.txt"), []byte("change"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := NewFileService(storage, NewWorktreeResources())
	t.Cleanup(files.Close)
	generation := &SourceCommitGeneration{Git: NewSourceControlService(files), Registry: service.registry, Accounts: owner.Executions()}
	params, _ := json.Marshal(map[string]string{"worktreeId": "ws", "scope": "auto"})
	// The fixture answers a Chat, not a single prompt: only who ran matters.
	for _, expected := range []string{limitedAccount, nextAccount} {
		if expected == nextAccount {
			if _, err := owner.setProject(c.ProviderAccountProjectInput{ProviderInstanceID: "claude", ProjectID: worktree.ProjectID, AccountID: &expected}); err != nil {
				t.Fatal(err)
			}
		}
		_, failure := generation.Handle(t.Context(), c.Request{Method: "provider.generateCommitMessage", Params: params})
		launches, _ := os.ReadFile(filepath.Join(root, "launches"))
		if homes := strings.Fields(string(launches)); len(homes) == 0 || !strings.HasSuffix(homes[len(homes)-1], filepath.Join(expected, "auth")) {
			t.Fatalf("the commit message ran as %q, not %s: %v", homes, expected, failure)
		}
	}
}
