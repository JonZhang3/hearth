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
