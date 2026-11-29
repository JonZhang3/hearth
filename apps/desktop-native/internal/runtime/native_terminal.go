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

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/providers"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type nativeTerminalKey struct{ worktree, tab, pane string }

type nativeTerminalPane struct {
	// title names a command's process in the list shown before quitting.
	title  string
	term   *terminal.Terminal
	mirror *terminal.Mirror
	// settleToken is a resumed session's hook token until its screen is
	// drawn; only the provider watcher reads it after launch.
	settleToken           string
	frame                 NativeTerminalFrameState
	stream                string
	provider              string
	account               *string
	hooks                 *NativeAgentHooks
	hookToken             string
	providerHookToken     string
	providerLaunchDir     string
	observeOpenCodeRoute  bool
	openCodeRouteToken    string
	cwd                   string
	cellWidth, cellHeight int
	pasteDirectory        string
	pasteBytes            int
}

// NativeTerminalFrameState holds a single ordered mirror frame while it is sent.
type NativeTerminalFrameState struct {
	pending c.NativeTerminalFrame
}

func (s *NativeTerminalFrameState) next() c.NativeTerminalFrame {
	const chunkSize = 256 << 10
	next := s.pending
	if len(next.Data) <= chunkSize {
		s.pending = c.NativeTerminalFrame{}
		return next
	}
	next.Data = next.Data[:chunkSize:chunkSize]
	next.Exited = false
	next.ExitCode = 0
	s.pending.Data = s.pending.Data[chunkSize:]
	return next
}

// NativeTerminalService owns PTYs and their authoritative screens. Desktop
// views attach to a pane and cannot start arbitrary commands through the RPC.
type NativeTerminalService struct {
	chats        *ChatService
	mu           sync.Mutex
	storage      *SQLiteStorage
	sessions     *SessionSnapshotStore
	retired      *RetiredTerminalTabs
	hooks        *NativeAgentHooks
	mcp          *McpSettings
	accounts     *ProviderAccountExecutions
	resources    *WorktreeResources
	projectQueue *KeyedOperationQueue
	panes        map[nativeTerminalKey]*nativeTerminalPane
	// commands holds each Worktree's command processes apart from its
	// Terminals: they belong to the Worktree, not to a view.
	commands        map[scriptRunKey]*nativeTerminalPane
	batch           *nativeTerminalBatch
	stopping        map[nativeTerminalKey]*terminalRetirement
	linkFiles       map[nativeTerminalFileKey]nativeTerminalFile
	chatFileTickets map[string]chatFileTicket
	shutdownDone    chan struct{}
	remoteStreams   sync.Map
}

// AttachChats shares the Runtime OpenCode service for terminal title reads.
func (s *NativeTerminalService) AttachChats(chats *ChatService) { s.chats = chats }

func NewNativeTerminalService(storage *SQLiteStorage, sessions *SessionSnapshotStore, retired *RetiredTerminalTabs) *NativeTerminalService {
	s := &NativeTerminalService{storage: storage, sessions: sessions, retired: retired, panes: make(map[nativeTerminalKey]*nativeTerminalPane), commands: make(map[scriptRunKey]*nativeTerminalPane)}
	if sessions != nil {
		sessions.OnTerminalsReleased(func(tabs []releasedTerminal) { go s.endReleasedTerminals(tabs) })
	}
	return s
}

// AttachAgentHooks must be called before the Runtime starts serving terminals.
func (s *NativeTerminalService) AttachAgentHooks(hooks *NativeAgentHooks) { s.hooks = hooks }

func (s *NativeTerminalService) AttachMcpSettings(settings *McpSettings) { s.mcp = settings }

// AttachAccounts shares account execution isolation with the Chat owner.
func (s *NativeTerminalService) AttachAccounts(accounts *ProviderAccountExecutions) {
	s.accounts = accounts
}

// AttachWorktreeResources connects live PTY ownership to Project removal.
func (s *NativeTerminalService) AttachWorktreeResources(resources *WorktreeResources, queue *KeyedOperationQueue) {
	s.resources, s.projectQueue = resources, queue
}

func (s *NativeTerminalService) Handle(ctx context.Context, request c.Request) (any, error) {
	var in c.NativeTerminalRequest
	if err := json.Unmarshal(request.Params, &in); err != nil {
		return nil, err
	}
	return s.handle(ctx, request, in, false)
}

func (s *NativeTerminalService) handle(ctx context.Context, request c.Request, in c.NativeTerminalRequest, relayShell bool) (any, error) {
	if len(request.Host) == 0 {
		switch request.Method {
		case "nativeTerminal.inventory":
			return s.terminalInventory()
		case "nativeTerminal.terminate":
			return s.terminateTerminalTargets(ctx, in.Targets)
		case "nativeTerminal.inspectChat":
			return s.inspectChatTerminals(ctx, in.WorktreeID, in.ThreadID)
		case "nativeTerminal.terminateAll":
			return s.terminateAllTerminals(ctx)
		case "nativeTerminal.shutdown":
			return nil, s.shutdown(ctx)
		case "nativeTerminal.link.read", "nativeTerminal.link.close", "nativeTerminal.link.system", "nativeTerminal.link.preview":
			return s.handleTerminalLinkFile(request.Method, in)
		}
	}
	dataLimit := 256 << 10
	if request.Method == "nativeTerminal.pasteImage" {
		dataLimit = nativeTerminalPasteLimit
	}
	if in.WorktreeID == "" || in.TabID == "" || len(in.Data) > dataLimit || len(in.StreamID) > 64 {
		return nil, errors.New("invalid terminal request")
	}
	if len(request.Host) != 0 {
		return nil, errors.New("local terminal cannot target another host")
	}
	key := nativeTerminalKey{in.WorktreeID, in.TabID, in.PaneID}
	if request.Method == "nativeTerminal.link.check" {
		s.mu.Lock()
		pane := s.paneLocked(key)
		valid := pane != nil && pane.stream == in.StreamID && pane.mirror != nil
		s.mu.Unlock()
		if !valid {
			return false, nil
		}
		_, err := parseNativeTerminalLink(in.Link, terminalLinkDirectory(ctx, pane, in.Link))
		s.mu.Lock()
		current := s.paneLocked(key)
		valid = current == pane && current.stream == in.StreamID && current.mirror != nil
		s.mu.Unlock()
		return err == nil && valid && ctx.Err() == nil, nil
	}
	if request.Method == "nativeTerminal.attach" && s.projectQueue != nil {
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
			return nil, s.attach(ctx, key, in.StreamID, in.Colors, relayShell)
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch request.Method {
	case "nativeTerminal.attach":
		return nil, s.attach(ctx, key, in.StreamID, in.Colors, relayShell)
	case "nativeTerminal.close":
		if err := AssertLocalWorktree(s.storage, in.WorktreeID); err != nil {
			return nil, err
		}
		if !relayShell {
			if _, err := s.savedTab(key); err != nil && !s.retired.Contains(key.worktree, key.tab) {
				return nil, err
			}
		}
		var result c.NativeTerminalCloseResult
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
			s.retired.Record(key.worktree, key.tab)
			return result, nil
		}
		return result, s.retireLocalTerminal(key)
	}
	pane := s.paneLocked(key)
	if pane == nil && s.retired.Contains(key.worktree, key.tab) {
		return nil, sshPromptError("TERMINAL_RETIRED", "The Terminal was closed.")
	}
	if pane == nil || pane.stream != in.StreamID || pane.mirror == nil {
		return nil, errors.New("terminal attachment is no longer active")
	}
	switch request.Method {
	case "nativeTerminal.frame":
		if len(pane.frame.pending.Data) > 0 {
			return pane.frame.next(), nil
		}
		var frame c.NativeTerminalFrame
		frame.Data, _ = pane.mirror.Frame()
		frame.Cols, frame.Rows = pane.term.Size()
		frame.CellWidth, frame.CellHeight = pane.cellWidth, pane.cellHeight
		frame.ReturnedToShell = pane.providerLaunchDir != "" && pane.provider == ""
		if pane.hooks != nil {
			frame.AgentKind, frame.AgentActivity, frame.AgentTitle = pane.hooks.status(pane.activityHookToken())
		}
		select {
		case <-pane.term.Done():
			frame.Exited, frame.ExitCode = true, pane.term.ExitCode()
			pane.releaseHooks()
			frame.AgentKind, frame.AgentActivity, frame.AgentTitle = "", "", ""
		default:
		}
		pane.frame.pending = frame
		return pane.frame.next(), nil
	case "nativeTerminal.resize":
		if in.Cols < 1 || in.Cols > 1000 || in.Rows < 1 || in.Rows > 500 || in.CellWidth < 1 || in.CellWidth > 256 || in.CellHeight < 1 || in.CellHeight > 256 {
			return nil, errors.New("invalid terminal grid size")
		}
		pane.cellWidth, pane.cellHeight = in.CellWidth, in.CellHeight
		pane.term.ResizePixels(in.Cols, in.Rows, in.CellWidth, in.CellHeight)
	case "nativeTerminal.input":
		pane.term.Send(in.Data)
	case "nativeTerminal.signal":
		return nil, signalNativeTerminalProcess(ctx, pane.term, in.Signal)
	case "nativeTerminal.clear":
		pane.term.ClearScreen()
	case "nativeTerminal.link":
		return s.resolveTerminalLink(ctx, in.Link, pane)
	case "nativeTerminal.link.open":
		target, err := s.resolveTerminalLink(ctx, in.Link, pane)
		if err != nil {
			return nil, err
		}
		if target.Kind != "file" || target.WorktreeID != "" || target.Path != in.ExpectedPath {
			return nil, errors.New("The Terminal file has changed")
		}
		return nil, s.grantTerminalLinkFile(in.WorktreeID, in.FileTabID, target.Path)
	case "nativeTerminal.pasteImage":
		return pane.stagePasteImage(in.Data)
	case "nativeTerminal.stageAnnotation":
		return pane.stageAnnotation(ctx, in.Annotation)
	case "nativeTerminal.theme":
		if in.Colors == nil {
			return nil, errors.New("terminal colors are required")
		}
		pane.term.UseTheme(nativeTerminalTheme(in.Colors))
	default:
		return nil, errors.New("unknown native terminal operation")
	}
	return nil, nil
}

func (s *NativeTerminalService) attach(ctx context.Context, key nativeTerminalKey, stream string, colors *c.NativeTerminalColors, relayShell bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.shutdownDone != nil {
		return errors.New("Terminal is shutting down")
	}
	if s.batch != nil {
		return errors.New("Terminal termination is in progress")
	}
	if s.stopping[nativeTerminalKey{worktree: key.worktree, tab: key.tab}] != nil {
		return errors.New("terminal process has not stopped")
	}
	if key.pane == "" || stream == "" || s.retired.Contains(key.worktree, key.tab) {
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
			return sshPromptError("TERMINAL_TARGET_UNAVAILABLE", "The command has not run in this Worktree.")
		}
		pane.term.UseTheme(nativeTerminalTheme(colors))
		return s.mirrorPane(pane, stream)
	}
	var config c.TerminalPaneConfig
	var title string
	if relayShell {
		for owner := range s.panes {
			if owner.worktree == key.worktree && owner.tab == key.tab && owner.pane != key.pane {
				return errors.New("SSH Terminal pane has changed")
			}
		}
		title = "Terminal"
		config.Target.Kind = "local"
		config.Cwd.Kind = "worktree"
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
	theme := nativeTerminalTheme(colors)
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
			if !filepath.IsAbs(dir) || !nativeTerminalLocalPath(dir) {
				return sshPromptError("TERMINAL_CWD_UNAVAILABLE", "Select an absolute local terminal directory.")
			}
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return sshPromptError("TERMINAL_CWD_UNAVAILABLE", "The Terminal working directory is unavailable.")
		}
		options := terminal.Options{
			Dir: dir, Env: nativeTerminalShellEnvironment(), CleanEnv: true,
			ShellIntegration: true, Scrollback: c.NativeTerminalScrollbackBytes,
			NoClipboardWrite: true, ImageLimit: -1, Theme: theme,
		}
		pane = &nativeTerminalPane{cwd: dir, cellWidth: 8, cellHeight: 16, hooks: s.hooks}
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
			err = s.launchProviderTerminal(ctx, key, pane, options)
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
func (s *NativeTerminalService) mirrorPane(pane *nativeTerminalPane, stream string) error {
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
	pane.frame = NativeTerminalFrameState{}
	return nil
}

func (s *NativeTerminalService) launchProviderTerminal(ctx context.Context, key nativeTerminalKey, pane *nativeTerminalPane, options terminal.Options) error {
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
	saved, err := s.storage.terminalRecovery(ctx, key)
	if err != nil {
		return err
	}
	var requested **string
	if saved != nil {
		if saved.kind != config.Kind || saved.metadata.ProviderInstanceID != id ||
			filepath.Clean(saved.cwd) != filepath.Clean(options.Dir) ||
			saved.metadata.ProviderAccountID != nil && s.accounts == nil {
			return terminalRecoveryUnavailable()
		}
		requested = &saved.metadata.ProviderAccountID
	}
	var overrides map[string]*string
	if s.accounts != nil {
		execution, err := s.accounts.Resolve(config, requested)
		if err != nil {
			return err
		}
		config, overrides, pane.account = execution.Config, execution.EnvironmentOverrides, execution.AccountID
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	env, err := BuildProviderTerminalEnvironment(config, environmentMap(), overrides, home, options.Dir)
	if err != nil {
		return err
	}
	if path := env["HOME"]; filepath.IsAbs(path) {
		home = path
	}
	directory := nativeHookTarget(config.Kind, env, home, options.Dir).Directory
	scope := terminalRecoveryConfig(config, directory)
	launchArgs := ProviderTerminalLaunchArgs(config)
	piRoot, piExplicitFile := "", ""
	if config.Kind == "pi" {
		piRoot, piExplicitFile = providerPiTerminalFiles(directory, home, options.Dir, launchArgs)
	}
	if saved != nil {
		if !maps.Equal(saved.config, scope) {
			return terminalRecoveryUnavailable()
		}
		launchArgs, err = saved.resumeArgs(piRoot, piExplicitFile)
		if err != nil {
			return err
		}
		if config.Kind == "pi" && piRoot != filepath.Join(directory, "sessions") {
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
	args := launch.arguments
	for _, override := range launch.codex {
		args = append(args, "--config", override)
	}
	providerEnv := probeEnvironmentEntries(env)
	if s.hooks != nil {
		if err := s.hooks.prepare(config.Kind, env, home, options.Dir); err != nil {
			return err
		}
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
		s.hooks.setTerminalRecovery(pane.hookToken, &nativeTerminalRecoveryCapture{
			storage: s.storage, key: key, piRoot: piRoot, piExplicitFile: piExplicitFile, last: saved,
			base: nativeTerminalRecovery{
				kind: config.Kind, cwd: options.Dir, config: scope,
				metadata: nativeTerminalRecoveryMetadata{ProviderInstanceID: id, ProviderAccountID: pane.account},
			},
		})
	}
	err = providers.LaunchProviderProcess(config.BinaryPath, options.Dir, providerEnv, func(binary string) error {
		pane.observeOpenCodeRoute = config.Kind == "opencode" && s.hooks != nil
		pane.providerLaunchDir, err = prepareNativeTerminalAgent(&options, append([]string{binary}, args...), providerEnv, pane.observeOpenCodeRoute)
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
func nativeTerminalShellEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		return name == "NO_COLOR" || name == "TERM" || name == "COLORTERM"
	})
}

func (s *NativeTerminalService) watchProviderTerminal(key nativeTerminalKey, pane *nativeTerminalPane, cleanup func()) {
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

func (p *nativeTerminalPane) syncOpenCodeRoute() {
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

func (s *NativeTerminalService) finishProviderTerminal(key nativeTerminalKey, pane *nativeTerminalPane) error {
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

func nativeTerminalTheme(colors *c.NativeTerminalColors) *terminal.Theme {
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

func (s *NativeTerminalService) savedTab(key nativeTerminalKey) (*c.TerminalTab, error) {
	session, err := s.sessions.GetWorktree(key.worktree)
	if err != nil {
		return nil, err
	}
	for _, item := range session.Tabs {
		if tab, ok := item.(*c.TerminalTab); ok && tab.ID == key.tab {
			return tab, nil
		}
	}
	return nil, errors.New("terminal tab is unavailable")
}

func (p *nativeTerminalPane) inspectClose(ctx context.Context) (c.NativeTerminalCloseProcess, bool) {
	select {
	case <-p.term.Done():
		return c.NativeTerminalCloseProcess{}, false
	default:
	}
	processName, active := inspectNativeTerminalProcess(ctx, p.term.ProcessID())
	// The process may exit while the OS is inspecting it.
	select {
	case <-p.term.Done():
		return c.NativeTerminalCloseProcess{}, false
	default:
	}
	// The initial Provider shares the runner's foreground group. Once it
	// exits, an ordinary login shell may own that group at an idle prompt.
	if !active && p.provider == "" {
		return c.NativeTerminalCloseProcess{}, false
	}
	cwd := p.term.Dir()
	if cwd == "" {
		cwd = p.cwd
	}
	return c.NativeTerminalCloseProcess{ProcessName: processName, Cwd: cwd}, true
}

func (p *nativeTerminalPane) releaseHooks() {
	if p.hooks != nil {
		p.hooks.unregister(p.hookToken)
		p.hooks.unregister(p.providerHookToken)
	}
}

func (p *nativeTerminalPane) activityHookToken() string {
	if p.providerHookToken != "" {
		return p.providerHookToken
	}
	return p.hookToken
}

func (p *nativeTerminalPane) close() {
	if p.pasteDirectory != "" {
		defer func() { _ = os.RemoveAll(p.pasteDirectory) }()
	}
	p.releaseHooks()
	if p.mirror != nil {
		p.mirror.Close()
	}
	_ = p.term.Close()
}

// Close releases all local shell processes when the Runtime exits.
func (s *NativeTerminalService) Close() {
	_ = s.shutdown(context.Background())
}

// CheckRestart preserves pending retirement records until the user can retry.
func (s *NativeTerminalService) CheckRestart() error {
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

func (s *NativeTerminalService) shutdown(ctx context.Context) error {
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
		s.panes = make(map[nativeTerminalKey]*nativeTerminalPane)
		s.commands = make(map[scriptRunKey]*nativeTerminalPane)
		// A timed-out caller must be able to wait for the same PTYs on retry.
		go func() {
			for _, pane := range panes {
				pane.close()
			}
			for _, pane := range panes {
				<-pane.term.Done()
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

func (s *NativeTerminalService) closeProviderTerminals(id string) {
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
func (s *NativeTerminalService) trackPane(worktree, kind, title string, pane *nativeTerminalPane) {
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
func (s *NativeTerminalService) paneLocked(key nativeTerminalKey) *nativeTerminalPane {
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		if key.pane != c.ScriptRunPaneID {
			return nil
		}
		return s.commands[scriptRunKey{key.worktree, script}]
	}
	return s.panes[key]
}

// tabPanesLocked lists a Tab's panes by key, whichever map holds them.
func (s *NativeTerminalService) tabPanesLocked(key nativeTerminalKey) map[nativeTerminalKey]*nativeTerminalPane {
	result := map[nativeTerminalKey]*nativeTerminalPane{}
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		if pane := s.commands[scriptRunKey{key.worktree, script}]; pane != nil {
			result[nativeTerminalKey{key.worktree, key.tab, c.ScriptRunPaneID}] = pane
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
func (s *NativeTerminalService) forgetPaneLocked(key nativeTerminalKey) {
	if script, ok := c.ScriptRunScriptID(key.tab); ok {
		delete(s.commands, scriptRunKey{key.worktree, script})
		return
	}
	delete(s.panes, key)
}

// allPanesLocked lists Terminals and command processes together, for checks
// that cover every PTY.
func (s *NativeTerminalService) allPanesLocked() []*nativeTerminalPane {
	result := make([]*nativeTerminalPane, 0, len(s.panes)+len(s.commands))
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
func (s *NativeTerminalService) settleWhenDrawn(pane *nativeTerminalPane) {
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
