package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// OpenCode registers MCP endpoints per worktree. 2.x names the source session in
// tools/call, which 1.x does not. Check the server's running tool records before dispatching
// a privileged action. An ambiguous or previously consumed call has no authority.
type openCodeAgentBinding struct {
	reached      atomic.Bool
	name         string
	config       map[string]any
	browserTools map[string]bool
	mu           sync.Mutex
	request      openCodeRequest
	session      string
	owned        bool // The server names the session of each call.
	outbound     map[string]bool
	claimed      map[string]bool
}

const openCodeAgentPrefix = "hearth_agents_"
const openCodeBrowserPrefix = c.HearthBrowserMCPServer + "_"
const hexDigits = "0123456789abcdef"

func isOpenCodeAgentEndpoint(name string) bool {
	id, ok := strings.CutPrefix(name, openCodeAgentPrefix)
	if !ok {
		id, ok = strings.CutPrefix(name, openCodeBrowserPrefix)
	}
	return ok && len(id) == 32 && strings.Trim(id, hexDigits) == ""
}

// The command route cannot carry a per-prompt tool mask. Install the rules on
// the exact session so both prompts and slash commands share the same scope.
func (b *openCodeAgentBinding) scopeSession(parent context.Context, request openCodeRequest, session string, connected bool, endpoints []string, otherOwned ...string) error {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	// OpenCode applies session policy after Agent policy. Only deny foreign
	// endpoints, leaving the active Agent to evaluate every owned tool call.
	if !connected {
		// The unbound listener has no dispatch authority. A persistent deny
		// here would also disable this Chat after a successful reconnect.
		return nil
	}
	var added []map[string]string
	// Only scope registered internal endpoints. A shared prefix can also be
	// part of a user's MCP name. Later registrations are checked by claim.
	if !isOpenCodeAgentEndpoint(b.name) {
		return errors.New("Invalid shared OpenCode endpoint identity")
	}
	for _, endpoint := range endpoints {
		if endpoint != b.name && !slices.Contains(otherOwned, endpoint) && isOpenCodeAgentEndpoint(endpoint) {
			added = append(added, map[string]string{"permission": endpoint + "_*", "pattern": "*", "action": "deny"})
		}
	}
	if len(added) == 0 {
		return nil
	}
	path := "/session/" + session
	var current struct {
		ID         string
		Permission []map[string]string
	}
	if _, err := request(ctx, http.MethodGet, path, nil, &current); err != nil {
		return err
	}
	if current.ID != session {
		return errors.New("OpenCode session identity changed")
	}
	// OpenCode merges PATCH rules with stored session policy. Install only
	// durable foreign-tool guards, never a grant or a ban on our own tools.
	// An allow or ask added later can supersede earlier guards.
	installed := make(map[string]bool)
	for _, rule := range current.Permission {
		if rule["action"] != "deny" {
			if rule["permission"] != "external_directory" { // It covers no tool.
				clear(installed)
			}
		} else if rule["pattern"] == "*" {
			installed[rule["permission"]] = true
		}
	}
	missing := added[:0]
	for _, rule := range added {
		if !installed[rule["permission"]] {
			missing = append(missing, rule)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	_, err := request(ctx, http.MethodPatch, path, map[string]any{"permission": missing}, nil)
	return err
}

// askOutside makes a 1.x session ask for the directories that worktreeAsks names.
func (p *chatProviderTurn) askOutside(parent context.Context, request openCodeRequest, session string) error {
	outside, err := p.worktreeAsks()
	if err != nil || outside == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	path, ask := "/session/"+session, map[string]string{"permission": "external_directory", "pattern": outside, "action": "ask"}
	var current struct{ Permission []map[string]string }
	if _, err := request(ctx, http.MethodGet, path, nil, &current); err != nil {
		return err
	}
	if slices.ContainsFunc(current.Permission, func(rule map[string]string) bool { return maps.Equal(rule, ask) }) {
		return nil
	}
	_, err = request(ctx, http.MethodPatch, path, map[string]any{"permission": []map[string]string{ask}}, nil)
	return err
}

func (b *openCodeAgentBinding) bind(request openCodeRequest, session, outbound string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.request, b.session = request, session
	b.outbound = map[string]bool{outbound: true}
	b.claimed = map[string]bool{}
}

// bindSession gives the calls of one 2.x session the authority of its Chat.
func (b *openCodeAgentBinding) bindSession(session string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.session, b.owned = session, true
}

func (b *openCodeAgentBinding) bindAdditionalPrompt(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.request != nil {
		b.outbound[id] = true
	}
}

func (b *openCodeAgentBinding) revoke() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.request, b.owned = nil, false
}

func (b *openCodeAgentBinding) claim(ctx context.Context, tool string, meta map[string]any, raw json.RawMessage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	denied := errors.New("OpenCode tool call does not belong to this Chat turn")
	if b.owned && b.session != "" && meta["ai.opencode/sessionID"] == b.session {
		return nil
	}
	if b.request == nil {
		return denied
	}
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	var active map[string]struct{ Type string }
	if _, err := b.request(ctx, http.MethodGet, "/session/status", nil, &active); err != nil {
		return err
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return denied
	}
	claim := ""
	for id, status := range active {
		if status.Type == "idle" {
			continue
		}
		if id == "" || strings.ContainsAny(id, "/\\?#%") {
			return denied
		}
		var rows []struct {
			Info  struct{ ID, SessionID, ParentID, Role string }
			Parts []struct {
				ID, SessionID, MessageID, Type, Tool string
				State                                struct {
					Status string
					Input  map[string]any
				}
			}
		}
		if _, err := b.request(ctx, http.MethodGet, "/session/"+id+"/message?limit=1", nil, &rows); err != nil {
			return err
		}
		for _, r := range rows {
			for _, p := range r.Parts {
				if p.Type != "tool" || p.Tool != b.name+"_"+tool || p.State.Status != "running" {
					continue
				}
				if id != b.session {
					return denied
				}
				if !reflect.DeepEqual(args, p.State.Input) {
					continue
				}
				if r.Info.SessionID != id || r.Info.Role != "assistant" || !b.outbound[r.Info.ParentID] || p.SessionID != id || p.MessageID != r.Info.ID || p.ID == "" || claim != "" || b.claimed[p.ID] {
					return denied
				}
				claim = p.ID
			}
		}
	}
	if claim == "" || ctx.Err() != nil {
		return denied
	}
	b.claimed[claim] = true
	return nil
}
