package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// switchStandIn is a Provider stand-in for the tests every Provider must pass.
// It gives each session it starts an ID of its own, refuses to resume one it
// does not know, and writes every message it takes to the file "prompts" of its
// directory, as a switchPrompt per line. It answers "<instance>:<last line of the
// message>". While the file "refuse" exists it takes no message, and while
// "hold" exists it does not finish an answer.
type switchStandIn struct {
	kind string
	// name tells the stand-ins of one kind apart, for kinds with several protocols.
	name string
	// instance is the ID of the Provider instance, its kind unless set.
	instance string
	model    string
	// script is a Python program that is the Provider's CLI. It follows
	// switchPrelude.
	script string
	// serve is used instead for a Provider reached through a server.
	serve func(t *testing.T, dir, instance string) http.Handler
	// home points the instance at the directory that holds its sessions.
	home func(config *c.ProviderInstanceConfig, dir string)
}

type switchPrompt struct{ Session, Text string }

const switchPrelude = `import glob, json, os, sys, time, uuid
root = os.path.dirname(os.path.realpath(__file__))
instance = os.path.basename(root)
if '--version' in sys.argv:
    print('99.0.0'); sys.exit(0)
def exists(name): return os.path.exists(os.path.join(root, name))
def out(**event): print(json.dumps(event), flush=True)
def take(session, text):
    with open(os.path.join(root, 'prompts'), 'a') as log: log.write(json.dumps({'session': session, 'text': text}) + '\n')
    return instance + ':' + text.strip().split('\n')[-1]
def hold():
    while exists('hold'): time.sleep(.005)
`

// switchStandIns has a stand-in for each protocol Hearth speaks. A new Provider
// kind joins every test below by adding its own here.
var switchStandIns = []switchStandIn{
	{kind: "codex", name: "codex", model: "fixture/model", home: func(config *c.ProviderInstanceConfig, dir string) { config.HomePath = &dir }, script: `
turns, day = 0, os.path.join(root, 'sessions', '2026', '01', '01')
for line in sys.stdin:
    event = json.loads(line)
    if 'id' not in event or 'method' not in event: continue
    method, params, result = event['method'], event.get('params') or {}, {}
    if method == 'thread/start':
        session = str(uuid.uuid4())
        os.makedirs(day, exist_ok=True)
        open(os.path.join(day, 'rollout-2026-01-01T00-00-00-' + session + '.jsonl'), 'w').write('{}\n')
    if method == 'thread/resume':
        session = params['threadId']
        if not glob.glob(os.path.join(day, '*' + session + '.jsonl')):
            out(id=event['id'], error={'code':-32600,'message':'no rollout found'}); continue
    if method in ('thread/start', 'thread/resume'): result = {'thread':{'id':session},'model':'fixture/model'}
    if method == 'turn/start':
        if exists('refuse'):
            out(id=event['id'], error={'code':-32000,'message':'refused'}); continue
        turns += 1
        turn, session = 'turn-%s-%d' % (uuid.uuid4(), turns), params['threadId']
        result = {'turn':{'id':turn,'status':'inProgress'}}
    out(id=event['id'], result=result)
    if method != 'turn/start': continue
    reply = take(session, '\n\n'.join(part['text'] for part in params['input'] if part['type'] == 'text'))
    hold()
    out(method='item/completed', params={'threadId':session,'turnId':turn,'item':{'id':'reply-' + turn,'type':'agentMessage','text':reply}})
    out(method='turn/completed', params={'threadId':session,'turn':{'id':turn,'status':'completed'}})
`},
	{kind: "claude", name: "claude", model: "model", home: func(config *c.ProviderInstanceConfig, dir string) { config.HomePath = &dir }, script: `
def argument(name): return sys.argv[sys.argv.index(name) + 1] if name in sys.argv else ''
projects = os.path.join(root, '.claude', 'projects', 'worktree')
os.makedirs(projects, exist_ok=True)
session = argument('--resume')
if session and not os.path.exists(os.path.join(projects, session + '.jsonl')):
    print('No conversation found with session ID: ' + session, file=sys.stderr); sys.exit(1)
session = session or str(uuid.uuid4())
def say(**event): out(session_id=session, **event)
for line in sys.stdin:
    event = json.loads(line)
    if event['type'] == 'control_request':
        say(type='control_response', response={'request_id':event['request_id'],'subtype':'success','response':{}})
    if event['type'] != 'user': continue
    if exists('refuse'): sys.exit(1)
    open(os.path.join(projects, session + '.jsonl'), 'a').write('{}\n')
    say(type='system', subtype='init')
    reply, id = take(session, '\n\n'.join(part['text'] for part in event['message']['content'] if part['type'] == 'text')), str(uuid.uuid4())
    hold()
    say(type='stream_event', event={'type':'message_start','message':{'id':id}})
    say(type='assistant', uuid=id, message={'id':id,'content':[{'type':'text','text':reply}]})
    say(type='result', subtype='success')
`},
	{kind: "pi", name: "pi", model: "fixture/model", home: func(config *c.ProviderInstanceConfig, dir string) { config.AgentDir = &dir }, script: `
journal, asked = sys.argv[sys.argv.index('--session') + 1] if '--session' in sys.argv else '', 0
if journal and not os.path.exists(journal):
    print('no such session', file=sys.stderr); sys.exit(1)
journal = journal or os.path.join(root, str(uuid.uuid4()) + '.jsonl')
session = os.path.basename(journal)[:-len('.jsonl')]
open(journal, 'a').write('{}\n')
for line in sys.stdin:
    event = json.loads(line)
    kind = event['type']
    if kind == 'prompt' and exists('refuse'):
        out(type='response', id=event.get('id'), command=kind, success=False, error='refused'); continue
    out(type='response', id=event.get('id'), command=kind, success=True, data={'sessionFile':journal,'sessionId':session,'isStreaming':False} if kind == 'get_state' else {})
    if kind != 'prompt': continue
    asked += 1
    reply = take(session, event['message'])
    message = {'role':'assistant','timestamp':asked,'content':[{'type':'text','text':reply}]}
    out(type='message_start', message={**message, 'content':[]})
    hold()
    out(type='message_end', message=message)
    out(type='agent_settled')
`},
	{kind: "opencode", name: "opencode-1", model: "fixture/model", serve: func(t *testing.T, dir, instance string) http.Handler {
		server := newSwitchServer(t, dir, instance)
		return openCode1Fixture(server.serveOpenCode1)
	}},
	{kind: "opencode", name: "opencode-2", model: "fixture/model", serve: func(t *testing.T, dir, instance string) http.Handler {
		server := newSwitchServer(t, dir, instance)
		return http.HandlerFunc(server.serveOpenCode2)
	}},
}

// A second instance of a kind keeps sessions of its own, which the first cannot
// read.
func init() {
	second := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == "claude" })]
	second.name, second.instance = "claude-second", "claude-second"
	switchStandIns = append(switchStandIns, second)
}

func (s switchStandIn) id() string { return cmp.Or(s.instance, s.kind) }

// switchServer is an OpenCode server that holds any number of sessions.
type switchServer struct {
	t             *testing.T
	dir, instance string

	mu       sync.Mutex
	sessions map[string][]string // The messages of each, as its protocol lists them.
	streams  map[chan string]bool
}

func newSwitchServer(t *testing.T, dir, instance string) *switchServer {
	return &switchServer{t: t, dir: dir, instance: instance, sessions: map[string][]string{}, streams: map[chan string]bool{}}
}

// send writes one event to every open stream.
func (s *switchServer) send(event any) {
	raw, _ := json.Marshal(event)
	s.mu.Lock()
	defer s.mu.Unlock()
	for stream := range s.streams {
		stream <- string(raw)
	}
}

func (s *switchServer) stream(w http.ResponseWriter, r *http.Request, hello string) {
	events := make(chan string, 64)
	s.mu.Lock()
	s.streams[events] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.streams, events)
		s.mu.Unlock()
	}()
	_, _ = io.WriteString(w, hello)
	w.(http.Flusher).Flush()
	for {
		select {
		case event := <-events:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", event)
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (s *switchServer) create() string {
	id := "ses_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[id] = []string{}
	return id
}

// take records a message and returns the answer to it, or false to refuse it.
func (s *switchServer) take(session, text string) (string, bool) {
	if _, err := os.Stat(filepath.Join(s.dir, "refuse")); err == nil {
		return "", false
	}
	raw, _ := json.Marshal(switchPrompt{Session: session, Text: text})
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := os.OpenFile(filepath.Join(s.dir, "prompts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		s.t.Error(err)
		return "", false
	}
	defer func() { _ = file.Close() }()
	_, _ = file.Write(append(raw, '\n'))
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return s.instance + ":" + lines[len(lines)-1], true
}

func (s *switchServer) hold() {
	waitUntil(s.t, "the stand-in may answer", func() bool {
		_, err := os.Stat(filepath.Join(s.dir, "hold"))
		return err != nil
	})
}

// known tells whether a request names a session of the server, and what follows
// its ID in the path.
func (s *switchServer) known(path, prefix string) (session, rest string, messages []string, ok bool) {
	path, ok = strings.CutPrefix(path, prefix)
	if !ok {
		return "", "", nil, false
	}
	session, rest, _ = strings.Cut(path, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	messages, ok = s.sessions[session]
	return session, rest, slices.Clone(messages), ok
}

func (s *switchServer) keep(session string, rows ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[session] = append(s.sessions[session], rows...)
}

func (s *switchServer) serveOpenCode1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "POST /session":
		_, _ = fmt.Fprintf(w, `{"id":%q}`, s.create())
		return
	case "GET /session/status", "GET /mcp":
		_, _ = io.WriteString(w, `{}`)
		return
	case "GET /event":
		s.stream(w, r, "")
		return
	}
	session, rest, messages, ok := s.known(r.URL.Path, "/session/")
	switch {
	case !ok:
		http.NotFound(w, r)
	case rest == "message":
		_, _ = io.WriteString(w, "["+strings.Join(messages, ",")+"]")
	case rest == "prompt_async":
		var prompt struct {
			MessageID string
			Parts     []struct{ Type, Text string }
		}
		_ = json.NewDecoder(r.Body).Decode(&prompt)
		var text []string
		for _, part := range prompt.Parts {
			if part.Type == "text" {
				text = append(text, part.Text)
			}
		}
		reply, taken := s.take(session, strings.Join(text, "\n\n"))
		if !taken {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		go func() {
			answer := "msg_" + uuid.NewString()
			info := map[string]any{"sessionID": session, "id": answer, "parentID": prompt.MessageID, "role": "assistant", "finish": "stop", "time": map[string]int{"created": 1, "completed": 2}}
			part := map[string]any{"sessionID": session, "messageID": answer, "id": "prt_" + answer, "type": "text", "text": reply}
			s.send(map[string]any{"type": "message.updated", "properties": map[string]any{"info": map[string]any{"sessionID": session, "id": prompt.MessageID, "role": "user"}}})
			s.hold()
			s.keep(session, mcpJSON(map[string]any{"info": map[string]any{"sessionID": session, "id": prompt.MessageID, "role": "user"}, "parts": []any{}}), mcpJSON(map[string]any{"info": info, "parts": []any{part}}))
			started := maps.Clone(info)
			delete(started, "finish")
			started["time"] = map[string]int{"created": 1}
			s.send(map[string]any{"type": "message.updated", "properties": map[string]any{"info": started}})
			s.send(map[string]any{"type": "message.part.updated", "properties": map[string]any{"part": part}})
			s.send(map[string]any{"type": "message.updated", "properties": map[string]any{"info": info}})
			s.send(map[string]any{"type": "session.idle", "properties": map[string]any{"sessionID": session}})
		}()
	case rest == "" && r.Method == http.MethodGet:
		_, _ = fmt.Fprintf(w, `{"id":%q}`, session)
	default:
		http.NotFound(w, r)
	}
}

func (s *switchServer) serveOpenCode2(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "GET /global/health":
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<!doctype html>")
		return
	case "GET /api/info":
		_, _ = io.WriteString(w, `{"version":"2.5.1"}`)
		return
	case "GET /api/plugin":
		_, _ = io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
		return
	case "GET /api/session/active":
		_, _ = io.WriteString(w, `{"data":{}}`)
		return
	case "GET /api/experimental/migration/v1":
		http.NotFound(w, r)
		return
	case "POST /api/session":
		_, _ = fmt.Fprintf(w, `{"data":{"id":%q}}`, s.create())
		return
	case "GET /api/event":
		s.stream(w, r, "data: {\"type\":\"server.connected\"}\n\n")
		return
	}
	session, rest, messages, ok := s.known(r.URL.Path, "/api/session/")
	switch {
	case !ok && strings.HasPrefix(r.URL.Path, "/api/session/"):
		http.NotFound(w, r)
	case ok && rest == "" && r.Method == http.MethodGet:
		_, _ = fmt.Fprintf(w, `{"data":{"id":%q}}`, session)
	case ok && rest == "message":
		slices.Reverse(messages) // Newest first.
		_, _ = io.WriteString(w, `{"data":[`+strings.Join(messages, ",")+`]}`)
	case ok && rest == "prompt":
		var prompt struct{ ID, Text string }
		_ = json.NewDecoder(r.Body).Decode(&prompt)
		reply, taken := s.take(session, prompt.Text)
		if !taken {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"data":{}}`)
		go func() {
			answer := "msg_" + strings.ReplaceAll(uuid.NewString(), "-", "")
			event := func(kind string, data map[string]any) {
				data["sessionID"] = session
				s.send(map[string]any{"id": "evt_" + uuid.NewString(), "type": kind, "data": data})
			}
			event("session.inbox.delivered", map[string]any{"inboxID": prompt.ID})
			event("session.execution.started", map[string]any{})
			event("session.step.started", map[string]any{"assistantMessageID": answer})
			s.hold()
			s.keep(session, mcpJSON(map[string]any{"id": prompt.ID, "type": "user"}),
				mcpJSON(map[string]any{"id": answer, "type": "assistant", "time": map[string]int{"completed": 1}, "content": []any{map[string]string{"type": "text", "text": reply}}}),
				mcpJSON(map[string]any{"id": "msg_end" + answer, "type": "idle", "outcome": "succeeded"}))
			event("session.text.ended", map[string]any{"assistantMessageID": answer, "ordinal": 0, "text": reply})
			event("session.execution.succeeded", map[string]any{})
		}()
	default:
		_, _ = io.WriteString(w, `{"data":[]}`)
	}
}

// switchFixture is a Chat that can use several Provider instances.
type switchFixture struct {
	t       *testing.T
	service *ChatService
	storage *SQLiteStorage
	root    string
	replies []string
}

// newSwitchFixture has an instance per stand-in, named after it. The Chat
// starts with the first.
func newSwitchFixture(t *testing.T, standIns ...switchStandIn) *switchFixture {
	t.Helper()
	python := fixturePython(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &switchFixture{t: t, root: root}
	worktree := filepath.Join(root, "worktree")
	if err := os.Mkdir(worktree, 0o700); err != nil {
		t.Fatal(err)
	}
	f.storage, _ = sqliteFixture(t)
	seedSQLiteWorktrees(t, f.storage, "ws")
	sqliteExec(t, f.storage, "UPDATE worktrees SET path=? WHERE id='ws'", worktree)
	var configs []c.ProviderInstanceConfig
	for _, standIn := range standIns {
		dir := filepath.Join(root, standIn.name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		config := c.ProviderInstanceConfig{InstanceID: standIn.id(), Kind: standIn.kind, DisplayName: standIn.name, Enabled: true, BinaryPath: filepath.Join(dir, "cli"), LaunchArgs: []string{}, EnvironmentVariables: []c.ProviderEnvironmentVariable{}}
		if standIn.serve != nil {
			server := httptest.NewServer(standIn.serve(t, dir, standIn.name))
			t.Cleanup(server.Close)
			config.ServerURL = &server.URL
		} else {
			config.BinaryPath = fakeProgram(t, config.BinaryPath, "#!"+python+"\n"+switchPrelude+standIn.script)
		}
		if standIn.home != nil {
			standIn.home(&config, dir)
		}
		if err := f.storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, config)
	}
	registry, err := NewProviderRegistryState(f.storage, configs, "en")
	if err != nil {
		t.Fatal(err)
	}
	for i, config := range configs {
		mode := "provider-default"
		if config.Kind == "claude" || config.Kind == "codex" {
			mode = config.Kind + "-default"
		}
		checking := c.ProviderSnapshot{InstanceID: config.InstanceID, Kind: config.Kind, DisplayName: config.DisplayName, Status: "unavailable", Auth: c.ProviderAuth{Status: "unknown"}, Models: []c.ProviderModel{}, Capabilities: c.ProviderCapabilities{Provider: config.Kind, Resume: true, Features: []string{}}, CheckedAt: "2026-01-01T00:00:00.000Z"}
		ready := checking
		ready.Status, ready.Installed, ready.Auth.Status = "ready", true, "authenticated"
		ready.RuntimeModes, ready.DefaultRuntimeMode = &[]string{mode}, &mode
		// No two Providers share an effort, so one that is carried over is refused.
		efforts := []string{"effort-" + standIns[i].name}
		ready.Models = []c.ProviderModel{{ID: standIns[i].model, Name: "Model", IsDefault: true, Availability: "available", ReasoningEfforts: efforts, ServiceTiers: []string{}}}
		adapter := &ProviderProbeAdapter{InstanceID: config.InstanceID, Checking: func() c.ProviderSnapshot { return checking }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return ready, nil }}
		if err := registry.ReplaceAdapter(config, adapter, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := registry.ProbeTasks().Probe(t.Context(), adapter); err != nil {
			t.Fatal(err)
		}
	}
	f.service = sqliteChatServiceWith(t, f.storage, sqliteChatViews(t, f.storage), registry, NewWorktreeResources())
	f.service.providerProcesses.pressure = nil
	t.Cleanup(f.service.shutdownCodexHosts)
	seedSQLiteThread(t, f.storage, "ws", "chat", map[string]any{"interactionMode": "default"})
	f.choose(standIns[0])
	return f
}

func (f *switchFixture) configure(to switchStandIn) error {
	_, err := f.service.UpdateConfiguration(c.ChatThreadConfigurationInput{ThreadID: "chat", ProviderInstanceID: to.id(), ModelID: to.model})
	return err
}

func (f *switchFixture) choose(to switchStandIn) {
	f.t.Helper()
	if err := f.configure(to); err != nil {
		f.t.Fatalf("the Chat did not change to %s: %v", to.name, err)
	}
}

func (f *switchFixture) send(content string) string {
	f.t.Helper()
	id := uuid.NewString()
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: id, Content: content, CreatedAt: chatNow()}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// ask sends a message to the Chat's Provider, waits for its answer, and returns
// the message's ID and what the Provider received for it.
func (f *switchFixture) ask(of switchStandIn, content string) (string, switchPrompt) {
	f.t.Helper()
	before := len(f.prompts(of))
	id := f.send(content)
	f.replies = append(f.replies, of.name+":"+content)
	settledReplies(f.t, f.service, f.storage, f.replies...)
	prompts := f.prompts(of)
	if len(prompts) != before+1 {
		f.t.Fatalf("%s took %d messages for one", of.name, len(prompts)-before)
	}
	return id, prompts[before]
}

// prompts are the messages a Provider took, oldest first.
func (f *switchFixture) prompts(of switchStandIn) []switchPrompt {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.root, of.name, "prompts"))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	var prompts []switchPrompt
	for line := range strings.Lines(string(raw)) {
		var prompt switchPrompt
		if err := json.Unmarshal([]byte(line), &prompt); err != nil {
			f.t.Fatal(err)
		}
		prompts = append(prompts, prompt)
	}
	return prompts
}

// mark creates one of the files a stand-in obeys, and returns how to remove it.
func (f *switchFixture) mark(of switchStandIn, name string) func() {
	f.t.Helper()
	path := filepath.Join(f.root, of.name, name)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return func() { _ = os.Remove(path) }
}

// carries checks that a prompt holds these parts of the Chat in this order and
// ends with the message itself.
func (f *switchFixture) carries(prompt switchPrompt, message string, earlier ...string) {
	f.t.Helper()
	rest := prompt.Text
	for _, part := range append(earlier, message) {
		at := strings.Index(rest, part)
		if at < 0 {
			f.t.Fatalf("%q is missing or out of order in:\n%s", part, prompt.Text)
		}
		rest = rest[at+len(part):]
	}
	if strings.TrimSpace(rest) != "" || strings.Count(prompt.Text, message) != 1 {
		f.t.Fatalf("the message is not the end of the prompt:\n%s", prompt.Text)
	}
}

// eachSwitch runs a scenario for every ordered pair of stand-ins.
func eachSwitch(t *testing.T, scenario func(t *testing.T, from, to switchStandIn)) {
	for _, from := range switchStandIns {
		for _, to := range switchStandIns {
			if from.id() == to.id() {
				continue
			}
			t.Run(from.name+" to "+to.name, func(t *testing.T) {
				t.Parallel()
				scenario(t, from, to)
			})
		}
	}
}

// otherStandIn is a stand-in of another kind.
func otherStandIn(than switchStandIn) switchStandIn {
	return switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind != than.kind })]
}

// Every Provider Hearth can run takes part in the tests of this file, so one
// added later cannot ship without continuing, and handing over, a Chat.
func TestEveryProviderHasASwitchStandIn(t *testing.T) {
	t.Parallel()
	for _, kind := range c.ProviderKinds {
		if !slices.ContainsFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == kind }) {
			t.Errorf("Provider %q has no stand-in: add one to switchStandIns", kind)
		}
	}
}

// A Chat goes on with any other Provider without losing its conversation: the
// new session receives every earlier message once, in order, before the new
// one, and is resumed after that. The Chat still owns the session it left, so it
// is not offered as someone else's. Going back begins another session, which
// receives what was said meanwhile.
func TestChatContinuesWithAnotherProvider(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		_, alpha := f.ask(from, "alpha")
		f.carries(alpha, "alpha")

		// Until a message is sent nothing is left behind.
		f.choose(to)
		f.choose(from)
		if _, second := f.ask(from, "bravo"); second.Session != alpha.Session || second.Text != "bravo" {
			t.Fatalf("changing back before a message lost the session: %+v after %+v", second, alpha)
		}

		f.choose(to)
		thread, err := f.storage.ReadChatSnapshot("chat", 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if view, _ := f.service.registry.Capture(); thread.Thread.RuntimeMode != *view.find(to.id()).Snapshot.DefaultRuntimeMode {
			t.Fatalf("the Chat runs %s with the permissions %q", to.name, thread.Thread.RuntimeMode)
		}
		_, charlie := f.ask(to, "charlie")
		f.carries(charlie, "charlie", "User: alpha", from.name+":alpha", "User: bravo", from.name+":bravo")
		if _, delta := f.ask(to, "delta"); delta.Session != charlie.Session || delta.Text != "delta" {
			t.Fatalf("the session was not simply resumed: %+v after %+v", delta, charlie)
		}

		f.choose(from)
		_, echo := f.ask(from, "echo")
		f.carries(echo, "echo", "User: bravo", "User: charlie", to.name+":charlie", "User: delta")
		if echo.Session == alpha.Session {
			t.Fatal("a session that misses part of the Chat was resumed")
		}

		var notes [][2]any
		for _, activity := range settledReplies(t, f.service, f.storage, f.replies...).Activities {
			switch activity.EventType {
			case c.ChatProviderChanged:
				notes = append(notes, [2]any{activity.Payload["previousProvider"], activity.Payload["provider"]})
			case c.ChatModelChanged, c.ChatAccountChanged, "turn.failed":
				t.Errorf("unexpected note %s: %+v", activity.EventType, activity.Payload)
			}
		}
		if want := [][2]any{{from.id(), to.id()}, {to.id(), from.id()}}; !slices.Equal(notes, want) {
			t.Fatalf("the Chat notes the changes %v, want %v", notes, want)
		}
		for instance, sessions := range map[string][]string{from.id(): {alpha.Session, echo.Session}, to.id(): {charlie.Session}} {
			config, _ := f.storage.ProviderSettings().Instance(instance)
			owners, err := f.storage.historyOwners(config)
			if err != nil || len(owners) != len(sessions) {
				t.Fatalf("%s: the Chat owns %v, want the sessions %v: %v", instance, owners, sessions, err)
			}
			for key, owner := range owners {
				if owner != "chat" || !slices.ContainsFunc(sessions, func(id string) bool { return strings.Contains(key, id) }) {
					t.Fatalf("%s: session %s belongs to %q", instance, key, owner)
				}
			}
		}
	})
}

// A Provider that fails before it takes the first message after a change has
// received nothing, even if its session exists. The next message must bring the
// conversation again, or the Provider answers without knowing of it.
func TestFailedFirstMessageStillHandsOverTheChat(t *testing.T) {
	t.Parallel()
	for _, to := range switchStandIns {
		from := otherStandIn(to)
		t.Run(to.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, from, to)
			f.ask(from, "alpha")
			f.choose(to)
			accept := f.mark(to, "refuse")
			f.send("bravo")
			if failed := settledReplies(t, f.service, f.storage, f.replies...); failed.Thread.Status != "failed" {
				t.Fatalf("a refused message left the Chat %s", failed.Thread.Status)
			}
			accept()
			_, charlie := f.ask(to, "charlie")
			f.carries(charlie, "charlie", "User: alpha", from.name+":alpha")
		})
	}
}

// Going back to the message that began a session discards that session, so the
// one that follows must receive the conversation too. Messages from before the
// change stay, but their Provider can no longer be taken back to them.
func TestRewindToTheFirstMessageAfterAProviderChange(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		f.ask(from, "alpha")
		bravo, _ := f.ask(from, "bravo")
		f.choose(to)
		charlie, first := f.ask(to, "charlie")
		f.ask(to, "delta")
		if _, err := f.service.RewindChat(t.Context(), c.ChatRewindInput{ThreadID: "chat", MessageID: bravo, OperationID: uuid.NewString()}); err == nil {
			t.Fatal("the Chat went back within a session it left")
		}
		if _, err := f.service.RewindChat(t.Context(), c.ChatRewindInput{ThreadID: "chat", MessageID: charlie, OperationID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
		f.replies = f.replies[:2]
		_, echo := f.ask(to, "echo")
		f.carries(echo, "echo", "User: alpha", "User: bravo", from.name+":bravo")
		if echo.Session == first.Session || strings.Contains(echo.Text, "charlie") {
			t.Fatalf("the Provider still knows the message taken back: %+v", echo)
		}
	})
}

// A Chat keeps its Provider while that one works on it: the answer under way
// must end where it began, and the change is possible right after.
func TestProviderChangeWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	for _, from := range switchStandIns {
		to := otherStandIn(from)
		t.Run(from.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, from, to)
			release := f.mark(from, "hold")
			f.send("alpha")
			waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
			if err := f.configure(to); err == nil || !strings.Contains(err.Error(), "CHAT_THREAD_BUSY") {
				t.Fatalf("the Chat changed its Provider during a Turn: %v", err)
			}
			release()
			f.replies = []string{from.name + ":alpha"}
			settledReplies(t, f.service, f.storage, f.replies...)
			f.choose(to)
			_, bravo := f.ask(to, "bravo")
			f.carries(bravo, "bravo", "User: alpha", from.name+":alpha")
		})
	}
}

// seedConversation puts messages into the Chat, by turns of the user and of an
// agent, as if a Provider had taken them.
func seedConversation(t *testing.T, storage *SQLiteStorage, messages ...string) {
	t.Helper()
	if err := storage.mutateChat("chat", func(th *c.ChatThread, w *chatWrite) error {
		turn := ""
		for i, content := range messages {
			role := "assistant"
			if i%2 == 0 {
				role, turn = "user", uuid.NewString()
			}
			w.Messages = append(w.Messages, c.ChatMessage{ID: uuid.NewString(), ThreadID: th.ID, TurnID: turn, LogicalTurnID: turn, Ordinal: th.NextOrdinal, Role: role, Stream: "assistant", Status: "done", Content: content, CreatedAt: chatNow(), UpdatedAt: chatNow()})
			th.NextOrdinal++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// seedCompaction has the agent of the Chat compact its context now.
func seedCompaction(t *testing.T, storage *SQLiteStorage, status string) {
	t.Helper()
	if err := storage.mutateChat("chat", func(th *c.ChatThread, w *chatWrite) error {
		w.Activities = append(w.Activities, c.ChatActivity{ID: uuid.NewString(), ThreadID: th.ID, Ordinal: th.NextOrdinal, Kind: "compaction", Status: status, Payload: map[string]any{}, CreatedAt: chatNow(), UpdatedAt: chatNow()})
		th.NextOrdinal++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A new session receives whole what the agent before had since it last compacted
// its context, or the whole Chat if it never did, as far as the model holds it.
func TestHandoffIsWholeSinceTheLastCompaction(t *testing.T) {
	t.Parallel()
	storage := sqliteWorktreeFixture(t, "ws")
	seedSQLiteThread(t, storage, "ws", "chat", nil)
	message := func(name string) string { return name + strings.Repeat("长", 20_000) + name }
	seedConversation(t, storage, message("one"), message("two"))
	const omission = "characters omitted"
	handoff := func(budget int, whole ...string) string {
		t.Helper()
		text, err := storage.earlierConversation(t.Context(), "chat", "", budget)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range whole {
			if !strings.Contains(text, message(name)) {
				t.Fatalf("%q is not whole", name)
			}
		}
		return text
	}
	// The sizes in bytes: a message has a bit over 60,000.
	if text := handoff(900_000, "one", "two"); strings.Contains(text, omission) {
		t.Fatal("a Chat that fits was shortened")
	}
	// One that ended without result leaves the agent all it had.
	for _, status := range []string{"failed", "interrupted", "running"} {
		seedCompaction(t, storage, status)
	}
	handoff(900_000, "one", "two")

	// Before a compaction, long messages are shortened; after it, none is.
	for _, status := range []string{"done", "completed"} {
		seedCompaction(t, storage, status)
		seedConversation(t, storage, message(status+"-question"), message(status+"-answer"))
	}
	text := handoff(900_000, "completed-question", "completed-answer")
	if count := strings.Count(text, omission); count != 4 {
		t.Fatalf("%d messages were shortened, want the four before the last compaction", count)
	}
	// A model with less room gets the newest whole and the rest shortened.
	text = handoff(100_000, "completed-answer")
	if strings.Contains(text, message("completed-question")) || !strings.Contains(text, "User: completed-question") || len(text) > 160_000 {
		t.Fatalf("the budget was not kept: %d bytes", len(text))
	}
}

// The model a Chat changes to decides how much it is handed.
func TestHandoffFitsTheModel(t *testing.T) {
	t.Parallel()
	f := newSwitchFixture(t, switchStandIns[0])
	thread := func(instance, model string) c.ChatThread {
		return c.ChatThread{ProviderInstanceID: &instance, ModelID: &model}
	}
	known := switchStandIns[0]
	snapshot := f.service.registry.Snapshot(known.id())
	if budget := f.service.handoffBudget(thread(known.id(), known.model)); budget != 300_000 {
		t.Errorf("a model that does not tell its context is handed %d bytes", budget)
	}
	for window, want := range map[float64]int{32_000: 48_000, 1_000_000: handoffByteLimit} {
		snapshot.Models[0].ContextWindowTokens = &window
		config, _ := f.storage.ProviderSettings().Instance(known.id())
		adapter := &ProviderProbeAdapter{InstanceID: known.id(), Checking: func() c.ProviderSnapshot { return *snapshot }, Probe: func(context.Context) (c.ProviderSnapshot, error) { return *snapshot, nil }}
		if err := f.service.registry.ReplaceAdapter(config, adapter, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.registry.ProbeTasks().Probe(t.Context(), adapter); err != nil {
			t.Fatal(err)
		}
		if budget := f.service.handoffBudget(thread(known.id(), known.model)); budget != want {
			t.Errorf("a context of %.0f tokens is handed %d bytes, want %d", window, budget, want)
		}
	}
}

// What came before a compaction is told as far as it fits: the first message, the
// newest ones, and where to read what lies between, down to the last character.
func TestLongChatIsHandedOverWithAWayToTheRest(t *testing.T) {
	t.Parallel()
	storage := sqliteWorktreeFixture(t, "ws")
	seedSQLiteThread(t, storage, "ws", "chat", nil)
	service := &ChatService{storage: storage}
	const turns = 100
	// Two bytes are not two characters: the limits hold for any language.
	question := func(i int) string { return fmt.Sprintf("question-%03d%s", i, strings.Repeat("问", 500)) }
	answer := func(i int) string { return fmt.Sprintf("answer-%03d%s", i, strings.Repeat("答", 500)) }
	long := "long-start" + strings.Repeat("一二三四五六七八九十", 5000) + "long-end"
	var messages []string
	for i := range turns {
		messages = append(messages, question(i), answer(i))
	}
	seedConversation(t, storage, append(messages, "the last question", long)...)
	seedCompaction(t, storage, "completed")
	text, err := service.conversationHandoff(t.Context(), c.ChatThread{ID: "chat"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if count := len([]rune(text)); count > earlierConversationLimit+earlierMessageLimit || count < earlierConversationLimit*9/10 {
		t.Fatalf("the handoff has %d characters", count)
	}
	for _, part := range []string{question(0), question(turns - 1), answer(turns - 1), "the last question", "long-start", "long-end"} {
		if strings.Count(text, part) != 1 {
			t.Fatalf("%.20s is in the handoff %d times", part, strings.Count(text, part))
		}
	}
	// marked returns the count and the cursor of a mark.
	marked := func(pattern string) (int, string) {
		t.Helper()
		match := regexp.MustCompile(pattern).FindStringSubmatch(text)
		if match == nil {
			t.Fatalf("no %s in the handoff", pattern)
		}
		count, _ := strconv.Atoi(match[1])
		return count, match[2]
	}
	read := func(args map[string]any, out any) {
		t.Helper()
		args["threadId"] = "chat"
		raw, _ := json.Marshal(args)
		page, err := service.callAgentTool(t.Context(), "chat", threadReaderTool(), raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(page), out); err != nil {
			t.Fatal(err)
		}
	}

	// The omitted messages follow from the cursor, without those already given.
	omitted, cursor := marked(`\[(\d+) older messages omitted: cursor "([^"]+)"\]`)
	seen := map[string]bool{}
	for cursor != "" {
		var page struct {
			Turns []threadReadTurn
			Page  struct{ NextCursor string }
		}
		read(map[string]any{"cursor": cursor, "turnLimit": 10}, &page)
		for _, turn := range page.Turns {
			for _, item := range turn.Items {
				seen[item.Text] = true
			}
		}
		cursor = page.Page.NextCursor
	}
	for i := range turns {
		for _, message := range []string{question(i), answer(i)} {
			if given := strings.Contains(text, message); i > 0 && given == seen[message] {
				t.Fatalf("%.12s is given: %t, read: %t", message, given, seen[message])
			}
		}
	}
	if omitted != len(seen)-1 {
		t.Fatalf("%d messages are said to be omitted, besides the first; %d were read", omitted, len(seen))
	}

	// The rest of a shortened message can be read to its end.
	left, content := marked(`\[(\d+) characters omitted: contentCursor "([^"]+)"\]`)
	if left != len([]rune(long))-earlierMessageLimit {
		t.Fatalf("%d characters are said to be omitted", left)
	}
	rest := ""
	for content != "" {
		var page struct{ Item threadReadItem }
		read(map[string]any{"contentCursor": content, "maxOutputCharsPerItem": 20000}, &page)
		rest += page.Item.Text
		content = page.Item.NextContentCursor
	}
	if rest != string([]rune(long)[earlierMessageLimit-earlierMessageTail:]) {
		t.Fatalf("read %d characters of the rest", len([]rune(rest)))
	}

	// A message still being written has no fixed rest to continue in.
	sqliteExec(t, storage, `UPDATE chat_messages SET snapshot_json=json_set(snapshot_json,'$.status','streaming') WHERE json_extract(snapshot_json,'$.content')=?`, long)
	var page struct{ Turns []threadReadTurn }
	read(map[string]any{}, &page)
	if item := page.Turns[0].Items[1]; !item.Truncated || item.NextContentCursor != "" {
		t.Fatalf("a growing message can be continued: %+v", item.NextContentCursor)
	}
}

// Every Provider takes the handoff of a long Chat whole.
func TestEveryProviderTakesALongHandoff(t *testing.T) {
	t.Parallel()
	for _, standIn := range switchStandIns {
		t.Run(standIn.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, standIn)
			var messages []string
			for i := range 100 {
				messages = append(messages, fmt.Sprintf("question-%03d%s", i, strings.Repeat("问", 500)), fmt.Sprintf("answer-%03d%s", i, strings.Repeat("答", 500)))
			}
			seedConversation(t, f.storage, messages...)
			seedCompaction(t, f.storage, "completed")
			f.send("go on")
			waitUntil(t, standIn.name+" answers", func() bool {
				snapshot, err := f.storage.ReadChatSnapshot("chat", 1, nil)
				return err == nil && snapshot.Thread.Status == "idle" && !f.service.working("chat") && len(f.prompts(standIn)) == 1
			})
			prompt := f.prompts(standIn)[0]
			f.carries(prompt, "go on", "User: "+messages[0], "older messages omitted", messages[len(messages)-2], messages[len(messages)-1])
			if count := len([]rune(prompt.Text)); count < earlierConversationLimit {
				t.Fatalf("%s received only %d characters", standIn.name, count)
			}
		})
	}
}

// liveProviders are the entries of HEARTH_LIVE_PROVIDERS: signed-in agents of this
// computer, each with an optional model, such as "codex,claude:haiku,opencode,pi".
// Without it, the tests of real agents are skipped.
func liveProviders(t *testing.T) []string {
	t.Helper()
	selected := os.Getenv("HEARTH_LIVE_PROVIDERS")
	if selected == "" {
		t.Skip("opt-in real Providers")
	}
	return strings.Split(selected, ",")
}

// newLiveFixture is a Chat that can use the selected real agents.
func newLiveFixture(t *testing.T, selected []string) (*switchFixture, []switchStandIn) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	f := &switchFixture{t: t, root: root}
	f.storage, _ = sqliteFixture(t)
	seedSQLiteWorktrees(t, f.storage, "ws")
	sqliteExec(t, f.storage, "UPDATE worktrees SET path=? WHERE id='ws'", root)
	bus, err := NewRuntimeEventBus("live")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	providers, err := OpenHostProviders(t.Context(), f.storage, bus, home, environmentMap)
	if err != nil {
		t.Fatal(err)
	}
	var agents []switchStandIn
	for _, entry := range selected {
		kind, model, _ := strings.Cut(strings.TrimSpace(entry), ":")
		if _, err := providers.Registry.Refresh(t.Context(), kind); err != nil {
			t.Fatal(err)
		}
		snapshot := providers.Registry.Snapshot(kind)
		if snapshot == nil || snapshot.Status != "ready" {
			t.Fatalf("%s is not ready: %+v", kind, snapshot)
		}
		at := slices.IndexFunc(snapshot.Models, func(m c.ProviderModel) bool {
			return m.Availability == "available" && (m.ID == model || model == "" && m.IsDefault)
		})
		if at < 0 && model == "" {
			at = 0
		}
		if at < 0 || len(snapshot.Models) == 0 {
			t.Fatalf("%s does not offer the model %q", kind, model)
		}
		agents = append(agents, switchStandIn{kind: kind, name: kind, model: snapshot.Models[at].ID})
		t.Logf("%s %s with %s", kind, *cmp.Or(snapshot.Version, new(string)), snapshot.Models[at].ID)
	}
	f.service = sqliteChatServiceWith(t, f.storage, sqliteChatViews(t, f.storage), providers.Registry, NewWorktreeResources())
	t.Cleanup(f.service.shutdownCodexHosts)
	t.Cleanup(func() { f.service.openCodeHosts.stop("") })
	seedSQLiteThread(t, f.storage, "ws", "chat", map[string]any{"interactionMode": "default"})
	return f, agents
}

// askLive sends a message to a real agent, the one the Chat uses now, and returns
// its answer.
func (f *switchFixture) askLive(agent switchStandIn, content string) string {
	f.t.Helper()
	id := f.send(content)
	started := time.Now()
	for time.Since(started) < 4*time.Minute {
		time.Sleep(200 * time.Millisecond)
		snapshot, err := f.storage.ReadChatSnapshot("chat", 100, nil)
		if err != nil {
			f.t.Fatal(err)
		}
		if len(snapshot.PendingInteractions) > 0 {
			f.t.Fatalf("%s asks for permission: %s", agent.name, snapshot.PendingInteractions[0].Title)
		}
		if snapshot.Thread.Status == "running" || f.service.working("chat") {
			continue
		}
		at := slices.IndexFunc(snapshot.Messages, func(m c.ChatMessage) bool { return m.ID == id })
		answer := ""
		for _, message := range snapshot.Messages[at+1:] {
			if message.Role == "assistant" && message.Stream != "reasoning" {
				answer += message.Content + "\n"
			}
		}
		tools := []string{}
		for _, activity := range snapshot.Activities {
			if activity.Ordinal > snapshot.Messages[at].Ordinal && activity.Kind == "tool" {
				tools = append(tools, activity.Title)
			}
		}
		f.t.Logf("%-8s %4.1fs tools %q: %s", agent.name, time.Since(started).Seconds(), tools, strings.TrimSpace(answer))
		if snapshot.Thread.Status != "idle" {
			f.t.Fatalf("%s ended %s: %+v", agent.name, snapshot.Thread.Status, snapshot.Activities)
		}
		return answer
	}
	f.t.Fatalf("%s did not answer", agent.name)
	return ""
}

// Real agents continue each other's work in one Chat: each knows every code word
// given to the ones before it, and can look up what a tool returned to another.
// It uses the signed-in agents of this computer and costs a few short messages
// of each.
func TestLiveProvidersContinueOneChat(t *testing.T) {
	f, agents := newLiveFixture(t, liveProviders(t))
	root := f.root

	// read has the agent see a new marker that is only in a tool's output.
	path := filepath.Join(root, "marker.txt")
	read := func(agent switchStandIn) string {
		t.Helper()
		marker := uuid.NewString()
		if err := os.WriteFile(path, []byte(marker+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.askLive(agent, "The file marker.txt in the working directory has new content. Read it with a tool, so that the tool's output shows the content. Never write the content in a reply; it is not a code word. Reply only with: done")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return marker
	}
	// lookUp has the agent find a marker that no message of the Chat contains.
	lookUp := func(agent switchStandIn, marker string) {
		t.Helper()
		snapshot, err := f.storage.ReadChatSnapshot("chat", 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(snapshot.Messages, func(m c.ChatMessage) bool { return m.Stream != "reasoning" && strings.Contains(m.Content, marker) }) {
			t.Fatal("an agent repeated the marker, so looking it up would prove nothing")
		}
		if answer := f.askLive(agent, "marker.txt has been deleted since. What did it contain when it was last read in this conversation? Look the tool's output up with the read_thread tool. Reply only with the content."); !strings.Contains(answer, marker) {
			t.Errorf("%s could not look up what the tool returned", agent.name)
		}
	}
	var words []string
	visit := func(agent switchStandIn) {
		t.Helper()
		word := fmt.Sprintf("word%s", uuid.NewString()[:6])
		words = append(words, word)
		answer := f.askLive(agent, "The next code word is "+word+". Reply only with all code words (word and six characters) given in this conversation so far, in order, separated by commas. Use no tools.")
		rest := answer
		for _, word := range words {
			at := strings.Index(rest, word)
			if at < 0 {
				t.Errorf("%s does not know %s, or its place", agent.name, word)
				return
			}
			rest = rest[at:]
		}
	}
	// Every change from one agent to another happens once in each direction.
	for i, from := range agents {
		f.choose(from)
		visit(from)
		for _, to := range agents[i+1:] {
			marker := ""
			if i == 0 {
				marker = read(from)
			}
			f.choose(to)
			visit(to)
			if i == 0 {
				lookUp(to, marker)
			}
			f.choose(from)
			visit(from)
		}
	}
}

// A real agent that takes over a long Chat knows, without a tool, all that was
// said since the last compaction and what the Chat began with. It can look up
// what was left out from before.
func TestLiveProvidersContinueALongChat(t *testing.T) {
	for _, selected := range liveProviders(t) {
		t.Run(selected, func(t *testing.T) {
			t.Parallel()
			// An answer would tell the next agent, so each has a Chat of its own.
			f, agents := newLiveFixture(t, []string{selected})
			fact := func() string { return "fact" + uuid.NewString()[:8] }
			goal, middle, old, after, inside, last := fact(), fact(), fact(), fact(), fact(), fact()
			filler := strings.Repeat("We compared the options, kept the current design and noted the open points for later. ", 12)
			report := func(number string) string {
				return "The report begins. " + strings.Repeat(filler, 20) + "The approval number of this report is " + number + ". " + strings.Repeat(filler, 20) + "The report ends."
			}
			// discuss gives each service a deploy code, that of one a known code.
			discuss := func(from, to, known int, code string) (messages []string) {
				for i := from; i < to; i++ {
					deploy := fact()
					if i == known {
						deploy = code
					}
					messages = append(messages, fmt.Sprintf("Service %d: its deploy code is %s. %s", i, deploy, filler), fmt.Sprintf("Noted for service %d. %s", i, filler))
				}
				return messages
			}
			before := slices.Concat([]string{"We plan the rollout of 200 services. The codename of the project is " + goal + ".", "Understood. " + filler},
				discuss(1, 150, 60, middle), []string{"Write the first report.", report(old)})
			since := slices.Concat(discuss(150, 200, 151, after), []string{"Write the second report.", report(inside), "The release day is " + last + ".", "Noted."})
			seedConversation(t, f.storage, before...)
			seedCompaction(t, f.storage, "completed")
			seedConversation(t, f.storage, since...)
			t.Logf("the Chat has %d characters before the compaction and %d after it", len(strings.Join(before, "")), len(strings.Join(since, "")))
			f.choose(agents[0])
			ask := func(question string, wants ...string) {
				t.Helper()
				answer := f.askLive(agents[0], "From this conversation: "+question+" Reply only with the values in this order, separated by commas.")
				for i, want := range wants {
					if !strings.Contains(answer, want) {
						t.Errorf("%s does not know value %d, %s", agents[0].name, i+1, want)
					}
				}
			}
			ask("what is the codename of the project, the deploy code of service 151, the approval number of the second report, and the release day? Use no tools.", goal, after, inside, last)
			ask("what is the deploy code of service 60, and the approval number of the first report? Look up what you were not given.", middle, old)
		})
	}
}
