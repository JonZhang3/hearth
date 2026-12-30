package main

import (
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A finished Turn folds its Agents' rows behind its header, which shows who they
// were. A failed one stays in view. The Provider's own calls that started them have no
// row, and the summary has one only for images that the reply leaves out.
func TestFinishedTurnFoldsItsAgents(t *testing.T) {
	now := "2026-01-01T00:00:00Z"
	task := func(id, status string) c.ChatActivity {
		return c.ChatActivity{ID: id, TurnID: "turn", Ordinal: 2, EventType: "chat.agent.execution", Status: "done", Payload: map[string]any{"runId": "call-" + id, "agent": map[string]any{"id": id, "status": status}}}
	}
	image := map[string]any{"id": "good", "status": "completed", "run": map[string]any{"images": []any{map[string]any{"id": "image"}}}}
	for reply, want := range map[string]string{
		"Saved to assets/moon.png.":         "folded(good) bad summary reply",
		"Here it is.\n\n![Moon](/copy.png)": "folded(good) bad reply",
		"":                                  "good bad",
	} {
		snapshot := &c.ChatThreadSnapshot{
			Thread: c.ChatThread{Status: "idle", LatestTurn: &c.ChatLatestTurn{TurnID: "turn", State: "done", RequestedAt: now, CompletedAt: &now}},
			Messages: []c.ChatMessage{
				{ID: "question", TurnID: "turn", Ordinal: 1, Role: "user", Content: "Draw a moon", Status: "done"},
				{ID: "reply", TurnID: "turn", Ordinal: 3, Role: "assistant", Stream: "assistant", Content: reply, Status: "done"},
			},
			Activities: []c.ChatActivity{
				{ID: "call", TurnID: "turn", Ordinal: 2, Kind: "tool", Status: "done", ToolCallID: "call-good", Tool: &c.ChatToolPresentation{Action: "agent"}},
				task("good", "completed"), task("bad", "failed"),
				{ID: "summary", TurnID: "turn", Ordinal: 4, EventType: "chat.agent.summary", Status: "done", Payload: map[string]any{"executions": []any{map[string]any{"agent": image}}}},
			},
		}
		folded := 1
		if reply == "" { // Without a reply nothing folds.
			snapshot.Messages, folded = snapshot.Messages[:1], 0
		}
		var shown []string
		header := 0
		for _, row := range projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false) {
			switch {
			case row.kind == "worked":
				header = len((&chatView{snapshot: snapshot}).foldedAgents(row.members))
			case row.kind == "folded":
				for _, member := range row.members {
					shown = append(shown, "folded("+member.entry.activity.ID+")")
				}
			case row.entry != nil && row.entry.activity != nil:
				shown = append(shown, row.entry.activity.ID)
			case row.entry != nil && row.entry.message.Role == "assistant":
				shown = append(shown, row.entry.message.ID)
			}
		}
		if got := strings.Join(shown, " "); got != want || header != folded {
			t.Errorf("%q: %q with %d Agents in the header, want %q with %d", reply, got, header, want, folded)
		}
	}
}

// An Agent's row says what a command does and never shows its text.
func TestAgentRowKeepsCommandsOut(t *testing.T) {
	d := &desktop{tr: i18n.Translator{Locale: "en"}}
	command := "/bin/zsh -lc 'cat /skills/imagegen/SKILL.md; ls -ld /tmp'"
	call := func(steps ...any) c.ChatActivity {
		return c.ChatActivity{Kind: "tool", Status: "running", Payload: map[string]any{"type": "commandExecution", "command": command, "commandActions": steps}}
	}
	unknown := map[string]any{"type": "unknown", "command": command}
	read := map[string]any{"type": "read", "command": command, "name": "SKILL.md", "path": "/skills/imagegen/SKILL.md"}
	if got := d.agentDoing(call(unknown)); got != d.tr.ToolRunningCommand() {
		t.Errorf("command: %q", got)
	}
	if got := d.agentDoing(call(unknown, read)); !strings.HasSuffix(got, " SKILL.md") || strings.Contains(got, "zsh") {
		t.Errorf("reading command: %q", got)
	}
}

// A child's transcript shows a command that waits for approval or still runs as
// such, and never as one whose outcome is unknown.
func TestAgentTranscriptShowsLiveCommands(t *testing.T) {
	turn := "turn"
	command := &c.ChatActivity{ID: "command", TurnID: turn, ItemID: "call", Kind: "tool", Status: "running", Payload: map[string]any{"type": "commandExecution"}}
	approval := &c.ChatActivity{ID: "approval", TurnID: turn, ItemID: "call", Kind: "approval", Status: "pending"}
	for _, agent := range []c.ChatAgent{
		{ID: "managed", Kind: "managed", Status: "waiting", Run: &c.ChatAgentRun{TurnID: turn}},
		{ID: "provider", Kind: "provider", Status: "running", OriginTurnID: &turn},
	} {
		pane := &agentPane{detail: &c.ChatAgentDetail{Agent: agent}, rows: []agentRow{{activity: command}, {activity: approval}}}
		pane.present()
		snapshot := pane.view.snapshot
		found := false
		for _, row := range projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false) {
			for _, member := range row.members {
				found = found || member.toolLive && member.waiting == "approval"
			}
		}
		if !found {
			t.Errorf("%s: the command does not wait for approval", agent.ID)
		}
	}
}
