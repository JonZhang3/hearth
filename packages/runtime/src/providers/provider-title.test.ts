import { expect, test } from 'bun:test';

import { OpenCodeAdapter } from './opencode.ts';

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
