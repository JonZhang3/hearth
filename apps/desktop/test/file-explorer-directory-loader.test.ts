import { describe, expect, test } from 'bun:test';

import { FileExplorerDirectoryLoader } from '../src/renderer/features/files/file-explorer-directory-loader';

/** Creates a manually resolved promise for deterministic directory-read races. */
function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

describe('file explorer directory loader', () => {
  test('prevents an older directory read from overwriting a newer result', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const cache = new Map<string, string[]>();
    const older = deferred<string[]>();
    const newer = deferred<string[]>();
    const commits: string[][] = [];
    const options = (read: () => Promise<string[]>, force: boolean) => ({
      force,
      read,
      getCached: () => cache.get('src'),
      commit: (value: string[]) => {
        cache.set('src', value);
        commits.push(value);
      },
    });

    const revealRead = loader.load(
      'src',
      options(() => older.promise, false),
    );
    const watcherRead = loader.load(
      'src',
      options(() => newer.promise, true),
    );
    newer.resolve(['fresh.ts']);
    expect(await watcherRead).toEqual(['fresh.ts']);
    older.resolve(['stale.ts']);

    expect(await revealRead).toEqual(['fresh.ts']);
    expect(cache.get('src')).toEqual(['fresh.ts']);
    expect(commits).toEqual([['fresh.ts']]);
  });

  test('joins one active non-forced read without issuing duplicate work', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const pending = deferred<string[]>();
    let reads = 0;
    const cache = new Map<string, string[]>();
    const options = {
      read: () => {
        reads += 1;
        return pending.promise;
      },
      getCached: () => cache.get('src'),
      commit: (value: string[]) => {
        cache.set('src', value);
      },
    };

    const first = loader.load('src', options);
    const second = loader.load('src', options);
    pending.resolve(['index.ts']);

    expect(await Promise.all([first, second])).toEqual([['index.ts'], ['index.ts']]);
    expect(reads).toBe(1);
  });

  test('lets an active-file reveal join the required root bootstrap read', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const pending = deferred<string[]>();
    const cache = new Map<string, string[]>();
    let reads = 0;
    const options = (force: boolean) => ({
      force,
      read: () => {
        reads += 1;
        return pending.promise;
      },
      getCached: () => cache.get(''),
      commit: (value: string[]) => {
        cache.set('', value);
      },
    });

    const rootBootstrap = loader.load('', options(true));
    const activeFileReveal = loader.load('', options(false));
    pending.resolve(['src']);

    expect(await Promise.all([rootBootstrap, activeFileReveal])).toEqual([['src'], ['src']]);
    expect(cache.get('')).toEqual(['src']);
    expect(reads).toBe(1);
  });

  test('allows unrelated directories to load concurrently', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const first = deferred<string[]>();
    const second = deferred<string[]>();
    const cache = new Map<string, string[]>();
    const load = (path: string, promise: Promise<string[]>) =>
      loader.load(path, {
        read: () => promise,
        getCached: () => cache.get(path),
        commit: (value) => {
          cache.set(path, value);
        },
      });

    const firstLoad = load('src', first.promise);
    const secondLoad = load('docs', second.promise);
    second.resolve(['guide.md']);
    first.resolve(['index.ts']);

    expect(await Promise.all([firstLoad, secondLoad])).toEqual([['index.ts'], ['guide.md']]);
  });

  test('does not repopulate an invalidated subtree with an outstanding result', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const pending = deferred<string[]>();
    const cache = new Map<string, string[]>();
    const loading = loader.load('src/nested', {
      read: () => pending.promise,
      getCached: () => cache.get('src/nested'),
      commit: (value) => {
        cache.set('src/nested', value);
      },
    });

    loader.invalidateSubtree('src');
    pending.resolve(['stale.ts']);

    expect(await loading).toBeUndefined();
    expect(cache.has('src/nested')).toBeFalse();
  });

  test('does not reuse an invalidated revision when the same path loads again', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const stale = deferred<string[]>();
    const cache = new Map<string, string[]>();
    const options = (read: () => Promise<string[]>) => ({
      read,
      getCached: () => cache.get('src'),
      commit: (value: string[]) => {
        cache.set('src', value);
      },
    });

    const oldLoad = loader.load(
      'src',
      options(() => stale.promise),
    );
    loader.invalidateSubtree('src');
    expect(
      await loader.load(
        'src',
        options(async () => ['fresh.ts']),
      ),
    ).toEqual(['fresh.ts']);
    stale.resolve(['stale.ts']);

    expect(await oldLoad).toEqual(['fresh.ts']);
    expect(cache.get('src')).toEqual(['fresh.ts']);
  });

  test('invalidates outstanding reads when disposed and accepts a fresh mount session', async () => {
    const loader = new FileExplorerDirectoryLoader<string[]>();
    const pending = deferred<string[]>();
    let committed = false;
    const loading = loader.load('', {
      read: () => pending.promise,
      getCached: () => undefined,
      commit: () => {
        committed = true;
      },
    });

    loader.dispose();
    pending.resolve(['src']);

    expect(await loading).toBeUndefined();
    expect(committed).toBeFalse();

    expect(
      await loader.load('', {
        read: async () => ['fresh'],
        getCached: () => undefined,
        commit: () => {
          committed = true;
        },
      }),
    ).toEqual(['fresh']);
    expect(committed).toBeTrue();
  });
});
