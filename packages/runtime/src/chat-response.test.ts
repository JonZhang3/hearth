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
  type ChatThread,
  type ChatUpdatedEvent,
  type ThreadId,
  type ProviderRuntimeEvent,
} from '@hearth/contracts';
import { ChatManager } from './chat-manager';
import { RuntimeEventBus } from './event-bus';
import { projectChatInteraction } from './chat-interaction';
import { claudeTaskListUpdate } from './providers/claude-task-list';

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

test.each([false, true])(
  'user stop persists one timed Turn marker with output=%s',
  async (output) => {
    const h = harness();
    h.thread().latestTurn = {
      turnId,
      state: 'running',
      requestedAt: createdAt,
      startedAt: createdAt,
      completedAt: null,
      assistantMessageId: null,
    };
    h.thread().agentTurn = { logicalTurnId: turnId, phase: 'provider-running' };
    if (output) h.publish('content.delta', { delta: 'partial', blockId: 'message' });
    const result = await h.manager.interrupt(threadId, 'user');
    const markers = result.activities.filter(
      (activity) => activity.eventType === 'chat.turn.stopped',
    );
    expect(markers).toHaveLength(1);
    expect(markers[0]).toMatchObject({
      turnId,
      logicalTurnId: turnId,
      status: 'done',
      payload: { durationMs: Date.parse(markers[0]!.createdAt) - Date.parse(createdAt) },
    });
    expect(result.thread.status).toBe('interrupted');
    if (output) expect(result.messages[0]).toMatchObject({ content: 'partial', interrupted: true });
    await h.manager.interrupt(threadId, 'user');
    expect(
      [...h.activities.values()].filter((activity) => activity.eventType === 'chat.turn.stopped'),
    ).toHaveLength(1);
    h.close();
  },
);

test.each(['default', 'internal', 'shutdown'] as const)(
  '%s interruption settles partial output without attributing it to the user',
  async (source) => {
    const h = harness(undefined, undefined, null, source === 'shutdown');
    h.thread().latestTurn = {
      turnId,
      state: 'running',
      requestedAt: createdAt,
      startedAt: createdAt,
      completedAt: null,
      assistantMessageId: null,
    };
    h.thread().agentTurn = { logicalTurnId: turnId, phase: 'provider-running' };
    h.publish('content.delta', { delta: 'partial', blockId: 'message' });
    if (source === 'shutdown') await h.manager.close();
    else if (source === 'internal') await h.manager.interrupt(threadId, 'internal');
    else await h.manager.interrupt(threadId);
    expect(h.thread().status).toBe('interrupted');
    expect([...h.messages.values()][0]).toMatchObject({ content: 'partial', interrupted: true });
    expect(
      [...h.activities.values()].some((activity) => activity.eventType === 'chat.turn.stopped'),
    ).toBe(false);
    h.close();
  },
);

test('user stop before Provider startup keeps a notice without borrowing the previous Turn', async () => {
  const h = harness();
  h.thread().activeTurnId = null;
  h.thread().latestTurn = {
    turnId: TurnIdSchema.parse('previous'),
    state: 'done',
    requestedAt: createdAt,
    startedAt: createdAt,
    completedAt: createdAt,
    assistantMessageId: null,
  };
  h.messages.set(
    'pending-user',
    ChatMessageSchema.parse({
      id: 'pending-user',
      threadId,
      role: 'user',
      content: 'Hello',
      status: 'done',
      createdAt,
      updatedAt: createdAt,
    }),
  );
  const result = await h.manager.interrupt(threadId, 'user');
  const marker = result.activities.find((activity) => activity.eventType === 'chat.turn.stopped');
  expect(marker).toBeDefined();
  expect(marker?.turnId).toBeUndefined();
  expect(result.thread.latestTurn?.turnId).toBe(TurnIdSchema.parse('previous'));
  h.close();
});

test('user stop during continuation belongs to the original logical Turn', async () => {
  const h = harness();
  const logicalTurnId = TurnIdSchema.parse('logical');
  h.thread().agentTurn = { logicalTurnId, phase: 'continuation-running' };
  h.thread().latestTurn = {
    turnId: logicalTurnId,
    state: 'running',
    requestedAt: createdAt,
    startedAt: createdAt,
    completedAt: null,
    assistantMessageId: null,
  };
  const result = await h.manager.interrupt(threadId, 'user');
  expect(
    result.activities.find((activity) => activity.eventType === 'chat.turn.stopped'),
  ).toMatchObject({ turnId: logicalTurnId });
  h.close();
});

test('publishes one newer final patch when a failed turn creates an error activity', () => {
  const h = harness();
  h.publish('content.delta', { delta: 'partial', blockId: 'message' });
  const beforeFailure = h.updates.at(-1)!.sequence;
  h.publish('turn.failed', { message: 'Provider failed.' });

  const finalUpdate = h.updates.at(-1)!;
  expect(finalUpdate.sequence).toBeGreaterThan(beforeFailure);
  expect(finalUpdate.messages).toEqual([
    expect.objectContaining({ content: 'partial', status: 'failed' }),
  ]);
  expect(finalUpdate.activities).toEqual([
    expect.objectContaining({ kind: 'error', status: 'failed' }),
  ]);
  expect(new Set(h.updates.map(({ sequence }) => sequence)).size).toBe(h.updates.length);
  h.close();
});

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

test('tool output accumulates once and completion retains target and exact exit status', () => {
  const h = harness();
  const tool = {
    toolName: 'commandExecution',
    toolCallId: 'call',
    itemType: 'command',
    action: 'run',
    status: 'inProgress',
  };
  h.publish('item.started', { ...tool, target: 'bun test' });
  h.publish('item.updated', { ...tool, outputDelta: 'first\n' });
  h.publish('item.updated', { ...tool, outputDelta: 'second\n' });
  expect([...h.activities.values()][0]?.detail).toBe('first\nsecond\n');
  h.publish('item.completed', {
    ...tool,
    status: 'failed',
    detail: 'first\nsecond\n',
    exitCode: 1,
  });
  expect([...h.activities.values()]).toHaveLength(1);
  expect([...h.activities.values()][0]).toMatchObject({
    status: 'failed',
    detail: 'first\nsecond\n',
    payload: { target: 'bun test', exitCode: 1 },
  });
  h.close();
});

test('file-change lifecycle keeps one tool Activity and never regresses its terminal status', () => {
  const h = harness();
  const tool = {
    toolName: 'fileChange',
    toolCallId: 'change',
    itemType: 'file-change',
    action: 'edit',
    status: 'inProgress',
  };
  h.publish('item.started', { ...tool, changedFiles: ['src/app.ts'] }, { itemId: 'change' });
  h.publish(
    'item.updated',
    { ...tool, changedFiles: ['src/app.ts', 'src/view.ts'], detail: 'patch' },
    { itemId: 'change' },
  );
  h.publish(
    'item.completed',
    { ...tool, status: 'completed', changedFiles: ['src/view.ts'] },
    { itemId: 'change' },
  );
  h.publish(
    'codex.fileChange.updated',
    {
      method: 'item/fileChange/patchUpdated',
      params: { changes: [{ path: 'src/app.ts', diff: 'late patch' }] },
    },
    { itemId: 'change' },
  );

  expect([...h.activities.values()]).toHaveLength(1);
  expect([...h.activities.values()][0]).toMatchObject({
    kind: 'tool',
    status: 'done',
    toolCallId: 'change',
    payload: { itemType: 'file-change', changedFiles: ['src/app.ts', 'src/view.ts'] },
  });
  h.close();
});

test('file-change approval describes the matching tool files', () => {
  const h = harness();
  const tool = {
    toolName: 'fileChange',
    toolCallId: 'change',
    itemType: 'file-change',
    action: 'edit',
    status: 'inProgress',
  };
  h.publish(
    'item.started',
    {
      ...tool,
      changedFiles: ['/workspace/src/view.ts', '/workspace/src/app.ts', '/workspace/src/view.ts'],
    },
    { itemId: 'change' },
  );
  h.publish(
    'approval.requested',
    { method: 'item/fileChange/requestApproval', params: { reason: null, grantRoot: null } },
    { requestId: 'request', itemId: 'change' },
  );

  const approval = [...h.activities.values()].find((activity) => activity.kind === 'approval');
  expect(approval?.interaction?.description).toBe('src/app.ts\nsrc/view.ts');
  h.close();
});

test('warnings are settled notifications and request resolution retains its original turn', () => {
  const h = harness();
  h.publish('runtime.warning', {
    method: 'warning',
    params: { message: 'Configuration needs attention.' },
  });
  expect([...h.activities.values()][0]).toMatchObject({
    status: 'done',
    detail: 'Configuration needs attention.',
  });
  h.publish(
    'approval.requested',
    { params: { command: 'ls', availableDecisions: ['accept', 'cancel'] } },
    { requestId: 'request', itemId: 'tool' },
  );
  h.publish(
    'approval.resolved',
    { decision: 'cancel' },
    { requestId: 'request', turnId: undefined },
  );
  h.publish(
    'approval.resolved',
    { decision: 'cancel' },
    { requestId: 'request', turnId: undefined },
  );
  const request = [...h.activities.values()].filter((activity) => activity.kind === 'approval');
  expect(request).toHaveLength(1);
  expect(request[0]).toMatchObject({
    turnId,
    itemId: 'tool',
    status: 'done',
    interaction: {
      options: [
        { id: 'accept', label: 'accept' },
        { id: 'cancel', label: 'cancel' },
      ],
    },
  });
  expect(h.manager.get(threadId).pendingInteractions).toEqual([]);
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

test('Codex questions can be submitted without answers when the protocol allows skipping', async () => {
  const received: unknown[] = [];
  const h = harness(async (input) => {
    received.push(input);
  });
  h.publish(
    'userInput.requested',
    { params: { questions: [{ id: 'q', question: 'Choose', required: false }] } },
    { requestId: 'question' },
  );
  await h.manager.respondUserInput({
    threadId,
    requestId: 'question',
    answers: { q: [] },
    answerDetails: { q: { selected: [], custom: '' } },
  });

  expect(received).toEqual([{ threadId, requestId: 'question', answers: { q: [] } }]);
  expect([...h.activities.values()][0]).toMatchObject({
    status: 'done',
    payload: { answers: { q: [] } },
    answerDetails: { q: { selected: [], custom: '' } },
  });
  h.close();
});

test('subsequent text is published on the short flush interval', async () => {
  const h = harness();
  h.publish('content.delta', { delta: 'First', blockId: 'message' });
  h.publish('content.delta', { delta: ' second', blockId: 'message' });
  expect([...h.messages.values()][0]?.content).toBe('First');
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect([...h.messages.values()][0]?.content).toBe('First second');
  h.close();
});

test('a burst of token deltas produces one immediate and one coalesced write', async () => {
  const h = harness();
  for (let index = 0; index < 100; index += 1)
    h.publish('content.delta', { delta: 'x', blockId: 'message' });
  expect(h.messageWrites()).toBe(1);
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(h.messageWrites()).toBe(2);
  expect([...h.messages.values()][0]?.content).toHaveLength(100);
  h.close();
});

test('empty completion retains published text and flushes its pending tail', () => {
  const h = harness();
  h.publish('content.delta', { delta: 'First', blockId: 'message' });
  h.publish('content.delta', { delta: ' second', blockId: 'message' });
  h.publish('content.completed', { delta: '', blockId: 'message' });
  expect([...h.messages.values()][0]).toMatchObject({ content: 'First second', status: 'done' });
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

test('native plans stay distinct from task lists and become unavailable after interruption', () => {
  const h = harness();
  h.publish('plan.delta', { delta: '# Plan', blockId: 'plan' });
  h.publish('plan.completed', { delta: '# Plan\nDo work.', blockId: 'plan' });
  h.publish('codex.plan.updated', {
    params: { plan: [{ step: 'Investigate', status: 'inProgress' }] },
  });
  expect([...h.messages.values()][0]).toMatchObject({
    proposedPlan: true,
    content: '# Plan\nDo work.',
  });
  expect([...h.activities.values()][0]?.steps?.[0]?.status).toBe('in-progress');
  h.publish('turn.interrupted', {});
  expect([...h.messages.values()][0]?.interrupted).toBe(true);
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

test('question normalization preserves descriptions, native IDs and Pi choice constraints', () => {
  const event = {
    eventId: 'question',
    createdAt,
    type: 'userInput.requested' as const,
    provider: 'claude' as const,
    payload: {
      input: {
        questions: [
          {
            question: 'Which?',
            multiSelect: true,
            options: [{ label: 'A', description: 'First option' }],
          },
        ],
      },
    },
  };
  expect(projectChatInteraction(event)?.questions?.[0]).toMatchObject({
    id: 'Which?',
    multiple: true,
    allowCustom: true,
    options: [{ value: 'A', label: 'A', description: 'First option' }],
  });
  expect(
    projectChatInteraction({
      ...event,
      provider: 'pi',
      type: 'pi.extensionUi.requested',
      payload: { operation: 'confirm', title: 'Continue?' },
    })?.questions?.[0],
  ).toMatchObject({
    allowCustom: false,
    options: [
      { value: 'true', label: 'confirm' },
      { value: 'false', label: 'decline' },
    ],
  });
});

test('Codex native questions remain skippable unless the protocol explicitly requires them', () => {
  const event = {
    eventId: 'codex-question',
    createdAt,
    type: 'userInput.requested' as const,
    provider: 'codex' as const,
    payload: {
      params: {
        questions: [
          { id: 'optional', question: 'Optional question' },
          { id: 'required', question: 'Required question', required: true },
        ],
      },
    },
  };
  expect(projectChatInteraction(event)?.questions).toMatchObject([
    { id: 'optional', required: false },
    { id: 'required', required: true },
  ]);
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

test('task list deltas update one durable card, survive turn boundaries, and retain incomplete states', () => {
  const h = harness();
  h.publish('claude.todo.updated', {
    update: { operation: 'upsert', step: { id: '1', title: 'Inspect', status: 'pending' } },
    sourceToolCallId: 'create',
  });
  const first = [...h.activities.values()][0]!;
  h.publish('claude.todo.updated', {
    update: { operation: 'upsert', step: { id: '1', status: 'in-progress' } },
    sourceToolCallId: 'update',
  });
  expect(h.activities.size).toBe(1);
  expect(h.activities.get(first.id)?.ordinal).toBe(first.ordinal);
  expect(h.activities.get(first.id)?.payload.sourceToolCallIds).toEqual(['create', 'update']);
  h.publish('turn.interrupted', {});
  expect(h.activities.get(first.id)?.steps?.[0]?.status).toBe('in-progress');
  const nextTurn = TurnIdSchema.parse('second-turn');
  h.publish('turn.started', {}, { turnId: nextTurn });
  h.publish(
    'claude.todo.updated',
    { update: { operation: 'upsert', step: { id: '1', status: 'completed' } } },
    { turnId: nextTurn },
  );
  const plans = [...h.activities.values()].filter((activity) => activity.kind === 'plan');
  expect(plans).toHaveLength(2);
  expect(plans[0]?.steps?.[0]?.status).toBe('in-progress');
  expect(plans[1]?.steps?.[0]).toEqual({ id: '1', title: 'Inspect', status: 'completed' });
  h.publish(
    'claude.todo.updated',
    { update: { operation: 'replace', steps: [] } },
    { turnId: nextTurn },
  );
  expect(h.activities.get(plans[1]!.id)?.steps).toEqual([]);
  h.close();
});

test('Claude task cards isolate turns while retaining native state for later patches', () => {
  const h = harness();
  const oldSteps: NonNullable<ChatActivity['steps']> = Array.from({ length: 4 }, (_, index) => ({
    id: String(index + 1),
    title: `Old ${index + 1}`,
    status: 'completed',
  }));
  h.publish('claude.todo.updated', { update: { operation: 'replace', steps: oldSteps } });
  const first = [...h.activities.values()].find((activity) => activity.kind === 'plan')!;
  h.publish('turn.completed', {});
  const secondTurn = TurnIdSchema.parse('new-work');
  h.publish('turn.started', {}, { turnId: secondTurn });
  h.publish(
    'claude.todo.updated',
    {
      update: { operation: 'replace', steps: oldSteps },
    },
    { turnId: secondTurn },
  );
  expect(
    [...h.activities.values()].find((activity) => activity.turnId === secondTurn)?.steps,
  ).toEqual([]);
  const newSteps: NonNullable<ChatActivity['steps']> = Array.from({ length: 4 }, (_, index) => ({
    id: String(index + 5),
    title: `New ${index + 1}`,
    status: 'pending',
  }));
  for (const step of newSteps) {
    h.publish(
      'claude.todo.updated',
      { update: { operation: 'upsert', step } },
      { turnId: secondTurn },
    );
  }
  const second = [...h.activities.values()].find((activity) => activity.turnId === secondTurn)!;
  expect(second.steps).toEqual(newSteps);
  expect(h.activities.get(first.id)?.steps).toEqual(oldSteps);
  // TaskList can return the complete session catalog after incremental TaskCreate calls.
  h.publish(
    'claude.todo.updated',
    {
      update: { operation: 'replace', steps: [...oldSteps, ...newSteps] },
    },
    { turnId: secondTurn },
  );
  expect(h.activities.get(second.id)?.steps).toEqual(newSteps);
  expect(h.activities.get(second.id)?.payload.taskListState).toEqual([...oldSteps, ...newSteps]);
  h.publish('turn.completed', {}, { turnId: secondTurn });
  const thirdTurn = TurnIdSchema.parse('resume-old-task');
  h.publish('turn.started', {}, { turnId: thirdTurn });
  h.publish(
    'claude.todo.updated',
    {
      update: { operation: 'upsert', step: { id: '1', status: 'in-progress' } },
    },
    { turnId: thirdTurn },
  );
  const third = [...h.activities.values()].find((activity) => activity.turnId === thirdTurn)!;
  expect(third.steps).toEqual([{ ...oldSteps[0]!, status: 'in-progress' }]);
  expect(h.activities.get(first.id)?.steps).toEqual(oldSteps);
  expect(h.activities.get(second.id)?.steps).toEqual(newSteps);
  h.publish(
    'claude.todo.updated',
    {
      update: { operation: 'remove', id: '1' },
    },
    { turnId: thirdTurn },
  );
  expect(h.activities.get(third.id)?.steps).toEqual([]);
  h.close();
});

test('TodoWrite reasserts unfinished work in a new turn without reintroducing completed history', () => {
  const h = harness();
  const todos = [
    { content: 'Old completed work', status: 'completed' },
    { content: 'Continue migration', status: 'in_progress' },
    { content: 'Run tests', status: 'pending' },
  ];
  const update = claudeTaskListUpdate('TodoWrite', { todos }, {}, false);
  h.publish('claude.todo.updated', { update });
  const first = [...h.activities.values()].find((activity) => activity.kind === 'plan')!;
  h.publish('turn.interrupted', {});
  const nextTurn = TurnIdSchema.parse('resume-todos');
  h.publish('turn.started', {}, { turnId: nextTurn });
  const tasks = todos.map((todo, index) => ({
    id: String(index),
    subject: todo.content,
    status: todo.status,
  }));
  h.publish(
    'claude.todo.updated',
    {
      update: claudeTaskListUpdate('TaskList', {}, { tasks }, false),
    },
    { turnId: nextTurn },
  );
  const current = [...h.activities.values()].find((activity) => activity.turnId === nextTurn)!;
  expect(current.steps).toEqual([]);
  h.publish('claude.todo.updated', { update }, { turnId: nextTurn });
  expect(h.activities.get(current.id)?.steps).toEqual(first.steps!.slice(1));
  expect(h.activities.get(first.id)?.steps).toHaveLength(3);
  h.publish(
    'claude.todo.updated',
    {
      update: claudeTaskListUpdate('TodoWrite', { todos: [] }, {}, false),
    },
    { turnId: nextTurn },
  );
  expect(h.activities.get(current.id)?.steps).toEqual([]);
  h.close();
});

test.each(['codex.plan.updated', 'opencode.todo.updated'] as const)(
  'native %s replaces snapshots including empty lists',
  (type) => {
    const h = harness();
    const payload = (empty: boolean) =>
      type === 'codex.plan.updated'
        ? { params: { plan: empty ? [] : [{ step: 'Inspect', status: 'inProgress' }] } }
        : { properties: { todos: empty ? [] : [{ content: 'Inspect', status: 'in_progress' }] } };
    h.publish(type, payload(false));
    h.publish(type, payload(true));
    expect(h.activities.size).toBe(1);
    expect([...h.activities.values()][0]?.steps).toEqual([]);
    h.close();
  },
);

test('provider continuation turns share one logical-turn task card', () => {
  const h = harness();
  h.thread().agentTurn = { logicalTurnId: turnId, phase: 'provider-running' };
  h.publish('codex.plan.updated', { params: { plan: [{ step: 'Inspect', status: 'pending' }] } });
  const continuation = TurnIdSchema.parse('continuation');
  h.thread().activeTurnId = continuation;
  h.publish(
    'codex.plan.updated',
    { params: { plan: [{ step: 'Inspect', status: 'completed' }] } },
    { turnId: continuation },
  );
  expect(h.activities.size).toBe(1);
  expect([...h.activities.values()][0]?.steps?.[0]?.status).toBe('completed');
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
