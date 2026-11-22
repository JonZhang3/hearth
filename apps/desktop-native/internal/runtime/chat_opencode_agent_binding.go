package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OpenCode registers MCP endpoints per workspace, and tools/call does not carry
// its source session. Check the server's running tool records before dispatching
// a privileged action. An ambiguous or previously consumed call has no authority.
type openCodeAgentBinding struct {
	reached           atomic.Bool
	name              string
	config            map[string]any
	mu                sync.Mutex
	request           openCodeRequest
	session, outbound string
	claimed           map[string]bool
}

// The command route cannot carry a per-prompt tool mask. Install the rules on
// the exact session so both prompts and slash commands share the same scope.
func (b *openCodeAgentBinding) scopeSession(parent context.Context, request openCodeRequest, session string, connected bool, endpoints []string) error {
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
	// Shared Chat endpoint IDs are fixed-width hexadecimal. A different
	// ID has a first differing digit, even if registered after this turn
	// starts. Deny those prefixes without overriding our Agent's policy.
	const prefix = "hearth_agents_"
	id := strings.TrimPrefix(b.name, prefix)
	const hex = "0123456789abcdef"
	if len(id) != 32 || strings.Trim(id, hex) != "" || b.name != prefix+id {
		return errors.New("Invalid shared OpenCode endpoint identity")
	}
	for i := range id {
		for _, digit := range hex {
			if byte(digit) != id[i] {
				added = append(added, map[string]string{"permission": prefix + id[:i] + string(digit) + "*", "pattern": "*", "action": "deny"})
			}
		}
	}
	for _, endpoint := range endpoints {
		if suffix, ok := strings.CutPrefix(endpoint, prefix); ok && len(suffix) == len(id) && strings.Trim(suffix, hex) == "" {
			continue
		}
		if endpoint != b.name && strings.HasPrefix(endpoint, "hearth_agents_") && !strings.ContainsAny(endpoint, "*?") {
			added = append(added, map[string]string{"permission": endpoint + "_*", "pattern": "*", "action": "deny"})
		}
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
			clear(installed)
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

func (b *openCodeAgentBinding) bind(request openCodeRequest, session, outbound string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.request, b.session, b.outbound = request, session, outbound
	b.claimed = map[string]bool{}
}

func (b *openCodeAgentBinding) revoke() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.request = nil
}

func (b *openCodeAgentBinding) claim(ctx context.Context, tool string, raw json.RawMessage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	denied := errors.New("OpenCode tool call does not belong to this Chat turn")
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
				if r.Info.SessionID != id || r.Info.Role != "assistant" || r.Info.ParentID != b.outbound || p.SessionID != id || p.MessageID != r.Info.ID || p.ID == "" || claim != "" || b.claimed[p.ID] {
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
