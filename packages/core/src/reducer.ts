import type { ProviderRuntimeEvent, ProviderSessionStatus, TurnId } from '@hearth/contracts';
import type { ThreadState, TurnState } from './model';

export interface RuntimeProjectionState {
  readonly thread: ThreadState;
  readonly turns: ReadonlyMap<TurnId, TurnState>;
}

/** Applies one ordered runtime event while ignoring duplicates and late events. */
export function applyRuntimeEvent(
  state: RuntimeProjectionState,
  sequence: number,
  event: ProviderRuntimeEvent,
): RuntimeProjectionState {
  if (sequence <= state.thread.lastEventSequence || event.threadId !== state.thread.id)
    return state;

  const turns = new Map(state.turns);
  let status: ProviderSessionStatus = state.thread.status;
  let activeTurnId = state.thread.activeTurnId;
  let lastError = state.thread.lastError;

  if (event.type === 'session.state.changed') {
    const next = event.payload.status;
    if (typeof next === 'string') status = next as ProviderSessionStatus;
  } else if (event.type === 'thread.recovery.failed') {
    status = 'recoveryFailed';
    lastError =
      typeof event.payload.message === 'string' ? event.payload.message : 'Recovery failed';
    activeTurnId = undefined;
  } else if (event.type === 'turn.started' && event.turnId) {
    if (activeTurnId && activeTurnId !== event.turnId) {
      throw new Error(`Thread ${state.thread.id} already has active turn ${activeTurnId}.`);
    }
    activeTurnId = event.turnId;
    status = 'running';
    turns.set(event.turnId, {
      id: event.turnId,
      threadId: state.thread.id,
      status: 'running',
      createdAt: event.createdAt,
      updatedAt: event.createdAt,
    });
  } else if (
    (event.type === 'turn.completed' ||
      event.type === 'turn.interrupted' ||
      event.type === 'turn.failed') &&
    event.turnId
  ) {
    const turnStatus =
      event.type === 'turn.completed'
        ? 'completed'
        : event.type === 'turn.interrupted'
          ? 'interrupted'
          : 'failed';
    const previous = turns.get(event.turnId);
    turns.set(event.turnId, {
      id: event.turnId,
      threadId: state.thread.id,
      status: turnStatus,
      createdAt: previous?.createdAt ?? event.createdAt,
      updatedAt: event.createdAt,
    });
    if (activeTurnId === event.turnId) activeTurnId = undefined;
    status =
      turnStatus === 'failed' ? 'error' : turnStatus === 'interrupted' ? 'interrupted' : 'ready';
    if (turnStatus === 'failed' && typeof event.payload.message === 'string')
      lastError = event.payload.message;
  }

  return {
    thread: {
      ...state.thread,
      status,
      activeTurnId,
      lastError,
      lastEventSequence: sequence,
      updatedAt: event.createdAt,
    },
    turns,
  };
}
