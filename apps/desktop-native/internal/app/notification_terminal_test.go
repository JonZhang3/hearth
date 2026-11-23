package app

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

func terminalSummary(activity string, sequence int64) c.WorkspaceAgentSummary {
	tab := "tab-1"
	return c.WorkspaceAgentSummary{Kind: "terminal", WorkspaceID: "ws", PaneID: "pane:1", TabID: &tab, Activity: activity, StatusSequence: &sequence}
}

// A Terminal Agent must notify once per real status change: a startup
// snapshot, a replayed sequence or an older event must not notify, and a
// completion that is followed by new work must not be delivered late.
func TestTerminalAgentNotifiesOncePerStatusChange(t *testing.T) {
	tracker := NewTerminalNotificationTracker()
	if _, notify := tracker.Observe(terminalSummary("done", 1), true, false); notify {
		t.Fatal("snapshot seeded state notified")
	}
	if _, notify := tracker.Observe(terminalSummary("working", 2), true, true); notify {
		t.Fatal("working notified")
	}
	done, notify := tracker.Observe(terminalSummary("done", 3), true, true)
	if !notify {
		t.Fatal("completion did not notify")
	}
	if _, notify := tracker.Observe(terminalSummary("done", 3), true, true); notify {
		t.Fatal("same status sequence notified twice")
	}
	if _, notify := tracker.Observe(terminalSummary("waiting-input", 2), true, true); notify {
		t.Fatal("older status notified")
	}
	if !tracker.Current(done) {
		t.Fatal("unchanged completion became stale")
	}
	tracker.Observe(terminalSummary("working", 4), true, true)
	if tracker.Current(done) {
		t.Fatal("delayed completion survived new work")
	}
	if _, notify := tracker.Observe(terminalSummary("waiting-permission", 5), true, true); !notify {
		t.Fatal("permission request did not notify")
	}
	workspace, tab, pane, ok := ParseTerminalNotificationTarget(done.ID)
	if !ok || workspace != "ws" || tab != "tab-1" || pane != "pane:1" {
		t.Fatalf("target = %q %q %q %v", workspace, tab, pane, ok)
	}
}
