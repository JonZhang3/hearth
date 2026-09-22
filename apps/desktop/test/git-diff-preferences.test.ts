import { describe, expect, test } from 'bun:test';

import {
  DEFAULT_DIFF_LAYOUT_STORAGE_KEY,
  deleteGitDiffToolbarState,
  gitDiffEditorViewOptions,
  gitDiffSourceSummary,
  readGitDiffToolbarState,
  readStoredDefaultDiffLayout,
  writeGitDiffToolbarState,
  writeStoredDefaultDiffLayout,
} from '../src/renderer/features/files/git-diff-preferences';

function memoryStorage(initial?: string) {
  const values = new Map<string, string>();
  if (initial !== undefined) values.set(DEFAULT_DIFF_LAYOUT_STORAGE_KEY, initial);
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
    value: () => values.get(DEFAULT_DIFF_LAYOUT_STORAGE_KEY),
  };
}

describe('Git diff preferences', () => {
  test('validates and persists the default layout', () => {
    expect(readStoredDefaultDiffLayout(memoryStorage())).toBe('side-by-side');
    expect(readStoredDefaultDiffLayout(memoryStorage('unexpected'))).toBe('side-by-side');
    expect(readStoredDefaultDiffLayout(memoryStorage('inline'))).toBe('inline');

    const storage = memoryStorage();
    writeStoredDefaultDiffLayout('inline', storage);
    expect(storage.value()).toBe('inline');
  });

  test('keeps layout and word wrap overrides local to each tab until close', () => {
    const firstId = 'git-diff-preference-first';
    const secondId = 'git-diff-preference-second';
    expect(readGitDiffToolbarState(firstId, 'inline')).toEqual({
      layout: 'inline',
      wordWrap: false,
    });
    writeGitDiffToolbarState(firstId, { layout: 'side-by-side', wordWrap: true });
    expect(readGitDiffToolbarState(firstId, 'inline')).toEqual({
      layout: 'side-by-side',
      wordWrap: true,
    });
    expect(readGitDiffToolbarState(secondId, 'inline')).toEqual({
      layout: 'inline',
      wordWrap: false,
    });

    deleteGitDiffToolbarState(firstId);
    expect(readGitDiffToolbarState(firstId, 'inline')).toEqual({
      layout: 'inline',
      wordWrap: false,
    });
    deleteGitDiffToolbarState(firstId);
    deleteGitDiffToolbarState(secondId);
  });

  test('maps toolbar state to deterministic Monaco options', () => {
    expect(gitDiffEditorViewOptions({ layout: 'inline', wordWrap: true })).toEqual({
      diffWordWrap: 'on',
      renderSideBySide: false,
      useInlineViewWhenSpaceIsLimited: false,
    });
    expect(gitDiffEditorViewOptions({ layout: 'side-by-side', wordWrap: false })).toEqual({
      diffWordWrap: 'off',
      renderSideBySide: true,
      useInlineViewWhenSpaceIsLimited: false,
    });
  });

  test('describes every Git diff source without embedding localized text', () => {
    for (const area of ['conflict', 'staged', 'unstaged', 'untracked'] as const) {
      expect(gitDiffSourceSummary({ kind: 'status', area, path: 'src/file.ts' })).toEqual({
        key: `sourceControl.area.${area}`,
      });
    }
    expect(
      gitDiffSourceSummary({ kind: 'committed', target: 'origin/main', path: 'src/file.ts' }),
    ).toEqual({
      key: 'sourceControl.comparisonAgainst',
      values: { target: 'origin/main' },
    });
    expect(
      gitDiffSourceSummary({ kind: 'commit', commit: '1234567890abcdef', path: 'src/file.ts' }),
    ).toEqual({
      key: 'sourceControl.diffToolbar.commitSource',
      values: { commit: '1234567' },
    });
    expect(
      gitDiffSourceSummary({
        kind: 'chat-activity',
        threadId: 'thread-1',
        activityId: 'activity-1',
        path: 'src/file.ts',
      }),
    ).toEqual({
      key: 'chatResponse.changedFiles',
    });
  });
});
