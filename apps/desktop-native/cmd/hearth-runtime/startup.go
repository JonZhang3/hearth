package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	r "github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime"
	"github.com/JonZhang3/hearth/apps/desktop-native/internal/runtime/ownership"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/mcphost"
	"github.com/google/uuid"
)

func runRuntime(ctx context.Context, options runtimeOptions) (err error) {
	storage, closeStorage, err := openRuntimeStorage(options.root)
	if err != nil {
		if errors.Is(err, ownership.ErrInUse) {
			return err
		}
		return runtimeStorageFailure(err)
	}
	defer closeStorage()
	if cleanupErr := storage.RecoverChatAttachments(); cleanupErr != nil {
		log.Printf("Incomplete Chat attachment cleanup: %v", cleanupErr)
	}
	snapshots, err := r.NewOwnedSessionSnapshotStore(storage, func(err error) { log.Print(err) })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, snapshots.Close()) }()
	retiredTerminals := &r.RetiredTerminalTabs{}
	sessions := r.NewSessionService(snapshots, retiredTerminals)
	terminals := r.NewNativeTerminalService(storage, snapshots, retiredTerminals)
	defer terminals.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	pathContext, stopPath := context.WithCancel(ctx)
	pathReady := make(chan struct{})
	go func() {
		defer close(pathReady)
		resolveStartupPath(pathContext, home)
	}()
	defer func() {
		stopPath()
		<-pathReady
	}()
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
	connections := r.NewSSHConnectionManager(targets, events, knownHosts, r.OpenSSHConnector(helper))
	defer connections.Close()
	sidebar := r.NewSidebarService(storage, events)
	scripts := r.NewScriptService(storage)
	resources := r.NewWorkspaceResources()
	resourceMonitor := r.NewResourceMonitor(ctx, events.Watermark().RuntimeInstanceID, options.desktopPID, storage, resources)
	defer resourceMonitor.Close()
	// Seed the same default identities without overwriting saved configuration.
	for _, provider := range []struct{ ID, Name string }{{"codex", "Codex"}, {"claude", "Claude Code"}, {"opencode", "OpenCode"}, {"pi", "Pi"}} {
		if err = storage.InsertProviderIfMissing(c.ProviderInstanceConfig{InstanceID: provider.ID, Kind: provider.ID, DisplayName: provider.Name, Enabled: true, BinaryPath: provider.ID, LaunchArgs: []string{}, EnvironmentVariables: json.RawMessage(`{}`)}); err != nil {
			return err
		}
	}
	configs, err := storage.ListProviders()
	if err != nil {
		return err
	}
	var maintenance *r.NativeProviderMaintenance
	registry, err := r.NewPublishingProviderRegistryState(storage, configs, "zh-CN", events, func(config c.ProviderInstanceConfig, version *string) (*c.ProviderMaintenanceInfo, error) {
		return maintenance.Info(config, version)
	})
	if err != nil {
		return err
	}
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
	pluginCatalog, err := r.NewDefaultBundledPluginCatalog()
	if err != nil {
		return err
	}
	publishChange := func(kind string) { _, _ = events.Publish(c.RuntimeEvent{Type: kind}) }
	pluginSettings := r.NewPluginSettings(pluginCatalog, func() []string {
		settings, err := storage.GetProviderApplicationSettings()
		if err != nil || settings.DisabledPluginIDs == nil {
			return nil
		}
		return *settings.DisabledPluginIDs
	}, storage.SaveDisabledPlugins, func() { publishChange("plugins.changed"); publishChange("provider.skills.changed") }, false)
	skills := r.NewSkillCatalog(storage, home, environment, pluginCatalog, pluginSettings.Policy(), func() { publishChange("provider.skills.changed") })
	mcp := r.NewMcpSettings(registry, storage, home, environment, func() { publishChange("provider.mcp.changed") })
	mcp.SetAuthChanged(func(state c.McpAuthorizationResult) {
		_, _ = events.Publish(c.RuntimeEvent{Type: "provider.mcp.changed", McpChanged: &state})
	})
	if options.mcpHostPipe != "" {
		bridge := mcphost.FromInheritedFiles(options.mcpHostPipe)
		defer bridge.Close()
		mcp.SetVault(bridge.Call)
	}
	defer mcp.Close()
	terminals.AttachMcpSettings(mcp)

	probeFactory := func(config c.ProviderInstanceConfig) (*r.ProviderProbeAdapter, error) {
		if config.Kind == "codex" {
			return r.NewNativeCodexProbe(config, home, home, environment, nil)
		}
		return r.NewNativeCatalogProbe(config, home, home, environment)
	}
	for _, config := range configs {
		if !config.Enabled {
			continue
		}
		adapter, err := probeFactory(config)
		if err != nil {
			return err
		}
		if err = registry.ReplaceAdapter(config, adapter, nil); err != nil {
			return err
		}
	}
	maintenance = r.NewNativeProviderMaintenance(r.ProviderMaintenanceRegistry{
		GetConfig: registry.Config, ListConfigs: storage.ListProviders, Snapshot: registry.Snapshot,
		BackgroundStopped: registry.BackgroundStopped, PublishSnapshot: registry.PublishMaintenance,
		Refresh:                func(id string) ([]c.ProviderSnapshot, error) { return registry.Refresh(probeContext, id) },
		GetApplicationSettings: storage.GetProviderApplicationSettings,
	}, registry.ProbeTasks(), nil)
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
		BeginProbe: registry.ProbeTasks().Begin, GetApplicationSettings: storage.GetProviderApplicationSettings,
		RefreshMaintenance: func() error { return maintenance.Refresh("", false) },
		StopBackground:     registry.StopBackground, BackgroundStopped: registry.BackgroundStopped,
	}, backgroundPolicy)
	startupProbes := make(chan struct{})
	go func() {
		defer close(startupProbes)
		select {
		case <-pathReady:
			<-backgroundScheduler.Start(probeContext)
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
	chats.AttachMcpSettings(mcp)
	defer chats.Close()
	chats.AttachSkills(skills)
	queue := &r.KeyedOperationQueue{}
	terminals.AttachWorkspaceResources(resources, queue)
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
	})
	if err != nil {
		return err
	}
	usage = r.NewProviderUsage(probeContext, storage, accounts, events, backgroundPolicy)
	defer usage.Close()
	background := r.NewProviderBackgroundService(backgroundPolicy, usage.Started, usage.ReportActivity)
	go func() {
		select {
		case <-pathReady:
			usage.Start()
		case <-probeContext.Done():
		}
	}()
	chats.AttachAccounts(accounts.Executions())
	chats.AttachProviderUsage(usage)
	terminals.AttachAccounts(accounts.Executions())
	if err = chats.RecoverStartup(); err != nil {
		return runtimeStorageFailure(err)
	}
	navigation, err := r.NewAgentNavigation(chats)
	if err != nil {
		return err
	}
	defer navigation.Close()
	providerConfiguration := r.NativeProviderConfiguration{Storage: storage, Registry: registry, Maintenance: maintenance, Factory: probeFactory, Chats: chats, Terminals: terminals, MCP: mcp, Queue: queue, Accounts: accounts, Usage: usage}
	agentHooks, err := r.NewNativeAgentHooks(filepath.Join(options.root, "agent-hooks"))
	if err != nil {
		return err
	}
	defer agentHooks.Close()
	agentHooks.Discover(storage, home)
	terminals.AttachAgentHooks(agentHooks)
	hooksReady := make(chan struct{})
	go func() {
		defer close(hooksReady)
		select {
		case <-pathReady:
		case <-probeContext.Done():
			return
		}
		if settings, settingsErr := storage.GetProviderApplicationSettings(); settingsErr == nil {
			if hooksErr := agentHooks.SetEnabled(probeContext, settings.AgentStatusHooksEnabled); hooksErr != nil {
				log.Printf("Agent hook reconciliation: %v", hooksErr)
			}
		}
	}()
	defer func() {
		stopBackground()
		<-hooksReady
	}()
	providerSettings := r.NewProviderSettingsService(storage, r.ProviderSettingsEffects{
		KnownSelection: func(selection c.ModelSelection, validateEffort bool) bool {
			view, err := registry.Capture()
			return err == nil && view.KnownSelection(selection, validateEffort)
		},
		KnownCommitSelection: func(selection c.ModelSelection, validateEffort bool) bool {
			view, err := registry.Capture()
			return err == nil && view.KnownSelection(selection, validateEffort)
		},
		RefreshMaintenance:        func() error { return maintenance.Refresh("", true) },
		EnsureAgentBridge:         func(ctx context.Context) error { return ctx.Err() },
		SetManagedHooksEnabled:    func(_ context.Context, enabled bool) error { return agentHooks.SetEnabled(probeContext, enabled) },
		SuspendAgentStatusUpdates: agentHooks.Suspend,
	}, queue)
	if options.relayAssets == "" {
		options.relayAssets = filepath.Join(filepath.Dir(executable), "native-relay")
		if goruntime.GOOS == "darwin" {
			options.relayAssets = filepath.Join(filepath.Dir(executable), "..", "Resources", "native-relay")
		}
	}
	remoteHosts := r.NewNativeRemoteHosts(connections, r.NewNativeRelayInstaller(options.relayAssets), storage, events)
	archives := r.NewRemoteChatArchive(chats, remoteHosts.Relay)
	defer remoteHosts.Close()
	bindings := r.NewRemoteProjectBindings(storage, remoteHosts, queue, snapshots, resources)
	remoteHosts.AttachBindings(bindings)
	remoteHosts.AttachAgentNavigation(navigation)
	scripts.AttachRelay(remoteHosts.Relay)
	workspaceUpdates := r.NewWorkspaceUpdateService(storage, r.NewRemoteWorkspaceUpdateRouter(storage, remoteHosts.Relay, r.NewRemoteWorkspaceStatus(events)), queue)
	resources.AttachRemote(bindings)
	removal := r.NewProjectRemoval(storage, snapshots, resources, queue)
	connectionService := r.NewSSHConnectionService(connections, remoteHosts)
	files := r.NewFileService(storage, resources)
	defer files.Close()
	files.AttachFileEvents(events)
	websiteMetadata := r.NewWebsiteMetadata()
	sourceControl := r.NewSourceControlService(files)
	commitGeneration := &r.SourceCommitGeneration{Git: sourceControl, Registry: registry, Relay: remoteHosts.Relay}
	fileHosts := r.NewFileHostRouter(storage, files, remoteHosts.Relay)
	chats.AttachPathSearch(fileHosts)
	defer fileHosts.Close()

	requests := runtimeRequests{
		pathReady:             pathReady,
		hooksReady:            hooksReady,
		probeContext:          probeContext,
		commitGeneration:      commitGeneration,
		sourceControl:         sourceControl,
		remoteHosts:           remoteHosts,
		fileHosts:             fileHosts,
		terminals:             terminals,
		archives:              archives,
		chats:                 chats,
		mcp:                   mcp,
		skills:                skills,
		pluginCatalog:         pluginCatalog,
		pluginSettings:        pluginSettings,
		websiteMetadata:       websiteMetadata,
		registry:              registry,
		accounts:              accounts,
		usage:                 usage,
		providerConfiguration: providerConfiguration,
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
		storage:               storage,
		queue:                 queue,
		workspaceUpdates:      workspaceUpdates,
		connectionService:     connectionService,
		targets:               targets,
		connections:           connections,
		sidebar:               sidebar,
		scripts:               scripts,
		removal:               removal,
		home:                  home,
		events:                events,
		sessions:              sessions,
	}
	err = r.ServeContextWithEvents(ctx, os.Stdin, os.Stdout, events, requests.handle)
	stopBackground()
	if err != nil && ctx.Err() == nil {
		log.Print(err)
	}
	return nil
}
