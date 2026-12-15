package runtime

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// A Worktree offers only servers its own processes run: a server started
// from another Worktree's Terminal belongs to that Worktree even when it
// works in this one, a nested checkout owns servers working inside it, and
// Hearth's own processes are never offered.
func TestWebServersBelongToTheWorktreeThatOwnsThem(t *testing.T) {
	t.Parallel()
	worktrees := map[string]string{"outer": "/code/app", "nested": "/code/app/.worktrees/feature"}
	if got := containingWorktree("/code/app/.worktrees/feature/web", worktrees); got != "nested" {
		t.Fatalf("a server inside the nested checkout was offered in %q", got)
	}
	if got := containingWorktree("/code/application", worktrees); got != "" {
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
		}},
	}
	got, err := monitor.SourcePorts(context.Background())
	want := c.ResourcePorts{"1": {{Port: 3001, Host: "localhost"}, {Port: 5173, Host: "localhost", URL: "http://localhost:5173"}, {Port: 24678, Host: "localhost"}}, "2": {{Port: 5432, Host: "192.168.1.5"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ports were shown as %v, want %v (%v)", got, want, err)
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
