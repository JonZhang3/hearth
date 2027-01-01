package app

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A remote host ends a Chat as inactive, and says so more than once.
func TestChatOnARemoteHostNotifiesWhenItIsDone(t *testing.T) {
	tracker, sequence, tab := NewChatNotificationTracker(), int64(0), "tab"
	observe := func(activity string, active bool, tab *string) (ChatNotificationTransition, bool) {
		sequence++
		at := sequence
		return tracker.ObserveSummary(c.ChatSummary{Kind: "chat", ThreadID: "chat", WorktreeID: "worktree", TabID: tab, Activity: activity, Sequence: &at}, active, true)
	}
	if _, notify := observe("done", false, &tab); notify {
		t.Fatal("a Chat notifies that was never seen at work")
	}
	observe("working", true, &tab)
	if _, notify := observe("waiting-permission", true, &tab); !notify {
		t.Fatal("a question on a remote host does not notify")
	}
	observe("working", true, &tab)
	observed, notify := observe("done", false, &tab)
	if !notify {
		t.Fatal("a turn done on a remote host does not notify")
	}
	if _, notify := observe("done", false, &tab); notify {
		t.Fatal("one turn notifies twice")
	}
	if _, current := tracker.Current(observed); !current {
		t.Fatal("the notification is withdrawn before it shows")
	}
	observe("working", true, &tab)
	if _, notify := observe("interrupted", false, &tab); notify {
		t.Fatal("a stopped turn notifies")
	}
	observe("working", true, &tab)
	if _, notify := observe("done", false, nil); notify {
		t.Fatal("a Chat without a Tab here notifies")
	}
}
