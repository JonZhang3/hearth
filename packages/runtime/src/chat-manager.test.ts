import { describe, expect, test } from 'bun:test';
import { CHAT_ACTIVITY_DETAIL_MAX_LENGTH, ChatActivitySchema, ChatMessageSchema, ChatThreadSchema, ProviderInstanceIdSchema, ProviderSessionSchema, RuntimeInstanceIdSchema, ThreadIdSchema, TurnIdSchema, WorkspaceIdSchema, WorkspaceSessionSchema, type ChatMessage, type ChatThread, type ProviderSession, type ThreadId } from '@hearth/contracts';

import { ChatManager, formatBoundedActivityDetail } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

describe('Chat manager recovery', () => {
  test('reconciles an interrupted running Chat after native Session recovery', async () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-recovery');
    const threadId = ThreadIdSchema.parse('thread-recovery');
    const turnId = TurnIdSchema.parse('turn-recovery');
    const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread: ChatThread = ChatThreadSchema.parse({
      id: threadId, workspaceId, title: 'Recovery', providerInstanceId, modelId: 'gpt-5.6', runtimeMode: 'approval-required', interactionMode: 'default',
      messageCount: 0, configurationLocked: true, status: 'running', activeTurnId: turnId, revision: 0, draft: '', createdAt, updatedAt: createdAt,
    });
    let message: ChatMessage = ChatMessageSchema.parse({
      id: `${turnId}:assistant`, threadId, turnId, role: 'assistant', stream: 'assistant', content: 'partial', status: 'streaming', createdAt, updatedAt: createdAt,
    });
    let session: ProviderSession = ProviderSessionSchema.parse({
      threadId, providerInstanceId, provider: 'codex', status: 'running', cwd: '/workspace', runtimeMode: 'approval-required',
      resumeCursor: { provider: 'codex', threadId: 'native-thread' }, activeTurnId: turnId, createdAt, updatedAt: createdAt,
    });
    const storage = {
      listRecoverableSessions: () => [session],
      saveTurn: () => undefined,
      saveSession: (next: ProviderSession) => { session = next; },
      getChatThread: () => thread,
      getChatSnapshot: () => ({ thread, messages: [message], activities: [] }),
      saveChatMessageProjection: (nextThread: ChatThread, nextMessage: ChatMessage) => {
        thread = nextThread;
        message = ChatMessageSchema.parse(nextMessage);
      },
      listPendingChatActivities: () => [],
      saveChatThread: (next: ChatThread) => { thread = next; return next; },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-test'));
    const adapter = {
      recoverSession: ({ session }: { session: ReturnType<typeof ProviderSessionSchema.parse> }) => Promise.resolve({ ...session, status: 'ready' as const, activeTurnId: undefined }),
    };
    const manager = new ChatManager(storage as never, { get: () => adapter } as never, eventBus);

    await manager.start();

    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('completed');
    expect(session.status).toBe('ready');

    thread = ChatThreadSchema.parse({ ...thread, status: 'running', activeTurnId: turnId });
    message = ChatMessageSchema.parse({ ...message, status: 'streaming' });
    eventBus.publish({
      eventId: 'session-exited', type: 'session.exited', createdAt: '2026-01-01T00:00:02.000Z',
      provider: 'codex', providerInstanceId, threadId, payload: { reason: 'stopped' },
    });
    expect(thread.status).toBe('interrupted');
    expect(thread.activeTurnId).toBeNull();
    expect(message.status).toBe('completed');
    manager.close();
    eventBus.close();
  });
});

describe('Chat defaults', () => {
  test('applies the application model and effort when creating a new Chat', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-default-chat');
    const createdAt = '2026-01-01T00:00:00.000Z';
    const currentSession = WorkspaceSessionSchema.parse({
      schemaVersion: 2,
      workspaceId,
      tabs: [],
      activeTabId: null,
      sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
      updatedAt: createdAt,
    });
    let savedThread: ChatThread | undefined;
    const storage = {
      getWorkspace: () => ({ availability: 'available' }),
      createChatThreadWithWorkspaceSession: (thread: ChatThread) => { savedThread = thread; },
    };
    const providers = {
      resolveDefaultChatSelection: () => ({
        instanceId: ProviderInstanceIdSchema.parse('codex'),
        model: 'gpt-5.6',
        options: { reasoningEffort: 'high' },
      }),
    };
    const sessions = {
      getWorkspace: () => currentSession,
      adoptPersistedWorkspace: () => undefined,
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-default-chat'));
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    const result = manager.createTab({
      workspaceId,
      tabId: 'tab-default-chat',
      runtimeMode: 'approval-required',
      interactionMode: 'default',
    }, sessions as never);

    expect(result.snapshot.thread).toMatchObject({
      providerInstanceId: 'codex',
      modelId: 'gpt-5.6',
      modelOptions: { reasoningEffort: 'high' },
    });
    expect(savedThread).toEqual(result.snapshot.thread);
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
      runtimeMode: 'approval-required',
      interactionMode: 'default',
      messageCount: 1,
      configurationLocked: true,
      status: 'idle',
      activeTurnId: null,
      revision: 0,
      draft: '',
      createdAt,
      updatedAt: createdAt,
    });
    let providerListCalls = 0;
    const storage = {
      getChatSnapshot: () => ({ thread, messages: [], activities: [] }),
      updateChatThreadConfiguration: (_threadId: ThreadId, _expectedRevision: number, patch: Partial<ChatThread>) => {
        thread = ChatThreadSchema.parse({ ...thread, ...patch, revision: thread.revision + 1 });
        return thread;
      },
    };
    const providers = {
      list: () => {
        providerListCalls += 1;
        return [{
          instanceId: providerInstanceId,
          models: [{ id: 'gpt-5.6', name: 'GPT-5.6', isDefault: true, reasoningEfforts: ['low'], serviceTiers: [], availability: 'available' }],
        }];
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-chat-configuration'));
    const manager = new ChatManager(storage as never, providers as never, eventBus);

    manager.updateConfiguration({
      threadId,
      expectedRevision: 0,
      providerInstanceId,
      modelId: 'gpt-5.6',
      runtimeMode: 'full-access',
    });
    manager.updateConfiguration({
      threadId,
      expectedRevision: 1,
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { reasoningEffort: 'ultra', serviceTier: 'fast' },
      interactionMode: 'plan',
    });

    expect(thread.runtimeMode).toBe('full-access');
    expect(thread.interactionMode).toBe('plan');
    expect(thread.modelOptions).toEqual({ serviceTier: 'fast', reasoningEffort: 'ultra' });
    expect(providerListCalls).toBe(0);
    expect(() => manager.updateConfiguration({
      threadId,
      expectedRevision: 2,
      providerInstanceId,
      modelId: 'gpt-5.6',
      modelOptions: { serviceTier: 'fast', reasoningEffort: 'max' },
    })).toThrow('Reasoning effort max is unavailable');
    expect(providerListCalls).toBe(1);
    manager.close();
    eventBus.close();
  });
});

describe('Chat activity detail bounds', () => {
  test('keeps exact limits and reserves room for the truncation marker', () => {
    const exact = formatBoundedActivityDetail({ value: 'x'.repeat(CHAT_ACTIVITY_DETAIL_MAX_LENGTH - 17) });
    expect(exact?.length).toBe(CHAT_ACTIVITY_DETAIL_MAX_LENGTH);
    expect(exact?.endsWith('\n…')).toBe(false);

    const detail = formatBoundedActivityDetail({ value: `🙂${'x'.repeat(CHAT_ACTIVITY_DETAIL_MAX_LENGTH)}` });
    expect(detail?.length).toBe(CHAT_ACTIVITY_DETAIL_MAX_LENGTH);
    expect(detail?.endsWith('\n…')).toBe(true);
    expect(() => ChatActivitySchema.shape.detail.unwrap().parse(detail)).not.toThrow();
  });
});

describe('Chat snapshot pagination', () => {
  test('uses the latest bounded page for default reads and draft mutations', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-pagination');
    const threadId = ThreadIdSchema.parse('thread-pagination');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId, workspaceId, title: 'Pagination', providerInstanceId: null, modelId: null,
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 100,
      configurationLocked: false, status: 'idle', activeTurnId: null, revision: 0,
      draft: '', createdAt, updatedAt: createdAt,
    });
    const pages: Array<{ turnLimit?: number; beforeCursor?: string } | undefined> = [];
    const storage = {
      getChatSnapshot: (_threadId: ThreadId, page?: { turnLimit?: number; beforeCursor?: string }) => {
        pages.push(page);
        return { thread, messages: [], activities: [], page: { beforeCursor: null, hasMore: false } };
      },
      updateChatDraft: (_threadId: ThreadId, draft: string) => {
        thread = ChatThreadSchema.parse({ ...thread, draft, revision: thread.revision + 1 });
        return thread;
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-pagination'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);

    manager.get(threadId);
    manager.updateDraft({ threadId, draft: 'unsent text' });

    expect(pages).toEqual([{ turnLimit: 25 }, { turnLimit: 25 }]);
    manager.close();
    eventBus.close();
  });

  test('preserves an explicit history cursor', () => {
    const threadId = ThreadIdSchema.parse('thread-history-page');
    const pages: Array<{ turnLimit?: number; beforeCursor?: string } | undefined> = [];
    const storage = {
      getChatSnapshot: (_threadId: ThreadId, page?: { turnLimit?: number; beforeCursor?: string }) => {
        pages.push(page);
        return { thread: {} };
      },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-history-page'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);

    expect(() => manager.get(threadId, { turnLimit: 10, beforeCursor: '42' })).not.toThrow();
    expect(pages).toEqual([{ turnLimit: 10, beforeCursor: '42' }]);
    manager.close();
    eventBus.close();
  });
});

describe('Chat provider projections', () => {
  test('preserves content and tool order while updating one logical tool row', () => {
    const workspaceId = WorkspaceIdSchema.parse('workspace-projection');
    const threadId = ThreadIdSchema.parse('thread-projection');
    const turnId = TurnIdSchema.parse('turn-projection');
    const providerInstanceId = ProviderInstanceIdSchema.parse('pi');
    const createdAt = '2026-01-01T00:00:00.000Z';
    let thread = ChatThreadSchema.parse({
      id: threadId, workspaceId, title: 'Projection', providerInstanceId, modelId: 'model',
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 0,
      configurationLocked: true, status: 'running', activeTurnId: turnId, revision: 0,
      draft: '', createdAt, updatedAt: createdAt,
    });
    const messages = new Map<string, ChatMessage>();
    const activities = new Map<string, ReturnType<typeof ChatActivitySchema.parse>>();
    const storage = {
      getChatThread: () => thread,
      getChatMessage: (id: string) => messages.get(id),
      getChatActivity: (id: string) => activities.get(id),
      getChatSnapshot: () => ({ thread, messages: [...messages.values()], activities: [...activities.values()] }),
      saveChatMessageProjection: (next: ChatThread, message: ChatMessage) => { thread = next; messages.set(message.id, message); },
      saveChatActivityProjection: (next: ChatThread, activity: ReturnType<typeof ChatActivitySchema.parse>) => { thread = next; activities.set(activity.id, activity); },
    };
    const eventBus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-projection'));
    const manager = new ChatManager(storage as never, {} as never, eventBus);
    const publish = (eventId: string, type: 'content.delta' | 'item.started' | 'item.completed', payload: Record<string, unknown>, itemId?: string) => eventBus.publish({
      eventId, type, createdAt, provider: 'pi', providerInstanceId, threadId, turnId,
      ...(itemId ? { itemId } : {}), payload,
    });

    publish('content-1', 'content.delta', { stream: 'assistant', blockId: '0', delta: 'before' });
    publish('tool-1-start', 'item.started', { toolName: 'read', toolCallId: 'call-1', itemType: 'file-read', action: 'read', target: 'a.ts', status: 'inProgress' }, 'call-1');
    publish('tool-1-end', 'item.completed', { toolName: 'read', toolCallId: 'call-1', itemType: 'file-read', action: 'read', target: 'a.ts', status: 'completed' }, 'call-1');
    publish('content-2', 'content.delta', { stream: 'assistant', blockId: '2', delta: 'after' });

    expect([...messages.values()].map(({ content, ordinal }) => [content, ordinal])).toEqual([['before', 0], ['after', 2]]);
    expect([...activities.values()]).toHaveLength(1);
    expect(activities.get('call-1')).toMatchObject({ status: 'completed', ordinal: 1, title: 'Read file' });
    expect(thread.nextOrdinal).toBe(3);
    manager.close();
    eventBus.close();
  });
});
