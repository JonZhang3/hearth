import { uploadRemoteAttachments } from './remote-attachments.ts';
import type { ChatThread, ChatThreadStatesInput } from '@hearth/contracts';
import { agentNavigationKey } from './agent-navigation-key.ts';
import { createHash, randomUUID } from 'node:crypto';
import {
  ProjectHostBindingIdSchema,
  ProjectWithWorkspacesSchema,
  WorkspaceSchema,
  WorkspaceSessionSchema,
  ChatThreadSchema,
  RuntimeRequestSchema,
  TerminalSessionSchema,
  REMOTE_PROVIDER_LOGIN_TIMEOUT_MS,
  type RuntimeRequest,
  type RuntimeEvent,
  type ProjectHostBinding,
  type ProjectHostBindInput,
  type ProjectWithWorkspaces,
  type SshConnectionProfileId,
  type RuntimeInstanceId,
  type WorkspaceId,
  type ThreadId,
  type TerminalSession,
  type WorkspaceAgentSummary,
  type AgentNavigationChange,
  type AgentHistoryResult,
  type ArchivedChat,
  type ArchivedChatListResult,
  type ArchivedChatDeleteInput,
  type ArchivedChatDeleteResult,
} from '@hearth/contracts';
import type { RuntimeStorage } from './storage.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type { SshConnectionManager } from './ssh-connection-manager.ts';
import { RemoteRelayInstaller } from './remote-relay-installer.ts';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { isRemoteRelayMethod } from './remote-relay-server.ts';
import { HearthRuntimeError, toRuntimeError } from './errors.ts';
import { resolveWorkspaceBinding } from './workspace-execution.ts';

type NavigationRead = {
  hostId: SshConnectionProfileId;
  events: { remoteSequence: number; localSequence: number; changes: AgentNavigationChange[] }[];
};

/** Routes operations by durable Workspace ownership; losing a host never selects the local filesystem. */
export class RemoteWorkspaces {
  private readonly storage: RuntimeStorage;
  private readonly events: RuntimeEventBus;
  private readonly sessions: SessionSnapshotStore;
  private readonly connections: SshConnectionManager;
  private readonly installer: RemoteRelayInstaller;
  private readonly runtimeInstanceId: RuntimeInstanceId;
  private readonly relays = new Map<SshConnectionProfileId, Promise<RemoteRpcClient>>();
  private readonly resourceOwners = new Map<string, SshConnectionProfileId>();
  private readonly agentSummaries = new Map<string, WorkspaceAgentSummary>();
  private readonly threadOwners = new Map<ThreadId, WorkspaceId>();
  private readonly navigationReads = new Set<NavigationRead>();
  private readonly previews = new Map<
    string,
    { profileId: SshConnectionProfileId; workspaceId: string; ownerId: string }
  >();
  private readonly remoteTerminals = new Map<string, TerminalSession>();
  private closed = false;
  private readonly workspaceErrors = new Set<WorkspaceId>();
  private readonly scriptRunRevisions = new Map<SshConnectionProfileId, number>();
  constructor(
    storage: RuntimeStorage,
    events: RuntimeEventBus,
    sessions: SessionSnapshotStore,
    connections: SshConnectionManager,
    installer: RemoteRelayInstaller,
    runtimeInstanceId: RuntimeInstanceId,
  ) {
    this.storage = storage;
    this.events = events;
    this.sessions = sessions;
    this.connections = connections;
    this.installer = installer;
    this.runtimeInstanceId = runtimeInstanceId;
  }

  async bind(input: ProjectHostBindInput): Promise<ProjectWithWorkspaces> {
    if (!this.storage.getProject(input.projectId))
      throw new HearthRuntimeError('PROJECT_NOT_FOUND', 'The logical Project does not exist.');
    const relay = await this.relay(input.connectionProfileId);
    this.requireCompatible(relay);
    const result =
      input.source.kind === 'existing'
        ? await relay.request(
            'project.add',
            { path: input.source.path, mode: 'detect' },
            { id: input.operationId, timeoutMs: 120_000 },
          )
        : {
            status: 'added' as const,
            project: await relay.request('project.clone', input.source.input, {
              id: input.operationId,
              timeoutMs: 180_000,
            }),
          };
    if (result.status !== 'added')
      throw new HearthRuntimeError(
        'REMOTE_REPOSITORY_REQUIRED',
        'Select a Git repository on the SSH host.',
      );
    if (result.project.project.vcs !== 'git')
      throw new HearthRuntimeError(
        'REMOTE_REPOSITORY_REQUIRED',
        'SSH workspaces require a Git repository.',
      );
    const existing = this.storage
      .listProjectHostBindings(input.projectId)
      .find(
        (binding) =>
          binding.host.kind === 'ssh' &&
          binding.host.connectionProfileId === input.connectionProfileId,
      );
    if (existing && existing.rootPath !== result.project.project.rootPath)
      throw new HearthRuntimeError(
        'PROJECT_HOST_ALREADY_BOUND',
        'This Project already has a different repository on this SSH host.',
      );
    for (const workspace of result.project.workspaces) {
      const current = this.storage.getWorkspace(workspace.id);
      if (current && (!existing || current.bindingId !== existing.id))
        throw new HearthRuntimeError(
          'PROJECT_HOST_DUPLICATE',
          'This repository is already bound through another SSH profile.',
        );
    }
    const now = new Date().toISOString();
    return this.storage.projectHostTransaction(() => {
      const binding = this.storage.saveProjectHostBinding({
        id: existing?.id ?? ProjectHostBindingIdSchema.parse(randomUUID()),
        projectId: input.projectId,
        host: { kind: 'ssh', connectionProfileId: input.connectionProfileId },
        rootPath: result.project.project.rootPath,
        workRootPath: null,
        vcs: 'git',
        state: 'ready',
        pathFlavor: relay.hello?.platform === 'win32' ? 'win32' : 'posix',
        label: this.connections.label(input.connectionProfileId),
        remoteProjectId: result.project.project.id,
        createdAt: existing?.createdAt ?? now,
        updatedAt: now,
      });
      return this.mirrorProject(binding, result.project);
    });
  }

  async sync(binding: ProjectHostBinding): Promise<ProjectWithWorkspaces> {
    if (binding.host.kind !== 'ssh' || !binding.remoteProjectId)
      throw new HearthRuntimeError(
        'PROJECT_HOST_INVALID',
        'The SSH Project binding is incomplete.',
      );
    const relay = await this.relay(binding.host.connectionProfileId);
    return this.mirrorProject(
      binding,
      await relay.request('project.sync', { projectId: binding.remoteProjectId }),
    );
  }
  async unbind(binding: ProjectHostBinding): Promise<ProjectWithWorkspaces> {
    if (binding.host.kind !== 'ssh')
      throw new HearthRuntimeError('PROJECT_HOST_INVALID', 'Only SSH bindings can be unbound.');
    const relay = await this.relay(binding.host.connectionProfileId);
    const workspaces = this.storage
      .listWorkspaces(binding.projectId)
      .filter((workspace) => workspace.bindingId === binding.id);
    const dirty = this.sessions.listDirtyDrafts();
    if (dirty.some((draft) => workspaces.some((workspace) => workspace.id === draft.workspaceId)))
      throw new HearthRuntimeError(
        'PROJECT_HOST_REMOVE_BLOCKED',
        'Resolve the Workspace drafts before unbinding this host.',
      );
    for (const workspace of workspaces) {
      const inspection = await relay.request('workspace.remove.inspect', {
        workspaceId: workspace.id,
      });
      if (
        inspection.blockers.some((blocker) => !['main-worktree', 'dirty-files'].includes(blocker))
      )
        throw new HearthRuntimeError(
          'PROJECT_HOST_REMOVE_BLOCKED',
          'End the Workspace sessions before unbinding this host.',
        );
    }
    for (const [resourceId, preview] of this.previews)
      if (workspaces.some((workspace) => workspace.id === preview.workspaceId)) {
        await relay.request('files.preview.close', { resourceId, ownerId: preview.ownerId });
        this.previews.delete(resourceId);
        this.resourceOwners.delete(resourceId);
      }
    this.storage.projectHostTransaction(() => {
      for (const workspace of workspaces) this.storage.deleteWorkspace(workspace.id);
      this.storage.deleteProjectHostBinding(binding.id);
    });
    this.sessions.forgetWorkspaces(workspaces.map((workspace) => workspace.id));
    this.forgetNavigation(workspaces.map((workspace) => workspace.id));
    for (const [id, terminal] of this.remoteTerminals)
      if (workspaces.some((workspace) => workspace.id === terminal.workspaceId)) {
        this.remoteTerminals.delete(id);
        this.resourceOwners.delete(id);
      }
    return this.storage.listProjects().find(({ project }) => project.id === binding.projectId)!;
  }

  async route(request: RuntimeRequest): Promise<{ handled: true; result: unknown } | undefined> {
    const params = request.params as Record<string, unknown>;
    const workspaceId = (
      typeof params.workspaceId === 'string'
        ? params.workspaceId
        : ((params.session as { workspaceId?: string } | undefined)?.workspaceId ??
          (typeof (params.threadId ?? params.parentThreadId) === 'string'
            ? this.threadWorkspace((params.threadId ?? params.parentThreadId) as ThreadId)
            : undefined))
    ) as WorkspaceId | undefined;
    const workspace = workspaceId && this.storage.getWorkspace(workspaceId);
    const host = workspace
      ? resolveWorkspaceBinding(this.storage, workspace.id).host
      : request.host;
    const affected = workspaceId
      ? [workspaceId]
      : host?.kind === 'ssh'
        ? this.storage
            .listProjects()
            .flatMap(({ workspaces }) =>
              workspaces
                .filter((entry) => this.ownsWorkspace(entry.id, host.connectionProfileId))
                .map((entry) => entry.id),
            )
        : [];
    const publish = (error: { code: string; message: string } | null) => {
      if (host?.kind !== 'ssh') return;
      for (const id of affected) {
        if (error) this.workspaceErrors.add(id);
        else this.workspaceErrors.delete(id);
        this.events.publish({
          type: 'ssh.workspace.status',
          workspaceId: id,
          connectionProfileId: host.connectionProfileId,
          error,
        });
      }
    };
    try {
      const result = await this.routeOwned(request);
      if (result && affected.some((id) => this.workspaceErrors.has(id))) publish(null);
      return result;
    } catch (reason) {
      const error = toRuntimeError(reason);
      if (/^(SSH|REMOTE)_/.test(error.code)) publish({ code: error.code, message: error.message });
      throw reason;
    }
  }

  private async routeOwned(
    request: RuntimeRequest,
  ): Promise<{ handled: true; result: unknown } | undefined> {
    if (request.method === 'files.preview.closeOwner') {
      const hosts = new Set(
        [...this.previews.values()]
          .filter((preview) => preview.ownerId === request.params.ownerId)
          .map((preview) => preview.profileId),
      );
      await Promise.all(
        [...hosts].map(async (id) => {
          const relay = await this.relay(id);
          await relay.request('files.preview.closeOwner', request.params);
        }),
      );
      for (const [id, preview] of this.previews)
        if (preview.ownerId === request.params.ownerId) {
          this.previews.delete(id);
          this.resourceOwners.delete(id);
        }
      return undefined;
    }
    if (request.method.startsWith('project.host.')) return undefined;
    const params = request.params as Record<string, unknown>;
    let binding: ProjectHostBinding | undefined;
    const workspaceId =
      typeof params.workspaceId === 'string'
        ? params.workspaceId
        : (params.session as { workspaceId?: string } | undefined)?.workspaceId;
    if (workspaceId) binding = resolveWorkspaceBinding(this.storage, workspaceId as WorkspaceId);
    if (!binding && typeof params.bindingId === 'string') {
      binding = this.storage.getProjectHostBinding(
        ProjectHostBindingIdSchema.parse(params.bindingId),
      );
      if (!binding)
        throw new HearthRuntimeError(
          'PROJECT_HOST_NOT_FOUND',
          'The selected Project host does not exist.',
        );
    }
    if (binding && typeof params.projectId === 'string' && params.projectId !== binding.projectId)
      throw new HearthRuntimeError(
        'WORKSPACE_HOST_MISMATCH',
        'The selected host belongs to a different Project.',
      );
    if (binding && request.host && JSON.stringify(binding.host) !== JSON.stringify(request.host))
      throw new HearthRuntimeError(
        'WORKSPACE_HOST_MISMATCH',
        'The requested host differs from the Workspace owner.',
      );
    const threadId = params.threadId ?? params.parentThreadId;
    if (!binding && typeof threadId === 'string') {
      const ownerWorkspace = this.threadWorkspace(threadId as ThreadId);
      if (ownerWorkspace) binding = resolveWorkspaceBinding(this.storage, ownerWorkspace);
    }
    const owner =
      typeof params.sessionId === 'string'
        ? this.resourceOwners.get(params.sessionId)
        : typeof params.resourceId === 'string'
          ? this.resourceOwners.get(params.resourceId)
          : undefined;
    const host =
      binding?.host ??
      request.host ??
      (owner ? { kind: 'ssh' as const, connectionProfileId: owner } : undefined);
    if (host?.kind !== 'ssh') return undefined;
    if (!isRemoteRelayMethod(request.method))
      throw new HearthRuntimeError(
        'REMOTE_METHOD_UNAVAILABLE',
        'This operation is unavailable on an SSH Workspace.',
      );
    const relay = await this.relay(host.connectionProfileId);
    if (
      ![
        'sshRelay.stop',
        'terminal.list',
        'terminal.getSnapshot',
        'terminal.close',
        'terminal.closeTab',
        'terminal.signal',
        'chat.turn.interrupt',
        'workspaceSession.get',
        'workspace.remove.inspect',
      ].includes(request.method)
    )
      this.requireCompatible(relay);
    if (request.method === 'chat.attachments.import')
      return { handled: true, result: await uploadRemoteAttachments(relay, request.params) };
    const forwarded = { ...params };
    if (request.method === 'script.run' && binding?.remoteProjectId) {
      const script = this.storage.getScript(request.params.scriptId);
      if (!script)
        throw new HearthRuntimeError('SCRIPT_NOT_FOUND', 'The Project command does not exist.');
      if (script.projectId !== binding.projectId)
        throw new HearthRuntimeError(
          'SCRIPT_WORKSPACE_MISMATCH',
          'The command does not belong to the selected Workspace.',
        );
      forwarded.definition = { ...script, projectId: binding.remoteProjectId };
    }
    if (binding?.remoteProjectId && typeof params.projectId === 'string')
      forwarded.projectId = binding.remoteProjectId;
    delete forwarded.bindingId;
    if (forwarded.runtimeInstanceId) forwarded.runtimeInstanceId = relay.hello?.incarnation;
    if (request.method === 'workspaceSession.update')
      forwarded.session = this.localTerminalTargets(params.session);
    if (request.method === 'terminal.create') forwarded.target = { kind: 'local' };
    // Re-validate after translation instead of exposing a raw transport request to services.
    const translated = RuntimeRequestSchema.parse({
      ...request,
      host: undefined,
      params: forwarded,
    });
    const navigationRead =
      request.method === 'workspaceSession.agentHistory'
        ? this.beginNavigationRead(host.connectionProfileId)
        : undefined;
    let result: unknown;
    try {
      result = await relay.request(translated.method, translated.params, {
        id:
          request.method === 'workspace.create'
            ? (request.params.operationId ?? request.id)
            : request.id,
        timeoutMs: ['provider.accounts.add', 'provider.accounts.reauthenticate'].includes(
          translated.method,
        )
          ? REMOTE_PROVIDER_LOGIN_TIMEOUT_MS
          : 120_000,
      });
      if (navigationRead) {
        const history = result as AgentHistoryResult;
        this.rememberThreadOwners(history.items, host.connectionProfileId);
        const newer = navigationRead.events.filter(
          (event) =>
            event.remoteSequence > history.sequence &&
            event.changes.some(
              (change) =>
                (change.operation === 'upsert'
                  ? change.summary.workspaceId
                  : change.workspaceId) === history.workspaceId,
            ),
        );
        // Renderer replay uses desktop envelopes, never the independent host counter.
        const watermark = this.events.watermark();
        result = {
          ...history,
          ...watermark,
          sequence: newer.reduce(
            (sequence, event) => Math.min(sequence, event.localSequence - 1),
            watermark.sequence,
          ),
        };
      }
    } finally {
      if (navigationRead) this.navigationReads.delete(navigationRead);
    }
    if (binding && request.method === 'workspace.create') {
      const created = result as {
        project: ProjectWithWorkspaces;
        workspace: unknown;
        warning: unknown;
      };
      const project = this.mirrorProject(binding, created.project);
      result = {
        ...created,
        project,
        workspace: this.mirrorWorkspace(binding, created.workspace),
      } as typeof result;
    } else if (binding && request.method === 'workspace.remove') {
      if (workspaceId) {
        this.storage.deleteWorkspace(workspaceId as WorkspaceId);
        this.sessions.forgetWorkspaces([workspaceId as WorkspaceId]);
        this.forgetNavigation([workspaceId as WorkspaceId]);
      }
      const removed = result as { projects: ProjectWithWorkspaces[] };
      const remote = removed.projects.find(
        (project) => project.project.id === binding!.remoteProjectId,
      );
      if (remote) this.mirrorProject(binding, remote);
      result = { ...removed, projects: this.storage.listProjects() } as typeof result;
    } else if (binding && request.method === 'workspace.update') {
      const workspace = this.mirrorWorkspace(binding, result);
      this.storage.updateWorkspaceDisplayName(workspace.id, workspace.displayName ?? '');
      result = workspace as typeof result;
    }
    this.observeResult(result, host.connectionProfileId);
    if (request.method === 'files.preview.open')
      this.previews.set((result as { resourceId: string }).resourceId, {
        profileId: host.connectionProfileId,
        workspaceId: request.params.workspaceId,
        ownerId: request.params.ownerId,
      });
    if (request.method === 'files.preview.close') {
      this.previews.delete(request.params.resourceId);
      this.resourceOwners.delete(request.params.resourceId);
    }
    if (request.method === 'sshRelay.stop') relay.close();
    return { handled: true, result: this.decorate(result, host.connectionProfileId) };
  }

  /** Reads authoritative archives once per bound host and maps repository metadata to this desktop. */
  async listArchived(local: () => ArchivedChat[]): Promise<ArchivedChatListResult> {
    const hostIds = new Set<SshConnectionProfileId>();
    for (const project of this.storage.listProjects())
      for (const binding of project.hostBindings ?? [])
        if (binding.host.kind === 'ssh') hostIds.add(binding.host.connectionProfileId);
    const localRows = local().filter(
      (row) => resolveWorkspaceBinding(this.storage, row.thread.workspaceId).host.kind === 'local',
    );
    const hosts = [...hostIds];
    const remote = await Promise.allSettled(
      hosts.map(async (hostId) => {
        const routed = await this.route({
          kind: 'request',
          id: randomUUID(),
          method: 'chat.archived.list',
          params: {},
          host: { kind: 'ssh', connectionProfileId: hostId },
        });
        if (!routed) throw new Error('The SSH archive list was not routed.');
        const { items: rows } = routed.result as ArchivedChatListResult;
        const projects = this.storage.listProjects();
        return rows.flatMap((row): ArchivedChat[] => {
          if (!this.ownsWorkspace(row.thread.workspaceId, hostId)) return [];
          const workspace = this.storage.getWorkspace(row.thread.workspaceId)!;
          const project = projects.find((entry) => entry.project.id === workspace.projectId)!;
          return [
            {
              ...row,
              projectId: project.project.id,
              projectName: project.project.name,
              workspaceName: workspace.displayName ?? workspace.branch ?? workspace.path,
            },
          ];
        });
      }),
    );
    // Remote mirrors are for ownership and offline recovery, never a second archive list source.
    const rows = [...localRows];
    const failures: ArchivedChatListResult['failures'] = [];
    remote.forEach((result, index) => {
      if (result.status === 'fulfilled') rows.push(...result.value);
      else {
        const error = toRuntimeError(result.reason);
        failures.push({
          connectionProfileId: hosts[index]!,
          code: error.code,
          message: error.message,
        });
      }
    });
    return {
      items: [...new Map(rows.map((row) => [row.thread.id, row])).values()],
      failures,
    };
  }

  /** Splits bulk deletion by durable ownership and removes mirrors only after host confirmation. */
  async deleteArchived(
    input: ArchivedChatDeleteInput,
    operationId: string,
    local: (input: ArchivedChatDeleteInput) => Promise<ArchivedChatDeleteResult>,
  ): Promise<ArchivedChatDeleteResult> {
    const localIds: ThreadId[] = [];
    const groups = new Map<SshConnectionProfileId, ThreadId[]>();
    const requested = [...new Set(input.threadIds)];
    for (const threadId of requested) {
      const workspaceId = this.threadWorkspace(threadId);
      const host = workspaceId
        ? resolveWorkspaceBinding(this.storage, workspaceId).host
        : undefined;
      if (host?.kind === 'ssh') {
        const ids = groups.get(host.connectionProfileId) ?? [];
        ids.push(threadId);
        groups.set(host.connectionProfileId, ids);
      } else localIds.push(threadId);
    }
    const results = await Promise.all([
      localIds.length
        ? local({ threadIds: localIds })
        : Promise.resolve({ deleted: [], failures: [] }),
      ...[...groups].map(async ([hostId, threadIds]): Promise<ArchivedChatDeleteResult> => {
        try {
          const routed = await this.route({
            kind: 'request',
            id: createHash('sha256')
              .update(JSON.stringify([operationId, hostId]))
              .digest('hex'),
            method: 'chat.archived.delete',
            params: { threadIds },
            host: { kind: 'ssh', connectionProfileId: hostId },
          });
          if (!routed) throw new Error('The SSH archive deletion was not routed.');
          const result = routed.result as ArchivedChatDeleteResult;
          const confirmed: ArchivedChatDeleteResult = { deleted: [], failures: [] };
          for (const threadId of threadIds) {
            if (!result.deleted.includes(threadId)) {
              confirmed.failures.push(
                result.failures.find((failure) => failure.threadId === threadId) ?? {
                  threadId,
                  message: 'The SSH host did not confirm deletion.',
                },
              );
              continue;
            }
            this.storage.deleteRemoteChatMirror(threadId, hostId);
            this.threadOwners.delete(threadId);
            this.agentSummaries.delete(`chat:${threadId}`);
            confirmed.deleted.push(threadId);
          }
          return confirmed;
        } catch (error) {
          const message = toRuntimeError(error).message;
          return { deleted: [], failures: threadIds.map((threadId) => ({ threadId, message })) };
        }
      }),
    ]);
    const deleted = new Set(results.flatMap((result) => result.deleted));
    const failures = new Map(
      results.flatMap((result) => result.failures).map((failure) => [failure.threadId, failure]),
    );
    return {
      deleted: requested.filter((threadId) => deleted.has(threadId)),
      failures: requested.flatMap((threadId) =>
        failures.has(threadId) ? [failures.get(threadId)!] : [],
      ),
    };
  }

  async threadStates(
    input: ChatThreadStatesInput,
    local: (ids: ThreadId[]) => ChatThread[],
  ): Promise<ChatThread[]> {
    const localIds: ThreadId[] = [];
    const groups = new Map<SshConnectionProfileId, ThreadId[]>();
    for (const id of input.threadIds) {
      const workspaceId = this.threadWorkspace(id);
      const host = workspaceId
        ? resolveWorkspaceBinding(this.storage, workspaceId).host
        : undefined;
      if (host?.kind === 'ssh') {
        const ids = groups.get(host.connectionProfileId) ?? [];
        ids.push(id);
        groups.set(host.connectionProfileId, ids);
      } else localIds.push(id);
    }
    const remote = await Promise.all(
      [...groups].map(async ([id, threadIds]) => {
        const relay = await this.relay(id);
        const threads = await relay.request('chat.thread.states', { threadIds });
        this.observeResult(threads, id);
        return threads;
      }),
    );
    return [...local(localIds), ...remote.flat()];
  }

  summaries(): WorkspaceAgentSummary[] {
    return [...this.agentSummaries.values()];
  }
  terminals(): TerminalSession[] {
    return [...this.remoteTerminals.values()];
  }

  close(): void {
    this.closed = true;
    for (const promise of this.relays.values())
      void promise.then(
        (relay) => relay.close(),
        () => undefined,
      );
    this.relays.clear();
    this.resourceOwners.clear();
    this.threadOwners.clear();
    this.agentSummaries.clear();
    this.navigationReads.clear();
  }

  private async relay(id: SshConnectionProfileId): Promise<RemoteRpcClient> {
    if (this.closed)
      throw new HearthRuntimeError('RUNTIME_CLOSED', 'SSH Workspace routing is closed.');
    const existing = this.relays.get(id);
    if (existing) {
      const client = await existing;
      if (!client.isClosed) return client;
      this.relays.delete(id);
    }
    const operation = (async () => {
      await this.connections.connect(id);
      const client = await this.installer.attach(this.connections.requireTransport(id));
      if (this.closed) {
        client.close();
        throw new Error('SSH Workspace routing closed.');
      }
      client.onEvent((envelope) => {
        this.observeEvent(envelope.event, id, envelope.sequence);
        this.storage.saveRemoteEventCursor(id, envelope.runtimeInstanceId, envelope.sequence);
      });
      void this.refreshNavigation(client, id).catch(() => undefined);
      this.refreshScriptRuns(client, id);
      client.resumeEvents(this.storage.getRemoteEventCursor(id), () => {
        if (this.closed || client.isClosed) return;
        // A journal gap loses both active projections and inactive history changes.
        void this.refreshNavigation(client, id).catch(() => undefined);
        this.refreshScriptRuns(client, id);
        const changes: AgentNavigationChange[] = [];
        for (const project of this.storage.listProjects())
          for (const workspace of project.workspaces)
            if (this.ownsWorkspace(workspace.id, id)) {
              changes.push({
                operation: 'invalidate',
                workspaceId: workspace.id,
                version: 0,
                refreshChats: true,
              });
              void client.request('workspaceSession.get', { workspaceId: workspace.id }).then(
                (session) => {
                  if (!this.closed && !client.isClosed && this.ownsWorkspace(workspace.id, id))
                    this.observeResult(session, id);
                },
                () => undefined,
              );
            }
        if (changes.length)
          this.events.publish({
            type: 'agent.navigation.changed',
            eventId: randomUUID(),
            createdAt: new Date().toISOString(),
            changes,
          });
      });
      client.onClose(() => {
        if (this.relays.get(id) === operation) this.relays.delete(id);
        for (const [key, session] of this.remoteTerminals)
          if (
            session.target.kind === 'ssh' &&
            session.target.connectionProfileId === id &&
            session.state === 'running'
          ) {
            const unverifiable = { ...session, remoteVerdict: 'unverifiable' as const };
            this.remoteTerminals.set(key, unverifiable);
            if (!this.closed)
              this.events.publish({
                type: 'terminal.sessionChanged',
                eventId: randomUUID(),
                createdAt: new Date().toISOString(),
                session: unverifiable,
              });
          }
      });
      return client;
    })();
    this.relays.set(id, operation);
    try {
      return await operation;
    } catch (error) {
      if (this.relays.get(id) === operation) this.relays.delete(id);
      throw error;
    }
  }

  private mirrorProject(
    binding: ProjectHostBinding,
    remote: ProjectWithWorkspaces,
  ): ProjectWithWorkspaces {
    if (binding.host.kind === 'ssh') {
      const id = binding.host.connectionProfileId;
      void this.relay(id)
        .then((relay) => this.refreshNavigation(relay, id))
        .catch(() => undefined);
      void this.relay(id).then(
        (relay) => this.refreshScriptRuns(relay, id),
        () => undefined,
      );
    }
    this.storage.projectHostTransaction(() =>
      this.storage.syncWorkspaces(
        binding.projectId,
        remote.workspaces.map((workspace) => this.mirrorWorkspace(binding, workspace)),
        binding.id,
      ),
    );
    return this.storage.listProjects().find(({ project }) => project.id === binding.projectId)!;
  }
  private requireCompatible(relay: RemoteRpcClient): void {
    if (!relay.buildCompatible)
      throw new HearthRuntimeError(
        'REMOTE_RELAY_UPGRADE_REQUIRED',
        'End this host’s remote sessions before upgrading its SSH relay.',
      );
  }
  private mirrorWorkspace(binding: ProjectHostBinding, value: unknown) {
    return WorkspaceSchema.parse({
      ...WorkspaceSchema.parse(value),
      projectId: binding.projectId,
      bindingId: binding.id,
    });
  }
  private observeEvent(event: RuntimeEvent, id: SshConnectionProfileId, remoteSequence = 0): void {
    if (this.closed) return;
    if (event.type === 'agent.navigation.changed') {
      const changes = event.changes.filter((change) =>
        this.ownsWorkspace(
          change.operation === 'upsert' ? change.summary.workspaceId : change.workspaceId,
          id,
        ),
      );
      for (const change of changes) {
        if (change.operation === 'upsert') {
          this.rememberThreadOwners([change.summary], id);
          const key = agentNavigationKey(change.summary);
          if (change.active) this.agentSummaries.set(key, change.summary);
          else this.agentSummaries.delete(key);
        } else if (change.operation === 'remove') this.agentSummaries.delete(change.key);
      }
      if (changes.length) this.publishNavigation({ ...event, changes }, id, remoteSequence);
      return;
    }
    if (event.type === 'provider.changed') {
      this.events.publish({ ...event, host: { kind: 'ssh', connectionProfileId: id } });
      return;
    }
    if (event.type === 'script.runs.changed') {
      this.scriptRunRevisions.set(id, (this.scriptRunRevisions.get(id) ?? 0) + 1);
      this.events.publish({
        ...event,
        host: { kind: 'ssh', connectionProfileId: id },
        runs: event.runs
          .filter((run) => this.ownsWorkspace(run.workspaceId, id))
          .map((run) => this.decorate(run, id)) as typeof event.runs,
      });
      return;
    }
    if (event.type.startsWith('provider.')) return;
    const value = event as unknown as Record<string, unknown>;
    const workspaceId =
      typeof value.workspaceId === 'string'
        ? value.workspaceId
        : (value.session as { workspaceId?: string } | undefined)?.workspaceId;
    if (workspaceId && !this.ownsWorkspace(workspaceId, id)) return;
    if (
      !workspaceId &&
      (typeof value.sessionId !== 'string' || this.resourceOwners.get(value.sessionId) !== id)
    )
      return;
    this.observeResult(value, id);
    this.events.publish(this.decorate(event, id) as RuntimeEvent);
  }
  private adoptSummaries(
    items: WorkspaceAgentSummary[],
    id: SshConnectionProfileId,
    remoteSequence: number,
  ): void {
    if (this.closed) return;
    const changes: Extract<RuntimeEvent, { type: 'agent.navigation.changed' }>['changes'] = [];
    for (const [key, summary] of this.agentSummaries)
      if (this.ownsWorkspace(summary.workspaceId, id)) {
        this.agentSummaries.delete(key);
        changes.push({ operation: 'remove', key, workspaceId: summary.workspaceId });
      }
    for (const summary of items)
      if (this.ownsWorkspace(summary.workspaceId, id)) {
        this.rememberThreadOwners([summary], id);
        this.agentSummaries.set(agentNavigationKey(summary), summary);
        changes.push({ operation: 'upsert', summary, active: true });
      }
    if (changes.length)
      this.publishNavigation(
        {
          type: 'agent.navigation.changed',
          eventId: randomUUID(),
          createdAt: new Date().toISOString(),
          changes,
        },
        id,
        remoteSequence,
      );
  }
  private beginNavigationRead(hostId: SshConnectionProfileId): NavigationRead {
    const read: NavigationRead = { hostId, events: [] };
    this.navigationReads.add(read);
    return read;
  }
  private publishNavigation(
    event: Extract<RuntimeEvent, { type: 'agent.navigation.changed' }>,
    id: SshConnectionProfileId,
    remoteSequence: number,
  ): void {
    const envelope = this.events.publish(event);
    for (const read of this.navigationReads)
      if (read.hostId === id)
        read.events.push({
          remoteSequence,
          localSequence: envelope.sequence,
          changes: event.changes,
        });
  }
  /** Merge replay received during the read before publishing a replacement active snapshot. */
  private async refreshNavigation(
    relay: RemoteRpcClient,
    id: SshConnectionProfileId,
  ): Promise<void> {
    const read = this.beginNavigationRead(id);
    try {
      const snapshot = await relay.request('workspaceSession.agentSnapshot', {});
      if (this.closed || relay.isClosed) return;
      const items = new Map(
        snapshot.items.map((summary) => [agentNavigationKey(summary), summary]),
      );
      let sequence = snapshot.sequence;
      for (const event of read.events) {
        if (event.remoteSequence <= snapshot.sequence) continue;
        sequence = Math.max(sequence, event.remoteSequence);
        for (const change of event.changes) {
          if (change.operation === 'upsert') {
            const key = agentNavigationKey(change.summary);
            if (change.active) items.set(key, change.summary);
            else items.delete(key);
          } else if (change.operation === 'remove') items.delete(change.key);
        }
      }
      this.adoptSummaries([...items.values()], id, sequence);
    } finally {
      this.navigationReads.delete(read);
    }
  }
  private rememberThreadOwners(items: WorkspaceAgentSummary[], id: SshConnectionProfileId): void {
    for (const summary of items)
      if (summary.kind === 'chat' && this.ownsWorkspace(summary.workspaceId, id))
        this.threadOwners.set(summary.threadId, summary.workspaceId);
  }
  private forgetNavigation(workspaceIds: WorkspaceId[]): void {
    const removed = new Set(workspaceIds);
    for (const [threadId, workspaceId] of this.threadOwners)
      if (removed.has(workspaceId)) this.threadOwners.delete(threadId);
    for (const [key, summary] of this.agentSummaries)
      if (removed.has(summary.workspaceId)) this.agentSummaries.delete(key);
  }
  private ownsWorkspace(workspaceId: string, id: SshConnectionProfileId): boolean {
    const workspace = this.storage.getWorkspace(workspaceId as WorkspaceId);
    if (!workspace) return false;
    const host = resolveWorkspaceBinding(this.storage, workspace.id).host;
    return host.kind === 'ssh' && host.connectionProfileId === id;
  }
  /** History and session tabs retain ownership before this client fetches a full Thread. */
  private threadWorkspace(threadId: ThreadId): WorkspaceId | undefined {
    return (
      this.storage.getChatThread(threadId)?.workspaceId ??
      this.threadOwners.get(threadId) ??
      this.storage
        .listWorkspaceSessions()
        .find((session) =>
          session.tabs.some((tab) => tab.kind === 'chat' && tab.threadId === threadId),
        )?.workspaceId
    );
  }
  private refreshScriptRuns(relay: RemoteRpcClient, id: SshConnectionProfileId): void {
    const revision = this.scriptRunRevisions.get(id) ?? 0;
    void relay.request('script.runs.list', {}).then(
      (runs) => {
        if (revision === (this.scriptRunRevisions.get(id) ?? 0))
          this.observeEvent(
            {
              type: 'script.runs.changed',
              eventId: randomUUID(),
              createdAt: new Date().toISOString(),
              runs,
            },
            id,
          );
      },
      () => undefined,
    );
  }
  private observeResult(value: unknown, id: SshConnectionProfileId): void {
    if (value instanceof Uint8Array) return;
    if (!value || typeof value !== 'object') return;
    if (Array.isArray(value)) {
      for (const child of value) this.observeResult(child, id);
      return;
    }
    const object = value as Record<string, unknown>;
    if (typeof object.resourceId === 'string') this.resourceOwners.set(object.resourceId, id);
    if (
      typeof object.workspaceId === 'string' &&
      Array.isArray(object.tabs) &&
      this.ownsWorkspace(object.workspaceId, id)
    ) {
      const session = WorkspaceSessionSchema.parse(this.decorate(object, id));
      this.storage.saveWorkspaceSessions([session]);
      this.sessions.adoptPersistedWorkspace(session);
    }
    const parsed = ChatThreadSchema.safeParse(value);
    if (
      parsed.success &&
      parsed.data.workspaceId &&
      this.ownsWorkspace(parsed.data.workspaceId, id)
    ) {
      if (this.storage.getChatThread(parsed.data.id)) this.storage.saveChatThread(parsed.data);
      else this.storage.createChatThread(parsed.data);
    }
    const terminal = TerminalSessionSchema.safeParse(value);
    if (terminal.success && terminal.data.workspaceId) {
      this.resourceOwners.set(terminal.data.id, id);
      this.remoteTerminals.set(
        terminal.data.id,
        this.decorate(terminal.data, id) as TerminalSession,
      );
    }
    for (const child of Object.values(object))
      if (child && typeof child === 'object') this.observeResult(child, id);
  }
  private decorate(value: unknown, id: SshConnectionProfileId): unknown {
    if (value instanceof Uint8Array) return value;
    if (Array.isArray(value)) return value.map((child) => this.decorate(child, id));
    if (!value || typeof value !== 'object') return value;
    const object = Object.fromEntries(
      Object.entries(value).map(([key, child]) => [key, this.decorate(child, id)]),
    );
    if (typeof object.runtimeInstanceId === 'string')
      object.runtimeInstanceId = this.runtimeInstanceId;
    if (typeof object.scriptId === 'string' && typeof object.workspaceId === 'string') {
      const workspace = this.storage.getWorkspace(object.workspaceId as WorkspaceId);
      if (workspace && this.ownsWorkspace(workspace.id, id)) object.projectId = workspace.projectId;
    }
    if (
      object.target &&
      typeof object.target === 'object' &&
      (object.target as { kind: string }).kind === 'local'
    )
      object.target = { kind: 'ssh', connectionProfileId: id };
    if (object.target && typeof object.paneId === 'string' && typeof object.state === 'string')
      object.remoteVerdict = object.state === 'exited' ? 'exited' : 'live';
    return object;
  }
  private localTerminalTargets(value: unknown): unknown {
    if (value instanceof Uint8Array) return value;
    if (Array.isArray(value)) return value.map((child) => this.localTerminalTargets(child));
    if (!value || typeof value !== 'object') return value;
    const object = Object.fromEntries(
      Object.entries(value).map(([key, child]) => [key, this.localTerminalTargets(child)]),
    );
    if (
      object.target &&
      typeof object.target === 'object' &&
      (object.target as { kind: string }).kind === 'ssh'
    )
      object.target = { kind: 'local' };
    return object;
  }
}
