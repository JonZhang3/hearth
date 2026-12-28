package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	// windows are the sizes of the models' contexts, once a turn asked for them.
	windows map[string]float64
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
	if _, err := os.Stat(filepath.Join(directory, "agent-host", "sessions", session)); err == nil {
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
func (service *ChatService) startGrokProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) (*grokProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	base, err := service.startLineProcess(thread, config, cwd, env, grokArguments(launch.arguments), launch)
	if err != nil {
		return nil, err
	}
	p := &grokProcess{acpProcess: &acpProcess{lineProcess: base, name: grokName, side: thread.IsSideChat()}}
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

// nextPrompt is the number that the session gives the next message.
func (p *grokProcess) nextPrompt(ctx context.Context) (int, error) {
	var known struct {
		Points []struct {
			Index int `json:"prompt_index"`
		} `json:"rewind_points"`
	}
	if err := p.call(ctx, "_x.ai/rewind/points", map[string]string{"sessionId": p.session}, &known); err != nil {
		return 0, err
	}
	next := 0
	for _, point := range known.Points {
		next = max(next, point.Index+1)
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
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startGrokProcess(ctx, thread, target.config, cwd, target.env, session)
		if err != nil {
			return nil, "", err
		}
		return process, grokSessionLog(grokDirectory(target.env, target.home, cwd), session), nil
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
