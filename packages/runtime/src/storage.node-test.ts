import { randomUUID } from 'node:crypto';
import { strict as assert } from 'node:assert';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import test from 'node:test';
import {
  ChatCommandIdSchema,
  ChatAgentDescriptorSchema,
  ChatMessageIdSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ProjectIdSchema,
  ScriptIdSchema,
  ProviderAccountIdSchema,
  ProviderInstanceConfigSchema,
  ProviderSessionSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  WorkspaceTabGroupIdSchema,
} from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { ChatActivitySchema } from '@hearth/contracts';
import { ChatNavigationStorage } from './chat-navigation-storage.ts';

/** Creates the smallest current Workspace snapshot required by storage tests. */
function emptyWorkspaceSession(workspaceId: ReturnType<typeof WorkspaceIdSchema.parse>) {
  const groupId = WorkspaceTabGroupIdSchema.parse(`${workspaceId}:group`);
  return WorkspaceSessionSchema.parse({
    schemaVersion: 1,
    workspaceId,
    tabs: [],
    activeTabId: null,
    tabGroups: [{ id: groupId, tabIds: [], activeTabId: null }],
    mainLayout: { kind: 'leaf', groupId },
    focusedGroupId: groupId,
    browser: { pendingReferences: [], recentEntries: [] },
    sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
    updatedAt: new Date(0).toISOString(),
  });
}

function acceptUserMessage(
  storage: RuntimeStorage,
  message: ReturnType<typeof ChatMessageSchema.parse>,
) {
  return storage.acceptChatTurnCommand({
    commandId: ChatCommandIdSchema.parse(`command:${message.id}`),
    messageEventId: `message-event:${message.id}`,
    requestEventId: `request-event:${message.id}`,
    message,
  }).thread;
}

test('repository metadata refresh cannot recreate a deleted Project', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-metadata-deleted');
  const createdAt = '2026-09-10T00:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Deleted',
    rootPath: '/tmp/deleted',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  assert.equal(storage.deleteProject(projectId), true);

  assert.throws(
    () =>
      storage.updateProjectRepositoryMetadata({
        id: projectId,
        rootPath: '/tmp/deleted',
        vcs: 'git',
        updatedAt: '2026-09-17T00:00:00.000Z',
      }),
    /does not exist/,
  );
  assert.equal(storage.getProject(projectId), undefined);
  storage.close();
});

test('moves an empty Chat and both Workspace sessions in one durable transaction', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('move-chat-project');
  const sourceWorkspaceId = WorkspaceIdSchema.parse('move-chat-source');
  const targetWorkspaceId = WorkspaceIdSchema.parse('move-chat-target');
  const threadId = ThreadIdSchema.parse('move-chat-thread');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Move',
    rootPath: '/tmp/move-chat',
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: sourceWorkspaceId,
      projectId,
      path: '/tmp/move-chat',
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
    {
      id: targetWorkspaceId,
      projectId,
      path: '/tmp/move-chat-target',
      branch: 'feature',
      head: 'abc',
      isMainWorktree: false,
      availability: 'available',
    },
  ]);
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: sourceWorkspaceId,
    title: 'New Chat',
    providerInstanceId: null,
    modelId: null,
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: false,
    status: 'idle',
    activeTurnId: null,
    draft: 'idea',
    createdAt: now,
    updatedAt: now,
  });
  const tab = {
    id: 'move-chat-tab',
    kind: 'chat' as const,
    title: thread.title,
    status: 'ready' as const,
    workspaceId: sourceWorkspaceId,
    threadId,
    createdAt: now,
  };
  const sourceBase = emptyWorkspaceSession(sourceWorkspaceId);
  const source = WorkspaceSessionSchema.parse({
    ...sourceBase,
    tabs: [tab],
    activeTabId: tab.id,
    tabGroups: sourceBase.tabGroups.map((group) => ({
      ...group,
      tabIds: [tab.id],
      activeTabId: tab.id,
      previewTabId: tab.id,
    })),
  });
  const target = emptyWorkspaceSession(targetWorkspaceId);
  storage.saveWorkspaceSessions([target]);
  storage.createChatThreadWithWorkspaceSession(thread, source);
  assert.deepEqual(storage.navigation.list(sourceWorkspaceId), []);
  storage.navigation.setOpen(sourceWorkspaceId, [threadId]);
  assert.deepEqual(
    storage.navigation.list(sourceWorkspaceId).map((row) => row.thread.id),
    [threadId],
  );
  const sourceVersionBeforeMove = storage.navigation.version(sourceWorkspaceId);
  const targetVersionBeforeMove = storage.navigation.version(targetWorkspaceId);

  const sourceNext = WorkspaceSessionSchema.parse({
    ...source,
    tabs: [],
    activeTabId: null,
    tabGroups: source.tabGroups.map((group) => ({
      ...group,
      tabIds: [],
      activeTabId: null,
      previewTabId: null,
    })),
  });
  const movedTab = { ...tab, workspaceId: targetWorkspaceId };
  const targetNext = WorkspaceSessionSchema.parse({
    ...target,
    tabs: [movedTab],
    activeTabId: movedTab.id,
    tabGroups: target.tabGroups.map((group) => ({
      ...group,
      tabIds: [movedTab.id],
      activeTabId: movedTab.id,
      previewTabId: movedTab.id,
    })),
  });
  storage.moveEmptyChatThreadWithWorkspaceSessions(
    ChatThreadSchema.parse({
      ...thread,
      workspaceId: targetWorkspaceId,
      updatedAt: '2026-01-01T00:00:01.000Z',
    }),
    sourceNext,
    targetNext,
  );

  assert.equal(storage.getChatThread(threadId)?.workspaceId, targetWorkspaceId);
  assert.equal(storage.getWorkspaceSession(sourceWorkspaceId)?.tabs.length, 0);
  assert.deepEqual(storage.getWorkspaceSession(targetWorkspaceId)?.tabs[0], movedTab);
  storage.navigation.setOpen(sourceWorkspaceId, []);
  storage.navigation.setOpen(targetWorkspaceId, [threadId]);
  assert.deepEqual(storage.navigation.list(sourceWorkspaceId), []);
  assert.deepEqual(
    storage.navigation.list(targetWorkspaceId).map((row) => row.thread.id),
    [threadId],
  );
  assert.ok(storage.navigation.version(sourceWorkspaceId) > sourceVersionBeforeMove);
  assert.ok(storage.navigation.version(targetWorkspaceId) > targetVersionBeforeMove);

  const database = (storage as unknown as { database: DatabaseSync }).database;
  database
    .prepare('UPDATE chat_navigation SET workspace_id = ? WHERE thread_id = ?')
    .run(sourceWorkspaceId, threadId);
  new ChatNavigationStorage(database);
  assert.deepEqual(storage.navigation.list(sourceWorkspaceId), []);
  assert.deepEqual(
    storage.navigation.list(targetWorkspaceId).map((row) => row.thread.id),
    [threadId],
  );

  storage.navigation.setOpen(targetWorkspaceId, []);
  storage.saveWorkspaceSessions([emptyWorkspaceSession(targetWorkspaceId)]);
  assert.equal(storage.getChatThread(threadId), undefined);
  assert.equal(storage.navigation.get(threadId), undefined);
  assert.deepEqual(storage.navigation.list(targetWorkspaceId), []);
  storage.close();
});

test('navigation membership and final response time commit atomically with conversation state', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('navigation-state-project');
  const workspaceId = WorkspaceIdSchema.parse('navigation-state-workspace');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'State',
    rootPath: '/tmp/navigation-state',
    vcs: 'none',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/navigation-state',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  let thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'navigation-state-thread',
      workspaceId,
      title: 'State',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      autoAcceptPermissions: false,
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: 'navigation-turn',
      draft: '',
      createdAt: now,
      updatedAt: now,
    }),
  );
  const message = ChatMessageSchema.parse({
    id: 'navigation-response',
    threadId: thread.id,
    turnId: 'navigation-turn',
    role: 'assistant',
    stream: 'assistant',
    content: 'First',
    status: 'streaming',
    createdAt: now,
    updatedAt: now,
    lastContentAt: now,
  });
  storage.saveChatMessageProjection(thread, message, 'navigation-first', 'content.delta');
  const initialVersion = storage.navigation.version(workspaceId);
  const finalTime = '2026-09-10T12:00:00.000Z';
  thread = storage.getChatThread(thread.id)!;
  storage.saveChatMessageProjection(
    thread,
    { ...message, content: 'First and final', lastContentAt: finalTime, updatedAt: finalTime },
    'navigation-last',
    'content.delta',
  );
  assert.equal(storage.navigation.version(workspaceId), initialVersion);
  thread = storage.saveChatThread({
    ...storage.getChatThread(thread.id)!,
    status: 'idle',
    activeTurnId: null,
  });
  assert.equal(storage.navigation.get(thread.id)?.lastResponseAt, finalTime);
  assert.equal(storage.navigation.get(thread.id)?.sortAt, thread.updatedAt);
  assert.equal(storage.navigation.listActive().length, 0);
  const activity = ChatActivitySchema.parse({
    id: 'navigation-approval',
    threadId: thread.id,
    turnId: 'navigation-turn',
    kind: 'approval',
    eventType: 'approval.requested',
    title: 'Permission',
    status: 'pending',
    payload: {},
    createdAt: now,
    updatedAt: now,
  });
  storage.saveChatActivityProjection(thread, activity, 'navigation-approval-request');
  assert.equal(storage.navigation.listActive()[0]?.permission, true);
  storage.saveChatActivityProjection(
    thread,
    { ...activity, status: 'resolved' },
    'navigation-approval-resolved',
  );
  assert.equal(storage.navigation.listActive().length, 0);
  storage.commitChatArchive({ ...thread, archivedAt: finalTime });
  assert.equal(storage.navigation.list(workspaceId).length, 0);
  storage.close();
});

test('runtime storage migration repairs restored agent hand-backs as internal continuations', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-hand-back-'));
  const path = join(directory, 'runtime.sqlite3');
  const createdAt = '2026-09-26T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('agent-hand-back-project');
  const workspaceId = WorkspaceIdSchema.parse('agent-hand-back-workspace');
  const threadId = ThreadIdSchema.parse('agent-hand-back-thread');
  const rootTurnId = TurnIdSchema.parse('agent-hand-back-root-turn');
  const continuationTurnId = TurnIdSchema.parse('agent-hand-back-continuation-turn');
  try {
    let storage = new RuntimeStorage(path);
    storage.saveProject({
      id: projectId,
      name: 'Agent hand-back',
      rootPath: directory,
      vcs: 'none',
      createdAt,
      updatedAt: createdAt,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    let thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'Restored conversation',
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      }),
    );
    const saveMessage = (
      id: string,
      turnId: ReturnType<typeof TurnIdSchema.parse>,
      ordinal: number,
      role: 'user' | 'assistant',
      content: string,
    ) => {
      const message = ChatMessageSchema.parse({
        id,
        threadId,
        turnId,
        ordinal,
        role,
        content,
        status: 'done',
        createdAt: new Date(Date.parse(createdAt) + ordinal * 1_000).toISOString(),
        updatedAt: new Date(Date.parse(createdAt) + ordinal * 1_000).toISOString(),
      });
      storage.saveChatMessageProjection(thread, message, `event-${id}`, 'content.completed');
    };
    saveMessage('root-user', rootTurnId, 0, 'user', 'Inspect this project');
    saveMessage('root-assistant', rootTurnId, 1, 'assistant', 'Started an agent.');
    saveMessage(
      'legacy-hand-back',
      continuationTurnId,
      2,
      'user',
      'Agent "Inspect project" finished.\n\nLatest response:\nDone.',
    );
    saveMessage('root-final', continuationTurnId, 3, 'assistant', 'Final response');
    thread = storage.saveChatThread({
      ...storage.getChatThread(threadId)!,
      messageCount: 2,
      nextOrdinal: 4,
      latestTurn: {
        turnId: continuationTurnId,
        state: 'done',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: new Date(Date.parse(createdAt) + 3_000).toISOString(),
        assistantMessageId: ChatMessageIdSchema.parse('root-final'),
      },
    });
    assert.equal(thread.messageCount, 2);
    storage.close();

    const beforeMigration = new DatabaseSync(path);
    beforeMigration.prepare('DELETE FROM schema_migrations WHERE version = 5').run();
    beforeMigration.close();

    storage = new RuntimeStorage(path);
    const handBack = storage.getChatMessage(ChatMessageIdSchema.parse('legacy-hand-back'));
    const finalResponse = storage.getChatMessage(ChatMessageIdSchema.parse('root-final'));
    const repairedThread = storage.getChatThread(threadId);
    assert.equal(handBack?.source, 'agent-notification');
    assert.equal(handBack?.logicalTurnId, rootTurnId);
    assert.equal(finalResponse?.logicalTurnId, rootTurnId);
    assert.equal(repairedThread?.messageCount, 1);
    assert.equal(repairedThread?.latestTurn?.turnId, rootTurnId);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('managed Chat Agent commands preserve hierarchy, order, and restart recovery', () => {
  const storage = new RuntimeStorage(':memory:');
  const workspaceId = WorkspaceIdSchema.parse('workspace-managed-agents');
  const projectId = ProjectIdSchema.parse('project-managed-agents');
  const createdAt = '2026-09-26T00:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Managed Agents',
    rootPath: '/tmp/managed-agents',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/managed-agents',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const parent = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'parent-thread',
      workspaceId,
      title: 'Parent',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      autoAcceptPermissions: false,
      status: 'idle',
      activeTurnId: null,
      nextOrdinal: 0,
      messageCount: 0,
      configurationLocked: false,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const child = storage.createChatThread(
    ChatThreadSchema.parse({
      ...parent,
      id: 'child-thread',
      title: 'Child',
      parentThreadId: parent.id,
      createdBy: 'agent',
    }),
  );
  assert.deepEqual(
    storage.listChatChildThreads(parent.id).map(({ id }) => id),
    [child.id],
  );

  storage.enqueueChatAgentCommand({
    id: 'command-1',
    parentThreadId: parent.id,
    threadId: child.id,
    rootThreadId: parent.id,
    rootTurnId: TurnIdSchema.parse('root-turn'),
    ownerTurnId: TurnIdSchema.parse('root-turn'),
    kind: 'task',
    prompt: 'First',
    status: 'pending',
    createdAt,
    updatedAt: createdAt,
  });
  storage.enqueueChatAgentCommand({
    id: 'command-2',
    parentThreadId: parent.id,
    threadId: child.id,
    prompt: 'Second',
    status: 'pending',
    createdAt: '2026-09-26T00:00:01.000Z',
    updatedAt: '2026-09-26T00:00:01.000Z',
  });
  assert.equal(storage.nextChatAgentCommand(child.id)?.id, 'command-1');
  storage.updateChatAgentCommand('command-1', 'running');
  assert.equal(storage.activeChatAgentCommand(child.id)?.id, 'command-1');
  assert.deepEqual(
    storage
      .listActiveChatAgentCommands(parent.id, TurnIdSchema.parse('root-turn'))
      .map(({ id }) => id),
    ['command-1'],
  );
  assert.deepEqual(storage.prepareChatAgentCommandsForStartup(), [child.id]);
  assert.equal(storage.nextChatAgentCommand(child.id)?.id, 'command-1');
  assert.equal(storage.claimChatAgentNotification('notice-1', parent.id, child.id), true);
  assert.equal(storage.claimChatAgentNotification('notice-1', parent.id, child.id), false);
  storage.cancelChatAgentCommands(child.id);
  assert.equal(storage.nextChatAgentCommand(child.id), undefined);
  assert.equal(storage.activeChatAgentCommand(child.id), undefined);
  storage.close();
});

test('runtime storage rejects unsupported migration versions without rewriting the database', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const unsupported = new DatabaseSync(path);
    unsupported.exec(`
      CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
      INSERT INTO schema_migrations VALUES (26, datetime('now'));
    `);
    unsupported.close();

    assert.throws(
      () => new RuntimeStorage(path),
      /Unsupported Hearth SQLite schema migration version/,
    );

    const inspected = new DatabaseSync(path);
    assert.deepEqual(
      (
        inspected.prepare('SELECT version FROM schema_migrations').all() as Array<{
          version: number;
        }>
      ).map(({ version }) => version),
      [26],
    );
    assert.equal(
      inspected
        .prepare("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'projects'")
        .get(),
      undefined,
    );
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage locks Provider identity with the first durable Message', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-chat');
  const workspaceId = WorkspaceIdSchema.parse('workspace-chat');
  storage.saveProject({
    id: projectId,
    name: 'Chat',
    rootPath: '/tmp/hearth-chat',
    vcs: 'git',
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/hearth-chat',
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const threadId = ThreadIdSchema.parse('thread-chat');
  const thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'New Chat',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: new Date(0).toISOString(),
      updatedAt: new Date(0).toISOString(),
    }),
  );
  const configured = storage.updateChatThreadConfiguration(threadId, {
    providerInstanceId: 'codex' as never,
    modelId: 'gpt-5',
    modelOptions: {},
    runtimeMode: 'provider-default',
    interactionMode: 'default',
  });
  const drafted = storage.updateChatDraft(threadId, 0, 'draft');
  assert.equal(drafted.configurationLocked, false);
  const message = ChatMessageSchema.parse({
    id: 'message-1',
    threadId,
    role: 'user',
    content: 'hello',
    status: 'done',
    createdAt: new Date(1).toISOString(),
    updatedAt: new Date(1).toISOString(),
  });
  const locked = acceptUserMessage(storage, message);
  assert.equal(locked.configurationLocked, true);
  assert.equal(locked.messageCount, 1);
  assert.equal(locked.title, 'hello');
  assert.deepEqual(locked.titleRead, {
    messageId: message.id,
    consumed: false,
    status: 'pending',
    attempts: 0,
  });
  assert.equal(storage.listChatThreads(workspaceId)[0]?.title, 'hello');
  const runningUpdated = storage.updateChatThreadConfiguration(threadId, {
    providerInstanceId: configured.providerInstanceId,
    modelId: configured.modelId,
    modelOptions: {},
    runtimeMode: 'codex-full-access',
    interactionMode: 'plan',
  });
  assert.equal(runningUpdated.status, 'running');
  assert.equal(runningUpdated.runtimeMode, 'codex-full-access');
  assert.equal(runningUpdated.turnConfiguration?.runtimeMode, 'provider-default');
  assert.equal(runningUpdated.turnConfiguration?.interactionMode, 'default');
  assert.throws(
    () =>
      storage.updateChatThreadConfiguration(
        threadId,
        {
          providerInstanceId: configured.providerInstanceId,
          providerAccountId: 'another-account' as never,
          modelId: configured.modelId,
          modelOptions: {},
          runtimeMode: 'provider-default',
          interactionMode: 'default',
        },
        { allowProviderChange: true },
      ),
    /Start a new conversation/,
  );
  storage.saveChatThread({ ...runningUpdated, status: 'idle' });
  const modesUpdated = storage.updateChatThreadConfiguration(threadId, {
    providerInstanceId: configured.providerInstanceId,
    modelId: 'gpt-5.1',
    modelOptions: configured.modelOptions,
    runtimeMode: 'codex-full-access',
    interactionMode: 'plan',
  });
  assert.equal(modesUpdated.runtimeMode, 'codex-full-access');
  assert.equal(modesUpdated.modelId, 'gpt-5.1');
  assert.equal(modesUpdated.interactionMode, 'plan');
  assert.throws(
    () =>
      storage.updateChatThreadConfiguration(threadId, {
        providerInstanceId: 'another-provider' as never,
        modelId: 'gpt-5.1',
        modelOptions: {},
        runtimeMode: 'provider-default',
        interactionMode: 'default',
      }),
    /Start a new conversation/,
  );
  const responseAt = new Date(4).toISOString();
  storage.saveChatMessageProjection(
    ChatThreadSchema.parse({ ...modesUpdated, updatedAt: responseAt }),
    ChatMessageSchema.parse({
      id: 'assistant-1',
      threadId,
      role: 'assistant',
      stream: 'assistant',
      content: 'response',
      status: 'done',
      createdAt: new Date(2).toISOString(),
      updatedAt: new Date(5).toISOString(),
      lastContentAt: responseAt,
    }),
    'assistant-event',
    'content.delta',
  );
  assert.equal(storage.getLatestChatAssistantResponseAt(threadId), responseAt);
  storage.close();
});

test('runtime storage accepts turn commands atomically and fences stale draft writes', () => {
  const storage = new RuntimeStorage(':memory:');
  const createdAt = new Date(0).toISOString();
  const projectId = ProjectIdSchema.parse('project-command');
  const workspaceId = WorkspaceIdSchema.parse('workspace-command');
  const threadId = ThreadIdSchema.parse('thread-command');
  storage.saveProject({
    id: projectId,
    name: 'Command',
    rootPath: '/tmp/hearth-command',
    vcs: 'git',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/hearth-command',
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'New Chat',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const drafted = storage.updateChatDraft(thread.id, thread.draftRevision, 'hello');
  const message = ChatMessageSchema.parse({
    id: 'message-command',
    threadId,
    ordinal: 0,
    role: 'user',
    content: 'hello',
    status: 'done',
    createdAt: new Date(1).toISOString(),
    updatedAt: new Date(1).toISOString(),
  });
  const input = {
    commandId: ChatCommandIdSchema.parse('command-1'),
    messageEventId: 'event-message',
    requestEventId: 'event-request',
    message,
  };

  const accepted = storage.acceptChatTurnCommand(input);
  assert.equal(accepted.replayed, false);
  assert.equal(accepted.thread.status, 'running');
  assert.equal(accepted.thread.draft, '');
  assert.equal(accepted.thread.draftRevision, drafted.draftRevision + 1);
  assert.equal(storage.getChatSnapshot(threadId)?.messages[0]?.id, message.id);
  const replayed = storage.acceptChatTurnCommand(input);
  assert.equal(replayed.replayed, true);
  assert.deepEqual(replayed.receipt, accepted.receipt);
  assert.equal(replayed.thread.updatedAt, accepted.thread.updatedAt);
  assert.equal(replayed.thread.messageCount, 1);
  assert.throws(
    () => storage.updateChatDraft(threadId, drafted.draftRevision, 'stale'),
    /draft changed/,
  );

  const logicalTurnId = TurnIdSchema.parse('logical-turn');
  const waiting = storage.saveChatThread({
    ...accepted.thread,
    status: 'running',
    agentTurn: { logicalTurnId, phase: 'waiting-agents' },
    draft: 'keep this draft',
  });
  const notification = ChatMessageSchema.parse({
    id: 'message-agent-notification',
    threadId,
    logicalTurnId,
    ordinal: 1,
    role: 'user',
    source: 'agent-notification',
    content: 'Agent finished.',
    status: 'done',
    createdAt: new Date(2).toISOString(),
    updatedAt: new Date(2).toISOString(),
  });
  const continued = storage.acceptChatTurnCommand({
    commandId: ChatCommandIdSchema.parse('command-agent-notification'),
    messageEventId: 'event-agent-notification',
    requestEventId: 'request-agent-notification',
    message: notification,
    allowRunning: true,
  }).thread;
  assert.equal(continued.messageCount, 1);
  assert.equal(continued.title, 'hello');
  assert.equal(continued.draft, 'keep this draft');
  assert.equal(continued.draftRevision, waiting.draftRevision);
  assert.equal(storage.getLatestChatUserMessageAt(threadId), message.createdAt);

  const feedbackDocument = {
    version: 1 as const,
    contexts: [
      {
        id: '4f4269d0-1150-43d3-b8ce-289881933367',
        kind: 'file' as const,
        label: 'file.ts',
        text: 'Feedback context',
      },
    ],
    images: [
      {
        id: '4f4269d0-1150-43d3-b8ce-289881933368',
        name: 'feedback.png',
        mimeType: 'image/png' as const,
        sizeBytes: 100,
      },
    ],
    files: [
      {
        id: '4f4269d0-1150-43d3-b8ce-289881933369',
        name: 'feedback.txt',
        mimeType: 'text/plain',
        sizeBytes: 10,
      },
    ],
  };
  for (const withRevision of [false, true]) {
    const idle = storage.saveChatThread({
      ...storage.getChatThread(threadId)!,
      status: 'idle',
      agentTurn: null,
      activeTurnId: null,
    });
    const feedback = storage.updateChatDraft(
      threadId,
      idle.draftRevision,
      'Keep feedback and attachments',
      feedbackDocument,
    );
    const sourcePlan = ChatMessageSchema.parse({
      ...message,
      id: `source-plan-${withRevision}`,
      role: 'assistant',
      proposedPlan: true,
      turnId: 'source-plan-turn',
      content: '# Plan',
      ordinal: feedback.nextOrdinal,
    });
    storage.saveChatMessageProjection(
      feedback,
      sourcePlan,
      `source-plan-event-${withRevision}`,
      'plan.completed',
    );
    storage.saveChatThread({
      ...storage.getChatThread(threadId)!,
      pendingPlanRequest: {
        id: `request-plan-${withRevision}`,
        messageId: sourcePlan.id,
        turnId: TurnIdSchema.parse('source-plan-turn'),
      },
    });
    const implemented = storage.acceptChatTurnCommand({
      commandId: ChatCommandIdSchema.parse(`plan-independent-${withRevision}`),
      messageEventId: `plan-message-${withRevision}`,
      requestEventId: `plan-request-${withRevision}`,
      expectedDraftRevision: withRevision ? feedback.draftRevision : undefined,
      message: ChatMessageSchema.parse({
        ...message,
        id: `plan-submit-${withRevision}`,
        ordinal: feedback.nextOrdinal,
        content: 'Proceed with the plan above.',
        document: {
          version: 1,
          contexts: [],
          images: [],
          sourcePlan: { threadId, messageId: sourcePlan.id },
        },
      }),
    }).thread;
    assert.equal(implemented.draft, feedback.draft);
    assert.deepEqual(implemented.draftDocument, feedbackDocument);
    assert.equal(implemented.draftRevision, feedback.draftRevision);
    assert.deepEqual(storage.getChatSnapshot(threadId)?.thread.draftDocument, feedbackDocument);
  }
  storage.close();
});

test('persists recovered Composer drafts and validated failure markers across database reopen', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-composer-recovery-'));
  const path = join(directory, 'runtime.sqlite3');
  const now = new Date(0).toISOString();
  const projectId = ProjectIdSchema.parse('project-composer-recovery');
  const workspaceId = WorkspaceIdSchema.parse('workspace-composer-recovery');
  const threadId = ThreadIdSchema.parse('thread-composer-recovery');
  let storage = new RuntimeStorage(path);
  try {
    storage.saveProject({
      id: projectId,
      name: 'Recovery',
      rootPath: directory,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'New Chat',
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'failed',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const document = {
      version: 1 as const,
      contexts: [],
      images: [],
      files: [
        {
          id: '4f4269d0-1150-43d3-b8ce-289881933369',
          name: 'recovered.txt',
          mimeType: 'text/plain',
          sizeBytes: 10,
        },
      ],
    };
    const failed = ChatMessageSchema.parse({
      id: 'failed-startup',
      threadId,
      role: 'user',
      content: 'Recover me',
      document,
      status: 'failed',
      ordinal: 0,
      createdAt: now,
      updatedAt: now,
    });
    storage.saveChatMessageProjection(thread, failed, 'failed-startup-event', 'message.failed');
    const recovered = storage.updateChatDraft(threadId, 0, 'Recover me', document, [failed.id]);
    assert.deepEqual(recovered.failedComposerMessageIds, [failed.id]);
    assert.deepEqual(recovered.draftDocument, document);
    storage.close();
    storage = new RuntimeStorage(path);
    const restored = storage.getChatThread(threadId)!;
    assert.equal(restored.draft, 'Recover me');
    assert.deepEqual(restored.draftDocument, document);
    assert.deepEqual(restored.failedComposerMessageIds, [failed.id]);
    // Later autosaves must retain existing markers even when callers omit them.
    const newer = storage.updateChatDraft(threadId, restored.draftRevision, 'New draft');
    assert.deepEqual(newer.failedComposerMessageIds, [failed.id]);
    const assigned = ChatMessageSchema.parse({
      ...failed,
      id: 'failed-after-start',
      ordinal: 1,
      turnId: 'accepted-turn',
    });
    storage.saveChatMessageProjection(newer, assigned, 'assigned-event', 'message.failed');
    const revision = storage.getChatThread(threadId)!.draftRevision;
    for (const id of [assigned.id, ChatMessageIdSchema.parse('missing-message')]) {
      assert.throws(
        () => storage.updateChatDraft(threadId, revision, 'Rejected recovery', undefined, [id]),
        /Only failed startup messages/,
      );
      assert.equal(storage.getChatThread(threadId)?.draft, 'New draft');
      assert.equal(storage.getChatThread(threadId)?.draftRevision, revision);
    }
    assert.throws(
      () => storage.updateChatDraft(threadId, 0, 'Stale recovery', document, [failed.id]),
      /draft changed/,
    );
    const deduplicated = storage.updateChatDraft(threadId, revision, 'Retry', document, [
      failed.id,
      failed.id,
    ]);
    assert.deepEqual(deduplicated.failedComposerMessageIds, [failed.id]);
    const accepted = storage.acceptChatTurnCommand({
      commandId: ChatCommandIdSchema.parse('recovery-retry'),
      messageEventId: 'retry-message',
      requestEventId: 'retry-request',
      expectedDraftRevision: deduplicated.draftRevision,
      message: ChatMessageSchema.parse({
        ...failed,
        id: 'retried-message',
        ordinal: 2,
        status: 'done',
      }),
    });
    assert.deepEqual(accepted.thread.failedComposerMessageIds, [failed.id]);
    assert.equal(accepted.thread.draft, '');
    storage.close();
    storage = new RuntimeStorage(path);
    assert.deepEqual(storage.getChatSnapshot(threadId)?.thread.failedComposerMessageIds, [
      failed.id,
    ]);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage creates Chat Threads and Tab bindings atomically', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-tab-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-chat-tab');
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat-tab');
    const createdAt = new Date(0).toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Chat',
      rootPath: '/tmp/chat-tab',
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/tmp/chat-tab',
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = ChatThreadSchema.parse({
      id: ThreadIdSchema.parse('thread-atomic'),
      workspaceId,
      title: 'New Chat',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const baseSession = emptyWorkspaceSession(workspaceId);
    const session = WorkspaceSessionSchema.parse({
      ...baseSession,
      tabs: [
        {
          id: 'chat-tab',
          kind: 'chat' as const,
          title: 'New Chat',
          status: 'ready' as const,
          workspaceId,
          threadId: thread.id,
          createdAt,
        },
      ],
      activeTabId: 'chat-tab',
      tabGroups: [{ ...baseSession.tabGroups[0]!, tabIds: ['chat-tab'], activeTabId: 'chat-tab' }],
      updatedAt: createdAt,
    });
    storage.createChatThreadWithWorkspaceSession(thread, session);
    assert.equal(storage.getChatThread(thread.id)?.id, thread.id);
    assert.equal(storage.getWorkspaceSession(workspaceId)?.tabs[0]?.id, 'chat-tab');

    const database = new DatabaseSync(path);
    database.exec(
      "CREATE TRIGGER reject_workspace_update BEFORE UPDATE ON workspace_sessions BEGIN SELECT RAISE(ABORT, 'workspace write failed'); END",
    );
    database.close();
    const rejectedThread = ChatThreadSchema.parse({
      ...thread,
      id: ThreadIdSchema.parse('thread-rejected'),
    });
    const rejectedSession = WorkspaceSessionSchema.parse({
      ...session,
      tabs: [
        ...session.tabs,
        {
          id: 'chat-tab-rejected',
          kind: 'chat',
          title: 'New Chat',
          status: 'ready',
          workspaceId,
          threadId: rejectedThread.id,
          createdAt,
        },
      ],
      tabGroups: session.tabGroups.map((group) => ({
        ...group,
        tabIds: [...group.tabIds, 'chat-tab-rejected'],
      })),
    });
    assert.throws(
      () => storage.createChatThreadWithWorkspaceSession(rejectedThread, rejectedSession),
      /workspace write failed/,
    );
    assert.equal(storage.getChatThread(rejectedThread.id), undefined);
    assert.equal(storage.getWorkspaceSession(workspaceId)?.tabs.length, 1);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage synchronizes one native session into one durable Thread', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('provider-history-project');
  const workspaceId = WorkspaceIdSchema.parse('provider-history-workspace');
  const threadId = ThreadIdSchema.parse('provider-history-thread');
  const createdAt = '2026-09-14T08:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'History',
    rootPath: '/tmp/provider-history',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/provider-history',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId,
    title: 'Imported',
    providerInstanceId: 'codex',
    modelId: 'gpt-5',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 0,
    configurationLocked: true,
    status: 'interrupted',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  const session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId: 'codex',
    provider: 'codex',
    status: 'interrupted',
    cwd: '/tmp/provider-history',
    runtimeMode: 'provider-default',
    modelSelection: { instanceId: 'codex', model: 'gpt-5', options: {} },
    resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    createdAt,
    updatedAt: createdAt,
  });
  const message = ChatMessageSchema.parse({
    id: 'provider-history-message',
    threadId,
    ordinal: 0,
    role: 'user',
    content: 'Original prompt',
    status: 'done',
    createdAt,
    updatedAt: createdAt,
  });
  const obsoleteActivity = ChatActivitySchema.parse({
    id: 'provider-history-obsolete',
    threadId,
    ordinal: 1,
    kind: 'tool',
    eventType: 'history.tool',
    status: 'done',
    title: 'Obsolete',
    payload: {},
    createdAt,
    updatedAt: createdAt,
  });

  const first = storage.importProviderHistory(
    'codex',
    'native-thread',
    thread,
    session,
    [{ nativeKey: 'native-message', value: message }],
    [{ nativeKeys: ['activity-call', 'activity-result'], value: obsoleteActivity }],
  );
  assert.equal(storage.getChatSnapshot(threadId)?.activities.length, 1);
  assert.equal(
    storage.getProviderHistoryProjection(
      'codex',
      null,
      'native-thread',
      'activity-call',
      'activity',
    ),
    obsoleteActivity.id,
  );
  assert.equal(
    storage.getProviderHistoryProjection(
      'codex',
      null,
      'native-thread',
      'activity-result',
      'activity',
    ),
    obsoleteActivity.id,
  );
  const second = storage.importProviderHistory(
    'codex',
    'native-thread',
    first,
    session,
    [{ nativeKey: 'native-message', value: { ...message, content: 'Updated prompt' } }],
    [],
  );
  assert.equal(
    storage.getChatSnapshot(threadId)?.activities.some(({ id }) => id === obsoleteActivity.id),
    false,
  );

  const liveAssistant = ChatMessageSchema.parse({
    id: 'live-assistant-message',
    threadId,
    ordinal: 1,
    role: 'assistant',
    content: 'Observed live response',
    status: 'done',
    createdAt,
    updatedAt: createdAt,
  });
  storage.saveChatMessageProjection(
    { ...second, nextOrdinal: 2 },
    liveAssistant,
    'live-assistant-event',
    'content.completed',
  );
  const synchronized = storage.importProviderHistory(
    'codex',
    'native-thread',
    storage.getChatThread(threadId)!,
    session,
    [
      { nativeKey: 'native-message', value: { ...message, content: 'Updated prompt' } },
      {
        nativeKey: 'native-assistant',
        value: {
          ...liveAssistant,
          id: ChatMessageIdSchema.parse('deterministic-native-assistant'),
        },
      },
    ],
    [],
    '2026-09-14T09:00:00.000Z',
  );

  assert.equal(storage.getProviderHistoryThread('codex', null, 'native-thread'), threadId);
  assert.equal(storage.getChatSnapshot(threadId)?.messages.length, 2);
  assert.ok(
    storage.getChatSnapshot(threadId)?.messages.some(({ content }) => content === 'Updated prompt'),
  );
  assert.equal(
    storage
      .getChatSnapshot(threadId)
      ?.messages.find(({ content }) => content === 'Observed live response')?.id,
    liveAssistant.id,
  );
  assert.equal(synchronized.messageCount, 2);
  const binding = storage.getProviderHistoryBinding(threadId);
  assert.equal(binding?.providerInstanceId, 'codex');
  assert.equal(binding?.nativeSessionId, 'native-thread');
  assert.equal(binding?.threadId, threadId);
  assert.equal(binding?.synchronizedAt, synchronized.updatedAt);
  assert.equal(binding?.activatedAt, null);
  assert.equal(binding?.nativeUpdatedAt, '2026-09-14T09:00:00.000Z');
  assert.equal(binding?.lastSyncError, null);
  const continuedAt = '2026-09-14T09:30:00.000Z';
  acceptUserMessage(
    storage,
    ChatMessageSchema.parse({
      id: 'provider-history-continuation',
      threadId,
      ordinal: synchronized.nextOrdinal,
      role: 'user',
      content: 'Continue locally',
      status: 'done',
      createdAt: continuedAt,
      updatedAt: continuedAt,
    }),
  );
  assert.equal(storage.getProviderHistoryBinding(threadId)?.activatedAt, continuedAt);
  storage.saveSession({ ...session, status: 'ready', updatedAt: '2026-09-14T10:00:00.000Z' });
  assert.equal(storage.getProviderHistoryBinding(threadId)?.synchronizedAt, synchronized.updatedAt);

  const managedAccountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
  const managedThreadId = ThreadIdSchema.parse('provider-history-managed-thread');
  const managedThread = ChatThreadSchema.parse({
    ...thread,
    id: managedThreadId,
    title: 'Managed account import',
  });
  const managedSession = ProviderSessionSchema.parse({
    ...session,
    threadId: managedThreadId,
    providerAccountId: managedAccountId,
  });
  storage.importProviderHistory('codex', 'native-thread', managedThread, managedSession, [], []);
  assert.equal(
    storage.getProviderHistoryThread('codex', managedAccountId, 'native-thread'),
    managedThreadId,
  );
  assert.equal(storage.getProviderHistoryThread('codex', null, 'native-thread'), threadId);
  assert.equal(
    storage.getProviderHistoryBinding(managedThreadId)?.providerAccountId,
    managedAccountId,
  );
  storage.close();
});

test('runtime storage atomically rotates Provider history when a restored session changes native identity', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('provider-rotation-project');
  const workspaceId = WorkspaceIdSchema.parse('provider-rotation-workspace');
  const threadId = ThreadIdSchema.parse('provider-rotation-thread');
  const createdAt = '2026-09-17T08:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Rotation',
    rootPath: '/tmp/provider-rotation',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/provider-rotation',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  storage.createChatThread(
    ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Restored Chat',
      providerInstanceId: 'claude',
      modelId: 'claude-sonnet',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId: 'claude',
    provider: 'claude',
    status: 'ready',
    cwd: '/tmp/provider-rotation',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'claude', sessionId: 'claude-before-restore' },
    createdAt,
    updatedAt: createdAt,
  });
  storage.saveSession(session);
  storage.recordProviderHistorySyncFailure(threadId, 'stale branch');

  storage.saveSession(
    ProviderSessionSchema.parse({
      ...session,
      resumeCursor: { provider: 'claude', sessionId: 'claude-after-restore' },
      updatedAt: '2026-09-17T09:00:00.000Z',
    }),
  );

  assert.equal(
    storage.getProviderHistoryThread('claude', null, 'claude-before-restore'),
    undefined,
  );
  assert.equal(storage.getProviderHistoryThread('claude', null, 'claude-after-restore'), threadId);
  const binding = storage.getProviderHistoryBinding(threadId);
  assert.equal(binding?.providerInstanceId, 'claude');
  assert.equal(binding?.nativeSessionId, 'claude-after-restore');
  assert.equal(binding?.threadId, threadId);
  assert.equal(binding?.synchronizedAt, '1970-01-01T00:00:00.000Z');
  assert.equal(binding?.nativeUpdatedAt, null);
  assert.equal(binding?.lastSyncError, null);
  assert.deepEqual(storage.getSession(threadId)?.resumeCursor, {
    provider: 'claude',
    sessionId: 'claude-after-restore',
  });
  storage.close();
});

test('runtime storage preserves the old cursor when a replacement native session belongs to another Thread', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('provider-conflict-project');
  const workspaceId = WorkspaceIdSchema.parse('provider-conflict-workspace');
  const createdAt = '2026-09-17T08:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Conflict',
    rootPath: '/tmp/provider-conflict',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/provider-conflict',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const createThread = (id: string) =>
    storage.createChatThread(
      ChatThreadSchema.parse({
        id: ThreadIdSchema.parse(id),
        workspaceId,
        title: id,
        providerInstanceId: 'claude',
        modelId: 'claude-sonnet',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 1,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      }),
    );
  const first = createThread('provider-conflict-first');
  const second = createThread('provider-conflict-second');
  const unbound = createThread('provider-conflict-unbound');
  const saveClaude = (threadId: ReturnType<typeof ThreadIdSchema.parse>, sessionId: string) =>
    storage.saveSession(
      ProviderSessionSchema.parse({
        threadId,
        providerInstanceId: 'claude',
        provider: 'claude',
        status: 'ready',
        cwd: '/tmp/provider-conflict',
        runtimeMode: 'provider-default',
        resumeCursor: { provider: 'claude', sessionId },
        createdAt,
        updatedAt: createdAt,
      }),
    );
  saveClaude(first.id, 'claude-first');
  saveClaude(second.id, 'claude-second');

  assert.throws(() => saveClaude(first.id, 'claude-second'), /already bound to another Thread/);
  assert.deepEqual(storage.getSession(first.id)?.resumeCursor, {
    provider: 'claude',
    sessionId: 'claude-first',
  });
  assert.equal(storage.getProviderHistoryBinding(first.id)?.nativeSessionId, 'claude-first');
  assert.equal(storage.getProviderHistoryBinding(second.id)?.nativeSessionId, 'claude-second');
  assert.throws(() => saveClaude(unbound.id, 'claude-second'), /already bound to another Thread/);
  assert.equal(storage.getSession(unbound.id), undefined);
  assert.equal(storage.getProviderHistoryBinding(unbound.id), undefined);
  storage.close();
});

test('runtime storage pages Chat history by complete user turns', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-pages-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-pages');
    const workspaceId = WorkspaceIdSchema.parse('workspace-pages');
    const threadId = ThreadIdSchema.parse('thread-pages');
    const createdAt = '2026-01-01T00:00:00.000Z';
    storage.saveProject({
      id: projectId,
      name: 'Pages',
      rootPath: '/tmp/pages',
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/tmp/pages',
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    storage.createChatThread(
      ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'Pages',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 8,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      }),
    );
    storage.close();

    const database = new DatabaseSync(path);
    const insert = database.prepare(
      'INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)',
    );
    for (let ordinal = 0; ordinal < 8; ordinal += 1) {
      const id = `page-message-${ordinal}`;
      const role = ordinal % 2 === 0 ? 'user' : 'assistant';
      const timestamp = new Date(Date.parse(createdAt) + ordinal).toISOString();
      insert.run(
        id,
        threadId,
        JSON.stringify({
          id,
          threadId,
          ordinal,
          role,
          stream: 'assistant',
          content: id,
          status: 'done',
          createdAt: timestamp,
          updatedAt: timestamp,
        }),
        timestamp,
        timestamp,
      );
    }
    database.close();

    const reopened = new RuntimeStorage(path);
    const newest = reopened.getChatSnapshot(threadId, { turnLimit: 2 });
    assert.deepEqual(
      newest?.messages.map(({ ordinal }) => ordinal),
      [4, 5, 6, 7],
    );
    assert.deepEqual(newest?.page, {
      beforeCursor: '4',
      hasMore: true,
      beforeActivityCursor: null,
      activityPageBeforeCursor: null,
      threadSequence: newest?.snapshotSequence,
    });
    const older = reopened.getChatSnapshot(threadId, {
      turnLimit: 2,
      beforeCursor: newest?.page?.beforeCursor ?? undefined,
    });
    assert.deepEqual(
      older?.messages.map(({ ordinal }) => ordinal),
      [0, 1, 2, 3],
    );
    assert.deepEqual(older?.page, {
      beforeCursor: null,
      hasMore: false,
      beforeActivityCursor: null,
      activityPageBeforeCursor: '4',
      threadSequence: older?.snapshotSequence,
    });
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage does not revive a dismissed or superseded Plan after reopening', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-dismissed-plan-'));
  const path = join(directory, 'runtime.sqlite3');
  try {
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-dismissed-plan');
    const workspaceId = WorkspaceIdSchema.parse('workspace-dismissed-plan');
    const threadId = ThreadIdSchema.parse('thread-dismissed-plan');
    const now = new Date(0).toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Plan',
      rootPath: directory,
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'Plan',
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: 'plan',
        messageCount: 0,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const plan = ChatMessageSchema.parse({
      id: 'dismissed-plan',
      threadId,
      role: 'assistant',
      stream: 'assistant',
      content: '# Plan',
      proposedPlan: true,
      status: 'done',
      ordinal: 1,
      createdAt: now,
      updatedAt: now,
    });
    storage.saveChatMessageProjection(thread, plan, 'dismissed-plan-event', 'plan.completed');
    assert.equal(storage.getChatPlan(threadId), undefined);
    const current = storage.getChatThread(threadId)!;
    storage.saveChatThread({ ...current, dismissedPlanMessageIds: [plan.id] });
    storage.close();

    const reopened = new RuntimeStorage(path);
    assert.deepEqual(reopened.getChatThread(threadId)?.dismissedPlanMessageIds, [plan.id]);
    assert.equal(reopened.getChatPlan(threadId), undefined);
    const dismissedThread = reopened.getChatThread(threadId)!;
    const { dismissedPlanMessageIds: _dismissedPlanMessageIds, ...activeThread } = dismissedThread;
    const followUp = ChatMessageSchema.parse({
      id: 'follow-up-message',
      threadId,
      role: 'user',
      stream: 'assistant',
      content: 'Use a different approach',
      status: 'done',
      ordinal: 2,
      createdAt: now,
      updatedAt: now,
    });
    reopened.saveChatMessageProjection(
      activeThread,
      followUp,
      'follow-up-event',
      'message.completed',
    );
    reopened.close();

    const reopenedAfterFollowUp = new RuntimeStorage(path);
    assert.equal(reopenedAfterFollowUp.getChatPlan(threadId), undefined);
    reopenedAfterFollowUp.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('removes closed empty Chat placeholders and preserves conversations with messages', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-empty-chat');
  const workspaceId = WorkspaceIdSchema.parse('workspace-empty-chat');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Chat',
    rootPath: '/tmp/empty-chat',
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/empty-chat',
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'empty-chat',
      workspaceId,
      title: 'New Chat',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: now,
      updatedAt: now,
    }),
  );
  const session = emptyWorkspaceSession(workspaceId);
  session.tabs = [
    {
      id: 'empty-view',
      kind: 'chat',
      status: 'ready',
      workspaceId,
      threadId: thread.id,
      title: thread.title,
      createdAt: now,
    },
  ];
  session.tabGroups[0]!.tabIds = ['empty-view'];
  session.tabGroups[0]!.activeTabId = 'empty-view';
  session.activeTabId = 'empty-view';
  storage.saveWorkspaceSessions([session]);
  assert.ok(storage.getChatThread(thread.id));
  const populated = storage.createChatThread(
    ChatThreadSchema.parse({
      ...thread,
      id: 'populated-chat',
      providerInstanceId: 'codex',
      modelId: 'test-model',
    }),
  );
  acceptUserMessage(
    storage,
    ChatMessageSchema.parse({
      id: 'first-message',
      threadId: populated.id,
      role: 'user',
      content: 'Keep this conversation',
      status: 'done',
      createdAt: now,
      updatedAt: now,
    }),
  );
  storage.saveWorkspaceSessions([emptyWorkspaceSession(workspaceId)]);
  assert.equal(storage.getChatThread(thread.id), undefined);
  assert.equal(storage.getChatThread(populated.id)?.messageCount, 1);
  storage.close();
});

test('persists archive state and deletes only local archived records with their messages', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-archive-storage-'));
  const path = join(directory, 'runtime.sqlite3');
  try {
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('archive-project');
    const workspaceId = WorkspaceIdSchema.parse('archive-workspace');
    const now = new Date(0).toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Archive',
      rootPath: directory,
      vcs: 'none',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'archive-storage',
        workspaceId,
        title: 'History',
        providerInstanceId: 'codex',
        modelId: 'model',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const populated = acceptUserMessage(
      storage,
      ChatMessageSchema.parse({
        id: 'archive-message',
        threadId: thread.id,
        role: 'user',
        content: 'Keep history',
        status: 'done',
        createdAt: now,
        updatedAt: now,
      }),
    );
    assert.throws(() => storage.deleteArchivedChat(thread.id), /Only settled archived/);
    storage.commitChatArchive(
      { ...populated, manualTitle: true, archivedAt: now },
      emptyWorkspaceSession(workspaceId),
    );
    storage.close();
    const reopened = new RuntimeStorage(path);
    assert.equal(reopened.listArchivedChatThreads()[0]?.id, thread.id);
    assert.equal(reopened.getChatThread(thread.id)?.manualTitle, true);
    assert.equal(reopened.getChatSnapshot(thread.id)?.messages.length, 1);
    reopened.deleteArchivedChat(thread.id);
    assert.equal(reopened.getChatThread(thread.id), undefined);
    assert.equal(reopened.listArchivedChatThreads().length, 0);
    reopened.close();
    const database = new DatabaseSync(path);
    assert.equal(
      (database.prepare('SELECT count(*) AS total FROM chat_messages').get() as { total: number })
        .total,
      0,
    );
    database.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('removes running local chats and their messages atomically across restart', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-archive-storage-'));
  const path = join(directory, 'runtime.sqlite3');
  try {
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('archive-project');
    const workspaceId = WorkspaceIdSchema.parse('archive-workspace');
    const now = new Date(0).toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Archive',
      rootPath: directory,
      vcs: 'none',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: null,
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'archive-storage',
        workspaceId,
        title: 'History',
        providerInstanceId: 'codex',
        modelId: 'model',
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 0,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    const populated = acceptUserMessage(
      storage,
      ChatMessageSchema.parse({
        id: 'archive-message',
        threadId: thread.id,
        role: 'user',
        content: 'Keep history',
        status: 'done',
        createdAt: now,
        updatedAt: now,
      }),
    );
    storage.saveChatThread({ ...populated, status: 'running' });
    const child = storage.createChatThread(
      ChatThreadSchema.parse({
        ...thread,
        id: 'retained-child',
        parentThreadId: thread.id,
      }),
    );
    acceptUserMessage(
      storage,
      ChatMessageSchema.parse({
        id: 'child-message',
        threadId: child.id,
        role: 'user',
        content: 'Keep child',
        status: 'done',
        createdAt: now,
        updatedAt: now,
      }),
    );
    assert.throws(() =>
      storage.removeChat(thread.id, {
        ...emptyWorkspaceSession(workspaceId),
        schemaVersion: -1,
      } as never),
    );
    assert.equal(storage.getChatThread(thread.id)?.status, 'running');
    assert.equal(storage.getChatThread(child.id)?.parentThreadId, thread.id);
    assert.equal(storage.getChatSnapshot(thread.id)?.messages.length, 1);
    storage.removeChat(thread.id, emptyWorkspaceSession(workspaceId));
    storage.close();
    const reopened = new RuntimeStorage(path);
    assert.equal(reopened.getChatThread(thread.id), undefined);
    assert.equal(reopened.listChatThreads(workspaceId).length, 1);
    assert.equal(reopened.getChatThread(child.id)?.parentThreadId, null);
    assert.equal(reopened.listArchivedChatThreads().length, 0);
    reopened.close();
    const database = new DatabaseSync(path);
    assert.equal(
      (
        database
          .prepare('SELECT count(*) AS total FROM chat_messages WHERE thread_id = ?')
          .get(thread.id) as { total: number }
      ).total,
      0,
    );
    database.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

for (const outcome of ['completed', 'failed', 'canceled', 'interrupted'] as const) {
  test(`agent execution history persists ${outcome} per turn across reuse and restart`, () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-turns-'));
    const databasePath = join(directory, 'runtime.sqlite');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const projectId = ProjectIdSchema.parse('project-provider-child');
    const workspaceId = WorkspaceIdSchema.parse('workspace-provider-child');
    const threadId = ThreadIdSchema.parse('thread-provider-child');
    const firstTurn = TurnIdSchema.parse('first-turn');
    let storage = new RuntimeStorage(databasePath);
    try {
      storage.saveProject({
        id: projectId,
        name: 'Provider child',
        rootPath: directory,
        vcs: 'git',
        createdAt,
        updatedAt: createdAt,
      });
      storage.syncWorkspaces(projectId, [
        {
          id: workspaceId,
          projectId,
          path: directory,
          branch: 'main',
          head: 'abc',
          isMainWorktree: true,
          availability: 'available',
        },
      ]);
      storage.createChatThread(
        ChatThreadSchema.parse({
          id: threadId,
          workspaceId,
          title: 'Provider child',
          providerInstanceId: null,
          modelId: null,
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 0,
          configurationLocked: false,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt,
          updatedAt: createdAt,
        }),
      );

      const agent = ChatAgentDescriptorSchema.parse({
        id: 'native',
        kind: 'provider',
        workspaceId,
        parentThreadId: threadId,
        originTurnId: firstTurn,
        agentRunId: 'first-run',
        threadId: null,
        providerInstanceId: null,
        providerKind: 'claude',
        modelId: null,
        title: 'Native task',
        detailMode: 'provider-timeline',
        status: 'running',
        createdAt,
        updatedAt: createdAt,
      });
      storage.saveChatProviderAgentProjection(agent, 'start', 'agent.started');
      const started = storage.listChatAgentExecutionActivities(threadId, firstTurn)[0]!;
      storage.saveChatThread({
        ...storage.getChatThread(threadId)!,
        status: 'idle',
        latestTurn: {
          turnId: firstTurn,
          state: 'done',
          requestedAt: createdAt,
          startedAt: createdAt,
          completedAt: createdAt,
          assistantMessageId: null,
        },
      });
      assert.equal(storage.settleChatAgentTimeline(threadId), undefined);
      storage.saveChatProviderAgentProjection(
        { ...agent, status: outcome },
        'complete',
        'agent.completed',
      );
      const summary = storage.settleChatAgentTimeline(threadId)!;
      assert.ok(summary);
      assert.equal(
        storage.listChatAgentExecutionActivities(threadId, firstTurn)[0]!.ordinal,
        started.ordinal,
      );
      assert.equal((summary.payload.executions as any[])[0].agent.status, outcome);
      const secondTurn = TurnIdSchema.parse('second-turn');
      storage.saveChatProviderAgentProjection(
        { ...agent, originTurnId: secondTurn, agentRunId: 'second-run' },
        'restart',
        'agent.started',
      );
      const second = storage.listChatAgentExecutionActivities(threadId, secondTurn)[0]!;
      assert.equal(second.payload.continued, true);
      assert.equal((second.payload.agent as any).status, 'running');
      assert.deepEqual(storage.getChatActivity(summary.id), summary);
      storage.close();
      storage = new RuntimeStorage(databasePath);
      assert.deepEqual(storage.getChatActivity(summary.id), summary);
      assert.equal(
        storage
          .getChatSnapshot(threadId, { turnLimit: 1 })!
          .activities.filter((a) => a.eventType === 'chat.agent.execution').length,
        2,
      );
      assert.equal(storage.getHistoricalChatAgent(threadId, agent.id)?.id, agent.id);
      // Simulate a pre-timeline database whose native thread ID differs from its tool call ID.
      storage.close();
      const legacy = new DatabaseSync(databasePath);
      legacy
        .prepare(
          "DELETE FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution'",
        )
        .run();
      const tool = ChatActivitySchema.parse({
        id: 'legacy-spawn',
        threadId,
        turnId: secondTurn,
        logicalTurnId: secondTurn,
        ordinal: second.ordinal,
        kind: 'tool',
        eventType: 'item.completed',
        toolCallId: 'second-run',
        title: 'spawn_agent',
        status: 'done',
        payload: { toolCallId: 'second-run', itemType: 'subagent' },
        createdAt,
        updatedAt: createdAt,
      });
      legacy
        .prepare('INSERT INTO chat_activities VALUES (?, ?, ?, ?, ?)')
        .run(tool.id, threadId, JSON.stringify(tool), createdAt, createdAt);
      legacy.close();
      storage = new RuntimeStorage(databasePath);
      storage.backfillChatAgentTimeline(threadId);
      const restored = storage.listChatAgentExecutionActivities(threadId, secondTurn);
      assert.equal(restored.length, 1);
      assert.equal(restored[0]!.ordinal, second.ordinal);
      assert.equal((restored[0]!.payload.agent as any).id, agent.id);
      assert.deepEqual(storage.getChatActivity(summary.id), summary);
    } finally {
      storage.close();
      rmSync(directory, { recursive: true, force: true });
    }
  });
}

test('detaching a subtree retires external records without stopping internal tasks or overwriting the old summary', () => {
  const storage = new RuntimeStorage(':memory:');
  const at = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('subtree-project');
  const workspaceId = WorkspaceIdSchema.parse('subtree-workspace');
  storage.saveProject({
    id: projectId,
    name: 'Subtree',
    rootPath: '/tmp/subtree',
    vcs: 'none',
    createdAt: at,
    updatedAt: at,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/subtree',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const root = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'root',
      workspaceId,
      title: 'Root',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: null,
      draft: '',
      latestTurn: {
        turnId: 'root-turn',
        state: 'running',
        requestedAt: at,
        startedAt: at,
        completedAt: null,
        assistantMessageId: null,
      },
      createdAt: at,
      updatedAt: at,
    }),
  );
  const child = storage.createChatThread(
    ChatThreadSchema.parse({
      ...root,
      id: 'child',
      parentThreadId: root.id,
      agentTurn: { logicalTurnId: 'child-turn', phase: 'waiting-agents' },
    }),
  );
  const nested = storage.createChatThread(
    ChatThreadSchema.parse({ ...root, id: 'nested', parentThreadId: child.id }),
  );
  const ownerTurn = TurnIdSchema.parse('root-turn');
  const childTurn = TurnIdSchema.parse('child-turn');
  for (const [id, parent, target, turn] of [
    ['child-task', root.id, child.id, ownerTurn],
    ['nested-task', child.id, nested.id, childTurn],
  ] as const)
    storage.enqueueChatAgentCommand({
      id,
      parentThreadId: parent,
      threadId: target,
      rootThreadId: root.id,
      rootTurnId: ownerTurn,
      ownerTurnId: turn,
      kind: 'task',
      prompt: 'Task',
      status: 'running',
      createdAt: at,
      updatedAt: at,
    });
  const interaction = ChatActivitySchema.parse({
    id: 'approval',
    threadId: nested.id,
    turnId: 'nested-turn',
    ordinal: 0,
    kind: 'approval',
    eventType: 'approval.requested',
    status: 'pending',
    title: 'Approve command',
    payload: {},
    createdAt: at,
    updatedAt: at,
  });
  storage.saveChatActivityProjection(
    storage.getChatThread(nested.id)!,
    interaction,
    'approval-event',
  );
  storage.refreshChatAgentExecution(nested.id);
  assert.equal(
    (storage.listChatAgentExecutionActivities(root.id, ownerTurn)[1]!.payload.agent as any).status,
    'waiting',
  );
  storage.saveChatActivityProjection(
    storage.getChatThread(nested.id)!,
    { ...interaction, status: 'resolved' },
    'resolved-event',
  );
  storage.refreshChatAgentExecution(nested.id);
  assert.equal(
    (storage.listChatAgentExecutionActivities(root.id, ownerTurn)[1]!.payload.agent as any).status,
    'running',
  );
  storage.detachChatAgent({ ...storage.getChatThread(child.id)!, parentThreadId: null });
  assert.ok(
    storage
      .listChatAgentExecutionActivities(root.id, ownerTurn)
      .every((entry) => (entry.payload.agent as any).status === 'canceled'),
  );
  assert.equal(storage.activeChatAgentCommand(nested.id)?.rootThreadId, child.id);
  assert.equal(storage.activeChatAgentCommand(nested.id)?.rootTurnId, childTurn);
  assert.equal(
    (storage.listChatAgentExecutionActivities(child.id, childTurn)[0]!.payload.agent as any).status,
    'running',
  );
  storage.saveChatThread({
    ...storage.getChatThread(root.id)!,
    status: 'idle',
    latestTurn: { ...root.latestTurn!, state: 'done', completedAt: at },
  });
  const summary = storage.settleChatAgentTimeline(root.id)!;
  assert.ok(summary);
  storage.updateChatAgentCommand('nested-task', 'done');
  assert.deepEqual(storage.getChatActivity(summary.id), summary);
  assert.ok(
    storage
      .listChatAgentExecutionActivities(root.id, ownerTurn)
      .every((entry) => (entry.payload.agent as any).status === 'canceled'),
  );
  assert.equal(
    (storage.listChatAgentExecutionActivities(child.id, childTurn)[0]!.payload.agent as any).status,
    'completed',
  );
  storage.close();
});

test('MCP migration upgrades schema 15 without changing existing Provider configuration', () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-mcp-upgrade-'));
  const path = join(root, 'data.sqlite3');
  const original = ProviderInstanceConfigSchema.parse({
    instanceId: 'pi',
    kind: 'pi',
    displayName: 'Pi',
    enabled: true,
    binaryPath: 'pi',
    agentDir: '/preserved',
  });
  const initial = new RuntimeStorage(path);
  initial.upsertProvider(original);
  initial.close();
  const old = new DatabaseSync(path);
  old.exec(
    'ALTER TABLE project_scripts DROP COLUMN working_directory; DROP TABLE mcp_associations; DROP TABLE mcp_edit_operations; DROP TABLE managed_mcp; DROP TABLE removed_local_workspaces; DELETE FROM schema_migrations WHERE version>=16',
  );
  old.close();
  const upgraded = new RuntimeStorage(path);
  try {
    assert.deepEqual(upgraded.listProviders(), [original]);
    assert.equal(upgraded.getMcpAssociation('pi', '/preserved', 'docs'), undefined);
    upgraded.saveMcpAssociation('pi', '/preserved', 'docs', '11111111-1111-4111-8111-111111111111');
  } finally {
    upgraded.close();
    rmSync(root, { recursive: true, force: true });
  }
});

test('task list state survives restart independently of timeline pagination and preserves empty clears', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-task-lists-'));
  const databasePath = join(directory, 'runtime.sqlite');
  const createdAt = '2026-10-18T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('task-project');
  const workspaceId = WorkspaceIdSchema.parse('task-workspace');
  const threadId = ThreadIdSchema.parse('task-thread');
  let storage = new RuntimeStorage(databasePath);
  try {
    storage.saveProject({
      id: projectId,
      name: 'Task test',
      rootPath: directory,
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: directory,
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Tasks',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    storage.createChatThread(thread);
    const plan = ChatActivitySchema.parse({
      id: 'task-plan-1',
      threadId,
      ordinal: 1,
      kind: 'plan',
      eventType: 'claude.todo.updated',
      status: 'resolved',
      title: 'Tasks',
      payload: {},
      steps: [{ id: '1', title: 'Inspect', status: 'in-progress' }],
      createdAt,
      updatedAt: createdAt,
    });
    storage.saveChatActivityProjection(thread, plan, 'task-event-1');
    storage.close();
    storage = new RuntimeStorage(databasePath);
    assert.deepEqual(
      storage.getLatestChatTaskList(threadId, 'claude.todo.updated')?.steps,
      plan.steps,
    );
    assert.equal(storage.getLatestChatTaskList(threadId, 'opencode.todo.updated'), undefined);
    assert.equal(
      storage.getLatestChatTaskList(ThreadIdSchema.parse('other-thread'), 'claude.todo.updated'),
      undefined,
    );
    storage.saveChatActivityProjection(
      thread,
      { ...plan, id: 'task-plan-2', ordinal: 2, steps: [] },
      'task-event-2',
    );
    assert.deepEqual(storage.getLatestChatTaskList(threadId, 'claude.todo.updated')?.steps, []);
    assert.deepEqual(storage.getChatActivity(plan.id)?.steps, plan.steps);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

function planRequestFixture() {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-plan-request-'));
  const path = join(directory, 'runtime.sqlite3');
  const storage = new RuntimeStorage(path);
  const now = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('project-plan-request');
  const workspaceId = WorkspaceIdSchema.parse('workspace-plan-request');
  storage.saveProject({
    id: projectId,
    name: 'Plan',
    rootPath: directory,
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: directory,
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'thread-plan-request',
      workspaceId,
      title: 'Plan',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      runtimeMode: 'provider-default',
      interactionMode: 'plan',
      status: 'idle',
      activeTurnId: null,
      messageCount: 0,
      draft: '',
      configurationLocked: true,
      createdAt: now,
      updatedAt: now,
      turnConfiguration: {
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: 'plan',
      },
      latestTurn: {
        turnId: 'turn-plan-request',
        state: 'done',
        requestedAt: now,
        startedAt: now,
        completedAt: now,
        assistantMessageId: 'plan-request-message',
      },
    }),
  );
  const turnId = thread.latestTurn!.turnId;
  const plan = ChatMessageSchema.parse({
    id: 'plan-request-message',
    threadId: thread.id,
    turnId,
    logicalTurnId: turnId,
    ordinal: 1,
    role: 'assistant',
    proposedPlan: true,
    content: '# Plan',
    status: 'done',
    createdAt: now,
    updatedAt: now,
  });
  storage.saveChatMessageProjection(thread, plan, 'plan-document-event', 'plan.completed');
  const message = (id: string, target = thread.id) =>
    ChatMessageSchema.parse({
      id,
      threadId: target,
      ordinal: 2,
      role: 'user',
      content: 'Continue',
      status: 'done',
      createdAt: now,
      updatedAt: now,
    });
  const accept = (value: ReturnType<typeof message>, commandId = value.id) =>
    storage.acceptChatTurnCommand({
      commandId: ChatCommandIdSchema.parse(commandId),
      messageEventId: `${commandId}:message`,
      requestEventId: `${commandId}:request`,
      message: value,
    });
  return { storage, path, directory, thread, turnId, plan, now, message, accept };
}

test('plan requests survive reopening and consumed requests cannot replay or close a newer request', () => {
  const f = planRequestFixture();
  let storage = f.storage;
  try {
    assert.equal(storage.getChatPlan(f.thread.id), undefined);
    const pending = storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest!;
    assert.equal(storage.getChatPlan(f.thread.id)?.id, f.plan.id);
    assert.equal(storage.navigation.get(f.thread.id)?.planReady, true);
    storage.close();
    storage = new RuntimeStorage(f.path);
    assert.deepEqual(storage.getChatThread(f.thread.id)?.pendingPlanRequest, pending);
    storage.dismissChatPlanRequest(f.thread.id, f.plan.id, 'stale-request');
    assert.equal(storage.getChatPlan(f.thread.id)?.id, f.plan.id);
    storage.dismissChatPlanRequest(f.thread.id, f.plan.id, pending.id);
    assert.equal(storage.navigation.get(f.thread.id)?.planReady, false);
    storage.dismissChatPlanRequest(f.thread.id, f.plan.id, pending.id);
    assert.equal(
      storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest,
      undefined,
    );
    const nextTurn = TurnIdSchema.parse('next-plan-turn');
    storage.saveChatThread({
      ...storage.getChatThread(f.thread.id)!,
      latestTurn: { ...f.thread.latestTurn!, turnId: nextTurn },
    });
    storage.saveChatMessageProjection(
      storage.getChatThread(f.thread.id)!,
      {
        ...f.plan,
        id: ChatMessageIdSchema.parse('new-plan-message'),
        turnId: nextTurn,
        logicalTurnId: nextTurn,
        ordinal: 3,
      },
      'new-plan-document',
      'plan.completed',
    );
    const newer = storage.createChatPlanRequest(f.thread.id, nextTurn).pendingPlanRequest!;
    storage.dismissChatPlanRequest(f.thread.id, f.plan.id, pending.id);
    assert.deepEqual(storage.getChatThread(f.thread.id)?.pendingPlanRequest, newer);
  } finally {
    storage.close();
    rmSync(f.directory, { recursive: true, force: true });
  }
});

test('only successful plan-mode turns with a valid current document create requests', () => {
  const f = planRequestFixture();
  try {
    for (const patch of [
      {
        turnConfiguration: { ...f.thread.turnConfiguration!, interactionMode: 'default' as const },
      },
      { latestTurn: { ...f.thread.latestTurn!, state: 'failed' as const } },
      { latestTurn: { ...f.thread.latestTurn!, state: 'interrupted' as const } },
      { status: 'running' as const },
      { agentTurn: { logicalTurnId: f.turnId, phase: 'waiting-agents' as const } },
    ]) {
      f.storage.saveChatThread({ ...f.thread, ...patch });
      assert.equal(
        f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest,
        undefined,
      );
    }
    f.storage.saveChatThread(f.thread);
    assert.equal(
      f.storage.createChatPlanRequest(f.thread.id, TurnIdSchema.parse('historical-turn'))
        .pendingPlanRequest,
      undefined,
    );
    f.storage.saveChatMessageProjection(
      f.thread,
      { ...f.plan, content: '' },
      'empty-plan',
      'plan.completed',
    );
    assert.equal(
      f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest,
      undefined,
    );
    f.storage.saveChatMessageProjection(
      f.thread,
      { ...f.plan, interrupted: true },
      'interrupted-plan',
      'plan.completed',
    );
    assert.equal(
      f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest,
      undefined,
    );
    f.storage.saveChatMessageProjection(f.thread, f.plan, 'valid-plan', 'plan.completed');
    assert.ok(f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest);
  } finally {
    f.storage.close();
    rmSync(f.directory, { recursive: true, force: true });
  }
});

test('ordinary accepted messages supersede requests without approving them and rejection preserves them', () => {
  const f = planRequestFixture();
  try {
    const pending = f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest!;
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.thread.id)!, status: 'running' });
    assert.throws(() => f.accept(f.message('rejected-message')), /current turn/);
    assert.deepEqual(f.storage.getChatThread(f.thread.id)?.pendingPlanRequest, pending);
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.thread.id)!, status: 'idle' });
    f.accept({ ...f.message('notification-message'), source: 'agent-notification' });
    assert.deepEqual(f.storage.getChatThread(f.thread.id)?.pendingPlanRequest, pending);
    f.storage.saveChatThread({ ...f.storage.getChatThread(f.thread.id)!, status: 'idle' });
    f.accept(f.message('follow-up-message'));
    assert.equal(f.storage.getChatThread(f.thread.id)?.pendingPlanRequest, undefined);
    assert.equal(f.storage.getChatThread(f.thread.id)?.implementedPlans, undefined);
    assert.equal(
      f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest,
      undefined,
    );
  } finally {
    f.storage.close();
    rmSync(f.directory, { recursive: true, force: true });
  }
});

for (const newChat of [false, true]) {
  test(`plan implementation atomically consumes its request and supports command replay (new Chat: ${newChat})`, () => {
    const f = planRequestFixture();
    try {
      const pending = f.storage.createChatPlanRequest(f.thread.id, f.turnId).pendingPlanRequest!;
      const targetId = newChat ? ThreadIdSchema.parse('plan-implementation-target') : f.thread.id;
      if (newChat)
        f.storage.createChatThread({
          ...f.thread,
          id: targetId,
          pendingPlanRequest: undefined,
          latestTurn: null,
          interactionMode: 'default',
        });
      const message = {
        ...f.message('implementation-message', targetId),
        document: {
          version: 1 as const,
          contexts: [],
          images: [],
          sourcePlan: { threadId: f.thread.id, messageId: f.plan.id, requestId: pending.id },
        },
      };
      assert.throws(
        () =>
          f.accept({
            ...message,
            document: {
              ...message.document,
              sourcePlan: { ...message.document.sourcePlan, requestId: 'stale' },
            },
          }),
        /no longer available/,
      );
      assert.equal(f.storage.getChatMessage(message.id), undefined);
      assert.deepEqual(f.storage.getChatThread(f.thread.id)?.pendingPlanRequest, pending);
      const result = f.accept(message);
      assert.equal(result.replayed, false);
      assert.equal(f.storage.getChatThread(f.thread.id)?.pendingPlanRequest, undefined);
      assert.deepEqual(f.storage.getChatThread(f.thread.id)?.implementedPlans, [
        { messageId: f.plan.id, targetThreadId: targetId, targetMessageId: message.id },
      ]);
      assert.equal(f.accept(message).replayed, true);
      assert.equal(f.storage.getChatThread(f.thread.id)?.implementedPlans?.length, 1);
      assert.throws(
        () => f.accept({ ...message, id: ChatMessageIdSchema.parse('second-implementation') }),
        /current turn|no longer available/,
      );
    } finally {
      f.storage.close();
      rmSync(f.directory, { recursive: true, force: true });
    }
  });
}

test('command directory migration and atomic batch deduplication preserve saved commands', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-command-directory-'));
  const path = join(directory, 'runtime.sqlite3');
  const projectId = ProjectIdSchema.parse('command-discovery');
  const now = '2026-10-20T00:00:00.000Z';
  const command = (name: string, workingDirectory = '.') => ({
    id: ScriptIdSchema.parse(randomUUID()),
    projectId,
    name,
    command: 'bun run test',
    workingDirectory,
    createdAt: now,
    updatedAt: now,
  });
  let storage: RuntimeStorage | undefined;
  try {
    storage = new RuntimeStorage(path);
    storage.saveProject({
      id: projectId,
      name: 'Discovery',
      rootPath: directory,
      vcs: 'none',
      createdAt: now,
      updatedAt: now,
    });
    const legacy = command('root');
    storage.saveScript(legacy);
    storage.close();
    storage = undefined;
    const old = new DatabaseSync(path);
    old.exec(
      'ALTER TABLE project_scripts DROP COLUMN working_directory; DELETE FROM schema_migrations WHERE version = 22;',
    );
    old.close();
    storage = new RuntimeStorage(path);
    assert.equal(storage.getScript(legacy.id)?.workingDirectory, '.');
    const one = command('app', 'packages/app');
    const two = command('same command', 'packages/app');
    const result = storage.saveNewScripts([one, two, command('root again')]);
    assert.equal(result.created.length, 1);
    assert.equal(result.skipped, 2);
    assert.equal(storage.saveNewScripts([one]).skipped, 1);
    assert.equal(storage.getScript(one.id)?.workingDirectory, 'packages/app');
    const invalid = { ...command('invalid'), projectId: ProjectIdSchema.parse('missing-project') };
    assert.throws(() => storage!.saveNewScripts([command('new', 'other'), invalid]));
    assert.equal(storage.listScripts(projectId).length, 2);
    storage.close();
    storage = new RuntimeStorage(path);
    assert.equal(storage.getScript(one.id)?.workingDirectory, 'packages/app');
  } finally {
    storage?.close();
    rmSync(directory, { recursive: true, force: true });
  }
});
