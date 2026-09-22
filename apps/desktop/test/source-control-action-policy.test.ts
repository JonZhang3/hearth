import { describe, expect, test } from 'bun:test';

import {
  getSourceControlActionPolicy,
  type SourceControlActionPolicyInput,
} from '../src/renderer/features/source-control/source-control-action-policy';

const BASE_INPUT: SourceControlActionPolicyInput = {
  areas: [],
  ahead: 0,
  behind: 0,
  hasBranch: true,
  hasHead: true,
  hasMessage: false,
  hasRemote: true,
  hasTarget: true,
  hasUpstream: true,
  amend: false,
  busy: false,
  operation: 'none',
};

/** Creates one complete policy input while keeping each test focused on relevant state. */
function input(overrides: Partial<SourceControlActionPolicyInput>): SourceControlActionPolicyInput {
  return { ...BASE_INPUT, ...overrides };
}

describe('Source Control action policy', () => {
  test('stages an entirely unstaged worktree before offering commit', () => {
    expect(
      getSourceControlActionPolicy(input({ areas: ['unstaged', 'untracked'] })).primary,
    ).toEqual({ kind: 'stage-all', disabled: false });
    expect(
      getSourceControlActionPolicy(input({ areas: ['staged'], hasMessage: true })).primary,
    ).toEqual({ kind: 'commit', disabled: false });
  });

  test('commits staged content without automatically including concurrent unstaged files', () => {
    expect(
      getSourceControlActionPolicy(input({ areas: ['staged', 'unstaged'], hasMessage: true }))
        .primary,
    ).toEqual({ kind: 'commit', disabled: false });
    expect(getSourceControlActionPolicy(input({ areas: ['staged'] })).primary.disabled).toBeTrue();
  });

  test('pushes outgoing commits and publishes a clean branch without upstream', () => {
    expect(getSourceControlActionPolicy(input({ ahead: 2 })).primary).toEqual({
      kind: 'push',
      disabled: false,
    });
    expect(getSourceControlActionPolicy(input({ ahead: 2, behind: 1 })).primary).toEqual({
      kind: 'push',
      disabled: true,
    });
    expect(
      getSourceControlActionPolicy(
        input({
          hasUpstream: false,
        }),
      ).primary,
    ).toEqual({ kind: 'publish', disabled: false });
  });

  test('gives amend precedence and keeps the idle commit action disabled', () => {
    const amendPolicy = getSourceControlActionPolicy(
      input({ amend: true, ahead: 2, hasMessage: true }),
    );
    expect(amendPolicy.primary).toEqual({ kind: 'amend', disabled: false });
    expect(amendPolicy.composer.disabled).toBeFalse();

    const idlePolicy = getSourceControlActionPolicy(input({}));
    expect(idlePolicy.primary).toEqual({ kind: 'commit', disabled: true });
    expect(idlePolicy.composer.disabled).toBeTrue();
    expect(
      getSourceControlActionPolicy(input({ areas: ['staged'] })).composer.disabled,
    ).toBeFalse();
    expect(
      getSourceControlActionPolicy(input({ amend: true, hasHead: false })).composer.disabled,
    ).toBeTrue();
  });

  test('keeps staging available during recovery but blocks commit and remote mutations', () => {
    expect(
      getSourceControlActionPolicy(input({ areas: ['conflict'], operation: 'merge' })).primary,
    ).toEqual({ kind: 'stage-all', disabled: false });
    const policy = getSourceControlActionPolicy(
      input({ areas: ['staged'], operation: 'merge', hasMessage: true }),
    );
    expect(policy.primary.disabled).toBeTrue();
    expect(policy.menu.fetch).toBeFalse();
  });

  test('enables menu actions only when their deterministic prerequisites hold', () => {
    const diverged = getSourceControlActionPolicy(
      input({
        areas: ['staged', 'unstaged'],
        ahead: 1,
        behind: 1,
        hasMessage: true,
      }),
    ).menu;
    expect(diverged).toMatchObject({
      commitAll: true,
      commitPush: false,
      commitSync: true,
      push: false,
      forcePush: true,
      pull: true,
      fastForward: false,
      sync: true,
      rebase: false,
      fetch: true,
      publish: false,
    });

    const behindOnly = getSourceControlActionPolicy(input({ behind: 2 })).menu;
    expect(behindOnly.pull).toBeTrue();
    expect(behindOnly.fastForward).toBeTrue();

    const unpublished = getSourceControlActionPolicy(input({ hasUpstream: false })).menu;
    expect(unpublished.publish).toBeTrue();
    expect(unpublished.push).toBeFalse();
  });

  test('disables remote operations without a remote and every mutation while busy', () => {
    const noRemote = getSourceControlActionPolicy(
      input({ hasRemote: false, hasUpstream: false }),
    ).menu;
    expect(noRemote.fetch).toBeFalse();
    expect(noRemote.publish).toBeFalse();

    expect(
      getSourceControlActionPolicy(input({ hasRemote: false, hasUpstream: false })).primary,
    ).toEqual({ kind: 'commit', disabled: true });
    expect(
      getSourceControlActionPolicy(input({ hasBranch: false, hasUpstream: false })).primary,
    ).toEqual({ kind: 'commit', disabled: true });
    expect(
      getSourceControlActionPolicy(input({ hasHead: false, hasUpstream: false })).primary,
    ).toEqual({ kind: 'commit', disabled: true });

    const busy = getSourceControlActionPolicy(
      input({ areas: ['staged'], ahead: 1, behind: 1, hasMessage: true, busy: true }),
    );
    expect(Object.values(busy.menu).every((enabled) => !enabled)).toBeTrue();
    expect(busy.primary.disabled).toBeTrue();
  });
});
