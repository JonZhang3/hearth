import { expect, test } from 'bun:test';
import { ProviderSessionSchema } from '@hearth/contracts';
import { CodexAdapter } from './providers/codex';
import { OpenCodeAdapter } from './providers/opencode';

/** Creates an existing native identity; archive operations must never start a new conversation. */
function session(provider: 'codex' | 'opencode') {
  return ProviderSessionSchema.parse({
    threadId: 'archive-provider-thread',
    providerInstanceId: provider,
    provider,
    status: 'stopped',
    cwd: '/workspace',
    runtimeMode: 'approval-required',
    resumeCursor:
      provider === 'codex'
        ? { provider, threadId: 'native-thread' }
        : { provider, sessionId: 'native-session' },
    createdAt: new Date(0).toISOString(),
    updatedAt: new Date(0).toISOString(),
  });
}

test('Codex archive and restore use management RPCs and always close their client', async () => {
  const requests: unknown[] = [];
  let closed = 0;
  const adapter = {
    sessions: new Map(),
    createClient: () => ({
      request: async (method: string, params: unknown) => {
        requests.push([method, params]);
      },
      close: async () => {
        closed += 1;
      },
    }),
    initialize: async () => undefined,
  };
  await CodexAdapter.prototype.setSessionArchived.call(adapter as never, session('codex'), true);
  await CodexAdapter.prototype.setSessionArchived.call(adapter as never, session('codex'), false);
  expect(requests).toEqual([
    ['thread/archive', { threadId: 'native-thread' }],
    ['thread/unarchive', { threadId: 'native-thread' }],
  ]);
  expect(closed).toBe(2);
});

test('Codex propagates native failure while releasing its management process', async () => {
  let closed = false;
  const adapter = {
    sessions: new Map(),
    createClient: () => ({
      request: async () => {
        throw new Error('archive refused');
      },
      close: async () => {
        closed = true;
      },
    }),
    initialize: async () => undefined,
  };
  await expect(
    CodexAdapter.prototype.setSessionArchived.call(adapter as never, session('codex'), true),
  ).rejects.toThrow('archive refused');
  expect(closed).toBeTrue();
});

test('OpenCode updates archive metadata and releases its shared server lease', async () => {
  const updates: Array<{ sessionID: string; time: { archived: number } }> = [];
  let released = 0;
  const adapter = {
    serverOwner: {
      acquire: async () => ({
        server: { url: 'http://local.invalid' },
        release: async () => {
          released += 1;
        },
      }),
    },
    createClient: () => ({
      session: {
        update: async (input: (typeof updates)[number]) => {
          updates.push(input);
          return { data: {} };
        },
      },
    }),
  };
  await OpenCodeAdapter.prototype.setSessionArchived.call(
    adapter as never,
    session('opencode'),
    true,
  );
  await OpenCodeAdapter.prototype.setSessionArchived.call(
    adapter as never,
    session('opencode'),
    false,
  );
  expect(updates[0]?.sessionID).toBe('native-session');
  expect(updates[0]!.time.archived).toBeGreaterThan(0);
  expect(updates[1]?.time.archived).toBe(0);
  expect(released).toBe(2);
});
