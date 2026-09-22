import { describe, expect, test } from 'bun:test';
import { ProviderBackgroundPolicy } from './provider-background-policy.ts';

describe('Provider background policy', () => {
  test('requires an active visible lease and expires it at the declared TTL', () => {
    let now = 1_000;
    const policy = new ProviderBackgroundPolicy(() => now);
    policy.reportActivity({
      visible: true,
      focused: false,
      recentlyInteracted: true,
      scope: 'provider-status',
      ttlMs: 45_000,
      observedAt: new Date(now).toISOString(),
    });
    expect(policy.shouldRefresh()).toBe(true);
    now += 45_000;
    expect(policy.shouldRefresh()).toBe(false);
  });

  test('pauses work for hidden, locked, suspended, low-power, and hot hosts', () => {
    const policy = new ProviderBackgroundPolicy(() => 1_000);
    const report = (visible: boolean, focused: boolean, recentlyInteracted: boolean) =>
      policy.reportActivity({
        visible,
        focused,
        recentlyInteracted,
        scope: 'provider-status',
        ttlMs: 45_000,
        observedAt: new Date(1_000).toISOString(),
      });
    report(false, true, true);
    expect(policy.shouldRefresh()).toBe(false);
    report(true, false, false);
    expect(policy.shouldRefresh()).toBe(false);
    report(true, true, false);
    for (const state of [
      { suspended: true, locked: false, lowPower: false, thermalState: 'nominal' as const },
      { suspended: false, locked: true, lowPower: false, thermalState: 'nominal' as const },
      { suspended: false, locked: false, lowPower: true, thermalState: 'nominal' as const },
      { suspended: false, locked: false, lowPower: false, thermalState: 'serious' as const },
    ]) {
      policy.updateHostState(state);
      expect(policy.shouldRefresh()).toBe(false);
    }
    policy.updateHostState({
      suspended: false,
      locked: false,
      lowPower: false,
      thermalState: 'nominal',
    });
    expect(policy.shouldRefresh()).toBe(true);
  });
});
