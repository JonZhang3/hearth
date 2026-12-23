package runtime

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

const (
	// webScanReuse lets windows polling together share one host sweep.
	webScanReuse = time.Second
	// webProbeTimeout leaves room for a dev server compiling its first page.
	webProbeTimeout = 1500 * time.Millisecond
	// webProbeBackoff caps how often an undecided server, such as one still
	// starting or compiling its first page, is asked again.
	webProbeBackoff = 30 * time.Second
	// webProbeLimit is how many servers one request asks at a time.
	webProbeLimit = 16
)

// webListener is one listening TCP socket and the process that owns it.
type webListener struct {
	pid  int
	host string
	port int
}

// webProbeKey identifies a server for as long as its process lives, so each
// server is asked once whether it serves a page.
type webProbeKey struct {
	pid       int
	start     int64
	container string
	port      int
}

type webProbe struct {
	done, html, running bool
	scheme              string
	attempts            int
	retryAt             time.Time
}

// webOwnedListener is a listener attributed to a Worktree.
type webOwnedListener struct {
	webListener
	worktree, name string
	start          int64
	// container is set instead of the process for a port the container
	// engine publishes. It changes when the container restarts.
	container string
	// ancestors is the listening process and its parents up to the Runtime,
	// so a listener can be traced to the command that started it.
	ancestors []int
	origin    serviceOrigin
	// provider is an agent process of a Chat itself; agentPart is an
	// agent in a Terminal, or what it runs for itself, such as an MCP server.
	provider, agentPart bool
}

func (l webOwnedListener) probeKey() webProbeKey {
	return webProbeKey{pid: l.pid, start: l.start, container: l.container, port: l.port}
}

type webScan struct {
	at        time.Time
	listeners []webOwnedListener
	// services maps the first process of each command that a Chat's agent
	// started and that listens to the command's source in resource usage.
	services map[int]*worktreeProcess
}

// WebServerMonitor finds the web pages each local Worktree serves: listening
// sockets of processes started from the Worktree or working inside it, and
// ports of its Docker Compose containers, that answer HTTP with HTML. It
// sweeps only when asked.
type WebServerMonitor struct {
	projects func() ([]c.ProjectWithWorktrees, error)
	roots    func() map[int]*worktreeProcess
	// terminalView names the Worktree whose view holds a Terminal Tab.
	terminalView func(tab string) (string, error)
	// runtimePID launches every Terminal, command, and Agent; desktopPID
	// also owns Hearth's browser helpers, which never serve project pages.
	runtimePID, desktopPID int
	now                    func() time.Time
	probe                  func(ctx context.Context, host string, port int) webProbeResult
	compose                composeEngine

	mu   sync.Mutex
	scan *webScan
	// known keeps every service found, until its command ends: stopping one
	// drops the scan, and a server that restarts briefly does not listen.
	known    map[int]*worktreeProcess
	scanning chan struct{}
	probes   map[webProbeKey]*webProbe
}

func NewWebServerMonitor(desktopPID int, storage *SQLiteStorage, resources *WorktreeResources) *WebServerMonitor {
	return &WebServerMonitor{
		projects: storage.ListProjects, roots: resources.processRoots, now: time.Now, probe: probeWebPage,
		runtimePID: os.Getpid(), desktopPID: desktopPID,
		probes: map[webProbeKey]*webProbe{},
	}
}

// AttachViews lets a server started in a Terminal show beside that Terminal,
// also when its view moved to another Worktree than the shell runs in.
func (m *WebServerMonitor) AttachViews(views *ChatViewStore) { m.terminalView = views.TerminalTabView }

// presentedIn names the Worktree that offers a listener's page.
func (m *WebServerMonitor) presentedIn(listener webOwnedListener) (string, error) {
	if listener.origin.tab == "" || m.terminalView == nil {
		return listener.worktree, nil
	}
	view, err := m.terminalView(listener.origin.tab)
	if err != nil || view != "" {
		return view, err
	}
	return listener.worktree, nil
}

// Servers lists the Worktree's web pages, ordered by port.
func (m *WebServerMonitor) Servers(ctx context.Context, input c.WorktreeWebServersRequest) (c.WorktreeWebServers, error) {
	result := c.WorktreeWebServers{Servers: []c.WorktreeWebServer{}}
	if input.WorktreeID == "" {
		return result, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid web server request."}
	}
	scan, err := m.sweep(ctx)
	if err != nil || scan == nil {
		return result, err
	}
	var owned []webOwnedListener
	for _, listener := range scan.listeners {
		worktree, err := m.presentedIn(listener)
		if err != nil {
			return result, err
		}
		if worktree == input.WorktreeID {
			owned = append(owned, listener)
		}
	}
	m.probeListeners(ctx, owned)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, listener := range owned {
		probe := m.probes[listener.probeKey()]
		if probe == nil || !probe.html {
			continue
		}
		address := probe.scheme + "://" + net.JoinHostPort(webDisplayHost(listener.host), strconv.Itoa(listener.port))
		// Workers forked from one server all hold its listening socket.
		if slices.ContainsFunc(result.Servers, func(s c.WorktreeWebServer) bool { return s.URL == address }) {
			continue
		}
		result.Servers = append(result.Servers, c.WorktreeWebServer{
			URL:  address,
			Port: listener.port, Name: listener.name, PID: listener.pid,
		})
	}
	slices.SortFunc(result.Servers, func(a, b c.WorktreeWebServer) int { return cmp.Compare(a.Port, b.Port) })
	return result, nil
}

// sweep returns a recent host scan, sharing one in flight.
func (m *WebServerMonitor) sweep(ctx context.Context) (*webScan, error) {
	for {
		m.mu.Lock()
		if m.scan != nil && m.now().Sub(m.scan.at) < webScanReuse {
			scan := m.scan
			m.mu.Unlock()
			return scan, nil
		}
		if wait := m.scanning; wait != nil {
			m.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		m.scanning = done
		m.mu.Unlock()
		listeners, services, err := m.collect(ctx)
		m.mu.Lock()
		m.scanning = nil
		if err == nil {
			m.scan = &webScan{at: m.now(), listeners: listeners, services: services}
			m.forgetProbes(listeners)
			if m.known == nil {
				m.known = map[int]*worktreeProcess{}
			}
			maps.Copy(m.known, services)
		}
		scan := m.scan
		m.mu.Unlock()
		close(done)
		return scan, err
	}
}

// forgetProbes drops results for servers that stopped listening.
func (m *WebServerMonitor) forgetProbes(listeners []webOwnedListener) {
	live := make(map[webProbeKey]bool, len(listeners))
	for _, l := range listeners {
		live[l.probeKey()] = true
	}
	for key := range m.probes {
		if !live[key] {
			delete(m.probes, key)
		}
	}
}

// collect attributes the host's listening sockets to local Worktrees.
func (m *WebServerMonitor) collect(ctx context.Context) ([]webOwnedListener, map[int]*worktreeProcess, error) {
	var containers []composeContainer
	var wait sync.WaitGroup
	wait.Go(func() { containers = m.compose.containers(ctx) })
	listeners, err := listeningSockets(ctx)
	wait.Wait()
	if err != nil || len(listeners) == 0 && len(containers) == 0 {
		return nil, nil, err
	}
	table, ok := processTable()
	if !ok {
		return nil, nil, nil
	}
	rows := make(map[int]processRow, len(table))
	for _, row := range table {
		rows[row.pid] = row
	}
	worktrees, err := m.localWorktreePaths()
	if err != nil {
		return nil, nil, err
	}
	roots := m.roots()
	owners := map[int]string{}
	var unowned []int
	for _, listener := range listeners {
		pid := listener.pid
		if _, seen := owners[pid]; seen || slices.Contains(unowned, pid) {
			continue
		}
		if _, ok := rows[pid]; !ok || hearthInternalProcess(pid, rows, m.runtimePID, m.desktopPID) {
			owners[pid] = ""
			continue
		}
		if worktree := launchingWorktree(pid, rows, roots, m.runtimePID); worktree != "" {
			owners[pid] = worktree
		} else {
			unowned = append(unowned, pid)
		}
	}
	if len(unowned) > 0 {
		for pid, cwd := range processDirectories(ctx, unowned) {
			owners[pid] = containingWorktree(cwd, worktrees)
		}
	}
	// A detached server may work outside the Worktree; its environment still
	// names the Chat that started it.
	origins := map[int]serviceOrigin{}
	for _, listener := range listeners {
		pid := listener.pid
		if _, read := origins[pid]; !read && (owners[pid] != "" || slices.Contains(unowned, pid)) {
			origins[pid] = readServiceOrigin(processEnvironment(pid))
		}
	}
	localhostFirst(listeners)
	var owned []webOwnedListener
	seen := map[[2]int]bool{}
	for _, listener := range listeners {
		worktree := owners[listener.pid]
		// One server listening on several addresses is one page.
		origin := origins[listener.pid]
		if worktree == "" && !origin.known() || seen[[2]int{listener.pid, listener.port}] {
			continue
		}
		seen[[2]int{listener.pid, listener.port}] = true
		row := rows[listener.pid]
		// A process table without arguments (Windows) reads them for the few
		// processes that listen.
		if len(row.args) <= 1 {
			if args := listenerArguments(listener.pid); len(args) > 0 {
				row.args = args
			}
		}
		ancestors := processAncestors(listener.pid, rows, m.runtimePID)
		owned = append(owned, webOwnedListener{
			webListener: listener, worktree: worktree, name: webServerName(row.exe, row.args), start: processStartMicros(listener.pid), ancestors: ancestors,
			origin: origin, provider: ownProvider(listener.pid), agentPart: origin.tab != "" && terminalAgentPart(origin, ancestors, rows),
		})
	}
	services := m.chatServices(owned, rows, roots)
	if len(containers) > 0 {
		owned = append(owned, composeListeners(containers, m.composeRuns(ctx, rows, roots), worktrees)...)
	}
	return owned, services, nil
}

// chatServices finds the commands Chats' agents started that listen. An
// agent's own helpers stay part of the agent, and what runs in a Terminal or a
// Project command stays part of that. A command listening on several ports is
// named after the lowest.
func (m *WebServerMonitor) chatServices(listeners []webOwnedListener, rows map[int]processRow, roots map[int]*worktreeProcess) map[int]*worktreeProcess {
	services := map[int]*worktreeProcess{}
	ordered := slices.SortedStableFunc(slices.Values(listeners), func(a, b webOwnedListener) int { return cmp.Compare(a.port, b.port) })
	for _, listener := range ordered {
		origin := listener.origin
		if listener.worktree == "" || listener.provider || origin.tab != "" || !origin.known() || origin.thread != "" && !origin.tool {
			continue
		}
		if slices.ContainsFunc(listener.ancestors, func(pid int) bool { return roots[pid] != nil && roots[pid].kind != "chat" }) {
			continue
		}
		pid := m.serviceCommand(listener.pid, rows, roots)
		start := processStartMicros(pid)
		if services[pid] != nil || roots[pid] != nil || start == 0 {
			continue
		}
		services[pid] = &worktreeProcess{worktree: listener.worktree, kind: "service", label: listener.name, service: serviceProcess{pid, start}.id()}
	}
	return services
}

// serviceSweepTimeout bounds how long finding services may delay a sample.
const serviceSweepTimeout = 2 * time.Second

// knownServices returns the services found so far whose command still runs,
// after looking for new ones when sweep is set.
func (m *WebServerMonitor) knownServices(ctx context.Context, sweep bool) map[int]*worktreeProcess {
	if sweep {
		ctx, cancel := context.WithTimeout(ctx, serviceSweepTimeout)
		defer cancel()
		// Without a new sweep, the services found before still count.
		_, _ = m.sweep(ctx)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	maps.DeleteFunc(m.known, func(pid int, service *worktreeProcess) bool {
		return serviceProcess{pid, processStartMicros(pid)}.id() != service.service
	})
	return maps.Clone(m.known)
}

// localWorktreePaths maps each Worktree on this host to its resolved path. A
// Chat's folder that was also added as a Project counts as the Project's.
func (m *WebServerMonitor) localWorktreePaths() (map[string]string, error) {
	projects, err := m.projects()
	if err != nil {
		return nil, err
	}
	paths, named := map[string]string{}, map[string]bool{}
	for _, project := range projects {
		local := map[string]bool{}
		if project.HostBindings != nil {
			for _, binding := range *project.HostBindings {
				local[binding.ID] = binding.Host.Kind == "local"
			}
		}
		for _, worktree := range project.Worktrees {
			// Nearly everything a person runs works under their home directory,
			// so being there says nothing about who started it.
			if worktree.ID == c.HomeWorktreeID || worktree.BindingID != nil && !local[*worktree.BindingID] {
				continue
			}
			path := resolvedPath(worktree.Path)
			paths[worktree.ID] = path
			named[path] = named[path] || !project.Standalone()
		}
	}
	for _, project := range projects {
		if project.Standalone() {
			for _, worktree := range project.Worktrees {
				if named[paths[worktree.ID]] {
					delete(paths, worktree.ID)
				}
			}
		}
	}
	return paths, nil
}

// launchingWorktree returns the Worktree whose Terminal or command started
// pid, directly or through its descendants.
func launchingWorktree(pid int, rows map[int]processRow, roots map[int]*worktreeProcess, runtimePID int) string {
	for range 64 {
		if root := roots[pid]; root != nil && root.worktree != "" && root.kind != "browser" {
			return root.worktree
		}
		row, ok := rows[pid]
		if !ok || row.ppid <= 1 || row.ppid == runtimePID {
			return ""
		}
		pid = row.ppid
	}
	return ""
}

// processAncestors returns pid and its parents, nearest first, stopping
// before the Runtime or launchd.
func processAncestors(pid int, rows map[int]processRow, runtimePID int) []int {
	var chain []int
	for range 64 {
		if pid <= 1 || pid == runtimePID {
			break
		}
		chain = append(chain, pid)
		row, ok := rows[pid]
		if !ok {
			break
		}
		pid = row.ppid
	}
	return chain
}

// terminalAgentPart reports an agent that runs in a Terminal, or a process
// Claude or Codex started for itself there: both mark what their shell tool
// runs.
func terminalAgentPart(origin serviceOrigin, ancestors []int, rows map[int]processRow) bool {
	for i, pid := range ancestors {
		if name := agentName(rows[pid]); name != "" {
			return i == 0 || !origin.tool && (name == "claude" || name == "codex")
		}
	}
	return false
}

// listenerOwner names the owner of the nearest process among the listener's
// ancestors, or nothing when no owner started it.
func listenerOwner(ancestors []int, owners map[int]string) string {
	for _, pid := range ancestors {
		if owner, ok := owners[pid]; ok {
			return owner
		}
	}
	return ""
}

// CommandPorts lists the ports each running command of the Worktree listens
// on. commands maps each command's process to the command.
func (m *WebServerMonitor) CommandPorts(ctx context.Context, worktree string, commands map[int]string) ([]c.ScriptRunPorts, error) {
	result := []c.ScriptRunPorts{}
	byScript, err := m.ownedPorts(ctx, commands, func(listener webOwnedListener) bool { return listener.worktree == worktree })
	for script, ports := range byScript {
		result = append(result, c.ScriptRunPorts{ScriptID: script, Ports: ports})
	}
	slices.SortFunc(result, func(a, b c.ScriptRunPorts) int { return cmp.Compare(a.ScriptID, b.ScriptID) })
	return result, err
}

// SourcePorts lists the ports of every Worktree source resource usage shows:
// its Terminals, commands, Agents, and the services Agents started.
func (m *WebServerMonitor) SourcePorts(ctx context.Context) (c.ResourcePorts, error) {
	sources := map[int]string{}
	for pid, root := range m.roots() {
		if root.worktree != "" {
			sources[pid] = root.groupID()
		}
	}
	scan, err := m.sweep(ctx)
	if err != nil {
		return c.ResourcePorts{}, err
	}
	if scan != nil {
		for pid, service := range scan.services {
			sources[pid] = service.groupID()
		}
	}
	return m.ownedPorts(ctx, sources, func(webOwnedListener) bool { return true })
}

// ownedPorts groups listening ports by the owner whose process, or a
// descendant of it, listens. A port that serves a web page carries its URL.
func (m *WebServerMonitor) ownedPorts(ctx context.Context, owners map[int]string, include func(webOwnedListener) bool) (map[string][]c.ListeningPort, error) {
	result := map[string][]c.ListeningPort{}
	if len(owners) == 0 {
		return result, nil
	}
	scan, err := m.sweep(ctx)
	if err != nil || scan == nil {
		return result, err
	}
	var owned []webOwnedListener
	var names []string
	for _, listener := range scan.listeners {
		if owner := listenerOwner(listener.ancestors, owners); owner != "" && include(listener) {
			owned, names = append(owned, listener), append(names, owner)
		}
	}
	m.probeListeners(ctx, owned)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, listener := range owned {
		ports := result[names[i]]
		if slices.ContainsFunc(ports, func(p c.ListeningPort) bool { return p.Port == listener.port }) {
			continue
		}
		port := c.ListeningPort{Port: listener.port, Host: webDisplayHost(listener.host)}
		if probe := m.probes[listener.probeKey()]; probe != nil && probe.html {
			port.URL = probe.scheme + "://" + net.JoinHostPort(webDisplayHost(listener.host), strconv.Itoa(listener.port))
		}
		result[names[i]] = append(ports, port)
	}
	for _, ports := range result {
		slices.SortFunc(ports, func(a, b c.ListeningPort) int { return cmp.Compare(a.Port, b.Port) })
	}
	return result, nil
}

// HostPorts lists every port this computer listens on, except what Hearth and
// its agents opened for themselves.
func (m *WebServerMonitor) HostPorts(ctx context.Context) ([]c.SSHHostPort, error) {
	listeners, err := listeningSockets(ctx)
	if err != nil {
		return nil, err
	}
	rows := map[int]processRow{}
	table, _ := processTable()
	for _, row := range table {
		rows[row.pid] = row
	}
	localhostFirst(listeners)
	ports := []c.SSHHostPort{}
	for _, listener := range listeners {
		// A process of another user is not known, and never Hearth's.
		if listener.pid != 0 && hearthInternalProcess(listener.pid, rows, m.runtimePID, m.desktopPID) || ownProvider(listener.pid) ||
			slices.ContainsFunc(ports, func(p c.SSHHostPort) bool { return p.Port == listener.port }) {
			continue
		}
		port := c.SSHHostPort{Port: listener.port, Host: webDisplayHost(listener.host)}
		if row, ok := rows[listener.pid]; ok {
			if len(row.args) <= 1 {
				if args := listenerArguments(listener.pid); len(args) > 0 {
					row.args = args
				}
			}
			port.Name = webServerName(row.exe, row.args)
		}
		ports = append(ports, port)
	}
	slices.SortFunc(ports, func(a, b c.SSHHostPort) int { return cmp.Compare(a.Port, b.Port) })
	return ports, nil
}

// containingWorktree returns the Worktree with the longest path holding dir.
// Windows paths compare without case, as its file system does.
func containingWorktree(dir string, worktrees map[string]string) string {
	if goruntime.GOOS == "windows" {
		lowered := make(map[string]string, len(worktrees))
		for id, path := range worktrees {
			lowered[id] = strings.ToLower(path)
		}
		dir, worktrees = strings.ToLower(dir), lowered
	}
	best, length := "", -1
	for id, path := range worktrees {
		if (dir == path || strings.HasPrefix(dir, path+string(filepath.Separator))) && len(path) > length {
			best, length = id, len(path)
		}
	}
	return best
}

// hearthInternalProcess reports Hearth's own processes: the Runtime, the
// desktop, and what the desktop runs other than through the Runtime, such
// as its browser helpers. Terminals, commands, and Agents descend from the
// Runtime and are the user's.
func hearthInternalProcess(pid int, rows map[int]processRow, runtimePID, desktopPID int) bool {
	if pid == runtimePID || pid == desktopPID {
		return true
	}
	for range 64 {
		row, ok := rows[pid]
		if !ok || row.ppid <= 1 {
			return false
		}
		switch row.ppid {
		case runtimePID:
			return false
		case desktopPID:
			return true
		}
		pid = row.ppid
	}
	return false
}

var webInterpreters = []string{"node", "bun", "deno", "python", "ruby", "php", "java", "perl"}

// webValueFlags are interpreter options whose next argument is their value,
// not the script: node -r dotenv/config server.js runs server.js.
var webValueFlags = map[string]bool{
	"-r": true, "--require": true, "--import": true, "--loader": true, "--experimental-loader": true,
	"--env-file": true, "--inspect-port": true, "--conditions": true, "-C": true, "--title": true,
	"-W": true, "-X": true, "-I": true, "-cp": true, "-classpath": true, "--class-path": true,
}

// webServerName names the program a process runs: the script an interpreter
// runs, or the executable itself.
func webServerName(exe string, args []string) string {
	name := filepath.Base(exe)
	if len(args) > 0 && args[0] != "" {
		name = filepath.Base(args[0])
	}
	// Framework Python runs as Python.app/Contents/MacOS/Python.
	lower := strings.ToLower(name)
	interpreter := slices.ContainsFunc(webInterpreters, func(prefix string) bool { return strings.HasPrefix(lower, prefix) })
	if !interpreter {
		return name
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "-m" && i+1 < len(args) {
			return args[i+1]
		}
		if arg == "-e" || arg == "-c" || arg == "--eval" {
			return name // What follows is a program, not a file.
		}
		if webValueFlags[arg] {
			i++
			continue
		}
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		script := filepath.Base(arg)
		script = strings.TrimSuffix(script, filepath.Ext(script))
		// Package entry points name their package: vite/bin/vite.js, next/dist/bin/next.
		if script == "cli" || script == "index" || script == "main" {
			if parent := filepath.Base(filepath.Dir(filepath.Dir(arg))); parent != "." && parent != "/" {
				return parent
			}
		}
		return script
	}
	return name
}

// webDisplayHost presents loopback and wildcard addresses as localhost.
func webDisplayHost(host string) string {
	switch strings.Trim(host, "[]") {
	case "*", "0.0.0.0", "127.0.0.1", "::", "::1", "localhost":
		return "localhost"
	}
	return strings.Trim(host, "[]")
}

// localhostFirst orders listeners so that a server reachable as localhost,
// among its other addresses, is presented as localhost.
func localhostFirst(listeners []webListener) {
	rank := func(l webListener) int {
		if webDisplayHost(l.host) == "localhost" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(listeners, func(a, b webListener) int { return cmp.Compare(rank(a), rank(b)) })
}

// probeListeners asks each server, in parallel, whether it serves HTML until
// it answers. A server that has answered is not asked again while it lives.
func (m *WebServerMonitor) probeListeners(ctx context.Context, listeners []webOwnedListener) {
	var wait sync.WaitGroup
	slots := make(chan struct{}, webProbeLimit)
	now := m.now()
	m.mu.Lock()
	for _, listener := range listeners {
		key := listener.probeKey()
		probe := m.probes[key]
		if probe == nil {
			probe = &webProbe{}
			m.probes[key] = probe
		}
		if probe.done || probe.running || now.Before(probe.retryAt) {
			continue
		}
		probe.running = true
		wait.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			result := m.probe(ctx, webDisplayHost(listener.host), listener.port)
			m.mu.Lock()
			defer m.mu.Unlock()
			probe.running = false
			// A canceled request says nothing about the server.
			if ctx.Err() != nil {
				return
			}
			if result.retry {
				probe.attempts++
				probe.retryAt = m.now().Add(min(webProbeBackoff, (3*time.Second)<<min(probe.attempts-1, 4)))
				return
			}
			probe.done, probe.html, probe.scheme = true, result.html, result.scheme
		})
	}
	m.mu.Unlock()
	wait.Wait()
}

type webProbeResult struct {
	html, retry bool
	scheme      string
}

// probeWebPage sends HEAD, then GET only when HEAD cannot tell whether the
// server answers with HTML. It reads headers alone and never a body.
//
// The answer is final once a server replies over HTTP or replies with
// something else. Silence, a dropped connection, or an error status over
// both schemes leaves it undecided, as a server still starting may be.
// An error status over plain HTTP is not taken as the scheme's answer,
// since TLS servers answer plain requests with 400.
func probeWebPage(ctx context.Context, host string, port int) webProbeResult {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	var fallback *webProbeResult
	replied := false
	for _, scheme := range []string{"http", "https"} {
		kind, status, err := webPageKind(ctx, scheme, address)
		switch {
		case err != nil && timedOut(err):
			return webProbeResult{retry: true}
		case err != nil:
			// Another protocol replied; a TLS server fails plain HTTP this way.
			replied = replied || strings.Contains(err.Error(), "malformed HTTP") || strings.Contains(err.Error(), "tls:")
		case status < 400:
			return webProbeResult{html: kind == "html", scheme: scheme}
		case fallback == nil || !fallback.html && kind == "html":
			// Of two error statuses, the one with a page is the server's own.
			fallback = &webProbeResult{html: kind == "html", scheme: scheme}
		}
	}
	if fallback != nil {
		return *fallback
	}
	return webProbeResult{retry: !replied}
}

// webPageKind asks with HEAD, and with GET when HEAD leaves the content
// type unknown, returning html, other, or empty with the last status.
func webPageKind(ctx context.Context, scheme, address string) (string, int, error) {
	kind, status, err := webRequest(ctx, http.MethodHead, scheme, address)
	if err != nil || kind != "" {
		return kind, status, err
	}
	return webRequest(ctx, http.MethodGet, scheme, address)
}

// webRequest returns html or other for a response that states its content
// type, and empty when it does not or the method is not served.
func webRequest(ctx context.Context, method, scheme, address string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, webProbeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, scheme+"://"+address+"/", nil)
	if err != nil {
		return "", 0, err
	}
	request.Header.Set("Accept", "text/html")
	response, err := webClient.Do(request)
	if err != nil {
		return "", 0, err
	}
	_ = response.Body.Close()
	contentType := response.Header.Get("Content-Type")
	switch {
	case strings.Contains(strings.ToLower(contentType), "text/html"):
		return "html", response.StatusCode, nil
	case contentType == "" || response.StatusCode == http.StatusMethodNotAllowed || response.StatusCode == http.StatusNotImplemented:
		return "", response.StatusCode, nil
	}
	return "other", response.StatusCode, nil
}

// webClient talks only to the local server: no proxy, no reused connection,
// any certificate, and at most two redirects on the same host.
var webClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil, DisableKeepAlives: true, DisableCompression: true,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // probing a local dev server
		ResponseHeaderTimeout: webProbeTimeout,
	},
	CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) > 2 || request.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func timedOut(err error) bool {
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout()
}
