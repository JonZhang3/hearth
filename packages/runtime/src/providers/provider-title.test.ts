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
