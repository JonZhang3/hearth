package main

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/ownership"
	"github.com/JonZhang3/hearth/internal/plugins"
	"github.com/JonZhang3/hearth/internal/runtimesocket"
	"github.com/google/uuid"
)

// openingLimit is how long programs wait for the opening animation at most, in
// case the desktop never reports its end.
const openingLimit = 20 * time.Second

func runRuntime(ctx context.Context, options runtimeOptions) (err error) {
	r.ForgetInheritedChat()
	storage, closeStorage, err := openRuntimeStorage(options.root)
	if err != nil {
		if errors.Is(err, ownership.ErrInUse) {
			return err
		}
		return runtimeStorageFailure(err)
	}
	defer closeStorage()
	if err := storage.AdoptLegacyRelay(ctx); err != nil {
		if options.service == runtimesocket.ServiceSSH {
			return err // The other computer looks for the Projects that are missing.
		}
		log.Printf("The data of the earlier SSH service was not taken over yet: %v", err)
	}
	desktop := &r.DesktopProcess{}
	clients, err := newClients(options, desktop)
	if err != nil {
		return err
	}
	defer clients.close()
	go clients.accept(ctx)
	limitLog(ctx, options.root)
	if cleanupErr := storage.RecoverChatAttachments(); cleanupErr != nil {
		log.Printf("Incomplete Chat attachment cleanup: %v", cleanupErr)
	}
	if cleanupErr := storage.RemoveAgentLaunchFiles(); cleanupErr != nil {
		log.Printf("Incomplete agent launch cleanup: %v", cleanupErr)
	}
	snapshots, err := r.NewOwnedChatViewStore(storage, func(err error) { log.Print(err) })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, snapshots.Close()) }()
	retiredTerminals := &r.RetiredTerminalTabs{}
	sessions := r.NewSessionService(snapshots, retiredTerminals)
	terminals := r.NewTerminalService(storage, snapshots, retiredTerminals)
	defer terminals.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	pathContext, stopPath := context.WithCancel(ctx)
	path := newProgramPath(home, filepath.Join(options.root, "caches", "npm-folder"), storage.ListProviders)
	pathReady := make(chan struct{})
	providerPathReady := make(chan struct{}) // Only detecting Providers waits for npm.
	opening := make(chan struct{})
	endOpening := sync.OnceFunc(func() { close(opening) })
	if !options.awaitOpening {
		endOpening()
	}
	go func() {
		defer close(providerPathReady)
		// The login shell may make the system ask whether Hearth can read a
		// folder. That question must not cover the opening animation.
		select {
		case <-opening:
		case <-time.After(openingLimit):
		case <-pathContext.Done():
		}
		path.load(pathContext)
		close(pathReady)
		path.findNpm(pathContext)
	}()
	defer func() {
		stopPath()
		<-providerPathReady
	}()
	if err := storage.EnsureStandaloneChats(home); err != nil {
		return runtimeStorageFailure(err)
	}
	projects := r.NewProjectAdder(storage, home, options.workRoot, nil)
	projects.SetProjectIconRoot(filepath.Join(options.root, "project-icons"))
	events, err := r.NewRuntimeEventBus(uuid.NewString())
	if err != nil {
		return err
	}
	defer events.Close()
	targets := r.NewSSHTargetManager(storage)
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	helperName := "hearth-ssh-askpass"
	if goruntime.GOOS == "windows" {
		helperName += ".exe"
	}
	helper := filepath.Join(filepath.Dir(executable), helperName)
	knownHosts, err := prepareKnownHosts(options.root)
	if err != nil {
		return err
	}
	if options.relayAssets == "" {
		options.relayAssets = filepath.Join(filepath.Dir(executable), "relay")
		if goruntime.GOOS == "darwin" {
			options.relayAssets = filepath.Join(filepath.Dir(executable), "..", "Resources", "relay")
		}
	}
	relays := r.NewRelayInstaller(options.relayAssets)
	remoteControl := &remoteControl{targets: targets}
	connections := r.NewSSHConnectionManager(targets, events, knownHosts, r.ComputerConnector(remoteControl.dial, r.OpenSSHConnector(helper, relays)))
	connections.SetAttended(false)
	connections.RenewHostKeysWith(r.OpenSSHHostKeyRenewal(helper))
	defer connections.Close()
	keys := r.NewSSHPasswordless(filepath.Join(options.root, "ssh", "managed-keys"), helper, targets, connections)
	defer keys.Close()
	forwards := r.NewSSHForwards(connections, storage)
	defer forwards.Close()
	if err := forwards.Restore(); err != nil {
		log.Printf("Restore SSH port forwards: %v", err)
	}
	sidebar := r.NewSidebarService(storage, events)
	scripts := r.NewScriptService(storage)
	resources := r.NewWorktreeResources()
	// End Provider servers a previous Runtime kept and could not close.
	go r.ReapKeptServers()
	go r.RemoveStaleChatWriters()
	resourceMonitor := r.NewResourceMonitor(ctx, events.Watermark().RuntimeInstanceID, desktop, storage, resources)
	defer resourceMonitor.Close()
	webServers := r.NewWebServerMonitor(desktop, storage, resources)
	webServers.AttachViews(snapshots)
	resourceMonitor.AttachServices(webServers)
	probeContext, stopProbes := context.WithCancel(ctx)
	defer stopProbes()
	environment := func() map[string]string {
		env := map[string]string{}
		for _, entry := range os.Environ() {
			if key, value, ok := strings.Cut(entry, "="); ok {
				env[key] = value
			}
		}
		return env
	}
	vault := openVault(options.root, clients)
	r.SetProviderSecretVault(vault)
	hostProviders, err := r.OpenHostProviders(probeContext, storage, events, home, environment)
	if err != nil {
		return err
	}
	registry, maintenance := hostProviders.Registry, hostProviders.Maintenance
	maintenance.AttachPath(r.ProviderMaintenancePath{
		Latest:  func() string { return path.latest(pathContext) },
		Refresh: func() { path.refresh(pathContext) },
	})
	pluginCatalog, err := r.NewDefaultBundledPluginCatalog()
	if err != nil {
		return err
	}
	publishChange := func(kind string) { _, _ = events.Publish(c.RuntimeEvent{Type: kind}) }
	pluginPolicy := r.NewPluginPolicyState(pluginCatalog.PluginIDs(), func() []string {
		settings, err := storage.GetProviderApplicationSettings()
		if err != nil || settings.DisabledPluginIDs == nil {
			return nil
		}
		return *settings.DisabledPluginIDs
	}, false)
	skills := r.NewSkillCatalog(storage, home, environment, pluginCatalog, pluginPolicy, func() { publishChange("provider.skills.changed") })
	skills.TrackUsage(ctx, filepath.Join(options.root, "caches", "skill-usage.json"))
	mcp := r.NewMcpSettings(registry, storage, home, environment, func() { publishChange("provider.mcp.changed") })
	servicePlugins, err := r.NewServicePlugins(ctx, plugins.NewServer(options.development, options.appVersion, home), plugins.Builtin, storage, skills, mcp, filepath.Join(options.root, "plugins"), func() {
		publishChange("plugins.changed")
		publishChange("provider.skills.changed")
	}, func() { publishChange("plugins.approvals.changed") })
	if err != nil {
		log.Printf("Load plugins: %v", err) // Hearth works without them.
	}
	mcp.SetAuthChanged(func(state c.McpAuthorizationResult) {
		servicePlugins.AuthorizationChanged(state)
		_, _ = events.Publish(c.RuntimeEvent{Type: "provider.mcp.changed", McpChanged: &state})
	})
	mcp.SetVault(vault)
	defer mcp.Close()
	defer servicePlugins.Close()
	terminals.AttachMcpSettings(mcp)
	storage.ProviderSettings().SetHearthmatesChanged(func() {
		publishChange(c.HearthmatesChanged)
		go mcp.ForgetHearthmates(ctx)
	})
	go mcp.ForgetHearthmates(ctx)

	go func() {
		select {
		case <-providerPathReady: // Git is on the user's PATH.
			if settings, err := storage.GetProviderApplicationSettings(); err == nil && settings.CheckForUpdates {
				servicePlugins.CheckUpdates(probeContext)
			} else {
				servicePlugins.CheckAccounts(probeContext)
			}
		case <-probeContext.Done():
		}
	}()

	providerRefresh := r.NewProviderRefreshService(r.ProviderRefreshRegistry{
		Refresh: func(id *string) ([]c.ProviderSnapshot, error) {
			instance := ""
			if id != nil {
				instance = *id
			}
			return registry.Refresh(probeContext, instance)
		},
		GetApplicationSettings: storage.GetProviderApplicationSettings,
		RefreshMaintenance:     maintenance.Refresh,
		ListSettings:           registry.ListNativeSettings,
	})
	backgroundPolicy := r.NewProviderBackgroundPolicy(nil)
	backgroundScheduler := r.NewProviderBackgroundScheduler(r.ProviderBackgroundRegistry{
		ListAdapters: registry.BackgroundAdapters, IsAuthoritative: registry.OwnsAdapter,
		BeginProbe: registry.ProbeTasks().Begin,
		GetApplicationSettings: func() (*c.ProviderApplicationSettings, error) {
			// Each periodic pass also picks up edits made to config.toml elsewhere.
			_, _ = storage.ProviderSettings().Refresh()
			return storage.GetProviderApplicationSettings()
		},
		RefreshMaintenance: func() error { return maintenance.Refresh("", false) },
		StopBackground:     registry.StopBackground, BackgroundStopped: registry.BackgroundStopped,
	}, backgroundPolicy)
	startupProbes := make(chan struct{})
	accountsReady := make(chan struct{}) // Probes run as the default accounts.
	go func() {
		defer close(startupProbes)
		select {
		case <-providerPathReady:
			select {
			case <-accountsReady:
				<-backgroundScheduler.Start(probeContext)
			case <-probeContext.Done():
			}
		case <-probeContext.Done():
		}
	}()
	// Both normal shutdown and partial startup unwind stop Provider work
	// before its storage closes.
	stopBackground := sync.OnceFunc(func() {
		backgroundScheduler.Stop()
		maintenance.Close()
		stopProbes()
	})
	defer func() {
		stopBackground()
		<-startupProbes
	}()
	chats := r.NewChatService(storage, snapshots, events, registry, resources)
	// The Desktop this Runtime serves reads omitted tool outputs back.
	chats.OmitToolOutput()
	chats.AttachChatFolders(filepath.Join(home, "Documents", "Hearth"))
	terminals.AttachChats(chats)
	chats.AttachMcpSettings(mcp)
	chats.AttachBrowserHost(clients.callBrowser)
	defer chats.Close()
	chats.AttachSkills(skills)
	queue := &r.KeyedOperationQueue{}
	terminals.AttachWorktreeResources(resources, queue)
	var usage *r.ProviderUsage
	accounts, err := r.NewProviderAccountRuntime(storage, filepath.Join(options.root, "provider-accounts"), home, home, environment, r.ProviderAccountRuntimeEffects{
		Context: ctx, Queue: queue, CloseTerminals: terminals.CloseAccountTerminals,
		DisposeAdapter: func(instance, account string) error {
			if err := chats.CloseAccountExecutions(instance, account); err != nil {
				return err
			}
			usage.RemoveAccount(instance, account)
			return nil
		},
		RefreshProvider: func(instance string) error {
			_, err := registry.Refresh(probeContext, instance)
			return err
		},
		RefreshAccountUsage:    func(instance string, account *string) error { return usage.RefreshAccount(instance, account) },
		RefreshInstanceUsage:   func(instance string) error { return usage.RefreshInstance(instance) },
		RefreshAllAccountUsage: func(instance string) error { return usage.RefreshAllAccounts(instance) },
		Warn:                   func(_ string, err error) { log.Print(err) },
		Changed: func(string) {
			if _, err := events.Publish(c.RuntimeEvent{Type: "provider.accounts.changed"}); err != nil {
				log.Printf("Provider account change was not announced: %v", err)
			}
		},
	})
	if err != nil {
		return err
	}
	usage = r.NewProviderUsage(probeContext, storage, accounts, events, backgroundPolicy)
	defer usage.Close()
	background := r.NewProviderBackgroundService(backgroundPolicy, usage.Started, usage.ReportActivity)
	go func() {
		select {
		case <-providerPathReady:
			usage.Start()
		case <-probeContext.Done():
		}
	}()
	// A Codex shadow home earlier releases signed in from becomes an account.
	accounts.ImportLegacyShadowHomes(storage.ProviderSettings())
	accounts.PrepareAccounts()
	hostProviders.AttachAccounts(accounts.Executions())
	close(accountsReady)
	chats.AttachAccounts(accounts.Executions())
	chats.AttachAccountLimits(accounts.LimitReached)
	mcp.AttachAccounts(accounts.Executions())
	chats.AttachProviderUsage(usage)
	terminals.AttachAccounts(accounts.Executions())
	if err = chats.RecoverStartup(); err != nil {
		return runtimeStorageFailure(err)
	}
	navigation, err := r.NewChatNavigation(chats)
	if err != nil {
		return err
	}
	defer navigation.Close()
	chats.AttachAgentWorktrees(projects, queue, navigation.ForgetWorktree)
	providerConfiguration := r.ProviderConfiguration{Storage: storage, Registry: registry, Maintenance: maintenance, Factory: hostProviders.NewProbe, FindProgram: path.find, Chats: chats, Terminals: terminals, MCP: mcp, Queue: queue, Accounts: accounts, Usage: usage}
	agentHooks, err := r.NewAgentHooks(filepath.Join(options.root, "agent-hooks"))
	if err != nil {
		return err
	}
	defer agentHooks.Close()
	agentHooks.OnTerminalChatEvent(func(tab string, event r.TerminalChatEvent, at time.Time) {
		if err := navigation.RecordTerminalChatEvent(tab, event, at); err != nil {
			log.Printf("Terminal Chat order: %v", err)
		}
	})
	agentHooks.OnTerminalAgentStatus(func(status r.TerminalAgentStatus) {
		if err := navigation.SetTerminalAgentStatus(status); err != nil {
			log.Printf("Terminal Chat status: %v", err)
		}
	})
	terminals.AttachAgentHooks(agentHooks)
	chats.AttachAgentHooks(agentHooks)
	// Before any Terminal can start, so no launch reports every event twice.
	agentHooks.RemoveInstalled(probeContext)
	providerConfiguration.WatchSettingsFile(func(previous, next c.ProviderApplicationSettings) {
		if !previous.CheckForUpdates && next.CheckForUpdates {
			_ = maintenance.Refresh("", true)
		}
		if !previous.AutoRefreshUsage && next.AutoRefreshUsage {
			usage.RefreshActive()
		}
	})
	providerSettings := r.NewProviderSettingsService(storage, r.ProviderSettingsEffects{
		KnownSelection: func(selection c.ModelSelection, validateEffort bool) bool {
			view, err := registry.Capture()
			return err == nil && view.KnownSelection(selection, validateEffort)
		},
		KnownCommitSelection: func(selection c.ModelSelection, validateEffort bool) bool {
			view, err := registry.Capture()
			return err == nil && view.KnownSelection(selection, validateEffort)
		},
		RefreshMaintenance: func() error { return maintenance.Refresh("", true) },
		RefreshUsage:       usage.RefreshActive,
		EnsureAgentBridge:  func(ctx context.Context) error { return ctx.Err() },
	}, queue)
	remoteHosts := r.NewRemoteHosts(connections, relays, storage, events)
	remoteProviders := r.NewRemoteProviderRouter(remoteHosts.Relay)
	chats.AttachRemoteProviders(remoteProviders)
	archives := r.NewRemoteChatArchive(chats, remoteHosts.Relay, remoteHosts.ConnectedRelay)
	remoteChats := r.NewRemoteChatExecution(chats, archives, remoteHosts.Relay)
	remoteChats.AttachTransport(connections.RequireTransport)
	remoteHosts.AttachChatExecution(remoteChats)
	defer remoteHosts.Close()
	bindings := r.NewRemoteProjectBindings(storage, remoteHosts, queue, snapshots, resources)
	remoteHosts.AttachBindings(bindings)
	connections.OnRestored(remoteHosts.RestoreHost)
	remoteHosts.AttachChatNavigation(navigation)
	scripts.AttachRelay(remoteHosts.Relay)
	scripts.AttachConnected(remoteHosts.Connected)
	scripts.AttachRuns(terminals, events)
	scripts.AttachChats(chats)
	scripts.AttachPorts(webServers)
	defer scripts.ReleaseUnwatchedOutput(events, snapshots)()
	worktreeUpdates := r.NewWorktreeUpdateService(storage, r.NewRemoteWorktreeUpdateRouter(storage, remoteHosts.Relay, r.NewRemoteWorktreeStatus(events)), queue)
	resources.AttachRemote(bindings)
	removal := r.NewProjectRemoval(storage, snapshots, resources, queue)
	chatResources := r.NewChatResources(storage, snapshots, terminals, scripts, webServers, remoteHosts.Relay)
	chatResources.AttachChats(chats)
	removal.AttachResources(chatResources)
	connectionService := r.NewSSHConnectionService(connections, remoteHosts)
	files := r.NewFileService(storage, resources)
	defer files.Close()
	files.AttachFileEvents(events)
	websiteMetadata := r.NewWebsiteMetadata()
	sourceControl := r.NewSourceControlService(files)
	commitGeneration := &r.SourceCommitGeneration{Git: sourceControl, Registry: registry, Accounts: accounts.Executions(), Relay: remoteHosts.Relay}
	fileHosts := r.NewFileHostRouter(storage, files, remoteHosts.Relay)
	remoteHosts.AttachFiles(fileHosts)
	chats.AttachPathSearch(fileHosts)
	defer fileHosts.Close()

	simulator := &r.SimulatorService{}
	defer simulator.Close()
	requests := runtimeRequests{
		avatars:               r.NewAgentAvatars(options.root),
		fileTransfers:         r.NewFileTransfers(storage, remoteHosts.Relay, connections.RequireTransport),
		simulator:             simulator,
		path:                  path,
		pathReady:             pathReady,
		endOpening:            endOpening,
		probeContext:          probeContext,
		commitGeneration:      commitGeneration,
		sourceControl:         sourceControl,
		remoteHosts:           remoteHosts,
		remoteProviders:       remoteProviders,
		fileHosts:             fileHosts,
		terminals:             terminals,
		archives:              archives,
		remoteChats:           remoteChats,
		chats:                 chats,
		mcp:                   mcp,
		skills:                skills,
		plugins:               servicePlugins,
		websiteMetadata:       websiteMetadata,
		registry:              registry,
		accounts:              accounts,
		usage:                 usage,
		providerConfiguration: providerConfiguration,
		piModels:              r.PiModelsFile{Registry: registry, Queue: queue, Home: home, Environment: environment},
		openCodeProviders:     r.OpenCodeProvidersFile{Registry: registry, Queue: queue, Home: home, Environment: environment},
		providerRefresh:       providerRefresh,
		maintenance:           maintenance,
		providerSettings:      providerSettings,
		background:            background,
		navigation:            navigation,
		bindings:              bindings,
		projects:              projects,
		snapshots:             snapshots,
		resources:             resources,
		resourceMonitor:       resourceMonitor,
		webServers:            webServers,
		chatResources:         chatResources,
		storage:               storage,
		queue:                 queue,
		worktreeUpdates:       worktreeUpdates,
		connectionService:     connectionService, keys: keys,
		targets:     targets,
		forwards:    forwards,
		connections: connections,
		sidebar:     sidebar,
		scripts:     scripts,
		removal:     removal,
		relink:      r.NewProjectRelink(projects, removal),
		folders:     r.NewProjectFolders(projects, removal),
		events:      events,
		sessions:    sessions,
	}
	requests.clients = clients
	requests.remoteControl = remoteControl
	requests.providers = hostProviders
	remote, closeRemote, err := openRemoteAccess(options.root, home, options.service, &requests, files)
	if err != nil {
		return runtimeStorageFailure(err)
	}
	defer func() { err = errors.Join(err, closeRemote()) }()
	// It lets nobody in before everything that a device may ask for is there.
	if err := remoteControl.open(options.root, storage, remote, terminals, events); err != nil {
		log.Printf("Remote control is not available: %v", err) // Hearth works without it.
	}
	defer remoteControl.close()
	clients.remote, clients.controlled = remote, remoteControl.enabled
	clients.live = navigation.LiveChats
	clients.attached = func(environment map[string]string) {
		runtimesocket.ApplyEnvironment(environment)
		// Programs installed since the last desktop closed are found again.
		go path.refresh(probeContext)
	}
	clients.serve = func(ctx context.Context, connection io.ReadWriteCloser, desktop bool) error {
		var input io.ReadCloser = connection
		if desktop {
			input = connections.AskWhile(connection)
		}
		return r.ServeContextWithEvents(ctx, input, connection, events, requests.handle)
	}
	close(clients.started)
	clients.wait(ctx)
	stopBackground()
	return nil
}
