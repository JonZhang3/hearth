// Command hearth-relay owns native host services and SSH stdio attachment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

var buildID = "development"

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func run() (err error) {
	if len(os.Args) == 3 && os.Args[1] == r.TerminalAgentMode {
		return r.RunTerminalAgent(os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == r.FileArchiveMode {
		return r.RunFileArchive(os.Args[2], os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == r.RemoteChannelsMode {
		return r.ServeRemoteChannels(r.StandardStreams{})
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root := flag.String("data-root", filepath.Join(home, ".hearth", "remote"), "private host state directory")
	attach := flag.Bool("attach", false, "attach stdin/stdout to the running host")
	forwardAgent := flag.Bool("forward-agent", false, "let the host use the SSH agent of this session while attached")
	flag.Parse()
	if !filepath.IsAbs(*root) {
		return errors.New("absolute remote data-root is required")
	}
	if *attach {
		agent := ""
		if *forwardAgent {
			agent = os.Getenv("SSH_AUTH_SOCK")
		}
		channel, err := r.AttachRemoteService(context.Background(), *root, agent)
		if err != nil {
			return err
		}
		defer func() { _ = channel.Close() }()
		go func() {
			_, _ = io.Copy(channel, os.Stdin)
			if writer, ok := channel.(interface{ CloseWrite() error }); ok {
				_ = writer.CloseWrite()
			} else {
				_ = channel.Close()
			}
		}()
		_, err = io.Copy(os.Stdout, channel)
		return err
	}
	starting, started := context.WithTimeout(context.Background(), 10*time.Second)
	unlock, err := r.LockRemoteService(starting, *root)
	started()
	if err != nil {
		return err
	}
	defer unlock()
	storage, err := r.OpenSQLiteStorage(filepath.Join(*root, "hearth.sqlite"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, storage.Close()) }()
	if err := storage.RemoveAgentLaunchFiles(); err != nil {
		log.Printf("Incomplete agent launch cleanup: %v", err)
	}
	if err := r.ResolveStartupPath(context.Background(), home); err != nil {
		log.Printf("Keeping the PATH of the SSH session: %v", err)
	}
	receipts, err := r.OpenRemoteOperationStore(filepath.Join(*root, "operations.sqlite"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, receipts.Close()) }()
	snapshots, err := r.NewOwnedChatViewStore(storage, func(err error) { log.Print(err) })
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, snapshots.Close()) }()
	projects := r.NewProjectAdder(storage, home, filepath.Join(*root, "worktrees"), nil)
	resources := r.NewWorktreeResources()
	scripts := r.NewScriptService(storage)
	webServers := r.NewWebServerMonitor(nil, storage, resources)
	archiveEvents, err := r.NewRuntimeEventBus(uuid.NewString())
	if err != nil {
		return err
	}
	defer archiveEvents.Close()
	var navigation *r.ChatNavigation
	environment := func() map[string]string {
		env := map[string]string{}
		for _, entry := range os.Environ() {
			if key, value, ok := strings.Cut(entry, "="); ok {
				env[key] = value
			}
		}
		return env
	}
	probeContext, stopProbes := context.WithCancel(context.Background())
	defer stopProbes()
	providers, err := r.OpenHostProviders(probeContext, storage, archiveEvents, home, environment)
	if err != nil {
		return err
	}
	// Chats adopted from the desktop run here, so they use this host's Providers.
	chats := r.NewChatService(storage, snapshots, archiveEvents, providers.Registry, resources)
	chats.EnableRemoteBrowserTools()
	chats.AttachSkills(r.NewSkillCatalog(storage, home, environment, nil, nil, func() {}))
	defer chats.Close()
	defer providers.Maintenance.Close()
	defer providers.Registry.StopBackground()
	queue := &r.KeyedOperationQueue{}
	terminals := r.NewTerminalService(storage, snapshots, &r.RetiredTerminalTabs{})
	terminals.AttachChats(chats)
	defer terminals.Close()
	terminals.AttachWorktreeResources(resources, queue)
	var usage *r.ProviderUsage
	accounts, err := r.NewProviderAccountRuntime(storage, filepath.Join(*root, "provider-accounts"), home, home, environment, r.ProviderAccountRuntimeEffects{
		Context: probeContext, Queue: queue, Remote: true, CloseTerminals: terminals.CloseAccountTerminals,
		DisposeAdapter: func(id, account string) error {
			if err := chats.CloseAccountExecutions(id, account); err != nil {
				return err
			}
			usage.RemoveAccount(id, account)
			return nil
		},
		RefreshProvider:      func(id string) error { _, err := providers.Registry.Refresh(probeContext, id); return err },
		RefreshAccountUsage:  func(id string, account *string) error { return usage.RefreshAccount(id, account) },
		RefreshInstanceUsage: func(id string) error { return usage.RefreshInstance(id) }, RefreshAllAccountUsage: func(id string) error { return usage.RefreshAllAccounts(id) },
		Warn: func(_ string, err error) { log.Print(err) },
		Changed: func(string) {
			if _, err := archiveEvents.Publish(c.RuntimeEvent{Type: "provider.accounts.changed"}); err != nil {
				log.Printf("Provider account change was not announced: %v", err)
			}
		},
	})
	if err != nil {
		return err
	}
	usage = r.NewProviderUsage(probeContext, storage, accounts, archiveEvents, r.NewProviderBackgroundPolicy(nil))
	defer usage.Close()
	accounts.ImportLegacyShadowHomes(storage.ProviderSettings())
	accounts.PrepareAccounts()
	providers.AttachAccounts(accounts.Executions())
	chats.AttachAccounts(accounts.Executions())
	chats.AttachAccountLimits(accounts.LimitReached)
	chats.AttachProviderUsage(usage)
	terminals.AttachAccounts(accounts.Executions())
	refresh := r.NewProviderRefreshService(r.ProviderRefreshRegistry{GetApplicationSettings: storage.GetProviderApplicationSettings, RefreshMaintenance: providers.Maintenance.Refresh, ListSettings: providers.Registry.ListNativeSettings, Refresh: func(id *string) ([]c.ProviderSnapshot, error) {
		instance := ""
		if id != nil {
			instance = *id
		}
		return providers.Registry.Refresh(probeContext, instance)
	}})
	configuration := r.ProviderConfiguration{Storage: storage, Registry: providers.Registry, Maintenance: providers.Maintenance, Factory: providers.NewProbe, Chats: chats, Terminals: terminals, Queue: queue, Accounts: accounts, Usage: usage}
	files := r.NewFileService(storage, resources)
	sourceControl := r.NewSourceControlService(files)
	defer files.Close()
	removal := r.NewProjectRemoval(storage, snapshots, resources, queue)
	platform := runtime.GOOS
	arch := runtime.GOARCH
	if platform == "windows" {
		platform = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	var server *r.RemoteRelayServer
	server, err = r.NewRemoteRelayServer(c.RemoteRelayHello{Kind: "relay.hello", ProtocolVersion: 1, BuildID: buildID, Incarnation: uuid.NewString(), Platform: platform, Arch: arch, HomePath: home, Capabilities: []string{"shell", "shell-reattach", "turn-diffs", "diff-patch-export", "diff-scopes", "providers", "script-discovery", "projects", "files", "source-control", "worktree-management", "chat-archive", "chat-history", "chat-navigation", r.RemoteChatExecutionCapability, r.RemoteChatRewindCapability, r.RemoteChatSuggestionCapability, r.RemoteChatComposerCapability, r.RemoteAgentTerminalCapability, r.RemoteTerminalLinkCapability, r.RemoteAttachmentFileCapability, r.RemoteBrowserCapability, r.RemoteScriptRunsCapability}}, receipts, func(ctx context.Context, request c.Request) (any, error) {
		if c.IsRemoteTerminalMethod(request.Method) {
			return terminals.HandleRelayShell(ctx, request)
		}
		if c.IsRemoteChatExecutionMethod(request.Method) {
			return chats.HandleHosted(ctx, request)
		}
		if c.IsRemoteScriptMethod(request.Method) {
			return scripts.HandleHosted(ctx, request)
		}
		switch request.Method {
		case "provider.list":
			if _, err := c.ParseProviderListRequest(request.Params); err != nil {
				return nil, err
			}
			return providers.ListOnDemand(ctx)
		case "provider.refresh":
			// A Provider installed since may have added its directory to PATH.
			if err := r.ResolveStartupPath(ctx, home); err != nil {
				log.Printf("Keeping the last known PATH: %v", err)
			}
			return refresh.Handle(ctx, request)
		case "provider.update":
			return configuration.Update(ctx, request)
		case "provider.accounts.list", "provider.accounts.add", "provider.accounts.reauthenticate", "provider.accounts.cancelAdd", "provider.accounts.loginProgress", "provider.accounts.loginInput", "provider.accounts.select", "provider.accounts.rename", "provider.accounts.arrange", "provider.accounts.remove":
			return accounts.Handle(request)
		case "chat.archived.list", "chat.archived.delete", "chat.manage", "chat.thread.get", "chat.attachments.readImageChunk":
			return chats.Handle(ctx, request)
		case "chatNavigation.getSnapshot":
			return navigation.Snapshot()
		case "chatNavigation.list":
			var input c.ChatListRead
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return navigation.History(ctx, input)
		}
		if c.IsSourceControlMethod(request.Method) {
			return sourceControl.Handle(ctx, request)
		}
		if c.IsFileRelayMethod(request.Method) {
			value, err := files.Handle(ctx, request)
			if err == nil && request.Method == "files.preview.read" {
				if bytes, ok := value.([]byte); ok {
					return r.RemoteBytes(bytes), nil
				}
			}
			return value, err
		}
		switch request.Method {
		case "project.list":
			return storage.ListProjects()
		case "project.directory.resolve", "project.directory.list":
			input, err := c.ParseProjectDirectoryInput(request.Params)
			if err != nil {
				return nil, err
			}
			if request.Method == "project.directory.list" {
				return projects.ListDirectories(ctx, input.Path)
			}
			return projects.ResolveDirectory(ctx, input.Path, input.Except)
		case "project.create", "project.add", "project.clone", "project.folder.clone", "project.folder.discard":
			return projects.HandleLocalProjectMutation(ctx, request, func(event c.RuntimeEvent) {
				if _, err := server.Events.Publish(event); err != nil {
					log.Printf("Project change was not announced: %v", err)
				}
			})
		case "script.discover":
			return scripts.Handle(ctx, request)
		case c.SSHHostPortsMethod:
			return webServers.HostPorts(ctx)
		case "project.sync":
			id, err := c.ParseProjectIdentityInput(request.Params)
			if err != nil {
				return nil, err
			}
			return queue.Run(id, func() (any, error) {
				return projects.RefreshLocal(ctx, id)
			})
		case "worktree.createOptions", "worktree.references.search", "worktree.create":
			return projects.HandleWorktreeCreation(ctx, request, queue)
		case "worktree.update":
			input, err := c.ParseWorktreeUpdateInput(request.Params)
			if err != nil {
				return nil, err
			}
			w, err := storage.GetWorktree(input.WorktreeID)
			if err != nil {
				return nil, err
			}
			if w == nil {
				return nil, &c.RuntimeError{Code: "WORKTREE_NOT_FOUND", Message: "The Worktree does not exist."}
			}
			return queue.Run(w.ProjectID, func() (any, error) {
				if err := r.AssertLocalWorktree(storage, input.WorktreeID); err != nil {
					return nil, err
				}
				return storage.UpdateWorktreeDisplayName(input.WorktreeID, input.DisplayName)
			})
		case "worktree.detach.inspect":
			var input c.WorktreeRemoveInput
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return projects.InspectWorktreeDetach(ctx, input.WorktreeID, snapshots, resources)
		case "worktree.remove.inspect":
			var input struct {
				WorktreeID string `json:"worktreeId"`
			}
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			return projects.InspectWorktreeRemoval(ctx, input.WorktreeID, snapshots, resources)
		case "project.remove.inspect":
			return removal.Handle(ctx, request)
		default:
			return nil, &c.RuntimeError{Code: "METHOD_NOT_FOUND", Message: fmt.Sprintf("Unsupported host method: %s", request.Method)}
		}
	})
	if err != nil {
		return err
	}
	server.EnableChatDeltas(chats.ReadChatSnapshotEvent)
	navigation, err = r.NewHostChatNavigation(chats, server.Events)
	if err != nil {
		return err
	}
	defer navigation.Close()
	files.AttachFileEvents(server.Events)
	scripts.AttachRuns(terminals, server.Events)
	scripts.AttachChats(chats)
	scripts.AttachPorts(webServers)
	// Chat updates reach the desktop on the Relay event stream so its
	// windows follow turns that run here.
	stopChatEvents := archiveEvents.On(func(envelope c.RuntimeEventEnvelope) {
		if envelope.Event.ChatUpdated != nil || envelope.Event.ChatAgentUpdated != nil {
			if _, err := server.Events.Publish(envelope.Event); err != nil {
				log.Print(err)
			}
		}
	})
	defer stopChatEvents()
	stopped := server.EnableLifecycle(func() ([]string, error) {
		projects, err := storage.ListProjects()
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, project := range projects {
			for _, worktree := range project.Worktrees {
				ids = append(ids, worktree.ID)
			}
		}
		blockers, err := resources.RelayUpgradeBlockers(context.Background(), ids)
		if err != nil {
			return nil, err
		}
		drafts, err := snapshots.ListDirtyDrafts()
		if err != nil {
			return nil, err
		}
		if len(drafts) > 0 {
			blockers = append(blockers, "dirty-draft")
		}
		if chats.ReceivingAttachments() {
			blockers = append(blockers, "attachment-upload")
		}
		return blockers, nil
	})
	r.SurviveSignals(os.Interrupt, syscall.SIGHUP)
	service, err := r.StartRemoteService(*root, server)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, service.Close()) }()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case <-stopped:
	}
	return nil
}
