package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/runtime/internal/providers"
	"github.com/JonZhang3/hearth/apps/runtime/internal/providers/codex"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/core"
	"github.com/JonZhang3/hearth/internal/processes"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// terminalKey names a Terminal pane. Its Tab and pane IDs identify it;
// worktree is where it runs, which its Tab records wherever a view shows it
// (terminalKeyLocked), except a command's output Terminal, whose Tab ID
// repeats in each Worktree of a Project.
type terminalKey struct{ worktree, tab, pane string }

type terminalPane struct {
	// title names a command's process in the list shown before quitting.
	title  string
	term   *terminal.Terminal
	mirror *terminal.Mirror
	// settleToken is a resumed session's hook token until its screen is
	// drawn; only the provider watcher reads it after launch.
	settleToken string
	frame       TerminalFrameState
	stream      string
	// replaced is set while the stream's view still shows the process this
	// one took the place of. The view encodes keys and the mouse by the modes
	// its frames set, so what it sends until the next frame answers that one.
	replaced              bool
	provider              string
	providerKind          string
	account               *string
	hooks                 *AgentHooks
	hookToken             string
	providerHookToken     string
	providerLaunchDir     string
	observeOpenCodeRoute  bool
	openCodeRouteToken    string
	cwd                   string
	cellWidth, cellHeight int
	pasteDirectory        string
	pasteBytes            int
	pasted                []terminalPastedImage // Oldest first.
	// device is the paired computer that started the pane, if one did.
	device string
	// restarting closes once the agent that takes the pane over has started.
	restarting chan struct{}
}

// TerminalFrameState holds a single ordered mirror frame while it is sent.
type TerminalFrameState struct {
	pending c.TerminalFrame
}

func (s *TerminalFrameState) next() c.TerminalFrame {
	const chunkSize = 256 << 10
	next := s.pending
	if len(next.Data) <= chunkSize {
		s.pending = c.TerminalFrame{}
		return next
	}
	next.Data = next.Data[:chunkSize:chunkSize]
	next.Exited = false
	next.ExitCode = 0
	s.pending.Data = s.pending.Data[chunkSize:]
	return next
}

// TerminalService owns PTYs and their authoritative screens. Desktop
// views attach to a pane and cannot start arbitrary commands through the RPC.
type TerminalService struct {
	chats        *ChatService
	mu           sync.Mutex
	storage      *SQLiteStorage
	sessions     *ChatViewStore
	retired      *RetiredTerminalTabs
	hooks        *AgentHooks
	mcp          *McpSettings
	accounts     *ProviderAccountExecutions
	resources    *WorktreeResources
	projectQueue *KeyedOperationQueue
	panes        map[terminalKey]*terminalPane
	// commands holds each Worktree's command processes apart from its
	// Terminals: they belong to the Worktree, not to a view.
	commands        map[scriptRunKey]*terminalPane
	batch           *terminalBatch
	stopping        map[terminalKey]*terminalRetirement
	linkFiles       map[terminalFileKey]terminalFile
	chatFileTickets map[string]chatFileTicket
	shutdownDone    chan struct{}
	remoteStreams   sync.Map
}

// AttachChats shares the Runtime OpenCode service for terminal title reads.
func (s *TerminalService) AttachChats(chats *ChatService) {
	s.chats, chats.moveFileAccess = chats, s.moveLinkFiles
}

func NewTerminalService(storage *SQLiteStorage, sessions *ChatViewStore, retired *RetiredTerminalTabs) *TerminalService {
	s := &TerminalService{storage: storage, sessions: sessions, retired: retired, panes: make(map[terminalKey]*terminalPane), commands: make(map[scriptRunKey]*terminalPane)}
	if sessions != nil {
		sessions.OnTerminalsReleased(func(tabs []releasedTerminal) { go s.endReleasedTerminals(tabs) })
	}
	return s
}

// AttachAgentHooks must be called before the Runtime starts serving terminals.
func (s *TerminalService) AttachAgentHooks(hooks *AgentHooks) { s.hooks = hooks }

func (s *TerminalService) AttachMcpSettings(settings *McpSettings) { s.mcp = settings }

// AttachAccounts shares account execution isolation with the Chat owner.
func (s *TerminalService) AttachAccounts(accounts *ProviderAccountExecutions) {
	s.accounts = accounts
}

// AttachWorktreeResources connects live PTY ownership to Project removal.
func (s *TerminalService) AttachWorktreeResources(resources *WorktreeResources, queue *KeyedOperationQueue) {
	s.resources, s.projectQueue = resources, queue
}

func (s *TerminalService) Handle(ctx context.Context, request c.Request) (any, error) {
	var in c.TerminalRequest
	if err := json.Unmarshal(request.Params, &in); err != nil {
		return nil, err
	}
	return s.handle(ctx, request, in, false)
}

func (s *TerminalService) handle(ctx context.Context, request c.Request, in c.TerminalRequest, relayShell bool) (any, error) {
	if len(request.Host) == 0 {
		switch request.Method {
		case "terminal.inventory":
			return s.terminalInventory()
		case "terminal.terminate":
			return s.terminateTerminalTargets(ctx, in.Targets)
		case "terminal.terminateAll":
			return s.terminateAllTerminals(ctx)
		case "terminal.shutdown":
			return nil, s.shutdown(ctx)
		case "terminal.link.read", "terminal.link.close", "terminal.link.system", "terminal.link.preview", "terminal.link.previewChunk", "terminal.link.downloadChunk":
			return s.handleTerminalLinkFile(request.Method, in)
		}
	}
	dataLimit := 256 << 10
	if request.Method == "terminal.pasteImage" {
		dataLimit = terminalPasteLimit
	}
	if in.WorktreeID == "" || in.TabID == "" || len(in.Data) > dataLimit || len(in.StreamID) > 64 {
		return nil, errors.New("invalid terminal request")
	}
	if len(request.Host) != 0 {
		return nil, errors.New("local terminal cannot target another host")
	}
	key := terminalKey{in.WorktreeID, in.TabID, in.PaneID}
	if !relayShell {
		var err error
		if key, err = s.resolveTerminalKey(in.WorktreeID, in.TabID, in.PaneID); err != nil {
			return nil, err
		}
	}
	if request.Method == "terminal.link.check" {
		s.mu.Lock()
		pane := s.paneLocked(key)
		valid := pane != nil && pane.stream == in.StreamID && pane.mirror != nil
		s.mu.Unlock()
		if !valid {
			return false, nil
		}
		var err error
		if relayShell {
			_, err = s.resolveHostedLink(ctx, in.Link, pane)
		} else {
			_, err = parseTerminalLink(in.Link, terminalLinkDirectory(ctx, pane, in.Link))
		}
		s.mu.Lock()
		current := s.paneLocked(key)
		valid = current == pane && current.stream == in.StreamID && current.mirror != nil
		s.mu.Unlock()
		return err == nil && valid && ctx.Err() == nil, nil
	}
	if request.Method == "terminal.attach" && s.projectQueue != nil {
		worktree, err := s.storage.GetWorktree(key.worktree)
		if err != nil {
			return nil, err
		}
		if worktree == nil || relayShell && worktree.Availability != "available" {
			return nil, errors.New("Terminal Worktree is unavailable")
		}
		return s.projectQueue.Run(worktree.ProjectID, func() (any, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if err := s.awaitRestartLocked(ctx, key); err != nil {
				return nil, err
			}
			return nil, s.attach(ctx, key, in, relayShell)
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.awaitRestartLocked(ctx, key); err != nil {
		return nil, err
	}
	switch request.Method {
	case "terminal.attach":
		return nil, s.attach(ctx, key, in, relayShell)
	case "terminal.close":
		if err := AssertLocalWorktree(s.storage, key.worktree); err != nil {
			return nil, err
		}
		if !relayShell {
			if _, err := s.savedTab(key); err != nil && !s.retired.Contains(key.tab) {
				return nil, err
			}
		}
		var result c.TerminalCloseResult
		if !in.ConfirmedRunningProcess {
			for k, pane := range s.panes {
				if k.worktree != key.worktree || k.tab != key.tab {
					continue
				}
				if process, confirm := pane.inspectClose(ctx); confirm {
					result.Processes = append(result.Processes, process)
				}
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if len(result.Processes) > 0 {
				return result, nil
			}
		}
		if relayShell {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			s.closeTabPanes(key)
			s.retired.Record(key.tab)
			return result, nil
		}
		return result, s.retireLocalTerminal(key)
	}
	pane := s.paneLocked(key)
	if pane == nil && s.retired.Contains(key.tab) {
		return nil, sshPromptError("TERMINAL_RETIRED", "The Terminal was closed.")
	}
	if pane == nil || pane.stream != in.StreamID || pane.mirror == nil {
		return nil, errors.New("terminal attachment is no longer active")
	}
	switch request.Method {
	case "terminal.frame":
		if len(pane.frame.pending.Data) > 0 {
			return pane.frame.next(), nil
		}
		var frame c.TerminalFrame
		frame.Data, _ = pane.mirror.Frame()
		frame.Cols, frame.Rows = pane.term.Size()
		frame.CellWidth, frame.CellHeight = pane.cellWidth, pane.cellHeight
		frame.ReturnedToShell = pane.providerLaunchDir != "" && pane.provider == ""
		// An SSH host's agent keeps the account it started on: this names what
		// the desktop can switch.
		if pane.provider != "" && s.accounts != nil && !relayShell {
			frame.AgentInstance, frame.AgentAccount = pane.provider, pane.account
		}
		if pane.hooks != nil {
			frame.AgentKind, frame.AgentActivity, frame.AgentTitle = pane.hooks.status(pane.activityHookToken())
		} else if pane.provider != "" {
			frame.AgentKind = pane.providerKind
		}
		select {
		case <-pane.term.Done():
			frame.Exited, frame.ExitCode = true, pane.term.ExitCode()
			pane.releaseHooks()
			frame.AgentKind, frame.AgentActivity, frame.AgentTitle = "", "", ""
		default:
		}
		pane.frame.pending = frame
		pane.replaced = false
		return pane.frame.next(), nil
	case "terminal.resize":
		if in.Cols < 1 || in.Cols > 1000 || in.Rows < 1 || in.Rows > 500 || in.CellWidth < 1 || in.CellWidth > 256 || in.CellHeight < 1 || in.CellHeight > 256 {
			return nil, errors.New("invalid terminal grid size")
		}
		pane.cellWidth, pane.cellHeight = in.CellWidth, in.CellHeight
		pane.term.ResizePixels(in.Cols, in.Rows, in.CellWidth, in.CellHeight)
	case "terminal.input":
		if !pane.replaced {
			pane.term.Send(in.Data)
		}
	case "terminal.signal":
		return nil, signalTerminalProcess(ctx, pane.term, in.Signal)
	case "terminal.clear":
		pane.term.ClearScreen()
	case "terminal.link":
		if relayShell {
			return s.resolveHostedLink(ctx, in.Link, pane)
		}
		return s.resolveTerminalLink(ctx, in.Link, pane)
	case "terminal.link.open":
		target, err := s.resolveTerminalLink(ctx, in.Link, pane)
		if err != nil {
			return nil, err
		}
		if target.Kind != "file" || target.WorktreeID != "" || target.Path != in.ExpectedPath {
			return nil, errors.New("The Terminal file has changed")
		}
		return nil, s.grantTerminalLinkFile(in.WorktreeID, in.FileTabID, target.Path)
	case "terminal.pasteImage":
		return pane.stagePasteImage(in.Data, 0)
	case "terminal.stageAnnotation":
		return pane.stageAnnotation(ctx, in.Annotation)
	case "terminal.agent.continueOnAccount":
		return nil, s.continueAgentOnAccount(ctx, key, pane, in)
	case "terminal.theme":
		if in.Colors == nil {
			return nil, errors.New("terminal colors are required")
		}
		pane.term.UseTheme(terminalTheme(in.Colors))
	default:
		return nil, errors.New("unknown native terminal operation")
	}
	return nil, nil
}

func (s *TerminalService) attach(ctx context.Context, key terminalKey, in c.TerminalRequest, relayShell bool) error {
	if !relayShell {
		return s.attachPane(ctx, key, in.StreamID, in.Colors, nil, nil)
	}
	// The desktop keeps the Tab, so its request describes the pane.
	hosted := &c.TerminalPaneConfig{ID: key.pane, Target: c.TerminalExecutionTarget{Kind: "local"}, Cwd: c.TerminalCwd{Kind: "worktree"}}
	if in.ProviderInstanceID != "" {
		hosted.ProviderInstanceID = &in.ProviderInstanceID
	}
	return s.attachPane(ctx, key, in.StreamID, in.Colors, hosted, nil)
}

// attachPane attaches the view on stream, starting the pane when it has no
// process. An agent pane starts on account when it is given; otherwise a
// restored one on the account it ran on, and a new one on the account of its
// Project, or its instance's default. hosted describes a pane whose Tab
// another computer keeps; without it the saved Tab does.
func (s *TerminalService) attachPane(ctx context.Context, key terminalKey, stream string, colors *c.TerminalColors, hosted *c.TerminalPaneConfig, account **string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.shutdownDone != nil {
		return errors.New("Terminal is shutting down")
	}
	if s.batch != nil {
		return errors.New("Terminal termination is in progress")
	}
	if s.stopping[terminalKey{worktree: key.worktree, tab: key.tab}] != nil {
		return errors.New("terminal process has not stopped")
	}
	if key.pane == "" || stream == "" || s.retired.Contains(key.tab) {
		return errors.New("terminal pane is unavailable")
	}
	if err := AssertLocalWorktree(s.storage, key.worktree); err != nil {
		return err
	}
	// A command's output Terminal shows its running or finished process; it
	// never starts a shell of its own.
	if c.IsScriptRunTab(key.tab) {
		pane := s.paneLocked(key)
		if pane == nil {
			return sshPromptError(c.ScriptNotRunningCode, "The command has not run in this Worktree.")
		}
		pane.term.UseTheme(terminalTheme(colors))
		return s.mirrorPane(pane, stream)
	}
	var config c.TerminalPaneConfig
	var title string
	if hosted != nil {
		for owner := range s.panes {
			if owner.worktree == key.worktree && owner.tab == key.tab && owner.pane != key.pane {
				return errors.New("SSH Terminal pane has changed")
			}
		}
		config, title = *hosted, "Terminal"
	} else {
		tab, err := s.savedTab(key)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(tab.Panes, func(pane c.TerminalPaneConfig) bool { return pane.ID == key.pane })
		if index < 0 {
			return errors.New("terminal pane is no longer configured")
		}
		config, title = tab.Panes[index], tab.Title
	}
	if config.Target.Kind != "local" {
		return errors.New("pane is not configured for a local Worktree shell")
	}
	if config.ShellProfileID != nil {
		return sshPromptError("TERMINAL_SHELL_PROFILE_UNAVAILABLE", "This shell profile is unavailable. Select the default shell to continue.")
	}

	pane := s.panes[key]
	theme := terminalTheme(colors)
	if pane != nil && pane.stream == stream && pane.mirror != nil {
		pane.term.UseTheme(theme)
		return nil
	}
	if pane == nil {
		worktree, err := s.storage.GetWorktree(key.worktree)
		if err != nil {
			return err
		}
		dir := worktree.Path
		if config.Cwd.Kind == "fixed" {
			dir = config.Cwd.Path
			if !filepath.IsAbs(dir) || !terminalLocalPath(dir) {
				return sshPromptError("TERMINAL_CWD_UNAVAILABLE", "Select an absolute local terminal directory.")
			}
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return sshPromptError("TERMINAL_CWD_UNAVAILABLE", "The Terminal working directory is unavailable.")
		}
		options := terminal.Options{
			Dir: dir, Env: terminalShellEnvironment(), CleanEnv: true,
			ShellIntegration: true, Scrollback: c.TerminalScrollbackBytes,
			NoClipboardWrite: true, ImageLimit: -1, Theme: theme,
		}
		options.Env = append(options.Env, terminalTabVariable+"="+key.tab)
		pane = &terminalPane{cwd: dir, cellWidth: 8, cellHeight: 16, hooks: s.hooks, device: remoteDevice(ctx)}
		if config.ProviderInstanceID == nil {
			if s.hooks != nil {
				var hookEnv []string
				pane.hookToken, hookEnv, err = s.hooks.registerPane("", key, "", nil)
				if err != nil {
					return err
				}
				options.Env = append(options.Env, hookEnv...)
			}
			pane.term, err = terminal.New(options)
		} else {
			pane.provider = *config.ProviderInstanceID
			err = s.launchProviderTerminal(ctx, key, pane, options, account)
		}
		if err != nil {
			pane.releaseHooks()
			return err
		}
		kind := "terminal"
		if config.ProviderInstanceID != nil {
			kind = "agent"
		}
		s.trackPane(key.worktree, kind, title, pane)
		s.panes[key] = pane
	} else {
		pane.term.UseTheme(theme)
	}
	if pane.hooks != nil {
		pane.hooks.replay(pane.activityHookToken())
	}
	return s.mirrorPane(pane, stream)
}

// mirrorPane gives the view attached on stream its own copy of the screen.
func (s *TerminalService) mirrorPane(pane *terminalPane, stream string) error {
	if pane.mirror != nil && pane.stream == stream {
		return nil
	}
	mirror, err := pane.term.NewMirror()
	if err != nil {
		return err
	}
	if pane.mirror != nil {
		pane.mirror.Close()
	}
	pane.mirror, pane.stream = mirror, stream
	pane.frame, pane.replaced = TerminalFrameState{}, false
	return nil
}

func (s *TerminalService) launchProviderTerminal(ctx context.Context, key terminalKey, pane *terminalPane, options terminal.Options, account **string) error {
	id := pane.provider
	configs, err := s.storage.ListProviders()
	if err != nil {
		return err
	}
	index := slices.IndexFunc(configs, func(config c.ProviderInstanceConfig) bool { return config.InstanceID == id && config.Enabled })
	if index < 0 {
		return sshPromptError("PROVIDER_NOT_READY", "The Provider is disabled or unavailable.")
	}
	config := configs[index]
	pane.providerKind = config.Kind
	saved, err := s.storage.terminalRecovery(ctx, key)
	if err != nil {
		return err
	}
	if saved != nil {
		if saved.kind != config.Kind || saved.metadata.ProviderInstanceID != id ||
			filepath.Clean(saved.cwd) != filepath.Clean(options.Dir) ||
			saved.metadata.ProviderAccountID != nil && s.accounts == nil {
			return terminalRecoveryUnavailable()
		}
		if account == nil && s.accounts != nil {
			// An account removed since leaves the session to the one new work starts on.
			previous := saved.metadata.ProviderAccountID
			kept := previous == nil
			if !kept {
				stored, err := s.storage.GetProviderAccount(*previous)
				if err != nil {
					return err
				}
				kept = stored != nil && stored.Summary.ProviderInstanceID == id
			}
			if kept {
				account = &previous
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// A session belongs to its instance, not to the account it ran on: every
	// account of an instance reads the instance's sessions. Recovery is
	// scoped by the instance's own home, so a Terminal resumes its session
	// on whichever account it starts on.
	ownEnv, err := BuildProviderTerminalEnvironment(config, environmentMap(), nil, home, options.Dir)
	if err != nil {
		return err
	}
	ownHome := home
	if path := providerHome(config.Kind, ownEnv, home); filepath.IsAbs(path) {
		ownHome = path
	}
	scope := terminalRecoveryConfig(config, hookTarget(config.Kind, ownEnv, ownHome, options.Dir).Directory)
	var overrides map[string]*string
	if s.accounts != nil {
		execution, err := s.accounts.ResolveIn(key.worktree, config, account)
		if err != nil {
			return err
		}
		config, overrides, pane.account = execution.Config, execution.EnvironmentOverrides, execution.AccountID
	}
	env, err := BuildProviderTerminalEnvironment(config, environmentMap(), overrides, home, options.Dir)
	if err != nil {
		return err
	}
	if path := providerHome(config.Kind, env, home); filepath.IsAbs(path) {
		home = path
	}
	directory := hookTarget(config.Kind, env, home, options.Dir).Directory
	launchArgs := ProviderTerminalLaunchArgs(config)
	piRoot, piExplicitFile, piOwnRoot := "", "", ""
	if config.Kind == "pi" {
		piRoot, piExplicitFile = providerPiTerminalFiles(directory, env, home, options.Dir, launchArgs)
		piOwnRoot, _ = providerPiTerminalFiles(directory, env, home, options.Dir, nil)
		setPiAccountSessions(env, overrides, options.Dir)
	}
	if saved != nil {
		written := terminalConversationWritten(saved, env, home, options.Dir, directory)
		// Earlier releases recorded the home of the account a session ran on.
		// Its conversation is the instance's now, which finding it here proves.
		moved := written && (config.Kind == "codex" || config.Kind == "claude")
		if !maps.Equal(saved.config, scope) && !moved {
			return terminalRecoveryUnavailable()
		}
		if !written {
			// The agent names its session before it writes the conversation,
			// so one that stopped before the first message left nothing to
			// resume: it starts anew.
			if err := s.storage.deleteTerminalRecovery(key); err != nil {
				return err
			}
			saved = nil
		}
	}
	if saved != nil {
		launchArgs, err = saved.resumeArgs(piRoot, piExplicitFile)
		if err != nil {
			return err
		}
		if piRoot != piOwnRoot {
			// Resuming leaves out the instance's arguments, which chose it.
			launchArgs = append(launchArgs, "--session-dir", piRoot)
		}
	}
	titleEnv := env
	if config.Kind == "opencode" {
		titleEnv = maps.Clone(env)
	}
	launch, err := s.mcp.prepareLaunch(ctx, config, options.Dir, env, launchArgs)
	if err != nil {
		return err
	}
	started := false
	defer func() {
		if !started {
			launch.cleanup()
			_ = os.RemoveAll(pane.providerLaunchDir)
		}
	}()
	if s.chats != nil {
		if err := s.chats.skills.applyDisabled(ctx, config, options.Dir, env, &launch); err != nil {
			return err
		}
	}
	launch.grokPlugins = config.Kind == "grok" && grokTakesPlugins(ctx, config, options.Dir, env)
	if err := s.attachTerminalBrowser(ctx, &launch, config, options.Dir, home, env, key); err != nil {
		return err
	}
	if launch.grokPlugins {
		if err := launch.addGrokPlugin(s.storage.agentLaunchDirectory()); err != nil {
			return err
		}
	}
	if s.hooks != nil {
		if err := s.hooks.attachLaunch(config.Kind, options.Dir, &launch, env); err != nil {
			return err
		}
	}
	args := launch.arguments
	if config.Kind == "grok" && len(launch.rules) > 0 && !slices.ContainsFunc(args, func(arg string) bool { return arg == "--rules" || strings.HasPrefix(arg, "--rules=") }) {
		args = append([]string{"--rules", strings.Join(launch.rules, "\n\n")}, args...)
	}
	if launch.openCode2 && !slices.ContainsFunc(args, func(arg string) bool {
		return arg == "--standalone" || arg == "--server" || strings.HasPrefix(arg, "--server=")
	}) {
		// The background service 2.x uses otherwise has none of this Terminal's
		// settings, and stays after it closes.
		args = append([]string{"--standalone"}, args...)
	}
	if config.Kind == "antigravity" && antigravityMayShare(ctx, config, options.Dir, env, args) {
		// The shared server it may use otherwise starts the MCP servers and hooks
		// with its own environment, which can be another Terminal's.
		args = append([]string{"--no-server"}, args...)
	}
	if config.Kind == "codex" {
		for _, override := range slices.Backward(codex.HomeOverrides(env["CODEX_HOME"])) {
			args = append([]string{"--config", override}, args...)
		}
	}
	for _, override := range launch.codex {
		args = append(args, "--config", override)
	}
	maps.Copy(env, launch.codexSecrets)
	providerEnv := append(probeEnvironmentEntries(env), terminalTabVariable+"="+key.tab)
	if s.hooks != nil {
		var hookEnv []string
		pane.hookToken, hookEnv, err = s.hooks.registerPane(config.Kind, key, id, pane.account)
		if err != nil {
			return err
		}
		providerEnv = append(providerEnv, hookEnv...)
		s.hooks.setTerminalTitleReader(pane.hookToken, s.chats.providerTerminalTitleReader(config, titleEnv, home, options.Dir, args))
		if saved != nil {
			pane.settleToken = pane.hookToken
		}
		if saved != nil && (!core.SameValue(saved.metadata.ProviderAccountID, pane.account) || !maps.Equal(saved.config, scope)) {
			// The session goes on under this account, also after a restart.
			saved.metadata.ProviderAccountID, saved.config = pane.account, scope
			if err := s.storage.saveTerminalRecovery(key, *saved); err != nil {
				return err
			}
		}
		s.hooks.setTerminalRecovery(pane.hookToken, &terminalRecoveryCapture{
			storage: s.storage, key: key, piRoot: piRoot, piExplicitFile: piExplicitFile, last: saved,
			base: terminalRecovery{
				kind: config.Kind, cwd: options.Dir, config: scope,
				metadata: terminalRecoveryMetadata{ProviderInstanceID: id, ProviderAccountID: pane.account},
			},
		})
		if config.Kind == "codex" || config.Kind == "antigravity" || config.Kind == "grok" {
			// They report their activity in their output.
			token := pane.hookToken
			s.hooks.statusFromTerminal(token)
			options.OSC = []int{terminalStatusOSC}
			options.OnOSC = func(_ int, text string) {
				if config.Kind == "grok" && text == "?" {
					// It asks whether the terminal takes reports. The launch holds
					// the lock until the pane has its terminal.
					go func() {
						s.mu.Lock()
						defer s.mu.Unlock()
						if pane.term != nil {
							pane.term.Send([]byte(terminalStatusOffer))
						}
					}()
					return
				}
				s.hooks.terminalReport(token, config.Kind, text)
			}
			if config.Kind == "grok" {
				s.hooks.nameSession(token, config.Kind, grokNamedSession(args), func(session string) string {
					return grokSessionOnScreen(directory, session)
				})
			}
		}
	}
	err = providers.LaunchProviderProcess(config.BinaryPath, options.Dir, providerEnv, func(binary providers.Launch) error {
		pane.observeOpenCodeRoute = config.Kind == "opencode" && s.hooks != nil
		observed := terminalOpenCodeNone
		if pane.observeOpenCodeRoute {
			observed = terminalOpenCode1
			if launch.openCode2 {
				observed = terminalOpenCode2
			}
		}
		pane.providerLaunchDir, err = prepareTerminalAgent(&options, binary.Argv(args...), providerEnv, observed)
		if err != nil {
			return err
		}
		if pane.providerLaunchDir != "" && s.hooks != nil {
			pane.providerHookToken = pane.hookToken
			if pane.observeOpenCodeRoute {
				pane.openCodeRouteToken = pane.hookToken
			}
			var hookEnv []string
			pane.hookToken, hookEnv, err = s.hooks.registerPane("", key, "", nil)
			if err != nil {
				return err
			}
			options.Env = append(options.Env, hookEnv...)
		}
		pane.term, err = terminal.New(options)
		return err
	})
	if err != nil {
		return err
	}
	started = true
	go s.watchProviderTerminal(key, pane, launch.cleanup)
	return nil
}

// A new interactive PTY owns its capabilities. Launcher variables such as
// NO_COLOR describe the caller's output, while login files may opt out locally.
func terminalShellEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		return name == "NO_COLOR" || name == "TERM" || name == "COLORTERM"
	})
}

func (s *TerminalService) watchProviderTerminal(key terminalKey, pane *terminalPane, cleanup func()) {
	defer cleanup()
	if pane.providerLaunchDir == "" {
		// Without a launch directory, as on Windows, only a resumed session's
		// readiness needs watching.
		s.settleWhenDrawn(pane)
		<-pane.term.Done()
		return
	}
	defer func() { _ = os.RemoveAll(pane.providerLaunchDir) }()
	timer := time.NewTicker(75 * time.Millisecond)
	defer timer.Stop()
	ready := recoveryReadiness{started: time.Now()}
	for {
		if pane.settleToken != "" && ready.observe(pane.term.Text, time.Now()) {
			s.hooks.settleRecovered(pane.settleToken)
			pane.settleToken = ""
		}
		if _, err := os.Stat(filepath.Join(pane.providerLaunchDir, "shell")); err == nil {
			s.mu.Lock()
			var saveErr error
			if s.panes[key] == pane {
				saveErr = s.finishProviderTerminal(key, pane)
			}
			s.mu.Unlock()
			if saveErr == nil {
				return
			}
			log.Printf("Terminal could not save its Shell state: %v", saveErr)
		} else {
			pane.syncOpenCodeRoute()
		}
		select {
		case <-pane.term.Done():
			return
		case <-timer.C:
		}
	}
}

func (p *terminalPane) syncOpenCodeRoute() {
	if !p.observeOpenCodeRoute || p.providerLaunchDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(p.providerLaunchDir, "opencode-route"))
	if err != nil || len(raw) == 0 || len(raw) > 257 {
		return
	}
	id, ok := strings.CutSuffix(string(raw), "\n")
	if ok && (id == "" || terminalRecoverySessionID.MatchString(id)) {
		// The provider token stays the owner for the lifetime of this observer.
		p.hooks.updateOpenCodeTerminalRoute(p.openCodeRouteToken, id)
	}
}

func (s *TerminalService) finishProviderTerminal(key terminalKey, pane *terminalPane) error {
	if err := s.sessions.returnTerminalToShell(key, pane.provider); err != nil {
		return err
	}
	if pane.hooks != nil {
		pane.hooks.unregister(pane.providerHookToken)
	}
	pane.providerHookToken = ""
	pane.provider, pane.account = "", nil
	if err := s.storage.deleteTerminalRecovery(key); err != nil {
		log.Printf("Terminal recovery cleanup failed: %v", err)
	}
	return nil
}

func terminalTheme(colors *c.TerminalColors) *terminal.Theme {
	if colors == nil {
		return nil
	}
	rgb := func(color [3]uint8) ui.Color { return ui.RGB(color[0], color[1], color[2]) }
	theme := &terminal.Theme{
		Background: rgb(colors.Background), Foreground: rgb(colors.Foreground), Cursor: rgb(colors.Cursor),
	}
	for i, color := range colors.Palette {
		theme.Palette[i] = rgb(color)
	}
	return theme
}

// savedTab is a Terminal's Tab, from whichever view shows it.
func (s *TerminalService) savedTab(key terminalKey) (*c.TerminalTab, error) {
	tab, _, err := s.sessions.TerminalTab(key.tab)
	if err != nil {
		return nil, err
	}
	if tab == nil {
		return nil, errors.New("terminal tab is unavailable")
	}
	return tab, nil
}

// terminalKeyLocked names a Terminal pane by its Tab and pane. The Worktree it
// runs in comes from its Tab, or from its running panes once no view holds
// the Tab; given stands in only for a command's output Terminal and a
// Terminal Runtime has no record of.
func (s *TerminalService) terminalKeyLocked(given, tab, pane string) (terminalKey, error) {
	if c.IsScriptRunTab(tab) || s.sessions == nil {
		return terminalKey{given, tab, pane}, nil
	}
	found, runs, err := s.sessions.TerminalTab(tab)
	if err != nil {
		return terminalKey{}, err
	}
	if found != nil {
		return terminalKey{runs, tab, pane}, nil
	}
	if key, ok := s.liveTerminalKeyLocked(tab, pane); ok {
		return key, nil
	}
	return terminalKey{given, tab, pane}, nil
}

// resolveTerminalKey finds where a request's Terminal Tab runs. A Tab with a
// live process keeps running where it started, so frames and input need no
// view lookup; the views are read without holding the service lock.
func (s *TerminalService) resolveTerminalKey(given, tab, pane string) (terminalKey, error) {
	if c.IsScriptRunTab(tab) || s.sessions == nil {
		return terminalKey{given, tab, pane}, nil
	}
	s.mu.Lock()
	key, ok := s.liveTerminalKeyLocked(tab, pane)
	s.mu.Unlock()
	if ok {
		return key, nil
	}
	found, runs, err := s.sessions.TerminalTab(tab)
	if err != nil {
		return terminalKey{}, err
	}
	if found != nil {
		return terminalKey{runs, tab, pane}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if key, ok := s.liveTerminalKeyLocked(tab, pane); ok {
		return key, nil
	}
	return terminalKey{given, tab, pane}, nil
}

// liveTerminalKeyLocked finds the Worktree a Tab's running or stopping
// process was started in.
func (s *TerminalService) liveTerminalKeyLocked(tab, pane string) (terminalKey, bool) {
	for owner := range s.panes {
		if owner.tab == tab {
			return terminalKey{owner.worktree, tab, pane}, true
		}
	}
	for owner := range s.stopping {
		if owner.tab == tab {
			return terminalKey{owner.worktree, tab, pane}, true
		}
	}
	return terminalKey{}, false
}

func (p *terminalPane) inspectClose(ctx context.Context) (c.TerminalCloseProcess, bool) {
	select {
	case <-p.term.Done():
		return c.TerminalCloseProcess{}, false
	default:
	}
	processName, active := inspectTerminalProcess(ctx, p.term.ProcessID())
	// The process may exit while the OS is inspecting it.
	select {
	case <-p.term.Done():
		return c.TerminalCloseProcess{}, false
	default:
	}
	// The initial Provider shares the runner's foreground group. Once it
	// exits, an ordinary login shell may own that group at an idle prompt.
	if !active && p.provider == "" {
		return c.TerminalCloseProcess{}, false
	}
	// The PTY's own process is then Hearth's runner, not the Provider. The Tab
	// title already names the Provider.
	if p.provider != "" {
		processName = ""
	}
	cwd := p.term.Dir()
	if cwd == "" {
		cwd = p.cwd
	}
	return c.TerminalCloseProcess{ProcessName: processName, Cwd: cwd}, true
}

func (p *terminalPane) releaseHooks() {
	if p.hooks != nil {
		p.hooks.unregister(p.hookToken)
		p.hooks.unregister(p.providerHookToken)
	}
}

func (p *terminalPane) activityHookToken() string {
	if p.providerHookToken != "" {
		return p.providerHookToken
	}
	return p.hookToken
}

// close closes the PTY. The returned channel closes once its process, and on
// Windows every program in its console, has ended.
func (p *terminalPane) close() <-chan struct{} {
	if p.pasteDirectory != "" {
		defer func() { _ = os.RemoveAll(p.pasteDirectory) }()
	}
	p.releaseHooks()
	if p.mirror != nil {
		p.mirror.Close()
	}
	console := processes.HoldConsole(p.term.ProcessID())
	_ = p.term.Close()
	if console == nil {
		return p.term.Done()
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		console()
		<-p.term.Done()
	}()
	return ended
}

// Close releases all local shell processes when the Runtime exits.
func (s *TerminalService) Close() {
	_ = s.shutdown(context.Background())
}

// CheckRestart preserves pending retirement records until the user can retry.
func (s *TerminalService) CheckRestart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batch != nil || len(s.stopping) != 0 || s.shutdownDone != nil {
		return &c.RuntimeError{Code: "TERMINAL_RESTART_BLOCKED", Message: "Terminal termination is still pending."}
	}
	for _, pane := range s.allPanesLocked() {
		if pane.term.ProcessID() > 0 {
			continue
		}
		select {
		case <-pane.term.Done():
		default:
			return &c.RuntimeError{Code: "TERMINAL_RESTART_BLOCKED", Message: "A terminal is still starting."}
		}
	}
	return nil
}

func (s *TerminalService) shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.shutdownDone == nil {
		for key, pane := range s.panes {
			if pane.providerLaunchDir != "" && pane.provider != "" {
				if _, err := os.Stat(filepath.Join(pane.providerLaunchDir, "shell")); err == nil {
					if err := s.finishProviderTerminal(key, pane); err != nil {
						s.mu.Unlock()
						return err
					}
				}
			}
			pane.syncOpenCodeRoute()
		}
		s.shutdownDone = make(chan struct{})
		clear(s.linkFiles)
		panes, done := s.allPanesLocked(), s.shutdownDone
		stopping := maps.Clone(s.stopping)
		s.panes = make(map[terminalKey]*terminalPane)
		s.commands = make(map[scriptRunKey]*terminalPane)
		// A timed-out caller must be able to wait for the same PTYs on retry.
		go func() {
			var ended []<-chan struct{}
			for _, pane := range panes {
				ended = append(ended, pane.close())
			}
			for _, end := range ended {
				<-end
			}
			for _, pending := range stopping {
				for _, exit := range pending.exits {
					<-exit.done
				}
			}
			close(done)
		}()
	}
	done := s.shutdownDone
	s.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *TerminalService) closeProviderTerminals(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, pane := range s.panes {
		if pane.provider == id {
			pane.close()
			delete(s.panes, key)
		}
	}
}

// trackPane counts a running pane against its Worktree, so it blocks removing
// the Worktree and shows in resource usage until its process exits.
func (s *TerminalService) trackPane(worktree, kind, title string, pane *terminalPane) {
	if s.resources == nil {
		return
	}
	release := s.resources.RegisterExecution(worktree, "native-pty:"+uuid.NewString(), "terminal")
	releaseProcess := s.resources.observeProcess(worktree, kind, title, func() int {
		select {
		case <-pane.term.Done():
			return 0
		default:
			return pane.term.ProcessID()
		}
	})
	go func() {
		<-pane.term.Done()
		releaseProcess()
		release()
	}()
}

// paneLocked finds a pane by its key: a command's output Terminal reads the
// command's process, every other Terminal its own pane.
func (s *TerminalService) paneLocked(key terminalKey) *terminalPane {
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		if key.pane != c.ScriptRunPaneID {
			return nil
		}
		return s.commands[scriptRunKey{key.worktree, script}]
	}
	return s.panes[key]
}

// tabPanesLocked lists a Tab's panes by key, whichever map holds them.
func (s *TerminalService) tabPanesLocked(key terminalKey) map[terminalKey]*terminalPane {
	result := map[terminalKey]*terminalPane{}
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		if pane := s.commands[scriptRunKey{key.worktree, script}]; pane != nil {
			result[terminalKey{key.worktree, key.tab, c.ScriptRunPaneID}] = pane
		}
		return result
	}
	for owner, pane := range s.panes {
		if owner.worktree == key.worktree && owner.tab == key.tab {
			result[owner] = pane
		}
	}
	return result
}

// forgetPaneLocked drops a closed pane from whichever map holds it.
func (s *TerminalService) forgetPaneLocked(key terminalKey) {
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		delete(s.commands, scriptRunKey{key.worktree, script})
		return
	}
	delete(s.panes, key)
}

// allPanesLocked lists Terminals and command processes together, for checks
// that cover every PTY.
func (s *TerminalService) allPanesLocked() []*terminalPane {
	result := make([]*terminalPane, 0, len(s.panes)+len(s.commands))
	for _, pane := range s.panes {
		result = append(result, pane)
	}
	for _, pane := range s.commands {
		result = append(result, pane)
	}
	return result
}

// settleWhenDrawn marks a resumed session idle once its screen is drawn and
// quiet, or when its Terminal ends first.
func (s *TerminalService) settleWhenDrawn(pane *terminalPane) {
	if pane.settleToken == "" {
		return
	}
	ticker := time.NewTicker(recoveryCheck)
	defer ticker.Stop()
	ready := recoveryReadiness{started: time.Now()}
	for !ready.observe(pane.term.Text, time.Now()) {
		select {
		case <-pane.term.Done():
			return
		case <-ticker.C:
		}
	}
	s.hooks.settleRecovered(pane.settleToken)
	pane.settleToken = ""
}

// continueAgentOnAccount restarts the agent in a pane on another account of
// its instance. Every account of an instance reads the same sessions, so the
// agent resumes the session the pane recorded; one that recorded none starts
// anew. The view keeps its stream and sees the new process in place. An
// agent in the middle of a Turn keeps running: ending it would cut the Turn.
func (s *TerminalService) continueAgentOnAccount(ctx context.Context, key terminalKey, pane *terminalPane, in c.TerminalRequest) error {
	if pane.provider == "" || s.accounts == nil {
		return sshPromptError("TERMINAL_AGENT_UNAVAILABLE", "The Terminal is not running an agent.")
	}
	if in.Colors == nil {
		return errors.New("terminal colors are required")
	}
	if pane.hooks != nil {
		if _, activity, _ := pane.hooks.status(pane.activityHookToken()); c.TerminalAgentBusy(activity) {
			return sshPromptError("TERMINAL_AGENT_BUSY", "The agent is working.")
		}
	}
	if core.SameValue(pane.account, in.ProviderAccountID) {
		return nil
	}
	account, previous := in.ProviderAccountID, pane.account
	// An account that cannot start must not cost the person the running agent.
	if err := s.checkTerminalAccount(pane, &account); err != nil {
		return err
	}
	// From here the agent ends, so another one starts whatever becomes of the
	// request. Other Terminals go on while it stops; this pane's requests wait.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	pane.restarting = make(chan struct{})
	defer close(pane.restarting)
	ended := pane.close()
	s.mu.Unlock()
	select {
	case <-ended:
	case <-time.After(terminalRestartGrace):
		// Closing kills an agent that ignores the hangup; what is left is a
		// process of its own that keeps the PTY open.
	}
	s.mu.Lock()
	if s.panes[key] != pane {
		return errors.New("terminal pane is unavailable")
	}
	delete(s.panes, key)
	err := s.attachPane(ctx, key, pane.stream, in.Colors, nil, &account)
	if err != nil {
		// The failed start may have used up its time.
		retry, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if back := s.attachPane(retry, key, pane.stream, in.Colors, nil, &previous); back != nil {
			return errors.Join(err, back)
		}
	}
	if next := s.panes[key]; next != nil {
		next.replaced = true
	}
	return err
}

// terminalRestartGrace is how long an ended agent may take to leave its PTY.
const terminalRestartGrace = 5 * time.Second

// awaitRestartLocked waits, without the lock, for a pane's agent to be
// replaced on another account.
func (s *TerminalService) awaitRestartLocked(ctx context.Context, key terminalKey) error {
	for ctx.Err() == nil {
		pane := s.panes[key]
		if pane == nil || pane.restarting == nil {
			return nil
		}
		s.mu.Unlock()
		select {
		case <-pane.restarting:
		case <-ctx.Done():
		}
		s.mu.Lock()
	}
	return ctx.Err()
}

// checkTerminalAccount prepares an account for the agent of a pane without
// starting it.
func (s *TerminalService) checkTerminalAccount(pane *terminalPane, account **string) error {
	config, ok := s.storage.ProviderSettings().Instance(pane.provider)
	if !ok || !config.Enabled {
		return sshPromptError("TERMINAL_AGENT_UNAVAILABLE", "The Terminal is not running an agent.")
	}
	execution, err := s.accounts.Resolve(config, account)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	_, err = BuildProviderTerminalEnvironment(execution.Config, environmentMap(), execution.EnvironmentOverrides, home, pane.cwd)
	return err
}
