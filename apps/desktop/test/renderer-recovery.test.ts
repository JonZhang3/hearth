import { describe, expect, test } from 'bun:test';

import { RendererRecoveryPolicy } from '../src/main/renderer-recovery';

describe('Renderer recovery policy', () => {
  test('ignores a clean Renderer exit', () => {
    const policy = new RendererRecoveryPolicy(60_000);

    expect(policy.decide('clean-exit', 1_000)).toBe('ignore');
    expect(policy.decide('crashed', 2_000)).toBe('reload');
  });

  test('prompts instead of entering a short reload loop', () => {
    const policy = new RendererRecoveryPolicy(60_000);

    expect(policy.decide('oom', 1_000)).toBe('reload');
    expect(policy.decide('crashed', 30_000)).toBe('prompt');
    expect(policy.decide('crashed', 61_000)).toBe('reload');
  });

  test('allows a user-requested retry to start a fresh recovery window', () => {
    const policy = new RendererRecoveryPolicy(60_000);
    expect(policy.decide('oom', 1_000)).toBe('reload');
    expect(policy.decide('oom', 2_000)).toBe('prompt');

    policy.reset();

    expect(policy.decide('oom', 3_000)).toBe('reload');
  });
});
