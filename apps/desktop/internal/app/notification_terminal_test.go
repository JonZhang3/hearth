package app

import (
	"slices"
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A pane that finishes while another works must still notify, and only once.
func TestTerminalNotificationTrackerFollowsEachPane(t *testing.T) {
	t.Parallel()
	tracker, tab := NewTerminalNotificationTracker(), "tab"
	observe := func(panes ...c.TerminalAgentPane) []string {
		var notified []string
		for _, transition := range tracker.Observe(c.ChatSummary{Kind: "terminal", WorktreeID: "worktree", TabID: &tab, AgentPanes: panes}, true, true) {
			notified = append(notified, transition.PaneID+":"+transition.Activity)
		}
		return notified
	}
	pane := func(id, activity string, sequence int64) c.TerminalAgentPane {
		return c.TerminalAgentPane{PaneID: id, Activity: activity, StatusSequence: sequence, ProviderKind: "codex"}
	}
	for _, step := range []struct {
		panes []c.TerminalAgentPane
		want  []string
	}{
		{[]c.TerminalAgentPane{pane("a", "working", 1)}, nil},
		{[]c.TerminalAgentPane{pane("a", "working", 1), pane("b", "working", 2)}, nil},
		{[]c.TerminalAgentPane{pane("a", "done", 3), pane("b", "working", 2)}, []string{"a:done"}},
		{[]c.TerminalAgentPane{pane("a", "done", 3), pane("b", "done", 4)}, []string{"b:done"}},
		{[]c.TerminalAgentPane{pane("a", "done", 3)}, nil},
	} {
		if got := observe(step.panes...); !slices.Equal(got, step.want) {
			t.Fatalf("panes %+v notified %q, want %q", step.panes, got, step.want)
		}
	}
}
