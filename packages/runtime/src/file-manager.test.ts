import { afterEach, describe, expect, test } from 'bun:test';
import {
  chmod,
  lstat,
  mkdtemp,
  mkdir,
  readFile,
  readdir,
  readlink,
  realpath,
  rm,
  stat,
  symlink,
  utimes,
  writeFile,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import {
  RuntimeInstanceIdSchema,
  WorkspaceIdSchema,
  type FileChangedEvent,
  type RuntimeEventEnvelope,
} from '@hearth/contracts';

import { RuntimeEventBus } from './event-bus';
import { FileManager } from './file-manager';
import type { RuntimeStorage } from './storage';

const temporaryDirectories: string[] = [];
const workspaceId = WorkspaceIdSchema.parse('workspace-files');

/** Creates a FileManager backed by one isolated Workspace without requiring SQLite. */
async function createFixture(): Promise<{
  root: string;
  manager: FileManager;
  events: RuntimeEventBus;
}> {
  const root = await mkdtemp(join(tmpdir(), 'hearth-files-'));
  temporaryDirectories.push(root);
  const storage = {
    getLocalProjectBinding: () => ({ projectId: 'project-files', host: { kind: 'local' } }),
    getWorkspace: (id: string) =>
      id === workspaceId
        ? { path: root, projectId: 'project-files', availability: 'available' }
        : undefined,
  } as unknown as RuntimeStorage;
  const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('runtime-files'));
  return { root, manager: new FileManager(storage, events), events };
}

/** Waits for one file event without allowing a broken native watcher to hang the suite. */
async function nextFileEvent(
  iterator: AsyncIterator<RuntimeEventEnvelope>,
): Promise<FileChangedEvent> {
  const result = await Promise.race([
    iterator.next(),
    new Promise<never>((_resolve, reject) =>
      setTimeout(() => reject(new Error('Timed out waiting for file watcher event.')), 5_000),
    ),
  ]);
  if (result.done || result.value.event.type !== 'files.changed')
    throw new Error('Expected one files.changed event.');
  return result.value.event;
}

/** Reads the internal revision so watcher invalidation policy can be asserted without timing a large scan. */
function fileSearchRevision(manager: FileManager): number {
  const internal = manager as unknown as { fileSearchRevisions: Map<string, number> };
  return internal.fileSearchRevisions.get(workspaceId) ?? 0;
}

afterEach(async () => {
  await Promise.all(
    temporaryDirectories
      .splice(0)
      .map((directory) => rm(directory, { recursive: true, force: true })),
  );
});

describe('Workspace file manager', () => {
  test('lists generated directories while excluding fixed internal and metadata entries', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'src'));
    await mkdir(join(root, 'node_modules'));
    await mkdir(join(root, 'target'));
    await mkdir(join(root, '.next'));
    await mkdir(join(root, 'dist'));
    await mkdir(join(root, 'build'));
    await mkdir(join(root, '.venv'));
    await mkdir(join(root, '.git'));
    await mkdir(join(root, '.cache'));
    await mkdir(join(root, '__pycache__'));
    await writeFile(join(root, 'README.md'), '# Hearth\n');
    await writeFile(join(root, '.DS_Store'), 'metadata');
    await writeFile(join(root, '._README.md'), 'metadata');
    await writeFile(join(root, '.env.example'), 'KEY=value\n');

    const entries = await manager.listDirectory(workspaceId, '');

    expect(entries.map(({ name }) => name)).toEqual([
      '.next',
      '.venv',
      'build',
      'dist',
      'node_modules',
      'src',
      'target',
      '.env.example',
      'README.md',
    ]);
    expect(entries[0]).toMatchObject({ kind: 'directory', ignored: false });
    await manager.close();
  });

  test('marks root and nested .gitignore matches without hiding them', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'cache'));
    await mkdir(join(root, 'src'));
    await writeFile(join(root, '.gitignore'), '*.log\ncache/\n');
    await writeFile(join(root, 'debug.log'), 'ignored');
    await writeFile(join(root, 'keep.log'), 'visible');
    await writeFile(join(root, 'cache', 'artifact.bin'), 'ignored');
    await writeFile(join(root, 'src', '.gitignore'), 'generated.ts\n!keep.log\n');
    await writeFile(join(root, 'src', 'generated.ts'), 'ignored');
    await writeFile(join(root, 'src', 'keep.log'), 'visible');

    const rootEntries = await manager.listDirectory(workspaceId, '');
    const srcEntries = await manager.listDirectory(workspaceId, 'src');
    const cacheEntries = await manager.listDirectory(workspaceId, 'cache');

    expect(rootEntries.find(({ name }) => name === 'cache')?.ignored).toBeTrue();
    expect(rootEntries.find(({ name }) => name === 'debug.log')?.ignored).toBeTrue();
    expect(rootEntries.find(({ name }) => name === 'keep.log')?.ignored).toBeTrue();
    expect(srcEntries.find(({ name }) => name === 'generated.ts')?.ignored).toBeTrue();
    expect(srcEntries.find(({ name }) => name === 'keep.log')?.ignored).toBeFalse();
    expect(cacheEntries.find(({ name }) => name === 'artifact.bin')?.ignored).toBeTrue();
    await manager.close();
  });

  test('searches file names and paths while excluding high-cost trees and symbolic links', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'src'));
    await mkdir(join(root, 'node_modules'));
    await writeFile(join(root, 'src', 'global-search.tsx'), 'export {};');
    await writeFile(join(root, 'src', 'research.ts'), 'export {};');
    await writeFile(join(root, 'node_modules', 'search-package.js'), 'ignored');
    await symlink(join(root, 'src', 'global-search.tsx'), join(root, 'search-link.ts'));

    const result = await manager.search(workspaceId, 'search', 10);

    expect(result).toEqual({
      matches: ['src/global-search.tsx', 'src/research.ts'],
      incomplete: false,
    });
    await manager.close();
  });

  test('invalidates the file search index after a path mutation', async () => {
    const { manager } = await createFixture();
    expect((await manager.search(workspaceId, 'created', 10)).matches).toEqual([]);

    await manager.createEntry(workspaceId, '', 'created-file.ts', 'file');

    expect((await manager.search(workspaceId, 'created', 10)).matches).toEqual(['created-file.ts']);
    await manager.close();
  });

  test('keeps the file search index across watcher content updates and invalidates path changes', async () => {
    const { root, manager, events } = await createFixture();
    const iterator = events.subscribe()[Symbol.asyncIterator]();
    await manager.watch(workspaceId);
    try {
      await writeFile(join(root, 'existing.txt'), 'before');
      const initialCreate = await nextFileEvent(iterator);
      expect(initialCreate.changes).toContainEqual({
        relativePath: 'existing.txt',
        change: 'created',
        isDirectory: false,
      });
      await manager.search(workspaceId, 'existing', 10);
      const initialRevision = fileSearchRevision(manager);

      await writeFile(join(root, 'existing.txt'), 'after');
      const updated = await nextFileEvent(iterator);
      expect(updated.changes).toContainEqual({
        relativePath: 'existing.txt',
        change: 'changed',
        isDirectory: false,
      });
      expect(fileSearchRevision(manager)).toBe(initialRevision);

      await writeFile(join(root, 'created.txt'), 'created');
      const created = await nextFileEvent(iterator);
      expect(created.changes).toContainEqual({
        relativePath: 'created.txt',
        change: 'created',
        isDirectory: false,
      });
      expect(fileSearchRevision(manager)).toBeGreaterThan(initialRevision);
      expect((await manager.search(workspaceId, 'created', 10)).matches).toEqual(['created.txt']);
    } finally {
      await manager.unwatch(workspaceId);
      events.close();
    }
  });

  test('reads and writes text with lightweight file metadata', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'notes.txt'), 'before');

    const before = await manager.read(workspaceId, 'notes.txt');
    const written = await manager.writeText(workspaceId, 'notes.txt', 'after');
    const after = await manager.read(workspaceId, 'notes.txt');

    expect(before.kind).toBe('text');
    expect(after).toMatchObject({ kind: 'text', content: 'after' });
    expect(written.etag).not.toBe(before.etag);
    expect(written.mtime).toBeGreaterThanOrEqual(before.mtime);
    await manager.close();
  });

  test('resolves exact and unique suffix file references without guessing ambiguous names', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'apps', 'desktop', 'src', 'main'), { recursive: true });
    await mkdir(join(root, 'apps', 'desktop', 'src', 'preload'), { recursive: true });
    await writeFile(join(root, 'apps', 'desktop', 'src', 'main', 'index.ts'), 'main');
    await writeFile(join(root, 'apps', 'desktop', 'src', 'preload', 'index.ts'), 'preload');

    expect(
      await manager.resolveReferences(workspaceId, [
        'apps/desktop/src/main/index.ts',
        'preload/index.ts',
        'index.ts',
        'missing.ts',
      ]),
    ).toEqual([
      {
        requestedPath: 'apps/desktop/src/main/index.ts',
        resolvedPath: 'apps/desktop/src/main/index.ts',
        pathKind: 'file',
      },
      {
        requestedPath: 'preload/index.ts',
        resolvedPath: 'apps/desktop/src/preload/index.ts',
        pathKind: 'file',
      },
      { requestedPath: 'index.ts', resolvedPath: null },
      { requestedPath: 'missing.ts', resolvedPath: null },
    ]);
    await manager.close();
  });

  test('prefers exact casing and skips generated search trees and symbolic links', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'src'));
    await mkdir(join(root, 'other'));
    await mkdir(join(root, 'node_modules'));
    await writeFile(join(root, 'src', 'File.ts'), 'source');
    await writeFile(join(root, 'other', 'file.ts'), 'exact');
    await writeFile(join(root, 'node_modules', 'hidden.ts'), 'hidden');
    await symlink(join(root, 'src', 'file.ts'), join(root, 'linked.ts'));
    const outside = await mkdtemp(join(tmpdir(), 'hearth-reference-outside-'));
    temporaryDirectories.push(outside);
    await writeFile(join(outside, 'escaped.ts'), 'outside');
    await symlink(outside, join(root, 'external'));

    expect(
      await manager.resolveReferences(workspaceId, [
        'file.ts',
        'FILE.ts',
        'hidden.ts',
        'linked.ts',
        'external/escaped.ts',
      ]),
    ).toEqual([
      { requestedPath: 'file.ts', resolvedPath: 'other/file.ts', pathKind: 'file' },
      { requestedPath: 'FILE.ts', resolvedPath: null },
      { requestedPath: 'hidden.ts', resolvedPath: null },
      { requestedPath: 'linked.ts', resolvedPath: null },
      { requestedPath: 'external/escaped.ts', resolvedPath: null },
    ]);
    await manager.close();
  });

  test('resolves directories including dotted names, suffixes and casing without following symlinks', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'apps', 'desktop', 'src'), { recursive: true });
    await mkdir(join(root, 'apps', 'shared'), { recursive: true });
    await mkdir(join(root, 'packages', 'shared'), { recursive: true });
    await mkdir(join(root, 'assets.json'));
    await writeFile(join(root, 'LICENSE'), 'file without an extension');
    await symlink(join(root, 'apps'), join(root, 'linked-apps'));
    const outside = await mkdtemp(join(tmpdir(), 'hearth-reference-directory-outside-'));
    temporaryDirectories.push(outside);
    await mkdir(join(outside, 'secret'));
    await symlink(outside, join(root, 'external'));
    expect(
      await manager.resolveReferences(workspaceId, [
        'apps',
        'apps/',
        'desktop/src',
        'APPS',
        'shared',
        'assets.json',
        'LICENSE',
        'linked-apps',
        'external/secret',
        'missing',
      ]),
    ).toEqual([
      { requestedPath: 'apps', resolvedPath: 'apps', pathKind: 'directory' },
      { requestedPath: 'apps', resolvedPath: 'apps', pathKind: 'directory' },
      { requestedPath: 'desktop/src', resolvedPath: 'apps/desktop/src', pathKind: 'directory' },
      { requestedPath: 'APPS', resolvedPath: 'apps', pathKind: 'directory' },
      { requestedPath: 'shared', resolvedPath: null },
      { requestedPath: 'assets.json', resolvedPath: 'assets.json', pathKind: 'directory' },
      { requestedPath: 'LICENSE', resolvedPath: 'LICENSE', pathKind: 'file' },
      { requestedPath: 'linked-apps', resolvedPath: null },
      { requestedPath: 'external/secret', resolvedPath: null },
      { requestedPath: 'missing', resolvedPath: null },
    ]);
    await manager.close();
  });

  test('treats file parent segments as unmatched references without failing valid siblings', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'scripts'));
    await mkdir(join(root, 'apps'));
    await writeFile(join(root, 'scripts', 'run.cjs'), 'script');
    await writeFile(join(root, 'AGENTS.md'), 'instructions');
    const invalid = 'scripts/run.cjs/options';
    for (const paths of [
      [invalid, 'AGENTS.md', 'apps'],
      ['AGENTS.md', 'apps', invalid],
    ]) {
      const result = await manager.resolveReferences(workspaceId, paths);
      expect(result.find(({ requestedPath }) => requestedPath === invalid)).toEqual({
        requestedPath: invalid,
        resolvedPath: null,
      });
      expect(result.find(({ requestedPath }) => requestedPath === 'AGENTS.md')).toEqual({
        requestedPath: 'AGENTS.md',
        resolvedPath: 'AGENTS.md',
        pathKind: 'file',
      });
      expect(result.find(({ requestedPath }) => requestedPath === 'apps')).toEqual({
        requestedPath: 'apps',
        resolvedPath: 'apps',
        pathKind: 'directory',
      });
    }
    await manager.close();
  });

  test('conditionally saves matching files and rejects changed baselines', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'file.txt'), 'before');
    const initial = await manager.read(workspaceId, 'file.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');

    const saved = await manager.writeTextConditional(workspaceId, 'file.txt', 'after', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });
    expect(saved.status).toBe('saved');
    await writeFile(join(root, 'file.txt'), 'external');
    const conflict = await manager.writeTextConditional(
      workspaceId,
      'file.txt',
      'draft',
      saved.status === 'saved'
        ? {
            kind: 'existing',
            mtime: saved.result.mtime,
            size: saved.result.size,
            etag: saved.result.etag,
          }
        : { kind: 'existing', mtime: initial.mtime, size: initial.size, etag: initial.etag },
    );
    expect(conflict.status).toBe('conflict');
    expect(await readFile(join(root, 'file.txt'), 'utf8')).toBe('external');
    await manager.close();
  });

  test('keeps same-size external edits on the selected lightweight compatibility path', async () => {
    const { root, manager } = await createFixture();
    const target = join(root, 'same-size.txt');
    await writeFile(target, 'aaaa');
    const initial = await manager.read(workspaceId, 'same-size.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');
    await writeFile(target, 'bbbb');
    await utimes(target, new Date(), new Date(initial.mtime + 2_000));

    const saved = await manager.writeTextConditional(workspaceId, 'same-size.txt', 'cccc', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });

    expect(saved.status).toBe('saved');
    expect(await readFile(target, 'utf8')).toBe('cccc');
    await manager.close();
  });

  test('accepts an externally updated file when the requested content is already on disk', async () => {
    const { root, manager } = await createFixture();
    const target = join(root, 'same-content.txt');
    await writeFile(target, 'a');
    const initial = await manager.read(workspaceId, 'same-content.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');
    await writeFile(target, 'external');
    await utimes(target, new Date(), new Date(initial.mtime + 2_000));

    const saved = await manager.writeTextConditional(workspaceId, 'same-content.txt', 'external', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });

    expect(saved.status).toBe('saved');
    expect(await readFile(target, 'utf8')).toBe('external');
    await manager.close();
  });

  test('preserves file mode and removes temporary publications after an atomic save', async () => {
    const { root, manager } = await createFixture();
    const target = join(root, 'mode.txt');
    await writeFile(target, 'before');
    await chmod(target, 0o640);
    const initial = await manager.read(workspaceId, 'mode.txt');
    if (initial.kind !== 'text') throw new Error('Expected text fixture.');

    const saved = await manager.writeTextConditional(workspaceId, 'mode.txt', 'after', {
      kind: 'existing',
      mtime: initial.mtime,
      size: initial.size,
      etag: initial.etag,
    });

    expect(saved.status).toBe('saved');
    if (process.platform !== 'win32') expect((await stat(target)).mode & 0o777).toBe(0o640);
    expect(
      (await readdir(root)).filter(
        (name) => name.startsWith('.hearth-write-') && name.endsWith('.tmp'),
      ),
    ).toEqual([]);
    await manager.close();
  });

  test('recreates a missing file exclusively without replacing an external creation', async () => {
    const { root, manager } = await createFixture();
    const created = await manager.writeTextConditional(workspaceId, 'restored.txt', 'restored', {
      kind: 'missing',
    });
    expect(created.status).toBe('saved');
    expect(await readFile(join(root, 'restored.txt'), 'utf8')).toBe('restored');

    const conflict = await manager.writeTextConditional(
      workspaceId,
      'restored.txt',
      'overwritten',
      { kind: 'missing' },
    );
    expect(conflict.status).toBe('conflict');
    expect(await readFile(join(root, 'restored.txt'), 'utf8')).toBe('restored');
    await manager.close();
  });

  test('classifies unknown binary files from a bounded probe', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'payload.data'), Buffer.from([0, 1, 2, 3, 255]));

    const result = await manager.read(workspaceId, 'payload.data');

    expect(result).toMatchObject({
      kind: 'unsupported-binary',
      relativePath: 'payload.data',
      size: 5,
    });
    await manager.close();
  });

  test('rejects files above the editor byte limit before reading their contents', async () => {
    const { root, manager } = await createFixture();
    const handle = await import('node:fs/promises').then(({ open }) =>
      open(join(root, 'large.txt'), 'w'),
    );
    await handle.truncate(50 * 1024 * 1024 + 1);
    await handle.close();

    await expect(manager.read(workspaceId, 'large.txt')).rejects.toMatchObject({
      code: 'FILE_TOO_LARGE',
    });
    await manager.close();
  });

  test('rejects traversal and symbolic-link escape attempts', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-files-outside-'));
    temporaryDirectories.push(outside);
    await writeFile(join(outside, 'secret.txt'), 'secret');
    await symlink(join(outside, 'secret.txt'), join(root, 'linked.txt'));

    await expect(manager.read(workspaceId, '../secret.txt')).rejects.toThrow('escapes');
    await expect(manager.read(workspaceId, 'linked.txt')).rejects.toThrow('Symbolic links');
    await manager.close();
  });

  test('creates files and folders exclusively and renames without overwriting', async () => {
    const { root, manager } = await createFixture();
    await manager.createEntry(workspaceId, '', 'notes.txt', 'file');
    await manager.createEntry(workspaceId, '', 'src', 'directory');
    await writeFile(join(root, 'occupied.txt'), 'occupied');

    await expect(manager.createEntry(workspaceId, '', 'notes.txt', 'file')).rejects.toMatchObject({
      code: 'FILE_ENTRY_EXISTS',
    });
    await expect(
      manager.renameEntry(workspaceId, 'notes.txt', 'occupied.txt'),
    ).rejects.toMatchObject({ code: 'FILE_ENTRY_EXISTS' });
    const renamed = await manager.renameEntry(workspaceId, 'notes.txt', 'renamed.txt');

    expect(renamed).toEqual({
      previousRelativePath: 'notes.txt',
      relativePath: 'renamed.txt',
      kind: 'file',
    });
    expect(await readFile(join(root, 'occupied.txt'), 'utf8')).toBe('occupied');
    expect((await lstat(join(root, 'src'))).isDirectory()).toBeTrue();
    await manager.close();
  });

  test('does not replace a destination symlink that resolves to the source', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'source.txt'), 'source');
    await symlink(join(root, 'source.txt'), join(root, 'alias.txt'));

    await expect(manager.renameEntry(workspaceId, 'source.txt', 'alias.txt')).rejects.toThrow(
      'already exists',
    );

    expect(await readFile(join(root, 'source.txt'), 'utf8')).toBe('source');
    expect((await lstat(join(root, 'alias.txt'))).isSymbolicLink()).toBeTrue();
    await manager.close();
  });

  test('allows a spelling-only rename of the same directory entry', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'README.md'), 'readme');

    const result = await manager.renameEntry(workspaceId, 'README.md', 'readme.md');

    expect(result).toEqual({
      previousRelativePath: 'README.md',
      relativePath: 'readme.md',
      kind: 'file',
    });
    expect(await readFile(join(root, 'readme.md'), 'utf8')).toBe('readme');
    await manager.close();
  });

  test('allows only one concurrent rename to claim the same destination', async () => {
    const { root, manager } = await createFixture();
    await writeFile(join(root, 'first.txt'), 'first');
    await writeFile(join(root, 'second.txt'), 'second');

    const results = await Promise.allSettled([
      manager.renameEntry(workspaceId, 'first.txt', 'claimed.txt'),
      manager.renameEntry(workspaceId, 'second.txt', 'claimed.txt'),
    ]);

    expect(results.filter(({ status }) => status === 'fulfilled')).toHaveLength(1);
    expect(results.filter(({ status }) => status === 'rejected')).toHaveLength(1);
    const claimed = await readFile(join(root, 'claimed.txt'), 'utf8');
    const remaining = claimed === 'first' ? 'second.txt' : 'first.txt';
    expect(await readFile(join(root, remaining), 'utf8')).toBe(
      claimed === 'first' ? 'second' : 'first',
    );
    await manager.close();
  });

  test('does not move a losing concurrent directory inside the winning directory', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'first'));
    await mkdir(join(root, 'second'));

    const results = await Promise.allSettled([
      manager.renameEntry(workspaceId, 'first', 'claimed'),
      manager.renameEntry(workspaceId, 'second', 'claimed'),
    ]);

    expect(results.filter(({ status }) => status === 'fulfilled')).toHaveLength(1);
    expect(results.filter(({ status }) => status === 'rejected')).toHaveLength(1);
    const remaining = await Promise.all(
      ['first', 'second'].map(async (name) => ({
        name,
        exists: await lstat(join(root, name)).then(
          () => true,
          () => false,
        ),
      })),
    );
    const remainingName = remaining.find(({ exists }) => exists)?.name;
    expect(remainingName).toBeDefined();
    expect(
      await lstat(join(root, 'claimed', remainingName ?? '')).then(
        () => true,
        () => false,
      ),
    ).toBeFalse();
    await manager.close();
  });

  test('copies files and directories recursively with conflict-free names', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'source'));
    await mkdir(join(root, 'source', 'nested'));
    await writeFile(join(root, 'source', 'nested', 'data.txt'), 'data');
    await writeFile(join(root, 'README.md'), 'readme');
    await writeFile(join(root, '.env'), 'KEY=value');

    const directoryCopy = await manager.copyEntry(workspaceId, 'source', '');
    const secondDirectoryCopy = await manager.copyEntry(workspaceId, 'source', '');
    const fileCopy = await manager.copyEntry(workspaceId, 'README.md', '');
    const dotfileCopy = await manager.copyEntry(workspaceId, '.env', '');

    expect(directoryCopy.relativePath).toBe('source copy');
    expect(secondDirectoryCopy.relativePath).toBe('source copy 2');
    expect(fileCopy.relativePath).toBe('README copy.md');
    expect(dotfileCopy.relativePath).toBe('.env copy');
    expect(await readFile(join(root, 'source copy', 'nested', 'data.txt'), 'utf8')).toBe('data');
    expect(await readFile(join(root, 'README copy.md'), 'utf8')).toBe('readme');
    await manager.close();
  });

  test('preserves nested symbolic links without dereferencing and rejects descendant destinations', async () => {
    const { root, manager } = await createFixture();
    await mkdir(join(root, 'source'));
    await mkdir(join(root, 'source', 'nested'));
    await writeFile(join(root, 'source', 'target.txt'), 'target');
    await symlink('../target.txt', join(root, 'source', 'nested', 'linked.txt'));

    await manager.copyEntry(workspaceId, 'source', '');

    expect(
      (await lstat(join(root, 'source copy', 'nested', 'linked.txt'))).isSymbolicLink(),
    ).toBeTrue();
    expect(await readlink(join(root, 'source copy', 'nested', 'linked.txt'))).toBe('../target.txt');
    await expect(manager.copyEntry(workspaceId, 'source', 'source/nested')).rejects.toThrow(
      'cannot be copied into itself',
    );
    await manager.close();
  });

  test('resolves native targets within the Workspace and restricts clipboard symlinks', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-native-outside-'));
    temporaryDirectories.push(outside);
    await writeFile(join(root, 'file.txt'), 'data');
    await symlink('file.txt', join(root, 'linked.txt'));
    await symlink('file.txt', join(outside, 'outside-link.txt'));
    await symlink(outside, join(root, 'outside-directory'));
    const canonicalRoot = await realpath(root);

    await expect(manager.resolveNativeTarget(workspaceId, '../outside', 'reveal')).rejects.toThrow(
      'escapes',
    );
    expect(await manager.resolveNativeTarget(workspaceId, 'file.txt', 'clipboard')).toEqual({
      absolutePath: join(canonicalRoot, 'file.txt'),
      kind: 'file',
    });
    expect(await manager.resolveNativeTarget(workspaceId, 'linked.txt', 'reveal')).toEqual({
      absolutePath: join(canonicalRoot, 'linked.txt'),
      kind: 'symlink',
    });
    expect(await manager.resolveNativeTarget(workspaceId, 'linked.txt', 'open')).toEqual({
      absolutePath: join(canonicalRoot, 'file.txt'),
      kind: 'file',
    });
    await expect(
      manager.resolveNativeTarget(workspaceId, 'linked.txt', 'clipboard'),
    ).rejects.toThrow('Symbolic links');
    await expect(
      manager.resolveNativeTarget(workspaceId, 'outside-directory/outside-link.txt', 'open'),
    ).rejects.toThrow('escapes');
    await expect(
      manager.resolveNativeTarget(workspaceId, 'outside-directory/outside-link.txt', 'reveal'),
    ).rejects.toThrow('escapes');
    await manager.close();
  });

  test('publishes precise native create and content update events', async () => {
    const { root, manager, events } = await createFixture();
    const iterator = events.subscribe()[Symbol.asyncIterator]();
    await mkdir(join(root, 'packages', 'app', 'node_modules'), { recursive: true });
    await mkdir(join(root, 'vendor'));
    await mkdir(join(root, 'Pods'));
    await manager.watch(workspaceId);

    await writeFile(join(root, 'watched.txt'), 'before');
    await writeFile(join(root, 'vendor', 'dependency.php'), 'changed externally');
    await writeFile(join(root, 'Pods', 'Dependency.swift'), 'changed externally');
    await writeFile(join(root, 'packages', 'app', 'node_modules', 'ignored.js'), 'generated');
    const created = await nextFileEvent(iterator);
    expect(created.overflow).toBeFalse();
    expect(created.changes).toContainEqual({
      relativePath: 'watched.txt',
      change: 'created',
      isDirectory: false,
    });
    expect(created.changes).toContainEqual({
      relativePath: 'vendor/dependency.php',
      change: 'created',
      isDirectory: false,
    });
    expect(created.changes).toContainEqual({
      relativePath: 'Pods/Dependency.swift',
      change: 'created',
      isDirectory: false,
    });
    expect(
      created.changes.some(({ relativePath }) => relativePath.includes('node_modules')),
    ).toBeFalse();

    await writeFile(join(root, 'watched.txt'), 'after');
    const changed = await nextFileEvent(iterator);
    expect(changed.changes).toContainEqual({
      relativePath: 'watched.txt',
      change: 'changed',
      isDirectory: false,
    });

    await manager.unwatch(workspaceId);
    events.close();
  });
});

test('binary previews enforce owner, range, file version, and close lifetimes', async () => {
  const { root, manager } = await createFixture();
  const bytes = Buffer.alloc(50 * 1024 * 1024, 97);
  const path = join(root, 'large.pdf');
  await writeFile(path, bytes);
  try {
    const metadata = await manager.read(workspaceId, 'large.pdf');
    expect(metadata.kind).toBe('binary-preview');
    expect('contentBase64' in metadata).toBeFalse();
    const resource = await manager.openPreview(workspaceId, 'large.pdf', 'window-a');
    const range = () =>
      manager.readPreview(
        'window-a',
        resource.resourceId,
        resource.version,
        bytes.length - 1024,
        1024,
      );
    expect(await range()).toEqual(new Uint8Array(bytes.subarray(bytes.length - 1024)));
    await expect(
      manager.readPreview('window-b', resource.resourceId, resource.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await expect(
      manager.readPreview('window-a', resource.resourceId, 'stale', 0, 1),
    ).rejects.toThrow('unavailable');
    await expect(
      manager.readPreview('window-a', resource.resourceId, resource.version, 0, 1024 * 1024 + 1),
    ).rejects.toThrow('range');
    await expect(
      manager.readPreview('window-a', resource.resourceId, resource.version, bytes.length, 1),
    ).rejects.toThrow('range');
    await manager.closePreview('window-b', resource.resourceId);
    expect((await range()).length).toBe(1024);
    const oldTime = (await stat(path)).mtime;
    await writeFile(path, Buffer.alloc(bytes.length, 98));
    await utimes(path, oldTime, oldTime);
    await expect(range()).rejects.toThrow('changed');
    const second = await manager.openPreview(workspaceId, 'large.pdf', 'window-a');
    const reading = manager.readPreview(
      'window-a',
      second.resourceId,
      second.version,
      0,
      1024 * 1024,
    );
    const closed = manager.closePreviewOwner('window-a');
    await expect(reading).rejects.toThrow();
    await closed;
    await expect(
      manager.readPreview('window-a', second.resourceId, second.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await symlink(path, join(root, 'link.pdf'));
    await expect(manager.openPreview(workspaceId, 'link.pdf', 'window-a')).rejects.toThrow(
      'Symbolic',
    );
    await expect(manager.openPreview(workspaceId, '../outside.pdf', 'window-a')).rejects.toThrow();
  } finally {
    await manager.close();
  }
});

describe('External read-only file access', () => {
  test('keeps external capabilities owner-scoped and workspace writes confined', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-external-files-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'external.ts');
    await writeFile(path, 'export const outside = true;');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    expect(access.result.kind).toBe('text');
    if (access.result.kind === 'text')
      expect(access.result.content).toBe('export const outside = true;');
    await expect(manager.externalTarget('window-2', access.accessId)).rejects.toThrow('expired');
    await expect(manager.read(workspaceId, path)).rejects.toThrow();
    await expect(manager.writeText(workspaceId, '../external.ts', 'overwritten')).rejects.toThrow();
    expect(await readFile(path, 'utf8')).toBe('export const outside = true;');
    await manager.closeExternal('window-1', access.accessId);
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('expired');
    await manager.close();
  });

  test('supports versioned external previews and revokes them with the file access', async () => {
    const { manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-external-preview-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'fixture.pdf');
    await writeFile(path, '%PDF-1.4\nfixture');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    const preview = await manager.openExternalPreview('window-1', access.accessId);
    const bytes = await manager.readPreview('window-1', preview.resourceId, preview.version, 0, 8);
    expect(new TextDecoder().decode(bytes)).toBe('%PDF-1.4');
    await manager.closeExternal('window-1', access.accessId);
    await expect(
      manager.readPreview('window-1', preview.resourceId, preview.version, 0, 8),
    ).rejects.toThrow('unavailable');
    await manager.close();
  });

  test('canonicalizes SSH external paths on their owning filesystem without weakening local authorization', async () => {
    const { root, manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-ssh-external-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'remote.txt');
    await writeFile(path, 'remote user content');
    const alias = join(root, 'remote-link.txt');
    await symlink(path, alias);
    await expect(manager.openExternal(workspaceId, alias, 'window-1')).rejects.toThrow('canonical');
    const access = await manager.openExternal(workspaceId, alias, 'window-1', true);
    expect(access.absolutePath).toBe(path);
    expect(access.result).toMatchObject({ kind: 'text', content: 'remote user content' });
    await expect(manager.openExternalPreview('other-window', access.accessId)).rejects.toThrow(
      'expired',
    );
    await expect(
      manager.openExternal(workspaceId, join(outside, 'missing.txt'), 'window-1', true),
    ).rejects.toThrow();
    await manager.closeExternal('window-1', access.accessId);
    await manager.close();
  });

  test('rejects replaced files and releases all grants with their owner', async () => {
    const { manager } = await createFixture();
    const outside = await mkdtemp(join(tmpdir(), 'hearth-external-replacement-'));
    temporaryDirectories.push(outside);
    const path = join(await realpath(outside), 'fixture.txt');
    await writeFile(path, 'original');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    await rm(path);
    await writeFile(path, 'replacement');
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('changed');
    const next = await manager.openExternal(workspaceId, path, 'window-1');
    await manager.closePreviewOwner('window-1');
    await expect(manager.externalTarget('window-1', next.accessId)).rejects.toThrow('expired');
    await manager.close();
  });

  test('workspace removal revokes external access and preview descriptors', async () => {
    const { root, manager } = await createFixture();
    const path = join(await realpath(root), 'external.pdf');
    await writeFile(path, '%PDF-1.4\nexternal fixture');
    const access = await manager.openExternal(workspaceId, path, 'window-1');
    const preview = await manager.openExternalPreview('window-1', access.accessId);
    await manager.closeWorkspaceResources([workspaceId]);
    await expect(manager.externalTarget('window-1', access.accessId)).rejects.toThrow('expired');
    await expect(
      manager.readPreview('window-1', preview.resourceId, preview.version, 0, 1),
    ).rejects.toThrow('unavailable');
    await manager.close();
  });
});
