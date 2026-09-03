import { describe, expect, test } from 'bun:test';
import { CHAT_ACTIVITY_DETAIL_MAX_LENGTH, ChatActivitySchema, ChatMessageSchema, ChatThreadSchema, ProviderInstanceIdSchema, ProviderSessionSchema, RuntimeInstanceIdSchema, ThreadIdSchema, TurnIdSchema, WorkspaceIdSchema, type ChatMessage, type ChatThread, type ProviderSession } from '@hearth/contracts';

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
