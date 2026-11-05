import { randomUUID } from 'node:crypto';
import { GitHubService } from './github-service.ts';
import { GitRemoteSchema, GitStatusResultSchema } from '@hearth/contracts';
import { TurnChangeCapture } from './turn-change-capture.ts';
import { SimulatorService } from './simulator/service.ts';
import { SshPasswordlessManager } from './ssh-passwordless-manager.ts';
import { SshBrowserProxy } from './ssh-browser-proxy.ts';
import { resolveWorkspaceBinding } from './workspace-execution.ts';
import { WebsiteTitleCache } from './website-title.ts';
import { WebsiteFaviconCache } from './website-favicon.ts';
import { ChatAttachments } from './chat-attachments.ts';
import {
  RUNTIME_PROTOCOL_VERSION,
  type ProjectId,
  type ProjectWithWorkspaces,
  type ProviderAccountLoginResult,
  type ProviderAccountState,
  type ProviderInstanceId,
  type RuntimeInstanceId,
  type RuntimeRequest,
  type WorkspaceId,
  type WorkspaceRemovalBlocker,
  type ThreadId,
  ThreadIdSchema,
  ChatAgentCreateInputSchema,
  ChatAgentPromptInputSchema,
  ChatAgentActionInputSchema,
} from '@hearth/contracts';
import { RuntimeEventBus } from './event-bus';
import { SessionSnapshotStore } from './session-store';
import { SshTargetManager } from './ssh-target-manager.ts';
import { SshConnectionManager } from './ssh-connection-manager.ts';
import { RemoteWorkspaces } from './remote-workspaces.ts';
import { RemoteRelayInstaller } from './remote-relay-installer.ts';
import { relayUpgradeBlockers } from './remote-relay-lifecycle.ts';
import { ProjectHostBindingIdSchema } from '@hearth/contracts';
import { RuntimeStorage } from './storage';
import { TerminalManager } from './terminal-manager.ts';
import { WorktreeManager } from './worktree-manager';
import { StartupTasks, traceStartup } from './startup-tasks.ts';
import { needsStartupEnvironment } from './startup-environment.ts';
import {
  AgentSessionBridge,
  probeAgentRuntime,
  type AgentRuntimeProbe,
} from './agent-session-bridge.ts';
import { ProviderRegistry } from './provider-registry.ts';
import { ProviderAccountLoginError, ProviderAccountService } from './provider-account-service.ts';
import { ProviderAccountUsageService } from './provider-account-usage-service.ts';
import { FileManager } from './file-manager.ts';
import { GitManager } from './git-manager.ts';
import { readdir, realpath, stat } from 'node:fs/promises';
import { homedir } from 'node:os';
import { dirname, join, isAbsolute } from 'node:path';
import { CommitMessageGenerator } from './commit-message-generator.ts';
import { ChatTitleGenerator } from './chat-title-generator.ts';
import { CommitMessageTextGenerator } from './commit-message-text-generator.ts';
import { ChatManager } from './chat-manager.ts';
import { BrowserLocalServerManager } from './browser-local-server-manager.ts';
import { InternalProcessRegistry } from './internal-process-registry.ts';
import { AgentNavigation } from './agent-navigation.ts';
import { HearthRuntimeError } from './errors.ts';
import { KeyedOperationQueue } from './keyed-operation-queue.ts';
import { ProjectIconCache } from './project-icon-cache.ts';
import type { ChatAgentToolName } from './chat-agent-tools.ts';
import { ChatAgentMcpServer } from './chat-agent-mcp-server.ts';
import { ScriptManager } from './script-manager.ts';
import { ResourceMonitor } from './resource-monitor.ts';
import { collectResourceInventory } from './resource-inventory.ts';
import { inspectExternalPaths } from './external-path-metadata.ts';

/** Coordinates the first-stage product modules exposed over the runtime seam. */
export class RuntimeHost {
  readonly github: GitHubService;
  readonly simulators: SimulatorService;
  readonly storage: RuntimeStorage;
  readonly events: RuntimeEventBus;
  readonly worktrees: WorktreeManager;
  readonly projectIcons: ProjectIconCache;
  private readonly websiteFavicons = new WebsiteFaviconCache();
  private readonly websiteTitles = new WebsiteTitleCache();
  readonly sessions: SessionSnapshotStore;
  readonly sshTargets: SshTargetManager;
  readonly sshPasswordless: SshPasswordlessManager;
  readonly sshConnections: SshConnectionManager;
  private readonly browserProxy: SshBrowserProxy;
  readonly remoteWorkspaces?: RemoteWorkspaces;
  readonly terminals: TerminalManager;
  readonly scripts: ScriptManager;
  readonly resources: ResourceMonitor;
  readonly agentSessions: AgentSessionBridge;
  readonly providers: ProviderRegistry;
  readonly providerAccounts: ProviderAccountService;
  readonly providerAccountUsage: ProviderAccountUsageService;
  readonly files: FileManager;
  readonly git: GitManager;
  readonly commitMessages: CommitMessageGenerator;
  private readonly commitMessageTextGenerator: CommitMessageTextGenerator;
  readonly chat: ChatManager;
  readonly navigation: AgentNavigation;
  readonly browserLocalServers: BrowserLocalServerManager;
  private readonly chatAgentToolServer = new ChatAgentMcpServer((parentThreadId, tool, input) =>
    this.executeChatAgentTool(parentThreadId, tool, input),
  );
  private readonly internalProcesses = new InternalProcessRegistry();
  private readonly startedAt = new Date().toISOString();
  private environmentReady?: Promise<AgentRuntimeProbe>;
  private closed = false;
  private workbenchReady = false;
  private accountUsageStarted = false;
  private readonly startupTasks = new StartupTasks([
    async (signal) => {
      await this.ensureEnvironment();
      await this.providers.startBackground(signal);
    },
    async () => {
      await this.ensureAgentBridge();
    },
    async () => {
      this.accountUsageStarted = true;
      await this.providerAccountUsage.start();
    },
    async (signal) => {
      await this.chat.collectAttachments(signal);
    },
    async (signal) => {
      await this.storage.runMaintenance(signal);
    },
  ]);
  private projectRefreshPromise?: Promise<ProjectWithWorkspaces[]>;
  private readonly projectOperations = new KeyedOperationQueue<ProjectId>();

  constructor(
    databasePath: string,
    historyPath: string,
    private readonly runtimeInstanceId: RuntimeInstanceId,
    workRoot?: string,
    private readonly probeEnvironment: () => Promise<AgentRuntimeProbe> = probeAgentRuntime,
  ) {
    const openingStorage = performance.now();
    this.storage = new RuntimeStorage(databasePath);
    traceStartup('runtime.storage-ready', openingStorage);
    this.github = new GitHubService({
      read: () => this.storage.readIntegrationState('github'),
      save: (value) => this.storage.writeIntegrationState('github', value),
      exists: (id) => Boolean(this.storage.getWorkspace(id)),
      identity: (id) => {
        const workspace = this.storage.getWorkspace(id);
        if (!workspace) throw new Error('GITHUB_WORKSPACE_MISSING');
        return `${workspace.projectId}:${workspace.bindingId ?? 'local'}`;
      },
      remotes: async (workspaceId) =>
        GitRemoteSchema.array().parse(
          await this.handle({
            kind: 'request',
            id: randomUUID(),
            method: 'git.remotes',
            params: { workspaceId },
          }),
        ),
      status: async (workspaceId) =>
        GitStatusResultSchema.parse(
          await this.handle({
            kind: 'request',
            id: randomUUID(),
            method: 'git.status',
            params: { workspaceId },
          }),
        ),
      remote: (params) =>
        this.handle({ kind: 'request', id: randomUUID(), method: 'git.remote', params }),
    });
    this.events = new RuntimeEventBus(runtimeInstanceId);
    this.simulators = new SimulatorService(this.storage, undefined, (threadId) => {
      this.events.publish({ type: 'simulator.changed', threadId });
    });
    this.projectIcons = new ProjectIconCache(join(dirname(databasePath), 'project-icons'));
    this.worktrees = new WorktreeManager(this.storage, this.events, workRoot, this.projectIcons);
    this.sessions = new SessionSnapshotStore(this.storage);
    this.sshTargets = new SshTargetManager(this.storage);
    this.sshConnections = new SshConnectionManager(
      this.sshTargets,
      this.events,
      join(dirname(databasePath), 'ssh', 'known_hosts'),
    );
    this.sshPasswordless = new SshPasswordlessManager(
      join(dirname(databasePath), 'ssh', 'identities'),
      this.sshTargets,
      this.sshConnections,
      this.events,
      join(dirname(databasePath), 'ssh', 'known_hosts'),
    );
    this.browserProxy = new SshBrowserProxy(this.sshConnections);
    if (process.env.HEARTH_RELAY_ASSETS)
      this.remoteWorkspaces = new RemoteWorkspaces(
        this.storage,
        this.events,
        this.sessions,
        this.sshConnections,
        new RemoteRelayInstaller(
          process.env.HEARTH_RELAY_ASSETS,
          join(dirname(databasePath), 'ssh', 'downloads'),
        ),
        runtimeInstanceId,
      );
    this.agentSessions = new AgentSessionBridge(
      this.storage,
      join(dirname(historyPath), 'agent-hooks'),
      (instanceId, accountId, sessionId, cwd) =>
        this.providers.get(instanceId, accountId).readNativeTitle?.(sessionId, cwd) ??
        Promise.resolve(undefined),
      () => this.ensureEnvironment(),
    );
    this.providerAccounts = new ProviderAccountService(
      this.storage,
      join(dirname(databasePath), 'provider-accounts'),
    );
    this.providers = new ProviderRegistry(
      this.storage,
      this.events,
      undefined,
      this.internalProcesses,
      {
        execute: (parentThreadId, tool, input) =>
          this.executeChatAgentTool(parentThreadId, tool, input),
        mcpEndpoint: (threadId) => this.chatAgentToolServer.endpoint(threadId),
      },
      this.providerAccounts,
      (instanceId) => this.agentSessions.forgetProviderHooks(instanceId),
    );
    this.providerAccountUsage = new ProviderAccountUsageService(
      this.providers,
      this.providerAccounts,
      this.events,
      globalThis.fetch,
      Date.now,
      this.storage,
    );
    this.agentSessions.onClaudeStatusLine((update) => {
      this.providerAccountUsage.ingestClaudeStatusLine(update);
    });
    this.providers.onCodexRateLimits((event, accountId) => {
      if (event.providerInstanceId)
        this.providerAccountUsage.ingestCodexRateLimits({
          providerInstanceId: event.providerInstanceId,
          accountId,
          payload: event.payload,
        });
    });
    this.agentSessions.onClaudeTurnCompleted((account) => {
      void this.providerAccountUsage.refreshAfterClaudeTurn(account).catch(() => undefined);
    });
    this.files = new FileManager(this.storage, this.events);
    this.git = new GitManager(this.storage, this.events, (workspaceIds, changes) => {
      this.sessions.remapGitRemote(workspaceIds, changes);
    });
    this.commitMessageTextGenerator = new CommitMessageTextGenerator(this.internalProcesses);
    this.commitMessages = new CommitMessageGenerator(
      this.providers,
      this.git,
      this.commitMessageTextGenerator,
    );
    this.chat = new ChatManager(
      this.storage,
      this.providers,
      this.events,
      new ChatAttachments(join(dirname(databasePath), 'chat-attachments')),
      (workspaceId, path) => this.files.read(workspaceId, path),
      new TurnChangeCapture(this.storage.turnDiffs),
      new ChatTitleGenerator(this.providers, this.commitMessageTextGenerator),
    );
    this.browserLocalServers = new BrowserLocalServerManager(this.storage, this.internalProcesses);
    this.terminals = new TerminalManager(
      runtimeInstanceId,
      this.storage,
      this.events,
      this.sshTargets,
      historyPath,
      this.agentSessions,
      (instanceId, cwd, accountId, purpose) =>
        this.providers.prepareTerminalLaunch(instanceId, cwd, accountId, purpose),
      (instanceId, launch, sessionId, cwd) =>
        this.providers.prepareTerminalMcp(instanceId, launch, sessionId, cwd),
      () => this.ensureAgentBridge(),
    );
    this.scripts = new ScriptManager(this.storage, this.events, this.sessions, this.terminals);
    this.terminals.setScriptLifecycle(this.scripts);
    this.resources = new ResourceMonitor({
      runtimeInstanceId,
      inventory: () =>
        collectResourceInventory(
          this.storage,
          this.terminals,
          this.scripts,
          this.internalProcesses,
        ),
    });
    this.navigation = new AgentNavigation(
      this.storage,
      this.events,
      this.sessions,
      this.chat,
      this.terminals,
    );
  }

  async start(deferBackground = false): Promise<void> {
    const started = performance.now();
    this.providers.initialize();
    await this.chat.start(this.sessions);
    this.navigation.start();
    traceStartup('runtime.base-ready', started);
    // Headless relays have no Renderer; their caller explicitly releases background work.
    if (!deferBackground) this.workspaceReady();
  }

  /** A workbench paint releases optional work, never basic RPC availability. */
  workspaceReady(): void {
    this.workbenchReady = true;
    this.startupTasks.ready();
  }

  private ensureEnvironment(): Promise<AgentRuntimeProbe> {
    if (this.closed) return Promise.reject(new Error('Runtime is closing.'));
    return (this.environmentReady ??= (async () => {
      const started = performance.now();
      const probe = await this.probeEnvironment();
      if (this.closed) throw new Error('Runtime is closing.');
      if (probe.path) process.env.PATH = probe.path;
      traceStartup('runtime.environment-ready', started);
      return probe;
    })());
  }

  private async ensureAgentBridge(): Promise<void> {
    await this.ensureEnvironment();
    const started = performance.now();
    await this.agentSessions.start(this.providers.getApplicationSettings().agentStatusHooksEnabled);
    traceStartup('runtime.bridge-ready', started);
  }

  /** Runs one account sign-in and reports cancellation or timeout as a result, not an error. */
  private async completeProviderLogin(
    providerInstanceId: ProviderInstanceId,
    login: () => Promise<ProviderAccountState>,
  ): Promise<ProviderAccountLoginResult> {
    try {
      const state = await login();
      await this.refreshProviderQuietly(providerInstanceId);
      // New accounts need not be selected; refresh every account of this Provider after login.
      void this.providerAccountUsage
        .refresh({ providerInstanceId, allAccounts: true })
        .catch(() => undefined);
      return { status: 'completed', state };
    } catch (error) {
      if (error instanceof ProviderAccountLoginError) return { status: error.status };
      throw error;
    }
  }

  /** Re-probes a Provider after an account change; probe failures surface in its snapshot. */
  private async refreshProviderQuietly(providerInstanceId: ProviderInstanceId): Promise<void> {
    await this.providers.refresh(providerInstanceId).catch(() => undefined);
  }

  private async executeChatAgentTool(
    parentThreadId: ThreadId,
    tool: ChatAgentToolName,
    input: Record<string, unknown>,
  ): Promise<unknown> {
    if (tool === 'create_agent')
      return this.chat.createAgent(
        ChatAgentCreateInputSchema.parse({
          parentThreadId,
          title: input.title,
          prompt: input.prompt,
        }),
      );
    if (tool === 'send_agent_input')
      return this.chat.promptAgent(
        ChatAgentPromptInputSchema.parse({
          parentThreadId,
          threadId: ThreadIdSchema.parse(input.agent_id),
          prompt: input.prompt,
        }),
      );
    if (tool === 'list_agents') return this.chat.listAgents(parentThreadId);
    return this.chat.manageAgent(
      ChatAgentActionInputSchema.parse({
        parentThreadId,
        threadId: ThreadIdSchema.parse(input.agent_id),
        action: input.action,
      }),
      this.sessions,
    );
  }

  /** Refreshes repository metadata without making it part of Runtime readiness. */
  async refreshProjects(): Promise<ProjectWithWorkspaces[]> {
    if (this.projectRefreshPromise) return this.projectRefreshPromise;
    const operation = (async () => {
      await this.ensureEnvironment();
      for (const { project } of this.storage.listProjects()) {
        if (this.closed) break;
        await this.enqueueProjectOperation(project.id, () =>
          this.worktrees.syncProject(project.id),
        ).catch(() => undefined);
        await new Promise<void>((resolve) => setImmediate(resolve));
      }
      return this.storage.listProjects();
    })();
    this.projectRefreshPromise = operation;
    try {
      return await operation;
    } finally {
      if (this.projectRefreshPromise === operation) this.projectRefreshPromise = undefined;
    }
  }

  async handle(request: RuntimeRequest): Promise<unknown> {
    if (
      request.host?.kind === 'ssh' ||
      needsStartupEnvironment(request.method) ||
      (request.method === 'provider.accounts.usage.list' && this.workbenchReady)
    )
      await this.ensureEnvironment();
    if (request.pluginPolicy)
      return this.providers.plugins.run(request.pluginPolicy, () =>
        this.handleLocalRequest(request),
      );
    return this.handleLocalRequest(request);
  }

  private async handleLocalRequest(request: RuntimeRequest): Promise<unknown> {
    if (request.method === 'github.execute') {
      if (process.env.HEARTH_REMOTE_RELAY === '1' || request.host)
        throw new Error('GITHUB_LOCAL_ONLY');
      return this.github.execute(request.params);
    }
    if (request.method.startsWith('simulator.')) {
      if (request.host?.kind === 'ssh')
        throw new HearthRuntimeError(
          'unsupported_host',
          'Mobile devices are available only in local Workspaces.',
        );
      switch (request.method) {
        case 'simulator.snapshot':
          return this.simulators.snapshot(request.params.threadId);
        case 'simulator.attach':
          return this.simulators.attach(
            request.params.threadId,
            request.params.deviceId,
            request.params.boot,
          );
        case 'simulator.preferences':
          return this.simulators.updatePreferences(request.params.threadId, request.params.patch);
        case 'simulator.detach':
          return this.simulators.detach(request.params);
        case 'simulator.shutdown':
          return this.simulators.detach(request.params, true);
        case 'simulator.screenshot':
          return this.simulators.screenshot(request.params);
        case 'simulator.input':
          return this.simulators.input(request.params, request.params.action);
      }
    }
    if (request.method === 'files.external.context')
      return resolveWorkspaceBinding(this.storage, request.params.workspaceId).host;
    if (request.method === 'browser.network.prepare') {
      const { host } = resolveWorkspaceBinding(this.storage, request.params.workspaceId);
      return host.kind === 'ssh'
        ? { host, proxyPort: await this.browserProxy.prepare(host.connectionProfileId) }
        : { host };
    }
    if (request.method === 'chat.thread.states' && this.remoteWorkspaces)
      return this.remoteWorkspaces.threadStates(request.params, (ids) => this.chat.getStates(ids));
    if (request.method === 'chat.archived.list' && this.remoteWorkspaces && !request.host)
      return this.remoteWorkspaces.listArchived(() => this.chat.listArchived());
    if (request.method === 'chat.archived.delete' && this.remoteWorkspaces && !request.host)
      return this.remoteWorkspaces.deleteArchived(request.params, request.id, (input) =>
        this.chat.deleteArchived(input),
      );
    const remote = await this.remoteWorkspaces?.route({
      ...request,
      pluginPolicy: this.providers.plugins.snapshot(),
    });
    if (remote) return remote.result;
    switch (request.method) {
      case 'sshForward.list':
        return this.browserProxy.listForwards();
      case 'sshForward.create':
        return this.browserProxy.forward(request.params);
      case 'sshForward.remove':
        this.browserProxy.removeForward(request.params.id);
        return null;
      case 'sshRelay.stop':
        throw new HearthRuntimeError(
          'SSH_CONNECTION_REQUIRED',
          'Select an SSH host to end its remote sessions.',
        );
      case 'project.host.add':
        if (!this.remoteWorkspaces)
          throw new HearthRuntimeError(
            'REMOTE_EXECUTION_REQUIRED',
            'Remote projects require the desktop Runtime.',
          );
        return this.remoteWorkspaces.add(request.params);
      case 'project.host.browse':
        if (!this.remoteWorkspaces)
          throw new HearthRuntimeError(
            'REMOTE_EXECUTION_REQUIRED',
            'Remote browsing requires the desktop Runtime.',
          );
        return this.remoteWorkspaces.browse(request.params);
      case 'project.host.bind':
        if (!this.remoteWorkspaces)
          throw new HearthRuntimeError(
            'REMOTE_RELAY_UNAVAILABLE',
            'The SSH relay resources are unavailable.',
          );
        return this.enqueueProjectOperation(request.params.projectId, () =>
          this.remoteWorkspaces!.bind(request.params),
        );
      case 'project.host.sync': {
        const binding = this.storage.getProjectHostBinding(request.params.bindingId);
        if (!binding || !this.remoteWorkspaces)
          throw new HearthRuntimeError(
            'PROJECT_HOST_NOT_FOUND',
            'The SSH Project binding is unavailable.',
          );
        return this.enqueueProjectOperation(binding.projectId, () =>
          this.remoteWorkspaces!.sync(binding),
        );
      }
      case 'project.host.unbind': {
        const binding = this.storage.getProjectHostBinding(request.params.bindingId);
        if (!binding || !this.remoteWorkspaces)
          throw new HearthRuntimeError(
            'PROJECT_HOST_NOT_FOUND',
            'The SSH Project binding is unavailable.',
          );
        return this.enqueueProjectOperation(binding.projectId, () =>
          this.remoteWorkspaces!.unbind(binding),
        );
      }
      case 'sshConnection.list':
        return this.sshConnections.list();
      case 'sshConnection.prompts':
        return this.sshConnections.listPrompts();
      case 'sshConnection.connect': {
        const state = await this.sshConnections.connect(request.params.id);
        await this.remoteWorkspaces?.connectHost(request.params.id);
        return state;
      }
      case 'sshConnection.disconnect':
        this.sshConnections.disconnect(request.params.id);
        return null;
      case 'sshConnection.answer':
        this.sshConnections.answer(request.params);
        return null;
      case 'runtime.getStatus':
        return {
          protocolVersion: RUNTIME_PROTOCOL_VERSION,
          runtimeInstanceId: this.runtimeInstanceId,
          startedAt: this.startedAt,
          pid: process.pid,
        };
      case 'runtime.flush':
        this.sessions.flush();
        this.terminals.flush();
        return null;
      case 'project.directory.resolve':
        return { path: await this.resolveProjectDirectory(request.params.path) };
      case 'project.directory.list': {
        const path = await this.resolveProjectDirectory(request.params.path);
        const entries = [];
        for (const entry of await readdir(path, { withFileTypes: true })) {
          if (
            entry.isDirectory() ||
            (entry.isSymbolicLink() &&
              (await stat(join(path, entry.name)).then(
                (value) => value.isDirectory(),
                () => false,
              )))
          )
            entries.push({ name: entry.name, path: join(path, entry.name) });
          if (entries.length > 10000)
            throw new HearthRuntimeError(
              'DIRECTORY_TOO_LARGE',
              'This directory contains too many folders. Enter a more specific path.',
            );
        }
        entries.sort((a, b) => a.name.localeCompare(b.name));
        return {
          path,
          parentPath: dirname(path) === path ? null : dirname(path),
          pathFlavor: process.platform === 'win32' ? 'win32' : 'posix',
          entries,
        };
      }
      case 'sidebar.get':
      case 'sidebar.pin':
      case 'sidebar.move': {
        if (request.method === 'sidebar.pin') this.storage.sidebar.pin(request.params);
        if (request.method === 'sidebar.move') this.storage.sidebar.move(request.params);
        const state = this.storage.sidebar.read();
        if (request.method !== 'sidebar.get') this.events.publish({ type: 'sidebar.changed' });
        return state;
      }
      case 'project.list':
        return this.storage.listProjects();
      case 'project.refreshAll':
        return this.refreshProjects();
      case 'project.add':
        return this.worktrees.addProject(request.params);
      case 'project.clone':
        return this.worktrees.cloneProject(request.params);
      case 'project.create':
        return this.worktrees.createProject(request.params);
      case 'project.sync':
        return this.enqueueProjectOperation(request.params.projectId, () =>
          this.worktrees.syncProject(request.params.projectId),
        );
      case 'project.update':
        return this.enqueueProjectOperation(request.params.projectId, () =>
          this.worktrees.updateProject(request.params),
        );
      case 'website.title':
        return this.websiteTitles.read(request.params.url);
      case 'website.favicon':
        return this.websiteFavicons.read(request.params.origin, request.params.rejectedUrls);
      case 'project.icon.read': {
        const project = this.storage.getProject(request.params.projectId);
        if (!project)
          throw new HearthRuntimeError(
            'PROJECT_NOT_FOUND',
            `Project ${request.params.projectId} does not exist.`,
          );
        return this.projectIcons.read(project);
      }
      case 'project.remove.inspect': {
        this.worktrees.requireExistingProject(request.params.projectId);
        return {
          projectId: request.params.projectId,
          blockers: [
            ...new Set([
              ...this.removalBlockers(
                this.storage.listWorkspaces(request.params.projectId).map(({ id }) => id),
              ),
              ...(this.remoteWorkspaces &&
              !this.storage.getLocalProjectBinding(request.params.projectId)
                ? (
                    await Promise.all(
                      this.storage
                        .listProjectHostBindings(request.params.projectId)
                        .map((binding) => this.remoteWorkspaces!.removalBlockers(binding)),
                    )
                  ).flat()
                : []),
            ]),
          ],
        };
      }
      case 'project.remove': {
        return this.enqueueProjectOperation(request.params.projectId, async () => {
          this.worktrees.requireExistingProject(request.params.projectId);
          if (
            this.storage
              .listProjectHostBindings(request.params.projectId)
              .some((binding) => binding.host.kind === 'ssh') &&
            this.storage.getLocalProjectBinding(request.params.projectId)
          )
            throw new HearthRuntimeError(
              'PROJECT_HOST_REMOVE_BLOCKED',
              'Unbind the SSH repositories before removing this Project.',
            );
          if (
            !this.storage.getLocalProjectBinding(request.params.projectId) &&
            this.remoteWorkspaces
          ) {
            const bindings = this.storage.listProjectHostBindings(request.params.projectId);
            const blockers = [
              ...this.removalBlockers(
                this.storage.listWorkspaces(request.params.projectId).map(({ id }) => id),
              ),
              ...(
                await Promise.all(
                  bindings.map((binding) => this.remoteWorkspaces!.removalBlockers(binding)),
                )
              ).flat(),
            ];
            if (blockers.length)
              throw new HearthRuntimeError(
                'PROJECT_REMOVE_BLOCKED',
                'Resolve the Project sessions and drafts before removing it.',
                false,
                undefined,
                { blockers },
              );
            for (const binding of bindings) await this.remoteWorkspaces.unbind(binding);
          }
          const workspaceIds = this.storage
            .listWorkspaces(request.params.projectId)
            .map(({ id }) => id);
          const blockers = this.removalBlockers(workspaceIds);
          if (blockers.length > 0)
            throw new HearthRuntimeError(
              'PROJECT_REMOVE_BLOCKED',
              'The Project cannot be removed until its blocking state is resolved.',
              false,
              undefined,
              { blockers },
            );
          const projects = await this.worktrees.removeProject(request.params.projectId);
          await this.files.closeWorkspaceResources(workspaceIds);
          this.sessions.forgetWorkspaces(workspaceIds, request.params.projectId);
          this.navigation.forgetWorkspaces(workspaceIds);
          return projects;
        });
      }
      case 'script.list':
        return this.scripts.list(request.params.projectId);
      case 'script.discover':
        return this.scripts.discover(request.params.workspaceId);
      case 'script.createMany':
        return this.scripts.createMany(request.params);
      case 'script.create':
        return this.scripts.create(request.params);
      case 'script.update':
        return this.scripts.update(request.params);
      case 'script.delete':
        return this.scripts.delete(request.params.scriptId);
      case 'script.run':
        return this.scripts.run(request.params);
      case 'script.runs.list':
        return this.scripts.listRuns(request.params.workspaceId);
      case 'script.stop':
        return this.scripts.stop(request.params.scriptId, request.params.workspaceId);
      case 'workspace.createOptions':
        return this.worktrees.getWorkspaceCreateOptions(request.params.projectId);
      case 'workspace.references.search':
        return this.worktrees.searchWorkspaceReferences(request.params);
      case 'workspace.create':
        return this.enqueueProjectOperation(request.params.projectId, () =>
          this.worktrees.createWorkspace(request.params),
        );
      case 'workspace.update': {
        const projectId = this.requireWorkspaceProjectId(request.params.workspaceId);
        return this.enqueueProjectOperation(projectId, () =>
          this.worktrees.updateWorkspace(request.params),
        );
      }
      case 'workspace.detach.inspect': {
        const workspace = this.storage.getWorkspace(request.params.workspaceId);
        if (!workspace)
          throw new HearthRuntimeError('WORKSPACE_NOT_FOUND', 'Workspace does not exist.');
        return {
          workspaceId: workspace.id,
          path: workspace.path,
          branch: workspace.branch,
          defaultBaseRef: null,
          mergeStatus: 'unknown',
          blockers: this.removalBlockers([workspace.id]),
        };
      }
      case 'workspace.detach':
        throw new HearthRuntimeError(
          'PROJECT_HOST_INVALID',
          'Only remote Workspaces can be detached.',
        );
      case 'workspace.remove.inspect': {
        const inspection = await this.worktrees.inspectWorkspaceRemoval(request.params.workspaceId);
        return {
          ...inspection,
          blockers: [
            ...new Set([
              ...inspection.blockers,
              ...this.removalBlockers([request.params.workspaceId]),
            ]),
          ],
        };
      }
      case 'workspace.remove': {
        const projectId = this.requireWorkspaceProjectId(request.params.workspaceId);
        return this.enqueueProjectOperation(projectId, async () => {
          const inspection = await this.worktrees.inspectWorkspaceRemoval(
            request.params.workspaceId,
          );
          const blockers = [
            ...new Set([
              ...inspection.blockers.filter(
                (blocker) => request.params.deleteWorktree || blocker !== 'dirty-files',
              ),
              ...this.removalBlockers([request.params.workspaceId]),
            ]),
          ];
          if (blockers.length > 0)
            throw new HearthRuntimeError(
              'WORKSPACE_REMOVE_BLOCKED',
              'The Workspace cannot be removed until its blocking state is resolved.',
              false,
              undefined,
              { blockers },
            );
          const branchResult = await this.worktrees.removeWorkspace(
            request.params.workspaceId,
            request.params.deleteBranch,
            request.params.deleteWorktree,
          );
          await this.files.closeWorkspaceResources([request.params.workspaceId]);
          this.sessions.forgetWorkspaces([request.params.workspaceId]);
          this.navigation.forgetWorkspaces([request.params.workspaceId]);
          return { projects: this.storage.listProjects(), ...branchResult };
        });
      }
      case 'workspaceSession.get':
        return this.sessions.getWorkspace(request.params.workspaceId);
      case 'workspaceSession.listAgentSummaries': {
        return [
          ...this.navigation
            .snapshot()
            .items.filter(
              (item) =>
                resolveWorkspaceBinding(this.storage, item.workspaceId).host.kind === 'local',
            ),
          ...(this.remoteWorkspaces?.summaries() ?? []),
        ];
      }
      case 'workspaceSession.agentSnapshot':
        return {
          ...this.navigation.snapshot(),
          items: [
            ...this.navigation
              .snapshot()
              .items.filter(
                (item) =>
                  resolveWorkspaceBinding(this.storage, item.workspaceId).host.kind === 'local',
              ),
            ...(this.remoteWorkspaces?.summaries() ?? []),
          ],
        };
      case 'workspaceSession.agentHistory':
        return this.navigation.list(request.params);
      case 'workspaceSession.listDirtyDrafts':
        return this.sessions.listDirtyDrafts();
      case 'workspaceSession.update':
        return this.sessions.updateWorkspace(
          this.terminals.reconcileWorkspace(request.params.session),
        );
      case 'applicationSession.get':
        return this.sessions.getApplication();
      case 'applicationSession.update':
        return this.sessions.updateApplication(request.params.session);
      case 'browser.localServers.list':
        return this.browserLocalServers.list(request.params.workspaceId);
      case 'resources.getSnapshot':
        return this.resources.getSnapshot(request.params.applicationProcesses);
      case 'provider.list':
        return this.providers.listSettings();
      case 'provider.mcp.authorize':
        return this.providers.mcp.authorize(request.params);
      case 'provider.mcp.adopt':
        return this.providers.mcp.adopt(request.params);
      case 'provider.mcp.list':
        return this.providers.mcp.list(request.params.providerInstanceId);
      case 'provider.mcp.add':
        return this.providers.mcp.add(request.params);
      case 'provider.mcp.setEnabled':
        return this.providers.mcp.setEnabled(request.params);
      case 'provider.mcp.editRelease':
        return this.providers.mcp.editRelease(request.params);
      case 'provider.mcp.editRead':
        return this.providers.mcp.editRead(request.params);
      case 'provider.mcp.editUpdate':
        return this.providers.mcp.editUpdate(request.params);
      case 'provider.mcp.remove':
        return this.providers.mcp.remove(request.params);
      case 'provider.mcp.editRetry':
        return this.providers.mcp.editRetry(request.params.operationId);
      case 'plugins.list':
        return this.providers.plugins.list();
      case 'plugins.read':
        return this.providers.plugins.read(request.params.pluginId);
      case 'plugins.sync':
        this.providers.plugins.sync(request.params);
        return null;
      case 'plugins.setEnabled': {
        const result = this.providers.plugins.setEnabled(
          request.params.pluginId,
          request.params.enabled,
        );
        await this.remoteWorkspaces?.syncPlugins(this.providers.plugins.snapshot());
        return result;
      }
      case 'provider.skills.list':
        return this.providers.listSkills(request.params.forceReload ?? false);
      case 'provider.skills.checkUpdates':
        return this.providers.checkSkillUpdates(request.params.force ?? false);
      case 'provider.skills.update':
        return this.providers.updateSkill(request.params.skillId);
      case 'provider.skills.read':
        return this.providers.readSkill(request.params.skillId);
      case 'provider.skills.resolveNativeTarget':
        return this.providers.resolveSkillNativeTarget(request.params.skillId);
      case 'provider.skills.setEnabled':
        return this.providers.setSkillEnabled(request.params.skillId, request.params.enabled);
      case 'provider.skills.createPersonal':
        return this.providers.createPersonalSkill(request.params.name);
      case 'provider.update':
        return this.providers.updateSettings(request.params.patch);
      case 'provider.delete':
        return this.providers.deleteSettings(request.params.instanceId);
      case 'provider.refresh':
        return this.providers.refreshSettings(request.params.instanceId);
      case 'provider.backgroundActivity.report':
        this.providers.reportBackgroundActivity(request.params);
        if (this.accountUsageStarted) this.providerAccountUsage.reportActivity(request.params);
        return null;
      case 'provider.hostPower.update':
        this.providers.updateHostPower(request.params);
        return null;
      case 'provider.applicationSettings.get':
        return this.providers.getApplicationSettings();
      case 'provider.applicationSettings.update': {
        await this.ensureAgentBridge();
        const before = this.providers.getApplicationSettings().agentStatusHooksEnabled;
        const settings = this.providers.updateApplicationSettings(request.params.patch);
        if (settings.agentStatusHooksEnabled !== before) {
          await this.agentSessions.setManagedHooksEnabled(settings.agentStatusHooksEnabled);
          if (!settings.agentStatusHooksEnabled) this.terminals.suspendAgentStatusUpdates();
        }
        return settings;
      }
      case 'provider.accounts.loginProgress':
        return this.providerAccounts.progress(request.params.providerInstanceId);
      case 'provider.accounts.loginInput':
        this.providerAccounts.input(request.params.providerInstanceId, request.params.value);
        return null;
      case 'provider.accounts.list':
        return this.providerAccounts.list();
      case 'provider.accounts.add': {
        const { providerInstanceId } = request.params;
        return this.completeProviderLogin(providerInstanceId, () =>
          this.providerAccounts.add(providerInstanceId),
        );
      }
      case 'provider.accounts.cancelAdd':
        return this.providerAccounts.cancelAdd(request.params.providerInstanceId);
      case 'provider.accounts.reauthenticate': {
        const { providerInstanceId, accountId } = request.params;
        return this.completeProviderLogin(providerInstanceId, () =>
          this.providerAccounts.reauthenticate(providerInstanceId, accountId),
        );
      }
      case 'provider.accounts.select': {
        const { providerInstanceId, accountId } = request.params;
        const state = await this.providerAccounts.select(providerInstanceId, accountId);
        await this.refreshProviderQuietly(providerInstanceId);
        // Usage arrives through events; a slow quota read must not fail the account switch.
        void this.providerAccountUsage
          .refresh({ providerInstanceId, accountId })
          .catch(() => undefined);
        return state;
      }
      case 'provider.accounts.remove': {
        const { providerInstanceId, accountId } = request.params;
        // Teardown runs inside the account operation so no new session or CLI can reuse it meanwhile.
        const state = await this.providerAccounts.remove(
          providerInstanceId,
          accountId,
          async () => {
            await this.terminals.closeProviderAccount(providerInstanceId, accountId);
            await this.providers.disposeAccountAdapter(providerInstanceId, accountId);
          },
        );
        await this.refreshProviderQuietly(providerInstanceId);
        void this.providerAccountUsage.refresh({ providerInstanceId }).catch(() => undefined);
        return state;
      }
      case 'provider.accounts.usage.list':
        return this.providerAccountUsage.list(this.workbenchReady);
      case 'provider.accounts.usage.refresh':
        return this.providerAccountUsage.refresh(request.params);
      case 'provider.accounts.usage.consumeCodexReset':
        return this.providerAccountUsage.consumeCodexReset(request.params);
      case 'provider.maintenance.prepare':
        return this.providers.prepareMaintenance(request.params.input);
      case 'provider.maintenance.execute':
        return this.providers.executeMaintenance(request.params.resolutionId);
      case 'provider.generateCommitMessage':
        return this.commitMessages.generate(request.params.workspaceId, request.params.scope);
      case 'provider.cancelCommitMessageGeneration':
        return this.commitMessages.cancel(request.params.workspaceId);
      case 'chat.manage':
        return this.chat.manage(request.params, this.sessions);
      case 'chat.agents.create':
        return this.chat.createAgent(request.params);
      case 'chat.agents.prompt':
        return this.chat.promptAgent(request.params);
      case 'chat.agents.list':
        return this.chat.listAgents(request.params.parentThreadId);
      case 'chat.agents.read':
        return this.chat.readAgent(
          request.params.parentThreadId,
          request.params.agentId,
          request.params,
        );
      case 'chat.agents.watch':
        this.chat.watchAgent(request.params);
        return null;
      case 'chat.agents.unwatch':
        this.chat.unwatchAgent(request.params);
        return null;
      case 'chat.agents.action':
        return this.chat.manageAgent(request.params, this.sessions);
      case 'chat.action':
        return this.chat.action(request.params.threadId, request.params.input);
      case 'chat.attachments.upload':
        return this.chat.receiveAttachmentChunk(request.params);
      case 'chat.attachments.import':
        return this.chat.importAttachments(
          request.params.threadId,
          request.params.paths,
          request.params.imageCapacity,
        );
      case 'chat.archived.list':
        return { items: this.chat.listArchived(), failures: [] };
      case 'chat.archived.delete':
        return this.chat.deleteArchived(request.params);
      case 'chat.tab.open':
        return this.chat.openTab(request.params, this.sessions);
      case 'chat.branch.create':
        return this.chat.branch(request.params, this.sessions);
      case 'chat.version.select':
        return this.chat.selectVersion(request.params, this.sessions);
      case 'chat.editDraft.update':
        return this.chat.updateEditDraft(request.params);
      case 'chat.tab.create':
        return this.chat.createTab(request.params, this.sessions);
      case 'chat.tab.moveEmpty':
        return this.chat.moveEmptyTab(request.params, this.sessions);
      case 'chat.providerHistory.list':
        return this.chat.listProviderHistory(request.params.workspaceId);
      case 'chat.providerHistory.preview':
        return this.chat.previewProviderHistory(request.params);
      case 'chat.providerHistory.import':
        return this.chat.importProviderHistory(request.params, this.sessions);
      case 'chat.sessionAccess.inspect':
        return this.chat.inspectSessionAccess(request.params.threadId);
      case 'chat.thread.states':
        return this.chat.getStates(request.params.threadIds);
      case 'chat.thread.get':
        return this.chat.get(request.params.threadId, request.params);
      case 'chat.thread.updateConfiguration':
        return this.chat.updateConfiguration(request.params);
      case 'chat.draft.update':
        return this.chat.updateDraft(request.params);
      case 'chat.queue.action':
        return this.chat.manageMessageQueue(request.params);
      case 'chat.submission.get':
        return this.chat.getSubmission(request.params);
      case 'chat.submission.cancel':
        return this.chat.cancelSubmission(request.params);
      case 'chat.submission.restore':
        return this.chat.restoreSubmission(request.params);
      case 'chat.turn.start':
        return this.chat.send(request.params);
      case 'chat.turn.interrupt':
        return this.chat.interrupt(request.params.threadId, 'user');
      case 'chat.approval.respond':
        return this.chat.respondApproval(request.params);
      case 'chat.userInput.respond':
        return this.chat.respondUserInput(request.params);
      case 'files.listDirectory':
        return this.files.listDirectory(request.params.workspaceId, request.params.relativePath);
      case 'files.search':
        return this.files.search(
          request.params.workspaceId,
          request.params.query,
          request.params.limit,
        );
      case 'files.external.open':
        return this.files.openExternal(
          request.params.workspaceId,
          request.params.absolutePath,
          request.params.ownerId,
          request.params.canonicalize,
        );
      case 'files.external.inspect':
        resolveWorkspaceBinding(this.storage, request.params.workspaceId);
        return inspectExternalPaths(request.params.paths);
      case 'files.external.preview':
        return this.files.openExternalPreview(request.params.ownerId, request.params.accessId);
      case 'files.external.target':
        return this.files.externalTarget(request.params.ownerId, request.params.accessId);
      case 'files.external.close':
        await this.files.closeExternal(request.params.ownerId, request.params.accessId);
        return null;
      case 'files.read':
        return this.files.read(request.params.workspaceId, request.params.relativePath);
      case 'files.preview.open':
        return this.files.openPreview(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.ownerId,
          request.params.download,
        );
      case 'files.preview.read':
        return this.files.readPreview(
          request.params.ownerId,
          request.params.resourceId,
          request.params.version,
          request.params.offset,
          request.params.length,
        );
      case 'files.preview.close':
        await this.files.closePreview(request.params.ownerId, request.params.resourceId);
        return null;
      case 'files.preview.closeOwner':
        await this.files.closePreviewOwner(request.params.ownerId);
        return null;
      case 'files.resolveReferences':
        return this.files.resolveReferences(
          request.params.workspaceId,
          request.params.relativePaths,
        );
      case 'files.writeText':
        return this.files.writeText(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.content,
        );
      case 'files.writeTextConditional':
        return this.files.writeTextConditional(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.content,
          request.params.baseline,
        );
      case 'files.createEntry':
        return this.files.createEntry(
          request.params.workspaceId,
          request.params.parentRelativePath,
          request.params.name,
          request.params.kind,
        );
      case 'files.renameEntry':
        return this.files.renameEntry(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.name,
        );
      case 'files.copyEntry':
        return this.files.copyEntry(
          request.params.workspaceId,
          request.params.sourceRelativePath,
          request.params.destinationDirectoryRelativePath,
        );
      case 'files.resolveNativeTarget':
        return this.files.resolveNativeTarget(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.purpose,
        );
      case 'files.watch':
        return this.files.watch(request.params.workspaceId);
      case 'files.unwatch':
        return this.files.unwatch(request.params.workspaceId);
      case 'git.status':
        return this.git.status(request.params.workspaceId);
      case 'git.decorations':
        return this.git.decorations(request.params.workspaceId);
      case 'git.watch':
        return this.git.watch(request.params.workspaceId);
      case 'git.unwatch':
        return this.git.unwatch(request.params.workspaceId);
      case 'git.compare':
        return this.git.compare(request.params.workspaceId, request.params.target);
      case 'git.historyContext':
        return this.git.historyContext(request.params.workspaceId, request.params.selection);
      case 'git.historyCount':
        return this.git.historyCount(request.params.workspaceId, request.params.scope);
      case 'git.history':
        return this.git.history(
          request.params.workspaceId,
          request.params.scope,
          request.params.filter,
          request.params.cursor,
        );
      case 'git.historyAuthors':
        return this.git.historyAuthors(request.params.workspaceId, request.params.scope);
      case 'git.commitFiles':
        return this.git.commitFiles(request.params.workspaceId, request.params.commit);
      case 'git.branches':
        return this.git.branches(request.params.workspaceId, request.params.includeDivergence);
      case 'git.branchDivergence':
        return this.git.branchDivergence(request.params);
      case 'git.remotes':
        return this.git.remotes(request.params.workspaceId);
      case 'git.exportPatch':
        return request.params.source.kind === 'chat-activity'
          ? this.chat.exportTurnPatch(request.params)
          : this.git.exportPatch(request.params);
      case 'git.turnChanges':
        return this.chat.turnChanges(request.params);
      case 'git.diff':
        return request.params.source.kind === 'chat-activity'
          ? this.chat.turnDiff(request.params.workspaceId, request.params.source)
          : this.git.diff(request.params.workspaceId, request.params.source);
      case 'git.change':
        return this.git.change(request.params);
      case 'git.commit':
        return this.git.commit(request.params);
      case 'git.createTag':
        return this.git.createTag(request.params);
      case 'git.branch':
        return this.git.branch(request.params);
      case 'git.recover':
        return this.git.recover(request.params);
      case 'git.remote':
        return this.git.remote(request.params);
      case 'notebook.runPythonCell':
        return this.files.runPythonCell(
          request.params.workspaceId,
          request.params.relativePath,
          request.params.code,
          request.params.preamble,
        );
      case 'sshPasswordless.list':
        return this.sshPasswordless.list();
      case 'sshPasswordless.start':
        return this.sshPasswordless.start(request.params);
      case 'sshPasswordless.cancel':
        this.sshPasswordless.cancel(request.params.operationId);
        return null;
      case 'sshPasswordless.disable':
        return this.sshPasswordless.disable(request.params.id);
      case 'sshTarget.list':
        return this.sshTargets.list();
      case 'sshTarget.add':
        return this.sshTargets.add(request.params.target);
      case 'sshTarget.update':
        this.sshPasswordless.assertIdle(request.params.id);
        this.sshConnections.assertRemovable(request.params.id);
        return this.sshTargets.update(request.params.id, request.params.patch);
      case 'sshTarget.remove': {
        this.sshPasswordless.assertIdle(request.params.id);
        this.sshConnections.assertRemovable(request.params.id);
        const previous = this.sshTargets.require(request.params.id);
        const removed = this.sshTargets.remove(request.params.id);
        try {
          await this.sshPasswordless.forget(request.params.id);
        } catch (error) {
          this.storage.saveSshTarget(previous);
          throw error;
        }
        this.browserProxy.closeHost(request.params.id);
        return { removed };
      }
      case 'sshTarget.listConfigHosts':
        return this.sshTargets.listConfigHosts(request.params.query);
      case 'sshTarget.importConfig':
        for (const target of this.sshTargets.list()) this.sshPasswordless.assertIdle(target.id);
        for (const target of this.sshTargets.list()) this.sshConnections.assertRemovable(target.id);
        return {
          targets: this.sshTargets.importConfig(request.params.aliases),
        };
      case 'sshTarget.resolve':
        return this.sshTargets.resolve(request.params.id);
      case 'terminal.create':
        return this.terminals.create(request.params);
      case 'terminal.providerTab.create': {
        const provider = await this.providers.prepareTerminalProvider(
          request.params.providerInstanceId,
        );
        return this.terminals.createProviderTab(
          request.params,
          this.sessions,
          provider.displayName,
        );
      }
      case 'terminal.write':
        return this.terminals.write(request.params);
      case 'terminal.annotationDraft.stage':
        return this.terminals.stageAnnotationDraft(request.params);
      case 'terminal.clipboardImage.stage':
        return this.terminals.stageClipboardImage(request.params);
      case 'terminal.resize':
        return this.terminals.resize(request.params);
      case 'terminal.signal':
        return this.terminals.signal(request.params);
      case 'terminal.inspectClose':
        return this.terminals.inspectClose(request.params);
      case 'terminal.agent.manage':
        return this.terminals.manageAgent(request.params, this.sessions);
      case 'terminal.close':
        return this.terminals.close(request.params);
      case 'terminal.closeTab':
        return this.terminals.closeTab(request.params);
      case 'terminal.list':
        return {
          sessions: [
            ...this.terminals.list(request.params).sessions,
            ...(this.remoteWorkspaces?.terminals() ?? []).filter(
              (session) =>
                !request.params.workspaceId || session.workspaceId === request.params.workspaceId,
            ),
          ],
        };
      case 'terminal.getSnapshot':
        return this.terminals.getSnapshot(request.params);
      case 'terminal.ackData':
        return this.terminals.acknowledge(request.params);
      case 'terminal.ready':
        return this.terminals.ready(request.params);
      case 'terminal.setVisibility':
        return this.terminals.setVisibility(request.params);
      case 'terminal.clear':
        return this.terminals.clear(request.params);
      case 'terminal.classifyLinkTarget':
        return this.terminals.classifyLinkTarget(request.params);
      case 'terminal.resolveLinkTarget':
        return this.terminals.resolveLinkTarget(request.params);
      case 'terminal.terminateAll':
        return this.terminals.terminateAll(this.sessions);
      case 'terminal.shutdownAll':
        return this.terminals.shutdownAll();
    }
  }
  /** Resolves host directory identity without enumerating its contents. */
  private async resolveProjectDirectory(input: string): Promise<string> {
    const expanded =
      input === '~' ? homedir() : input.startsWith('~/') ? join(homedir(), input.slice(2)) : input;
    if (!isAbsolute(expanded))
      throw new HearthRuntimeError('INVALID_DIRECTORY', 'Choose an absolute host directory.');
    const path = await realpath(expanded);
    if (!(await stat(path)).isDirectory())
      throw new HearthRuntimeError('INVALID_DIRECTORY', 'Choose a host directory.');
    return path;
  }

  /** Includes all host-owned work before a relay can be replaced safely. */
  relayBlockers(): string[] {
    const ids = this.storage
      .listProjects()
      .flatMap(({ workspaces }) => workspaces.map(({ id }) => id));
    const workspaces = new Set(ids);
    return relayUpgradeBlockers({
      hasDirtyDrafts: this.sessions
        .listDirtyDrafts()
        .some(({ workspaceId }) => workspaces.has(workspaceId)),
      hasRunningTerminals: this.terminals
        .list({})
        .sessions.some(({ state }) => ['creating', 'running', 'closing'].includes(state)),
      hasScriptRuns: this.scripts.hasRunsForWorkspaces(workspaces),
      agentActivities: this.navigation
        .snapshot()
        .items.filter(({ workspaceId }) => workspaces.has(workspaceId))
        .map(({ activity }) => activity),
    });
  }

  /** Collects volatile Runtime blockers that Git and SQLite cannot observe alone. */
  private removalBlockers(workspaceIds: readonly WorkspaceId[]): WorkspaceRemovalBlocker[] {
    const ids = new Set(workspaceIds);
    const blockers = new Set<WorkspaceRemovalBlocker>();
    if (this.sessions.listDirtyDrafts().some(({ workspaceId }) => ids.has(workspaceId)))
      blockers.add('dirty-draft');
    if (this.terminals.list({}).sessions.some(({ workspaceId }) => ids.has(workspaceId)))
      blockers.add('running-terminal');
    if (this.scripts.hasRunsForWorkspaces(ids)) blockers.add('running-terminal');
    if (
      this.navigation
        .snapshot()
        .items.some(
          (summary) =>
            ids.has(summary.workspaceId) &&
            ['working', 'connecting', 'waiting-permission', 'waiting-input', 'plan-ready'].includes(
              summary.activity,
            ),
        )
    )
      blockers.add('running-agent');
    return [...blockers];
  }

  /** Serializes mutations for one Project while allowing independent Projects to proceed. */
  private enqueueProjectOperation<T>(
    projectId: ProjectId,
    operation: () => T | Promise<T>,
  ): Promise<T> {
    return this.projectOperations.enqueue(projectId, operation);
  }

  /** Resolves the owning Project before a Workspace mutation enters its Project queue. */
  private requireWorkspaceProjectId(workspaceId: WorkspaceId): ProjectId {
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace)
      throw new HearthRuntimeError(
        'WORKSPACE_NOT_FOUND',
        `Workspace ${workspaceId} does not exist.`,
      );
    return workspace.projectId;
  }

  async close(): Promise<void> {
    this.closed = true;
    const stoppingStartup = this.startupTasks.close();
    this.providers.stopBackground();
    await this.providerAccountUsage.close();
    await stoppingStartup;
    await this.environmentReady?.catch(() => undefined);
    await this.projectRefreshPromise?.catch(() => undefined);
    await this.simulators.close();
    this.browserProxy.close();
    this.remoteWorkspaces?.close();
    await this.sshPasswordless.close();
    this.sshConnections.close();
    await this.resources.close();
    this.navigation.close();
    await this.terminals.closeAll();
    await this.chat.close();
    await this.commitMessageTextGenerator.close();
    await this.providers.dispose();
    await this.chatAgentToolServer.close();
    await this.files.close();
    await this.git.close();
    await this.agentSessions.close();
    this.sessions.close();
    this.events.close();
    this.storage.close();
  }
}
