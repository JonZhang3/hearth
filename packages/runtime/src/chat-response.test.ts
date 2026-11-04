import {
  type ChatThread,
  type ChatUpdatedEvent,
  type ThreadId,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';
import { expect, test } from 'bun:test';
import {
  ChatMessageSchema,
  ChatThreadSchema,
  ProviderAccountIdSchema,
  ProviderSessionSchema,
  RuntimeInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ChatActivity,
  type ChatMessage,
} from '@hearth/contracts';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';

const threadId = ThreadIdSchema.parse('response-thread');
const turnId = TurnIdSchema.parse('response-turn');
const createdAt = '2026-09-12T00:00:00.000Z';

/** Uses real event projection with an in-memory storage boundary to exercise lifecycle sequences. */
function harness(
  respond: (input: unknown) => Promise<void> = async () => {},
  recover: () => Promise<unknown> = async () => ({ status: 'ready' }),
  providerAccountId: ReturnType<typeof ProviderAccountIdSchema.parse> | null = null,
  resident = false,
) {
  let thread = ChatThreadSchema.parse({
    id: threadId,
    workspaceId: 'workspace',
    title: 'Test',
    providerInstanceId: 'codex',
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'plan',
    messageCount: 0,
    configurationLocked: true,
    status: 'running',
    activeTurnId: turnId,
    draft: '',
    createdAt,
    updatedAt: createdAt,
  });
  let session = {
    threadId,
    provider: 'codex' as const,
    providerInstanceId: 'codex',
    providerAccountId,
    status: 'interrupted' as const,
    cwd: '/workspace',
    runtimeMode: 'provider-default' as const,
    modelSelection: { instanceId: 'codex', model: 'model', options: {} },
    resumeCursor: { provider: 'codex' as const, threadId: 'native-thread' },
    createdAt,
    updatedAt: createdAt,
  };
  const messages = new Map<string, ChatMessage>();
  let messageWrites = 0;
  let durableSequence = 0;
  const activities = new Map<string, ChatActivity>();
  const events = new Set<string>();
  const storage = {
    getSession: () => session,
    saveSession: (value: typeof session) => {
      session = value;
    },
    getWorkspace: () => ({ id: 'workspace', path: '/workspace', availability: 'available' }),
    hasChatEvent: (id: string) => events.has(id),
    getChatThreadSequence: () => durableSequence,
    getChatThread: () => thread,
    getChatMessage: (id: string) => messages.get(id),
    getChatActivity: (id: string) => activities.get(id),
    getLatestChatTaskList: (_threadId: unknown, eventType: string) =>
      [...activities.values()]
        .filter((activity) => activity.eventType === eventType && activity.steps)
        .sort((a, b) => b.ordinal - a.ordinal)[0],
    getChatSnapshot: () => ({
      snapshotSequence: durableSequence,
      thread,
      messages: [...messages.values()],
      activities: [...activities.values()],
    }),
    listPendingChatActivities: (_threadId?: unknown, requestedTurnId?: string) =>
      [...activities.values()].filter(
        (item) =>
          (item.status === 'pending' || item.status === 'running') &&
          (!requestedTurnId || item.turnId === requestedTurnId),
      ),
    saveChatThread: (value: ChatThread) => {
      durableSequence += 1;
      thread = value;
      return value;
    },
    updateChatMessageQueue: (_threadId: ThreadId, update: (value: ChatThread) => ChatThread) => {
      thread = update(thread);
      return thread;
    },
    saveChatMessageProjection: (value: ChatThread, message: ChatMessage, id: string) => {
      durableSequence += 1;
      messageWrites += 1;
      thread = value;
      messages.set(message.id, message);
      events.add(id);
    },
    saveChatActivityProjection: (value: ChatThread, activity: ChatActivity, id: string) => {
      durableSequence += 1;
      thread = value;
      activities.set(activity.id, activity);
      events.add(id);
    },
  };
  const bus = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('response-runtime'));
  const resolvedProviderAccountIds: Array<typeof providerAccountId> = [];
  const adapter = {
    kind: 'codex' as const,
    config: { instanceId: 'codex', displayName: 'Codex' },
    hasSession: () => resident,
    recoverSession: recover,
    interruptTurn: async () => {},
  };
  const manager = new ChatManager(
    storage as never,
    {
      getCodex: (_instanceId: unknown, accountId: typeof providerAccountId) => {
        resolvedProviderAccountIds.push(accountId);
        return { respondApproval: respond, respondUserInput: respond };
      },
      get: () => adapter,
      list: () => [
        {
          instanceId: 'codex',
          models: [{ id: 'model', availability: 'available', reasoningEfforts: [] }],
        },
      ],
      listSettings: () => [
        {
          config: adapter.config,
          snapshot: { models: [{ id: 'model', isDefault: true, availability: 'available' }] },
        },
      ],
    } as never,
    bus,
  );
  const updates: ChatUpdatedEvent[] = [];
  if (resident) manager.sessions.adoptFork(ProviderSessionSchema.parse(session));
  bus.on(({ event }) => {
    if (event.type === 'chat.updated') updates.push(event);
  });
  let eventSequence = 0;
  return {
    manager,
    messages,
    activities,
    updates,
    thread: () => thread,
    messageWrites: () => messageWrites,
    resolvedProviderAccountIds,
    publish: (
      type: ProviderRuntimeEvent['type'],
      payload: Record<string, unknown>,
      refs: Partial<ProviderRuntimeEvent> = {},
    ) =>
      bus.publish({
        eventId: `event-${eventSequence++}`,
        type,
        provider: 'codex',
        threadId,
        turnId,
        createdAt,
        payload,
        ...refs,
      }),
    close: () => {
      manager.close();
      bus.close();
    },
  };
}

test('replayed deltas do not duplicate content and final snapshots replace partial text', () => {
  const h = harness();
  h.publish('content.delta', { delta: 'par', blockId: 'message' }, { eventId: 'repeat' });
  h.publish('content.delta', { delta: 'par', blockId: 'message' }, { eventId: 'repeat' });
  expect([...h.messages.values()][0]).toMatchObject({ content: 'par', status: 'streaming' });
  h.publish('content.completed', {
    delta: 'partial response',
    blockId: 'message',
    phase: 'final_answer',
  });
  expect([...h.messages.values()]).toHaveLength(1);
  expect([...h.messages.values()][0]).toMatchObject({
    content: 'partial response',
    status: 'done',
    phase: 'final_answer',
    ordinal: 0,
  });
  h.close();
});

test('interaction requests publish buffered text before the request', () => {
  const h = harness();
  h.publish('content.delta', { delta: 'Review ', blockId: 'message' });
  h.publish('content.delta', { delta: 'this first.', blockId: 'message' });
  expect([...h.messages.values()][0]).toMatchObject({ content: 'Review ', status: 'streaming' });
  h.publish(
    'approval.requested',
    { params: { command: 'ls', availableDecisions: ['accept', 'cancel'] } },
    { requestId: 'request', itemId: 'tool' },
  );
  expect([...h.messages.values()][0]).toMatchObject({
    content: 'Review this first.',
    status: 'streaming',
  });
  h.close();
});

test('interaction responses use the account pinned to the Provider session', async () => {
  const providerAccountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
  const h = harness(undefined, undefined, providerAccountId);
  h.publish(
    'approval.requested',
    { params: { command: 'ls', availableDecisions: ['accept', 'cancel'] } },
    { requestId: 'approval', itemId: 'tool' },
  );
  await h.manager.respondApproval({
    threadId,
    requestId: 'approval',
    decision: 'accept',
  });
  h.publish(
    'userInput.requested',
    { params: { questions: [{ id: 'q', question: 'Choose' }] } },
    { requestId: 'question' },
  );
  await h.manager.respondUserInput({
    threadId,
    requestId: 'question',
    answers: { q: ['answer'] },
  });

  expect(h.resolvedProviderAccountIds).toEqual([providerAccountId, providerAccountId]);
  h.close();
});

test('interrupted turns retain partial content and retire outstanding interactions', () => {
  const h = harness();
  h.publish('content.delta', { delta: 'partial', blockId: 'message' });
  h.publish(
    'userInput.requested',
    { params: { questions: [{ id: 'q', question: 'Choose', options: [{ label: 'Yes' }] }] } },
    { requestId: 'request' },
  );
  h.publish('turn.interrupted', {});
  expect([...h.messages.values()][0]).toMatchObject({ content: 'partial', interrupted: true });
  expect(h.manager.get(threadId).pendingInteractions).toEqual([]);
  expect(h.thread().status).toBe('interrupted');
  expect(
    [...h.activities.values()].some((activity) => activity.eventType === 'chat.turn.stopped'),
  ).toBe(false);
  h.close();
});

test('recovery failure without an explicit turn only settles the active turn', () => {
  const h = harness();
  const historicalTurnId = TurnIdSchema.parse('historical-turn');
  const historicalUpdatedAt = '2026-09-11T00:00:00.000Z';
  h.messages.set(
    'historical-plan',
    ChatMessageSchema.parse({
      id: 'historical-plan',
      threadId,
      turnId: historicalTurnId,
      role: 'assistant',
      stream: 'assistant',
      content: '# Historical plan',
      proposedPlan: true,
      status: 'done',
      ordinal: 0,
      createdAt: historicalUpdatedAt,
      updatedAt: historicalUpdatedAt,
    }),
  );
  h.publish('content.delta', { delta: '# Current plan', blockId: 'current-plan' });
  h.publish('thread.recovery.failed', { message: 'Could not recover' }, { turnId: undefined });

  expect(h.messages.get('historical-plan')).toMatchObject({
    status: 'done',
    updatedAt: historicalUpdatedAt,
  });
  expect(h.messages.get('historical-plan')).not.toHaveProperty('interrupted');
  expect(h.messages.get(`${turnId}:assistant:current-plan`)).toMatchObject({
    status: 'failed',
    interrupted: false,
  });
  h.close();
});

test('session exit only interrupts messages from its active turn', () => {
  const h = harness();
  const historicalTurnId = TurnIdSchema.parse('historical-turn');
  h.messages.set(
    'historical-plan',
    ChatMessageSchema.parse({
      id: 'historical-plan',
      threadId,
      turnId: historicalTurnId,
      role: 'assistant',
      stream: 'assistant',
      content: '# Historical plan',
      proposedPlan: true,
      status: 'done',
      ordinal: 0,
      createdAt,
      updatedAt: createdAt,
    }),
  );
  h.publish('content.delta', { delta: 'Partial response', blockId: 'current' });
  h.publish('session.exited', { reason: 'crashed' }, { turnId: undefined });

  expect(h.messages.get('historical-plan')).toMatchObject({ status: 'done' });
  expect(h.messages.get('historical-plan')).not.toHaveProperty('interrupted');
  expect(h.messages.get(`${turnId}:assistant:current`)).toMatchObject({
    status: 'done',
    interrupted: true,
  });
  h.close();
});

test('late completion from another turn cannot settle the active turn', () => {
  const h = harness();
  h.publish(
    'content.completed',
    { delta: 'Old response', blockId: 'old' },
    { turnId: TurnIdSchema.parse('old-turn') },
  );
  h.publish('turn.completed', {}, { turnId: TurnIdSchema.parse('old-turn') });
  expect(h.thread().activeTurnId).toBe(turnId);
  expect(h.thread().status).toBe('running');
  expect(h.messages.size).toBe(0);
  h.close();
});

test('answer display metadata survives provider echoes and removes secret details', () => {
  const h = harness();
  h.publish(
    'userInput.requested',
    {
      params: {
        questions: [
          { id: 'q', question: 'Choose' },
          { id: 'password', question: 'Password', isSecret: true },
        ],
      },
    },
    { requestId: 'question' },
  );
  h.publish(
    'userInput.resolved',
    {
      answers: { q: ['same'], password: ['secret'] },
      answerDetails: {
        q: { selected: [], custom: 'same' },
        password: { selected: [], custom: 'secret' },
      },
    },
    { requestId: 'question' },
  );
  h.publish(
    'userInput.resolved',
    { answers: { q: ['same'], password: ['secret'] } },
    { requestId: 'question' },
  );
  const record = [...h.activities.values()][0]!;
  expect(record.answerDetails).toEqual({ q: { selected: [], custom: 'same' } });
  expect(record.payload.answerDetails).toEqual(record.answerDetails);
  expect(record.payload.answers).toEqual({ q: ['same'], password: [] });
  h.close();
});

test('answer metadata is validated before submission and persists only after success', async () => {
  const received: unknown[] = [];
  let fail = true;
  const h = harness(async (input) => {
    received.push(input);
    if (fail) throw new Error('Provider disconnected');
  });
  h.publish(
    'userInput.requested',
    { params: { questions: [{ id: 'q', question: 'Choose', options: [{ label: 'Same' }] }] } },
    { requestId: 'question' },
  );
  const input = {
    threadId,
    requestId: 'question',
    answers: { q: ['Same'] },
    answerDetails: { q: { selected: [], custom: 'Same' } },
  };
  await expect(
    h.manager.respondUserInput({
      ...input,
      answerDetails: { q: { selected: [], custom: 'Different' } },
    }),
  ).rejects.toThrow('do not match');
  expect(received).toHaveLength(0);
  await expect(h.manager.respondUserInput(input)).rejects.toThrow('Provider disconnected');
  expect([...h.activities.values()][0]?.answerDetails).toBeUndefined();
  expect([...h.activities.values()][0]?.status).toBe('pending');
  fail = false;
  await h.manager.respondUserInput(input);
  expect(received.at(-1)).toEqual({ threadId, requestId: 'question', answers: input.answers });
  expect([...h.activities.values()][0]?.answerDetails).toEqual(input.answerDetails);
  h.close();
});

test('writer conflicts block the composer and retry only reopens the native session', async () => {
  let attempts = 0;
  const h = harness(undefined, async () => {
    attempts += 1;
    if (attempts === 1) throw new Error('thread native already has an active writer');
    return { status: 'ready' };
  });
  h.publish('turn.failed', { message: 'thread native already has an active writer' });
  expect(h.manager.get(threadId).thread.composerBlock).toBe('active-writer');
  expect(await h.manager.action(threadId, { action: 'session.retry' })).toEqual({
    action: 'session.retry',
    status: 'blocked',
  });
  expect(h.manager.get(threadId).thread.composerBlock).toBe('active-writer');
  expect(await h.manager.action(threadId, { action: 'session.retry' })).toEqual({
    action: 'session.retry',
    status: 'ready',
  });
  expect(h.manager.get(threadId).thread).toMatchObject({
    status: 'idle',
    composerBlock: undefined,
  });
  expect(h.messages.size).toBe(0);
  expect(h.activities.size).toBe(1);
  expect(attempts).toBe(2);
  h.close();
});

test('native writer errors settle running tools and block the composer immediately', () => {
  const h = harness();
  h.publish('item.started', {
    toolName: 'commandExecution',
    toolCallId: 'tool',
    itemType: 'command',
    action: 'run',
    status: 'inProgress',
  });
  h.publish('runtime.error', { params: { message: 'thread native already has an active writer' } });
  expect(h.manager.get(threadId).thread).toMatchObject({
    status: 'failed',
    activeTurnId: null,
    composerBlock: 'active-writer',
  });
  expect([...h.activities.values()].find((activity) => activity.kind === 'tool')?.status).toBe(
    'resolved',
  );
  h.close();
});

test('replayed task creation cannot regress a task already marked completed', () => {
  const h = harness();
  const create = {
    update: { operation: 'upsert', step: { id: '1', title: 'Inspect', status: 'pending' } },
    sourceToolCallId: 'create-1',
  };
  h.publish('claude.todo.updated', create);
  h.publish('claude.todo.updated', {
    update: { operation: 'upsert', step: { id: '1', status: 'completed' } },
    sourceToolCallId: 'update-1',
  });
  h.publish('claude.todo.updated', create);
  expect(h.activities.size).toBe(1);
  expect([...h.activities.values()][0]?.steps?.[0]?.status).toBe('completed');
  h.close();
});
