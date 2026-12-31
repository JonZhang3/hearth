package main

import (
	"testing"
	"time"

	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	n "github.com/egoist/mygo/ui"
)

// The ring of an Agent that finishes goes away by itself, with nothing else that
// has the window built again. One that finished before has none.
func TestAgentRingEnds(t *testing.T) {
	d, status := &desktop{theme: u.NewTheme(false, nil)}, "running"
	w := n.NewTester(func(ctx *n.Context) { d.agentRingedAvatar(ctx, agentFace{kind: "claude"}, status) }, 100, 100)
	ring := func() bool {
		_, found := w.AccessByRole(n.RoleImage, d.agentStatusLabel("completed"))
		return found
	}
	w.Frame()
	status = "completed"
	w.Frame()
	if !ring() {
		t.Fatal("a finished Agent's ring is gone at once")
	}
	w.Advance(agentRingDoneHold + agentRingDoneFade + 100*time.Millisecond)
	if ring() {
		t.Error("the ring stays after it faded")
	}
}
