package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// claudeServer is one entry of the MCP configuration a launch gives Claude.
type claudeServer struct {
	URL     string
	Headers map[string]string
}

// claudeLaunchServers reads the servers Hearth adds to a Claude launch, by
// name, and the file each configuration came from.
func claudeLaunchServers(t *testing.T, args []string) (map[string]claudeServer, []string) {
	t.Helper()
	servers, files := map[string]claudeServer{}, []string{}
	for i, arg := range args {
		if arg != "--mcp-config" || strings.HasPrefix(args[i+1], "{") {
			continue
		}
		raw, err := os.ReadFile(args[i+1])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &struct {
			MCPServers *map[string]claudeServer `json:"mcpServers"`
		}{&servers}); err != nil {
			t.Fatal(err)
		}
		files = append(files, args[i+1])
	}
	return servers, files
}

// callAgentServer sends one tool call as an agent would and returns the HTTP
// status and the answer. edit may change the request first.
func callAgentServer(t *testing.T, server claudeServer, tool string, edit func(*http.Request)) (int, string) {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, tool)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, strings.NewReader(body))
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range server.Headers {
		request.Header.Set(name, value)
	}
	if edit != nil {
		edit(request)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Error(err)
		return 0, ""
	}
	defer func() { _ = response.Body.Close() }()
	answer, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(answer)
}

// All Chats reach their tools on one port. A Chat's credentials must open only
// its own tools, and when it ends its running calls stop at once while another
// Chat's call goes on.
func TestChatsOnOnePortKeepTheirToolsApart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	service := &ChatService{browserHost: noBrowser, live: map[string]*chatExecution{}}
	t.Cleanup(service.toolServer.close)
	type chat struct {
		launch  mcpLaunch
		browser claudeServer
		calls   chan c.BrowserAgentRequest // Each call the desktop's browser got.
		ended   chan struct{}              // Closed when a call is canceled.
		finish  chan struct{}              // Lets a call finish.
	}
	open := func(id string) chat {
		opened := chat{calls: make(chan c.BrowserAgentRequest, 1), ended: make(chan struct{}), finish: make(chan struct{})}
		service.live[id] = &chatExecution{browserContext: t.Context(), browserRoute: func(ctx context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
			opened.calls <- request
			select {
			case <-ctx.Done():
				close(opened.ended)
				return c.BrowserAgentResult{Error: "canceled"}
			case <-opened.finish:
				return c.BrowserAgentResult{Text: "tabs of " + request.Owner}
			}
		}}
		launch, err := service.prepareAgentLaunch(t.Context(), c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude"}, home, map[string]string{"HOME": home}, nil, c.ChatThread{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		servers, _ := claudeLaunchServers(t, launch.arguments)
		opened.launch, opened.browser = launch, servers[c.HearthBrowserMCPServer]
		return opened
	}
	first, second := open("first"), open("second")

	address, err := url.Parse(first.browser.URL)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := url.Parse(second.browser.URL); err != nil || other.Host != address.Host {
		t.Fatalf("two Chats use two ports: %s and %s", first.browser.URL, second.browser.URL)
	}
	for name, edit := range map[string]func(*http.Request){
		"another Chat's secret": func(r *http.Request) { r.Header.Set("Authorization", second.browser.Headers["Authorization"]) },
		"no secret":             func(r *http.Request) { r.Header.Del("Authorization") },
		"a web page":            func(r *http.Request) { r.Header.Set("Origin", "http://"+address.Host) },
		"a rebound host name":   func(r *http.Request) { r.Host = "example.com:" + address.Port() },
	} {
		if status, _ := callAgentServer(t, first.browser, "browser_tabs", edit); status != http.StatusNotFound && status != http.StatusForbidden {
			t.Fatalf("a request with %s was answered with %d", name, status)
		}
	}

	type answer struct {
		status int
		text   string
	}
	call := func(server claudeServer) chan answer {
		done := make(chan answer, 1)
		go func() {
			status, text := callAgentServer(t, server, "browser_tabs", nil)
			done <- answer{status, text}
		}()
		return done
	}
	stopped, finished := call(first.browser), call(second.browser)
	if got := (<-first.calls).Owner + " " + (<-second.calls).Owner; got != "first second" {
		t.Fatalf("the calls ran for %s", got)
	}
	first.launch.cleanup()
	select {
	case <-first.ended:
	case <-time.After(10 * time.Second):
		t.Fatal("a call went on after its Chat ended")
	}
	<-stopped
	if status, _ := callAgentServer(t, first.browser, "browser_tabs", nil); status != http.StatusNotFound {
		t.Fatalf("an ended Chat's address answered with %d", status)
	}
	close(second.finish)
	if got := <-finished; got.status != http.StatusOK || !strings.Contains(got.text, "tabs of second") {
		t.Fatalf("ending one Chat broke another's call: %+v", got)
	}
	second.launch.cleanup()
}

// Someone with 50 Chats at work, each with five managed MCP servers, must be
// able to use all of them, without one more port per Chat.
func TestManyChatsShareTheLocalPorts(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := c.ProviderInstanceConfig{Kind: "claude", InstanceID: "claude", DisplayName: "Claude", BinaryPath: "claude", Enabled: true}
	settings := mcpFixture(t, home, config)
	var servers strings.Builder
	for i := range 5 {
		fmt.Fprintf(&servers, "[mcp.servers.docs%d]\nurl = \"https://docs.example.com/%d\"\nproviders = {claude = true}\n", i, i)
	}
	if err := os.WriteFile(settings.configPath, []byte(servers.String()), 0600); err != nil {
		t.Fatal(err)
	}
	service := &ChatService{mcp: settings, storage: settings.storage}
	t.Cleanup(service.toolServer.close)
	ports := map[string]bool{}
	for i := range 50 {
		launch, err := service.prepareNamedAgentLaunch(t.Context(), config, home, map[string]string{"HOME": home}, nil, c.ChatThread{ID: fmt.Sprintf("chat-%d", i)},
			func() (mcpNativeNames, error) { return mcpNativeNames{}, nil })
		if err != nil {
			t.Fatalf("Chat %d could not start: %v", i+1, err)
		}
		t.Cleanup(launch.cleanup)
		launched, _ := claudeLaunchServers(t, launch.arguments)
		if len(launched) != 6 {
			t.Fatalf("Chat %d got %d servers, not five and Hearth's own", i+1, len(launched))
		}
		for _, server := range launched {
			address, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			ports[address.Host] = true
		}
	}
	if len(ports) != 2 {
		t.Fatalf("50 Chats use %d ports, not one for Hearth's tools and one for managed servers", len(ports))
	}
}

// Every user of the computer can read a process's arguments, so the secrets of
// a launch must not be among them, in a Chat or in a Terminal. A file that
// carries them is private, and goes when the agent ends or, after a crash, when
// Hearth starts again.
func TestAgentSecretsStayOutOfArguments(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	instances := []c.ProviderInstanceConfig{
		{Kind: "claude", InstanceID: "claude", DisplayName: "Claude", BinaryPath: "claude", Enabled: true},
		{Kind: "codex", InstanceID: "codex", DisplayName: "Codex", BinaryPath: "codex", Enabled: true},
		{Kind: "grok", InstanceID: "grok", DisplayName: "Grok Build", BinaryPath: "grok", Enabled: true},
	}
	settings := mcpFixture(t, home, slices.Clone(instances)...)
	if err := os.WriteFile(settings.configPath, []byte("[mcp.servers.docs]\nurl = \"https://docs.example.com/mcp\"\nproviders = {claude = true, codex = true, grok = true}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	chats := &ChatService{mcp: settings, storage: settings.storage, browserHost: func(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult { return c.BrowserAgentResult{} }}
	t.Cleanup(chats.toolServer.close)
	terminals := &TerminalService{chats: chats, mcp: settings, storage: settings.storage}
	noNames := func() (mcpNativeNames, error) { return mcpNativeNames{}, nil }

	// check looks for the secrets in what a process's arguments would hold.
	check := func(name string, launch mcpLaunch, secrets []string, want int) {
		t.Helper()
		if len(secrets) != want {
			t.Fatalf("%s: the launch has %d secrets, not %d", name, len(secrets), want)
		}
		arguments := strings.Join(slices.Concat(launch.arguments, launch.codex), " ")
		for _, secret := range secrets {
			if secret == "" || strings.Contains(arguments, strings.TrimPrefix(secret, "Bearer ")) {
				t.Fatalf("%s: a secret is empty or in the arguments: %s", name, arguments)
			}
		}
	}
	checkClaude := func(name string, launch mcpLaunch, want int) []string {
		t.Helper()
		servers, files := claudeLaunchServers(t, launch.arguments)
		var secrets []string
		for _, server := range servers {
			secrets = append(secrets, server.Headers["Authorization"])
		}
		check(name, launch, secrets, want)
		for _, file := range files {
			// Windows keeps the user's data directory private by itself.
			if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatalf("%s: the file with the secrets is not private: %v %v", name, info, err)
			}
		}
		return files
	}

	env := map[string]string{"HOME": home, "CODEX_HOME": filepath.Join(home, ".codex")}
	chat, err := chats.prepareNamedAgentLaunch(t.Context(), instances[0], home, env, nil, c.ChatThread{ID: "chat"}, noNames)
	if err != nil {
		t.Fatal(err)
	}
	files := checkClaude("Claude Chat", chat, 3) // The managed server, the agent tools and the browser.
	chat.cleanup()
	for _, file := range files {
		if _, err := os.Stat(filepath.Dir(file)); !os.IsNotExist(err) {
			t.Fatalf("the file with the secrets outlived its Chat: %v", err)
		}
	}
	for _, config := range instances {
		launch, err := settings.prepareLaunchScoped(t.Context(), config, home, env, nil, nil, mcpLaunchScope{}, noNames)
		if err != nil {
			t.Fatal(err)
		}
		launch.grokPlugins = config.Kind == "grok"
		if err := terminals.attachTerminalBrowser(t.Context(), &launch, config, home, home, env, terminalKey{tab: config.Kind}); err != nil {
			t.Fatal(err)
		}
		if config.Kind == "codex" {
			var secrets []string
			for variable, secret := range launch.codexSecrets {
				secrets = append(secrets, secret)
				if !strings.Contains(strings.Join(launch.codex, " "), `bearer_token_env_var="`+variable+`"`) {
					t.Fatalf("Codex is not told to read %s: %v", variable, launch.codex)
				}
			}
			check("Codex Terminal", launch, secrets, 2)
			launch.cleanup()
			continue
		}
		if config.Kind == "grok" {
			if err := launch.addGrokPlugin(settings.storage.agentLaunchDirectory()); err != nil {
				t.Fatal(err)
			}
			// The plugin's file has the form of Claude's.
			i := slices.Index(launch.arguments, "--plugin-dir")
			launch.arguments[i], launch.arguments[i+1] = "--mcp-config", filepath.Join(launch.arguments[i+1], ".mcp.json")
		}
		files = checkClaude(config.DisplayName+" Terminal", launch, 2)
		// A crash runs no cleanup, so the next start removes the files.
		if err := settings.storage.RemoveAgentLaunchFiles(); err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("a file with secrets outlived a crash: %v", err)
			}
		}
		launch.cleanup()
	}
}

// All Antigravity Terminals read the same folder, so it must hold no secret, and
// what it starts must reach the browser of the Terminal that it runs in only.
// Outside Hearth, where Antigravity starts it too, it must stay without tools.
func TestAntigravityTerminalsReachTheirOwnBrowser(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := c.ProviderInstanceConfig{Kind: "antigravity", InstanceID: "antigravity", DisplayName: "Antigravity", BinaryPath: "agy", Enabled: true}
	view := &c.ChatView{ViewID: "view", WorktreeID: "worktree"}
	calls := make(chan c.BrowserAgentRequest, 4)
	chats := &ChatService{sessions: &ChatViewStore{views: map[string]*c.ChatView{view.ViewID: view}}, browserHost: func(_ context.Context, request c.BrowserAgentRequest) c.BrowserAgentResult {
		if request.Tool != "release" {
			calls <- request
		}
		return c.BrowserAgentResult{Text: "answer for " + request.Owner}
	}}
	t.Cleanup(chats.toolServer.close)
	terminals := &TerminalService{chats: chats}
	hooks := &AgentHooks{root: t.TempDir()}

	type terminal struct {
		launch mcpLaunch
		env    map[string]string
	}
	var folder string
	open := func(tab string) terminal {
		t.Helper()
		view.Tabs = append(view.Tabs, &c.TerminalTab{ViewTabBase: c.ViewTabBase{ID: tab, Kind: "terminal"}})
		opened := terminal{launch: mcpLaunch{cleanup: func() {}}, env: map[string]string{"HOME": home}}
		if err := terminals.attachTerminalBrowser(t.Context(), &opened.launch, config, home, home, opened.env, terminalKey{tab: tab}); err != nil {
			t.Fatal(err)
		}
		if err := hooks.attachLaunch(config.Kind, home, &opened.launch, opened.env); err != nil {
			t.Fatal(err)
		}
		folder = opened.launch.arguments[slices.Index(opened.launch.arguments, "--add-dir")+1]
		return opened
	}
	first, second := open("first"), open("second")
	defer second.launch.cleanup()
	secrets := []string{first.env[browserBridgeToken], second.env[browserBridgeToken]}
	if secrets[0] == "" || secrets[0] == secrets[1] {
		t.Fatalf("the Terminals do not have a secret each: %q", secrets)
	}
	if err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), secrets[0]) || strings.Contains(string(raw), secrets[1]) {
			t.Errorf("%s holds a secret", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(folder, ".agents", antigravityServersFile))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Servers map[string]struct {
			Command string
			Args    []string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	bridge := settings.Servers[antigravityBrowserServer]
	// start runs the bridge as Antigravity would in a terminal with env.
	start := func(env map[string]string, args ...string) *exec.Cmd {
		command := exec.CommandContext(t.Context(), bridge.Command, append(slices.Clone(bridge.Args), args...)...)
		command.Env = append(os.Environ(), probeEnvironmentEntries(env)...)
		return command
	}
	connect := func(env map[string]string) (*mcp.ClientSession, []string) {
		t.Helper()
		session, err := mcp.NewClient(&mcp.Implementation{Name: "agy", Version: "1"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: start(env)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		tools, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
		}
		return session, names
	}
	if _, tools := connect(nil); len(tools) != 0 {
		t.Fatalf("outside Hearth the bridge has tools: %v", tools)
	}
	session, tools := connect(first.env)
	if !slices.Contains(tools, "browser_open") {
		t.Fatalf("the bridge has no browser: %v", tools)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "browser_open", Arguments: map[string]string{"action": "new", "url": "https://example.com"}})
	if err != nil || result.IsError {
		t.Fatalf("browser_open failed: %v %v", result, err)
	}
	ofFirst := <-calls

	// The command serves the first message, before Antigravity has the tools.
	output, err := start(second.env, "browser_open", "action=new", "url=https://example.com/?a=b").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	ofSecond := <-calls
	if ofFirst.Owner == ofSecond.Owner || strings.TrimSpace(string(output)) != "answer for "+ofSecond.Owner || !strings.Contains(string(ofSecond.Arguments), `"https://example.com/?a=b"`) {
		t.Fatalf("the calls were %+v and %+v, the command printed %s", ofFirst, ofSecond, output)
	}
	if output, err := start(second.env, "browser_inspect", "tab_id=1", "action=set_viewport", "width=800", "height=600").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if sized := <-calls; !strings.Contains(string(sized.Arguments), `"tab_id":"1"`) || !strings.Contains(string(sized.Arguments), `"width":800`) {
		t.Fatalf("the command did not keep to the types of the tool: %s", sized.Arguments)
	}

	first.launch.cleanup()
	if result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "browser_tabs"}); err != nil || !result.IsError {
		t.Fatalf("the browser outlived its Terminal: %v %v", result, err)
	}
	if output, err := start(first.env, "browser_tabs").CombinedOutput(); err == nil {
		t.Fatalf("the command outlived its Terminal: %s", output)
	}
}

// noBrowser stands for a desktop whose browser no test reaches.
func noBrowser(context.Context, c.BrowserAgentRequest) c.BrowserAgentResult {
	return c.BrowserAgentResult{Error: "no browser"}
}
