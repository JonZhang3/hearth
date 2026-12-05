package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/i18n"
	u "github.com/JonZhang3/hearth/apps/desktop/internal/ui"
	c "github.com/JonZhang3/hearth/internal/contracts"
	n "github.com/egoist/mygo/ui"
)

func TestMcpTabsEditorFlow(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".hearth-dev")
	d := &desktop{dataRoot: root, theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	d.settings.mcp.providers = []c.ProviderSettingsEntry{
		{Config: c.ProviderSettingsConfig{InstanceID: "claude", Kind: "claude", DisplayName: "Claude Code"}},
		{Config: c.ProviderSettingsConfig{InstanceID: "opencode", Kind: "opencode", DisplayName: "OpenCode"}},
	}
	var e *mcpSettingsEditor
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		if e == nil {
			e = d.beginMcpEditor(ctx)
			e.selected = []string{"claude"}
			e.err = "previous validation error"
		}
		n.Column(ctx).FillWidth().Gap(16).Children(func() { d.mcpEditorFields(ctx, e) })
	}, 620, 930)
	click := func(name string) {
		t.Helper()
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	clickField := func(label string) {
		t.Helper()
		field, ok := view.AccessByRole(n.RoleTextField, label)
		if !ok {
			t.Fatalf("missing field %q", label)
		}
		x, y := field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2
		view.Press(x, y)
		view.Release(x, y)
	}
	checkTab := func(label string) {
		t.Helper()
		if _, ok := view.AccessByRole(n.RoleTab, label); !ok {
			t.Fatalf("missing accessible tab %q", label)
		}
	}
	checkManagementHidden := func(scenario string) {
		t.Helper()
		if _, present := view.AccessByRole(n.RoleTab, d.tr.SettingsMcpManaged()); present {
			t.Fatalf("%s allows choosing HTTP authorization", scenario)
		}
	}

	checkTab(d.tr.SettingsMcpForm())
	checkTab(d.tr.SettingsMcpJson())
	checkTab("stdio")
	checkTab("HTTP")
	checkManagementHidden("stdio form")
	if _, ok := view.AccessByRole(n.RoleTextField, d.tr.SettingsMcpCwd()); ok {
		t.Fatal("Claude Code alone exposed an unsupported working directory")
	}
	e.selected = append(e.selected, "opencode")
	view.Frame()
	if field, ok := view.AccessByRole(n.RoleTextField, d.tr.SettingsMcpCwd()); !ok || field.Placeholder != filepath.Join(root, "mcps") {
		t.Fatal("mixed selection did not show the application's default working directory")
	}
	clickField(d.tr.SettingsMcpName())
	view.Type("draft-server")
	clickField(d.tr.SettingsMcpCommand())
	view.Type("npx")
	click("stdio")
	view.Key(0, n.KeyRight)
	if e.transport != "http" || e.err != "" {
		t.Fatalf("HTTP selection did not reach the form, transport=%q err=%q", e.transport, e.err)
	}
	checkTab(d.tr.SettingsMcpManaged())
	checkTab(d.tr.SettingsMcpNative())
	if _, present := view.AccessByRole(n.RoleButton, d.tr.SettingsMcpOauthAdvanced()); e.management != "native" || present {
		t.Fatal("new HTTP configuration must default to native")
	}
	e.saving = true
	view.Frame()
	_ = view.Click(d.tr.SettingsMcpManaged())
	if e.management != "native" {
		t.Fatal("saving allowed the management mode to change")
	}
	e.saving = false
	view.Frame()
	click(d.tr.SettingsMcpManaged())
	if _, present := view.AccessByRole(n.RoleButton, d.tr.SettingsMcpOauthAdvanced()); e.management != "hearth" || present {
		t.Fatal("adding a managed server must not expose OAuth client configuration")
	}
	clickField(d.tr.SettingsMcpEndpoint())
	view.Type("https://example.com/mcp")
	click(d.tr.SettingsMcpJson())
	if e.mode != "json" || e.name != "draft-server" {
		t.Fatalf("JSON switch mode=%q name=%q", e.mode, e.name)
	}
	checkManagementHidden("empty JSON after switching from HTTP")
	e.jsonText = `{"type":"local","command":["node","server.js"],"cwd":"~/workspace"}`
	if _, imported, code := e.configuration(); code != "" || imported.Cwd != "~/workspace" {
		t.Fatalf("OpenCode JSON lost the working directory: %s, %q", code, imported.Cwd)
	}
	view.Frame()
	checkManagementHidden("stdio JSON")
	e.jsonText = `{"mcpServers":{"docs":{"url":"https://example.com/mcp"}}}`
	view.Frame()
	checkTab(d.tr.SettingsMcpNative())
	checkTab(d.tr.SettingsMcpManaged())
	e.jsonText = `{"mcpServers":`
	view.Frame()
	checkManagementHidden("incomplete JSON")
	click(d.tr.SettingsMcpForm())
	if e.mode != "form" || e.transport != "http" || e.url != "https://example.com/mcp" {
		t.Fatalf("returning to the form: mode=%q transport=%q url=%q", e.mode, e.transport, e.url)
	}
	click("stdio")
	cfg, ok := e.formConfig()
	if !ok || cfg.Type != "stdio" || cfg.Command != "npx" {
		t.Fatalf("switching back lost the stdio command")
	}
	clickField(d.tr.SettingsMcpName())
	view.Command("undo")
	if e.name != "" {
		t.Fatal("switching modes discarded the name field undo history")
	}
	e.saving = true
	view.Frame()
	_ = view.Click("HTTP")
	_ = view.Click(d.tr.SettingsMcpJson())
	if e.mode != "form" || e.transport != "stdio" {
		t.Fatal("saving allowed the tab to change")
	}
}

// While ordinary OAuth discovery or login is running, the user must not be
// asked for credentials belonging to a separately registered OAuth app.
func TestMcpLoginPromptsOnlyForPreregisteredClients(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	s := &d.settings.mcp
	s.authStates = map[string]string{"docs": "client_required"}
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.mcpOAuthDialog(ctx)
	}, 620, 660)
	check := func(want bool) {
		t.Helper()
		view.Frame()
		view.Advance(250 * time.Millisecond)
		_, shown := view.AccessByRole(n.RoleTextField, "Client ID")
		if shown != want {
			t.Fatalf("preregistration form shown=%t, want %t", shown, want)
		}
	}
	check(false)
	s.authStates["docs"] = "authorizing"
	s.oauthPrompt = mcpOAuthPrompt{id: "docs", name: "Docs"}
	check(false)
	s.authStates["docs"] = "client_required"
	check(true)
	s.authStates["docs"] = "authorized"
	check(false)
}

func TestMcpChatConnectOpensRequiredOAuthApp(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	d.settings.mcp.authStates = map[string]string{"docs": "client_required"}
	notice := c.McpAuthorizationResult{ThreadID: "affected-chat", ManagedID: "docs", Name: "Docs", State: "required"}
	d.applyChatMcpAuthorization(notice)

	thread := c.ChatThread{ID: "other-chat"}
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		if d.settings.open {
			d.mcpOAuthDialog(ctx)
		} else {
			d.chatMcpAuthNotices(ctx, thread)
		}
	}, 620, 820)
	connect := d.tr.SettingsMcpAuthorize()
	if _, present := view.AccessByRole(n.RoleButton, connect); present {
		t.Fatal("a different Chat offers to authorize the failed MCP")
	}
	thread.ID = notice.ThreadID
	view.Frame()
	if err := view.Click(connect); err != nil {
		t.Fatal(err)
	}
	view.Advance(250 * time.Millisecond)
	if !d.settings.open || d.settings.section != "mcp" || d.settings.mcp.oauthPrompt.id != notice.ManagedID {
		t.Fatal("Connect did not open MCP settings for the requested service")
	}
	if _, present := view.AccessByRole(n.RoleTextField, "Client ID"); !present {
		t.Fatal("Connect requires an extra action before showing the required client form")
	}
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ManagedID: "docs", State: "authorized"})
	d.settings.open = false
	view.Frame()
	if _, present := view.AccessByRole(n.RoleButton, connect); present {
		t.Fatal("the Chat still asks the user to connect an authorized MCP")
	}
}

func TestMcpChatDismissOnlyHidesThatNoticeInThatChat(t *testing.T) {
	d := &desktop{theme: u.NewTheme(false, nil), tr: i18n.Translator{Locale: "en"}}
	provider := "opencode"
	thread := c.ChatThread{ID: "first-chat", ProviderInstanceID: &provider}
	shared := c.McpAuthorizationResult{ProviderInstanceID: provider, ManagedID: "docs", Name: "Docs", State: "required"}
	d.applyChatMcpAuthorization(shared)
	d.applyChatMcpAuthorization(c.McpAuthorizationResult{ThreadID: thread.ID, ManagedID: "search", Name: "Search", State: "required"})
	view := n.NewTester(func(ctx *n.Context) {
		d.theme.Apply(ctx)
		d.chatMcpAuthNotices(ctx, thread)
	}, 620, 300)
	if err := view.Click(d.tr.CommonClose()); err != nil {
		t.Fatal(err)
	}
	d.applyChatMcpAuthorization(shared)
	view.Frame()
	if _, present := view.Find(d.tr.SettingsMcpAuthNeeded("Docs")); present {
		t.Fatal("a repeated authorization challenge reopened the dismissed notice")
	}
	if _, present := view.Find(d.tr.SettingsMcpAuthNeeded("Search")); !present || d.settings.open {
		t.Fatal("dismissing Docs hid another notice or opened settings")
	}
	thread.ID = "second-chat"
	view.Frame()
	if _, present := view.Find(d.tr.SettingsMcpAuthNeeded("Docs")); !present {
		t.Fatal("closing a shared Provider notice affected another Chat")
	}
}
