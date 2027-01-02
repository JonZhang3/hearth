package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/processes"
)

// A Worktree offers only servers its own processes run: a server started
// from another Worktree's Terminal belongs to that Worktree even when it
// works in this one, a nested checkout owns servers working inside it, and
// Hearth's own processes are never offered.
func TestWebServersBelongToTheWorktreeThatOwnsThem(t *testing.T) {
	t.Parallel()
	worktrees := map[string]string{"outer": filepath.FromSlash("/code/app"), "nested": filepath.FromSlash("/code/app/.worktrees/feature")}
	if got := containingWorktree(filepath.FromSlash("/code/app/.worktrees/feature/web"), worktrees); got != "nested" {
		t.Fatalf("a server inside the nested checkout was offered in %q", got)
	}
	if got := containingWorktree(filepath.FromSlash("/code/application"), worktrees); got != "" {
		t.Fatalf("a sibling directory sharing the path prefix was offered in %q", got)
	}
	rows := map[int]processRow{
		10: {pid: 10, ppid: 1},
		11: {pid: 11, ppid: 10},
		12: {pid: 12, ppid: 11, exe: "/usr/local/bin/node"},
	}
	roots := map[int]*worktreeProcess{10: {worktree: "outer", kind: "terminal"}}
	if got := launchingWorktree(12, rows, roots, 1); got != "outer" {
		t.Fatalf("a server started from a Terminal was offered in %q", got)
	}
	shared := map[int]*worktreeProcess{10: {kind: "provider"}}
	if got := launchingWorktree(12, rows, shared, 1); got != "" {
		t.Fatalf("a process without a Worktree claimed the server for %q", got)
	}
	// The desktop (2) runs the Runtime (3) and its browser helper (4); the
	// Runtime runs a Terminal (5) whose framework Python (6) serves a page.
	hearth := map[int]processRow{
		2: {pid: 2, ppid: 1}, 3: {pid: 3, ppid: 2}, 4: {pid: 4, ppid: 2},
		5: {pid: 5, ppid: 3}, 6: {pid: 6, ppid: 5, exe: "/opt/homebrew/Frameworks/Python.framework/Versions/3.13/Resources/Python.app/Contents/MacOS/Python"},
	}
	if !hearthInternalProcess(4, hearth, 3, 2) || !hearthInternalProcess(3, hearth, 3, 2) {
		t.Fatal("Hearth's own process would be offered as a project page")
	}
	if hearthInternalProcess(6, hearth, 3, 2) {
		t.Fatal("a server run from a Terminal was taken for Hearth's own")
	}
}

// A command shows the ports its own processes listen on, and only those: a
// server its script forks belongs to it, while a server started from a
// Terminal or another command of the same Worktree does not, so opening a
// command's port never reaches someone else's server.
func TestCommandPortsBelongToTheCommandThatStartedThem(t *testing.T) {
	t.Parallel()
	// The Runtime (3) runs command "dev" as a shell (20) whose npm (21) runs
	// vite (22), command "api" (40) that listens itself, and a Terminal (30)
	// whose node (31) also listens.
	rows := map[int]processRow{
		3: {pid: 3, ppid: 1}, 20: {pid: 20, ppid: 3}, 21: {pid: 21, ppid: 20}, 22: {pid: 22, ppid: 21},
		40: {pid: 40, ppid: 3}, 30: {pid: 30, ppid: 3}, 31: {pid: 31, ppid: 30},
	}
	commands := map[int]string{20: "dev", 40: "api"}
	for pid, want := range map[int]string{22: "dev", 40: "api", 31: ""} {
		if got := listenerOwner(processAncestors(pid, rows, 3), commands); got != want {
			t.Fatalf("the server of process %d was shown for command %q, want %q", pid, got, want)
		}
	}
	// Claude (51) in a Terminal shell (50) runs an MCP server (52) for itself
	// and a server (53) with its shell tool. Only the second is the Chat's.
	// The PIDs lie beyond any real process.
	const base = 1 << 30
	agent := map[int]processRow{
		base + 50: {pid: base + 50, ppid: 3, exe: "/bin/zsh"}, base + 51: {pid: base + 51, ppid: base + 50, exe: "/opt/claude/2.1.0", args: []string{"claude", "--resume"}},
		base + 52: {pid: base + 52, ppid: base + 51, exe: "/opt/mcp"}, base + 53: {pid: base + 53, ppid: base + 51, exe: "/opt/server"},
	}
	for pid, want := range map[int]bool{51: true, 52: true, 53: false} {
		origin := serviceOrigin{tab: "chat", tool: pid == 53}
		if got := terminalAgentPart(origin, processAncestors(base+pid, agent, 3), agent); got != want {
			t.Fatalf("process %d counted as part of the agent: %v, want %v", pid, got, want)
		}
	}
}

// The resource manager shows a port on the source whose process listens, in
// whichever Worktree, offers a link only for a port that serves a page, and
// gives the address that reaches a server not listening on localhost.
// Processes Worktrees share own no Worktree's port.
func TestResourcePortsBelongToTheSourceThatListens(t *testing.T) {
	t.Parallel()
	now := time.Now()
	monitor := &WebServerMonitor{
		now: func() time.Time { return now }, probes: map[webProbeKey]*webProbe{},
		roots: func() map[int]*worktreeProcess {
			return map[int]*worktreeProcess{
				20: {worktree: "one", kind: "terminal", sequence: 1},
				30: {worktree: "two", kind: "terminal", sequence: 2},
				40: {kind: "chat", sequence: 3},
			}
		},
		probe: func(_ context.Context, _ string, port int) webProbeResult {
			return webProbeResult{html: port == 5173, scheme: "http"}
		},
		scan: &webScan{at: now, listeners: []webOwnedListener{
			{webListener: webListener{pid: 21, host: "127.0.0.1", port: 5173}, worktree: "one", ancestors: []int{21, 20}},
			// The same source also listens on another port, and through a second process.
			{webListener: webListener{pid: 21, host: "127.0.0.1", port: 24678}, worktree: "one", ancestors: []int{21, 20}},
			{webListener: webListener{pid: 22, host: "*", port: 3001}, worktree: "one", ancestors: []int{22, 21, 20}},
			{webListener: webListener{pid: 30, host: "192.168.1.5", port: 5432}, worktree: "two", ancestors: []int{30}},
			{webListener: webListener{pid: 41, host: "*", port: 9000}, worktree: "one", ancestors: []int{41, 40}},
			// A Chat started this one; the process that answered the Chat ended.
			{webListener: webListener{pid: 51, host: "*", port: 3000}, worktree: "one", ancestors: []int{51, 50}},
		}, services: map[int]*worktreeProcess{50: {worktree: "one", kind: "service", service: "50:1"}}},
	}
	got, err := monitor.SourcePorts(context.Background())
	want := c.ResourcePorts{"1": {{Port: 3001, Host: "localhost"}, {Port: 5173, Host: "localhost", URL: "http://localhost:5173"}, {Port: 24678, Host: "localhost"}}, "2": {{Port: 5432, Host: "192.168.1.5"}}, "service:50:1": {{Port: 3000, Host: "localhost"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ports were shown as %v, want %v (%v)", got, want, err)
	}
}

// A server a Chat's agent left running is a source of its own, with its own
// name, usage and ports, both while the agent runs and after it ended: it is
// never shown as the Chat. What the agent left running without listening is
// named after its command, and the Chat shows the title it has now.
func TestServiceAChatStartedIsItsOwnSource(t *testing.T) {
	t.Parallel()
	// The Runtime (base) runs the agent (+1), which runs a helper (+2), the
	// server's launcher (+3) with the server (+4), and a watcher (+5) with a
	// child (+6). The server's launcher runs in a shell (+7) that is not known
	// to be part of the service. The PIDs lie beyond any real process.
	const base = 1 << 30
	memory := func(value float64) *float64 { return &value }
	service := &worktreeProcess{worktree: "one", kind: "service", label: "vite", service: "server"}
	chat := &worktreeProcess{worktree: "one", kind: "chat", label: c.DefaultChatTitle, thread: "thread", sequence: 1}
	monitor := &ResourceMonitor{
		platform: "darwin", runtimePID: base,
		chatTitle: func(string) string { return "Start the site" },
		command:   func(int) string { return "tsc --watch" },
	}
	projects := []c.ProjectWithWorktrees{{Worktrees: []c.Worktree{{ID: "one", Path: "/one"}}}}
	usage := func(rows []processes.Sample, roots map[int]*worktreeProcess) map[string]float64 {
		t.Helper()
		snapshot := monitor.summarize(time.Now(), rows, projects, roots, roots, map[int]*worktreeProcess{base + 3: service}, nil, nil)
		result := map[string]float64{}
		for _, source := range snapshot.Worktrees[0].Sources {
			if _, duplicate := result[source.Label]; duplicate {
				t.Fatalf("%q is shown twice", source.Label)
			}
			result[source.Label] = *source.Memory
		}
		return result
	}
	row := func(pid, parent int, value float64) processes.Sample {
		return processes.Sample{PID: base + pid, ParentPID: parent, StartedAt: "1", Memory: memory(value)}
	}
	running := []processes.Sample{row(0, 1, 1), row(1, base, 10), row(2, base+1, 20), row(7, base+1, 5), row(3, base+7, 100), row(4, base+3, 200), row(5, base+1, 1000), row(6, base+5, 2000)}
	if got, want := usage(running, map[int]*worktreeProcess{base + 1: chat}), map[string]float64{"Start the site": 3035, "vite": 300}; !reflect.DeepEqual(got, want) {
		t.Fatalf("while the agent runs, usage was shown as %v, want %v", got, want)
	}
	left := []processes.Sample{row(0, 1, 1), row(7, 1, 5), row(3, base+7, 100), row(4, base+3, 200), row(5, 1, 1000), row(6, base+5, 2000)}
	// The second sample after the agent ended knows the sources of the first.
	for range 2 {
		if got, want := usage(left, nil), map[string]float64{"vite": 305, "tsc --watch": 3000}; !reflect.DeepEqual(got, want) {
			t.Fatalf("after the agent ended, usage was shown as %v, want %v", got, want)
		}
	}

	// Of what listens, only what the agent's shell tool started is a service.
	web := &WebServerMonitor{runtimePID: os.Getpid()}
	self := os.Getpid()
	for name, test := range map[string]struct {
		origin serviceOrigin
		roots  map[int]*worktreeProcess
		want   bool
	}{
		"shell tool":     {origin: serviceOrigin{thread: "thread", tool: true}, want: true},
		"agent's helper": {origin: serviceOrigin{thread: "thread"}},
		"Terminal":       {origin: serviceOrigin{tab: "tab", tool: true}},
		"unknown":        {},
		"command":        {origin: serviceOrigin{thread: "thread", tool: true}, roots: map[int]*worktreeProcess{7: {kind: "script"}}},
	} {
		found := web.chatServices([]webOwnedListener{{webListener: webListener{pid: self, port: 3000}, worktree: "one", name: "vite", ancestors: []int{self, 7}, origin: test.origin}}, nil, test.roots)
		if (len(found) == 1) != test.want {
			t.Fatalf("%s: shown as a service: %v, want %v", name, len(found) == 1, test.want)
		}
	}
}

// On each desktop platform, a listening server is traced to the process that
// holds it, that process to its parent, and its working directory is read:
// without these a command's ports go missing or land on the wrong command.
func TestListeningServerIsTracedToItsProcess(t *testing.T) {
	switch goruntime.GOOS {
	case "darwin", "linux", "windows":
	default:
		t.Skip("servers are found only on the desktop platforms")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	port, pid := listener.Addr().(*net.TCPAddr).Port, os.Getpid()
	sockets, err := listeningSockets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, socket := range sockets {
		found = found || socket.pid == pid && socket.port == port && webDisplayHost(socket.host) == "localhost"
	}
	if !found {
		t.Fatalf("the server on port %d was not traced to process %d: %v", port, pid, sockets)
	}
	rows, ok := processTable()
	parent := -1
	for _, row := range rows {
		if row.pid == pid {
			parent = row.ppid
		}
	}
	if !ok || parent != os.Getppid() {
		t.Fatalf("process %d was not traced to its parent %d (got %d)", pid, os.Getppid(), parent)
	}
	if processStartMicros(pid) == 0 {
		t.Fatal("a running process has no start time, so a reused PID would keep its old answer")
	}
	want, _ := os.Getwd()
	got := processDirectories(context.Background(), []int{pid})[pid]
	resolve := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		return strings.ToLower(filepath.Clean(path))
	}
	if resolve(got) != resolve(want) {
		t.Fatalf("process %d works in %q, read as %q", pid, want, got)
	}
}

// A Compose container's port belongs to the `docker compose up` that started
// it, and to its Worktree alone when no run did or several could have: a
// command never offers a container another command started, nor one of another
// project in the same directory. A container of a project outside every
// Worktree is not offered.
func TestComposePortsBelongToTheRunThatStartedThem(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	one := filepath.Join(root, "one")
	if err := os.MkdirAll(filepath.Join(one, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(one, "compose.yml"), []byte("name: app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(one, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, ".env"), []byte("COMPOSE_FILE=../../two/compose.yml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	one, elsewhere = resolvedPath(one), resolvedPath(elsewhere)
	two := filepath.Join(filepath.Dir(one), "two")
	worktrees := map[string]string{"one": one, "two": two}
	ps := strings.Join([]string{
		"a\tapp\tweb\t" + one + "\tdb:service_started:false\t0.0.0.0:3000-3001->80-81/tcp, [::]:3000-3001->80-81/tcp, 9000/tcp",
		"b\tapp\tdb\t" + one + "\t\t127.0.0.1:5432->5432/tcp, 0.0.0.0:53->53/udp",
		"c\tapp\tmail\t" + one + "\t\t0.0.0.0:8025->8025/tcp",
		"f\ttest\tweb\t" + one + "\t\t0.0.0.0:8100->80/tcp",
		"d\ttwo\tweb\t" + two + "\t\t0.0.0.0:4000->80/tcp",
		// Asking thousands of ports for a page would exhaust the file
		// descriptors Terminals and storage need.
		"g\tapp\tmedia\t" + one + "\t\t0.0.0.0:10000-20000->10000-20000/tcp",
		"e\telse\tweb\t" + filepath.Dir(one) + "\t\t0.0.0.0:7000->80/tcp",
	}, "\n") + "\n"
	run := func(pid int, command, cwd string, environment ...string) composeRun {
		invocation, ok := parseComposeUp(strings.Fields(command), cwd, environment)
		if !ok {
			t.Fatalf("%q was not read as a Compose run", command)
		}
		return composeRun{pid: pid, worktree: "one", ancestors: []int{pid}, composeInvocation: invocation}
	}
	inOne := map[int]string{3000: "one", 3001: "one", 5432: "one", 8025: "one", 8100: "one", 4000: "two"}
	for _, test := range []struct {
		name string
		runs []composeRun
		pids map[int]int
	}{
		{"no run", nil, nil},
		{"whole project from a subdirectory", []composeRun{run(7, "docker compose up", filepath.Join(one, "web"))}, map[int]int{3000: 7, 3001: 7, 5432: 7, 8025: 7}},
		{"a service with its dependency", []composeRun{run(7, "docker --context default compose up -t 5 --build web", one)}, map[int]int{3000: 7, 3001: 7, 5432: 7}},
		{"two services", []composeRun{run(7, "docker compose up db", one), run(8, "docker-compose up mail", one)}, map[int]int{5432: 7, 8025: 8}},
		{"two runs of one project", []composeRun{run(7, "docker compose up", one), run(8, "docker compose up", one)}, nil},
		{"two projects of one directory", []composeRun{run(7, "docker compose up", one), run(8, "docker compose -p test up", one)}, map[int]int{3000: 7, 3001: 7, 5432: 7, 8025: 7, 8100: 8}},
		{"a project named by the environment", []composeRun{run(7, "docker compose up", one, "COMPOSE_PROJECT_NAME=test")}, map[int]int{8100: 7}},
		{"a project not running", []composeRun{run(7, "docker compose -p absent up", one)}, nil},
		{"a project joined to its option", []composeRun{run(7, "docker compose -ptest up -dt5", one)}, map[int]int{8100: 7}},
		{"a file the .env file names", []composeRun{run(7, "docker compose up", elsewhere)}, map[int]int{4000: 7}},
		{"a file elsewhere", []composeRun{run(7, "docker compose -f ../two/compose.yml up", one)}, map[int]int{4000: 7}},
	} {
		owners, pids := map[int]string{}, map[int]int{}
		for _, listener := range composeListeners(parseComposeContainers(ps), test.runs, worktrees) {
			owners[listener.port] = listener.worktree
			if len(listener.ancestors) > 0 {
				pids[listener.port] = listener.ancestors[0]
			}
		}
		want := inOne
		if test.name == "a file elsewhere" || test.name == "a file the .env file names" {
			want = map[int]string{3000: "one", 3001: "one", 5432: "one", 8025: "one", 8100: "one", 4000: "one"}
		}
		if !reflect.DeepEqual(owners, want) {
			t.Errorf("%s: ports were offered in %v, want %v", test.name, owners, want)
		}
		if len(pids)+len(test.pids) > 0 && !reflect.DeepEqual(pids, test.pids) {
			t.Errorf("%s: ports were shown on runs %v, want %v", test.name, pids, test.pids)
		}
	}
	for _, command := range []string{"docker compose logs -f", "docker run up", "docker ps"} {
		if _, ok := parseComposeUp(strings.Fields(command), one, nil); ok {
			t.Errorf("%q would claim containers it did not start", command)
		}
	}
}

// A port an engine on another computer publishes is not this computer's:
// opening it here would reach nothing, or a different server.
func TestComposePortsOfAnotherComputerAreNotOffered(t *testing.T) {
	t.Parallel()
	for endpoint, want := range map[string]bool{
		"unix:///var/run/docker.sock": true, "npipe:////./pipe/docker_engine": true, "tcp://127.0.0.1:2375": true,
		"ssh://build@example.com": false, "tcp://10.0.0.5:2376": false, "": false,
	} {
		if got := localDockerHost(endpoint); got != want {
			t.Errorf("engine %q taken as local: %v", endpoint, got)
		}
	}
}

// Closing a Chat stops the servers that Chat left running, detached ones
// included, and no one else's: not another Chat's, not an agent's own
// process, and not one whose Chat is unknown, which no Chat lists. Removing
// the Project stops nothing the person has not agreed to. A command the agent
// left running without a port counts as one task with all its processes, and
// the Chat lists it only once it has run for a while.
func TestChatServicesBelongToTheChatThatStartedThem(t *testing.T) {
	if goruntime.GOOS != "darwin" && goruntime.GOOS != "linux" {
		t.Skip("reads process environments")
	}
	t.Parallel()
	storage, _ := sqliteFixture(t)
	seedSQLiteWorktrees(t, storage, "worktree")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, "UPDATE worktrees SET path=? WHERE id='worktree'", root)
	seedSQLiteThread(t, storage, "worktree", "mine", nil)
	seedSQLiteThread(t, storage, "worktree", "other", nil)
	seedSQLiteThread(t, storage, "worktree", "shared", nil)
	sqliteExec(t, storage, `INSERT INTO provider_sessions(thread_id,snapshot_json,updated_at) VALUES('shared','{"status":"ready","resumeCursor":{"provider":"opencode","threadId":"ses_shared"}}',?)`, chatNow())
	sessions := sqliteChatViews(t, storage)
	terminals := NewTerminalService(storage, sessions, &RetiredTerminalTabs{})
	t.Cleanup(terminals.Close)
	scripts := NewScriptService(storage)
	scripts.AttachRuns(terminals, nil)
	processes := NewWorktreeResources()
	resources := NewChatResources(storage, sessions, terminals, scripts, NewWebServerMonitor(nil, storage, processes), nil)
	start := func(environment ...string) int {
		t.Helper()
		// The shell leaves at once, as when an agent detaches a server.
		command := exec.Command("/bin/sh", "-c", `"$0" >/dev/null 2>&1 & echo $!`, os.Args[0])
		command.Dir = root
		command.Env = append([]string{"HEARTH_TEST_SERVICE=1"}, environment...)
		output, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if process, err := os.FindProcess(pid); err == nil {
				_ = process.Kill()
			}
		})
		return pid
	}
	mine := start(chatThreadVariable+"=claude:mine", "CLAUDECODE=1")
	other := start(chatThreadVariable+"=claude:other", "CLAUDECODE=1")
	agent := start(chatThreadVariable + "=claude:mine")
	unknown := start()
	task := start(chatThreadVariable+"=claude:mine", "CLAUDECODE=1", "HEARTH_TEST_TASK=tree")
	otherTask := start(chatThreadVariable+"=claude:other", "CLAUDECODE=1", "HEARTH_TEST_TASK=tree")
	helper := start(chatThreadVariable+"=claude:mine", "CLAUDECODE=1", "CLAUDE_PROJECT_DIR="+root, "HEARTH_TEST_TASK=leaf")

	// OpenCode and Codex serve several Chats from one process and name the
	// session instead.
	shared := start("OPENCODE_SESSION_ID=ses_shared")
	// A sub-agent has a session of its own, and works for its Chat.
	sqliteExec(t, storage, `INSERT INTO chat_provider_agents(parent_thread_id,agent_id,snapshot_json,created_at,updated_at) VALUES('shared','ses_child','{"id":"ses_child","kind":"provider","parentThreadId":"shared","providerKind":"codex"}',?,?)`, chatNow(), chatNow())
	child := start("CODEX_THREAD_ID=ses_child")
	// "exec server" puts the server in the place of its Terminal's shell.
	replaced := start(terminalTabVariable + "=tab")
	processes.observeProcess("worktree", "terminal", "Terminal", func() int { return replaced })

	call := func(method string, input c.ChatResourcesRequest) any {
		t.Helper()
		params, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		result, err := resources.Handle(t.Context(), c.Request{Method: method, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	pids := func(services []c.ChatService) map[int]c.ChatService {
		result := map[int]c.ChatService{}
		for _, service := range services {
			pid, _, _ := strings.Cut(service.ID, ":")
			number, _ := strconv.Atoi(pid)
			result[number] = service
		}
		return result
	}
	chat := c.ChatResourcesRequest{WorktreeID: "worktree", ThreadID: "mine"}
	var listed map[int]c.ChatService
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		listed = pids(call("chatView.services", chat).([]c.ChatService))
		// Only servers the scan has found can be told apart.
		scan, err := resources.web.sweep(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		missing := slices.DeleteFunc([]int{mine, other, agent, unknown}, func(pid int) bool {
			return slices.ContainsFunc(scan.listeners, func(l webOwnedListener) bool { return l.pid == pid })
		})
		if len(missing) == 0 && listed[mine].ID != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("servers %v were not found; the Chat lists %+v", missing, listed)
		}
	}
	if service, ok := listed[mine]; !ok || len(service.Ports) != 1 {
		t.Fatalf("the Chat's server is not its own: %+v", listed)
	}
	if len(listed) != 1 {
		t.Fatalf("the Chat lists processes it does not own (other %d, agent %d, unknown %d): %+v", other, agent, unknown, listed)
	}
	ending := call("chatView.inspectClose", chat).(*c.ChatEnding)
	if found := pids(ending.Services); len(ending.Services) != 2 || found[mine].ID == "" || found[task].ID == "" {
		t.Fatalf("closing the Chat would stop %+v", ending.Services)
	}
	var taskTree []int
	table, _ := processTable()
	for _, row := range table {
		if row.ppid == task {
			taskTree = append(taskTree, row.pid)
			for _, inner := range table {
				if inner.ppid == row.pid {
					taskTree = append(taskTree, inner.pid)
				}
			}
		}
	}

	sharedChat := c.ChatResourcesRequest{WorktreeID: "worktree", ThreadID: "shared", Versions: true}
	sharedEnding := call("chatView.inspectClose", sharedChat).(*c.ChatEnding)
	if found := pids(sharedEnding.Services); len(sharedEnding.Services) != 2 || found[shared].ID == "" || found[child].ID == "" {
		t.Fatalf("archiving a Chat of a shared Provider process would stop %+v", sharedEnding.Services)
	}
	// What archiving refuses is refused before anything is stopped.
	refuses := func(reason string, input c.ChatResourcesRequest) {
		t.Helper()
		params, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := resources.Handle(t.Context(), c.Request{Method: "chatView.inspectClose", Params: params}); err == nil {
			t.Fatalf("services would stop for an archive refused over %s", reason)
		}
	}
	archive := sharedChat
	archive.Archive = true
	refuses("an empty Chat", archive)
	seedSQLiteThread(t, storage, "worktree", "side", map[string]any{"parentThreadId": "shared", "createdBy": c.ChatCreatedBySide, "status": "running"})
	refuses("a responding side chat", sharedChat)
	for _, service := range sharedEnding.Services {
		sharedChat.ServiceIDs = append(sharedChat.ServiceIDs, service.ID)
	}
	call("chatView.stopServices", sharedChat)

	terminal := c.ChatResourcesRequest{WorktreeID: "worktree", TabID: "tab"}
	terminalEnding := call("chatView.inspectClose", terminal).(*c.ChatEnding)
	if len(terminalEnding.Services) != 1 || pids(terminalEnding.Services)[replaced].ID == "" {
		t.Fatalf("closing the Terminal session would stop %+v", terminalEnding.Services)
	}
	terminal.ServiceIDs = []string{terminalEnding.Services[0].ID}
	call("chatView.stopServices", terminal)
	for name, pid := range map[string]int{"the shared process's server": shared, "the sub-agent's server": child, "the server in the shell's place": replaced} {
		if processStartMicros(pid) != 0 {
			t.Fatalf("%s still runs", name)
		}
	}

	owners := &removalScenarioOwners{}
	removal := NewProjectRemoval(storage, sessions, owners, &KeyedOperationQueue{})
	removal.AttachResources(resources)
	remove := func(stop []string) error {
		params, err := json.Marshal(map[string]any{"projectId": "project", "stop": stop})
		if err != nil {
			t.Fatal(err)
		}
		_, err = removal.Handle(t.Context(), c.Request{Method: "project.remove", Params: params})
		return err
	}
	var refused *c.RuntimeError
	agreed := []string{ending.Services[0].ID, ending.Services[1].ID}
	if err := remove(agreed); !errors.As(err, &refused) || refused.Code != "PROJECT_REMOVE_RUNNING" {
		t.Fatal("removing the Project went on past a server nobody agreed to stop", err)
	}
	if processStartMicros(mine) == 0 {
		t.Fatal("a refused removal stopped a server")
	}

	binding := c.ProjectHostBinding{ID: "remote", ProjectID: "project", Host: c.ExecutionHost{Kind: "ssh", ConnectionProfileID: new("host")}, RootPath: "/remote", VCS: "git", State: "ready", PathFlavor: "posix", CreatedAt: chatNow(), UpdatedAt: chatNow()}
	raw, err := json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	sqliteExec(t, storage, `INSERT INTO project_host_bindings(id,project_id,host_key,root_path,snapshot_json) VALUES('remote','project','ssh:host','/remote',?)`, string(raw))
	everything, err := resources.running(t.Context(), []string{"worktree"})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, item := range everything {
		all = append(all, item.ID)
	}
	if err := remove(all); !errors.As(err, &refused) || refused.Code != "PROJECT_HOST_REMOVE_BLOCKED" || processStartMicros(mine) == 0 {
		t.Fatal("a Project with an SSH repository was not refused before its server stopped", err)
	}
	sqliteExec(t, storage, `DELETE FROM project_host_bindings WHERE id='remote'`)

	chat.ServiceIDs = agreed
	call("chatView.stopServices", chat)
	if processStartMicros(mine) != 0 {
		t.Fatal("the Chat's server still runs")
	}
	for _, pid := range append(taskTree, task) {
		if processStartMicros(pid) != 0 {
			t.Fatal("part of the Chat's command still runs")
		}
	}
	for name, pid := range map[string]int{"another Chat's server": other, "an agent's own process": agent, "an agent's helper": helper, "another Chat's command": otherTask, "a server of unknown origin": unknown} {
		if processStartMicros(pid) == 0 {
			t.Fatalf("stopping the Chat's server ended %s", name)
		}
	}

	params, _ := json.Marshal(map[string]string{"projectId": "project"})
	inspected, err := removal.Handle(t.Context(), c.Request{Method: "project.remove.inspect", Params: params})
	if err != nil {
		t.Fatal(err)
	}
	running := inspected.(*c.ProjectRemoveInspection).Running
	kinds := map[string]string{}
	for _, item := range running {
		kinds[item.Kind] = item.ID
	}
	if len(running) != 2 || kinds["service"] == "" || kinds["task"] == "" {
		t.Fatalf("removing the Project would stop %+v", running)
	}
	if err := remove([]string{kinds["service"], kinds["task"]}); err != nil {
		t.Fatal(err)
	}
	if processStartMicros(other) != 0 || processStartMicros(otherTask) != 0 || processStartMicros(unknown) == 0 {
		t.Fatal("removing the Project did not stop exactly what was agreed to")
	}
}

// Stopping a server ends the command that runs it, through the shells that
// are part of it, but never the shell a person types in or the multiplexer
// around it: their other work would end too.
func TestStoppingAServiceSparesTheShellAroundIt(t *testing.T) {
	t.Parallel()
	for command, want := range map[string]bool{
		"/opt/homebrew/bin/tmux new -s work": true, "tmux: server": true, "SCREEN -dmS dev npm run dev": true,
		"-zsh": true, "bash": true, "/opt/homebrew/bin/fish -l": true, "bash --rcfile /tmp/rc -i": true,
		"sh -c vite": false, "bash -lc vite": false, "bash -i -c vite": false, "/bin/sh ./dev.sh": false, "fish --command=vite": false, "node vite.js": false,
	} {
		args := strings.Fields(command)
		if got := hostsCommands(processRow{pid: 1 << 30, exe: args[0], args: args}); got != want {
			t.Errorf("%q taken for something that runs other work: %v", command, got)
		}
	}
}
