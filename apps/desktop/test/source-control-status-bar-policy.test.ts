import { describe, expect, test } from 'bun:test';
import type { GitFileChange } from '@hearth/contracts';

import { getSourceControlStatusBarPolicy } from '../src/renderer/features/source-control/source-control-status-bar-policy';

const change = (path: string, area: GitFileChange['area']): GitFileChange => ({
  path,
  area,
  status: 'modified',
});

const base = {
  ahead: 0,
  behind: 0,
  hasUpstream: false,
  busy: false,
  generating: false,
  operation: 'none' as const,
  validated: true,
};

describe('Source Control status bar policy', () => {
  test('opens the commit dialog and reports staged and unstaged scope', () => {
    const policy = getSourceControlStatusBarPolicy({
      ...base,
      entries: [change('a.ts', 'staged'), change('a.ts', 'unstaged'), change('b.ts', 'untracked')],
    });

    expect(policy.changeCount).toBe(2);
    expect(policy.hasStaged).toBeTrue();
    expect(policy.hasUnstaged).toBeTrue();
    expect(policy.primary).toEqual({ action: 'open-commit', disabled: false });
  });

  test('pushes a clean branch only when it has outgoing commits', () => {
    expect(
      getSourceControlStatusBarPolicy({
        ...base,
        entries: [],
        ahead: 2,
        hasUpstream: true,
      }).primary,
    ).toEqual({ action: 'push', disabled: false });

    expect(
      getSourceControlStatusBarPolicy({
        ...base,
        entries: [],
        ahead: 2,
        behind: 1,
        hasUpstream: true,
      }).primary,
    ).toEqual({ action: 'push', disabled: true });

    expect(
      getSourceControlStatusBarPolicy({
        ...base,
        entries: [],
      }).primary,
    ).toEqual({ action: 'open-commit', disabled: true });
  });

  test('opens the commit dialog for unstaged changes that can be included', () => {
    expect(
      getSourceControlStatusBarPolicy({
        ...base,
        entries: [change('a.ts', 'unstaged')],
      }).primary.disabled,
    ).toBeFalse();
  });

  test('blocks mutations while generation, mutation, recovery, or validation is incomplete', () => {
    const input = { ...base, entries: [change('a.ts', 'staged')] };
    expect(
      getSourceControlStatusBarPolicy({ ...input, generating: true }).primary.disabled,
    ).toBeTrue();
    expect(getSourceControlStatusBarPolicy({ ...input, busy: true }).primary.disabled).toBeTrue();
    expect(
      getSourceControlStatusBarPolicy({ ...input, operation: 'merge' }).primary.disabled,
    ).toBeTrue();
    expect(
      getSourceControlStatusBarPolicy({ ...input, validated: false }).primary.disabled,
    ).toBeTrue();
  });
});
