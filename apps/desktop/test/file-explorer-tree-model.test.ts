import { describe, expect, test } from 'bun:test';
import type { DirectoryEntry } from '@hearth/contracts';

import {
  findVisibleParentPath,
  projectFileExplorerRows,
} from '../src/renderer/features/files/file-explorer-tree-model';

const directory = (name: string, relativePath: string): DirectoryEntry => ({
  name,
  relativePath,
  kind: 'directory',
  ignored: false,
});

const file = (name: string, relativePath: string): DirectoryEntry => ({
  name,
  relativePath,
  kind: 'file',
  ignored: false,
});

const ignoredFile = (name: string, relativePath: string): DirectoryEntry => ({
  ...file(name, relativePath),
  ignored: true,
});

describe('file explorer visible rows', () => {
  test('projects only loaded expanded descendants with stable levels', () => {
    const rows = projectFileExplorerRows(
      new Map([
        ['', [directory('src', 'src'), file('README.md', 'README.md')]],
        ['src', [directory('features', 'src/features'), file('index.ts', 'src/index.ts')]],
        ['src/features', [file('tree.ts', 'src/features/tree.ts')]],
      ]),
      new Set(['src', 'src/features']),
    );

    expect(rows.map((row) => [row.key, row.level])).toEqual([
      ['src', 0],
      ['src/features', 1],
      ['src/features/tree.ts', 2],
      ['src/index.ts', 1],
      ['README.md', 0],
    ]);
    expect(findVisibleParentPath(rows, 2)).toBe('src/features');
  });

  test('inserts creation rows immediately below their visible parent', () => {
    const rows = projectFileExplorerRows(
      new Map([
        ['', [directory('src', 'src')]],
        ['src', [file('index.ts', 'src/index.ts')]],
      ]),
      new Set(['src']),
      { parentRelativePath: 'src', kind: 'file' },
    );

    expect(rows.map((row) => row.key)).toEqual(['src', 'create:src:file', 'src/index.ts']);
    expect(rows[1]?.level).toBe(1);
  });

  test('filters dotfiles and Git ignored entries independently', () => {
    const directories = new Map<string, readonly DirectoryEntry[]>([
      [
        '',
        [
          file('.env', '.env'),
          ignoredFile('.cache', '.cache'),
          ignoredFile('debug.log', 'debug.log'),
          file('README.md', 'README.md'),
        ],
      ],
    ]);

    expect(
      projectFileExplorerRows(directories, new Set(), undefined, {
        showDotfiles: false,
        showIgnoredFiles: true,
      }).map(({ key }) => key),
    ).toEqual(['debug.log', 'README.md']);
    expect(
      projectFileExplorerRows(directories, new Set(), undefined, {
        showDotfiles: true,
        showIgnoredFiles: false,
      }).map(({ key }) => key),
    ).toEqual(['.env', 'README.md']);
    expect(
      projectFileExplorerRows(directories, new Set(), undefined, {
        showDotfiles: false,
        showIgnoredFiles: false,
      }).map(({ key }) => key),
    ).toEqual(['README.md']);
  });

  test('does not project descendants of a hidden directory', () => {
    const hiddenDirectory = directory('.config', '.config');
    const ignoredDirectory = { ...directory('build', 'build'), ignored: true };
    const rows = projectFileExplorerRows(
      new Map([
        ['', [hiddenDirectory, ignoredDirectory, directory('src', 'src')]],
        ['.config', [file('settings.json', '.config/settings.json')]],
        ['build', [file('artifact.js', 'build/artifact.js')]],
        ['src', [file('index.ts', 'src/index.ts')]],
      ]),
      new Set(['.config', 'build', 'src']),
      undefined,
      {
        showDotfiles: false,
        showIgnoredFiles: false,
      },
    );

    expect(rows.map(({ key }) => key)).toEqual(['src', 'src/index.ts']);
  });
});
