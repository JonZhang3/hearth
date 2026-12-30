package runtime

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// antigravityProcess is an `agy acp` process that serves the session of one Chat.
type antigravityProcess struct {
	*acpProcess
	folders []string // What its sessions may change beside their own folder.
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
func (service *ChatService) antigravityLaunchFingerprint(config c.ProviderInstanceConfig, worktree, cwd string, env map[string]string, home string) string {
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
	return service.providerLaunchFingerprint(config, cwd, env, files...) + ":" + service.skills.disabledRevision() + ":" + account + ":" + service.foldersRevision(worktree, cwd)
}

// startAntigravityProcess launches Antigravity and opens a session, if given one.
func (service *ChatService) startAntigravityProcess(ctx context.Context, thread c.ChatThread, config c.ProviderInstanceConfig, cwd string, env map[string]string, session string) (*antigravityProcess, error) {
	folders, err := service.writableFolders(thread.WorktreeID, cwd)
	if err != nil {
		return nil, err
	}
	launch, err := service.prepareAgentLaunch(ctx, config, cwd, env, config.LaunchArgs, thread)
	if err != nil {
		return nil, err
	}
	base, err := service.startLineProcess(thread, config, cwd, env, append([]string{"acp"}, launch.arguments...), launch)
	if err != nil {
		return nil, err
	}
	p := &antigravityProcess{acpProcess: &acpProcess{lineProcess: base, name: "Antigravity", side: thread.IsSideChat()}, folders: folders}
	if err = p.initialize(ctx); err == nil && session != "" {
		err = p.open(ctx, cwd, session)
	}
	if err != nil {
		go p.close()
		return nil, err
	}
	return p, nil
}

// open resumes a session, or begins one if session is empty.
func (p *antigravityProcess) open(ctx context.Context, cwd, session string) error {
	method, params := "session/new", p.sessionParams(cwd)
	launch := p.launch
	if launch.browserPolicy != browserRoutingInstruction {
		launch.browserPolicy = ""
	}
	if session != "" && launch.context == "" && !p.side {
		// It may have begun with a context.
		launch.context = contextGone
	}
	if instructions := launch.instructions(); instructions != "" {
		// A session keeps the text it began with. The one given as it resumes comes
		// after that and lasts until it is resumed again.
		chatProviderObject(chatProviderObject(params, "_meta"), "antigravity")["systemPrompt"] = map[string]string{"append": instructions}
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

// sessionParams are what each way to open a session takes: its folders and the MCP
// servers Hearth adds. The model gets the tools of Hearth's own in full, as it
// would otherwise have to read a file before it can call one.
func (p *antigravityProcess) sessionParams(cwd string) map[string]any {
	params := map[string]any{
		"cwd": cwd, "mcpServers": append([]map[string]any{}, p.launch.acpServers...),
		"_meta": map[string]any{"antigravity": map[string]any{"eagerMcpServers": append([]string{}, p.launch.acpOwn...)}},
	}
	if len(p.folders) > 0 {
		params["additionalDirectories"] = p.folders
	}
	return params
}

// prewarmAntigravity starts Antigravity for a Chat whose user writes a message.
// A new session is left to the message, as Antigravity saves it at once.
func (service *ChatService) prewarmAntigravity(thread c.ChatThread, target *chatLaunchTarget) {
	cwd, session := target.worktree.Path, ""
	if native := target.native; native != nil && native.ResumeCursor != nil {
		session = native.ResumeCursor.ThreadID
	}
	fingerprint := service.antigravityLaunchFingerprint(target.config, thread.WorktreeID, cwd, target.env, target.home)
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
