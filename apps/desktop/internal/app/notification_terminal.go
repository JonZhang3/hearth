package app

import (
	"fmt"
	"net/url"
	"strings"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// TerminalNotificationTransition is one Provider status change of a Terminal
// pane, keyed by the pane so a reused tab never inherits another session.
type TerminalNotificationTransition struct {
	WorktreeID, TabID, PaneID, Activity, Title, ID string
	// Message is what the agent says for Activity.
	Message        string
	ProviderKind   *string
	StatusSequence int64
}

// TerminalNotificationTracker notifies once when a new status sequence enters
// done, waiting-input or waiting-permission. Snapshots and replays only seed state.
type TerminalNotificationTracker struct {
	latest map[string]TerminalNotificationTransition
}

func NewTerminalNotificationTracker() *TerminalNotificationTracker {
	return &TerminalNotificationTracker{latest: map[string]TerminalNotificationTransition{}}
}

func terminalNotificationKey(worktree, pane string) string { return worktree + "\x00" + pane }

func notifiableActivity(activity string) bool {
	return activity == "done" || activity == "waiting-input" || activity == "waiting-permission"
}

// Observe follows one Agent navigation upsert for a Terminal session. Each of
// its agent panes notifies on its own, so one pane that finishes while
// another works is still told. It returns the transitions to notify.
func (t *TerminalNotificationTracker) Observe(summary c.ChatSummary, active, notify bool) []TerminalNotificationTransition {
	if summary.Kind != "terminal" || summary.TabID == nil {
		return nil
	}
	tab := *summary.TabID
	panes := summary.AgentPanes
	if len(panes) == 0 && summary.PaneID != "" && summary.StatusSequence != nil {
		// A Runtime from before AgentPanes reports one pane.
		kind := ""
		if summary.ProviderKind != nil {
			kind = *summary.ProviderKind
		}
		panes = []c.TerminalAgentPane{{PaneID: summary.PaneID, Activity: summary.Activity, StatusSequence: *summary.StatusSequence, ProviderKind: kind, AgentMessage: summary.AgentMessage}}
	}
	listed := map[string]bool{}
	var notified []TerminalNotificationTransition
	for _, pane := range panes {
		if !active {
			break
		}
		listed[pane.PaneID] = true
		key := terminalNotificationKey(summary.WorktreeID, pane.PaneID)
		previous, seen := t.latest[key]
		if seen && pane.StatusSequence < previous.StatusSequence {
			continue
		}
		kind := pane.ProviderKind
		next := TerminalNotificationTransition{WorktreeID: summary.WorktreeID, TabID: tab, PaneID: pane.PaneID, Activity: pane.Activity, Title: summary.Title, ProviderKind: &kind, Message: pane.AgentMessage, StatusSequence: pane.StatusSequence}
		// Components are escaped so a ':' inside an ID cannot shift the fields.
		next.ID = fmt.Sprintf("terminal:v1:%s:%s:%s:%d:%s", url.QueryEscape(next.WorktreeID), url.QueryEscape(next.TabID), url.QueryEscape(next.PaneID), next.StatusSequence, next.Activity)
		t.latest[key] = next
		changed := !seen || previous.StatusSequence != next.StatusSequence
		if notify && changed && previous.Activity != next.Activity && notifiableActivity(next.Activity) {
			notified = append(notified, next)
		}
	}
	for key, value := range t.latest {
		if value.TabID == tab && !listed[value.PaneID] {
			delete(t.latest, key)
		}
	}
	return notified
}

// Remove forgets the panes of a Terminal session removed from navigation.
func (t *TerminalNotificationTracker) Remove(key string) {
	tab, ok := strings.CutPrefix(key, "terminal:")
	if !ok {
		return
	}
	for id, value := range t.latest {
		if value.TabID == tab {
			delete(t.latest, id)
		}
	}
}

func (t *TerminalNotificationTracker) Reset() { clear(t.latest) }

func (t *TerminalNotificationTracker) InvalidateWorktree(worktree string) {
	for key, value := range t.latest {
		if value.WorktreeID == worktree {
			delete(t.latest, key)
		}
	}
}

// Current revalidates a delayed notification: the pane must still report the
// same status sequence and activity. It returns the latest report of that
// state, with what the agent said since.
func (t *TerminalNotificationTracker) Current(observed TerminalNotificationTransition) (TerminalNotificationTransition, bool) {
	current, ok := t.latest[terminalNotificationKey(observed.WorktreeID, observed.PaneID)]
	return current, ok && current.ID == observed.ID
}

// ParseTerminalNotificationTarget reads the worktree, tab and pane a
// clicked notification names.
func ParseTerminalNotificationTarget(id string) (worktree, tab, pane string, ok bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 7 || parts[0] != "terminal" || parts[1] != "v1" || !notifiableActivity(parts[6]) {
		return "", "", "", false
	}
	var fields [3]string
	for i, part := range parts[2:5] {
		value, err := url.QueryUnescape(part)
		if err != nil || value == "" {
			return "", "", "", false
		}
		fields[i] = value
	}
	return fields[0], fields[1], fields[2], true
}
