import { describe, expect, test } from 'bun:test';
import { ProviderInstanceIdSchema, ThreadIdSchema, TurnIdSchema, type ProviderSession } from '@hearth/contracts';
import { SessionManager } from './session-manager';

const providerInstanceId = ProviderInstanceIdSchema.parse('codex');
const threadId = ThreadIdSchema.parse('thread-1');
const turnId = TurnIdSchema.parse('turn-1');

function session(status: ProviderSession['status'] = 'ready'): ProviderSession {
  return {
    threadId, providerInstanceId, provider: 'codex', status, cwd: '/workspace', runtimeMode: 'approval-required',
    resumeCursor: { provider: 'codex', threadId: 'native-thread' },
    createdAt: '2026-01-01T00:00:00.000Z', updatedAt: '2026-01-01T00:00:00.000Z',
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
      saveSession: (value: ProviderSession) => { stored = value; },
    };
    const manager = new SessionManager({ get: () => adapter } as never, storage as never, {} as never);

    await manager.sendTurn({ threadId, input: 'first' });
    expect(stored.activeTurnId).toBe(turnId);
    expect(manager.sendTurn({ threadId, input: 'second' })).rejects.toMatchObject({ code: 'TURN_ALREADY_ACTIVE' });
  });

  test('keeps a failed recovery explicit and does not create a replacement session', async () => {
    let stored = { ...session('running'), activeTurnId: turnId };
    const published: unknown[] = [];
    const adapter = { recoverSession: () => Promise.reject(new Error('native session missing')) };
    const storage = {
      listRecoverableSessions: () => [stored],
      saveTurn: () => undefined,
      saveSession: (value: ProviderSession) => { stored = value as typeof stored; },
    };
    const manager = new SessionManager(
      { get: () => adapter } as never,
      storage as never,
      { publish: (event: unknown) => published.push(event) } as never,
    );

    await manager.recoverAll();
    expect(stored.status).toBe('recoveryFailed');
    expect(stored.activeTurnId).toBeUndefined();
    expect(stored.lastError).toBe('native session missing');
    expect(published).toHaveLength(1);
  });

  test('cleans up only idle non-running sessions', async () => {
    const idle = session('ready');
    const running = { ...session('running'), threadId: ThreadIdSchema.parse('thread-running'), activeTurnId: turnId };
    const stopped: string[] = [];
    const sessions = new Map([[idle.threadId, idle], [running.threadId, running]]);
    const adapter = { stopSession: (id: string) => { stopped.push(id); return Promise.resolve(); } };
    const storage = {
      listSessions: () => [...sessions.values()],
      getSession: (id: string) => sessions.get(id as typeof idle.threadId),
      saveSession: (value: ProviderSession) => sessions.set(value.threadId, value),
    };
    const manager = new SessionManager({ get: () => adapter } as never, storage as never, {} as never);

    expect(await manager.cleanupIdle(30 * 60 * 1000, Date.parse('2026-01-01T01:00:00.000Z'))).toBe(1);
    expect(stopped).toEqual([idle.threadId]);
    expect(sessions.get(idle.threadId)?.status).toBe('stopped');
    expect(sessions.get(running.threadId)?.status).toBe('running');
  });
});
