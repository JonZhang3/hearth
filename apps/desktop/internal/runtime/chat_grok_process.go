package runtime

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// grokName is what the user calls the CLI.
const grokName = "Grok Build"

// grokProcess is a `grok agent stdio` process that serves the session of one Chat.
type grokProcess struct {
	*acpProcess
	service   *ChatService // Nil in a process that serves no Chat.
	threadID  string
	directory string // Where Grok keeps its sessions.
	// windows are the sizes of the models' contexts, once a turn asked for them.
	windows map[string]float64
	// served is set once a turn used the process. What Grok begins by itself before
	// that, such as a task that was due, waits for the user's first message.
	served bool
	// texts names the texts of the last turn. A turn that Grok begins by itself can
	// go on with its numbers.
	texts grokTexts

	mu     sync.Mutex
	work   map[string]time.Time // Commands and set tasks by ID, and when each is over at the latest, if known.
	agents map[string]bool      // Subagents at work, by session.
}

// grokScheduleLife is how long Grok keeps a task that it runs at set times.
const grokScheduleLife = 7 * 24 * time.Hour

// grokReport is a notification about a session.
type grokReport struct {
	SessionID string                        `json:"sessionId"`
	Running   string                        `json:"runningPromptId"` // The turn that just began, if one did.
	Update    map[string]any                `json:"update"`
	Meta      struct{ TotalTokens float64 } `json:"_meta"`
}

// kind names what an update is about.
func (r grokReport) kind() string { return chatProviderString(r.Update, "sessionUpdate") }

// follow reads a notification and keeps track of the work that goes on without a turn:
// commands in the background, subagents and tasks set for a time. Whoever reads the
// process calls it for each message.
func (p *grokProcess) follow(message acpMessage) grokReport {
	var report grokReport
	if message.Method == "" || message.ID != nil || json.Unmarshal(message.Params, &report) != nil {
		return grokReport{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.work == nil {
		p.work, p.agents = map[string]time.Time{}, map[string]bool{}
	}
	task, child := chatProviderString(report.Update, "task_id"), chatProviderString(report.Update, "child_session_id")
	switch report.kind() {
	case "task_backgrounded":
		p.work[task] = time.Time{}
	case "task_completed":
		delete(p.work, chatProviderString(chatProviderObject(report.Update, "task_snapshot"), "task_id"))
	case "scheduled_task_created":
		p.work[task] = time.Now().Add(grokScheduleLife)
	case "scheduled_task_deleted":
		delete(p.work, task)
	case "subagent_spawned":
		p.agents[child] = true
	case "subagent_finished":
		delete(p.agents, child)
	}
	return report
}

// grokBackgroundEnd is how the command ended that a report tells about. It has no ID in
// another report.
func grokBackgroundEnd(report grokReport) chatBackgroundEnd {
	if report.kind() != "task_completed" {
		return chatBackgroundEnd{}
	}
	var task struct {
		ID     string `json:"task_id"`
		Output string `json:"output"`
		Exit   *int   `json:"exit_code"`
		Signal any    `json:"signal"`
		Killed bool   `json:"explicitly_killed"`
	}
	raw, _ := json.Marshal(report.Update["task_snapshot"])
	_ = json.Unmarshal(raw, &task)
	end := chatBackgroundEnd{TaskID: task.ID, Status: "failed", Detail: task.Output, ExitCode: task.Exit}
	switch {
	case task.Killed || task.Signal != nil:
		end.Status = "interrupted"
	case task.Exit != nil && *task.Exit == 0:
		end.Status = "done"
	}
	return end
}

// helpers are the subagents at work.
func (p *grokProcess) helpers() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Collect(maps.Keys(p.agents))
}

// working tells whether something of the Chat's runs in the process, or will.
func (p *grokProcess) working() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, over := range p.work {
		if over.IsZero() || time.Now().Before(over) {
			return true
		}
	}
	return len(p.agents) > 0
}

// idle reads what Grok reports between turns, until it begins a turn by itself, as it
// does when a command in the background ends.
func (p *grokProcess) idle(stop <-chan struct{}, activity func()) bool {
	for {
		select {
		case <-stop:
			return false
		case line, open := <-p.lines:
			if !open {
				p.abandon()
				return false
			}
			var message acpMessage
			if json.Unmarshal(line, &message) == nil {
				switch {
				case p.holds(line, message):
					if p.served {
						return true
					}
				case message.Method != "" && message.ID != nil:
					_ = p.refuse(message.ID)
				}
			}
			activity()
		}
	}
}

// holds keeps what Grok sends from the beginning of a turn of its own, for the turn of
// the Chat that shows it. A subagent at work begins one too, as it can ask the user.
func (p *grokProcess) holds(line []byte, message acpMessage) bool {
	report := p.follow(message)
	if p.service == nil || p.side {
		return false
	}
	p.settle(grokBackgroundEnd(report))
	p.replying = p.replying || report.SessionID == p.session && (report.Running != "" || report.kind() == "subagent_spawned")
	if p.replying {
		p.held = append(p.held, line)
	}
	return p.replying
}

// settle shows in the Chat how a command of an earlier turn ended.
func (p *grokProcess) settle(end chatBackgroundEnd) {
	if end.TaskID == "" {
		return
	}
	if err := p.service.settleBackground(p.threadID, p.session, "", end); err != nil {
		log.Printf("The end of a background command of Chat %s could not be recorded: %v", p.threadID, err)
	}
}

// abandon settles the commands that ended with the process.
func (p *grokProcess) abandon() {
	p.mu.Lock()
	work := p.work
	p.work, p.agents = nil, nil
	p.mu.Unlock()
	for task := range work {
		p.settle(chatBackgroundEnd{TaskID: task, Status: "interrupted"})
	}
}

func (p *grokProcess) close() {
	p.lineProcess.close()
	p.abandon()
}

func (p *grokProcess) end() {
	p.lineProcess.end()
	p.abandon()
}

// numbersOwnTurns tells whether a session numbers a turn that Grok began by itself like
// a message of the user's. The kind of Grok that shares its sessions does not.
func (p *grokProcess) numbersOwnTurns() bool {
	return !grokShared(p.directory, p.session)
}

// grokShared tells whether a session is of the kind that processes share.
func grokShared(directory, session string) bool {
	_, err := os.Stat(filepath.Join(directory, "agent-host", "sessions", session))
	return err == nil
}

// grokDirectory is where Grok keeps its settings, sign-in and sessions.
func grokDirectory(env map[string]string, home, cwd string) string {
	return hookTarget("grok", env, providerHome("grok", env, home), cwd).Directory
}

// grokSessionFiles are the files of a session that a running Grok keeps open. A file
// is missing until a Grok opens the session, as in a new copy. There are two kinds of
// Grok. One has a folder per session below that of its project, the other shares its
// sessions between processes and holds a lease on each.
func grokSessionFiles(directory, session string) []string {
	if uuid.Validate(session) != nil {
		return nil
	}
	var files []string
	projects, _ := os.ReadDir(filepath.Join(directory, "sessions"))
	for _, project := range projects {
		folder := filepath.Join(directory, "sessions", project.Name(), session)
		if _, err := os.Stat(filepath.Join(folder, "summary.json")); err == nil {
			files = append(files, filepath.Join(folder, "events.jsonl"))
		}
	}
	if grokShared(directory, session) {
		files = append(files, filepath.Join(directory, "agent-host", "session-leases", session+".lock"))
	}
	return files
}

// grokSessionAccess tells whether another program, such as Grok in a terminal, has a
// session open.
func grokSessionAccess(ctx context.Context, directory, session string) string {
	if uuid.Validate(session) != nil {
		return "unknown"
	}
	files := grokSessionFiles(directory, session)
	if len(files) == 0 {
		return "missing"
	}
	access := "available"
	for _, file := range files {
		if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
			continue // Nothing has opened the session yet.
		}
		switch status := inspectSessionFile(ctx, file, "grok"); status {
		case "available":
		case "occupied":
			return status
		default:
			access = status
		}
	}
	return access
}

// grokSessionLog is the file that every message of a session goes to, so an idle
// process can tell that another program continued the session. It is empty if there
// is none: a lease keeps other programs away from the session.
func grokSessionLog(directory, session string) string {
	for _, file := range grokSessionFiles(directory, session) {
		log := filepath.Join(filepath.Dir(file), "chat_history.jsonl")
		if _, ok := statSessionFile(log); ok {
			return log
		}
	}
	return ""
}

// grokLaunchFingerprint covers what a Grok process reads at launch.
func (service *ChatService) grokLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	directory := grokDirectory(env, home, cwd)
	files := []string{filepath.Join(directory, "config.toml"), filepath.Join(directory, "auth.json")}
	for _, dir := range openCodeProjectDirs(cwd) {
		files = append(files, filepath.Join(dir, ".grok", "config.toml"), filepath.Join(dir, ".mcp.json"))
	}
	return service.providerLaunchFingerprint(config, cwd, env, files...) + ":" + service.skills.disabledRevision()
}

// grokArguments start Grok's agent. The user's own arguments are options of it. It
// would otherwise share a background process that outlives Hearth's.
func grokArguments(arguments []string) []string {
	return append(append([]string{"agent", "--no-leader"}, arguments...), "stdio")
}

// startGrokProcess launches Grok and opens a session, if given one.
func (service *ChatService) startGrokProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, directory, session string) (*grokProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	base, err := service.startLineProcess(thread, config, cwd, env, grokArguments(launch.arguments), launch)
	if err != nil {
		return nil, err
	}
	p := &grokProcess{acpProcess: &acpProcess{lineProcess: base, name: grokName, side: thread.IsSideChat()}, service: service, threadID: thread.ID, directory: directory}
	p.keep = p.holds
	if err = p.initialize(ctx); err == nil && session != "" {
		err = p.open(ctx, cwd, session)
	}
	if err != nil {
		go p.close()
		return nil, err
	}
	return p, nil
}

// startGrokReader launches a Grok that answers questions about its models and
// sessions and serves no Chat. finish ends it and waits for its exit.
func startGrokReader(ctx context.Context, config c.ProviderInstanceConfig, options providers.ProbeCommandOptions) (*grokProcess, func(), error) {
	process, finish, err := startACPReader(ctx, grokName, config.BinaryPath, grokArguments(config.LaunchArgs), options)
	if err != nil {
		return nil, nil, err
	}
	p := &grokProcess{acpProcess: process}
	if err := p.initialize(ctx); err != nil {
		finish()
		return nil, nil, err
	}
	return p, finish, nil
}

// open resumes a session, or begins one if session is empty.
func (p *grokProcess) open(ctx context.Context, cwd, session string) error {
	method, params := "session/new", p.sessionParams(cwd)
	if session != "" {
		method, params["sessionId"] = "session/resume", session
	}
	var opened struct {
		SessionID     string      `json:"sessionId"`
		ConfigOptions []acpOption `json:"configOptions"`
	}
	if err := p.call(ctx, method, params, &opened); err != nil {
		return err
	}
	p.session, p.options = cmp.Or(session, opened.SessionID), opened.ConfigOptions
	if p.session == "" {
		return errors.New("Grok Build did not return a session identity")
	}
	return nil
}

// sessionParams are what each way to open a session takes: its folder, the MCP
// servers Hearth adds and its instructions. A session keeps the instructions it
// began with.
func (p *grokProcess) sessionParams(cwd string) map[string]any {
	params := map[string]any{"cwd": cwd, "mcpServers": append([]map[string]any{}, p.launch.acpServers...)}
	rules := p.launch.rules
	if p.launch.browserPolicy != "" {
		rules = append([]string{p.launch.browserPolicy}, rules...)
	}
	if len(rules) > 0 {
		params["_meta"] = map[string]string{"rules": strings.Join(rules, "\n\n")}
	}
	return params
}

// nextPrompt is the number that the session gives the next message. Grok's answer
// leaves out the turns it began by itself, also where they have numbers. The files of
// the session name them: the conversation, until it is compacted, and the points to
// go back to, which a copy lacks.
func (p *grokProcess) nextPrompt(ctx context.Context) (int, error) {
	type point struct {
		Index *int `json:"prompt_index"`
	}
	var known struct {
		Points []point `json:"rewind_points"`
	}
	if err := p.call(ctx, "_x.ai/rewind/points", map[string]string{"sessionId": p.session}, &known); err != nil {
		return 0, err
	}
	if log := grokSessionLog(p.directory, p.session); log != "" {
		for _, file := range []string{log, filepath.Join(filepath.Dir(log), "rewind_points.jsonl")} {
			raw, _ := os.ReadFile(file)
			for line := range bytes.Lines(raw) {
				var saved point
				if bytes.Contains(line, []byte(`"prompt_index"`)) && json.Unmarshal(line, &saved) == nil {
					known.Points = append(known.Points, saved)
				}
			}
		}
	}
	next := 0
	for _, point := range known.Points {
		if point.Index != nil {
			next = max(next, *point.Index+1)
		}
	}
	return next, nil
}

// load opens a session and returns the conversation in it. Grok lets only one
// process have a session of the shared kind, so a copy is read of one in use.
func (p *grokProcess) load(ctx context.Context, cwd, session string) ([]map[string]any, error) {
	history, err := p.replay(ctx, cwd, session)
	var refused *acpError
	if !errors.As(err, &refused) || !refused.held() {
		return history, err
	}
	copied, err := p.fork(ctx, cwd, session, "")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = p.call(context.WithoutCancel(ctx), "_x.ai/session/delete", map[string]string{"sessionId": copied, "cwd": cwd}, nil)
	}()
	return p.replay(ctx, cwd, copied)
}

// held tells whether another process has the session that was asked for.
func (e *acpError) held() bool {
	var cause struct{ Code string }
	return json.Unmarshal(e.Data, &cause) == nil && cause.Code == "held_by_other_process"
}

func (p *grokProcess) replay(ctx context.Context, cwd, session string) ([]map[string]any, error) {
	var history []map[string]any
	p.updates = func(id string, update map[string]any) {
		if id == session {
			history = append(history, update)
		}
	}
	defer func() { p.updates = nil }()
	var opened struct {
		ConfigOptions []acpOption `json:"configOptions"`
	}
	params := p.sessionParams(cwd)
	params["sessionId"] = session
	err := p.call(ctx, "session/load", params, &opened)
	p.options = opened.ConfigOptions
	return history, err
}

// fork copies a session as it was before the message with the number prompt, or all
// of it without one, and returns the ID of the copy. The messages keep their numbers
// in it.
func (p *grokProcess) fork(ctx context.Context, cwd, session, prompt string) (string, error) {
	params := map[string]any{"sourceSessionId": session, "sourceCwd": cwd, "newCwd": cwd}
	if prompt != "" {
		index, err := strconv.Atoi(prompt)
		if err != nil {
			return "", err
		}
		params["targetPromptIndex"] = index - 1 // The last message that Grok copies.
	}
	var forked struct {
		SessionID string `json:"newSessionId"`
	}
	err := p.call(ctx, "_x.ai/session/fork", params, &forked)
	if err == nil && (forked.SessionID == "" || forked.SessionID == session) {
		err = errors.New("Grok Build did not return the copied session")
	}
	return forked.SessionID, err
}

// prewarmGrok starts Grok for a Chat whose user writes a message. A new session is
// left to the message, as Grok saves it at once.
func (service *ChatService) prewarmGrok(thread c.ChatThread, target *chatLaunchTarget) {
	cwd, session := target.worktree.Path, ""
	if native := target.native; native != nil && native.ResumeCursor != nil {
		session = native.ResumeCursor.ThreadID
	}
	fingerprint := service.grokLaunchFingerprint(target.config, cwd, target.env, target.home)
	directory := grokDirectory(target.env, target.home, cwd)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startGrokProcess(ctx, thread, target.config, cwd, target.env, directory, session)
		if err != nil {
			return nil, "", err
		}
		return process, grokSessionLog(directory, session), nil
	})
}

// forkGrok copies a session, as it was before the message with the number prompt if
// given one, with a process of its own. Another may go on writing the session.
func forkGrok(ctx context.Context, config c.ProviderInstanceConfig, cwd string, env map[string]string, session, prompt string) (string, error) {
	process, finish, err := startGrokReader(ctx, config, providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind})
	if err != nil {
		return "", err
	}
	defer finish()
	return process.fork(ctx, cwd, session, prompt)
}

// rewindGrok continues the Chat in a copy of its session that ends before the message.
func rewindGrok(ctx context.Context, native chatNativeSession, config c.ProviderInstanceConfig, env map[string]string, boundary chatEditBoundary) (chatRewound, error) {
	copied, err := forkGrok(ctx, config, native.CWD, env, boundary.SessionID, boundary.NativeID)
	if err != nil {
		return chatRewound{}, err
	}
	cursor := *native.ResumeCursor
	cursor.ThreadID = copied
	native.NativeSessionID, native.ResumeCursor = copied, &cursor
	// The kept messages have the same numbers in the copy.
	moved := func(at chatEditBoundary) (chatEditBoundary, bool) {
		ours := at.SessionID == boundary.SessionID
		at.SessionID = copied
		return at, ours
	}
	return chatRewound{native: &native, moved: moved, discard: func() { discardGrokSession(config, native.CWD, env, copied) }}, nil
}

// discardGrokSession deletes a session no Chat uses. It is best effort: one left
// behind takes space and appears in Grok's own list.
func discardGrokSession(config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) {
	if uuid.Validate(session) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	options := providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind}
	_, _ = providers.RunProbeCommand(ctx, config.BinaryPath, []string{"sessions", "delete", session}, options)
}
