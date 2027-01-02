package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/realpath"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// switchStandIn is a Provider stand-in for the tests every Provider must pass.
// It gives each session it starts an ID of its own, refuses to resume one it
// does not know, and writes every message it takes to the file "prompts" of its
// directory, as a switchPrompt per line, with the system instructions the session has then. It answers "<instance>:<last line of the
// message>", passing over what Hearth added to it. While the file "refuse" exists it takes no message, and while
// "hold" exists it does not finish an answer. Codex ends it as interrupted once "stop" is there. What a Provider takes into its
// history besides messages comes at the start of the next one it logs.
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

type switchPrompt struct{ Session, Text, System string }

const switchPrelude = `import glob, json, os, sys, time, uuid
root = os.path.dirname(os.path.realpath(__file__))
instance = os.path.basename(root)
if '--version' in sys.argv:
    print('99.0.0'); sys.exit(0)
def exists(name): return os.path.exists(os.path.join(root, name))
def out(**event): print(json.dumps(event), flush=True)
told = {} # The system instructions of each session.
def take(session, text):
    with open(os.path.join(root, 'prompts'), 'a') as log: log.write(json.dumps({'session': session, 'text': text, 'system': told.get(session, '')}) + '\n')
    return instance + ':' + text.split('\n\n<hearth_context>')[0].split('\n\n<user_messages>')[0].strip().split('\n')[-1]
# begin gives the instructions that a session began with, which are those now if it is new.
def begin(session, instructions):
    path = os.path.join(root, 'began-' + session)
    if not os.path.exists(path): open(path, 'w').write(instructions)
    return open(path).read()
def hold():
    while exists('hold') and not exists('stop'): time.sleep(.005)
`

// switchStandIns has a stand-in for each protocol Hearth speaks. A new Provider
// kind joins every test below by adding its own here.
var switchStandIns = []switchStandIn{
	{kind: "codex", name: "codex", model: "fixture/model", home: func(config *c.ProviderInstanceConfig, dir string) { config.HomePath = &dir }, script: `
turns, day = 0, os.path.join(root, 'sessions', '2026', '01', '01')
# A thread is saved once it has something in it.
def save(session):
    os.makedirs(day, exist_ok=True)
    open(os.path.join(day, 'rollout-2026-01-01T00-00-00-' + session + '.jsonl'), 'a').write('{}\n')
for line in sys.stdin:
    event = json.loads(line)
    if 'id' not in event or 'method' not in event: continue
    method, params, result = event['method'], event.get('params') or {}, {}
    if method == 'thread/start':
        session = str(uuid.uuid4())
    if method == 'thread/resume':
        session = params['threadId']
        if not glob.glob(os.path.join(day, '*' + session + '.jsonl')):
            out(id=event['id'], error={'code':-32600,'message':'no rollout found'}); continue
    if method in ('thread/start', 'thread/resume'):
        # A saved thread goes on with the instructions it has.
        told[session] = begin(session, params.get('developerInstructions', ''))
        result = {'thread':{'id':session},'model':'fixture/model'}
    if method == 'turn/start':
        if exists('refuse'):
            out(id=event['id'], error={'code':-32000,'message':'refused'}); continue
        turns += 1
        turn, session = 'turn-%s-%d' % (uuid.uuid4(), turns), params['threadId']
        result = {'turn':{'id':turn,'status':'inProgress'}}
        save(session)
    if method == 'thread/inject_items':
        # An older Codex does not know the method.
        if exists('no-history'):
            out(id=event['id'], error={'code':-32601,'message':'unknown method'}); continue
        save(params['threadId'])
        with open(os.path.join(root, 'added-' + params['threadId']), 'a') as added:
            for item in params['items']:
                kind = {'user':'input_text', 'developer':'input_text', 'assistant':'output_text'}[item['role']]
                added.write(json.dumps(item['role'].capitalize() + ': ' + ''.join(part['text'] for part in item['content'] if part['type'] == kind)) + '\n')
        if exists('lose-answer'): sys.exit(1)
    out(id=event['id'], result=result)
    if method != 'turn/start': continue
    texts, added = [], os.path.join(root, 'added-' + session)
    if os.path.exists(added):
        texts = [json.loads(line) for line in open(added)]
        os.remove(added)
    reply = take(session, '\n\n'.join(texts + [part['text'] for part in params['input'] if part['type'] == 'text']))
    hold()
    out(method='item/completed', params={'threadId':session,'turnId':turn,'item':{'id':'reply-' + turn,'type':'agentMessage','text':reply}})
    out(method='turn/completed', params={'threadId':session,'turn':{'id':turn,'status':'interrupted' if exists('stop') else 'completed'}})
`},
	{kind: "claude", name: "claude", model: "model", home: func(config *c.ProviderInstanceConfig, dir string) { config.HomePath = &dir }, script: `
def argument(name): return sys.argv[sys.argv.index(name) + 1] if name in sys.argv else ''
projects = os.path.join(root, '.claude', 'projects', 'worktree')
os.makedirs(projects, exist_ok=True)
session = argument('--resume')
if session and not os.path.exists(os.path.join(projects, session + '.jsonl')):
    print('No conversation found with session ID: ' + session, file=sys.stderr); sys.exit(1)
session = session or str(uuid.uuid4())
open(os.path.join(root, 'folder'), 'w').write(argument('--add-dir'))
told[session], prompt_hooks = begin(session, argument('--append-system-prompt')), []
def say(**event): out(session_id=session, **event)
for line in sys.stdin:
    event = json.loads(line)
    if event['type'] == 'control_request':
        for hook in event['request'].get('hooks', {}).get('UserPromptSubmit', []): prompt_hooks += hook['hookCallbackIds']
        say(type='control_response', response={'request_id':event['request_id'],'subtype':'success','response':{}})
    if event['type'] != 'user': continue
    if exists('refuse'): sys.exit(1)
    open(os.path.join(projects, session + '.jsonl'), 'a').write('{}\n')
    # Hooks add what the model reads apart from the prompt, before the run begins but
    # after Claude has named the session.
    say(type='system', subtype='session_state_changed', state='running')
    beside = []
    for hook in prompt_hooks:
        say(type='control_request', request_id='prompt', request={'subtype':'hook_callback','callback_id':hook,'input':{'hook_event_name':'UserPromptSubmit'}})
        answer = json.loads(sys.stdin.readline())['response']['response'].get('hookSpecificOutput')
        if answer: beside.append('System: ' + answer['additionalContext'])
    say(type='system', subtype='init')
    reply, id = take(session, '\n\n'.join(beside + [part['text'] for part in event['message']['content'] if part['type'] == 'text'])), str(uuid.uuid4())
    hold()
    say(type='stream_event', event={'type':'message_start','message':{'id':id}})
    say(type='assistant', uuid=id, message={'id':id,'content':[{'type':'text','text':reply}]})
    say(type='result', subtype='success')
`},
	{kind: "pi", name: "pi", model: "fixture/model", home: func(config *c.ProviderInstanceConfig, dir string) { config.AgentDir = &dir }, script: `
def argument(name): return sys.argv[sys.argv.index(name) + 1] if name in sys.argv else ''
def header(path): return json.loads(open(path).readline())
journal, source, asked = argument('--session'), argument('--fork'), 0
if journal and not os.path.exists(journal):
    print('no such session', file=sys.stderr); sys.exit(1)
# It works in the folder a session began in, and nowhere else.
if journal and header(journal)['cwd'] != os.getcwd():
    print('stored session working directory does not exist', file=sys.stderr); sys.exit(1)
if not journal:
    session = str(uuid.uuid4())
    journal = os.path.join(argument('--session-dir') or root, session + '.jsonl')
    kept = open(source).readlines()[1:] if source else []
    open(journal, 'w').writelines([json.dumps({'type':'session', 'id':session, 'cwd':os.getcwd()}) + '\n'] + kept)
session = header(journal)['id']
if '--append-system-prompt' in sys.argv: told[session] = sys.argv[sys.argv.index('--append-system-prompt') + 1]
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
	{kind: "antigravity", name: "antigravity", model: "fixture-model", home: func(config *c.ProviderInstanceConfig, dir string) {
		config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "HOME", Value: dir}, {Name: "USERPROFILE", Value: dir}}
	}, script: `
sessions = os.path.join(root, '.gemini', 'antigravity-cli', 'conversations')
os.makedirs(sessions, exist_ok=True)
def path(session): return os.path.join(sessions, session + '.db')
def steps(session): return [json.loads(line) for line in open(path(session))]
def options(**chosen):
    known = {'model':['fixture-model'], 'thought_level':['effort-antigravity'], 'mode':['default', 'accept-edits', 'plan']}
    return [{'id':id, 'currentValue':chosen.get(id, values[0]), 'options':[{'value':value, 'name':value} for value in values]} for id, values in known.items()]
def fail(id, code, message): out(jsonrpc='2.0', id=id, error={'code':code, 'message':message})
if 'conversations' in sys.argv:
    # It keeps the transcripts.
    if os.path.exists(path(sys.argv[-1])): os.remove(path(sys.argv[-1]))
    sys.exit(0)
if '--agent' in sys.argv:
    # Print mode saves a session too. This one also has a subagent.
    session, subagent = str(uuid.uuid4()), str(uuid.uuid4())
    brain = os.path.join(sessions, '..', 'brain')
    os.makedirs(os.path.join(brain, session, '.system_generated', 'subagents'))
    os.makedirs(os.path.join(brain, subagent))
    open(os.path.join(brain, session, '.system_generated', 'subagents', subagent + '.json'), 'w').close()
    open(path(session), 'w').close()
    out(event='init', conversation_id=session)
    text = take(session, json.loads(sys.stdin.readline())['message']['content'])
    if exists('refuse'): sys.exit(1)
    out(event='result', result={'status':'SUCCESS', 'response':text}); sys.exit(0)
for line in sys.stdin:
    event = json.loads(line)
    if 'id' not in event: continue
    id, method, params, result = event['id'], event['method'], event['params'], {}
    session = params.get('sessionId')
    if session and not os.path.exists(path(session)):
        fail(id, -32603, 'session not found'); continue
    if method == 'session/new':
        session = str(uuid.uuid4())
        open(path(session), 'w').close()
        result = {'sessionId':session, 'configOptions':options()}
    if method == 'session/resume': result = {'configOptions':options()}
    if method in ('session/new', 'session/resume'):
        # What a session began with stays, before what it is given as it resumes.
        given = params.get('_meta', {}).get('antigravity', {}).get('systemPrompt', {}).get('append', '')
        first = begin(session, given)
        told[session] = first if method == 'session/new' else first + '\n\n' + given
    if method == 'session/set_config_option': result = {'configOptions':options(**{params['configId']:params['value']})}
    if method == 'session/fork':
        kept, session = open(path(session)).readlines(), str(uuid.uuid4())
        # Any other key copies the whole session.
        if 'jetbrains' in params['_meta']: kept = kept[:int(params['_meta']['jetbrains']['air']['fork']['messageId'].removeprefix('step-')) + 1]
        open(path(session), 'w').writelines(kept)
        result = {'sessionId':session}
    if method == 'session/list':
        names = [name.removesuffix('.db') for name in os.listdir(sessions) if name.endswith('.db')]
        result = {'sessions':[{'sessionId':name, 'cwd':params['cwd'], 'title':'Earlier work', 'updatedAt':'2026-01-02T03:04:05Z'} for name in names if steps(name)]}
    if method == 'session/load':
        for number, (role, text) in enumerate(steps(session)):
            report = {'sessionUpdate':'user_message_chunk'} if role == 'user' else {'sessionUpdate':'agent_message_chunk', 'messageId':'step-%d' % number}
            out(jsonrpc='2.0', method='session/update', params={'sessionId':session, 'update':{**report, 'content':{'type':'text', 'text':text}}})
        result = {'sessionId':session, 'configOptions':options()}
    if method == 'session/prompt':
        if exists('refuse'):
            fail(id, -32603, 'refused'); continue
        # It cuts a long message and says nothing.
        text = '\n\n'.join(part['text'] for part in params['prompt'] if part['type'] == 'text').encode()[:192000].decode(errors='ignore')
        parts = os.path.join(root, 'added-' + session)
        if text.endswith('reply only with OK.') or 'reply only with OK.\n\n' in text:
            with open(parts, 'a') as log: log.write(json.dumps(text) + '\n')
            reply = 'OK'
        else:
            if os.path.exists(parts):
                text = '\n\n'.join([json.loads(part) for part in open(parts)] + [text])
                os.remove(parts)
            reply = take(session, text)
        open(path(session), 'a').write(json.dumps(['user', text]) + '\n' + json.dumps(['reply', reply]) + '\n')
        out(jsonrpc='2.0', method='session/update', params={'sessionId':session, 'update':{'sessionUpdate':'agent_message_chunk', 'messageId':'step-%d' % (len(steps(session)) - 1), 'content':{'type':'text', 'text':reply}}})
        hold()
        result = {'stopReason':'end_turn'}
    out(jsonrpc='2.0', id=id, result=result)
`},
	{kind: "grok", name: "grok", model: "fixture-model", home: func(config *c.ProviderInstanceConfig, dir string) {
		config.EnvironmentVariables = []c.ProviderEnvironmentVariable{{Name: "GROK_HOME", Value: dir}}
	}, script: `
sessions = os.path.join(root, 'sessions', 'worktree')
def path(session): return os.path.join(sessions, session, 'chat_history.jsonl')
def known(session): return os.path.exists(os.path.join(sessions, session, 'summary.json'))
def steps(session): return [json.loads(line) for line in open(path(session)) if line.strip()]
def create(kept=[]):
    session = str(uuid.uuid4())
    os.makedirs(os.path.join(sessions, session))
    open(os.path.join(sessions, session, 'summary.json'), 'w').close()
    open(path(session), 'w').writelines(json.dumps(step) + '\n' for step in kept)
    return session
def delete(session):
    if known(session): os.remove(path(session)); os.remove(os.path.join(sessions, session, 'summary.json')); os.rmdir(os.path.join(sessions, session))
def options(**chosen):
    known = {'model':['fixture-model'], 'reasoning_effort':['effort-grok']}
    return [{'id':id, 'currentValue':chosen.get(id, values[0]), 'options':[{'value':value, 'name':value} for value in values]} for id, values in known.items()]
def fail(id, code, message): out(jsonrpc='2.0', id=id, error={'code':code, 'message':message})
if 'mcp' in sys.argv: print('[]'); sys.exit(0)
if 'delete' in sys.argv: delete(sys.argv[-1]); sys.exit(0)
if '--prompt-file' in sys.argv:
    if '--reasoning-effort' in sys.argv and sys.argv[sys.argv.index('--reasoning-effort') + 1] not in ('low', 'medium', 'high', 'xhigh'): sys.exit(1)
    # Print mode saves a session too.
    session = create()
    text = take(session, open(sys.argv[sys.argv.index('--prompt-file') + 1]).read())
    if exists('refuse'): sys.exit(1)
    out(text=text, sessionId=session, stopReason='EndTurn'); sys.exit(0)
for line in sys.stdin:
    event = json.loads(line)
    if 'id' not in event: continue
    id, method, params, result = event['id'], event['method'], event['params'], {}
    session = params.get('sessionId')
    if session and not known(session):
        fail(id, -32602, 'session not found'); continue
    if method == 'session/new':
        result = {'sessionId':create(), 'configOptions':options()}
        begin(result['sessionId'], params.get('_meta', {}).get('rules', ''))
    if method == 'session/resume': result = {'configOptions':options()}
    if method == 'session/set_config_option': result = {'configOptions':options(**{params['configId']:params['value']})}
    if method == '_x.ai/models/list': result = {'result':{'availableModels':[{'modelId':'fixture-model', '_meta':{'totalContextTokens':200000}}]}}
    if method == '_x.ai/rewind/points': result = {'rewind_points':[{'prompt_index':index} for index in range(len(steps(session)) // 2)]}
    if method == '_x.ai/session/delete': delete(session)
    if method == '_x.ai/session/fork':
        kept = steps(params['sourceSessionId'])
        # The number is that of the last message to copy, with its reply.
        if 'targetPromptIndex' in params: kept = kept[:params['targetPromptIndex'] * 2 + 2]
        result = {'newSessionId':create(kept)}
    if method == 'session/list':
        names = [name for name in os.listdir(sessions) if known(name)] if os.path.exists(sessions) else []
        result = {'sessions':[{'sessionId':name, 'cwd':params['cwd'], 'title':'Earlier work', 'updatedAt':'2026-01-02T03:04:05Z'} for name in names if steps(name)]}
    if method == 'session/load':
        for number, (role, text) in enumerate(steps(session)):
            report = {'sessionUpdate':'user_message_chunk', '_meta':{'promptIndex':number // 2}} if role == 'user' else {'sessionUpdate':'agent_message_chunk'}
            out(jsonrpc='2.0', method='session/update', params={'sessionId':session, 'update':{**report, 'content':{'type':'text', 'text':text}}})
        result = {'configOptions':options()}
    if method == 'session/prompt':
        if exists('refuse'):
            fail(id, -32603, 'refused'); continue
        text = '\n\n'.join(part['text'] for part in params['prompt'] if part['type'] == 'text')
        told[session] = begin(session, '')
        reply = take(session, text)
        open(path(session), 'a').write(json.dumps(['user', text]) + '\n' + json.dumps(['reply', reply]) + '\n')
        out(jsonrpc='2.0', method='session/update', params={'sessionId':session, 'update':{'sessionUpdate':'agent_message_chunk', 'content':{'type':'text', 'text':reply}}})
        hold()
        result = {'stopReason':'end_turn', '_meta':{'totalTokens':1200}}
    out(jsonrpc='2.0', id=id, result=result)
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
	folders  map[string]string   // Where each works.
	told     map[string]string   // The system instructions of each.
	streams  map[chan string]bool
}

func newSwitchServer(t *testing.T, dir, instance string) *switchServer {
	return &switchServer{t: t, dir: dir, instance: instance, sessions: map[string][]string{}, told: map[string]string{}, folders: map[string]string{}, streams: map[chan string]bool{}}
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

func (s *switchServer) create(folder string) string {
	id := "ses_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[id], s.folders[id] = []string{}, folder
	return id
}

// move brings a session to another folder. While the file "no-move" exists the
// server does not know the request.
func (s *switchServer) move(w http.ResponseWriter, r *http.Request, session, folder string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(filepath.Join(s.dir, "no-move")); err == nil || s.sessions[session] == nil {
		http.NotFound(w, r)
		return
	}
	s.folders[session] = folder
	_, _ = io.WriteString(w, `{}`)
}

func (s *switchServer) folder(session string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.folders[session]
}

// take records a message and returns the answer to it, or false to refuse it.
func (s *switchServer) take(session, text string) (string, bool) {
	if _, err := os.Stat(filepath.Join(s.dir, "refuse")); err == nil {
		return "", false
	}
	if _, err := os.Stat(s.folder(session)); err != nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, _ := json.Marshal(switchPrompt{Session: session, Text: text, System: s.told[session]})
	file, err := os.OpenFile(filepath.Join(s.dir, "prompts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		s.t.Error(err)
		return "", false
	}
	defer func() { _ = file.Close() }()
	_, _ = file.Write(append(raw, '\n'))
	text, _, _ = strings.Cut(text, "\n\n<user_messages>")
	text, _, _ = strings.Cut(text, "\n\n"+contextOpen)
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
	if os.Remove(filepath.Join(s.dir, "forget")) == nil {
		clear(s.sessions) // The person deleted them.
	}
	messages, ok = s.sessions[session]
	return session, rest, slices.Clone(messages), ok
}

func (s *switchServer) keep(session string, rows ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[session] = append(s.sessions[session], rows...)
}

// tell replaces the system instructions of a session.
func (s *switchServer) tell(session, instructions string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.told[session] = instructions
}

func (s *switchServer) serveOpenCode1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method + " " + r.URL.Path {
	case "POST /session":
		_, _ = fmt.Fprintf(w, `{"id":%q}`, s.create(r.URL.Query().Get("directory")))
		return
	case "POST /experimental/control-plane/move-session":
		var input struct {
			SessionID   string
			Destination struct{ Directory string }
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		s.move(w, r, input.SessionID, input.Destination.Directory)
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
			MessageID, System string
			Parts             []struct{ Type, Text string }
		}
		_ = json.NewDecoder(r.Body).Decode(&prompt)
		var text []string
		for _, part := range prompt.Parts {
			if part.Type == "text" {
				text = append(text, part.Text)
			}
		}
		s.tell(session, prompt.System)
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
		_, _ = fmt.Fprintf(w, `{"id":%q,"directory":%q}`, session, s.folder(session))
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
		var input struct{ Location struct{ Directory string } }
		_ = json.NewDecoder(r.Body).Decode(&input)
		_, _ = fmt.Fprintf(w, `{"data":{"id":%q}}`, s.create(input.Location.Directory))
		return
	case "GET /api/event":
		s.stream(w, r, "data: {\"type\":\"server.connected\"}\n\n")
		return
	}
	if session, rest, _, ok := s.known(r.URL.Path, "/api/experimental/session/"); ok && strings.HasPrefix(rest, "instructions/") {
		var entry struct{ Value string } // Stays empty when it is deleted.
		_ = json.NewDecoder(r.Body).Decode(&entry)
		s.tell(session, entry.Value)
		_, _ = io.WriteString(w, `{}`)
		return
	}
	session, rest, messages, ok := s.known(r.URL.Path, "/api/session/")
	switch {
	case !ok && strings.HasPrefix(r.URL.Path, "/api/session/"):
		http.NotFound(w, r)
	case ok && rest == "" && r.Method == http.MethodGet:
		_, _ = fmt.Fprintf(w, `{"data":{"id":%q,"location":{"directory":%q}}}`, session, s.folder(session))
	case ok && rest == "move":
		var input struct{ Directory string }
		_ = json.NewDecoder(r.Body).Decode(&input)
		s.move(w, r, session, input.Directory)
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
	registry, err := newProviderRegistryState(f.storage, configs, "en", nil, nil)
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
	_, err := f.service.updateConfiguration(context.Background(), c.ChatThreadConfigurationInput{ThreadID: "chat", ProviderInstanceID: to.id(), ModelID: to.model})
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

// addFolder adds a new folder to the Project of the Chat, and returns its path.
func (f *switchFixture) addFolder(name string) string {
	f.t.Helper()
	worktree, err := f.storage.GetWorktree("ws")
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.root, name)
	if err := os.Mkdir(path, 0o700); err != nil {
		f.t.Fatal(err)
	}
	binding, err := f.storage.GetProjectHostBinding(*worktree.BindingID)
	if err != nil {
		f.t.Fatal(err)
	}
	binding.ID, binding.RootPath, binding.VCS = name, path, "none"
	if err := f.storage.addProjectFolders(c.Project{ID: worktree.ProjectID}, []newFolder{{binding: *binding}}); err != nil {
		f.t.Fatal(err)
	}
	return path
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

// rewind takes a message and all after it out of the Chat, which then has the
// answers left.
func (f *switchFixture) rewind(message string, left int) {
	f.t.Helper()
	if _, err := f.service.RewindChat(f.t.Context(), c.ChatRewindInput{ThreadID: "chat", MessageID: message, OperationID: uuid.NewString()}); err != nil {
		f.t.Fatal(err)
	}
	f.replies = f.replies[:left]
}

// lacks checks that a prompt has none of these parts of the Chat.
func (f *switchFixture) lacks(prompt switchPrompt, parts ...string) {
	f.t.Helper()
	for _, part := range parts {
		if strings.Contains(prompt.Text, part) {
			f.t.Fatalf("%q does not belong in:\n%s", part, prompt.Text)
		}
	}
}

// carries checks that a prompt holds these parts of the Chat once each, in this
// order, and ends with the message itself.
func (f *switchFixture) carries(prompt switchPrompt, message string, earlier ...string) {
	f.t.Helper()
	rest := prompt.Text
	for _, part := range append(earlier, message) {
		at := strings.Index(rest, part)
		if at < 0 || strings.Count(prompt.Text, part) != 1 {
			f.t.Fatalf("%q is missing, repeated or out of order in:\n%s", part, prompt.Text)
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
// is not offered as someone else's. Going back resumes that session, which
// receives only what was said meanwhile, however often the Chat changes.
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
		f.carries(echo, "echo", "User: charlie", to.name+":charlie", "User: delta", to.name+":delta")
		f.lacks(echo, "alpha", "bravo")
		if echo.Session != alpha.Session {
			t.Fatal("the Chat did not go back to its session")
		}
		if _, foxtrot := f.ask(from, "foxtrot"); foxtrot.Session != alpha.Session || foxtrot.Text != "foxtrot" {
			t.Fatalf("the session was not simply resumed: %+v", foxtrot)
		}
		f.choose(to)
		_, golf := f.ask(to, "golf")
		f.carries(golf, "golf", "User: echo", from.name+":echo", "User: foxtrot", from.name+":foxtrot")
		f.lacks(golf, "bravo", "charlie", "delta")
		if golf.Session != charlie.Session {
			t.Fatal("the Chat did not go back to its other session")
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
		if want := [][2]any{{from.id(), to.id()}, {to.id(), from.id()}, {from.id(), to.id()}}; !slices.Equal(notes, want) {
			t.Fatalf("the Chat notes the changes %v, want %v", notes, want)
		}
		for instance, sessions := range map[string][]string{from.id(): {alpha.Session}, to.id(): {charlie.Session}} {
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

			// The same holds for a session the Chat comes back to.
			f.choose(from)
			f.ask(from, "delta")
			f.choose(to)
			accept = f.mark(to, "refuse")
			f.send("echo")
			settledReplies(t, f.service, f.storage, f.replies...)
			accept()
			_, foxtrot := f.ask(to, "foxtrot")
			f.carries(foxtrot, "foxtrot", "User: delta", from.name+":delta")
			f.lacks(foxtrot, "alpha", "charlie")
			if foxtrot.Session != charlie.Session {
				t.Fatal("the Chat did not go back to its session")
			}
		})
	}
}

// A session that its Provider no longer has can't be resumed. The Chat goes on
// in a new one, which then receives everything.
func TestReturnToALostSessionBeginsANewOne(t *testing.T) {
	t.Parallel()
	for _, from := range switchStandIns {
		to := otherStandIn(from)
		t.Run(from.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, from, to)
			_, alpha := f.ask(from, "alpha")
			f.choose(to)
			f.ask(to, "bravo")
			dir := filepath.Join(f.root, from.name)
			for _, sessions := range []string{"sessions/2026/01/01/*.jsonl", ".claude/projects/worktree/*.jsonl", "*.jsonl", ".gemini/antigravity-cli/conversations/*.db", "sessions/worktree/*/summary.json"} {
				files, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(sessions)))
				for _, file := range files {
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
				}
			}
			if from.serve != nil {
				f.mark(from, "forget")
			}
			f.choose(from)
			_, charlie := f.ask(from, "charlie")
			f.carries(charlie, "charlie", "User: alpha", from.name+":alpha", "User: bravo", to.name+":bravo")
			if charlie.Session == alpha.Session {
				t.Fatal("the lost session took a message")
			}
			if _, delta := f.ask(from, "delta"); delta.Session != charlie.Session || delta.Text != "delta" {
				t.Fatalf("the new session was not simply resumed: %+v", delta)
			}
		})
	}
}

// move takes the folder of the Chat's Project elsewhere and relinks the Project.
func (f *switchFixture) move() {
	f.t.Helper()
	worktree, err := f.storage.GetWorktree("ws")
	if err != nil {
		f.t.Fatal(err)
	}
	next := worktree.Path + "-moved"
	if runtime.GOOS == "windows" {
		// Windows keeps the folder that a program works in. It is free once the last ended.
		f.service.resources.ReleaseChats([]string{"ws"})
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if err := os.Rename(worktree.Path, next); err == nil {
			break
		} else if runtime.GOOS != "windows" || time.Now().After(deadline) {
			f.t.Fatal(err)
		}
	}
	f.service.resources.ReleaseChats([]string{"ws"})
	if err := f.storage.RelinkLocalProject(*worktree.BindingID, next, map[string]string{"ws": next}, ""); err != nil {
		f.t.Fatal(err)
	}
}

// A Chat goes on after its Project's folder moved: with the session it had where
// the Provider can take that along, else with a new one that gets everything.
// The session of a Provider the Chat left moves just the same.
func TestChatContinuesAfterItsFolderMoved(t *testing.T) {
	t.Parallel()
	for _, standIn := range switchStandIns {
		// Grok does not find a session from another folder.
		goesOn := standIn.kind != "grok"
		t.Run(standIn.name, func(t *testing.T) {
			t.Parallel()
			other := otherStandIn(standIn)
			f := newSwitchFixture(t, standIn, other)
			f.ask(standIn, "alpha")
			_, bravo := f.ask(standIn, "bravo")
			f.move()
			_, charlie := f.ask(standIn, "charlie")
			if goesOn {
				if charlie.Text != "charlie" || charlie.Session != bravo.Session && standIn.kind != "pi" {
					t.Fatalf("the session did not go on: %+v after %+v", charlie, bravo)
				}
			} else {
				f.carries(charlie, "charlie", "User: alpha", standIn.name+":alpha", "User: bravo", standIn.name+":bravo")
			}
			native, err := f.storage.readChatNativeSession("chat")
			if err != nil || native.Moved || goesOn && native.NativeSessionID != "" && native.NativeSessionID != charlie.Session {
				t.Fatalf("the Chat does not have its session: %+v %v", native, err)
			}
			for _, message := range settledReplies(t, f.service, f.storage, f.replies...).Messages {
				var at chatEditBoundary
				if goesOn && json.Unmarshal(message.EditBoundary, &at) == nil && at.Kind != "empty" && at.SessionID != charlie.Session {
					t.Fatalf("the message %q can't be edited any more: %+v", message.Content, at)
				}
			}

			f.choose(other)
			f.ask(other, "delta")
			f.move()
			f.choose(standIn)
			_, echo := f.ask(standIn, "echo")
			f.carries(echo, "echo", "User: delta", other.name+":delta")
			if goesOn {
				f.lacks(echo, "alpha", "charlie")
			}
		})
	}
}

// OpenCode may not know how to move a session. The Chat then begins another.
func TestChatContinuesWithoutASessionThatCanNotMove(t *testing.T) {
	t.Parallel()
	for _, standIn := range switchStandIns {
		if standIn.kind != "opencode" {
			continue
		}
		t.Run(standIn.name, func(t *testing.T) {
			t.Parallel()
			f := newSwitchFixture(t, standIn)
			f.ask(standIn, "alpha")
			f.mark(standIn, "no-move")
			f.move()
			_, bravo := f.ask(standIn, "bravo")
			f.carries(bravo, "bravo", "User: alpha", standIn.name+":alpha")
		})
	}
}

// A session is only resumed if all it knows is still in the Chat. Messages that
// were taken back must not return with it.
func TestReturnAfterARewind(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		_, alpha := f.ask(from, "alpha")
		f.choose(to)
		bravo, _ := f.ask(to, "bravo")

		// The first session has seen nothing of what is taken back here.
		f.rewind(bravo, 1)
		f.choose(from)
		if _, charlie := f.ask(from, "charlie"); charlie.Session != alpha.Session || charlie.Text != "charlie" {
			t.Fatalf("the first session was not simply resumed: %+v", charlie)
		}

		// It has seen what is taken back here, both times it was used.
		f.choose(to)
		delta, _ := f.ask(to, "delta")
		f.choose(from)
		echo, _ := f.ask(from, "echo")
		f.rewind(echo, 3)
		_, foxtrot := f.ask(from, "foxtrot")
		f.carries(foxtrot, "foxtrot", "User: alpha", "User: charlie", "User: delta", to.name+":delta")
		f.lacks(foxtrot, "bravo", "echo")
		if foxtrot.Session == alpha.Session {
			t.Fatal("a session that knows a message taken back was resumed")
		}
		f.rewind(delta, 2)
		f.choose(from)
		_, golf := f.ask(from, "golf")
		f.carries(golf, "golf", "User: alpha", "User: charlie", from.name+":charlie")
		f.lacks(golf, "bravo", "delta", "echo", "foxtrot")
		if golf.Session == alpha.Session || golf.Session == foxtrot.Session {
			t.Fatal("a session that knows a message taken back was resumed")
		}
	})
}

// Codex takes a handoff as messages of their own. One that does not know how
// still receives it, and one that may have taken it is not told twice.
func TestCodexTakesAHandoffAsHistory(t *testing.T) {
	t.Parallel()
	to := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == "codex" })]
	from := otherStandIn(to)
	const labelled = "Assistant: "
	t.Run("history", func(t *testing.T) {
		t.Parallel()
		f := newSwitchFixture(t, from, to)
		f.ask(from, "alpha")
		f.choose(to)
		handed := f.mark(to, "refuse")
		f.send("bravo")
		settledReplies(t, f.service, f.storage, f.replies...)
		files, _ := filepath.Glob(filepath.Join(f.root, to.name, "added-*"))
		if len(files) != 1 {
			t.Fatalf("Codex took %d handoffs into its history", len(files))
		}
		raw, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		// The opening, the two messages and the closing.
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 4 || lines[1] != `"User: alpha"` || lines[2] != strconv.Quote(labelled+from.name+":alpha") {
			t.Fatalf("Codex took %q", lines)
		}
		handed()
		_, charlie := f.ask(to, "charlie")
		f.carries(charlie, "charlie", "User: alpha", labelled+from.name+":alpha")
	})
	t.Run("unknown method", func(t *testing.T) {
		t.Parallel()
		f := newSwitchFixture(t, from, to)
		f.ask(from, "alpha")
		f.choose(to)
		f.mark(to, "no-history")
		accept := f.mark(to, "refuse")
		f.send("bravo")
		settledReplies(t, f.service, f.storage, f.replies...)
		accept()
		_, charlie := f.ask(to, "charlie")
		f.carries(charlie, "charlie", "User: alpha", labelled+from.name+":alpha")
	})
	t.Run("lost answer", func(t *testing.T) {
		t.Parallel()
		f := newSwitchFixture(t, from, to)
		f.ask(from, "alpha")
		f.choose(to)
		answer := f.mark(to, "lose-answer")
		f.send("bravo")
		if failed := settledReplies(t, f.service, f.storage, f.replies...); failed.Thread.Status != "failed" {
			t.Fatalf("a lost answer left the Chat %s", failed.Thread.Status)
		}
		answer()
		_, charlie := f.ask(to, "charlie")
		f.carries(charlie, "charlie", "User: alpha", labelled+from.name+":alpha")
	})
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
		f.rewind(charlie, 2)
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

// Every Provider knows which models the user wants for which work and which folders the
// Project has, also after either changed, or it would keep work the user wants another
// model to do and miss folders. It learns that through its system instructions. Only a
// session that keeps the ones it began with is told beside a message, once, and again when
// a compaction may have taken that away.
func TestEveryProviderKnowsTheModelsAndFolders(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		list := func(models ...c.AgentModel) {
			t.Helper()
			settings, err := f.storage.GetProviderApplicationSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.AgentModels = models
			if _, err := f.storage.SaveProviderApplicationSettings(*settings); err != nil {
				t.Fatal(err)
			}
		}
		// The last context that each session read counts.
		latest := map[string]string{}
		// knows sends a message and checks that its session goes by a context with all of
		// parts, or by none, and was told so beside the message only if it had to be.
		knows := func(of switchStandIn, content string, changed bool, parts ...string) {
			t.Helper()
			_, prompt := f.ask(of, content)
			told, keeps := strings.Contains(prompt.Text, contextOpen), slices.Contains(keepsInstructions, of.kind)
			if !strings.Contains(prompt.Text, content) || told != (changed && keeps) {
				t.Fatalf("%s should have read %q with a context beside it: %v\n%s", of.name, content, changed && keeps, prompt.Text)
			}
			// Anything in the message itself shows as the user's words in the Provider's own apps.
			if beside := map[string]string{"codex": "Developer: ", "claude": "System: "}[of.kind]; told && !strings.Contains(prompt.Text, beside+contextOpen) {
				t.Fatalf("%s should have read the context outside the message:\n%s", of.name, prompt.Text)
			}
			if read := prompt.Text; told || !keeps || latest[prompt.Session] == "" {
				if !told {
					read = prompt.System
				}
				latest[prompt.Session] = read[max(0, strings.LastIndex(read, contextOpen)):]
			}
			context := latest[prompt.Session]
			for _, part := range parts {
				if !strings.Contains(context, part) {
					t.Fatalf("%s should know of %q:\n%s", of.name, part, context)
				}
			}
			if strings.Contains(context, "<suited") != (len(parts) > 0) || strings.Contains(context, "<folder ") != (len(parts) > 1) {
				t.Fatalf("%s should know of %q alone:\n%s", of.name, parts, context)
			}
		}
		model := c.ModelSelection{InstanceID: to.id(), Model: to.model}
		knows(from, "alpha", false)
		list(c.AgentModel{Model: model, UseFor: "drawing <pictures>"})
		knows(from, "bravo", true, "drawing &lt;pictures&gt;")
		knows(from, "charlie", false, "drawing &lt;pictures&gt;")
		docs := f.addFolder("docs")
		knows(from, "delta", true, "drawing", docs)
		seedCompaction(t, f.storage, "done")
		knows(from, "echo", true, "drawing", docs)
		knows(from, "foxtrot", false, "drawing", docs)
		f.choose(to)
		knows(to, "golf", false, "drawing", docs)
		designs := f.addFolder("designs")
		list(c.AgentModel{Model: model, UseFor: "reviewing code"})
		knows(to, "hotel", true, "reviewing code", docs, designs)
		f.choose(from)
		knows(from, "india", true, "reviewing code", docs, designs)
		sqliteExec(t, f.storage, "DELETE FROM project_host_bindings WHERE id IN ('docs','designs')")
		list()
		knows(from, "juliett", true)
		knows(from, "kilo", false)
	})
}

// Claude Code itself tells its model about added folders, so a Chat in the user's own
// checkout must not repeat them beside the message.
func TestClaudeLearnsTheFoldersOfTheMainCheckoutByItself(t *testing.T) {
	t.Parallel()
	claude := switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == "claude" })]
	f := newSwitchFixture(t, claude)
	sqliteExec(t, f.storage, "UPDATE worktrees SET is_main_worktree=1 WHERE id='ws'")
	docs := f.addFolder("docs")
	_, prompt := f.ask(claude, "alpha")
	started, err := os.ReadFile(filepath.Join(f.root, claude.name, "folder"))
	if err != nil {
		t.Fatal(err)
	}
	if string(started) != docs || strings.Contains(prompt.System+prompt.Text, "<project_folders>") {
		t.Fatalf("Claude started with the folder %q and read:\n%s", started, prompt.Text)
	}
}

// An agent can give work to any other agent. The child runs with a permission
// its own Provider has and that lets it do no more than the parent may, or the
// user agrees first, once. Its answer continues the parent's Turn, and only the
// parent can read the rest of what it did.
func TestAgentGivesWorkToAnotherAgent(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		release, releaseChild := f.mark(from, "hold"), f.mark(to, "hold")
		f.send("alpha")
		waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
		tools := map[string]agentTool{"read_thread": threadReaderTool()}
		for _, tool := range agentTools() {
			tools[tool.Name] = tool
		}
		type answer struct {
			text string
			err  error
		}
		create := func(prompt string) chan answer {
			done := make(chan answer, 1)
			go func() {
				text, err := f.service.callAgentTool(t.Context(), "chat", tools["create_agent"], json.RawMessage(mcpJSON(map[string]string{"title": prompt, "prompt": prompt, "agent": to.id()})))
				done <- answer{text, err}
			}()
			return done
		}
		view, err := f.service.registry.Capture()
		if err != nil {
			t.Fatal(err)
		}
		parent, err := f.storage.ReadChatSnapshot("chat", 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		permission := childPermission(parent.Thread, view.find(from.id()).Snapshot, view.find(to.id()).Snapshot)
		first := create("bravo")
		if !permission.fits {
			asked := awaitChat(t, f.storage, "the question about "+to.name, func(s *c.ChatThreadSnapshot) bool { return len(s.PendingInteractions) == 1 })
			if len(asked.Agents) != 0 {
				t.Fatal("the child worked before the user agreed")
			}
			params := json.RawMessage(mcpJSON(map[string]string{"threadId": "chat", "requestId": asked.PendingInteractions[0].RequestID, "decision": "accept"}))
			if _, err := f.service.respondInteraction(t.Context(), c.Request{Method: "chat.approval.respond", Params: params}); err != nil {
				t.Fatal(err)
			}
		}
		if got := <-first; got.err != nil {
			t.Fatal(got.text, got.err)
		}
		// The same agent again needs no second question.
		second := <-create("charlie")
		if second.err != nil {
			t.Fatal(second.text, second.err)
		}
		child := createdAgentOf(t, f.storage, "chat", second.text)
		short := shortAgentID(child.ID)
		if short == child.ID || strings.Contains(second.text, child.ID) {
			t.Fatalf("the agent has to copy a whole ID: %s", second.text)
		}
		snapshot, err := f.storage.ReadChatSnapshot(child.ID, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		if thread := snapshot.Thread; *thread.ProviderInstanceID != to.id() || !slices.Contains(*view.find(to.id()).Snapshot.RuntimeModes, thread.RuntimeMode) {
			t.Fatalf("the child runs %s with the permission %q", *thread.ProviderInstanceID, thread.RuntimeMode)
		}
		release()
		waiting := awaitChat(t, f.storage, "the wait for the children", func(s *c.ChatThreadSnapshot) bool {
			agent, open := s.Thread.AgentTurnState()
			return open && agent.Phase == c.ChatAgentTurnWaiting
		})
		// The stand-in would also take a message for the Provider Turn that just
		// ended, which a real Provider refuses.
		waitUntil(t, "the end of the Provider Turn", func() bool {
			f.service.mu.Lock()
			defer f.service.mu.Unlock()
			return f.service.live["chat"] == nil
		})
		// The parent answers the user meanwhile, in the same Turn.
		if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: "delta", MessageID: "delta", Content: "delta", CreatedAt: chatNow(), Mode: c.ChatSendDirect}); err != nil {
			t.Fatal(err)
		}
		answered := awaitChat(t, f.storage, "the answer during the wait", func(s *c.ChatThreadSnapshot) bool {
			agent, open := s.Thread.AgentTurnState()
			return open && agent.Phase == c.ChatAgentTurnWaiting && len(f.prompts(from)) == 2
		})
		if answered.Thread.LatestTurn.TurnID != waiting.Thread.LatestTurn.TurnID || !slices.ContainsFunc(answered.Messages, func(m c.ChatMessage) bool {
			return m.Content == "delta" && m.Status == "done" && m.LogicalTurnID == waiting.Thread.LatestTurn.TurnID
		}) {
			t.Fatal("the message left the Turn that waits for the children")
		}
		releaseChild()
		waitUntil(t, to.name+" has both tasks", func() bool { return len(f.prompts(to)) == 2 })
		for _, prompt := range f.prompts(to) {
			task, words, _ := strings.Cut(prompt.Text, "\n\n<user_messages>\n")
			if task != "bravo" && task != "charlie" || !strings.Contains(words, "<message>\nalpha\n</message>") || strings.Contains(words, "delta") {
				t.Fatalf("the child should have its task and what the user had written by then: %q", prompt.Text)
			}
			if !strings.Contains(prompt.System, `<main_chat threadId="chat">`) {
				t.Fatalf("the child doesn't know who gave it the task: %q", prompt.System)
			}
		}
		waitUntil(t, from.name+" has the results", func() bool {
			var read string
			for _, prompt := range f.prompts(from)[1:] {
				read += prompt.Text
			}
			return strings.Contains(read, to.name+":bravo") && strings.Contains(read, to.name+":charlie") && strings.Contains(read, short) && !strings.Contains(read, child.ID)
		})
		if page, err := f.service.callAgentTool(t.Context(), "chat", tools["read_thread"], json.RawMessage(mcpJSON(map[string]string{"threadId": short}))); err != nil || !strings.Contains(page, to.name+":charlie") || strings.Contains(page, child.ID) {
			t.Fatalf("the parent can't read its child: %s %v", page, err)
		}
		// An ID copied wrong still finds the child, or tells the right one.
		if text, err := f.service.callAgentTool(t.Context(), "chat", tools["send_agent_input"], json.RawMessage(mcpJSON(map[string]string{"agent_id": "0badc0de", "prompt": "lost"}))); err == nil || !strings.Contains(text, short) || !strings.Contains(text, child.Title) {
			t.Fatalf("the parent doesn't learn the right ID: %s %v", text, err)
		}
		if _, err := f.service.callAgentTool(t.Context(), "chat", tools["read_thread"], json.RawMessage(mcpJSON(map[string]string{"threadId": "0badc0de"}))); err == nil || !strings.Contains(err.Error(), short) {
			t.Fatalf("the parent doesn't learn which chats it can read: %v", err)
		}
		if page, err := f.service.callAgentTool(t.Context(), "chat", tools["read_thread"], json.RawMessage(mcpJSON(map[string]string{"threadId": child.ID[:len(child.ID)-1]}))); err != nil {
			t.Fatalf("a slip at the end of an ID loses the child: %s %v", page, err)
		}
		seedSQLiteThread(t, f.storage, "ws", "other", map[string]any{"messageCount": 1})
		if page, err := f.service.callAgentTool(t.Context(), "other", tools["read_thread"], json.RawMessage(mcpJSON(map[string]string{"threadId": child.ID}))); err == nil {
			t.Fatalf("another Chat read the child: %s", page)
		}
		ended := awaitChat(t, f.storage, "the end of the Turn", func(s *c.ChatThreadSnapshot) bool { return s.Thread.Status != "running" })
		for _, a := range ended.Agents {
			if a.Run == nil || a.Run.StartedAt == nil || a.Run.CompletedAt == nil || !strings.HasPrefix(a.Run.Report, to.name+":") {
				t.Fatalf("the parent doesn't show what the child came to: %+v", a.Run)
			}
		}
		// Each record keeps its own task's result for when the child goes on.
		for _, record := range ended.Activities {
			if record.EventType != "chat.agent.execution" {
				continue
			}
			agent, _ := record.Payload["agent"].(map[string]any)
			run, _ := agent["run"].(map[string]any)
			if report, _ := run["report"].(string); agent["status"] != "completed" || !strings.HasPrefix(report, to.name+":") {
				t.Fatalf("the record doesn't keep what its task came to: %+v", record.Payload)
			}
		}
	})
}

// Picking an agent with @ tells the Chat's agent about it, and is the user's yes
// to an agent whose permission differs. Both are gone with the message.
func TestPickedAgentNeedsNoQuestion(t *testing.T) {
	t.Parallel()
	standIn := func(kind string) switchStandIn {
		return switchStandIns[slices.IndexFunc(switchStandIns, func(s switchStandIn) bool { return s.kind == kind })]
	}
	// What Claude Code does without a mode chosen is stricter than all of Codex's.
	from, to := standIn("claude"), standIn("codex")
	f := newSwitchFixture(t, from, to)
	release := f.mark(from, "hold")
	document, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{c.NewAgentReference("ref", to.id(), to.model, "high", "Reviewer")}})
	alpha := uuid.NewString()
	if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: uuid.NewString(), MessageID: alpha, Content: "alpha @Reviewer", Document: document, CreatedAt: chatNow()}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
	if text := f.prompts(from)[0].Text; !strings.Contains(text, fmt.Sprintf("agent: %q, model: %q, effort: %q", to.id(), to.model, "high")) || !strings.Contains(text, "create_agent") {
		t.Fatalf("the agent is not told whom the user picked:\n%s", text)
	}
	tools := agentTools()
	create := tools[slices.IndexFunc(tools, func(tool agentTool) bool { return tool.Name == "create_agent" })]
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if text, err := f.service.callAgentTool(ctx, "chat", create, json.RawMessage(mcpJSON(map[string]string{"title": "review", "prompt": "review", "agent": to.id()}))); err != nil {
		t.Fatal(text, err)
	}
	release()
	awaitChat(t, f.storage, "the end of the Turn", func(s *c.ChatThreadSnapshot) bool {
		return s.Thread.Status != "running" && !f.service.working("chat")
	})
	f.rewind(alpha, 0)
	if asks, err := f.storage.chatAsksForAgent(t.Context(), "chat", to.id()); err != nil || asks {
		t.Fatalf("the permission outlived its message: %v %v", asks, err)
	}
}

// A role works with its own model and as the user wrote for it, for every task and
// after a compaction. Only the role reads that, and a child keeps what it began
// with. A role that is gone or can't work is refused, never replaced.
func TestRoleWorksAsTheUserSetItUp(t *testing.T) {
	t.Parallel()
	eachSwitch(t, func(t *testing.T, from, to switchStandIn) {
		f := newSwitchFixture(t, from, to)
		set := func(roles ...c.AgentModel) {
			t.Helper()
			settings, err := f.storage.GetProviderApplicationSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.AgentModels = roles
			if _, err := f.storage.SaveProviderApplicationSettings(*settings); err != nil {
				t.Fatal(err)
			}
		}
		role := c.AgentModel{Name: "Reviewer", Avatar: "stone", UseFor: "reviewing code", Instructions: "Only report problems", Model: c.ModelSelection{InstanceID: to.id(), Model: to.model}}
		// A role takes work also when it has the model of the Chat itself.
		own := c.AgentModel{Name: "Twin", Instructions: "Work as the twin", Model: c.ModelSelection{InstanceID: from.id(), Model: from.model}}
		away := c.AgentModel{Name: "Away", Model: c.ModelSelection{InstanceID: to.id(), Model: "gone"}}
		set(role, own, away)
		tools := map[string]agentTool{}
		for _, tool := range agentTools() {
			tools[tool.Name] = tool
		}
		call := func(tool string, arguments map[string]string) (string, error) {
			return f.service.callAgentTool(t.Context(), "chat", tools[tool], json.RawMessage(mcpJSON(arguments)))
		}
		asks := func(id, content string) error {
			document, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{c.NewProfileReference("ref", role)}})
			_, err := f.service.StartTurn(c.ChatSendInput{ThreadID: "chat", CommandID: id, MessageID: id, Content: content, Document: document, CreatedAt: chatNow()})
			return err
		}
		release := f.mark(from, "hold")
		if err := asks("alpha", "alpha @Reviewer"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
		text := f.prompts(from)[0].System + f.prompts(from)[0].Text
		if !strings.Contains(text, `profile: "Reviewer"`) || !strings.Contains(text, "reviewing code") || strings.Contains(text, role.Instructions) {
			t.Fatalf("the agent should know the role without its instructions:\n%s", text)
		}
		for _, refused := range []map[string]string{{"profile": "Nobody"}, {"profile": "Away"}, {"profile": "Reviewer", "agent": from.id()}} {
			refused["title"], refused["prompt"] = "refused", "refused"
			if text, err := call("create_agent", refused); err == nil {
				t.Fatalf("%v got work: %s", refused, text)
			}
		}
		text, err := call("create_agent", map[string]string{"title": "bravo", "prompt": "bravo", "profile": "reviewer"})
		if err != nil {
			t.Fatal(text, err)
		}
		child := createdAgentOf(t, f.storage, "chat", text)
		if list, err := call("list_agents", nil); err != nil || !strings.Contains(text, `"profile":"Reviewer"`) || !strings.Contains(list, `"profile":"Reviewer"`) || strings.Contains(text+list, role.Instructions) {
			t.Fatalf("the parent should see the role without its instructions: %s %s %v", text, list, err)
		}
		waitUntil(t, "the role has its task", func() bool { return len(f.prompts(to)) == 1 })
		if got := f.prompts(to)[0]; !strings.Contains(got.Text, "bravo") || !strings.Contains(got.System, role.Instructions) || strings.Contains(got.Text, role.Instructions) {
			t.Fatalf("the role should know how to work from its system instructions: %+v", got)
		}
		if text, err := call("create_agent", map[string]string{"title": "twin", "prompt": "twin", "profile": "Twin"}); err != nil {
			t.Fatal(text, err)
		}
		// A message that asks for the role again tells of the child that has worked as it, by
		// the ID the agent knows.
		document, _ := json.Marshal(map[string]any{"contexts": []c.ChatFileContext{c.NewProfileReference("ref", role)}})
		again, err := f.service.providerPrompt(c.ChatSendInput{ThreadID: "chat", Content: "shorter @Reviewer", Document: document}, c.ProviderInstanceConfig{}, nil)
		if err != nil || !strings.Contains(again, fmt.Sprintf(`agent_id: %q, title: "bravo"`, shortAgentID(child.ID))) || strings.Contains(again, `title: "twin"`) {
			t.Fatalf("the agent isn't told who of the role already works: %v\n%s", err, again)
		}
		// The role goes. Its child keeps how it works, and no message can ask for it.
		set(own)
		settled := func() {
			awaitChat(t, f.storage, "the end of the task", func(s *c.ChatThreadSnapshot) bool {
				return slices.ContainsFunc(s.Agents, func(a c.ChatAgent) bool { return a.ID == child.ID && a.Status == "completed" }) && !f.service.working(child.ID)
			})
		}
		more := func(task string) switchPrompt {
			t.Helper()
			settled()
			if text, err := call("send_agent_input", map[string]string{"agent_id": child.ID, "prompt": task}); err != nil {
				t.Fatal(text, err)
			}
			var got switchPrompt
			waitUntil(t, "the role has "+task, func() bool {
				for _, prompt := range f.prompts(to) {
					if strings.Contains(prompt.Text, task) {
						got = prompt
					}
				}
				return got.Text != ""
			})
			return got
		}
		if got := more("charlie"); !strings.Contains(got.System, role.Instructions) || strings.Contains(got.Text, role.Instructions) {
			t.Fatalf("the role forgot how to work: %+v", got)
		}
		// As a Chat of its own it is still the role, and can give work to others.
		settled()
		if text, err := call("manage_agent", map[string]string{"agent_id": shortAgentID(child.ID), "action": "detach"}); err != nil {
			t.Fatal(text, err)
		}
		id := uuid.NewString()
		if _, err := f.service.StartTurn(c.ChatSendInput{ThreadID: child.ID, CommandID: id, MessageID: id, Content: "delta", CreatedAt: chatNow()}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, "the detached role has its message", func() bool { return len(f.prompts(to)) == 3 })
		if got := f.prompts(to)[2]; !strings.Contains(got.System, role.Instructions) || !strings.Contains(got.System+got.Text, own.Name) {
			t.Fatalf("the detached role should know how to work and whom to ask: %+v", got)
		}
		release()
		waitUntil(t, "the Chat's own model has the role's task", func() bool {
			return slices.ContainsFunc(f.prompts(from), func(p switchPrompt) bool { return strings.Contains(p.System, own.Instructions) })
		})
		awaitChat(t, f.storage, "the end of the Turn", func(s *c.ChatThreadSnapshot) bool { return s.Thread.Status != "running" && !f.service.working("chat") })
		if err := asks("echo", "echo @Reviewer"); err == nil || !strings.Contains(err.Error(), "AGENT_PROFILE_NOT_FOUND") {
			t.Fatalf("a message asked for a role that is gone: %v", err)
		}
	})
}

// createdAgent is a child with the Worktree its parent was told of, if it has its own.
type createdAgent struct {
	c.ChatAgent
	Workspace *createdAgentWorkspace
}

// createdAgentOf finds the child that an answer of create_agent names by its short ID.
func createdAgentOf(t *testing.T, storage *SQLiteStorage, parent, text string) createdAgent {
	t.Helper()
	var answer struct {
		AgentID   string
		Workspace *createdAgentWorkspace
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		t.Fatal(err)
	}
	snapshot, err := storage.ReadChatSnapshot(parent, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(snapshot.Agents, func(a c.ChatAgent) bool { return shortAgentID(a.ID) == answer.AgentID })
	if index < 0 {
		t.Fatalf("no child has the ID that the parent was told: %s", text)
	}
	return createdAgent{snapshot.Agents[index], answer.Workspace}
}

// A child with a Worktree of its own leaves its parent's alone. The parent learns
// what is there, and Hearth removes the Worktree only once the parent has it all.
func TestAgentWorksInItsOwnWorktree(t *testing.T) {
	t.Parallel()
	from, to := switchStandIns[0], otherStandIn(switchStandIns[0])
	f := newSwitchFixture(t, from, to)
	checkout := filepath.Join(f.root, "worktree")
	git := func(path string, args ...string) {
		t.Helper()
		mustProjectGit(t, append([]string{"-C", path, "-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false"}, args...)...)
	}
	write := func(path, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git(checkout, "init")
	git(checkout, "commit", "--allow-empty", "-m", "start")
	sqliteExec(t, f.storage, "UPDATE projects SET root_path=?", checkout)
	sqliteExec(t, f.storage, "PRAGMA foreign_keys=OFF")
	sqliteExec(t, f.storage, "UPDATE project_host_bindings SET id='local:project',root_path=?1,snapshot_json=json_set(snapshot_json,'$.id','local:project','$.rootPath',?1)", checkout)
	sqliteExec(t, f.storage, "UPDATE worktrees SET is_main_worktree=1,binding_id='local:project'")
	sqliteExec(t, f.storage, "PRAGMA foreign_keys=ON")
	f.service.AttachAgentWorktrees(NewProjectAdder(f.storage, f.root, filepath.Join(f.root, "work"), nil), &KeyedOperationQueue{}, nil)
	// The user agrees to the other agent by having it on the list of models.
	settings, err := f.storage.GetProviderApplicationSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.AgentModels = []c.AgentModel{{Model: c.ModelSelection{InstanceID: to.id(), Model: to.model}, UseFor: "tests"}}
	if _, err := f.storage.SaveProviderApplicationSettings(*settings); err != nil {
		t.Fatal(err)
	}
	tools := map[string]agentTool{}
	for _, tool := range agentTools() {
		tools[tool.Name] = tool
	}
	call := func(tool string, arguments map[string]string) string {
		t.Helper()
		text, err := f.service.callAgentTool(t.Context(), "chat", tools[tool], json.RawMessage(mcpJSON(arguments)))
		if err != nil {
			t.Fatal(text, err)
		}
		return text
	}
	create := func(title string) createdAgent {
		t.Helper()
		agent := createdAgentOf(t, f.storage, "chat", call("create_agent", map[string]string{"title": title, "prompt": title, "agent": to.id(), "workspace": "worktree"}))
		if agent.Workspace == nil || agent.WorktreeID == "ws" {
			t.Fatalf("the child shares its parent's Worktree: %+v", agent)
		}
		return agent
	}
	exists := func(agent createdAgent) bool {
		_, err := os.Stat(agent.Workspace.Path)
		return err == nil && worktreeRefExists(t.Context(), checkout, "refs/heads/"+agent.Workspace.Branch)
	}
	settled := func(agent createdAgent) {
		t.Helper()
		awaitChat(t, f.storage, "the end of "+agent.Title, func(*c.ChatThreadSnapshot) bool {
			child, err := f.storage.ReadChatSnapshot(agent.ID, 1, nil)
			return err == nil && child.Thread.Status == "idle" && !f.service.working(agent.ID)
		})
	}

	release, releaseChild := f.mark(from, "hold"), f.mark(to, "hold")
	f.send("alpha")
	waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
	write(checkout, "draft")
	worker := create("bravo")
	if _, err := os.Stat(filepath.Join(worker.Workspace.Path, "draft")); worker.Workspace.LeftOut != 1 || !os.IsNotExist(err) {
		t.Fatalf("the parent isn't told what the child lacks: %+v %v", worker.Workspace, err)
	}
	waitUntil(t, to.name+" has the task", func() bool { return len(f.prompts(to)) == 1 })
	write(worker.Workspace.Path, "committed")
	git(worker.Workspace.Path, "add", "committed")
	git(worker.Workspace.Path, "commit", "-m", "work")
	write(worker.Workspace.Path, "uncommitted")
	release()
	releaseChild()
	ended := awaitChat(t, f.storage, "the end of the Turn", func(s *c.ChatThreadSnapshot) bool {
		return s.Thread.Status != "running" && !f.service.working("chat")
	})
	if prompts := f.prompts(from); len(prompts) != 2 || !strings.Contains(prompts[1].Text, fmt.Sprintf(`"branch":%q`, worker.Workspace.Branch)) ||
		!strings.Contains(prompts[1].Text, `"commits":1`) || !strings.Contains(prompts[1].Text, `"uncommittedFiles":1`) {
		t.Fatalf("the parent doesn't learn what the child left: %+v", prompts)
	}
	if run := ended.Agents[0].Run; run == nil || run.Workspace == nil || run.Workspace.Commits != 1 {
		t.Fatalf("the row doesn't show what the child left: %+v", run)
	}
	for worktree, id := range map[string]string{"ws": "chat", worker.WorktreeID: worker.ID} {
		if threads, err := f.storage.ListChatThreads(worktree); err != nil || len(threads) != 1 || threads[0].ID != id || threads[0].WorktreeID != worktree {
			t.Fatalf("%s runs in the wrong Worktree: %+v %v", id, threads, err)
		}
	}

	// Archived with work the parent lacks, and with none.
	idle := create("charlie")
	settled(idle)
	for _, agent := range []createdAgent{worker, idle} {
		call("manage_agent", map[string]string{"agent_id": agent.ID, "action": "archive"})
	}
	if !exists(worker) {
		t.Fatal("unmerged work was removed")
	}
	if exists(idle) {
		t.Fatal("a Worktree without work stays")
	}

	// A child that outlives its parent keeps its Worktree, as a Chat of its own.
	heir := create("delta")
	settled(heir)
	if _, err := f.service.Manage(t.Context(), c.ChatManageInput{ThreadID: "chat", Action: "remove"}); err != nil {
		t.Fatal(err)
	}
	if got := sqliteCount(t, f.storage, `SELECT COUNT(*) FROM chats JOIN chat_threads t ON t.chat_id=chats.id
		WHERE chats.id='`+heir.ID+`' AND chats.worktree_id='`+heir.WorktreeID+`' AND t.worktree_id IS NULL`); got != 1 || !exists(heir) {
		t.Fatal("the child lost its Worktree with its parent")
	}
}

// A Chat in a Worktree reads the other repositories of its Project where the user has them.
// One gets a checkout at the same path once something is to change there, whether the agent
// asks for it, edits a file through the link or the user wants it, and the user's own stays
// as it was. A child starts where its parent is.
func TestChatChangesTheRepositoriesOfItsWorktree(t *testing.T) {
	t.Parallel()
	from, to := switchStandIns[0], otherStandIn(switchStandIns[0])
	f := newSwitchFixture(t, from, to)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		check(errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)))
	}
	commit := func(root string) string {
		t.Helper()
		mustProjectGit(t, "-C", root, "add", ".")
		mustProjectGit(t, "-C", root, "-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false", "commit", "-m", "work")
		head, err := worktreeGit(t.Context(), root, "rev-parse", "HEAD")
		check(err)
		return strings.TrimSpace(head)
	}
	names := []string{"web", "api", "lib", "ops"}
	var roots []string
	for _, name := range names {
		root := filepath.Join(f.root, "repos", name)
		roots = append(roots, root)
		write(filepath.Join(root, "file"), "original")
		mustProjectGit(t, "init", "-b", "main", root)
		commit(root)
	}
	adder := NewProjectAdder(f.storage, f.root, filepath.Join(f.root, "work"), nil)
	f.service.AttachAgentWorktrees(adder, &KeyedOperationQueue{}, nil)
	params, err := json.Marshal(c.ProjectFoldersInput{Paths: roots})
	check(err)
	added, err := NewProjectFolders(adder, NewProjectRemoval(f.storage, sqliteChatViews(t, f.storage), f.service.resources, &KeyedOperationQueue{})).
		Handle(t.Context(), c.Request{Method: "project.folders.add", Params: params})
	check(err)
	project := added.(*c.ProjectWithWorktrees)
	bindings := map[string]string{}
	for _, binding := range *project.HostBindings {
		bindings[filepath.Base(binding.RootPath)] = binding.ID
	}
	created, err := adder.CreateWorktree(t.Context(), c.WorktreeCreateInput{ProjectID: project.Project.ID, Name: "orders"})
	check(err)
	worktree := created.Worktree
	sqliteExec(t, f.storage, "UPDATE chats SET worktree_id=? WHERE id='chat'", worktree.ID)
	settings, err := f.storage.GetProviderApplicationSettings()
	check(err)
	settings.AgentModels = []c.AgentModel{{Model: c.ModelSelection{InstanceID: to.id(), Model: to.model}, UseFor: "tests"}}
	_, err = f.storage.SaveProviderApplicationSettings(*settings)
	check(err)

	// linked tells whether an entry of a Worktree's folder still leads to the user's own.
	linked := func(of, name string) bool {
		t.Helper()
		path, err := realpath.Resolve(filepath.Join(filepath.Dir(of), name))
		check(err)
		return path == filepath.Join(f.root, "repos", name)
	}
	tools := map[string]agentTool{}
	for _, tool := range agentTools() {
		tools[tool.Name] = tool
	}
	call := func(chat, tool string, arguments map[string]string, answer any) {
		t.Helper()
		text, err := f.service.callAgentTool(t.Context(), chat, tools[tool], json.RawMessage(mcpJSON(arguments)))
		if err == nil {
			err = json.Unmarshal([]byte(text), answer)
		}
		if err != nil {
			t.Fatal(text, err)
		}
	}
	place := func(name string) string { return filepath.Join(filepath.Dir(worktree.Path), name) }

	release, releaseChild := f.mark(from, "hold"), f.mark(to, "hold")
	f.send("alpha")
	waitUntil(t, from.name+" has the message", func() bool { return len(f.prompts(from)) == 1 })
	if prompt := f.prompts(from)[0].System; strings.Count(prompt, "<folder ") < 4 || !strings.Contains(prompt, prepareRepositoryTool) {
		t.Fatalf("the agent isn't told of the other repositories:\n%s", prompt)
	}
	// owner is the checkout that a change of the running turn counts for.
	owner := func(name string) string {
		t.Helper()
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		for _, execution := range f.service.live {
			if execution.worktreeID == worktree.ID {
				return execution.place(filepath.Join(place(name), "file")).checkout
			}
		}
		t.Fatal("no turn is running")
		return ""
	}
	before := owner("api")

	// The agent asks, with a path inside the repository.
	var prepared preparedRepository
	call("chat", prepareRepositoryTool, map[string]string{"path": filepath.Join(place("api"), "file")}, &prepared)
	if prepared.Path != place("api") || prepared.Branch != "orders" || linked(worktree.Path, "api") || !linked(worktree.Path, "lib") {
		t.Fatalf("%+v", prepared)
	}
	checkouts, err := f.storage.WorktreeCheckouts(worktree.ID)
	check(err)
	if after := owner("api"); len(checkouts) != 2 || after == before || after != checkouts[1].ID {
		t.Fatalf("a change in the new checkout counts for %q, want %+v", after, checkouts)
	}
	// It edits through a link, and reads nothing into existence twice.
	for _, want := range []bool{true, false} {
		if got, err := f.service.isolateEdited(t.Context(), "chat", filepath.Join("..", "lib", "file")); err != nil || got != want || linked(worktree.Path, "lib") {
			t.Fatalf("the edit was sent on: %v, want %v, %v", got, want, err)
		}
	}
	for _, name := range []string{"web", "api", "lib"} {
		write(filepath.Join(place(name), "file"), "changed")
	}
	head := commit(place("api"))

	// The user asks for the last one, starting at a commit of choice.
	write(filepath.Join(roots[3], "later"), "later")
	first, err := worktreeGit(t.Context(), roots[3], "rev-parse", "HEAD")
	check(err)
	commit(roots[3])
	if checkout, err := f.service.AddRepository(t.Context(), c.WorktreeRepositoryInput{WorktreeID: worktree.ID, BindingID: bindings["ops"], BaseRef: strings.TrimSpace(first)}); err != nil || checkout.Path != place("ops") {
		t.Fatalf("%+v %v", checkout, err)
	}
	if _, err := os.Stat(filepath.Join(place("ops"), "later")); !os.IsNotExist(err) {
		t.Fatal("the repository doesn't start at the commit the user chose", err)
	}

	// A child in a Worktree of its own gets api as its parent has committed it.
	var answer json.RawMessage
	call("chat", "create_agent", map[string]string{"title": "bravo", "prompt": "bravo", "agent": to.id(), "workspace": "worktree"}, &answer)
	child := createdAgentOf(t, f.storage, "chat", string(answer))
	if !linked(child.Workspace.Path, "api") {
		t.Fatal("the child has a checkout that it does not need yet")
	}
	call(child.ID, prepareRepositoryTool, map[string]string{"path": filepath.Join("..", "api")}, &prepared)
	if got, err := worktreeGit(t.Context(), prepared.Path, "rev-parse", "HEAD"); err != nil || strings.TrimSpace(got) != head || prepared.Path == place("api") {
		t.Fatalf("the child starts at %s, not at its parent's %s: %v", got, head, err)
	}
	release()
	releaseChild()
	awaitChat(t, f.storage, "the end of the Turn", func(s *c.ChatThreadSnapshot) bool {
		return s.Thread.Status != "running" && !f.service.working("chat") && !f.service.working(child.ID)
	})

	// While a Chat only plans, nothing gets a checkout.
	check(f.storage.mutateChat("chat", func(thread *c.ChatThread, _ *chatWrite) error {
		thread.InteractionMode = "plan"
		return nil
	}))
	if _, err := f.service.prepareRepository(t.Context(), "chat", place("api")); err == nil {
		t.Fatal("a plan got a checkout")
	}
	for _, root := range roots {
		if content, err := os.ReadFile(filepath.Join(root, "file")); err != nil || string(content) != "original" {
			t.Fatalf("the user's own %s has %q: %v", root, content, err)
		}
	}
}

// A child must never get more permission than its parent without the user's
// yes, whatever either Provider calls its modes.
func TestChildPermissionIsNeverWiderThanItsParents(t *testing.T) {
	t.Parallel()
	modes := map[string][]string{
		"claude": {"claude-default", "claude-accept-edits", "claude-auto", "claude-bypass"}, "codex": {"codex-default", "codex-auto-review", "codex-full-access"},
		"antigravity": {"antigravity-default", "antigravity-accept-edits"}, "grok": {"grok-default", "grok-auto", "grok-always-approve"},
		"pi": {"provider-default"}, "opencode": {"provider-default"},
	}
	snapshot := func(kind string) *c.ProviderSnapshot {
		own, auto := modes[kind], kind == "opencode"
		return &c.ProviderSnapshot{Kind: kind, RuntimeModes: &own, SupportsAutoAcceptPermissions: &auto}
	}
	for _, kind := range c.ProviderKinds {
		if modes[kind] == nil {
			t.Fatalf("add the modes of %q, and their levels to runtimeModeLevels", kind)
		}
		for _, mode := range modes[kind] {
			for _, target := range c.ProviderKinds {
				got := childPermission(c.ChatThread{RuntimeMode: mode}, snapshot(kind), snapshot(target))
				if !slices.Contains(modes[target], got.mode) {
					t.Errorf("%s in %s starts %s in %q, which it doesn't have", kind, mode, target, got.mode)
				}
				if kind == target || !got.fits {
					continue
				}
				// A Provider without modes of its own compares to no level.
				if level, own := runtimeModeLevels[got.mode], runtimeModeLevels[mode]; level == 0 && own != 4 || own > 0 && level > own || own == 0 && level > 1 {
					t.Errorf("%s in %s starts %s in %s without asking", kind, mode, target, got.mode)
				}
			}
		}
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
		messages, err := storage.earlierConversation(t.Context(), "chat", "", 0, budget)
		if err != nil {
			t.Fatal(err)
		}
		text := chatHandoff{messages: messages}.text()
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
	handoff, err := service.conversationHandoff(t.Context(), c.ChatThread{ID: "chat"}, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	text := handoff.text()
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

	// The cursor leads to the turns of the omitted messages, and those to every
	// message.
	omitted, cursor := marked(`\[(\d+) older messages omitted: cursor "([^"]+)"\]`)
	seen := map[string]bool{}
	for cursor != "" {
		var page threadOverview
		read(map[string]any{"cursor": cursor}, &page)
		for _, shown := range page.Turns {
			var turn threadReadTurn
			read(map[string]any{"turn": shown.Turn}, &turn)
			for _, item := range turn.Items {
				seen[item.Text] = true
			}
		}
		cursor = page.Page.NextCursor
	}
	missing := 0
	for i := range turns {
		for _, message := range []string{question(i), answer(i)} {
			if strings.Contains(text, message) {
				continue
			}
			if missing++; !seen[message] {
				t.Fatalf("%.12s is neither given nor found", message)
			}
		}
	}
	if omitted != missing {
		t.Fatalf("%d messages are said to be omitted, besides the first; %d are", omitted, missing)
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
	var page threadReadTurn
	read(map[string]any{"turn": turns + 1}, &page)
	if item := page.Items[1]; !item.Truncated || item.NextContentCursor != "" {
		t.Fatalf("a growing message can be continued: %+v", item.NextContentCursor)
	}
}

// A handoff tells which commands ran, with the end of their output, where they
// ran in the conversation, and which files changed. However many there are, the
// messages stay whole.
func TestHandoffTellsCommandsAndChangedFiles(t *testing.T) {
	t.Parallel()
	storage := sqliteWorktreeFixture(t, "ws")
	seedSQLiteThread(t, storage, "ws", "chat", nil)
	service := &ChatService{storage: storage}
	run := func(status string, activity c.ChatActivity) {
		t.Helper()
		if err := storage.mutateChat("chat", func(th *c.ChatThread, w *chatWrite) error {
			activity.ID, activity.ThreadID, activity.Ordinal, activity.Kind, activity.Status = uuid.NewString(), th.ID, th.NextOrdinal, "tool", status
			activity.CreatedAt, activity.UpdatedAt = chatNow(), chatNow()
			th.NextOrdinal++
			w.Activities = append(w.Activities, activity)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Codex reports a command as its title, the others as a tool's target.
	command := func(name, output string) c.ChatActivity {
		return c.ChatActivity{Title: name, Detail: output, Tool: &c.ChatToolPresentation{Action: "run"}, Payload: map[string]any{"exitCode": 0}}
	}
	change := func(turn string, paths ...string) {
		t.Helper()
		var files []c.SourceControlDiff
		for _, path := range paths {
			files = append(files, c.SourceControlDiff{Path: path, State: "missing"})
		}
		evidence, err := prepareTurnEvidence(files)
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.mutateChat("chat", func(th *c.ChatThread, w *chatWrite) error {
			(&chatExecution{logicalTurn: turn, activities: map[string]*c.ChatActivity{}}).writeTurnFiles(th, w, evidence, chatNow())
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	handoff := func(from int) string {
		t.Helper()
		handoff, err := service.conversationHandoff(t.Context(), c.ChatThread{ID: "chat"}, "", from)
		if err != nil {
			t.Fatal(err)
		}
		return handoff.text()
	}
	seedConversation(t, storage, "question one", "answer one")
	run("done", command("go build ./...", "built"))
	change("turn-1", "old.go", "both.go")
	seedConversation(t, storage, "question two")
	var from int
	if err := storage.mutateChat("chat", func(th *c.ChatThread, _ *chatWrite) error { from = th.NextOrdinal - 1; return nil }); err != nil {
		t.Fatal(err)
	}
	run("failed", c.ChatActivity{Title: "Bash", Detail: "output-start" + strings.Repeat("长", 3000) + "output-end", Tool: &c.ChatToolPresentation{Action: "run"}, Payload: map[string]any{"target": "go test ./...", "exitCode": 2}})
	run("done", c.ChatActivity{Title: "Read", Detail: "file content", Tool: &c.ChatToolPresentation{Action: "read"}, Payload: map[string]any{"target": "secret.go"}})
	run("running", command("sleep 100", ""))
	// The person ran this one from a reply.
	ran, err := c.FormatChatSystemMessage(c.CommandResult{Kind: c.CommandResultKind, Command: "make lint", ExitCode: 3, Output: "lint broken"})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.mutateChat("chat", func(th *c.ChatThread, w *chatWrite) error {
		for _, content := range []string{ran, "not a system message"} {
			w.Messages = append(w.Messages, c.ChatMessage{ID: uuid.NewString(), ThreadID: th.ID, Ordinal: th.NextOrdinal, Role: "user", Source: "agent-notification", Status: "done", Content: content, CreatedAt: chatNow(), UpdatedAt: chatNow()})
			th.NextOrdinal++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	seedConversation(t, storage, "and", "answer two")
	change("turn-2", "both.go", "new.go")

	f := &switchFixture{t: t}
	all := switchPrompt{Text: handoff(0)}
	f.carries(switchPrompt{Text: all.Text + "\nend"}, "\nend", "User: question one", "Assistant: answer one",
		"[Command run by the agent, done]\ngo build ./...\n[Its output]\nbuilt", "User: question two",
		"[Command run by the agent, exit code 2]\ngo test ./...\n[End of its output]\n", "output-end", "[Command run by the user, exit code 3]\nmake lint\n[Its output]\nlint broken", "Assistant: answer two", "</earlier_conversation>", "old.go\nnew.go\nboth.go")
	f.lacks(all, "output-start", "file content", "sleep 100")

	// A session the Chat comes back to is told only what it missed.
	missed := switchPrompt{Text: handoff(from)}
	f.carries(switchPrompt{Text: missed.Text + "\nend"}, "\nend", "User: question two", "go test ./...", "Assistant: answer two", "new.go\nboth.go")
	f.lacks(missed, "question one", "go build", "old.go")

	// Only the newest commands fit, and all messages still do.
	for i := range 100 {
		run("done", command(fmt.Sprintf("command-%03d", i), strings.Repeat("x", 1500)))
	}
	many := handoff(0)
	if !strings.Contains(many, "command-099") || strings.Contains(many, "command-050") || !strings.Contains(many, "question one") {
		t.Fatal("the newest commands were not the ones handed over")
	}
	if extra := len(many) - len(all.Text); extra > earlierCommandsLimit {
		t.Fatalf("the commands take %d bytes", extra)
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

// newLiveFixture is a Chat that can use the selected real agents. prepare may
// change the settings of an agent before it starts.
func newLiveFixture(t *testing.T, selected []string, prepare func(*c.ProviderInstanceConfig)) (*switchFixture, []switchStandIn) {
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
	for _, entry := range selected {
		kind, _, _ := strings.Cut(strings.TrimSpace(entry), ":")
		config, found := f.storage.ProviderSettings().Instance(kind)
		if !found {
			t.Fatalf("no Provider %q", kind)
		}
		if prepare != nil {
			prepare(&config)
		}
		if err := f.storage.UpsertProvider(config); err != nil {
			t.Fatal(err)
		}
	}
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
	return f.awaitLive(agent, f.send(content))
}

// awaitLive waits for a real agent's answer to a message, and returns it.
func (f *switchFixture) awaitLive(agent switchStandIn, id string) string {
	f.t.Helper()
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
// given to the ones before it and what the last command printed, can look up what
// another tool returned, and goes on in the session it had in the Chat.
// It uses the signed-in agents of this computer and costs a few short messages
// of each.
func TestLiveProvidersContinueOneChat(t *testing.T) {
	f, agents := newLiveFixture(t, liveProviders(t), nil)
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
	// run has the agent run a command whose output is in no message, and recall
	// asks the next one for it without a tool.
	run := func(agent switchStandIn) string {
		t.Helper()
		secret := "out" + uuid.NewString()[:8]
		if err := os.WriteFile(filepath.Join(root, "build.log"), []byte(secret+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.askLive(agent, "Run exactly this shell command: cat build.log. Never write its output in a reply. Reply only with: done")
		if err := os.Remove(filepath.Join(root, "build.log")); err != nil {
			t.Fatal(err)
		}
		return secret
	}
	recall := func(agent switchStandIn, secret string) {
		t.Helper()
		if answer := f.askLive(agent, "What did the last shell command run in this conversation print? Use no tools. Reply only with what it printed."); !strings.Contains(answer, secret) {
			t.Errorf("%s was not told what the command printed", agent.name)
		}
	}
	var words []string
	sessions := map[string]string{}
	visit := func(agent switchStandIn) {
		t.Helper()
		word := fmt.Sprintf("word%s", uuid.NewString()[:6])
		words = append(words, word)
		answer := f.askLive(agent, "The next code word is "+word+". Reply only with all code words (word and six characters) given in this conversation so far, in order, separated by commas. Use no tools.")
		native, err := f.storage.readChatNativeSession("chat")
		if err != nil {
			t.Fatal(err)
		}
		if before := sessions[agent.name]; before != "" && before != native.ResumeCursor.ThreadID {
			t.Errorf("%s did not go back to its session", agent.name)
		}
		sessions[agent.name] = native.ResumeCursor.ThreadID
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
			marker, printed := "", ""
			if i == 0 {
				marker, printed = read(from), run(from)
			}
			f.choose(to)
			visit(to)
			if i == 0 {
				recall(to, printed)
				lookUp(to, marker)
				printed = run(to)
			}
			f.choose(from)
			visit(from)
			if i == 0 {
				recall(from, printed)
			}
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
			f, agents := newLiveFixture(t, []string{selected}, nil)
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

// compactEarly has an agent compact its context by itself once it holds about
// this many tokens, a small part of its real window. It covers the agents that
// take this from their settings; compactEarlyIn covers the others.
func compactEarly(t *testing.T, config *c.ProviderInstanceConfig, tokens int) {
	t.Helper()
	switch config.Kind {
	case "claude":
		// The smallest window Claude accepts. A first message fills almost half of
		// it, which is too early: Claude has nothing to summarize then.
		config.EnvironmentVariables = append(config.EnvironmentVariables,
			c.ProviderEnvironmentVariable{Name: "CLAUDE_CODE_AUTO_COMPACT_WINDOW", Value: "100000"},
			c.ProviderEnvironmentVariable{Name: "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", Value: "75"})
	case "pi":
		// Without a window to ask in, Pi reads the settings compactEarlyIn writes
		// only if told to trust the Worktree.
		config.LaunchArgs = append(config.LaunchArgs, "--approve")
	case "codex":
		binary, err := exec.LookPath(config.BinaryPath)
		if err != nil {
			t.Fatal(err)
		}
		config.BinaryPath = fakeProgram(t, filepath.Join(t.TempDir(), "codex"), fmt.Sprintf("#!/bin/sh\nexec %q -c model_auto_compact_token_limit=%d \"$@\"\n", filepath.ToSlash(binary), tokens))
	}
}

// compactEarlyIn is compactEarly for the agents that take it from a file of the
// Worktree, most of them as the free part of the model's window.
func compactEarlyIn(t *testing.T, worktree string, snapshot *c.ProviderSnapshot, model string, tokens int) {
	t.Helper()
	at := slices.IndexFunc(snapshot.Models, func(m c.ProviderModel) bool { return m.ID == model })
	window := snapshot.Models[at].ContextWindowTokens
	var name string
	var settings map[string]any
	switch {
	case snapshot.Kind != "opencode" && snapshot.Kind != "pi":
		return
	case window == nil:
		t.Fatalf("%s does not tell the window of %s", snapshot.InstanceID, model)
	case snapshot.Kind == "pi":
		name, settings = ".pi/settings.json", map[string]any{"compaction": map[string]any{"enabled": true, "reserveTokens": int(*window) - tokens, "keepRecentTokens": 5000}}
	case strings.HasPrefix(*snapshot.Version, "1."):
		// It keeps the longest answer free, whatever the settings say.
		const answer = 8_000
		provider, id, _ := strings.Cut(model, "/")
		limit := map[string]any{"limit": map[string]int{"context": tokens + answer, "output": answer}}
		name, settings = "opencode.json", map[string]any{"provider": map[string]any{provider: map[string]any{"models": map[string]any{id: limit}}}}
	default:
		name, settings = "opencode.json", map[string]any{"compaction": map[string]any{"auto": true, "buffer": int(*window) - tokens}}
	}
	path := filepath.Join(worktree, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(mcpJSON(settings)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A real agent compacts its context, on request or by itself. The next agent
// still knows what the Chat began with and all that was said since, and can look
// up what was left out from before. Coming back, the first agent goes on in the
// session it compacted, and knows what it missed.
func TestLiveProvidersContinueAfterACompaction(t *testing.T) {
	selected := liveProviders(t)
	if len(selected) < 2 {
		t.Skip("a change takes two agents")
	}
	for i, entry := range selected {
		kind, _, _ := strings.Cut(strings.TrimSpace(entry), ":")
		for _, automatic := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s automatic=%t", kind, automatic), func(t *testing.T) {
				t.Parallel()
				prepare := func(config *c.ProviderInstanceConfig) {
					if automatic && config.Kind == kind {
						compactEarly(t, config, 45_000)
					}
				}
				f, agents := newLiveFixture(t, []string{entry, selected[(i+1)%len(selected)]}, prepare)
				from, to := agents[0], agents[1]
				settings := filepath.Join(f.root, "opencode.json")
				if automatic {
					compactEarlyIn(t, f.root, f.service.registry.Snapshot(from.id()), from.model, 45_000)
				}
				fact := func() string { return "fact" + uuid.NewString()[:8] }
				tell := func(agent switchStandIn, content string) {
					f.askLive(agent, content+" Use no tools. Reply only with: ok")
				}
				ask := func(agent switchStandIn, question string, wants ...string) {
					t.Helper()
					answer := f.askLive(agent, "From this conversation: "+question+" Reply only with the values in this order, separated by commas.")
					for i, want := range wants {
						if !strings.Contains(answer, want) {
							t.Errorf("%s does not know value %d, %s", agent.name, i+1, want)
						}
					}
				}
				compactions := func() (done int) {
					snapshot, err := f.storage.ReadChatSnapshot("chat", 100, nil)
					if err != nil {
						t.Fatal(err)
					}
					for _, activity := range snapshot.Activities {
						if activity.Kind != "compaction" {
							continue
						}
						if activity.Status != "completed" && activity.Status != "done" {
							if automatic {
								continue // The agent tries again by itself.
							}
							t.Fatalf("a compaction ended %s: %s", activity.Status, activity.Detail)
						}
						done++
					}
					return done
				}

				f.choose(from)
				goal, number, release, late := fact(), fact(), fact(), fact()
				tell(from, "We plan a rollout. The codename of the project is "+goal+".")
				// Long enough to be worth compacting, with the number where a
				// handoff leaves something out.
				sentence := "We compared the options, kept the current design and noted the open points for later. "
				filler := strings.Repeat(sentence, 400)
				notes := "These are the notes of the meeting, only for reference. " + strings.Repeat(sentence, 100) + "The approval number in the first notes is " + number + ". " + filler + filler + filler
				tell(from, notes)
				for round := 0; automatic && compactions() == 0; round++ {
					if round == 6 {
						t.Fatal("the agent did not compact its context")
					}
					tell(from, "More notes, only for reference. "+filler+filler)
				}
				if !automatic {
					if _, err := f.service.startComposerCompaction("chat"); err != nil {
						t.Fatal(err)
					}
					waitLive(t, "the compaction ends", func() bool { return !f.service.working("chat") })
				}
				if compactions() == 0 {
					t.Fatal("no compaction is recorded")
				}
				// The other agent keeps its own limit.
				_ = os.Remove(settings)
				tell(from, "The release day is "+release+".")

				f.choose(to)
				ask(to, "what is the codename of the project, and the release day? Use no tools.", goal, release)
				ask(to, "what is the approval number in the first notes? Look up what you were not given.", number)
				tell(to, "The deploy code is "+late+".")

				session, err := f.storage.chatSessionOf("chat", from.id())
				if err != nil {
					t.Fatal(err)
				}
				f.choose(from)
				ask(from, "what is the release day, and the deploy code? Use no tools.", release, late)
				resumed, err := f.storage.readChatNativeSession("chat")
				if err != nil {
					t.Fatal(err)
				}
				if resumed.ResumeCursor.ThreadID != session.ResumeCursor.ThreadID {
					t.Errorf("%s did not go back to its session", from.name)
				}
			})
		}
	}
}

// waitLive waits for a real agent.
func waitLive(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Minute); !done(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting until %s", what)
		}
	}
}
