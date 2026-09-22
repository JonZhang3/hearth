import { describe, expect, test } from 'bun:test';
import type { GitDecorationEntry } from '@hearth/contracts';

import { buildFileExplorerGitDecorations } from '../src/renderer/features/files/file-explorer-git-decoration';

function change(
  overrides: Partial<GitDecorationEntry> & Pick<GitDecorationEntry, 'path'>,
): GitDecorationEntry {
  return {
    area: 'unstaged',
    status: 'modified',
    ...overrides,
  };
}

describe('File Explorer Git decorations', () => {
  test('maps untracked entries to U and keeps the dominant direct status', () => {
    const decorations = buildFileExplorerGitDecorations(
      [
        change({ path: 'src/index.ts', area: 'staged', status: 'added' }),
        change({ path: 'src/index.ts', area: 'unstaged', status: 'modified' }),
        change({ path: 'notes.txt', area: 'untracked', status: 'added' }),
      ],
      new Set(['src']),
      true,
    );

    expect(decorations.get('src/index.ts')).toMatchObject({ kind: 'modified', label: 'M' });
    expect(decorations.get('notes.txt')).toMatchObject({ kind: 'untracked', label: 'U' });
    expect(decorations.get('src')).toMatchObject({ kind: 'modified', label: 'M' });
  });

  test('does not propagate deleted files to folders', () => {
    const decorations = buildFileExplorerGitDecorations(
      [change({ path: 'src/removed.ts', status: 'deleted' })],
      new Set(['src']),
      true,
    );

    expect(decorations.get('src/removed.ts')).toMatchObject({ kind: 'deleted', label: 'D' });
    expect(decorations.has('src')).toBeFalse();
  });

  test('aggregates only visible folders and excludes hidden paths when requested', () => {
    const decorations = buildFileExplorerGitDecorations(
      [
        change({ path: 'src/deep/index.ts', status: 'renamed' }),
        change({ path: 'src/.cache/value.json', area: 'untracked', status: 'added' }),
      ],
      new Set(['src']),
      false,
    );

    expect(decorations.size).toBe(2);
    expect(decorations.get('src')).toMatchObject({ kind: 'renamed', label: 'R' });
    expect(decorations.has('src/deep')).toBeFalse();
    expect(decorations.has('src/.cache/value.json')).toBeFalse();
  });

  test('gives conflicts the highest folder priority', () => {
    const decorations = buildFileExplorerGitDecorations(
      [
        change({ path: 'src/changed.ts' }),
        change({ path: 'src/conflict.ts', area: 'conflict', status: 'unmerged' }),
      ],
      new Set(['src']),
      true,
    );

    expect(decorations.get('src')).toMatchObject({ kind: 'unmerged', label: 'U' });
  });
});
