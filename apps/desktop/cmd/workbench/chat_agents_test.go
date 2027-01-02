package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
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
	if got, _ := d.agentDoing(call(unknown)); got != d.tr.ToolRunningCommand() {
		t.Errorf("command: %q", got)
	}
	if got, _ := d.agentDoing(call(unknown, read)); !strings.HasSuffix(got, " SKILL.md") || strings.Contains(got, "zsh") {
		t.Errorf("reading command: %q", got)
	}
}

// A Chat that waits for Hearthmates calls them that, and counts neither those who are
// done nor its Agents' own Agents.
func TestWaitingNamesHearthmates(t *testing.T) {
	parent := "parent"
	agent := c.ChatAgent{Status: "running"}
	mate := c.ChatAgent{Status: "waiting", Profile: &c.AgentProfile{Name: "Blue"}}
	done, nested := mate, agent
	done.Status, nested.ParentAgentID = "completed", &parent
	for want, agents := range map[string][]c.ChatAgent{
		"等待 2 个伙伴":         {mate, mate, done, nested},
		"等待 1 个智能体":        {agent, done},
		"等待 1 个伙伴和 2 个智能体": {mate, agent, agent},
	} {
		if got := waitingLabel(i18n.Translator{Locale: "zh-CN"}, agents); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := (i18n.Translator{Locale: "en"}).ChatWaitingForBoth(1, 2); got != "Waiting for 1 Hearthmate and 2 agents" {
		t.Error(got)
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

// TestAgentsTabKeepsItsKind covers the two lists of a Chat's Agents: a saved Tab
// opens on the same one again, and a Hearthmate's own subagent stands unindented
// among the subagents.
func TestAgentsTabKeepsItsKind(t *testing.T) {
	mate, child := "mate", "child"
	agents := []c.ChatAgent{
		{ID: mate, Profile: &c.AgentProfile{Name: "Reviewer"}},
		{ID: child, ParentAgentID: &mate},
		{ID: "grandchild", ParentAgentID: &child},
	}
	if mates := agentsOfKind(agents, true); len(mates) != 1 || mates[0].ID != mate {
		t.Fatalf("Hearthmates: %+v", mates)
	}
	subagents := agentsOfKind(agents, false)
	if depths := agentDepths(subagents); len(subagents) != 2 || depths[child] != 0 || depths["grandchild"] != 1 {
		t.Fatalf("subagents: %+v, depths: %v", subagents, depths)
	}
	for _, hearthmates := range []bool{true, false} {
		data, err := json.Marshal(&c.SubagentTab{ViewTabBase: c.ViewTabBase{ID: uuid.NewString(), Kind: "subagent", Title: "Agents", Status: "ready", CreatedAt: "2026-12-30T00:00:00Z"}, WorktreeID: "w", ParentThreadID: "p", Hearthmates: hearthmates})
		if err != nil {
			t.Fatal(err)
		}
		tab, err := c.ParseViewTab(data)
		if err != nil {
			t.Fatal(err)
		}
		if saved, ok := tab.(*c.SubagentTab); !ok || saved.Hearthmates != hearthmates {
			t.Fatalf("saved Tab: %+v", tab)
		}
	}
}

// TestRefusedRoleStaysAsEdited covers a save that the Runtime refuses, such as for
// a model that is gone: what was typed stays and is saved again, while a list that
// changed in the settings file replaces it.
func TestRefusedRoleStaysAsEdited(t *testing.T) {
	saved := []c.AgentModel{{ID: "reviewer", Name: "Reviewer", Avatar: "stone", Model: c.ModelSelection{InstanceID: "codex", Model: "a"}}}
	var s agentModelsSettings
	s.show(saved, false)
	s.rows[0].Instructions = "Only report problems"
	edited, err := json.Marshal(s.list())
	if err != nil {
		t.Fatal(err)
	}
	s.shown = string(edited)
	s.show(saved, true)
	if s.shown != string(edited) {
		t.Fatal("the list on its way was dropped")
	}
	s.show(saved, false)
	if s.rows[0].Instructions == "" || s.shown == string(edited) {
		t.Fatalf("a refused save should keep the text and be tried again: %+v", s.rows[0])
	}
	// A second edit waits while the first is saved.
	first := s.list()
	s.rows[0].UseFor = "reviewing code"
	s.show(first, true)
	if s.rows[0].UseFor == "" {
		t.Fatal("the save before it took back a newer edit")
	}
	s.show([]c.AgentModel{{Name: "Editor", Model: saved[0].Model}}, false)
	if len(s.rows) != 1 || s.rows[0].Name != "Editor" {
		t.Fatalf("the settings file changed: %+v", s.rows[0])
	}
	// A new role gets its ID before it is saved, and the open page follows that ID
	// when the folders list the roles in another order.
	model := saved[0].Model
	s.add(c.AgentModel{Name: "Ada", Model: model})
	created := s.list()
	if len(created) != 2 || created[1].ID == "" || s.list()[1].ID != created[1].ID {
		t.Fatalf("the ID of a new role: %+v", created)
	}
	key := s.rows[1].key
	s.show([]c.AgentModel{created[1], {ID: "other", Name: "Eve", Model: model}, created[0]}, false)
	if s.rows[0].key != key || s.rows[1].key == key || s.rows[1].key == s.rows[2].key {
		t.Fatalf("rows after the order changed: %q, was %q", []string{s.rows[0].key, s.rows[1].key, s.rows[2].key}, key)
	}
}

// The user reads the Chat that a role works for, so what the role lacks shows there, and
// in no Chat that has nothing to do with it.
func TestChatShowsTheMcpItsHearthmateLacks(t *testing.T) {
	d, child, provider := &desktop{}, "child", "opencode"
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ManagedID: "own", ThreadID: child, Name: "ping", State: c.HearthmateMcpApproval, HearthmateID: "mate"})
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ManagedID: "shared", ProviderInstanceID: provider, Name: "web", State: c.HearthmateMcpFailed, HearthmateID: "mate"})
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ManagedID: "user", ThreadID: child, Name: "mine", State: "required"})
	parent := &c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "parent", ProviderInstanceID: &provider},
		Agents: []c.ChatAgent{{ID: child, ThreadID: &child, ProviderInstanceID: &provider, Profile: &c.AgentProfile{ID: "mate", Name: "Translator"}}}}
	if services, mates := d.chatMcpServices(parent); len(services) != 2 || mates["own"] != "Translator" || mates["shared"] != "Translator" {
		t.Fatalf("the Chat it works for shows %v %v", services, mates)
	}
	if services, _ := d.chatMcpServices(&c.ChatThreadSnapshot{Thread: c.ChatThread{ID: "other", ProviderInstanceID: &provider}}); len(services) != 0 {
		t.Fatalf("another Chat shows %v", services)
	}
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ManagedID: "own", State: c.HearthmateMcpReady})
	if services, _ := d.chatMcpServices(parent); len(services) != 1 {
		t.Fatalf("after the user allowed it: %v", services)
	}
}
