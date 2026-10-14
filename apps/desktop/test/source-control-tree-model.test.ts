import { describe, expect, test } from 'bun:test';
import type { GitFileChange } from '@hearth/contracts';

import {
  projectSourceControlRows,
  reconcileSourceControlDisclosure,
} from '../src/renderer/features/source-control/source-control-tree-model';

const entries: GitFileChange[] = [
  {
    area: 'unstaged',
    path: 'apps/desktop/src/main.ts',
    status: 'modified',
    additions: 3,
    deletions: 1,
  },
  {
    area: 'unstaged',
    path: 'apps/desktop/package.json',
    status: 'modified',
    additions: 1,
    deletions: 0,
  },
  { area: 'unstaged', path: 'README.md', status: 'modified' },
  {
    area: 'staged',
    path: 'apps/desktop/src/main.ts',
    status: 'modified',
    additions: 2,
    deletions: 0,
  },
];

describe('Source Control tree projection', () => {
  test('reveals moved visible files without expanding unrelated folders', () => {
    const before: GitFileChange[] = [{ area: 'unstaged', path: 'src/a.ts', status: 'modified' }];
    const after: GitFileChange[] = [{ ...before[0]!, area: 'staged' }];
    const paths = new Set(['staged:src', 'staged:other']);
    const areas = new Set<GitFileChange['area']>(['staged', 'untracked']);
    const next = reconcileSourceControlDisclosure(
      projectSourceControlRows(before, 'tree', paths, areas),
      after,
      paths,
      areas,
    )!;
    expect([...next.paths]).toEqual(['staged:other']);
    expect([...next.areas]).toEqual(['untracked']);
    expect(projectSourceControlRows(after, 'tree', next.paths, next.areas).at(-1)?.kind).toBe(
      'file',
    );
  });

  test('does not reveal files moved from a manually collapsed source', () => {
    const before: GitFileChange[] = [{ area: 'unstaged', path: 'src/a.ts', status: 'modified' }];
    const after: GitFileChange[] = [{ ...before[0]!, area: 'staged' }];
    const areas = new Set<GitFileChange['area']>(['unstaged', 'staged']);
    expect(
      reconcileSourceControlDisclosure(
        projectSourceControlRows(before, 'tree', new Set(), areas),
        after,
        new Set(),
        areas,
      ),
    ).toBeUndefined();
  });

  test('keeps an expanded parent open when disappearing files merge it with a collapsed child', () => {
    const before: GitFileChange[] = [
      { area: 'unstaged', path: 'src/a.ts', status: 'modified' },
      { area: 'unstaged', path: 'src/sub/b.ts', status: 'modified' },
    ];
    const paths = new Set(['unstaged:src/sub', 'unstaged:other']);
    const previous = projectSourceControlRows(before, 'tree', paths, new Set());
    expect(reconcileSourceControlDisclosure(previous, before, paths, new Set())).toBeUndefined();
    const next = reconcileSourceControlDisclosure(previous, before.slice(1), paths, new Set())!;
    expect([...next.paths]).toEqual(['unstaged:other']);
    expect(
      projectSourceControlRows(before.slice(1), 'tree', next.paths, next.areas).at(-1)?.kind,
    ).toBe('file');
  });

  test('compacts single-directory chains by default while keeping areas isolated', () => {
    const rows = projectSourceControlRows(entries, 'tree', new Set(), new Set());

    expect(rows.map((row) => `${row.kind}:${row.area}:${row.path || row.label}`)).toEqual([
      'area:unstaged:unstaged',
      'directory:unstaged:apps/desktop',
      'directory:unstaged:apps/desktop/src',
      'file:unstaged:apps/desktop/src/main.ts',
      'file:unstaged:apps/desktop/package.json',
      'file:unstaged:README.md',
      'area:staged:staged',
      'directory:staged:apps/desktop/src',
      'file:staged:apps/desktop/src/main.ts',
    ]);
    expect(rows.filter((row) => row.kind === 'directory').every((row) => row.expanded)).toBeTrue();
    expect(rows.find((row) => row.id === 'directory:unstaged:apps/desktop')).toMatchObject({
      label: 'apps/desktop',
      fileCount: 2,
      treeView: true,
      collapseKeys: ['unstaged:apps', 'unstaged:apps/desktop'],
    });
    expect(rows.find((row) => row.id === 'directory:unstaged:apps/desktop')?.actions).toEqual({
      discard: ['apps/desktop/package.json', 'apps/desktop/src/main.ts'],
      stage: ['apps/desktop/package.json', 'apps/desktop/src/main.ts'],
      unstage: [],
    });
    expect(rows.find((row) => row.id === 'file:unstaged:apps/desktop/src/main.ts')).toMatchObject({
      label: 'main.ts',
      secondaryLabel: '',
    });
  });

  test('persists explicit directory collapses without changing new directory defaults', () => {
    const rows = projectSourceControlRows(
      entries,
      'tree',
      new Set(['unstaged:apps/desktop']),
      new Set(),
    );
    const collapsed = rows.find((row) => row.id === 'directory:unstaged:apps/desktop');

    expect(collapsed?.expanded).toBeFalse();
    expect(rows.some((row) => row.id === 'directory:unstaged:apps/desktop/src')).toBeFalse();
    expect(rows.find((row) => row.id === 'directory:staged:apps/desktop/src')?.expanded).toBeTrue();
  });

  test('separates file names from parent paths in list mode and exposes area-specific actions', () => {
    const rows = projectSourceControlRows(entries, 'list', new Set(), new Set());
    const stagedArea = rows.find((row) => row.id === 'area:staged');
    const unstagedFile = rows.find((row) => row.id === 'file:unstaged:apps/desktop/src/main.ts');
    const rootFile = rows.find((row) => row.id === 'file:unstaged:README.md');

    expect(stagedArea?.actions).toEqual({
      discard: [],
      stage: [],
      unstage: ['apps/desktop/src/main.ts'],
    });
    expect(unstagedFile).toMatchObject({
      label: 'main.ts',
      secondaryLabel: 'apps/desktop/src',
      treeView: false,
    });
    expect(rootFile).toMatchObject({
      label: 'README.md',
      secondaryLabel: '',
    });
    expect(unstagedFile?.depth).toBe(1);
  });

  test('keeps collapsed area rows and omits only their descendants', () => {
    const rows = projectSourceControlRows(
      entries,
      'tree',
      new Set(['unstaged:apps']),
      new Set(['unstaged']),
    );
    const unstagedArea = rows.find((row) => row.id === 'area:unstaged');

    expect(unstagedArea).toMatchObject({ expanded: false, fileCount: 3 });
    expect(unstagedArea?.actions.stage).toHaveLength(3);
    expect(rows.some((row) => row.area === 'unstaged' && row.kind !== 'area')).toBe(false);
    expect(rows.some((row) => row.id === 'directory:staged:apps/desktop/src')).toBe(true);
  });
});
