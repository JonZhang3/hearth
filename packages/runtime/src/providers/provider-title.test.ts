import { expect, test } from 'bun:test';
import { ProviderSessionSchema } from '@hearth/contracts';
import { CodexAdapter } from './codex/index.ts';
import { OpenCodeAdapter } from './opencode.ts';
import { PiAdapter } from './pi.ts';

function session(provider: 'codex' | 'opencode' | 'pi') {
  const date = new Date(0).toISOString();
  return ProviderSessionSchema.parse({
    threadId: 'thread',
    providerInstanceId: provider,
    provider,
    status: 'ready',
    cwd: '/workspace',
    runtimeMode: 'provider-default',
    createdAt: date,
    updatedAt: date,
    resumeCursor:
      provider === 'codex'
        ? { provider, threadId: 'native' }
        : provider === 'pi'
          ? { provider, sessionId: 'native', sessionFile: '/session.jsonl' }
          : { provider, sessionId: 'native' },
  });
}

test.each([false, true])(
  'Codex title operations use metadata RPCs only (resident: %s)',
  async (resident) => {
    const calls: any[] = [];
    let closed = 0;
    const client = {
      request: async (method: string, params: unknown) => {
        calls.push({ method, params });
        return { thread: { name: 'Generated' } };
      },
      notify() {},
      close: async () => {
        closed++;
      },
    };
    const adapter = Object.assign(Object.create(CodexAdapter.prototype), {
      sessions: new Map(resident ? [['thread', { client }]] : []),
      createClient: () => client,
    });
    const s = session('codex');
    expect(await adapter.readSessionTitle(s)).toBe('Generated');
    await adapter.renameSession(s, 'Chosen');
    expect(calls.filter((call) => call.method !== 'initialize')).toEqual([
      { method: 'thread/read', params: { threadId: 'native' } },
      { method: 'thread/name/set', params: { threadId: 'native', name: 'Chosen' } },
    ]);
    expect(closed).toBe(resident ? 0 : 2);
  },
);

test('OpenCode reads and renames with the original directory and releases management leases', async () => {
  const calls: unknown[] = [];
  let released = 0;
  const adapter = Object.assign(Object.create(OpenCodeAdapter.prototype), {
    serverOwner: {
      acquire: async () => ({
        server: { url: 'http://localhost' },
        release: async () => {
          released++;
        },
      }),
    },
    createClient: async () => ({
      session: {
        get: async (params: unknown) => {
          calls.push(params);
          return { data: { title: 'Generated' } };
        },
        update: async (params: unknown) => {
          calls.push(params);
          return { data: {} };
        },
      },
    }),
  });
  expect(await adapter.readSessionTitle(session('opencode'))).toBe('Generated');
  await adapter.renameSession(session('opencode'), 'Chosen');
  expect(calls).toEqual([
    { sessionID: 'native', directory: '/workspace' },
    { sessionID: 'native', directory: '/workspace', title: 'Chosen' },
  ]);
  expect(released).toBe(2);
});

test('Pi uses its resident RPC and defers a dormant session with an external writer', async () => {
  const calls: unknown[] = [];
  const adapter = Object.assign(Object.create(PiAdapter.prototype), {
    sessions: new Map([
      [
        'thread',
        {
          cliSession: {
            rpc: {
              request: async (command: string, args?: unknown) => {
                calls.push([command, args]);
                return { sessionName: 'Generated' };
              },
            },
          },
        },
      ],
    ]),
    inspectSessionAccess: async () => ({ status: 'occupied' }),
  });
  expect(await adapter.readSessionTitle(session('pi'))).toBe('Generated');
  await adapter.renameSession(session('pi'), 'Chosen');
  expect(calls).toEqual([
    ['get_state', undefined],
    ['set_session_name', { name: 'Chosen' }],
  ]);
  adapter.sessions.clear();
  await expect(adapter.renameSession(session('pi'), 'Deferred')).rejects.toThrow('external writer');
});

test('Codex helper uses an isolated ephemeral tool-free thread and closes its connection', async () => {
  const { generateCodexTitle } = await import('./codex/title-generation.ts');
  const calls: Array<{ method: string; params: any }> = [];
  let notify!: (method: string, params: unknown) => void;
  let closed = 0;
  const client = {
    onNotification(handler: typeof notify) {
      notify = handler;
    },
    onExit() {},
    onServerRequest() {},
    notify() {},
    async request(method: string, params: any) {
      calls.push({ method, params });
      if (method === 'config/read')
        return { config: { mcp_servers: { external: { enabled: true } } } };
      if (method === 'thread/start')
        return { thread: { id: 'helper' }, sandbox: { type: 'readOnly' } };
      if (method === 'turn/start') {
        notify('item/completed', {
          threadId: 'unrelated',
          item: { type: 'agentMessage', text: 'Wrong' },
        });
        notify('item/completed', {
          threadId: 'helper',
          item: { type: 'agentMessage', text: 'Fix login' },
        });
        notify('turn/completed', { threadId: 'helper', turn: { status: 'completed' } });
      }
      return {};
    },
    async close() {
      closed++;
    },
  };
  const result = await generateCodexTitle(client as never, {
    cwd: '/isolated',
    selection: { instanceId: 'codex' as never, model: 'small' },
    prompt: 'Summarize',
    signal: new AbortController().signal,
  });
  expect(result).toBe('Fix login');
  const start = calls.find((call) => call.method === 'thread/start')!.params;
  expect(start.ephemeral).toBe(true);
  expect(start.config.mcp_servers.external.enabled).toBe(false);
  expect(start.config['features.shell_tool']).toBe(false);
  expect(start.dynamicTools).toEqual([]);
  expect(calls.some((call) => call.method === 'thread/resume')).toBe(false);
  expect(closed).toBe(1);
});

test('Codex helper refuses an effective writable sandbox and releases its connection', async () => {
  const { generateCodexTitle } = await import('./codex/title-generation.ts');
  let closed = false;
  const client = {
    onNotification() {},
    onExit() {},
    onServerRequest() {},
    notify() {},
    async request(method: string) {
      if (method === 'config/read') return { config: {} };
      if (method === 'thread/start')
        return { thread: { id: 'helper' }, sandbox: { type: 'workspaceWrite' } };
      if (method === 'turn/start') throw new Error('must not prompt');
      return {};
    },
    async close() {
      closed = true;
    },
  };
  await expect(
    generateCodexTitle(client as never, {
      cwd: '/isolated',
      selection: { instanceId: 'codex' as never, model: 'small' },
      prompt: 'Summarize',
      signal: new AbortController().signal,
    }),
  ).rejects.toThrow('read-only');
  expect(closed).toBe(true);
});

test('OpenCode title helper deletes its tool-denied session and releases the lease', async () => {
  const calls: any[] = [];
  let released = false;
  const adapter = Object.assign(Object.create(OpenCodeAdapter.prototype), {
    serverOwner: {
      acquire: async () => ({
        server: { url: 'http://localhost' },
        release: async () => {
          released = true;
        },
      }),
    },
    createClient: async () => ({
      tool: { ids: async () => ({ data: ['bash', 'read', 'external_mcp'] }) },
      session: {
        create: async (params: any) => {
          calls.push(['create', params]);
          return { data: { id: 'helper' } };
        },
        prompt: async (params: any) => {
          calls.push(['prompt', params]);
          return { data: { parts: [{ type: 'text', text: 'Generated' }] } };
        },
        delete: async (params: any) => {
          calls.push(['delete', params]);
        },
      },
    }),
  });
  expect(
    await adapter.generateTitle({
      cwd: '/isolated',
      selection: { instanceId: 'opencode', model: 'openai/small' },
      prompt: 'Summarize',
      signal: new AbortController().signal,
    }),
  ).toBe('Generated');
  expect(calls[0][1].permission).toEqual([{ permission: '*', pattern: '*', action: 'deny' }]);
  expect(calls[1][1].tools).toEqual({ bash: false, read: false, external_mcp: false });
  expect(calls[2]).toEqual(['delete', { sessionID: 'helper', directory: '/isolated' }]);
  expect(released).toBe(true);
});

test('Codex title timeout closes a waiting auxiliary turn', async () => {
  const { generateCodexTitle } = await import('./codex/title-generation.ts');
  let closed = 0;
  const client = {
    onNotification() {},
    onExit() {},
    onServerRequest() {},
    notify() {},
    async request(method: string) {
      if (method === 'config/read') return { config: {} };
      if (method === 'thread/start')
        return { thread: { id: 'helper' }, sandbox: { type: 'readOnly' } };
      return {};
    },
    async close() {
      closed++;
    },
  };
  await expect(
    generateCodexTitle(client as never, {
      cwd: '/isolated',
      selection: { instanceId: 'codex' as never, model: 'small' },
      prompt: 'Summarize',
      signal: AbortSignal.timeout(10),
    }),
  ).rejects.toThrow('cancelled');
  expect(closed).toBeGreaterThan(0);
});

test('OpenCode title failure still deletes the helper and releases its lease', async () => {
  let deleted = false;
  let released = false;
  const adapter = Object.assign(Object.create(OpenCodeAdapter.prototype), {
    serverOwner: {
      acquire: async () => ({
        server: { url: 'http://localhost' },
        release: async () => {
          released = true;
        },
      }),
    },
    createClient: async () => ({
      tool: { ids: async () => ({ data: [] }) },
      session: {
        create: async () => ({ data: { id: 'helper' } }),
        prompt: async () => {
          throw new Error('offline');
        },
        delete: async () => {
          deleted = true;
        },
      },
    }),
  });
  await expect(
    adapter.generateTitle({
      cwd: '/isolated',
      selection: { instanceId: 'opencode', model: 'openai/small' },
      prompt: 'Summarize',
      signal: new AbortController().signal,
    }),
  ).rejects.toThrow('offline');
  expect(deleted && released).toBe(true);
});
