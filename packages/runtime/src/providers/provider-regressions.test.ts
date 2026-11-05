import { type ProviderInstanceConfig, type ProviderSession } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { randomUUID } from 'node:crypto';
import { loadClaudeSdk } from './sdk-loader';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderInstanceIdSchema,
  ProviderInstanceConfigSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from '@hearth/contracts';

import { ClaudeAdapter } from './claude';

import { CodexAdapter } from './codex';

import { OpenCodeAdapter } from './opencode';
import { PiAdapter } from './pi';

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
  test('missing Pi offers installation, while an installed Pi with failed discovery remains installed', async () => {
    const missing = new PiAdapter({
      ...config('pi'),
      binaryPath: join(tmpdir(), `missing-pi-${randomUUID()}`),
    });
    const absent = await missing.probe(AbortSignal.timeout(5000));
    expect(absent.installed).toBe(false);
    expect(absent.status).toBe('unavailable');
    const broken = new PiAdapter({ ...config('pi'), binaryPath: process.execPath });
    (broken as any).discoverModels = async () => {
      throw new Error('bridge unavailable');
    };
    const installed = await broken.probe(AbortSignal.timeout(5000));
    expect(installed.installed).toBe(true);
    expect(installed.status).toBe('error');
    expect(installed.version).toBeTruthy();
    expect(installed.message).toContain('bridge unavailable');
  });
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
    if (!resolve) throw new Error('The active session did not receive its approval request');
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
