import {
  type AgentNavigationSnapshot,
  type RuntimeEvent,
  type RuntimeEventEnvelope,
} from '@hearth/contracts';
import { createWorkspaceSession } from '../../core/src/workspace.ts';
import assert from 'node:assert/strict';
import test from 'node:test';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import {
  RemoteProjectAddInputSchema,
  ProjectIdSchema,
  ProjectHostBindingIdSchema,
  SshTargetSchema,
  WorkspaceIdSchema,
  RuntimeInstanceIdSchema,
  RuntimeRequestSchema,
  ChatThreadSchema,
  WorkspaceAgentSummarySchema,
} from '@hearth/contracts';
import { RemoteWorkspaces } from './remote-workspaces.ts';
import { RuntimeEventBus } from './event-bus.ts';
import { HearthRuntimeError } from './errors.ts';
import type { SessionSnapshotStore } from './session-store.ts';
import type { SshConnectionManager } from './ssh-connection-manager.ts';
import type { RemoteRelayInstaller } from './remote-relay-installer.ts';
import { RuntimeStorage } from './storage.ts';
import { resolveWorkspaceHost, assertLocalWorkspace } from './workspace-execution.ts';
import { SshTargetManager } from './ssh-target-manager.ts';

function remoteGatewayFixture(
  respond: (method: string, params: any) => Promise<unknown> = async () => [],
  snapshot: () => Promise<AgentNavigationSnapshot> = async () => ({
    runtimeInstanceId: 'host-runtime',
    sequence: 0,
    items: [],
  }),
) {
  const storage = new RuntimeStorage(':memory:');
  const { binding, target } = seed(storage);
  storage.saveProjectHostBinding({
    ...binding,
    remoteProjectId: ProjectIdSchema.parse('host-project'),
  });
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('routing-test'));
  const observed: RuntimeEvent[] = [];
  const envelopes: RuntimeEventEnvelope[] = [];
  events.on(({ event }) => observed.push(event));
  events.on((envelope) => envelopes.push(envelope));
  const requests: Array<{ method: string; params: any; options: any }> = [];
  let receive!: (event: RuntimeEventEnvelope) => void;
  let onGap!: () => void;
  let onRelayClose: () => void = () => undefined;
  const relay = {
    isClosed: false,
    buildCompatible: true,
    request: async (method: string, params: unknown, options: unknown) => {
      requests.push({ method, params, options });
      if (method === 'workspaceSession.agentSnapshot') return snapshot();
      if (method === 'script.runs.list') return [];
      return respond(method, params);
    },
    onEvent: (listener: typeof receive) => {
      receive = listener;
    },
    resumeEvents: (_cursor: unknown, listener: () => void) => {
      onGap = listener;
    },
    onClose: (listener: () => void) => {
      onRelayClose = listener;
    },
    close: (): void => undefined,
  };
  const installer = { attach: async () => relay };
  const gateway = new RemoteWorkspaces(
    storage,
    events,
    {
      adoptPersistedWorkspace: () => undefined,
      listDirtyDrafts: () => [],
      forgetWorkspaces: () => undefined,
    } as unknown as SessionSnapshotStore,
    {
      label: () => 'Test host',
      connect: async () => undefined,
      requireTransport: () => ({}),
    } as unknown as SshConnectionManager,
    installer as unknown as RemoteRelayInstaller,
    RuntimeInstanceIdSchema.parse('routing-test'),
  );
  return {
    storage,
    gateway,
    relay,
    installer,
    observed,
    envelopes,
    requests,
    binding,
    target,
    gap() {
      onGap();
    },
    disconnect() {
      relay.isClosed = true;
      onRelayClose();
    },
    emit(event: RuntimeEvent, sequence = 1) {
      receive({
        kind: 'event',
        runtimeInstanceId: RuntimeInstanceIdSchema.parse('host-runtime'),
        sequence,
        event,
      });
    },
    close() {
      gateway.close();
      events.close();
      storage.close();
    },
  };
}

test('external file access and preview capabilities stay on their SSH host until released', async () => {
  const accessId = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa';
  const resourceId = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb';
  let failCleanup = false;
  let cleanupAttempts = 0;
  const fixture = remoteGatewayFixture(async (method) => {
    if (method === 'files.preview.closeOwner') {
      cleanupAttempts += 1;
      if (failCleanup) throw new Error('SSH unavailable');
      return null;
    }
    if (method === 'files.external.open') return { accessId, absolutePath: '/tmp/remote-only.png' };
    if (method === 'files.external.preview')
      return { resourceId, version: 'remote-version', size: 8, mimeType: 'image/png' };
    if (method === 'files.preview.read') return new Uint8Array([1, 2, 3]);
    if (method === 'files.external.inspect')
      return [{ path: '/tmp/remote-only.png', pathKind: 'file' }];
    return null;
  });
  const route = (method: string, params: unknown) =>
    fixture.gateway.route(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: crypto.randomUUID(),
        method,
        params,
      }),
    );
  const open = () =>
    route('files.external.open', {
      workspaceId: remoteId,
      absolutePath: '/tmp/remote-only.png',
      ownerId: 'window-1',
      canonicalize: true,
    });
  try {
    assert.deepEqual(
      (
        await route('files.external.inspect', {
          workspaceId: remoteId,
          paths: ['/tmp/remote-only.png'],
        })
      )?.result,
      [{ path: '/tmp/remote-only.png', pathKind: 'file' }],
    );
    await open();
    await assert.rejects(route('files.external.close', { accessId, ownerId: 'other-window' }), {
      code: 'FILE_ACCESS_EXPIRED',
    });
    assert.equal(
      (await route('files.external.preview', { accessId, ownerId: 'window-1' }))?.handled,
      true,
    );
    assert.deepEqual(
      (
        await route('files.preview.read', {
          resourceId,
          version: 'remote-version',
          offset: 0,
          length: 3,
          ownerId: 'window-1',
        })
      )?.result,
      new Uint8Array([1, 2, 3]),
    );
    await assert.rejects(route('files.external.target', { accessId, ownerId: 'window-1' }), {
      code: 'REMOTE_NATIVE_FILE_UNAVAILABLE',
    });
    await route('files.external.close', { accessId, ownerId: 'window-1' });
    assert.equal(
      await route('files.external.preview', { accessId, ownerId: 'window-1' }),
      undefined,
    );
    assert.equal(
      await route('files.preview.close', { resourceId, ownerId: 'window-1' }),
      undefined,
    );

    // Even an access that never created a preview must be released with its window.
    await open();
    await route('files.preview.closeOwner', { ownerId: 'window-1' });
    assert.ok(fixture.requests.some(({ method }) => method === 'files.preview.closeOwner'));
    assert.equal(
      await route('files.external.preview', { accessId, ownerId: 'window-1' }),
      undefined,
    );
    await open();
    failCleanup = true;
    cleanupAttempts = 0;
    await route('files.preview.closeOwner', { ownerId: 'window-1' });
    assert.equal(cleanupAttempts, 1);
    failCleanup = false;
    await route('files.external.inspect', {
      workspaceId: remoteId,
      paths: ['/tmp/remote-only.png'],
    });
    assert.equal(
      cleanupAttempts,
      2,
      'window cleanup is retried when the SSH host becomes available',
    );
  } finally {
    fixture.close();
  }
});

test('an older concurrent cleanup cannot discard a newer window cleanup retry', async () => {
  const cleanup = Array.from({ length: 3 }, () => Promise.withResolvers<null>());
  const started = Array.from({ length: 3 }, () => Promise.withResolvers<void>());
  const owners: string[] = [];
  const fixture = remoteGatewayFixture(async (method, params) => {
    if (method === 'files.external.open')
      return { accessId: crypto.randomUUID(), absolutePath: '/tmp/remote-only.png' };
    if (method === 'files.preview.closeOwner') {
      const attempt = owners.push(params.ownerId) - 1;
      started[attempt]?.resolve();
      return cleanup[attempt]?.promise ?? null;
    }
    return null;
  });
  const route = (method: string, params: unknown) =>
    fixture.gateway.route(
      RuntimeRequestSchema.parse({ kind: 'request', id: crypto.randomUUID(), method, params }),
    );
  const inspect = () =>
    route('files.external.inspect', { workspaceId: remoteId, paths: ['/tmp/remote-only.png'] });
  try {
    for (const ownerId of ['window-1', 'window-2'])
      await route('files.external.open', {
        workspaceId: remoteId,
        absolutePath: '/tmp/remote-only.png',
        ownerId,
        canonicalize: true,
      });
    const first = route('files.preview.closeOwner', { ownerId: 'window-1' });
    await started[0]!.promise;
    const concurrent = inspect();
    await started[1]!.promise;
    cleanup[0]!.resolve(null);
    await first;

    // The first flush emptied the old set; this window now owns a new set on the same host.
    const second = route('files.preview.closeOwner', { ownerId: 'window-2' });
    await started[2]!.promise;
    cleanup[1]!.resolve(null);
    await concurrent;
    cleanup[2]!.reject(new HearthRuntimeError('REMOTE_BUSY', 'Cleanup temporarily failed.'));
    await second;

    await inspect();
    assert.deepEqual(owners, ['window-1', 'window-1', 'window-2', 'window-2']);
    await inspect();
    assert.equal(owners.length, 4, 'successful cleanup is removed from the retry queue');
  } finally {
    for (const pending of cleanup) pending.resolve(null);
    fixture.close();
  }
});

const now = '2026-01-01T00:00:00.000Z';
const projectId = ProjectIdSchema.parse('project');
const localId = WorkspaceIdSchema.parse('local-workspace');
const remoteId = WorkspaceIdSchema.parse('remote-workspace');
const root = '/shared/repository';

function remoteSummary(threadId = 'history-thread', activity = 'idle') {
  return WorkspaceAgentSummarySchema.parse({
    kind: 'chat',
    threadId,
    workspaceId: remoteId,
    tabId: null,
    title: threadId,
    activity,
    providerKind: 'codex',
    providerInstanceId: 'codex',
    createdAt: now,
    updatedAt: now,
    sortAt: now,
    lastResponseAt: null,
    completionId: null,
    sequence: 1,
  });
}

async function attachGateway(fixture: ReturnType<typeof remoteGatewayFixture>) {
  await fixture.gateway.route(
    RuntimeRequestSchema.parse({
      kind: 'request',
      id: 'attach',
      method: 'provider.list',
      params: {},
      host: fixture.binding.host,
    }),
  );
}

function seed(storage: RuntimeStorage) {
  storage.saveProject({
    id: projectId,
    name: 'Project',
    rootPath: root,
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  });
  const workspace = {
    id: localId,
    projectId,
    path: root,
    branch: 'main',
    head: null,
    isMainWorktree: true,
    availability: 'available' as const,
  };
  storage.syncWorkspaces(projectId, [workspace]);
  const target = SshTargetSchema.parse({
    id: 'host',
    label: 'Host',
    source: 'manual',
    host: 'example.test',
    username: 'developer',
    port: 22,
    createdAt: now,
    updatedAt: now,
  });
  storage.saveSshTarget(target);
  const binding = storage.saveProjectHostBinding({
    id: ProjectHostBindingIdSchema.parse('remote-binding'),
    projectId,
    host: { kind: 'ssh', connectionProfileId: target.id },
    rootPath: root,
    workRootPath: null,
    vcs: 'git',
    state: 'ready',
    pathFlavor: 'posix',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(
    projectId,
    [{ ...workspace, id: remoteId, bindingId: binding.id }],
    binding.id,
  );
  return { binding, target };
}

test('SSH request failures report the owning Workspace without falling back to local execution', async () => {
  const storage = new RuntimeStorage(':memory:');
  const instanceId = RuntimeInstanceIdSchema.parse('test-runtime');
  const events = new RuntimeEventBus(instanceId);
  let gateway: RemoteWorkspaces | undefined;
  try {
    const { target } = seed(storage);
    const statuses: unknown[] = [];
    events.on(({ event }) => {
      if (event.type === 'ssh.workspace.status') statuses.push(event);
    });
    gateway = new RemoteWorkspaces(
      storage,
      events,
      {} as SessionSnapshotStore,
      {
        connect: async () => {
          throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'SSH closed during authentication.');
        },
      } as unknown as SshConnectionManager,
      {} as RemoteRelayInstaller,
      instanceId,
    );
    await assert.rejects(
      gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'update',
          method: 'workspaceSession.get',
          params: { workspaceId: remoteId },
        }),
      ),
      { code: 'SSH_CONNECTION_LOST' },
    );
    assert.deepEqual(statuses[0], {
      type: 'ssh.workspace.status',
      workspaceId: remoteId,
      connectionProfileId: target.id,
      checking: true,
      error: null,
    });
    assert.deepEqual(statuses.at(-1), {
      type: 'ssh.workspace.status',
      workspaceId: remoteId,
      connectionProfileId: target.id,
      error: { code: 'SSH_CONNECTION_LOST', message: 'SSH closed during authentication.' },
    });
    const statusCount = statuses.length;
    assert.equal(
      await gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'local',
          method: 'workspaceSession.get',
          params: { workspaceId: localId },
        }),
      ),
      undefined,
    );
    assert.equal(statuses.length, statusCount);
  } finally {
    gateway?.close();
    events.close();
    storage.close();
  }
});

test('identical paths remain independent across hosts and local refresh preserves remote observations', () => {
  const storage = new RuntimeStorage(':memory:');
  try {
    const { binding } = seed(storage);
    assert.equal(storage.findWorkspaceByPath(root)?.id, localId);
    assert.equal(storage.findWorkspaceByPath(root, binding.host)?.id, remoteId);
    storage.syncWorkspaces(projectId, []);
    assert.equal(storage.getWorkspace(localId)?.availability, 'unavailable');
    assert.equal(storage.getWorkspace(remoteId)?.availability, 'available');
    assert.deepEqual(resolveWorkspaceHost(storage, remoteId), binding.host);
    assert.throws(() => assertLocalWorkspace(storage, remoteId), {
      code: 'REMOTE_EXECUTION_REQUIRED',
    });
    assert.throws(() => resolveWorkspaceHost(storage, WorkspaceIdSchema.parse('missing')), {
      code: 'WORKSPACE_NOT_FOUND',
    });
  } finally {
    storage.close();
  }
});

test('bindings reject cross-host updates and cannot be removed with associated workspaces', () => {
  const storage = new RuntimeStorage(':memory:');
  try {
    const { binding, target } = seed(storage);
    assert.throws(() => storage.saveProjectHostBinding({ ...binding, host: { kind: 'local' } }), {
      code: 'PROJECT_HOST_MISMATCH',
    });
    assert.throws(() => storage.deleteProjectHostBinding(binding.id), {
      code: 'PROJECT_HOST_REMOVE_BLOCKED',
    });
    assert.throws(() => new SshTargetManager(storage).remove(target.id), {
      code: 'SSH_TARGET_REMOVE_BLOCKED',
    });
    assert.throws(() => storage.syncWorkspaces(projectId, [storage.getWorkspace(remoteId)!]), {
      code: 'WORKSPACE_HOST_MISMATCH',
    });
    assert.equal(storage.getWorkspace(localId)?.availability, 'available');
    storage.deleteWorkspace(remoteId);
    assert.equal(storage.deleteProjectHostBinding(binding.id), true);
    assert.equal(new SshTargetManager(storage).remove(target.id), true);
    assert.equal(storage.deleteProject(projectId), true);
    assert.equal(storage.getWorkspace(localId), undefined);
  } finally {
    storage.close();
  }
});

test('version 11 migration preserves workspace session references, identities, and foreign keys', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-host-migration-'));
  const path = join(directory, 'runtime.sqlite');
  try {
    const storage = new RuntimeStorage(path);
    seed(storage);
    storage.deleteWorkspace(remoteId);
    const session = createWorkspaceSession(localId);
    storage.saveWorkspaceSessions([session]);
    storage.close();
    const database = new DatabaseSync(path);
    database.exec(`PRAGMA foreign_keys = OFF;
      BEGIN;
      CREATE TABLE workspaces_v11(id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
        path TEXT NOT NULL UNIQUE, branch TEXT, head TEXT, is_main_worktree INTEGER NOT NULL, availability TEXT NOT NULL, display_name TEXT);
      INSERT INTO workspaces_v11 SELECT id, project_id, path, branch, head, is_main_worktree, availability, display_name FROM workspaces;
      DROP TABLE workspaces;
      ALTER TABLE workspaces_v11 RENAME TO workspaces;
      DROP TABLE project_host_bindings;
      DROP TABLE remote_event_cursors;
      DELETE FROM schema_migrations WHERE version = 12;
      COMMIT;`);
    database.close();
    const reopened = new RuntimeStorage(path);
    try {
      assert.equal(reopened.getWorkspace(localId)?.bindingId, `local:${projectId}`);
      assert.deepEqual(reopened.getWorkspaceSession(localId), session);
      assert.deepEqual(resolveWorkspaceHost(reopened, localId), { kind: 'local' });
      assert.equal(reopened.deleteProject(projectId), true);
      assert.equal(reopened.getWorkspaceSession(localId), undefined);
    } finally {
      reopened.close();
    }
    const inspected = new DatabaseSync(path);
    assert.deepEqual(inspected.prepare('PRAGMA foreign_key_check').all(), []);
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

function archivedThread(id: string, workspaceId = remoteId) {
  return ChatThreadSchema.parse({
    id,
    workspaceId,
    title: id,
    providerInstanceId: null,
    modelId: null,
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    configurationLocked: false,
    messageCount: 0,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    archivedAt: now,
    createdAt: now,
    updatedAt: now,
  });
}

test('bulk archive deletion separates hosts, preserves failed mirrors and uses stable host receipts', async () => {
  const fixture = remoteGatewayFixture(async (method, params) => {
    if (method !== 'chat.archived.delete') return [];
    if (params.threadIds.includes('offline-thread'))
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'Host unavailable.');
    return {
      deleted: ['deleted-thread'],
      failures: [{ threadId: 'rejected-thread', message: 'Archive busy.' }],
    };
  });
  try {
    const secondTarget = { ...fixture.target, id: 'second-host' as typeof fixture.target.id };
    fixture.storage.saveSshTarget(secondTarget);
    const secondBinding = fixture.storage.saveProjectHostBinding({
      ...fixture.binding,
      id: ProjectHostBindingIdSchema.parse('second-binding'),
      host: { kind: 'ssh', connectionProfileId: secondTarget.id },
    });
    const secondWorkspace = {
      ...fixture.storage.getWorkspace(remoteId)!,
      id: WorkspaceIdSchema.parse('second-workspace'),
      bindingId: secondBinding.id,
    };
    fixture.storage.syncWorkspaces(projectId, [secondWorkspace], secondBinding.id);
    for (const thread of [
      archivedThread('deleted-thread'),
      archivedThread('rejected-thread'),
      archivedThread('offline-thread', secondWorkspace.id),
      archivedThread('local-thread', localId),
    ])
      fixture.storage.createChatThread(thread);
    const localCalls: string[][] = [];
    const local = async (input: { threadIds: any[] }) => {
      localCalls.push(input.threadIds);
      for (const id of input.threadIds) fixture.storage.deleteArchivedChat(id);
      return { deleted: input.threadIds, failures: [] };
    };
    const input = {
      threadIds: [
        'local-thread',
        'deleted-thread',
        'rejected-thread',
        'offline-thread',
        'deleted-thread',
      ] as any[],
    };
    const result = await fixture.gateway.deleteArchived(input, 'bulk-operation', local);
    assert.deepEqual(localCalls, [['local-thread']]);
    assert.deepEqual(result, {
      deleted: ['local-thread', 'deleted-thread'],
      failures: [
        { threadId: 'rejected-thread', message: 'Archive busy.' },
        { threadId: 'offline-thread', message: 'Host unavailable.' },
      ],
    });
    assert.equal(fixture.storage.getChatThread('deleted-thread' as any), undefined);
    assert.ok(fixture.storage.getChatThread('rejected-thread' as any));
    assert.ok(fixture.storage.getChatThread('offline-thread' as any));
    const first = fixture.requests.filter((request) => request.method === 'chat.archived.delete');
    assert.deepEqual(
      first.map((request) => request.params.threadIds),
      [['deleted-thread', 'rejected-thread'], ['offline-thread']],
    );
    assert.notEqual(first[0]!.options.id, first[1]!.options.id);
    // A repeated unresolved host batch retains its receipt; another attempt gets a new one.
    await fixture.gateway.deleteArchived(
      { threadIds: ['offline-thread' as any] },
      'bulk-operation',
      local,
    );
    await fixture.gateway.deleteArchived(
      { threadIds: ['offline-thread' as any] },
      'next-operation',
      local,
    );
    const attempts = fixture.requests.filter(
      (request) => request.method === 'chat.archived.delete',
    );
    assert.equal(attempts[2]!.options.id, first[1]!.options.id);
    assert.notEqual(attempts[3]!.options.id, first[1]!.options.id);
    fixture.storage.deleteRemoteChatMirror('rejected-thread' as any, secondTarget.id);
    assert.ok(fixture.storage.getChatThread('rejected-thread' as any));
  } finally {
    fixture.close();
  }
});

function archiveRow(thread = archivedThread('remote-archive')) {
  return {
    thread,
    projectId: 'host-project',
    projectName: 'Host project',
    workspaceName: 'Host workspace',
    providerName: 'Remote Agent',
    providerKind: null,
  };
}

test('unavailable archive hosts retain local archives and report an incomplete list', async () => {
  const fixture = remoteGatewayFixture(async (method) => {
    if (method === 'chat.archived.list')
      throw new HearthRuntimeError('SSH_CONNECTION_LOST', 'Host unavailable.');
    return [];
  });
  try {
    const local = archiveRow(archivedThread('local-archive', localId));
    const result = await fixture.gateway.listArchived(() => [local]);
    assert.deepEqual(result.items, [local]);
    assert.deepEqual(result.failures, [
      {
        connectionProfileId: fixture.target.id,
        code: 'SSH_CONNECTION_LOST',
        message: 'Host unavailable.',
      },
    ]);
    const empty = await fixture.gateway.listArchived(() => []);
    assert.deepEqual(empty.items, []);
    assert.deepEqual(empty.failures, result.failures);
    assert.ok(
      fixture.observed.some(
        (event) =>
          event.type === 'ssh.workspace.status' &&
          event.workspaceId === remoteId &&
          event.error?.code === 'SSH_CONNECTION_LOST',
      ),
    );
  } finally {
    fixture.close();
  }
});

test('remote-only projects preserve host path isolation, folder detection, and retry identity', async () => {
  let remote: any;
  let detachBlocked = true;
  const fixture = remoteGatewayFixture(async (method, params) => {
    if (method === 'project.directory.resolve')
      return { path: '/remote-only', parentPath: '/', pathFlavor: 'posix', entries: [] };
    if (method === 'workspace.detach.inspect')
      return {
        workspaceId: params.workspaceId,
        path: '/remote-only',
        branch: null,
        defaultBaseRef: null,
        mergeStatus: 'unknown',
        blockers: detachBlocked ? ['running-agent'] : [],
      };
    if (method === 'project.add' && params.mode === 'detect')
      return { status: 'confirmation-required', path: '/remote-only' };
    if (method === 'project.add') return { status: 'added', project: remote };
    if (method === 'project.clone' || method === 'project.create' || method === 'project.sync')
      return remote;
    return [];
  });
  try {
    const localProject = {
      ...fixture.storage.getProject(projectId)!,
      id: ProjectIdSchema.parse('same-path-local'),
      rootPath: '/remote-only',
    };
    fixture.storage.saveProject(localProject);
    remote = {
      project: { ...localProject, id: ProjectIdSchema.parse('remote-only-project'), vcs: 'none' },
      workspaces: [
        {
          id: 'remote-only-workspace',
          projectId: 'remote-only-project',
          path: '/remote-only',
          branch: null,
          head: null,
          isMainWorktree: true,
          availability: 'available',
        },
      ],
    };
    const input = (kind: string, values: unknown) =>
      RemoteProjectAddInputSchema.parse({
        connectionProfileId: fixture.target.id,
        operationId: 'bb0323d9-fb02-48bb-86d6-b2b887fda152',
        source: { kind, input: values },
      });
    const detected = await fixture.gateway.add(
      input('existing', { path: '/remote-only', mode: 'detect' }),
    );
    assert.equal(detected.status, 'confirmation-required');
    const added = await fixture.gateway.add(
      input('existing', { path: '/remote-only', mode: 'folder' }),
    );
    assert.equal(added.status, 'added');
    if (added.status !== 'added') throw new Error('Expected project');
    assert.equal(added.project.project.vcs, 'none');
    assert.equal(fixture.storage.getLocalProjectBinding(added.project.project.id), undefined);
    assert.equal(fixture.storage.findProjectByRootPath('/remote-only')?.id, localProject.id);
    assert.equal(added.project.hostBindings?.length, 1);
    const repeated = await fixture.gateway.add(
      input('existing', { path: '/remote-only', mode: 'folder' }),
    );
    assert.equal(
      repeated.status === 'added' && repeated.project.project.id,
      added.project.project.id,
    );
    remote.project.vcs = 'git';
    const synced = await fixture.gateway.route(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: 'sync-remote-only',
        method: 'project.sync',
        params: { projectId: added.project.project.id },
      }),
    );
    assert.equal((synced?.result as any).project.id, added.project.project.id);
    assert.equal(fixture.storage.getProject(added.project.project.id)?.vcs, 'git');
    assert.equal(fixture.storage.getLocalProjectBinding(added.project.project.id), undefined);
    const route = (method: string) =>
      fixture.gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: `detach-test-${method}`,
          method,
          params:
            method === 'project.sync'
              ? { projectId: added.project.project.id }
              : { workspaceId: 'remote-only-workspace' },
        }),
      );
    await assert.rejects(route('workspace.detach'), /Save your changes/);
    assert.ok(fixture.storage.getWorkspace(WorkspaceIdSchema.parse('remote-only-workspace')));
    detachBlocked = false;
    await route('workspace.detach');
    assert.equal(
      fixture.storage.getWorkspace(WorkspaceIdSchema.parse('remote-only-workspace')),
      undefined,
    );
    assert.ok(fixture.storage.getWorkspace(localId));
    assert.ok(fixture.storage.getProjectHostBinding(added.project.hostBindings![0]!.id));
    await route('project.sync');
    assert.equal(
      fixture.storage.getWorkspace(WorkspaceIdSchema.parse('remote-only-workspace')),
      undefined,
    );
    assert.equal(
      fixture.requests.some((request) => request.method === 'workspace.remove'),
      false,
    );
    await fixture.gateway.add(input('existing', { path: '/remote-only', mode: 'folder' }));
    assert.ok(fixture.storage.getWorkspace(WorkspaceIdSchema.parse('remote-only-workspace')));
    for (const source of [
      input('clone', {
        operationId: 'bb0323d9-fb02-48bb-86d6-b2b887fda152',
        remoteUrl: 'https://example.test/repo.git',
        parentPath: '/remote',
      }),
      input('create', { name: 'repo', parentPath: '/remote' }),
    ]) {
      await fixture.gateway.add(source);
      assert.equal(
        fixture.requests.findLast((request) => request.method === `project.${source.source.kind}`)
          ?.options.id,
        source.operationId,
      );
    }
  } finally {
    fixture.close();
  }
});

test('detached remote directory preferences survive database reopen and explicit restoration', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-detach-'));
  const path = join(directory, 'runtime.sqlite3');
  let storage = new RuntimeStorage(path);
  try {
    const { binding } = seed(storage);
    storage.detachRemoteWorkspace(binding.id, '/remote/repo');
    storage.close();
    storage = new RuntimeStorage(path);
    assert.equal(storage.isRemoteWorkspaceDetached(binding.id, '/remote/repo'), true);
    assert.equal(storage.isRemoteWorkspaceDetached(binding.id, '/remote/other'), false);
    storage.restoreRemoteWorkspace(binding.id, '/remote/repo');
    assert.equal(storage.isRemoteWorkspaceDetached(binding.id, '/remote/repo'), false);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('an older relay recovers its existing Terminal without creating another process', async () => {
  const session = {
    id: '11111111-1111-4111-8111-111111111111',
    runtimeInstanceId: 'host-runtime',
    workspaceId: remoteId,
    tabId: '22222222-2222-4222-8222-222222222222',
    paneId: '33333333-3333-4333-8333-333333333333',
    target: { kind: 'local' },
    state: 'running',
    cols: 80,
    rows: 24,
    cwd: '/remote',
    createdAt: new Date().toISOString(),
  };
  const fixture = remoteGatewayFixture(async (method) => {
    if (method === 'terminal.list') return { sessions: [session] };
    throw new Error(`Unexpected operation: ${method}`);
  });
  try {
    fixture.relay.buildCompatible = false;
    const params = {
      workspaceId: remoteId,
      tabId: session.tabId,
      paneId: session.paneId,
      target: { kind: 'local' },
      cwd: { kind: 'workspace' },
      cols: 80,
      rows: 24,
    };
    const recovered = await fixture.gateway.route(
      RuntimeRequestSchema.parse({
        kind: 'request',
        id: 'recover',
        method: 'terminal.create',
        params,
      }),
    );
    assert.ok(recovered);
    assert.equal((recovered.result as any).disposition, 'existing');
    assert.equal((recovered.result as any).session.id, session.id);
    assert.equal((recovered.result as any).session.target.kind, 'ssh');
    await assert.rejects(
      fixture.gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'new-pane',
          method: 'terminal.create',
          params: { ...params, paneId: '44444444-4444-4444-8444-444444444444' },
        }),
      ),
      { code: 'REMOTE_RELAY_UPGRADE_REQUIRED' },
    );
    assert.ok(fixture.requests.every((request) => request.method !== 'terminal.create'));
  } finally {
    fixture.close();
  }
});

for (const outcome of ['saved', 'conflict'] as const)
  test(`an older relay can save existing drafts while preserving ${outcome} results`, async () => {
    const baseline = { kind: 'existing', mtime: 1, size: 3, etag: 'before' };
    const result =
      outcome === 'saved'
        ? {
            status: 'saved',
            result: {
              relativePath: 'draft.txt',
              size: 5,
              mtime: 2,
              modifiedAt: new Date().toISOString(),
              etag: 'after',
            },
          }
        : { status: 'conflict', baseline };
    const fixture = remoteGatewayFixture(async (method) => {
      if (method === 'files.writeTextConditional') return result;
      if (method === 'files.read') return { kind: 'text', content: 'disk' };
      return [];
    });
    try {
      fixture.relay.buildCompatible = false;
      const params = {
        workspaceId: remoteId,
        relativePath: 'draft.txt',
        content: 'draft',
        baseline,
      };
      const saved = await fixture.gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'save-draft',
          method: 'files.writeTextConditional',
          params,
        }),
      );
      assert.deepEqual(saved?.result, result);
      assert.deepEqual(
        fixture.requests.find(({ method }) => method === 'files.writeTextConditional')?.params,
        params,
      );
      const disk = await fixture.gateway.route(
        RuntimeRequestSchema.parse({
          kind: 'request',
          id: 'read-draft-baseline',
          method: 'files.read',
          params: { workspaceId: remoteId, relativePath: 'draft.txt' },
        }),
      );
      assert.deepEqual(disk?.result, { kind: 'text', content: 'disk' });
      await assert.rejects(
        fixture.gateway.route(
          RuntimeRequestSchema.parse({
            kind: 'request',
            id: 'unchecked-write',
            method: 'files.writeText',
            params: { workspaceId: remoteId, relativePath: 'draft.txt', content: 'overwrite' },
          }),
        ),
        { code: 'REMOTE_RELAY_UPGRADE_REQUIRED' },
      );
      assert.ok(fixture.requests.every(({ method }) => method !== 'files.writeText'));
    } finally {
      fixture.close();
    }
  });

test('remote disconnect revokes execution confirmation without declaring the task finished', async () => {
  const fixture = remoteGatewayFixture(undefined, async () => ({
    runtimeInstanceId: 'host-runtime',
    sequence: 1,
    items: [{ ...remoteSummary('running-agent', 'working'), executionLive: true }],
  }));
  try {
    await attachGateway(fixture);
    await new Promise((resolve) => setImmediate(resolve));
    assert.equal(fixture.gateway.summaries()[0]?.executionLive, true);
    fixture.disconnect();
    assert.equal(fixture.gateway.summaries()[0]?.executionLive, false);
    assert.equal(fixture.gateway.summaries()[0]?.activity, 'working');
    const event = fixture.observed.findLast((event) => event.type === 'agent.navigation.changed');
    assert.ok(
      event?.type === 'agent.navigation.changed' &&
        event.changes.some(
          (change) => change.operation === 'upsert' && change.summary.executionLive === false,
        ),
    );
  } finally {
    fixture.close();
  }
});
