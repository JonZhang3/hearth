import { describe, expect, test } from 'bun:test';
import { shouldRetainInactiveAgentRecovery, waitForExitOrTimeout } from './terminal-manager.ts';

describe('Terminal close lifecycle', () => {
  test('returns immediately when the process has already exited', async () => {
    const startedAt = performance.now();
    expect(await waitForExitOrTimeout(Promise.resolve(), 2_000)).toBe(true);
    expect(performance.now() - startedAt).toBeLessThan(100);
  });

  test('reports a process that remains alive through the grace period', async () => {
    expect(await waitForExitOrTimeout(new Promise<void>(() => {}), 5)).toBe(false);
  });

  test('retains failed recovery points for the next Runtime but not normal inactive sessions', () => {
    expect(shouldRetainInactiveAgentRecovery('failed')).toBeTrue();
    expect(shouldRetainInactiveAgentRecovery('live')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('quit')).toBeFalse();
    expect(shouldRetainInactiveAgentRecovery('claimed')).toBeFalse();
  });
});
