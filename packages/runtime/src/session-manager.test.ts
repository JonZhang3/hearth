import { describe, expect, test } from 'bun:test';
import {
  ProviderInstanceIdSchema,
  ThreadIdSchema,
  TurnIdSchema,
  type ProviderSession,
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
      { get: () => adapter } as never,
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

  test('recovers a stopped session with the current Chat configuration', async () => {
    let stored = session('stopped');
    const adapter = {
      hasSession: () => false,
      recoverSession: ({ session: candidate }: { session: ProviderSession }) =>
        Promise.resolve({ ...candidate, status: 'ready' as const }),
    };
    const storage = {
      getSession: () => stored,
      saveSession: (value: ProviderSession) => {
        stored = value;
      },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      { publish: () => undefined } as never,
    );

    const recovered = await manager.ensureReady({
      threadId,
      providerInstanceId,
      cwd: '/current-workspace',
      runtimeMode: 'codex-full-access',
      modelSelection: { instanceId: providerInstanceId, model: 'gpt-5.6' },
    });
    expect(recovered.status).toBe('ready');
    expect(recovered.cwd).toBe('/current-workspace');
    expect(recovered.runtimeMode).toBe('codex-full-access');
    expect(recovered.modelSelection?.model).toBe('gpt-5.6');
  });

  test('prepares persisted sessions without acquiring their native writers', async () => {
    let stored = { ...session('running'), activeTurnId: turnId };
    let recoveries = 0;
    const adapter = {
      recoverSession: async () => {
        recoveries += 1;
        return stored;
      },
    };
    const savedTurns: string[] = [];
    const storage = {
      listRecoverableSessions: () => [stored],
      saveTurn: (_threadId: string, _turnId: string, status: string) => {
        savedTurns.push(status);
      },
      saveSession: (value: ProviderSession) => {
        stored = value as typeof stored;
      },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      {} as never,
    );

    await manager.prepareForStartup();

    expect(recoveries).toBe(0);
    expect(savedTurns).toEqual(['interrupted']);
    expect(stored).toMatchObject({ status: 'interrupted', activeTurnId: undefined });
  });

  test('cleans up only idle non-running sessions', async () => {
    const idle = session('ready');
    const running = {
      ...session('running'),
      threadId: ThreadIdSchema.parse('thread-running'),
      activeTurnId: turnId,
    };
    const stopped: string[] = [];
    const sessions = new Map([
      [idle.threadId, idle],
      [running.threadId, running],
    ]);
    const adapter = {
      stopSession: (id: string) => {
        stopped.push(id);
        return Promise.resolve();
      },
    };
    const storage = {
      listSessions: () => [...sessions.values()],
      getSession: (id: string) => sessions.get(id as typeof idle.threadId),
      saveSession: (value: ProviderSession) => sessions.set(value.threadId, value),
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      {} as never,
    );

    expect(await manager.cleanupIdle(30 * 60 * 1000, Date.parse('2026-01-01T01:00:00.000Z'))).toBe(
      1,
    );
    expect(stopped).toEqual([idle.threadId]);
    expect(sessions.get(idle.threadId)?.status).toBe('stopped');
    expect(sessions.get(running.threadId)?.status).toBe('running');
  });
});
