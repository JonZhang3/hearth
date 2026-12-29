package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/JonZhang3/hearth/apps/desktop/internal/app"
	md "github.com/JonZhang3/hearth/apps/desktop/internal/markdown"
	c "github.com/JonZhang3/hearth/internal/contracts"
	core "github.com/JonZhang3/hearth/internal/core"
	"github.com/yuin/goldmark/v2/ast"
)

// A Chat's title is free text and often holds code or emphasis marks. In a sent
// message it still reads as one reference, and the text around it as Markdown.
func TestChatTitleWithMarkdownStaysOneReference(t *testing.T) {
	const title = "修复 `main.go` 的 *崩溃* 𝑥 [1](x)"
	text := "Like @" + title + " but **bold**"
	start := core.UTF16Length("Like ")
	raw := core.ChatDocument{
		Contexts: []c.ChatFileContext{c.NewChatReference("ref", "thread", title)},
		Inline:   []core.ChatInline{{ContextID: "ref", Start: start, End: start + core.UTF16Length("@"+title)}},
	}.Encode()
	content, references, err := parseReferencedMarkdown(&md.Parser{}, text, raw, nil, false)
	if err != nil || len(content.parts) != 1 {
		t.Fatal(content, err)
	}
	var shown []string
	_ = ast.Walk(content.parts[0].doc.Root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if leaf, ok := node.(*ast.Text); ok && entering {
			markdownTextParts(content.parts[0], leaf, references, func(value string, ref *chatMarkdownReference) {
				if ref != nil {
					value = "<" + ref.context.ThreadID + ">"
				}
				shown = append(shown, value)
			})
		}
		return ast.WalkContinue, nil
	})
	if !slices.Equal(shown, []string{"Like ", "<thread>", " but ", "bold"}) {
		t.Fatalf("the message reads as %q", shown)
	}
}

// Text copied from one Composer into another keeps its references to Chats,
// plugins and agents, which any Worktree can use, but not those to files of the first one. A
// side Chat or an SSH Chat has neither, so there they become text.
func TestPastedChatReferencesFollowWhatTheAgentCanRead(t *testing.T) {
	const body = "@Login fix and @main.go @GitHub @Codex"
	clip, err := json.Marshal(composerClipboard{
		Text: body, Worktree: "first",
		Contexts: []c.ChatFileContext{c.NewChatReference("chat", "thread", "Login fix"), {ID: "file", Kind: "file", Label: "main.go", PathKind: "file"}, c.NewPluginReference("plugin", "github", "account", "GitHub"), c.NewAgentReference("agent", "codex", "gpt-max", "high", "Codex")},
		Inline:   []core.ChatInline{{ContextID: "chat", Start: 0, End: 10}, {ContextID: "file", Start: 15, End: 23}, {ContextID: "plugin", Start: 24, End: 31}, {ContextID: "agent", Start: 32, End: 38}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		worktree string
		chats    bool
		want     []string
	}{
		{"first", true, []string{"Login fix", "main.go", "GitHub", "Codex"}},
		{"second", true, []string{"Login fix", "GitHub", "Codex"}},
		{"first", false, []string{"main.go"}},
		{"second", false, nil},
	} {
		pasted := pastedReferences(clip, body, tc.worktree, tc.chats)
		var labels []string
		for _, span := range pasted.Inline {
			labels = append(labels, pasted.Context(span.ContextID).Label)
		}
		if !slices.Equal(labels, tc.want) {
			t.Errorf("pasted into %s, named references allowed %v: %v", tc.worktree, tc.chats, labels)
		}
	}
}

// Agents know the servers from Hearth by names of their own. The user sees the
// plugin instead, but an approval must show a command exactly as it would run.
func TestToolNamesOfPluginsInAChat(t *testing.T) {
	for name, want := range map[string]string{
		"hearth_github":               "GitHub",
		"hearth_supabase_acme_studio": "Supabase (acme studio)",
		"hearth_managed_docs":         "docs",
		"hearth_agents":               "hearth_agents",
		"hearth_supabaseish":          "hearth_supabaseish", // The user's own.
	} {
		if got := chatServerLabel(name); got != want {
			t.Errorf("%s is shown as %q, want %q", name, got, want)
		}
	}
	for details, want := range map[string]string{
		"mcp__hearth_github__get_me":       "GitHub: get_me",
		"hearth_supabase_list_tables\n*":   "Supabase: list_tables\n*",
		"rm -rf hearth_github":             "rm -rf hearth_github",
		"hearth_github_get_me --yes\nmore": "hearth_github_get_me --yes\nmore",
	} {
		if got := chatNamedToolLabel(details); got != want {
			t.Errorf("an approval of %q shows %q, want %q", details, got, want)
		}
	}
	for request, want := range map[string]string{
		`Allow the hearth_github MCP server to run tool "get_me"?`: `Allow the GitHub MCP server to run tool "get_me"?`, // Codex
		`hearth_supabase: list_tables {}`:                          `Supabase: list_tables {}`,                          // Antigravity
	} {
		if got := chatApprovalRequestLabel(request); got != want {
			t.Errorf("a request of %q shows %q, want %q", request, got, want)
		}
	}
}

// The menu names the model an agent would work with: the one last used with it,
// else the one Runtime chooses. A search offers others by their own names. An agent
// that can't work is left out, and so is a model that is gone.
func TestAgentsOfferedForAMessage(t *testing.T) {
	provider := func(id, name, status string, models ...c.ProviderModel) c.ChatConfigurationProvider {
		return c.ChatConfigurationProvider{InstanceID: id, Kind: id, DisplayName: name, Enabled: true, Snapshot: &c.ProviderSnapshot{Installed: true, Status: status, Models: models}}
	}
	entries := []c.ChatConfigurationProvider{
		provider("codex", "Codex", "ready", c.ProviderModel{ID: "gpt-mini", Name: "GPT Mini", ReasoningEfforts: []string{"low", "high"}}, c.ProviderModel{ID: "gpt-max", Name: "GPT Max", IsDefault: true}),
		provider("claude", "Claude Code", "ready", c.ProviderModel{ID: "opus", Name: "Opus", IsDefault: true}, c.ProviderModel{ID: "claude-haiku", Name: "Haiku"}),
		provider("pi", "Pi", "unauthenticated", c.ProviderModel{ID: "haiku", Name: "Haiku"}),
	}
	own := c.ModelSelection{InstanceID: "claude", Model: "claude-haiku"}
	type used = map[string]app.AgentModelPreference
	for _, tc := range []struct {
		recent    used
		preferred *c.ModelSelection
		query     string
		want      []string
	}{
		{nil, nil, "", []string{"codex gpt-max", "claude claude-haiku"}},
		{used{"codex": {ModelID: "gpt-mini", ReasoningEffort: "high"}, "claude": {ModelID: "opus"}}, nil, "", []string{"codex gpt-mini recent high", "claude opus recent"}},
		{used{"codex": {ModelID: "gpt-mini", ReasoningEffort: "gone"}, "claude": {ModelID: "gone", ReasoningEffort: "high"}}, nil, "", []string{"codex gpt-mini recent", "claude claude-haiku"}},
		{nil, &c.ModelSelection{InstanceID: "codex", Model: "gpt-mini"}, "co", []string{"codex gpt-mini"}},
		{nil, &c.ModelSelection{InstanceID: "claude", Model: "opus"}, "claude", []string{"claude claude-haiku"}},
		{nil, nil, "hai", []string{"claude claude-haiku named"}},
		{nil, nil, "ai", nil},
		{nil, nil, "max", []string{"codex gpt-max named"}},
	} {
		var got []string
		for _, agent := range matchingAgents(entries, tc.recent, own, tc.preferred, tc.query) {
			name := agent.entry.InstanceID + " " + agent.model.ID
			if agent.named {
				name += " named"
			}
			if agent.recent {
				name += " recent"
			}
			name = strings.TrimSpace(name + " " + agent.effort)
			got = append(got, name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("@%s offers %q, want %q", tc.query, got, tc.want)
		}
	}
}

// Names of agents and models have spaces, which end any other search of the menu.
// What follows them searches the open step, until they are changed or left.
func TestStepOfAnAgentFollowsTheText(t *testing.T) {
	step := composerAgentStep{agent: composerAgent{entry: c.ChatConfigurationProvider{DisplayName: "Claude Code"}}}
	for _, tc := range []struct {
		text  string
		caret int
		query string
		open  bool
	}{
		{"ask @Claude Code ", 17, "", true},
		{"ask @Claude Code opus 5 now", 23, "opus 5", true},
		{"ask @Claude Code", 16, "", false},
		{"ask @Claude Code opus", 8, "", false},
		{"ask @Claude Cod opus", 20, "", false},
		{"ask @Claude Code \nopus", 22, "", false},
	} {
		state := chatComposerMenuState{opened: true, trigger: '@', start: 4, steps: []composerAgentStep{step}}
		if open := state.followStep([]rune(tc.text), tc.caret, tc.caret); open != tc.open || state.opened != tc.open || state.query != tc.query {
			t.Errorf("%q with the caret at %d: open %v, searched for %q", tc.text, tc.caret, state.opened, state.query)
		}
	}
}
