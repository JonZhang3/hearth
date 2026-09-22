import { describe, expect, test } from 'bun:test';

import {
  gitDiffRequestIdentity,
  gitDiffSourceIdentity,
  mergeGitDiffRefreshError,
  mergeGitDiffResult,
  type GitDiffViewState,
} from '../src/renderer/features/files/git-diff-state';

describe('Git diff refresh state', () => {
  test('keeps the Runtime request stable across Sidebar and Source Control presentation changes', () => {
    const tab = {
      workspaceId: 'workspace-1',
      source: { kind: 'status', area: 'unstaged', path: 'src/file.ts' },
    } as const;
    const reparsedTab = JSON.parse(JSON.stringify(tab)) as typeof tab;

    expect(gitDiffRequestIdentity(reparsedTab)).toBe(gitDiffRequestIdentity(tab));
    expect(gitDiffRequestIdentity({ ...tab, workspaceId: 'workspace-2' })).not.toBe(
      gitDiffRequestIdentity(tab),
    );
    expect(gitDiffRequestIdentity({ ...tab, source: { ...tab.source, area: 'staged' } })).not.toBe(
      gitDiffRequestIdentity(tab),
    );
  });

  test('keeps source identity stable across session reparses', () => {
    const first = {
      kind: 'status',
      area: 'unstaged',
      path: 'src/file.ts',
      previousPath: 'src/old.ts',
    } as const;
    const reparsed = JSON.parse(JSON.stringify(first)) as typeof first;

    expect(gitDiffSourceIdentity(reparsed)).toBe(gitDiffSourceIdentity(first));
    expect(gitDiffSourceIdentity({ ...first, area: 'staged' })).not.toBe(
      gitDiffSourceIdentity(first),
    );
    expect(gitDiffSourceIdentity({ ...first, path: 'src/renamed.ts' })).not.toBe(
      gitDiffSourceIdentity(first),
    );
  });

  test('preserves the rendered snapshot identity when a background result is unchanged', () => {
    const current: GitDiffViewState = { status: 'ready', original: 'before', modified: 'after' };
    expect(
      mergeGitDiffResult(current, { state: 'text', original: 'before', modified: 'after' }),
    ).toBe(current);
  });

  test('updates a rendered snapshot without returning to loading', () => {
    const current: GitDiffViewState = { status: 'ready', original: 'before', modified: 'after' };
    expect(
      mergeGitDiffResult(current, { state: 'text', original: 'before', modified: 'updated' }),
    ).toEqual({
      status: 'ready',
      original: 'before',
      modified: 'updated',
    });
  });

  test('preserves an immutable historical patch without fabricating file snapshots', () => {
    const patch = '@@ -10,1 +10,1 @@\n-before\n+after';
    const state = mergeGitDiffResult(
      { status: 'loading' },
      { path: 'src/file.ts', state: 'patch', patch },
    );
    expect(state).toEqual({ status: 'patch', patch });
    expect(mergeGitDiffResult(state, { path: 'src/file.ts', state: 'patch', patch })).toBe(state);
  });

  test('retains settled content after a background failure but exposes an initial failure', () => {
    const current: GitDiffViewState = { status: 'ready', original: 'before', modified: 'after' };
    expect(mergeGitDiffRefreshError(current)).toBe(current);
    expect(mergeGitDiffRefreshError({ status: 'loading' })).toEqual({ status: 'error' });
  });
});
