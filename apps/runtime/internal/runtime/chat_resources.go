package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
)

// Processes started in a Chat keep these variables when they detach from the
// process that started them, so their Chat stays known.
const (
	terminalTabVariable = "HEARTH_TERMINAL_TAB"
	// chatThreadVariable holds "<Provider kind>:<Thread ID>".
	chatThreadVariable = "HEARTH_CHAT_THREAD"
)

// ForgetInheritedChat drops the markers of a Terminal that Hearth itself was
// started from. Call it before starting any process.
func ForgetInheritedChat() {
	for _, name := range []string{terminalTabVariable, chatThreadVariable, browserBridgeAddress, browserBridgeToken, "CLAUDECODE", "CODEX_THREAD_ID", "OPENCODE_SESSION_ID"} {
		_ = os.Unsetenv(name)
	}
}

// serviceOrigin is what a process's environment tells about who started it.
type serviceOrigin struct {
	// tab is the Terminal it started in; thread the Chat whose own Provider
	// process started it; session the Provider's own ID of the conversation,
	// where one Provider process serves several Chats.
	tab, thread, session string
	// tool marks a process an agent's shell tool started. An agent's other
	// children, such as MCP servers, are part of the agent.
	tool bool
	// marked is a tool process whose agent says so itself.
	marked bool
}

func (o serviceOrigin) known() bool { return o.tab != "" || o.thread != "" || o.session != "" }

func readServiceOrigin(environment []string) serviceOrigin {
	var origin serviceOrigin
	kind, claude, helper := "", false, false
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case "CLAUDE_PROJECT_DIR":
			helper = value != ""
		case terminalTabVariable:
			origin.tab = value
		case chatThreadVariable:
			kind, origin.thread, _ = strings.Cut(value, ":")
		case "CODEX_THREAD_ID", "OPENCODE_SESSION_ID":
			origin.session, origin.marked = value, origin.marked || value != ""
		case "CLAUDECODE":
			claude = value != ""
		}
	}
	// Claude marks all its children, and gives this directory to its MCP servers and
	// hooks, but not to what its shell tool runs.
	origin.marked = origin.marked || claude && !helper
	// Other Providers may not mark what their shell tools run.
	origin.tool = origin.marked || kind != "" && kind != "claude"
	return origin
}

// ChatResources finds and ends what Chats and Projects leave running.
type ChatResources struct {
	storage   *SQLiteStorage
	sessions  *ChatViewStore
	terminals *TerminalService
	scripts   *ScriptService
	web       *WebServerMonitor
	relay     func(context.Context, string) (*RemoteRPCClient, error)
	chats     *ChatService
}

func NewChatResources(storage *SQLiteStorage, sessions *ChatViewStore, terminals *TerminalService, scripts *ScriptService, web *WebServerMonitor, relay func(context.Context, string) (*RemoteRPCClient, error)) *ChatResources {
	return &ChatResources{storage: storage, sessions: sessions, terminals: terminals, scripts: scripts, web: web, relay: relay}
}

// AttachChats tells which Chats have work in progress that is not a Turn.
func (r *ChatResources) AttachChats(chats *ChatService) { r.chats = chats }

func (r *ChatResources) Handle(ctx context.Context, request c.Request) (any, error) {
	var input c.ChatResourcesRequest
	if err := json.Unmarshal(request.Params, &input); err != nil {
		return nil, err
	}
	if len(request.Host) != 0 || input.WorktreeID == "" || (input.ThreadID == "") == (input.TabID == "") {
		return nil, errors.New("choose a Chat")
	}
	switch request.Method {
	case "chatView.inspectClose":
		return r.inspectEnding(ctx, input)
	case "chatView.close":
		return r.sessions.CloseChatView(input.WorktreeID, input.ThreadID, input.DiscardDrafts)
	case "chatView.services":
		owner, err := r.owner(input)
		if err != nil {
			return nil, err
		}
		services, err := r.services(ctx, input.WorktreeID, owner)
		if err != nil {
			return nil, err
		}
		tasks, err := r.tasks(ctx, input.WorktreeID, owner, services, chatTaskAge)
		return append(services, tasks...), err
	case "chatView.stopServices":
		return nil, r.web.stopServices(ctx, input.ServiceIDs)
	}
	return nil, errors.New("unsupported Chat resource method")
}

// chatOwner is the set of Threads and Terminals that make up one Chat.
type chatOwner struct{ threads, tabs map[string]bool }

func (r *ChatResources) threads(input c.ChatResourcesRequest) ([]string, error) {
	if input.ThreadID == "" {
		return nil, nil
	}
	ids := []string{input.ThreadID}
	// A Chat on an SSH host keeps its Threads there.
	if AssertLocalWorktree(r.storage, input.WorktreeID) != nil || !input.Versions {
		return ids, nil
	}
	snapshot, err := r.storage.ReadChatSnapshot(input.ThreadID, 1, nil)
	if err != nil {
		return nil, err
	}
	// Archiving or removing a Chat waits for its response; nothing it runs
	// may end for an action that is refused.
	thread := snapshot.Thread
	if input.Archive && thread.ArchivedAt == nil {
		if thread.MessageCount == 0 && thread.Rewinds == 0 && thread.ParentThreadID == nil {
			return nil, sshPromptError("CHAT_ARCHIVE_EMPTY", "An empty conversation cannot be archived.")
		}
		if slices.ContainsFunc(snapshot.PendingInteractions, func(a c.ChatActivity) bool { return a.Status == "pending" }) {
			return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
		}
	}
	members, err := chatBranchMembers(r.storage, thread)
	if err != nil {
		return nil, err
	}
	r.storage.mu.Lock()
	sides, err := r.storage.sideChatsOfLocked(members)
	r.storage.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, member := range append(slices.Clone(members), sides...) {
		if member.Status == "running" || member.ActiveTurnID != nil || r.chats != nil && r.chats.working(member.ID) {
			return nil, sshPromptError("CHAT_ARCHIVE_BUSY", "Finish the active task before changing this conversation.")
		}
	}
	for _, member := range members[1:] {
		ids = append(ids, member.ID)
	}
	return ids, nil
}

func (r *ChatResources) owner(input c.ChatResourcesRequest) (chatOwner, error) {
	owner := chatOwner{threads: map[string]bool{}, tabs: map[string]bool{}}
	threads, err := r.threads(input)
	if err != nil {
		return owner, err
	}
	for _, id := range threads {
		owner.threads[id] = true
	}
	if len(threads) > 0 && AssertLocalWorktree(r.storage, input.WorktreeID) == nil {
		// What the Chat's own agents started is the Chat's.
		all, err := r.storage.ListChatThreads(input.WorktreeID)
		if err != nil {
			return owner, err
		}
		for grown := true; grown; {
			grown = false
			for _, thread := range all {
				if thread.ParentThreadID != nil && owner.threads[*thread.ParentThreadID] && !owner.threads[thread.ID] {
					owner.threads[thread.ID], grown = true, true
				}
			}
		}
	}
	views, err := r.sessions.chatViews(input.WorktreeID, threads, input.TabID)
	if err != nil {
		return owner, err
	}
	for _, view := range views {
		for _, item := range view.Tabs {
			if tab, ok := chatTerminal(item); ok {
				owner.tabs[tab.ID] = true
			}
		}
	}
	if input.TabID != "" {
		owner.tabs[input.TabID] = true
	}
	return owner, nil
}

func (r *ChatResources) inspectEnding(ctx context.Context, input c.ChatResourcesRequest) (*c.ChatEnding, error) {
	threads, err := r.threads(input)
	if err != nil {
		return nil, err
	}
	ending, terminals, err := r.sessions.chatEnding(input.WorktreeID, threads, input.TabID)
	if err != nil {
		return nil, err
	}
	for _, tab := range terminals {
		if busy := r.terminals.busyTab(ctx, input.WorktreeID, tab); busy != nil {
			ending.Terminals = append(ending.Terminals, *busy)
		}
	}
	owner, err := r.owner(input)
	if err != nil {
		return nil, err
	}
	if ending.Services, err = r.services(ctx, input.WorktreeID, owner); err != nil {
		return nil, err
	}
	// What is about to lose its Chat counts however briefly it has run.
	tasks, err := r.tasks(ctx, input.WorktreeID, owner, ending.Services, 0)
	if err != nil {
		return nil, err
	}
	ending.Services = append(ending.Services, tasks...)
	runs, err := r.scripts.running(ctx, input.WorktreeID)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if owner.threads[run.ThreadID] {
			ending.Commands = append(ending.Commands, run)
		}
	}
	return ending, ctx.Err()
}

// services lists the servers the Chat started. One whose Chat is unknown is
// no Chat's: working in the Worktree does not tell who started it.
func (r *ChatResources) services(ctx context.Context, worktree string, owner chatOwner) ([]c.ChatService, error) {
	result := []c.ChatService{}
	if AssertLocalWorktree(r.storage, worktree) != nil {
		return result, nil
	}
	commands := r.terminals.commandProcesses(worktree)
	found, err := r.web.services(ctx, func(listener webOwnedListener) bool {
		if listenerOwner(listener.ancestors, commands) != "" {
			return false
		}
		origin := listener.origin
		switch {
		case origin.tab != "":
			return !listener.agentPart && owner.tabs[origin.tab]
		case origin.thread != "":
			return origin.tool && owner.threads[origin.thread]
		case origin.session != "":
			thread, err := r.storage.threadOfNativeSession(ctx, origin.session)
			return err == nil && thread != "" && owner.threads[thread]
		}
		return false
	})
	return append(result, found...), err
}

// chatTaskAge is how long a command without ports runs before the Chat lists
// it, so an agent's ordinary commands do not come and go there.
const chatTaskAge = 30 * time.Second

// tasks lists the commands the Chat's agents started that still run and are
// not part of a listed service. Only what an agent marks as run by its shell
// tool counts; its own helpers and a person's shells do not.
func (r *ChatResources) tasks(ctx context.Context, worktree string, owner chatOwner, services []c.ChatService, age time.Duration) ([]c.ChatService, error) {
	if AssertLocalWorktree(r.storage, worktree) != nil {
		return nil, nil
	}
	table, ok := processTable()
	if !ok {
		return nil, nil
	}
	rows := make(map[int]processRow, len(table))
	for _, row := range table {
		rows[row.pid] = row
	}
	roots := r.web.roots()
	taken := map[int]bool{}
	for _, service := range services {
		pidText, _, _ := strings.Cut(service.ID, ":")
		if pid, err := strconv.Atoi(pidText); err == nil {
			taken[r.web.serviceCommand(pid, rows, roots)] = true
		}
	}
	commands := r.terminals.commandProcesses(worktree)
	native := map[string]string{}
	var result []c.ChatService
	for _, row := range table {
		if row.pid <= 1 || row.pid == r.web.runtimePID || row.pid == r.web.desktop.PID() || roots[row.pid] != nil || ownProvider(row.pid) {
			continue
		}
		origin := readServiceOrigin(processEnvironment(row.pid))
		if !origin.marked || !origin.known() {
			continue
		}
		mine := owner.tabs[origin.tab]
		switch {
		case origin.tab != "":
		case origin.thread != "":
			mine = owner.threads[origin.thread]
		default:
			thread, read := native[origin.session]
			if !read {
				var err error
				if thread, err = r.storage.threadOfNativeSession(ctx, origin.session); err != nil {
					return nil, err
				}
				native[origin.session] = thread
			}
			mine = thread != "" && owner.threads[thread]
		}
		if !mine || listenerOwner(processAncestors(row.pid, rows, r.web.runtimePID), commands) != "" {
			continue
		}
		pid := r.web.serviceCommand(row.pid, rows, roots)
		if taken[pid] {
			continue
		}
		taken[pid] = true
		start := processStartMicros(pid)
		if start == 0 || time.Since(time.UnixMicro(start)) < age {
			continue
		}
		result = append(result, c.ChatService{
			ID: serviceProcess{pid, start}.id(), Name: taskName(rows[pid]), Ports: []c.ListeningPort{}, StartedAt: start / 1000,
		})
	}
	slices.SortFunc(result, func(a, b c.ChatService) int {
		return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), strings.Compare(a.ID, b.ID))
	})
	return result, ctx.Err()
}

// taskName is the program a command runs with its arguments, which tell a
// watcher from a build.
func taskName(row processRow) string {
	name := webServerName(row.exe, row.args)
	for i, arg := range row.args {
		base := filepath.Base(arg)
		if base != name && strings.TrimSuffix(base, filepath.Ext(base)) != name {
			continue
		}
		if rest := strings.TrimSpace(strings.Join(row.args[i+1:], " ")); rest != "" {
			name = strings.TrimSuffix(name, "-cli") + " " + strings.Join(strings.Fields(rest), " ")
		}
		break
	}
	if text := []rune(name); len(text) > 120 {
		name = string(text[:120]) + "…"
	}
	return name
}

// chatTitle reads a Chat's current title, or nothing when it is gone.
func (s *SQLiteStorage) chatTitle(thread string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var title string
	_ = s.conn.QueryRowContext(context.Background(), `SELECT COALESCE(json_extract(snapshot_json,'$.title'),'') FROM chat_threads WHERE thread_id=?`, thread).Scan(&title)
	return title
}

// threadOfNativeSession names the Chat Thread a Codex or OpenCode session
// belongs to. A sub-agent's session is its Chat's.
func (s *SQLiteStorage) threadOfNativeSession(ctx context.Context, native string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, `SELECT thread_id FROM (`+allChatSessions+`) WHERE json_extract(snapshot_json,'$.resumeCursor.provider') IN ('codex','opencode') AND json_extract(snapshot_json,'$.resumeCursor.threadId')=?
	UNION SELECT parent_thread_id FROM chat_provider_agents WHERE agent_id=? AND json_extract(snapshot_json,'$.providerKind') IN ('codex','opencode')`, native, native)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	thread := ""
	for rows.Next() {
		if thread != "" {
			return "", nil // Two Chats continue this session; neither is certain.
		}
		if err := rows.Scan(&thread); err != nil {
			return "", err
		}
	}
	return thread, rows.Err()
}

// chatViews returns the views that present any of the Threads, or the agent
// Terminal session.
func (s *ChatViewStore) chatViews(worktree string, threads []string, tab string) ([]*c.ChatView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chatViewsLocked(worktree, threads, tab)
}

func (s *ChatViewStore) chatViewsLocked(worktree string, threads []string, tab string) ([]*c.ChatView, error) {
	views, err := s.viewsLocked(worktree)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(views, func(view *c.ChatView) bool {
		if tab != "" {
			return view.ViewID != c.TerminalViewID(tab)
		}
		return !slices.ContainsFunc(threads, func(id string) bool { return readyChatTabForThread(view, id) != nil })
	}), nil
}

// chatEnding lists what goes away with a Chat's views, and their Terminals.
func (s *ChatViewStore) chatEnding(worktree string, threads []string, tab string) (*c.ChatEnding, []*c.TerminalTab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ending := &c.ChatEnding{TabIDs: []string{}, DirtyFiles: []*c.FileTab{}, Terminals: []c.TerminalBusyTab{}, Services: []c.ChatService{}}
	views, err := s.chatViewsLocked(worktree, threads, tab)
	if err != nil {
		return nil, nil, err
	}
	leaving := map[string]bool{}
	for _, view := range views {
		leaving[view.ViewID] = true
	}
	// A Tab two of the Chat's own views share still goes away with both.
	kept := func(id string) bool {
		for _, viewID := range s.worktreeViews[worktree] {
			if view := s.views[viewID]; view != nil && !leaving[viewID] && core.HasViewTab(view, id) {
				return true
			}
		}
		return false
	}
	var terminals []*c.TerminalTab
	seen := map[string]bool{}
	for _, view := range views {
		for _, item := range view.Tabs {
			id := item.TabIdentity().ID
			if seen[id] || c.IsScriptRunTab(id) || kept(id) {
				continue
			}
			seen[id] = true
			ending.TabIDs = append(ending.TabIDs, id)
			if terminal, ok := chatTerminal(item); ok {
				terminals = append(terminals, terminal)
			}
			if _, ok := item.(*c.FileTab); ok {
				if file := s.files[fileRef{worktree, id}]; file != nil && file.DirtyDraftContent != nil {
					copy := *file
					ending.DirtyFiles = append(ending.DirtyFiles, &copy)
				}
			}
		}
	}
	return ending, terminals, nil
}

// CloseChatView closes a Chat: its view goes away with the Terminals it
// holds, while the conversation stays. It returns the view the Worktree
// presents next. A Chat without a view is already closed.
func (s *ChatViewStore) CloseChatView(worktree, thread string, discardDrafts bool) (*c.ChatView, error) {
	s.mu.Lock()
	result, err := func() (*c.ChatView, error) {
		if _, err := s.getWorktreeLocked(worktree); err != nil {
			return nil, err
		}
		view, err := s.viewForThreadLocked(worktree, thread)
		if err != nil {
			return nil, err
		}
		if view == nil {
			return s.getWorktreeLocked(worktree)
		}
		if !discardDrafts && slices.ContainsFunc(view.Tabs, func(item c.ViewTab) bool {
			file, ok := item.(*c.FileTab)
			return ok && s.dirtyUnsharedFileLocked(view, file.ID)
		}) {
			return nil, &c.RuntimeError{Code: "CHAT_VIEW_FILES_DIRTY", Message: "Save or discard this Chat's files before closing it."}
		}
		s.forgetViewsLocked([]string{view.ViewID}, false)
		presented, err := s.getWorktreeLocked(worktree)
		if err != nil {
			return nil, err
		}
		s.persistViewRemovalLocked(worktree, view.ViewID)
		return presented, nil
	}()
	s.mu.Unlock()
	s.drainNotifications()
	return result, err
}

// serviceID names a listening process; a process that reuses its PID differs.
func (l webOwnedListener) serviceID() string {
	return serviceProcess{l.pid, l.start}.id()
}

// services groups listening processes include accepts by process.
func (m *WebServerMonitor) services(ctx context.Context, include func(webOwnedListener) bool) ([]c.ChatService, error) {
	scan, err := m.sweep(ctx)
	if err != nil || scan == nil {
		return nil, err
	}
	var owned []webOwnedListener
	for _, listener := range scan.listeners {
		if listener.container != "" || listener.pid <= 0 || listener.provider {
			continue
		}
		if include(listener) {
			owned = append(owned, listener)
		}
	}
	m.probeListeners(ctx, owned)
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []c.ChatService
	for _, listener := range owned {
		id := listener.serviceID()
		index := slices.IndexFunc(result, func(s c.ChatService) bool { return s.ID == id })
		if index < 0 {
			index = len(result)
			result = append(result, c.ChatService{ID: id, Name: listener.name})
		}
		host := webDisplayHost(listener.host)
		port := c.ListeningPort{Port: listener.port, Host: host}
		if probe := m.probes[listener.probeKey()]; probe != nil && probe.html {
			port.URL = probe.scheme + "://" + net.JoinHostPort(host, strconv.Itoa(listener.port))
		}
		result[index].Ports = append(result[index].Ports, port)
	}
	for _, service := range result {
		slices.SortFunc(service.Ports, func(a, b c.ListeningPort) int { return cmp.Compare(a.Port, b.Port) })
	}
	slices.SortFunc(result, func(a, b c.ChatService) int {
		return cmp.Or(cmp.Compare(a.Ports[0].Port, b.Ports[0].Port), strings.Compare(a.ID, b.ID))
	})
	return result, nil
}

// serviceStopTimeout bounds how long a service may take to leave on its own.
const serviceStopTimeout = 3 * time.Second

type serviceProcess struct {
	pid   int
	start int64
}

func (p serviceProcess) id() string {
	return strconv.Itoa(p.pid) + ":" + strconv.FormatInt(p.start, 10)
}

func (p serviceProcess) alive() bool {
	start := processStartMicros(p.pid)
	return start != 0 && start == p.start
}

// stopServices ends the named services with the command that started each, so
// a supervisor such as npm or nodemon does not start it again.
func (m *WebServerMonitor) stopServices(ctx context.Context, ids []string) error {
	table, ok := processTable()
	if !ok {
		return errors.New("processes cannot be read")
	}
	rows := make(map[int]processRow, len(table))
	children := map[int][]int{}
	for _, row := range table {
		rows[row.pid] = row
		children[row.ppid] = append(children[row.ppid], row.pid)
	}
	roots := m.roots()
	// A server that took the place of its Terminal's shell, as exec does, is
	// the Terminal's own process.
	replacesShell := func(pid int) bool { return roots[pid] != nil && roots[pid].kind == "terminal" }
	targets := map[int]serviceProcess{}
	for _, id := range ids {
		pidText, startText, _ := strings.Cut(id, ":")
		pid, _ := strconv.Atoi(pidText)
		start, _ := strconv.ParseInt(startText, 10, 64)
		if pid <= 1 || start == 0 || pid == m.runtimePID || pid == m.desktop.PID() || roots[pid] != nil && !replacesShell(pid) || ownProvider(pid) {
			return errors.New("unknown service")
		}
		if !(serviceProcess{pid, start}).alive() {
			continue // It already ended.
		}
		queue := []int{m.serviceCommand(pid, rows, roots)}
		for len(queue) > 0 {
			next := queue[0]
			queue = queue[1:]
			if _, seen := targets[next]; seen || roots[next] != nil && next != pid {
				continue
			}
			if start := processStartMicros(next); start != 0 {
				targets[next] = serviceProcess{next, start}
			}
			queue = append(queue, children[next]...)
		}
	}
	signal := func(force bool) {
		for _, target := range targets {
			if !target.alive() {
				continue
			}
			process, err := os.FindProcess(target.pid)
			if err != nil {
				continue
			}
			if force || process.Signal(syscall.SIGTERM) != nil {
				_ = process.Kill()
			}
		}
	}
	running := func() bool {
		for _, target := range targets {
			if target.alive() {
				return true
			}
		}
		return false
	}
	wait := func(limit time.Duration) bool {
		deadline := time.Now().Add(limit)
		for running() {
			if time.Now().After(deadline) || ctx.Err() != nil {
				return false
			}
			time.Sleep(50 * time.Millisecond)
		}
		return true
	}
	defer func() {
		// The next list must not show what just ended.
		m.mu.Lock()
		m.scan = nil
		m.mu.Unlock()
	}()
	signal(false)
	if wait(serviceStopTimeout) {
		return nil
	}
	signal(true)
	if wait(time.Second) {
		return nil
	}
	return &c.RuntimeError{Code: "SERVICE_STOP_TIMEOUT", Message: "The service did not stop."}
}

// serviceCommand climbs from a listening process to the command that started
// it, staying below the shell, terminal multiplexer or agent that ran the
// command.
func (m *WebServerMonitor) serviceCommand(pid int, rows map[int]processRow, roots map[int]*worktreeProcess) int {
	origin := readServiceOrigin(processEnvironment(pid))
	if !origin.known() {
		return pid
	}
	command := pid
	for range 64 {
		parent := rows[pid].ppid
		if parent <= 1 || parent == m.runtimePID || parent == m.desktop.PID() || roots[parent] != nil || ownProvider(parent) {
			return command
		}
		// An agent in a Terminal carries the Terminal's marker too.
		if agentName(rows[parent]) != "" || hostsCommands(rows[parent]) {
			return command
		}
		// macOS hides the environment of its own programs. A shell between
		// two processes of one command, as npm runs its scripts, is part of it.
		if environment := processEnvironment(parent); len(environment) > 0 {
			if readServiceOrigin(environment) != origin {
				return command
			}
			command = parent
		}
		pid = parent
	}
	return command
}

// hostsCommands reports an interactive shell or a terminal multiplexer, which
// runs other commands besides the one that leads to it. A shell given a
// script or a command line is part of that command.
func hostsCommands(row processRow) bool {
	args := rowArguments(row)
	name := filepath.Base(row.exe)
	if len(args) > 0 && args[0] != "" {
		name = filepath.Base(args[0])
	}
	// A tmux server titles itself "tmux: server", a login shell "-zsh".
	name, _, _ = strings.Cut(strings.ToLower(strings.TrimPrefix(name, "-")), ":")
	switch name {
	case "tmux", "screen", "zellij", "dtach", "abduco":
		return true
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "nu":
	default:
		return false
	}
	if len(args) == 0 {
		return false // Its arguments cannot be read.
	}
	for i := 1; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--rcfile" || arg == "--init-file" || arg == "-C" || arg == "--init-command":
			i++
		case arg == "-i" || arg == "--interactive":
			// An agent may ask for "-i -c"; the command line still decides.
		case !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--command") || !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c"):
			return false
		}
	}
	return true
}

// rowArguments reads the arguments a process table left out.
func rowArguments(row processRow) []string {
	if len(row.args) <= 1 {
		if args := listenerArguments(row.pid); len(args) > 0 {
			return args
		}
	}
	return row.args
}

// agentName names the agent a process is, or nothing.
func agentName(row processRow) string {
	row.args = rowArguments(row)
	switch name := webServerName(row.exe, row.args); name {
	case "claude", "codex", "opencode", "pi", "pi-coding-agent":
		return name
	}
	return ""
}

func ownProvider(pid int) bool {
	_, ok := ownProviderPIDs.Load(pid)
	return ok
}

// running lists what removing a Project ends: its commands, the Terminals
// that run something, and the services its Chats started.
func (r *ChatResources) running(ctx context.Context, worktrees []string) ([]c.ProjectRunning, error) {
	result := []c.ProjectRunning{}
	tabs := map[string]bool{}
	for _, worktree := range worktrees {
		runs, err := r.scripts.running(ctx, worktree)
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			result = append(result, c.ProjectRunning{ID: worktree + "/" + run.TabID, Kind: "command", WorktreeID: worktree, Title: run.Name})
		}
	}
	terminals, err := r.projectTerminals(worktrees)
	if err != nil {
		return nil, err
	}
	for _, item := range terminals {
		tabs[item.tab.ID] = true
		if busy := r.terminals.busyTab(ctx, item.view, item.tab); busy != nil {
			result = append(result, c.ProjectRunning{ID: busy.WorktreeID + "/" + busy.TabID, Kind: "terminal", WorktreeID: busy.WorktreeID, Title: busy.Title})
		}
	}
	owner := chatOwner{threads: map[string]bool{}, tabs: tabs}
	for _, worktree := range worktrees {
		if AssertLocalWorktree(r.storage, worktree) != nil {
			continue
		}
		threads, err := r.storage.ListChatThreads(worktree)
		if err != nil {
			return nil, err
		}
		for _, thread := range threads {
			owner.threads[thread.ID] = true
		}
	}
	seen := map[string]bool{}
	for _, worktree := range worktrees {
		services, err := r.services(ctx, worktree, owner)
		if err != nil {
			return nil, err
		}
		tasks, err := r.tasks(ctx, worktree, owner, services, 0)
		if err != nil {
			return nil, err
		}
		for _, service := range append(services, tasks...) {
			if seen[service.ID] {
				continue
			}
			seen[service.ID] = true
			item := c.ProjectRunning{ID: service.ID, Kind: "task", WorktreeID: worktree, Title: service.Name}
			if len(service.Ports) > 0 {
				item.Kind, item.Port = "service", service.Ports[0].Port
				item.Web = slices.ContainsFunc(service.Ports, func(port c.ListeningPort) bool { return port.URL != "" })
			}
			result = append(result, item)
		}
	}
	return result, ctx.Err()
}

type projectTerminal struct {
	view string
	tab  *c.TerminalTab
}

// projectTerminals lists the Terminals that run in the Worktrees, wherever a
// view shows them.
func (r *ChatResources) projectTerminals(worktrees []string) ([]projectTerminal, error) {
	views, err := r.sessions.ListWorktrees()
	if err != nil {
		return nil, err
	}
	var result []projectTerminal
	for _, view := range views {
		for _, item := range view.Tabs {
			if tab, ok := chatTerminal(item); ok && !r.terminals.retired.Contains(tab.ID) && slices.Contains(worktrees, tab.RunsIn(view.WorktreeID)) {
				result = append(result, projectTerminal{view.WorktreeID, tab})
			}
		}
	}
	return result, nil
}

// stop ends everything that runs in the Worktrees, idle Terminals included.
func (r *ChatResources) stop(ctx context.Context, worktrees []string, running []c.ProjectRunning) error {
	var services []string
	for _, item := range running {
		if item.Kind == "service" || item.Kind == "task" {
			services = append(services, item.ID)
		}
	}
	errs := []error{}
	if len(services) > 0 {
		errs = append(errs, r.web.stopServices(ctx, services))
	}
	for _, worktree := range worktrees {
		errs = append(errs, r.scripts.stopAll(ctx, worktree))
	}
	terminals, err := r.projectTerminals(worktrees)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	var local []c.TerminalTarget
	for _, item := range terminals {
		worktree := item.tab.RunsIn(item.view)
		profile := terminalProfile(item.tab)
		if profile == "" {
			local = append(local, c.TerminalTarget{WorktreeID: worktree, TabID: item.tab.ID, Title: item.tab.Title})
			continue
		}
		params, err := json.Marshal(c.TerminalRequest{ConnectionProfileID: profile, WorktreeID: worktree, TabID: item.tab.ID, ConfirmedRunningProcess: true})
		if err == nil {
			_, err = r.terminals.HandleHost(ctx, c.Request{Method: "terminal.close", Params: params}, r.relay)
		}
		errs = append(errs, err)
	}
	if len(local) > 0 {
		results, err := r.terminals.terminateTerminalTargets(ctx, local)
		errs = append(errs, err)
		for _, result := range results {
			if result.Error != "" {
				errs = append(errs, errors.New(result.Error))
			}
		}
	}
	return errors.Join(errs...)
}

// terminalProfile names the SSH host a Terminal runs on, or nothing here.
func terminalProfile(tab *c.TerminalTab) string {
	for _, pane := range tab.Panes {
		if pane.Target.Kind != "local" {
			return pane.Target.ConnectionProfileID
		}
	}
	return ""
}

// busyTab describes a Terminal that still runs something besides its shell.
// This computer cannot look into a shell on an SSH host, so one counts as
// running.
func (s *TerminalService) busyTab(ctx context.Context, view string, tab *c.TerminalTab) *c.TerminalBusyTab {
	title := tab.Title
	if tab.CustomTitle != nil && *tab.CustomTitle != "" {
		title = *tab.CustomTitle
	}
	runs := tab.RunsIn(view)
	busy := &c.TerminalBusyTab{TerminalTarget: c.TerminalTarget{WorktreeID: runs, TabID: tab.ID, Title: title}, ConnectionProfileID: terminalProfile(tab), Processes: []c.TerminalCloseProcess{}}
	if busy.ConnectionProfileID != "" {
		return busy
	}
	s.mu.Lock()
	var panes []*terminalPane
	for key, pane := range s.panes {
		if key.worktree == runs && key.tab == tab.ID {
			panes = append(panes, pane)
		}
	}
	s.mu.Unlock()
	for _, pane := range panes {
		if process, running := pane.inspectClose(ctx); running {
			busy.Processes = append(busy.Processes, process)
		}
	}
	if len(busy.Processes) == 0 {
		return nil
	}
	return busy
}
