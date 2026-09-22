import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema, type DirectoryEntry, type FileChangedEvent } from '@hearth/contracts';

import { reconcileFileExplorerChanges } from '../src/renderer/features/files/file-explorer-watch-reconcile';

const workspaceId = WorkspaceIdSchema.parse('workspace-watch');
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
const event = (changes: FileChangedEvent['changes'], overflow = false): FileChangedEvent => ({
  eventId: 'event-watch',
  type: 'files.changed',
  createdAt: '2026-08-24T00:00:00.000Z',
  workspaceId,
  overflow,
  changes,
});

const loaded = new Map<string, DirectoryEntry[]>([
  ['', [directory('src', 'src'), directory('docs', 'docs'), file('README.md', 'README.md')]],
  ['src', [directory('nested', 'src/nested'), file('app.ts', 'src/app.ts')]],
  ['src/nested', [file('value.ts', 'src/nested/value.ts')]],
]);

describe('File Explorer watcher reconciliation', () => {
  test('does not refresh a directory for an existing file content update', () => {
    expect(
      reconcileFileExplorerChanges(
        event([{ relativePath: 'src/app.ts', change: 'changed', isDirectory: false }]),
        loaded,
      ),
    ).toEqual({ fullRefresh: false, purgeSubtrees: [], refreshDirectories: [] });
  });

  test('refreshes loaded parents for structural changes and deduplicates them', () => {
    expect(
      reconcileFileExplorerChanges(
        event([
          { relativePath: 'src/new-a.ts', change: 'created', isDirectory: false },
          { relativePath: 'src/new-b.ts', change: 'changed', isDirectory: false },
          { relativePath: 'src/app.ts', change: 'deleted' },
        ]),
        loaded,
      ).refreshDirectories,
    ).toEqual(['src']);
  });

  test('purges a deleted directory subtree and refreshes its parent', () => {
    expect(
      reconcileFileExplorerChanges(
        event([{ relativePath: 'src/nested', change: 'deleted' }]),
        loaded,
      ),
    ).toEqual({
      fullRefresh: false,
      purgeSubtrees: ['src/nested'],
      refreshDirectories: ['src'],
    });
  });

  test('refreshes a loaded directory update but skips unopened directories', () => {
    expect(
      reconcileFileExplorerChanges(
        event([
          { relativePath: 'src', change: 'changed', isDirectory: true },
          { relativePath: 'docs', change: 'changed', isDirectory: true },
        ]),
        loaded,
      ).refreshDirectories,
    ).toEqual(['src']);
  });

  test('uses a full refresh for ignore rule changes and overflow', () => {
    expect(
      reconcileFileExplorerChanges(
        event([{ relativePath: 'src/.gitignore', change: 'changed', isDirectory: false }]),
        loaded,
      ).fullRefresh,
    ).toBeTrue();
    expect(reconcileFileExplorerChanges(event([], true), loaded).fullRefresh).toBeTrue();
  });
});
