import { type ChildProcess } from 'node:child_process';
import { type ProviderSession } from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import {
  ProviderInstanceIdSchema,
  ProviderAccountIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
} from '@hearth/contracts';
import { SessionManager } from './session-manager';

const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
const threadId = ThreadIdSchema.parse('thread-1');
const turnId = TurnIdSchema.parse('turn-1');

function session(status: ProviderSession['status'] = 'ready'): ProviderSession {
  return {
    threadId,
    providerInstanceId,
    provider: 'codex',
    status,
    cwd: '/workspace',
    runtimeMode: 'provider-default',
    resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    createdAt: '2026-01-01T00:00:00.000Z',
    updatedAt: '2026-01-01T00:00:00.000Z',
  };
}

describe('session manager invariants', () => {
  test('pins the selected Provider account when a session starts', async () => {
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    let stored: ProviderSession | undefined;
    const requestedAccounts: Array<typeof accountId | null | undefined> = [];
    const adapter = {
      startSession: () => Promise.resolve(session()),
      sendTurn: () => Promise.resolve({ threadId, turnId }),
    };
    const manager = new SessionManager(
      {
        activeAccountId: () => accountId,
        get: (_instanceId: unknown, requested?: typeof accountId | null) => {
          requestedAccounts.push(requested);
          return adapter;
        },
      } as never,
      {
        getSession: () => stored,
        getTurnStatus: () => undefined,
        saveSession: (value: ProviderSession) => {
          stored = value;
        },
      } as never,
      {} as never,
    );

    await manager.start({
      threadId,
      providerInstanceId,
      cwd: '/workspace',
      runtimeMode: 'provider-default',
    });
    expect(stored?.providerAccountId).toBe(accountId);
    await manager.sendTurn({ threadId, input: 'continue' });
    expect(requestedAccounts).toEqual([accountId, accountId]);
  });

  test('rejects a second turn while one is active', async () => {
    let stored = session();
    const adapter = {
      startSession: () => Promise.resolve(stored),
      sendTurn: () => Promise.resolve({ threadId, turnId, resumeCursor: stored.resumeCursor }),
    };
    const storage = {
      getSession: () => stored,
      getTurnStatus: () => undefined,
      saveSession: (value: ProviderSession) => {
        stored = value;
      },
    };
    const manager = new SessionManager(
      { get: () => adapter, findAdapter: () => adapter } as never,
      storage as never,
      {} as never,
    );

    await manager.sendTurn({ threadId, input: 'first', runtimeMode: 'codex-full-access' });
    expect(stored.activeTurnId).toBe(turnId);
    expect(stored.runtimeMode).toBe('codex-full-access');
    expect(manager.sendTurn({ threadId, input: 'second' })).rejects.toMatchObject({
      code: 'TURN_ALREADY_ACTIVE',
    });
  });

  test('does not restore running state after a turn settles before sendTurn returns', async () => {
    let stored = session();
    let turnStatus: string | undefined;
    const adapter = {
      sendTurn: async () => {
        turnStatus = 'completed';
        stored = {
          ...stored,
          status: 'ready',
          activeTurnId: undefined,
          updatedAt: '2026-01-01T00:00:01.000Z',
        };
        return { threadId, turnId, resumeCursor: stored.resumeCursor };
      },
    };
    const storage = {
      getSession: () => stored,
      getTurnStatus: () => turnStatus,
      saveSession: (value: ProviderSession) => {
        stored = value;
      },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      {} as never,
    );

    await manager.sendTurn({ threadId, input: 'fast response' });
    expect(stored.status).toBe('ready');
    expect(stored.activeTurnId).toBeUndefined();
  });

  test('keeps a failed recovery explicit and does not create a replacement session', async () => {
    let stored = { ...session('running'), activeTurnId: turnId };
    const published: unknown[] = [];
    const adapter = { recoverSession: () => Promise.reject(new Error('native session missing')) };
    const storage = {
      listRecoverableSessions: () => [stored],
      saveTurn: () => undefined,
      saveSession: (value: ProviderSession) => {
        stored = value as typeof stored;
      },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      { publish: (event: unknown) => published.push(event) } as never,
    );

    const results = await manager.recoverAll();
    expect(stored.status).toBe('recoveryFailed');
    expect(stored.activeTurnId).toBeUndefined();
    expect(stored.lastError).toBe('native session missing');
    expect(published).toHaveLength(1);
    expect(results).toEqual([{ threadId, status: 'failed', interruptedTurnId: turnId }]);
  });

  test('rejects reuse of a session whose bound account was removed', async () => {
    const removedAccountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const stored = { ...session('interrupted'), providerAccountId: removedAccountId };
    const manager = new SessionManager(
      {
        findAdapter: () => undefined,
        get: () => {
          throw new Error('removed account adapter must not be resolved');
        },
      } as never,
      { getSession: () => stored } as never,
      {} as never,
    );

    await expect(
      manager.ensureReady({
        threadId,
        providerInstanceId,
        cwd: '/workspace',
        runtimeMode: 'provider-default',
      }),
    ).rejects.toMatchObject({ code: 'PROVIDER_ACCOUNT_REMOVED' });
  });
});

test('idle cleanup exits a resident process and recovery retains the native session identity', async () => {
  let stored: ProviderSession | undefined;
  let child: ChildProcess | undefined;
  const launch = async () => {
    child = spawn(process.execPath, ['-e', 'console.log("ready"); setInterval(() => {}, 1000)'], {
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    await once(child.stdout!, 'data');
  };
  const adapter = {
    hasSession: () => Boolean(child && child.exitCode === null && !child.killed),
    startSession: async () => {
      await launch();
      return session();
    },
    stopSession: async () => {
      const exiting = child!;
      const exited = once(exiting, 'exit');
      exiting.kill('SIGTERM');
      await exited;
    },
    recoverSession: async ({ session: previous }: { session: ProviderSession }) => {
      expect(previous.resumeCursor).toEqual(session().resumeCursor);
      await launch();
      return { ...previous, status: 'ready' };
    },
  };
  const manager = new SessionManager(
    { get: () => adapter } as never,
    {
      getSession: () => stored,
      saveSession: (value: ProviderSession) => {
        stored = value;
      },
    } as never,
    {} as never,
  );
  const input = {
    threadId,
    providerInstanceId,
    cwd: '/tmp',
    runtimeMode: 'provider-default' as const,
  };
  try {
    await manager.start(input);
    const firstPid = child!.pid;
    expect(
      await manager.cleanupIdle(30 * 60_000, Date.parse(session().updatedAt) + 31 * 60_000),
    ).toBe(1);
    expect(child!.signalCode).toBe('SIGTERM');
    await manager.ensureReady(input);
    expect(child!.pid).not.toBe(firstPid);
    expect(stored?.resumeCursor).toEqual(session().resumeCursor);
  } finally {
    if (adapter.hasSession()) await manager.stop(threadId);
  }
});

for (const operation of ['start', 'sendTurn'] as const) {
  test(`local removal during ${operation} does not recreate Provider session state`, async () => {
    let exists = true;
    let writes = 0;
    const adapter = {
      startSession: async () => {
        exists = false;
        return session();
      },
      sendTurn: async () => {
        exists = false;
        return { threadId, turnId };
      },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      {
        getChatThread: () => (exists ? {} : undefined),
        getSession: () => (operation === 'sendTurn' && exists ? session() : undefined),
        saveSession: () => {
          writes++;
        },
      } as never,
      {} as never,
    );
    if (operation === 'start')
      await manager.start({
        threadId,
        providerInstanceId,
        cwd: '/workspace',
        runtimeMode: 'provider-default',
      });
    else await manager.sendTurn({ threadId, input: 'continue' });
    expect(writes).toBe(0);
  });
}

test('removed sessions retain cleanup ownership without recreating deleted storage rows', async () => {
  let alive = true;
  let attempts = 0;
  const adapter = {
    hasSession: () => alive,
    stopSession: async () => {
      attempts++;
      if (attempts === 1) throw new Error('Transient shutdown failure');
      alive = false;
    },
  };
  const manager = new SessionManager(
    { get: () => adapter, findAdapter: () => adapter } as never,
    {
      getSession: () => undefined,
      saveSession: () => {
        throw new Error('Deleted session must not be recreated');
      },
    } as never,
    {} as never,
  );
  await expect(manager.releaseRemoved(session())).rejects.toThrow('Transient shutdown failure');
  expect(manager.isRemoved(threadId)).toBe(true);
  expect(manager.residentSessions()).toHaveLength(1);
  expect(manager.cleanupRetryAt(threadId)).toBeDefined();
  await manager.stop(threadId);
  expect(manager.isRemoved(threadId)).toBe(false);
  expect(manager.residentSessions()).toHaveLength(0);
  expect(attempts).toBe(2);
});
