package main

import (
	"encoding/json"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
)

// The keys choose on the card of a plan only while nothing is written there, and a way
// that can't work is not offered: an agent out of quota, or one that is gone.
func TestPlanCardKeys(t *testing.T) {
	claude, opus := "claude", "opus"
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}, preferences: &app.PreferenceStore{}, window: &mygo.Window{},
		data: &app.ActivatedProjects{Projects: []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "worktree"}}}}}}
	d.chat.catalog = []c.ChatConfigurationProvider{
		{InstanceID: "off", Kind: "codex", DisplayName: "Off", Snapshot: &c.ProviderSnapshot{Installed: true, Status: "unavailable"}},
		{InstanceID: claude, Kind: claude, DisplayName: "Claude Code", Enabled: true, Snapshot: &c.ProviderSnapshot{Installed: true, Status: "ready", Models: []c.ProviderModel{{ID: opus, Name: "Opus", IsDefault: true}, {ID: "sonnet", Name: "Sonnet"}}}},
	}
	thread := c.ChatThread{ID: "thread", WorktreeID: "worktree", Status: "idle", ProviderInstanceID: &claude, ModelID: &opus}
	view := &chatView{worktreeID: "worktree", snapshot: &c.ChatThreadSnapshot{Thread: thread, ActivePlan: &c.ChatMessage{ID: "plan"}}, draft: app.NewChatDraftOwner(nil, thread)}
	request := c.ChatPlanRequest{ID: "request", MessageID: "plan"}
	view.snapshot.Thread.PendingPlanRequest, _ = json.Marshal(request)
	w := n.NewTester(func(ctx *n.Context) {
		d.chatPlanDecision(ctx, view, &c.ChatActivity{RequestID: request.ID}, true, view.planChoice.request == "")
	}, 600, 420)
	press := func(key n.Key) {
		w.Key(0, key)
		w.Frame()
	}
	w.Frame()
	press(n.KeyDown)
	press(n.KeyDown)
	if state := view.planChoice; state.cursor != 2 || state.page != planPageOptions {
		t.Fatalf("the arrows don't move through the options: %+v", state)
	}
	// Opened without the client, the list has the agents alone.
	d.showPlanPage(view, planPageAgents, 0)
	w.Frame()
	press(n.KeyTab)
	if state := view.planChoice; state.page != planPageModels || state.agent.entry.InstanceID != claude {
		t.Fatalf("Tab doesn't open the models of the agent that works: %+v", state)
	}
	press(n.KeyEscape)
	press(n.KeyEscape)
	if state := view.planChoice; state.page != planPageOptions || state.cursor != 2 {
		t.Fatalf("Escape doesn't lead back: %+v", state)
	}
	w.Type("no 1")
	w.Frame()
	press(n.KeyUp)
	if view.input != "no 1" || view.planChoice.page != planPageOptions || view.planChoice.cursor != 2 {
		t.Fatalf("what the user writes should stay text: %q %+v", view.input, view.planChoice)
	}

	first := func(unfinished c.ChatUnfinishedPlan) string {
		request.Unfinished = &unfinished
		return d.planOptions(view, request)[0].id
	}
	limited, stopped := c.ChatUnfinishedPlan{AgentID: "child", Agent: "Codex", Started: true, UsageLimit: true}, c.ChatUnfinishedPlan{AgentID: "child", Agent: "Codex", Started: true}
	if got := first(stopped); got != "agents" {
		t.Fatalf("an agent that is gone can't go on: %s", got)
	}
	view.snapshot.Agents = []c.ChatAgent{{ID: "child", ProviderInstanceID: &claude}}
	if got := first(stopped); got != "continue" {
		t.Fatalf("the agent should be able to go on: %s", got)
	}
	if got := first(limited); got != "agents" {
		t.Fatalf("an agent out of quota can't go on: %s", got)
	}
}
