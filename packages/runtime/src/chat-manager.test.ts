import {
  type ChatMessage,
  type ChatThread,
  type ProviderSession,
  type ThreadId,
  type TurnId,
} from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import {
  ChatActivitySchema,
  ChatAgentDescriptorSchema,
  ChatMessageSchema,
  ChatThreadSchema,
  ProviderAccountIdSchema,
  ProviderInstanceIdSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';
import { createWorkspaceSession, insertWorkspacePreviewTab } from '@hearth/core';

import { ChatManager, normalizeProviderChangedFilePath } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

describe('managed Agent lifecycle actions', () => {
  const createdAt = '2026-01-01T00:00:00.000Z';

  function threads() {
    const parent = ChatThreadSchema.parse({
      id: 'managed-action-parent',
      workspaceId: 'managed-action-workspace',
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
      createdAt,
      updatedAt: createdAt,
    });
    const child = ChatThreadSchema.parse({
      ...parent,
      id: 'managed-action-child',
      title: 'Child',
      parentThreadId: parent.id,
      createdBy: 'agent',
      status: 'running',
      activeTurnId: 'managed-action-turn',
    });
    return { parent, child };
  }

  test('detaches active work without canceling its queue', async () => {
    const { parent, child } = threads();
    let detached = child;
    let canceled = false;
    const storage = {
      getChatThread: (id: ThreadId) => (id === parent.id ? parent : detached),
      getChatSnapshot: (id: ThreadId) => ({
        thread: id === parent.id ? parent : detached,
        messages: [],
        activities: [],
      }),
      getChatThreadSequence: () => 1,
      getSession: () => undefined,
      listChatChildThreads: (id: ThreadId) => (id === parent.id ? [detached] : []),
      listPendingChatActivities: () => [],
      activeChatAgentCommand: () => undefined,
      nextChatAgentCommand: () => undefined,
      listActiveChatAgentCommands: () => [],
      listChatProviderAgents: () => [],
      cancelChatAgentCommands: () => {
        canceled = true;
      },
      detachChatAgent: (next: ChatThread) => {
        detached = ChatThreadSchema.parse(next);
        return detached;
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-managed-detach'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);

    await manager.manageAgent(
      { action: 'detach', parentThreadId: parent.id, threadId: child.id },
      {} as never,
    );

    expect(canceled).toBeFalse();
    expect(detached.parentThreadId).toBeNull();
    expect(detached.status).toBe('running');
    expect(detached.activeTurnId).toBe(child.activeTurnId);
    manager.close();
    bus.close();
  });
});

describe('Chat manager recovery', () => {
  test('keeps the logical Turn running after the Provider finishes while a managed child is active', () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const threadId = ThreadIdSchema.parse('thread-agent-wait');
    const turnId = TurnIdSchema.parse('turn-agent-wait');
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: 'workspace-agent-wait',
      title: 'Agent wait',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      agentTurn: { logicalTurnId: turnId, phase: 'provider-running' },
      latestTurn: {
        turnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      listPendingChatActivities: () => [],
      listActiveChatAgentCommands: () => [
        {
          id: 'child-command',
          parentThreadId: threadId,
          threadId: 'child-thread',
          ownerTurnId: turnId,
          kind: 'task',
          prompt: 'Inspect',
          status: 'running',
          createdAt,
          updatedAt: createdAt,
        },
      ],
      activeChatAgentCommand: () => undefined,
      listChatProviderAgents: () => [],
      listChatChildThreads: () => [],
      nextChatAgentCommand: () => undefined,
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-agent-wait'));
    const manager = new ChatManager(storage as never, { list: () => [] } as never, bus);

    bus.publish({
      eventId: 'parent-native-completed',
      type: 'turn.completed',
      createdAt: '2026-01-01T00:00:01.000Z',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId,
      turnId,
      payload: {},
    });

    expect(thread).toMatchObject({
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turnId, phase: 'waiting-agents' },
      latestTurn: { turnId, state: 'running', completedAt: null },
    });
    manager.close();
    bus.close();
  });

  test('finishes a waiting logical Turn after its last Provider child settles', () => {
    const createdAt = '2026-01-01T00:00:00.000Z';
    const threadId = ThreadIdSchema.parse('thread-provider-agent-wait');
    const turnId = TurnIdSchema.parse('turn-provider-agent-wait');
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId: 'workspace-provider-agent-wait',
      title: 'Provider Agent wait',
      providerInstanceId: ProviderInstanceIdSchema.parse('claude'),
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'running',
      activeTurnId: null,
      agentTurn: { logicalTurnId: turnId, phase: 'waiting-agents' },
      latestTurn: {
        turnId,
        state: 'running',
        requestedAt: createdAt,
        startedAt: createdAt,
        completedAt: null,
        assistantMessageId: null,
      },
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let agent = ChatAgentDescriptorSchema.parse({
      id: 'provider-child',
      kind: 'provider',
      workspaceId: thread.workspaceId,
      parentThreadId: threadId,
      parentAgentId: null,
      originTurnId: turnId,
      threadId: null,
      providerInstanceId: 'claude',
      providerKind: 'claude',
      modelId: 'model',
      title: 'Inspect',
      detailMode: 'provider-timeline',
      status: 'running',
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      hasChatEvent: () => false,
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      saveChatThread: (next: ChatThread) => {
        thread = ChatThreadSchema.parse(next);
        return thread;
      },
      listPendingChatActivities: () => [],
      listActiveChatAgentCommands: () => [],
      activeChatAgentCommand: () => undefined,
      nextChatAgentCommand: () => undefined,
      listChatProviderAgents: () => [agent],
      getChatProviderAgent: () => agent,
      getChatProviderAgentSnapshot: () => ({
        agent,
        snapshotSequence: 1,
        messages: [],
        activities: [],
      }),
      saveChatProviderAgentProjection: (next: typeof agent) => {
        agent = ChatAgentDescriptorSchema.parse(next);
      },
      listChatChildThreads: () => [],
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-provider-agent-wait'));
    const manager = new ChatManager(
      storage as never,
      { list: () => [{ instanceId: 'claude', kind: 'claude' }] } as never,
      bus,
    );

    bus.publish({
      eventId: 'provider-child-completed',
      type: 'agent.completed',
      createdAt: '2026-01-01T00:00:02.000Z',
      provider: 'claude',
      providerInstanceId: ProviderInstanceIdSchema.parse('claude'),
      threadId,
      turnId,
      agentId: agent.id,
      payload: { status: 'completed' },
    });

    expect(agent.status).toBe('completed');
    expect(thread).toMatchObject({
      status: 'idle',
      activeTurnId: null,
      agentTurn: null,
      latestTurn: { turnId, state: 'done', completedAt: '2026-01-01T00:00:02.000Z' },
    });
    manager.close();
    bus.close();
  });

  test('reconciles an interrupted running Chat without eagerly recovering its native Session', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-recovery');
    const threadId = ThreadIdSchema.parse('thread-recovery');
    const turnId = TurnIdSchema.parse('turn-recovery');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread: ChatThread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Recovery',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let message: ChatMessage = ChatMessageSchema.parse({
      id: `${turnId}:assistant`,
      threadId,
      turnId,
      role: 'assistant',
      stream: 'assistant',
      content: 'partial',
      status: 'streaming',
      createdAt,
      updatedAt: createdAt,
    });
    let session: ProviderSession = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'running',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      activeTurnId: turnId,
      createdAt,
      updatedAt: createdAt,
    });
    const storage = {
      getChatThreadSequence: () => 1,
      listPendingChatActivities: () => [],
      listProjects: () => [],
      listRecoverableSessions: () => [session],
      saveTurn: () => undefined,
      saveSession: (next: ProviderSession) => {
        session = next;
      },
      getChatThread: () => thread,
      getChatActivity: () => undefined,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      saveChatMessageProjection: (nextThread: ChatThread, nextMessage: ChatMessage) => {
        thread = nextThread;
        message = ChatMessageSchema.parse(nextMessage);
      },
      saveChatThread: (next: ChatThread) => {
        thread = next;
        return next;
      },
      saveChatActivityProjection: (next: ChatThread) => {
        thread = next;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-test'));
    let recoverCalls = 0;
    const adapter = {
      recoverSession: async () => {
        recoverCalls += 1;
        return session;
      },
    };
    const manager = new ChatManager(
      storage as never,
      { get: () => adapter, accountExists: () => true } as never,
      eventBus,
    );

    await manager.start();

    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('done');
    expect(session.status).toBe('interrupted');
    expect(recoverCalls).toBe(0);

    thread = ChatThreadSchema.parse({ ...thread, status: 'running', activeTurnId: turnId });
    message = ChatMessageSchema.parse({ ...message, status: 'streaming' });
    eventBus.publish({
      eventId: 'session-exited',
      type: 'session.exited',
      createdAt: '2026-01-01T00:00:02.000Z',
      provider: 'codex',
      providerInstanceId,
      threadId,
      payload: { reason: 'stopped' },
    });
    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('done');
    manager.close();
    eventBus.close();
  });

  test('reports a removed bound account without resolving its adapter', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-missing-provider-account');
    const threadId = ThreadIdSchema.parse('thread-missing-provider-account');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Missing account',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      providerAccountId: accountId,
      provider: 'codex',
      status: 'interrupted',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      createdAt,
      updatedAt: createdAt,
    });
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-missing-provider-account'),
    );
    const manager = new ChatManager(
      {
        getChatThread: () => thread,
        getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
        listPendingChatActivities: () => [],
        getSession: () => session,
      } as never,
      {
        accountExists: () => false,
        get: () => {
          throw new Error('removed account adapter must not be resolved');
        },
      } as never,
      eventBus,
    );

    expect(await manager.inspectSessionAccess(threadId)).toMatchObject({
      status: 'account_missing',
    });
    manager.close();
    eventBus.close();
  });
});

describe('Chat command acceptance', () => {
  test('acknowledges a durable send before Provider work completes', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-command-acceptance');
    const threadId = ThreadIdSchema.parse('thread-command-acceptance');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'New Chat',
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      nextOrdinal: 0,
      configurationLocked: false,
      status: 'idle',
      activeTurnId: null,
      draft: 'hello',
      createdAt,
      updatedAt: createdAt,
    });
    const session = ProviderSessionSchema.parse({
      threadId,
      providerInstanceId,
      provider: 'codex',
      status: 'ready',
      cwd: '/workspace',
      runtimeMode: 'provider-default',
      createdAt,
      updatedAt: createdAt,
    });
    let sendTurnCalled = false;
    let historyReads = 0;
    let catalogReady = false;
    let acceptedCommands = 0;
    const never = new Promise<never>(() => undefined);
    const adapter = {
      kind: 'codex' as const,
      config: { instanceId: providerInstanceId, displayName: 'Codex' },
      hasSession: () => true,
      listHistory: async () => {
        historyReads += 1;
        return [];
      },
      readHistory: async () => {
        historyReads += 1;
        throw new Error('unexpected history replay');
      },
      sendTurn: async () => {
        sendTurnCalled = true;
        return never;
      },
    };
    const storage = {
      getChatMessage: () => undefined,
      getChatThreadSequence: () => 1,
      getChatCommandReceipt: () => undefined,
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      listChatThreads: () => [thread],
      getWorkspace: () => ({ id: workspaceId, path: '/workspace', availability: 'available' }),
      getSession: () => session,
      getProviderHistoryBinding: () => ({
        providerInstanceId,
        providerAccountId: null,
        nativeSessionId: 'native-thread',
        threadId,
        synchronizedAt: createdAt,
        activatedAt: createdAt,
        nativeUpdatedAt: null,
        lastSyncError: null,
      }),
      getTurnStatus: () => undefined,
      saveSession: () => undefined,
      acceptChatTurnCommand: ({
        commandId,
        message,
      }: {
        commandId: string;
        message: ChatMessage;
      }) => {
        acceptedCommands += 1;
        thread = ChatThreadSchema.parse({
          ...thread,
          status: 'running',
          configurationLocked: true,
          messageCount: 1,
          nextOrdinal: 1,
          draft: '',
          draftRevision: thread.draftRevision + 1,
          updatedAt: message.createdAt,
        });
        return {
          receipt: { commandId, threadId, sequence: 1, acceptedAt: message.createdAt },
          thread,
          replayed: false,
        };
      },
    };
    const providers = {
      get: () => adapter,
      list: () => [
        {
          instanceId: providerInstanceId,
          status: catalogReady ? 'ready' : 'error',
          modelsStale: !catalogReady,
          models: [
            { id: 'gpt-5.6', name: 'GPT-5.6', availability: 'available', reasoningEfforts: [] },
          ],
        },
      ],
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-command-acceptance'),
    );
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    const input = {
      commandId: 'command-acceptance' as never,
      threadId,
      messageId: 'message-command-acceptance' as never,
      content: 'hello',
      createdAt,
    };
    await expect(manager.send(input)).rejects.toMatchObject({ code: 'PROVIDER_NOT_READY' });
    expect(acceptedCommands).toBe(0);
    catalogReady = true;
    const result = await manager.send(input);
    for (let index = 0; index < 10 && !sendTurnCalled; index += 1) await Promise.resolve();

    expect(String(result.commandId)).toBe('command-acceptance');
    expect(result.sequence).toBe(1);
    for (let i = 0; i < 30 && !sendTurnCalled; i++) await Promise.resolve();
    expect(sendTurnCalled).toBe(true);
    expect(historyReads).toBe(0);
    manager.close();
    eventBus.close();
  });
});

describe('empty Chat Workspace moves', () => {
  test('preserves text and images while rejecting Workspace-bound draft context', async () => {
    const sourceWorkspaceId = WorkspaceIdSchema.parse('workspace-move-source');
    const targetWorkspaceId = WorkspaceIdSchema.parse('workspace-move-target');
    const threadId = ThreadIdSchema.parse('thread-move-empty');
    const now = new Date(0).toISOString();
    let thread = ChatThreadSchema.parse({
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
      draft: 'Change the world',
      draftDocument: {
        version: 1,
        contexts: [
          {
            id: '00000000-0000-4000-8000-000000000001',
            kind: 'file',
            label: 'old.ts',
            text: 'old',
          },
        ],
        images: [
          {
            id: '00000000-0000-4000-8000-000000000002',
            name: 'idea.png',
            mimeType: 'image/png',
            sizeBytes: 12,
          },
        ],
      },
      createdAt: now,
      updatedAt: now,
    });
    const tab = {
      id: 'tab-move-empty',
      kind: 'chat' as const,
      title: thread.title,
      status: 'ready' as const,
      workspaceId: sourceWorkspaceId,
      threadId,
      createdAt: now,
    };
    let sourceSession = insertWorkspacePreviewTab(createWorkspaceSession(sourceWorkspaceId), tab);
    let targetSession = createWorkspaceSession(targetWorkspaceId);
    const storage = {
      getChatThreadSequence: () => 1,
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      listPendingChatActivities: () => [],
      getSession: () => undefined,
      getWorkspace: (workspaceId: typeof sourceWorkspaceId) => ({
        id: workspaceId,
        path: `/tmp/${workspaceId}`,
        availability: 'available',
      }),
      moveEmptyChatThreadWithWorkspaceSessions: (
        nextThread: ChatThread,
        nextSource: typeof sourceSession,
        nextTarget: typeof targetSession,
      ) => {
        thread = nextThread;
        sourceSession = nextSource;
        targetSession = nextTarget;
      },
    };
    const sessions = {
      getWorkspace: (workspaceId: typeof sourceWorkspaceId) =>
        workspaceId === sourceWorkspaceId ? sourceSession : targetSession,
      adoptPersistedWorkspace: (session: typeof sourceSession) => {
        if (session.workspaceId === sourceWorkspaceId) sourceSession = session;
        else targetSession = session;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-move-empty'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    const input = {
      threadId,
      tabId: tab.id,
      targetWorkspaceId,
      targetGroupId: targetSession.focusedGroupId,
    };

    await expect(manager.moveEmptyTab(input, sessions as never)).rejects.toThrow(
      'Remove Workspace context',
    );
    thread = ChatThreadSchema.parse({
      ...thread,
      draftDocument: { ...thread.draftDocument!, contexts: [] },
    });
    const result = await manager.moveEmptyTab(input, sessions as never);

    expect(result.snapshot.thread).toMatchObject({
      workspaceId: targetWorkspaceId,
      draft: 'Change the world',
    });
    expect(result.snapshot.thread.draftDocument?.images[0]?.name).toBe('idea.png');
    expect(result.sourceWorkspaceSession.tabs).toHaveLength(0);
    expect(result.targetWorkspaceSession.tabs[0]).toMatchObject({
      id: tab.id,
      workspaceId: targetWorkspaceId,
      threadId,
    });
    expect(result.targetWorkspaceSession.tabGroups[0]?.previewTabId).toBe(tab.id);
    manager.close();
    eventBus.close();
  });
});

describe('Chat configuration', () => {
  test('preserves stale model options for mode-only updates and rejects an explicit unsupported effort', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat-configuration');
    const threadId = ThreadIdSchema.parse('thread-chat-configuration');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId,
      workspaceId,
      title: 'Configured Chat',
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { serviceTier: 'fast', reasoningEffort: 'ultra' },
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let providerListCalls = 0;
    let catalogReady = true;
    let supportsAutoAcceptPermissions = true;
    const storage = {
      listPendingChatActivities: () => [],
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      updateChatThreadConfiguration: (_threadId: ThreadId, patch: Partial<ChatThread>) => {
        thread = ChatThreadSchema.parse({ ...thread, ...patch });
        return thread;
      },
      getChatThreadSequence: () => 1,
    };
    const providers = {
      list: () => {
        providerListCalls += 1;
        return [
          {
            instanceId: providerInstanceId,
            status: catalogReady ? 'ready' : 'error',
            modelsStale: !catalogReady,
            supportsPlan: true,
            supportsAutoAcceptPermissions,
            runtimeModes: ['codex-default', 'codex-full-access'],
            defaultRuntimeMode: 'codex-default',
            models: [
              {
                id: 'gpt-5.6',
                name: 'GPT-5.6',
                isDefault: true,
                reasoningEfforts: ['low'],
                serviceTiers: [],
                availability: 'available',
              },
            ],
          },
        ];
      },
    };
    const eventBus = new RuntimeEventBus(
      RuntimeInstanceIdSchema.parse('runtime-chat-configuration'),
    );
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'codex-full-access',
    });
    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { reasoningEffort: 'ultra', serviceTier: 'fast' },
      interactionMode: 'plan',
      autoAcceptPermissions: true,
    });

    expect(thread.runtimeMode).toBe('codex-full-access');
    expect(thread.interactionMode).toBe('plan');
    expect(thread.autoAcceptPermissions).toBe(true);
    expect(thread.modelOptions).toEqual({ serviceTier: 'fast', reasoningEffort: 'ultra' });
    expect(providerListCalls).toBe(2);
    expect(() =>
      manager.updateConfiguration({
        threadId,
        providerInstanceId,
        modelId: 'gpt-5.6',
        modelOptions: { serviceTier: 'fast', reasoningEffort: 'max' },
      }),
    ).toThrow('Reasoning effort max is unavailable');
    expect(providerListCalls).toBe(3);
    supportsAutoAcceptPermissions = false;
    manager.updateConfiguration({
      threadId,
      providerInstanceId,
      modelId: 'gpt-5.6',
      autoAcceptPermissions: true,
    });
    expect(thread.autoAcceptPermissions).toBe(false);
    catalogReady = false;
    expect(() =>
      (manager as any).resolveModelSelection(providerInstanceId, 'gpt-5.6', {}, false, true),
    ).toThrow('has not completed a live model check');
    manager.close();
    eventBus.close();
  });
});

describe('Chat Provider tool patches', () => {
  test('normalizes Workspace-contained absolute paths and rejects paths outside the Workspace', () => {
    expect(
      normalizeProviderChangedFilePath('/workspace/project', '/workspace/project/src/app.ts'),
    ).toBe('src/app.ts');
    expect(
      normalizeProviderChangedFilePath('/workspace/project', '/workspace/other/secret.ts'),
    ).toBeNull();
    expect(
      normalizeProviderChangedFilePath(
        'C:\\workspace\\project',
        'C:\\workspace\\project\\src\\app.ts',
      ),
    ).toBe('src/app.ts');
  });
});

test.each(['idle', 'running'] as const)(
  'reconciles a late tool completion while %s without changing its original Turn or ordinal',
  (status) => {
    const at = '2026-09-30T00:00:00.000Z';
    const oldTurn = TurnIdSchema.parse('turn-background');
    const newTurn = TurnIdSchema.parse('turn-followup');
    let thread = ChatThreadSchema.parse({
      id: 'thread-background',
      workspaceId: 'workspace-background',
      title: 'Background command',
      providerInstanceId: 'codex',
      modelId: 'model',
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      messageCount: 0,
      configurationLocked: true,
      draft: '',
      status,
      activeTurnId: status === 'running' ? newTurn : null,
      agentTurn:
        status === 'running' ? { logicalTurnId: newTurn, phase: 'provider-running' } : undefined,
      nextOrdinal: 10,
      createdAt: at,
      updatedAt: at,
    });
    const oldActivity = ChatActivitySchema.parse({
      id: `${thread.id}:${oldTurn}:exec-background`,
      threadId: thread.id,
      turnId: oldTurn,
      logicalTurnId: oldTurn,
      itemId: 'exec-background',
      toolCallId: 'exec-background',
      kind: 'tool',
      eventType: 'item.started',
      status: 'resolved',
      ordinal: 2,
      title: 'Run command',
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'stopped',
      },
      createdAt: at,
      updatedAt: at,
    });
    const activities = new Map([[oldActivity.id, oldActivity]]);
    const storage = {
      getChatThreadSequence: () => 1,
      getChatThread: () => thread,
      getChatActivity: (id: string) => activities.get(id),
      getChatSnapshot: () => ({ thread, messages: [], activities: [...activities.values()] }),
      saveChatActivityProjection: (next: ChatThread, activity: typeof oldActivity) => {
        thread = next;
        activities.set(activity.id, activity);
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-background'));
    const manager = new ChatManager(storage as never, {} as never, bus);
    const previous = thread;
    bus.publish({
      eventId: 'late-output',
      type: 'item.updated',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId: thread.id,
      turnId: oldTurn,
      itemId: 'exec-background',
      createdAt: at,
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'inProgress',
        outputDelta: 'Finished',
      },
    });
    bus.publish({
      eventId: 'late-completion',
      type: 'item.completed',
      provider: 'codex',
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      threadId: thread.id,
      turnId: oldTurn,
      itemId: 'exec-background',
      createdAt: at,
      payload: {
        toolName: 'commandExecution',
        toolCallId: 'exec-background',
        itemType: 'command',
        action: 'run',
        status: 'completed',
        exitCode: 0,
      },
    });
    expect([...activities.values()]).toHaveLength(1);
    expect(activities.get(oldActivity.id)).toMatchObject({
      turnId: oldTurn,
      logicalTurnId: oldTurn,
      ordinal: 2,
      status: 'done',
      detail: 'Finished',
    });
    expect(thread).toMatchObject({
      activeTurnId: previous.activeTurnId,
      agentTurn: previous.agentTurn,
      status,
      nextOrdinal: 10,
    });
    if (status === 'running') {
      bus.publish({
        eventId: 'unknown-old-tool',
        type: 'item.completed',
        provider: 'codex',
        providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
        threadId: thread.id,
        turnId: oldTurn,
        itemId: 'unknown',
        createdAt: at,
        payload: {
          toolName: 'commandExecution',
          toolCallId: 'unknown',
          itemType: 'command',
          action: 'run',
          status: 'completed',
        },
      });
      expect(activities.size).toBe(1);
    }
    manager.close();
    bus.close();
  },
);

test('idle reclamation rechecks approvals and queued work, then resumes the same cursor', async () => {
  const createdAt = '2026-01-01T00:00:00.000Z';
  const threadId = ThreadIdSchema.parse('idle-test');
  const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
  let thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: 'idle-workspace',
    title: 'Idle',
    providerInstanceId,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'idle',
    activeTurnId: null,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let session = ProviderSessionSchema.parse({
    threadId,
    providerInstanceId,
    provider: 'codex',
    status: 'ready',
    cwd: '/tmp',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'codex', threadId: 'native-idle' },
    createdAt,
    updatedAt: createdAt,
  });
  let resident = true;
  let stopped = 0;
  let pending = false;
  let childRunning = false;
  const adapter = {
    hasSession: () => resident,
    stopSession: async () => {
      resident = false;
      stopped++;
    },
    recoverSession: async (input: { session: ProviderSession }) => {
      expect(input.session.resumeCursor).toEqual({ provider: 'codex', threadId: 'native-idle' });
      resident = true;
      return { ...input.session, status: 'ready' };
    },
  };
  const storage = {
    getSession: () => session,
    saveSession: (next: ProviderSession) => {
      session = next;
    },
    getChatThread: () => thread,
    listPendingChatActivities: () => (pending ? [{}] : []),
    listChatChildThreads: () => (childRunning ? [{ id: 'child', status: 'running' }] : []),
    listChatProviderAgents: () => [],
  };
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('idle-test-runtime'));
  const manager = new ChatManager(storage as never, { get: () => adapter } as never, events);
  const ready = () =>
    manager.sessions.ensureReady({
      threadId,
      providerInstanceId,
      cwd: '/tmp',
      runtimeMode: 'provider-default',
    });
  try {
    await ready();
    expect(await manager.cleanupIdleSessions(Date.parse(createdAt) + 5 * 60_000 - 1)).toBe(0);
    const now = Date.parse(createdAt) + 5 * 60_000;
    pending = true;
    expect(await manager.cleanupIdleSessions(now)).toBe(0);
    pending = false;
    childRunning = true;
    expect(await manager.cleanupIdleSessions(now)).toBe(0);
    childRunning = false;
    // Simulate a newly accepted turn between scheduling and entering the command queue.
    const race = manager.cleanupIdleSessions(now);
    thread = { ...thread, status: 'running' };
    expect(await race).toBe(0);
    thread = { ...thread, status: 'idle' };
    const first = manager.cleanupIdleSessions(now);
    expect(manager.cleanupIdleSessions(now)).toBe(first);
    expect(await first).toBe(1);
    expect(stopped).toBe(1);
    expect(thread.status).toBe('idle');
    await ready();
    expect(resident).toBeTrue();
    expect(session.status).toBe('ready');
  } finally {
    await manager.close();
    events.close();
  }
});

for (const mode of ['plan', 'default'] as const) {
  test(`only a live completed plan turn requests a decision (mode: ${mode})`, () => {
    const now = '2026-01-01T00:00:00.000Z';
    const turnId = TurnIdSchema.parse('decision-turn');
    let thread = ChatThreadSchema.parse({
      id: 'decision-thread',
      workspaceId: 'decision-workspace',
      providerInstanceId: 'codex',
      modelId: 'gpt-5',
      title: 'Decision',
      runtimeMode: 'provider-default',
      interactionMode: mode,
      configurationLocked: true,
      status: 'running',
      activeTurnId: turnId,
      agentTurn: { logicalTurnId: turnId, phase: 'provider-running' },
      turnConfiguration: {
        providerInstanceId: 'codex',
        modelId: 'gpt-5',
        runtimeMode: 'provider-default',
        interactionMode: mode,
      },
      messageCount: 1,
      draft: '',
      createdAt: now,
      updatedAt: now,
    });
    let message = ChatMessageSchema.parse({
      id: 'decision-plan',
      threadId: thread.id,
      turnId,
      ordinal: 0,
      role: 'assistant',
      proposedPlan: true,
      content: '# Plan',
      status: 'done',
      createdAt: now,
      updatedAt: now,
    });
    let requests = 0;
    let sequence = 0;
    const storage = {
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      getChatThreadSequence: () => sequence,
      getChatPlan: () => (thread.pendingPlanRequest ? message : undefined),
      listPendingChatActivities: () => [],
      saveChatThread: (next: ChatThread) => {
        thread = next;
        sequence++;
        return thread;
      },
      saveChatMessageProjection: (next: ChatThread, value: ChatMessage) => {
        thread = next;
        message = value;
        sequence++;
      },
      createChatPlanRequest: (_id: ThreadId, _turn: TurnId, next: ChatThread) => {
        expect(next.latestTurn?.state).toBe('done');
        expect(next.activeTurnId).toBeNull();
        requests++;
        thread = {
          ...next,
          pendingPlanRequest: { id: 'decision-request', messageId: message.id, turnId },
        };
        sequence++;
        return thread;
      },
    };
    const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('decision-runtime'));
    const manager = new ChatManager(storage as never, {} as never, bus);
    let authoritativePlan: unknown;
    bus.on(({ event }) => {
      if (event.type === 'chat.updated') authoritativePlan = event.activePlan;
    });
    const completed = {
      eventId: 'decision-completed',
      type: 'turn.completed' as const,
      threadId: thread.id,
      turnId,
      provider: 'codex' as const,
      providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
      createdAt: now,
      payload: {},
    };
    try {
      bus.publish(completed);
      expect(requests).toBe(mode === 'plan' ? 1 : 0);
      expect(authoritativePlan).toEqual(mode === 'plan' ? message : null);
      thread = { ...thread, pendingPlanRequest: undefined };
      bus.publish({ ...completed, eventId: 'decision-completed-replay' });
      expect(requests).toBe(mode === 'plan' ? 1 : 0);
      expect(authoritativePlan).toBeNull();
    } finally {
      manager.close();
      bus.close();
    }
  });
}
