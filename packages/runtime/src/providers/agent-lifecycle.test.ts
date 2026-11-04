import { type ProviderKind } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { ChatThreadSchema, ProviderInstanceConfigSchema } from '@hearth/contracts';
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
