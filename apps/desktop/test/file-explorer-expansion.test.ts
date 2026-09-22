import { describe, expect, test } from 'bun:test';
import type { DirectoryEntry } from '@hearth/contracts';

import {
  collapseFileExplorerSubtree,
  createFileExplorerExpansionPolicy,
  loadFileExplorerRevealPath,
  loadFileExplorerSubtree,
  mergeFileExplorerExpansionPaths,
} from '../src/renderer/features/files/file-explorer-expansion';

const entry = (
  name: string,
  relativePath: string,
  kind: DirectoryEntry['kind'],
  ignored = false,
): DirectoryEntry => ({ name, relativePath, kind, ignored });

describe('file explorer active-file reveal', () => {
  test('loads uncached parents and finds a visible nested file', async () => {
    const source = new Map<string, DirectoryEntry[]>([
      ['', [entry('src', 'src', 'directory')]],
      ['src', [entry('features', 'src/features', 'directory')]],
      ['src/features', [entry('index.ts', 'src/features/index.ts', 'file')]],
    ]);
    const readPaths: string[] = [];

    const result = await loadFileExplorerRevealPath({
      relativePath: 'src/features/index.ts',
      directories: new Map(),
      listDirectory: async (relativePath) => {
        readPaths.push(relativePath);
        return source.get(relativePath) ?? [];
      },
      isEntryVisible: () => true,
      isCancelled: () => false,
    });

    expect(result.found).toBeTrue();
    expect(result.cancelled).toBeFalse();
    expect(readPaths).toEqual(['', 'src', 'src/features']);
    expect([...result.directories.keys()]).toEqual(['', 'src', 'src/features']);
  });

  test('reuses cached directories without reading them again', async () => {
    const directories = new Map<string, DirectoryEntry[]>([
      ['', [entry('src', 'src', 'directory')]],
      ['src', [entry('index.ts', 'src/index.ts', 'file')]],
    ]);

    const result = await loadFileExplorerRevealPath({
      relativePath: 'src/index.ts',
      directories,
      listDirectory: async () => {
        throw new Error('cached directories must not be read');
      },
      isEntryVisible: () => true,
      isCancelled: () => false,
    });

    expect(result).toEqual({ cancelled: false, directories: new Map(), found: true });
  });

  test('stops when the target is hidden or the request is cancelled', async () => {
    const directories = new Map<string, DirectoryEntry[]>([
      ['', [entry('.config', '.config', 'directory')]],
      ['.config', [entry('settings.json', '.config/settings.json', 'file')]],
    ]);
    const hidden = await loadFileExplorerRevealPath({
      relativePath: '.config/settings.json',
      directories,
      listDirectory: async () => [],
      isEntryVisible: (candidate) => !candidate.name.startsWith('.'),
      isCancelled: () => false,
    });
    const cancelled = await loadFileExplorerRevealPath({
      relativePath: 'src/index.ts',
      directories: new Map(),
      listDirectory: async () => [],
      isEntryVisible: () => true,
      isCancelled: () => true,
    });

    expect(hidden.found).toBeFalse();
    expect(cancelled.cancelled).toBeTrue();
  });

  test('does not publish an unreadable or superseded path', async () => {
    const unreadable = await loadFileExplorerRevealPath({
      relativePath: 'src/index.ts',
      directories: new Map(),
      listDirectory: async () => {
        throw new Error('unreadable');
      },
      isEntryVisible: () => true,
      isCancelled: () => false,
    });
    let cancelled = false;
    const superseded = await loadFileExplorerRevealPath({
      relativePath: 'src/index.ts',
      directories: new Map(),
      listDirectory: async () => {
        cancelled = true;
        return [entry('src', 'src', 'directory')];
      },
      isEntryVisible: () => true,
      isCancelled: () => cancelled,
    });

    expect(unreadable).toEqual({ cancelled: false, directories: new Map(), found: false });
    expect(superseded).toEqual({ cancelled: true, directories: new Map(), found: false });
  });
});

describe('file explorer recursive expansion', () => {
  test('filters hidden and high-cost directories before recursion while retaining their parent entries', async () => {
    const source = new Map<string, DirectoryEntry[]>([
      [
        '',
        [
          entry('src', 'src', 'directory'),
          entry('.config', '.config', 'directory'),
          entry('vendor', 'vendor', 'directory', true),
          entry('node_modules', 'node_modules', 'directory'),
        ],
      ],
      [
        'src',
        [entry('nested', 'src/nested', 'directory'), entry('linked', 'src/linked', 'symlink')],
      ],
      ['src/nested', [entry('index.ts', 'src/nested/index.ts', 'file')]],
    ]);
    const readPaths: string[] = [];
    const expandedPaths = new Set<string>();
    const loadedEntries = new Map<string, readonly DirectoryEntry[]>();

    const result = await loadFileExplorerSubtree({
      rootRelativePath: '',
      listDirectory: async (relativePath) => {
        readPaths.push(relativePath);
        return source.get(relativePath) ?? [];
      },
      shouldRecurseInto: createFileExplorerExpansionPolicy('', {
        showDotfiles: false,
        showIgnoredFiles: false,
      }),
      isCancelled: () => false,
      onBatch: (batch) => {
        for (const [relativePath, entries] of batch.directories)
          loadedEntries.set(relativePath, entries);
        for (const relativePath of batch.expandedPaths) expandedPaths.add(relativePath);
      },
    });

    expect(result).toEqual({ cancelled: false, failed: false });
    expect(new Set(readPaths)).toEqual(new Set(['', 'src', 'src/nested']));
    expect(expandedPaths).toEqual(new Set(['src', 'src/nested']));
    expect(loadedEntries.get('')?.map(({ name }) => name)).toEqual([
      'src',
      '.config',
      'vendor',
      'node_modules',
    ]);
    expect(readPaths).not.toContain('src/linked');
  });

  test('does not recurse into visible high-cost directories during global expansion', async () => {
    const readPaths: string[] = [];
    await loadFileExplorerSubtree({
      rootRelativePath: '',
      listDirectory: async (relativePath) => {
        readPaths.push(relativePath);
        if (!relativePath) {
          return [
            entry('src', 'src', 'directory'),
            entry('node_modules', 'node_modules', 'directory'),
            entry('Pods', 'Pods', 'directory'),
          ];
        }
        return [];
      },
      shouldRecurseInto: createFileExplorerExpansionPolicy('', {
        showDotfiles: true,
        showIgnoredFiles: true,
      }),
      isCancelled: () => false,
      onBatch: () => undefined,
    });

    expect(readPaths).toEqual(['', 'src']);
  });

  test('expands only one level when Expand All targets a high-cost directory', async () => {
    const readPaths: string[] = [];
    const loadedPaths: string[] = [];
    const expandedPaths = new Set<string>();
    await loadFileExplorerSubtree({
      rootRelativePath: 'node_modules',
      listDirectory: async (relativePath) => {
        readPaths.push(relativePath);
        if (relativePath === 'node_modules') {
          return [entry('package', 'node_modules/package', 'directory')];
        }
        return [entry('deep', `${relativePath}/deep`, 'directory')];
      },
      shouldRecurseInto: createFileExplorerExpansionPolicy('node_modules', {
        showDotfiles: true,
        showIgnoredFiles: true,
      }),
      isCancelled: () => false,
      onBatch: (batch) => {
        loadedPaths.push(...batch.directories.keys());
        for (const relativePath of batch.expandedPaths) expandedPaths.add(relativePath);
      },
    });

    expect(readPaths).toEqual(['node_modules']);
    expect(loadedPaths).toEqual(['node_modules']);
    expect(expandedPaths).toEqual(new Set(['node_modules']));
  });

  test('limits Expand All below any high-cost ancestor across path separators', () => {
    const visibility = { showDotfiles: true, showIgnoredFiles: true };
    const child = entry('nested', 'nested', 'directory');

    for (const relativePath of [
      'node_modules/@types',
      'packages/app/vendor/library',
      '.wrangler/state',
      'packages\\app\\node_modules\\@types',
    ]) {
      expect(createFileExplorerExpansionPolicy(relativePath, visibility)(child)).toBeFalse();
    }
    expect(createFileExplorerExpansionPolicy('packages/app/src', visibility)(child)).toBeTrue();
  });

  test('collapses previously expanded subtrees that the current policy blocks', () => {
    const shouldRecurseInto = createFileExplorerExpansionPolicy('', {
      showDotfiles: true,
      showIgnoredFiles: true,
    });
    const merged = mergeFileExplorerExpansionPaths(
      new Set(['node_modules', 'node_modules/package', 'docs/guide']),
      {
        directories: new Map([
          [
            '',
            [
              entry('node_modules', 'node_modules', 'directory'),
              entry('docs', 'docs', 'directory'),
            ],
          ],
        ]),
        expandedPaths: new Set(['docs']),
      },
      shouldRecurseInto,
    );

    expect(merged).toEqual(new Set(['docs', 'docs/guide']));
  });

  test('continues other branches after a directory read fails', async () => {
    const batches: string[][] = [];
    const result = await loadFileExplorerSubtree({
      rootRelativePath: '',
      listDirectory: async (relativePath) => {
        if (!relativePath)
          return [entry('broken', 'broken', 'directory'), entry('working', 'working', 'directory')];
        if (relativePath === 'broken') throw new Error('unreadable');
        return [];
      },
      shouldRecurseInto: () => true,
      isCancelled: () => false,
      onBatch: (batch) => batches.push([...batch.expandedPaths]),
    });

    expect(result).toEqual({ cancelled: false, failed: true });
    expect(batches.flat()).toEqual(['working']);
  });

  test('limits one expansion level to six concurrent directory reads', async () => {
    let activeReads = 0;
    let maximumActiveReads = 0;
    const childDirectories = Array.from({ length: 12 }, (_, index) =>
      entry(`dir-${index}`, `dir-${index}`, 'directory'),
    );

    await loadFileExplorerSubtree({
      rootRelativePath: '',
      listDirectory: async (relativePath) => {
        if (!relativePath) return childDirectories;
        activeReads += 1;
        maximumActiveReads = Math.max(maximumActiveReads, activeReads);
        await Promise.resolve();
        activeReads -= 1;
        return [];
      },
      shouldRecurseInto: () => true,
      isCancelled: () => false,
      onBatch: () => undefined,
    });

    expect(maximumActiveReads).toBe(6);
  });

  test('does not publish a completed batch after cancellation', async () => {
    let cancelled = false;
    let published = false;
    const result = await loadFileExplorerSubtree({
      rootRelativePath: 'src',
      listDirectory: async () => {
        cancelled = true;
        return [];
      },
      shouldRecurseInto: () => true,
      isCancelled: () => cancelled,
      onBatch: () => {
        published = true;
      },
    });

    expect(result).toEqual({ cancelled: true, failed: false });
    expect(published).toBeFalse();
  });

  test('stops before reading descendants when cancellation follows a completed batch', async () => {
    let cancelled = false;
    const readPaths: string[] = [];
    const result = await loadFileExplorerSubtree({
      rootRelativePath: '',
      listDirectory: async (relativePath) => {
        readPaths.push(relativePath);
        return relativePath ? [] : [entry('src', 'src', 'directory')];
      },
      shouldRecurseInto: () => true,
      isCancelled: () => cancelled,
      onBatch: () => {
        cancelled = true;
      },
    });

    expect(result).toEqual({ cancelled: true, failed: false });
    expect(readPaths).toEqual(['']);
  });
});

describe('file explorer recursive collapse', () => {
  test('collapses the target subtree while preserving unrelated directories', () => {
    expect(
      collapseFileExplorerSubtree(
        new Set(['src', 'src/features', 'src/features/files', 'docs']),
        'src',
      ),
    ).toEqual(new Set(['docs']));
  });

  test('collapses the complete tree for the root target', () => {
    expect(collapseFileExplorerSubtree(new Set(['src', 'docs']), '')).toEqual(new Set());
  });
});
