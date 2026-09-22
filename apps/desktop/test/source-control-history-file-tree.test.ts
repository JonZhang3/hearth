import { describe, expect, test } from 'bun:test';

import {
  getHistoryDirectoryExpansionKey,
  projectHistoryFileRows,
  type CommitFileChange,
} from '../src/renderer/features/source-control/source-control-history-file-tree';

const files: CommitFileChange[] = [
  { path: 'apps/desktop/src/main.ts', status: 'modified' },
  { path: 'apps/desktop/package.json', status: 'modified' },
  { path: 'README.md', previousPath: 'README.old.md', status: 'renamed' },
];

describe('Source Control commit file projection', () => {
  test('creates a sorted list with file names and parent paths', () => {
    const rows = projectHistoryFileRows(files, 'list', 'commit-a', new Set());

    expect(rows.map((row) => row.path)).toEqual([
      'apps/desktop/package.json',
      'apps/desktop/src/main.ts',
      'README.md',
    ]);
    expect(rows[0]).toMatchObject({
      kind: 'file',
      depth: 1,
      label: 'package.json',
      secondaryLabel: 'apps/desktop',
    });
    expect(rows[2]).toMatchObject({ kind: 'file', label: 'README.md', secondaryLabel: '' });
    expect(rows[2]?.kind === 'file' ? rows[2].file.previousPath : undefined).toBe('README.old.md');
  });

  test('creates an expanded compact directory tree with stable counts and depths', () => {
    const rows = projectHistoryFileRows(files, 'tree', 'commit-a', new Set());

    expect(rows.map((row) => `${row.kind}:${row.depth}:${row.path}`)).toEqual([
      'directory:1:apps/desktop',
      'directory:2:apps/desktop/src',
      'file:3:apps/desktop/src/main.ts',
      'file:2:apps/desktop/package.json',
      'file:1:README.md',
    ]);
    expect(rows.find((row) => row.path === 'apps/desktop')).toMatchObject({
      label: 'apps/desktop',
      fileCount: 2,
      expanded: true,
      collapseKeys: ['commit-a:apps', 'commit-a:apps/desktop'],
    });
  });

  test('honors compact-chain collapse keys and isolates paths by history scope', () => {
    const collapsed = new Set([getHistoryDirectoryExpansionKey('commit-a', 'apps')]);
    const collapsedRows = projectHistoryFileRows(files, 'tree', 'commit-a', collapsed);
    const otherCommitRows = projectHistoryFileRows(files, 'tree', 'commit-b', collapsed);

    expect(collapsedRows.find((row) => row.path === 'apps/desktop')).toMatchObject({
      expanded: false,
    });
    expect(collapsedRows.some((row) => row.path === 'apps/desktop/src')).toBeFalse();
    expect(otherCommitRows.find((row) => row.path === 'apps/desktop')).toMatchObject({
      expanded: true,
    });
  });

  test('retains worktree areas and separates duplicate paths for file actions', () => {
    const rows = projectHistoryFileRows(
      [
        { path: 'src/main.ts', status: 'modified', area: 'staged' },
        { path: 'src/main.ts', status: 'modified', area: 'unstaged' },
      ],
      'tree',
      'worktree',
      new Set(),
    );

    expect(rows[0]).toMatchObject({ kind: 'directory', label: 'src', fileCount: 2 });
    expect(rows.filter((row) => row.kind === 'file').map((row) => row.file.area)).toEqual([
      'staged',
      'unstaged',
    ]);
    expect(new Set(rows.filter((row) => row.kind === 'file').map((row) => row.id)).size).toBe(2);
  });
});
