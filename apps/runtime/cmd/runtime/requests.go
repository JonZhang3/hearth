package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	r "github.com/JonZhang3/hearth/apps/runtime/internal/runtime"
	c "github.com/JonZhang3/hearth/internal/contracts"
)

type runtimeRequests struct {
	clients               *clients
	providers             *r.HostProviders
	simulator             *r.SimulatorService
	path                  *programPath
	pathReady             <-chan struct{}
	endOpening            func()
	probeContext          context.Context
	commitGeneration      *r.SourceCommitGeneration
	sourceControl         *r.SourceControlService
	remoteHosts           *r.RemoteHosts
	remoteProviders       *r.RemoteProviderRouter
	fileHosts             *r.FileHostRouter
	fileTransfers         *r.FileTransfers
	terminals             *r.TerminalService
	archives              *r.RemoteChatArchive
	remoteChats           *r.RemoteChatExecution
	chats                 *r.ChatService
	mcp                   *r.McpSettings
	skills                *r.SkillCatalog
	plugins               *r.ServicePlugins
	websiteMetadata       *r.WebsiteMetadata
	registry              *r.ProviderRegistryState
	accounts              *r.ProviderAccountRuntime
	usage                 *r.ProviderUsage
	providerConfiguration r.ProviderConfiguration
	piModels              r.PiModelsFile
	openCodeProviders     r.OpenCodeProvidersFile
	providerRefresh       *r.ProviderRefreshService
	maintenance           *r.ProviderMaintenance
	providerSettings      *r.ProviderSettingsService
	background            *r.ProviderBackgroundService
	navigation            *r.ChatNavigation
	bindings              *r.RemoteProjectBindings
	projects              *r.ProjectAdder
	avatars               r.AgentAvatars
	snapshots             *r.ChatViewStore
	resources             *r.WorktreeResources
	resourceMonitor       *r.ResourceMonitor
	webServers            *r.WebServerMonitor
	chatResources         *r.ChatResources
	storage               *r.SQLiteStorage
	queue                 *r.KeyedOperationQueue
	worktreeUpdates       *r.WorktreeUpdateService
	keys                  *r.SSHPasswordless
	forwards              *r.SSHForwards
	connectionService     *r.SSHConnectionService
	targets               *r.SSHTargetManager
	connections           *r.SSHConnectionManager
	sidebar               *r.SidebarService
	scripts               *r.ScriptService
	removal               *r.ProjectRemoval
	relink                *r.ProjectRelink
	folders               *r.ProjectFolders
	events                *r.RuntimeEventBus
	sessions              *r.SessionService
	remoteControl         *remoteControl
}

func (rpc *runtimeRequests) handle(ctx context.Context, request c.Request) (any, error) {
	if strings.HasPrefix(request.Method, "simulator.") {
		return rpc.simulator.Handle(ctx, request)
	}
	if err := rpc.waitUntilReady(ctx, request.Method); err != nil {
		return nil, err
	}
	if strings.HasPrefix(request.Method, "provider.") && len(request.Host) > 0 {
		host, err := c.ParseExecutionHost(request.Host)
		if err != nil {
			return nil, err
		}
		if host.Kind == "ssh" {
			value, _, err := rpc.remoteProviders.Route(ctx, request)
			return value, err
		}
	}
	if request.Method == "provider.generateCommitMessage" || request.Method == "provider.cancelCommitMessageGeneration" {
		return rpc.commitGeneration.Handle(ctx, request)
	}
	if c.IsSourceControlMethod(request.Method) {
		return rpc.sourceControl.HandleHost(ctx, request, rpc.remoteHosts.Relay)
	}
	if strings.HasPrefix(request.Method, "files.external.") {
		return rpc.terminals.HandleExternalChatFile(request)
	}
	if strings.HasPrefix(request.Method, "fileTransfer.") {
		return rpc.fileTransfers.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "files.") || (request.Method == "git.decorations" || request.Method == "git.watch" || request.Method == "git.unwatch") {
		return rpc.fileHosts.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "terminal.") {
		return rpc.terminals.HandleHost(ctx, request, rpc.remoteHosts.Relay)
	}
	if request.Method == c.ChatCheckoutPrepareMethod {
		return rpc.bindings.PrepareChatCheckout(ctx, request, rpc.projects, rpc.chats, func(ctx context.Context, request c.Request) (any, error) {
			return rpc.sourceControl.HandleHost(ctx, request, rpc.remoteHosts.Relay)
		})
	}
	if strings.HasPrefix(request.Method, "chat.") {
		if result, handled, err := rpc.remoteChats.Handle(ctx, request); handled || err != nil {
			return result, err
		}
		if result, handled, err := rpc.archives.Handle(ctx, request); handled || err != nil {
			return result, err
		}
		return rpc.chats.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "provider.mcp.") {
		return rpc.mcp.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "provider.accounts.usage.") {
		return rpc.usage.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "provider.accounts.") {
		return rpc.accounts.Handle(request, false)
	}
	if strings.HasPrefix(request.Method, "plugins.") {
		return rpc.plugins.Handle(ctx, request)
	}
	if strings.HasPrefix(request.Method, "remoteControl.") {
		return rpc.remoteControl.handle(ctx, request)
	}
	switch request.Method {
	case "runtime.flush", "runtime.ready", "runtime.restartCheck", "runtime.openingEnded", "runtime.stop", "runtime.activity", "runtime.background", "runtime.presented":
		if len(request.Host) != 0 {
			return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Runtime lifecycle belongs to the local host."}
		}
		switch request.Method {
		case "runtime.flush":
			return nil, rpc.snapshots.Flush()
		case "runtime.stop":
			rpc.clients.stop()
			return nil, nil
		case "runtime.activity":
			return c.RuntimeActivity{Chats: rpc.navigation.LiveChats(), Computers: rpc.clients.remote.Connected(), Desktop: rpc.clients.desktopConnected()}, nil
		case "runtime.background":
			var input c.RuntimeBackground
			if err := json.Unmarshal(request.Params, &input); err != nil {
				return nil, err
			}
			rpc.clients.keepRunning.Store(input.KeepRunning)
			return nil, nil
		case "runtime.presented":
			rpc.clients.endStatus()
			return nil, nil
		}
		if request.Method == "runtime.openingEnded" {
			rpc.endOpening()
			return nil, nil
		}
		if request.Method == "runtime.restartCheck" {
			return nil, rpc.terminals.CheckRestart()
		}
		return rpc.events.Watermark(), nil
	case "resources.getSnapshot":
		if len(request.Host) != 0 {
			return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Resource usage is sampled on the local host."}
		}
		var input c.ResourceUsageRequest
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Invalid resource usage request."}
		}
		return rpc.resourceMonitor.Snapshot(ctx, input)
	case "resources.ports":
		if len(request.Host) != 0 {
			return nil, &c.RuntimeError{Code: "INVALID_REQUEST", Message: "Ports are read on the local host."}
		}
		return rpc.webServers.SourcePorts(ctx)
	case "worktree.webServers":
		return rpc.scripts.WebServers(ctx, request)
	case "provider.skills.list", "provider.skills.read", "provider.skills.resolveNativeTarget", "provider.skills.setEnabled", "provider.skills.prepareRemoval", "provider.skills.finishRemoval", "provider.skills.checkUpdates", "provider.skills.update":
		return rpc.skills.Handle(ctx, request)
	case c.HearthmateSkillsListMethod, c.HearthmateSkillsFindMethod, c.HearthmateSkillsAddMethod, c.HearthmateSkillsReadMethod,
		c.HearthmateSkillsWriteMethod, c.HearthmateSkillsForgetMethod, c.HearthmateSkillsCheckMethod, c.HearthmateSkillsUpdateMethod:
		return rpc.skills.HandleHearthmate(ctx, request)
	case c.HearthmateMcpListMethod, c.HearthmateMcpSaveMethod, c.HearthmateMcpRemoveMethod, c.HearthmateMcpAllowMethod:
		return rpc.mcp.HandleHearthmate(ctx, request)
	case "website.title", "website.favicon":
		return rpc.websiteMetadata.Handle(ctx, request)
	case c.MarkdownImageOpenMethod, c.MarkdownImageReadMethod, c.MarkdownImageCloseMethod:
		return rpc.websiteMetadata.HandleMarkdownImage(ctx, request)
	case "provider.list":
		if _, err := c.ParseProviderListRequest(request.Params); err != nil {
			return nil, err
		}
		return rpc.registry.ListNativeSettings()
	case "provider.delete":
		return rpc.providerConfiguration.Delete(request)
	case "provider.update":
		return rpc.providerConfiguration.Update(rpc.probeContext, request)
	case "provider.refresh":
		rpc.path.refresh(ctx)
		return rpc.providerRefresh.Handle(ctx, request)
	case c.PiModelsGetMethod, c.PiModelsSaveMethod, c.PiModelsTestMethod, c.PiModelsCatalogMethod:
		return rpc.piModels.Handle(ctx, request)
	case c.OpenCodeProvidersGetMethod, c.OpenCodeProvidersSaveMethod, c.OpenCodeProvidersTestMethod, c.OpenCodeProvidersCatalogMethod:
		return rpc.openCodeProviders.Handle(ctx, request)
	case "provider.maintenance.prepare", "provider.maintenance.execute", c.ProviderMaintenanceExecuteBatchMethod:
		return rpc.maintenance.Handle(ctx, request)
	case "provider.applicationSettings.get", "provider.applicationSettings.update":
		if request.Method == "provider.applicationSettings.get" {
			// Opening Settings picks up edits made to config.toml elsewhere.
			_, _ = rpc.storage.ProviderSettings().Refresh()
		}
		return rpc.providerSettings.Handle(ctx, request)
	case "provider.backgroundActivity.report", "provider.hostPower.update":
		return rpc.background.Handle(ctx, request)
	case "chatNavigation.list":
		var input c.ChatListRead
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return rpc.archives.ReadHistory(ctx, rpc.navigation, input)
	case "chatNavigation.getSnapshot":
		return rpc.navigation.Snapshot()
	case "worktree.createOptions", "worktree.references.search", "worktree.create":
		return rpc.bindings.HandleWorktreeCreation(ctx, request, rpc.projects)
	case "worktree.repository.add":
		var input c.WorktreeRepositoryInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return rpc.chats.AddRepository(ctx, input)
	case "worktree.detach.inspect", "worktree.detach":
		var input c.WorktreeRemoveInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		commit := request.Method == "worktree.detach"
		return rpc.bindings.HandleWorktreeDetach(ctx, input.WorktreeID, commit)
	case "worktree.remove.inspect", "worktree.remove":
		var input c.WorktreeRemoveInput
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		if request.Method == "worktree.remove.inspect" {
			return rpc.projects.InspectWorktreeRemoval(ctx, input.WorktreeID, rpc.snapshots, rpc.resources)
		}
		w, err := rpc.storage.GetWorktree(input.WorktreeID)
		if err != nil {
			return nil, err
		}
		if w == nil {
			return nil, &c.RuntimeError{Code: "WORKTREE_NOT_FOUND", Message: "The Worktree does not exist."}
		}
		return rpc.queue.Run(w.ProjectID, func() (any, error) {
			checkouts, err := rpc.storage.WorktreeCheckouts(w.ID)
			if err != nil {
				return nil, err
			}
			result, err := rpc.projects.RemoveWorktree(ctx, input, rpc.snapshots, rpc.resources)
			if err == nil {
				for _, checkout := range checkouts {
					rpc.navigation.ForgetWorktree(checkout.ID)
				}
			}
			return result, err
		})
	case "worktree.update":
		return rpc.worktreeUpdates.Handle(ctx, request)
	case "sshPasswordless.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return rpc.keys.List()
	case "sshPasswordless.configure", "sshPasswordless.disable", "sshPasswordless.revoke", "sshPasswordless.cancel":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "sshPasswordless.cancel" {
			rpc.keys.Cancel(id)
			return nil, nil
		}
		var input c.SSHPasswordlessAction
		if err = json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return nil, rpc.keys.Run(ctx, id, strings.TrimPrefix(request.Method, "sshPasswordless."), input.AuthorizationID)
	case "sshForward.create":
		input, err := c.ParseSSHForwardInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.forwards.Create(ctx, input)
	case "sshForward.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return rpc.forwards.List(), nil
	case "sshForward.gateway":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.forwards.Gateway(id)
	case "sshForward.remove":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, rpc.forwards.Remove(id)
	case "sshForward.ports":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.remoteHosts.Ports(ctx, id)
	case "sshService.status", "sshService.restart", "sshService.stop", "sshService.uninstall":
		return rpc.remoteHosts.HandleService(ctx, request)
	case "sshConnection.connect", "sshConnection.trust":
		return rpc.connectionService.Handle(ctx, request)
	case "project.host.browse":
		var host struct {
			ConnectionProfileID string `json:"connectionProfileId"`
		}
		if err := json.Unmarshal(request.Params, &host); err != nil || host.ConnectionProfileID == "" {
			return nil, &c.RuntimeError{Code: "INVALID_PARAMS", Message: "An SSH host is required."}
		}
		folder, err := c.ParseProjectDirectoryInput(request.Params)
		if err != nil {
			return nil, err
		}
		client, err := rpc.remoteHosts.Relay(ctx, host.ConnectionProfileID)
		if err != nil {
			return nil, err
		}
		params, _ := json.Marshal(folder)
		return client.Request(ctx, "project.directory.list", params, r.RemoteRPCOptions{})
	case c.HostProjectsMethod:
		return rpc.hostProjects(ctx, request)
	case "project.host.add":
		input, err := c.ParseRemoteProjectAddInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.bindings.Add(ctx, *input)
	case "project.host.bind":
		input, err := c.ParseProjectHostBindInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.bindings.Bind(ctx, *input)
	case "project.host.sync", "project.host.unbind":
		id, err := c.ParseProjectBindingIDInput(request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "project.host.sync" {
			return rpc.bindings.Sync(ctx, id)
		}
		return rpc.bindings.UnbindProject(ctx, id)

	case "sshTarget.importConfig", "sshTarget.update", "sshTarget.remove":
		input, err := c.ParseSSHTargetParams(request.Method, request.Params)
		if err != nil {
			return nil, err
		}
		if request.Method == "sshTarget.importConfig" {
			return rpc.targets.ImportConfigWithReservation(r.NewSSHConfigDiscovery(""), input.Aliases, rpc.reserveSSHProfileEdit)
		}
		release, err := rpc.reserveSSHProfileEdit(input.ID)
		if err != nil {
			return nil, err
		}
		defer release()
		if request.Method == "sshTarget.update" {
			return rpc.targets.Update(input.ID, input.Patch)
		}
		previous, err := rpc.targets.Require(input.ID)
		if err != nil {
			return nil, err
		}
		removed, err := rpc.targets.Remove(input.ID)
		if err != nil {
			return nil, err
		}
		if err = rpc.keys.ForgetReserved(input.ID); err != nil {
			_, restoreErr := rpc.storage.SaveSSHTarget(*previous)
			return nil, errors.Join(err, restoreErr)
		}
		rpc.forwards.RemoveHost(input.ID)
		return c.SSHTargetRemoveResult{Removed: removed}, nil
	case "sshTarget.add":
		input, err := c.ParseSSHTargetParams(request.Method, request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.targets.Add(input.Target)
	case "sshTarget.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return rpc.targets.List()
	case "sshConnection.wake":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		rpc.connections.Wake()
		rpc.remoteControl.wake()
		return nil, nil
	case "sshConnection.list":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return rpc.connections.List(), nil
	case "sshConnection.prompts":
		if err := c.ParseEmptySessionInput(request.Params); err != nil {
			return nil, err
		}
		return rpc.connections.ListPrompts(), nil
	case "sshConnection.answer":
		input, err := c.ParseSSHPromptAnswer(request.Params)
		if err != nil {
			return nil, err
		}
		return nil, rpc.connections.Answer(input)
	case "sshConnection.disconnect":
		id, err := c.ParseSSHConnectionID(request.Params)
		if err != nil {
			return nil, err
		}
		rpc.connections.Disconnect(id)
		return nil, nil

	case "sidebar.get", "sidebar.pin", "sidebar.move":
		return rpc.sidebar.Handle(request)
	case "script.list", "script.create", "script.update", "script.delete", "script.createMany", "script.discover", "script.availability", "script.directory.check", "script.run.ports", "script.run.list", "script.run.start", "script.run.stop", "script.run.handOver", "script.run.stopAll":
		return rpc.scripts.Handle(ctx, request)
	case "project.remove.inspect", "project.remove":
		return rpc.removal.Handle(ctx, request)
	case "project.relink":
		return rpc.relink.Handle(ctx, request)
	case "project.folders.inspect", "project.folders.add", "project.folder.remove", "project.folder.first":
		return rpc.folders.Handle(ctx, request)
	case "project.add":
		return rpc.projects.HandleLocalProjectMutation(ctx, request, nil)
	case "project.icon.read":
		var input struct {
			ProjectID string `json:"projectId"`
		}
		if err := json.Unmarshal(request.Params, &input); err != nil {
			return nil, err
		}
		return rpc.projects.ReadProjectIcon(ctx, input.ProjectID)
	case c.AgentAvatarSaveMethod, c.AgentAvatarReadMethod, c.AgentAvatarListMethod:
		return rpc.avatars.Handle(request)
	case "project.update":
		input, err := c.ParseProjectUpdateInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.storage.UpdateProjectPresentation(*input)
	case "project.list":
		return r.HandleProjectList(rpc.storage, request)
	case "project.refresh":
		id, err := c.ParseProjectIdentityInput(request.Params)
		if err != nil {
			return nil, err
		}
		return rpc.queue.Run(id, func() (any, error) {
			return rpc.projects.RefreshLocal(ctx, id)
		})
	case "project.folder.resolve":
		var host struct {
			ConnectionProfileID string `json:"connectionProfileId"`
		}
		if err := json.Unmarshal(request.Params, &host); err != nil || host.ConnectionProfileID == "" {
			return nil, &c.RuntimeError{Code: "INVALID_PARAMS", Message: "An SSH host is required."}
		}
		request.Method = "project.directory.resolve"
		return rpc.bindings.HandleFolder(ctx, host.ConnectionProfileID, request)
	case "project.folder.clone", "project.folder.discard":
		input, err := c.ParseProjectFolderDiscardInput(request.Params)
		if err != nil {
			return nil, err
		}
		if input.ConnectionProfileID != "" {
			return rpc.bindings.HandleFolder(ctx, input.ConnectionProfileID, request)
		}
		return rpc.projects.HandleLocalProjectMutation(ctx, request, func(event c.RuntimeEvent) {
			if _, err := rpc.events.Publish(event); err != nil {
				log.Printf("clone progress: %v", err)
			}
		})
	case "chatView.inspectClose", "chatView.close", "chatView.services", "chatView.stopServices":
		return rpc.chatResources.Handle(ctx, request)
	case "chatView.get", "chatView.update", "chatView.activate", "chatView.openTerminal", "chatView.browserAgentTab", "chatView.simulatorDevice", "fileDraft.update", "applicationSession.get", "applicationSession.update", "fileDraft.listDirty":
		return rpc.sessions.Handle(request)
	default:
		return nil, fmt.Errorf("unsupported native method: %s", request.Method)
	}
}

// Only requests that depend on startup work wait for its completion.
func (rpc *runtimeRequests) waitUntilReady(ctx context.Context, method string) error {
	if needsStartupPath(method) {
		select {
		case <-rpc.pathReady:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (rpc *runtimeRequests) reserveSSHProfileEdit(id string) (func(), error) {
	releaseKey, err := rpc.keys.Reserve(id, func() {})
	if err != nil {
		return nil, err
	}
	releaseConnection, err := rpc.connections.ReserveProfileEdit(id)
	if err != nil {
		releaseKey()
		return nil, err
	}
	return func() { releaseConnection(); releaseKey() }, nil
}

// hostProjects lists the folders of the Projects that another computer has.
func (rpc *runtimeRequests) hostProjects(ctx context.Context, request c.Request) (any, error) {
	id, err := c.ParseSSHConnectionID(request.Params)
	if err != nil {
		return nil, err
	}
	client, err := rpc.remoteHosts.Relay(ctx, id)
	if err != nil {
		return nil, err
	}
	value, err := client.Request(ctx, "project.list", json.RawMessage(`{}`), r.RemoteRPCOptions{})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var projects []c.ProjectWithWorktrees
	if err := json.Unmarshal(raw, &projects); err != nil {
		return nil, err
	}
	result := []c.HostProject{}
	for _, project := range projects {
		result = append(result, c.HostProject{Name: project.Project.Name, Path: project.Project.RootPath})
	}
	return result, nil
}
