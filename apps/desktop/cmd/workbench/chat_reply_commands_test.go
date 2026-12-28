package main

import (
	"testing"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// The reply to a command's result says which command it answers: the result
// stands below the Turn's header, right above the reply. Other input the Runtime writes, such as a
// sub-agent's result, stays out of it.
func TestCommandResultStandsAboveItsReply(t *testing.T) {
	system := func(payload any) string {
		content, err := c.FormatChatSystemMessage(payload)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	const at = "2026-01-01T00:00:00Z"
	message := func(id, role, source, content string, ordinal int) c.ChatMessage {
		return c.ChatMessage{ID: id, Role: role, Source: source, Stream: "assistant", Content: content, LogicalTurnID: "turn", Ordinal: ordinal, Status: "done", CreatedAt: at, UpdatedAt: at}
	}
	done := at
	snapshot := &c.ChatThreadSnapshot{Thread: c.ChatThread{Status: "idle", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "done", RequestedAt: at, StartedAt: &done, CompletedAt: &done}}, Messages: []c.ChatMessage{
		message("agent", "user", "agent-notification", system(map[string]string{"kind": "agent-notification"}), 1),
		message("result", "user", "agent-notification", system(c.CommandResult{Kind: c.CommandResultKind, Command: "make test", ExitCode: 2}), 2),
		message("reply", "assistant", "provider", "One test fails.", 3),
	}}
	rows := projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false)
	if len(rows) != 3 || rows[0].kind != "worked" || rows[2].entry.message.ID != "reply" {
		t.Fatalf("the timeline shows other rows: %+v", rows)
	}
	if result, ok := rows[1].entry.commandResult(); !ok || result.Command != "make test" || result.ExitCode != 2 {
		t.Fatalf("the reply does not say which command it answers: %+v", rows[1].entry.message)
	}
}
