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
	WorkspaceID, TabID, PaneID, Activity, Title, ID string
	ProviderKind                                    *string
	StatusSequence                                  int64
}

// TerminalNotificationTracker mirrors the original terminal.sessionChanged
// rule: a new status sequence that enters done, waiting-input or
// waiting-permission notifies once; snapshots and replays only seed state.
type TerminalNotificationTracker struct {
	latest map[string]TerminalNotificationTransition
}

func NewTerminalNotificationTracker() *TerminalNotificationTracker {
	return &TerminalNotificationTracker{latest: map[string]TerminalNotificationTransition{}}
}

func terminalNotificationKey(workspace, pane string) string { return workspace + "\x00" + pane }

func notifiableActivity(activity string) bool {
	return activity == "done" || activity == "waiting-input" || activity == "waiting-permission"
}

// Observe follows one Agent navigation upsert for a Terminal pane.
func (t *TerminalNotificationTracker) Observe(summary c.WorkspaceAgentSummary, active, notify bool) (TerminalNotificationTransition, bool) {
	if summary.Kind != "terminal" || summary.PaneID == "" || summary.TabID == nil || summary.StatusSequence == nil {
		return TerminalNotificationTransition{}, false
	}
	key := terminalNotificationKey(summary.WorkspaceID, summary.PaneID)
	previous, seen := t.latest[key]
	if !active {
		delete(t.latest, key)
		return TerminalNotificationTransition{}, false
	}
	if seen && *summary.StatusSequence < previous.StatusSequence {
		return previous, false
	}
	next := TerminalNotificationTransition{WorkspaceID: summary.WorkspaceID, TabID: *summary.TabID, PaneID: summary.PaneID, Activity: summary.Activity, Title: summary.Title, ProviderKind: summary.ProviderKind, StatusSequence: *summary.StatusSequence}
	// Components are escaped so a ':' inside an ID cannot shift the fields.
	next.ID = fmt.Sprintf("terminal:v1:%s:%s:%s:%d:%s", url.QueryEscape(next.WorkspaceID), url.QueryEscape(next.TabID), url.QueryEscape(next.PaneID), next.StatusSequence, next.Activity)
	t.latest[key] = next
	changed := !seen || previous.StatusSequence != next.StatusSequence
	return next, notify && changed && previous.Activity != next.Activity && notifiableActivity(next.Activity)
}

// Remove forgets a pane removed from navigation ("terminal:<workspace>:<pane>").
func (t *TerminalNotificationTracker) Remove(key string) {
	rest, ok := strings.CutPrefix(key, "terminal:")
	if !ok {
		return
	}
	if workspace, pane, ok := strings.Cut(rest, ":"); ok {
		delete(t.latest, terminalNotificationKey(workspace, pane))
	}
}

func (t *TerminalNotificationTracker) Reset() { clear(t.latest) }

func (t *TerminalNotificationTracker) InvalidateWorkspace(workspace string) {
	for key, value := range t.latest {
		if value.WorkspaceID == workspace {
			delete(t.latest, key)
		}
	}
}

// Current revalidates a delayed completion: the pane must still report the
// same status sequence and activity.
func (t *TerminalNotificationTracker) Current(observed TerminalNotificationTransition) bool {
	current, ok := t.latest[terminalNotificationKey(observed.WorkspaceID, observed.PaneID)]
	return ok && current.ID == observed.ID
}

// ParseTerminalNotificationTarget reads the workspace, tab and pane a
// clicked notification names.
func ParseTerminalNotificationTarget(id string) (workspace, tab, pane string, ok bool) {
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
