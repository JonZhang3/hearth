import { randomUUID } from 'node:crypto';
import { strict as assert } from 'node:assert';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import test from 'node:test';
import {
  SidebarPinInputSchema,
  SidebarMoveInputSchema,
  ChatCommandIdSchema,
  ChatAgentDescriptorSchema,
  ChatMessageIdSchema,
  CHAT_SNAPSHOT_ACTIVITY_LIMIT,
  CHAT_SNAPSHOT_MESSAGE_LIMIT,
  ChatMessageSchema,
  ChatThreadSchema,
  ChatThreadReadInputSchema,
  DEFAULT_COMMIT_MESSAGE_PROMPT,
  ProjectIdSchema,
  ScriptIdSchema,
  ProviderAccountIdSchema,
  ProviderInstanceConfigSchema,
  ProviderSessionSchema,
  SshTargetSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  WorkspaceTabGroupIdSchema,
} from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { ChatActivitySchema } from '@hearth/contracts';
import { ChatNavigationStorage } from './chat-navigation-storage.ts';

test('runtime storage persists Provider child descriptors and full timeline items', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-child-'));
  const databasePath = join(directory, 'runtime.sqlite');
  const createdAt = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('project-provider-child');
  const workspaceId = WorkspaceIdSchema.parse('workspace-provider-child');
  const threadId = ThreadIdSchema.parse('thread-provider-child');
  try {
    const storage = new RuntimeStorage(databasePath);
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
      id: 'agent-1',
      kind: 'provider',
      workspaceId,
      parentThreadId: threadId,
      parentAgentId: null,
      threadId: null,
      providerInstanceId: null,
      providerKind: 'claude',
      modelId: null,
      title: 'Explore',
      description: 'Inspect the project',
      detailMode: 'provider-timeline',
      status: 'running',
      createdAt,
      updatedAt: createdAt,
    });
    const message = ChatMessageSchema.parse({
      id: 'agent-message-1',
      threadId,
      ordinal: 0,
      role: 'assistant',
      content: 'Working',
      status: 'streaming',
      createdAt,
      updatedAt: createdAt,
    });
    const activity = ChatActivitySchema.parse({
      id: 'agent-activity-1',
      threadId,
      ordinal: 1,
      kind: 'tool',
      eventType: 'item.started',
      status: 'running',
      title: 'Read',
      payload: {},
      createdAt,
      updatedAt: createdAt,
    });
    storage.saveChatProviderAgentProjection(agent, 'agent-message-event', 'content.delta', message);
    storage.saveChatProviderAgentProjection(agent, 'agent-tool-event', 'item.started', activity);
    storage.close();

    const reopened = new RuntimeStorage(databasePath);
    const snapshot = reopened.getChatProviderAgentSnapshot(threadId, agent.id);
    assert.equal(snapshot?.agent.title, 'Explore');
    assert.deepEqual(snapshot?.messages, [message]);
    assert.deepEqual(snapshot?.activities, [activity]);
    assert.equal(snapshot?.snapshotSequence, 3);
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('child pages span large histories with a stable mixed-item cursor', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-child-'));
  const databasePath = join(directory, 'runtime.sqlite');
  const createdAt = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('project-provider-child');
  const workspaceId = WorkspaceIdSchema.parse('workspace-provider-child');
  const threadId = ThreadIdSchema.parse('thread-provider-child');
  try {
    const storage = new RuntimeStorage(databasePath);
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
      id: 'agent-1',
      kind: 'provider',
      workspaceId,
      parentThreadId: threadId,
      parentAgentId: null,
      threadId: null,
      providerInstanceId: null,
      providerKind: 'claude',
      modelId: null,
      title: 'Explore',
      description: 'Inspect the project',
      detailMode: 'provider-timeline',
      status: 'running',
      createdAt,
      updatedAt: createdAt,
    });
    const message = ChatMessageSchema.parse({
      id: 'agent-message-1',
      threadId,
      ordinal: 0,
      role: 'assistant',
      content: 'Working',
      status: 'streaming',
      createdAt,
      updatedAt: createdAt,
    });
    const activity = ChatActivitySchema.parse({
      id: 'agent-activity-1',
      threadId,
      ordinal: 1,
      kind: 'tool',
      eventType: 'item.started',
      status: 'running',
      title: 'Read',
      payload: {},
      createdAt,
      updatedAt: createdAt,
    });
    storage.saveChatProviderAgentProjection(agent, 'agent-message-event', 'content.delta', message);
    storage.saveChatProviderAgentProjection(agent, 'agent-tool-event', 'item.started', activity);
    const sqlite = new DatabaseSync(databasePath);
    sqlite.exec('BEGIN');
    const insert = sqlite.prepare(
      'INSERT INTO chat_provider_agent_messages VALUES (?, ?, ?, ?, ?, ?)',
    );
    for (let index = 2; index < 20_210; index++) {
      const row = { ...message, id: `row-${index}`, ordinal: index, status: 'done' };
      insert.run(threadId, agent.id, row.id, JSON.stringify(row), createdAt, createdAt);
    }
    sqlite.exec('COMMIT');
    sqlite.close();
    const tail = storage.getChatProviderAgentSnapshot(threadId, agent.id)!;
    assert.equal(tail.messages.length, 200);
    assert.equal(tail.messages.at(-1)?.ordinal, 20_209);
    assert.equal(tail.page?.hasOlder, true);
    const before = storage.getChatProviderAgentSnapshot(threadId, agent.id, {
      direction: 'before',
      cursor: tail.page!.startCursor!,
      limit: 500,
    })!;
    assert.equal(before.messages.at(-1)?.ordinal, 20_009);
    const after = storage.getChatProviderAgentSnapshot(threadId, agent.id, {
      direction: 'after',
      cursor: before.page!.endCursor!,
    })!;
    assert.deepEqual(after.messages, tail.messages);
    let page = before;
    let count = 200;
    while (true) {
      count += page.messages.length + page.activities.length;
      if (!page.page?.hasOlder) break;
      page = storage.getChatProviderAgentSnapshot(threadId, agent.id, {
        direction: 'before',
        cursor: page.page.startCursor!,
        limit: 500,
      })!;
    }
    assert.equal(count, 20_210);
    assert.equal(page.activities[0]?.id, activity.id);
    assert.throws(() =>
      storage.getChatAgentPage(threadId, 'other', {
        direction: 'before',
        cursor: tail.page!.startCursor!,
      }),
    );
    assert.throws(() =>
      storage.getChatAgentPage(threadId, agent.id, { direction: 'before', cursor: 'broken' }),
    );
    assert.equal(storage.getChatProviderAgentPendingItems(threadId, agent.id).messages.length, 1);
    assert.equal(storage.getChatProviderAgentPendingItems(threadId, agent.id).activities.length, 1);
    storage.close();
    const reopened = new RuntimeStorage(databasePath);
    assert.deepEqual(reopened.getChatProviderAgentSnapshot(threadId, agent.id)?.page, tail.page);
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('managed Agent reports use the latest visible assistant response', () => {
  const storage = new RuntimeStorage(':memory:');
  const createdAt = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('project-agent-report');
  const workspaceId = WorkspaceIdSchema.parse('workspace-agent-report');
  const threadId = ThreadIdSchema.parse('thread-agent-report');
  storage.saveProject({
    id: projectId,
    name: 'Agent report',
    rootPath: '/tmp/agent-report',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/agent-report',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const thread = storage.createChatThread(
    ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Agent report',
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
  const save = (input: {
    id: string;
    stream: 'assistant' | 'reasoning';
    content: string;
    createdAt: string;
    lastContentAt: string;
  }) =>
    storage.saveChatMessageProjection(
      thread,
      ChatMessageSchema.parse({
        ...input,
        threadId,
        role: 'assistant',
        status: 'done',
        updatedAt: input.lastContentAt,
      }),
      `event-${input.id}`,
      'content.completed',
    );

  save({
    id: 'visible-newest',
    stream: 'assistant',
    content: 'Final visible response',
    createdAt: '2026-01-01T00:00:01.000Z',
    lastContentAt: '2026-01-01T00:00:04.000Z',
  });
  save({
    id: 'reasoning-later-row',
    stream: 'reasoning',
    content: 'Internal reasoning',
    createdAt: '2026-01-01T00:00:03.000Z',
    lastContentAt: '2026-01-01T00:00:03.000Z',
  });
  save({
    id: 'visible-older-content',
    stream: 'assistant',
    content: 'Older visible response',
    createdAt: '2026-01-01T00:00:02.000Z',
    lastContentAt: '2026-01-01T00:00:02.000Z',
  });

  assert.equal(storage.getLatestChatAssistantContent(threadId), 'Final visible response');
  storage.close();
});

test('detaching a managed child preserves its work and releases the parent Turn', () => {
  const storage = new RuntimeStorage(':memory:');
  const createdAt = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('project-detach-child');
  const workspaceId = WorkspaceIdSchema.parse('workspace-detach-child');
  const parentId = ThreadIdSchema.parse('thread-detach-parent');
  const childId = ThreadIdSchema.parse('thread-detach-child');
  const turnId = TurnIdSchema.parse('turn-detach-parent');
  storage.saveProject({
    id: projectId,
    name: 'Detach child',
    rootPath: '/tmp/detach-child',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/detach-child',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  const parent = storage.createChatThread(
    ChatThreadSchema.parse({
      id: parentId,
      workspaceId,
      title: 'Parent',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turnId, phase: 'waiting-agents' },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const child = storage.createChatThread(
    ChatThreadSchema.parse({
      ...parent,
      id: childId,
      title: 'Child',
      parentThreadId: parentId,
      createdBy: 'agent',
      status: 'idle',
      agentTurn: null,
    }),
  );
  storage.enqueueChatAgentCommand({
    id: 'running-child-command',
    parentThreadId: parentId,
    threadId: childId,
    rootThreadId: parentId,
    rootTurnId: turnId,
    ownerTurnId: turnId,
    kind: 'task',
    prompt: 'Continue running',
    status: 'running',
    createdAt,
    updatedAt: createdAt,
  });
  storage.enqueueChatAgentCommand({
    id: 'queued-child-command',
    parentThreadId: parentId,
    threadId: childId,
    rootThreadId: parentId,
    rootTurnId: turnId,
    ownerTurnId: turnId,
    kind: 'task',
    prompt: 'Continue queued work',
    status: 'pending',
    createdAt,
    updatedAt: createdAt,
  });

  const detached = storage.detachChatAgent({
    ...child,
    parentThreadId: null,
    updatedAt: '2026-01-01T00:00:01.000Z',
  });

  assert.equal(detached.parentThreadId, null);
  const historical = storage.listChatAgentExecutionActivities(parentId, turnId);
  assert.equal(historical.length, 2);
  assert.ok(historical.every((entry) => (entry.payload.agent as any).status === 'canceled'));
  assert.equal(storage.getHistoricalChatAgent(parentId, childId)?.threadId, childId);

  assert.deepEqual(storage.listActiveChatAgentCommands(parentId, turnId), []);
  assert.deepEqual(storage.activeChatAgentCommand(childId), {
    id: 'running-child-command',
    parentThreadId: childId,
    threadId: childId,
    rootThreadId: childId,
    kind: 'task',
    prompt: 'Continue running',
    status: 'running',
    createdAt,
    updatedAt: '2026-01-01T00:00:01.000Z',
  });
  assert.deepEqual(storage.nextChatAgentCommand(childId), {
    id: 'queued-child-command',
    parentThreadId: childId,
    threadId: childId,
    rootThreadId: childId,
    kind: 'task',
    prompt: 'Continue queued work',
    status: 'pending',
    createdAt,
    updatedAt: '2026-01-01T00:00:01.000Z',
  });
  storage.close();
});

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

test('projects remain in addition order when timestamps match or updates change', () => {
  const storage = new RuntimeStorage(':memory:');
  const firstProjectId = ProjectIdSchema.parse('first-project');
  const secondProjectId = ProjectIdSchema.parse('second-project');
  const createdAt = '2026-09-10T00:00:00.000Z';
  storage.saveProject({
    id: firstProjectId,
    name: 'Zeta',
    rootPath: '/tmp/first-project',
    vcs: 'none',
    createdAt,
    updatedAt: '2026-09-17T00:00:00.000Z',
  });
  storage.saveProject({
    id: secondProjectId,
    name: 'Alpha',
    rootPath: '/tmp/second-project',
    vcs: 'none',
    createdAt,
    updatedAt: '2026-09-11T00:00:00.000Z',
  });

  assert.deepEqual(
    storage.listProjects().map(({ project }) => project.id),
    [firstProjectId, secondProjectId],
  );
  storage.close();
});

test('repository metadata refresh preserves the Project name', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-metadata-refresh');
  const createdAt = '2026-09-10T00:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Original',
    rootPath: '/tmp/original',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.updateProjectName(projectId, 'Renamed');

  storage.updateProjectRepositoryMetadata({
    id: projectId,
    rootPath: '/tmp/resolved',
    vcs: 'git',
    updatedAt: '2026-09-17T00:00:00.000Z',
  });

  assert.deepEqual(storage.getProject(projectId), {
    id: projectId,
    name: 'Renamed',
    rootPath: '/tmp/resolved',
    vcs: 'git',
    iconPreference: { kind: 'automatic' },
    automaticIcon: null,
    createdAt,
    updatedAt: '2026-09-17T00:00:00.000Z',
  });
  storage.close();
});

test('repository metadata refresh preserves Project icon presentation and automatic snapshot', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-icon-presentation');
  const createdAt = '2026-09-10T00:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Icon',
    rootPath: '/tmp/icon',
    vcs: 'git',
    createdAt,
    updatedAt: createdAt,
  });
  storage.updateProjectAutomaticIcon(projectId, {
    source: 'local',
    mimeType: 'image/png',
    revision: 'a'.repeat(64),
  });
  storage.updateProjectPresentation(projectId, 'Icon', {
    kind: 'icon',
    name: 'code',
    color: 'blue',
  });

  storage.updateProjectRepositoryMetadata({
    id: projectId,
    rootPath: '/tmp/icon-resolved',
    vcs: 'git',
    updatedAt: '2026-09-19T00:00:00.000Z',
  });

  assert.deepEqual(storage.getProject(projectId)?.iconPreference, {
    kind: 'icon',
    name: 'code',
    color: 'blue',
  });
  assert.deepEqual(storage.getProject(projectId)?.automaticIcon, {
    source: 'local',
    mimeType: 'image/png',
    revision: 'a'.repeat(64),
  });
  storage.close();
});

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

test('navigation lists all conversations in one indexed ordered query', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('navigation-project');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Navigation',
    rootPath: '/tmp/navigation',
    vcs: 'git',
    createdAt: now,
    updatedAt: now,
  });
  const workspaces = Array.from({ length: 100 }, (_, index) => ({
    id: WorkspaceIdSchema.parse(`navigation-workspace-${index}`),
    projectId,
    path: `/tmp/navigation/${index}`,
    branch: 'main',
    head: 'abc',
    isMainWorktree: index === 0,
    availability: 'available' as const,
  }));
  storage.syncWorkspaces(projectId, workspaces);
  for (const workspace of workspaces)
    for (let index = 0; index < 100; index++)
      storage.createChatThread(
        ChatThreadSchema.parse({
          id: `${workspace.id}:thread-${String(index).padStart(3, '0')}`,
          workspaceId: workspace.id,
          title: `Conversation ${index}`,
          providerInstanceId: null,
          modelId: null,
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 1,
          configurationLocked: true,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt: now,
          updatedAt: now,
        }),
      );
  const database = (storage as unknown as { database: DatabaseSync }).database;
  const workspaceId = workspaces[0]!.id;
  const rows = storage.navigation.list(workspaceId);
  assert.equal(rows.length, 100);
  assert.equal(rows[0]!.thread.id, `${workspaceId}:thread-099`);
  const plan = database
    .prepare(
      'EXPLAIN QUERY PLAN SELECT n.thread_id FROM chat_navigation n WHERE n.workspace_id = ? AND n.archived = 0 ORDER BY n.sort_at DESC, n.thread_id DESC',
    )
    .all(workspaceId) as { detail: string }[];
  assert.ok(plan.some((row) => row.detail.includes('chat_navigation_order')));
  assert.ok(!plan.some((row) => row.detail.includes('USE TEMP B-TREE FOR ORDER BY')));
  storage.navigation.setOpen(workspaceId, [rows.at(-1)!.thread.id]);
  assert.equal(storage.navigation.listActive().length, 1);
  const removed = rows[10]!;
  storage.commitChatArchive({ ...removed.thread, archivedAt: now });
  storage.deleteArchivedChat(removed.thread.id);
  assert.equal(storage.navigation.list(workspaceId).length, 99);
  storage.close();
});

test('navigation hides attached children in their parent workspace and exposes detached or cross-workspace roots', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('navigation-children-project');
  const parentWorkspaceId = WorkspaceIdSchema.parse('navigation-parent-workspace');
  const childWorkspaceId = WorkspaceIdSchema.parse('navigation-child-workspace');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Navigation children',
    rootPath: '/tmp/navigation-children',
    vcs: 'none',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: parentWorkspaceId,
      projectId,
      path: '/tmp/navigation-children/parent',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
    {
      id: childWorkspaceId,
      projectId,
      path: '/tmp/navigation-children/child',
      branch: null,
      head: null,
      isMainWorktree: false,
      availability: 'available',
    },
  ]);
  const parent = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'navigation-parent',
      workspaceId: parentWorkspaceId,
      title: 'Parent',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: now,
      updatedAt: now,
    }),
  );
  const attached = storage.createChatThread(
    ChatThreadSchema.parse({
      ...parent,
      id: 'navigation-attached-child',
      title: 'Attached child',
      parentThreadId: parent.id,
      createdBy: 'agent',
    }),
  );
  const crossWorkspace = storage.createChatThread(
    ChatThreadSchema.parse({
      ...attached,
      id: 'navigation-cross-workspace-child',
      workspaceId: childWorkspaceId,
      title: 'Cross-workspace child',
    }),
  );

  assert.deepEqual(
    storage.navigation.list(parentWorkspaceId).map((row) => row.thread.id),
    [parent.id],
  );
  assert.equal(storage.navigation.get(attached.id), undefined);
  assert.deepEqual(
    storage.navigation.list(childWorkspaceId).map((row) => row.thread.id),
    [crossWorkspace.id],
  );

  storage.saveChatThread({ ...attached, parentThreadId: null });
  assert.deepEqual(
    storage.navigation.list(parentWorkspaceId).map((row) => row.thread.id),
    [parent.id, attached.id],
  );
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

test('navigation ignores streamed timestamps for populated Chats and keeps empty Chats ordered', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('navigation-sort-project');
  const workspaceId = WorkspaceIdSchema.parse('navigation-sort-workspace');
  const initialTime = '2026-09-10T00:00:00.000Z';
  const laterTime = '2026-09-10T12:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Sort',
    rootPath: '/tmp/navigation-sort',
    vcs: 'none',
    createdAt: initialTime,
    updatedAt: initialTime,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/navigation-sort',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);

  const populated = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'navigation-populated',
      workspaceId,
      title: 'Populated',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: 'navigation-turn',
      draft: '',
      createdAt: initialTime,
      updatedAt: initialTime,
    }),
  );
  const populatedBefore = storage.navigation.get(populated.id)!;
  const versionBeforeDelta = storage.navigation.version(workspaceId);
  storage.saveChatThread({ ...populated, updatedAt: laterTime });
  assert.equal(storage.navigation.version(workspaceId), versionBeforeDelta);
  assert.equal(storage.navigation.get(populated.id)?.sortAt, populatedBefore.sortAt);

  const empty = storage.createChatThread(
    ChatThreadSchema.parse({
      id: 'navigation-empty',
      workspaceId,
      title: 'Empty',
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt: initialTime,
      updatedAt: initialTime,
    }),
  );
  storage.navigation.setOpen(workspaceId, [empty.id]);
  const versionBeforeEmptyUpdate = storage.navigation.version(workspaceId);
  for (const draft of ['H', 'He', 'Hello']) {
    const current = storage.getChatThread(empty.id)!;
    const saved = storage.updateChatDraft(empty.id, current.draftRevision, draft);
    assert.equal(saved.draft, draft);
    assert.equal(saved.draftRevision, current.draftRevision + 1);
    assert.notEqual(saved.updatedAt, initialTime);
    assert.equal(storage.navigation.get(empty.id)?.sortAt, initialTime);
    assert.equal(storage.navigation.version(workspaceId), versionBeforeEmptyUpdate);
  }
  storage.saveChatThread({ ...storage.getChatThread(empty.id)!, updatedAt: laterTime });
  assert.equal(storage.navigation.get(empty.id)?.sortAt, laterTime);
  assert.equal(storage.navigation.version(workspaceId), versionBeforeEmptyUpdate + 1);
  storage.close();
});

test('navigation backfill resumes missing batches and rebuilds durable pending membership', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('backfill-project');
  const workspaceId = WorkspaceIdSchema.parse('backfill-workspace');
  const now = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Backfill',
    rootPath: '/tmp/backfill',
    vcs: 'none',
    createdAt: now,
    updatedAt: now,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/backfill',
      branch: null,
      head: null,
      isMainWorktree: true,
      availability: 'available',
    },
  ]);
  for (let index = 0; index < 600; index++)
    storage.createChatThread(
      ChatThreadSchema.parse({
        id: `backfill-${index}`,
        workspaceId,
        title: 'Backfill',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 1,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
  const thread = storage.getChatThread(ThreadIdSchema.parse('backfill-599'))!;
  storage.saveChatActivityProjection(
    thread,
    ChatActivitySchema.parse({
      id: 'backfill-question',
      threadId: thread.id,
      kind: 'user-input',
      eventType: 'userInput.requested',
      title: 'Question',
      status: 'pending',
      payload: {},
      createdAt: now,
      updatedAt: now,
    }),
    'backfill-event',
  );
  const database = (storage as unknown as { database: DatabaseSync }).database;
  database.prepare('DELETE FROM chat_navigation WHERE thread_id != ?').run('backfill-0');
  const rebuilt = new ChatNavigationStorage(database);
  assert.equal(
    (database.prepare('SELECT count(*) AS count FROM chat_navigation').get() as { count: number })
      .count,
    600,
  );
  assert.equal(rebuilt.listActive()[0]?.thread.id, thread.id);
  assert.equal(rebuilt.listActive()[0]?.input, true);
  const version = rebuilt.version(workspaceId);
  new ChatNavigationStorage(database);
  assert.equal(rebuilt.version(workspaceId), version);
  storage.close();
});

test('runtime storage creates the current schema from an empty database', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    storage.close();

    const inspected = new DatabaseSync(path);
    const names = (
      inspected.prepare("SELECT name FROM sqlite_master WHERE type = 'table'").all() as Array<{
        name: string;
      }>
    ).map(({ name }) => name);
    assert.ok(names.includes('projects'));
    assert.ok(names.includes('workspaces'));
    assert.ok(names.includes('workspace_sessions'));
    assert.ok(names.includes('application_session'));
    assert.ok(names.includes('ssh_targets'));
    assert.ok(names.includes('terminal_agent_recovery'));
    assert.ok(names.includes('chat_agent_commands'));
    assert.ok(names.includes('chat_agent_notifications'));
    assert.ok(names.includes('chat_provider_agents'));
    assert.ok(names.includes('chat_provider_agent_messages'));
    assert.ok(names.includes('chat_provider_agent_activities'));
    assert.ok(names.includes('provider_accounts'));
    assert.ok(names.includes('provider_account_selections'));
    assert.ok(names.includes('provider_codex_reset_attempts'));
    assert.ok(names.includes('project_scripts'));
    assert.deepEqual(
      (
        inspected.prepare('SELECT version FROM schema_migrations ORDER BY version').all() as Array<{
          version: number;
        }>
      ).map(({ version }) => version),
      [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24],
    );
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage retains one ambiguous Codex reset attempt per account', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex-reset-storage',
    kind: 'codex',
    displayName: 'Codex',
    enabled: true,
    binaryPath: 'codex',
  });
  storage.upsertProvider(config);
  storage.saveCodexResetAttempt({
    providerInstanceId: config.instanceId,
    accountId: null,
    requestId: 'request-1',
    offerRevision: 'offer-1',
    createdAt: '2026-09-29T00:00:00.000Z',
  });
  assert.deepEqual(storage.getCodexResetAttempt(config.instanceId, null), {
    providerInstanceId: config.instanceId,
    accountId: null,
    requestId: 'request-1',
    offerRevision: 'offer-1',
    createdAt: '2026-09-29T00:00:00.000Z',
  });
  storage.deleteCodexResetAttempt(config.instanceId, null);
  assert.equal(storage.getCodexResetAttempt(config.instanceId, null), undefined);
  storage.close();
});

test('runtime storage persists Project scripts and cascades them with the Project', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-project-scripts-'));
  try {
    const storage = new RuntimeStorage(join(directory, 'runtime.sqlite3'));
    const projectId = ProjectIdSchema.parse('project-scripts');
    const scriptId = ScriptIdSchema.parse('7f3e1aa0-f50a-4bb7-8991-550d80951ef1');
    const createdAt = '2026-09-28T00:00:00.000Z';
    storage.saveProject({
      id: projectId,
      name: 'Scripts',
      rootPath: directory,
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    storage.saveScript({
      id: scriptId,
      projectId,
      name: 'Develop',
      command: 'bun run dev',
      createdAt,
      updatedAt: createdAt,
    });

    assert.equal(storage.getScript(scriptId)?.name, 'Develop');
    assert.deepEqual(
      storage.listScripts(projectId).map(({ id }) => id),
      [scriptId],
    );
    assert.equal(storage.deleteProject(projectId), true);
    assert.equal(storage.getScript(scriptId), undefined);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage migration preserves commands while removing legacy Script kinds', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-project-script-kind-migration-'));
  const path = join(directory, 'runtime.sqlite3');
  const projectId = ProjectIdSchema.parse('project-script-migration');
  const scriptId = ScriptIdSchema.parse('40a93ca1-fc27-43b9-a576-c905606a86d0');
  const createdAt = '2026-09-28T00:00:00.000Z';
  try {
    const initial = new RuntimeStorage(path);
    initial.saveProject({
      id: projectId,
      name: 'Commands',
      rootPath: directory,
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    initial.close();

    const legacy = new DatabaseSync(path);
    legacy.exec(`
      DELETE FROM schema_migrations WHERE version IN (9, 22);
      ALTER TABLE project_scripts RENAME TO project_scripts_current;
      CREATE TABLE project_scripts (
        id TEXT PRIMARY KEY,
        project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
        name TEXT NOT NULL,
        command TEXT NOT NULL,
        kind TEXT NOT NULL CHECK (kind IN ('command', 'service')),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      DROP TABLE project_scripts_current;
      CREATE INDEX project_scripts_project_created
        ON project_scripts(project_id, created_at);
    `);
    legacy
      .prepare(
        `INSERT INTO project_scripts(id, project_id, name, command, kind, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?)`,
      )
      .run(scriptId, projectId, 'Develop', 'bun run dev', 'service', createdAt, createdAt);
    legacy.close();

    const migrated = new RuntimeStorage(path);
    assert.deepEqual(migrated.getScript(scriptId), {
      id: scriptId,
      projectId,
      name: 'Develop',
      command: 'bun run dev',
      workingDirectory: '.',
      createdAt,
      updatedAt: createdAt,
    });
    migrated.close();

    const inspected = new DatabaseSync(path);
    const columns = inspected.prepare('PRAGMA table_info(project_scripts)').all() as Array<{
      name: string;
    }>;
    assert.equal(
      columns.some(({ name }) => name === 'kind'),
      false,
    );
    assert.deepEqual(
      (
        inspected.prepare('SELECT version FROM schema_migrations ORDER BY version').all() as Array<{
          version: number;
        }>
      ).map(({ version }) => version),
      [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24],
    );
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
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

test('runtime storage persists a full Provider snapshot independently from the legacy model catalog', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'opencode',
    kind: 'opencode',
    displayName: 'OpenCode',
    enabled: true,
    binaryPath: 'opencode',
  });
  storage.upsertProvider(config);
  const checkedAt = '2026-01-01T00:00:00.000Z';
  storage.saveProviderSnapshotCache({
    instanceId: config.instanceId,
    kind: config.kind,
    configFingerprint: 'fingerprint',
    checkedAt,
    snapshot: {
      instanceId: config.instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'ready',
      installed: true,
      auth: { status: 'not_required' },
      version: '1.0.0',
      models: [],
      capabilities: {
        provider: 'opencode',
        resume: true,
        features: [],
      },
      checkedAt,
    },
  });
  assert.equal(storage.getProviderSnapshotCache(config.instanceId)?.snapshot.status, 'ready');
  assert.deepEqual(storage.getProviderSnapshotCache(config.instanceId)?.snapshot.models, []);
  assert.equal(storage.getProviderModelCatalog(config.instanceId), undefined);
  storage.close();
});

test('runtime storage rejects unsupported migration versions without rewriting the database', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const unsupported = new DatabaseSync(path);
    unsupported.exec(`
      CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
      INSERT INTO schema_migrations VALUES (25, datetime('now'));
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
      [25],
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

test('runtime storage persists non-secret SSH target configuration', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const target = SshTargetSchema.parse({
      id: 'ssh-1',
      label: 'Build host',
      source: 'manual',
      host: 'build.example',
      port: 22,
      username: 'deploy',
      identityFile: '/keys/deploy',
      identitiesOnly: true,
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    });
    storage.saveSshTarget(target);
    assert.deepEqual(storage.getSshTarget(target.id), target);
    assert.equal(storage.listSshTargets().length, 1);
    assert.equal(storage.deleteSshTarget(target.id), true);
    assert.equal(storage.getSshTarget(target.id), undefined);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage inserts Provider defaults without replacing user settings', () => {
  const storage = new RuntimeStorage(':memory:');
  const initial = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex',
    kind: 'codex',
    displayName: 'Codex',
    enabled: false,
    binaryPath: '/custom/codex',
  });
  storage.upsertProvider(initial);
  storage.insertProviderIfMissing(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    }),
  );
  assert.deepEqual(storage.listProviders(), [initial]);
  storage.close();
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

test('atomic Chat creation prunes an empty Thread displaced from the preview slot', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-preview-chat');
  const workspaceId = WorkspaceIdSchema.parse('workspace-preview-chat');
  const createdAt = new Date(0).toISOString();
  storage.saveProject({
    id: projectId,
    name: 'Preview Chat',
    rootPath: '/tmp/preview-chat',
    vcs: 'git',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/preview-chat',
      branch: 'main',
      head: 'abc',
      isMainWorktree: true,
      availability: 'available',
    },
  ]);

  const firstThread = ChatThreadSchema.parse({
    id: ThreadIdSchema.parse('preview-thread-first'),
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
  const firstSession = WorkspaceSessionSchema.parse({
    ...baseSession,
    tabs: [
      {
        id: 'preview-tab-first',
        kind: 'chat',
        title: 'New Chat',
        status: 'ready',
        workspaceId,
        threadId: firstThread.id,
        createdAt,
      },
    ],
    activeTabId: 'preview-tab-first',
    tabGroups: [
      {
        ...baseSession.tabGroups[0]!,
        tabIds: ['preview-tab-first'],
        activeTabId: 'preview-tab-first',
        previewTabId: 'preview-tab-first',
      },
    ],
  });
  storage.createChatThreadWithWorkspaceSession(firstThread, firstSession);

  const secondThread = ChatThreadSchema.parse({
    ...firstThread,
    id: ThreadIdSchema.parse('preview-thread-second'),
  });
  const secondSession = WorkspaceSessionSchema.parse({
    ...firstSession,
    tabs: [
      {
        id: 'preview-tab-second',
        kind: 'chat',
        title: 'New Chat',
        status: 'ready',
        workspaceId,
        threadId: secondThread.id,
        createdAt,
      },
    ],
    activeTabId: 'preview-tab-second',
    tabGroups: [
      {
        ...firstSession.tabGroups[0]!,
        tabIds: ['preview-tab-second'],
        activeTabId: 'preview-tab-second',
        previewTabId: 'preview-tab-second',
      },
    ],
  });
  storage.createChatThreadWithWorkspaceSession(secondThread, secondSession);

  assert.equal(storage.getChatThread(firstThread.id), undefined);
  assert.equal(storage.getChatThread(secondThread.id)?.id, secondThread.id);
  assert.deepEqual(
    storage.listChatThreads(workspaceId).map(({ id }) => id),
    [secondThread.id],
  );
  storage.close();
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

test('runtime storage binds a Hearth-created Provider session once its native cursor is known', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('provider-session-project');
  const workspaceId = WorkspaceIdSchema.parse('provider-session-workspace');
  const threadId = ThreadIdSchema.parse('provider-session-thread');
  const createdAt = '2026-09-17T08:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'Session',
    rootPath: '/tmp/provider-session',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/provider-session',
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
      title: 'Created in Hearth',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: TurnIdSchema.parse('provider-session-turn'),
      draft: '',
      createdAt,
      updatedAt: createdAt,
    }),
  );

  storage.saveSession(
    ProviderSessionSchema.parse({
      threadId,
      providerInstanceId: 'codex',
      provider: 'codex',
      status: 'running',
      cwd: '/tmp/provider-session',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-created-in-hearth' },
      activeTurnId: 'provider-session-turn',
      createdAt,
      updatedAt: createdAt,
    }),
  );

  const binding = storage.getProviderHistoryBinding(threadId);
  assert.equal(binding?.providerInstanceId, 'codex');
  assert.equal(binding?.nativeSessionId, 'native-created-in-hearth');
  assert.equal(binding?.threadId, threadId);
  assert.equal(binding?.synchronizedAt, '1970-01-01T00:00:00.000Z');
  assert.equal(binding?.activatedAt, createdAt);
  assert.equal(binding?.nativeUpdatedAt, null);
  assert.equal(binding?.lastSyncError, null);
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

test('provider history reuses the local contextual user message through native Turn identity', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('provider-context-project');
  const workspaceId = WorkspaceIdSchema.parse('provider-context-workspace');
  const threadId = ThreadIdSchema.parse('provider-context-thread');
  const localTurnId = TurnIdSchema.parse('local-turn');
  const createdAt = '2026-09-14T08:00:00.000Z';
  storage.saveProject({
    id: projectId,
    name: 'History',
    rootPath: '/tmp/provider-context',
    vcs: 'none',
    createdAt,
    updatedAt: createdAt,
  });
  storage.syncWorkspaces(projectId, [
    {
      id: workspaceId,
      projectId,
      path: '/tmp/provider-context',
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
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  const session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId: 'codex',
    provider: 'codex',
    status: 'ready',
    cwd: '/tmp/provider-context',
    runtimeMode: 'provider-default',
    modelSelection: { instanceId: 'codex', model: 'gpt-5', options: {} },
    resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    createdAt,
    updatedAt: createdAt,
  });
  storage.importProviderHistory('codex', 'native-thread', thread, session, [], []);

  const document = {
    version: 1 as const,
    contexts: [
      {
        id: '4f4269d0-1150-43d3-b8ce-289881933367',
        kind: 'file' as const,
        label: 'src/file.ts',
        text: 'Selected file contents',
      },
    ],
    images: [],
  };
  const localMessage = ChatMessageSchema.parse({
    id: 'local-context-message',
    threadId,
    turnId: localTurnId,
    ordinal: 0,
    role: 'user',
    content: 'Review this file',
    document,
    status: 'done',
    createdAt,
    updatedAt: createdAt,
  });
  storage.saveChatMessageProjection(
    { ...storage.getChatThread(threadId)!, nextOrdinal: 1 },
    localMessage,
    'local-context-event',
    'message.turn-assigned',
  );
  storage.saveTurn(threadId, localTurnId, 'completed', createdAt, { turnId: 'native-turn' });
  assert.equal(storage.getProviderTurnIdByNativeTurn(threadId, 'native-turn'), localTurnId);

  const expandedNativeMessage = ChatMessageSchema.parse({
    id: 'native-context-message',
    threadId,
    turnId: TurnIdSchema.parse('old-projected-turn'),
    ordinal: 0,
    role: 'user',
    content: 'Review this file\n\nSelected file contents',
    status: 'done',
    createdAt,
    updatedAt: createdAt,
  });
  storage.importProviderHistory(
    'codex',
    'native-thread',
    storage.getChatThread(threadId)!,
    session,
    [{ nativeKey: 'native-user', value: expandedNativeMessage }],
    [],
  );
  assert.equal(storage.getChatSnapshot(threadId)?.messages.length, 2);

  storage.importProviderHistory(
    'codex',
    'native-thread',
    storage.getChatThread(threadId)!,
    session,
    [{ nativeKey: 'native-user', value: { ...expandedNativeMessage, turnId: localTurnId } }],
    [],
  );
  const messages = storage.getChatSnapshot(threadId)?.messages ?? [];
  assert.equal(messages.length, 1);
  assert.equal(messages[0]?.id, localMessage.id);
  assert.equal(messages[0]?.content, localMessage.content);
  assert.deepEqual(messages[0]?.document, document);
  assert.equal(
    storage.getProviderHistoryProjection('codex', null, 'native-thread', 'native-user', 'message'),
    localMessage.id,
  );
  storage.close();
});

test('runtime storage returns deterministic bounded Chat timeline windows', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-window-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-window');
    const workspaceId = WorkspaceIdSchema.parse('workspace-window');
    const threadId = ThreadIdSchema.parse('thread-window');
    const createdAt = '2026-01-01T00:00:00.000Z';
    storage.saveProject({
      id: projectId,
      name: 'Window',
      rootPath: '/tmp/window',
      vcs: 'git',
      createdAt,
      updatedAt: createdAt,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/tmp/window',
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
        title: 'Window',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: CHAT_SNAPSHOT_MESSAGE_LIMIT + 1,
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
    const insertMessage = database.prepare(
      'INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)',
    );
    const insertActivity = database.prepare(
      'INSERT INTO chat_activities(activity_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)',
    );
    database.exec('BEGIN');
    for (let index = 0; index <= CHAT_SNAPSHOT_MESSAGE_LIMIT; index += 1) {
      const id = `message-${String(index).padStart(5, '0')}`;
      insertMessage.run(
        id,
        threadId,
        JSON.stringify({
          id,
          threadId,
          role: 'assistant',
          stream: 'assistant',
          content: id,
          status: 'done',
          createdAt,
          updatedAt: createdAt,
        }),
        createdAt,
        createdAt,
      );
    }
    for (let index = 0; index <= CHAT_SNAPSHOT_ACTIVITY_LIMIT; index += 1) {
      const id = `activity-${String(index).padStart(5, '0')}`;
      insertActivity.run(
        id,
        threadId,
        JSON.stringify({
          id,
          threadId,
          ordinal: 0,
          kind: 'status',
          eventType: 'item.updated',
          status: 'done',
          title: id,
          payload: {},
          createdAt,
          updatedAt: createdAt,
        }),
        createdAt,
        createdAt,
      );
    }
    database.exec('COMMIT');
    database.close();

    const reopened = new RuntimeStorage(path);
    const snapshot = reopened.getChatSnapshot(threadId);
    assert.ok(snapshot);
    assert.equal(snapshot.messages.length, CHAT_SNAPSHOT_MESSAGE_LIMIT);
    assert.equal(snapshot.messages[0]?.id, 'message-00001');
    assert.equal(
      snapshot.messages.at(-1)?.id,
      `message-${String(CHAT_SNAPSHOT_MESSAGE_LIMIT).padStart(5, '0')}`,
    );
    assert.equal(snapshot.activities.length, CHAT_SNAPSHOT_ACTIVITY_LIMIT);
    assert.equal(snapshot.activities[0]?.id, 'activity-00001');
    assert.equal(
      snapshot.activities.at(-1)?.id,
      `activity-${String(CHAT_SNAPSHOT_ACTIVITY_LIMIT).padStart(5, '0')}`,
    );
    const firstPage = reopened.getChatSnapshot(threadId, { turnLimit: 1 })!;
    assert.equal(firstPage.activities.length, CHAT_SNAPSHOT_ACTIVITY_LIMIT);
    const cursor = firstPage.page!.beforeActivityCursor!;
    assert.ok(
      ChatThreadReadInputSchema.safeParse({ threadId, beforeActivityCursor: cursor }).success,
    );
    const secondPage = reopened.getChatSnapshot(threadId, {
      turnLimit: 1,
      beforeActivityCursor: cursor,
    })!;
    assert.deepEqual(
      secondPage.activities.map((activity) => activity.id),
      ['activity-00000'],
    );
    assert.equal(secondPage.page!.beforeActivityCursor, null);
    assert.equal(
      new Set([...firstPage.activities, ...secondPage.activities].map((activity) => activity.id))
        .size,
      CHAT_SNAPSHOT_ACTIVITY_LIMIT + 1,
    );
    assert.equal(
      reopened.getChatSnapshot(threadId, { turnLimit: 1, beforeActivityCursor: '1' })!.activities
        .length,
      CHAT_SNAPSHOT_ACTIVITY_LIMIT,
    );
    for (const invalid of [
      '[]',
      '[0,"bad-date","id"]',
      '[0,"2026-01-01T00:00:00.000Z",""]',
      'invalid',
    ])
      assert.equal(
        ChatThreadReadInputSchema.safeParse({ threadId, beforeActivityCursor: invalid }).success,
        false,
      );
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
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

test('runtime storage persists validated Provider model catalogs and cascades deletion', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex',
    kind: 'codex',
    displayName: 'Codex',
    enabled: true,
    binaryPath: 'codex',
  });
  storage.upsertProvider(config);
  const catalog = storage.saveProviderModelCatalog({
    instanceId: config.instanceId,
    kind: config.kind,
    configFingerprint: 'fingerprint',
    models: [
      {
        id: 'gpt-5',
        name: 'GPT-5',
        isDefault: true,
        reasoningEfforts: [],
        supportsAutoReasoning: false,
        serviceTiers: [],
        availability: 'available',
      },
    ],
    discoveredAt: '2026-08-31T00:00:00.000Z',
  });
  assert.deepEqual(storage.getProviderModelCatalog(config.instanceId), catalog);
  storage.deleteProvider(config.instanceId);
  assert.equal(storage.getProviderModelCatalog(config.instanceId), undefined);
  storage.close();
});

test('runtime storage persists application-wide Provider settings', () => {
  const storage = new RuntimeStorage(':memory:');
  const initial = storage.getProviderApplicationSettings();
  assert.deepEqual(initial, {
    agentStatusHooksEnabled: true,
    checkForUpdates: true,
    defaultChatModel: null,
    chatTitleModel: null,
    commitMessageModel: null,
    commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT,
    disabledSkillIds: [],
  });
  const saved = storage.saveProviderApplicationSettings({
    agentStatusHooksEnabled: false,
    checkForUpdates: false,
    defaultChatModel: null,
    chatTitleModel: null,
    commitMessageModel: {
      instanceId: ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }).instanceId,
      model: 'gpt-5',
    },
    commitMessagePrompt: 'Use a concise conventional commit subject.',
    disabledSkillIds: [],
  });
  assert.deepEqual(storage.getProviderApplicationSettings(), saved);
  storage.close();
});

test('title model preference survives restart and can return to the Chat default', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-title-settings-'));
  const path = join(directory, 'runtime.sqlite');
  let storage = new RuntimeStorage(path);
  try {
    const selection = {
      instanceId: ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }).instanceId,
      model: 'small',
      options: { reasoningEffort: 'low' },
    };
    storage.saveProviderApplicationSettings({
      ...storage.getProviderApplicationSettings(),
      chatTitleModel: selection,
    });
    storage.close();
    storage = new RuntimeStorage(path);
    assert.deepEqual(storage.getProviderApplicationSettings().chatTitleModel, selection);
    storage.saveProviderApplicationSettings({
      ...storage.getProviderApplicationSettings(),
      chatTitleModel: null,
    });
    storage.close();
    storage = new RuntimeStorage(path);
    assert.equal(storage.getProviderApplicationSettings().chatTitleModel, null);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists managed Provider accounts and clears them with their instance', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex-accounts',
    kind: 'codex',
    displayName: 'Codex Accounts',
    enabled: true,
    binaryPath: 'codex',
  });
  const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
  const createdAt = '2026-09-26T00:00:00.000Z';
  storage.upsertProvider(config);
  storage.saveProviderAccount({
    accountId,
    providerInstanceId: config.instanceId,
    provider: 'codex',
    email: 'person@example.com',
    organizationId: null,
    organizationName: null,
    workspaceId: 'workspace-account',
    workspaceName: 'Workspace',
    authStatus: 'authenticated',
    createdAt,
    updatedAt: createdAt,
    lastAuthenticatedAt: createdAt,
    authPath: '/runtime/provider-accounts/codex/account/auth',
  });
  storage.saveProviderAccountSelection(config.instanceId, accountId);

  assert.equal(storage.listProviderAccounts(config.instanceId).length, 1);
  assert.equal(storage.getProviderAccount(accountId)?.email, 'person@example.com');
  assert.equal(storage.getProviderAccountSelection(config.instanceId), accountId);

  storage.deleteProvider(config.instanceId);
  assert.equal(storage.getProviderAccount(accountId), undefined);
  assert.equal(storage.getProviderAccountSelection(config.instanceId), null);
  storage.close();
});

test('runtime storage drops the removed text-generation preference without a SQL migration', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-settings-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    storage.close();
    const database = new DatabaseSync(path);
    database
      .prepare(
        'INSERT INTO provider_application_settings(singleton_id, settings_json, updated_at) VALUES (1, ?, ?)',
      )
      .run(
        JSON.stringify({
          checkForUpdates: false,
          textGenerationModel: { instanceId: 'codex', model: 'gpt-5' },
          commitMessagePrompt: [
            'Return one JSON object with exactly two string fields: "subject" and "body".',
            'The subject must be imperative, specific, at most 72 characters, and have no trailing period.',
            'The body may be empty. When present, explain why the change was made instead of repeating the patch. Do not include Git trailers. Do not wrap the JSON in Markdown.',
          ].join('\n'),
        }),
        new Date(0).toISOString(),
      );
    database.close();

    const reopened = new RuntimeStorage(path);
    assert.deepEqual(reopened.getProviderApplicationSettings(), {
      agentStatusHooksEnabled: true,
      checkForUpdates: false,
      defaultChatModel: null,
      chatTitleModel: null,
      commitMessageModel: null,
      commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT,
      disabledSkillIds: [],
    });
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists Project, Workspace, and recovery snapshots', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const projectId = ProjectIdSchema.parse('project-1');
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const now = '2026-01-01T00:00:00.000Z';
    const storage = new RuntimeStorage(path);
    storage.saveProject({
      id: projectId,
      name: 'Hearth',
      rootPath: '/repo',
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/repo',
        branch: 'main',
        head: 'abc123',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    storage.saveWorkspaceSessions([
      {
        ...emptyWorkspaceSession(workspaceId),
        tabs: [
          {
            id: 'tab-1',
            kind: 'future-resource',
            title: 'Future',
            status: 'placeholder',
            createdAt: now,
          },
        ],
        activeTabId: 'tab-1',
        tabGroups: [
          {
            ...emptyWorkspaceSession(workspaceId).tabGroups[0]!,
            tabIds: ['tab-1'],
            activeTabId: 'tab-1',
          },
        ],
        sidebar: {
          visible: true,
          width: 360,
          activeTool: 'source-control',
          openTools: ['source-control'],
          itemOrder: ['source-control'],
          tabIds: [],
          activeTabId: null,
          sourceControl: {
            viewMode: 'tree',
            historyViewMode: 'list',
            collapsedSections: ['commits', 'branches', 'remotes'],
            collapsedChangeAreas: [],
            sectionHeights: { commits: 280, branches: null, remotes: null },
            targetBranch: null,
            historyFollowComparison: true,
            historyRefFilter: { mode: 'auto' },
            collapsedBranchPaths: [],
          },
        },
        updatedAt: now,
      },
    ]);
    storage.saveApplicationSession({
      schemaVersion: 1,
      currentProjectId: projectId,
      currentWorkspaceId: workspaceId,
      currentView: 'workspace',
      standaloneChatStatus: 'placeholder',
      updatedAt: now,
    });
    storage.saveTerminalAgentRecovery({
      workspaceId,
      tabId: 'terminal-1',
      paneId: 'pane-1',
      agentKind: 'codex',
      providerSessionId: 'session-1',
      metadata: {
        title: 'Restored conversation',
        titleSource: 'native',
        modelId: 'test-model',
        lastResponseAt: now,
      },
      cwd: '/repo',
      config: { CODEX_HOME: '/tmp/codex-home' },
      status: 'quit',
      capturedAt: now,
      updatedAt: now,
    });
    storage.close();

    const reopened = new RuntimeStorage(path);
    const reopenedSession = reopened.getWorkspaceSession(workspaceId);
    assert.ok(reopenedSession);
    assert.equal(reopened.listProjects()[0]?.workspaces[0]?.branch, 'main');
    assert.equal(reopenedSession.tabs[0]?.kind, 'future-resource');
    assert.equal(reopenedSession.sidebar.sourceControl?.sectionHeights?.commits, 280);
    assert.equal(reopened.listWorkspaceSessions().length, 1);
    assert.equal(reopened.getApplicationSession()?.currentWorkspaceId, workspaceId);
    assert.equal(
      reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1')?.providerSessionId,
      'session-1',
    );
    const recovery = reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1')!;
    assert.deepEqual(recovery.metadata, {
      title: 'Restored conversation',
      titleSource: 'native',
      modelId: 'test-model',
      lastResponseAt: now,
    });
    reopened.saveTerminalAgentRecovery({ ...recovery, metadata: undefined });
    assert.equal(
      reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1')?.metadata?.title,
      'Restored conversation',
    );
    reopened.saveTerminalAgentRecovery({
      ...recovery,
      providerSessionId: 'session-2',
      metadata: undefined,
    });
    assert.equal(
      reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1')?.metadata,
      undefined,
    );
    reopened.deleteTerminalAgentRecovery(workspaceId, 'terminal-1');
    assert.equal(reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1'), undefined);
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

test('navigation ranks user sends and retains closed conversations across archive and restart', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-navigation-'));
  const databasePath = join(directory, 'runtime.sqlite3');
  let storage = new RuntimeStorage(databasePath);
  const projectId = ProjectIdSchema.parse('send-order-project');
  const workspaceId = WorkspaceIdSchema.parse('send-order-workspace');
  const createdAt = '2026-09-01T00:00:00.000Z';
  const sendAt = '2026-09-02T00:00:00.000Z';
  const replyAt = '2026-09-03T00:00:00.000Z';
  try {
    storage.saveProject({
      id: projectId,
      name: 'Send order',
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
    const older = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'older',
        workspaceId,
        title: 'Older',
        providerInstanceId: null,
        modelId: null,
        messageCount: 1,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt,
        updatedAt: createdAt,
      }),
    );
    const newer = storage.createChatThread({ ...older, id: ThreadIdSchema.parse('newer') });
    const empty = storage.createChatThread({
      ...older,
      id: ThreadIdSchema.parse('empty'),
      messageCount: 0,
      updatedAt: replyAt,
    });
    const user = ChatMessageSchema.parse({
      id: 'older-user',
      threadId: older.id,
      role: 'user',
      content: 'Question',
      status: 'done',
      createdAt,
      updatedAt: createdAt,
    });
    storage.saveChatMessageProjection(older, user, 'older-send', 'message.created');
    storage.saveChatMessageProjection(
      newer,
      {
        ...user,
        id: ChatMessageIdSchema.parse('newer-user'),
        threadId: newer.id,
        createdAt: sendAt,
        updatedAt: sendAt,
      },
      'newer-send',
      'message.created',
    );
    storage.navigation.setOpen(workspaceId, [older.id, empty.id]);
    assert.deepEqual(
      storage.navigation.list(workspaceId).map((row) => row.thread.id),
      [empty.id, newer.id, older.id],
    );
    storage.saveChatMessageProjection(
      older,
      {
        ...user,
        id: ChatMessageIdSchema.parse('older-response'),
        role: 'assistant',
        content: 'Reply',
        createdAt: replyAt,
        updatedAt: replyAt,
        lastContentAt: replyAt,
      },
      'older-reply',
      'content.delta',
    );
    storage.saveChatThread({
      ...storage.getChatThread(older.id)!,
      title: 'Renamed',
      updatedAt: replyAt,
    });
    assert.equal(storage.navigation.get(older.id)?.sortAt, createdAt);
    assert.equal(storage.navigation.get(older.id)?.lastResponseAt, replyAt);
    storage.navigation.setOpen(workspaceId, []);
    assert.deepEqual(
      storage.navigation.list(workspaceId).map((row) => row.thread.id),
      [newer.id, older.id],
    );
    assert.equal(storage.navigation.get(empty.id), undefined);
    storage.commitChatArchive({ ...storage.getChatThread(newer.id)!, archivedAt: replyAt });
    assert.deepEqual(
      storage.navigation.list(workspaceId).map((row) => row.thread.id),
      [older.id],
    );
    storage.commitChatArchive({ ...storage.getChatThread(newer.id)!, archivedAt: null });
    storage.close();
    storage = new RuntimeStorage(databasePath);
    assert.deepEqual(
      storage.navigation.list(workspaceId).map((row) => row.thread.id),
      [newer.id, older.id],
    );
    storage.saveChatMessageProjection(
      storage.getChatThread(older.id)!,
      {
        ...user,
        id: ChatMessageIdSchema.parse('follow-up'),
        createdAt: replyAt,
        updatedAt: replyAt,
      },
      'follow-up',
      'message.created',
    );
    assert.deepEqual(
      storage.navigation.list(workspaceId).map((row) => row.thread.id),
      [older.id, newer.id],
    );

    // A previous response-based index is corrected once without modifying source snapshots.
    const database = (storage as unknown as { database: DatabaseSync }).database;
    database.exec(
      "DELETE FROM chat_navigation_schema; UPDATE chat_navigation SET sort_at = '2030-01-01T00:00:00.000Z'",
    );
    const before = storage.getChatThread(newer.id);
    const upgraded = new ChatNavigationStorage(database);
    assert.equal(upgraded.get(newer.id)?.sortAt, sendAt);
    assert.deepEqual(storage.getChatThread(newer.id), before);
    const version = upgraded.version(workspaceId);
    new ChatNavigationStorage(database);
    assert.equal(upgraded.version(workspaceId), version);
    const emptyAfterMigration = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'empty-after-migration',
        workspaceId,
        title: 'Empty after migration',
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
        updatedAt: replyAt,
      }),
    );
    storage.navigation.setOpen(workspaceId, [emptyAfterMigration.id]);
    assert.equal(storage.navigation.get(emptyAfterMigration.id)?.sortAt, replyAt);
  } finally {
    storage.close();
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

test('additive timeline indexes upgrade existing databases and support ordered range reads', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-query-index-'));
  const path = join(directory, 'runtime.sqlite');
  try {
    new RuntimeStorage(path).close();
    const previous = new DatabaseSync(path);
    previous.exec(
      'DROP INDEX chat_events_thread_sequence; DROP INDEX chat_messages_thread_ordinal; DROP INDEX chat_activities_thread_ordinal; DROP INDEX chat_messages_user_ordinal;',
    );
    const versions = previous.prepare('SELECT * FROM schema_migrations').all();
    previous.close();
    new RuntimeStorage(path).close();
    new RuntimeStorage(path).close();
    const database = new DatabaseSync(path);
    assert.deepEqual(database.prepare('SELECT * FROM schema_migrations').all(), versions);
    const plans = [
      [
        'SELECT MAX(sequence) FROM chat_events WHERE thread_id = ?',
        ['thread'],
        'chat_events_thread_sequence',
      ],
      [
        "SELECT CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) AS ordinal FROM chat_messages WHERE thread_id = ? AND json_extract(snapshot_json, '$.role') = 'user' AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification' AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ? ORDER BY ordinal DESC LIMIT 25",
        ['thread', 100],
        'chat_messages_user_ordinal',
      ],
      [
        "SELECT snapshot_json FROM chat_activities WHERE thread_id = ? AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) >= ? AND CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) < ? ORDER BY CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER) DESC, created_at DESC, activity_id DESC",
        ['thread', 1, 100],
        'chat_activities_thread_ordinal',
      ],
    ] as const;
    for (const [query, params, index] of plans) {
      const plan = JSON.stringify(database.prepare(`EXPLAIN QUERY PLAN ${query}`).all(...params));
      assert.ok(plan.includes(index), plan);
      assert.ok(!plan.includes('TEMP B-TREE'), plan);
    }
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

test('managed execution history backfills nested commands once and seals earlier turns', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-managed-history-'));
  const path = join(directory, 'runtime.sqlite');
  const at = '2026-01-01T00:00:00.000Z';
  const projectId = ProjectIdSchema.parse('history-project');
  const workspaceId = WorkspaceIdSchema.parse('history-workspace');
  let storage = new RuntimeStorage(path);
  try {
    storage.saveProject({
      id: projectId,
      name: 'History',
      rootPath: directory,
      vcs: 'none',
      createdAt: at,
      updatedAt: at,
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
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: at,
        updatedAt: at,
      }),
    );
    const child = storage.createChatThread(
      ChatThreadSchema.parse({
        ...root,
        id: 'child',
        parentThreadId: root.id,
        title: 'Child',
        createdBy: 'agent',
      }),
    );
    const nested = storage.createChatThread(
      ChatThreadSchema.parse({ ...child, id: 'nested', parentThreadId: child.id, title: 'Nested' }),
    );
    storage.enqueueChatAgentCommand({
      id: 'child-command',
      parentThreadId: root.id,
      threadId: child.id,
      rootThreadId: root.id,
      rootTurnId: TurnIdSchema.parse('first'),
      ownerTurnId: TurnIdSchema.parse('first'),
      kind: 'task',
      prompt: 'Inspect',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    });
    storage.enqueueChatAgentCommand({
      id: 'nested-command',
      parentThreadId: child.id,
      threadId: nested.id,
      rootThreadId: root.id,
      rootTurnId: TurnIdSchema.parse('first'),
      ownerTurnId: TurnIdSchema.parse('child-turn'),
      kind: 'task',
      prompt: 'Verify',
      status: 'done',
      createdAt: at,
      updatedAt: at,
    });
    assert.equal(
      storage.listChatAgentExecutionActivities(root.id, TurnIdSchema.parse('first')).length,
      2,
    );
    assert.equal(
      (
        storage.listChatAgentExecutionActivities(root.id, TurnIdSchema.parse('first'))[1]!.payload
          .agent as any
      ).parentAgentId,
      child.id,
    );
    assert.equal(
      storage.listChatAgentExecutionActivities(child.id, TurnIdSchema.parse('child-turn')).length,
      1,
    );
    storage.close();
    const database = new DatabaseSync(path);
    database
      .prepare(
        "DELETE FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution'",
      )
      .run();
    const message = (
      id: string,
      threadId: string,
      turnId: string,
      ordinal: number,
      createdAt = at,
    ) =>
      ChatMessageSchema.parse({
        id,
        threadId,
        turnId,
        logicalTurnId: turnId,
        ordinal,
        role: 'user',
        content: 'Task',
        status: 'done',
        createdAt,
        updatedAt: createdAt,
      });
    for (const item of [
      message('first-message', root.id, 'first', 0),
      message('second-message', root.id, 'second', 10, '2026-01-01T00:00:10.000Z'),
      message('child-message', child.id, 'child-turn', 0),
    ])
      database
        .prepare(
          'INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)',
        )
        .run(item.id, item.threadId, JSON.stringify(item), item.createdAt, item.updatedAt);
    database.close();
    storage = new RuntimeStorage(path);
    storage.backfillChatAgentTimeline(root.id);
    storage.backfillChatAgentTimeline(child.id);
    const summaryId = `agent-summary:${JSON.stringify([root.id, 'first'])}`;
    const summary = storage.getChatActivity(summaryId)!;
    assert.equal(
      (summary.payload.executions as any[]).length,
      2,
      JSON.stringify(
        storage.listChatAgentExecutionActivities(root.id, TurnIdSchema.parse('first')),
      ),
    );
    assert.equal(summary.ordinal, 9);
    const sequence = storage.getChatThreadSequence(root.id);
    storage.backfillChatAgentTimeline(root.id);
    assert.equal(storage.getChatThreadSequence(root.id), sequence);
    assert.deepEqual(storage.getChatActivity(summaryId), summary);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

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

for (const latestStatus of ['idle', 'interrupted'] as const) {
  test(`legacy agent history keeps per-command results when the reused child is ${latestStatus}`, () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-legacy-'));
    const path = join(directory, 'runtime.sqlite');
    const at = '2026-01-01T00:00:00.000Z';
    const projectId = ProjectIdSchema.parse('legacy-project');
    const workspaceId = WorkspaceIdSchema.parse('legacy-workspace');
    let storage = new RuntimeStorage(path);
    try {
      storage.saveProject({
        id: projectId,
        name: 'Legacy',
        rootPath: directory,
        vcs: 'none',
        createdAt: at,
        updatedAt: at,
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
      const root = storage.createChatThread(
        ChatThreadSchema.parse({
          id: 'legacy-root',
          workspaceId,
          title: 'Root',
          providerInstanceId: null,
          modelId: null,
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 3,
          configurationLocked: true,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt: at,
          updatedAt: at,
        }),
      );
      const child = storage.createChatThread(
        ChatThreadSchema.parse({
          ...root,
          id: 'legacy-child',
          parentThreadId: root.id,
          status: latestStatus,
          latestTurn: {
            turnId: 'unrelated-latest',
            state: latestStatus === 'idle' ? 'done' : 'interrupted',
            requestedAt: at,
            startedAt: at,
            completedAt: at,
            assistantMessageId: null,
          },
        }),
      );
      for (const name of ['success', 'interrupted']) {
        storage.enqueueChatAgentCommand({
          id: name,
          parentThreadId: root.id,
          threadId: child.id,
          rootThreadId: root.id,
          rootTurnId: TurnIdSchema.parse(name),
          ownerTurnId: TurnIdSchema.parse(name),
          kind: 'task',
          prompt: name,
          status: 'done',
          createdAt: at,
          updatedAt: at,
        });
      }
      const native = ChatAgentDescriptorSchema.parse({
        id: 'opencode-child-session',
        kind: 'provider',
        workspaceId,
        parentThreadId: root.id,
        originTurnId: 'native-turn',
        agentRunId: 'unrelated-random-run',
        threadId: null,
        providerInstanceId: null,
        providerKind: 'opencode',
        modelId: null,
        title: 'Native task',
        detailMode: 'provider-timeline',
        status: 'completed',
        createdAt: at,
        updatedAt: at,
      });
      storage.saveChatProviderAgentProjection(native, 'native-complete', 'agent.completed');
      storage.close();
      const db = new DatabaseSync(path);
      db.prepare(
        "DELETE FROM chat_activities WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution'",
      ).run();
      const insertMessage = (
        id: string,
        threadId: string,
        turnId: string,
        ordinal: number,
        role: 'user' | 'assistant',
        interrupted = false,
      ) => {
        const message = ChatMessageSchema.parse({
          id,
          threadId,
          turnId,
          logicalTurnId: turnId,
          ordinal,
          role,
          content: 'Task',
          status: 'done',
          interrupted,
          createdAt: at,
          updatedAt: at,
        });
        db.prepare('INSERT INTO chat_messages VALUES (?, ?, ?, ?, ?)').run(
          id,
          threadId,
          JSON.stringify(message),
          at,
          at,
        );
      };
      for (const [index, name] of ['success', 'interrupted'].entries()) {
        insertMessage(`parent-${name}`, root.id, name, index * 10, 'user');
        insertMessage(`child-${name}`, child.id, `child-${name}`, index * 10, 'user');
        insertMessage(
          `answer-${name}`,
          child.id,
          `child-${name}`,
          index * 10 + 1,
          'assistant',
          name === 'interrupted',
        );
        db.prepare(
          'INSERT INTO chat_events(event_id, thread_id, event_type, payload_json, created_at, command_id) VALUES (?, ?, ?, ?, ?, ?)',
        ).run(
          `sent-${name}`,
          child.id,
          'thread.message-sent',
          JSON.stringify({ messageId: `child-${name}` }),
          at,
          name,
        );
      }
      insertMessage('native-user', root.id, 'native-turn', 20, 'user');
      db.close();
      storage = new RuntimeStorage(path);
      storage.backfillChatAgentTimeline(root.id);
      assert.equal(
        (
          storage.listChatAgentExecutionActivities(root.id, TurnIdSchema.parse('success'))[0]!
            .payload.agent as any
        ).status,
        'completed',
      );
      assert.equal(
        (
          storage.listChatAgentExecutionActivities(root.id, TurnIdSchema.parse('interrupted'))[0]!
            .payload.agent as any
        ).status,
        'interrupted',
      );
      const restored = storage.listChatAgentExecutionActivities(
        root.id,
        TurnIdSchema.parse('native-turn'),
      );
      assert.equal(restored.length, 1);
      assert.equal(restored[0]!.ordinal, 20);
      assert.equal(storage.getHistoricalChatAgent(root.id, native.id)?.id, native.id);
      const summaries = ['success', 'interrupted'].map((turn) =>
        storage.getChatActivity(`agent-summary:${JSON.stringify([root.id, turn])}`)!,
      );
      assert.equal((summaries[0]!.payload.executions as any[])[0].agent.status, 'completed');
      assert.equal((summaries[1]!.payload.executions as any[])[0].agent.status, 'interrupted');
      storage.close();
      storage = new RuntimeStorage(path);
      storage.backfillChatAgentTimeline(root.id);
      for (const summary of summaries)
        assert.deepEqual(storage.getChatActivity(summary.id), summary);
    } finally {
      storage.close();
      rmSync(directory, { recursive: true, force: true });
    }
  });
}

test('MCP provenance survives reopen, distinguishes targets, and cascades Provider removal', () => {
  const root = mkdtempSync(join(tmpdir(), 'hearth-mcp-storage-'));
  const path = join(root, 'data.sqlite3');
  let storage = new RuntimeStorage(path);
  try {
    storage.upsertProvider(
      ProviderInstanceConfigSchema.parse({
        instanceId: 'pi',
        kind: 'pi',
        displayName: 'Pi',
        enabled: true,
        binaryPath: 'pi',
      }),
    );
    storage.saveMcpAssociation('pi', '/first', 'docs', '11111111-1111-4111-8111-111111111111');
    storage.fingerprintMcpAssociation('pi', '/first', 'docs', 'native-hash');
    storage.saveMcpEditOperation(
      'operation',
      JSON.stringify({ members: [{ providerId: 'pi', before: 'old-hash', after: 'native-hash' }] }),
    );
    storage.close();
    storage = new RuntimeStorage(path);
    assert.equal(
      storage.getMcpAssociation('pi', '/first', 'docs'),
      '11111111-1111-4111-8111-111111111111',
    );
    assert.equal(storage.getMcpAssociation('pi', '/second', 'docs'), undefined);
    assert.equal(storage.listMcpAssociations()[0]?.fingerprint, 'native-hash');
    assert.equal(storage.listMcpEditOperations().length, 1);
    storage.removeMcpEditOperation('operation');
    assert.equal(storage.listMcpEditOperations().length, 0);
    storage.deleteProvider('pi');
    assert.equal(storage.getMcpAssociation('pi', '/first', 'docs'), undefined);
  } finally {
    storage.close();
    rmSync(root, { recursive: true, force: true });
  }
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
    'ALTER TABLE project_scripts DROP COLUMN working_directory; DROP TABLE mcp_associations; DROP TABLE mcp_edit_operations; DROP TABLE managed_mcp; DELETE FROM schema_migrations WHERE version>=16',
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

test('managed MCP stores encrypted envelopes independently of native associations', () => {
  const storage = new RuntimeStorage(':memory:');
  try {
    assert.deepEqual(storage.listManagedMcp(), []);
    storage.saveManagedMcp('test', 'encrypted-envelope');
    assert.deepEqual(
      storage.listManagedMcp().map((row) => ({ ...row })),
      [{ id: 'test', encrypted: 'encrypted-envelope' }],
    );
    storage.saveManagedMcp('test', 'new-envelope');
    assert.equal(storage.listManagedMcp()[0]!.encrypted, 'new-envelope');
    storage.removeManagedMcp('test');
    assert.deepEqual(storage.listManagedMcp(), []);
  } finally {
    storage.close();
  }
});

test('migrates duplicate file summaries to one session activity without touching edit tools', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-diff-migration-'));
  const databasePath = join(directory, 'runtime.sqlite');
  const now = new Date().toISOString();
  let storage = new RuntimeStorage(databasePath);
  try {
    const projectId = ProjectIdSchema.parse('p'),
      workspaceId = WorkspaceIdSchema.parse('w'),
      threadId = ThreadIdSchema.parse('t');
    storage.saveProject({
      id: projectId,
      name: 'Test',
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
    let thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: threadId,
        workspaceId,
        title: 'Test',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 1,
        configurationLocked: false,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: now,
        updatedAt: now,
      }),
    );
    for (const [id, diff] of [
      ['old', [{ file: 'a', additions: 1 }]],
      ['latest', [{ file: 'b', additions: 2 }]],
      ['empty', []],
    ] as const) {
      const activity = ChatActivitySchema.parse({
        id,
        threadId,
        turnId: 'old-turn',
        logicalTurnId: 'old-turn',
        ordinal: thread.nextOrdinal,
        kind: 'diff',
        eventType: 'opencode.diff.updated',
        status: 'done',
        title: 'Files changed',
        payload: { properties: { sessionID: id === 'empty' ? 'empty-session' : 'native', diff } },
        createdAt: now,
        updatedAt: now,
      });
      storage.saveChatActivityProjection(
        { ...thread, nextOrdinal: thread.nextOrdinal + 1 },
        activity,
        randomUUID(),
      );
      thread = storage.getChatThread(threadId)!;
    }
    const tool = ChatActivitySchema.parse({
      id: 'tool',
      threadId,
      ordinal: thread.nextOrdinal,
      kind: 'tool',
      eventType: 'item.completed',
      status: 'done',
      title: 'edit',
      payload: {},
      createdAt: now,
      updatedAt: now,
    });
    storage.saveChatActivityProjection(thread, tool, randomUUID());
    storage.close();
    const previous = new DatabaseSync(databasePath);
    previous.exec('DELETE FROM schema_migrations WHERE version=19');
    previous.close();
    storage = new RuntimeStorage(databasePath);
    const activities = storage.getChatSnapshot(threadId)!.activities;
    assert.deepEqual(activities.map((a) => a.id).sort(), ['t:session:session:native:diff', 'tool']);
    const summary = activities.find((a) => a.kind === 'diff')!;
    assert.equal(summary.turnId, undefined);
    assert.equal(summary.logicalTurnId, undefined);
    assert.deepEqual((summary.payload.properties as any).diff, [{ file: 'b', additions: 2 }]);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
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

test('an open simulator retains its empty Thread until the last view closes', () => {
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
  storage.saveSimulatorState(thread.id, { attachments: [], preferences: {} });
  session.tabs = [
    { ...session.tabs[0]!, kind: 'simulator', status: 'ready', workspaceId, threadId: thread.id },
  ];
  storage.saveWorkspaceSessions([session]);
  assert.ok(storage.getChatThread(thread.id));
  assert.equal(storage.listSimulatorStates().length, 1);
  storage.saveWorkspaceSessions([emptyWorkspaceSession(workspaceId)]);
  assert.equal(storage.getChatThread(thread.id), undefined);
  assert.equal(storage.listSimulatorStates().length, 0);
  storage.close();
});

test('simulator generation allocation survives closing and reopening storage', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-device-generation-'));
  const path = join(directory, 'runtime.sqlite');
  let storage = new RuntimeStorage(path);
  try {
    const first = storage.nextSimulatorGeneration('device', 7);
    assert.equal(first, 8);
    storage.close();
    storage = new RuntimeStorage(path);
    assert.equal(storage.nextSimulatorGeneration('device'), 9);
    assert.equal(storage.nextSimulatorGeneration('device', 20), 21);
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

test('navigation pages use bounded indexed reads across equal timestamps, archives and deletions', () => {
  const storage = new RuntimeStorage(':memory:');
  try {
    const projectId = ProjectIdSchema.parse('paged-navigation-project');
    const workspaceId = WorkspaceIdSchema.parse('paged-navigation-workspace');
    const now = new Date(0).toISOString();
    storage.saveProject({
      id: projectId,
      name: 'Paged',
      rootPath: '/tmp/paged',
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/tmp/paged',
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    assert.deepEqual(storage.navigation.listPage(workspaceId), { rows: [], nextCursor: null });
    const add = (index: number) =>
      storage.createChatThread(
        ChatThreadSchema.parse({
          id: `paged-${String(index).padStart(3, '0')}`,
          workspaceId,
          title: `Chat ${index}`,
          providerInstanceId: null,
          modelId: null,
          runtimeMode: 'provider-default',
          interactionMode: 'default',
          messageCount: 1,
          configurationLocked: true,
          status: 'idle',
          activeTurnId: null,
          draft: '',
          createdAt: now,
          updatedAt: now,
        }),
      );
    for (let index = 0; index < 8; index++) add(index);
    assert.equal(storage.navigation.listPage(workspaceId).rows.length, 8);
    assert.equal(storage.navigation.listPage(workspaceId).nextCursor, null);
    for (let index = 8; index < 19; index++) add(index);
    const db = (storage as unknown as { database: DatabaseSync }).database;
    const original = db.prepare.bind(db);
    const queries: Array<{ sql: string; args: unknown[] }> = [];
    db.prepare = ((sql: string) => {
      const statement = original(sql);
      if (sql.includes('SELECT t.snapshot_json AS thread')) {
        const all = statement.all.bind(statement);
        statement.all = ((...args: any[]) => {
          queries.push({ sql, args });
          return all(...args);
        }) as typeof statement.all;
      }
      return statement;
    }) as typeof db.prepare;
    // Cursor SQL is compiled after instrumentation; the first-page statement is already cached.
    const first = storage.navigation.listPage(workspaceId);
    assert.equal(first.rows.length, 8);
    assert.equal(first.rows[0]!.thread.id, 'paged-018');
    assert.ok(first.nextCursor);
    const archived = storage.navigation.get(ThreadIdSchema.parse('paged-010'))!;
    storage.commitChatArchive({ ...archived.thread, archivedAt: now });
    // Removing the boundary row cannot break keyset continuation.
    const boundary = first.rows.at(-1)!;
    storage.commitChatArchive({ ...boundary.thread, archivedAt: now });
    storage.deleteArchivedChat(boundary.thread.id);
    const second = storage.navigation.listPage(workspaceId, first.nextCursor!);
    const third = storage.navigation.listPage(workspaceId, second.nextCursor!);
    assert.equal(second.rows.length, 8);
    assert.equal(third.rows.length, 2);
    assert.equal(third.nextCursor, null);
    const ids = [...first.rows, ...second.rows, ...third.rows].map((row) => row.thread.id);
    assert.equal(new Set(ids).size, ids.length);
    assert.ok(!ids.includes(ThreadIdSchema.parse('paged-010')));
    assert.ok(queries.some(({ sql, args }) => sql.includes('LIMIT ?') && args.at(-1) === 9));
    const plan = original(
      'EXPLAIN QUERY PLAN SELECT n.thread_id FROM chat_navigation n WHERE n.workspace_id = ? AND n.archived = 0 AND (n.sort_at, n.thread_id) < (?, ?) ORDER BY n.sort_at DESC, n.thread_id DESC LIMIT ?',
    ).all(workspaceId, now, first.nextCursor!.threadId, 9) as { detail: string }[];
    assert.ok(plan.some((row) => row.detail.includes('chat_navigation_order')));
    assert.ok(!plan.some((row) => row.detail.includes('USE TEMP B-TREE')));
  } finally {
    storage.close();
  }
});

test('startup candidates exclude settled history and background scans yield and honor cancellation', async () => {
  const f = planRequestFixture();
  try {
    for (let index = 0; index < 130; index++)
      f.storage.createChatThread({
        ...f.thread,
        id: ThreadIdSchema.parse(`settled-${index}`),
        messageCount: 1,
      });
    assert.deepEqual(f.storage.listStartupChatThreads(f.thread.workspaceId), []);
    f.storage.saveChatThread({
      ...f.thread,
      branchSubmission: {
        sourceThreadId: f.thread.id,
        messageId: f.plan.id,
        messageKey: 'edit-1',
        content: 'edited',
        dispatched: false,
      },
    });
    assert.deepEqual(
      f.storage.listStartupChatThreads(f.thread.workspaceId).map((thread) => thread.id),
      [f.thread.id],
    );
    let yielded = false;
    setImmediate(() => {
      yielded = true;
    });
    await f.storage.collectChatAttachmentReferences(new AbortController().signal);
    assert.equal(yielded, true);
    const revision = f.storage.attachmentRevision();
    f.storage.saveChatThread({ ...f.thread, title: 'Changed' });
    assert.notEqual(f.storage.attachmentRevision(), revision);
    const controller = new AbortController();
    controller.abort();
    assert.deepEqual(await f.storage.collectChatAttachmentReferences(controller.signal), []);
    await f.storage.runMaintenance(controller.signal);
    assert.ok(f.storage.getChatThread(f.thread.id));
  } finally {
    f.storage.close();
    rmSync(f.directory, { recursive: true, force: true });
  }
});

test('maintenance checks a file database off-thread and can be cancelled', async () => {
  const f = planRequestFixture();
  try {
    await f.storage.runMaintenance(new AbortController().signal);
    assert.ok(f.storage.getChatThread(f.thread.id));
  } finally {
    f.storage.close();
    rmSync(f.directory, { recursive: true, force: true });
  }
});

test('Sidebar orders and mixed pins persist independently, validate scopes and clean up with their owners', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-sidebar-'));
  const path = join(directory, 'runtime.sqlite');
  let storage = new RuntimeStorage(path);
  const at = '2026-01-01T00:00:00.000Z';
  const first = ProjectIdSchema.parse('sidebar-first');
  const second = ProjectIdSchema.parse('sidebar-second');
  const main = WorkspaceIdSchema.parse('sidebar-main');
  const branch = WorkspaceIdSchema.parse('sidebar-branch');
  const other = WorkspaceIdSchema.parse('sidebar-other');
  try {
    for (const id of [first, second])
      storage.saveProject({
        id,
        name: id,
        rootPath: join(directory, id),
        vcs: 'git',
        createdAt: at,
        updatedAt: at,
      });
    for (const [projectId, ids] of [
      [first, [main, branch]],
      [second, [other]],
    ] as const)
      storage.syncWorkspaces(
        projectId,
        ids.map((id, index) => ({
          id,
          projectId,
          path: join(directory, id),
          branch: id,
          head: 'abc',
          isMainWorktree: index === 0,
          availability: 'available',
        })),
      );
    const thread = storage.createChatThread(
      ChatThreadSchema.parse({
        id: 'sidebar-chat',
        workspaceId: main,
        title: 'Pinned history',
        providerInstanceId: null,
        modelId: null,
        runtimeMode: 'provider-default',
        interactionMode: 'default',
        messageCount: 1,
        configurationLocked: true,
        status: 'idle',
        activeTurnId: null,
        draft: '',
        createdAt: at,
        updatedAt: at,
      }),
    );
    // Exercise a real pre-feature database, preserving its existing navigation order.
    storage.close();
    const legacy = new DatabaseSync(path);
    legacy.exec(`DROP TRIGGER sidebar_project_added; DROP TRIGGER sidebar_workspace_added;
      DROP TABLE sidebar_pins; DROP TABLE sidebar_project_order; DROP TABLE sidebar_workspace_order;
      DELETE FROM schema_migrations WHERE version >= 23;`);
    legacy.close();
    storage = new RuntimeStorage(path);

    const project = { kind: 'project' as const, id: first };
    const workspace = { kind: 'workspace' as const, id: main };
    assert.deepEqual(storage.sidebar.read().projectOrder, [first, second]);
    assert.deepEqual(storage.sidebar.read().workspaceOrders[first], [main, branch]);
    assert.equal(
      SidebarPinInputSchema.safeParse({ target: { kind: 'chat', id: thread.id }, pinned: true })
        .success,
      false,
    );
    assert.equal(
      SidebarMoveInputSchema.safeParse({
        region: 'pins',
        target: { kind: 'chat', id: thread.id },
        before: null,
      }).success,
      false,
    );
    for (const target of [project, workspace]) storage.sidebar.pin({ target, pinned: true });
    storage.sidebar.pin({ target: project, pinned: true });
    assert.deepEqual(
      storage.sidebar.read().pins.map((pin) => pin.target),
      [workspace, project],
    );
    storage.sidebar.move({ region: 'pins', target: project, before: workspace });
    storage.sidebar.move({
      region: 'tree',
      target: { kind: 'project', id: second },
      before: project,
    });
    storage.sidebar.move({ region: 'tree', target: workspace, before: null });
    const expected = storage.sidebar.read();
    assert.deepEqual(
      expected.pins.map((pin) => pin.target),
      [project, workspace],
    );
    assert.deepEqual(expected.projectOrder, [second, first]);
    assert.deepEqual(expected.workspaceOrders[first], [branch, main]);
    assert.deepEqual(
      storage.listProjects().map((entry) => entry.project.id),
      [first, second],
    );
    assert.deepEqual(
      storage.listWorkspaces(first).map((entry) => entry.id),
      [main, branch],
    );
    assert.throws(() =>
      storage.sidebar.move({
        region: 'tree',
        target: workspace,
        before: { kind: 'workspace', id: other },
      }),
    );
    assert.throws(() =>
      storage.sidebar.move({
        region: 'pins',
        target: { kind: 'project', id: second },
        before: project,
      }),
    );
    assert.deepEqual(storage.sidebar.read(), expected);
    const failure = new DatabaseSync(path);
    failure.exec(
      "CREATE TRIGGER sidebar_fail BEFORE UPDATE ON sidebar_workspace_order WHEN NEW.id = 'sidebar-branch' BEGIN SELECT RAISE(ABORT, 'write failed'); END",
    );
    assert.throws(() =>
      storage.sidebar.move({
        region: 'tree',
        target: workspace,
        before: { kind: 'workspace', id: branch },
      }),
    );
    assert.deepEqual(storage.sidebar.read(), expected);
    failure.exec('DROP TRIGGER sidebar_fail');
    failure.close();
    storage.close();
    storage = new RuntimeStorage(path);
    assert.deepEqual(storage.sidebar.read(), expected);
    const addedProject = ProjectIdSchema.parse('sidebar-added-project');
    storage.saveProject({
      id: addedProject,
      name: 'Added',
      rootPath: join(directory, addedProject),
      vcs: 'git',
      createdAt: '2000-01-01T00:00:00.000Z',
      updatedAt: at,
    });
    const addedWorkspace = WorkspaceIdSchema.parse('sidebar-added-workspace');
    storage.syncWorkspaces(first, [
      ...storage.listWorkspaces(first),
      {
        id: addedWorkspace,
        projectId: first,
        path: '/aaa',
        branch: 'a',
        head: 'abc',
        isMainWorktree: false,
        availability: 'available',
      },
    ]);
    assert.deepEqual(storage.sidebar.read().projectOrder, [second, first, addedProject]);
    assert.deepEqual(storage.sidebar.read().workspaceOrders[first], [branch, main, addedWorkspace]);
    storage.deleteWorkspace(addedWorkspace);
    storage.deleteProject(addedProject);
    assert.equal(storage.navigation.get(thread.id)?.thread.title, thread.title);
    storage.saveChatThread({
      ...thread,
      title: 'Renamed history',
      updatedAt: '2026-02-01T00:00:00.000Z',
    });
    assert.deepEqual(storage.sidebar.read(), expected);
    storage.saveChatThread({ ...thread, archivedAt: at });
    assert.deepEqual(
      storage.sidebar.read().pins.map((pin) => pin.target),
      [project, workspace],
    );
    storage.saveChatThread({ ...thread, archivedAt: null });
    assert.deepEqual(
      storage.sidebar.read().pins.map((pin) => pin.target),
      [project, workspace],
    );
    storage.deleteWorkspace(main);
    assert.deepEqual(
      storage.sidebar.read().pins.map((pin) => pin.target),
      [project],
    );
    storage.deleteProject(first);
    assert.deepEqual(storage.sidebar.read().pins, []);
    assert.deepEqual(storage.sidebar.read().projectOrder, [second]);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('integration migration preserves encrypted connection and Workspace associations after reopen', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-integration-'));
  const path = join(directory, 'runtime.sqlite');
  let storage = new RuntimeStorage(path);
  try {
    const value = {
      enabled: true,
      token: 'encrypted-envelope',
      mappings: { binding: { target: 'team/app' } },
      links: { workspace: [{ repository: 'team/app', number: 7 }] },
    };
    storage.writeIntegrationState('github', value);
    storage.close();
    storage = new RuntimeStorage(path);
    assert.deepEqual(storage.readIntegrationState('github'), value);
    storage.writeIntegrationState('github', { ...value, token: undefined });
    assert.equal((storage.readIntegrationState('github') as { token?: string }).token, undefined);
  } finally {
    storage.close();
    rmSync(directory, { recursive: true, force: true });
  }
});
