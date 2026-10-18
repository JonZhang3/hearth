import { describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { randomUUID } from 'node:crypto';
import { loadClaudeSdk } from './sdk-loader';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderInstanceIdSchema,
  ProviderInstanceConfigSchema,
  ProviderToolActivityPayloadSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ProviderInstanceConfig,
  type ProviderModel,
  type ProviderSession,
} from '@hearth/contracts';
import { HearthRuntimeError } from '../errors';
import { ClaudeAdapter, mapClaudeAuth, parseClaudeAuthStatus } from './claude';
import { claudeModelsFromSdk } from './claude-model-catalog';
import { CodexAdapter, hasCodexRolloutOwner, mapCodexAuth } from './codex';
import { CodexAppServerClient } from './codex/client';
import { OpenCodeAdapter, projectOpenCodeContextUsage } from './opencode';
import { PiAdapter, resolvePiSessionDirectory } from './pi';
import { hasNativeSessionProcess } from './native-session-access';

const threadId = ThreadIdSchema.parse('thread-1');

function config(kind: ProviderInstanceConfig['kind']): ProviderInstanceConfig {
  return ProviderInstanceConfigSchema.parse({
    instanceId: ProviderInstanceIdSchema.parse(kind),
    kind,
    displayName: kind,
    enabled: true,
    binaryPath: kind,
  });
}

test('Claude reserves streamed tool order and updates the same call from its snapshot', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const events: any[] = [];
  adapter.queue.push = (event: unknown) => events.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'stream-turn' },
    activeTools: new Map(),
  };
  const frames = [
    { type: 'stream_event', event: { type: 'message_start', message: { id: 'native' } } },
    {
      type: 'stream_event',
      event: {
        type: 'content_block_delta',
        index: 0,
        delta: { type: 'text_delta', text: 'Before' },
      },
    },
    { type: 'stream_event', event: { type: 'content_block_stop', index: 0 } },
    {
      type: 'stream_event',
      event: {
        type: 'content_block_start',
        index: 1,
        content_block: { type: 'tool_use', id: 'read', name: 'Read', input: {} },
      },
    },
    {
      type: 'stream_event',
      event: {
        type: 'content_block_delta',
        index: 1,
        delta: { type: 'input_json_delta', partial_json: '{"file_path":"src/a.ts"}' },
      },
    },
    {
      type: 'stream_event',
      event: {
        type: 'content_block_delta',
        index: 2,
        delta: { type: 'text_delta', text: 'After' },
      },
    },
    { type: 'stream_event', event: { type: 'content_block_stop', index: 2 } },
    {
      type: 'assistant',
      uuid: 'snapshot',
      message: {
        id: 'native',
        content: [
          { type: 'text', text: 'Before' },
          { type: 'tool_use', id: 'read', name: 'Read', input: { file_path: 'src/a.ts' } },
          { type: 'text', text: 'After' },
        ],
      },
    },
  ];
  for (const frame of frames) await adapter.handleMessage(context, frame);
  expect(
    events
      .filter(({ type }) => type === 'content.delta' || type === 'item.started')
      .map((event) => event.payload.delta ?? event.itemId),
  ).toEqual(['Before', 'read', 'After']);
  expect(events.filter(({ type }) => type === 'item.started')).toHaveLength(1);
  expect(events.find(({ type }) => type === 'item.updated')).toMatchObject({
    itemId: 'read',
    payload: { target: 'src/a.ts' },
  });
  expect(
    events
      .filter(({ type }) => type === 'content.delta')
      .some(({ payload }) => payload.delta.includes('file_path')),
  ).toBe(false);
});

test.each([false, true])(
  'Claude preserves result-only command text with session-state support %s',
  async (sessionStateSupported) => {
    const adapter = new ClaudeAdapter(config('claude')) as any;
    const events: any[] = [];
    adapter.queue.push = (event: unknown) => events.push(event);
    const context = {
      session: { ...session('claude'), activeTurnId: 'command-turn' },
      activeTools: new Map(),
      sessionStateSupported,
      queryRuntime: { getContextUsage: async () => undefined },
    };
    await adapter.handleMessage(context, {
      type: 'result',
      subtype: 'success',
      is_error: false,
      result: 'Unknown command: /missing',
      usage: { output_tokens: 0 },
    });
    expect(events.filter(({ type }) => type === 'content.completed')).toMatchObject([
      { payload: { stream: 'assistant', delta: 'Unknown command: /missing' } },
    ]);
    if (sessionStateSupported) {
      expect(events.some(({ type }) => type === 'turn.completed')).toBe(false);
      await adapter.handleMessage(context, {
        type: 'system',
        subtype: 'session_state_changed',
        state: 'idle',
      });
    }
    expect(events.at(-1).type).toBe('turn.completed');
  },
);

test('Claude does not duplicate assistant text from a zero-token result envelope', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const events: any[] = [];
  adapter.queue.push = (event: unknown) => events.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'answer-turn' },
    activeTools: new Map(),
    queryRuntime: { getContextUsage: async () => undefined },
  };
  await adapter.handleMessage(context, {
    type: 'assistant',
    message: { id: 'answer', content: [{ type: 'text', text: 'Answer' }] },
  });
  await adapter.handleMessage(context, {
    type: 'result',
    is_error: false,
    result: 'Answer',
    usage: { output_tokens: 0 },
  });
  expect(events.filter(({ type }) => type === 'content.completed')).toHaveLength(1);
});

test.each(['snapshot', 'permission'] as const)(
  'Claude counts Plan text from %s when suppressing result duplicates',
  async (source) => {
    const adapter = new ClaudeAdapter(config('claude')) as any;
    const events: any[] = [];
    adapter.queue.push = (event: unknown) => events.push(event);
    const context = {
      session: { ...session('claude'), activeTurnId: 'plan-turn' },
      activeTools: new Map(),
      queryRuntime: { getContextUsage: async () => undefined },
    };
    if (source === 'permission') {
      adapter.sessions.set(threadId, context);
      await adapter.handlePermission(
        threadId,
        'ExitPlanMode',
        { plan: '# Plan' },
        { signal: new AbortController().signal },
        new Map(),
        new Map(),
      );
    } else
      await adapter.handleMessage(context, {
        type: 'assistant',
        message: {
          id: 'plan-message',
          content: [
            { type: 'tool_use', id: 'plan', name: 'ExitPlanMode', input: { plan: '# Plan' } },
          ],
        },
      });
    await adapter.handleMessage(context, {
      type: 'result',
      is_error: false,
      result: '# Plan',
      usage: { output_tokens: 0 },
    });
    expect(events.filter(({ type }) => type === 'plan.completed')).toHaveLength(1);
    expect(events.filter(({ type }) => type === 'content.completed')).toHaveLength(0);
    expect(events.at(-1).type).toBe('turn.completed');
  },
);

test('Claude correlates task lifecycle events to one subagent tool identity', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'turn-task' },
    activeTools: new Map(),
    taskAgentIds: new Map(),
  };

  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'task_started',
    task_id: 'task-1',
    tool_use_id: 'tool-agent-1',
    task_type: 'local_agent',
    description: 'Inspect the implementation',
  });
  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'task_progress',
    task_id: 'task-1',
    summary: 'Reading files',
  });
  await adapter.handleMessage(context, {
    type: 'assistant',
    parent_tool_use_id: 'tool-agent-1',
    message: { content: [{ type: 'text', text: 'Found the relevant implementation.' }] },
  });
  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'task_updated',
    task_id: 'task-1',
    status: 'completed',
    summary: 'Inspection complete',
    usage: { total_tokens: 42 },
  });

  const lifecycle = emitted.filter((event) => event.payload?.itemType === 'subagent');
  expect(lifecycle).toHaveLength(4);
  expect(lifecycle.map((event) => event.payload.toolCallId)).toEqual([
    'tool-agent-1',
    'tool-agent-1',
    'tool-agent-1',
    'tool-agent-1',
  ]);
  expect(lifecycle.map((event) => event.payload.status)).toEqual([
    'inProgress',
    'inProgress',
    'inProgress',
    'completed',
  ]);
  expect(lifecycle[2]?.payload.outputDelta).toBe('Found the relevant implementation.\n');
  expect(lifecycle.at(-1)?.payload.data).toMatchObject({
    taskId: 'task-1',
    usage: { total_tokens: 42 },
  });
  const childTimeline = emitted.filter((event) => event.agentId === 'tool-agent-1');
  expect(childTimeline.map((event) => event.type)).toEqual([
    'agent.started',
    'agent.updated',
    'content.completed',
    'agent.completed',
  ]);
  expect(childTimeline[2]?.payload).toMatchObject({
    stream: 'assistant',
    delta: 'Found the relevant implementation.',
  });
});

test('Claude keeps hook lifecycle internal and surfaces informational warnings', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'turn-hook' },
  };

  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'hook_started',
    hook_event: 'SessionStart',
  });
  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'hook_progress',
    hook_event: 'SessionStart',
  });
  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'hook_response',
    hook_event: 'SessionStart',
    outcome: 'success',
    exit_code: 0,
  });

  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'hook_response',
    hook_event: 'SessionStart',
    outcome: 'error',
    exit_code: 1,
  });
  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'informational',
    content: 'Loaded configured hooks',
    level: 'notice',
  });

  expect(emitted.map((event) => event.type)).toEqual([
    'claude.hook.updated',
    'claude.hook.updated',
    'claude.hook.updated',
    'claude.hook.updated',
  ]);

  await adapter.handleMessage(context, {
    type: 'system',
    subtype: 'informational',
    content: 'Stop hook prevented continuation',
    level: 'warning',
    prevent_continuation: true,
  });

  expect(emitted).toHaveLength(5);
  expect(emitted.at(-1)).toMatchObject({
    type: 'runtime.warning',
    threadId,
    turnId: 'turn-hook',
    payload: { message: 'Stop hook prevented continuation' },
  });
});

function session(provider: ProviderSession['provider']): ProviderSession {
  return {
    threadId,
    providerInstanceId: ProviderInstanceIdSchema.parse(provider),
    provider,
    status: 'ready',
    cwd: '/tmp/hearth-provider-test',
    runtimeMode: 'provider-default',
    createdAt: '2026-08-21T00:00:00.000Z',
    updatedAt: '2026-08-21T00:00:00.000Z',
  };
}

describe('provider regression coverage', () => {
  for (const failFork of [false, true]) {
    test(`Codex fork ${failFork ? 'failure closes only the child client' : 'keeps one writer per session across independent clients'}`, async () => {
      const adapter = new CodexAdapter(config('codex')) as any;
      const owners = new Map<string, number>([['source', 0]]);
      const closed: number[] = [];
      const calls: Array<[number, string]> = [];
      const makeClient = (owner: number) => ({
        request: async (method: string, params: any) => {
          calls.push([owner, method]);
          if (method === 'thread/fork' || method === 'thread/resume') {
            if (method === 'thread/fork' && failFork) throw new Error('Fork failed');
            const nativeId = method === 'thread/fork' ? 'child' : params.threadId;
            if (owners.has(nativeId) && owners.get(nativeId) !== owner)
              throw new Error(`thread ${nativeId} already has an active writer`);
            owners.set(nativeId, owner);
            return { thread: { id: nativeId } };
          }
          if (method === 'turn/start') {
            expect(owners.get(params.threadId)).toBe(owner);
            return { turn: { id: 'turn-child' } };
          }
          throw new Error(method);
        },
        onNotification: () => {},
        onServerRequest: () => {},
        onExit: () => {},
        close: async () => {
          closed.push(owner);
          for (const [key, value] of owners) if (value === owner) owners.delete(key);
        },
      });
      const sourceClient = makeClient(0);
      const childClient = makeClient(1);
      adapter.sessions.set(threadId, {
        session: session('codex'),
        providerThreadId: 'source',
        client: sourceClient,
      });
      adapter.createClient = () => childClient;
      adapter.initialize = async () => {};
      const childId = ThreadIdSchema.parse('child-local');
      const fork = adapter.forkContext({
        threadId,
        targetThreadId: childId,
        beforeTurnId: 'edited',
      });
      if (failFork) {
        await expect(fork).rejects.toThrow('Fork failed');
        expect(adapter.sessions.has(childId)).toBe(false);
      } else {
        const child = await fork;
        expect(child.resumeCursor.threadId).toBe('child');
        expect(adapter.sessions.get(childId).client).toBe(childClient);
        await adapter.sendTurn({ threadId: childId, input: 'edited prompt' });
        await adapter.stopSession(childId);
      }
      expect(calls.filter(([, method]) => method === 'thread/resume')).toEqual([]);
      expect(calls[0]).toEqual([1, 'thread/fork']);
      expect(closed).toEqual([1]);
      expect(owners.get('source')).toBe(0);
      expect(adapter.sessions.get(threadId).client).toBe(sourceClient);
    });
  }

  for (const failRead of [false, true]) {
    test(`Codex resident history reads ${failRead ? 'fail without closing the writer' : 'reuse the writer without a temporary process'}`, async () => {
      const adapter = new CodexAdapter(config('codex')) as any;
      let closed = false;
      const client = {
        isReady: true,
        close: async () => {
          closed = true;
        },
        request: async (method: string) => {
          if (failRead) throw new Error('Read failed');
          if (method === 'thread/read')
            return { thread: { id: 'source', historyMode: 'paginated' } };
          return { data: [] };
        },
      };
      adapter.sessions.set(threadId, {
        session: session('codex'),
        providerThreadId: 'source',
        client,
      });
      adapter.createClient = () => {
        throw new Error('Unexpected temporary process');
      };
      adapter.initialize = () => {
        throw new Error('Unexpected reinitialization');
      };
      const read = adapter.readHistory(
        {
          nativeSessionId: 'source',
          createdAt: new Date().toISOString(),
          updatedAt: new Date().toISOString(),
        },
        '/tmp',
      );
      if (failRead) await expect(read).rejects.toThrow('Read failed');
      else expect((await read).messages).toEqual([]);
      expect(closed).toBe(false);
    });
  }

  test('Codex forks metadata-only and reads paginated turns with full items', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const source = { ...session('codex'), resumeCursor: { provider: 'codex', threadId: 'source' } };
    const requests: Array<[string, any]> = [];
    const client = {
      request: async (method: string, params: any) => {
        requests.push([method, params]);
        if (method === 'thread/fork' || method === 'thread/resume') {
          if (!params.excludeTurns) throw new Error('Full-history request');
          return { thread: { id: 'child' } };
        }
        if (method === 'thread/read') {
          if (params.includeTurns) throw new Error('Full-history read');
          return { thread: { id: 'child', historyMode: 'paginated' } };
        }
        if (method === 'thread/turns/list') {
          expect(params.itemsView).toBe('full');
          return params.cursor
            ? {
                data: [
                  { id: 'second', items: [{ id: 'answer', type: 'agentMessage', text: 'Reply' }] },
                ],
              }
            : {
                data: [
                  {
                    id: 'first',
                    items: [
                      {
                        id: 'prompt',
                        type: 'userMessage',
                        content: [{ type: 'text', text: 'Question' }],
                      },
                    ],
                  },
                ],
                nextCursor: 'next',
              };
        }
        throw new Error(method);
      },
      onNotification: () => {},
      onServerRequest: () => {},
      onExit: () => {},
      close: async () => {},
    };
    adapter.sessions.set(threadId, { session: source, providerThreadId: 'source', client });
    adapter.createClient = () => client;
    adapter.initialize = async () => {};
    const child = await adapter.forkContext({
      threadId,
      targetThreadId: ThreadIdSchema.parse('child'),
      beforeTurnId: 'edited',
    });
    const history = await adapter.readThread(child.threadId);
    expect(history.thread.turns.map((turn: any) => turn.id)).toEqual(['first', 'second']);
    expect(requests.find(([method]) => method === 'thread/fork')?.[1]).toMatchObject({
      beforeTurnId: 'edited',
      excludeTurns: true,
    });
    const transcript = await adapter.readHistory(
      { nativeSessionId: 'child', createdAt: source.createdAt, updatedAt: source.updatedAt },
      source.cwd,
    );
    expect(transcript.messages.map((message: any) => message.content)).toEqual([
      'Question',
      'Reply',
    ]);
  });

  for (const badPage of [undefined, { data: [], nextCursor: 'same' }]) {
    test(`Codex rejects ${badPage ? 'repeated' : 'invalid'} history pages without silently losing history`, async () => {
      const adapter = new CodexAdapter(config('codex')) as any;
      const client = {
        request: async (method: string) =>
          method === 'thread/read' ? { thread: { historyMode: 'paginated' } } : badPage,
      };
      await expect(adapter.readThreadHistory(client, 'source')).rejects.toThrow(/history page/);
    });
  }

  test('Claude forks the exact prefix through the real SDK and remaps every message UUID', async () => {
    const sdk = await loadClaudeSdk();
    const sourceId = randomUUID();
    const ids = Array.from({ length: 4 }, () => randomUUID());
    const source = ids.map((uuid, index) => ({
      type: index % 2 ? 'assistant' : 'user',
      uuid,
      parentUuid: ids[index - 1] ?? null,
      sessionId: sourceId,
      isSidechain: false,
      timestamp: new Date(index * 1000).toISOString(),
      message: {
        role: index % 2 ? 'assistant' : 'user',
        content: [{ type: 'text', text: `message ${index}` }],
      },
    }));
    const entries = new Map<string, any[]>([[sourceId, source]]);
    const store = {
      load: async (key: { sessionId: string }) => entries.get(key.sessionId) ?? null,
      append: async (key: { sessionId: string }, rows: any[]) => {
        entries.set(key.sessionId, [...(entries.get(key.sessionId) ?? []), ...rows]);
      },
    };
    const adapter = new ClaudeAdapter(config('claude'), (id, options) =>
      sdk.getSessionMessages(id, { ...options, sessionStore: store }),
    ) as any;
    adapter.forkNativeSession = (id: string, options: any) =>
      sdk.forkSession(id, { ...options, sessionStore: store });
    adapter.sessions.set(threadId, {
      session: { ...session('claude'), resumeCursor: { provider: 'claude', sessionId: sourceId } },
    });
    adapter.openSession = async (input: any, sessionId: string) => ({
      ...session('claude'),
      ...input,
      resumeCursor: { provider: 'claude', sessionId },
    });
    const child = await adapter.forkContext({
      threadId,
      targetThreadId: ThreadIdSchema.parse('child'),
      inclusiveMessageId: ids[1],
      exclusiveMessageId: ids[2],
      position: 'before',
    });
    const transcript = await adapter.readHistory(
      {
        nativeSessionId: child.resumeCursor.sessionId,
        createdAt: child.createdAt,
        updatedAt: child.updatedAt,
      },
      child.cwd,
    );
    expect(transcript.messages.map((message: any) => message.content)).toEqual([
      'message 0',
      'message 1',
    ]);
    expect(
      transcript.messages.every((message: any) => !ids.includes(message.providerRefs.messageId)),
    ).toBe(true);
    expect(entries.get(sourceId)).toEqual(source);
  });

  test('Claude submits and exposes the same native user UUID before response streaming', async () => {
    const adapter = new ClaudeAdapter(config('claude')) as any;
    const prompts: any[] = [],
      events: any[] = [];
    adapter.queue.push = (event: any) => events.push(event);
    adapter.sessions.set(threadId, {
      session: { ...session('claude'), resumeCursor: { provider: 'claude', sessionId: 'source' } },
      queryRuntime: {},
      promptQueue: { push: (value: any) => prompts.push(value) },
    });
    await adapter.sendTurn({ threadId, input: 'edited prompt' });
    expect(prompts[0].uuid).toBe(
      events.find((event) => event.type === 'message.user.bound').providerRefs.messageId,
    );
    expect(prompts[0].message.content).toEqual([{ type: 'text', text: 'edited prompt' }]);
  });

  test('OpenCode edit forks exclude the target message and adopt only the returned session', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    const sourceMessages = ['first', 'reply', 'edited', 'old reply'];
    let copied: string[] = [];
    adapter.sessions.set(threadId, {
      session: session('opencode'),
      sessionId: 'source',
      client: {
        session: {
          fork: async ({ sessionID, messageID }: any) => {
            expect(sessionID).toBe('source');
            const boundary = sourceMessages.indexOf(messageID);
            if (boundary < 0) throw new Error('Unknown message');
            copied = sourceMessages.slice(0, boundary);
            return { data: { id: 'child-native' } };
          },
        },
      },
    });
    adapter.openSession = async (input: any, sessionId: string) => ({
      ...session('opencode'),
      ...input,
      resumeCursor: { provider: 'opencode', sessionId },
    });
    const child = await adapter.forkContext({
      threadId,
      targetThreadId: ThreadIdSchema.parse('child'),
      exclusiveMessageId: 'edited',
      position: 'before',
    });
    expect(copied).toEqual(['first', 'reply']);
    expect(child.resumeCursor.sessionId).toBe('child-native');
    expect(sourceMessages).toHaveLength(4);
  });

  test.skipIf(!process.env.HEARTH_TEST_PI)(
    'Pi forks a real session file before an entry without changing the source',
    async () => {
      const root = mkdtempSync(join(tmpdir(), 'hearth-pi-branch-'));
      const sourceFile = join(root, 'source.jsonl');
      const timestamp = new Date().toISOString();
      const source =
        [
          { type: 'session', version: 3, id: randomUUID(), timestamp, cwd: root },
          ...['first', 'reply', 'edited', 'old reply'].map((text, index) => ({
            type: 'message',
            id: `entry-${index}`,
            parentId: index ? `entry-${index - 1}` : null,
            timestamp,
            message: {
              role: index % 2 ? 'assistant' : 'user',
              content: [{ type: 'text', text }],
              timestamp: Date.now(),
              ...(index % 2
                ? {
                    api: 'openai-responses',
                    provider: 'openai',
                    model: 'gpt-5',
                    stopReason: 'stop',
                    usage: {
                      input: 0,
                      output: 0,
                      cacheRead: 0,
                      cacheWrite: 0,
                      totalTokens: 0,
                      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 },
                    },
                  }
                : {}),
            },
          })),
        ]
          .map((row) => JSON.stringify(row))
          .join('\n') + '\n';
      writeFileSync(sourceFile, source);
      const adapter = new PiAdapter({ ...config('pi'), agentDir: join(root, 'agent') }) as any;
      const target = ThreadIdSchema.parse('child');
      try {
        adapter.sessions.set(threadId, {
          session: { ...session('pi'), cwd: root },
          cliSession: { sessionFile: sourceFile },
        });
        const child = await adapter.forkContext({
          threadId,
          targetThreadId: target,
          entryId: 'entry-2',
          position: 'before',
        });
        const history = await adapter.readHistory(
          {
            nativeSessionId: child.resumeCursor.sessionId,
            locator: child.resumeCursor.sessionFile,
            createdAt: child.createdAt,
            updatedAt: child.updatedAt,
          },
          root,
        );
        expect(history.messages.map((message: any) => message.content)).toEqual(['first', 'reply']);
        expect(child.resumeCursor.sessionFile).not.toBe(sourceFile);
        expect(readFileSync(sourceFile, 'utf8')).toBe(source);
      } finally {
        await adapter.stopSession(target);
        rmSync(root, { recursive: true, force: true });
      }
    },
  );
  test('Codex history mirrors generated names and falls back to the native preview', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    adapter.createClient = () => ({
      request: async (method: string) =>
        method === 'thread/list'
          ? {
              data: [
                {
                  id: 'generated',
                  name: 'Generated title',
                  preview: 'Original prompt',
                  createdAt: 1,
                  updatedAt: 2,
                },
                {
                  id: 'unnamed',
                  name: null,
                  preview: 'Hello from Codex',
                  createdAt: 1,
                  updatedAt: 2,
                },
              ],
            }
          : {},
      notify: () => undefined,
      close: async () => undefined,
    });

    const history = await adapter.listHistory('/tmp/hearth-provider-test');

    expect(history.map((entry: { title: string }) => entry.title)).toEqual([
      'Generated title',
      'Hello from Codex',
    ]);
  });

  test('Codex rollout ownership accepts only Codex process records', () => {
    expect(hasCodexRolloutOwner('p82689\nccodex\n')).toBe(true);
    expect(hasCodexRolloutOwner('p82689\ncCodex Helper\n')).toBe(true);
    expect(hasCodexRolloutOwner('p82689\ncmdworker\n')).toBe(false);
    expect(hasCodexRolloutOwner('')).toBe(false);
  });

  test('native session process matching requires both Provider and session identity', () => {
    const matcher = { processNames: ['claude'], sessionIdentities: ['session-123'] };
    expect(
      hasNativeSessionProcess('123 claude /usr/local/bin/claude --resume session-123\n', matcher),
    ).toBe(true);
    expect(
      hasNativeSessionProcess('123 node /tmp/claude-helper --resume session-123\n', matcher),
    ).toBe(false);
    expect(
      hasNativeSessionProcess(
        '123 claude /usr/local/bin/claude --resume another-session\n',
        matcher,
      ),
    ).toBe(false);
  });

  test('Pi resolves the Workspace session directory without relying on a package-root export', () => {
    expect(resolvePiSessionDirectory('/workspace/Project:One', '/tmp/pi-agent')).toBe(
      '/tmp/pi-agent/sessions/--workspace-Project-One--',
    );
  });

  test.skipIf(!process.env.HEARTH_TEST_PI)(
    'Pi history retains native tool metadata and direct image blocks',
    async () => {
      const directory = mkdtempSync(join(tmpdir(), 'hearth-pi-history-'));
      const file = join(directory, 'session.jsonl');
      const timestamp = '2026-09-14T08:00:00.000Z';
      try {
        writeFileSync(
          file,
          [
            { type: 'session', version: 3, id: 'pi-history', timestamp, cwd: directory },
            {
              type: 'message',
              id: 'user-1',
              parentId: null,
              timestamp,
              message: {
                role: 'user',
                content: [
                  { type: 'text', text: 'Inspect this image' },
                  { type: 'image', data: 'cG5n', mimeType: 'image/png' },
                ],
                timestamp: Date.parse(timestamp),
              },
            },
            {
              type: 'message',
              id: 'assistant-1',
              parentId: 'user-1',
              timestamp,
              message: {
                role: 'assistant',
                content: [
                  {
                    type: 'toolCall',
                    id: 'call-1',
                    name: 'read',
                    arguments: { path: 'src/index.ts' },
                  },
                ],
                provider: 'openai',
                model: 'gpt-5',
                timestamp: Date.parse(timestamp),
              },
            },
            {
              type: 'message',
              id: 'result-1',
              parentId: 'assistant-1',
              timestamp,
              message: {
                role: 'toolResult',
                toolCallId: 'call-1',
                toolName: 'read',
                content: [{ type: 'text', text: 'file content' }],
                isError: false,
                timestamp: Date.parse(timestamp),
              },
            },
            {
              type: 'message',
              id: 'assistant-2',
              parentId: 'result-1',
              timestamp,
              message: {
                role: 'assistant',
                content: [
                  { type: 'text', text: '<proposed_plan>\n# Final plan\n</proposed_plan>' },
                ],
                provider: 'openai',
                model: 'gpt-5',
                timestamp: Date.parse(timestamp),
              },
            },
          ]
            .map((row) => JSON.stringify(row))
            .join('\n') + '\n',
        );

        const transcript = await new PiAdapter(config('pi')).readHistory(
          {
            nativeSessionId: 'pi-history',
            locator: file,
            title: 'Pi history',
            createdAt: timestamp,
            updatedAt: timestamp,
            messageCount: 3,
          },
          directory,
        );

        expect(transcript.messages[0]?.images).toEqual([{ name: 'Imported image', data: 'cG5n' }]);
        expect(transcript.messages.at(-1)?.content).toContain('<proposed_plan>');
        expect(transcript.activities).toEqual([
          expect.objectContaining({
            sourceOrdinal: 1,
            title: 'read',
            toolCallId: 'call-1',
            status: 'done',
          }),
          expect.objectContaining({
            sourceOrdinal: 2,
            title: 'read',
            toolCallId: 'call-1',
            detail: 'file content',
            status: 'done',
          }),
        ]);
      } finally {
        rmSync(directory, { recursive: true, force: true });
      }
    },
  );

  test('OpenCode history retains the latest native assistant model', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    adapter.serverOwner.acquire = async () => ({
      server: { url: 'http://127.0.0.1' },
      release: async () => undefined,
    });
    adapter.createClient = () => ({
      session: {
        messages: async () => ({
          data: [
            {
              info: {
                id: 'assistant-1',
                role: 'assistant',
                providerID: 'anthropic',
                modelID: 'sonnet',
                time: { created: 1 },
              },
              parts: [{ type: 'text', text: 'First' }],
            },
            {
              info: { id: 'user-1', role: 'user', time: { created: 2 } },
              parts: [{ type: 'text', text: 'Continue' }],
            },
            {
              info: {
                id: 'assistant-2',
                role: 'assistant',
                providerID: 'openai',
                modelID: 'gpt-5',
                time: { created: 3 },
              },
              parts: [{ type: 'text', text: '<proposed_plan>\n# Final plan\n</proposed_plan>' }],
            },
          ],
        }),
        diff: async () => ({ data: [] }),
        todo: async () => ({
          data: [
            { id: 'inspect', content: 'Inspect', status: 'in_progress' },
            { id: 'verify', content: 'Verify', status: 'pending' },
          ],
        }),
      },
    });

    const transcript = await adapter.readHistory(
      {
        nativeSessionId: 'open-history',
        title: 'OpenCode history',
        createdAt: '2026-09-14T00:00:00.000Z',
        updatedAt: '2026-09-14T00:00:03.000Z',
      },
      '/tmp/hearth-provider-test',
    );

    expect(transcript.session.modelId).toBe('openai/gpt-5');
    expect(transcript.messages.at(-1)?.content).toContain('<proposed_plan>');
    expect(transcript.activities).toEqual([
      expect.objectContaining({
        kind: 'plan',
        title: 'Task plan',
        steps: [
          { id: 'inspect', title: 'Inspect', status: 'in-progress' },
          { id: 'verify', title: 'Verify', status: 'pending' },
        ],
      }),
    ]);
    expect(transcript.activities[0]).not.toHaveProperty('detail');
  });

  test('Claude history retains the latest native assistant model', async () => {
    const rows = [
      {
        uuid: 'assistant-1',
        type: 'assistant',
        message: { model: 'claude-haiku-4-5', content: [{ type: 'text', text: 'First' }] },
      },
      { uuid: 'user-1', type: 'user', message: { content: [{ type: 'text', text: 'Continue' }] } },
      {
        uuid: 'assistant-2',
        type: 'assistant',
        message: {
          model: 'claude-sonnet-5',
          content: [
            { type: 'text', text: 'Plan ready.' },
            {
              type: 'tool_use',
              id: 'plan-tool',
              name: 'ExitPlanMode',
              input: { plan: '# Final plan' },
            },
          ],
        },
      },
      {
        uuid: 'plan-result',
        type: 'user',
        message: {
          content: [{ type: 'tool_result', tool_use_id: 'plan-tool', content: 'Plan mode exited' }],
        },
      },
    ];
    const adapter = new ClaudeAdapter(config('claude'), (async () => rows) as any);

    const transcript = await adapter.readHistory(
      {
        nativeSessionId: 'claude-history',
        title: 'Claude history',
        createdAt: '2026-09-14T00:00:00.000Z',
        updatedAt: '2026-09-14T00:00:03.000Z',
      },
      '/tmp/hearth-provider-test',
    );

    expect(transcript.session.modelId).toBe('claude-sonnet-5');
    expect(transcript.messages.at(-1)).toEqual(
      expect.objectContaining({ content: '# Final plan', proposedPlan: true }),
    );
    expect(transcript.activities).toEqual([]);
  });

  test('Claude history routes a background agent completion to its tool activity instead of a user message', async () => {
    const rows = [
      {
        uuid: 'launch',
        type: 'assistant',
        message: {
          model: 'claude-sonnet-5',
          content: [
            {
              type: 'tool_use',
              id: 'toolu_agent1',
              name: 'Agent',
              input: { description: 'Trivial done task' },
            },
          ],
        },
      },
      {
        uuid: 'launch-result',
        type: 'user',
        message: {
          content: [
            {
              type: 'tool_result',
              tool_use_id: 'toolu_agent1',
              content: 'Async agent launched successfully.',
            },
          ],
        },
      },
      {
        uuid: 'notification',
        type: 'user',
        message: {
          content:
            '<task-notification>\n<task-id>agent1</task-id>\n<tool-use-id>toolu_agent1</tool-use-id>\n<status>completed</status>\n<summary>Agent "Trivial done task" finished</summary>\n<result>done</result>\n</task-notification>',
        },
      },
      {
        uuid: 'assistant-reply',
        type: 'assistant',
        message: {
          model: 'claude-sonnet-5',
          content: [{ type: 'text', text: 'The background agent finished.' }],
        },
      },
    ];
    const adapter = new ClaudeAdapter(config('claude'), (async () => rows) as any);

    const transcript = await adapter.readHistory(
      {
        nativeSessionId: 'claude-task-notification',
        title: 'Claude task notification',
        createdAt: '2026-09-14T00:00:00.000Z',
        updatedAt: '2026-09-14T00:00:03.000Z',
      },
      '/tmp/hearth-provider-test',
    );

    expect(transcript.messages.every((message) => message.role !== 'user')).toBe(true);
    const agentActivities = transcript.activities.filter(
      (activity) => activity.toolCallId === 'toolu_agent1',
    );
    expect(agentActivities.length).toBeGreaterThan(0);
    const notificationActivity = agentActivities.at(-1);
    expect(notificationActivity).toEqual(
      expect.objectContaining({
        title: 'Agent "Trivial done task" finished',
        detail: 'done',
        status: 'done',
      }),
    );
    expect(ProviderToolActivityPayloadSchema.parse(notificationActivity?.payload)).toMatchObject({
      itemType: 'subagent',
      status: 'completed',
    });
  });

  test('Codex archives a loaded conversation through its owning client', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const requests: unknown[] = [];
    const current = {
      ...session('codex'),
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    };
    adapter.sessions.set(threadId, {
      session: current,
      client: {
        request: async (...args: unknown[]) => {
          requests.push(args);
        },
      },
    });
    adapter.createClient = () => {
      throw new Error('A second writer must not be created.');
    };
    await adapter.setSessionArchived(current, true);
    expect(requests).toEqual([['thread/archive', { threadId: 'native-thread' }]]);
  });

  test('Codex history preserves native Turn timing on the final assistant message', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const client = {
      request: async (method: string) =>
        method === 'initialize'
          ? {}
          : {
              thread: {
                id: 'native-thread',
                turns: [
                  {
                    id: 'native-turn',
                    startedAt: 1_788_771_600,
                    durationMs: 128_000,
                    items: [
                      {
                        id: 'user-1',
                        type: 'userMessage',
                        content: [{ type: 'text', text: 'Fix it' }],
                      },
                      { id: 'review-start', type: 'enteredReviewMode' },
                      {
                        id: 'tool-1',
                        type: 'commandExecution',
                        command: 'bun test',
                        commandActions: [
                          {
                            type: 'read',
                            command: 'sed src/app.ts',
                            name: 'app.ts',
                            path: '/tmp/hearth-provider-test/src/app.ts',
                          },
                        ],
                        aggregatedOutput: '1 test failed',
                        exitCode: 1,
                        status: 'failed',
                      },
                      { id: 'review-end', type: 'exitedReviewMode' },
                      {
                        id: 'change-1',
                        type: 'fileChange',
                        changes: [{ path: 'src/app.ts', diff: '@@ -1 +1 @@\n-old\n+new' }],
                        status: 'completed',
                      },
                      { id: 'assistant-1', type: 'agentMessage', text: 'Done' },
                      { id: 'plan-1', type: 'plan', text: '# Proposed work' },
                    ],
                  },
                ],
              },
            },
      notify: () => undefined,
      close: async () => undefined,
    };
    adapter.createClient = () => client;

    const transcript = await adapter.readHistory(
      {
        nativeSessionId: 'native-thread',
        title: 'History',
        createdAt: '2026-09-06T00:00:00.000Z',
        updatedAt: '2026-09-06T00:02:08.000Z',
      },
      '/tmp/hearth-provider-test',
    );

    expect(transcript.messages[0]?.createdAt).toBe('2026-09-07T09:00:00.000Z');
    expect(transcript.messages.at(-1)).toEqual(
      expect.objectContaining({
        content: '# Proposed work',
        proposedPlan: true,
        updatedAt: '2026-09-07T09:02:08.000Z',
        nativeTurnId: 'native-turn',
      }),
    );
    expect(transcript.activities).toHaveLength(2);
    expect(transcript.activities[0]).toEqual(
      expect.objectContaining({ status: 'failed', nativeTurnId: 'native-turn' }),
    );
    expect(
      ProviderToolActivityPayloadSchema.parse(transcript.activities[0]?.payload),
    ).toMatchObject({
      itemType: 'command',
      target: 'bun test',
      detail: '1 test failed',
      exitCode: 1,
      data: { item: { commandActions: [{ type: 'read', name: 'app.ts' }] } },
    });
    expect(
      ProviderToolActivityPayloadSchema.parse(transcript.activities[1]?.payload),
    ).toMatchObject({
      itemType: 'file-change',
      changedFiles: ['src/app.ts'],
      detail: '@@ -1 +1 @@\n-old\n+new',
    });
  });

  test('Codex history restores context compaction as a dedicated activity', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    adapter.createClient = () => ({
      request: async (method: string) =>
        method === 'initialize'
          ? {}
          : {
              thread: {
                id: 'native-thread',
                turns: [
                  {
                    id: 'native-turn',
                    items: [
                      {
                        id: 'compact-1',
                        type: 'contextCompaction',
                        status: 'completed',
                      },
                    ],
                  },
                ],
              },
            },
      notify: () => undefined,
      close: async () => undefined,
    });

    const transcript = await adapter.readHistory(
      {
        nativeSessionId: 'native-thread',
        title: 'History',
        createdAt: '2026-09-06T00:00:00.000Z',
        updatedAt: '2026-09-06T00:00:01.000Z',
      },
      '/tmp/hearth-provider-test',
    );

    expect(transcript.activities).toEqual([
      expect.objectContaining({
        key: 'compact-1',
        nativeTurnId: 'native-turn',
        kind: 'compaction',
        title: 'Context compacted',
        status: 'done',
        payload: { trigger: 'auto' },
      }),
    ]);
    expect(transcript.activities[0]).not.toHaveProperty('toolCallId');
  });

  test('all Chat adapters send images and apply planning semantics', async () => {
    const images = [{ mimeType: 'image/png' as const, data: 'aGVhcnRo' }];
    const codex = new CodexAdapter(config('codex')) as any;
    let codexRequest: any;
    codex.sessions.set(threadId, {
      session: session('codex'),
      providerThreadId: 'native',
      client: {
        request: async (_method: string, input: unknown) => {
          codexRequest = input;
          return { turn: { id: 'native-turn' } };
        },
      },
    });
    await codex.sendTurn({
      threadId,
      input: 'plan',
      images,
      interactionMode: 'plan',
      modelSelection: { instanceId: 'codex', model: 'test-model' },
    });
    expect(codexRequest.input[1]).toEqual({ type: 'image', url: 'data:image/png;base64,aGVhcnRo' });
    expect(codexRequest.collaborationMode.mode).toBe('plan');

    const claude = new ClaudeAdapter(config('claude')) as any;
    let claudeRequest: any;
    let permission: string | undefined;
    claude.sessions.set(threadId, {
      session: { ...session('claude'), resumeCursor: { provider: 'claude', sessionId: 'native' } },
      queryRuntime: {
        setPermissionMode: async (mode: string) => {
          permission = mode;
        },
      },
      promptQueue: {
        push: (input: unknown) => {
          claudeRequest = input;
        },
      },
    });
    await claude.sendTurn({ threadId, input: 'plan', images, interactionMode: 'plan' });
    expect(permission).toBe('plan');
    expect(claudeRequest.message.content[1].source).toEqual({
      type: 'base64',
      media_type: 'image/png',
      data: 'aGVhcnRo',
    });

    const opencode = new OpenCodeAdapter(config('opencode')) as any;
    let openCodeRequest: any;
    opencode.sessions.set(threadId, {
      session: session('opencode'),
      sessionId: 'native',
      client: {
        app: {
          agents: async () => ({ data: [{ name: 'plan' }] }),
        },
        session: {
          promptAsync: async (input: unknown) => {
            openCodeRequest = input;
          },
        },
      },
    });
    await opencode.sendTurn({ threadId, input: 'plan', images, interactionMode: 'plan' });
    expect(openCodeRequest.agent).toBe('plan');
    expect(openCodeRequest).not.toHaveProperty('system');
    expect(openCodeRequest.parts[1].mime).toBe('image/png');

    const pi = new PiAdapter(config('pi')) as any;
    pi.sessions.set(threadId, {
      session: session('pi'),
      cliSession: {
        sessionId: 'native',
        prompt: async () => undefined,
      },
    });
    await expect(
      pi.sendTurn({ threadId, input: 'plan', images, interactionMode: 'plan' }),
    ).rejects.toThrow('Pi does not provide a native Plan mode.');
  });

  test('OpenCode does not convert a failed request into success when idle follows', () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: unknown) => emitted.push(event);
    const context = {
      session: { ...session('opencode'), activeTurnId: 'failed-turn' },
      sessionId: 'native',
      pendingPermissions: new Set(),
      pendingQuestions: new Set(),
    };
    adapter.handleEvent(context, {
      type: 'session.error',
      properties: { sessionID: 'native', error: { message: 'upstream unavailable' } },
    });
    adapter.handleEvent(context, { type: 'session.idle', properties: { sessionID: 'native' } });
    expect(
      emitted.filter((event) => event.type.startsWith('turn.')).map((event) => event.type),
    ).toEqual(['turn.failed']);
  });

  test('Provider adapters never project tool argument deltas as assistant content', () => {
    const cases: Array<{ adapter: any; context: any; invoke: () => void }> = [];

    const pi = new PiAdapter(config('pi')) as any;
    const piEvents: any[] = [];
    pi.queue.push = (event: any) => piEvents.push(event);
    cases.push({
      adapter: pi,
      context: {},
      invoke: () =>
        pi.handleEvent(
          { session: session('pi'), cliSession: { sessionId: 'pi-session' } },
          {
            type: 'message_update',
            assistantMessageEvent: { type: 'toolcall_delta', delta: '{"path":"secret.ts"}' },
          },
        ),
    });

    const opencode = new OpenCodeAdapter(config('opencode')) as any;
    const openCodeEvents: any[] = [];
    opencode.queue.push = (event: any) => openCodeEvents.push(event);
    cases.push({
      adapter: opencode,
      context: {},
      invoke: () =>
        opencode.handleEvent(
          {
            session: session('opencode'),
            sessionId: 'native-session',
            pendingPermissions: new Set(),
            pendingQuestions: new Set(),
          },
          {
            type: 'message.part.updated',
            properties: {
              sessionID: 'native-session',
              delta: '{"path":"secret.ts"}',
              part: {
                id: 'tool-1',
                type: 'tool',
                tool: 'read',
                state: { status: 'pending', input: {} },
              },
            },
          },
        ),
    });

    const claude = new ClaudeAdapter(config('claude')) as any;
    const claudeEvents: any[] = [];
    claude.queue.push = (event: any) => claudeEvents.push(event);
    cases.push({
      adapter: claude,
      context: {},
      invoke: () =>
        claude.handleMessage(
          { session: session('claude'), activeTools: new Map() },
          {
            type: 'stream_event',
            event: {
              type: 'content_block_delta',
              delta: { type: 'input_json_delta', partial_json: '{"path":"secret.ts"}' },
            },
          },
        ),
    });

    const codex = new CodexAdapter(config('codex')) as any;
    const codexEvents: any[] = [];
    codex.queue.push = (event: any) => codexEvents.push(event);
    cases.push({
      adapter: codex,
      context: {},
      invoke: () =>
        codex.handleNotification(
          { session: session('codex'), providerThreadId: 'native-thread' },
          'item/toolCall/delta',
          { delta: '{"path":"secret.ts"}' },
        ),
    });

    for (const candidate of cases) candidate.invoke();
    expect(
      [...piEvents, ...openCodeEvents, ...claudeEvents, ...codexEvents].filter(
        ({ type }) => type === 'content.delta',
      ),
    ).toEqual([]);
  });

  test('Pi keeps streamed content blocks distinct across tool calls', () => {
    const adapter = new PiAdapter(config('pi')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = { session: session('pi'), cliSession: { sessionId: 'pi-session' } };

    adapter.handleEvent(context, {
      type: 'message_update',
      assistantMessageEvent: { type: 'text_delta', contentIndex: 0, delta: 'before' },
    });
    adapter.handleEvent(context, {
      type: 'message_update',
      assistantMessageEvent: { type: 'text_delta', contentIndex: 2, delta: 'after' },
    });

    expect(emitted.map(({ payload }) => payload.blockId)).toEqual(['0', '2']);
  });

  test('Provider adapters normalize automatic context compaction lifecycles', async () => {
    const emitted: any[] = [];
    const compactionTurnId = 'turn-compaction';
    const codex = new CodexAdapter(config('codex')) as any;
    const claude = new ClaudeAdapter(config('claude')) as any;
    const opencode = new OpenCodeAdapter(config('opencode')) as any;
    const pi = new PiAdapter(config('pi')) as any;
    for (const adapter of [codex, claude, opencode, pi])
      adapter.queue.push = (event: any) => emitted.push(event);

    const codexContext = {
      session: { ...session('codex'), activeTurnId: compactionTurnId },
      providerThreadId: 'native-thread',
      compactionItemIds: new Set<string>(),
      manualCompaction: false,
    };
    codex.handleNotification(codexContext, 'item/started', {
      item: { id: 'compact-1', type: 'contextCompaction' },
    });
    codex.handleNotification(codexContext, 'item/completed', {
      item: { id: 'compact-1', type: 'contextCompaction' },
    });

    const claudeContext = {
      session: { ...session('claude'), activeTurnId: compactionTurnId },
      activeTools: new Map(),
    };
    await claude.handleMessage(claudeContext, {
      type: 'system',
      subtype: 'status',
      status: 'compacting',
    });
    await claude.handleMessage(claudeContext, {
      type: 'system',
      subtype: 'status',
      status: 'compacting',
    });
    await claude.handleMessage(claudeContext, {
      type: 'system',
      subtype: 'compact_boundary',
      compact_metadata: { trigger: 'auto' },
    });

    const openCodeContext = {
      session: { ...session('opencode'), activeTurnId: compactionTurnId },
      sessionId: 'native-session',
      pendingPermissions: new Set(),
      pendingQuestions: new Set(),
      manualCompaction: false,
      compactionMessageIds: new Set(),
    };
    opencode.handleEvent(openCodeContext, {
      type: 'message.part.updated',
      properties: {
        sessionID: 'native-session',
        part: { id: 'compact-part', messageID: 'compact-message', type: 'compaction', auto: true },
      },
    });
    opencode.handleEvent(openCodeContext, {
      type: 'session.compacted',
      properties: { sessionID: 'native-session' },
    });

    const piContext = {
      session: { ...session('pi'), activeTurnId: compactionTurnId },
      cliSession: { sessionId: 'pi-session' },
      manualCompaction: false,
    };
    pi.handleEvent(piContext, { type: 'compaction_start', reason: 'threshold' });
    pi.handleEvent(piContext, {
      type: 'compaction_end',
      reason: 'threshold',
      result: { summary: 'Compacted' },
      aborted: false,
    });

    expect(
      emitted.filter(({ type }) => type.startsWith('context.compaction.')).map(({ type }) => type),
    ).toEqual([
      'context.compaction.started',
      'context.compaction.completed',
      'context.compaction.started',
      'context.compaction.completed',
      'context.compaction.started',
      'context.compaction.completed',
      'context.compaction.started',
      'context.compaction.completed',
    ]);
  });

  test('Codex manual compaction waits for its native terminal event and suppresses duplicates', async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = {
      session: session('codex'),
      providerThreadId: 'native-thread',
      compactionItemIds: new Set<string>(),
      manualCompaction: false,
      pending: new Map(),
      client: {
        request: async () => ({}),
        close: async () => undefined,
      },
    };
    adapter.sessions.set(threadId, context);

    let settled = false;
    const operation = adapter.compact({ threadId }).then(() => {
      settled = true;
    });
    await Promise.resolve();
    await Promise.resolve();
    expect(settled).toBe(false);
    expect(context.manualCompaction).toBe(true);

    adapter.handleNotification(context, 'item/started', {
      turnId: 'native-compaction-turn',
      item: { id: 'manual-compact', type: 'contextCompaction' },
    });
    expect(settled).toBe(false);
    adapter.handleNotification(context, 'item/completed', {
      turnId: 'native-compaction-turn',
      item: { id: 'manual-compact', type: 'contextCompaction' },
    });
    await operation;
    expect(settled).toBe(true);
    expect(context.manualCompaction).toBe(false);

    adapter.handleNotification(context, 'item/completed', {
      turnId: 'native-compaction-turn',
      item: { id: 'manual-compact', type: 'contextCompaction' },
    });
    adapter.handleNotification(context, 'thread/compacted', {
      turnId: 'native-compaction-turn',
    });
    adapter.handleNotification(context, 'turn/completed', {
      turn: { id: 'native-compaction-turn', status: 'completed' },
    });
    expect(emitted).toEqual([]);
  });

  test('Claude rejects failed compaction and closes automatic compaction activity', async () => {
    const adapter = new ClaudeAdapter(config('claude')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    let rejection: Error | undefined;
    const manualContext = {
      session: session('claude'),
      activeTools: new Map(),
      compaction: {
        resolve: () => undefined,
        reject: (error: Error) => {
          rejection = error;
        },
      },
    };
    await adapter.handleMessage(manualContext, {
      type: 'system',
      subtype: 'status',
      compact_result: 'failed',
      compact_error: 'Summary request failed',
    });
    expect(rejection?.message).toBe('Summary request failed');
    expect(manualContext.compaction).toBeUndefined();

    const automaticContext = {
      session: { ...session('claude'), activeTurnId: 'turn-compaction' },
      activeTools: new Map(),
      compactionEventOpen: true,
    };
    await adapter.handleMessage(automaticContext, {
      type: 'system',
      subtype: 'status',
      compact_result: 'failed',
      compact_error: { message: 'Automatic summary failed' },
    });
    expect(automaticContext.compactionEventOpen).toBe(false);
    expect(emitted).toEqual([
      expect.objectContaining({
        type: 'context.compaction.failed',
        payload: { trigger: 'auto', message: 'Automatic summary failed' },
      }),
    ]);
  });

  test('Pi distinguishes successful, failed, and aborted compaction outcomes', () => {
    const adapter = new PiAdapter(config('pi')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = {
      session: { ...session('pi'), activeTurnId: 'turn-compaction' },
      cliSession: { sessionId: 'pi-session' },
      manualCompaction: false,
    };

    adapter.handleEvent(context, {
      type: 'compaction_end',
      reason: 'threshold',
      result: { summary: 'Compacted' },
      aborted: false,
    });
    adapter.handleEvent(context, {
      type: 'compaction_end',
      reason: 'threshold',
      aborted: false,
      errorMessage: 'Summarization failed',
    });
    adapter.handleEvent(context, {
      type: 'compaction_end',
      reason: 'threshold',
      aborted: true,
    });

    expect(emitted.map(({ type }) => type)).toEqual([
      'context.compaction.completed',
      'context.compaction.failed',
      'context.compaction.resolved',
    ]);
    expect(emitted[1]?.payload).toEqual({
      trigger: 'auto',
      message: 'Summarization failed',
    });
  });

  test('Provider adapters retain text deltas and normalize tool lifecycle payloads', () => {
    const emitted: any[] = [];
    const adapters = {
      pi: new PiAdapter(config('pi')) as any,
      opencode: new OpenCodeAdapter(config('opencode')) as any,
      claude: new ClaudeAdapter(config('claude')) as any,
      codex: new CodexAdapter(config('codex')) as any,
    };
    for (const adapter of Object.values(adapters))
      adapter.queue.push = (event: any) => emitted.push(event);

    adapters.pi.handleEvent(
      { session: session('pi'), cliSession: { sessionId: 'pi-session' } },
      { type: 'message_update', assistantMessageEvent: { type: 'text_delta', delta: 'pi' } },
    );
    adapters.pi.handleEvent(
      { session: session('pi'), cliSession: { sessionId: 'pi-session' } },
      {
        type: 'tool_execution_start',
        toolCallId: 'pi-tool',
        toolName: 'read',
        args: { path: 'pi.ts' },
      },
    );
    const openCodeContext = {
      session: session('opencode'),
      sessionId: 'native-session',
      pendingPermissions: new Set(),
      pendingQuestions: new Set(),
    };
    adapters.opencode.handleEvent(openCodeContext, {
      type: 'message.updated',
      properties: {
        info: { id: 'open-assistant', sessionID: 'native-session', role: 'assistant' },
      },
    });
    adapters.opencode.handleEvent(openCodeContext, {
      type: 'message.part.updated',
      properties: {
        sessionID: 'native-session',
        delta: 'opencode',
        part: { id: 'text-1', messageID: 'open-assistant', type: 'text' },
      },
    });
    adapters.opencode.handleEvent(
      {
        session: session('opencode'),
        sessionId: 'native-session',
        pendingPermissions: new Set(),
        pendingQuestions: new Set(),
      },
      {
        type: 'message.part.updated',
        properties: {
          sessionID: 'native-session',
          part: {
            id: 'open-tool',
            type: 'tool',
            tool: 'edit',
            state: { status: 'pending', input: { path: 'open.ts' } },
          },
        },
      },
    );
    const claudeContext = { session: session('claude'), activeTools: new Map() };
    adapters.claude.handleMessage(claudeContext, {
      type: 'stream_event',
      event: { type: 'content_block_delta', delta: { type: 'text_delta', text: 'claude' } },
    });
    adapters.claude.handleMessage(claudeContext, {
      type: 'assistant',
      message: {
        content: [
          { type: 'tool_use', id: 'claude-tool', name: 'Read', input: { path: 'claude.ts' } },
        ],
      },
    });
    adapters.codex.handleNotification(
      { session: session('codex'), providerThreadId: 'native-thread' },
      'item/agentMessage/delta',
      { delta: 'codex' },
    );
    adapters.codex.handleNotification(
      { session: session('codex'), providerThreadId: 'native-thread' },
      'item/started',
      { item: { id: 'codex-tool', type: 'commandExecution', command: 'pwd' } },
    );

    expect(
      emitted.filter(({ type }) => type === 'content.delta').map(({ payload }) => payload.delta),
    ).toEqual(['pi', 'opencode', 'claude', 'codex']);
    const toolPayloads = emitted
      .filter(({ type }) => type === 'item.started')
      .map(({ payload }) => ProviderToolActivityPayloadSchema.parse(payload));
    expect(toolPayloads).toHaveLength(4);
    expect(toolPayloads.map(({ target }) => target)).toEqual([
      'pi.ts',
      'open.ts',
      'claude.ts',
      'pwd',
    ]);
    expect(toolPayloads.map(({ toolCallId }) => toolCallId)).toEqual([
      'pi-tool',
      'open-tool',
      'claude-tool',
      'codex-tool',
    ]);
    expect(toolPayloads.map(({ itemType }) => itemType)).toEqual([
      'file-read',
      'file-change',
      'file-read',
      'command',
    ]);
  });

  test('Codex ignores non-tool item lifecycle events', () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = { session: session('codex'), providerThreadId: 'native-thread' };

    for (const type of ['userMessage', 'agentMessage', 'reasoning', 'plan']) {
      adapter.handleNotification(context, 'item/started', {
        item: { id: type, type, text: 'hello' },
      });
      adapter.handleNotification(context, 'item/completed', {
        item: { id: type, type, text: 'hello' },
      });
    }

    expect(emitted.filter(({ type }) => type.startsWith('item.'))).toEqual([]);
  });

  test('Codex normalizes file-change patch updates as tool lifecycle events', () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    adapter.handleNotification(
      { session: session('codex'), providerThreadId: 'native-thread' },
      'item/fileChange/patchUpdated',
      {
        itemId: 'change-1',
        changes: [
          { path: 'src/app.ts', diff: 'first patch' },
          { path: 'src/app.ts', diff: 'second patch' },
          { path: 'src/view.ts', diff: 'third patch' },
        ],
      },
    );

    expect(emitted).toHaveLength(1);
    expect(emitted[0]?.type).toBe('item.updated');
    expect(ProviderToolActivityPayloadSchema.parse(emitted[0]?.payload)).toMatchObject({
      toolCallId: 'change-1',
      itemType: 'file-change',
      action: 'edit',
      status: 'inProgress',
      changedFiles: ['src/app.ts', 'src/view.ts'],
      detail: 'first patch\nsecond patch\nthird patch',
    });
  });

  test('Codex preserves sleep item lifecycle events', () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = { session: session('codex'), providerThreadId: 'native-thread' };

    adapter.handleNotification(context, 'item/started', {
      item: { id: 'sleep-1', type: 'sleep', durationMs: 1_000 },
    });
    adapter.handleNotification(context, 'item/completed', {
      item: { id: 'sleep-1', type: 'sleep', durationMs: 1_000 },
    });

    const lifecycle = emitted.filter(({ type }) => type.startsWith('item.'));
    expect(lifecycle.map(({ type }) => type)).toEqual(['item.started', 'item.completed']);
    expect(lifecycle.map(({ itemId }) => itemId)).toEqual(['sleep-1', 'sleep-1']);
    expect(lifecycle.map(({ payload }) => payload.status)).toEqual(['inProgress', 'completed']);
    expect(lifecycle.every(({ payload }) => payload.data.params.item.durationMs === 1_000)).toBe(
      true,
    );
  });

  test('Codex maps runtime modes to turn-level permission overrides', () => {
    const adapter = new CodexAdapter(config('codex'));
    const overrides = (mode: ProviderSession['runtimeMode']) =>
      (adapter as any).turnPermissionOverrides(mode);

    expect(overrides('codex-default')).toMatchObject({
      approvalPolicy: 'on-request',
      sandboxPolicy: { type: 'workspaceWrite' },
    });
    expect(overrides('codex-auto-review')).toMatchObject({
      approvalPolicy: 'on-request',
      approvalsReviewer: 'auto_review',
      sandboxPolicy: { type: 'workspaceWrite' },
    });
    expect(overrides('codex-full-access')).toEqual({
      approvalPolicy: 'never',
      sandboxPolicy: { type: 'dangerFullAccess' },
    });
  });

  test('OpenCode creates pending interactions only for asked events', () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const context = {
      session: session('opencode'),
      sessionId: 'native-session',
      client: {},
      abortEvents: new AbortController(),
      pendingPermissions: new Set<string>(),
      pendingQuestions: new Set<string>(),
    };
    const handleEvent = (adapter as any).handleEvent.bind(adapter, context);

    handleEvent({
      type: 'permission.asked',
      properties: { id: 'approval-1', sessionID: 'native-session' },
    });
    expect(context.pendingPermissions.has('approval-1')).toBe(true);
    handleEvent({
      type: 'permission.replied',
      properties: {
        requestID: 'approval-1',
        sessionID: 'native-session',
        reply: 'once',
      },
    });
    expect(context.pendingPermissions.has('approval-1')).toBe(false);

    handleEvent({
      type: 'question.asked',
      properties: { id: 'question-1', sessionID: 'native-session' },
    });
    expect(context.pendingQuestions.has('question-1')).toBe(true);
    handleEvent({
      type: 'question.rejected',
      properties: { requestID: 'question-1', sessionID: 'native-session' },
    });
    expect(context.pendingQuestions.has('question-1')).toBe(false);
  });

  test('OpenCode resource discovery tolerates missing agents but propagates command failures', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    adapter.serverOwner.withServer = async (
      _signal: AbortSignal,
      operation: (server: { url: string }) => Promise<unknown>,
    ) => operation({ url: 'http://localhost' });
    let fail: 'commands' | 'agents' = 'agents';
    adapter.createClient = () => ({
      command: {
        list: async () => {
          if (fail === 'commands') throw new Error('commands unavailable');
          return { data: [{ name: 'init', description: 'Create project instructions' }] };
        },
      },
      app: {
        agents: async () => {
          if (fail === 'agents') throw new Error('agents unavailable');
          return { data: [{ name: 'plan', description: 'Plan before editing' }] };
        },
      },
    });

    await expect(
      adapter.discoverResources('/tmp/hearth-provider-test', new AbortController().signal),
    ).resolves.toEqual([
      { kind: 'command', name: 'init', description: 'Create project instructions' },
    ]);

    fail = 'commands';
    await expect(
      adapter.discoverResources('/tmp/hearth-provider-test', new AbortController().signal),
    ).rejects.toThrow('commands unavailable');
  });

  test('OpenCode distinguishes Skill commands, MCP prompts and ordinary commands', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    adapter.serverOwner.withServer = async (
      _signal: AbortSignal,
      operation: (server: { url: string }) => Promise<unknown>,
    ) => operation({ url: 'http://localhost' });
    adapter.createClient = () => ({
      command: {
        list: async () => ({
          data: [
            {
              name: 'review',
              description: 'Custom review',
              source: 'command',
              hints: ['<commit>', '[focus]'],
            },
            { name: 'beui', description: 'UI skill', source: 'skill', hints: ['<component>'] },
            { name: 'docs', description: 'MCP prompt', source: 'mcp' },
            { name: 'legacy', description: 'Older server' },
          ],
        }),
      },
      app: { agents: async () => ({ data: [] }) },
    });
    await expect(
      adapter.discoverResources('/workspace', new AbortController().signal),
    ).resolves.toEqual([
      {
        kind: 'command',
        name: 'review',
        description: 'Custom review',
        source: 'command',
        argumentHint: '<commit> [focus]',
      },
      {
        kind: 'skill',
        name: 'beui',
        description: 'UI skill',
        execution: 'native',
        invocation: 'beui',
        argumentHint: '<component>',
      },
      { kind: 'command', name: 'docs', description: 'MCP prompt', source: 'mcp' },
      { kind: 'command', name: 'legacy', description: 'Older server' },
    ]);
  });

  test('OpenCode expands only verified Skill templates and rejects unreadable bodies', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    adapter.serverOwner.withServer = async (
      _signal: AbortSignal,
      operation: (server: { url: string }) => Promise<unknown>,
    ) => operation({ url: 'http://localhost' });
    let source = 'skill';
    let template: string | undefined = 'Build the UI using beUI.';
    adapter.createClient = () => ({
      command: {
        list: async (parameters: unknown, options: unknown) => {
          expect(parameters).toEqual({ directory: '/workspace' });
          expect(options).toEqual({ throwOnError: true });
          return { data: [{ name: 'beui', source, template }] };
        },
      },
    });
    expect(
      (await adapter.resolveNativeSkill(adapter.createClient(), '/workspace', 'beui'))
        ?.instructions,
    ).toContain(template);
    source = 'command';
    expect(
      await adapter.resolveNativeSkill(adapter.createClient(), '/workspace', 'beui'),
    ).toBeUndefined();
    source = 'mcp';
    expect(
      await adapter.resolveNativeSkill(adapter.createClient(), '/workspace', 'beui'),
    ).toBeUndefined();
    source = 'skill';
    template = undefined;
    await expect(
      adapter.resolveNativeSkill(adapter.createClient(), '/workspace', 'beui'),
    ).rejects.toThrow('unreadable');
  });

  test('OpenCode catalog reads use the active session and propagate SDK errors', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    adapter.serverOwner.withServer = () => {
      throw new Error('unexpected base server');
    };
    let error = false;
    adapter.sessions.set('catalog-thread', {
      client: {
        command: {
          list: async () =>
            error
              ? { error: { message: 'catalog unavailable' } }
              : {
                  data: [
                    { name: 'review', source: 'command' },
                    { name: 'beui', source: 'skill', template: 'UI body' },
                  ],
                },
        },
      },
    });
    const catalog = await adapter.readCommandCatalog('/workspace', 'catalog-thread');
    expect(catalog.resources.map((resource: any) => [resource.name, resource.kind])).toEqual([
      ['review', 'command'],
      ['beui', 'skill'],
    ]);
    expect(catalog.templates.get('beui')).toBe('UI body');
    error = true;
    await expect(adapter.readCommandCatalog('/workspace', 'catalog-thread')).rejects.toThrow(
      'catalog unavailable',
    );
  });

  test('OpenCode turns native command rejection responses into failed events', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    let finishFailure!: (event: any) => void;
    const failed = new Promise<any>((resolve) => {
      finishFailure = resolve;
    });
    adapter.queue.push = (event: any) => {
      if (event.type === 'turn.failed') finishFailure(event);
    };
    const context = {
      session: session('opencode'),
      sessionId: 'native-session',
      sharedAgentMcp: false,
      client: {
        session: {
          command: async () => ({ error: { name: 'BadRequestError', message: 'Unknown command' } }),
        },
      },
    };
    adapter.sessions.set(context.session.threadId, context);
    await adapter.sendTurn({
      threadId: context.session.threadId,
      input: '/missing',
      command: 'missing',
    });
    const event = await failed;
    expect(event.payload.message).toContain('Unknown command');
    expect(context.session.status).toBe('ready');
    expect(context.session.activeTurnId).toBeUndefined();
  });

  test('OpenCode does not fail a replacement turn when an earlier command response arrives late', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    let reply!: (response: unknown) => void;
    const pending = new Promise((resolve) => {
      reply = resolve;
    });
    const events: any[] = [];
    adapter.queue.push = (event: any) => events.push(event);
    const context = {
      session: session('opencode'),
      sessionId: 'native-session',
      sharedAgentMcp: false,
      sendGeneration: 0,
      client: { session: { command: () => pending } },
    };
    adapter.sessions.set(context.session.threadId, context);
    const run = adapter.runCommand.bind(adapter);
    let commandResult: Promise<unknown> | undefined;
    adapter.runCommand = (input: unknown) => {
      commandResult = run(input);
      return commandResult;
    };
    await adapter.sendTurn({
      threadId: context.session.threadId,
      input: '/review inspect',
      command: 'review',
    });
    context.sendGeneration++;
    context.session.activeTurnId = TurnIdSchema.parse('replacement-command-turn');
    reply({ error: { message: 'Late rejection' } });
    await expect(commandResult!).rejects.toThrow('Late rejection');
    expect(context.session.status).toBe('running');
    expect(context.session.activeTurnId).toBe(TurnIdSchema.parse('replacement-command-turn'));
    expect(events.filter((event) => event.type === 'turn.failed')).toHaveLength(0);
  });

  test('OpenCode retains native Skill execution on a dedicated server', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    let command: any;
    adapter.sessions.set(session('opencode').threadId, {
      session: session('opencode'),
      sessionId: 'native-session',
      sharedAgentMcp: false,
      client: {
        session: {
          command: async (request: unknown) => {
            command = request;
            return { data: {} };
          },
        },
      },
    });
    await adapter.sendTurn({
      threadId: session('opencode').threadId,
      input: '/beui build page',
      command: 'beui',
    });
    expect(command.command).toBe('beui');
    expect(command.arguments).toBe('build page');
  });

  test('OpenCode does not dispatch an unreadable Skill on a shared server', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    let dispatched = false;
    adapter.sessions.set(session('opencode').threadId, {
      session: session('opencode'),
      sessionId: 'native-session',
      sharedAgentMcp: true,
      client: {
        command: { list: async () => ({ data: [{ name: 'beui', source: 'skill' }] }) },
        session: {
          command: async () => {
            dispatched = true;
            return { data: {} };
          },
          promptAsync: async () => {
            dispatched = true;
          },
        },
      },
    });
    await expect(
      adapter.sendTurn({
        threadId: session('opencode').threadId,
        input: '/beui build page',
        command: 'beui',
      }),
    ).rejects.toThrow('unreadable');
    expect(dispatched).toBe(false);
  });

  test('OpenCode auto accepts permission prompts once without creating an approval', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    const emitted: any[] = [];
    const replies: unknown[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = {
      session: { ...session('opencode'), autoAcceptPermissions: true },
      sessionId: 'native-session',
      client: {
        permission: {
          reply: async (input: unknown) => replies.push(input),
        },
      },
      abortEvents: new AbortController(),
      pendingPermissions: new Set<string>(),
      pendingQuestions: new Set<string>(),
    };

    adapter.handleEvent(context, {
      type: 'permission.asked',
      properties: { id: 'approval-1', sessionID: 'native-session' },
    });
    await Promise.resolve();

    expect(replies).toEqual([
      {
        requestID: 'approval-1',
        directory: '/tmp/hearth-provider-test',
        reply: 'once',
      },
    ]);
    expect(emitted.some(({ type }) => type === 'approval.requested')).toBe(false);
    expect(context.pendingPermissions.size).toBe(0);
  });

  test('OpenCode falls back to approval when auto accept fails', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: any) => emitted.push(event);
    const context = {
      session: { ...session('opencode'), autoAcceptPermissions: true },
      sessionId: 'native-session',
      client: {
        permission: {
          reply: async () => {
            throw new Error('reply failed');
          },
        },
      },
      abortEvents: new AbortController(),
      pendingPermissions: new Set<string>(),
      pendingQuestions: new Set<string>(),
    };
    adapter.sessions.set(threadId, context);

    adapter.handleEvent(context, {
      type: 'permission.asked',
      properties: { id: 'approval-1', sessionID: 'native-session' },
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(context.pendingPermissions.has('approval-1')).toBe(true);
    expect(emitted.some(({ type }) => type === 'approval.requested')).toBe(true);
  });

  test('Codex identifies JSON-RPC method-not-found responses for compatibility fallback', async () => {
    const client = Object.create(CodexAppServerClient.prototype) as any;
    const response = new Promise((resolve, reject) => {
      client.pending = new Map([
        [1, { timeout: setTimeout(() => undefined, 1_000), resolve, reject }],
      ]);
    });

    client.handleLine(
      JSON.stringify({
        id: 1,
        error: { code: -32601, message: 'Method not found' },
      }),
    );

    await expect(response).rejects.toMatchObject({
      code: 'CODEX_RPC_METHOD_NOT_FOUND',
      retryable: false,
    });
  });

  test('Codex close settles promptly after a spawn error has already occurred', async () => {
    const client = new CodexAppServerClient(
      '/path/that/does/not/exist/codex',
      process.cwd(),
      process.env,
    );
    await Bun.sleep(20);
    const startedAt = Date.now();

    await client.close();

    expect(Date.now() - startedAt).toBeLessThan(500);
  });

  test('Codex close settles promptly after the process has already exited', async () => {
    const client = new CodexAppServerClient('/bin/sh', process.cwd(), process.env);
    await Bun.sleep(20);
    const startedAt = Date.now();

    await client.close();

    expect(Date.now() - startedAt).toBeLessThan(500);
  });

  test('Codex closes a client when session initialization fails', async () => {
    const adapter = new CodexAdapter(config('codex'));
    let closed = 0;
    const client = {
      async request(method: string) {
        if (method === 'initialize') return {};
        throw new HearthRuntimeError('CODEX_RPC_ERROR', 'Unable to start thread.', false, 'codex');
      },
      notify() {},
      close() {
        closed += 1;
      },
    };
    (adapter as any).createClient = () => client;

    await expect(
      adapter.startSession({
        threadId,
        providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
        cwd: '/tmp/hearth-provider-test',
        runtimeMode: 'provider-default',
      }),
    ).rejects.toThrow('Unable to start thread.');
    expect(closed).toBe(1);
  });

  test('Codex bounds model pagination and preserves model option metadata', async () => {
    const adapter = new CodexAdapter(config('codex'));
    let requests = 0;
    const client = {
      async request() {
        requests += 1;
        return {
          data: [
            {
              model: `gpt-page-${requests}`,
              displayName: `GPT Page ${requests}`,
              isDefault: requests === 1,
              supportedReasoningEfforts: [{ reasoningEffort: 'high' }],
              defaultReasoningEffort: 'high',
              serviceTiers: [{ id: 'fast' }],
              description: 'A model description',
              defaultServiceTier: 'default',
            },
          ],
          nextCursor: `cursor-${requests}`,
        };
      },
    };

    const models = await (adapter as any).listModelsWithClient(client);

    expect(requests).toBe(32);
    expect(models).toHaveLength(32);
    expect(models[0]).toMatchObject({
      isDefault: true,
      reasoningEfforts: ['high'],
      defaultReasoningEffort: 'high',
      serviceTiers: ['fast'],
      description: 'A model description',
    });
  });

  test('Codex model details stop on a repeated cursor', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const requests: unknown[] = [];
    (adapter as any).withClient = async (operation: (client: unknown) => Promise<unknown>) =>
      operation({
        request: async (_method: string, params: unknown) => {
          requests.push(params);
          return { data: [{ model: `model-${requests.length}` }], nextCursor: 'repeat' };
        },
      });
    const details = (await adapter.modelDetails(true)) as { models: unknown[] };
    expect(details.models).toHaveLength(2);
    expect(requests).toEqual([
      { includeHidden: true, limit: 100 },
      { includeHidden: true, cursor: 'repeat', limit: 100 },
    ]);
  });

  test('Codex keeps model/list order even when its default row is later', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const models = await (adapter as any).listModelsWithClient({
      request: async () => ({
        data: [
          { model: 'gpt-6-luna' },
          { model: 'gpt-6-astra', isDefault: true },
          { model: 'gpt-6-sol' },
        ],
      }),
    });
    expect(models.map(({ id }: ProviderModel) => id)).toEqual([
      'gpt-6-luna',
      'gpt-6-astra',
      'gpt-6-sol',
    ]);
    expect(models[1].isDefault).toBe(true);
  });

  test('Codex does not mislabel an unrelated service tier as Fast', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const client = {
      async request() {
        return {
          data: [
            {
              model: 'gpt-current',
              displayName: 'GPT Current',
              serviceTiers: [{ id: 'priority' }],
              defaultServiceTier: null,
            },
          ],
          nextCursor: null,
        };
      },
    };

    const models = await (adapter as any).listModelsWithClient(client);

    expect(models).toEqual([
      expect.objectContaining({
        id: 'gpt-current',
        serviceTiers: [],
      }),
    ]);
  });

  test('Codex uses the native priority Fast tier and does not infer it from a model name', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const models = await (adapter as any).listModelsWithClient({
      request: async () => ({
        data: [
          {
            model: 'gpt-6-luna',
            displayName: 'GPT-6 Luna',
            serviceTiers: [{ id: 'priority', name: 'Fast' }],
            additionalSpeedTiers: ['fast'],
            supportedReasoningEfforts: [{ reasoningEffort: 'low' }, { reasoningEffort: 'max' }],
          },
          { model: 'gpt-5.6-sol', displayName: 'GPT-5.6 Sol' },
        ],
      }),
    });
    expect(models[0]).toMatchObject({
      id: 'gpt-6-luna',
      serviceTiers: ['priority'],
      reasoningEfforts: ['low', 'max'],
    });
    expect(models[1].serviceTiers).toEqual([]);
  });

  test('Codex keeps model/list order when account discovery fails and config selects another model', async () => {
    const adapter = new CodexAdapter({ ...config('codex'), binaryPath: process.execPath });
    (adapter as any).createClient = () => ({
      request: async (method: string) => {
        if (method === 'initialize') return {};
        if (method === 'account/read') throw new Error('workspace routing discovery failed');
        if (method === 'model/list')
          return {
            data: [
              { model: 'gpt-6-astra', isDefault: true },
              { model: 'gpt-6-sol' },
              { model: 'gpt-6-luna', serviceTiers: [{ id: 'priority', name: 'Fast' }] },
            ],
          };
        if (method === 'config/read') return { config: { model: 'gpt-6-luna' } };
        throw new Error(`Unexpected request: ${method}`);
      },
      notify: () => undefined,
      close: async () => undefined,
    });
    const snapshot = await adapter.probe(new AbortController().signal);
    expect(snapshot).toMatchObject({ status: 'ready', installed: true });
    expect(snapshot.models.map(({ id }) => id)).toEqual(['gpt-6-astra', 'gpt-6-sol', 'gpt-6-luna']);
    expect(snapshot.models[2]?.serviceTiers).toEqual(['priority']);
  });

  test('Claude uses resolved IDs and live effort and Fast capabilities', () => {
    const models = claudeModelsFromSdk([
      { value: 'default', resolvedModel: 'claude-opus-5-5[1m]' },
      {
        value: 'opus[1m]',
        resolvedModel: 'claude-opus-5-5[1m]',
        displayName: 'Opus',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'medium', 'high', 'xhigh', 'max'],
        supportsAdaptiveThinking: true,
        supportsFastMode: true,
      },
      {
        value: 'claude-fable-5-1[1m]',
        resolvedModel: 'claude-fable-5-1[1m]',
        displayName: 'Fable',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'medium', 'high'],
      },
      {
        value: 'sonnet',
        resolvedModel: 'claude-sonnet-5',
        displayName: 'Sonnet',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'medium', 'high'],
        supportsAdaptiveThinking: true,
      },
      {
        value: 'sonnet[1m]',
        resolvedModel: 'claude-sonnet-5[1m]',
        displayName: 'Sonnet 5 (1M context)',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'medium', 'high'],
      },
      { value: 'haiku', resolvedModel: 'claude-haiku-4-5-20251001', displayName: 'Haiku' },
      {
        value: 'custom',
        resolvedModel: 'z-ai/glm4.7',
        displayName: 'GLM 4.7',
        supportsEffort: true,
        supportedEffortLevels: ['low'],
        supportsFastMode: false,
      },
    ]);
    expect(models.map((model) => model.id)).toEqual([
      'claude-opus-5-5[1m]',
      'claude-fable-5-1[1m]',
      'claude-sonnet-5',
      'claude-sonnet-5[1m]',
      'claude-haiku-4-5-20251001',
      'z-ai/glm4.7',
    ]);
    expect(models[0]).toMatchObject({
      name: 'Opus 5.5 1M',
      isDefault: true,
      defaultReasoningEffort: 'medium',
      serviceTiers: ['fast'],
      supportsAutoReasoning: true,
    });
    expect(models[0]?.reasoningEfforts).toEqual([
      'low',
      'medium',
      'high',
      'xhigh',
      'max',
      'ultracode',
    ]);
    expect(models[1]).toMatchObject({ name: 'Fable 5.1', serviceTiers: [] });
    expect(models[2]).toMatchObject({ name: 'Sonnet 5', serviceTiers: [] });
    expect(models[3]).toMatchObject({ id: 'claude-sonnet-5[1m]', name: 'Sonnet 5 1M' });
    expect(models[4]?.name).toBe('Haiku 4.5');
    expect(models[5]?.description).toBeUndefined();
  });

  test('Claude preserves distinct standard and 1M models while resolving aliases', () => {
    const models = claudeModelsFromSdk([
      { value: 'default', resolvedModel: 'claude-opus-5-5' },
      { value: 'opus', resolvedModel: 'claude-opus-5-5', displayName: 'Opus' },
      { value: 'opus[1m]', resolvedModel: 'claude-opus-5-5[1m]', displayName: 'Opus (1M context)' },
    ]);
    expect(models).toHaveLength(2);
    expect(models[0]).toMatchObject({
      id: 'claude-opus-5-5',
      name: 'Opus 5.5',
      description: 'For long-running agentic coding and knowledge work',
      isDefault: true,
    });
    expect(models[1]).toMatchObject({
      id: 'claude-opus-5-5[1m]',
      name: 'Opus 5.5 1M',
      description: 'For long-running agentic coding and knowledge work',
    });
  });

  test('Claude preserves SDK order and gates synthetic efforts to known models', () => {
    const models = claudeModelsFromSdk([
      { value: 'default', resolvedModel: 'claude-opus-5' },
      {
        value: 'custom',
        resolvedModel: 'gateway/custom',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'xhigh'],
      },
      {
        value: 'opus',
        resolvedModel: 'claude-opus-5',
        supportsEffort: true,
        supportedEffortLevels: ['low', 'medium', 'high', 'xhigh'],
        supportsFastMode: true,
      },
      { value: 'haiku', resolvedModel: 'claude-haiku-4-5' },
    ]);
    expect(models.map(({ id }) => id)).toEqual([
      'gateway/custom',
      'claude-opus-5',
      'claude-haiku-4-5',
    ]);
    expect(models[0]?.reasoningEfforts).toEqual(['low', 'xhigh']);
    expect(models[1]).toMatchObject({
      isDefault: true,
      reasoningEfforts: ['off', 'low', 'medium', 'high', 'xhigh', 'ultracode'],
      serviceTiers: ['fast'],
    });
    expect(models[2]?.reasoningEfforts).toEqual([]);
  });

  test('Claude reports discovery failure without substituting manifest models', async () => {
    const adapter = new ClaudeAdapter({ ...config('claude'), binaryPath: process.execPath });
    (adapter as any).discoverModels = async () => {
      throw new Error('SDK model discovery failed');
    };
    const snapshot = await adapter.probe(new AbortController().signal);
    expect(snapshot).toMatchObject({
      status: 'error',
      installed: true,
      models: [],
      message: 'SDK model discovery failed',
    });
  });

  test('Pi does not substitute a fixed-effort SDK catalog after RPC failure', async () => {
    const adapter = new PiAdapter({ ...config('pi'), binaryPath: process.execPath });
    (adapter as any).discoverModelsWithRpc = async () => {
      throw new Error('Pi RPC model discovery failed');
    };
    const snapshot = await adapter.probe(new AbortController().signal);
    expect(snapshot).toMatchObject({ status: 'error', models: [] });
  });

  test('Codex maps account plans without forwarding account payload fields', () => {
    expect(
      mapCodexAuth({
        account: {
          type: 'chatgpt',
          email: 'developer@example.com',
          planType: 'prolite',
          accessToken: 'secret',
        },
        requiresOpenaiAuth: true,
      }),
    ).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'ChatGPT Pro 5x Subscription',
    });
    expect(mapCodexAuth({ account: null, requiresOpenaiAuth: true })).toEqual({
      status: 'unauthenticated',
      loginCommand: 'codex login',
    });
  });

  test('Claude maps subscription and external authentication metadata', () => {
    expect(
      mapClaudeAuth(
        {
          email: 'developer@example.com',
          subscriptionType: 'max5',
          tokenSource: 'oauth',
        },
        { status: 'authenticated', authMethod: 'claude.ai' },
      ),
    ).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'Claude Max 5x Subscription',
    });
    expect(mapClaudeAuth({ apiProvider: 'bedrock' }, { status: 'authenticated' })).toEqual({
      status: 'authenticated',
      label: 'Amazon Bedrock',
    });
  });

  test('Claude formats human-readable subscription names from the Agent SDK account payload', () => {
    // The SDK's initializationResult().account.subscriptionType reports names like
    // "Claude Pro" rather than the CLI's short codes ("pro"), and must still resolve
    // to a tier label instead of falling back to the generic "Claude Account".
    expect(
      mapClaudeAuth(
        {
          email: 'developer@example.com',
          subscriptionType: 'Claude Pro',
        },
        { status: 'authenticated', authMethod: 'claude.ai' },
      ),
    ).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'Claude Pro Subscription',
    });
    expect(
      mapClaudeAuth(
        {
          subscriptionType: 'Claude Max',
        },
        { status: 'authenticated', authMethod: 'claude.ai' },
      ),
    ).toEqual({
      status: 'authenticated',
      label: 'Claude Max Subscription',
    });
  });

  test('Claude treats CLI status as authoritative and distinguishes credential sources', () => {
    const signedOut = parseClaudeAuthStatus({
      stdout: JSON.stringify({ loggedIn: false, authMethod: 'none', apiProvider: 'firstParty' }),
      stderr: '',
      exitCode: 1,
    });
    expect(signedOut).toEqual({ status: 'unauthenticated' });
    expect(mapClaudeAuth({ tokenSource: 'ANTHROPIC_AUTH_TOKEN' }, signedOut)).toEqual({
      status: 'unauthenticated',
      loginCommand: 'claude auth login',
    });

    const tokenAuth = parseClaudeAuthStatus({
      stdout: JSON.stringify({
        loggedIn: true,
        authMethod: 'oauth_token',
        apiProvider: 'firstParty',
      }),
      stderr: '',
      exitCode: 0,
    });
    expect(mapClaudeAuth({ tokenSource: 'ANTHROPIC_AUTH_TOKEN' }, tokenAuth)).toEqual({
      status: 'authenticated',
      label: 'Claude Auth Token',
    });
    expect(
      mapClaudeAuth(
        { apiKeySource: 'ANTHROPIC_API_KEY' },
        { status: 'authenticated', authMethod: 'api-key' },
      ),
    ).toEqual({
      status: 'authenticated',
      label: 'Anthropic API Key',
    });
  });

  test('Claude reads account metadata from structured CLI status', () => {
    const evidence = parseClaudeAuthStatus({
      stdout: JSON.stringify({
        loggedIn: true,
        authMethod: 'claude.ai',
        apiProvider: 'firstParty',
        account: { email: 'developer@example.com', subscriptionType: 'pro' },
      }),
      stderr: '',
      exitCode: 0,
    });
    expect(mapClaudeAuth(undefined, evidence)).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'Claude Pro Subscription',
    });
    expect(parseClaudeAuthStatus({ stdout: 'not-json', stderr: '', exitCode: 1 })).toEqual({
      status: 'unknown',
    });
  });

  test('OpenCode uses structured connection state only to filter usable models', async () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const models = await (adapter as any).readModels({
      provider: {
        async list() {
          return {
            data: {
              all: [
                {
                  id: 'anthropic',
                  name: 'Anthropic',
                  models: {
                    sonnet: {
                      name: 'Sonnet',
                      family: 'Claude',
                      variants: { high: {}, disabled: { disabled: true } },
                    },
                  },
                },
                { id: 'openai', models: { gpt: { name: 'GPT' } } },
              ],
              connected: ['anthropic'],
            },
          };
        },
      },
    });

    expect(models).toEqual([
      expect.objectContaining({
        id: 'anthropic/sonnet',
        description: 'Anthropic - Claude',
        variantOptions: ['high'],
      }),
    ]);
  });

  test('OpenCode sorts models and effort variants by name and effort', async () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const models = await (adapter as any).readModels({
      provider: {
        list: async () => ({
          data: {
            all: [
              {
                id: 'openai',
                name: 'OpenAI',
                models: {
                  z: {
                    name: 'Zulu',
                    limit: { context: 128_000 },
                    variants: { high: {}, low: {}, max: {}, medium: {} },
                  },
                  a: { name: 'Alpha' },
                },
              },
            ],
            connected: ['openai'],
          },
        }),
      },
    });
    expect(models.map((model: ProviderModel) => model.name)).toEqual(['Alpha', 'Zulu']);
    expect(models[0].description).toBe('OpenAI');
    expect(models[1].variantOptions).toEqual(['low', 'medium', 'high', 'max']);
    expect(models[1].contextWindowTokens).toBe(128_000);
  });

  test('OpenCode sends an explicit variant and omits it for the default', async () => {
    const adapter = new OpenCodeAdapter(config('opencode')) as any;
    const requests: Array<Record<string, unknown>> = [];
    adapter.sessions.set(threadId, {
      session: session('opencode'),
      sessionId: 'native-session',
      client: {
        session: {
          promptAsync: async (request: Record<string, unknown>) => {
            requests.push(request);
          },
        },
      },
    });
    await adapter.sendTurn({
      threadId,
      input: 'hello',
      modelSelection: {
        instanceId: ProviderInstanceIdSchema.parse('opencode'),
        model: 'anthropic/sonnet',
        options: { variant: 'high' },
      },
    });
    expect(requests[0]?.variant).toBe('high');
    await adapter.sendTurn({
      threadId,
      input: 'hello',
      modelSelection: {
        instanceId: ProviderInstanceIdSchema.parse('opencode'),
        model: 'anthropic/sonnet',
      },
    });
    expect(requests[1]).not.toHaveProperty('variant');
  });

  test('Claude applies acceptForSession suggestions only to the active session', async () => {
    const adapter = new ClaudeAdapter(config('claude'));
    const approvals = new Map<string, (value: unknown) => void>();
    (adapter as any).sessions.set(threadId, { session: session('claude') });

    const resultPromise = (adapter as any).handlePermission(
      threadId,
      'Bash',
      { command: 'bun test' },
      {
        signal: new AbortController().signal,
        toolUseID: 'tool-1',
        suggestions: [
          {
            type: 'addRules',
            rules: [{ toolName: 'Bash', ruleContent: 'bun test' }],
            behavior: 'allow',
            destination: 'projectSettings',
          },
        ],
      },
      approvals,
      new Map(),
    );
    const resolve = approvals.values().next().value;
    expect(resolve).toBeFunction();
    resolve('acceptForSession');

    expect(await resultPromise).toEqual({
      behavior: 'allow',
      updatedInput: { command: 'bun test' },
      updatedPermissions: [
        {
          type: 'addRules',
          rules: [{ toolName: 'Bash', ruleContent: 'bun test' }],
          behavior: 'allow',
          destination: 'session',
        },
      ],
    });
  });

  test('Pi maps RPC state to the configured default model and thinking effort', () => {
    const adapter = new PiAdapter(config('pi'));
    const models = (adapter as any).parseRpcModels(
      {
        data: {
          models: [
            {
              provider: 'anthropic',
              id: 'claude-sonnet',
              name: 'Claude Sonnet',
              reasoning: true,
              contextWindow: 200_000,
            },
          ],
        },
      },
      {
        data: {
          model: { provider: 'anthropic', id: 'claude-sonnet' },
          thinkingLevel: 'high',
        },
      },
    );

    expect(models).toEqual([
      expect.objectContaining({
        id: 'anthropic/claude-sonnet',
        isDefault: true,
        defaultReasoningEffort: 'high',
        reasoningEfforts: ['off', 'minimal', 'low', 'medium', 'high'],
        contextWindowTokens: 200_000,
      }),
    ]);
  });

  test('Pi preserves RPC model order and excludes unavailable thinking levels', () => {
    const adapter = new PiAdapter(config('pi'));
    const models = (adapter as any).parseRpcModels(
      {
        data: {
          models: [
            {
              provider: 'anthropic',
              id: 'z',
              name: 'Zulu',
              reasoning: true,
              thinkingLevelMap: { off: null, xhigh: 'xhigh', max: null },
            },
            { provider: 'anthropic', id: 'a', name: 'Alpha', reasoning: false },
          ],
        },
      },
      undefined,
    );
    expect(models.map((model: ProviderModel) => model.name)).toEqual(['Zulu', 'Alpha']);
    expect(models[0].reasoningEfforts).toEqual(['minimal', 'low', 'medium', 'high', 'xhigh']);
  });

  test('Pi retains CLI models without a bundled catalog intersection', () => {
    const adapter = new PiAdapter(config('pi')) as any;
    const models = adapter.parseRpcModels({
      data: {
        models: [
          { provider: 'deepseek', id: 'deepseek-flash' },
          { provider: 'deepseek', id: 'deepseek-v4-pro' },
        ],
      },
    });
    expect(models.map((model: ProviderModel) => model.id)).toEqual([
      'deepseek/deepseek-flash',
      'deepseek/deepseek-v4-pro',
    ]);
  });

  test('Pi remains available without account authentication', async () => {
    const adapter = new PiAdapter({ ...config('pi'), binaryPath: process.execPath });
    (adapter as any).discoverModels = async () => [];

    const snapshot = await adapter.probe(new AbortController().signal);

    expect(snapshot).toMatchObject({
      status: 'ready',
      installed: true,
      auth: { status: 'not_required' },
      message: 'Pi is available, but no models are configured.',
    });
  });
});

test('Codex preserves structured approval decisions and retires answered requests', async () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  const replies: unknown[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const amendment = { acceptWithExecpolicyAmendment: { execpolicy_amendment: ['rg', '--files'] } };
  const context = {
    session: session('codex'),
    pending: new Map(),
    client: { respond: (...args: unknown[]) => replies.push(args) },
  };
  adapter.sessions.set(threadId, context);
  adapter.handleServerRequest(context, 10, 'item/commandExecution/requestApproval', {
    command: 'rg --files',
    availableDecisions: ['accept', amendment, 'cancel'],
  });
  await adapter.respondApproval({
    threadId,
    requestId: emitted[0].requestId,
    decision: 'option:1',
  });
  expect(replies).toEqual([[10, { decision: amendment }]]);
  expect(context.pending.size).toBe(0);
  expect(emitted.at(-1).type).toBe('approval.resolved');
});

test('Codex elicitation preserves scalar types and cancels unsupported nested forms', async () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  const replies: unknown[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: session('codex'),
    pending: new Map(),
    client: { respond: (...args: unknown[]) => replies.push(args) },
  };
  adapter.sessions.set(threadId, context);
  adapter.handleServerRequest(context, 11, 'mcpServer/elicitation/request', {
    mode: 'form',
    requestedSchema: {
      type: 'object',
      required: ['count'],
      properties: { count: { type: 'integer' }, enabled: { type: 'boolean' } },
    },
  });
  await adapter.respondUserInput({
    threadId,
    requestId: emitted[0].requestId,
    answers: { count: ['3'], enabled: ['false'] },
  });
  expect(replies[0]).toEqual([11, { action: 'accept', content: { count: 3, enabled: false } }]);
  adapter.handleServerRequest(context, 12, 'mcpServer/elicitation/request', {
    requestedSchema: { properties: { nested: { type: 'object' } } },
  });
  expect(replies[1]).toEqual([12, { action: 'cancel' }]);
  expect(context.pending.size).toBe(0);
  expect(emitted.at(-1).type).toBe('runtime.warning');
});

test('Codex native user input forwards skipped questions as empty answer lists', async () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  const replies: unknown[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: session('codex'),
    pending: new Map(),
    client: { respond: (...args: unknown[]) => replies.push(args) },
  };
  adapter.sessions.set(threadId, context);
  adapter.handleServerRequest(context, 14, 'item/tool/requestUserInput', {
    itemId: 'question-item',
    questions: [{ id: 'q', question: 'Choose' }],
  });

  await adapter.respondUserInput({
    threadId,
    requestId: emitted[0].requestId,
    answers: { q: [] },
  });

  expect(replies).toEqual([[14, { answers: { q: { answers: [] } } }]]);
  expect(emitted.at(-1)).toMatchObject({
    type: 'userInput.resolved',
    payload: { answers: { q: [] } },
  });
});

test('Codex elicitation exposes and returns supported persistent approval scopes', async () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  const replies: unknown[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: session('codex'),
    pending: new Map(),
    client: { respond: (...args: unknown[]) => replies.push(args) },
  };
  adapter.sessions.set(threadId, context);

  adapter.handleServerRequest(context, 13, 'mcpServer/elicitation/request', {
    mode: 'form',
    _meta: { persist: ['session', 'always'] },
    requestedSchema: { type: 'object', properties: {} },
  });
  expect(emitted[0].payload.options).toEqual([
    'accept',
    'acceptForSession',
    'acceptAlways',
    'decline',
    'cancel',
  ]);
  await adapter.respondApproval({
    threadId,
    requestId: emitted[0].requestId,
    decision: 'acceptForSession',
  });
  expect(replies[0]).toEqual([
    13,
    { action: 'accept', content: {}, _meta: { persist: 'session' } },
  ]);

  adapter.handleServerRequest(context, 14, 'mcpServer/elicitation/request', {
    mode: 'form',
    _meta: { persist: 'always' },
    requestedSchema: { type: 'object', properties: {} },
  });
  expect(emitted[2].payload.options).toEqual(['accept', 'acceptAlways', 'decline', 'cancel']);
  await adapter.respondApproval({
    threadId,
    requestId: emitted[2].requestId,
    decision: 'acceptAlways',
  });
  expect(replies[1]).toEqual([14, { action: 'accept', content: {}, _meta: { persist: 'always' } }]);
});

test('Codex final text and native plans remain separate from tool calls', () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = { session: session('codex'), pending: new Map() };
  adapter.handleNotification(context, 'item/completed', {
    item: { id: 'answer', type: 'agentMessage', text: 'Complete answer', phase: 'final_answer' },
  });
  adapter.handleNotification(context, 'item/completed', {
    item: { id: 'plan', type: 'plan', text: '# Proposed work' },
  });
  expect(emitted.map((event) => event.type)).toEqual(['content.completed', 'plan.completed']);
  expect(emitted[0].payload).toMatchObject({
    delta: 'Complete answer',
    blockId: 'answer',
    phase: 'final_answer',
  });
});

test('Codex does not register the root thread as a child agent', () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('codex'), activeTurnId: 'turn' },
    providerThreadId: 'native-root',
    pending: new Map(),
    childAgentThreads: new Map([['native-child', { parentAgentId: null }]]),
    compactionItemIds: new Set(),
    manualCompaction: false,
  };

  adapter.handleNotification(context, 'item/completed', {
    threadId: 'native-child',
    item: {
      id: 'parent-interaction',
      type: 'subAgentActivity',
      kind: 'interacted',
      agentThreadId: 'native-root',
    },
  });

  expect([...context.childAgentThreads.keys()]).toEqual(['native-child']);
  expect(emitted.filter((event) => event.type.startsWith('agent.'))).toEqual([]);
});

test('Codex keeps children running when only the collaboration command has completed', () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('codex'), activeTurnId: 'turn' },
    providerThreadId: 'native-root',
    pending: new Map(),
    childAgentThreads: new Map(),
    compactionItemIds: new Set(),
    manualCompaction: false,
  };

  adapter.handleNotification(context, 'item/completed', {
    threadId: 'native-root',
    item: {
      id: 'spawn-child',
      type: 'collabAgentToolCall',
      status: 'completed',
      receiverThreadIds: ['native-child'],
      agentsStates: { 'native-child': { status: 'running' } },
    },
  });
  adapter.handleNotification(context, 'item/completed', {
    threadId: 'native-root',
    item: {
      id: 'wait-child',
      type: 'collabAgentToolCall',
      status: 'completed',
      receiverThreadIds: ['native-child'],
      agentsStates: { 'native-child': { status: 'completed' } },
    },
  });
  adapter.handleNotification(context, 'item/completed', {
    threadId: 'native-root',
    item: {
      id: 'late-send',
      type: 'collabAgentToolCall',
      status: 'completed',
      receiverThreadIds: ['native-child'],
      agentsStates: { 'native-child': { status: 'running' } },
    },
  });

  expect(
    emitted.filter((event) => event.type.startsWith('agent.')).map((event) => event.type),
  ).toEqual(['agent.started', 'agent.completed']);
});

test('OpenCode exposes only the current Chat managed Agent tools on a shared server', async () => {
  const adapter = new OpenCodeAdapter({
    ...config('opencode'),
    serverUrl: 'http://127.0.0.1:4096',
  }) as any;
  const firstThreadId = ThreadIdSchema.parse('opencode-first');
  const secondThreadId = ThreadIdSchema.parse('opencode-second');
  const requests = new Map<string, any>();
  const makeContext = (id: typeof firstThreadId, name: string) => ({
    session: { ...session('opencode'), threadId: id },
    sessionId: `native-${id}`,
    agentMcpName: name,
    sharedAgentMcp: true,
    client: {
      session: { promptAsync: async (request: unknown) => requests.set(id, request) },
    },
  });
  adapter.agentMcpNames.add('hearth-agents-opencode-first');
  adapter.agentMcpNames.add('hearth-agents-opencode-second');
  adapter.sessions.set(firstThreadId, makeContext(firstThreadId, 'hearth-agents-opencode-first'));
  adapter.sessions.set(
    secondThreadId,
    makeContext(secondThreadId, 'hearth-agents-opencode-second'),
  );

  await Promise.all([
    adapter.sendTurn({ threadId: firstThreadId, input: 'first' }),
    adapter.sendTurn({ threadId: secondThreadId, input: 'second' }),
  ]);

  expect(requests.get(firstThreadId).tools).toMatchObject({
    'hearth-agents-opencode-first_create_agent': true,
    'hearth-agents-opencode-second_create_agent': false,
  });
  expect(requests.get(secondThreadId).tools).toMatchObject({
    'hearth-agents-opencode-first_create_agent': false,
    'hearth-agents-opencode-second_create_agent': true,
  });
});

test('OpenCode registers a Chat endpoint with the current SDK request shape', async () => {
  const registrations: unknown[] = [];
  const adapter = new OpenCodeAdapter(
    { ...config('opencode'), serverUrl: 'http://127.0.0.1:4096' },
    undefined,
    30_000,
    async () => 'http://127.0.0.1:5000/mcp/token',
  ) as any;
  adapter.createClient = () => ({
    mcp: {
      add: async (request: unknown) => {
        registrations.push(request);
        return { data: {} };
      },
      disconnect: async () => ({ data: true }),
    },
    session: {
      create: async () => ({ data: { id: 'native-session' } }),
      abort: async () => ({ data: true }),
    },
    event: {
      subscribe: async () => ({
        stream: (async function* () {
          await Promise.resolve();
        })(),
      }),
    },
  });

  await adapter.startSession({
    threadId,
    providerInstanceId: ProviderInstanceIdSchema.parse('opencode'),
    cwd: '/tmp/hearth-provider-test',
    runtimeMode: 'provider-default',
  });

  expect(registrations).toEqual([
    {
      directory: '/tmp/hearth-provider-test',
      name: 'hearth-agents-thread-1',
      config: {
        type: 'remote',
        url: 'http://127.0.0.1:5000/mcp/token',
        enabled: true,
        oauth: false,
      },
    },
  ]);
  await adapter.stopSession(threadId);
});

test('OpenCode disconnects a Chat managed Agent endpoint when its Session stops', async () => {
  const adapter = new OpenCodeAdapter(config('opencode')) as any;
  const disconnected: string[] = [];
  let releasedImmediately = false;
  const agentMcpName = 'hearth-agents-thread-1';
  adapter.agentMcpNames.add(agentMcpName);
  adapter.sessions.set(threadId, {
    session: session('opencode'),
    sessionId: 'native',
    agentMcpName,
    sharedAgentMcp: false,
    abortEvents: new AbortController(),
    client: {
      session: { abort: async () => undefined },
      mcp: {
        disconnect: async ({ name }: { name: string }) => {
          disconnected.push(name);
        },
      },
    },
    releaseServer: async (immediate?: boolean) => {
      releasedImmediately = immediate === true;
    },
  });

  await adapter.stopSession(threadId);

  expect(disconnected).toEqual([agentMcpName]);
  expect(adapter.agentMcpNames.has(agentMcpName)).toBeFalse();
  expect(releasedImmediately).toBeTrue();
});

test('OpenCode retains failed interaction submissions for retry', async () => {
  const adapter = new OpenCodeAdapter(config('opencode')) as any;
  let fail = true;
  const reply = async () => {
    if (fail) throw new Error('Connection unavailable');
  };
  const context = {
    session: session('opencode'),
    pendingPermissions: new Set(['permission']),
    pendingQuestions: new Set(['question']),
    client: { permission: { reply }, question: { reply } },
  };
  adapter.sessions.set(threadId, context);
  await expect(
    adapter.respondPermission({ threadId, requestId: 'permission', decision: 'accept' }),
  ).rejects.toThrow('Connection unavailable');
  await expect(
    adapter.respondQuestion({ threadId, requestId: 'question', answers: { q: ['Answer'] } }),
  ).rejects.toThrow('Connection unavailable');
  expect(context.pendingPermissions.has('permission')).toBe(true);
  expect(context.pendingQuestions.has('question')).toBe(true);
  fail = false;
  await adapter.respondPermission({ threadId, requestId: 'permission', decision: 'accept' });
  await adapter.respondQuestion({ threadId, requestId: 'question', answers: { q: ['Answer'] } });
  expect(context.pendingPermissions.size).toBe(0);
  expect(context.pendingQuestions.size).toBe(0);
});

test('Provider adapters normalize context usage before emitting runtime events', async () => {
  const codex = new CodexAdapter(config('codex')) as any;
  const codexEvents: any[] = [];
  codex.queue.push = (event: unknown) => codexEvents.push(event);
  codex.handleNotification(
    { session: { ...session('codex'), activeTurnId: 'turn' }, pending: new Map() },
    'thread/tokenUsage/updated',
    {
      tokenUsage: {
        last: { total_tokens: 120 },
        total: { total_tokens: 800 },
        model_context_window: 1_000,
      },
    },
  );
  expect(codexEvents.at(-1)).toMatchObject({
    type: 'codex.usage.updated',
    payload: {
      usedTokens: 120,
      maxTokens: 1_000,
      totalProcessedTokens: 800,
      compactsAutomatically: true,
    },
  });

  const claude = new ClaudeAdapter(config('claude')) as any;
  const claudeEvents: any[] = [];
  claude.queue.push = (event: unknown) => claudeEvents.push(event);
  const claudeContext = {
    session: { ...session('claude'), activeTurnId: 'turn' },
    queryRuntime: { getContextUsage: async () => ({ totalTokens: 240, maxTokens: 2_000 }) },
    activeTools: new Map(),
    pendingApprovals: new Map(),
    pendingUserInputs: new Map(),
  };
  await claude.handleMessage(claudeContext, { type: 'result', is_error: false });
  expect(claudeEvents.map((event) => event.type).slice(-2)).toEqual([
    'claude.usage.updated',
    'turn.completed',
  ]);
  expect(claudeEvents.at(-2).payload).toEqual({ usedTokens: 240, maxTokens: 2_000 });

  const opencode = new OpenCodeAdapter(config('opencode')) as any;
  const openCodeEvents: any[] = [];
  opencode.queue.push = (event: unknown) => openCodeEvents.push(event);
  opencode.modelContextWindows.set('openai/model', 4_000);
  opencode.handleEvent(
    {
      session: { ...session('opencode'), activeTurnId: 'turn' },
      sessionId: 'native',
      pendingPermissions: new Set(),
      pendingQuestions: new Set(),
    },
    {
      type: 'message.updated',
      properties: {
        sessionID: 'native',
        info: {
          role: 'assistant',
          providerID: 'openai',
          modelID: 'model',
          tokens: { input: 10, output: 4, reasoning: 2, cache: { read: 3, write: 1 } },
        },
      },
    },
  );
  expect(openCodeEvents.find((event) => event.type === 'thread.metadata.updated')?.payload).toEqual(
    {
      modelId: 'openai/model',
    },
  );
  expect(openCodeEvents.find((event) => event.type === 'opencode.usage.updated')?.payload).toEqual({
    usedTokens: 20,
    maxTokens: 4_000,
  });

  const pi = new PiAdapter(config('pi')) as any;
  const piEvents: any[] = [];
  pi.queue.push = (event: unknown) => piEvents.push(event);
  pi.handleEvent(
    {
      session: { ...session('pi'), activeTurnId: 'turn' },
      cliSession: {
        sessionId: 'native',
        getSessionStats: () => ({ contextUsage: { tokens: 300, contextWindow: 8_000 } }),
      },
      usagePollGeneration: 0,
    },
    { type: 'agent_settled' },
  );
  await Promise.resolve();
  expect(piEvents.map((event) => event.type)).toEqual(['turn.completed', 'pi.usage.updated']);
  expect(piEvents[1].payload).toEqual({ usedTokens: 300, maxTokens: 8_000 });
});

test('OpenCode context usage includes generated and cached tokens with a total fallback', () => {
  expect(
    projectOpenCodeContextUsage(
      { tokens: { input: 5, output: 3, reasoning: 2, cache: { read: 7, write: 1 } } },
      100,
    ),
  ).toEqual({ usedTokens: 18, maxTokens: 100 });
  expect(projectOpenCodeContextUsage({ tokens: { total: 23 } })).toEqual({ usedTokens: 23 });
});

test('Claude reconciles parent and child content independently and resets native identities between Turns', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'turn-first' },
    activeTools: new Map([['child-1', { toolName: 'Agent' }]]),
  };
  for (const parent of [undefined, 'child-1']) {
    for (const frame of [
      { type: 'stream_event', event: { type: 'message_start', message: { id: 'msg_shared' } } },
      {
        type: 'assistant',
        uuid: 'empty',
        message: { id: 'msg_shared', content: [{ type: 'thinking', thinking: '' }] },
      },
      {
        type: 'stream_event',
        event: {
          type: 'content_block_delta',
          index: 1,
          delta: { type: 'text_delta', text: 'Answer' },
        },
      },
      { type: 'stream_event', event: { type: 'content_block_stop', index: 1 } },
      {
        type: 'assistant',
        uuid: 'text',
        message: { id: 'msg_shared', content: [{ type: 'text', text: 'Answer' }] },
      },
    ])
      await adapter.handleMessage(context, { ...frame, parent_tool_use_id: parent });
  }
  const content = emitted.filter((event) => event.type.startsWith('content.'));
  expect(content.map((event) => [event.agentId, event.type, event.payload.blockId])).toEqual([
    [undefined, 'content.delta', 'msg_shared:1'],
    [undefined, 'content.completed', 'msg_shared:1'],
    ['child-1', 'content.delta', 'msg_shared:1'],
    ['child-1', 'content.completed', 'msg_shared:1'],
  ]);
  context.session.activeTurnId = 'turn-second';
  await adapter.handleMessage(context, {
    type: 'assistant',
    uuid: 'text',
    message: { id: 'msg_shared', content: [{ type: 'text', text: 'Answer' }] },
  });
  expect(emitted.at(-1)).toMatchObject({
    type: 'content.completed',
    turnId: 'turn-second',
    payload: { delta: 'Answer', stream: 'assistant' },
  });
});

test('Claude keeps snapshot-only text and tool order for both parent and child timelines', async () => {
  for (const parent of [undefined, 'child']) {
    const adapter = new ClaudeAdapter(config('claude')) as any;
    const emitted: any[] = [];
    adapter.queue.push = (event: unknown) => emitted.push(event);
    await adapter.handleMessage(
      {
        session: { ...session('claude'), activeTurnId: 'turn-1' },
        activeTools: new Map([['child', { toolName: 'Agent' }]]),
      },
      {
        type: 'assistant',
        parent_tool_use_id: parent,
        uuid: 'snapshot',
        message: {
          id: 'msg_order',
          content: [
            { type: 'text', text: 'Before' },
            { type: 'tool_use', id: 'tool-1', name: 'Read', input: { file_path: 'file.ts' } },
            { type: 'text', text: 'After' },
          ],
        },
      },
    );
    expect(
      emitted
        .filter((event) => event.type === 'content.completed' || event.type === 'item.started')
        .map((event) => event.payload.delta ?? event.payload.toolCallId),
    ).toEqual(['Before', 'tool-1', 'After']);
  }
});

test('Codex retains background command ownership after completion and across the next Turn', () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context: any = {
    session: { ...session('codex'), activeTurnId: 'turn-old' },
    providerThreadId: 'native-thread',
    providerTurnId: 'native-old',
  };
  const command = {
    id: 'background-command',
    type: 'commandExecution',
    command: 'dev-server',
    status: 'inProgress',
  };
  const frame = { threadId: 'native-thread', turnId: 'native-old', item: command };
  adapter.handleNotification(context, 'item/started', frame);
  adapter.handleNotification(context, 'turn/completed', {
    threadId: 'native-thread',
    turn: { id: 'native-old', status: 'completed' },
  });
  adapter.handleNotification(context, 'item/completed', {
    ...frame,
    item: { ...command, status: 'completed', exitCode: 0 },
  });
  expect(emitted.at(-1)).toMatchObject({ type: 'item.completed', turnId: 'turn-old' });
  context.session.activeTurnId = 'turn-new';
  context.session.status = 'running';
  context.providerTurnId = 'native-new';
  adapter.handleNotification(context, 'item/commandExecution/outputDelta', {
    threadId: 'native-thread',
    itemId: command.id,
    delta: 'late output',
  });
  expect(emitted.at(-1)).toMatchObject({ type: 'item.updated', turnId: 'turn-old' });
  adapter.handleNotification(context, 'item/completed', {
    ...frame,
    item: { ...command, status: 'completed', exitCode: 0 },
  });
  expect(emitted.at(-1)).toMatchObject({ type: 'item.completed', turnId: 'turn-old' });
  const count = emitted.length;
  adapter.handleNotification(context, 'turn/completed', {
    threadId: 'native-thread',
    turn: { id: 'native-old', status: 'completed' },
  });
  expect(emitted).toHaveLength(count);
  expect(context.session).toMatchObject({ activeTurnId: 'turn-new', status: 'running' });
  expect(context.providerTurnId).toBe('native-new');
});

test('OpenCode releases its server lease when asynchronous client loading fails', async () => {
  const adapter = new OpenCodeAdapter(config('opencode')) as any;
  const releases: boolean[] = [];
  adapter.serverOwner.acquire = async () => ({
    server: { url: 'http://localhost:4096' },
    release: async (immediate: boolean) => {
      releases.push(immediate);
    },
  });
  adapter.createClient = async () => {
    throw new Error('SDK unavailable');
  };
  await expect(
    adapter.startSession({
      threadId,
      providerInstanceId: config('opencode').instanceId,
      cwd: '/workspace',
      runtimeMode: 'provider-default',
    }),
  ).rejects.toThrow('SDK unavailable');
  expect(releases).toEqual([true]);
  expect(adapter.sessions.size).toBe(0);
  await adapter.dispose();
});

test('Codex retains cleanup ownership while refusing to reuse a closing client', async () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  let closing = false;
  let attempts = 0;
  let created = 0;
  const oldClient = {
    get isReady() {
      return !closing;
    },
    async close() {
      closing = true;
      attempts++;
      if (attempts < 3) throw new Error('Injected cleanup failure');
    },
  };
  adapter.sessions.set(threadId, {
    session: {
      ...session('codex'),
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    },
    client: oldClient,
  });
  adapter.createClient = () => {
    created++;
    return {
      isReady: true,
      request: async (method: string, params: any) =>
        method === 'initialize' ? {} : { thread: { id: params.threadId } },
      notify() {},
      onNotification() {},
      onServerRequest() {},
      onExit() {},
    };
  };
  await expect(adapter.stopSession(threadId)).rejects.toThrow('Injected cleanup failure');
  expect(adapter.hasSession(threadId)).toBe(true);
  expect(adapter.isSessionReady(threadId)).toBe(false);
  await expect(
    adapter.recoverSession({
      session: {
        ...session('codex'),
        resumeCursor: { provider: 'codex', threadId: 'native-thread' },
      },
    }),
  ).rejects.toThrow('Injected cleanup failure');
  expect(created).toBe(0);
  await adapter.recoverSession({
    session: {
      ...session('codex'),
      resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    },
  });
  expect(attempts).toBe(3);
  expect(created).toBe(1);
  expect(adapter.isSessionReady(threadId)).toBe(true);
});

for (const operation of ['probe', 'discoverSkills'] as const) {
  for (const finalCleanupFails of [false, true]) {
    test(`Codex ${operation} handles abort-time close failure when final cleanup ${finalCleanupFails ? 'fails' : 'succeeds'}`, async () => {
      const adapter = new CodexAdapter({ ...config('codex'), binaryPath: process.execPath }) as any;
      const controller = new AbortController();
      let initialized!: () => void;
      const started = new Promise<void>((resolve) => {
        initialized = resolve;
      });
      let finish!: () => void;
      const blocked = new Promise<void>((resolve) => {
        finish = resolve;
      });
      let closeCalls = 0;
      adapter.createClient = () => ({
        async close() {
          closeCalls++;
          if (closeCalls === 1 || finalCleanupFails) throw new Error('Injected cleanup failure');
        },
      });
      adapter.initialize = async () => {
        initialized();
        await blocked;
        throw new Error('Cancelled initialization');
      };
      const result = (
        operation === 'probe'
          ? adapter.probe(controller.signal)
          : adapter.discoverSkills(controller.signal, { cwd: '/tmp', forceReload: false })
      ).catch((error: unknown) => error);
      await started;
      try {
        controller.abort();
        // Allow an ignored rejection to surface before finally performs its cleanup retry.
        await new Promise<void>((resolve) => setImmediate(resolve));
        expect(closeCalls).toBe(1);
      } finally {
        finish();
      }
      const outcome = await result;
      expect(closeCalls).toBe(2);
      if (operation === 'probe') {
        expect(outcome).toMatchObject({ status: 'incompatible', installed: true });
        expect(outcome.message).toBe(
          finalCleanupFails ? 'Injected cleanup failure' : 'Cancelled initialization',
        );
      } else {
        expect(outcome).toBeInstanceOf(Error);
        expect(outcome.message).toBe(
          finalCleanupFails ? 'Injected cleanup failure' : 'Cancelled initialization',
        );
      }
    });
  }
}

test('Codex web tools retain search inputs and results through event normalization', () => {
  const adapter = new CodexAdapter(config('codex')) as any;
  const emitted: any[] = [];
  adapter.queue.push = (event: unknown) => emitted.push(event);
  const context = {
    session: { ...session('codex'), activeTurnId: 'web-turn' },
    providerThreadId: 'native-thread',
  };
  adapter.handleNotification(context, 'item/started', {
    item: { id: 'web-1', type: 'webSearch', query: '', action: { type: 'other' } },
  });
  adapter.handleNotification(context, 'item/completed', {
    item: {
      id: 'web-1',
      type: 'webSearch',
      query: 'hearth docs',
      action: { type: 'search', query: 'hearth docs' },
      results: [{ title: 'Docs', url: 'https://example.com', snippet: 'Documentation' }],
    },
  });
  const tools = emitted.filter((event) => event.payload.toolName === 'webSearch');
  expect(tools).toHaveLength(2);
  expect(tools[0].payload.webSearch).toEqual({ operation: 'unknown', queries: [], results: [] });
  expect(tools[0].payload.toolCallId).toBe(tools[1].payload.toolCallId);
  expect(ProviderToolActivityPayloadSchema.parse(tools[1].payload).webSearch).toEqual({
    operation: 'search',
    queries: ['hearth docs'],
    results: [{ title: 'Docs', url: 'https://example.com', snippet: 'Documentation' }],
  });
});

test('Claude emits checklist changes only after matching successful tool results', async () => {
  const adapter = new ClaudeAdapter(config('claude')) as any;
  const events: any[] = [];
  adapter.queue.push = (event: unknown) => events.push(event);
  const context = {
    session: { ...session('claude'), activeTurnId: 'todo-turn' },
    activeTools: new Map(),
  };
  const call = {
    type: 'assistant',
    message: {
      content: [
        { type: 'tool_use', id: 'create-1', name: 'TaskCreate', input: { subject: 'Inspect' } },
      ],
    },
  };
  await adapter.handleMessage(context, call);
  expect(events.some((event) => event.type === 'claude.todo.updated')).toBe(false);
  const result = {
    type: 'user',
    message: {
      content: [{ type: 'tool_result', tool_use_id: 'create-1', content: 'Task created' }],
    },
    tool_use_result: { task: { id: '42', subject: 'Inspect' } },
  };
  await adapter.handleMessage(context, result);
  await adapter.handleMessage(context, result);
  expect(events.filter((event) => event.type === 'claude.todo.updated')).toEqual([
    expect.objectContaining({
      turnId: 'todo-turn',
      payload: {
        sourceToolCallId: 'create-1',
        update: { operation: 'upsert', step: { id: '42', title: 'Inspect', status: 'pending' } },
      },
    }),
  ]);
  await adapter.handleMessage(context, { ...call, parent_tool_use_id: 'child' });
  await adapter.handleMessage(context, { ...result, parent_tool_use_id: 'child' });
  expect(events.filter((event) => event.type === 'claude.todo.updated')).toHaveLength(1);
});

for (const operation of ['start', 'resume', 'fork'] as const) {
  test(`Codex enables the native plan tool on thread ${operation}`, async () => {
    const adapter = new CodexAdapter(config('codex')) as any;
    const requests: Array<{ method: string; params: any }> = [];
    adapter.createClient = () => ({
      isReady: true,
      async request(method: string, params: any) {
        requests.push({ method, params });
        return method === 'initialize' ? {} : { thread: { id: 'native-plan-thread' } };
      },
      notify() {},
      onNotification() {},
      onServerRequest() {},
      onExit() {},
      async close() {},
    });
    try {
      await adapter.openSession(
        {
          threadId,
          providerInstanceId: config('codex').instanceId,
          cwd: '/workspace',
          runtimeMode: 'provider-default',
        },
        operation === 'resume' ? 'native-plan-thread' : undefined,
        operation === 'fork' ? { threadId: 'source-thread' } : undefined,
      );
      expect(requests.find(({ method }) => method === `thread/${operation}`)?.params).toMatchObject(
        {
          config: { 'tools.update_plan.enabled': true },
          approvalPolicy: 'on-request',
          sandbox: 'workspace-write',
        },
      );
    } finally {
      await adapter.dispose();
    }
  });
}
