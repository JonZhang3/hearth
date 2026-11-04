import { type ProviderRuntimeEvent } from '@hearth/contracts';
import { type RuntimeProjectionState } from './reducer';
import { describe, expect, test } from 'bun:test';
import { ProviderInstanceIdSchema, ThreadIdSchema, TurnIdSchema } from '@hearth/contracts';
import { applyRuntimeEvent } from './reducer';

const threadId = ThreadIdSchema.parse('thread-1');
const turnId = TurnIdSchema.parse('turn-1');
const initial: RuntimeProjectionState = {
  thread: {
    id: threadId,
    providerInstanceId: 'codex',
    provider: 'codex',
    cwd: '/workspace',
    runtimeMode: 'codex-full-access',
    status: 'ready',
    lastEventSequence: 0,
    createdAt: '2026-01-01T00:00:00.000Z',
    updatedAt: '2026-01-01T00:00:00.000Z',
  },
  turns: new Map(),
};

function event(type: ProviderRuntimeEvent['type'], currentTurnId = turnId): ProviderRuntimeEvent {
  return {
    eventId: `${type}-id`,
    type,
    createdAt: '2026-01-01T00:00:01.000Z',
    provider: 'codex',
    providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
    threadId,
    turnId: currentTurnId,
    payload: {},
  };
}

describe('runtime reducer', () => {
  test('enforces one active turn and completes it', () => {
    const running = applyRuntimeEvent(initial, 1, event('turn.started'));
    expect(running.thread.activeTurnId).toBe(turnId);
    expect(() =>
      applyRuntimeEvent(running, 2, event('turn.started', TurnIdSchema.parse('turn-2'))),
    ).toThrow();
    const completed = applyRuntimeEvent(running, 2, event('turn.completed'));
    expect(completed.thread.status).toBe('ready');
    expect(completed.thread.activeTurnId).toBeUndefined();
  });

  test('ignores duplicate and late sequences', () => {
    const running = applyRuntimeEvent(initial, 2, event('turn.started'));
    expect(applyRuntimeEvent(running, 2, event('turn.failed'))).toBe(running);
    expect(applyRuntimeEvent(running, 1, event('turn.failed'))).toBe(running);
  });

  test('marks explicit recovery failures without dropping the projection', () => {
    const failed = applyRuntimeEvent(initial, 1, {
      ...event('thread.recovery.failed'),
      turnId: undefined,
      payload: { message: 'missing transcript' },
    });
    expect(failed.thread.status).toBe('recoveryFailed');
    expect(failed.thread.lastError).toBe('missing transcript');
  });
});
