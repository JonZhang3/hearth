import { describe, expect, test } from 'bun:test';
import {
  ChatThreadSchema,
  ProviderInstanceConfigSchema,
  type ProviderKind,
} from '@hearth/contracts';
import { ChatManager } from '../chat-manager';
import { RuntimeEventBus } from '../event-bus';
import { ClaudeAdapter } from './claude';
import { CodexAdapter } from './codex';
import { OpenCodeAdapter } from './opencode';
import { PiAdapter } from './pi';

const timestamp = '2026-10-12T00:00:00.000Z';
const config = (kind: ProviderKind) =>
  ProviderInstanceConfigSchema.parse({
    instanceId: kind,
    kind,
    displayName: kind,
    enabled: true,
    binaryPath: kind,
  });
const session = (provider: ProviderKind) => ({
  threadId: 'parent',
  providerInstanceId: provider,
  provider,
  status: 'running',
  activeTurnId: 'turn-1',
  cwd: '/tmp/hearth-agent-lifecycle',
  runtimeMode: 'provider-default',
  createdAt: timestamp,
  updatedAt: timestamp,
});

/** Runs the real adapter and projection together, with only persistence held in memory. */
function projection(provider: ProviderKind) {
  let thread = ChatThreadSchema.parse({
    id: 'parent',
    workspaceId: 'workspace',
    title: 'Lifecycle',
    providerInstanceId: provider,
    modelId: 'model',
    runtimeMode: 'provider-default',
    interactionMode: 'default',
    messageCount: 1,
    configurationLocked: true,
    status: 'running',
    activeTurnId: 'turn-1',
    agentTurn: { logicalTurnId: 'turn-1', phase: 'provider-running' },
    latestTurn: {
      turnId: 'turn-1',
      state: 'running',
      requestedAt: timestamp,
      startedAt: timestamp,
      completedAt: null,
      assistantMessageId: null,
    },
    draft: '',
    createdAt: timestamp,
    updatedAt: timestamp,
  });
  const agents = new Map<string, any>();
  const messages = new Map<string, any>();
  const activities = new Map<string, any>();
  const childMessages = new Map<string, any>();
  const storage: any = {
    hasChatEvent: () => false,
    getChatThreadSequence: () => 1,
    getChatThread: () => thread,
    getChatMessage: (id: string) => messages.get(id),
    getChatSnapshot: () => ({
      thread,
      messages: [...messages.values()],
      activities: [...activities.values()],
    }),
    saveChatThread: (next: any) => (thread = ChatThreadSchema.parse(next)),
    listPendingChatActivities: () => [],
    listActiveChatAgentCommands: () => [],
    activeChatAgentCommand: () => undefined,
    nextChatAgentCommand: () => undefined,
    listChatChildThreads: () => [],
    listComposerSubmissions: () => [],
    getChatProviderAgent: (_: any, id: string) => agents.get(id),
    listChatProviderAgents: () => [...agents.values()],
    getChatProviderAgentSnapshot: () => undefined,
    saveChatProviderAgentProjection: (agent: any, _id: string, _type: string, item?: any) => {
      agents.set(agent.id, agent);
      if (item?.role) childMessages.set(item.id, item);
    },
    getChatActivity: (id: string) => activities.get(id),
    saveChatActivityProjection: (next: any, activity: any) => {
      thread = next;
      activities.set(activity.id, activity);
    },
    getChatProviderAgentNextOrdinal: () => childMessages.size,
    getChatProviderAgentMessage: (_: any, _agent: string, id: string) => childMessages.get(id),
    getChatProviderAgentActivity: () => undefined,
    saveChatMessageProjection: (next: any, message: any) => {
      thread = next;
      messages.set(message.id, message);
    },
  };
  const bus = new RuntimeEventBus('lifecycle-test' as never);
  const manager = new ChatManager(
    storage,
    { list: () => [{ instanceId: provider, kind: provider }] } as never,
    bus,
  );
  const events: any[] = [];
  return {
    thread: () => thread,
    agents,
    messages,
    childMessages,
    publish: (event: any) => {
      events.push(event);
      bus.publish(event);
    },
    events,
    close: () => {
      manager.close();
      bus.close();
    },
  };
}

function claude() {
  const f = projection('claude');
  const adapter: any = new ClaudeAdapter(config('claude'));
  adapter.queue.push = f.publish;
  const context: any = {
    session: session('claude'),
    activeTools: new Map(),
    taskAgentIds: new Map(),
    queryRuntime: { getContextUsage: async () => ({}) },
  };
  return { ...f, context, send: (message: any) => adapter.handleMessage(context, message) };
}
const task = (id: string) => ({
  type: 'system',
  subtype: 'task_started',
  task_id: id,
  tool_use_id: id,
  task_type: 'local_agent',
  description: id,
});
const completed = (id: string) => ({
  type: 'system',
  subtype: 'task_notification',
  task_id: id,
  tool_use_id: id,
  status: 'completed',
  summary: 'Done',
});

describe('Claude execution boundaries', () => {
  test('keeps two children and the parent summary in one turn until authoritative idle', async () => {
    const f = claude();
    try {
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'running' });
      await f.send(task('a'));
      await f.send(task('b'));
      await f.send({ type: 'result', is_error: false });
      await f.send(completed('a'));
      expect(f.thread().status).toBe('running');
      await f.send(completed('b'));
      expect(f.thread().status).toBe('running');
      await f.send({
        type: 'assistant',
        message: { id: 'summary', content: [{ type: 'text', text: 'Final summary' }] },
      });
      await f.send({ type: 'result', is_error: false });
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'idle' });
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'idle' });
      expect([...f.messages.values()]).toEqual([
        expect.objectContaining({ content: 'Final summary', turnId: 'turn-1' }),
      ]);
      expect(f.thread().latestTurn?.state).toBe('done');
      expect(f.events.filter((e) => e.type === 'turn.completed')).toHaveLength(1);
    } finally {
      f.close();
    }
  });

  test('uses background replacement sets even when task edges are missing', async () => {
    const f = claude();
    try {
      await f.send({
        type: 'system',
        subtype: 'background_tasks_changed',
        tasks: [{ task_id: 'background', task_type: 'local_agent', description: 'Working' }],
      });
      await f.send({ type: 'result', is_error: false });
      expect(f.thread().status).toBe('running');
      await f.send({ type: 'system', subtype: 'background_tasks_changed', tasks: [] });
      expect(f.thread().latestTurn?.state).toBe('done');
    } finally {
      f.close();
    }
  });

  test('authoritative idle reconciles a lost child terminal edge without inventing success', async () => {
    const f = claude();
    try {
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'running' });
      await f.send(task('a'));
      await f.send({ type: 'result', is_error: false });
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'idle' });
      expect(f.agents.get('a').status).toBe('idle');
      expect(f.thread().status).toBe('idle');
    } finally {
      f.close();
    }
  });

  test('session exit interrupts live child projections', async () => {
    const f = claude();
    try {
      await f.send(task('a'));
      await f.send({ type: 'result', is_error: false });
      f.publish({
        eventId: 'exit',
        type: 'session.exited',
        threadId: 'parent',
        provider: 'claude',
        providerInstanceId: 'claude',
        createdAt: timestamp,
        payload: { reason: 'crashed' },
      });
      expect(f.thread().status).toBe('interrupted');
      expect(f.agents.get('a').status).toBe('interrupted');
    } finally {
      f.close();
    }
  });
});

test('Codex restarts a completed child on new input and retains parent approval', () => {
  const f = projection('codex');
  const adapter: any = new CodexAdapter(config('codex'));
  adapter.queue.push = f.publish;
  const context: any = {
    session: session('codex'),
    providerThreadId: 'native-root',
    providerTurnId: 'native-turn',
    pending: new Map([
      ['parent-approval', { rpcId: 1, kind: 'approval', threadId: 'native-root' }],
    ]),
    childAgentThreads: new Map(),
    compactionItemIds: new Set(),
    manualCompaction: false,
  };
  const collab = (id: string, tool: string, status: string) =>
    adapter.handleNotification(context, 'item/completed', {
      threadId: 'native-root',
      item: {
        id,
        type: 'collabAgentToolCall',
        tool,
        status: 'completed',
        receiverThreadIds: ['child'],
        agentsStates: { child: { status } },
      },
    });
  try {
    collab('spawn', 'spawnAgent', 'running');
    adapter.handleNotification(context, 'turn/started', {
      threadId: 'child',
      turn: { id: 'native-child-1' },
    });
    adapter.handleNotification(context, 'turn/completed', {
      threadId: 'child',
      turn: { id: 'native-child-1', status: 'completed' },
    });
    expect(f.agents.get('child').status).toBe('completed');
    expect(context.pending.has('parent-approval')).toBe(true);
    collab('followup', 'sendInput', 'running');
    const pendingRunId = f.agents.get('child').agentRunId;
    const beforeLateEvents = f.events.length;
    adapter.handleNotification(context, 'turn/completed', {
      threadId: 'child',
      turn: { id: 'native-child-1', status: 'completed' },
    });
    adapter.handleNotification(context, 'item/agentMessage/delta', {
      threadId: 'child',
      turnId: 'native-child-1',
      itemId: 'late-before-start',
      delta: 'Previous execution output',
    });
    expect(f.events.length).toBe(beforeLateEvents);
    expect(f.agents.get('child')).toMatchObject({ status: 'running', agentRunId: pendingRunId });
    adapter.handleNotification(context, 'turn/started', {
      threadId: 'child',
      turn: { id: 'native-child-2' },
    });
    const runId = f.agents.get('child').agentRunId;
    expect(f.agents.get('child').status).toBe('running');
    collab('spawn', 'spawnAgent', 'completed');
    expect(f.agents.get('child').status).toBe('running');
    adapter.handleNotification(context, 'turn/started', {
      threadId: 'child',
      turn: { id: 'native-child-1' },
    });
    expect(f.agents.get('child').agentRunId).toBe(runId);
    adapter.handleNotification(context, 'turn/completed', {
      threadId: 'child',
      turn: { id: 'native-child-1', status: 'completed' },
    });
    expect(f.agents.get('child')).toMatchObject({ status: 'running', agentRunId: runId });
    const eventCount = f.events.length;
    adapter.handleNotification(context, 'item/agentMessage/delta', {
      threadId: 'child',
      turnId: 'native-child-1',
      itemId: 'stale-message',
      delta: 'Old output must not join the new execution.',
    });
    expect(f.events.length).toBe(eventCount);

    f.publish({
      eventId: 'late',
      type: 'agent.completed',
      threadId: 'parent',
      agentId: 'child',
      agentRunId: 'spawn',
      turnId: 'turn-1',
      createdAt: timestamp,
      payload: { status: 'completed' },
    });
    expect(f.agents.get('child').status).toBe('running');
  } finally {
    f.close();
  }
});

test('OpenCode retains child failure across idle and starts a new execution on busy', () => {
  const f = projection('opencode');
  const adapter: any = new OpenCodeAdapter(config('opencode'));
  adapter.queue.push = f.publish;
  const context: any = {
    session: session('opencode'),
    sessionId: 'native-root',
    childSessions: new Map(),
  };
  const send = (type: string, properties: any) =>
    adapter.handleEvent(context, { type, properties });
  try {
    send('session.created', { info: { id: 'child', parentID: 'native-root', title: 'Child' } });
    const firstRun = f.agents.get('child').agentRunId;
    send('session.error', { sessionID: 'child', error: { message: 'Unavailable' } });
    send('session.status', { sessionID: 'child', status: { type: 'idle' } });
    expect(f.agents.get('child').status).toBe('failed');
    send('session.status', { sessionID: 'child', status: { type: 'busy' } });
    expect(f.agents.get('child').status).toBe('running');
    expect(f.agents.get('child').agentRunId).not.toBe(firstRun);
  } finally {
    f.close();
  }
});

for (const [reason, expected] of [
  ['error', 'turn.failed'],
  ['aborted', 'turn.interrupted'],
  ['stop', 'turn.completed'],
]) {
  test(`Pi final ${reason} emits ${expected} once`, () => {
    const adapter: any = new PiAdapter(config('pi'));
    const events: any[] = [];
    adapter.queue.push = (event: any) => events.push(event);
    const context: any = {
      session: session('pi'),
      cliSession: { sessionId: 'native', getSessionStats: () => ({}) },
      usagePollGeneration: 0,
    };
    adapter.handleEvent(context, {
      type: 'message_end',
      message: { role: 'assistant', content: [], stopReason: reason },
    });
    adapter.handleEvent(context, { type: 'agent_settled' });
    adapter.handleEvent(context, { type: 'agent_settled' });
    expect(events.map((e) => e.type)).toEqual([expected]);
  });
}

test('Pi retry success replaces a provisional failure and prompt rejection cannot follow success', () => {
  const adapter: any = new PiAdapter(config('pi'));
  const events: any[] = [];
  adapter.queue.push = (event: any) => events.push(event);
  const context: any = {
    session: session('pi'),
    cliSession: { sessionId: 'native', getSessionStats: () => ({}) },
    usagePollGeneration: 0,
    promptPending: true,
  };
  adapter.handleEvent(context, {
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'error' },
  });
  adapter.handleEvent(context, {
    type: 'message_end',
    message: { role: 'assistant', content: [], stopReason: 'stop' },
  });
  adapter.handleEvent(context, { type: 'agent_settled' });
  expect(events).toHaveLength(0);
  adapter.failTurn(context, new Error('Prompt rejected after settled'));
  expect(events.map((e) => e.type)).toEqual(['turn.failed']);
});

for (const outcome of ['failed', 'stopped']) {
  test(`Claude child ${outcome} does not fail the successful parent`, async () => {
    const f = claude();
    try {
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'running' });
      await f.send(task('a'));
      await f.send({ ...completed('a'), status: outcome });
      expect(f.thread().status).toBe('running');
      await f.send({ type: 'result', is_error: false });
      await f.send({ type: 'system', subtype: 'session_state_changed', state: 'idle' });
      expect(f.thread().latestTurn?.state).toBe('done');
      expect(f.agents.get('a').status).toBe(outcome === 'failed' ? 'failed' : 'canceled');
    } finally {
      f.close();
    }
  });
}

test('late native completion cannot undo an interrupted parent or child', async () => {
  const f = claude();
  try {
    await f.send(task('a'));
    f.publish({
      eventId: 'exit',
      type: 'session.exited',
      threadId: 'parent',
      provider: 'claude',
      providerInstanceId: 'claude',
      createdAt: timestamp,
      payload: { reason: 'crashed' },
    });
    await f.send(completed('a'));
    f.publish({
      eventId: 'late-parent',
      type: 'turn.completed',
      threadId: 'parent',
      turnId: 'turn-1',
      provider: 'claude',
      providerInstanceId: 'claude',
      createdAt: timestamp,
      payload: {},
    });
    expect(f.thread().latestTurn?.state).toBe('interrupted');
    expect(f.agents.get('a').status).toBe('interrupted');
  } finally {
    f.close();
  }
});

test('legacy Claude waits for registered child tasks without session-state events', async () => {
  const f = claude();
  try {
    await f.send(task('a'));
    await f.send(task('b'));
    await f.send({ type: 'result', is_error: false });
    await f.send(completed('a'));
    expect(f.thread().status).toBe('running');
    await f.send(completed('b'));
    expect(f.thread().latestTurn?.state).toBe('done');
  } finally {
    f.close();
  }
});

for (const [nativeStatus, expectedStatus] of [
  ['completed', 'completed'],
  ['failed', 'failed'],
  ['shutdown', 'canceled'],
] as const) {
  test(`Codex registers a reused child before its immediate ${nativeStatus} result`, () => {
    const f = projection('codex');
    const adapter: any = new CodexAdapter(config('codex'));
    adapter.queue.push = f.publish;
    const context: any = {
      session: session('codex'),
      providerThreadId: 'native-root',
      providerTurnId: 'native-turn',
      pending: new Map(),
      childAgentThreads: new Map(),
      compactionItemIds: new Set(),
    };
    const collab = (itemId: string, tool: string, status: string, method = 'item/completed') =>
      adapter.handleNotification(context, method, {
        threadId: 'native-root',
        item: {
          id: itemId,
          type: 'collabAgentToolCall',
          tool,
          status: 'completed',
          receiverThreadIds: ['child'],
          agentsStates: { child: { status } },
          prompt: itemId,
        },
      });
    try {
      collab('spawn', 'spawnAgent', 'running');
      adapter.handleNotification(context, 'turn/started', {
        threadId: 'child',
        turn: { id: 'old-native-turn' },
      });
      adapter.handleNotification(context, 'turn/completed', {
        threadId: 'child',
        turn: { id: 'old-native-turn', status: 'completed' },
      });
      collab('followup', 'sendInput', 'running', 'item/started');
      collab('followup', 'sendInput', nativeStatus);
      expect(f.agents.get('child')).toMatchObject({
        status: expectedStatus,
        agentRunId: 'followup',
        originTurnId: 'turn-1',
      });
      expect(f.events.filter((e) => e.agentRunId === 'followup').map((e) => e.type)).toEqual([
        'agent.started',
        `agent.${expectedStatus}`,
      ]);
      expect(
        [...f.childMessages.values()].filter((m) => m.role === 'user').map((m) => m.content),
      ).toEqual(['spawn', 'followup']);
      const count = f.events.length;
      adapter.handleNotification(context, 'turn/completed', {
        threadId: 'child',
        turn: { id: 'old-native-turn', status: 'completed' },
      });
      expect(f.events.length).toBe(count);
      expect(f.agents.get('child').status).toBe(expectedStatus);
    } finally {
      f.close();
    }
  });
}

test('Claude owns an autonomous main-session reply after the user turn settles', async () => {
  const f = claude();
  try {
    await f.send({ type: 'result', is_error: false });
    const finished = f.events.filter((e) => e.type === 'turn.completed').length;
    await f.send({ type: 'system', subtype: 'session_state_changed', state: 'running' });
    expect(f.context.session.activeTurnId).toBeUndefined();
    await f.send({ type: 'system', subtype: 'init', session_id: 'native' });
    const turnId = f.context.session.activeTurnId;
    expect(turnId).toBeTruthy();
    expect(turnId).not.toBe('turn-1');
    await f.send({
      type: 'assistant',
      message: { id: 'wake', content: [{ type: 'text', text: 'Background report' }] },
    });
    await f.send({ type: 'result', is_error: false });
    await f.send({ type: 'system', subtype: 'session_state_changed', state: 'idle' });
    expect([...f.messages.values()]).toEqual([
      expect.objectContaining({ turnId, content: 'Background report' }),
    ]);
    expect(f.events.filter((e) => e.type === 'turn.completed')).toHaveLength(finished + 1);
    expect(f.thread().status).toBe('idle');
  } finally {
    f.close();
  }
});

test('Claude keeps task identity across tool aliases and renews each execution', async () => {
  const f = claude();
  try {
    await f.send({ ...task('original'), prompt: 'First task' });
    const firstRun = f.agents.get('original').agentRunId;
    await f.send(completed('original'));
    await f.send({ ...task('resumed'), task_id: 'original', prompt: 'Resume task' });
    const secondRun = f.agents.get('original').agentRunId;
    await f.send({
      type: 'system',
      subtype: 'task_updated',
      task_id: 'original',
      patch: { status: 'running' },
    });
    expect(f.events.filter((e) => e.type === 'item.updated').at(-1)?.payload.toolCallId).toBe(
      'resumed',
    );
    expect(secondRun).not.toBe(firstRun);
    expect([...f.agents.keys()]).toEqual(['original']);
    expect(f.agents.get('original').status).toBe('running');
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'resumed',
      message: { id: 'resumed-answer', content: [{ type: 'text', text: 'Resumed output' }] },
    });
    await f.send({ ...completed('resumed'), task_id: 'original' });
    expect(f.agents.get('original').status).toBe('completed');
    expect([...f.childMessages.values()].map((m) => m.content)).toEqual([
      'First task',
      'Resume task',
      'Resumed output',
    ]);
    await f.send({ ...task('resumed'), task_id: 'original' });
    expect(f.agents.get('original').agentRunId).not.toBe(secondRun);
    expect(f.agents.get('original').status).toBe('running');
  } finally {
    f.close();
  }
});

test('Claude rejects old tool aliases after a task resumes without dropping current events', async () => {
  const f = claude();
  try {
    await f.send(task('original'));
    await f.send(completed('original'));
    await f.send({ ...task('resumed'), task_id: 'original' });
    const runId = f.agents.get('original').agentRunId;
    const eventCount = f.events.length;
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'original',
      message: { id: 'late-answer', content: [{ type: 'text', text: 'Old output' }] },
    });
    await f.send({
      type: 'stream_event',
      parent_tool_use_id: 'original',
      event: {
        type: 'content_block_start',
        index: 0,
        content_block: { type: 'tool_use', id: 'late-tool', name: 'Read', input: {} },
      },
    });
    await f.send(completed('original'));
    expect(f.events.length).toBe(eventCount);
    expect(f.context.activeTools.has('late-tool')).toBe(false);
    expect(f.agents.get('original')).toMatchObject({ status: 'running', agentRunId: runId });
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'resumed',
      message: { id: 'current-answer', content: [{ type: 'text', text: 'Current output' }] },
    });
    await f.send({
      type: 'system',
      subtype: 'task_updated',
      task_id: 'original',
      patch: { status: 'running' },
    });
    expect(f.events.at(-1)?.payload.toolCallId).toBe('resumed');
    await f.send({ ...completed('resumed'), task_id: 'original' });
    expect([...f.childMessages.values()].map((message) => message.content)).toEqual([
      'Current output',
    ]);
    expect(f.agents.get('original')).toMatchObject({ status: 'completed', agentRunId: runId });
  } finally {
    f.close();
  }
});

test('Claude attaches nested tasks to the launching sidechain', async () => {
  const f = claude();
  try {
    await f.send(task('parent-agent'));
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'parent-agent',
      message: {
        id: 'launch',
        content: [
          { type: 'tool_use', id: 'nested-tool', name: 'Agent', input: { prompt: 'Inspect' } },
        ],
      },
    });
    await f.send({ ...task('nested-tool'), task_id: 'nested-task' });
    expect(f.agents.get('nested-tool')).toMatchObject({
      parentAgentId: 'parent-agent',
      originTurnId: 'turn-1',
    });
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'nested-tool',
      message: { id: 'answer', content: [{ type: 'text', text: 'Nested result' }] },
    });
    await f.send({ ...completed('nested-tool'), task_id: 'nested-task' });
    expect(f.agents.get('nested-tool')).toMatchObject({
      parentAgentId: 'parent-agent',
      status: 'completed',
    });
    expect(
      f.events.filter((e) => e.itemId === 'nested-tool' && e.type === 'item.completed').at(-1)
        ?.agentId,
    ).toBe('parent-agent');
  } finally {
    f.close();
  }
});

test('Claude hides maintenance tasks across declarations, progress, sidechains and completion', async () => {
  const f = claude();
  try {
    await f.send({ ...task('maintenance'), skip_transcript: true });
    await f.send({
      type: 'system',
      subtype: 'task_progress',
      task_id: 'maintenance',
      tool_use_id: 'maintenance',
      description: 'Progress',
    });
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'maintenance',
      message: { id: 'hidden', content: [{ type: 'text', text: 'Internal' }] },
    });
    await f.send(completed('maintenance'));
    expect(f.agents.size).toBe(0);
    expect(f.childMessages.size).toBe(0);
    expect(
      f.events.filter((e) => e.type.startsWith('agent.') || e.type.startsWith('item.')),
    ).toEqual([]);
  } finally {
    f.close();
  }
});

for (const target of ['root', 'child']) {
  test(`OpenCode maps ${target} native abort to cancellation and preserves it across idle`, () => {
    const f = projection('opencode');
    const adapter: any = new OpenCodeAdapter(config('opencode'));
    adapter.queue.push = f.publish;
    const context: any = {
      session: session('opencode'),
      sessionId: 'native-root',
      childSessions: new Map(),
    };
    const send = (type: string, properties: any) =>
      adapter.handleEvent(context, { type, properties });
    try {
      if (target === 'child')
        send('session.created', { info: { id: 'child', parentID: 'native-root' } });
      const sessionID = target === 'root' ? 'native-root' : 'child';
      send('session.error', {
        sessionID,
        error: { name: 'MessageAbortedError', data: { message: 'Aborted' } },
      });
      send('session.status', { sessionID, status: { type: 'idle' } });
      if (target === 'child') {
        expect(f.agents.get('child').status).toBe('canceled');
        expect(f.thread().status).toBe('running');
        send('session.status', { sessionID, status: { type: 'busy' } });
        expect(f.agents.get('child').status).toBe('running');
      } else {
        expect(f.thread().status).toBe('interrupted');
        expect(f.events.filter((e) => e.type === 'turn.failed')).toEqual([]);
      }
    } finally {
      f.close();
    }
  });
}

for (const provider of ['claude', 'codex', 'opencode'] as const) {
  for (const failed of [false, true]) {
    test(`${provider} child tool ${failed ? 'failure' : 'completion'} does not settle its agent`, async () => {
      const f = projection(provider);
      const adapter: any =
        provider === 'claude'
          ? new ClaudeAdapter(config(provider))
          : provider === 'codex'
            ? new CodexAdapter(config(provider))
            : new OpenCodeAdapter(config(provider));
      adapter.queue.push = f.publish;
      const context: any = {
        session: session(provider),
        activeTools: new Map(),
        taskAgentIds: new Map(),
        providerThreadId: 'native-root',
        providerTurnId: 'native-turn',
        sessionId: 'native-root',
        pending: new Map(),
        childAgentThreads: new Map(),
        childSessions: new Map(),
        compactionItemIds: new Set(),
        manualCompaction: false,
      };
      try {
        if (provider === 'claude') {
          await adapter.handleMessage(context, task('child'));
          await adapter.handleMessage(context, {
            type: 'assistant',
            parent_tool_use_id: 'child',
            message: {
              content: [
                {
                  type: 'tool_use',
                  id: 'tool',
                  name: 'Bash',
                  input: { command: 'pwd', description: 'Inspect directory' },
                },
              ],
            },
          });
          await adapter.handleMessage(context, {
            type: 'user',
            parent_tool_use_id: 'child',
            message: {
              content: [
                {
                  type: 'tool_result',
                  tool_use_id: 'tool',
                  is_error: failed,
                  content: 'tool output',
                },
              ],
            },
          });
        } else if (provider === 'codex') {
          adapter.handleNotification(context, 'item/completed', {
            threadId: 'native-root',
            item: {
              id: 'spawn',
              type: 'collabAgentToolCall',
              tool: 'spawnAgent',
              status: 'completed',
              receiverThreadIds: ['child'],
              agentsStates: { child: { status: 'running' } },
            },
          });
          adapter.handleNotification(context, 'item/completed', {
            threadId: 'child',
            item: {
              id: 'tool',
              type: 'commandExecution',
              command: 'pwd',
              status: failed ? 'failed' : 'completed',
              exitCode: failed ? 1 : 0,
              aggregatedOutput: 'tool output',
            },
          });
        } else {
          adapter.handleEvent(context, {
            type: 'session.created',
            properties: { info: { id: 'child', parentID: 'native-root', title: 'Child' } },
          });
          adapter.handleEvent(context, {
            type: 'message.part.updated',
            properties: {
              part: {
                id: 'part',
                sessionID: 'child',
                messageID: 'msg',
                type: 'tool',
                tool: 'bash',
                callID: 'tool',
                state: {
                  status: failed ? 'error' : 'completed',
                  input: { command: 'pwd' },
                  output: 'tool output',
                  error: failed ? 'tool failed' : undefined,
                },
              },
            },
          });
        }
        expect(f.agents.get('child').status).toBe('running');
        expect(f.thread().status).toBe('running');
        // Unrelated tool metadata must never rename or reclassify the owning task.
        const before = f.agents.get('child');
        f.publish({
          eventId: 'tool-metadata',
          type: 'item.updated',
          threadId: 'parent',
          turnId: 'turn-1',
          agentId: 'child',
          agentRunId: before.agentRunId,
          provider,
          providerInstanceId: provider,
          createdAt: timestamp,
          payload: {
            toolName: 'Bash',
            toolCallId: 'tool',
            itemType: 'command',
            status: 'inProgress',
            title: 'Running pwd',
            description: 'Tool description',
            subtitle: 'bash',
            summary: 'Tool summary',
            modelId: 'tool-model',
          },
        });
        expect(f.agents.get('child')).toMatchObject({
          status: 'running',
          title: before.title,
          description: before.description,
          subtitle: before.subtitle,
          progress: before.progress,
          modelId: before.modelId,
        });
        if (provider === 'claude') await adapter.handleMessage(context, completed('child'));
        else if (provider === 'codex')
          adapter.handleNotification(context, 'turn/completed', {
            threadId: 'child',
            turn: { status: 'completed' },
          });
        else
          adapter.handleEvent(context, {
            type: 'session.status',
            properties: { sessionID: 'child', status: { type: 'idle' } },
          });
        expect(f.agents.get('child').status).toBe('completed');
      } finally {
        f.close();
      }
    });
  }
}

test('Claude preserves the first sidechain text without a task-start edge', async () => {
  const f = claude();
  f.context.activeTools.set('child', { toolName: 'Agent' });
  try {
    await f.send({
      type: 'assistant',
      parent_tool_use_id: 'child',
      message: { content: [{ type: 'text', text: 'First child response' }] },
    });
    expect(f.agents.get('child').status).toBe('running');
    expect([...f.childMessages.values()].map((message) => message.content)).toEqual([
      'First child response',
    ]);
  } finally {
    f.close();
  }
});

for (const isError of [false, true]) {
  test(`Pi tool end with isError=${isError} waits for agent settlement`, () => {
    const f = projection('pi');
    const adapter: any = new PiAdapter(config('pi'));
    adapter.queue.push = f.publish;
    const context: any = {
      session: session('pi'),
      cliSession: { sessionId: 'native', getSessionStats: () => ({}) },
      usagePollGeneration: 0,
    };
    try {
      adapter.handleEvent(context, {
        type: 'tool_execution_end',
        toolCallId: 'tool',
        toolName: 'bash',
        args: { command: 'pwd' },
        result: { content: [{ type: 'text', text: 'Tool output' }] },
        isError,
      });
      expect(f.thread().status).toBe('running');
      expect(f.agents.size).toBe(0);
      expect(f.events.some((event) => event.type.startsWith('turn.'))).toBe(false);
      adapter.handleEvent(context, { type: 'agent_settled' });
      expect(f.events.filter((event) => event.type === 'turn.completed')).toHaveLength(1);
    } finally {
      f.close();
    }
  });
}

test('Claude ignores undeclared and non-agent sidechains', async () => {
  const f = claude();
  try {
    await f.send({ ...task('shell'), task_type: 'local_bash' });
    for (const id of ['shell', 'unknown'])
      await f.send({
        type: 'assistant',
        parent_tool_use_id: id,
        message: { content: [{ type: 'text', text: 'Not an agent' }] },
      });
    expect(f.agents.size).toBe(0);
    expect(f.childMessages.size).toBe(0);
  } finally {
    f.close();
  }
});
