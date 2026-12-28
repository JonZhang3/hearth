package main

import (
	"encoding/json"
	"slices"
	"testing"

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
		Contexts: []c.ChatFileContext{c.NewChatReference("chat", "thread", "Login fix"), {ID: "file", Kind: "file", Label: "main.go", PathKind: "file"}, c.NewPluginReference("plugin", "github", "account", "GitHub"), c.NewAgentReference("agent", "codex", "", "Codex")},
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

// The menu names the model an agent would work with, which Runtime chooses, and
// offers other models only by their own names. An agent that can't work is left out.
func TestAgentsOfferedForAMessage(t *testing.T) {
	provider := func(id, name, status string, models ...c.ProviderModel) c.ChatConfigurationProvider {
		return c.ChatConfigurationProvider{InstanceID: id, Kind: id, DisplayName: name, Enabled: true, Snapshot: &c.ProviderSnapshot{Installed: true, Status: status, Models: models}}
	}
	entries := []c.ChatConfigurationProvider{
		provider("codex", "Codex", "ready", c.ProviderModel{ID: "gpt-mini", Name: "GPT Mini"}, c.ProviderModel{ID: "gpt-max", Name: "GPT Max", IsDefault: true}),
		provider("claude", "Claude Code", "ready", c.ProviderModel{ID: "opus", Name: "Opus", IsDefault: true}, c.ProviderModel{ID: "claude-haiku", Name: "Haiku"}),
		provider("pi", "Pi", "unauthenticated", c.ProviderModel{ID: "haiku", Name: "Haiku"}),
	}
	own := c.ModelSelection{InstanceID: "claude", Model: "claude-haiku"}
	for _, tc := range []struct {
		preferred *c.ModelSelection
		query     string
		want      []string
	}{
		{nil, "", []string{"codex gpt-max", "claude claude-haiku"}},
		{&c.ModelSelection{InstanceID: "codex", Model: "gpt-mini"}, "co", []string{"codex gpt-mini"}},
		{&c.ModelSelection{InstanceID: "claude", Model: "opus"}, "claude", []string{"claude claude-haiku", "claude claude-haiku named"}},
		{nil, "hai", []string{"claude claude-haiku named"}},
		{nil, "ai", nil},
		{nil, "max", []string{"codex gpt-max named"}},
	} {
		var got []string
		for _, agent := range matchingAgents(entries, own, tc.preferred, tc.query) {
			name := agent.entry.InstanceID + " " + agent.model.ID
			if agent.named {
				name += " named"
			}
			got = append(got, name)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("@%s offers %q, want %q", tc.query, got, tc.want)
		}
	}
}
