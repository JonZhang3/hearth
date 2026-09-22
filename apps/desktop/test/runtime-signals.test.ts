import { describe, expect, test } from 'bun:test';

import { registerRuntimeSignalHandlers } from '../src/runtime-signals';

/** Captures registered signal listeners without mutating the test process signal state. */
function createSignalTarget() {
  const listeners: Partial<Record<'SIGINT' | 'SIGTERM', () => void>> = {};
  const exitCodes: number[] = [];
  return {
    listeners,
    exitCodes,
    target: {
      on(signal: 'SIGINT', listener: () => void) {
        listeners[signal] = listener;
      },
      once(signal: 'SIGTERM', listener: () => void) {
        listeners[signal] = listener;
      },
      exit(code: number) {
        exitCodes.push(code);
      },
    },
  };
}

describe('Runtime signal ownership', () => {
  test('keeps Runtime available when the development terminal broadcasts SIGINT', async () => {
    const signal = createSignalTarget();
    let shutdownCount = 0;
    registerRuntimeSignalHandlers(signal.target, async () => {
      shutdownCount += 1;
    });

    signal.listeners.SIGINT?.();
    await Promise.resolve();

    expect(shutdownCount).toBe(0);
    expect(signal.exitCodes).toEqual([]);
  });

  test('shuts Runtime down gracefully when Main sends SIGTERM', async () => {
    const signal = createSignalTarget();
    let shutdownCount = 0;
    registerRuntimeSignalHandlers(signal.target, async () => {
      shutdownCount += 1;
    });

    signal.listeners.SIGTERM?.();
    await new Promise<void>((resolve) => setImmediate(resolve));

    expect(shutdownCount).toBe(1);
    expect(signal.exitCodes).toEqual([0]);
  });
});
