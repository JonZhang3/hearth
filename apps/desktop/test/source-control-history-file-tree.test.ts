import { describe, expect, test } from 'bun:test';

import {
  getCommitDirectoryExpansionKey,
  projectCommitFileRows,
  type CommitFileChange,
} from '../src/renderer/features/source-control/source-control-history-file-tree';

const files: CommitFileChange[] = [
  { path: 'apps/desktop/src/main.ts', status: 'modified' },
  { path: 'apps/desktop/package.json', status: 'modified' },
  { path: 'README.md', previousPath: 'README.old.md', status: 'renamed' },
];

describe('Source Control commit file projection', () => {
  test('creates a sorted list with file names and parent paths', () => {
    const rows = projectCommitFileRows(files, 'list', 'commit-a', new Set());

    expect(rows.map((row) => row.path)).toEqual([
      'apps/desktop/package.json',
      'apps/desktop/src/main.ts',
      'README.md',
    ]);
    expect(rows[0]).toMatchObject({ kind: 'file', depth: 1, label: 'package.json', secondaryLabel: 'apps/desktop' });
    expect(rows[2]).toMatchObject({ kind: 'file', label: 'README.md', secondaryLabel: '' });
    expect(rows[2]?.kind === 'file' ? rows[2].file.previousPath : undefined).toBe('README.old.md');
  });

  test('creates an expanded directory tree with stable counts and depths', () => {
    const rows = projectCommitFileRows(files, 'tree', 'commit-a', new Set());

    expect(rows.map((row) => `${row.kind}:${row.depth}:${row.path}`)).toEqual([
      'directory:1:apps',
      'directory:2:apps/desktop',
      'directory:3:apps/desktop/src',
      'file:4:apps/desktop/src/main.ts',
      'file:3:apps/desktop/package.json',
      'file:1:README.md',
    ]);
    expect(rows.find((row) => row.path === 'apps')).toMatchObject({ fileCount: 2, expanded: true });
    expect(rows.find((row) => row.path === 'apps/desktop')).toMatchObject({ fileCount: 2, expanded: true });
  });

  test('isolates collapsed directory paths by commit', () => {
    const collapsed = new Set([getCommitDirectoryExpansionKey('commit-a', 'apps/desktop')]);
    const collapsedRows = projectCommitFileRows(files, 'tree', 'commit-a', collapsed);
    const otherCommitRows = projectCommitFileRows(files, 'tree', 'commit-b', collapsed);

    expect(collapsedRows.find((row) => row.path === 'apps/desktop')).toMatchObject({ expanded: false });
    expect(collapsedRows.some((row) => row.path === 'apps/desktop/src')).toBeFalse();
    expect(otherCommitRows.find((row) => row.path === 'apps/desktop')).toMatchObject({ expanded: true });
  });
});
