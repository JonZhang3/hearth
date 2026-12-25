package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

const (
	// antigravityStepLimit is how long Antigravity may take to answer a request
	// before the message. Opening a session also starts its MCP servers.
	antigravityStepLimit = 2 * time.Minute

	// acpSignInNeeded is the error code of a CLI that nobody signed in to.
	acpSignInNeeded = -32000
)

// acpError is a request that Antigravity refused.
type acpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *acpError) Error() string { return "Antigravity: " + e.Message }

// acpMessage is one line of the Agent Client Protocol, which Antigravity speaks
// over stdio: a request, a notification or a response.
type acpMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *acpError       `json:"error"`
}

// acpOption is a setting of a session, such as its model, with its choices.
type acpOption struct {
	ID           string `json:"id"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value string `json:"value"`
		Name  string `json:"name"`
	} `json:"options"`
}

// antigravityProcess is an `agy acp` process that serves the session of one Chat.
type antigravityProcess struct {
	*lineProcess
	session string      // Empty until it has one open.
	side    bool        // It serves a side chat, which has other tools.
	options []acpOption // The settings of the open session.
	// allowed holds the MCP tools that the user allowed until the process ends.
	allowed sync.Map
	lastID  int
	// updates receives what Antigravity reports while it answers a call, which
	// is otherwise dropped.
	updates func(sessionID string, update map[string]any)
}

// antigravityDirectory is where Antigravity keeps its settings and sessions.
func antigravityDirectory(env map[string]string, home string) string {
	return filepath.Join(providerHome("antigravity", env, home), ".gemini", "antigravity-cli")
}

// antigravityConversations is the folder where Antigravity keeps each session in a
// SQLite database named after it. It is empty if an argument such as --gemini-dir
// can move them elsewhere.
func antigravityConversations(config c.ProviderInstanceConfig, env map[string]string, home string) string {
	if antigravityMoved(config) {
		return ""
	}
	return filepath.Join(antigravityDirectory(env, home), "conversations")
}

// antigravitySessionAccess tells whether another program, such as Antigravity in a
// terminal, has a session open. Antigravity lets several write the same one, and
// each goes on from what it read when it opened it.
func antigravitySessionAccess(ctx context.Context, config c.ProviderInstanceConfig, env map[string]string, home, session string) string {
	folder := antigravityConversations(config, env, home)
	if folder == "" || strings.ContainsAny(session, `/\`) {
		return "unknown"
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "unknown"
	}
	if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return strings.HasPrefix(entry.Name(), session+".") }) {
		return "missing"
	}
	file := filepath.Join(folder, session+".db")
	if _, err := os.Stat(file); err != nil {
		return "unknown"
	}
	return inspectSessionFile(ctx, file, "agy")
}

// antigravitySessionLog is the file that every change to an open session goes to,
// so an idle process can tell that another program continued the session. It is
// empty if there is none.
func antigravitySessionLog(config c.ProviderInstanceConfig, env map[string]string, home, session string) string {
	folder := antigravityConversations(config, env, home)
	if folder == "" || session == "" {
		return ""
	}
	file := filepath.Join(folder, session+".db-wal")
	if _, ok := statSessionFile(file); !ok {
		return ""
	}
	return file
}

// antigravityLaunchFingerprint covers what an Antigravity process reads at launch.
func (service *ChatService) antigravityLaunchFingerprint(config c.ProviderInstanceConfig, cwd string, env map[string]string, home string) string {
	files := []string{filepath.Join(antigravityDirectory(env, home), "settings.json"), filepath.Join(antigravityConfigDirectory(config, env, home), antigravityServersFile)}
	for _, dir := range antigravityProjectDirs(cwd) {
		files = append(files, filepath.Join(dir, ".agents", antigravityServersFile))
	}
	// A process keeps the sign-in it started with, so another account needs another.
	account := ""
	if service.accounts != nil {
		active, _ := service.accounts.ActiveAccountID(config.InstanceID)
		account = rotationKey(active)
	}
	return service.providerLaunchFingerprint(config, cwd, env, files...) + ":" + service.skills.disabledRevision() + ":" + account
}

// startAntigravityProcess launches Antigravity and opens a session, if given one.
func (service *ChatService) startAntigravityProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) (*antigravityProcess, error) {
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	base, err := service.startLineProcess(thread, config, cwd, env, append([]string{"acp"}, launch.arguments...), launch)
	if err != nil {
		return nil, err
	}
	p := &antigravityProcess{lineProcess: base, side: thread.IsSideChat()}
	if err = p.initialize(ctx); err == nil && session != "" {
		err = p.open(ctx, cwd, session)
	}
	if err != nil {
		go p.close()
		return nil, err
	}
	return p, nil
}

// initialize agrees on the protocol. Antigravity reads and writes files and runs
// commands itself, and may ask the user to fill in a form.
func (p *antigravityProcess) initialize(ctx context.Context) error {
	return p.call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]string{"name": "hearth", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false, "elicitation": map[string]any{"form": map[string]any{}}},
	}, nil)
}

// open resumes a session, or begins one if session is empty.
func (p *antigravityProcess) open(ctx context.Context, cwd, session string) error {
	method, params := "session/new", p.sessionParams(cwd)
	if p.launch.browserPolicy == browserRoutingInstruction {
		// A new session keeps this text. One from before this launch may not have
		// it, so it is given again, which leaves nothing behind.
		chatProviderObject(chatProviderObject(params, "_meta"), "antigravity")["systemPrompt"] = map[string]string{"append": p.launch.browserPolicy}
	}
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
		return errors.New("Antigravity did not return a session identity")
	}
	return nil
}

// load opens a session and returns the conversation in it.
func (p *antigravityProcess) load(ctx context.Context, cwd, session string) ([]map[string]any, error) {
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

// fork copies a session up to the end of the message that a step answers, or all
// of it without a step, and returns the ID of the copy. The steps keep their
// numbers in it.
func (p *antigravityProcess) fork(ctx context.Context, cwd, session, step string) (string, error) {
	var forked struct {
		SessionID string `json:"sessionId"`
	}
	params := p.sessionParams(cwd)
	params["sessionId"] = session
	if step != "" {
		// Without this exact key Antigravity copies the whole session.
		chatProviderObject(params, "_meta")["jetbrains"] = map[string]any{"air": map[string]any{"fork": map[string]string{"messageId": step}}}
	}
	err := p.call(ctx, "session/fork", params, &forked)
	if err == nil && (forked.SessionID == "" || forked.SessionID == session) {
		err = errors.New("Antigravity did not return the copied session")
	}
	return forked.SessionID, err
}

// sessionParams are what each way to open a session takes: its folder and the MCP
// servers Hearth adds. The model gets the tools of Hearth's own in full, as it
// would otherwise have to read a file before it can call one.
func (p *antigravityProcess) sessionParams(cwd string) map[string]any {
	return map[string]any{
		"cwd": cwd, "mcpServers": append([]map[string]any{}, p.launch.acpServers...),
		"_meta": map[string]any{"antigravity": map[string]any{"eagerMcpServers": append([]string{}, p.launch.acpOwn...)}},
	}
}

// configure gives a session one of its settings. A new choice of model changes
// the reasoning efforts it offers.
func (p *antigravityProcess) configure(ctx context.Context, option, value string) error {
	index := slices.IndexFunc(p.options, func(known acpOption) bool { return known.ID == option })
	if index < 0 {
		return fmt.Errorf("Antigravity does not offer the setting %q", option)
	}
	known := p.options[index]
	if known.CurrentValue == value {
		return nil
	}
	if !slices.Contains(known.values(), value) {
		return fmt.Errorf("Antigravity does not offer %q for the setting %q", value, option)
	}
	var changed struct {
		ConfigOptions []acpOption `json:"configOptions"`
	}
	if err := p.call(ctx, "session/set_config_option", map[string]string{"sessionId": p.session, "configId": option, "value": value}, &changed); err != nil {
		return err
	}
	p.options = changed.ConfigOptions
	return nil
}

func (o acpOption) values() []string {
	values := make([]string, len(o.Options))
	for i, choice := range o.Options {
		values[i] = choice.Value
	}
	return values
}

// option finds a setting of the open session. It is empty if there is none.
func (p *antigravityProcess) option(id string) acpOption {
	for _, option := range p.options {
		if option.ID == id {
			return option
		}
	}
	return acpOption{}
}

// request sends a request and returns its ID.
func (p *antigravityProcess) request(method string, params any) (string, error) {
	p.lastID++
	return strconv.Itoa(p.lastID), p.send(map[string]any{"jsonrpc": "2.0", "id": p.lastID, "method": method, "params": params})
}

// respond answers a request of Antigravity's.
func (p *antigravityProcess) respond(id json.RawMessage, result any) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// refuse answers a request that Hearth does not serve, which would otherwise
// hold Antigravity up.
func (p *antigravityProcess) refuse(id json.RawMessage) error {
	return p.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "Method not found"}})
}

// call makes a request outside a turn and reads its answer into result.
func (p *antigravityProcess) call(ctx context.Context, method string, params, result any) error {
	id, err := p.request(method, params)
	if err != nil {
		return p.startFailure(err)
	}
	limit := time.NewTimer(antigravityStepLimit)
	defer limit.Stop()
	for {
		select {
		case line, open := <-p.lines:
			if !open {
				return p.startFailure(errors.New("Antigravity quit before it was ready"))
			}
			var message acpMessage
			if json.Unmarshal(line, &message) != nil {
				continue
			}
			switch {
			case message.Method != "" && message.ID != nil:
				if err := p.refuse(message.ID); err != nil {
					return err
				}
			case message.Method == "session/update" && p.updates != nil:
				var report struct {
					SessionID string         `json:"sessionId"`
					Update    map[string]any `json:"update"`
				}
				if err := json.Unmarshal(message.Params, &report); err != nil {
					return err
				}
				p.updates(report.SessionID, report.Update)
			case message.Method != "" || string(message.ID) != id:
			case message.Error != nil && message.Error.Code == acpSignInNeeded:
				return chatFailure{error: message.Error, reason: c.ChatFailureSignIn}
			case message.Error != nil:
				return message.Error
			case result != nil:
				return json.Unmarshal(message.Result, result)
			default:
				return nil
			}
		case <-limit.C:
			return errors.New("Antigravity did not become ready for the message")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *antigravityProcess) startFailure(err error) error {
	return chatFailure{error: p.ended(err), reason: c.ChatFailureProviderStart}
}

// prewarmAntigravity starts Antigravity for a Chat whose user writes a message.
// A new session is left to the message, as Antigravity saves it at once.
func (service *ChatService) prewarmAntigravity(thread c.ChatThread, target *chatLaunchTarget) {
	cwd, session := target.worktree.Path, ""
	if native := target.native; native != nil && native.ResumeCursor != nil {
		session = native.ResumeCursor.ThreadID
	}
	fingerprint := service.antigravityLaunchFingerprint(target.config, cwd, target.env, target.home)
	service.prewarmProvider(thread, target, fingerprint, func(ctx context.Context) (providerProcess, string, error) {
		process, err := service.startAntigravityProcess(ctx, thread, target.config, cwd, target.env, session)
		if err != nil {
			return nil, "", err
		}
		return process, antigravitySessionLog(target.config, target.env, target.home, session), nil
	})
}

// forkAntigravity copies a session, up to the message that a step answers if given
// one, with a process of its own. Another may go on writing the session.
func (service *ChatService) forkAntigravity(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session, step string) (string, error) {
	process, err := service.startAntigravityProcess(ctx, thread, config, cwd, env, "")
	if err != nil {
		return "", err
	}
	defer process.close()
	return process.fork(ctx, cwd, session, step)
}

// rewindAntigravity continues the Chat in a copy of its session that ends
// with the reply before the message.
func (service *ChatService) rewindAntigravity(ctx context.Context, thread c.ChatThread, native chatNativeSession, config c.ProviderInstanceConfig, env map[string]string, home string, boundary chatEditBoundary) (chatRewound, error) {
	copied, err := service.forkAntigravity(ctx, thread, config, native.CWD, env, boundary.SessionID, boundary.NativeID)
	if err != nil {
		return chatRewound{}, err
	}
	cursor := *native.ResumeCursor
	cursor.ThreadID = copied
	native.NativeSessionID, native.ResumeCursor, native.LastAssistantUUID = copied, &cursor, boundary.NativeID
	// The kept messages have the same steps in the copy.
	moved := func(at chatEditBoundary) (chatEditBoundary, bool) {
		ours := at.SessionID == boundary.SessionID
		at.SessionID = copied
		return at, ours
	}
	return chatRewound{native: &native, moved: moved, discard: func() {
		discardAntigravitySession(config, native.CWD, env, home, copied)
	}}, nil
}

// discardAntigravitySession deletes a session no Chat uses. It is best effort: one
// left behind takes space and appears in Antigravity's own list.
func discardAntigravitySession(config c.ProviderInstanceConfig, cwd string, env map[string]string, home, session string) {
	if uuid.Validate(session) != nil {
		return // `clean` without a session would delete others.
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	options := providers.ProbeCommandOptions{Cwd: cwd, Env: probeEnvironmentEntries(env), Kind: config.Kind}
	if _, err := providers.RunProbeCommand(ctx, config.BinaryPath, []string{"conversations", "clean", "--yes", session}, options); err == nil && !antigravityMoved(config) {
		removeAntigravityRecords(antigravityDirectory(env, home), session)
	}
}

// removeAntigravityRecords deletes what `conversations clean` leaves of a session
// and its subagents: a folder each, with the transcript and the tools' output. The
// folder of a session that still exists stays.
func removeAntigravityRecords(directory, session string) {
	if _, err := os.Stat(filepath.Join(directory, "conversations", session+".db")); !errors.Is(err, os.ErrNotExist) {
		return
	}
	folder := filepath.Join(directory, "brain", session)
	// The names are read first, as they go with the folder.
	subagents, _ := os.ReadDir(filepath.Join(folder, ".system_generated", "subagents"))
	if err := os.RemoveAll(folder); err != nil {
		return
	}
	for _, entry := range subagents {
		if id := strings.TrimSuffix(entry.Name(), ".json"); id != session && uuid.Validate(id) == nil {
			removeAntigravityRecords(directory, id)
		}
	}
}
