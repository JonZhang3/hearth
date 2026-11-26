package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const nativeHookPrefix = "HEARTH_NATIVE_AGENT_SESSION_"

type nativeAgentHookTarget struct {
	Kind      string `json:"kind"`
	Directory string `json:"directory"`
}

type nativeTerminalActivity struct {
	kind, session, parent string
	children              map[string]string
	ended                 bool
	liveParent            bool
	title                 nativeAgentTitle
	sessionFile           string
}

type nativeHookBinding struct {
	kind         string
	spool        string
	activity     nativeTerminalActivity
	lookup       nativeTerminalTitleReader
	job          *nativeTerminalTitleJob
	recovery     *nativeTerminalRecoveryCapture
	routeKnown   bool
	routeSession string
}

// NativeAgentHooks owns authenticated loopback delivery and registration of
// hooks for the CLI processes launched by the native Terminal service.
type NativeAgentHooks struct {
	mu             sync.Mutex
	installMu      sync.Mutex
	root, endpoint string
	server         *http.Server
	bindings       map[string]*nativeHookBinding
	targets        map[nativeAgentHookTarget]bool
	discover       func() []nativeAgentHookTarget
	enabled        bool
	generation     uint64
}

func NewNativeAgentHooks(root string) (*NativeAgentHooks, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	h := &NativeAgentHooks{root: root, endpoint: "http://" + listener.Addr().String(), bindings: map[string]*nativeHookBinding{}, targets: map[nativeAgentHookTarget]bool{}}
	h.server = &http.Server{Handler: http.HandlerFunc(h.handle), ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, IdleTimeout: 2 * time.Second, MaxHeaderBytes: 8 << 10}
	go func() { _ = h.server.Serve(listener) }()
	return h, nil
}

func (h *NativeAgentHooks) Close() {
	h.mu.Lock()
	h.enabled = false
	h.generation++
	h.mu.Unlock()
	_ = h.server.Close()
	h.Suspend()
}

func (h *NativeAgentHooks) register(kind string) (string, []string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(secret[:])
	h.mu.Lock()
	h.bindings[token] = &nativeHookBinding{kind: kind}
	h.mu.Unlock()
	return token, []string{nativeHookPrefix + "ENDPOINT=" + h.endpoint, nativeHookPrefix + "TOKEN=" + token}, nil
}

func (h *NativeAgentHooks) unregister(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding := h.bindings[token]; binding != nil {
		binding.stopTitleRead()
	}
	delete(h.bindings, token)
}

func (h *NativeAgentHooks) status(token string) (kind, activity, title string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if b == nil || !h.enabled {
		return "", "", ""
	}
	title = b.activity.title.text
	if b.activity.ended {
		title = ""
	}
	return b.activity.kind, b.activity.status(), title
}

// annotationAgent requires live foreground evidence before writing into a PTY.
func (h *NativeAgentHooks) annotationAgent(token string) (kind, activity string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if !h.enabled || b == nil || !b.activity.liveParent {
		return "", ""
	}
	if state := b.activity.status(); state == "idle" || state == "done" {
		return b.activity.kind, state
	}
	return "", ""
}

// Suspend clears previous reports without disconnecting panes. After reenable,
// a new hook from an existing process can report using its original token.
func (h *NativeAgentHooks) Suspend() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, binding := range h.bindings {
		binding.stopTitleRead()
		binding.activity = nativeTerminalActivity{}
	}
}

func (h *NativeAgentHooks) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	kind := strings.TrimPrefix(r.URL.Path, "/hook/")
	token := r.Header.Get("X-Hearth-Agent-Session-Token")
	if !strings.HasPrefix(r.URL.Path, "/hook/") || !validNativeHookKind(kind) || len(token) != 64 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h.mu.Lock()
	generation := h.generation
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
	if binding := h.bindings[token]; h.enabled && generation == h.generation && binding != nil {
		h.replayLocked(binding)
		h.consumeLocked(binding, kind, data, false)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NativeAgentHooks) consumeLocked(binding *nativeHookBinding, kind string, data map[string]any, replayed bool) {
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
	readTitle := binding.activity.consume(kind, data, replayed)
	if priorKind != binding.activity.kind || priorSession != binding.activity.session || priorFile != binding.activity.sessionFile ||
		binding.activity.ended || priorTitle != binding.activity.title && (priorTitle.native || binding.activity.title.native) {
		binding.stopTitleRead()
	}
	if readTitle && !replayed {
		h.readTerminalTitle(binding)
	}
	binding.captureRecovery()
}

func (h *NativeAgentHooks) updateOpenCodeTerminalRoute(token, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.bindings[token]
	if !h.enabled || b == nil || b.kind != "opencode" {
		return
	}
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
	b.activity = nativeTerminalActivity{}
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

func (b *nativeHookBinding) captureRecovery() {
	if b.recovery != nil {
		if err := b.recovery.update(b.activity); err != nil {
			log.Printf("Terminal recovery persistence failed: %v", err)
		}
	}
}

func (h *NativeAgentHooks) setTerminalRecovery(token string, capture *nativeTerminalRecoveryCapture) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil {
		b.recovery = capture
		if saved := capture.last; saved != nil {
			b.activity = nativeTerminalActivity{
				kind: saved.kind, session: saved.session, sessionFile: saved.file, parent: "connecting",
				children: make(map[string]string),
				title:    nativeAgentTitle{text: normalizeNativeAgentTitle(saved.metadata.Title), native: saved.metadata.TitleSource == "native"},
			}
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
func (h *NativeAgentHooks) settleRecovered(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b := h.bindings[token]; b != nil && b.activity.parent == "connecting" && !b.activity.ended {
		b.activity.parent = "idle"
	}
}

func validNativeHookKind(kind string) bool {
	switch kind {
	case "codex", "claude", "opencode", "pi":
		return true
	}
	return false
}

// SetEnabled reconciles the configuration before accepting new activity.
func (h *NativeAgentHooks) SetEnabled(ctx context.Context, enabled bool) error {
	h.installMu.Lock()
	defer h.installMu.Unlock()
	// Reconciliation can fail for one Provider without disabling delivery
	// from the integrations that are already installed and authenticated.
	h.mu.Lock()
	if h.enabled != enabled {
		h.generation++
	}
	h.enabled = enabled
	var spoolErr error
	if !enabled {
		spoolErr = os.RemoveAll(filepath.Join(h.root, "spool"))
	} else {
		for _, b := range h.bindings {
			if b.spool != "" {
				spoolErr = errors.Join(spoolErr, os.MkdirAll(b.spool, 0700))
			}
		}
	}
	h.mu.Unlock()
	if !enabled {
		h.Suspend()
	}
	if h.discover != nil {
		for _, target := range h.discover() {
			h.targets[target] = true
		}
	}
	result := errors.Join(spoolErr, h.saveTargets())
	for target := range h.targets {
		if err := ctx.Err(); err != nil {
			return errors.Join(result, err)
		}
		result = errors.Join(result, h.reconcile(target, enabled))
	}
	if result == nil && !enabled {
		for _, kind := range []string{"claude", "codex"} {
			for _, ext := range []string{".sh", ".ps1"} {
				filename := "hearth-agent-session-" + kind + ext
				result = errors.Join(result, reconcileNativeHookAsset(filepath.Join(h.root, filename), nativeCommandMarker(filename), nil, false))
			}
		}
	}
	return result
}

func (h *NativeAgentHooks) prepare(kind string, env map[string]string, home, cwd string) error {
	target := nativeHookTarget(kind, env, home, cwd)
	h.installMu.Lock()
	defer h.installMu.Unlock()
	if h.targets[target] {
		return nil
	}
	h.mu.Lock()
	enabled := h.enabled
	h.mu.Unlock()
	h.targets[target] = true
	if err := h.saveTargets(); err != nil {
		delete(h.targets, target)
		return err
	}
	if enabled {
		if err := h.reconcile(target, true); err != nil {
			delete(h.targets, target)
			return err
		}
	}
	return nil
}
