package main

import (
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

// An Agent's image shows once: in the reply, or as a thumbnail in the summary of
// a Turn whose reply leaves it out.
func TestAgentSummaryLeavesImagesToTheReply(t *testing.T) {
	summary := c.ChatActivity{TurnID: "turn", EventType: "chat.agent.summary"}
	agents := []c.ChatAgent{{ID: "agent", Run: &c.ChatAgentRun{Images: []c.ChatActivity{{ID: "image"}}}}}
	for reply, want := range map[string]int{
		"Saved to assets/moon.png.":         1,
		"Here it is.\n\n![Moon](/copy.png)": 0,
	} {
		view := &chatView{snapshot: &c.ChatThreadSnapshot{Messages: []c.ChatMessage{
			{TurnID: "earlier", Role: "assistant", Content: "![Other](/other.png)"},
			{TurnID: "turn", Role: "assistant", Content: reply},
		}}}
		if got := len(agentSummaryPictures(view, summary, agents)); got != want {
			t.Errorf("%q: %d thumbnails, want %d", reply, got, want)
		}
	}
}

// A finished Turn shows each task once: in its summary, or in a row of its own if
// the Agent went on with another task in the same Turn. Before the summary is there,
// every task has its row. The Provider's own calls that started the tasks have none.
func TestFinishedTurnShowsEachAgentTaskOnce(t *testing.T) {
	task := func(id, agent string, round int) c.ChatActivity {
		return c.ChatActivity{ID: id, TurnID: "turn", EventType: "chat.agent.execution", Payload: map[string]any{"runId": "call-" + id, "round": round, "agent": map[string]any{"id": agent}}}
	}
	call := c.ChatActivity{ID: "call", TurnID: "turn", Kind: "tool", Status: "done", ToolCallID: "call-other", Tool: &c.ChatToolPresentation{Action: "agent"}}
	snapshot := &c.ChatThreadSnapshot{Activities: []c.ChatActivity{call, task("first", "a", 1), task("second", "a", 2), task("other", "b", 1)}}
	shown := func() string {
		var ids []string
		for _, row := range projectChatTurnRows(snapshot, chatTimelineEntries(snapshot), false) {
			ids = append(ids, row.entry.activity.ID)
		}
		return strings.Join(ids, " ")
	}
	if got := shown(); got != "first second other" {
		t.Errorf("before the summary: %s", got)
	}
	snapshot.Activities = append(snapshot.Activities, c.ChatActivity{ID: "summary", TurnID: "turn", EventType: "chat.agent.summary", Payload: map[string]any{"executions": []any{
		map[string]any{"round": 2, "agent": map[string]any{"id": "a"}}, map[string]any{"round": 1, "agent": map[string]any{"id": "b"}},
	}}})
	if got := shown(); got != "first summary" {
		t.Errorf("with the summary: %s", got)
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
