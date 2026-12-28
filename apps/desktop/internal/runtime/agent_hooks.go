package runtime

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const hookPrefix = "HEARTH_AGENT_SESSION_"

type agentHookTarget struct {
	Kind      string `json:"kind"`
	Directory string `json:"directory"`
}

type terminalActivity struct {
	kind, session, parent string
	children              map[string]string
	ended                 bool
	liveParent            bool
	title                 nativeAgentTitle
	sessionFile           string
	// accepted is the event the last consume applied to the session itself,
	// or "" when it applied none.
	accepted string
	// reply is the agent's latest answer in this turn, and request what it
	// asks of the user while it waits.
	reply, request string
}

type hookBinding struct {
	kind string
	// key is the pane the hooks report on.
	key          terminalKey
	spool        string
	activity     terminalActivity
	lookup       terminalTitleReader
	job          *terminalTitleJob
	recovery     *terminalRecoveryCapture
	routeKnown   bool
	routeSession string
	// terminalStatus marks a pane whose Provider reports its activity in
	// its output; its hooks only name the session.
	terminalStatus bool
	// current finds the session on screen from the one that the Terminal began
	// with, for a Provider whose reports do not name it.
	current func(session string) string
	// reported is what was last published for the pane.
	reported struct {
		kind, activity, message string
		sequence                int64
	}
}

// AgentHooks owns authenticated loopback delivery of the hooks the Terminal
// service gives the Provider CLIs it launches.
type AgentHooks struct {
	mu             sync.Mutex
	installMu      sync.Mutex
	root, endpoint string
	server         *http.Server
	bindings       map[string]*hookBinding
	closed         bool
	// onChatEvent learns when the user prompts a Terminal's agent and when
	// that agent answers, as they happen, not as a pane replays them.
	onChatEvent func(tab string, event TerminalChatEvent, at time.Time)
	// onStatus learns each change of a pane's agent state, in order.
	onStatus   func(TerminalAgentStatus)
	statuses   []TerminalAgentStatus
	delivering bool
	// reports numbers every publication, so a pane's states stay ordered
	// across the processes that report on it.
	reports int64
}

// TerminalAgentStatus is the state of the agent a Terminal pane runs. Kind
// and Activity are empty once no agent reports there. Message is what the
// agent says for that state: its answer once done, or what it asks while it
// waits. A later state has a greater Sequence; a Message that arrives after
// its state keeps the state's.
type TerminalAgentStatus struct {
	Worktree, Tab, Pane, Kind, Activity, Title, Message string
	Sequence                                            int64
}

// OnTerminalAgentStatus must be set before any Terminal starts.
func (h *AgentHooks) OnTerminalAgentStatus(fn func(TerminalAgentStatus)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onStatus = fn
}

// publishStatusLocked reports the pane's agent state when it changed. Reports
// leave one at a time, so they arrive in the order the states changed.
func (h *AgentHooks) publishStatusLocked(b *hookBinding) {
	if h.onStatus == nil || b.key.tab == "" {
		return
	}
	kind, activity, title, message := "", "", "", ""
	if a := &b.activity; !h.closed && !a.ended && a.kind != "" {
		kind, activity, title, message = a.kind, a.status(), a.title.text, a.notice()
	}
	if activity == "" || activity == "unknown" {
		kind, activity, title, message = "", "", "", ""
	}
	r := &b.reported
	if r.kind == kind && r.activity == activity && r.message == message {
		return
	}
	// What the agent says may arrive after its state, as a Provider's hook
	// after its output. It belongs to the same report, so the desktop's
	// pending notification shows it.
	if r.kind != kind || r.activity != activity {
		h.reports++
		r.sequence = h.reports
	}
	r.kind, r.activity, r.message = kind, activity, message
	h.statuses = append(h.statuses, TerminalAgentStatus{Worktree: b.key.worktree, Tab: b.key.tab, Pane: b.key.pane, Kind: kind, Activity: activity, Title: title, Message: message, Sequence: r.sequence})
	if !h.delivering {
		h.delivering = true
		go h.deliverStatuses()
	}
}

func (h *AgentHooks) deliverStatuses() {
	for {
		h.mu.Lock()
		if len(h.statuses) == 0 {
			h.delivering = false
			h.mu.Unlock()
			return
		}
		next, fn := h.statuses[0], h.onStatus
		h.statuses = h.statuses[1:]
		h.mu.Unlock()
		fn(next)
	}
}

// OnTerminalChatEvent must be set before any Terminal starts.
func (h *AgentHooks) OnTerminalChatEvent(fn func(tab string, event TerminalChatEvent, at time.Time)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onChatEvent = fn
}

func NewAgentHooks(root string) (*AgentHooks, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h := &AgentHooks{root: root, endpoint: "http://" + listener.Addr().String(), bindings: map[string]*hookBinding{}}
	h.server = &http.Server{Handler: http.HandlerFunc(h.handle), ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, IdleTimeout: 2 * time.Second, MaxHeaderBytes: 8 << 10}
	go func() { _ = h.server.Serve(listener) }()
	return h, nil
}

func (h *AgentHooks) Close() {
	h.mu.Lock()
	h.closed = true
	for _, binding := range h.bindings {
		binding.stopTitleRead()
	}
	h.mu.Unlock()
	_ = h.server.Close()
}

func (h *AgentHooks) register(kind string) (string, []string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(secret[:])
	h.mu.Lock()
	h.bindings[token] = &hookBinding{kind: kind}
	h.mu.Unlock()
	return token, []string{hookPrefix + "ENDPOINT=" + h.endpoint, hookPrefix + "TOKEN=" + token}, nil
}

func (h *AgentHooks) unregister(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding := h.bindings[token]; binding != nil {
		binding.stopTitleRead()
		binding.activity = terminalActivity{}
		h.publishStatusLocked(binding)
	}
	delete(h.bindings, token)
}

func (h *AgentHooks) status(token string) (kind, activity, title string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if b == nil || h.closed {
		return "", "", ""
	}
	title = b.activity.title.text
	if b.activity.ended {
		title = ""
	}
	return b.activity.kind, b.activity.status(), title
}

func (h *AgentHooks) active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed
}

// annotationAgent requires live foreground evidence before writing into a PTY.
func (h *AgentHooks) annotationAgent(token string) (kind, activity string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if h.closed || b == nil || !b.activity.liveParent {
		return "", ""
	}
	if state := b.activity.status(); state == "idle" || state == "done" {
		return b.activity.kind, state
	}
	return "", ""
}

func (h *AgentHooks) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	kind := strings.TrimPrefix(r.URL.Path, "/hook/")
	token := r.Header.Get("X-Hearth-Agent-Session-Token")
	if !strings.HasPrefix(r.URL.Path, "/hook/") || !validHookKind(kind) || len(token) != 64 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h.mu.Lock()
	allowed := h.bindings[token] != nil && (h.bindings[token].kind == "" || h.bindings[token].kind == kind)
	h.mu.Unlock()
	if !allowed {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var data map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&data); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding := h.bindings[token]; !h.closed && binding != nil {
		h.replayLocked(binding)
		h.consumeLocked(binding, kind, data, false)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *AgentHooks) consumeLocked(binding *hookBinding, kind string, data map[string]any, replayed bool) {
	if kind == "opencode" && binding.routeKnown {
		props, _ := data["properties"].(map[string]any)
		id := hookText(props, "session_id", "sessionID", "sessionId")
		if id == "" {
			id = hookText(data, "session_id", "sessionID", "sessionId")
		}
		if id == "" || id != binding.routeSession {
			return
		}
	}
	priorKind, priorSession, priorFile := binding.activity.kind, binding.activity.session, binding.activity.sessionFile
	priorTitle := binding.activity.title
	binding.activity.accepted = ""
	var readTitle bool
	if binding.terminalStatus {
		readTitle = binding.activity.identify(kind, data)
	} else {
		readTitle = binding.activity.consume(kind, data, replayed)
	}
	if !replayed && h.onChatEvent != nil && binding.key.tab != "" {
		var event TerminalChatEvent
		switch binding.activity.accepted {
		case "userpromptsubmit", "beforeagentstart", "agentstart":
			event = TerminalChatPrompt
		default:
			if binding.activity.accepted != "" && binding.activity.parent == "done" {
				event = TerminalChatResponse
			}
		}
		if event != 0 {
			go h.onChatEvent(binding.key.tab, event, time.Now())
		}
	}
	if priorKind != binding.activity.kind || priorSession != binding.activity.session || priorFile != binding.activity.sessionFile ||
		binding.activity.ended || priorTitle != binding.activity.title && (priorTitle.native || binding.activity.title.native) {
		binding.stopTitleRead()
	}
	if readTitle && !replayed {
		h.readTerminalTitle(binding)
	}
	binding.captureRecovery()
	if !replayed {
		h.publishStatusLocked(binding)
	}
}

// terminalStatusOSC is the operating system command in which the TUIs of Codex,
// Antigravity and Grok report their state: state=idle, working, blocked
// (kind=permission or another input), done, error, or clear as they exit.
// Antigravity and Grok add the conversation's title and a msg, both in Base64.
const terminalStatusOSC = 7501

// terminalStatusOffer answers Grok, which asks whether the terminal takes its reports,
// except on Windows (see attachLaunch).
const terminalStatusOffer = "\x1b]7501;?\x1b\\"

// nameSession tells which session a pane begins with, and how to find the one on
// screen from it, for a Provider that has no hooks for that.
func (h *AgentHooks) nameSession(token, kind, session string, current func(session string) string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if b == nil {
		return
	}
	b.current = current
	if b.activity.session == "" && session != "" {
		b.activity.kind, b.activity.session = kind, session
		b.captureRecovery()
	}
}

func (h *AgentHooks) statusFromTerminal(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil {
		b.terminalStatus = true
	}
}

// terminalReport applies a state a Provider reports in its output.
func (h *AgentHooks) terminalReport(token, kind, text string) {
	fields := strings.Split(text, ":")
	state, ok := strings.CutPrefix(fields[0], "state=")
	if !ok || kind == "grok" && strings.Contains(text, ":id=") {
		return // Grok also reports each session that is not on screen.
	}
	var status string
	switch state {
	case "idle", "working", "done":
		status = state
	case "error":
		status = "failed"
	case "blocked":
		status = "waiting-input"
		if slices.Contains(fields[1:], "kind=permission") {
			status = "waiting-permission"
		}
	case "clear":
		status = "unknown"
	default:
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if h.closed || b == nil {
		return
	}
	a := &b.activity
	if a.kind != kind {
		*a = terminalActivity{kind: kind, children: make(map[string]string)}
	}
	if b.current != nil && a.session != "" && state != "clear" {
		if session := b.current(a.session); session != a.session {
			b.stopTitleRead()
			a.session, a.title = session, nativeAgentTitle{}
		}
	}
	prior := a.parent
	if slices.Contains(fields[1:], "kind=auth") && prior != "working" {
		status = "idle" // Antigravity also says so for a moment as it starts.
	}
	a.parent, a.liveParent, a.ended = status, true, state == "clear"
	inTurn := prior == "working" || prior == "waiting-permission" || prior == "waiting-input"
	var event TerminalChatEvent
	switch {
	case status == "working" && !inTurn:
		event = TerminalChatPrompt
		a.reply = ""
	case status == "done" && prior != "done", kind == "grok" && status == "idle" && inTurn:
		// Grok is done only where the user does not look: while its terminal has the
		// focus, it is idle right after a turn.
		event = TerminalChatResponse
	}
	if status != "waiting-input" && status != "waiting-permission" {
		a.request = ""
	}
	if kind == "antigravity" {
		// Each report has the title, unless the conversation has none yet.
		a.title = providerNativeTitle(terminalReportText(fields, "title"))
		switch message := hookNoticeText(terminalReportText(fields, "msg")); status {
		case "done":
			a.reply = message
		case "waiting-input":
			a.request = message
		}
	}
	if kind == "grok" && status == "waiting-input" {
		a.request = hookNoticeText(terminalReportText(fields, "msg"))
	}
	if event != 0 && h.onChatEvent != nil && b.key.tab != "" {
		go h.onChatEvent(b.key.tab, event, time.Now())
	}
	if a.ended {
		b.stopTitleRead()
	} else if (event == TerminalChatResponse || status == "done") && a.session != "" {
		h.readTerminalTitle(b)
	}
	b.captureRecovery()
	h.publishStatusLocked(b)
}

// terminalReportText decodes a text that a state report carries.
func terminalReportText(fields []string, name string) string {
	for _, field := range fields {
		if value, ok := strings.CutPrefix(field, name+"="); ok {
			text, _ := base64.StdEncoding.DecodeString(value)
			return strings.ToValidUTF8(string(text), "")
		}
	}
	return ""
}

func (h *AgentHooks) updateOpenCodeTerminalRoute(token, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if h.closed || b == nil || b.kind != "opencode" {
		return
	}
	defer h.publishStatusLocked(b)
	if b.routeKnown && b.routeSession == id && (b.activity.ended || b.activity.session == id) {
		if !b.activity.ended {
			b.captureRecovery()
		}
		return
	}
	b.routeKnown, b.routeSession = true, id
	if id != "" && b.activity.session == id && !b.activity.ended {
		return
	}
	b.stopTitleRead()
	b.activity = terminalActivity{}
	if id == "" {
		if b.recovery != nil {
			if err := b.recovery.clear(); err != nil {
				log.Printf("Terminal recovery cleanup failed: %v", err)
				b.routeKnown = false // Retry the same route on the next observation.
			}
		}
		return
	}
	if b.activity.consume("opencode", map[string]any{"type": "tui.session.select", "sessionID": id}, false) {
		h.readTerminalTitle(b)
	}
	b.captureRecovery()
}

func (b *hookBinding) captureRecovery() {
	if b.recovery != nil {
		if err := b.recovery.update(b.activity); err != nil {
			log.Printf("Terminal recovery persistence failed: %v", err)
		}
	}
}

func (h *AgentHooks) setTerminalRecovery(token string, capture *terminalRecoveryCapture) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil {
		b.recovery = capture
		if saved := capture.last; saved != nil {
			b.activity = terminalActivity{
				kind: saved.kind, session: saved.session, sessionFile: saved.file, parent: "connecting",
				children: make(map[string]string),
				title:    nativeAgentTitle{text: normalizeNativeAgentTitle(saved.metadata.Title), native: saved.metadata.TitleSource == "native"},
			}
			h.publishStatusLocked(b)
		}
	}
}

// Some Providers, such as Codex, resume without a SessionStart event. A
// resumed session whose screen is drawn and has gone quiet is idle, not still
// connecting; one that never draws is settled after recoveryDrawLimit.
const (
	recoveryQuiet     = 500 * time.Millisecond
	recoveryDrawLimit = 15 * time.Second
	recoveryCheck     = 250 * time.Millisecond
)

// recoveryReadiness watches a resumed session's screen until it is ready.
type recoveryReadiness struct {
	started, changed, checked time.Time
	screen                    string
	drawn                     bool
}

// observe reports whether the session is ready. It reads the screen's text
// at most every recoveryCheck.
func (r *recoveryReadiness) observe(read func() string, now time.Time) bool {
	if now.Sub(r.checked) < recoveryCheck {
		return false
	}
	r.checked = now
	if screen := read(); screen != r.screen {
		r.screen, r.changed = screen, now
		r.drawn = r.drawn || strings.TrimSpace(screen) != ""
	}
	return r.drawn && now.Sub(r.changed) >= recoveryQuiet || now.Sub(r.started) >= recoveryDrawLimit
}

// settleRecovered marks a resumed session idle when no hook has said
// otherwise since it was restored.
func (h *AgentHooks) settleRecovered(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil && b.activity.parent == "connecting" && !b.activity.ended {
		b.activity.parent = "idle"
		h.publishStatusLocked(b)
	}
}

// agentHookKinds are the Providers whose Terminals report what they do.
var agentHookKinds = []string{"codex", "claude", "opencode", "pi", "antigravity", "grok"}

func validHookKind(kind string) bool { return slices.Contains(agentHookKinds, kind) }
